# Session Core、传输与实时协议

> 状态：详细设计基线（2026-12-15）。依赖 `README.md` 的跨模块约定；相关模块：`03`（动作调度）、`08`（helper IPC）、`09`（客户端/桥）。
>
> 目标：定义传输无关的 Session Core、进程内状态机、WebRTC/命名管道/stdio 适配层，以及可版本化、可测试的实时 MCP profile。

> **MVP 边界**：本文件保留长期协议和恢复架构。当前 MVP 不实现 `session.resume`/`control.resume`/`recovering`、`ocu.events`、`ocu.blob`、实时 `tools/call`、stdio bridge、diagnostic 角色或多 session；只实现一个 `controller`、一个 `ui` 决策角色、一个 `ocu.control` 和一路 H.264。规范性细节以 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

---

## 1. 当前基线与差距

| 现状 | 位置 | 对设计的约束 |
| --- | --- | --- |
| Windows MCP 为逐行 stdio JSON-RPC，串行工具分发，独立读线程处理 `notifications/cancelled`；已开始动作完成一次并丢弃响应，不重试 | `apps/OpenComputerUseWindows/mcp_transport.go`、`main.go:runMCP/handleMCPRequest` | 新传输不能重写旧语义；取消“边界后完成、不撤销副作用”的规则继续适用于流式动作 |
| `initialize` 固定返回 `protocolVersion: 2025-03-26` 与 `tools` capability；仅支持 `ping/tools/list/tools/call` | `main.go:1523` 附近 | 实时 profile 必须通过 `initialize` experimental capability 协商，旧客户端结果不变 |
| 快照状态存在 `service.snapshots` 内存 map；动作后读回、陈旧检查与失效逻辑内聚在 `service` | `main.go:261` 起 | 需要抽出会话级 `ObservationStore` / `SessionCore`，但先保持单测行为等价 |
| Node REPL 是 stdio MCP 适配器，Worker 执行 JS；只转发 `turn-ended`，尚未完整转发 `notifications/cancelled` 或服务器主动请求 | `scripts/node-repl/open-computer-use-repl.mjs` | `09` 单独修；Session Core 需支持 server→client 请求（elicitation/policy） |
| 无 WebRTC、无本地信令、无实时扩展方法、无命令幂等/stream/恢复 | 全仓库 | 全部为新增；不能假设宿主会自动消费视频或流式参数 |

---

## 2. 框架设计

### 2.1 分层与包边界

Go 代码放在 `apps/OpenComputerUseWindows/internal/`，旧根目录 `main` 包只保留入口、参数解析与迁移期委托；不破坏外部入口或现有测试命令。

```text
internal/contract       共享值类型：ID、Action、Target、Observation、Error、Outcome、Point/Rect
internal/protocol       JSON-RPC framing、实时 profile schema、错误码、分块、校验
internal/session        SessionManager、Session 正交状态机、RevisionClock、CommandRouter
internal/transport/stdio    既有逐行 stdio MCP（行为冻结）
internal/transport/pipe     本地命名管道信令 + 运行时控制客户端/服务端
internal/transport/webrtc   Pion PeerConnection、DataChannel、RTP 发送/反馈（见 02）
internal/actions        流式解析、Schema 校验、队列/调度（见 03）
internal/safety         规则门、确认、策略 hook（见 06）
internal/state          journal/checkpoint/resources/config/metrics（见 07）
internal/automation     AutomationBackend 接口 + PowerShell bridge 适配器
internal/helperipc      原生 helper 客户端与线协议（见 08）
internal/capabilities   按构建/平台/运行时探测生成能力报告
```

依赖方向只能向下：`contract` 无业务依赖；`protocol` 依赖 `contract`；`session` 依赖 `contract/protocol/actions/safety/state/capabilities` 的接口（或由运行时注入实现），不得反向依赖 transport 或 helper 具体实现。

### 2.2 运行模式与 transport adapter

`SessionCore` 是同一个库，不同入口只装配不同 adapter：

1. **兼容模式**：`open-computer-use mcp` 创建嵌入式 `SessionCore`（仅注册工具执行子集），挂 `stdio` adapter；不创建 helper client、WebRTC、覆盖层、输入监控。
2. **实时运行时**：`runtime serve` 单实例创建完整 `SessionCore`，挂：
   - 本地命名管道服务（发现、信令、控制/诊断，见 2.4）；
   - WebRTC adapter（媒体轨 + 数据通道）；
   - 可选 `stdio bridge`：把 `mcp --via-runtime` 的请求映射到同一个 core。
3. **CLI/诊断**：`call/snapshot/doctor/capabilities` 直接调用 core 或通过管道查询 runtime，不自动启动采集。

一个 runtime 实例**只拥有一个活动实时 session**：同一时刻只允许一个主控制连接（control owner，可发送控制/动作命令）和一个只读诊断连接；后续如需多 session 由 `SessionManager` 扩展，但采集/覆盖层/输入钩子仍只允许单所有者。`session.start` 在已有活动 session 时返回 `session/already_active`，不隐式抢占；`mcp --via-runtime` 若作为控制者独占该角色，不能与另一个主控制连接同时操作同一 session。信令连接使用独立的 `connectionId`，只有数据通道上的 `session.start` 才创建 `sessionId`/`epoch`。

> **MVP 收窄**：上述只读诊断连接、`mcp --via-runtime` 和多连接竞争均为后置；MVP 只允许 Electron 参考宿主的唯一 controller，main 可通过独立 ui 角色提交本地授权/确认决策。

### 2.3 会话正交状态机

对外暴露单一派生 `phase`，内部保留四个正交维度，避免丢失“推流中进行动作”这类并存事实：

| 维度 | 取值 | 说明 |
| --- | --- | --- |
| `attachment` | `detached` / `attached` / `recovering` / `ended` | 是否已 `session.start`、控制链是否有效；`recovering` 表示 session 存活但控制链断开、等待重连 |
| `media` | `stopped` / `starting` / `streaming` / `degraded` | 连续视频/音频状态；与动作执行无关 |
| `execution` | `idle` / `running` / `awaiting_consent` / `paused` | 动作调度器状态；`paused` 附 `pauseReason` |
| `control` | `agent` / `user` / `none` | 当前谁持有输入控制权；用户物理输入触发 `user` |

派生 `phase` 优先级：`ended` > `recovering` > `paused`（含 `user_takeover`/`stop`/`host_disconnect`/`capture_lost`）> `awaiting_consent` > `acting`（`execution=running`）> `streaming`（`media=streaming`）> `attached` > `idle`。断连时 `attachment=recovering` 且 `execution=paused(host_disconnect)`，因此对外 `phase=recovering` 而不会丢失执行已暂停的事实。通知和 `session.state` 同时返回 `phase`、四个维度、`revision`、`epoch`、`pauseReason`。

允许的关键迁移与副作用：

| 触发 | 迁移/副作用 |
| --- | --- |
| `session.start {commandId, ...}` | `detached→attached`，创建新 session 并分配 `sessionId`/`epoch`，不继承旧媒体/覆盖层/批准；返回能力快照 |
| `media.start {scope, ...}` | 校验本地采集授权与 scope → `media=starting→streaming`；启动失败 `degraded` 并带原因；不隐式授予后续 scope |
| `actions.append/finish` 产生完整动作 | `execution idle→running`；不改变 `media` |
| 动作需要确认 | `execution→awaiting_consent`；停止派发后续动作；推流可继续，但确认 UI 必须被排除出采集；常规鼠标/键盘接管触发暂停，停止入口仍生效（见 `04`） |
| `control.pause` | 取消未开始项、释放 held input → `paused(host_requested)`；媒体按配置保留或暂停 |
| 物理输入/双重 Esc/停止浮层 | helper 本地先停、释放；Core 将 `control→user`、`execution→paused(user_takeover/stop)`、取消队列；默认暂停媒体（`media.pauseOnTakeover=true`） |
| 控制链断开（ICE/SCTP/管道） | 立即 `attachment→recovering`、`execution→paused(host_disconnect)`、释放 held input；宽限期（默认 5s）后停媒体/采集但保留 session；不自动恢复执行；由新控制连接调用 `session.resume` 重附 |
| `session.resume {commandId, expectedEpoch}` | 仅用于重新附着/恢复存活 session 的传输：`recovering→attached`，`execution` 保持 `paused`，不重放、不自动恢复旧确认；之后必须由 `control.resume` 显式恢复执行 |
| `control.resume {commandId, expectedEpoch}` | 仅允许在 `attachment=attached` 且 `execution=paused` 时进入；要求 `epoch` 匹配、重新观察（由后续动作执行前强制校验）；不重放中断/未知动作；不自动恢复旧确认；按需重新 `media.start` |
| `session.stop` / `runtime` 退出 | 停采集→释放输入→清覆盖层→写终态→`ended`；之后旧 session 命令全部 `session/ended` |

`revision` 在每次状态维度、队列内容、覆盖层文档、确认挑战变化时递增（不能只在相位字符串变化时递增），用于客户端视图同步和命令的 `expectedRevision` 比较交换；**它不表示目标新鲜度，也不作为确认摘要的失效条件**（见 `03`、`06`）。命令可带 `expectedRevision`；不匹配返回 `session/stale_revision` 并附当前 revision，避免客户端用旧视图做控制。

`epoch` 是逻辑 session 的 fencing generation：只在新 `session.start`（以及 runtime 重启后新建的 session）生成；同一存活 session 内的控制链断开/重连、pause、user takeover、consent 拒绝、`control.resume` 都**不改变 epoch**，只递增 `revision` 并清除一次性批准。`session.resume` 必须携带与存活 session 相同的 `expectedEpoch` 并返回同一 epoch；如需新 epoch，必须结束旧 session 后重新 `session.start`。建议 `session.start` 同时返回 `runtimeInstanceId` 以识别 runtime 重启。

### 2.4 本地信令与发现

- **端点**：`\\.\pipe\ocu-runtime-<userSidHash>-<randomSuffix>`；用户 SID 哈希防跨用户碰撞，随机后缀与端点文件放 `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json`（DACL 仅当前用户，含 pipe 名、协议版本、随机 32 字节 token、runtime PID）。
- **管道 DACL**：仅当前用户 SID + SYSTEM；连接首帧必须是 `hello {token, clientName, protocolVersion}`，token 恒定时间比较；拒绝跨会话/无 token/不匹配版本。ack 后同一管道复用 JSON 行帧（控制消息上限按 2.5 协商，默认 256 KiB），禁止把管道当作媒体通道。
- **信令方法**（管道 JSON 行）：
  - `runtime.hello`（握手，含 token、客户端能力）
  - `webrtc.createOffer {offerSdp, clientDataChannelLabels}` → `{answerSdp, connectionId, expiresAt}`；`connectionId` 仅标识这次 PeerConnection 连接，不是 session；offer/answer 只交换一次，不重协商媒体版本（重连重建 PeerConnection）
  - `webrtc.ice {connectionId, candidate}` 双向 trickle；**不配置 STUN/TURN**，候选集限制为本机回环/本机接口 host candidate（是否允许 loopback candidate 或需特定 Electron/Pion 参数由 ADR-001/S1 实测冻结），过滤任何非本机地址候选，DTLS 指纹随 SDP 校验
  - `webrtc.close {connectionId}` / `runtime.state`（供 CLI/SDK 发现当前连接、session 摘要、能力与诊断摘要）
  - `stdio.attach`（后续能力）：仅供 `mcp --via-runtime` 桥请求成为唯一 control owner 或只读观察者；MVP 不启用，语义未确定前不得与 WebRTC 主控制器竞争
- **无公网副作用**：spike 用抓包/套接字检查断言建连与推流全程无外部地址流量；未来远程模式必须是显式配置、配对认证、TLS/STUN/TURN 与审计，不在 v1 默认实现内。

### 2.5 WebRTC 与数据通道

基线选择 Pion（Go）承载 PeerConnection；`ocu-native-helper` 只提供编码样本（见 `02`、`08`）。服务端与客户端均为一问一答的本地连接，不做 SFU/多端。

| 通道 | 语义 | 用途 |
| --- | --- | --- |
| `ocu.control` | SCTP ordered + reliable；UTF-8 JSON 行（`\n` 分隔），默认上限 256 KiB，实际取与 PeerConnection 的 `max-message-size` 协商后的较小值（`initialize` 声明 effective 值） | 标准 MCP JSON-RPC + 实时扩展方法 + 关键通知（action/consent/takeover/session.media 状态） |
| `ocu.events` | SCTP ordered + reliable；紧凑 JSON 行；合并/丢弃发生在应用层发送队列，交给 SCTP 后不丢帧乱序 | 高频 `frame.meta`、指标、光标状态镜像；缺少它时客户端可从控制通道的 `media.state` 取最新摘要 |
| `ocu.blob` | SCTP ordered + reliable；二进制分块 | 大资源/图片/笔记附件传输，避免 base64 与 JSON 阻塞；小结果仍走 MCP content block |
| 视频轨 | RTP/H.264（后续可选 HEVC），DTLS-SRTP | 连续画面；采样/编码见 `02` |
| 音频轨（可选） | RTP/Opus，阶段 6 | 麦克风/系统音频；默认不存在 |

**DataChannel 消息规则**

- `ocu.control`：所有消息是 JSON-RPC 2.0；通知无 `id` 不回包；请求 ID 由发起方生成唯一字符串/整数。`server_request_` 前缀保留给服务端主动请求（`elicitation/create`、`policy.evaluate`），避免与客户端请求冲突。
- 行分块：单行 > 最大消息时使用 `ocu.blob` 传资源并在控制通道只传 URI/`transferId`；不允许把大 base64 塞进 `tools/call`。控制通道解析器对坏 UTF-8/坏 JSON 回 `-32700` 并继续读下一行（与现有 stdio 一致），但连续非法帧计入保护阈值后可断开。
- `ocu.blob` 帧格式：8 字节 `transferId` + 8 字节 `offset` + payload；控制通道 `transfer.open {transferId, uri, size, sha256}` → 二进制块 → `transfer.complete {transferId}`；接收端按 64 KiB 窗口发 `transfer.ack {transferId, nextOffset}`，超时/哈希不符中止并清理临时内存。未完整接收前不暴露资源。
- **背压**：控制通道命令/响应/确认永不丢弃；`ocu.events` 在应用发送队列只保留每个键最新值或按时间窗合并，队列满丢弃最旧（不能假定 SCTP 会丢消息），同时考虑通道 `bufferedAmount`；发送缓冲高水位时拒绝新的 `actions.append` 并回 `session/backpressure` 与 `retrySameSeq`，客户端必须停发更高 `appendSeq` 并以相同序号重试，服务端在拒绝后不得再接受更高序号；已受理的原子步骤继续；控制消息实际大小按对端协商的 `a=max-message-size` 取 min（默认不超过 256 KiB，MVP 不超过 64 KiB），超限明确报错不截断；控制通道无响应超时或 ICE disconnected 按 2.3 进入 `attachment=recovering`。

### 2.6 协议 profile 与消息面

Profile 名称固定为 `io.opencomputeruse/realtime/v1`，所有扩展字段/方法用版本号约束；未知方法 `-32601`，已知方法未知参数字段按 JSON Schema 校验失败并回 `protocol/invalid_params`（除非明确标记 `additionalProperties` 允许扩展）。

`initialize`：

- 客户端在 `params.capabilities.experimental["io.opencomputeruse/realtime/v1"]` 发送支持的 profile 版本与可选能力（是否消费视频、音频、elicitation、policy hook、blob）。
- 服务端结果保留 `protocolVersion/serverInfo/instructions/tools`；新增 `capabilities.resources`、`capabilities.experimental["io.opencomputeruse/realtime/v1"] = { profile, maxControlMessageBytes（协商后的 effective 值，上限 256 KiB）, media, actions, overlay, takeover, safety, state, encoders, captureBackends, limitations[] }`；未协商时不出现该 experimental 键，能力行为与旧版完全一致。
- 协商后标准 `tools/list`、`tools/call` 仍可用且走同一执行器（见 `03`）；`tools/call` 是整批降级路径，不流式执行半成品参数。

**实时方法表**（请求/响应均为 JSON-RPC 2.0；带 `commandId` 的控制命令幂等）：

| 方法 | 关键参数 | 结果/行为 |
| --- | --- | --- |
| `session.start` | `commandId`, optional `expectedRevision`, optional client info | 创建新 session 并分配 `sessionId`/`epoch`；已有活动 session 返回 `session/already_active`；返回 `sessionId/epoch/revision/phase/media/execution/capabilities` |
| `session.state` | optional `sinceRevision` | 返回完整状态；`sinceRevision` 可让客户端判断是否只需等待增量通知 |
| `session.resume` | `commandId`, `expectedEpoch` | 传输恢复/重附：将存活 session 从 `recovering`/`detached` 恢复到 `attached`，`execution` 保持 `paused`，递增 revision；不重放，不恢复旧确认；随后由 `control.resume` 恢复执行 |
| `session.stop` | `commandId`, optional `reason` | 清理并结束 session，返回终态摘要 |
| `media.start` | `commandId`, `scope`（`monitor`/`window`/`desktop`）, `scopeId`/`windowId`, optional `options`（fps/分辨率/码率/编码偏好/`includeSystemCursor`） | **不接受客户端/模型提供的授权标识**；由 Core 本地 `CaptureBroker`/`CaptureGrant` 判定——无有效授权时触发本地采集确认（`media=starting` 等待）或拒绝；授权通过后启动编码并推流，返回 `mediaState`/实际参数 |
| `media.configure` | `commandId`, optional 分辨率/fps/码率上限/编码器偏好 | 热更新参数；必要时请求 IDR |
| `media.stop` | `commandId` | 停采集、推流保持连接；返回 stopped |
| `media.state` | 无 | 当前 scope、后端、编码器、fps/码率、丢帧、最近 frame meta 摘要 |
| `actions.append` | `streamId`, `appendSeq`（append 消息序号，从 0 连续）, `delta`（合法 JSON Unicode 字符串，已是完整文本，不是原始 UTF-8 字节分片）, optional `encoding:"jsonl"` | 追加动作流分片，返回 `acceptedAppendSeq/parsedCount/queueDepth/streamState`；`delta` 文本按顺序拼接，完整行即触发校验/调度，每行分配从 0 递增的 `actionSeq` |
| `actions.finish` | `streamId`, `finalAppendSeq`（最后一个 append 消息的 `appendSeq`） | 断言行边界/无残留、append 无缺口；返回最终 stream 状态；未完成动作不得补执行 |
| `actions.cancel` | `commandId`, optional `streamId`/`actionId`, optional `reason` | 标记队列取消；运行中原子步骤按边界结束；返回 `{cancelledActionIds, releasedHeldInputs}` |
| `control.pause` | `commandId`, `reason` | 取消未开始队列并释放输入，进入 paused；不结束会话 |
| `control.resume` | `commandId`, `expectedEpoch` | 仅在 `attachment=attached` 时从 paused 恢复执行；要求新观察；不自动执行暂停前队列（由客户端重提或显式恢复策略决定） |
| `control.stop` | `commandId`, `reason` | 取消当前/队列并释放，进入 paused(stop)；不杀运行时 |
| `control.release-all` | `commandId` | 仅释放全部 held input，返回逐项结果；可在 paused 下调用 |
| `cursor.move` | 目标坐标/锚点、可选 `durationMs`/`speedPreset`/`awaitSettled`（默认 false） | 异步覆盖层移动，立即返回 `accepted/commandId`；`awaitSettled=true` 时可等待完成或超时；完成时发 `notifications/cursor.settled` |
| `cursor.stop` | 无 | 停止光标动画并隐藏/停靠当前目标 |
| `overlay.annotate` | `documentId`, `revision`, `ops[]` | 幂等应用标注画布变更；首版本文档 revision=1，后续 current+1；同 revision 同 ops 幂等；冲突 `overlay/revision_conflict` |
| `overlay.clear` | `commandId`, optional `documentId`/`all`, optional `revision` | 清除标注（可选 CAS 校验 revision）；成功后递增文档/覆盖层 revision；不影响 agent 光标状态 |
| `overlay.state` | optional `documentId` | 返回文档版本/形状摘要（不返回大图像） |
| `resources/list` / `resources/read` | 标准 MCP 形状 | 任务/笔记/会话摘要资源（见 `07`） |
| `resources.write` | 扩展方法，`uri, mime, content` 或 blob 引用 | 写入 notes/tasks（不暴露给模型除非宿主显式转发） |

**服务端通知**（`ocu.control` 关键通知；高频镜像走 `ocu.events`）：

- `notifications/session.state {sessionId, epoch, revision, phase, media, execution, control, pauseReason, changedAt}`
- `notifications/action.accepted|progress|result`（result 带 4.2 结果对象；progress 可合并）
- `notifications/user-takeover {kind, timestamp, releasedHeldInputs, pauseReason}`
- `notifications/consent.required {consentId, actionId, summary, target, expiresAt}`（仅提示/展示；真正批准走服务端 `elicitation/create` 或本地面板）
- `notifications/media.state {state, scope, reason?}`、`notifications/overlay.anchorLost {documentId, canvasId?, windowId, reason}`
- `notifications/cursor.settled {commandId, cursorId, position, elapsedMs}`（仅 `awaitSettled=true` 或显式订阅时发送）
- `notifications/turn-ended` 保持与旧实现兼容：清理覆盖层/动画/keep-alive、取消未开始动作并释放输入；不自动结束 session。

> **2026-12-20 追加（H-1 媒体遥测字段，additive，仅静态/单测）**：`notifications/frame.meta`（`ocu.events` 高频通道，普通与中断元数据）与 v0.2 `images.pull` 每帧元数据及全部顶层结果（direct/empty/chunked/failure）现附带 `measuredFps`、`skippedFrames`、`droppedFrames`、`imageTapEncoded`、`imageTapDropped`。这些计数来自 runtime 缓存的 5s TTL `rtMediaTelemetry`（仅由 streaming `media.state` 的 helper `MediaStatus`/`media.feedback` 刷新；start/stop/media lost/degraded/确认暂停/configure 失效）；per-frame/`images.pull` 路径不新增 helper RPC，未知/过期/重置报 0（`droppedFrames` 仍由实时 sample header/status 维护，configure 后重置为 0）。v0.1 与既有字段不变。详见 [`../../histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md`](../../histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md)。

> **2026-12-20 追加（v0.2 H-3/H-8 协议细节，additive，仅静态/单测）**：`extensions` 新增 `ui.requestClosed:true` 与 `media.images.tap.overlayProtectionGate:true`。runtime→UI 通知新增 `ui.requestClosed {requestId, reason}`（仅 v0.2；reason 闭合集合 `cancelled`/`invalidated`/`expired`/`turn_ended`/`session_ended`；显式 UI allow/deny/cancel 与 `ui_unavailable` 不发送；参数恰为两个键）。UI-role 请求新增 `ui.overlayProtection {version:1, seq, ok, surface, reason?}`（闭合 schema；`ok:true` 要求 `surface:"all"` 且 `reason` 省略或 null；`ok:false` 要求 `surface` 为 7 个自有 overlay 表面之一、`reason` 为 `content_protection_unavailable`|`content_protection_failed`；每连接 seq 去重/stale 检测与 20 次/5s 限流，结果 `{ok, version, applied, ignored?}`，ignored 值 `duplicate`/`stale_seq`/`rate_limited`）。degraded 期间 v0.2 `images.pull`/`images.chunk` 返回 `images/unavailable`（details `{reason:"overlay_exclusion_degraded", surface, failureReason}`），capabilities 动态追加 `overlay_exclusion_degraded`（severity `unavailable`）；未上报默认不降级。`observe` 的请求级取消语义保持不变（已派发请求取消后抑制响应、不修改 snapshot/revision/binding），但现由 goroutine + `observeMu` 执行且可取消后端 context；v0.1 协议/能力/通知集合不变（`13-protocol-v0.1.md` 冻结未改）。详见 [`../../histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md`](../../histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md)。

> **2026-12-20 追加（H-11 历史显示器帧 v0.2 协议、能力与资源 TTL，additive，仅静态/单测）**：`images.pull` 新增 `kind:"window"` 与闭合字段 `windowMs`/`endMs`/`maxFrames`（未知/重复字段拒绝；`windowMs` 省略/显式 0 归一为 30000、范围 100..30000；`endMs` 默认 0 且 `0 <= endMs < windowMs`；`maxFrames` 省略/0 归一为 8、范围 1..16；latest/lastN/since 携带 window 字段或 window 携带 `count`/`sinceFrameId`/`max`/混用字段均拒绝）。时间基准为最新缓冲帧 `CapturedAtUs`（不是墙钟），闭区间选择 `[newestCaptured - effectiveLookbackMs, newestCaptured - endMs]`（`effectiveLookbackMs=min(windowMs, 生效 historyWindowMs 当 >0)`），按 `CapturedAtUs` 升序再 `FrameId` 稳定排序并去重；`maxFrames`/`maxBytes` 保留最新帧并标 `truncated`。window 响应在每个分支（空/direct/chunked/失败）顶层附加 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`（描述裁剪后实际返回帧，空为 0/0；任一返回帧 `GeometryRevision <` 当前 v2 几何版本时 `staleGeometry=true` 且原因与 limitations 含 `history_stale_geometry`；降级原因同时并入 limitations）；非 window 响应不包含 window 字段。降级原因闭合集合（能力顺序）：`history_shorter_than_requested`、`history_disabled`、`history_empty`、`no_frames_in_window`、`frames_omitted_for_max_frames`、`frames_omitted_for_max_bytes`、`frames_omitted_for_control_budget`、`history_stale_geometry`、`invalid_window_request`；`maxBytes` 裁剪另保留既有 `request_max_bytes_truncated` limitation。`media.configure` `buffer` 新增 `historyWindowMs`（允许 0 或 100..30000，默认 30000），`requested`/`effective`/`defaults`/`stats` 均包含 `historyWindowMs`；`BufferStats` 新增 `historyWindowMs`/`historyPulls`/`historyFramesReturned`/`historyBytesReturned`/`historyDegradedPulls`/`historyTruncatedPulls`；v0.2 `media.state` 顶层新增 `historyWindowMs`（v0.1 不新增）。能力：`media.images.pull.kinds` 增加 `"window"`；`media.images.pull.window` 为 `{status:"available", timeBasis:"newest_buffered_frame_captured_at", defaultWindowMs:30000, minWindowMs:100, maxWindowMs:30000, defaultMaxFrames:8, maxFrames:16, endOffsetSupported:true, memoryOnly:true, notForActionValidation:true, degradedReasons:[...上述顺序...]}`；`media.config.buffer.historyWindowMs` 为 `{min:0,max:30000,default:30000}`。resource：window 全帧可装入 64KiB 时 direct base64；否则创建/替换单个最新 session-local `rtImageResource`，manifest 每帧一条（`img_0`…），descriptor `chunkSizeBytes=16384`、`chunkCount`/`totalBytes` 为各帧之和，最多 16 帧/≤4096 块，**TTL 由 30s 改为 60s**（`expiresAt=createdAt+60s`，过期/被替换/清除 `images/unavailable`）；planning 失败回退丢弃最旧帧并标 `frames_omitted_for_control_budget`。生命周期：缓冲/资源在 `media.start`、configure 重建、确认恢复、`pauseCaptureForConfirm`、媒体丢失/降级、overlay fail-closed 保护门控、`media.stop`/session 结束清空；**新增 `control.pause` 清空 v2 图片缓冲与 chunk 资源但不递增 `geometryRevision`**；paused/suppressed/degraded 时抑制 helper image-tap 摄取。v0.1 协议/能力/通知与 legacy 行为不变，冻结的 `13-protocol-v0.1.md` 未修改。详见 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。

> **2026-12-20 追加（H-11 零帧窗口降级元数据能力与模型回传，additive，仅静态/单测）**：能力 `media.images.pull.window` 新增 additive 布尔键 `zeroFrameDegradedMetadata:true`（保留 H-11 既有 `status`/`timeBasis`/默认与范围/`endOffsetSupported`/`memoryOnly`/`notForActionValidation`/完整 `degradedReasons` 键）；协议 wire 形状不变（window 响应各分支已带 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`）。adapter 对 window 响应返回响应级元数据（非 window `Meta=nil`），`degradedReasons` 清洗为小写 `[a-z0-9_]`、每条 1..64 字节、最多 16 条、去重保序；backend 仅对零帧 `ImageWindow` 且降级或带原因时追加空 `ContextImages` + `ImageMeta`（不伪造帧、不递增 `ImagesReceived`、不改动作/授权语义）；provider 渲染单行有界文本元数据（无 `image_url`/伪造图片），`ImageMeta=nil` 保持旧行并更新工具描述/规则 8。v0.1 协议/能力/通知与 legacy 行为不变，冻结的 `13-protocol-v0.1.md` 未修改。限制：仅文本元数据行、无逐原因计数器/遥测；重复相同空窗口重试守卫仍推迟；包装 adapter 未转发 `RequestImagesResult` 回退旧无元数据行为；仅静态/单测（`go vet`/`go test` 四包通过、`git diff --check` exit 0），无真实 WGC/真实模型 E2E。详见 [`20261220-2355-skydive-h11-empty-window-degraded-metadata.md`](../../histories/2026-12/20261220-2355-skydive-h11-empty-window-degraded-metadata.md)。

> **2026-12-20 追加（v0.2 additive overlay 状态/消息/清除/回复与 H-9 摘要开关，仅静态/单测）**：v0.2 additive 接口包括 runtime RPC `overlay.status`、`overlay.show`（含 `clear:true` 清除当前模型消息 overlay：请求仅 `{"version":1,"clear":true}`，不含 `message`/`graphics`，结果 `status:"cleared"`/`delivery:"delivered"`、无 `id`；`delivered==0` 映射 `overlay/ui_unavailable` rejected/not_started）、UI-role `ui.overlayMessage`（含 clear 清空显示的消息 overlay 与回复面板）、`ui.overlayReply` 以及 runtime→host `notifications/user_reply`（`version:1`/`source:overlay`/`seq>0`，不是 consent/decision、不批准任何受保护动作）。`overlay.show` 的 `clear` 与标注文档清除 `overlay.clear {commandId, documentId?, all?, revision?}` 语义不同：前者只清除模型消息 overlay 的单条最新消息（无 id/revision 替换、无幂等键/摘要去重、clear 结果无 id），后者清除标注文档 shapes/canvas 并维护 document revision，二者互不影响标注文档与 agent 光标。`show_overlay` 工具新增可选 boolean `clear`（`clear:true` 混用 message/graphics 拒绝；`clear:false` 无 body 拒绝），`overlay_result` 上下文渲染 `status=cleared` 且 note 明确不确认用户已读/理解/同意/回复；clear 计入每 turn 8 次上限且不映射 OS 输入/consent。H-9 host CLI 新增 `--thinking-summary auto|off`（默认 `auto`，非法值 exit 2，仅 host 策略、非协议字段），`off` 隐藏 `thinkingSummary` 但保留 `thinking` 阶段，摘要只来自真实 `reasoning_content`；结果新增 `thinkingSummaryPolicy`/`limitations`，`off` 或 `reasoning_effort=none` 输出 `thinking_summary_unavailable`。v0.1 协议/能力/通知与 legacy 行为不变，冻结的 `13-protocol-v0.1.md` 未修改。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。

> **2026-12-20 追加（H-10 v0.2 `overlay.show` additive 消息 id/revision/幂等字段与能力，仅静态/单测）**：`overlay.show` 闭合请求新增可选 `id`（1..64 字符 `[A-Za-z0-9._-]`，拒绝 `ovl-` 前缀）、`revision`（1..1,000,000，必须带 `id`）、`idempotencyKey`（1..64 字符 `[A-Za-z0-9._:-]`）；仅非 clear 允许，`clear:true` 与任一字段 presence 混用返回 `protocol/invalid_params`；非 clear 缺少 message/graphics 仍拒绝。结果在既有 `{ok,delivered,version,id}` 上 additive 按需附带 `revision`（仅客户端提供 `id` 时，通知 `ui.overlayMessage` 同样仅在客户端 `id` 时附带 `revision`）与 `duplicate:true`（仅幂等重放、无新通知、不递增 `overlayRPCSeq`）；省略 `id` 保持 runtime 生成 `ovl-<seq>` 且无 revision。语义：新 id 省略或显式 revision 1 为 rev1，显式 >1 返回 `overlay/revision_conflict`（details `currentRevision:0`）；已有 id 省略 revision 为 current+1、显式 current+1 为更新、显式 current 且同归一化摘要为 duplicate 重放、过期/同 revision 摘要不同/跳跃过大返回 `overlay/revision_conflict` 附 `currentRevision`；幂等键先于 revision 判定，同 key 同归一化请求摘要重放缓存安全结果（`duplicate:true`），不同摘要返回 `overlay/idempotency_conflict`；revision/幂等状态仅 turn/session 作用域内存（32 ids/64 keys/10 分钟 TTL），turn-ended/session 结束/新 session 重置；只有 `delivered>0` 才提交状态；clear 请求/结果/通知保持原样且拒绝新字段。能力 `extensions.overlay` 新增 `messageId:true`/`messageRevision:true`/`messageIdempotency:true`/`maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/`maxTrackedMessages:32`。v0.1 协议/能力/通知与 legacy 行为不变，冻结的 `13-protocol-v0.1.md` 未修改；Electron `llm-message-model.mjs` 新增可选 revision 校验（clear 拒绝、未知字段/`idempotencyKey` 仍拒绝）且隐藏 timer 身份含 revision。**限制**：仅静态/单测，无真实 Electron/WGC/真实模型 E2E；clear 不支持按 id/revision 定向清除、无自动 turn-end 清除通知、无多消息堆叠/回复面板 id 关联；旧 Electron 校验器会拒绝 revision 直到更新。详见 [`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](../../histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md)。

> **2026-12-20 追加（H-9 runtime/UI 思维摘要开关协议与能力，additive，仅静态/单测）**：`extensions.overlay` 静态新增 `thinkingSummaryControl {default:"auto", values:["auto","off"], scope:"runtime", persisted:false}`（保留 H-10/H-11 键）。UI-role 请求新增 `ui.setThinkingSummary {version:1, policy:"auto"|"off"}`（闭合 schema，未知字段/非精确值/非版本 1 返回 `protocol/invalid_params`）→ 闭合结果 `{ok:true, version:1, policy, applied, limitations}`（`limitations` 恒为数组：`auto` 为 `[]`、`off` 为 `["thinking_summary_unavailable"]`；仅策略变化时 `applied:true`）；仅变化时向 UI 连接广播闭合通知 `ui.overlayThinkingSummary {version:1, policy, limitations}`。UI-role 在无活动会话时也接受（可在会话协商前设置 runtime 策略，但 v0.1 capabilities/协议不变），其他角色/controller 与活动 v0.1 会话返回 `protocol/unsupported_method`；先 `s.mu` 快照 UI 连接再释放后经 `sendUIToUIList` 发送。`overlay.status` 请求与 `ui.overlayStatus` 通知 schema 不变：策略 `off` 时通知省略 `thinkingSummary`（即使请求携带），保留 `phase`/`turnId`/`step`/`seq`/`updatedAt`，`auto` 下脱敏/长度/仅 `thinking` 转发不变，任何策略不伪造摘要；结果 additive 新增 `thinkingSummaryPolicy`/`limitations`。仅 v0.2 动态能力写入 `extensions.overlay.thinkingSummaryPolicy`，`off` 时 `extensions.limitations` 追加 `{code:"thinking_summary_unavailable", severity:"info", message:"Thinking summary display is disabled by the runtime overlay setting; the thinking phase is still shown."}`（克隆 maps/slices，静态模板不变）。策略仅内存、跨 session stop/start 保留、进程重启重置、不落盘。v0.1 协议/能力/通知与 legacy 行为不变，冻结的 `13-protocol-v0.1.md` 未修改。验证（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）：实现泳道 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、定向 `go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed、`node --check` main/preload/renderer passed、Node 121/121 pass；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。**限制**：仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）；`runtime.ps1` 未改、未重建 dist；last-write-wins 无多 UI 所有权/序号；无持久化。详见 [`20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`](../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md)。

**取消与幂等**

- 命令以 `commandId` 存 LRU（默认最近 1024 条/10 分钟）；同 ID 同参数摘要返回首次结果；同 ID 不同摘要 `session/command_conflict`。服务端分配 ID 的动作以 `actionId` 幂等。
- **两层取消严格区分**：
  - **请求级取消**（`notifications/cancelled` 指向 JSON-RPC requestId）：未派发的请求直接移除且按现有 stdio 语义不回响应；已派发请求运行到安全边界后丢弃其响应、不重试、不杀后端进程，不改其它队列/stream，也不因该请求取消而中途释放 held input；对 `actions.append` 请求的 RPC 取消只影响该次传输调用，不影响已接受的 stream 动作。初始化/握手类请求不可取消。
  - **动作级取消**（`actions.cancel` / `control.pause` / `control.stop`）：作用于 stream/动作/会话队列，返回明确结果并发送结果通知；未开始项标 `cancelled` 且 `delivery=not_started`；执行中原子步骤协作取消到步骤边界后停止后续并释放 held input，结果按 `delivery` 标 `partial`/`unknown`，无法确认时不自动重放。
- 动作流缺口按 **append 消息序号** `appendSeq` 判定：跳跃或同 `appendSeq` 不同 delta 立即把流标为 `error`，不执行不确定缺口之后的动作；已执行动作不回滚。行级标识是每行分配、从 0 递增的 `actionSeq`，动作结果/`actionId=<streamId>:<actionSeq>` 使用 `actionSeq`，不使用 `appendSeq` 作为动作序号。

> **MVP 方法面**：长期方法表和通知表包含 overlay、cursor、resources、server request、resume、blob 等后置能力。v0.1 仅实现 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 的最小集合；后置方法必须返回稳定的 unsupported/method-not-found 错误，不能按能力默认可用。

---

## 3. 修改方案

### 阶段 0（可独立合并）

1. 在 `apps/OpenComputerUseWindows/internal/contract` 定义 ID、坐标、动作/结果、错误码与 outcome 枚举；在 `internal/protocol` 定义实时 profile 的请求/响应/通知类型和 JSON Schema；加表驱动校验测试。
2. 将 `main.go` 的 `service` 快照/工具调用路径抽成 `internal/automation` + `ObservationStore` 接口，先让旧入口委托新包，保持 `main_test.go`、`mcp_transport_test.go`、`observation_test.go` 全通过。
3. 实现 `internal/session` 正交状态机与 `RevisionClock`，用纯内存 fake clock/backend 覆盖 2.3 表中每条迁移；协议一致性向量放 `apps/OpenComputerUseWindows/testdata/realtime/`（含取消/幂等/分片 UTF-8/缺口用例）。
4. 基线测量脚本记录现有 stdio MCP 启动、`get_app_state`、动作耗时/内存，写入 `10` 的 execution plan；立 ADR-001/003。

### 阶段 1

1. 新增 `runtime serve` 模式与 `internal/transport/pipe`：单实例互斥体、端点文件、管道 DACL/token 握手、信令 `offer/answer/ICE`；`endpoint.json` 写入与清理纳入退出路径。
2. 接入 Pion：仅实现 `ocu.control`（及 `ocu.blob` 可选）和 `session/actions/control` 核心方法；媒体轨先返回 `media/unavailable` 能力 stub，不启动 helper 采集。
3. 新增 `mcp --via-runtime` 兼容桥（标准 MCP 方法转发、通知与取消映射）；保留默认 `open-computer-use mcp` 行为，不加后台启动。
4. 测试：未协商 profile 的能力输出与旧版逐字段比较；协商后握手/方法/错误/幂等/重连/背压/大消息分块；无 STUN/TURN、按 ADR-001 本机候选策略过滤并抓包证明无外部地址流量。

### 阶段 2–5 增量

- 每新增方法先在 `protocol` schema 与 conformance 向量登记，再在 `session.CommandRouter` 路由；transport 层不直接调用 `actions/safety/media`。
- `attachment=recovering` 与 checkpoint 恢复接口在 `07` 实现后接入；在实现前用内存 checkpoint 占位，恢复语义测试先行。注意 `session.revision` 不参与目标新鲜度或确认摘要，快照/观察/几何版本独立管理（见 `03`、`06`）。
- 所有运行时能力必须通过 `CapabilityRegistry` 上报；不能只检测 OS 版本。

---

## 4. 验证与风险

- **兼容门禁**：`go -C apps/OpenComputerUseWindows test ./...`、旧 stdio MCP 冒烟（`windows-observation-smoke.ps1`、`windows-input-smoke.ps1` 等）、`node --test scripts/node-repl/*.test.mjs` 必须保持通过。
- **协议门禁**：新增 `scripts/tests/realtime/` 下的 Node/Go 一致性测试：握手降级、重新协商、非法帧、命令重复/冲突、stream 重复/缺口、取消在排队/执行/确认三种时点、控制通道背压、分块哈希校验。
- **安全门禁**：管道 DACL/无 token 拒绝/跨用户模拟；WebRTC 无 STUN/TURN、仅本机候选集合且无外部地址流量；请求级取消/动作级取消均不产生重放。
- **风险**：Pion 与 libwebrtc 的视频互通和拥塞控制能力需要 spike 验证；如不达门槛，只替换 `internal/transport/webrtc` adapter，不改 Session Core/协议；不要在未验证前把本设计写成“已支持完整 WebRTC 媒体互通”。

> **2026-12-21 真实 E2E 收敛（协议/能力/通知路径；覆盖此前“仅静态/单测”记录，旧记录保留为历史）**：本阶段授权真机测试，协议/Go/`runtime.ps1` 未改；用真实 runtime + Electron 验证既有 v0.2 additive 接口：`scripts/tests/skydive/overlay-contract.mjs` 证据 `overlay-contract-run14`（`PASSED=true`、`failedChecks=[]`、`cleanupOk`）覆盖 H-8 `ui.overlayProtection` 经真实 UI pipe 门控（`ok:false` 后 v0.2 `images.pull`/`images.chunk` fail-closed `images/unavailable`、重复上报忽略、恢复后 limitation 清除）、H-9 `ui.setThinkingSummary`/`overlay.status`/Electron 开关与跨 session 运行时策略持久、H-10 `overlay.show` 消息 revision/幂等/duplicate/冲突/`clear:true` 与真实 Electron 消息/回复窗口；`scripts/tests/skydive/request-close.mjs` 证据 `request-close-run2`（`PASSED=true`、`failedChecks=[]`、`cleanupOk`）覆盖 H-3 `ui.requestClosed`：挂起 `ui.captureConsent` 对话框可见，`media.stop` 后待批 `media.start` 被拒/取消、`ui.requestClosed reason=cancelled` 关闭原生对话框、迟到 `ui.decision` 返回 `safety/consent_stale`；`session.stop` 返回 `reason=session_ended`、对话框关闭且待批 `media.start` 在 session 结束后被抑制/超时；`scripts/tests/skydive/stub-overlay-history.mjs` 证据 `stub-overlay-history-run3` 覆盖模型链路零帧窗口元数据行与 overlay clear/revision。**发现的真实产品缺陷在 Electron main（非协议层）**：`sendUiThinkingSummaryRequest` 未解包 `sendPipeRequest` 的 `{ok:true,value}`，导致 H-9 运行时策略 `policy` 读取为 `undefined`；已修复并加 Node 回归断言。验证：Go `go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` pass、Node 121/121、`node --check` main/preload/renderer exit 0、`git diff --check` exit 0；`OCU_MODEL_API_KEY` 缺失，无真实模型网络 E2E。残余：H-3 observe 异步取消仍仅单测/静态；H-8 实际 Electron `setContentProtection` 抛错路径仅单测注入；H-10 无真实模型 provider E2E；H-9 真实模型思维摘要文本未 E2E；多显示器/DPI、H-2 延后、H-6 CI runner、M-7 Start/搜索限制不变。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。
