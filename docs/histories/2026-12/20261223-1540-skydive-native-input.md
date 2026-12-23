## [2026-12-23 15:40] | Task: 让 Windows 日常助手优先使用原生键鼠

### Execution Context
* Agent ID: OpenCode orchestrator
* Base Model: gpt-6.3-astra
* Runtime: Windows amd64 / Go 1.26.1 / PowerShell / Electron

### User Query
> 打开浏览器查找在线游戏时触发无进展保护。优先保证模型能通过截图、鼠标和键盘操作电脑，自己唤出隐藏任务栏、点击最小化程序的图标；Observe 只作可选加速。

### Changes Overview
- 默认未固定窗口的日常文本模式只给模型主屏图像、桌面范围、前台和操作反馈。只做单步输入，保留按需取图与结束。设置可独立保存控件加速偏好，关闭自动帧、固定窗口和实时语音保持原路径。
- v0.2 独立扩展协商，未启用时不接受 `focused`。原生桌面观察跳过 shell 控件扫描，保留命中和权限核验。键盘只取当前焦点标识，观察、预检、授权后和发送时验证，拒绝焦点漂移、密码及不可验证的目标；使用 SendInput，未知派发不重放。
- 控件模式标注不可选择的窗口及固定拒绝分类。未加入直接恢复窗口的系统调用，未修改防空转阈值。

### Design Intent
旧日志记录四次窗口选择但只有一次桌面观察，零输入；只读复查时浏览器已最小化，旧日志不足以确定每次拒绝原因。将控件发现从默认输入链路移除，不把缺少可用控件当成无法操作鼠标的理由。

### Files Modified
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/`、`internal/{agentopenai,agentbackend,runtimeadapters,rtcore,rtproto,runtimecmd}/`、`runtime.ps1` 及聚焦测试。
- `clients/electron/src/`、`scripts/node-repl/daily-model.test.mjs`、`scripts/tests/skydive/`、`docs/SECURITY.md`、`docs/design-docs/skydive-realtime/24-daily-use.md`。

### Verification
- 真实模型只使用合成桌面和带文字的任务栏按钮，不接触用户浏览器。初次隐藏任务栏画面误点空白；加入主屏实际底边坐标后，复测输出底边悬停和可见目标内点击。仅两幅图，不能据此推断真实图标识别率。
- 重建 runtime 和 host。最终版本 `daily-use.mjs --mode native` 两次通过：本地模拟模型使用测试窗口的输入框中心，四次决策为点击、键入、Enter、结束。窗口收到准确文本和一次 Enter。移除无需确认时重复的第二轮预检后，最后一次键入 5007 ms、Enter 4470 ms（此前 8005/7552 ms）。`--mode enter` 控件加速回归也通过。
- `--mode taskbar` **未通过**：本地模拟模型底边悬停已送达，下一帧更新，任务栏可见高度达到检测门槛，但测试探针未识别独有的四色图标（`marker_not_found`），没有点击，切回最小化应用尚未验证。测试清理通过。
- `go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`、`go test . -run TestLegacyMCP -count=1 -timeout 240s`、`go vet ./...`、变更 Go 文件格式、JS/PowerShell 语法与 `node --test scripts/node-repl/*.test.mjs`（164/164）通过。
- 追加禁用 Observe 的 v2 运行路径：设置默认勾选“禁用 Observe（仅截图和原生键鼠）”；Native provider 只暴露 `perform_action`/`finish`，自动帧绑定最小输入安全快照，Observe RPC 和显式图片请求均拒绝；固定窗口/实时模式仍不强行启用 Native。
- 最终隔离 E2E 证据目录为仓库外 `%TEMP%\opencode\skydive-test\native-20261223-162109`，`PASSED=true`、`cleanup=True`。日志 `turn_metrics observations=0`、`image_requests=4`，4 个 `model_step` 均为 `native_input=true auto_frames=1 explicit_frames=0`，无 `observe_window`/`request_images`；测试窗口确认单次点击、18 字符文本和一次 Enter。Node 全量回归更新为 165/165；Go 全量测试、legacy MCP、`go vet ./...` 均通过，两个 dist 可执行文件已重建。
- 用户后续复现长任务中断：step 32 click 只有 `action_started`，无 `action_finished` 或 `RESULT`，其后固定无结果关闭事件和退出码 0。只凭原日志不能确认发送状态/触发者；按坐标与 PID 复核在运行中 Electron 停止浮窗范围内，因此加实时命中窗口保护及 UI 中断来源；未发送真实输入或关闭用户进程。普通 Native click 省略 `waitForWindowMs` 时改为 0ms；Native tool_error 另记录固定拒绝分类，不记录模型参数/错误原文。Node 167/167、全量 Windows Go 包、`go vet ./...` 通过；runtime 与 host 已重建，renderer 代码待 Electron 正常重启后生效。保护通过 Win32 实际命中窗口标题精确识别停止浮窗；虚拟桌面 fixture 覆盖 `Invoke-RealtimeDesktopAction` 命中保护，确认 button-down 之前第二次实时校验失败关闭。
- 随后两个长任务失败：运行根 `dist` 实际仍加载 16:18 的旧程序（上一轮构建误写到 `apps/OpenComputerUseWindows/dist`），因此没有新的点击默认值、停止浮窗守卫和 taskbar 提示词。旧日志显示任务 1 反复 hover 底边、缺失 `params`/错误使用 `move.durationMs`、`type_text` 派发后 unknown；任务 2 连续 6 次 `tool_error` 零动作后 loop guard。Native 提示词现明确打开未运行程序的窗口 Run 流程（`win+r`、分步输入、`shell:AppsFolder` 回退），移除每轮强制 hover 底边；Provider 侧新增参数纠错并保留不泄露文本；`runtime.ps1` 支持单 Win 修饰键组合焦点切换，单独裸 `win` 或空参数错误改为 `action/invalid_target`。PS 焦点/组合键测试与 Provider 测试、全量 Go/Node 回归通过。构建产物最终覆盖到根 `dist`（运行中 runtime 使用旧映像，需关闭 Electron 并重启 launcher；host 空闲路径可直接更新）。真实 Run 启动尚未实机复测。
