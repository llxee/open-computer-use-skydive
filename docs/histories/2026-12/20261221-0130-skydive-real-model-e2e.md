## [2026-12-21 01:30] | Task: 真实模型 E2E 收敛（H-9 状态 overlay/思维摘要、H-10 回复策略与清理加固）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户本轮通过 `OCU_MODEL_API_KEY` 提供真实 OpenCode Go API key，并指示“用这个密钥”运行被凭据阻塞的 real-model E2E（密钥本身从未写入仓库、证据、日志或本记录）。

### 🛠 Changes Overview
**Scope:** 测试脚本（未提交，仅描述）、真实模型 E2E 证据与文档追加；未修改产品代码/Go/`runtime.ps1`，未暂存/提交、未运行桌面以外的额外操作。

**Key Actions (uncommitted test-script edits only):**
- `scripts/tests/skydive/lib/harness.mjs`：新增导出 `isUnrelatedNpmMcpProcess` 与 `splitUnrelatedNpmMcpProcesses`，把全局安装的 npm `open-computer-use.exe mcp` 进程（可能在测试中途重生）与 harness 自有泄漏检查分离；绝不杀死这些无关进程。
- `scripts/tests/skydive/real-model-overlay-reply.mjs`：清理时从 `remainingNewProcesses` 过滤无关 npm MCP 进程，并记录 `unrelatedNpmMcpLeftUntouched` pids；收紧真实模型指令为一次 `wait` 动作后立即 `finish`（`WAITING_FOR_REPLY`），避免模型循环 wait 导致 host 超时（fake-provider 指令不变）。
- `scripts/tests/skydive/real-model.mjs`：新增真实 Electron 状态 overlay CDP 观察器（`llm-status-overlay.html` target；读取 `#llm-status-overlay` dataset `visible`/`phase`、`#llm-phase-label`、`#llm-summary-row` hidden、`#llm-summary`）以验证 H-9 provider→host→runtime→Electron 路径；新增 `--thinking-summary auto|off`（默认 `auto`）与布尔 `--expect-thinking-summary`；host 参数含 `--thinking-summary`；新增 checks `thinkingSummaryPolicy`、`thinkingSummaryLimitationAdvertised`（`off` 结果 limitations 含 `thinking_summary_unavailable`）/`thinkingSummaryLimitationAbsent`、`statusOverlayObserved`、`statusOverlaySummarySuppressed`（`off` 零可见摘要）、`statusOverlaySummaryShown`（`auto` 且 expect），以及证据 `statusOverlay`（有界阶段列表与最多 3 条 64 字符摘要样本）。清理经 split helper 过滤无关 npm MCP 进程。

### 背景与真实模型提供方事实
- 此前 2026-12-21 真实 E2E（runtime/Electron/WGC/stub）因 `OCU_MODEL_API_KEY` 缺失而未跑真实模型网络 E2E；本轮用户提供 key 后解锁。
- 端点 `https://opencode.ai/inference/go/openai/v1` 流式请求必须携带 `x-opencode-session` 头。
- `subq-savant-1.4-free` 流式返回 content 与加密 `reasoning_details`（`reasoning.encrypted`），无明文 `reasoning_content`，无法用于 H-9 思维摘要文本验证；`deepseek-v4.1-flash` 流式返回明文 `reasoning_content`，用于 H-9 摘要文本验证。
- 证据位于仓库外 OS 临时目录 `skydive-test/`（仅相对名，不提交）；API key 仅在子进程环境使用，未打印/落盘/写入证据或仓库。

### 真实 E2E 运行与证据
1. **`real-model-subq-run1`**（baseline，观察器加入前）：PASS，exit 0、`failedChecks=[]`；`subq-savant-1.4-free`，2 provider steps，images 2/2，原生 consent+confirm 后 1 次受保护点击 delivered（`consentWaitMs=5135.793`），fixture clicked 一次/标题更新，记录 latency/TTFT 指标，host result 策略 `auto`，清理 OK。
2. **`real-overlay-reply-queue-subq-run4`**（`--turn-policy queue`，subq）：PASS；`user_reply`、通知 `new_input_queued` + `queued_input_started`，`turnsStarted=2`/`turnsCompleted=2`/`turnsSuperseded=0`，`finalAnswer=ACK_RECEIVED`，清理 OK。run1 产品检查通过但清理因中途重生的 npm MCP 进程误报（已修复）；runs2-3 因模型 wait 循环 host 超时（已收紧提示词）；run4 通过。
3. **`real-overlay-reply-interrupt-subq-run1`**（`--turn-policy interrupt`，subq）：PASS；`user_reply`、通知 `new_input_interrupt`、`turn_superseded`，`turnsStarted=2`，`finalAnswer=ACK_RECEIVED`，清理 OK。
4. **`real-model-subq-off-run2`**（`--thinking-summary off`，subq）：PASS；策略 off，limitation `thinking_summary_unavailable` 已通告，状态 overlay 观察到阶段 `requesting_images,waiting_ft,designing_action,acting,awaiting_consent`，`visibleSummaryCount=0`，点击 delivered，清理 OK。run1 因一次性的原生确认对话框接收超时导致 fixture click 检查失败（`consent_wait_ms=59119.422`、`safety/consent_timeout`；consent/confirm driver 均 exit 0；H-9 检查通过），重跑通过。属测试环境对话框竞争，非产品缺陷；未改产品代码。
5. **`real-model-deepseek-auto-summary-run1`**（`--thinking-summary auto --expect-thinking-summary`，`deepseek-v4.1-flash`）：PASS；2 provider steps，真实状态 overlay 可见阶段 `requesting_images,waiting_ft,thinking,designing_action,acting,awaiting_consent`，`visibleSummaryCount=2` 且有界真实摘要样本（如 `We`、`We need answer? ...`），点击 delivered，清理 OK。
6. **`real-model-deepseek-off-run1`**（`--thinking-summary off`，deepseek）：PASS；阶段含 `done`，`visibleSummaryCount=0`（即使模型返回明文 reasoning 也被抑制），limitation 已通告，点击 delivered，清理 OK。

### 验证命令与结果
- `node --check scripts/tests/skydive/real-model.mjs scripts/tests/skydive/real-model-overlay-reply.mjs scripts/tests/skydive/lib/harness.mjs`：exit 0。
- `node --test scripts/node-repl/*.test.mjs`：121/121 pass。
- `git diff --check`：exit 0。
- 证据与仓库密钥扫描：clean（未写入任何真实 key）。
- 本阶段无 Go/`runtime.ps1` 改动（使用按 HEAD Go 构建的 dist 二进制）；预装 npm MCP 进程未被触碰；未 push、未 stage/commit。

### 残余限制
- H-9 摘要文本仅以明文 reasoning 的 `deepseek-v4.1-flash` 验证；`subq-savant-1.4-free` 的 encrypted reasoning 不产生可展示摘要；`off` 策略与 limitation 已对两个模型验证。
- H-10 revision/idempotency/conflict/clear 与 H-11 chunked 历史帧仍仅 stub/raw/WGC E2E 覆盖，无真实模型 E2E；不宣称高 FPS/高分辨率容量。
- H-3 observe 异步取消仍仅单测；H-8 Electron 实际 `setContentProtection` 抛错路径仍仅单测；H-6 CI runner 未验证；H-2 硬件 H.264 延后；M-7 Start/Search 延后；多显示器/DPI 限制不变。
- 真实模型行为/时序非确定性（观察到一次原生对话框驱动竞争；不宣称确定性）。

### 📁 Files Modified
- `scripts/tests/skydive/lib/harness.mjs`（未提交测试脚本改动，仅描述）
- `scripts/tests/skydive/real-model-overlay-reply.mjs`（未提交测试脚本改动，仅描述）
- `scripts/tests/skydive/real-model.mjs`（未提交测试脚本改动，仅描述）
- `docs/design-docs/skydive-realtime/README.md`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
- `docs/design-docs/skydive-realtime/15-next-phase-requirements-baseline.md`
- `docs/design-docs/skydive-realtime/19-llm-status-overlay-requirements.md`
- `docs/design-docs/skydive-realtime/20-overlay-communication-requirements.md`
- `scripts/tests/skydive/README.md`
- `docs/exec-plans/active/20261220-medium-plus-implementation.md`
- `docs/ARCHITECTURE.md`
- `docs/histories/2026-12/20261221-0130-skydive-real-model-e2e.md`（新增）
