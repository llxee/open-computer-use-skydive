# LLM 状态 Overlay 需求（显示等待FT／思考中／设计动作中，H-9）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计。**2026-12-20 已实现 H-9 纵向切片并真实验证**：`agentbackend` 阶段事件 `waiting_ft`/`thinking`/`designing_action` + 可选 sanitized/capped thinking summary（仅真实 `reasoning_content`、禁用/不支持不伪造）、`ProviderRequest.OnPhase`；`agentopenai` SSE 阶段回调；状态 schema v2 additive llm 字段；runtime v0.2 RPC `overlay.status`；Electron 独立非焦点/点击穿透/内容保护 `llm-status-overlay` 显示精确标签“等待FT”“思考中”“设计动作中”；能力 `overlay.statusPhases`。真实 `real-overlay-20261220-054924` passed：CDP 捕获状态 overlay 文本切换 `思考中→请求图片→等待FT→设计动作中`，host ok/done、2 provider steps、`imagesReceived=1`、turn 15.66s。**2026-12-20 追加**：Electron 新增 `waitForWebContentsLoad`（`isLoading() || !getURL()` 均等待加载完成再呈现）修复状态/消息/回复窗口偶发 `visibilityState=hidden` 的加载竞态；`overlay-exclusion.mjs` 在真实 WGC image-tap 下验证 H-9 状态 overlay（`思考中`）区域 `avgChannelDiff=0`/`changedPct=0`（avg luma 244.59 前后一致、底层 fixture ~233），证据 `overlay-exclusion-2026-12-19T22-54-29-570Z`，关闭状态 overlay 自身真实 WGC 像素排除缺口。**限制**：自有 overlay 矩阵已在全部已实现 Electron 表面完成真实 WGC 像素采样（含 agent 光标/标注/停止 pill；`overlay-exclusion-2026-12-20T08-16-34-467Z` 31/31 checks），`media.images.tap.overlayExclusion` 现为 `"partial"`，runtime limitation 代码 `overlay_exclusion_unverified` 兼容保留（消息描述已验证矩阵与残余缺口：光标轨迹未逐像素采样、停止 pill 真实鼠标命中/不激活未验证、多显示器/混合 DPI 为 L-2）；一次无关 chord 测试中模型畸形 `show_overlay` 参数触发 `provider_error`（robustness 测试缺口）；细化时延/摘要关闭等端到端验收未全部覆盖；chunked resource 未接线。详见 [`20261220-0750-skydive-overlay-reply-exclusion-e2e.md`](../../histories/2026-12/20261220-0750-skydive-overlay-reply-exclusion-e2e.md)。
>
> **2026-12-20 追加（H-9 思维摘要可选关闭，仅静态/单测）**：`cmd/skydive-agent-host` 新增 `--thinking-summary auto|off` 标志（默认 `auto`，trim/大小写不敏感归一，非法值退出码 2），并映射到既有 `agentbackend.Options.DisableThinkingSummary`；`off` 只丢弃 `thinkingSummary`、保留 `thinking` 阶段与“思考中”显示。思维摘要仍只在 provider 真实返回 `reasoning_content` 时显示，绝不编造/推测。host 结果 JSON 新增 `thinkingSummaryPolicy`（`auto`/`off`）与 `limitations`；`thinkingSummaryLimitations(policy, reasoning)` 在策略 `off` 或归一化 `reasoning_effort` 为 `none` 时输出去重后的 `thinking_summary_unavailable`，`auto` 且非 `none` 时不输出限制。测试：`main_test.go` 新增 `TestParseThinkingSummaryPolicy`、`TestThinkingSummaryLimitations`、`TestHostResultJSONIncludesThinkingSummaryPolicyAndLimitations`（`go test ./cmd/skydive-agent-host` 通过）。**限制**：仅 host CLI 策略，未新增 runtime capability/UI 设置开关；既有真实模型/Electron overlay E2E 证据早于本变更，本轮仅静态/单测验证，未重跑真实模型/Electron E2E。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。
>
> 优先级：**H-9 / High（不改变核心架构）**（见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.12）。用户于 2026-12-20 要求：“很好，至少我们证明observ让llm在浏览器里可以自由点来点去获取信息了。现在再加一个需求：在overlay上显示大模型当前的状态，至少包含如下状态：“等待FT”, "思考中（如果支持可显示思维缩略）"，“设计动作中””。
>
> 优先级理由：`internal/agentbackend` 已有状态快照/事件（coarse `State` 与事件 broker/coalescer）、`internal/agentopenai` 已有 SSE 流式解析（`reasoning_content`/`content`/`tool_calls` delta 与 TTFT/firstContent 计时），Electron main 已拥有受信任状态卡/overlay 显示与 `setContentProtection` 等排除基础；本需求是在既有状态/overlay UI 上做 additive 阶段事件与展示扩展，不改变媒体/动作/安全核心架构，故为 **High** 而非 Major。
>
> **设计北极星 / 目标层次（2026-12-20）**：本项目基本目标是让 LLM 像真人一样键盘/鼠标操作电脑；本需求是**可观测性/用户信任界面**（让用户实时看到模型在等待/思考/设计动作），不替代窗口/元素解析策略，也不替代 M-6 组合键、M-7 桌面鼠标开窗、H-8 显示器捕捉等真人式操作能力。Overlay 属于 Skydive 自有显示表面，必须服从 H-8 的自有 overlay 排除/捕获安全与既有指示器/状态卡排除策略。

## 0. 背景与目标

- 当前模型循环的 UI 反馈偏粗粒度：Electron 状态卡片把 agent 状态映射为 `thinking`（思考中）、`requesting_images`（请求图片）、`acting`（执行动作）、`awaiting_consent`（等待确认）等，而 provider 侧在一次请求中会经历“等待首 token（网络/TTFT）→ 模型推理/输出内容 → 产生 tool_call 参数/设计下一步动作 → 动作派发执行/确认”等更细阶段；现有 `ProviderTiming` 只在结束时记录 `headersMs`/`ttftMs`/`firstContentMs`/`totalMs`，没有把流式阶段实时暴露给状态卡/overlay。模型 `reasoning_content` delta 目前参与 TTFT 计时但未作为“思维缩略”向用户展示（且是否可用取决于 provider/模型与 `reasoning_effort` 设置）。
- 目标：在 Skydive overlay（及参考宿主状态展示）上实时、准确、有界地显示 LLM 当前状态，至少包含用户指定的三个标签：**“等待FT”**、**“思考中”**（支持时可选显示“思维缩略”）、**“设计动作中”**；让用户直观看到模型在等网络/首 token、思考、还是在构造动作，并保持安全/隐私/不抢焦点/不入镜/不拖慢 agent。

## 1. 必需 UI 状态（精确标签）

以下三个标签为**必须显示**的强制状态，中文文字必须与用户给定一致（可配图标/辅助说明但不得替换标签文本）：

1. **“等待FT”**（精确标签）：已提交模型请求、正在等待首个 token/首个流式输出（含网络往返与 TTFT 等待，即从请求发出到首个非空 delta 之前）。保持精确标签“等待FT”；其“FT=First Token/首 token”语义需在实现/评审中确认并在 UI 帮助/文档中说明，不得因语义确认而擅自改为其他标签。等待 HTTP headers 也涵盖在该阶段内（若后续拆分为“连接中/等待首 token”应作为可选补充，不能移除“等待FT”）。
2. **“思考中”**（精确标签）：模型正在思考/流式输出推理或内容阶段（收到推理或内容 delta 之后、动作规划之前）。**可选“思维缩略”**：仅当 provider/模型确实提供推理摘要/可展示的 reasoning 文本（例如 SSE `reasoning_content` 或独立摘要 API/能力）且策略允许时，可在“思考中”旁/下方显示短小、脱敏、截断的“思维缩略”摘录；若 reasoning 被禁用或提供方不暴露（如 `reasoning_effort: none`、模型/端点不返回 reasoning），只显示“思考中”，**绝不编造、推测或声称隐藏推理内容**。摘要长度/刷新频率/是否可关闭见 §3。
3. **“设计动作中”**（精确标签）：模型正在产生/组织下一步工具调用与动作计划（例如 `perform_action` 的 tool-call 流式参数/参数拼装、动作解析构造与校验阶段），即从**开始出现 tool-call 规划 delta/动作构造**到动作提交派发之前。保持精确标签“设计动作中”；若首个可见输出直接是 tool-call delta（未经内容/推理阶段）可从“等待FT”直接进入“设计动作中”。

可选补充状态（additive，便于用户理解，不替代上述三者）：如“执行动作中”（动作已派发/等待结果）、 “等待确认”（受保护目标/授权对话框）、“请求图片”（`request_images`/`images.pull`）、 “已完成”、“出错”、“已暂停/已取消”、“空闲”；这些沿用既有状态语义并保持能力诚实。

## 2. 状态机、事件映射与时延

- 必需转换（按单次 provider step 与 turn 建模）：
  - `idle/空闲` → **等待FT**：请求已发出、尚未收到首个非空 delta（包括 headers 等待/网络/TTFT）。
  - **等待FT** → **思考中**：收到首个推理（reasoning）或内容（content）delta；若首个可见输出是 tool-call delta 则 `等待FT` → **设计动作中**（或按实现先 `等待FT`→`设计动作中`，不得跳过必需状态语义）。
  - **思考中** → **设计动作中**：开始收到 tool-call/动作规划 delta、或动作参数拼装/校验构造开始（tool-call 阶段包含 “设计动作”到派发前的区间；不得把“网络等待/最终答案流”误标为设计动作）。
  - **设计动作中** → 动作派发/执行（可选“执行动作中”）→ 若命中受保护目标则“等待确认” → 动作结果返回后下一步重新 `等待FT`（多步循环按每个 provider step 更新）；`finish`/最终答案流可保持“思考中”或明确“已完成”（最终答案仅 content 时不得显示“设计动作中”）；error/timeout/cancel 进入“出错/已取消/已暂停”。
- 结束/异常：provider 返回错误、HTTP 失败、流中断、超时、取消/用户接管、会话暂停/结束时必须及时离开进行中状态并显示/上报真实状态；不得停留在“等待FT/思考中/设计动作中”的虚假进行中。
- 无抖动与有界：状态更新需合并/限频（复用既有状态 coalescer，目标 ≤5Hz 或等价有界策略；同一阶段重复事件不导致闪烁）；每个事件带 turn/epoch/provider-step/序号（或版本）以保证有序、丢弃过期事件、跨 turn 重置；不同 turn/会话不得串状态。
- 时延目标：从 agent backend/provider 阶段事件到 overlay 可见更新的目标延迟应快速且有界（提案 ≤100ms 量级，需按 IPC/渲染实测确认）；状态更新必须是**非阻塞**的（UI/overlay 渲染不能拖慢 agent loop、SSE 读取、动作派发或取消/释放路径；队列满采用 latest-wins/丢弃旧状态而非阻塞）。
- 语义区分：明确区分“等待首 token/FT”（尚未输出）与“等待动作完成”（动作已派发在等结果），不得把两者混成同等待状态；`reasoning_effort:none` 时跳过/不产生推理阶段仍应正常经历“等待FT→思考中/设计动作中”并可验证。

## 3. 数据/信任边界、安全与隐私

- **可信状态源**：Overlay 显示的状态来自受信任的 agent backend/Electron main 状态快照与事件（复用 `builder`/`buildTrustedStatusSnapshot`、main 进程 coalescer/白名单路径）；renderer 不得自报/伪造模型阶段或思维摘要；LLM 原始输出不能直接驱动 HTML/任意文本渲染（仅白名单状态文本 + 经清洗的摘要）。
- **敏感信息不显示**：绝不在 overlay/状态卡/事件/日志中显示 API key/token、请求头、系统提示词、完整 observation/观察文本、动作参数全文、输入文本/密码或凭据；仅在安全白名单字段中输出阶段枚举/标签、时间与可选摘要。
- **思维缩略（可选）**：只在 provider/模型真实提供可展示摘要/推理文本时显示（或后续单独摘要 API）；必须按长度截断（提案 ≤120–200 字符或等效）、去除控制字符/敏感模式、限频更新（如每 200–500ms 或更粗，且不逐 token 刷屏）、与完整推理分离；仅 session 内存展示，不落盘、不写入 journal/日志/指标原文；提供用户/配置项关闭摘要（关闭后只显示“思考中”）。不得暴露策略不允许的隐藏思维链或把模型私有 chain-of-thought 全文直接展示；无摘要能力时能力/limitations 明确 `thinking_summary_unavailable`/equivalent，**禁止伪造或让用户误以为看到了真实内部推理**。
- **Overlay 窗口属性**：非焦点、点击穿透（click-through）、不抢键盘/鼠标焦点、不阻塞桌面输入与窗口操作；中文必需标签清晰可读，支持 DPI 缩放/主题对比度/基础无障碍（可读字号/对比度）；显示位置/尺寸不遮挡关键操作（可配置/可隐藏）。
- **捕获排除与既有安全**：该状态 overlay 属于 Skydive 自有 overlay，必须按 H-8 与既有状态卡/指示器策略设置 `WDA_EXCLUDEFROMCAPTURE`/`setContentProtection(true)` 等等效排除并经 WGC 像素验证，不得进入录制/视频/模型显示器帧；内容保护失败时 fail-closed（隐藏/暂停/报 degraded），不暴露 overlay 像素；不绕过采集授权/受保护确认/指示器要求；不新增对全局输入的依赖。
- **日志/持久化**：状态阶段与计数可作为安全指标（阶段持续时间/切换次数/延迟），不含摘要原文或敏感文本；默认不持久化摘要。

## 4. 协议、版本与能力表示（additive）

- 新增/扩展为 additive 事件/状态字段与能力声明（例如 provider/agent 阶段事件：`waiting_ft` / `thinking` / `designing_action` 与可选 `thinkingSummary`/摘要能力字段；最终字段命名与枚举评审定稿），属于 v0.2/下一版可协商扩展；**v0.1 协议/旧 `mcp`/`call`/`snapshot`/`doctor`/REPL/legacy golden 行为冻结不变**。
- 可信状态卡/main 快照路径继续为权威（Electron main 汇总 runtime/agent/provider 事件后向 overlay/状态卡分发），overlay 不直接订阅不可信 renderer 数据；参考宿主 UI-only 模式（`OCU_ELECTRON_UI_ONLY=1`）需支持相同显示；`skydive-agent-host`/外部 controller 如需要可通过既有安全事件/状态接口获得阶段/摘要能力与摘要（是否输出摘要、脱敏/截断由 host/策略决定，不打印凭据/原始推理全文）。
- 能力诚实：provider 不支持流式 reasoning/摘要时能力报 `unavailable` 或限制原因；仅支持粗粒度阶段时如实标注；未实现/未协商前 overlay 不伪报这些阶段或摘要已支持。

## 5. 验收标准与测试期望

- **单元/契约（事件→状态映射）**：`等待FT` 在请求发出后且首个 delta 前成立；首个 `reasoning_content`/`content` delta → `思考中`；`tool_calls` delta/动作构造 → `设计动作中`；首 delta 直接 tool_calls 的路径；`finish`/最终答案、error、timeout、cancel、pause、next provider step 的转换；`reasoning_effort:none`/无 reasoning 字段 → 显示“思考中”且绝不产生/伪造摘要；状态事件乱序/过期/跨 turn 被丢弃/重置；合并限频无闪烁（≤5Hz 或等价）。
- **摘要隐私**：仅当 provider 提供时才显示；截断/清洗/限频生效；可关闭；不落盘/不进日志/指标原文；API key/prompt/观察/动作全文/密码不出现在任何 overlay/状态/日志输出中。
- **真实设备 overlay 验证**：在真实浏览器/模型循环中肉眼/截图或只读工具确认 overlay 随模型请求实际显示“等待FT”→“思考中”（/可选“思维缩略”）→“设计动作中”→动作执行/等待确认/下一轮或完成；切换及时无卡死；非焦点/点击穿透不抢输入；DPI/主题下中文标签可读；状态 overlay 被 WGC 捕获像素验证排除（不入镜）。
- **时延/非阻塞**：记录阶段事件→overlay 更新的延迟与阶段持续时间（如等待FT/TTFT、思考、设计动作），验证 overlay 更新不拖慢 agent loop/动作/取消释放；指标不含敏感文本。
- **零回归**：v0.1/legacy、既有状态卡/runtime 状态/受保护确认/指示器/排除行为不回退；现有 `ProviderTiming` 指标语义保留。
- **当前状态诚实**：现有 backend 粗粒度状态/Electron 状态卡与 provider 流解析已存在，但细分阶段事件、overlay 实时展示与“思维缩略”尚未实现、未做真实设备验证；验收前不得宣称已支持。

## 6. 限制、非目标与待确认问题

- 不替代窗口解析/UIA 观察策略（窗口解析是子集加速器），也不替代 M-6/M-7/H-8 等真人式操作能力；overlay 仅是可观测性/用户信任界面。
- 不保证所有 provider/模型都提供可展示 reasoning 摘要；不暴露策略不允许的原始隐藏 chain-of-thought；摘要展示为可选、可关闭，不是本需求强制能力（强制的只有三个状态标签）。
- 不做录制/持久化推理日志、不做远程遥测、不改变模型输出/动作决策；不通过 overlay 显示完整 prompt/observation/动作/凭据。
- 待确认问题：用户标签“等待FT”的 FT 释义确认（只确认含义不改标签）；是否把 headers 等待单独细分；`思考中`与最终答案流/工具参数构造的精确边界；摘要长度/刷新率/关闭默认值；overlay 与现有状态卡片是合并还是并行显示；外部 host/controller 获取阶段/摘要的接口；语言/无障碍要求与多显示器定位；“设计动作中”的起点（tool_call delta 开始 vs 参数校验完成，提案在首个 tool-call 相关 delta 即进入，校验失败按出错收尾）。

## 7. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`07-state-and-observability.md`](07-state-and-observability.md)、[`05-overlay-and-annotations.md`](05-overlay-and-annotations.md)
- 安全与确认：[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 批量/组合键、桌面鼠标开窗、显示器捕捉（H-8，overlay 排除）：[`16-batched-input-requirements.md`](16-batched-input-requirements.md)、[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)、[`18-display-capture-requirements.md`](18-display-capture-requirements.md)

> **2026-12-20 追加（H-9 runtime/UI 思维摘要开关，仅静态/单测；收敛前文“仅 host CLI 策略/未新增 runtime capability/UI 设置开关”限制）**：在既有主机 `--thinking-summary auto|off` 之上补齐 runtime 与 Electron 参考宿主的显示开关切片。`rtproto` 静态 `extensions.overlay.thinkingSummaryControl = {default:"auto", values:["auto","off"], scope:"runtime", persisted:false}`（保留 H-10/H-11 全部能力键）。Runtime `pipeServer.thinkingSummaryPolicy` 由 `mu` 保护、仅内存：默认 `auto`、进程存活期间跨 session stop/start 保留、进程重启重置、不读写磁盘配置。UI-role 新增闭合 RPC `ui.setThinkingSummary {version:1, policy:"auto"|"off"}` → 闭合结果 `{ok:true, version:1, policy, applied, limitations}`（`limitations` 恒为数组：`auto` 为 `[]`、`off` 为 `["thinking_summary_unavailable"]`；仅策略变化 `applied:true`，重复同值不发通知），仅在变化时向 UI 连接广播闭合通知 `ui.overlayThinkingSummary {version:1, policy, limitations}`；UI-role 无活动会话也接受（可在任何会话协商前设置 runtime 策略，但 v0.1 capabilities/协议不受影响），其他角色/controller 与活动 v0.1 会话拒绝为 `protocol/unsupported_method`；锁纪律为先 `s.mu` 快照 UI 连接再释放后经 `sendUIToUIList` 发送。`overlay.status` 请求闭合 schema 不变并读取策略：`off` 时不向 `ui.overlayStatus` 通知转发 `thinkingSummary`（即使请求提供），保留 `phase`/`turnId`/`step`/`seq`/`updatedAt`，`auto` 下既有校验/脱敏/转发不变，且从不伪造摘要；结果 additive 新增 `thinkingSummaryPolicy` 与 `limitations`，通知 schema 不变。v0.2 动态能力写入 `extensions.overlay.thinkingSummaryPolicy`，`off` 时向 `extensions.limitations` 追加 `{code:"thinking_summary_unavailable", severity:"info", message:"Thinking summary display is disabled by the runtime overlay setting; the thinking phase is still shown."}`（克隆 maps/slices，不污染静态模板；v0.1 能力/limitations 不变）。Host CLI 线程安全学习成功的 `overlay.status` 结果中上述 additive 字段（仅白名单 `thinking_summary_unavailable`，未知/畸形/旧 runtime 缺失忽略；有效策略在 host `off` 或 runtime `off` 为 `off`；`overlayStatusParams(snapshot, policy...)` 兼容旧默认 `auto` 且 `off` 时省略 `thinkingSummary` 保留元数据；最终 `hostResult.thinkingSummaryPolicy`/`limitations` 去重合并 host/reasoning 与 runtime 白名单 limitation，`off` 即使 runtime 未给原因也必报）。Electron `llm-status-model.mjs` 新增冻结 `LLM_THINKING_SUMMARY_POLICIES`、严格 `validateThinkingSummaryPolicy`、纯 `applyLlmThinkingSummaryPolicy`（`off` 返回 `thinkingSummary:null` 副本、`auto` 不变、非法 `null`、不恢复/伪造），`describeLlmOverlayStatus` 不变（仍显示精确“思考中”标签、摘要为空）；`main.js` 内存默认 `auto`/`runtimeSynced:false`，校验闭合结果/通知与 allowlist，UI 连接/策略变化时单飞 latest-wins 同步（5s 超时、失败仅标未同步不重试循环），处理 `ui.overlayThinkingSummary`，在去重/存储/发送前过滤 `llmOverlayStatus`，切 `off` 立即重滤已存 `llmOverlayPayload` 并推送过滤后载荷，切回 `auto` 不恢复旧摘要（仅等下一次真实 runtime 事件）；仅受信任主窗口 frame IPC `skydive:thinking-summary:get/set/changed`（set 接受布尔或精确 `auto`/`off`）。`preload.cjs` 暴露窄 `get/set/on-change` 校验 API；`renderer` 控制面新增“Thinking summary overlay”子面板复选框 `thinking-summary-toggle`（“Show thinking summary (思维缩略)”）与 `thinking-summary-detail`（bridge 缺失/pending 禁用；如实显示策略、runtime 同步/未同步、limitation 与失败）；`llm-status-overlay.html` 保持只读、无控件、无内联脚本。验证（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）：实现泳道 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、定向 `go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed、`node --check` main/preload/renderer passed、`node --test scripts/node-repl/*.test.mjs` 121/121 pass；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）；`runtime.ps1` 未改、无 dist 重建。**限制**：仅内存无持久化（runtime/Electron 重启重置 `auto`，同一 Electron 存活期间 UI 重连重新同步本地偏好）；last-write-wins 无多 UI 所有权/序号；仅门控显示，不影响 provider/consent/输入；runtime 仅在明确 `off` 时输出 limitation（不因缺失摘要自动产生）；host 仅从成功 `overlay.status` 学习 runtime 策略（退出前无调用则只报告 host/reasoning 策略）。详见 [`20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`](../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md)。

> **2026-12-21 真实 E2E 收敛（覆盖前文“无真实桌面/Electron/WGC E2E”；旧记录保留为历史）**：授权真机测试后 `scripts/tests/skydive/overlay-contract.mjs`（raw controller v0.2 + observer UI pipe + 真实 Electron UI-only + CDP，无模型/夹具）通过，证据 `overlay-contract-run14`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`；覆盖 H-9 真实 Electron 开关/状态 overlay/关闭过滤/不恢复旧摘要/自动恢复/关闭能力跨 session 重启持久（及 H-10 消息 overlay/revision/幂等/clear、H-8 runtime 门控）。**实测发现并修复真实产品缺陷**：`clients/electron/src/main.js` `sendUiThinkingSummaryRequest` 未解包 `sendPipeRequest` 的 `{ok:true,value}`，导致 `drainThinkingSummarySync` 读 `response.policy` 为 `undefined`、破坏运行时策略并拒绝所有 `applyLlmOverlayStatus`（状态 overlay 不显示、同步看似失败）；现成功时返回 `response.value || {ok:false,error:'invalid_result'}`、失败响应保留，`scripts/node-repl/thinking-summary.test.mjs` 增 `response.value` 回归断言。`scripts/tests/skydive/stub-overlay-history.mjs` 证据 `stub-overlay-history-run3` 通过（7 个脚本化 provider step 含 overlay 更新/clear；无真实模型）。验证：`node --check` main/preload/renderer exit 0、Node 121/121 pass、Go `go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过、legacy `TestLegacyMCP` pass（0.096s）、`git diff --check` exit 0；`runtime.ps1`/Go 未改；`OCU_MODEL_API_KEY` 缺失，未跑真实模型网络 E2E。残余限制：真实模型思维摘要文本/`--thinking-summary off` 真实模型 E2E 仍未做；设置仅内存不持久化、last-write-wins 无多 UI 所有权；仅显示门控不改 provider/consent/输入；host 仅从成功 `overlay.status` 学习策略。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。
