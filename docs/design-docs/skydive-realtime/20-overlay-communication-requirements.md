# Overlay 沟通需求（LLM 与用户通过 overlay 交流，H-10）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计。**2026-12-20 已实现 H-10 纵向切片并真实验证**：provider 工具 `show_overlay`（短消息+简单图形严格 schema/上限）、runtime v0.2 `overlay.show`/`ui.overlayReply` RPC、Electron `llm-message-overlay` + `llm-message-reply` 显式安全回复面板（快捷回复 ack/ignore/stop/clarify + 文本），host 将回复路由 backend `SubmitInput`/`Cancel`；自有 overlay 内容保护 fail-closed；能力 `overlay`（`message`/`graphics`/`userReply`/`maxTextRunes=500`/`maxGraphics=8`/`maxMessagesPerTurn=8`/`maxTtlMs=60000`）。真实 `real-overlay-20261220-054924` passed：消息 overlay 显示 `H-10 overlay OK` 与 target/box 标签、回复面板控件可见，host ok/done、2 provider steps、`imagesReceived=1`、turn 15.66s。**2026-12-20 追加**：Electron `trackWebContentsLoad(win)`（在 `loadFile()` 前挂载 `did-finish-load` 标志）+ `waitForWebContentsLoad` 检查标志，替换 `isLoading()/getURL` 启发式，消除回复面板/消息/状态窗口加载竞态偶发隐藏（修复后 `overlay-reply.mjs` 连续 4 次通过：`overlay-reply-2026-12-19T23-24-06-469Z` 等）；`overlay-reply.mjs` 通过真实可见回复面板 CDP 点击验证 ack/文本 `"reply text OK"`/stop/ignore 均转发 `notifications/user_reply`（`version=1`/`source=overlay`/`seq>0`、无 consent/decision、ignore 隐藏消息 overlay 与回复面板、清理通过），其就绪改等 `dataset.surface==='llm-message-reply'` + 控件 enabled、可见性改查 OS 窗口列表（透明置顶消息 overlay 可使 `visibilityState=hidden` 而 Windows 窗口可见）；`overlay-exclusion.mjs` 等待 `dataset.surface` 后复验通过（`overlay-exclusion-2026-12-19T23-26-00-498Z`）；新增 `real-model-overlay-reply.mjs` 真实模型 E2E 验证 host `handleUserReply`→backend `SubmitInput`/`Cancel` 中断路径：模型 `show_overlay` → 点击回复面板发送 `ACK_RECEIVED` → `notifications/user_reply` → host `EVENT user_reply kind=text`/`EVENT turn_superseded` → 新 turn `finalAnswer=ACK_RECEIVED`（`passed=true failedChecks=[]`，`turnsStarted=2`/`turnsCompleted=1`/`turnsSuperseded=1`/`providerSteps=6`/`consentsRequested=0`，证据 `real-overlay-reply-2026-12-19T23-25-19-589Z`）。**限制**：host 标准排队/非中断回复策略未单独测试；模型被打断后重复 `show_overlay` 数次才 finish（提示词/模型行为观察，可选收紧 prompt）；真实模型回复打断路径仅验证默认中断语义而非所有策略；自有 overlay 矩阵已在全部已实现 Electron 表面完成真实 WGC 像素采样（含 agent 光标/标注/停止 pill；`overlay-exclusion-2026-12-20T08-16-34-467Z` 31/31 checks），`media.images.tap.overlayExclusion:"partial"`，limitation 代码 `overlay_exclusion_unverified` 兼容保留；元素锚点仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点（2026-12-20 起 runtime 解析 frame）；一次无关 chord 测试中模型生成畸形 `show_overlay` 参数触发 `provider_error`（健壮性测试缺口）；chunked resource 未接线；`internal/overlay` 仍为静态领域（Win32 helper 渲染/helper IPC 未接，当前由 Electron 参考宿主 overlay 实现）。详见 [`20261220-0750-skydive-real-overlay-reply-routing.md`](../../histories/2026-12/20261220-0750-skydive-real-overlay-reply-routing.md) 与 [`20261220-0750-skydive-overlay-reply-exclusion-e2e.md`](../../histories/2026-12/20261220-0750-skydive-overlay-reply-exclusion-e2e.md)。
>
> **2026-12-20 追加（H-10 工具错误回传与重试加固）**：畸形工具调用参数（无效 JSON，或如 `show_overlay` 未知/超限字段的无效 payload）不再中止整个 turn 报 `provider_error`（覆盖上文该健壮性缺口表述）。`agentbackend.ProviderTurn` 新增 `ToolError *ToolError`，并新增 `ToolError{Tool,Message}` 与上下文类型 `ContextToolError`；`agentopenai` 在流式与非流式路径把畸形 tool-call 参数或无效工具 payload 转为 `ToolError` turn（usage/timing 仍记录）而非返回错误；`agentbackend` loop 将工具错误追加到历史并在有界步数循环内继续，模型可用修正后的参数重试，且不提交 runtime 动作、不推进 action/overlay 计数。下一次 provider 请求渲染 `tool=<name> error=<bounded message>` 与重试指令，message 上限 300 字符，绝不回显原始参数或凭据。新增测试 `TestMalformedToolCallBecomesToolError`、`TestGenerateStreamMalformedOverlayArgumentsBecomesToolError`（agentopenai）、`TestToolErrorIsFedBackAndTurnContinues`（agentbackend）。验证：`go vet ./...` exit 0；`go test ./internal/... -count=1 -timeout 240s` 全包 ok；legacy `go test . -run TestLegacyMCP` ok；`gofmt` clean。**仍开放**：元素锚点仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点（2026-12-20 起 runtime 解析 frame）；排队/非中断回复策略未单独测试。详见 [`20261220-1415-skydive-h10-tool-error-retry.md`](../../histories/2026-12/20261220-1415-skydive-h10-tool-error-retry.md)。
>
> **2026-12-20 追加（元素锚点 frame 解析与 host 回复路由单测）**：runtime `overlay.show` 现为 element anchor 附加来自当前 session 快照的 additive `frame:{x,y,width,height}`（屏幕物理像素；要求 snapshotId/sessionId/epoch 匹配，快照缺失/过期、未知 index 或不可转发 frame 不附加），客户端自带 `frame` 仍被闭合请求 schema 拒绝；Electron 严格校验 `frame`（仅 element anchor）并结合 `window.screenX/screenY/devicePixelRatio` 映射为 overlay 本地 CSS 像素（缺失或完全在视口外保留中心点 fallback，部分可见夹取）。`cmd/skydive-agent-host/main_test.go` 新增 host 回复路由单测（默认中断、stop→Cancel、ignore/无效 payload 无副作用、ack/clarify 映射）。**2026-12-20 更新**：host 现暴露 `--turn-policy interrupt|queue`（默认 `interrupt`）；queue/stop/waitTurn 行为已有 host/backend 单测；真实模型 queue E2E 现已通过（证据 `real-overlay-reply-2026-12-20T09-52-55-258Z`：`turnPolicy=queue`、`queueCase=queued_inferred_from_timing`、`replyBeforeFirstTurnDone=true`、`replyProcessed=true`、`turnsStarted=2`/`turnsCompleted=2`/`turnsSuperseded=0`/`providerSteps=4`、`finalAnswer=ACK_RECEIVED`、清理通过；`queuedInputStartedObserved=false`，host 排队通知行未被脚本捕获，queue 判定基于时序推断），默认仍为 `interrupt`。详见 [`20261220-1450-skydive-h10-element-anchor-host-tests.md`](../../histories/2026-12/20261220-1450-skydive-h10-element-anchor-host-tests.md)、[`20261220-1520-skydive-h10-host-queue-policy.md`](../../histories/2026-12/20261220-1520-skydive-h10-host-queue-policy.md)。
>
> **2026-12-20 追加（host 直接通知事件与 E2E 直接证据）**：`cmd/skydive-agent-host/main.go` 新增 `statusNoticeName`（仅固定白名单 snake_case：`new_input_interrupt`/`new_input_queued`/`queued_input_started`/`cancelled`/`closed`/`unknown`，空值忽略、未知值归为 `unknown`，不记录任何后端/快照文本）与 `logStatusNotice`（去重并输出 `EVENT notice=<name>`）；`emit` 改为互斥保护且 `emitWriter` 可注入；`main_test.go` 新增 `TestStatusNoticeNameCoversKnownNoticesAllowlisted`、`TestQueuePolicyLogsNoticeEventsWithoutSensitiveText`。`scripts/tests/skydive/real-model-overlay-reply.mjs` queue 模式记录 `queuedNoticeObserved`（`EVENT notice=new_input_queued`）、`queuedInputStartedObserved`（`EVENT notice=queued_input_started`）、`queueDirectEvidence`，两者均捕获时 `queueCase=queued_direct_evidence`、仅一项时为 `queued_partial_notice_evidence`，否则仍保留 `queued_inferred_from_timing` 时序回退（覆盖上文“host 排队通知行未被脚本捕获/queue 判定基于时序推断”的旧表述；原记录作为历史保留）。**诚实说明**：本轮仅静态验证（`gofmt` 干净、`go vet ./cmd/skydive-agent-host` exit 0、`go test ./cmd/skydive-agent-host -count=1` ok、`node --check` exit 0），未重跑真实模型；既有证据 `real-overlay-reply-2026-12-20T09-52-55-258Z` 早于 notice 输出（仍为 `queued_inferred_from_timing`/`queuedInputStartedObserved=false`），使用有效 key 重跑后 queue E2E 应报告 `queueCase=queued_direct_evidence`（待验证，不宣称已通过）。详见 [`20261220-2138-skydive-h10-host-notice-events.md`](../../histories/2026-12/20261220-2138-skydive-h10-host-notice-events.md)。
>
> **2026-12-20 追加（H-10 模型侧 overlay clear，仅静态/单测）**：既有 runtime v0.2 `overlay.show {version:1,clear:true}` 与 Electron `ui.overlayMessage` clear 已能清除显示的模型消息 overlay 与回复面板（既有测试 `rt_overlay_show_windows_test.go`、`scripts/node-repl/llm-message-overlay.test.mjs`）。本次补齐模型侧闭环：`agentbackend.OverlayMessage` 新增 `Clear`；`NormalizeOverlayMessage` 接受仅 clear 并拒绝 clear+message/graphics；`ValidateOverlayAnchors` 对 clear 为 no-op；新增 `OverlayResultStatusCleared="cleared"` 与 `OverlayClearedResult(delivered)`（note `"local model overlay cleared; this does not confirm the user read, understood, agreed or replied"`）；`dispatchOverlay` 保留 cleared 状态、不覆盖为 failed/not displayed；clear 仍计入 `OverlayMaxMessagesPerTurn=8`，绝不映射为 OS 输入/held input/consent。`agentopenai` `show_overlay` 工具新增可选 boolean `clear`（schema properties + `anyOf` required clear；`clear:true` 混用 message/graphics 由 normalization 拒绝，`clear:false` 且无 body 仍拒绝；描述与 system prompt 规则 10 更新；`overlay_result` 上下文渲染 `status=cleared`）。`runtimeadapters.ShowOverlay` 在 RPC 前归一化，clear 仅发送精确 `{"version":1,"clear":true}`，严格解码结果，clear 结果中的非空 `id` 视为 malformed，`delivered==0` 映射为 `overlay/ui_unavailable` 的 rejected/not_started，否则返回 cleared/delivered；非 clear 路径不变。新增测试 `agentbackend/overlay_test.go`（normalize clear、anchors no-op、clear 流程无输入/无 consent/note/每 turn 上限）、`agentopenai/overlay_test.go`（schema/解析/拒绝混用与 `clear:false` 空 body/提示词与上下文渲染）、`runtimeadapters/overlay_test.go`（精确参数/cleared 结果/零 delivery/非空 id 与未知字段 malformed/混用 RPC 前拒绝）。**残余限制**：无 id/revision 替换/更新，无幂等键/摘要去重；每条 show 仅替换单条最新消息；clear 结果不携带 id；本轮未重跑真实模型/Electron E2E（既有 E2E 证据早于本次后续改动）。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。
>
> **2026-12-20 追加（H-10 overlay 消息 id/revision 更新与幂等去重，仅静态/单测；收敛上文无 id/revision/幂等限制）**：模型可经 `show_overlay` 可选 `id`（1..64 字符 `[A-Za-z0-9._-]`，拒绝保留前缀 `ovl-`）、`revision`（1..1,000,000，必须带 `id`）与 `idempotencyKey`（1..64 字符 `[A-Za-z0-9._:-]`）更新/替换单条显示消息并安全重试。`agentbackend.OverlayMessage` 新增 `ID`/`Revision`/`IdempotencyKey`，`NormalizeOverlayMessage` 严格校验且 clear 拒绝上述任一字段 presence；`OverlayResult` 新增 `revision`/`duplicate`/`currentRevision`，新增 `overlay/revision_conflict`/`overlay/idempotency_conflict` 与固定 duplicate note（不确认用户已读/理解/同意/回复）；`dispatchOverlay` 保留字段/note，仍计入每 turn 8 条上限，不映射 OS 输入/consent。`agentopenai` schema/解析/提示词规则 10 更新并渲染 `revision`/`currentRevision`/`duplicate`，非法参数仍转 `ToolError` 继续 turn。runtime `overlay.show` 闭合参数新增三字段并引入 per-session/turn 内存状态（有界 32-id FIFO revision 表 + 有界 64-key/10 分钟 TTL 幂等缓存，仅存摘要与安全结果元数据，不存消息/图形文本）；同 id 省略 revision 自动 current+1、显式 current+1 更新、同 revision 同摘要为 `duplicate:true` 重放（无通知/不递增 seq）、过期或摘要不同或跳跃冲突附 `currentRevision`；幂等键先于 revision 判定，同 key 同归一化摘要重放、不同摘要冲突；仅 `delivered>0` 提交状态；turn-ended/session shutdown/新 session 重置；clear 保持既有精确行为/通知/结果不变。能力 `extensions.overlay` 新增 `messageId`/`messageRevision`/`messageIdempotency`/`maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/`maxTrackedMessages:32`。Electron `llm-message-model.mjs` 接受可选 revision（要求 id、clear 拒绝、未知/`idempotencyKey` 仍拒绝）且 `main.js` timer 身份含 revision，Node 测试 10 项。**限制**：仅静态/单测，无真实 Electron/WGC/真实模型 E2E；状态仅 turn/session 内存并在 turn 结束/重启丢失；缓存会淘汰/过期；clear 仍不支持按 id/revision 定向清除，多消息堆叠/自动 turn-end 显示清除/回复面板与消息 id 关联仍推迟；旧 Electron 校验器会拒绝 revision 直到更新。详见 [`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](../../histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md)。
>
> 优先级：**H-10 / High（不改变核心架构）**（见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.13）。用户于 2026-12-20 要求：“让overlay多一个功能：支持llm和用户沟通。允许llm在overlay上输出消息，文字和简单图形，方便llm指示，或是和用户交流。”
>
> 优先级理由：仓库已有规划/静态的 overlay 文档、ops、标注形状（rect/line/arrow/circle/ellipse/text/label 等）、锚点与 agent 光标模型（`internal/overlay`，见 [`05-overlay-and-annotations.md`](05-overlay-and-annotations.md)），Electron main/overlay 窗口、受信任状态卡片/指示器/preload，以及 `agentbackend` 状态/事件与输入队列和 additive 协议能力基础；本需求是在这些既有基础上增加面向模型的消息/图形输出与用户回复通道，属于既有 overlay/通信路径的 additive 扩展，不改变媒体/动作/安全核心架构，故为 **High** 而非 Major。
>
> **设计北极星 / 目标层次（2026-12-20）**：本项目基本目标是让 LLM 像真人一样键盘/鼠标操作电脑。Overlay 沟通让模型能像助手一样用屏幕上的短消息/箭头/高亮向用户指示或交流，并让用户反馈/纠偏，增强真人式协作与用户监督；它不替代窗口/元素解析加速器，也不替代 M-6 组合键、M-7 桌面鼠标开窗、H-8 显示器捕捉等真人式操作能力，与 H-9（状态显示）互补而不重叠：H-9 显示模型当前阶段，H-10 承载模型主动发出的消息/图形与用户对模型的回复。

## 0. 目标与场景

- **LLM → 用户**：模型通过 overlay 输出简短消息文本与简单图形，用于指示目标或配合解释，例如：“已找到搜索按钮 →”并用箭头指向观察到的元素；用矩形/圆形高亮目标；用文字标签/指针/简短步骤列表说明下一步；用连线/箭头指示流程；在 M-7 用鼠标开窗前提示用户“将从开始菜单打开记事本”。
- **用户 → LLM**：用户在 overlay 上向模型的当前会话回复短文本，或使用有界快捷回复（例如确认收到/忽略/停止/需要澄清等），回复作为**认证的用户输入**送达 agent（下一输入/turn 或按现有队列/中断策略处理）；用户消息与动作确认/授权对话框是不同通道，**不能替代或自动批准**任何受保护确认/采集授权，也不能绕过原生对话框。
- 用途是“指示/轻量对话/协作”，不是仅做状态展示（状态显示见 H-9），也不是任意聊天客户端/富文本/网页；找不到目标或无法显示时如实报告。
- 支持场景示例：模型在浏览器/WPF 任务中显示“点击这里”+箭头锚定观察到的元素；用户回复“不是这个，请用搜索框”送达模型并在下一轮响应；模型用 1/2/3 短步骤列表说明计划；TTL 到期或 turn 结束自动清理。

## 1. 模型侧 additive 契约（提案）

- 新增可协商的模型输出动作/工具（例如 overlay/communicate 形态；最终名与字段评审定稿），additive 于现有动作/provider 契约，不破坏单动作/批量/既有 `perform_action`：
  - `message`：`{ text, severity?, ttlMs? }`（`text` 为显示给用户的短消息；`severity` 可选 info/notice/warn/error 等白名单枚举；`ttlMs` 可选自动消失时间）。
  - `graphics[]`（有界）：`{ kind, anchor/target, label?, style?, ttlMs? }`；`kind` 首期支持简单安全图形：`arrow`、`rect`、`circle`/`ellipse`、`line`、`highlight`/`marker`、`label`/`text`、`pointer`，可选简单步骤列表（step list，如 1–5 条短文本）；**不**支持任意 path/HTML/脚本/URL 打开/图片上传/富文本。
  - 锚点/坐标：优先引用最新观察的 `snapshotId`+`elementIndex`（窗口/元素锚定，按最新观察身份/几何校验），或显式 `window`（窗口坐标）或 `screen`/`display`（桌面物理坐标，注明空间与 DPI/缩放）；坐标必须落在有效桌面/显示器范围并有界；帧/窗口/元素使用最新几何，过期/不匹配拒绝或标记失效，不画在未观察/越界位置。
- 严格校验与上限（提案默认，具体值/配置入口评审定稿并在能力中公布）：
  - 单条消息文本长度上限（如 ≤1000 Unicode 字符，UTF-8 字节上限约 8 KiB 量级）、图形文本 label 更短（如 ≤200 字符）；每条消息图形数（如 ≤16）；每 turn 消息/图形总数与总字节（如每 turn ≤8 条消息、≤1 MiB 累计渲染预算）；TTL 范围（如 500–60000 ms，默认约 8000 ms）；刷新/更新频率有界。
  - 超限/畸形/空消息/未知图形类型/非法坐标/未知锚点整条拒绝并返回明确错误码，不静默截断后假装完整展示。
- 结果与语义：返回 `status`/`delivery` 明确表示**已在本地 overlay 渲染/显示**（以及 revision/id），**不**代表用户已读、已理解、已同意或已回复；没有用户回复时不得声称用户确认/同意/已读。通信不阻塞 agent 的正常动作/确认/步骤推进（非阻塞、有界队列/latest-wins 或明确排队策略），也不是输入注入动作、不占用 `held input`。
- 幂等/更新/清理：支持消息/图形 id/revision 的替换/更新/清除（`communicate` 或等效 clear/cancel），重复提交同摘要幂等，revision 冲突明确报错；turn 结束/取消/session 结束/TTL 到期清理；新消息覆盖/合并策略明确（不无限堆叠遮挡屏幕）。
- 协议/版本：作为 additive 能力/动作进入 v0.2/下一版可协商扩展并公布能力/限制（如 `overlay.communication`/equivalent 与 max 限制、是否支持用户回复/图形类型）；**v0.1 协议/旧 `mcp`/`call`/`snapshot`/`doctor`/REPL/legacy golden 冻结不变**；未实现/未协商返回 `unavailable`，不伪报。

## 2. 渲染与交互 UX

- Overlay 为透明、置顶（topmost）显示表面；**被动消息/图形不抢焦点、不阻塞输入**（click-through 或等价：鼠标/键盘事件透传到底层应用；overlay 自身不捕获键盘输入）。仅用于回复/快捷回复/关闭的交互控件限制在一个**显式安全面板**（显式打开/聚焦时才接收输入，独立于被动绘制层；不得因模型输出突然弹出抢焦点面板导致误输入）。
- 文本与图形渲染：
  - 支持中文/Unicode 可读显示（字体回退/截断/换行/行数上限）；对控制字符、双向覆盖字符、超长行、恶意/混淆内容进行清洗/转义；**不得**渲染任意 HTML/脚本/iframe/外链/本地文件/图片 URL，不自动打开浏览器/URL，不执行模型提供的样式表达式；图形用白名单简单矢量（D2D/Canvas/等效）绘制，颜色/线宽/透明度在安全样式集合内。
  - 布局/层级/队列：有界同时显示数量与屏幕占用区域，避免覆盖关键 UI/任务栏/安全对话框；堆叠/碰撞/多显示器/DPI 缩放坐标正确；消息可带 timestamp/序号但不得暴露敏感内部信息；H-9 状态表面与 H-10 通信消息共存时位置/层级协调（状态不被消息完全遮挡或反之，可配置/最小化/隐藏）。
  - 生命周期：TTL 自动过期、用户手动关闭/忽略、`turn-ended`/cancel/session 结束清理；支持替换/更新/清空；取消悬停/动画不拖慢 agent loop；overlay 锚点窗口移动/关闭时按既有 `overlay.anchorLost` 约定更新/移除并如实上报（不画在错误位置）。
  - 无障碍与用户可控：可读字号/高对比度/主题适配（暗/亮背景可读性）、可静音/隐藏 overlay、可关闭用户回复入口；必须避免被误认为系统/安全原生对话框。
- 与其他 overlay 的协调：沿用 MD-3/`05` overlay 文档/ops/annotations/agent 光标/指示器架构与生命周期，不重复实现多套互斥 written surface；与指示器/确认弹窗/状态卡分层，**自有 overlay 必须按 H-8 设置捕获排除（`WDA_EXCLUDEFROMCAPTURE`/`setContentProtection` 等）并经 WGC 像素验证**，不进入视频/显示器帧/截图；内容保护失败时 fail-closed（隐藏/拒绝显示/报 degraded）。

## 3. 用户回复与通信语义

- 用户回复路径：用户在显式安全回复面板输入文本或点击有界快捷回复（例如“收到/明白”“忽略”“停止”“需要澄清/重试”等可配置白名单），经受信任 Electron main/pipe/本地通道回到 agent/host；用户回复是**已认证的用户输入**（带来源标识：本地用户/overlay 通道，区别于模型输出/系统消息），按现有会话输入/队列/中断策略送达（下一输入/turn 或排队；中断/停止遵循既有用户控制语义）。
- 与当前 turn/动作/确认的交互：待处理用户消息不得自动批准/绕过任何原生确认/采集授权/受保护目标确认；在 `awaiting_consent` 时用户回复仅作为普通用户消息/停止请求按既有策略处理，不能替代 `ui.decision`；用户点击停止/取消按既有控制路径中断并释放资源；模型不能在无用户回复时宣称用户已确认/同意/已读；用户快速回复“确认收到”不构成动作授权。
- 顺序/时延：同一会话内用户消息按提交顺序编号/排序送达，重复提交幂等；记录提交→agent 收到→模型响应时延；离线/会话不可用/队列满时明确告知用户消息未送达，不静默丢弃或伪装成功。
- 会话记录：对话与显示消息仅 **session-local**、有界（如最多 N 条/TTL 清理），默认**不落盘**、不写入 journal/日志/指标原文；用户可关闭/隐藏/清除对话；不把消息/回复文本回传外部网络（仅按既有模型提供方上下文策略，用户输入作为用户消息进入模型时遵守既有发送规则与隐私限制）。
- 用户控制：可静音/隐藏模型消息、关闭快捷回复、配置 overlay 位置/透明度/字号（提案，具体入口评审）；用户输入文本与模型输出不得被记录到 unsanitized 日志。

## 4. 安全与隐私（硬约束）

- **模型输出是不可信内容**：对 LLM 文本/图形标签做严格转义/清洗/长度限制，不得包含/显示 API key、token、密码、系统提示词、完整观察/动作敏感文本或其他凭据；防止模型生成钓鱼/误导内容（不得伪装为系统提示/安全确认/授权对话框；系统/宿主消息需明确来源标签，模型消息明确标记为模型）；限制长度/频率/数量防刷屏/遮挡/DoS。
- **用户回复是不可信用户内容**：作为普通用户输入进入模型上下文，不得直接提升权限、批准受保护动作、绕过 `ui` 管道/确认/UIPI/安全规则，也不得触发任意 shell/启动/全局输入；防提示注入/数据外泄在 limitations 中说明（模型可能被用户/页面内容诱导，仍受既有安全门约束）。
- **防点击劫持/输入拦截**：被动 overlay 必须点击穿透、不能拦截/记录用户键盘或伪装成其他窗口输入；显式回复面板仅包含固定安全控件，不接受模型注入的任意表单/链接/按钮文案，不与原生安全对话框重叠/混淆；不能通过 overlay 诱导用户点击危险位置（不把图形画在原生确认按钮上/不可伪造确认 UI）。
- **与既有安全通道分离**：采集授权/受保护目标确认/停止热键/物理接管仍是独立原生/可信通道，overlay 消息无法冒充/覆盖/绕过；受保护目标规则、采集授权/指示器、UIPI、无默认媒体落盘等既有不变量不变。
- **捕获排除**：按 H-8 全部自有 overlay（含通信消息/图形/回复面板）必须排除于显示器帧/视频/截图之外；排除失败 fail-closed；不因 overlay 可见而暴露给模型采集帧。
- **日志/持久化**：仅记录安全元数据（计数/长度/丢弃原因/延迟等），不记录消息/回复原文、不持久化对话（默认 session-local）；无凭据/密钥泄漏。

## 5. 可观测性与验收标准（后续真实设备验证项，本轮不执行）

- 指标：渲染延迟（动作提交→overlay 可见）、显示/拒绝/超限/过期/丢弃计数、用户回复延迟（提交→agent 收到→模型响应）、消息/图形数量与字节、锚点失效次数；沿用既有脱敏/安全 EVENT 风格，不含消息/回复原文或凭据。
- 契约/单测：schema/长度/数量/坐标/TTL 校验；非法/超长/超量/畸形/未知图形/越界坐标/过期 snapshot 拒绝；幂等/revision/更新/清理；XSS/HTML/脚本/URL 注入一律按纯文本/安全矢量处理；结果语义明确 rendered≠acknowledged；无用户回复不产生用户同意/确认状态。
- 真实设备 UI 验收：在真实浏览器/WPF 任务中模型输出文本消息+指向观察到的元素的箭头/高亮/矩形，overlay 正确显示且**不抢焦点、不阻塞输入**，TTL/手动关闭/turn 结束按约定清理；DPI/缩放/多显示器/窗口移动时锚点与坐标正确；H-9 状态与 H-10 消息共存协调。
- 用户回复验收：用户在 overlay 回复文本/快捷回复成功送达 agent，agent 在后续步骤响应；回复路径不批准受保护确认/授权、不绕过 `ui` 管道；`awaiting_consent` 期间回复按既有策略处理；会话结束/失败明确告知未送达。
- 安全验收：模型输出无法显示凭据/密钥/敏感文本；overlay 不抢焦点/不捕获输入/不能伪造原生确认；自有 overlay 被 WGC 像素验证排除（H-8）；显示捕获/点击动作/状态卡/确认流程不受阻挡；多消息超限/刷屏被拒绝或限频。
- 零回归：v0.1 协议/观察/动作、legacy `mcp`/`call`/REPL/legacy golden、既有 overlay/状态卡/确认/指示器行为不变。
- 当前状态诚实：`internal/overlay` 仅领域静态实现（文档/ops/形状/光标/单测），Electron 状态卡/指示器已有受信任基础；LLM overlay 消息/图形/双向回复均**未实现**、**无真实设备验证**；未实现/未协商能力保持 `unavailable`。

## 6. 限制、非目标与待确认问题

- 非目标：不做通用聊天应用/富文本/网页渲染/任意 HTML/脚本/URL/图片上传/文件预览；不做语音/视频通话；不做跨 session/跨设备对话同步；不替代 H-9 状态显示、原生确认/授权对话框、动作/观察接口；不保证所有应用窗口/多显示器/DPI/输入法场景无遮挡；不自动把模型消息发给外部网络或持久化。
- 限制：多显示器/混合 DPI/HDR、输入法光标、全屏独占游戏/受保护表面下 overlay 可见性与坐标可能受限，需 limitations 诚实说明；无安全可靠 overlay 表面（排除失败/不可用）时 fail-closed 报 `unavailable`/`degraded` 而非显示不可信内容。
- 待确认问题：模型动作/工具命名与字段（`communicate`/`overlay_message`、message/graphics 形状）；文本/图形/TTL/频次默认上限与配置入口；用户回复的输入语义（下一 turn 输入 vs 队列 vs 中断策略）与快捷回复集合/文案；显式回复面板的打开方式（用户主动显示 vs 模型请求显示）与快捷键；H-9 状态与 H-10 消息的布局/优先级；对话记录保留上限与用户清空/静音入口；外部 controller host 的回复路由/认证渠道；多显示器/DPI 锚点与无障碍细节。

## 7. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`05-overlay-and-annotations.md`](05-overlay-and-annotations.md)、[`07-state-and-observability.md`](07-state-and-observability.md)
- 输入接管与安全确认：[`04-input-takeover.md`](04-input-takeover.md)、[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 相关后续需求：批量/组合键 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)、桌面鼠标开窗（M-7）[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)、显示器捕捉与自有 overlay 排除（H-8）[`18-display-capture-requirements.md`](18-display-capture-requirements.md)、LLM 状态 overlay（H-9）[`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md)
