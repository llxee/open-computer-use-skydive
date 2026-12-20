# Skydive H-3：observe 可取消与 UI 请求关闭通知 + H-8：fail-closed overlay 保护门控

Date: 2026-12-20

## Background

### H-3 observe 取消与 UI 请求关闭

此前 `observe` 在连接读循环内同步执行，内部固定使用 `context.Background()` 且从不检查 `isRequestCancelled`：慢 observe 会阻塞取消通知本身；取消等待用户确认的 consent/confirm 请求只解决内部 challenge，不会通知 UI 关闭原生对话框，用户稍后点击的决定返回 `safety/consent_stale`，但对话框仍悬挂在屏幕上。

本切片把 observe 移出读循环并接入 per-request 可取消上下文，同时新增 v0.2-only 的 runtime→UI 通知 `ui.requestClosed {requestId, reason}`，让 Electron 能中止/清理 pending 对话框，并在关闭后短路迟到的 UI 决定。

### H-8 fail-closed overlay 保护门控

此前自有 overlay 的内容保护失败只在 Electron 单窗口内 fail-closed（销毁/隐藏该窗口，并有注入单测），runtime 对该失败无感知：如果某个 overlay 的内容保护失败而显示器帧继续发给模型，可能把未排除的 overlay 像素带入模型视觉上下文。能力中 `media.images.tap.overlayExclusion` 为 `"partial"`、limitation 代码 `overlay_exclusion_unverified` 兼容保留，但没有运行时失败门控与恢复语义。

本切片增加 Electron→runtime 的 `ui.overlayProtection` 上报（闭合 schema、seq 去重、限流），runtime 在收到 `ok:false` 时锁存 server 级 degraded 状态：v0.2 图片路径返回 `images/unavailable`，清空图片缓冲/资源，抑制 helper image-tap 摄取，并动态追加 `overlay_exclusion_degraded` limitation；恢复 `ok:true` 只接受来自失败连接本身或失败连接断开后的新 UI 连接。未上报（旧 UI）时默认不降级。

## Changes

### H-3 — Go runtime（`apps/OpenComputerUseWindows/internal/runtimecmd`）

- **`rt_session_windows.go`**
  - 新增 per-request 取消映射 `requestCancels`/`requestCancelIDs` 与 `beginRequest`/`done`：按 wire request id 创建可取消 context；`done` 只在未被同 key 新请求替换时清理条目；已结束/已取消 key 会立即取消。
  - `handleRequestCancelled` 写入 `cancelledRequestKeys`（保留 256 上限）时同步取出并调用对应 cancel；`shutdownLocked` 取消全部 in-flight 请求。
  - 新增 `rtUIRequestClosed`/`uiClosedCh`/`uiClosedLoop`：在 `resolveUIRequestLocked` 中按 outcome 映射原因并入队，由独立 goroutine 在 `s.mu` 之外调用 `sendUIToUIs("ui.requestClosed", {requestId, reason})`；会话结束前 drain 已入队事件。
  - 原因映射：`timeout`→`expired`；`cancelled`/`cancel_requested`→`cancelled`；`turn_ended`→`turn_ended`；`invalidated` 在 session 已结束时→`session_ended`，否则→`invalidated`。显式 UI `allow`/`deny`/`cancel` 与 `ui_unavailable` 不发送关闭通知；仅 v0.2 发送，v0.1 一律不发送。
- **`rt_observe_windows.go`**
  - 校验/参数解码仍留在读循环内联完成；随后复制帧 ID 与请求字段，启动 goroutine `runObserve`，用 `observeMu` 串行化实际观察。
  - 在 goroutine 起点重新读取 `boundWindowID`/`bindingSource`（避免排队期间绑定变化使用旧值）；用可取消 ctx 替换 5 处 `context.Background()`（窗口、桌面、auto 绑定窗口、auto 桌面回退、auto 失效绑定回退）。
  - 取消/会话结束/取消 key 命中时抑制响应与错误、不递增/不提交 snapshot/revision、不修改 binding/scope 状态；auto 范围在窗口观察被取消后不再回退桌面观察。取消后不再发送旧的 `session/ended` 错误响应。
  - 新增 `observeCancelled` 检查辅助（同时检查 `ctx.Err()`、`s.ended` 与 `cancelledRequestKeys`）。
- **`internal/rtproto/version.go`**（及 `rtproto_test.go`）：`extensions` 新增 `ui: {requestClosed: true}` 能力声明；测试断言 `ui.requestClosed === true`。

### H-3 — Electron 参考宿主与 Node 测试

- **`clients/electron/src/ui-request-state.mjs`**（新文件，纯模块、不依赖 Electron）
  - `UI_REQUEST_CLOSED_REASONS` 闭合集合：`cancelled`/`invalidated`/`expired`/`turn_ended`/`session_ended`。
  - `validateUiRequestClosedParams` 严格校验 `{requestId, reason}` 恰好两个键（拒绝未知键/多余键），安全 requestId（1..512 字符、无控制字符）。
  - `createBoundedRequestIdSet(512)`：有界 FIFO closed request id 集合（镜像主进程 `seenUiRequestIds` 上限）。
  - `isUiRequestClosed` 短路检查辅助。
  - `createUiDialogRegistry`：按 requestId 维护 `AbortController`，支持 register（同 id 先 abort 旧控制器）、abort、delete、abortAll、has、size。
- **`clients/electron/src/main.js`**
  - 引入 `validateUiRequestClosedParams`/`createBoundedRequestIdSet`/`createUiDialogRegistry`/`isUiRequestClosed`；主进程持有 `closedUiRequestIds`（512）与 `uiDialogs`。
  - `showNativeModalDialog(options, signal)` 将 `AbortSignal` 传给 `dialog.showMessageBox`（Electron 支持取消时关闭对话框），异常返回 `null`。
  - 处理 `ui.requestClosed` 通知：先校验 attempt 与参数，记住 closed requestId 并 `uiDialogs.abort(requestId)`。
  - `sendUiDecision` 对已关闭 requestId 短路返回 `{ok:false, error:'closed'}`；`handleUiCaptureConsent`/`handleUiConfirm` 在排队入口、显示前、对话框返回后、发送决定前检查 closed id 与 `controller.signal.aborted`，避免迟到 allow/deny 改变授权或动作状态，并在不会发送决定时清理指示器窗口。
  - 在 UI 尝试切换/断连/退出时通过 `abortAllUiDialogs()` 中止全部活动对话框并清理。
- **`scripts/node-repl/ui-request-state.test.mjs`**（新文件，8 项测试）：覆盖闭合原因接受/畸形参数拒绝、安全 requestId、FIFO 容量与默认上限、closed 决定短路、对话框注册表中止/删除/全部中止、重复注册中止旧控制器。

### H-8 — Go runtime

- **`internal/runtimecmd/rt_overlay_protection_windows.go`**（新文件）
  - `ui.overlayProtection` 请求闭合 schema `{version:1, seq, ok, surface, reason?}`：`version` 必须为 1；`seq` 为 1..2^53-1；`ok:true` 要求 `surface:"all"` 且 `reason` 省略或 `null`；`ok:false` 要求 `surface` 属于 7 个枚举（`indicator`/`status_card`/`llm_status_overlay`/`llm_message_overlay`/`llm_message_reply`/`agent_overlay`/`stop_pill`）且 `reason` 属于 `content_protection_unavailable`|`content_protection_failed`。
  - 每 UI 连接状态：seq 单调/重复去重（重复相同快照返回 `ignored:"duplicate"`，旧 seq 或同 seq 不同快照返回 `ignored:"stale_seq"`）、每连接 20 次变更/5s 窗口限流（返回 `ignored:"rate_limited"`）；`applied:false` 表示未改变聚合状态。
  - `ok:false` 锁存 `overlayDegraded`/`overlayFailureSurface`/`overlayFailureReason`/`overlayFailedBy`；首次进入 degraded 后释放 `server.mu`，再取 `rt.mu` 调用 `resetImageBufferLocked(true)` 清空图片缓冲与 chunked 资源（恢复后只可能提供新帧）。
  - 恢复 `ok:true` 仅在 `overlayFailedBy == pc`、`overlayFailedBy == nil` 或失败连接已不在活动 `uiConns` 时生效；UI 断开不移除锁存；`failedBy` 仅作指针 map key 比较，不解引用。
  - `overlayProtectionGateError` 在 degraded 时返回 `images/unavailable`（`retryable:false`，`details:{reason:"overlay_exclusion_degraded", surface, failureReason}`）。
- **`protocol_server.go`/`serve_windows.go`**
  - `pipeConn` 增加 `overlayProtection`（seq/限流状态，受 `server.mu` 保护）；`handleUIRequest` 新增 `ui.overlayProtection` 路由（controller 角色在参数解码前仍被拒绝）。
  - `pipeServer` 增加 `overlayDegraded`/`overlayFailureSurface`/`overlayFailureReason`/`overlayFailedBy`；`remove` 处注明锁存跨 UI 断开保留。
  - 该请求可由已认证 UI 连接在任意时刻发送（即使无活动 session），以捕获 `media.start` 前后的保护失败。
- **`rt_v2_windows.go`**
  - `images.pull` 与 `images.chunk` 入口先检查 `overlayProtectionGateError()`，降级期间统一返回 `images/unavailable`。
  - `onHelperImageSample` 在 degraded 时抑制 image-tap 摄取并递增 `v2.tapSuppressed`（计入 `tapStats.suppressed`），不把降级期间帧送入缓冲；视频/媒体流状态本身不改变。
- **`rt_capabilities_windows.go`/`rt_server_windows.go`**
  - `rtCapabilityFacts` 增加 `overlayProtectionDegraded`；degraded 时在 `capabilities.limitations` 动态追加 `{code:"overlay_exclusion_degraded", severity:"unavailable", ...}`；正常时既有 limitations 列表不变。
  - `internal/rtproto/version.go` 增加 `media.images.tap.overlayProtectionGate: true` 能力声明（`rtproto_test.go` 断言）。
- **新增/扩展 Go 测试**
  - `rt_cancel_windows_test.go`（新）：in-flight observe 取消抑制响应且不改变 snapshot/revision/seq；observeMu 排队中取消与预派发取消（不调用 PS 引擎）；auto 绑定窗口取消不回退桌面、desktop scope 使用可取消 ctx；v0.2 `actions.cancel` 取消待确认 confirm 发送 `ui.requestClosed reason:"cancelled"` 且迟到 allow 返回 `safety/consent_stale`；`media.stop` → `cancelled`；超时 → `expired`；`session.stop` → `session_ended`；`turn-ended` → `turn_ended`；显式 allow 不发送关闭；v0.1 不发送。
  - `rt_overlay_protection_windows_test.go`（新）：未上报时正常取帧；`ok:false` 门控 `images.pull`/`images.chunk` 返回 `images/unavailable`、清空缓冲、动态 limitation、恢复后放行；失败连接断开后新连接恢复与锁存保留；锁存影响后续新 session；schema/角色校验；seq 去重与每连接限流；v0.1 legacy 不受影响。

### H-8 — Electron 参考宿主与 Node 测试

- **`clients/electron/src/overlay/content-protection.mjs`**
  - 新增冻结表 `OVERLAY_SURFACES`（7 个表面：`indicator`/`status_card`/`llm_status_overlay`/`llm_message_overlay`/`llm_message_reply`/`agent_overlay`/`stop_pill`）与 `PROTECTION_FAILURE_REASONS`。
  - 新增 `createOverlayProtectionTracker({onChange})`：按表面记录失败原因，聚合状态（任一失败报告第一个失败表面；全部健康为 `{ok:true, surface:'all', reason:null}`），仅在聚合状态变化时发出 `{version:1, seq, ok, surface, reason}` 并递增 seq；`snapshot()` 返回带新 seq 的当前状态且不触发 `onChange`；`state()`/`isDegraded()` 可读；非法表面/原因/形状抛 `TypeError` 且不改变状态和 seq。
- **`clients/electron/src/main.js`**
  - 全部 7 个自有 overlay 保护位点（指示器、状态卡、llm 状态/消息/回复 overlay、agent overlay、stop pill）统一经 `protectOwnOverlay(win, surface)` 调用 `applyContentProtection` 并上报 tracker。
  - tracker `onChange` 触发 `sendUiOverlayProtection(payload)`：单飞（in-flight 合并）`ui.overlayProtection` RPC，队列仅保留最新 payload，不并发堆积；失败时丢弃排队状态，待 UI 重连/连接建立时重新发送 `snapshot()`。
  - `UI_REQUEST_METHODS` 加入 `ui.overlayProtection`；主进程校验结果 `{version, applied, ignored?}`。
  - UI 连接认证/建立后（`handleRoleConnected`）立即重发当前 tracker `snapshot()`，以便锁存恢复正常或重连后同步降级状态。
  - 采集指示器创建：`protectOwnOverlay` 移出 best-effort 窗口 flags 的 try/catch；保护失败时销毁窗口并返回 `null`（fail-closed，不显示未受保护指示器）。
- **`scripts/node-repl/content-protection.test.mjs`**：扩展为 14 项测试（原 4 项 + 冻结表、健康不发送、首次失败发 payload/重复不发送、多表面聚合与恢复、snapshot 新 seq、非法报告抛错不改状态、onChange 异常不破坏状态与 seq、主进程接线与 `ui.overlayProtection` RPC、7 表面统一路由 `protectOwnOverlay`、指示器保护失败在 try/catch 外销毁窗口）。

## Verification (static/unit only)

```text
gofmt touched Go files                              -> clean (CRLF warnings only)
go test ./internal/runtimecmd -run 'TestCancel|TestObserve|TestUIRequestClosed' -> pass
go test ./internal/runtimecmd -count=1              -> ok 1.957s
go test ./internal/rtproto -count=1                 -> pass
go vet ./internal/runtimecmd                        -> pass
go build ./...                                      -> pass
node scripts/node-repl/ui-request-state.test.mjs    -> 8/8 pass
node scripts/node-repl/content-protection.test.mjs  -> 14 tests (targeted Node suite 42/42)
node scripts/node-repl (full Node suite)            -> 111/111 (earlier run)
node --check clients/electron/src/main.js           -> exit 0
git diff --check                                    -> exit 0 (CRLF warnings only)
```

本轮明确**未运行**真实 Electron/WGC/真实模型 E2E（用户要求不接管电脑）：以上仅为静态检查与单元测试，不宣称真实设备端到端验证。

## Remaining limits

- **无真实 E2E**：取消时 `dialog.showMessageBox` 的 AbortSignal 中止行为、真实 UI 断连/重连后的 `ui.requestClosed` 与 `ui.overlayProtection` 往返、真实 Electron `setContentProtection` 失败触发的 runtime 降级门控，均只由单测/静态检查覆盖，未在真实桌面跑过。
- **AbortSignal 可能被忽略**：即使底层对话框忽略 `signal`，主进程仍由有界 closed-id 集合（512 FIFO）在排队入口、对话框返回后与发送决定前短路，迟到的决定不会发送；runtime 侧也已消费/失效 challenge，迟到决定返回 `safety/consent_stale`。但关闭集合有界，极久之后同 `requestId` 重用才会被遗忘（requestId 实际为随机唯一）。
- **取消只杀直接 PowerShell 子进程**：`exec.CommandContext` 只终止直接 `powershell.exe` 子进程，其派生的孙进程不保证递归终止；已开始的 UIA/输入副作用可能持续到子进程退出。取消语义是抑制响应、不提交 snapshot/revision/binding 状态，而不是回滚已发生的后端副作用。
- **observe 并发与顺序**：`observeMu` 串行化观察，goroutine 起点重新读取绑定；取消的 observe 不返回响应也不改状态，但多个并发观察的实际完成顺序仍取决于 goroutine 调度与后端耗时，不保证按请求到达顺序响应。取消 key 记录保留 256 上限（超限清空），仅在内存中。
- **`ui.requestClosed` 为尽力投递**：`uiClosedCh` 有界（32），UI 未连接或队列满时丢弃，不在 UI 重连后重发；仅 v0.2 发送，v0.1 不发送；显式 UI allow/deny/cancel 与 `ui_unavailable` 不发送（UI 已自行处理或没有待关闭对话框）。
- **H-8 门控范围**：只门控 v0.2 图片路径（`images.pull`/`images.chunk`）与 helper image-tap 摄取；WebRTC/视频流本身不暂停（只扣留图片帧）；v0.1 与 legacy 无图片路径不受影响；degraded 锁存为 server 级，会影响该 server 之后的 session，直到满足恢复条件。Electron 未实现/不上报时默认不降级（没有失败信息无法推断）。
- **上报限流**：每 UI 连接 20 次状态变更/5s，超限变更返回 `ignored:"rate_limited"` 且不入队重试（窗口滑过后可再报）；seq 回退/重复返回 `ignored:"stale_seq"`/`"duplicate"`。
- **真实模型/凭证**：H-10/H-8 真实模型 E2E 仍需模型凭据与真实交互桌面，本轮未运行；既有的硬件 H.264 MFT degraded、多显示器/混合 DPI（L-2）、光标动画中间帧 WGC 采样、原生授权/确认对话框采集期间显示等限制不变。

## Files affected

- `apps/OpenComputerUseWindows/internal/rtproto/version.go`
- `apps/OpenComputerUseWindows/internal/rtproto/rtproto_test.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/protocol_server.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_capabilities_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_observe_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_protection_windows.go`（新）
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_server_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_session_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_v2_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/serve_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_cancel_windows_test.go`（新）
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_protection_windows_test.go`（新）
- `clients/electron/src/main.js`
- `clients/electron/src/overlay/content-protection.mjs`
- `clients/electron/src/ui-request-state.mjs`（新）
- `scripts/node-repl/content-protection.test.mjs`
- `scripts/node-repl/ui-request-state.test.mjs`（新）
- Docs: `docs/design-docs/skydive-realtime/14-requirements-priorities.md`、`18-display-capture-requirements.md`、`05-overlay-and-annotations.md`、`06-safety-and-consent.md`、`01-session-core-and-protocol.md`、`README.md`、`scripts/tests/skydive/README.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`docs/ARCHITECTURE.md`、本 history
