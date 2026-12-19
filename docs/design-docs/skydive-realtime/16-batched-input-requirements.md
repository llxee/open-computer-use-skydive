# 批量键盘/鼠标动作需求（LLM 操作批处理）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计，**不是实现承诺，也不表示已实现**。当前实现仍为 `perform_action` 单动作/每 provider step 一次；未实现前不向模型或客户端声明该能力，按能力诚实原则报 `unavailable`。
>
> 锚点：既有 MVP 基线 `12-mvp.md`、协议 `13-protocol-v0.1.md` 与后续需求 [`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md) 均不因本文改变。批量输入属于后续可协商扩展，必须保证 v0.1 与旧 `mcp`/`call`/`snapshot`/JS REPL 行为零回归。

## 0. 背景与问题

用户反馈（2026-12-20）：

> 程序输入字是一次性一起的而非按键输入，在只需要键入字的时候这样当然可以，但是如果需要执行一系列操作，每次操作都要进行一次 toolcall 实在是过于拖拉，如输入好文字之后还要再进行一次 llm 请求才能回车键入，请你添加需求文档，允许 llm 对键盘鼠标操作进行批处理。

当前约束与痛点：

- `internal/agentopenai` 的 `perform_action` 工具只接受**一个**动作（`click`/`type_text`/`press_key`/`set_value`/`scroll`/`wait`），system prompt 要求每个 provider step 只调用一个工具；`internal/agentbackend` 循环每步最多提交一个动作并等待结果。
- 因此“填写输入框 → 按 Enter 提交”或“点击输入框 → 输入文字 → 点击按钮”必然拆成多个 provider step；每个 step 都重新发起模型请求，实测每次请求的 TTFT 约 1.8–4.8 s（含 HTTP 首包/网络与模型首字时间），且每步还要附带一次 observe/结果上下文，造成明显拖拉与额外 token 消耗。
- 目标是在**一个 provider step / 一次工具调用**内提交一串有序的键盘/鼠标/UIA 动作，减少模型往返次数；**不改变**单步 TTFT 的度量语义，也不声称批量会消除网络/模型延迟本身。

### 0.1 关于“每轮只有两三个操作就结束”的分析（用户疑问 2）

用户同时询问：

> 我发现每轮都只有两三个操作就结束，这是指令导致的还是设置如此？

**结论：不是后端设置/代码把每轮限制为 2–3 个动作，而是指令约束与模型决策共同导致；当前没有该硬上限。** 代码事实（截至 2026-12-20，未改代码）：

- `internal/agentbackend/backend.go`：`DefaultMaxSteps = 12`；循环仅在 `steps >= opts.MaxSteps` 时以 `CodeMaxSteps`（`maximum steps (N) exceeded`）失败，不是 2–3；`DefaultMaxRepeatedActions = 4`，只对连续重复的相同动作指纹（`actionFingerprint` 相等）计数，超过后以 `CodeLoopGuard` 停止，防止原地打转，不是步骤总数上限。
- `cmd/skydive-agent-host/main.go`：`--max-steps` 默认 10；临时真实浏览器 runner 传入 16；这些均远高于 2–3。
- `internal/agentopenai/provider.go`：`perform_action` 描述为 “Perform exactly one computer-use action…”，system prompt 规定每步只调用一个工具、仅在任务结果确认后 `finish`（第 9 条）。这是“单步单动作”的协议提示，不是动作数上限。
- 真实浏览器任务中，临时 runner 的附加指令进一步收窄了行为（例如“只取首个结果”“收集完即 finish”），模型在完成搜索/读取后主动选择 `finish`；关闭 reasoning（`--reasoning-effort none`）后也会走更直接的路径。因此观察到 2–4 个动作就结束是**指令 + 模型决策**的结果，不是后端 cap。
- 备注：临时 runner 指令位于仓库外，不在本仓库版本化；若希望模型多步操作，后续应调整任务指令/提示，而不是寻找不存在的 2–3 步设置。本节仅为分析说明，不涉及实现变更。

## 1. 目标

- 允许单次工具调用提交**有序的动作批次**，在一个 provider step 内顺序执行多个已有的键盘/鼠标/UIA 动作，典型如 `type_text`/`set_value` 后紧跟 `press_key enter` 或 `click`。
- 保持单动作调用现有语义与兼容性；不要求模型必须使用批量。
- 安全语义不因批量而弱化：逐步校验、逐步确认（如适用）、首错即停、不自动重试 unknown、可取消。
- 如实观测：批量内每一步都有独立结果，整体区分完全成功/部分完成/失败/拒绝/取消/未知，指标不泄漏文本、按键或凭据。

## 2. 需求

### 2.1 批量动作契约（additive，提案）

- 新增可协商的批量入口，二者择一在评审中定稿：（a）新工具 `perform_actions {"actions":[...]}`；或（b）`perform_action` 的 additive 形式（互斥：`actions` 数组或旧单动作字段，不得同时出现）。无论哪种，每步元素复用现有单动作对象形状：`{"type": "click|type_text|press_key|set_value|scroll|wait", "target"?: {kind:"element", snapshotId, elementIndex}, "params"?: {...}}`，字段与约束与现有单动作一致（如 `method` 仅 `auto`，`clickCount` 1..3，`durationMs` 0..60000，`pages` 1..100）。
- 保留单动作兼容：旧单动作 JSON 与结果形状不变；单动作与批量字段混用、空数组或未知类型必须拒绝。
- 严格校验等价于单动作：每个 step 独立通过现有 schema/参数校验、snapshotId/elementIndex 与元素身份/actions 校验；整批在开始执行前完成结构、数量与累计上限校验，任何校验失败整批拒绝、不执行任何 step（`protocol/invalid_params` 或既有对应错误码），避免“验证到第 N 步才发现非法”的半执行。
- 有界上限（提案，具体默认值/范围待评审确认，须经配置或 host 参数可调并在能力中公布）：
  - `maxBatchSteps`：提案默认 8，硬上限 16；
  - `maxBatchTextBytes`：单批 `type_text`/`set_value` 文本合计提案默认 16 KiB（UTF-8），单步文本仍受单动作既有上限约束；
  - `maxBatchWaitMs`：单批 `wait` 累计时长提案默认 60 s，单步 `wait` 仍受既有 `durationMs` 上限约束；
  - `maxBatchTimeoutMs`：runtime 侧整批墙钟超时提案默认 120 s（含等待与确认时间），超时按停止语义处理。
  - 超限整批拒绝并返回明确错误码/限制字段；不得静默截断或丢弃尾部步骤。
- 顺序执行：严格按数组顺序串行执行，一次仅一个动作处于执行中；不并发、不交错；步骤间不隐式调用模型或额外 observe。所有带 `target` 的步骤须引用最新观察的 `snapshotId`/`elementIndex`；每个动作执行前仍做目标新鲜度/身份校验（见 §2.2）。

### 2.2 安全与确认约束（硬约束）

- 每个 step 必须经过与单动作完全相同的检查：最新观察的 `snapshotId`/`elementIndex` 与元素身份（role/名称/automationId/frame 等）一致性、元素是否暴露所需 UIA `actions`、受保护目标（`protected`）原生确认、UIPI/完整性级别、方法 allowlist（`method` 仅 `auto`）。
- **禁止 global 输入**：不因批量而开放 `method:"global"` 或绕过全局输入开关；仍返回 `safety/global_input_disabled`。不通过 posted message 合成修饰键组合（Ctrl/Alt/Shift 等 chord）；修饰键/快捷键批处理如需要须另行设计（见非目标）。
- 不提供 shell、PowerShell、任意代码执行或脚本循环；批次只是既有纯动作的有序列表。
- **无事务/回滚承诺**：此前已 delivered 的 step 不会因后续失败而撤销；结果必须如实报告“已执行到第几步、哪些 step 已产生副作用”。
- **首错即停**：任一步失败（failed/error/denied/cancelled/interrupted/timeout/unknown）立即停止后续步骤；剩余步骤标记 `not_started`（`delivery:not_started`，不计入已执行）。`unknown`/`partial` 投递绝不自动重试，也不自动继续后续步骤；需重新观察后由模型决定。
- 取消/用户接管/会话结束：在步骤之间检查取消标志并尽快中断；若某步已开始则按其既有取消语义报告（`partial`/`unknown` 不重放），尚未开始的步骤 `not_started`；held input 释放失败必须如实列出。
- **受保护目标确认不得被批量绕过**：批次不能合并规避确认，也不能用一次批准覆盖多个目标或多个受保护步骤。默认要求每个命中受保护目标的 step 仍触发既有一次性确认（`snapshotId`/目标身份/`actionDigest`/nonce/TTL 逐动作绑定），单步 TTL 不因批次延长；前一步确认不缓存给后续不同动作。确认拒绝/过期/目标变化即停止整批并 `not_started` 标记剩余。
- 确认预览范围（单独确认每步 vs 一次展示整批步骤预览后逐步确认）属开放问题，见 §4；任何方案都不得减少确认次数或扩大单次批准的作用域。

### 2.3 结果与可观测性

- 批量结果包含聚合结论与逐步明细：
  - 聚合：`batchId`（或调用动作 ID）、`status`（`ok|error|denied|cancelled|interrupted|timeout|unknown`）、`delivery`（`not_started|partial|unknown|delivered`）、`stepsTotal`/`stepsCompleted`、`error`（首个失败 step 的脱敏错误）；
  - 逐步：每步 `actionId`、`type`、`status`、`delivery`、`errorCode`（脱敏 message），未执行步骤明确 `not_started`；区分“全部成功”“部分完成（前 k 步已 delivered，第 k+1 步失败）”“全部未开始”。
- 模型上下文中的结果同样不包含敏感正文：`type_text`/`set_value` 的文本、按键序列、密码值、API key/凭据不得写入结果摘要、日志事件或指标；仅可含长度/数量/脱敏字段。
- 指标：新增批次总耗时与逐 step 耗时/状态计数（如 `batchTotalMs`、`stepMs[]`、`stepsSubmitted`/`stepsDelivered`/`stepsNotStarted`），与既有 `ProviderTiming`/`ActionMetrics`/`TurnMetrics` 风格一致；**TTFT/headers/firstContent 仍按每次 provider 请求度量、语义不变**。批量价值以“单个 provider step 内完成 N 个动作、减少 provider 请求数/总 turn 时间”体现，不改变单步 TTFT 定义。
- 事件：`action_latency`/状态通知可扩展 batch 标识与逐步事件，仍遵守既有脱敏与字段白名单。

### 2.4 协议与版本化（additive）

- 作为能力协商扩展加入后续协议版本/可协商扩展（例如 `extensions.agent.batchActions` 或等价 capability，公布 `maxBatchSteps`/`maxBatchTextBytes`/`maxBatchWaitMs`/`maxBatchTimeoutMs` 与实现状态 `available|degraded|unavailable`）；v0.2 或下一版本承载，不得改写已冻结的 v0.1 字段/行为。
- v0.1 客户端/会话：保持 `protocol/unsupported_method`/既有拒绝行为，不出现批量语义；旧 `mcp`/`call`/`snapshot`/`doctor`/JS REPL 及 legacy golden 不受影响。
- 能力不可用或未协商时：provider/host 明确不暴露批量入口或返回 `unavailable`，回退为多次单动作调用；不得静默拆分、伪称批量成功或让前端误以为支持。
- runtime 适配层：若后续采用单动作 `actions.append` 逐条提交的串联方式，必须保持“已交付动作不重放、确定性 schema 拒绝可区分、仅未开始步骤可标记 not_started”的现有语义；批量能力应由 runtime 侧或适配层可验证地执行，不以前端拼接冒充原子批量。

### 2.5 验收标准与测试期望

- **典型路径**：`set_value`/`type_text` 文本 + `press_key enter` 在**一次**工具调用/一个 provider step 内完成，结果逐步显示 delivered；`click` 输入框 + `type_text` + `click` 提交同理。
- **顺序与结果**：步骤严格按序执行、无并发交错；结果包含逐步状态与聚合 `partial` 语义。
- **首错即停**：第 N 步失败/拒绝/unknown 后，第 N+1 步及之后均为 `not_started` 且无副作用；已 delivered 的前序步骤如实保留；unknown 不自动重试。
- **目标校验**：批次内 stale_target/快照不匹配在对应步骤执行前被拒绝（前置可整批拒绝，执行中则停在该步）；元素不支持对应 action 时拒绝而非降级。
- **安全**：命中受保护目标的步骤触发既有原生确认且不能被批量绕过/合并；拒绝/超时后剩余步骤 `not_started`；`method:"global"` 仍被拒绝且返回 `safety/global_input_disabled`；不出现 shell/代码执行路径。
- **上限**：超过 `maxBatchSteps`/`maxBatchTextBytes`/`maxBatchWaitMs`/`maxBatchTimeoutMs` 的批次被整批拒绝且不产生副作用；空批次/混用字段/畸形 step 被拒绝。
- **取消**：批次中途取消在步骤边界生效，未开始步骤 `not_started`，正在执行步骤按既有 `partial`/`unknown` 语义汇报且不重放。
- **延迟对比**：同一任务/环境下记录批量前后 provider step 数、TTFT、turn 与 action 总耗时；只声明实测结果，不预设提速倍数；指标不含文本/按键/凭据。
- **零回归**：v0.1 协议/观察/动作行为、legacy `tools/call` golden、单动作 `perform_action` 与旧 MCP/call/REPL 全部保持；未协商/未实现的端明确 `unavailable`。
- 测试分层：schema/上限/上下文脱敏/指标单测；runtime 适配层顺序执行、首错即停、unknown 不重试、取消边界与确定性拒绝测试；v0.1 回归向量；真实模型 E2E 作为后续独立验证项（不写入自动化测试硬依赖）。

## 3. 非目标

- 不开放全局输入/物理键鼠注入（`global` 仍禁用），不实现任意脚本/循环/条件分支/变量。
- 不在本需求内设计修饰键 chord（Ctrl+C、Shift+Click 等）的 posted-message 方案。
- 不承诺事务、回滚或原子性；不自动重放 `partial`/`unknown`。
- 不改变模型单步 TTFT 定义，不承诺消除网络/模型延迟。
- 不改变 v0.1 协议、旧 MCP/call/REPL/legacy golden 行为，不绕过受保护目标确认与 UIPI 检查。

## 4. 待确认问题

1. 入口形态：新工具 `perform_actions` 还是 `perform_action` 接受 `actions` 数组（优先避免破坏现有工具描述与单动作语义）？
2. 上限默认值：`maxBatchSteps`/`maxBatchTextBytes`/`maxBatchWaitMs`/`maxBatchTimeoutMs` 的具体默认与配置入口（runtime 配置/能力 vs host 参数），以及超限错误码命名。
3. 受保护目标确认体验：是否在确认对话框展示整批步骤预览（仅信息展示，批准仍逐动作绑定）还是保持逐步骤对话框？确认超时/取消后批次如何收尾。
4. 批次内 `wait` 与用户取消/接管的响应粒度；`maxBatchTimeoutMs` 是否包含确认等待时间。
5. 同一批次内是否允许重复动作（与 `MaxRepeatedActions` 循环保护的关系）以及是否需要独立批内重复限制。
6. 批量是否要求所有 step 共用同一 `snapshotId`（提案：是，全部取自最新观察，避免批内隐式刷新）。

## 5. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`03-action-scheduler.md`](03-action-scheduler.md)
- 安全与确认：[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 真实模型延迟与浏览器 E2E 记录：[`../../histories/2026-12/20261220-0415-skydive-browser-observe-compact-real-search-e2e.md`](../../histories/2026-12/20261220-0415-skydive-browser-observe-compact-real-search-e2e.md)、[`../../histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md`](../../histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md)
