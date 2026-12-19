# Skydive S2：原生对话框/采集指示像素排除修复与实测

日期：2026-12-19

## 背景与 S1 范围决定

用户明确：**S1 可不管，目前 RTC 仅为本机自回环设计**。因此本轮不再把抓包冻结候选策略作为 MVP 门槛；RTC 仍按 loopback-only 设计运行（无 STUN/TURN 配置，实测仅选择 `127.0.0.1` 候选对；本地接口 host 候选作为证据保留，不宣称强隔离抓包）。S2 仍要求真实 helper/runtime/Pion/Electron 链路与原生对话框/采集指示像素排除。

此前 `scripts/tests/skydive/e2e.mjs` 的真实 E2E 已证明真实 Electron `<video>` 解码、真实动作/确认与采集授权，但 S2 像素采样发现：

- 受保护目标原生确认对话框被 WGC 编码进视频（对话框区域打开时 `avgLuma=206.89`，关闭后 `avgLuma=33.04`，`dialogInVideo=true`）。
- 采集指示窗已用 `setContentProtection(true)` 排除（`redPixels=0, slatePct=0`），但后续复测发现存在启动时序竞争：指示窗在 WGC 采集启动后才创建/显示时，初始采集会话会把它编码进视频（指示区域冻结帧 `slatePct=7.91, avgRGB≈[47,51,55]`；采集重新启动后恢复 `avgRGB=[22.81,22.81,22.81]`、`slatePct=0`）。

## 修复

### 1. Go runtime：受保护目标确认期间暂停/恢复 helper 采集

- 文件：`apps/OpenComputerUseWindows/internal/runtimecmd/rt_session_windows.go`、`rt_media_windows.go`、`rt_actions_windows.go`。
- 在 `ui.confirm` 发送给 UI 管道之前，同步调用 `helper.CaptureStop` 暂停 WGC 采集（`videoSuppressed=true` 先置位，并丢弃暂停期间任何残留样本/meta），确保对话框出现后不会再有新帧拍到对话框；UI 决策（allow/deny/cancel/timeout/结束等）经 `resolveUIRequestLocked` 释放暂停并异步 `CaptureStart` 恢复采集（保持协议层 `media=streaming`，不改变线上状态形状）。
- `captureOpMu` 串行化暂停/恢复；锁定顺序固定 `captureOpMu -> s.mu`，避免死锁。
- 确认流程中在持有 `s.mu` 时误调用了自身加锁的 `actionCancelled(cur)` 造成自死锁（导致 `ui.confirm` 永远不发出、既有确认测试超时）；改为在锁内直接读取 `cur.cancelKind`/`cur.ctx.Err()` 并保存 `kind` 后解锁完成动作。
- 新增 `internal/runtimecmd/rt_confirm_capture_windows_test.go` 与 `fakeHelper` 计数器（`startCalls`/`stopCalls`），覆盖：确认前 `CaptureStop`、暂停期间样本不写入 WebRTC、allow/deny 后恢复 `CaptureStart` 并恢复样本、确认中 `media.stop` 阻止恢复。

### 2. Electron：采集指示窗在 WGC 启动前显示/排除

- `clients/electron/src/main.js`：
  - 采集授权 allow 后，先 `await ensureCaptureIndicatorVisible()`（创建/加载/显示内容保护的指示窗并等待 80ms 让合成器应用 display affinity），再发送 `ui.decision allow`；`ui.decision` 失败或 deny/未显示则销毁指示窗。
  - 新增内部 IPC `skydive:capture:prepare-indicator`（`prepareCaptureIndicator`）：渲染器在发送 `media.start` 前调用；主进程跟踪本 session 的 `CaptureGrant` 批准（`captureGrantApproved/SessionId/Epoch`），若同 session 已批准（如 `media.stop` 后复用 grant 再次 `media.start`）则先显示指示窗再让 runtime 启动采集；首次启动只预创建隐藏窗口，等授权 allow 后才显示；session/epoch 不匹配时清除旧批准。
  - 媒体状态报告处理：`starting` 仅在已有 grant 时显示指示窗（首次授权前不显示），`streaming` 显示，`stopped`/`degraded` 销毁；`updateCaptureIndicator` 仍等待页面加载后 `showInactive`。
- `clients/electron/src/preload.cjs`：白名单新增 `prepareCaptureIndicator(sessionInfo)`（校验 `sessionId`/`epoch`）。
- `clients/electron/src/renderer/renderer.js`：`startMedia()` 在发送 `media.start` 前 best-effort 调用 `host.prepareCaptureIndicator({ sessionId: session.sessionId, epoch: session.epoch })`。
- `clients/electron/src/main.js` 的确认/采集授权原生对话框按钮和 `ui.decision` 语义保持不变。

### 3. 测试工具：对话框自动化的确定性

- `scripts/tests/skydive/windows/dialog-driver.ps1`：将组合 `SendKeys '+{TAB}{ENTER}'` 拆分为按 token 依次发送（`+{TAB}` 后等待 160ms 再 `{ENTER}`），每个 token 前重新确认/恢复前台；避免默认按钮（拒绝）在焦点切换完成前收到 Enter 造成偶发 deny。测试工具未改产品逻辑。

## 验证证据

### Go 单元测试与构建

- `gofmt -l internal\runtimecmd` → 无输出；`go build ./...` exit 0；`go vet ./...` exit 0。
- `go test ./internal/runtimecmd -run 'TestRealtimeConfirm|TestRealtimeProtected|TestRealtimeMedia' -count=1 -timeout 90s` → exit 0，`ok ... 1.070s`（新增确认暂停/恢复、deny 恢复、media.stop 阻止重启用例通过）。
- 全量 `go test ./... -count=1 -timeout 240s` 中 `internal/runtimecmd`（1.668s）、`rtcore`、`helperipc` 均通过；既有主包 `TestRealSecondaryAndNestedModalWindows` 出现一次模态 fixture 状态超时（与本轮 media/confirm 代码无关，历史曾偶发），随后单独重跑 `go test . -run TestRealSecondaryAndNestedModalWindows -count=1 -timeout 120s` → exit 0（10.247s）。最终干净状态全量测试仍待复跑。
- 重新构建 dist：`go build -trimpath -ldflags "-s -w -X main.version=1.1.7" -o ..\..\dist\windows\amd64\open-computer-use.exe .` → exit 0。

### 真实 E2E（`scripts/tests/skydive/e2e.mjs`）

- **e2e-s2fix2**（capture pause/resume 已生效，对话框键盘自动化修复后）：`actionOkDelivered=true`、`clickedFileWritten=true`、`fixtureTitleChanged=true`、`dialogInVideo=false`（`dialogDelta` 全 0），但 `indicatorExcludedFromVideo=false`（冻结帧 indicator `slatePct=7.91`，捕获重启后 `after.indicator` `avgRGB=[22.81]`、`slatePct=0`）——定位到指示窗后创建导致初始 WGC 会话入镜的竞争。
- **e2e-s2fix3**（授权 allow 前先显示指示窗）：exit 0；`dialogInVideo=false`、`indicatorExcludedFromVideo=true`（`redPixels=0, slatePct=0, avgRGB=[22.81,22.81,22.81]`）；动作 `st_1_624e9e2e45:0 click ok delivered`，点击文件写入 `clicked 2026-12-19T23:00:13.0309801+08:00`，标题变为 `OCU Real Verify Fixture Clicked`；12s endurance 705 帧/58.75fps/maxGap 33.4ms；停止清理/无媒体落盘/无残留进程通过。
- **e2e-s2fix4**（加 `prepareCaptureIndicator` 与 grant 跟踪后的最终一轮）：exit 0；`summary.json.checks` 全部为真：
  - `mediaStreaming=true, captureBackendWgc=true, encoderH264Sw=true, videoDimensions="1920x1200"`；
  - `actionOkDelivered=true, clickedFileWritten=true, fixtureTitleChanged=true`（动作 `st_1_bc158f4587:0 click ok delivered`）；
  - `dialogAppearedInVideo=false`（`dialogDelta.avgLuma=0.07`），`indicatorExcludedFromVideo=true`；
  - 12s endurance `frames=695, fps=57.91, maxGapMs=33.5`；
  - `mediaStopReachedStopped=true, indicatorDestroyed=true, helperExited=true, sessionEnded=true`；`newRepoMediaFiles=[]`, `newOutDirMediaFiles=[]`；
  - cleanup：`endpointAbsent=true, protectedConfigAbsent=true, remainingHelperPids=[]`, 仅保留既有 npm 安装的 `open-computer-use.exe mcp`（pid 44472，未触碰），CDP 已关闭。
- 证据目录：`C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-s2fix2`、`e2e-s2fix3`、`e2e-s2fix4`（各含 `summary.json`、`video-dialog-samples.json`、`video-baseline.json`、`endurance-rvfc.json`、`confirm-dialog*`、`s1-*`、日志等）；日志 `C:\Users\25563\AppData\Local\Temp\opencode\e2e-s2fix{2,3,4}.log`。

## 仍未完成（进行中）

- Grant 复用（`media.stop` → `media.start` 不再弹授权框、指示窗从首帧排除）与慢 UIA（≥3s 延迟 fixture）期间视频连续性真实 E2E 已委派专用测试 subagent 执行，结果待回报。
- 5 分钟连续 `requestVideoFrameCallback` 稳定性/最大帧间隔、性能基线 JSON、Job Object/强杀 helper/runtime 生命周期验收待执行/记录。
- 最终干净状态全量 Go 回归（含既有模态测试）与文档/执行计划/history 收尾待完成。
