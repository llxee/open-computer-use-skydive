# Skydive 真实模型 E2E：DeepSeek V4.1 Flash（MR-1 / 协议 v0.2）

日期：2026-12-20

## 用户请求

> 继续，我准备使用ds4.1f进行真实模型测试

背景：此前在用户解除静态约束后，已完成 `e2e`/`actions-text`/`protected-negative`/`job-object-kill`/`grant-reuse`/`slow-uia` 真实设备 E2E 与 `runtime serve/status/stop` 验证并提交 `bb3bf8d`（MVP 基线 tag `skydive-mvp-2026-12-20` 未变）。本轮补齐真实模型提供方、真实运行时控制传输与真实模型端到端测试，并保持既有 v0.1 控制面行为不变。

## 实现内容

### 1. 真实模型提供方 `internal/agentopenai`

- 新增 `apps/OpenComputerUseWindows/internal/agentopenai/provider.go` 与 `provider_test.go`，实现 `agentbackend.ModelProvider`。
- 默认端点 `https://opencode.ai/inference/go/openai/v1/chat/completions`、默认模型 `deepseek-v4.1-flash`（OpenCode Go 路由；`chat/completions` 若 base 已带则不重复拼接）。
- 请求头：`Authorization: Bearer <Credential.Reveal()>`、`Content-Type`、`User-Agent`、`x-opencode-session`（每 Provider 随机稳定 16 字节 hex 会话 ID；OpenCode Go 端点缺少该头会返回 400）。
- 请求体：OpenAI-compatible Chat Completions `tools` + `tool_choice: "required"`（`perform_action`、`request_images`、`finish`）；系统协议说明 + `ProviderRequest.Instructions` + 用户任务 + 结构化观察（`snapshotId`/revision/`windowId`/text/UIA `elements` JSON 行/图片元数据或 data URL）+ 动作/结果上下文。
- 解析单个 `tool_calls[0].function.arguments`（或内容 JSON fallback），拒绝多 tool call；支持 `finish` 非空 `finalAnswer`；usage 映射 `prompt_tokens`/`completion_tokens` → `ProviderUsage`；错误体/错误消息截断并用凭据替换 + `localstate.RedactText` 脱敏；不打印请求体或密钥。
- 真实 API 预检确认：端点/模型可用，tools 与 `tool_choice=required` 可返回合法 tool call；`x-opencode-session` 必需。密钥仅从本地 OpenCode `opencode-go` 凭据或环境读取，未写入仓库/日志/证据。

### 2. Windows named-pipe `ControlTransport`

- 新增 `internal/runtimeadapters/pipe_transport.go`、`pipe_transport_windows.go`、`pipe_transport_other.go`、`pipe_transport_errors.go` 与 `pipe_transport_windows_test.go`。
- `DialWindowsPipe` 读取 owner-only `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json`（限制 16KiB、校验 `pipeName` 为 `\\.\pipe\...`、protocol `0.1`、token 长度/字符、`runtimePid>0`），使用 `go-winio` 连接 named pipe，首帧 `hello`（token/role/clientName/protocolVersion）鉴权并校验 hello result。
- 后续为换行 JSON-RPC 2.0：严格 UTF-8/JSON 解析、64KiB 帧上限；并发安全请求 ID、逐请求超时、响应按 id 路由、通知按订阅 channel 非阻塞分发（队列满保留最新）、关闭/断连一次性清理所有 pending/订阅；`pipeRPCError` 暴露 `ocuCode` 且错误文本脱敏有界。
- 单测使用真实 winio named pipe server 覆盖 hello 鉴权、请求/通知、分帧/畸形/超限/超时/关闭清理等。

### 3. 真实模型 controller host `cmd/skydive-agent-host`

- 新增 `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`。
- 连接 controller pipe，发送 `initialize`（`specVersion: "0.2"`，profile `io.opencomputeruse/realtime/v1`）→ `session.start` → `media.start {scope:{kind:"primaryMonitor"}}`（等待 Electron 原生采集授权）→ 构造 `runtimeadapters.AgentRuntimeAdapter`（`WindowID` 选项）与 `agentopenai.Provider` → `agentbackend.New`（system prompt/instructions、max steps）→ `SubmitInput`。
- 订阅 backend 状态，只打印固定安全 `EVENT ...` 行（连接/runtimePid、initialized、session/media、state 枚举、turn_completed/failed、安全错误码/文本）；不输出任务正文、观察内容、动作内容、凭据、endpoint token。
- 结束时写入本地 `--result-file`（`ok/provider/model/specVersion/finalAnswer/errorCode/errorMessage/state/turnStatus/usage/runtimeState`）；`runtimeState` 映射 `runtime.state` 的 `runtimePid/version/protocolVersion/session{sessionId,epoch,phase}`；尽力 `media.stop` + `session.stop` 并关闭 transport。

### 4. 观察元素/窗口与 v0.2 空图修复

- `internal/agentbackend/runtime.go`：`ObserveRequest.WindowID`；`Observation.WindowID`、`Observation.Elements []ObservationElement`（Index、RuntimeID、ControlType、AutomationID、NameDigest、Frame、WindowHandle，均非 JSON 暴露）；`Observation.String()` 保持原安全格式。
- `internal/runtimeadapters/runtime_adapter.go`：`AgentRuntimeOptions.WindowID` 默认窗口回退、`observeParams.windowId`；解析 `windowId` 与 `elements`，严格校验索引/rect/metadata 边界并拒绝负 windowId/畸形元素（测试 `observe_elements_test.go`）。
- `internal/runtimecmd/rt_v2_windows.go`：`images.pull` 即使在零帧时也调用 `rtproto.PlanImageTransfer`，使 `manifest`/`chunks` 序列化为 `[]` 而非 `null`（`rt_v2_windows_test.go` 断言），修复适配器在空图上的解析失败。

### 5. Electron UI-only 模式与 harness/脚本

- `clients/electron/src/main.js`：新增 `OCU_ELECTRON_UI_ONLY=1`，`ACTIVE_RUNTIME_ROLES=['ui']`，仅连接 `ui` 管道（跳过 controller/renderer 协商）；`getAuthenticatedControllerAttempt` 在 UI-only 下返回 null。默认未设置时仍为 `controller`+`ui` 双角色，既有流程未变。仍由 main 处理 `ui.captureConsent`/`ui.confirm` 原生对话框及采集前状态卡/指示窗准备。
- `scripts/tests/skydive/lib/harness.mjs`：构造器支持 `electronEnv` 并传给 Electron 子进程；`real-model.mjs` 使用。
- 新增 `scripts/tests/skydive/real-model.mjs`：构建/使用 `skydive-agent-host.exe`；读取 `OCU_MODEL_API_KEY` 或本地 `opencode-go` 凭据并仅经子进程环境传入；启动 runtime、WPF 受保护 fixture、UI-only Electron；先启动 consent `dialog-driver.ps1`（`+{TAB}{ENTER}`），host 状态到 `awaiting_consent` 时启动 confirm `dialog-driver.ps1`；捕获 host 状态与结果、fixture 状态/点击文件；核对模型/提供方/spec 0.2/usage/providerSteps/action/consent/两个 dialog `phase=sent`/`verifyClicks=1`/`lastEvent=verify_click`/标题/点击文件/清理与无残留进程；输出 `real-model-summary.json`（不含密钥）。
- 脚本修复：变量提升避免结算作用域错误；`runtimeSessionPhase` 按实际 `streaming` 判定；host `runtimeState` 映射修正。临时调试 `OCU_AGENT_DEBUG_ACTION` 输出仅用于定位，最终 host 构建已移除。

## 真实设备验证结果

命令（仓库根目录，使用当前工作树重建的 runtime 1.1.7 与 host）：

`node scripts/tests/skydive/real-model.mjs --out <TEMP>\opencode\skydive-test\real-model-7 --host-exe dist\windows\amd64\skydive-agent-host.exe`

- 结果：exit 0，`passed=true, failedChecks=[]`。
- 链路：runtime serve → WPF fixture (`OCU Skydive Real Model Fixture`) → Electron UI-only + CDP → `skydive-agent-host` controller；protocol `initialize` 协商 spec `0.2`；采集授权对话框与受保护目标确认对话框均 `phase=sent`、`exit=0`。
- 模型：`opencode-go` / `deepseek-v4.1-flash`；2 个 provider steps；`actionsSubmitted=1`、`consentsRequested=1`、`inputTokens=5690`、`outputTokens=173~247`；`finalAnswer` 确认点击 `verifyButton` 已送达。
- 效果：action `ok/delivered`；fixture `verifyClicks=1`、`lastEvent=verify_click`、title `OCU Skydive Real Model Fixture Clicked`；`fixture-clicked.txt` 写入 `clicked ...`；runtime.state `session{phase:"streaming",epoch:1}`。
- 清理：Electron/fixture/runtime 退出；endpoint 与临时 protected config 移除；无 helper/新进程残留；CDP 不再响应；既有无关 npm mcp 进程（pid 44472）保持未触碰。
- 图片路径：每次 backend 自动请求 `images.pull` 得 0 帧（`imagesRequested=2`、`imagesReceived=0`，`image_tap_not_wired`/`chunked_resource_not_wired`），模型依据 UIA `elements` 中 `automationId=verifyButton` 的 `elementIndex=5`/`snapshotId=snap_1` 完成任务，未宣称图片采集可用。
- 重复：`real-model-4/5/6/7` 连续 4 次 PASS；调试期间 3 次记录到的动作一致为 `type=click target{kind=element,snapshotId=snap_1,elementIndex=5} params{button=left,clickCount=1,method=auto}`。
- 异常保留：`real-model-3` 在模型首次动作提交时 `actions.append` 被 runtime 拒绝，host 报 `agent/action_delivery_unknown`，未弹确认、未点击且清理干净；随后 4 次未复现，保留待查（当时未启用调试输出，无法确认模型具体非法字段）。另 `real-model-2` 已完成真实点击/确认，仅因脚本检查 runtime phase 期望 `attached`（实际 `streaming`）被脚本判 FAIL，修正后重新运行通过。

## 静态验证

- Go（`apps/OpenComputerUseWindows`，Go 1.26.1，`GOTOOLCHAIN=local`）：`go build ./...` exit 0、`go vet ./...` exit 0、`gofmt -l internal cmd` 0 未格式化；`go test ./internal/... -count=1` 全通过（`agentbackend`、`agentopenai`、`runtimeadapters`、`runtimecmd`、`localstate` 等）；`go test . -run TestLegacyMCP -count=1` ok。
- Node/脚本：`node --check` 通过（Electron main、harness、real-model）；Node 测试 73/73（node-repl 63 + supply-chain 10）；`Test-SupplyChainStatic.ps1` 87 项通过；`git diff --check` 通过（仅 CRLF 提示）。
- 构建产物（不提交）：`dist/windows/amd64/open-computer-use.exe`、`skydive-agent-host.exe`（以及 `apps/OpenComputerUseWindows/dist/...` 本地同步）已重建验证；真实测试证据位于仓库外 `%TEMP%\opencode\skydive-test\real-model-*`。

## 未完成 / 未验证

- native helper Image Tap / H.264 decoded image tap 与真实图片 bytes/chunked resource 传输未接入；`images.pull` 仅返回空/内存元数据，模型只走 UIA 元素回退。
- `media.configure` 仍未下发重配 helper 采集/编码器。
- 真实模型取消/抢占、多步错误恢复、多 provider/其他模型未验证；`real-model-3` 异常待查。
- Windows overlay/input 原生 hooks、runtime 本地状态持久化接线、状态卡自身 WGC 像素采样、硬件 H.264 MFT、真实签名/MSIX 安装与交互式 CI 仍未完成。
