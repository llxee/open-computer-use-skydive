## [2026-12-23 00:05] | Task: 本地持久化 OpenCode Go key（不入 git）、默认模型改为 subq-savant-1.4-free、真实模型 E2E 通过

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户提供了一个 OpenCode Go key（密钥值不写入仓库、证据、文档、日志或本记录），并指示：“使用这个密钥…将密钥持久化到本地，但是不要加到git追踪。默认模型请使用subq savant 1.4 free”。

### 🛠 Changes Overview
**Scope:** 代码/脚本改动已存在于工作树（未暂存/未提交）：本地凭据持久化（仓库外、非 git 追踪）+ 默认模型改为 `subq-savant-1.4-free`（Go provider 默认 + 两个真实模型脚本默认 + 测试 README 文案）；重建 ignored host 可执行文件；运行真实模型 E2E；文档追加。未改协议/Electron/冻结 v0.1/v0.2；未把任何密钥值或前缀写入仓库/证据/文档/日志。

**本地凭据持久化（仓库外、非 git 追踪）：**
- 将 OpenCode Go key 写入用户本地 `~/.local/share/opencode/auth.json` 的 `opencode-go.key` 条目（仅描述路径与条目名，不记录值）；保留既有 `github-copilot`、`deepseek`、`opencode-go` 条目；密钥未打印，未写入仓库/证据/文档/日志。
- 既有 `real-model*.mjs` 脚本读取 `OCU_MODEL_API_KEY` 或该本地 auth 文件；本轮真实模型 E2E 使用本地 auth 文件、未设置环境变量密钥。

**默认模型改为 `subq-savant-1.4-free`：**
- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`：`DefaultModel = "subq-savant-1.4-free"`（host CLI 默认跟随）。
- `scripts/tests/skydive/real-model.mjs`：默认 `model` 改为 `subq-savant-1.4-free`。
- `scripts/tests/skydive/real-model-overlay-reply.mjs`：默认 `model` 与用法注释改为 `subq-savant-1.4-free`。
- `scripts/tests/skydive/README.md`：real-model 小节默认模型文案改为 `subq-savant-1.4-free`。

**构建：**
- 从当前 Go 源码重建 ignored `apps/OpenComputerUseWindows/dist/windows/amd64/skydive-agent-host.exe`（11,059,200 字节，2026-12-23 00:00:40；不提交）。

### 验证与真实模型 E2E
- 已运行并通过（实现泳道/Orchestrator）：`gofmt` clean；`go vet ./...` exit 0；`go build ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过；`node --check` 两个 real-model 脚本 exit 0；Node 121/121 pass；`go test -race` 未跑（CGO disabled）。
- 真实模型 E2E（`real-model.mjs --host-exe ... --out <temp>`，使用本地 auth 文件与默认模型；证据在仓库外 OS 临时目录 `skydive-test/`、不提交）：证据目录 `real-model-subq-key-20261223-000045`，`passed=true`、`failedChecks=[]`；host result `model=subq-savant-1.4-free`、`provider=opencode-go`、`ok=true`；usage `turnsStarted=1`/`turnsCompleted=1`/`providerSteps=2`/`imagesRequested=2`/`imagesReceived=2`/`actionsSubmitted=1`/`consentsRequested=1`；模型点击 Verify Click 一次、原生确认对话框已应答、清理 OK；证据密钥扫描 clean，证据/日志无密钥。
- 真实模型 overlay 回复 E2E（`real-model-overlay-reply.mjs --host-exe ... --out <temp>`，使用本地持久化 auth key 与默认模型 `subq-savant-1.4-free`；证据仓库外、不提交）：证据目录 `real-overlay-reply-subq-key-20261223-000439`，`passed=true`、`failedChecks=[]`；host result `model=subq-savant-1.4-free`、`provider=opencode-go`、`ok=true`；`user_reply` 中断路径（`turn_superseded`/`new_input_interrupt`）与清理 OK；证据密钥扫描 clean，无密钥写入。

### 残余限制
- 本地 auth 文件是机器本地文件、在 git 之外、未备份；换机/清理需重新提供凭据。仓库内不保存任何密钥。
- 默认模型改为 `subq-savant-1.4-free` 后，real-model E2E/CLI 默认使用该免费模型；此前 DeepSeek 相关证据保留为历史记录（不再代表当前默认）。
- `subq-savant-1.4-free` 返回加密 reasoning，思维摘要文本仍不可用（既有 H-9 限制不变）；该模型下 H-9 摘要文本仍无真实模型 E2E。
- 无全双工真实 provider/设备测试（缺少 realtime 凭据与 host/runtime/Electron 实时接线）；全双工能力保持 `degraded`/`not_configured`，不报 `available`；半双工默认路径与 v0.1/legacy 行为不变。

### Files
- 修改（未提交）：`apps/OpenComputerUseWindows/internal/agentopenai/provider.go`、`scripts/tests/skydive/real-model.mjs`、`scripts/tests/skydive/real-model-overlay-reply.mjs`、`scripts/tests/skydive/README.md`；ignored `apps/OpenComputerUseWindows/dist/windows/amd64/skydive-agent-host.exe`（重建，不提交）
- 仓库外本地凭据：`~/.local/share/opencode/auth.json`（非 git 追踪，不提交）
- 文档：`docs/design-docs/skydive-realtime/14-requirements-priorities.md`、`15-next-phase-requirements-baseline.md`、`README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md` 追加 2026-12-23 00:05 记录；本 history。
