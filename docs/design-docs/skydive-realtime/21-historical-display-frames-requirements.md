# 历史显示器帧需求（有界内存历史，支持非当前帧，H-11）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计。**未实现（draft / not implemented）**：当前 `images.pull`/`request_images` 只能取最新帧或最近 N 帧，默认缓冲仅约 1.6 秒（`bufferMinFps=5` × `maxBufferImages=8`），不提供 30 秒历史窗口或时间窗请求。本文描述目标契约，不宣称任何已实现能力。
>
> 优先级：**H-11 / High（提案，编号可修订；不改变核心架构）**（见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.15）。
>
> **设计北极星 / 目标层次（2026-12-20）**：本项目基本目标是让 **LLM 像真人一样操作电脑**。真人不仅看到“现在”，还能回忆“刚才屏幕上是什么”：短暂的 toast/加载态、刚关闭的对话框、点击前后的变化、一闪而过的错误提示。历史显示器帧是 H-8 显示器捕捉（[`18-display-capture-requirements.md`](18-display-capture-requirements.md)）图像路径的自然下一步扩展，为模型提供短时视觉记忆；它不是录制/回放产品，也不是视频模态（全双工视频见 [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)）。
>
> 用户要求（2026-12-20）：LLM 可能请求比上一帧/当前帧更早的屏幕帧；runtime 应保留**有界内存历史（默认 30 秒）**，使模型可以请求非当前的显示器帧。
>
> 锚点：v0.1 协议/旧路径冻结不变；历史帧复用 H-8 的采集、缩放、限帧、缓冲与安全边界，不新增采集架构，也不改变 `latest` 默认语义。

## 0. 背景与问题

- 现有图片缓冲是有界内存缓冲，支持 `latest`/`lastN`/`since`（按 `frameId` 游标）（`apps/OpenComputerUseWindows/internal/rtmedia/buffer.go:151-202`；拉取种类见 `internal/rtmedia/turn.go:27-51`；协议参数见 `internal/rtproto/image_pull.go:9-20`）。
- 默认容量远小于 30 秒：`DefaultBufferMinFps=5`、`DefaultMaxBufferImages=8`、`DefaultMaxBufferBytes=16<<20`、`DefaultMaxFrameAgeMs=2000`（`internal/rtmedia/config.go:31-39`）——8 帧 @5fps 约 1.6 秒，且 2 秒帧龄淘汰会先清空更老帧。
- 能力文档已公布缓冲参数与拉取种类 `latest`/`lastN`/`since`（`internal/rtproto/version.go:181-222`），但没有时间窗种类；模型工具只暴露 `latest`/`last_n`（`internal/agentopenai/provider.go:979-994`），adapter 也只映射这两种（`internal/agentbackend/runtime.go:71-83`、`internal/runtimeadapters/image_pull.go:79-111`）。
- 超预算帧走 v0.2 分块资源传输，但当前只保留**单个最新**的 session-local 资源且 30 秒 TTL（`internal/runtimecmd/rt_v2_windows.go:26`、`:915-951`、`:982-1009`），多帧历史请求会与之交互（见 §4）。
- 因此“模型可请求更早的帧”目前没有可用路径：既没有时间窗请求，也没有足够长的保留窗口；默认配置下最近 N 帧最多约 1.6 秒。

## 1. 目标与用户体验

- 模型可以按**时间窗**请求历史显示器帧，例如“最近 5 秒的帧”“点击发生前约 2 秒的帧”，而不只是“最新一帧/最近 N 帧”。
- 默认历史窗口为 **30 秒**（可配置），`latest` 仍是默认请求；不请求历史时行为与现在完全一致。
- 典型用途：
  - 动作后对比：查看点击前/后的画面变化，判断是否打开了新窗口或发生了状态切换。
  - 捕获短暂内容：读取一闪而过的 toast、加载态、错误提示或刚关闭的对话框。
  - 恢复上下文：窗口被关闭/切换后，回看它刚才的内容。
  - 去重/节流：模型可请求“自上次请求以来的帧”，避免重复拉取相同画面。
- 用户可见的控制：历史可关闭（`historyWindowMs=0`），有内存上限，不落盘；模型/用户可看到“实际可用窗口”与降级原因。
- 诚实体验：请求 30 秒但只保留了 8 秒时，返回 8 秒并明确 `degraded`，不伪称完整历史，也不返回伪造帧。

## 2. 契约与接口（additive）

- **`request_images`（模型工具，`internal/agentopenai/provider.go:979-994`）**：在现有 `kind: latest|last_n` 基础上新增时间窗种类（提案名 `window`，最终命名评审定稿）：
  - `{kind:"latest"}`：不变，默认（省略 kind 时等价）。
  - `{kind:"last_n", count:N}`：不变。
  - `{kind:"window", windowMs?:int, endMs?:int, maxFrames?:int}`：`windowMs` 为回看窗口（默认 30000，范围如 100–30000）；`endMs` 为相对最新帧（或“现在”）的结束偏移（默认 0，用于“点击前 2 秒”这类区间，`endMs` 必须 < `windowMs`）；`maxFrames` 为本次返回帧数上限（默认由配置决定，硬上限如 16，避免一次塞爆上下文）。
  - 备选命名 `sinceMs`（`capturedAtUs >= now - sinceMs`）与 `windowMs` 语义等价，仅命名不同，评审时二选一；不接受同一请求混合多个时间字段。
- **`images.pull`（v0.2 协议，`internal/rtproto/image_pull.go:15-20`）**：additive 字段，closed schema 仍然严格拒绝未知/重复字段（`:22-25`）：
  - `kind:"window"` + `windowMs`、`endMs`、可选 `maxFrames`；既有 `maxBytes` 继续生效。
  - 或扩展现有 `since`：`sinceFrameId` 保持不变，另加 `windowMs` 的独立种类，避免改变 `since` 语义。
  - 时间基准必须明确：`windowMs` 相对**最新缓冲帧的 `capturedAtUs`**（不是墙钟“现在”），避免采集暂停时窗口漂移；响应中同时给出两种时间戳。
- **逐帧元数据**：复用 `FrameMeta`（`internal/rtmedia/encode.go:31-52`）：`frameId`、`ptsUs`、`capturedAtUs`、`geometryRevision`、`sourceWidth/Height`、`imageWidth/Height`、`scalePercent`、`format`、`byteSize`、`quality`，以及显示器 bounds/DPI（有值时）。响应摘要 additive 增加：`requestedWindowMs`、`availableWindowMs`、`oldestCapturedAtUs`/`newestCapturedAtUs`、`frameCount`、`truncated`、`degraded` 与原因码（如 `history_shorter_than_requested`、`frames_omitted_for_control_budget`、`history_disabled`）。
- **排序与去重**：按时间升序（最旧→最新），与 `LastN`/`Since` 一致（`buffer.go:162-202`）；`ptsUs` 单调，同一时间戳用 `frameId` 稳定排序；同一帧不重复返回。
- **`latest` 仍为默认**：不传 kind 或 `kind:"latest"` 时返回单帧最新画面，语义不变；未协商 v0.2 的客户端看不到新字段。
- **Turn-gated**：历史帧仍只在模型 turn 内、由显式请求拉取，不主动推送（既有 `TurnController.Pull` 是唯一投递路径，`turn.go:423-450`）。
- **能力声明**：`media.images.pull.kinds` 增加 `window`（未实现前不添加），并公布默认/最大窗口、最大帧数、时间基准与降级原因；能力诚实，未实现时保持现状。

## 3. 有界内存与容量数学

- 历史按**写入缓冲的采样率**保留，即 `bufferMinFps`（默认 5），不是 `maxFps`（默认 30）。近似占用：
  `bytes ≈ windowSec × bufferMinFps × avgFrameBytes`，帧数 `≈ windowSec × bufferMinFps`。
- 30 秒窗口的帧数：5fps → 150 帧；10fps → 300 帧；30fps → 900 帧。
- 在 16 MiB（当前 `maxBufferBytes`）下的每帧平均预算：150 帧 → 约 109 KiB；300 帧 → 约 55 KiB；900 帧 → 约 18.2 KiB。
- 参考实测 JPEG（1280×800）：低质量约 39–46 KiB（`media-probe-1797723277443`/`media-probe-1797720037962` 记录 39,470–45,550 字节）。据此 16 MiB 可容纳约 356–420 帧：5fps 约 71–84 秒，30fps 约 12–14 秒。若平均 100 KiB/帧，则 16 MiB 约 163 帧：5fps 约 33 秒，30fps 约 5.5 秒。
- 结论：**30 秒是保留目标，不是按字节保证的承诺**。默认配置（5fps + 16MiB）在常见帧大小下可接近 30 秒；高 fps/高质量/大分辨率时会先触发字节淘汰，必须如实降级。
- 配置提案：
  - 新增 `historyWindowMs`（默认 30000，0 关闭历史）。
  - `maxFrameAgeMs` 默认必须 ≥ `historyWindowMs`（当前默认 2000 会在 2 秒时淘汰，`config.go:35`、`buffer.go:281-303`）；或明确年龄上限独立于窗口并在能力中公布。
  - `maxBufferImages` 至少 ≥ `historyWindowMs/1000 × bufferMinFps`（30 秒 × 5fps = 150）。
  - `maxBufferBytes` 是否从 16 MiB 提高（如 32/64 MiB）待真实测量评审（§9）。
- 淘汰策略：沿用现有最旧优先（年龄 → 数量 → 字节），新帧始终优先；采集/取消/控制通道绝不被缓冲阻塞（`buffer.go:38-44`、`:138-143`）。
- 单次请求再有界：`maxFrames` + `maxBytes` 双重上限；超限时丢弃最旧帧并置 `truncated=true`（与现有“newest wins”策略一致，`rt_v2_windows.go:891-905`），绝不截断单帧 base64。
- 降级语义：保留跨度 < 请求窗口时返回现有帧，`degraded=true`、`reason=history_shorter_than_requested`，并给出 `requestedWindowMs`/`availableWindowMs`/最旧帧年龄；空缓冲返回空列表 + 原因（保持现有空列表语义）。

## 4. 与分块资源传输的交互

- 现状：`images.pull` 在单帧装不进 64KiB 控制预算时创建一个 session-local `rtImageResource`，只保留**最新一个**，TTL 30 秒（`rt_v2_windows.go:26`、`:915-951`）；`images.chunk` 校验 resourceId 与 TTL（`:982-1009`）；adapter 顺序拉块、最多 4096 块（`internal/runtimeadapters/image_pull.go:66-69`、`:183-220`）。
- 历史窗口是多帧请求：资源需要容纳多个 transfer。单最新资源意味着下一次 `images.pull` 会替换上一次的资源，adapter 必须在下一次拉取前完成所有块；接近 30 秒 TTL 的长序列也可能过期。
- 方案（评审选择）：
  - **A（最小改动，建议先做）**：保持单资源，但资源内保存本次请求的全部帧 manifest（每帧一个 transfer），adapter 按 manifest 顺序拉完；用 `maxFrames`/`maxBytes` 限制块数远小于 4096。
  - **B（后续）**：小型资源环（如 2–4 个资源）各自独立 TTL，最旧淘汰；允许新请求到来时旧资源仍可完成拉取。
  - **C**：小窗口走 direct base64，只有超预算时才整体转 chunked；不允许同一响应混用 frames/resource（现有约束）。
  - **D**：显式 release / 每请求资源 ID 生命周期；更复杂，暂不推荐。
- TTL 与块数需要实测：若 4096 块在命名管道上可能超过 30 秒，应提高有界 TTL（如 60 秒）或降低单次最大帧数；不得无限延长。
- 部分拉取失败时返回结构化错误，不返回半套帧（沿用现有 adapter 行为）。

## 5. 隐私与安全（硬约束）

- **内存-only、无录制**：历史只在既有 `ImageBuffer` 内存中（明确不写磁盘，`buffer.go:33-48`），`Clear`/`Stop` 清空（`:234-259`），session 结束释放；不新增录制、回放、导出或磁盘缓存。
- **同一授权范围**：历史帧仍是显示器采集数据，必须经过既有采集授权/Grant/指示器（见 18 §4），不得用历史请求绕过授权、暂停或受保护目标确认；不扩大 scope。
- **敏感内容**：历史可能包含“现在已经不可见”的内容（已关闭的密码管理器、私聊、通知、剪贴板弹窗）。规则与实时帧一致：仅在模型显式请求时发给用户配置的提供方；不做 OCR/明文提取；受保护目标与安全桌面策略继续适用。提案：在采集暂停/受保护确认/用户接管/`media.stop` 时**清空或门控**历史，避免回放确认前的敏感画面（待评审，见 §9）。
- **自有 overlay 排除不变**：历史帧与实时帧走同一采集路径，Skydive 自有 overlay 仍必须被排除（H-8）；不得因历史缓存而保存未排除的 overlay 像素。
- **不跨 session**：不跨 session/epoch 保留；断连、pause、session clear 清理。
- **日志/指标**：只记录计数、时间戳、窗口与字节、降级原因；绝不记录帧字节、图像内容、窗口标题或敏感文本。
- **用户控制**：`historyWindowMs=0` 可关闭；单次请求上限由配置控制；历史不能用于动作授权。

## 6. 坐标、几何与动作校验

- 每帧携带 `ptsUs`/`capturedAtUs`/`geometryRevision` 与显示器 bounds/DPI（`encode.go:31-52`）；显示设置变化、缩放变化或窗口移动后，历史帧的几何可能已过期。
- **历史帧只作视觉上下文，绝不作动作校验**：动作目标仍必须来自最新 `observe` 的 `snapshotId`/元素身份/几何版本（与 18 §5 相同原则）；不得用历史帧计算点击坐标或验证目标。
- 若帧的 `geometryRevision` 低于当前会话几何版本，响应标记 `staleGeometry=true`（仍可查看，但明确不可用于坐标换算）；几何过期时拒绝基于该帧的坐标映射，而不是静默错位。
- 时间语义：`ptsUs` 为会话单调时钟（用于排序），`capturedAtUs` 为采集墙钟（用于展示窗口）；不要混用两种时钟做窗口计算。
- `scalePercent` 与源尺寸逐帧记录，坐标换算只在边界做一次并绑定该帧元数据。

## 7. 指标与可观测性

- 沿用 `BufferStats`（`buffer.go:13-31`）并 additive 增加：历史请求数、请求窗口/可用窗口、返回帧数/字节、因 `maxFrames`/`maxBytes`/年龄/数量/字节淘汰的帧数、降级原因计数、最旧帧年龄、拉取耗时、chunk 传输数与块数。
- 指标不含帧内容、路径、窗口标题或提示词；遵循既有脱敏 EVENT/`TurnMetrics` 风格（见 14 §5.5）。
- 建议在 `media.state`/`diagnostics` 中公布 `historyWindowMs`、占用/上限与最旧年龄，便于用户判断是否降级。

## 8. 验收标准与测试期望

- **单元（`rtmedia`）**：时间窗边界（含/不含端点、`endMs`）、升序与 `frameId` 去重、`maxFrames`/`maxBytes` 截断、空缓冲、窗口大于保留跨度时 `degraded` 与原因、`maxFrameAgeMs` 与 `historyWindowMs` 的交互、`Reconfigure` 收缩、`Clear`/`Stop` 后为空。
- **单元（`rtproto`）**：closed schema 按 kind 接受/拒绝字段、混合字段拒绝、范围校验、能力声明、v0.1 行为不变（参考 `internal/rtproto/rtproto_test.go:598-710` 的现有表驱动风格）。
- **单元（`agentbackend`/`agentopenai`/adapter）**：工具 schema → `ImageRequest` → `ImagePullParams` 映射、非法请求拒绝、adapter 组装多帧 chunked manifest、拒绝混用 frames/resource、部分/畸形响应失败。
- **真实 WGC E2E**：真实采集 ≥30 秒后请求 `windowMs:30000`，校验帧 `frameId` 升序、`capturedAtUs` 落在窗口内、最旧帧年龄接近 30 秒（或按字节上限诚实降级）；`latest`/`last_n` 行为不变；多帧 chunked 资源端到端拉取并组装；历史帧中不含自有 overlay 像素（复用 `overlay-exclusion.mjs` 思路）；采集授权/受保护确认路径不受影响；session 结束后缓冲为空、无媒体落盘。
- **零回归**：v0.1 协议、legacy `mcp`/`call`/REPL、现有 `latest`/`lastN`/`since` 与缓冲测试不变。
- **当前状态诚实**：以上均未实现；在实现前能力保持 `unavailable`，不得宣称 30 秒历史可用。

## 9. 限制、非目标与待确认问题

- **非目标**：不做录制/回放/DVR/导出/磁盘持久化；不做全屏视频或全双工视频模态（见 [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)）；不做多显示器/指定窗口扩展（仍为 L-2）；不做音频；不做 OCR/明文提取；不跨 session 保留；不允许用历史帧执行或校验动作。
- **限制**：30 秒只是保留目标，受 `maxBufferImages`/`maxBufferBytes`/`maxFrameAgeMs` 约束；高 fps/高质量/大分辨率时实际窗口更短并必须降级；分块资源 TTL 与单资源限制可能影响多帧拉取；历史内容可能已过期或被用户关闭。
- **待确认问题**：
  1. 命名与字段：`window` vs `sinceMs`；`endMs` 用相对时间还是 `endFrameId`；默认/最大 `windowMs` 与 `maxFrames`。
  2. 默认字节上限是否从 16 MiB 提高（32/64 MiB），以及默认 `maxFrameAgeMs` 是否改为等于历史窗口。
  3. 历史窗口是否始终开启（默认 30 秒）还是需要用户/配置显式启用；对模型上下文成本的影响与“每次 turn 图片预算”如何计。
  4. 采集暂停/受保护确认/用户接管时是清空历史还是仅门控；确认期间是否允许查看确认前的帧。
  5. 分块传输选 A 还是 B；TTL 是否需要提高；单次多帧上限。
  6. 是否需要“自上次请求以来（since last pull）”的去重游标，而不仅是时间窗。
  7. 高 DPI/多显示器/HDR 下历史帧几何失效的具体判定与展示。

## 10. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`02-media-pipeline.md`](02-media-pipeline.md)、[`07-state-and-observability.md`](07-state-and-observability.md)
- 显示器捕捉与自有 overlay 排除（H-8，图像路径前序）：[`18-display-capture-requirements.md`](18-display-capture-requirements.md)
- 全双工视频模态（并行需求）：[`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)
- 安全与确认：[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 图片优先感知与成本控制：[`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md)、[`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)
- 有界 chunked 图片资源传输记录：[`../../histories/2026-12/20261220-0740-skydive-chunked-image-resource-transport.md`](../../histories/2026-12/20261220-0740-skydive-chunked-image-resource-transport.md)
