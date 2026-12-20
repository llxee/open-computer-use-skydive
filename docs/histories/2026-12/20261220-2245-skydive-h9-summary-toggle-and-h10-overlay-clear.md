## [2026-12-20 22:45] | Task: 实现 H-9 思维摘要可选关闭与 H-10 模型侧 overlay clear

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `deepseek-v4.1-flash`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求完成两项后续收口（文档/实现收尾，仅静态与单元验证）：1）H-9 为思考摘要提供可选关闭开关，关闭后只保留“思考中”阶段、绝不伪造摘要；2）H-10 让模型可以通过 `show_overlay` 清除当前显示的模型消息 overlay，并把清除路径的状态/结果语义、失败映射与安全边界在 backend/provider/adapter 层收敛（既有 runtime `overlay.show {version:1,clear:true}` 与 Electron `ui.overlayMessage` clear 已能清除显示）；不新增 id/revision 替换或幂等去重，不改变 v0.1/legacy 行为；本轮不运行真实桌面/Electron/真实模型 E2E。（压缩/脱敏摘要）

### 🛠 Changes Overview
**Scope:** `apps/OpenComputerUseWindows/cmd/skydive-agent-host/{main.go,main_test.go}`、`internal/agentbackend/{backend.go,overlay.go,overlay_test.go}`、`internal/agentopenai/{provider.go,overlay_test.go}`、`internal/runtimeadapters/{overlay.go,overlay_test.go}`；文档 `docs/design-docs/skydive-realtime/`（`19`/`20`/`14`/`15`/`01`/`05`/`06`/`07`/`README.md`）、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md`、`clients/electron/README.md` 与本 history。未改 `runtime.ps1`、`clients/electron` 源码、v0.1 冻结协议或旧路径；未新增 E2E 脚本或 dist 构建物。

**Key Actions:**
- **H-9 可选 thinking summary（host CLI）**：`cmd/skydive-agent-host/main.go` 新增 `--thinking-summary auto|off` 标志（默认 `auto`，trim/大小写不敏感归一，非法值退出码 2），并映射到既有 `agentbackend.Options.DisableThinkingSummary`；`off` 只丢弃 `thinkingSummary`、保留 `thinking` 阶段与精确“思考中”标签。思考摘要仍只在真实 provider `reasoning_content` 存在时显示，绝不编造/推测。`hostResult` 新增 `thinkingSummaryPolicy`（`auto`/`off`）与 `limitations`；`thinkingSummaryLimitations(policy, reasoning)` 在策略为 `off` 或归一化 `reasoning_effort` 为 `none` 时输出去重后的 `thinking_summary_unavailable`，`auto` 且非 `none` 不输出限制。新增测试 `TestParseThinkingSummaryPolicy`、`TestThinkingSummaryLimitations`、`TestHostResultJSONIncludesThinkingSummaryPolicyAndLimitations`。
- **H-10 模型侧 overlay clear（领域/backend）**：`agentbackend.OverlayMessage` 新增 `Clear bool`；`NormalizeOverlayMessage` 接受仅 `clear:true` 并拒绝 `clear` 与 `message`/`graphics` 混用；`ValidateOverlayAnchors` 对 clear 为 no-op；新增 `OverlayResultStatusCleared="cleared"` 与 `OverlayClearedResult(delivered)`（`status:"cleared"`、`delivery:"delivered"`、无 `overlayId`，note `"local model overlay cleared; this does not confirm the user read, understood, agreed or replied"`）。`dispatchOverlay` 保留 cleared 状态，不再被覆盖为 failed/not displayed；clear 仍计入 `OverlayMaxMessagesPerTurn=8`，且绝不映射为 OS 输入、held input 或 consent。
- **H-10 provider 工具（`agentopenai`）**：`show_overlay` 工具 schema 新增可选 boolean `clear` 属性与 `anyOf {required:["clear"]}`；解析器把 `clear` 透传到 `OverlayMessage.Clear`；`clear:true` 与 message/graphics 混用由 normalization 拒绝，`clear:false` 且无 message/graphics 仍被拒绝；工具描述与 system prompt 规则 10 更新（clear 本地清除、不等于用户已读/理解/同意/回复）；`overlay_result` 上下文按既有格式渲染 `status=cleared`/`delivery=delivered`/no-consent note。
- **H-10 runtime adapter（`runtimeadapters.ShowOverlay`）**：RPC 前先做本地 normalization；clear 只发送精确 `{"version":1,"clear":true}`（不含 message/graphics）；严格解码结果并把 clear 结果中的非空 `id` 视为 malformed；`delivered==0` 映射为 `overlay/ui_unavailable` 的 rejected/not_started；否则返回 cleared/delivered；非 clear 路径行为不变。
- **测试**：`agentbackend/overlay_test.go` 扩展 normalize/anchors，并新增 `TestBackendOverlayClearFlowWithoutInputActionOrConsent`（clear 流程无 OS 输入、无 consent、结果/上下文 note 正确）与 `TestBackendOverlayClearCountsTowardTurnLimit`（clear 计入每 turn 上限）；`agentopenai/overlay_test.go` 扩展 schema/解析拒绝用例并新增 `TestOverlayClearPromptAndContextRendering`；`runtimeadapters/overlay_test.go` 新增 `TestShowOverlayClearMapsExactParamsAndClearedResult`、`TestShowOverlayClearRejectsMixedBeforeRPCAndMalformedResults`。既有 runtime clear（`rt_overlay_show_windows_test.go`）与 Electron clear（`scripts/node-repl/llm-message-overlay.test.mjs`）回归保持通过。
- **文档**：新建本 history；为 H-9/H-10 需求文档、优先级表（H-9/H-10 行及 §5.12/§5.13/§5.14）、下一阶段基线、`01`/`05`/`06`/`07`、`README.md`、`ARCHITECTURE.md`、执行计划、`scripts/tests/skydive/README.md` 与 `clients/electron/README.md` 添加 2026-12-20 追加，仅记录本次已实现/未实现边界与验证事实，不改写历史记录。

### 🧠 Design Intent (Why)
- H-9 摘要关闭放在参考 host 的 CLI 策略层，复用既有 `agentbackend.Options.DisableThinkingSummary`，不新增协议/能力字段；通过确定性的 `thinking_summary_unavailable` limitation 诚实告知摘要不可用，同时保持“思考中”阶段和三个必需标签不变。
- H-10 clear 复用既有 runtime `overlay.show {version:1,clear:true}` 与 Electron `ui.overlayMessage` clear 显示路径，把模型工具/backend/adapter 补齐为一个闭合、可测试的清除语义；避免把清除误报为用户已读/同意/回复，也避免混入消息/图形或生成 OS 输入/确认。
- 清除结果不携带 id，且不属于动作/确认通道；clear 仍消耗每 turn 消息次数，防止模型无限刷 clear。
- 不引入 id/revision 替换或幂等摘要去重，保持单条最新消息替换模型与既有上限/生命周期；v0.1/legacy 与非 clear 路径不变。

### 🔒 隐私、安全与生命周期
- **H-9**：`--thinking-summary off` 不输出摘要；`limitations` 仅含固定代码 `thinking_summary_unavailable`，不包含模型内部推理/提示词/凭据。摘要仍只来自真实 provider `reasoning_content` 且有界/清洗，不落盘。
- **H-10 clear**：clear 仅清除本地模型消息 overlay（含回复面板），不确认用户已读/理解/同意/回复；不触发任何 OS 输入、held input、consent、授权或动作；`clear:true` 混用 message/graphics 在本地 normalization 即拒绝（adapter 不发起 RPC）；`delivered==0` 如实报 `overlay/ui_unavailable`；clear 结果 note 明确 `does not confirm`。
- **兼容与边界**：未改 `runtime.ps1`、Electron 源码、v0.1 冻结协议或旧路径；未新增 E2E 脚本/dist 重建。

### 🧪 验证证据（最终工作树）
- Go（`apps/OpenComputerUseWindows`）：`gofmt -l`（本轮触及 Go 文件）→ clean；`go vet ./...` → exit 0；`go build ./...` → exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` → 全部通过（`agentbackend` 1.305s、`agentopenai` 0.120s、`runtimeadapters` 0.966s、`runtimecmd` 1.914s、`cmd/skydive-agent-host` 0.088s 等）；legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` → ok 0.093s。
- Node（仓库根）：`node --check clients/electron/src/main.js` → exit 0；`node --test scripts/node-repl/*.test.mjs` → 111/111 pass；`git diff --check` → exit 0；新增文档 diff 已扫描，无绝对机器路径、API key 或密钥。
- **本轮未运行任何真实桌面/Electron/WGC/真实模型 E2E，未接管电脑**；`runtime.ps1` 无改动，无需重建 dist。

### ⚠️ 已知限制与残余缺口
- **仅静态/单元验证**：无真实模型/Electron/WGC E2E 重跑；既有 overlay E2E 证据（`real-overlay-20261220-054924`、`overlay-reply-*`、`overlay-exclusion-*` 等）早于本次 H-9 开关与 H-10 clear 收口，不宣称覆盖新路径。
- **H-9**：仅有 host CLI `--thinking-summary auto|off` 策略；未新增 runtime capability、UI 设置或设置卡片开关；既有 tools/backend 直接调用方仍按默认显示真实 reasoning 摘要。
- **H-10**：无基于 id/revision 的消息替换/更新/局部修改，无幂等键/摘要去重；每条 `show_overlay` 只替换单条最新消息；clear 结果不携带 id；clear 仍受每 turn 8 次消息上限；消息/图形/回复的其他既有策略（TTL、cleanup、元素锚点 fallback、回复队列策略等）不在本次改动范围。
- clear 的模型侧链路只通过 Go 单测与 Node 单测验证；未验证真实模型在真实 Electron 中触发 `clear:true` 的可见行为与像素排除（沿用既有显示/内容保护路径，但本次无新 E2E）。

### 📁 Files Modified
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`、`main_test.go`
- `apps/OpenComputerUseWindows/internal/agentbackend/{backend.go,overlay.go,overlay_test.go}`
- `apps/OpenComputerUseWindows/internal/agentopenai/{provider.go,overlay_test.go}`
- `apps/OpenComputerUseWindows/internal/runtimeadapters/{overlay.go,overlay_test.go}`
- 文档：`docs/design-docs/skydive-realtime/{19-llm-status-overlay-requirements.md,20-overlay-communication-requirements.md,14-requirements-priorities.md,15-next-phase-requirements-baseline.md,01-session-core-and-protocol.md,05-overlay-and-annotations.md,06-safety-and-consent.md,07-state-and-observability.md,README.md}`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md`、`clients/electron/README.md`、本 history。
