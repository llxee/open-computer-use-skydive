# 批量键盘/鼠标动作需求（LLM 操作批处理）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计。**2026-12-20 更新：批量动作已实现纵向切片**（`extensions.agent.batchActions` available、`perform_actions` 工具、顺序 `actions.append`/`actions.finish`、确定性 stub E2E 通过；真实模型批量 E2E 与批内中间观察刷新仍未做，见顶部追加）；**§2.6 M-6 组合键已实现 v0.2 纵向切片并真实验证**（`rtcore` 严格 chord 解析/校验、`runtime.ps1` 专用 `Send-KeyChord`/`SendInput` + 前台/可见/响应/完整性/UIPI 校验与 `finally` 修饰键逆序释放、能力 `actions.keyboard.chords`、风险分类/确认；真实 PS fixture `Ctrl+A`/`Ctrl+Shift+E` delivered（`MapVirtualKey` 扫码修复后），`Ctrl+Alt+E` 未被 WPF PreviewKeyDown fixture 观察到（疑似 AltGr/系统键语义，API 支持但受全局热键限制），后台进程下前台自动化不稳定；`method:"global"` 仍拒绝/`globalInput=unavailable`；批量组合键端到端未验证）。详见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.9/§5.14 与 [`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)。
>
> **2026-12-20 追加需求：M-6 组合键（modifier chord）支持，优先级 Major（架构变更）**（见 §2.6；用户明确要求“必须添加组合键支持”，因需要实时输入/安全架构变更而非单纯 schema 扩展，按 Major 记录）。本草案中的批量动作与组合键随后均已实现（见顶部批量动作实现追加与 §2.6 实现补充；未实现/未协商能力仍须如实报 `unavailable`）。
>
> 锚点：既有 MVP 基线 `12-mvp.md`、协议 `13-protocol-v0.1.md` 与后续需求 [`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md) 均不因本文改变。批量输入与组合键属于后续可协商扩展，必须保证 v0.1 与旧 `mcp`/`call`/`snapshot`/JS REPL 行为零回归。
>
> **设计定位（2026-12-20 强调）**：本项目首要目标是让 **LLM 像真人一样操作电脑**（真实键盘输入/按键序列/组合键、真实鼠标移动/点击/拖拽，操纵真实桌面/窗口 UI）。窗口/元素解析 + UIA 观察是当前快速可靠的**子集加速器**，不是产品边界。**批量动作（本文）与 M-6 组合键（§2.6）都是朝真人式键鼠操作目标推进的步骤**，不是孤立便利功能；它们与 M-7（桌面鼠标开窗）、H-8（显示器捕捉）共同补齐 UIA 未覆盖的真人式路径。所有能力仍须显式协商、受保护目标确认、UIPI、用户接管与诚实 `unavailable`；M-6 与批量动作均已实现（批量动作见顶部追加：确定性 stub E2E 通过，真实模型批量 E2E 未跑）。
>
> **2026-12-20 追加（批量动作实现，覆盖上文早期“未实现”表述）**：入口形态定为新工具 `perform_actions`（闭合 schema，`actions` 数组 1..8 复用单动作 schema），能力 `extensions.agent.batchActions`（`status:"available"`、transport `sequential_actions_append`、`maxBatchSteps:8`、`maxBatchTextBytes:16384`、`maxBatchWaitMs:60000`、`maxBatchTimeoutMs:120000`、`timeoutScope:"step_boundaries"`、`sharedSnapshotRequired:true`、`failFast:true`、`perStepConsent:true`、`partialNoRollback:true`）。`executeTurn` 在产生任何副作用前整批校验（步数、逐步 `validateAction`、全部非 wait 步骤共享非空 `target.snapshotId`、文本/值字节预算、wait 时长合计预算、批内与跨决策循环保护），再为每步分配 `turn-%d-step-%d-%d` 并复用既有 `submitAndResolveAction`（逐步校验/受保护确认/取消/unknown 不重试语义不变）；首个非 delivered 步骤即停、剩余保持 `not_started`，只回传一条聚合 `batch_result` 上下文项，不逐步刷新观察；`runtime.ps1` 未改动，仍由 runtime 顺序执行 `actions.append`/`actions.finish`；畸形 `perform_actions` 参数转为 `ToolError` 供模型重试；system prompt 记录工具与规则 15；`ActionMetrics` 增加 `BatchIndex`/`BatchSize`、provider step kind `batch_actions`，TTFT 语义不变。测试：`internal/agentbackend/batch_test.go`、`internal/agentopenai/batch_test.go`、stub backend 单测 2 项；确定性 E2E `scripts/tests/skydive/stub-batch-actions.mjs`（无 API key，runtime + WPF fixture + UI-only Electron + 本地 scriptable OpenAI-compatible stub backend）证据 `<TEMP>\opencode\skydive-test\stub-batch-actions-run3`：`passed=true failedChecks=[]`、18 项 checks 全 true、`providerSteps=2`/`turnsCompleted=1`、单批 3 个 delivered 动作、turn 13.57s、fixture `editText="OCU batch stub OK"`/`recordClicks=1`/`verifyClicks=0`。**残余限制**：批内不自动刷新观察（需要中间观察的步骤应拆成独立 provider 调用）；无回滚（后续失败可能保留已执行步骤副作用）；超时只在步骤边界检查；真实模型批量 E2E 尚未运行（仅确定性 stub E2E + 单测）；`runtime.ps1` 未改；TTFT/headers/firstContent 仍按每次 provider 请求度量。详见 [`20261220-2035-skydive-batch-actions-and-stub-llm.md`](../../histories/2026-12/20261220-2035-skydive-batch-actions-and-stub-llm.md)。
>
> **2026-12-20 追加（单动作形状扩展：桌面 `hover`/`drag`/`move` 与可选 `speedPxPerSec`，仅静态验证）**：上文列出的单动作类型为当时（仅 `click`/`type_text`/`press_key`/`set_value`/`scroll`/`wait`）记录；此后已新增桌面专用 `hover`/`drag`/`move`（目标 `desktopPoint`/`desktopElement`，`method` 仅 `"auto"`；`move` 参数 `{"method":"auto","speedPxPerSec":N}` 可选、默认 1200、范围 50..20000；`click`/`hover`/`drag` 亦接受可选 `speedPxPerSec`，drag 不可与显式 `durationMs` 组合，>5000ms 行进输入前拒绝）。`perform_action` schema enum 已增 `move` 及可选 integer `speedPxPerSec` 50..20000；`perform_actions` 批处理的每步复用同一单动作 schema 并照常逐步校验/确认（因此桌面步骤需对应最新桌面 `snapshotId`，批内仍不刷新观察、无回滚）。本轮无专门针对批量内 `move`/速度的真实 E2E；`scripts/tests/skydive/desktop-window.mjs` 已加 `desktop-move`/hover 速度步骤但真实桌面 E2E 未重跑。详见 [`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md) 顶部追加与 [`20261220-2127-skydive-desktop-pointer-speed.md`](../../histories/2026-12/20261220-2127-skydive-desktop-pointer-speed.md)。

## 0. 背景与问题

用户反馈（2026-12-20）：

> 程序输入字是一次性一起的而非按键输入，在只需要键入字的时候这样当然可以，但是如果需要执行一系列操作，每次操作都要进行一次 toolcall 实在是过于拖拉，如输入好文字之后还要再进行一次 llm 请求才能回车键入，请你添加需求文档，允许 llm 对键盘鼠标操作进行批处理。

当前约束与痛点：

- `internal/agentopenai` 的 `perform_action` 工具只接受**一个**动作（`click`/`type_text`/`press_key`/`set_value`/`scroll`/`wait`），system prompt 要求每个 provider step 只调用一个工具；`internal/agentbackend` 循环每步最多提交一个动作并等待结果。（2026-12-20 实现后新增 `perform_actions` 批量工具，单动作 `perform_action` 保留兼容；见顶部追加。）
- 因此“填写输入框 → 按 Enter 提交”或“点击输入框 → 输入文字 → 点击按钮”必然拆成多个 provider step；每个 step 都重新发起模型请求，实测每次请求的 TTFT 约 1.8–4.8 s（含 HTTP 首包/网络与模型首字时间），且每步还要附带一次 observe/结果上下文，造成明显拖拉与额外 token 消耗。
- 目标是在**一个 provider step / 一次工具调用**内提交一串有序的键盘/鼠标/UIA 动作，减少模型往返次数；**不改变**单步 TTFT 的度量语义，也不声称批量会消除网络/模型延迟本身。

### 0.1 关于“每轮只有两三个操作就结束”的分析（用户疑问 2）

用户同时询问：

> 我发现每轮都只有两三个操作就结束，这是指令导致的还是设置如此？

**结论：不是后端设置/代码把每轮限制为 2–3 个动作，而是指令约束与模型决策共同导致；当前没有该硬上限。** 代码事实（截至 2026-12-20，未改代码）：

- `internal/agentbackend/backend.go`：`DefaultMaxSteps = 12`（2026-12-23 起改为 `0` = 不限制默认步数，仍可显式设置正数上限）；循环仅在正数上限且 `steps >= opts.MaxSteps` 时以 `CodeMaxSteps`（`maximum steps (N) exceeded`）失败，不是 2–3；`DefaultMaxRepeatedActions = 4`（2026-12-23 起改为 `12`），只对连续重复的相同动作指纹（`actionFingerprint` 相等）计数，超过后以 `CodeLoopGuard` 停止，防止原地打转，不是步骤总数上限。
- `cmd/skydive-agent-host/main.go`：`--max-steps` 默认 10（2026-12-23 起默认 `0` = unlimited）；临时真实浏览器 runner 传入 16；这些均远高于 2–3。
- `internal/agentopenai/provider.go`：`perform_action` 描述为 “Perform exactly one computer-use action…”，system prompt 规定每步只调用一个工具、仅在任务结果确认后 `finish`（第 9 条）。这是“单步单动作”的协议提示，不是动作数上限。
- 真实浏览器任务中，临时 runner 的附加指令进一步收窄了行为（例如“只取首个结果”“收集完即 finish”），模型在完成搜索/读取后主动选择 `finish`；关闭 reasoning（`--reasoning-effort none`）后也会走更直接的路径。因此观察到 2–4 个动作就结束是**指令 + 模型决策**的结果，不是后端 cap。
- 备注：临时 runner 指令位于仓库外，不在本仓库版本化；若希望模型多步操作，后续应调整任务指令/提示，而不是寻找不存在的 2–3 步设置。本节仅为分析说明，不涉及实现变更。

## 1. 目标

- 允许单次工具调用提交**有序的动作批次**，在一个 provider step 内顺序执行多个已有的键盘/鼠标/UIA 动作，典型如 `type_text`/`set_value` 后紧跟 `press_key enter` 或 `click`；批次内也可包含 §2.6 定义的组合键步骤（独立调用同样可用）。
- 按用户要求必须支持组合键（如 `ctrl+alt+e`、`ctrl+a`、`ctrl+c`），可单独作为 `press_key`/chord 动作或作为批量中的一步；该能力需要实时输入/安全架构变更，标记为 **Major（架构变更）**（见 §2.6）。
- 保持单动作调用现有语义与兼容性；不要求模型必须使用批量。
- 安全语义不因批量而弱化：逐步校验、逐步确认（如适用）、首错即停、不自动重试 unknown、可取消。
- 如实观测：批量内每一步都有独立结果，整体区分完全成功/部分完成/失败/拒绝/取消/未知，指标不泄漏文本、按键或凭据。

## 2. 需求

### 2.1 批量动作契约（additive，提案）

- 新增可协商的批量入口，二者择一在评审中定稿：（a）新工具 `perform_actions {"actions":[...]}`；或（b）`perform_action` 的 additive 形式（互斥：`actions` 数组或旧单动作字段，不得同时出现）。无论哪种，每步元素复用现有单动作对象形状：`{"type": "click|type_text|press_key|set_value|scroll|wait"（以及 §2.6 的组合键 additive 形式）, "target"?: {kind:"element", snapshotId, elementIndex}, "params"?: {...}}`，字段与约束与现有单动作一致（如 `method` 仅 `auto`，`clickCount` 1..3，`durationMs` 0..60000，`pages` 1..100）；组合键步骤的独立参数与能力/安全要求在 §2.6 定义，且仍计入本节的批次数与超时上限。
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

- 每个 step 必须经过与单动作完全相同的检查：最新观察的 `snapshotId`/`elementIndex` 与元素身份（role/名称/automationId/frame 等）一致性、元素是否暴露所需 UIA `actions`、受保护目标（`protected`）原生确认、UIPI/完整性级别、方法 allowlist（`method` 仅 `auto`；组合键的受控硬件注入路径见 §2.6，不放宽一般 `method` allowlist）。
- **不开放通用 global 输入**：不因批量而开放 `method:"global"` 或绕过全局输入开关；仍返回 `safety/global_input_disabled`。不通过 posted message 合成修饰键组合（posted 消息无法携带修饰键状态）；组合键改按 §2.6 的 **Major（架构变更）** 独立硬件级注入能力设计，不得将该注入路径用于非组合键动作或其他功能，未实现/未协商前组合键请求明确拒绝或报 `unavailable`。
- 不提供 shell、PowerShell、任意代码执行或脚本循环；批次只是既有纯动作（含 §2.6 组合键）的有序列表。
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
- **真人式键鼠任务流评估**：验收/评估需包含真实人类式工作流（如点击输入框→输入文字→提交、文本输入+组合键选择/复制粘贴、多步键鼠表单操作），并注明 M-6 组合键未实现前组合键部分不能宣称通过；单动作/批量路径不替代真人式操作目标。
- **零回归**：v0.1 协议/观察/动作行为、legacy `tools/call` golden、单动作 `perform_action` 与旧 MCP/call/REPL 全部保持；未协商/未实现的端明确 `unavailable`。
- 测试分层：schema/上限/上下文脱敏/指标单测；runtime 适配层顺序执行、首错即停、unknown 不重试、取消边界与确定性拒绝测试；v0.1 回归向量；真实模型 E2E 作为后续独立验证项（不写入自动化测试硬依赖）。

### 2.6 组合键（modifier chord）支持 — **Major（架构变更）**（必须实现，尚未实现）

> 用户明确要求（2026-12-20）：“必须添加组合键支持，如果设计架构更改请标记为major，否则标记为high”。结论：组合键在实时模式需要改变输入注入与安全架构，因此按 **Major（架构变更）** 立项，高于单纯 schema/批量扩展；当前实现不支持，能力必须如实报 `unavailable`。

#### 2.6.1 目标与语法

- 支持键盘修饰键组合，包括 `ctrl`、`shift`、`alt`、`win`（Windows 键，别名 `super`/`cmd`/`meta` 归一为 `win`）；`control` 归一为 `ctrl`。典型例子：`ctrl+alt+e`、`ctrl+a`、`ctrl+c`、`ctrl+shift+s`、`alt+f4`（注意风险分类与确认，见 §2.6.2）。
- 规范语法（提案）：`+` 分隔、大小写不敏感，格式为 `<modifier>+...+<baseKey>`，展示/存储归一化为小写、去重、固定顺序 `ctrl+alt+shift+win` + 单个非修饰键基础键（例如 `ctrl+alt+e`）。要求恰有一个非修饰键基础键；纯修饰键、多个基础键、重复/未知修饰键、空段或未支持的键名整步拒绝（schema/参数错误），不得静默取最后键；现有单键 `press_key` 语义与 `Get-VirtualKey` 支持范围保持兼容。
- 组合键必须既可作为独立动作（单动作调用）使用，也可作为批量动作序列中的一步使用（例如 `type_text` + `ctrl+a` + `ctrl+c`，或批次内重复多个组合键步骤）；重复组合键仍受循环保护/批次上限约束。
- 该能力是对现有 v0.2/下一版动作契约的 additive 扩展（建议：新增组合键动作形态，例如 `press_key` 的显式 `chord` 字段或新 `chord`/`press_key` 组合参数，具体在评审定稿）；**不得**改变旧单键 `press_key`、v0.1 协议、旧 `mcp`/`call`/REPL 行为。

#### 2.6.2 架构影响与为何是 Major 而非 High

- **当前实现事实**：实时 `press_key` 的 `method:"auto"` 走 PowerShell `Send-Key`，仅通过 `PostMessage(WM_KEYDOWN/WM_KEYUP)` 向目标窗口投递按键；posted 消息不更新系统键盘状态，应用读取 Modifier 状态时 `ctrl+a` 会变成普通 `a`，因此 `runtime.ps1` 对 `auto` 组合键直接拒绝（提示窗口消息无法携带修饰键）。兼容模式 PowerShell 另有 `key_method:"global"` 的 `SendInput` 组合键路径（带前台/目标/完整性检查、finally 逆序释放与已按住拒绝），但受 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1` 门控；**实时模式**由 `internal/rtcore` 拒绝任何 `method:"global"`（`safety/global_input_disabled`）、剥离子进程 fallback 环境变量，能力中 `globalInput` 报告 `unavailable`（`global_input_disabled`）。
- **结论**：仅靠 schema 扩展无法让实时组合键生效；必须在实时路径引入硬件级键注入机制（如 `SendInput`/`keybd_event` 或等效的非 posted 机制），并配套目标/前台校验、UIPI/完整性检查、修饰键按下/释放保证、`held input`/用户接管/取消释放守护、风险分类与确认策略，以及 additive 协议与能力协商。这改变实时输入与安全架构（不仅是参数形状），故定为 **Major（架构变更）**，需先收敛 ADR/协议/安全设计、测试向量与真实设备验证，再进入实现；不应作为局部补丁或借批量功能顺带开启。
- **明确限制（必须诚实上报，不得夸大）**：
  - 硬件注入是系统级输入，要求目标窗口处于前台/可接收输入；前台或焦点变化即拒绝/中止，不模拟 Alt 抢前台。
  - UIPI/完整性级别更高的窗口（管理员/提升权限）可能被拒绝或注入无效；需前置检查目标（含 hosted 窗口的 content/frame 进程）完整性并明确报错，不能宣称一定成功。
  - OS 或第三方全局热键可能拦截组合键（例如 `ctrl+alt+e` 常被输入法/软件/显卡等注册为全局热键），此时按键不会送达目标应用；**不得假设 `ctrl+alt+e` 总是作用于目标应用**，结果/文档需说明该局限并在验收中选择可控快捷键。
  - 某些组合（如 `ctrl+alt+del`、安全注意序列、受保护桌面/锁屏/DRM 表面）不可注入或明确拒绝；不支持/被拦截组合必须给出明确错误码与 limitations，而非静默成功。
  - 能力声明：新增独立 capability（如 `input.chordInjection`/等价字段）并公布实现状态 `available|degraded|unavailable`、支持键名/修饰键集合与限制原因；与通用 `globalInput` 的禁用区分，不得把通用全局输入标为可用，也不得在未实现/未协商时伪报支持。
  - 启用策略：组合键注入应受显式策略/配置与确认门控（部署/用户 opt-in 或等效明确策略；默认最小权限），具体默认开关与策略在设计中定稿，不能绕过既有 `protectedTargets`/确认/受保护桌面约束。

#### 2.6.3 安全与确认约束（硬约束）

- **受保护目标确认不得绕过**：组合键命中受保护目标时必须走与单动作一致的既有原生确认（一次性挑战、目标身份/`actionDigest`/nonce/TTL 绑定）；不能因组合键或批量合并规避、缓存或复用批准。
- **风险分类与确认**：组合键需纳入安全规则/确认策略评估；破坏性/高风险组合（如 `alt+f4` 关闭、`ctrl+w`、`ctrl+z`、`shift+delete`、`win+...` 系统组合等，最终清单评审确定）按既有 `deny`/`confirm` 机制处理，至少不得低于对应的单动作/按键风险；不得因使用硬件注入而降级安全门。
- **注入前后目标校验**：注入前校验最新观察的 `snapshotId`/目标身份/几何/窗口句柄；注入前与每个键事件前复核目标窗口仍在前台且 PID/HWND 命中、线程桌面可交互；前台/焦点变化立即中止并报告，避免按键泄漏到其他窗口（尤其是修饰键未释放时切换到其他窗口）。
- **完整性/UIPI 检查**：校验自身与目标进程（含 hosted 子进程）完整性级别和 UIPI 可注入性；更高完整性目标明确拒绝/失败，不静默降级到更强路径。
- **修饰键释放保证**：按下顺序为修饰键→基础键，释放顺序逆序（基础键先放、修饰键后放）；必须在 `finally`/错误/取消/超时/用户接管路径保证释放已按下的所有键，逐个检查释放结果；释放失败必须如实上报并列出未确认释放项/`unknown` 残余，禁止静默报告成功；开始前若检测到目标所需键已被按住（`GetAsyncKeyState` 等）应拒绝或按设计处理，避免叠加状态。
- **用户接管/停止**：用户物理输入接管、停止热键/取消/会话结束在键序列边界与可中断点尽快中止并释放；与 `held input`/lease/释放守护设计集成（记录本动作持有的键并在所有退出路径释放），不得出现粘滞修饰键或阻塞释放路径。
- **严格有界**：组合键长度有界（提案：最多 4 个修饰键 + 1 个基础键，且实际支持集合在能力中公布）；批量内组合键步骤计入 `maxBatchSteps` 与 `maxBatchTimeoutMs` 等既有批次上限，不因 chord 绕过；循环保护（重复相同动作）仍适用。
- **不扩散用途**：组合键专用硬件注入路径只能用于显式声明的组合键动作，不得被用于普通 `click`/`type_text`/`press_key`、鼠标修饰组合或任何未来未审计功能；通用 `method:"global"` 仍按 v0.1/MVP 拒绝（`safety/global_input_disabled`），实时模式继续保持 `globalInput` 不可用。

> **2026-12-20 实现补充（投递后前台变化语义）**：组合键已**完全注入后**的前台断言失败不再算作动作失败。`runtime.ps1` `Send-KeyChord` 只包裹投递后的目标断言，返回 `delivered`+`foregroundChanged`，所有已按键仍在 `finally` 中逆序释放；runtime 在 OK 路径返回 `ok`/`delivered` 并附带结果 extra `foregroundChanged:true` 与 limitation `foreground_changed_after_chord_delivery`。序列中途中止（任一修饰键/基础键按下前的前台/身份校验失败）仍按上文报错；因此“前台/焦点变化立即中止并报告”仅适用于注入过程中的检查，不适用于已完成的投递。真实 `Ctrl+Alt+E`（Everything 全局热键）probe 结果为 `ok`/`delivered`，约 20ms 前台采样器捕捉 fixture→Everything→fixture（该次 `foregroundChanged` 未触发，true 分支仅单测覆盖）。详见 [`../../histories/2026-12/20261220-1907-skydive-chord-foreground-delivery.md`](../../histories/2026-12/20261220-1907-skydive-chord-foreground-delivery.md)。

#### 2.6.4 批处理与结果语义

- 组合键是**一个原子 batch step**：内部按下/释放序列不外泄为多个模型步骤；单动作调用与批量内调用的安全/结果语义一致。
- 批处理语义沿用 §2.2–§2.3：首错即停（失败/拒绝/unknown 后剩余步骤 `not_started`）；`unknown` 不自动重试、不自动继续；已 delivered 的前序步骤不回滚；取消在步骤间/可中断点生效，未开始步骤 `not_started`；目标/快照规则与单动作一致（必须引用最新观察目标，逐动作新鲜度校验）。
- 结果：每步返回 `actionId`/`status`/`delivery`/`errorCode`（脱敏 message），组合键不得在结果/日志/指标中明文回显按键序列或凭据（可含归一化按键数量或脱敏摘要，具体字段评审定稿）；聚合结果区分全部成功/部分完成/全未开始。
- 指标：记录组合键步骤耗时、键按放延迟（如可测）与批次总耗时，沿用既有脱敏白名单；TTFT 仍按 provider 请求度量。

#### 2.6.5 验收标准（后续真实设备验证项，本轮不执行）

- **真实设备安全应用快捷键**：在可控测试应用/fixture（例如 WPF 文本框 + 可识别快捷键）前台实测 `ctrl+a`、`ctrl+c`/`ctrl+v` 或等效可验证快捷键产生预期结果（选中/复制/粘贴），并有只读观察或 fixture 状态核对。
- **失败/释放清理**：注入失败、前台变化、取消或超时场景下，所有已按修饰键与基础键均被释放（无粘滞键）；释放失败如实上报；用户接管/停止可中断并释放。
- **确认与安全**：受保护目标/高风险组合触发既有原生确认且不可被批量绕过；目标完整性/UIPI 不允许时明确拒绝；前台/焦点不匹配、非交互桌面或受保护桌面拒绝且不产生副作用；`method:"global"` 仍返回 `safety/global_input_disabled`。
- **批处理**：`type_text`/`set_value` + 组合键（如 `ctrl+a`/`ctrl+c`、提交快捷键）在单次调用/单个 provider step 内按序执行；第 N 步失败/拒绝/unknown 后剩余 `not_started` 且无副作用；取消/上限（步数/超时/键长）生效。
- **能力与限制诚实**：未实现/未协商/被策略禁用时能力报 `unavailable`/`degraded` 附原因码；明确记录前台要求、UIPI、全局热键可能拦截（含 `ctrl+alt+e` 不应假设总送达目标应用）等 limitations。
- **零回归**：v0.1 协议/观察/动作（含 `press_key auto` 单键与 `method:"global"` 拒绝）与 legacy `mcp`/`call`/REPL/legacy golden 行为保持；旧单键 `press_key` 不变。
- **延迟/指标**：记录组合键操作耗时与批量前后 provider step 数/TTFT/turn 指标；仅声明实测值，不泄漏按键/文本/凭据。

## 3. 非目标

- 不开放**通用**全局输入/物理键鼠注入（`method:"global"` 仍禁用，实时 `globalInput` 保持不可用）；§2.6 的组合键专用硬件级注入能力是唯一例外且仅限组合键动作。不实现任意脚本/循环/条件分支/变量。
- 不通过 posted message 合成修饰键组合；“组合键支持”改按 §2.6 的 **Major（架构变更）** 需求通过硬件级注入实现（当前未实现，报 `unavailable`）。鼠标修饰组合（如 `Shift+Click`/`Ctrl+Click`）不在本次要求内，若后续需要另立设计。
- 不承诺组合键在所有应用/全局热键冲突/UIPI 提升窗口/安全桌面上成功，不承诺消除全局热键拦截。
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
7. 组合键（§2.6，Major（架构变更））：动作契约形态（新 `chord` 类型 vs `press_key` 扩展字段）；实时硬件注入的归属（PowerShell bridge 扩展 vs helper/原生层）与 ADR；支持键名/修饰键集合与规范化顺序；默认启用策略与确认默认值（高风险组合清单）；`ctrl+alt+e` 等易被全局热键拦截组合的限制提示；组合键结果中的按键脱敏表示（固定键名 vs 长度/摘要）与能力字段命名。

> **2026-12-20 已定项（批量动作实现）**：问题 1 选新工具 `perform_actions`（`perform_action` 保持兼容）；问题 2 采用 `maxBatchSteps=8`、`maxBatchTextBytes=16384`、`maxBatchWaitMs=60000`、`maxBatchTimeoutMs=120000` 并在 `extensions.agent.batchActions` 公布；问题 3 保持逐步确认（`perStepConsent:true`，不合并/缓存批准）；问题 4 超时在步骤边界检查（`timeoutScope:"step_boundaries"`）；问题 5 保留批内与跨决策循环保护；问题 6 要求全部非 wait 步骤共享非空 `snapshotId`（`sharedSnapshotRequired:true`）。批量无回滚、失败即停、不自动刷新观察；真实模型批量 E2E 仍待后续验证。

## 5. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`03-action-scheduler.md`](03-action-scheduler.md)
- 输入接管与释放：[`04-input-takeover.md`](04-input-takeover.md)
- 安全与确认：[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 桌面鼠标开窗（M-7）：[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)
- 显示器捕捉与自有 overlay 排除（H-8）：[`18-display-capture-requirements.md`](18-display-capture-requirements.md)
- 真实模型延迟与浏览器 E2E 记录：[`../../histories/2026-12/20261220-0415-skydive-browser-observe-compact-real-search-e2e.md`](../../histories/2026-12/20261220-0415-skydive-browser-observe-compact-real-search-e2e.md)、[`../../histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md`](../../histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md)
