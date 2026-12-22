## [2026-12-22 23:40] | Task: 半双工 L1 真实设备 E2E 复验与测试 harness 清理修复（stub-frame-push）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户指示：“分两条路：1. 完成全双工相关代码，但是不进行真实测试 2. 完成半双工相关代码和真实测试”。本记录为 **Lane 2（半双工真实测试）**；Lane 1 见 `20261222-2340-skydive-full-duplex-audio-uplink.md`。

### 🛠 Changes Overview
**Scope:** 未修改半双工产品代码；仅测试脚本清理修复（`scripts/tests/skydive/stub-frame-push.mjs`，未暂存/未提交）+ 用当前 Go 源码重建 ignored 的 `apps/OpenComputerUseWindows/dist/windows/amd64/skydive-agent-host.exe`（不提交）+ 仓库外真实 E2E 证据 + 文档追加。

**Harness 修复：**
- `scripts/tests/skydive/stub-frame-push.mjs`：清理阶段改为从 `lib/harness.mjs` 导入 `splitUnrelatedNpmMcpProcesses`，把全局安装的无关 npm `open-computer-use.exe mcp` 进程从 `remainingNewProcesses` 中分离（**绝不杀死**），记录 `remainingUnrelatedNpmMcpProcesses`，`cleanupOk` 仅检查本测试自有进程。原因：首次 `off` 运行中途新生成了一个无关 npm MCP 进程，导致 `cleanupOk` 误报失败（产品检查均通过）。

**构建：**
- 重建 ignored 的 `dist/windows/amd64/skydive-agent-host.exe`（当前 Go 源码；11,059,200 字节，2026-12-22 23:26:26；不提交）。

### 真实设备 E2E 证据（仓库外 OS 临时目录 `skydive-test/`，不提交；仅相对名）
- `frame-push-window-final2-20261222-233751`：`passed=true`、`failedChecks=[]`；window 3000ms/3 帧；usage `turnsStarted=1`/`turnsCompleted=1`/`providerSteps=2`/`imagesRequested=2`/`imagesReceived=6`；`cleanupOk=true`、`remainingNewProcesses=[]`。
- `frame-push-off-final2-20261222-232744`：`passed=true`、`failedChecks=[]`；0 图片请求/0 图片部分；清理 OK。
- `frame-push-latest-final-20261222-232627`：`passed=true`、`failedChecks=[]`；2 次图片请求/2 帧；清理 OK。
- `stub-batch-actions-final2-20261222-232835`（回归）：`passed=true`、`failedChecks=[]`；usage `turnsStarted=1`/`turnsCompleted=1`/`providerSteps=2`；清理 OK。
- **失败与重试说明**：
  - 首次 `off` 运行 `frame-push-off-final-20261222-232627` 仅 `cleanupOk` 失败，原因是无关 npm MCP 进程（pid 49920）中途出现；修复 harness 过滤后重跑（`frame-push-off-final2-20261222-232744`）通过。
  - 首次批量动作运行 `stub-batch-actions-final-20261222-232809` 因原生采集授权对话框竞态报 `runtime/media_start_failed`（`media/denied`），重试 `stub-batch-actions-final2-20261222-232835` 通过；属测试环境对话框竞争，非产品缺陷。
- **无真实模型 E2E**：`OCU_MODEL_API_KEY` 缺失；未使用真实 API key、未发起真实 provider 网络调用（仅确定性 stub LLM）。

### 验证命令与结果
- `node --check scripts/tests/skydive/stub-frame-push.mjs`：exit 0。
- Go 全量验证通过（Orchestrator/实现泳道）：`gofmt` clean、`go vet ./...` exit 0、`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过、legacy `TestLegacyMCP` 通过（`go test -race` 未跑，CGO disabled）。
- `git diff --check` exit 0；文档/历史扫描无绝对机器路径与密钥。

### 残余限制
- 半双工 L1 仍仅 host 编排、无 L2 原生全双工/流式输入；`window` 默认 3 帧（最多 8）、100% 缩放下字节可能较大；无真实模型网络 E2E（凭据缺失）；`runtime.ps1` 未改、v0.1/legacy 不变；真机结果依赖本机交互式桌面，证据不提交。
- 仅修改测试脚本清理逻辑与重建 ignored host 可执行文件；产品 Go 代码（`agentbackend`/`agentopenai`/`rtproto`/host）未在本 lane 改动。

### Files
- 修改（未提交）：`scripts/tests/skydive/stub-frame-push.mjs`；ignored `apps/OpenComputerUseWindows/dist/windows/amd64/skydive-agent-host.exe`（重建，不提交）
- 文档：`docs/design-docs/skydive-realtime/14-requirements-priorities.md`、`15-next-phase-requirements-baseline.md`、`23-realtime-model-integration.md`、`README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md` 追加 2026-12-22 23:40 记录；本 history。
