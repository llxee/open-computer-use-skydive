# Skydive 实时 MVP：真实 Electron E2E、缺陷修复与基线与向量收尾

日期：2026-12-19

## 目的与范围

在 2026-12-17 真实 helper/runtime 管道验证基础上继续推进 MVP，完成并实测：

- 真实 Electron 45.7.0 参考宿主 ↔ 真实 `runtime serve` ↔ 原生 helper 的端到端链路（真实 WebRTC/DataChannel H.264 视频解码、采集授权原生对话框、受保护目标原生确认对话框、指示窗像素排除）；
- 验证中暴露的真实缺陷修复与回归测试；
- Go/Node v0.1 共享协议向量消费、legacy MCP golden 样本、Windows Node 既有红项修复。

本轮仍**未**执行 S1 抓包与候选策略冻结、S2 完整 helper 链路验收、硬件 H.264 MFT 实测、原生对话框像素排除与性能基线 JSON，因此不宣称 `12-mvp.md` §7.1 完整验收。

## 真实 Electron E2E 证据

环境：Node v24.11.0，Go 1.26.1（临时目录解压引导），Electron 45.7.0，runtime `version=1.1.7`，原生 helper `0.1.0`（`dist/windows/amd64/`）。Electron 以 `--remote-debugging-port=9222` 启动；临时 CDP 驱动脚本位于系统临时目录，未入库。

### 1. 控制面与媒体

- controller/ui 命名管道 hello 认证通过；`initialize` 协商 `io.opencomputeruse/realtime/v1` v0.1，`ping` 往返成功；`session.start` 创建会话（如 `ses_1f51a4c4adedf5f8`、`epoch=1`）。
- renderer 表单触发 `media.start` → Electron main 弹出原生采集授权对话框；UI 管道 `ui.captureConsent` → `ui.decision allow` 后 `media.start` 返回 `state=streaming`、`captureBackend=wgc`、`encoder=h264_sw`、actual `1920x1200@30fps/5000kbps`。
- 原生采集授权对话框键盘自动化结果：`Enter` = 拒绝，返回 `media/denied`（`details.reason="denied"`，不启动采集）；`+{TAB}{ENTER}` = 允许，进入 `streaming`（需在对话框位于前台时发送；指示窗与主窗标题均非对话框，自动化脚本须按窗口尺寸/标题排除）。
- `<video>` 真实解码：`videoWidth=1920`、`videoHeight=1200`；`requestVideoFrameCallback` 帧计数持续推进（一次连续采样约 1652→3942），报告 FPS 约 43–57，`currentTime`/`mediaTime` 递增；`notifications/frame.meta` 随关键帧/几何更新。
- `media.stop` → `stopped`，采集指示窗销毁，helper 退出；`session.stop` → `ended`。
- renderer 观察表单调用 `observe` 成功返回真实窗口快照（`snap_*`、`observationRevision` 递增、elements 表）；实时动作表单在 streaming 期间提交 `click` 元素动作成功：fixture 点击文件写入 `clicked 2026-12-19T21:44:47...`，`notifications/action.result` 为 `status=ok`、`delivery=delivered`。

### 2. 修复：采集指示窗被 WGC 编码进视频

- 现象：修复前在主显示器物理坐标指示窗区域采样视频帧（指示窗 DIP `screenX=1424,screenY=999,276x63`，显示缩放 1.125 → 物理约 x1602..1912/y1124..1194）：红色圆点像素在 x1627..1639,y1150..1162 共 141 个红像素；指示窗底色区域约 15585 像素均值 `(41.8,47.6,57.3)`，而背景 `(17.5,17.5,17.5)`。
- 修复：`clients/electron/src/main.js` 的 `createCaptureIndicatorWindow` 内调用 `win.setContentProtection(true)`（容错 try 块），使指示窗不进入 WGC/桌面采集画面。
- 复测：重启 Electron 后同一区域采样均值 `(22.8,22.8,22.8)`、红像素 0、指示窗颜色像素 0；同时指示窗仍存在（`screenX=1424...`）且媒体保持 `streaming`。指示窗像素排除已实测通过。
- 未验证：原生采集授权对话框/受保护目标确认对话框是否进入视频帧仍未做像素级排除验证（S2 待办）；`setContentProtection` 对原生对话框不适用，需按 S2 结论决定是否接受或调整交互/采集策略。

### 3. 修复：受保护目标确认通过后恒报 `safety/consent_stale`

- 现象：真实受保护目标确认对话框（`protectedTargets` 配置 `%LOCALAPPDATA%\OpenComputerUse\protected-targets.json`，测试用 `processName=powershell`、`windowTitle=OCU Real Verify Fixture`）允许后，Go 侧复查恒返回 `safety/consent_stale`。
- 根因：`internal/runtimecmd/rt_actions_windows.go` 的 `validateTargetAgainstObserved` 把 `FocusedSummary` 纳入目标身份比较；Electron main 原生确认框抢占焦点，关闭后目标窗口 `focusedSummary` 由 `pane Verify Click` 变成空字符串，而窗口几何与元素身份未变。协议 §5.1 将 `focusedSummary` 作为提示性字段，不属于目标身份。
- 修复：移除 `FocusedSummary` 比较，保留窗口句柄/进程/几何/元素身份校验；新增回归测试 `internal/runtimecmd/rt_target_validation_windows_test.go` 的 `TestRealtimeTargetValidationIgnoresFocusChange`（仅焦点变化允许；窗口移动仍返回 `action/stale_target`）。
- 复测：使用临时 WPF fixture（`powershell.exe`，窗口标题 `OCU Real Verify Fixture`，UIA `ControlType.Button`、`automationId=verifyButton`）与真实 Electron/runtime：`observe` 返回 `snap_3`、3 个元素（Button 位于 index 1）；提交动作流时弹出原生“受保护目标确认”对话框（自动化 `SENT hwnd=1444844 keys=+{TAB}{ENTER} at=2434ms`）；允许后动作结果 `st_3_3be3d20495:0 click ok delivered`，WPF 窗口标题变为 `OCU Real Verify Clicked`，点击文件写入 `clicked 2026-12-19T21:55:55.7447406+08:00`。
- 测试中临时 `protected-targets.json` 已删除（测试前不存在）；临时 fixture/驱动脚本与进程、Electron、runtime、helper 已清理，endpoint 已移除。
- 已知限制：此前临时 WinForms fixture 的按钮在 UIA 中暴露为无 InvokePattern 的 `ControlType.Pane`，`click auto` 退回向 HWND 投递鼠标消息；确认框关闭后焦点回到 Electron main，后台投递消息未触发 WinForms 按钮点击但动作仍返回 `ok/delivered`（真实 UIA Button 的 WPF fixture 不受影响）。该背景 posted-click 语义与现有 legacy 行为一致，后续如需严格控制应在写动作前增加前台校验或改进合成 fixture。

## 共享向量、legacy golden 与 Node 基线

- **Node 共享协议向量**：新增 `scripts/node-repl/realtime-protocol.mjs` 与 `scripts/node-repl/realtime-protocol.test.mjs`，纯 ESM，实现严格 UTF-8/NFC、canonical JSON + HMAC digest、严格 JSON + action schema 解析、LineBuffer，并消费 `apps/OpenComputerUseWindows/testdata/realtime/{canonical-digest,action-schema,stream-lines}.json` 全部用例。
- **legacy MCP golden**：新增 `apps/OpenComputerUseWindows/legacy_mcp_golden_test.go` 与 `testdata/golden/legacy-mcp/` 固定样本，锁定未协商实时 profile 时的 `initialize`、`tools/list`、未知/无效 `tools/call`、`ping`、未知方法及 `runMCP` stdio 帧行为。
- **Windows Node 基线红项修复**（只改测试/夹具，不改生产代码）：
  - `scripts/node-repl/ocu-config.test.mjs`：按 `path.join` 统一路径期望，并在 Windows 跳过 POSIX `0o600` 权限模式断言；
  - `scripts/node-repl/open-computer-use-cli.test.mjs`：Windows fixture 使用 `process.execPath`，通过仅测试用 preload 钩子为固定 `['mcp']` 参数提供假 MCP，并传递 fixture 环境；
  - `scripts/node-repl/open-computer-use-repl.test.mjs`：为 stdin 添加错误监听以吸收晚到的 EPIPE。
- 结果：`node --test scripts/node-repl/*.test.mjs` → exit 0，**55 tests / 55 pass / 0 fail**（含 3 项新增向量测试）；`node --check` 对新增 `.mjs` 退出 0。`scripts/tests/app-variant.test.mjs`（调用 POSIX shell 脚本）仍按平台限制未改动。

## 本轮最终验证（清理进程后干净状态）

在 `apps/OpenComputerUseWindows`、`GOTOOLCHAIN=local`、Go 1.26.1：

- `gofmt -l main.go internal/runtimecmd internal/rtcore internal/helperipc internal/realtimewebrtc` → 无输出
- `go build ./...` → exit 0
- `go vet ./...` → exit 0
- `go test ./... -count=1 -timeout 240s` → exit 0：主包 `ok 60.752s`、`helperipc` `ok 0.499s`、`rtcore` `ok 0.053s`、`runtimecmd` `ok 0.133s`（`realtimewebrtc` 无测试文件）
- `runtime.ps1` PowerShell parser → `PARSE_OK`
- `node --test` 全部 `scripts/node-repl/*.test.mjs` → 55 pass / 0 fail
- Node/Go 侧共享向量来自同一 `testdata/realtime/` 目录，均通过。

## 仍未验证 / 已知缺口

- **S1**：抓包证明无 STUN/TURN/外部地址流量、冻结候选过滤策略（当前仍为临时 loopback-only）未完成。
- **S2**：真实 helper 全链路验收、慢 UIA（≥3s fixture）期间视频连续性、确认框像素排除结论回写 ADR 未完成。
- **硬件 H.264 MFT**：`h264_hw` 仍因异步枚举有意跳过而 `degraded`（`hw_encoder_async_not_supported`）；仅实测软件编码 `h264_sw`。
- **长时间/性能基线**：`<video>` 连续 5 分钟 `requestVideoFrameCallback` 稳定性、最大帧间隔阈值、媒体无落盘文件系统快照、Job Object/强杀恢复、性能基线 JSON 均未系统执行。
- **可重复自动化**：真实 Electron E2E 目前为手工/临时 CDP 脚本验证，未接入 CI；`internal/realtimewebrtc` 无 Go 自动化测试文件。
- **legacy golden 覆盖范围**：已锁定 initialize/tools list/错误路径，但计划要求的代表性 `tools/call`（read/click/set_value）黄金样本及 `runtime status` 实时会话摘要仍待补。
- **后台 posted-click**：WinForms 无 UIA InvokePattern 按钮在非前台时不触发点击但协议仍回报 `ok/delivered`；真实 WPF/标准 UIA 控件不受影响，后续需评估是否增加前台校验。
