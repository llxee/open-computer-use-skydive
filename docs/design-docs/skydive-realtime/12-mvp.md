# MVP：Windows 本地全双工纵切片（开发者预览）

> 状态：2026-12-15 MVP 设计基线，尚未实现。上游长期设计见 [`README.md`](README.md) 与 `01`–`10`，评审与修订依据见 [`11-design-review.md`](11-design-review.md)。本文件定义**第一个可交付纵切片**，冻结入口、范围、验收与不做项；`13` 是本 MVP 范围内协议字段/方法/错误的规范性文本。若 `13` 与本文件的范围或验收发生实质冲突，以本文件为准并回改 `13`；涉及协议细节时先按 `13` 实现。执行步骤见 [`../../exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md)，阻断 spike 见 [`spikes/README.md`](spikes/README.md)。`11` 记录评审依据，`01`–`10` 是长期设计；任何后置能力不得因旧文记载而纳入 MVP。
>
> 一句话目标：**单用户、单 Windows 交互桌面、单 runtime、单 session、无重连**下，Electron 参考宿主经本地命名管道信令，经 WebRTC 收到 Pion 发来的主显示器连续 H.264 视频；通过 `ocu.control` 调 `observe` 拿带 `snapshotId` 的 UIA 结构化观察，提交单 stream 动作，由 Go runtime 复用现有 PowerShell UIA/posted 后端执行并回报结果；对本地配置 `protectedTargets` 命中动作弹 Electron main 原生确认对话框；采集前弹原生采集授权对话框；全程可停止并清理、无媒体落盘。
>
> 2026-12-19 增量需求（最小 Agent 后端、成本控制、图片优先感知/图像缓冲、状态卡片）与全量需求优先级（Major/High/Medium/Low）见 [`14-requirements-priorities.md`](14-requirements-priorities.md)。这些新需求属于本 MVP 之后的迭代，不改变本文件冻结的 MVP 范围与验收，也不修改 `13` v0.1 协议；其中图片优先感知为 Major，需先完成框架/协议/安全设计。

---

## 1. 为什么是这些范围

- 它是“**视频持续观察 + 流式动作 + 本地确认**”的最小闭环，能提前证伪最大的技术与安全风险：Pion/Electron 本机互通、WGC/MF 采集编码、观察快照身份、流式取消语义、可信确认 UI。
- 它**不追求**完整 Skydive 体验：光标运动/标注、物理接管、覆盖层、多屏/窗口采集、重连恢复、音频、持久化都后置；这些模块的设计保留在 `01`–`10`，但实现以 `12` 为准。
- 旧 `open-computer-use mcp`、`call`、`snapshot`、`doctor` 与 JS REPL 默认行为必须字节级不回归；MVP 新能力只存在于新入口、新目录与新协议协商后。

---

## 2. 范围

### 2.1 MVP 纳入

| 层 | 纳入内容 |
| --- | --- |
| 进程/运行时 | 同一 Go 可执行文件新增 `runtime serve`（单实例互斥体、endpoint.json、按需启动）；side-by-side `ocu-native-helper.exe`（仅媒体+health/version/capabilities）；不建 Windows 服务、默认不自启 |
| 信令/传输 | Go 无依赖命名管道握手（token/DACL/hello）；`webrtc.createOffer` 返回 `connectionId` + `answerSdp`；`webrtc.ice`/`webrtc.close` 带 `connectionId`；禁用 STUN/TURN，候选集合由 S1 冻结并验证无外部流量；Pion PeerConnection；**仅一个可靠有序 `ocu.control` DataChannel + 一路 H.264 视频轨**；无 `ocu.events`/`ocu.blob` |
| 协议 | `io.opencomputeruse/realtime/v1`（MVP 为其中最小子集，未实现字段/方法明确 `unavailable`）；`initialize` 协商；`session.start/state/stop`；`media.start/stop/state`；`observe`；`actions.append/finish/cancel`；`control.pause/stop`；请求级 `notifications/cancelled`；server→client 确认仅走 Electron main 原生对话框（经认证 pipe 决策通道）；通知 `session.state`、`action.accepted/result`、`frame.meta`（控制通道低频/关键字段）、`consent.required`（提示，不可批准）、`turn-ended` |
| 观察 | 新增 `observe {windowId?, maxElements?, textLimit?}`，返回紧凑结构化数据：`snapshotId`、`observationRevision`、`geometryRevision`、`sessionId`、`epoch`、`windowId`、`pid`、`windowBounds`、`elements[{index, runtimeId, controlType, automationId, nameDigest, frame, windowHandle?}]`、`focusedSummary?`、`selectedText?`、`treeTruncated?`；无图片；响应有字节上限；旧工具输出/文案/schema 不变 |
| 动作流 | 每 session 单活动 stream；`delta` 为合法 Unicode JSON 字符串，按行缓冲解析 NDJSON；`appendSeq` 从 0 连续，重复同摘要幂等、同号异内容/缺口停流；`actionSeq` 从 0 连续，`actionId=<streamId>:<actionSeq>`；`finish` 校验行边界/无残留；单调度器单执行器 |
| 动作集 | `click`（`snapshotId + elementIndex` 或 `snapshotId + windowPoint`；强制 `snapshotId`）、`type_text`、`press_key`（仅 `auto`）、`set_value`、`scroll`（element）、可选 `wait(duration)`；后端先复用现有 `prewarmedBridge` + `runtime.ps1`；动作后不强制等待完整快照刷新（PS 增加 skip-post-snapshot 开关，legacy 默认不变） |
| 取消/结果 | `actions.cancel`（动作级）与 `notifications/cancelled`（请求级）分离；排队取消永不执行；执行中在安全步骤边界结束后不执行后续；结果 `{actionId, type, status, delivery, observationRevision?, error?}`；写动作的 PS 错误/超时/坏 JSON 保守映射 `delivery=unknown`，预检/安全拒绝 `not_started`；绝不自动重放 |
| 媒体 | 仅主显示器 WGC 采集；D3D11→Media Foundation H.264（硬件优先，软件可选且能力明确）；固定 `fpsMax=30`、长边 ≤1920、码率 4–6 Mbps、GOP 2s、无 B 帧、启动/PLI 请求 IDR；`media.start/stop/state`；采集授权由 **Electron main 原生模态对话框** 经认证 pipe 决策通道批准，Core 内存 `CaptureGrant` 绑定 `sessionId+epoch+primary monitor`；Electron main 显示可见采集指示（托盘/窗口）；默认无媒体落盘；锁屏/UAC/安全桌面/主屏丢失/helper 断开时停采集并报告原因 |
| 安全 | 保留现有 PS 不变量（UIPI/高完整性、目标存在/前台/几何/响应性、密码字段保护、写入读回验证）；Core 新增 `snapshotId`/`observationRevision`/`geometryRevision`/epoch/目标身份/窗口几何变更检查；安全门仅做确定性不变量 deny + 本地配置 `protectedTargets`（精确进程/窗口/标题）命中确认（以及可选 Shift+Delete 组合确认）；确认弹窗由 Electron main 原生对话框承担；一次性内存挑战 + TTL 60s + 修订版 canonical digest（见 §4）；模型参数中的任何 `approved`/token/consentId 自报字段无效；实时模式禁用全部 global 输入 |
| 客户端/参考宿主 | 新建 `clients/electron/`（vanilla ESM/JS，无 React/Vite/TS 构建链）：main 读取 endpoint.json/token、连命名管道、转发信令、托管原生采集授权/确认对话框、托盘/采集指示；preload 仅 `contextBridge` 白名单；renderer 仅原生 `RTCPeerConnection`/DataChannel/`<video>`/UI，开启 contextIsolation/CSP、禁用 Node 集成与任意导航；不发布到 npm 主包 |
| CLI/构建 | 最小 `ocu runtime start/status/stop` 或 Go dev 启动方式；`ocu capabilities --json` 增加真实最小能力（未实现项 unavailable）；保留现有 Go 构建脚本，新增最小 PowerShell+CMake helper 构建脚本输出到 `dist/windows/amd64/`；现有 WPF fixture 扩展实时用例 |

### 2.2 MVP 明确不做（后置）

- 采集范围：`window`/`desktop` 采集、DXGI Desktop Duplication、多显示器、混合 DPI 多屏、HDR→SDR、系统光标合成、隐私指示器放 helper（MVP 放 Electron main）。
- 媒体进阶：ABR、编码器热切换、完整环形缓冲、音频/WASAPI/Opus、HEVC、逐帧 FrameMeta↔RTP 强关联承诺。
- 覆盖层/输入：`overlay.cursor`/`overlay.annotate`/标注画布/窗口锚定/停止浮层/helper chrome 确认面板/Windows Hello/DirectComposition；物理输入监控、Raw Input/低级钩子、接管、双 Esc、全局热键、`held input` 租约与释放 guardian。**实时模式下所有 `global` 输入方法/参数被拒绝，且启动 helper/PS 子进程时剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`**（外层即使设置也不生效）；兼容模式保持原样。
- 会话恢复/存储：重连、`recovering` 宽限、`session.resume`、`control.resume`、checkpoint 恢复；SQLite/journal 持久化/resources/notes/tasks/DPAPI/diagnostics 完整版/配置管理/`mcp --via-runtime`/只读诊断连接。
- 协议/客户端：`ocu.events`、`ocu.blob`、实时 `tools/call` 与截图 base64、`elementPath`/focused/app/desktopPoint 目标、多 stream 抢占、`wait` 的 UIA/画面稳定条件；TS SDK 构建链、Node 原生媒体 provider、stdio bridge、REPL 实时改造/取消与 server-request 修正（可另立小任务）、插件默认行为修改。
- 交付：MSI/安装器、代码签名、SmartScreen、SBOM、x64+arm64 同时发布、自启动、macOS/Linux 实时功能。
- 自动化/安全：宿主 policy hook、Windows Hello、helper 本地面板、广谱关键词安全规则（external_send/payment/CAPTCHA 等）。

---

## 3. 架构与信任边界

```text
┌──────────────────────────── Electron 参考宿主 ────────────────────────────┐
│ main (Node 完整权限，可信 UI)                                              │
│   读 endpoint.json/token → 认证命名管道（信令 + 决策通道）                 │
│   原生采集授权对话框 / 原生确认对话框 / 托盘或窗口采集指示                 │
│   preload: contextBridge 白名单（只转发信令消息/事件，不暴露 token/pipe）   │
│ renderer (无 Node/无 token): RTCPeerConnection + ocu.control + <video> + UI │
└───────────────┬──────────────────────────────────────┬────────────────────┘
                │ 命名管道（token/DACL/hello）          │ WebRTC（本地，Pion↔Chromium）
                ▼                                      ▼
┌──────────────────────────── open-computer-use.exe runtime serve ─────────────────────────────┐
│ 单实例互斥体 / endpoint.json（当前用户 ACL） / 命名管道服务端 / 信令 offer-answer-ICE          │
│ SessionCore（单 session 子集）：session/state、observe+snapshotId、单 stream 队列+单执行器、     │
│   SecurityGate（最小规则）、ConsentBroker（内存一次性挑战）、CaptureBroker（内存 grant）、       │
│   Pion PeerConnection（ocu.control + H.264 RTP）、helper client、内存事件日志（stderr JSON）    │
│ 复用现有 prewarmedBridge + runtime.ps1（仅非 global UIA/posted 动作；剥离 global env）          │
└───────────────────────────────────────┬──────────────────────────────────────────────────────┘
                                        │ helper 命名管道（control + media，token/ACL）
                                        ▼
┌──────────────────────────── ocu-native-helper.exe (C++20, 仅媒体 MVP) ────────────────────────┐
│ WGC 主显示器采集 → D3D11 合成/缩放 → Media Foundation H.264 编码（硬优先/软可选）               │
│ control pipe: hello/version/capabilities/health.ping/capture.start|capture.stop/feedback      │
│ media pipe: 定长帧头 + Annex-B AU（无 B 帧、关键帧标记、pts、延迟、尺寸）                        │
│ 不采集直到 capture.start；无网络；不接业务/安全/状态机；Job Object 由 runtime 管理               │
└────────────────────────────────────────────────────────────────────────────────────────────────┘
```

**信任边界规则**

1. **Electron renderer 不可信用于批准**：采集授权、受保护目标确认只由 main 通过独立认证 pipe 决策通道回应；renderer 即使被网页/DOM 篡改也不能自动确认或伪造批准；模型/工具参数里的 `approved`/`consentId`/token 字段一律忽略并在安全门视为无效。
2. **命名管道**：`%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json` 仅当前用户 ACL，含管道名/协议版本/高熵 token/runtime PID；管道 DACL 仅当前用户+SYSTEM；首帧 `hello {token, role, clientName, protocolVersion}` 恒定时间校验；角色限定：`controller`（Electron 主控制器，唯一）、`ui`（仅决策/授权应答，MVP main 可同时持 controller+ui，但用独立消息类型与校验）、拒绝重复 controller。MVP 不提供 stdio-bridge/diagnostic 角色。
3. **Electron 安全基线**：`contextIsolation: true`、`nodeIntegration: false`、`sandbox` 按 Electron 可行性开启、严格 CSP、禁止 `will-navigate`/新窗口；main 与 preload 白名单通道仅包含必要的信令/状态；token 与 pipe 路径只在 main。
4. **实时子进程隔离**：`runtime serve` 启动 PS bridge 时移除 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`（同时 Core 校验层拒绝任何 global 请求）；兼容模式不启动 helper、不采集、不安装钩子。

---

## 4. v0.1 最小协议（MVP 子集）

完整规范见 [`13-protocol-v0.1.md`](13-protocol-v0.1.md)（由 ADR-0007/ADR-P 采用），MVP 实现下列内容；JSON 字段 lowerCamelCase。控制消息上限取 SDP `a=max-message-size` 与 64 KiB 的最小值；超过预算的请求/响应明确拒绝（`protocol/message_too_large`），不截断，MVP 无 blob。

### 4.1 传输与信令

- `initialize`：客户端在 `params.capabilities.experimental["io.opencomputeruse/realtime/v1"]` 声明 profile；服务端返回标准 `protocolVersion/serverInfo/tools` + experimental 子集能力（`media.video.primaryMonitor`、`observe`、`actions.stream`、`safety.confirmation.hostDialog`、`capabilities.limitations[]`），未实现能力必须 `unavailable`。
- 管道握手：`hello {token, role:"controller"|"ui", clientName, protocolVersion}`。
- `webrtc.createOffer {offerSdp}` → `{connectionId, answerSdp, expiresAt}`；`webrtc.ice {connectionId, candidate}` 双向；`webrtc.close {connectionId}`；`runtime.state` 最小摘要。
- WebRTC：单个 `ocu.control` DataChannel（ordered/reliable JSON-RPC 2.0 行帧）+ 一路 H.264 视频轨（recvonly 客户端）；**无 STUN/TURN**；候选策略以满足 S1 结论为准（过滤非本机地址，抓包验证无外部流量）。连接断开即按 §5 结束 session，不实现重连。

### 4.2 方法/通知

| 方法 | MVP 参数/结果要点 |
| --- | --- |
| `session.start {commandId}` | 新建 session，返回 `{sessionId, epoch, sessionRevision, phase, capabilities}`；单 session，已有活动 session 返回 `session/already_active` |
| `session.state {}` | 返回 `{sessionId, epoch, sessionRevision, phase, media, execution, control, capabilities}`；MVP phase 为 `idle/attached/streaming/acting/awaiting_consent/paused/ended` |
| `session.stop {commandId, reason?}` | 停采集→清理挑战→结束 session；后续旧命令返回 `session/ended` |
| `media.start {commandId, scope:{kind:"primaryMonitor", options?}}` | **不接受授权标识**；无本地 `CaptureGrant` 时向 main UI 通道发采集授权请求并等待（`media=starting`、`execution` 不变；这不是动作确认态）；拒绝/超时/关闭→`media/denied`；批准后启动 helper capture，显示指示；只接受 primaryMonitor，其他 scope `media/unsupported_scope` |
| `media.stop {commandId}` | 停采集、隐藏指示；返回 `media.state` |
| `media.state {}` | 返回 `{state, scope, captureBackend, encoder, requested/actual width/height/fps/bitrate, droppedFrames, lastError?}` |
| `observe {windowId?, maxElements?, textLimit?}` | 返回 §2.1 紧凑结构；`snapshotId=snap_<seq>`；分配 `observationRevision`（每次新观察单调递增）与 `geometryRevision`；无图片；超 `maxElements`/`textLimit` 截断并标 `treeTruncated`；字节超限拒绝 |
| `actions.append {streamId, appendSeq, delta}` | `delta` 合法 JSON Unicode 字符串；单活动 stream；`appendSeq` 从 0 连续；拼接按行解析，完整动作立即分配 `actionSeq`/`actionId` 并校验/入队；返回 `{acceptedAppendSeq, parsedCount, queueDepth}`；同号同 delta 幂等；同号异 delta、缺口、非法 UTF-8/行 JSON 错误停流且不执行后续；背压拒绝返回 `session/backpressure`，之后客户端不得发更高 appendSeq，须同号重试 |
| `actions.finish {streamId, finalAppendSeq}` | 断言行边界/无残留、appendSeq 无缺口；残留半行标流错误、不补执行；重复 finish 幂等，参数冲突拒绝 |
| `actions.cancel {commandId, streamId?, actionId?, reason?}` | 动作级取消：去掉未派发项并回报 `cancelled/not_started`；执行中执行到安全边界后停止、后续不执行、回报 `interrupted` + delivery；结果通知带 `releasedHeldInputs:[]`（MVP 无 held） |
| `control.pause {commandId, reason}` | 取消未开始队列、当前动作按边界结束、execution=paused；媒体可按配置保持（MVP 保留采集/推流，除非 reason=capture_lost） |
| `control.stop {commandId, reason}` | 取消动作流/队列，正在执行项在安全边界停止，进入 `paused(stop)`；不停止媒体、不结束 session、不杀 runtime。结束会话只能调用 `session.stop` |
| `notifications/action.accepted|result` | result：`{actionId, streamId, actionSeq, type, status, delivery, observationRevision?, error?:{ocuCode,retryable,message}}` |
| `notifications/frame.meta` | MVP 走 `ocu.control` 低频/关键字段（frameId、ptsUs、keyframe、geometry/scope/中断），不承诺逐帧高频关联；视频连续解码以 `<video>` 为准 |
| `notifications/session.state` | `{sessionId, epoch, sessionRevision, phase, media, execution, control, reason?}` |
| `notifications/consent.required` | 仅提示性事件（展示目的）；**不是批准通道** |
| `notifications/turn-ended` | 保持旧行为：取消未开始动作、清理动画/keep-alive；不结束 session |

**请求级取消**：`notifications/cancelled {requestId}` 沿用旧 `mcp_transport.go` 语义——排队请求直接移除且不回包；已派发请求执行完成（或超时）后丢弃响应、不重试、不改 stream 队列、不触发释放。与 `actions.cancel` 明确区分。

**错误码最小集**：`protocol/invalid_params`、`protocol/message_too_large`、`session/already_active`、`session/invalid_state`、`session/ended`、`session/command_conflict`、`session/command_in_flight`、`session/backpressure`、`media/unsupported_scope`、`media/unavailable`、`media/denied`、`media/capture_lost`、`action/invalid_stream`、`action/stream_gap`、`action/invalid_utf8`、`action/stale_target`、`action/snapshot_expired`、`action/target_not_found`、`safety/protected_target`、`safety/consent_stale`、`safety/consent_denied`、`safety/consent_cancelled`、`safety/consent_unavailable`、`helper/unavailable`、`helper/version_mismatch`。

### 4.3 状态简化

- 无 recovering/reconnect；WebRTC 断开、管道控制断开或 Electron 关闭→立即停采集、取消队列/挑战、结束 session（`ended`）。
- `awaiting_consent`：只表示受保护动作等待确认，不用于 `media.start` 的采集授权等待；动作确认期间媒体保持。Electron main 原生对话框是否会被主屏 WGC 捕获**尚未验证**，S2 必须以实际像素检查；若无法可靠排除，MVP 媒体/确认交互需先调整并回写本文件与 ADR-0002，不能预设对话框不入帧。`session.stop`/连接断开立即取消挑战；`control.stop` 取消动作并暂停执行。MVP 无物理输入监控/接管。
- `epoch` 只在 `session.start` 时生成；MVP 无 resume，因此不存在跨 epoch 恢复语义。

### 4.4 采集授权与确认（pipe-only 决策）

- **采集授权**：`media.start` 无 grant 时，Core 通过认证管道向角色 `ui` 发 `ui.captureConsent {requestId, sessionId, epoch, scope, message}`；Electron main 弹原生模态对话框（说明将采集主显示器、显示指示、可停止）；响应 `ui.decision {requestId, decision:"allow"|"deny"|"cancel"}` 经同一管道返回；Core 校验 requestId/未过期/角色后写内存 `CaptureGrant{sessionId, epoch, scope}`。拒绝/取消/超时→不采集。grant 不落盘、不经 renderer/模型。
- **受保护目标确认**：`SafetyGate` 规范化为 `protectedTargets` 精确匹配（进程名/窗口类/标题，配置本地只读）命中→创建内存挑战：高熵随机 `consentId` + 一次性 `nonce` + TTL 60s + `actionDigest`（覆盖 `sessionId, epoch, snapshotId, observationRevision, geometryRevision, actionSeq, actionId, type, normalizedTarget, normalizedParams, targetIdentity`；排除 `sessionRevision`、`nonce`、`expiresAt`、展示文案；敏感参数如 `type_text`/`set_value` 正文用 runtime 启动时生成、进程内不落盘的临时 HMAC key 处理或只记长度/省略值；canonical JSON 向量由 Go/TS 测试共用）。
- Core 经 `ui` 管道发 `ui.confirm {requestId, consentId, actionId, summary, target, impactPreview, expiresAt}`；main 原生对话框只有“允许一次/拒绝”；允许后才回传 decision；renderer 只收到 `notifications/consent.required`（无批准能力）。
- 执行前重新解析目标/身份/焦点/几何并重算 digest，任何变化→`safety/consent_stale` 不执行；批准一次性消费；拒绝/关闭/超时→`denied/not_started`，取消该 stream 后续并暂停。MVP 不实现 Windows Hello/policy hook/本地面板。
- MVP `protectedTargets` 是精确本地配置，不依赖启发式文本分类；Windows 目前没有现成的密码管理器 denylist，MVP 至少内置常见密码管理器进程/窗口的最小列表并在能力中如实说明。

---

## 5. 动作结果与失败语义

| 情况 | status | delivery | 后续 |
| --- | --- | --- | --- |
| Go/Safety/目标校验拒绝（未调用后端） | `denied` 或 `error` | `not_started` | 后续按规则（拒绝取消 stream）；不重试 |
| 队列未开始被 cancel/stop/断连 | `cancelled`（`control.stop`/`session.stop`）或 `cancelled`（cancel 请求） | `not_started` | 永不执行 |
| 正在确认被拒绝/超时/取消 | `denied`/`error` | `not_started` | 不执行该动作；按策略暂停/取消后续 |
| PS 明确成功并读回验证通过（如 set_value） | `ok` | `delivered` | 继续 |
| PS 返回 `ok:false`、超时、坏 JSON、连接失败（写动作） | `error` | `unknown`（保守） | 不自动重试；要求重新 observe |
| 执行中收到动作取消且步骤在边界前未开始副作用 | `interrupted`/`cancelled` | `not_started` 或按已知阶段 `partial` | 不执行后续，不重放 |
| 执行中取消且已开始输入但能否完成未知 | `interrupted` | `partial`/`unknown` | 不重放，新观察后重新决定 |
| MVP 任意 global 请求 | `denied` | `not_started` | 明确错误 `safety/global_input_disabled` |

MVP 不实现 `held input`，因此结果中 `releasedHeldInputs` 为空；`runtime.ps1` 需新增“跳过动作后完整快照刷新”的开关供实时路径使用（legacy 默认仍完整刷新），避免每个流式动作被固定 120ms+Build-Snapshot 拖住；对于需要写读回的 `set_value` 保持后端验证，`type_text` 在 `runtime.ps1` 现有路径内只做其既有的定位/成功语义，不等待全量快照。

`observe` 返回的 `snapshotId` 仅在其 `observationRevision`/`geometryRevision`/目标身份仍匹配时有效；窗口移动/缩放/最小化/关闭、元素 runtimeId/automationId/nameDigest/controlType 变化、跨 epoch、新观察使旧快照过期（`action/stale_target` / `action/snapshot_expired`）。动作不接受客户端自报的真实 PID/HWND/几何作为信任依据——客户端可传 `windowId`/元素索引，但后端必须用当前观察/实时查询复核。

---

## 6. 阻断 Spike 与 ADR（MVP 开工前/中）

### S1（阻断）Electron/Chromium ↔ Pion 本机 WebRTC — ADR-001

- 验证：命名管道信令（token/hello/connectionId）；无 STUN/TURN 下的候选集合（loopback 是否可用、Electron 启动参数、是否允许本机接口 host candidate 但过滤非本机地址）；SDP `a=max-message-size` 实际值（MVP 单控制消息 ≤64 KiB）；DataChannel 双向 JSON-RPC + 取消；Pion H.264 RTP 发送（profile/level/fmtp、Annex-B、时间戳、PLI→IDR）→ Electron `<video>` 真实解码；`videoWidth>0`、`requestVideoFrameCallback` 连续 5 分钟帧计数递增；记录 signal→DataChannel、首帧延迟、解码 FPS、CPU/内存；抓包/日志证明无外部地址流量。
- 通过门槛：1080p30/720p30 H.264 连续解码 ≥5 分钟；暂定平均解码 FPS ≥27、最大帧间隔 ≤500ms，达不到时须先在 ADR-0001 明确降级能力/调整阈值，不能直接判通过。候选策略、packetization（TrackLocalStaticRTP 或等价可控时间戳方案）、消息上限、Electron 参数写入 ADR-0001。
- 不通过：允许本机 host candidate 但仍禁 STUN/TURN 再评估，或替换 WebRTC adapter；不要用“DC open”代替真实解码证据。

### S2（阻断）最小 helper 媒体链路 — ADR-002

- 验证：CMake/MSVC C++20/WinRT/WGC 主显示器采集 → D3D11 合成/缩放 → Media Foundation H.264（硬编优先、软编可选）→ 双命名管道（control/media，token/DACL）→ Go helper client → Pion → S1 Electron 解码；PLI→IDR；Job Object 管理；最小 `scripts/build-open-computer-use-native-windows.ps1`；helper 缺失/版本不匹配/编码器不可用明确错误。
- 通过门槛：固定参数（30fps、长边 ≤1920、4–6Mbps、2s GOP、无 B 帧）连续稳定；暂定平均解码 FPS ≥27、最大帧间隔 ≤500ms、丢帧率 <1%、capture→encode→Go receive p50 ≤30ms/p95 ≤80ms。任何未达数值均保留证据并由 ADR-0002 明确降级/调整后才可验收；同时记录 CPU/内存、可重复构建且不依赖 Bash/macOS 工具。
- 不通过：先降分辨率/软件编码/明确平台门槛；控制面可先用 fake 视频验证，但不得宣称真实媒体 MVP 完成。

### ADR-P v0.1 协议冻结（不依赖 spike 可先做）

- 规范性内容见 [`13-protocol-v0.1.md`](13-protocol-v0.1.md)，决策记录见 [`adr/0007-protocol-v0.1-freeze.md`](adr/0007-protocol-v0.1-freeze.md)；冻结 `11` 中 P0/P1 与 N1/N2/N5/N11/N12：`connectionId` vs `sessionId`、revision 拆分、epoch 固定、delta Unicode 规则、`appendSeq`/`actionSeq`、`observe`/`snapshotId`、status/delivery 矩阵、两层取消、consent 两层绑定与 canonical digest/HMAC、方法×状态权限表、控制消息预算、`finish` 幂等、错误码。
- 门槛：Go/TS 共用测试向量（CJK/emoji 分片与 JSON 转义边界、非法 UTF-8/孤立 surrogate、重复/缺口、取消四时点、digest、目标过期/变化、超限拒绝、未协商 initialize/旧工具输出不变）。
- ADR-MVP（可并入 ADR-P/ADR-003/006）：`runtime serve` 复用现有 bridge、不先全量抽包；Electron main 持 pipe/token/原生对话框、renderer 只做 WebRTC/UI；采集 grant/高危确认 pipe-only；实时子进程剥离 global env；单 session 断连结束；Job Object/杀旧 helper。

---

## 7. 里程碑与可执行验收

### M0 工具链、基线与协议骨架（无媒体）

> 进度（2026-12-16）：Go runtime pipe/session/signaling 骨架、严格 frame codec、Pion 单连接 fake-track 协商 adapter 与 Electron 隔离宿主已有代码；Electron 45.7.0 已实测经 controller/ui 命名管道完成 WebRTC offer/answer 与 `ocu.control` `initialize`/`ping` round-trip，fake H.264 track 协商成功但无媒体帧。M0 仍缺 Go/Node 共用协议向量、legacy golden、Node 基线白名单与 `runtime status` 实时状态，故未退出；候选策略目前仅为临时 loopback，非 S1 决策；真实媒体/帧未实现，S1/S2 未执行。

- 安装/引导 Go 1.26.1（按 `.go-version`）与 VS/MSVC/CMake 环境，验证 `go -C apps/OpenComputerUseWindows test ./...`、`go vet` 通过；修复或显式平台过滤当前 Windows Node 红项，使 `node --test scripts/node-repl/*.test.mjs scripts/tests/*.test.mjs` 有明确绿色/平台白名单基线。
- 产出 v0.1 协议 schema/类型与 Go/TS 共用向量；`runtime serve` 单实例、endpoint.json/管道 DACL/token/hello、信令 createOffer/ICE/close、Pion `ocu.control` 与 fake 视频；Electron 最小壳连接并显示 fake 状态；旧 mcp/capabilities 输出黄金样本比较。
- 退出：Electron 经命名管道完成握手和 DataChannel round-trip；无协商 profile 的旧 initialize/tools/list/tools/call 结果不变；兼容模式不产生 helper/采集/钩子副作用。

### M1 真媒体纵切（主显示器 WGC → MF H264 → Pion → Electron 解码）

- helper 最小工程/IPC/health/capabilities/capture.start/stop/feedback；Go helper client 与 Pion 视频轨；Electron main 原生采集授权对话框 + 托盘/窗口指示；`media.start/stop/state`；固定参数与失败原因码；无媒体落盘。
- 退出：Electron `<video>` 真实解码 `videoWidth>0`、`requestVideoFrameCallback` 连续至少 5 分钟帧计数增长，符合 S1/S2 已冻结的卡顿与帧间隔阈值；慢 UIA（≥3s 延迟 fixture）期间视频仍出帧，确认期间按已实测并批准的像素排除方案执行；拒绝采集/超时/关闭不启动采集；停止/关闭后指示消失、helper 进程退出（Job Object）；文件系统监视无媒体文件；超主屏/编码器不可用/非 helper 明确错误。

### M2 观察 + 流式动作纵切（现有 PS 后端，无 global）

- `observe` 紧凑结构 + snapshotId/版本分配（复用现有 `service`/bridge，旧 `get_app_state` 不变）；`runtime.ps1` 增加 skip-post-snapshot 开关（legacy 默认不变）；单 stream NDJSON 解析/校验/队列/单执行器/取消/结果通知；动作集 click/type_text/press_key(auto)/set_value/scroll/wait(duration)；实时模式剥离 global env 并拒绝 global；WPF fixture 扩展实时动作测试。
- 退出：`observe`→单 stream 两动作在 WPF fixture 上生效；一条 append 多动作 actionId 用 actionSeq 不冲突；CJK/emoji 跨 append 分片正确、非法 UTF-8/孤立 surrogate/残留半行拒绝；重复同摘要幂等、缺口/异内容停流；陈旧快照/窗口变化/身份变化拒绝且不发送输入；排队取消永不执行；执行中取消不执行后续；写动作失败/超时 delivery=unknown 不重试；`session.stop` 后旧命令 `session/ended`。

### M3 最小安全确认 + Electron 完整参考宿主

- SafetyGate 确定性不变量 + 本地 `protectedTargets` 精确确认（可选 Shift+Delete 组合确认）+ 旧密码字段/UIPI 保持；修订版 canonical digest/HMAC、一次性内存挑战 TTL 60s、执行前重校验；Electron main 原生确认对话框经 `ui` 管道；renderer 安全基线（contextIsolation/CSP/禁导航/preload 白名单）；采集授权也走同机制。
- 退出：保护目标命中→`awaiting_consent`→main 弹窗；拒绝/关闭/超时→无输入 `not_started`；批准只执行一次，重放/重复/跨 session/跨 epoch 拒绝；确认后目标窗口/几何/身份变化→`safety/consent_stale` 不执行；动作参数伪造 `approved`/consentId 无效；`sessionRevision` 无关变化不使批准失效；renderer 无 Node/token/pipe 路径，无法自动应答；实时模式外层即使设 global env 也全部拒绝。

### M4 打包、能力与验收收尾

- PowerShell 构建脚本构建 Go exe + helper 到 `dist/windows/amd64/`；`ocu capabilities --json` 输出真实最小能力/limitations；现有 npm 打包校验 helper 存在/版本/哈希（不发布 npm 前只需脚本门禁）；新增实时 fixture 与 E2E 脚本加入 `.github/workflows/windows-observation.yml`（paths/build/交互式 runner）；记录基线 artifact JSON；更新架构/安全/质量文档与 history。
- 退出：以下不可妥协验收全通过，且旧路径回归全通过。

### 7.1 不可妥协验收（执行计划必须逐条转成命令+证据）

1. **兼容回归**
   - `go -C apps/OpenComputerUseWindows test ./...`、`go vet` 退出码 0；`node --test scripts/node-repl/*.test.mjs scripts/tests/*.test.mjs` 按 M0 建立的绿色/平台白名单基线通过。
   - 现有 Windows smoke 按其脚本方式全部通过：`windows-observation-smoke.ps1`、`windows-input-smoke.ps1`、`windows-target-smoke.ps1`、`windows-tree-budget-smoke.ps1`、`windows-dialog-smoke.ps1`、`windows-popup-smoke.ps1`、`windows-set-value-smoke.ps1`、`windows-keyboard-focus-smoke.ps1`（及对应 `*.test.ps1` 单测）；执行计划列出每条精确命令、所需交互桌面条件和退出码。
   - 未协商 profile 的 `initialize` 与旧 `tools/list`/`tools/call` 输出与基线黄金样本逐字段一致；默认 `mcp`/`call`/`snapshot` 不启动 helper、不创建采集、不安装钩子、不监听端口。
2. **WebRTC/媒体**
   - 错误 token/过期 offer/跨角色请求被拒绝；无 STUN/TURN，SDP/ICE/抓包证明无外部地址或公网流量（允许候选集合按 S1 结论）；`a=max-message-size` 生效，超过 64 KiB 级限制的控制消息明确错误不截断。
   - Electron `<video>` 真解码：`videoWidth > 0`，`requestVideoFrameCallback` 连续至少 5 分钟帧计数严格递增，最大帧间隔与解码 FPS 满足 S1/S2 冻结阈值；慢 UIA 期间仍持续增长；确认等待按 S2 已批准的像素排除方案执行；不能只断言 DataChannel open/RTP 已发送。
   - 无本地 grant 时 `media.start` 触发 main 原生框；拒绝/超时/关闭不采集；批准后可见采集指示；停止/关闭 Electron/runtime 后采集停止、指示消失；临时目录/文件系统快照无媒体文件；lock/UAC/主屏丢失/helper 缺失/编码器不可用返回明确原因，不伪造画面、不用 CPU 截屏冒充。
3. **观察/动作/取消**
   - `observe` 返回 snapshotId/observationRevision/geometryRevision/windowId/pid/windowBounds/elements；WPF fixture 的 click/set_value/type_text 经流式 append/finish 生效；目标陈旧/窗口移动/关闭/元素身份变化/跨 epoch/过期 snapshotId 返回 stale/expired 且不发送输入；客户端自报 PID/几何不被信任。
   - Unicode 分片、重复/缺口、半行、非法 UTF-8、孤立 surrogate、多行 actionSeq、单执行器串行、排队取消、执行中取消、PS 失败/超时保守 delivery、`session.stop` 后 `session/ended` 全部覆盖；不自动重试/重放。
4. **安全/客户端隔离**
   - protectedTargets 确认：拒绝/超时/关闭无输入；批准仅执行一次；重放/重复响应/跨 session/epoch 失败；目标上下文变化→consent_stale；digest Go/TS 向量一致；伪造批准参数无效；无关 sessionRevision 不误失效；实时模式所有 global 请求拒绝；无物理钩子/监控启用。
   - Electron renderer 无 `process`/`require`/token/pipe 路径；contextIsolation/CSP/禁导航/preload 白名单验证；主进程原生框不可被 DOM 覆盖；采集授权/确认 response 只能来自 ui pipe 角色。
5. **生命周期/性能基线**
   - 强杀 runtime 后 helper 经 Job Object 退出，无残留采集指示/窗口/子进程；强杀/挂起 helper 时 runtime 报 `media=degraded/unavailable`，重启前旧 helper 已终止，重启不自动恢复采集；MVP 无物理注入/held，断言无键鼠注入。
   - 记录基线 JSON：`signal_to_datachannel_ms`、首帧延迟、`capture→encode→Go receive` p50/p95、解码 FPS、CPU/内存、动作 `parse→dispatch`；回归阈值在首次基线后写入 execution plan，同机相对比较，不承诺 17×/26×。
6. **文档同步**：v0.1 协议、ADR 结论、架构/安全/质量文档与 history 同轮更新。

---

## 8. 风险与开放问题

- **S1 候选策略**：Chromium mDNS/loopback 行为、Electron 启动参数、SCTP 消息上限必须实测；不通过时优先调整候选过滤（允许本机接口但无 STUN/TURN 并抓包验证），仍不通则评估替换 WebRTC adapter。
- **S2 构建速度**：本机 VS/MSVC/CMake 不在 PATH，需 PowerShell 引导 `vswhere`/`vcvars`；helper 构建脚本是全链路首个 C++/WinRT 产物，应尽早做最小可编译骨架。
- **真实 Electron 依赖**：仓库现无 Electron/锁文件；Electron 下载/缓存/CI 体积需要基线记录；参考宿主放在 `clients/electron/` 不进 npm 主包，CI 用独立任务安装。
- **snapshotId additive**：需确认旧测试不比较 `structuredContent` 额外键；实时 MVP 优先使用新 `observe` 方法，不依赖 `tools/call` 附加字段。
- **PS 流式延迟**：每动作固定 120ms+Build-Snapshot 无法满足连续动作；skip-post-snapshot 开关是 M2 前置，legacy 默认不得变化。
- **安全范围限制**：MVP 无物理接管/覆盖层/helper 确认面板/Windows Hello，能力与 README 必须明确；Electron main 原生确认框对主屏 WGC 的可见性尚未实测。S2 需用实际像素断言；若确认 UI 会入帧且无法可靠排除，先评审修改 MVP/ADR 的确认或采集策略，再进入 M1 媒体实现。
- **Node 既有红项与 Go 缺失**：列入 M0 阻断项，不能带入验收。
