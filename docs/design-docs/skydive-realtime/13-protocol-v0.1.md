# 实时协议 v0.1 冻结规范（MVP）

> 状态：2026-12-15 v0.1 冻结基线，尚未实现。本文是 [`11-design-review.md`](11-design-review.md) §7 所要求 ADR-P 的规范性产出（决策记录见 [`adr/0007-protocol-v0.1-freeze.md`](adr/0007-protocol-v0.1-freeze.md)），是 MVP 的 Go runtime 与 Electron/TS 客户端实现及共享测试向量的唯一规范性来源。
>
> 优先级：[`12-mvp.md`](12-mvp.md) 是 MVP 范围的最高事实源；本文与其冲突时以 `12` 为准并回改本文。旧 [`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`03-action-scheduler.md`](03-action-scheduler.md)、[`06-safety-and-consent.md`](06-safety-and-consent.md)、[`09-client-sdk-and-compat.md`](09-client-sdk-and-compat.md) 与本文冲突的部分，按本文视为 v0.1 收窄。
>
> 规范性用语：**必须** / **不得** / **应** / **可以**。JSON 字段一律 lowerCamelCase；协议标识、方法、通知、错误码区分大小写。除注明外，ID 为不透明字符串，整数为 JSON 整数（范围 `0..2^53-1`），时间为 UTC RFC 3339 字符串（`expiresAt`）。

---

## 1. 范围与冻结不变量

- **Profile**：`io.opencomputeruse/realtime/v1`，规范版本 `specVersion = "0.1"`。MVP 只实现本文最小子集；未实现能力必须在能力对象中明确为 `unavailable`（附 `reason`），不得以空对象、静默忽略或未声明字段假装支持。
- **单用户/单 runtime/单 session/单 WebRTC 连接**：`connectionId` 只标识一次 `RTCPeerConnection`，由 `webrtc.createOffer` 返回；`sessionId`/`epoch` 只由 `ocu.control` 上的 `session.start` 生成。一个 runtime 同时只允许一个活动 PeerConnection、一个 `controller` 管道角色、一个活动 session。
- **无恢复**：不存在 `recovering`、`session.resume`、`control.resume`。WebRTC 断开/关闭、`controller` 管道断开或 Electron 关闭时，runtime 必须立即停止采集、清理确认挑战/队列/内存授权、结束 session 为 `ended`；**不重连、不重放、不自动恢复**。新 session 必须新建 PeerConnection 并重新 `session.start`。
- **唯一媒体/数据通道**：仅一条可靠有序 `ocu.control` DataChannel（JSON-RPC 2.0 行帧）和一路 H.264 视频轨（客户端 `recvonly`）；**没有** `ocu.events`、`ocu.blob`、音频轨。`notifications/frame.meta` 是控制通道上的低频/关键元数据，不承诺逐帧 RTP 关联。
- **角色**：`controller`（Electron main，唯一）负责信令、`runtime.state` 与建立 `ocu.control` 后的全部协议方法；`ui`（Electron main 的独立管道连接，仅决策）只接收 `ui.captureConsent`/`ui.confirm` 并发送 `ui.decision`。MVP 不提供 `stdio-bridge` 或 `diagnostic` 角色。
- **v0.1 收窄清单**：`01` 的多 session/重连/`recovering`/`control.resume`/`ocu.events`/`ocu.blob`/stdio 桥；`03` 的多 stream 抢占、覆盖层、`elementPath`/`focused`/`app`/`desktopPoint` 目标、非 duration 的 wait 条件；`06` 的 policy hook、Windows Hello、helper 本地面板、物理输入接管；`09` 的 TS SDK 构建链/浏览器直连管道均不进入 v0.1。全局输入在实时模式全部禁用（`safety/global_input_disabled`）。

---

## 2. 传输、帧与命名管道

### 2.1 WebRTC 与数据通道

- 禁用 STUN/TURN；**候选必须由本机 host/loopback 集合组成且抓包无外部流量，具体允许集合以 ADR-001 S1 记录为准**（见 [`adr/0001-webrtc-pion-local-transport.md`](adr/0001-webrtc-pion-local-transport.md)）。实现必须过滤非本机地址候选，不得写死未经 S1 验证的策略；SDP 不得添加外部 ICE server。
- `webrtc.createOffer {offerSdp}` 只交换一次 offer/answer；不重协商媒体版本。创建 PeerConnection 时同时创建 `ocu.control`（ordered/reliable、`ordered:true`、`maxRetransmits` 不设）与只读视频轨；客户端在 offer 中声明 `ocu.control` 与 `recvonly` H.264。
- **控制消息上限**：`maxControlMessageBytes = min(SDP a=max-message-size, 65536)`，按单条 UTF-8 JSON-RPC 行（含行尾 LF/CRLF）字节数计；不含换行的发送也必须保证完整帧不超过该值。effective 值在 `initialize` 能力对象中声明。超限请求/响应必须返回 `protocol/message_too_large`，**不截断、不部分解析、不回退到 blob**；若无法解析请求 `id`，错误响应 `id` 为 `null`。
- **行帧**：每条 DataChannel 消息必须是一个完整 UTF-8 JSON-RPC 2.0 单行（单对象，以 LF 结尾，允许 CRLF；消息内不得有未转义 LF；空行忽略）。`ocu.control` 上每个请求/响应/通知必须有 `"jsonrpc":"2.0"`；请求 ID 为字符串或整数，通知无 `id` 且不回包。
- **严格编码**：原始帧必须是合法 UTF-8（拒绝 BOM、过长编码、UTF-8 编码的代理码位）；JSON 字符串拒绝孤立 surrogate（`\uD800`–`\uDFFF` 未成对）、非法转义、未转义 C0 控制字符（U+0000–U+001F）；单帧拒绝尾随非空白内容。非法帧返回 `-32700`、`data.ocuCode="protocol/invalid_frame"`，不改变 session 状态；通知帧无响应。不得依赖语言默认 JSON 解码器把孤立 surrogate 静默替换为 U+FFFD。

### 2.2 命名管道、`endpoint.json` 与角色

- `endpoint.json` 位于 `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json`，仅当前用户 ACL，字段：`{pipeName, protocolVersion:"0.1", token, runtimePid}`。`token` 为至少 32 字节 CSPRNG 的高熵值，只用于本机管道握手，不写入日志或 renderer。
- 管道 DACL 仅当前用户 + SYSTEM；管道使用 UTF-8 JSON-RPC 行帧。连接首帧必须是请求 `hello`：`params {token, role:"controller"|"ui", clientName, protocolVersion:"0.1"}`；成功结果 `{protocolVersion:"0.1", runtimePid, role}`；token 恒定时间比较，失败/版本不匹配/非法角色立即返回错误并关闭连接。旧文档中的 `runtime.hello` 即此握手，v0.1 线名只接受 `hello`。
- `controller` 全局唯一：已有活动 controller 时，新 controller 连接必须被拒绝并关闭；`ui` 连接可以独立建立，仅允许服务器→UI 的 `ui.captureConsent`/`ui.confirm` 与 UI→服务器的 `ui.decision`。角色越权方法必须返回 `-32601` + `protocol/unsupported_method`；`ui` 不能调用 `webrtc.*`/`runtime.state`/`session.*`，`controller` 不能发送 `ui.decision`。同一 Electron main 可同时持有两条不同角色的管道连接，但授权校验必须基于连接角色与 `requestId`。

| 管道方法（JSON-RPC 行） | 方向/形状 | 规则 |
| --- | --- | --- |
| `hello` | controller/ui → runtime 请求 | 首帧；同上。失败即关闭；成功前不得发其他请求。 |
| `webrtc.createOffer` | controller → runtime 请求：`{offerSdp}` → `{connectionId, answerSdp, expiresAt}` | 只返回 `connectionId`，**绝不返回 `sessionId`**；同一时刻仅一个未关闭 PeerConnection，冲突返回 `session/already_active`（`details.activeConnectionId`）；已过期 offer 失效，默认有效期 30s。 |
| `webrtc.ice` | 双向通知：`{connectionId, candidate}` | `candidate` 为 `{candidate:string, sdpMid:string\|null, sdpMLineIndex:number\|null, usernameFragment?:string\|null}`；`candidate.candidate == ""` 表示 end-of-candidates。非本机地址候选必须丢弃且不得加入 PeerConnection；错误类型/未知 connectionId 关闭连接或忽略，不得导致外部流量。 |
| `webrtc.close` | controller → runtime 请求：`{connectionId}` → `{}` | 幂等关闭该 PeerConnection；若关联活动 session，必须按 §4 断连路径清理并结束 session；未知 `connectionId` 返回 `protocol/invalid_params`。 |
| `runtime.state` | controller → runtime 请求：`{}` → 摘要 | `{runtimePid, version, protocolVersion:"0.1", profile:"io.opencomputeruse/realtime/v1", activeConnectionId: string\|null, session: {sessionId, epoch, sessionRevision, phase, media, execution}\|null}`；不含 token、媒体、动作正文或快照。 |
| `ui.captureConsent` | runtime → ui 通知：`{requestId, sessionId, epoch, scope, message}` | `requestId` 为高熵一次性字符串；`scope` 固定 `{kind:"primaryMonitor"}`；`message` 为展示说明（将采集主显示器、可见指示、可停止）。 |
| `ui.confirm` | runtime → ui 通知：`{requestId, consentId, actionId, summary, target, impactPreview, expiresAt}` | `summary/target/impactPreview` 必须来自同一规范化动作且不回显 `type_text.text`/`set_value.value` 正文；`target` 为 `{app, windowTitle, element?}` 展示对象；`expiresAt` 为挑战 TTL 到期时间；**不含 nonce/actionDigest**。 |
| `ui.decision` | ui → runtime 请求：`{requestId, decision:"allow"\|"deny"\|"cancel"}` → `{requestId, accepted:true, outcome}` | 仅接受 `ui` 角色；`outcome` 为 `"allow"\|"deny"\|"cancel"`；未知/已消费/过期/跨 session 的 `requestId` 返回 `safety/consent_stale`；非法 `decision` 返回 `protocol/invalid_params`。重复决策不得生效，返回 `safety/consent_stale`（`details.reason="already_decided"`）。 |

- **UI 失败语义**：`ui` 管道断开或无法弹出原生对话框时，待决 `ui.captureConsent` 必须使 `media.start` 失败 `media/denied`（`details.reason="ui_unavailable"`）；待决 `ui.confirm` 必须使该动作 `denied/not_started`、`error.ocuCode="safety/consent_unavailable"`，取消该 stream 后续并暂停。`control.pause`、`control.stop`、`session.stop` 或断连必须立即使待决 request 失效，迟到的 `ui.decision` 返回 `safety/consent_stale`；MVP 不提供客户端/模型自报的批准标识。

---

## 3. `initialize`、能力对象与兼容规则

### 3.1 `initialize`

- 在 `ocu.control` 上，`session.start` 之前必须成功完成一次 `initialize` 并协商 profile。客户端 `params.capabilities.experimental["io.opencomputeruse/realtime/v1"]` 必须是对象 `{"specVersion":"0.1"}`；缺失该键时服务端返回与旧协议兼容的 `initialize` 结果（无 realtime experimental 键），随后所有实时方法返回 `protocol/not_initialized`。`specVersion` 不支持或 profile 对象非法返回 `protocol/unsupported_version` / `protocol/invalid_params`。
- 协商成功的 `result` 保留标准字段：`protocolVersion:"2025-03-26"`、`serverInfo:{name,version}`、`instructions`、`capabilities.tools:{"listChanged":false}`；并新增 `capabilities.experimental["io.opencomputeruse/realtime/v1"]` 能力对象。12 §4.1 所称标准 `tools` 字段即此 `capabilities.tools` 兼容保留位；它只是初始化结果形状的兼容占位，**不表示 v0.1 实时通道提供工具接口**（见 §3.3）。
- 每个 `ocu.control` 连接只允许在 session 开始前成功 `initialize` 一次；重复调用或 session 已开始后调用返回 `session/invalid_state`（`details.reason="already_initialized"`/`"session_active"`）。`ping {}` 在任何阶段（含初始化前）可用，返回 `{}`。

### 3.2 能力对象（profile 子集）

`capabilities.experimental["io.opencomputeruse/realtime/v1"]`、`session.start.capabilities` 与 `session.state.capabilities` 使用同一对象；状态枚举统一为 `available | degraded | unavailable`，每个状态项可带机器可读 `reason`，未实现项必须明确 `unavailable`：

```json
{
  "specVersion": "0.1",
  "maxControlMessageBytes": 65536,
  "media": {
    "video": {
      "primaryMonitor": {"status": "available|degraded|unavailable", "reason": "...", "captureBackends": ["wgc"], "encoders": ["h264_hw", "h264_sw"], "params": {"fpsMax": 30, "maxLongEdge": 1920, "bitrateKbpsMin": 4000, "bitrateKbpsMax": 6000, "gopSeconds": 2, "bFrames": false}},
      "window": {"status": "unavailable", "reason": "v0.1_primary_monitor_only"},
      "desktop": {"status": "unavailable", "reason": "v0.1_primary_monitor_only"},
      "audio": {"status": "unavailable", "reason": "phase6_not_implemented"}
    }
  },
  "observe": {"status": "available|degraded|unavailable", "reason": "..."},
  "actions": {
    "stream": {"status": "available|degraded|unavailable", "reason": "..."},
    "supportedTypes": ["click", "type_text", "press_key", "set_value", "scroll", "wait"],
    "wait": {"duration": true, "conditions": false},
    "globalInput": {"status": "unavailable", "reason": "global_input_disabled"}
  },
  "safety": {
    "confirmation": {"hostDialog": {"status": "available|unavailable", "reason": "..."}},
    "captureConsent": {"hostDialog": {"status": "available|unavailable", "reason": "..."}},
    "protectedTargets": {"status": "available|degraded|unavailable", "reason": "..."},
    "windowsHello": {"status": "unavailable"},
    "policyHook": {"status": "unavailable"}
  },
  "transport": {
    "control": {"status": "available", "label": "ocu.control"},
    "events": {"status": "unavailable"}, "blob": {"status": "unavailable"}, "reconnect": {"status": "unavailable"}
  },
  "overlay": {"status": "unavailable"}, "takeover": {"status": "unavailable"},
  "toolsOverRealtime": {"status": "unavailable", "reason": "v0.1_no_realtime_tools"},
  "limitations": [{"code": "helper_missing|version_mismatch|not_interactive_session|primary_monitor_only|no_physical_takeover|global_input_disabled", "severity": "info|degraded|unavailable", "message": "..."}]
}
```

能力探测必须有事实依据（helper 握手、运行时探测、配置），不得仅按 OS 版本推断。`limitations` 是 12 §4.1 所称的 `capabilities.limitations[]`；未列出的模块不得凭字段名认为已支持。

### 3.3 版本、未知字段与方法

- **版本**：管道 `protocolVersion` 固定 `"0.1"`；`initialize` 协商 `specVersion:"0.1"`；不匹配明确拒绝，不做降级猜测。未来变更必须新开 ADR/升级规范版本。
- **请求参数**：所有 v0.1 请求参数对象为闭合 schema（`additionalProperties:false`）；未知字段、类型错误、缺必填、越界值返回 `protocol/invalid_params`（`details` 指出字段路径）；任何情况下不得把未知字段当作授权或扩展开关。
- **响应/通知**：客户端必须忽略已知对象中的未知字段以兼容向后兼容扩展；服务端 v0.1 不得发送本文未定义的字段/通知。未知 `notifications/*` 必须静默忽略（不应答）。
- **未知方法**：返回 JSON-RPC `-32601`，`data.ocuCode="protocol/unsupported_method"`，`retryable:false`。`notifications/cancelled` 对未知 requestId 静默忽略。
- **`tools/list` / `tools/call` 在实时通道**：v0.1 明确**不提供**；在 `ocu.control` 上两者一律返回 `-32601` + `protocol/unsupported_method`，不执行任何工具、不返回旧工具列表、不读取/返回截图 base64。客户端不得依赖它们。旧 `open-computer-use mcp` stdio 路径（未协商实时 profile）保持原有 `initialize`/`tools/*` 行为不变；`tools/call` 附加 `snapshotId` 的长期增量方案不进入 v0.1。

---

## 4. 会话状态与核心方法

### 4.1 状态、版本与生命周期

- **正交字段**：`media ∈ {stopped, starting, streaming, degraded}`；`execution ∈ {idle, running, awaiting_consent, paused}`；`control` 在 v0.1 固定为 `"agent"`（无物理接管/用户控制）。`phase` 派生优先级：`ended` > `paused` > `awaiting_consent` > `acting`（`execution=running`）> `streaming`（`media=streaming` 且无更高优先级）> `attached`；`idle` 仅表示尚未 `session.start` 的连接（`runtime.state.session=null` 时即此状态，不产生 session 域方法结果）。`media=starting/degraded` 且执行空闲时 `phase=attached`，客户端以 `media` 字段判别。
- **版本拆分**：`sessionRevision` 从 1 开始，每次可观察状态变化（phase/media/execution/stream 状态/队列/确认挑战/media 元数据等）单调递增，仅用于客户端状态同步；**不表示目标新鲜度，不纳入确认 digest**。目标新鲜度只由 `snapshotId` + `observationRevision` + `geometryRevision` + 目标身份/焦点/几何决定。`epoch` 只在新的 `session.start` 生成（正整数，每次新 session 不同），MVP 无 resume，故不存在同 session 跨 epoch 语义。
- **暂停原因**：`control.pause` 置 `pauseReason="host_requested"`；`control.stop` 置 `"stop"`；受保护目标确认失败/过期/不可用置 `"consent_denied"`。`reason?` 在 `session.state`/`notifications/session.state` 中可选携带机器原因（如 `"media/capture_lost"`）。
- **媒体策略**：`awaiting_consent` 期间媒体保持原状态。Electron main 原生对话框与采集指示是否会进入主屏 WGC 像素尚未验证；S2 必须实测，若无法可靠排除则先按 `12`/ADR-0002 修改交互或采集策略，不能假定不入帧。`control.pause`/`control.stop` 只暂停执行并取消队列/挑战，**保留现有媒体**（需要停媒体用 `media.stop` 或 `session.stop`）；`capture_lost` 将 `media` 置 `degraded` 并记录 `lastError.ocuCode="media/capture_lost"`，不自动暂停执行。没有 `control.resume`；进入 `paused` 后不能再 `actions.append`，只能查询、启停媒体（按状态矩阵）、取消、`control.stop` 或 `session.stop`。
- **状态迁移**：`session.start`：idle→attached，初始 `sessionRevision=1`、`media=stopped`、`execution=idle`、`control="agent"`。`actions.append` 产生首个合法入队动作时 `execution idle→running`；队列清空且无待确认回到 idle。受保护目标命中 `execution→awaiting_consent`，停止派发后续；批准后执行前重校验，通过则 `running`；拒绝/取消/超时/不可用/stale 则取消该 stream 后续并进入 `paused(consent_denied)`。`session.stop`：停采集→清挑战/grant/队列→`ended`→关闭 DataChannel/PeerConnection；已排队的未派发动作 `cancelled/not_started`，执行中动作按步骤边界报 `interrupted` + 已知 `delivery`（无法确认则 `unknown`），绝不自动重放。
- **断连**：PeerConnection/DataChannel 关闭或 `controller` 管道断开时立即执行与 `session.stop` 相同的清理（不保证通知送达）；`ui` 管道单独断开不结束 session，但必须使待决 UI 请求按 §2.2 失败。断连后的旧连接无 `session.resume`/`control.resume`。

### 4.2 方法签名与结果

| 方法 | 请求参数 | 结果/语义 |
| --- | --- | --- |
| `session.start` | `{commandId}` | 新建 session；返回 `{sessionId, epoch, sessionRevision, phase:"attached", capabilities}`。已有活动 session 时，同 `commandId` 同摘要返回首次结果（见 §7），其他情况返回 `session/already_active`。 |
| `session.state` | `{}` | 返回 `{sessionId, epoch, sessionRevision, phase, media, execution, control, capabilities, reason?}`。 |
| `session.stop` | `{commandId, reason?}` | 清理并结束 session；返回 `{sessionId, epoch, sessionRevision, phase:"ended", reason?}`；成功响应（及尽力发送的终态通知）后关闭连接。旧命令返回 `session/ended`（stop tombstone 例外见 §7）。 |
| `media.start` | `{commandId, scope:{kind:"primaryMonitor", options?:{}}}` | `scope.kind` 不是 `primaryMonitor` 返回 `media/unsupported_scope`；`options` 仅允许省略或空对象。**不接受任何授权标识**；闭合 schema 拒绝 `approved`/`consentId`/`grantId`/`token`/`authorization` 等字段（`protocol/invalid_params`），即使出现也绝不采信。成功后返回 §5.2 的 `mediaState`，`state="streaming"`；失败返回错误且不留下 capture。 |
| `media.stop` | `{commandId}` | 停止采集并隐藏指示；已停止时幂等返回 `state="stopped"` 的 `mediaState`（新 commandId 成功 no-op）。不结束 session，不撤销同 session/epoch 的 `CaptureGrant`（可再次 `media.start` 复用）。 |
| `media.state` | `{}` | 返回 §5.2 的 `mediaState`；不触发采集或弹窗。 |
| `observe` | `{windowId?, maxElements?, textLimit?}` | 返回 §5.1 观察对象；无图片、无 base64。 |
| `actions.append` | `{streamId, appendSeq, delta}` | 返回 `{acceptedAppendSeq, parsedCount, queueDepth}`；规则见 §6.1。 |
| `actions.finish` | `{streamId, finalAppendSeq}` | 返回 `{streamId, state:"finished", acceptedAppendSeq, finalAppendSeq, parsedCount, queueDepth}`；规则见 §6.1；不带 `commandId`。 |
| `actions.cancel` | `{commandId, streamId?, actionId?, reason?}` | 动作级取消；返回 `{cancelledActionIds, inFlightActionId?, releasedHeldInputs:[]}`；规则见 §6.4。 |
| `control.pause` | `{commandId, reason}` | 取消当前/队列/待确认挑战，置 `execution=paused`、`pauseReason="host_requested"`；保留媒体；返回与 `session.state` 相同形状的结果；`reason` 为非空审计字符串（≤128 字符）。 |
| `control.stop` | `{commandId, reason}` | 同上但 `pauseReason="stop"`；不杀 runtime、不结束 session、保留媒体；返回与 `session.state` 相同形状的结果。 |
| `notifications/cancelled` | `{requestId}`（客户端通知） | 请求级取消；规则见 §6.4；不回包。 |
| `notifications/turn-ended` | `{}`（客户端通知） | 保持旧行为：取消全部未派发动作（含待确认挑战），将仍打开的流置终止，不中断已执行动作、不结束 session、不暂停；不回包。 |

- `session.stop.reason` 与 `actions.cancel.reason` 为可选，若提供必须是 ≤128 字符字符串；错误 `details` 不得包含敏感正文。
- `media.start` 的采集中断/失败映射：无本地 `CaptureGrant{sessionId, epoch, scope}` 时，Core 通过 `ui.captureConsent` 弹窗并等待（`media=starting`，等待超时固定 60s）；`allow` 写入内存 grant 后启动 helper capture，成功才返回；`deny`/`cancel`/超时/ui 断开返回 `media/denied`（`details.reason` 为 `"denied"|"cancelled"|"timeout"|"ui_unavailable"`）；helper 缺失/崩溃返回 `helper/unavailable`，版本不匹配 `helper/version_mismatch`，平台/编码器/非交互桌面不可用返回 `media/unavailable`，启动或运行中采集中断返回 `media/capture_lost`。`media=starting` 期间重复 `media.start`（新 commandId）返回 `session/invalid_state`；没有 grant 且 UI 拒绝后不得启动 helper 采集。

---

## 5. 观察与媒体状态

### 5.1 `observe`

- 参数：`windowId?`（0..2^53-1；省略=当前前台顶层窗口；不存在返回 `action/target_not_found`）；`maxElements?` 默认 200、范围 1..1000；`textLimit?` 默认 500、范围 1..10000（Unicode 标量数，限制 `selectedText`/`focusedSummary`）。超范围/类型错返回 `protocol/invalid_params`，不静默截断参数。
- 结果（闭合定义，列出字段必须返回；可选字段仅在适用/被截断时出现）：

```json
{
  "snapshotId": "snap_<seq>",
  "observationRevision": 42,
  "geometryRevision": 9,
  "sessionId": "ses_...",
  "epoch": 3,
  "windowId": 100,
  "pid": 4242,
  "windowBounds": {"x": 0, "y": 0, "width": 800, "height": 600},
  "elements": [
    {"index": 0, "runtimeId": ["42", "7"], "controlType": "ControlType.Button", "automationId": "submit", "nameDigest": "sha256:<64位小写hex>", "frame": {"x": 10, "y": 20, "width": 80, "height": 32}, "windowHandle": 200}
  ],
  "focusedSummary": "截断后的焦点摘要",
  "selectedText": "截断后的选中文本",
  "treeTruncated": true
}
```

- `snapshotId = "snap_<seq>"`（session 内单调递增，如 `snap_7`）；每次成功 `observe` 分配新 `snapshotId` 并使同 session 之前快照失效（过期），同时递增 `observationRevision`（session 内全局单调递增）。`geometryRevision` 在窗口/桌面几何变化时递增；快照记录捕获时的值。`elements[].index` 为 0 起始数组索引，只在所属快照内有效；`runtimeId` 为字符串数组；`controlType` 为 UIA ProgrammaticName；`automationId` 可为空串；`nameDigest` 为元素名称 UTF-8 的 `sha256:` + 小写十六进制；`windowHandle` 仅在元素可映射到子 HWND 时出现。
- 坐标：`windowBounds` 是虚拟桌面物理像素（DesktopRect，可为负）；元素 `frame` 与 `windowPoint` 目标坐标都是**相对观察窗口左上角（含边框）的窗口局部物理像素**（WindowRect/WindowPoint）。`treeTruncated=true` 当且仅当树/元素数超过 `maxElements`、文本超过 `textLimit` 或后端树预算截断；未截断时省略该字段。响应序列化后超过 `maxControlMessageBytes` 时必须返回 `protocol/message_too_large`（不截断结果、不返回半份观察）。
- **新鲜度与错误**：`snapshotId` 未知、属旧 session/epoch、已被更新观察取代或淘汰 → `action/snapshot_expired`；快照仍为最新但目标窗口已不存在 → `action/target_not_found`；窗口移动/缩放/最小化、`geometryRevision` 不匹配、元素 runtimeId/controlType/automationId/nameDigest/frame 变化或 `elementIndex` 越界 → `action/stale_target`。动作目标只接受 `snapshotId` + `elementIndex` 或 `snapshotId` + 窗口局部 `x/y`；客户端自报的 PID/HWND/窗口 bounds/几何/身份字段不是合法 schema 字段（出现即 `protocol/invalid_params`），后端必须用快照存储与执行前实时查询复核，不得信任客户端自报值。

### 5.2 `media.state` 结果

`mediaState` 必须包含以下字段（无值用 `null`）：`{state, scope, captureBackend, encoder, requested, actual, droppedFrames, lastError?}`。`scope` 为 `{kind:"primaryMonitor"}` 或 `null`；`captureBackend` 为 `"wgc"` 或 `null`；`encoder` 为 `"h264_hw"|"h264_sw"|null`；`requested`/`actual` 为 `{width, height, fps, bitrateKbps}` 或 `null`（MVP 固定目标：`fps ≤30`、长边 `≤1920`、码率 4–6 Mbps、GOP 2s、无 B 帧、启动/PLI 请求 IDR；实际值以硬件/主屏为准写入 `actual`）；`droppedFrames` 为非负整数；`lastError?` 为 `{ocuCode, message}`（如 `media/capture_lost`、`helper/unavailable`）。媒体失败不伪造画面、不用 CPU 静态截图冒充连续视频。

---

## 6. 动作流、动作集、取消与结果

### 6.1 流生命周期与序号

- 每 session 同时只有一个 **open** stream；`streamId` 匹配 `^[A-Za-z0-9_-]{1,64}$`，作用域 `sessionId+epoch`，终止后（`finished|error|cancelled`）不可复用。首次合法 `actions.append` 必须使用 `appendSeq=0` 创建 open stream；已有其他 open stream 时使用新 `streamId` 返回 `action/invalid_stream`。按矩阵允许的状态可在一个流终止后以新 `streamId` 开新流。`appendSeq` 是 append 消息序号（从 0 连续，非 action 序号）；每解析出一条完整 JSON 对象行就立即分配 `actionSeq`（从 0 连续，仅成功分配的动作计入）与 `actionId = <streamId>:<actionSeq>`；`parsedCount` 是本流累计分配 `actionSeq` 的完整行数（单调不减），`queueDepth` 是当前尚未派发的已入队动作数，`acceptedAppendSeq` 是本流已接受的最大 `appendSeq`（重放返回当前值）。
- `actions.append.delta` 必须是合法 JSON Unicode 字符串（传输层已解码，不是原始字节分片）；禁止跨 append 拆 UTF-16 代理对；合法的 JSON 转义代理对在同一 `delta` 内可解码为一个标量。含孤立 surrogate 或非法 Unicode 的 `delta` 返回 `action/invalid_utf8` 并把流置 `error`（原始帧非法 UTF-8 属 `protocol/invalid_frame`）。CJK/emoji 可跨 append 拆分在任意标量边界，但不得拆在代理对中间。拼接后按 LF 行缓冲解析 NDJSON：容忍 CRLF，忽略空行/纯空白行；每行必须是单个 JSON 对象，无尾随 token；单条控制消息超过 `maxControlMessageBytes` → `protocol/message_too_large`；流内单行或未完成缓冲超过解析上限（不超过控制预算）→ `protocol/message_too_large` 并停流，不截断执行。
- `appendSeq` 幂等/冲突：`appendSeq == expected` 接受并解析；已接受序号（`appendSeq <= acceptedAppendSeq`）且 `delta` 与当时接受的 Unicode 序列完全相同 → 幂等成功、不重复解析/计数、返回当前 `{acceptedAppendSeq, parsedCount, queueDepth}`；同号异内容 → `action/stream_conflict` 并停流；`appendSeq > expected` → `action/stream_gap` 并停流。任何停流必须丢弃未解析缓冲；已分配/已入队的前序动作不回滚（除非后续被取消），缺口语义之后的行不得执行。`actions.append` 校验失败错误响应 `details` 可带 `{streamId, streamState:"error", actionId?, actionSeq?, reason}`。
- 行语法/动作 schema 校验失败（非 global）：若行已解析为完整对象但 schema 非法，该行仍已分配 `actionSeq`/`actionId` 并计入 `parsedCount`，随后返回 `protocol/invalid_params` 并停流（不产生该行结果通知；`details` 指明行号/原因/`actionId`）；动作 `method`/参数值为 `"global"` 的情况见 §6.2（产生 `denied/not_started` 动作结果）。完整合法行按到达顺序进行 schema 规范化并占位入队，发送 `notifications/action.accepted`；目标解析/安全门由单调度器按队首顺序执行，传输读线程不得等待确认或策略回调。
- `actions.finish {streamId, finalAppendSeq}`：仅对 open 流有效；`finalAppendSeq` 必须等于已接受的 `acceptedAppendSeq`。成功则断言行边界、无残留并置流 `finished`，返回 `{streamId, state:"finished", acceptedAppendSeq, finalAppendSeq, parsedCount, queueDepth}`；残留非空白半行（无 LF 的未完成内容）→ `action/invalid_stream`（`details.reason="incomplete_line"`）并停流，残留不执行；`finalAppendSeq > acceptedAppendSeq` → `action/stream_gap`，`<` → `action/stream_conflict`，均停流。重复 finish：同 `(streamId, finalAppendSeq)` 幂等返回首次成功结果；不同 `finalAppendSeq` → `action/stream_conflict`；已 `error|cancelled` 或未知/复用 `streamId` → `action/invalid_stream`。`actions.finish` 不使用 `commandId`；出现该字段按未知字段 `protocol/invalid_params`。
- **背压**：服务端发送缓冲高水位或流解析队列暂满时，对 `actions.append` 返回 `session/backpressure`（`retryable:true`、`details.retrySameSeq=<appendSeq>`），不改变 `acceptedAppendSeq`/解析缓冲/队列；此后客户端必须停止发送更高 `appendSeq` 并同号同 delta 重试。服务端必须锁存该背压点：直到同号 append 成功前，不得接受任何更高序号；违反（发送更高序号）返回 `action/stream_gap` 并停流，同号异 delta 返回 `action/stream_conflict` 并停流。已受理动作继续执行，控制通道命令/响应/通知不得丢弃。

### 6.2 动作集与规范化 schema

所有 NDJSON 行是闭合对象 `{type, target?, params}`；未知顶层/嵌套字段、非法类型/范围、多余字段一律使该行 schema 校验失败（`protocol/invalid_params`，停流）。`target` 只允许两种形式，且 `snapshotId` 必填：`{"kind":"element","snapshotId":"snap_...","elementIndex":<int≥0>}` 或 `{"kind":"windowPoint","snapshotId":"snap_...","x":<int≥0>,"y":<int≥0>}`（不传 `windowId`/PID/HWND/几何）。`approved`、`consentId`、`token` 或任何授权字段永不合法。

| `type` | 允许的 target | 规范化 `params`（默认值已物化） | 校验/限制 |
| --- | --- | --- | --- |
| `click` | `element` 或 `windowPoint` | `{"method":"auto","button":"left","clickCount":1}` | `method ∈ {auto, accessibility, app_post}`；`button ∈ {left,right,middle}`；`clickCount` 整数 1..3。`windowPoint` 必须在快照窗口局部矩形内；`accessibility` 需 element 目标。 |
| `type_text` | `element` | `{"method":"auto","text":"<string>"}` | 仅 `method="auto"`；`text` 为 1..102400 个 UTF-8 字节（NFC 规范化后）；不得回显正文到日志/错误。 |
| `press_key` | `element` | `{"method":"auto","key":"<string>"}` | 仅 `method="auto"`；`key` 为非空字符串 1..128 UTF-8 字节（沿用现有键语法，如 `Return`、`super+c`）；后端校验焦点/窗口。 |
| `set_value` | `element` | `{"value":"<string>"}` | `value` 为 0..102400 个 UTF-8 字节（空串清空）；写入后保持后端读回验证语义；不得回显正文到日志/错误。 |
| `scroll` | `element` | `{"direction":"down","pages":1}` | `direction ∈ {up,down,left,right}`；`pages` 整数 1..100。 |
| `wait` | 无（不得出现 `target`） | `{"durationMs":<int>}` | `durationMs` 必填整数 0..60000；仅 duration 等待，队首屏障，不占执行器；取消可立即结束等待；无其他 wait 条件。 |

- `wait` 结果语义：无输入副作用，正常完成 `status="ok"`、`delivery="not_started"`；开始前被取消 `cancelled/not_started`；等待中被取消/暂停 `interrupted/not_started`；不会产生 `partial`/`unknown`。
- **全局禁用**：任何 `method`/`keyMethod`/`clickMethod` 等字段值为 `"global"` 的动作（不论其他字段是否合法）必须拒绝为 `safety/global_input_disabled`，不能当作未知字段静默忽略：分配 `actionSeq/actionId` 后不入队，发送 `notifications/action.result`（`status="denied"`, `delivery="not_started"`, `error.ocuCode="safety/global_input_disabled"`），并将该流置 `error`、取消其未派发后续；该次 `actions.append` 成功解析/计数，但不入队。非 global 的非法 method（如 `sky_click`、`accessibility` 用于 windowPoint）按 schema 错误处理。runtime 启动 PS/helper 子进程时还必须剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`，外层即使设置也无效。
- **标准化与目标校验**：动作入队即完成默认值物化、字符串 NFC 规范化与参数校验；执行前目标校验按 §5.1：快照过期/未知 → `action/snapshot_expired`；快照有效但窗口移动/关闭/缩小、焦点变化、几何或元素身份（runtimeId/controlType/automationId/nameDigest/frame/windowHandle）变化、索引越界 → `action/target_not_found`/`action/stale_target`；写动作再由 PS 后端做 UIPI/前台/命中/密码字段/读回检查。目标/安全预检拒绝不调用输入后端，`delivery="not_started"`；该流剩余未派发动作取消并置流终止（`cancelled/not_started`），当前拒绝动作发 `denied` 或 `error` 结果。
- **受保护目标**：SafetyGate 仅保留确定性不变量 deny + 本地只读 `protectedTargets`（进程/窗口类/标题精确匹配）confirm（以及可选 Shift+Delete 组合 confirm）；无广谱文本规则/policy hook/Windows Hello。命中 confirm 时创建挑战并进入 `awaiting_consent`，停止派发后续；`ui.confirm` 与 `notifications/consent.required` 只展示，批准只能由 `ui` 管道 `ui.decision` 完成。

### 6.3 通知形状

- `notifications/action.accepted`：`{actionId, streamId, actionSeq, type}`（动作通过 schema 入队时发送）。
- `notifications/action.result`：`{actionId, streamId, actionSeq, type, status, delivery, releasedHeldInputs:[], observationRevision?, error?}`；`status ∈ {ok,error,denied,cancelled,interrupted}`；`delivery ∈ {not_started,partial,unknown,delivered}`；`releasedHeldInputs` 在 MVP 恒为 `[]`；`observationRevision` 为产出结果时当前最新观察版本（无观察则省略）；`error` 为 `{ocuCode, retryable, message}`。**v0.1 不定义也不发送 `notifications/action.progress`**；客户端必须忽略未知通知。
- `notifications/consent.required`：`{sessionId, epoch, consentId, actionId, summary, target, impactPreview, expiresAt}`；只供展示，不含 nonce/actionDigest/批准 token，**不是批准通道**；renderer 只接收此提示，不能据此批准。
- `notifications/frame.meta`：经 `ocu.control` 低频发送：`{frameId, ptsUs, keyframe, geometry:{width,height}, scope:{kind:"primaryMonitor"}, interruption?}`。`frameId`/`ptsUs`（媒体起点为 0 的单调微秒）标识最近发送帧；服务端应在关键帧、几何/scope 变化与中断时发送，可更低频合并，不承诺逐帧发送或与 RTP 时间戳一一对应；`interruption` 为可选机器原因字符串（如 `"media/capture_lost"`）；客户端不得用其做安全判定或逐帧同步。
- `notifications/session.state`：`{sessionId, epoch, sessionRevision, phase, media, execution, control, reason?}`；每次可观察 session 状态变化后发送最新快照，客户端以 `sessionRevision` 去重/排序。
- 通知方向：`notifications/session.state`、`action.accepted`、`action.result`、`frame.meta`、`consent.required` 为服务端→客户端；`notifications/cancelled`、`notifications/turn-ended` 为客户端→服务端。

### 6.4 请求级取消 vs 动作级取消

- **请求级** `notifications/cancelled {requestId}`（沿用 `mcp_transport.go` 语义）：若该 JSON-RPC 请求尚未派发，直接移除且不回响应；若已派发，允许其完成或超时后丢弃响应，不重试、不改 stream 队列/流状态、不中途释放输入、不撤销已发生副作用；命令的幂等缓存仍记录最终结果（重试同 commandId 可取回）。`initialize`/管道 `hello` 及握手类请求不可取消（忽略该通知）。对 `actions.append` 的请求级取消只影响该次 RPC 响应：若未派发则无 stream 变更；若已派发处理完成则 stream 变更保留；不能用它代替 `actions.cancel`。
- **动作级** `actions.cancel {commandId, streamId?, actionId?, reason?}`：`streamId` 与 `actionId` 均省略时作用于 session 内所有队列/流；提供 `streamId` 时校验存在且作用于该流（未知返回 `action/invalid_stream`；`actionId` 若同时提供必须属于该流，否则 `action/invalid_stream`）；仅提供 `actionId` 时校验已知并作用于其所属流（未知返回 `protocol/invalid_params`）。效果：未派发项从队列移除并发送 `cancelled/not_started` 结果，流置 `cancelled`（不再接受 append）；若当前执行动作属于目标范围，置取消信号，等待当前原子步骤到达安全边界/超时后不再派发后续，已投递未知则 `interrupted` + `partial`/`unknown`，步骤前未产生副作用则 `not_started`，若取消到达前已确认成功则保留 `ok/delivered`；目标流的待确认挑战立即失效（取消动作不自动暂停 session，除非并发其他规则触发）。响应立即返回 `{cancelledActionIds, inFlightActionId?, releasedHeldInputs:[]}`，当前动作终态稍后以 `action.result` 通知。
- `control.pause`/`control.stop` 是会话级动作取消 + 执行暂停：取消所有未派发项（结果 `cancelled/not_started`）、将当前动作按边界中断、清除待确认挑战和 UI request、终止所有 open stream，分别进入 `paused(host_requested)`/`paused(stop)`；`session.stop` 额外停止采集/清 grant/结束 session。`notifications/turn-ended` 只取消未派发项/待确认挑战并终止 open stream，不中断已执行动作、不暂停/结束 session。

### 6.5 结果/delivery 矩阵（与 12 §5 一致）

| 情况 | `status` | `delivery` | 后续 |
| --- | --- | --- | --- |
| Go/Safety/目标/schema 预检拒绝（未调用后端） | `denied` 或 `error` | `not_started` | 按规则取消该 stream 后续；不重试。schema/流语法错误走 JSON-RPC error，不入队。 |
| 队列未开始项被 cancel/control.pause/control.stop/断连取消 | `cancelled` | `not_started` | 永不执行。 |
| 正在确认被拒绝/超时/取消/通道不可用/stale | `denied` 或 `error`（cancel 可用 `cancelled`） | `not_started` | 不执行；取消该 stream 后续并暂停 `consent_denied`；不重试。 |
| PS 明确成功并读回验证通过（如 `set_value`） | `ok` | `delivered` | 继续。 |
| PS 返回 `ok:false`、超时、坏 JSON、连接失败（写动作） | `error` | `unknown`（保守） | 不自动重试；要求重新 `observe`。 |
| 执行中取消且步骤在边界前未开始副作用 | `interrupted` | `not_started`（或已知阶段 `partial`） | 不执行后续，不重放。 |
| 执行中取消且已开始输入、完成性未知 | `interrupted` | `partial` 或 `unknown` | 不重放；新观察后再决定。 |
| 任意 global 方法/参数（MVP） | `denied` | `not_started` | `error.ocuCode="safety/global_input_disabled"`；流终止；不重试。 |

MVP 无 held input，所有动作结果与 cancel 响应的 `releasedHeldInputs=[]`；任何 `partial`/`unknown` 禁止自动重试/重放。

---

## 7. `commandId` 幂等

- **适用方法**：`session.start`、`session.stop`、`media.start`、`media.stop`、`actions.cancel`、`control.pause`、`control.stop` 必须带 `commandId`（非空字符串，1..128 字符，同一作用域唯一）。`media.state`、`session.state`、`observe`、`ping`、`actions.append`、`actions.finish` 不使用 `commandId`；出现该字段按未知字段 `protocol/invalid_params`。`actions.append` 靠 `(streamId, appendSeq, delta)`，`actions.finish` 靠 `(streamId, finalAppendSeq)` 幂等。
- **规范化请求摘要**：先按 schema 校验并物化默认值/归一化（如 `scope.options` 缺省或空对象统一归一为 `{}`、字符串 NFC、整数规范化），然后排除 `commandId` 自身，对 `{"method":"<方法名>","params":<规范化参数>}` 按 §8.3 的 canonical JSON 规则计算 SHA-256 摘要。摘要只覆盖方法与规范化参数；session 域缓存键为 `(sessionId, epoch, commandId)`。
- **查找顺序与缓存**：schema 校验失败不进入缓存。查找命中时：摘要不同 → `session/command_conflict`（即使原命令仍在途或已完成）；摘要相同且终态结果已存 → 返回首次结果（成功结果或终态错误响应原样重放）；摘要相同且仍在途 → 立即返回 `session/command_in_flight`（`retryable:true`，v0.1 不阻塞等待，客户端稍后同 ID 重试）。`session/command_in_flight` 不入终态缓存；其余终态成功与领域错误均缓存，客户端换参数/换目标须使用新 `commandId`。
- **`session.start` 特例**：作用域为当前 controller 连接/session 生命周期。活动 session 存在时，同 `commandId` 同摘要返回首次 `session.start` 结果；同 ID 异摘要 → `session/command_conflict`；新 `commandId` → `session/already_active`。session 结束后连接关闭，旧缓存随连接销毁。
- **保留与终态 tombstone**：缓存至少保留到 session 结束，只存内存，不落盘。`session.stop` 成功后，保留该 stop 命令的 `(commandId, digest, 终态结果)` 作为 tombstone 至连接关闭；重复同 ID 同摘要的 `session.stop` 返回缓存终态结果，同 ID 异摘要返回 `session/command_conflict`；其余旧命令一律 `session/ended`，不重新执行。

---

## 8. 安全、采集授权与确认摘要

### 8.1 采集授权与确认绑定

- `CaptureGrant` 仅存 Core 内存：`{sessionId, epoch, scope:{kind:"primaryMonitor"}}`，只能由 `ui` 管道 `ui.decision(allow)` 对匹配 `requestId/sessionId/epoch/scope` 的待决 `ui.captureConsent` 写入；拒绝/取消/超时/断开不写。session 结束/断连立即清除；`media.stop` 不撤销同 session grant。客户端/模型/renderer 不接触 grant、token 或 `ui.decision`。
- 受保护目标确认挑战记录仅存内存：`{consentId, nonce, requestId, actionId, actionDigest, summary, target, impactPreview, expiresAt, consumed:false}`。`consentId` 与 `nonce` 分别由 CSPRNG 生成至少 128-bit（随机、不可预测、一次性）；TTL 固定 60s（`expiresAt = 创建时刻 + 60s`）；`nonce` 不离开 Core（不出现在 `ui.confirm`/`notifications/consent.required`/日志）；消费一次即删除。`ui.decision` 只以 `requestId` 匹配挑战；重放、重复、跨 session/epoch、过期均失败为 `safety/consent_stale`。
- 确认流程：命中 `protectedTargets` → 暂停派发并进入 `awaiting_consent` → 发 `ui.confirm` 与提示性 `notifications/consent.required` → `ui.decision(allow)` 后、真正调用输入后端前，重新解析目标/身份/焦点/几何并重算 `actionDigest`；一致才消费批准并派发一次。任何变化 → `safety/consent_stale`，不执行且取消 stream 后续并暂停；`deny` → `safety/consent_denied`；`cancel` → `safety/consent_cancelled`；超时 → `safety/consent_stale`；UI 不可用 → `safety/consent_unavailable`。`safety/protected_target` 保留给受保护目标被确定性拒绝（非确认路径）时使用；正常 `protectedTargets` 命中不得绕过确认或降级为 allow。

### 8.2 两层绑定

1. **挑战层**：`consentId + nonce + actionDigest + TTL(60s) + 一次性消费 + sessionId/epoch` 绑定；批准只对当前 session/epoch 有效，重放/跨 session/epoch 失败。
2. **动作摘要层**：`actionDigest` 绑定具体规范化动作与观察上下文；执行前重算，任何目标相关变化使批准失效。两层缺一不可：仅匹配 `consentId` 不足以执行，摘要变化必须重新确认。

### 8.3 `actionDigest`、canonical JSON 与 HMAC

- **输入对象**（恰好这些字段，按字段名规范化为 JSON 对象；`normalizedParams` 含物化默认值；`normalizedTarget` 为 §6.2 规范化 target；`targetIdentity` 为服务端从快照解析的目标身份）：`sessionId, epoch, snapshotId, observationRevision, geometryRevision, actionSeq, actionId, type, normalizedTarget, normalizedParams, targetIdentity`。
- **排除字段**：`sessionRevision`、`consentId`、`nonce`、`expiresAt`、`createdAt`、`summary`、`impactPreview`、任何纯展示/时间/随机字段、请求 `commandId`。`targetIdentity` 形状：element 为 `{kind:"element", windowId, pid, windowBounds, element:{index, runtimeId, controlType, automationId, nameDigest, frame, windowHandle?}}`；windowPoint 为 `{kind:"windowPoint", windowId, pid, windowBounds}`（不包含客户端自报数据）。
- **canonical JSON 规则**：UTF-8 无 BOM；对象键按 UTF-8 字节字典序升序；无多余空白；字符串先做 Unicode NFC，再只转义 `"`、`\` 与 C0 控制字符（`\b\f\n\r\t` 用短转义，其余 `\u00xx` 小写），非 ASCII 直接输出 UTF-8，不转义 `/`、`<`、`>`、`&`、U+2028/U+2029；不得有孤立 surrogate。数值仅允许安全范围内的整数，十进制无前导零/加号/指数，`-0` 归一为 `0`；布尔为 `true`/`false`；`null` 仅在 schema 值显式为 null 时输出，缺失的可选字段不输出；数组保持顺序。
- **敏感参数与 HMAC**：即使 `type_text.text`/`set_value.value` 已通过 canonical JSON 进入摘要输入，也不得对裸值直接做无密钥 SHA-256。Runtime 在进程启动时用 CSPRNG 生成 32 字节临时 `digestKey`，只存进程内存、不落盘、不写日志/诊断/DB、不导出。`actionDigest = "hmac-sha256:" + lowercaseHex(HMAC-SHA256(digestKey, UTF8(canonicalJSONBytes)))`；每次确认/执行前重校验用同一进程 key 重算。日志/错误/journal 只允许记录动作类型、长度/脱敏摘要，不得记录正文或 canonical 字节。进程重启后旧 key 失效（session 已结束，旧批准无效）。
- **共享向量**（测试向量使用固定测试 key，**禁止**用于生产；生产 key 必须每次进程启动随机）：测试 key `hex 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f`。V1（click）canonical 字节：
  `{"actionId":"st_ab12:0","actionSeq":0,"epoch":3,"geometryRevision":9,"normalizedParams":{"button":"left","clickCount":1,"method":"auto"},"normalizedTarget":{"elementIndex":2,"kind":"element","snapshotId":"snap_7"},"observationRevision":42,"sessionId":"ses_0123456789abcdef","snapshotId":"snap_7","targetIdentity":{"element":{"automationId":"submit","controlType":"ControlType.Button","frame":{"height":32,"width":80,"x":10,"y":20},"index":2,"nameDigest":"sha256:155f816c0407310c0dab222493370773e045ee7fe04e6c9a951b07f495531264","runtimeId":["42","7"]},"kind":"element","pid":4242,"windowBounds":{"height":600,"width":800,"x":0,"y":0},"windowId":100},"type":"click"}`
  → 665 字节；SHA-256 `a4e4ba70c18aaabcbc5590e228b9f87043ed628dbf09b935d1f935d967ce24e9`；HMAC-SHA256(testKey, bytes) `c22f103f38712021ff4dec70752b2c6b003307cf81390377a3fdc15a4c61a6a3`。V2（`type_text`，原始 `text` 为分解形式 `"e\u0301 你好 😀\n"`，NFC 后为 `"é 你好 😀\n"`；证明 NFC、emoji 与换行转义；敏感正文只经临时 key HMAC）canonical 字节：
  `{"actionId":"st_ab12:1","actionSeq":1,"epoch":3,"geometryRevision":9,"normalizedParams":{"method":"auto","text":"é 你好 😀\n"},"normalizedTarget":{"elementIndex":4,"kind":"element","snapshotId":"snap_7"},"observationRevision":42,"sessionId":"ses_0123456789abcdef","snapshotId":"snap_7","targetIdentity":{"element":{"automationId":"editor","controlType":"ControlType.Edit","frame":{"height":24,"width":300,"x":10,"y":80},"index":4,"nameDigest":"sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","runtimeId":["42","9"]},"kind":"element","pid":4242,"windowBounds":{"height":600,"width":800,"x":0,"y":0},"windowId":100},"type":"type_text"}`
  → 663 字节；SHA-256 `498ea70e6e51f095587863418c47879ae8cbf468112e2517a3b4bda27aacf7f7`；HMAC-SHA256(testKey, bytes) `6775cd771606a86963847f997ef83c0ddd34489e2886dad8a3f421349591b2d5`。注意序列化结果中换行为两个字符 `\n`，不是实际换行。

---

## 9. 错误码与错误形状

JSON-RPC 错误固定形状：`{"jsonrpc":"2.0","id":<id|null>,"error":{"code":<int>,"message":"<可本地化文案>","data":{"ocuCode":"<namespace/code>","retryable":<bool>,"outcome?":"not_started|delivered|partial|unknown","details?":{...}}}}`。`code` 映射：`-32700` 解析/编码错误；`-32600` 非法请求/超限；`-32601` 未支持方法；`-32602` 参数/行内容错误；`-32000` 其余域错误；`-32603` 内部错误（不泄露敏感值）。`retryable` 仅表示“条件变化后可用新命令/同 commandId 重试”，**绝不是自动重试或重放许可**；`outcome` 在能判断副作用结论时给出（动作结果通知使用 `delivery`）。`details` 必须是脱敏结构，不含 `type_text`/`set_value` 正文、token、nonce。

| `ocuCode` | code | `retryable` 默认 | 触发/语义 |
| --- | --- | --- | --- |
| `protocol/invalid_params` | -32602 | false | 参数/动作行 schema 错误、未知字段、类型/范围错、行 JSON 语法、非 global 非法 method。 |
| `protocol/message_too_large` | -32600 | false | 单条控制消息、流内单行/缓冲或观察响应超过上限；不截断。 |
| `protocol/invalid_frame` | -32700 | false | 非 UTF-8/非单 JSON 对象/坏转义/孤立 surrogate/未转义控制字符/坏行帧。 |
| `protocol/unsupported_method` | -32601 | false | 未知方法、角色越权、v0.1 实时通道的 `tools/list`/`tools/call`。 |
| `protocol/unsupported_version` | -32000 | false | profile `specVersion` 不支持或版本协商失败。 |
| `protocol/not_initialized` | -32000 | false | 未成功协商 profile 就调用实时方法。 |
| `session/already_active` | -32000 | false | 已有活动 session/未关闭 PeerConnection 时再次 start/createOffer。 |
| `session/invalid_state` | -32000 | false | 方法在当前 phase/media/execution 不允许（见 §10）。 |
| `session/ended` | -32000 | false | session 已结束但连接仍可应答时的旧命令。 |
| `session/command_conflict` | -32000 | false | 同 `commandId` 不同规范化请求摘要。 |
| `session/command_in_flight` | -32000 | true | 同 `commandId` 同摘要仍在执行；稍后重试取缓存结果。 |
| `session/backpressure` | -32000 | true | 控制发送缓冲/流队列高水位；`details.retrySameSeq` 指定同号重试。 |
| `media/unsupported_scope` | -32000 | false | `media.start.scope.kind != "primaryMonitor"`。 |
| `media/unavailable` | -32000 | false | 平台/交互桌面/WGC/编码器不可用或能力未实现。 |
| `media/denied` | -32000 | false/见注 | 采集授权被拒绝/取消/超时/UI 不可用；`details.reason`；超时/UI 不可用可 `retryable:true`。 |
| `media/capture_lost` | -32000 | true | 采集中断（锁屏/UAC/安全桌面/主屏丢失/helper 断）；记 `media=degraded`。 |
| `action/invalid_stream` | -32000 | false | 未知/冲突/已终止流、非 open 流 append/finish、残留半行。 |
| `action/stream_gap` | -32000 | false | `appendSeq` 缺口、finish 超过已接受序号、违反背压锁存发更高序号。 |
| `action/stream_conflict` | -32000 | false | 同 `appendSeq` 不同 delta、finish 参数冲突（v0.1 必要补充）。 |
| `action/invalid_utf8` | -32602 | false | `delta` 含非法 Unicode 标量/孤立 surrogate/拆开的代理对。 |
| `action/stale_target` | -32000 | false | 目标窗口/元素身份/几何/焦点变化或索引越界。 |
| `action/snapshot_expired` | -32000 | false | `snapshotId` 未知、旧 epoch、被新观察取代或淘汰。 |
| `action/target_not_found` | -32000 | false | 目标窗口不存在（含 `observe` 前台/指定窗口不存在）。 |
| `safety/protected_target` | -32000 | false | 受保护目标被安全门确定性拒绝（非确认路径）；正常 confirm 走 consent.*。 |
| `safety/consent_stale` | -32000 | false | 确认/采集 request 过期、未知、重复、跨 session/epoch，或批准后目标/摘要变化。 |
| `safety/consent_denied` | -32000 | false | 用户在确认对话框拒绝；动作 `denied/not_started`。 |
| `safety/consent_cancelled` | -32000 | false | 用户/UI 取消确认对话框。 |
| `safety/consent_unavailable` | -32000 | false | 无可用 ui 管道/原生确认 UI 或确认无法建立。 |
| `safety/global_input_disabled` | -32000 | false | 任意 global 方法/参数；动作 `denied/not_started`；实时模式全局禁用。 |
| `helper/unavailable` | -32000 | true | helper 缺失/未启动/崩溃/管道断开；不伪造画面。 |
| `helper/version_mismatch` | -32000 | false | helper 版本/协议不匹配；要求同包升级两侧。 |

（`protocol/invalid_frame`、`protocol/unsupported_method`、`protocol/unsupported_version`、`protocol/not_initialized`、`action/stream_conflict` 为 12 §4.2 最小集之外的必要补充；不新增 `overlay/*`、`input/*`、`state/*` 错误。）

---

## 10. 方法 × 状态权限矩阵

进入 session 前（`idle`）只允许 `initialize`、`ping`、`session.start` 与客户端通知；其他方法返回 `session/invalid_state`。`ended` 后若连接尚未关闭，除 `ping`、精确匹配的 stop tombstone 与 `session/ended` 外均拒绝。`notifications/cancelled` 在任意阶段（含 session 前）静默处理，不产生响应。`媒体` 条件指 `media` 状态；`拒绝: invalid_state/ended` 表示返回对应 `session/*` 错误。

| 方法 | attached | streaming | acting | awaiting_consent | paused | ended |
| --- | --- | --- | --- | --- | --- | --- |
| `initialize` | 拒 invalid_state | 拒 invalid_state | 拒 invalid_state | 拒 invalid_state | 拒 invalid_state | 拒 invalid_state/关闭 |
| `ping` | 允许 | 允许 | 允许 | 允许 | 允许 | 允许（若连接仍开） |
| `session.start` | `already_active` | `already_active` | `already_active` | `already_active` | `already_active` | `session/ended` |
| `session.state` | 允许 | 允许 | 允许 | 允许 | 允许 | `session/ended` |
| `session.stop` | 允许 | 允许 | 允许（边界取消） | 允许（取消挑战） | 允许 | `session/ended`（tombstone 例外） |
| `media.start` | 允许* | 拒 invalid_state | 允许* | 拒 invalid_state | 允许* | `session/ended` |
| `media.stop` | 允许 | 允许 | 允许 | 允许 | 允许 | `session/ended` |
| `media.state` | 允许 | 允许 | 允许 | 允许 | 允许 | `session/ended` |
| `observe` | 允许 | 允许 | 允许 | 允许（推进版本将使待确认快照过期） | 允许 | `session/ended` |
| `actions.append` | 允许 | 允许 | 允许 | 允许（入队不派发） | 拒 invalid_state | `session/ended` |
| `actions.finish` | 允许 | 允许 | 允许 | 允许 | 拒 invalid_state | `session/ended` |
| `actions.cancel` | 允许 | 允许 | 允许（边界中断） | 允许（取消挑战） | 允许 | `session/ended` |
| `control.pause` | 允许 | 允许 | 允许（边界中断） | 允许（取消挑战） | 拒 invalid_state | `session/ended` |
| `control.stop` | 允许 | 允许 | 允许（边界中断） | 允许（取消挑战） | 允许 | `session/ended` |
| `tools/list`、`tools/call` | 拒 `protocol/unsupported_method` | 同左 | 同左 | 同左 | 同左 | 同左（通道关闭前） |

`*` `media.start` 仅当 `media ∈ {stopped, degraded}` 时允许；`media=starting/streaming` 时返回 `session/invalid_state`。`media.stop` 已停止时成功 no-op；`control.stop` 在 paused 下可更新/保持 `pauseReason="stop"` 并返回状态。所有允许的方法仍须通过各自参数/能力/安全校验（例如 `media/unsupported_scope`、`media/denied`、`action/stale_target`、`safety/global_input_disabled`）；上表只决定状态门禁。

---

## 11. 明确不支持、评审映射与 MVP 门槛

**MVP/v0.1 明确不支持**（客户端不得依赖）：重连/`recovering`/`session.resume`/`control.resume`；多 session/多 controller/stdio bridge/diagnostic 角色/浏览器直连管道；`ocu.events`、`ocu.blob`、媒体或截图 base64、实时 `tools/list`/`tools/call`；`notifications/action.progress`；窗口/桌面/多显示器/音频采集及 scope 选项；`overlay.*`/`cursor.*`/覆盖层/标注；物理输入监控、接管、held input、释放 guardian、全局热键/停止浮层；global 输入、app launch/focus 动作、`elementPath`/`focused`/`app`/`desktopPoint` 目标；多 stream 抢占、非 duration 的 wait 条件；Windows Hello、helper 确认面板、policy hook、广谱关键词规则；SQLite/journal/checkpoint/resources/DPAPI/诊断完整版。

| 11 评审项 | 本文落点 |
| --- | --- |
| P0-1、P0-6、N1、N12 | §4.1 状态/版本拆分与无恢复、§10 权限矩阵、§2.2/§4 断连结束 |
| P0-2、P1-11、P1-12 | §2.1–2.2 `connectionId` vs `sessionId`、唯一 controller/ui 管道、Electron main 持 token/管道的信任边界 |
| P0-3、P0-5 | §8.1 无物理接管、awaiting_consent 媒体保持、pipe-only UI 决策、grant 仅内存 |
| P0-4、P1-7、N11 | §6.1 delta Unicode/appendSeq/actionSeq/actionId/finish/背压、§7 commandId 与 stop tombstone |
| P1-8、N4、N7 | §2.1 控制消息上限与候选策略、§6.1 线性化/背压锁存 |
| P1-9、P1-10 | §1/§4/§11 排除 overlay/cursor/窗口/多屏，主显示器固定参数 |
| P1-13、P1-14、P1-15、P1-16、P1-17 | §6.2/§8/§9 最小安全规则、global 禁用、内存挑战、delivery 矩阵、lowerCamelCase 命名 |
| P1-18、N6 | §5.1 无图片 observe/snapshotId/版本、§3.3 无实时 tools/blob |
| N2、N3、N5 | §6.4 两层取消、§6.5 delivery=unknown 保守映射、§8.3 canonical/HMAC |
| N8、N9 | §2.2/§8.1 Electron main 原生对话框与指示；无 held/global；helper 仅媒体 |
| N10 | §6.3 `frame.meta` 低频关键元数据，不承诺逐帧强关联 |
| N13 | §12 与 12 §7 门槛及共享测试向量 |

**与 12 §6/§7 门槛的对应**：M0（协议 schema/向量、electron/main 管道握手、未协商 initialize 与旧工具输出不变）；M1（`media.*` 主屏 WGC/MF H264、采集授权拒绝/超时/关闭不采集、无媒体落盘）；M2（`observe`/snapshotId、流式 click/type_text/set_value/press_key/scroll/wait、Unicode/缺口/半行/背压/取消/写动作 unknown/global 拒绝）；M3（受保护目标确认、TTL/一次性/stale、digest 向量一致、伪造批准无效、renderer 无 token/pipe）；M4（能力/limitations、旧路径回归与 12 §7.1 全项验收）。任何门槛失败必须按 12 降级为 `unavailable`/`degraded` 或阻断发布，不得以隐式扩展绕过本规范。

---

## 12. 实现与测试向量接口约定

- **共享向量位置**：建议 Go/TS 共用 JSON 向量放在仓库相对路径 `apps/OpenComputerUseWindows/testdata/realtime/`（本任务只定义约定，不创建文件）；Go 的 `internal/protocol`、`internal/session`、`internal/actions`、`internal/safety` 单测与 Electron/Node 测试必须读取同一批文件（按仓库根解析，不复制第二份）。测试脚本/桌面 fixture 可放 `scripts/tests/realtime/`。
- 每个向量文件为 `{version:"0.1", cases:[{id, kind, input, expected}]}`；`expected` 只断言协议层确定性结果（错误 `ocuCode`/JSON-RPC code、结果字段、通知序列、canonical 字节/digest、sessionRevision 变化），时间/随机 ID 用占位符；canonical/HMAC 用例使用 §8.3 固定测试 key 并另加“生产 key 不落盘/不日志”检查。
- 必须覆盖的向量族：① Unicode：CJK/emoji 跨任意 append 边界、JSON 内合法代理对转义、孤立 surrogate/非法 UTF-8/未转义控制字符拒绝、NFC 向量 V1/V2；② 流：重复同号幂等、同号异内容/缺口/背压同号重试/停流、半行 finish、finish 幂等与冲突、`actions` 单行超限；③ 取消：排队/解析/待确认/执行中四时点、`notifications/cancelled` 对 append/media 的响应抑制且不改队列、`control.stop` 不结束 session；④ 幂等：commandId 同摘要缓存、不同摘要 conflict、在途 in_flight、终态错误缓存、stop tombstone、`session.start` 已有活动 session；⑤ 安全：目标过期/变化、批准一次/重放/stale、sessionRevision 无关变化不失效、digest 拒绝篡改、global 各种写法拒绝、采集授权拒绝/取消/超时/迟到响应；⑥ 协议：控制消息上限边界（65536 与 SDP 较小值）、未协商 initialize 拒绝、旧 stdio initialize/tools 输出黄金样本不变、主状态权限矩阵逐格用例。
- 实现必须在同一提交中保持本文、共享向量、能力报告、Electron/Go 类型定义与 Go/TS 端 canonical 实现一致；任何字段/错误码变更先更新版本与 ADR，不得静默偏离。
