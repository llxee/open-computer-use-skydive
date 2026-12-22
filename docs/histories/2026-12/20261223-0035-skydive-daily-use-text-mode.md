## [2026-12-23 00:35] | Task: 内部日常试用阶段文本路径落地（Go 交互式 host + Electron 日常面板 + 启动器 + 日常 E2E；不打包）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户目标：“推进到内部日常试用阶段，同时添加语言操控路径… 本轮推进的目标为：在本机保证用户级别的基本可用，可以不打包，run起来能用就行。请多发子代理以保证实现速度”；随后澄清：“我的本机可用不包含全双工和直接音轨输入的部分，在我拿到的最终结果里可以没有这两个内容”。

### 🛠 Changes Overview
**Scope:** 代码/脚本改动已存在于工作树（未暂存/未提交）：新增本机可运行的**文本模式**日常试用路径（不打包）；未改冻结 v0.1/v0.2 协议与既有安全边界；未接入全双工/音频（按用户澄清）。

**Go 交互式 host（`apps/OpenComputerUseWindows/cmd/skydive-agent-host/{main.go,modes.go,main_test.go}`）：**
- 新增 `--interactive`：跨任务保持 runtime session/media/backend 存活；既有一次性 `--task` 行为不变。
- stdin JSON 行：`{"type":"task","task":"..."}` / `{"type":"text","text":"..."}`（trim、非空、≤8000 runes）、`{"type":"cancel"}`、`{"type":"quit"}`/EOF。stdout：`CAPABILITIES <json>`（`textInput:true, audioInput:false, audioOutput:false, transport:"text", provider, model, realtime:false`）、`EVENT ready`/`submitted`/`cancel_requested`/`idle`、每任务一条 `RESULT <单行 hostResult JSON>`；忙时返回 `host/busy`；清理关闭 backend/状态/回复 goroutine、overlay clear、`media.stop`、`session.stop`。实时/语音 flags 在本构建显式拒绝（不在本轮范围）。
- `internal/realtimelink/bridge.go`：新增可选 `BridgeConfig.OnEvent` 回调（+ 测试），additive 库 API，日常文本路径不使用。

**Electron 日常 UI（`clients/electron/src/daily/{daily-model.mjs,host-controller.mjs}`、`main.js`、`preload.cjs`、`renderer/index.html`、`renderer/renderer.js`、`renderer/styles.css`、`scripts/node-repl/daily-model.test.mjs`）：**
- 仅当 `OCU_DAILY_ENABLED=1` 或 `OCU_DAILY_HOST_EXE` 设置时启用日常模式；否则 `#daily-panel` 隐藏、既有 UI/测试不变。
- 默认隐藏 `#daily-panel`（顶部）：`#daily-capability`、任务输入框、`#daily-submit`、`#daily-stop`、`#daily-status`、`#daily-result`、`#daily-transcript`；文本任务输入 + Enter 发送（Shift+Enter 换行）/点击发送 + 停止 + 有界 transcript/result；无麦克风/语音/音频控件或代码。
- main 首次提交时懒启动 `skydive-agent-host --interactive`，把 `OCU_DAILY_MODEL/PROVIDER/API_ENDPOINT/WINDOW_ID/MAX_ELEMENTS/INSTRUCTIONS/MAX_STEPS/FRAME_PUSH` 改写为 host 参数；凭据来自 `OCU_MODEL_API_KEY` 或 `~/.local/share/opencode/auth.json` 的 `opencode-go.key`，仅经子进程 env 传递（不入日志/argv/renderer）；解析 `CAPABILITIES`/`RESULT`/`EVENT` 行协议（有界/清洗）；一次一个活动任务；取消写 `cancel`；退出写 `quit` 后有界强杀；host 退出清除能力/忙状态，下次提交重新拉起。preload 仅暴露窄方法 `getDailyState`/`submitDailyTask`/`cancelDailyTask`/`onDailyEvent`。
- Node 测试 `scripts/node-repl/*.test.mjs` 140/140 通过。

**启动器（`scripts/skydive-daily.mjs`；根 `package.json` script `"skydive:daily": "node ./scripts/skydive-daily.mjs"`）：**
- 单命令内部日常入口：解析 runtime/helper（`dist/windows/amd64/open-computer-use.exe` + 同级 `ocu-native-helper.exe`）、host（`dist/windows/amd64/skydive-agent-host.exe`）、Electron；复用已有 endpoint 或启动自有 `runtime serve`；以 UI-only（`OCU_ELECTRON_UI_ONLY=1`）+ `OCU_DAILY_ENABLED=1` + host 路径 + UIA text fallback env 启动 Electron；可选 `--model/--provider/--api-endpoint/--window-id/--max-elements/--frame-push` 映射为 `OCU_DAILY_*`；不记录密钥；不创建测试 fixture/`protected-targets`/dialog driver；仅清理自有 runtime/Electron；帮助文本仅文本模式（无语音/实时参数）。

**日常 E2E 脚本（`scripts/tests/skydive/daily-use.mjs`）：**
- runtime + WPF fixture + UI-only Electron 日常面板 + 交互 host；stub 模式（无真实 key）两个顺序任务 `DAILY_STUB_ONE_OK`/`DAILY_STUB_TWO_OK` 证明 host/session/media 复用与单次采集授权；real 模式使用本地持久化 auth key 与默认模型，执行只读前台窗口标题任务。

### 证据与验证
- 证据（仓库外 OS 临时目录 `skydive-test/`，不提交；仅相对名）：
  - `daily-use-stub-20261223-003032`：`passed=true`、`failedChecks=[]`；checks `dailyPanelVisible`/`firstResultOk`/`secondResultOk`/`stubRequestsTwo`/`consentDriverZero`/`capabilitiesTextMode`/`hostStillRunning`/`ownedHostStarted`/`cleanupOk`/`stubClosed` 全 true；清理 `runtimeExited`/`fixtureExited`/`electronExited`/`endpointAbsent`/`remainingHelperPids=[]`/`remainingNewProcesses=[]`。
  - `daily-use-real-20261223-003058`：`passed=true`、`failedChecks=[]`；结果 `OCU Daily Use Fixture`；能力 `opencode-go / subq-savant-1.4-free` 文本模式；consent driver 0；清理 OK；证据密钥扫描 clean。
  - `real-model-regression-20261223-003147`：既有一次性 `real-model.mjs` 回归 `passed=true`、`failedChecks=[]`；证据密钥扫描 clean。
  - `daily-launcher-20261223-003136`：启动器启动 runtime + Electron，记录 Electron pid，smoke 中强杀 Electron、停止自有 runtime、endpoint 不存在、无残留 runtime/helper；smoke 退出码 1 为强制 taskkill 的预期结果。
- 验证：`gofmt` clean；`go vet ./...` exit 0；`go build ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过；`node --check` main/preload/renderer/daily 模块/启动器/daily-use exit 0；`node --test scripts/node-repl/*.test.mjs` 140/140 通过；`go test -race` 未跑（CGO disabled）。重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（11,099,648 字节，2026-12-23 00:30:23）与 `dist/windows/amd64/open-computer-use.exe`（17,836,032 字节，2026-12-23 00:30:26）；不提交。测试后无残留 host/runtime/helper/endpoint。

### 残余限制
- 仅文本日常路径；**不含全双工、实时语音/视频会话或直接音轨输入**（按用户澄清）；无打包/安装器/签名；无模型/Provider 设置 UI（仅 env/CLI）。
- 启动器 smoke 强制结束 Electron，故其 smoke 退出码为 1（预期终止）；首次任务启动 host 并弹原生采集授权（每 host 一次；host 退出重启后需再次授权）；`subq-savant-1.4-free` 加密 reasoning，思维摘要文本仍不可用；真实日常测试为只读标题任务（未覆盖受保护目标确认）；交互式 CI 未建立。
- 全双工库层（`realtimelink` 适配器/音频/uplink）仍未接入 host/runtime/Electron，能力保持 `degraded`/`not_configured`，不报 `available`；v0.1/legacy 行为不变；`runtime.ps1` 未改。

### Files
- 修改（未提交）：`apps/OpenComputerUseWindows/cmd/skydive-agent-host/{main.go,main_test.go}`、`internal/realtimelink/{bridge.go,bridge_test.go}`、`clients/electron/src/{main.js,preload.cjs,renderer/index.html,renderer/renderer.js,renderer/styles.css}`、`package.json`；ignored `dist/windows/amd64/{skydive-agent-host.exe,open-computer-use.exe}` 重建（不提交）
- 新增（未提交）：`apps/OpenComputerUseWindows/cmd/skydive-agent-host/modes.go`、`clients/electron/src/daily/{daily-model.mjs,host-controller.mjs}`、`scripts/node-repl/daily-model.test.mjs`、`scripts/skydive-daily.mjs`、`scripts/tests/skydive/daily-use.mjs`
- 文档：新增 `docs/design-docs/skydive-realtime/24-daily-use.md`；`README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`14-requirements-priorities.md`、`15-next-phase-requirements-baseline.md`、`scripts/tests/skydive/README.md` 追加 2026-12-23 00:35 记录；本 history。
