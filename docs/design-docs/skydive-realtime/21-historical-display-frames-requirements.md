# 历史显示器帧需求（有界内存历史，支持非当前帧，H-11）

> 状态：**已实现（2026-12-20，仅静态/单元验证；需求与规格基线已收敛）**。默认有界内存历史 30,000ms、`window` 请求种类与逐帧元数据已落入当前工作树；**未运行真实 WGC ≥30s 历史 E2E、真实模型 window E2E 或历史帧 overlay 像素采样**，不得将静态/单测结果表述为真实设备验收通过。早期草案上下文（背景/容量数学/评审问题）保留以说明设计动机；最终契约以 §2–§9 的 2026-12-20 更新为准。详见 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。
>
> 优先级：**H-11 / High（编号可修订；不改变核心架构；已实现静态/单测切片）**（见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.15）。
>
> **设计北极星 / 目标层次（2026-12-20）**：本项目基本目标是让 **LLM 像真人一样操作电脑**。真人不仅看到“现在”，还能回忆“刚才屏幕上是什么”：短暂的 toast/加载态、刚关闭的对话框、点击前后的变化、一闪而过的错误提示。历史显示器帧是 H-8 显示器捕捉（[`18-display-capture-requirements.md`](18-display-capture-requirements.md)）图像路径的自然下一步扩展，为模型提供短时视觉记忆；它不是录制/回放产品，也不是视频模态（全双工视频见 [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)，仍为未实现草案）。
>
> 用户要求（2026-12-20）：LLM 可能请求比上一帧/当前帧更早的屏幕帧；runtime 应保留**有界内存历史（默认 30 秒）**，使模型可以请求非当前的显示器帧。
>
> 锚点：v0.1 协议/旧路径冻结不变；历史帧复用 H-8 的采集、缩放、限帧、缓冲与安全边界，不新增采集架构，也不改变 `latest` 默认语义。

> **2026-12-20 实现状态更新（覆盖本文早期“未实现/草案”表述）**：
> - 旧默认缓冲 `maxBufferImages=8`/`maxFrameAgeMs=2000` 已改为 `maxBufferImages=160`/`maxFrameAgeMs=35000`，默认 `bufferMinFps=5`、`maxBufferBytes=16 MiB`，因此默认配置可保留数秒至约 30 秒的历史目标（受字节/帧数/帧龄先到限制）。
> - `images.pull` 与 `request_images` 新增 `kind:"window"`（不再采用 `sinceMs` 命名）；`latest`/`last_n` 语义与形状不变。
> - 时间窗、`endMs`、`maxFrames`、`degradedReasons`、`availableWindowMs`、`staleGeometry` 均已实现；chunked 资源 TTL 由 30s 提升到 **60s**，单个最新资源可承载多帧 window manifest。
> - `control.pause` 现清空 v2 图片缓冲与 chunk 资源（不递增 `geometryRevision`）。
> - 单元/静态验证通过；真实设备/真实模型 E2E 仍待补，见 §8–§9。

> **2026-12-20 追加（H-11 补丁：零帧窗口降级元数据回传模型，仅静态/单测；收敛 §9“0 帧响应语义限制”）**：新增 optional additive 能力 `agentbackend.ImageResultRuntime{RequestImagesResult(ctx, req) (ImageResult, error)}` 与有界 `ImageResult`/`ImagePullMeta`（`Kind`/`RequestedWindowMs`/`EndMs`/`AvailableWindowMs`/`OldestCapturedAtUs`/`NewestCapturedAtUs`/`Truncated`/`Degraded`/`DegradedReasons`/`StaleGeometry`）；`ContextItem.ImageMeta`（`json:"-"`，不进状态事件/日志）仅作模型上下文。`runtimeadapters` 对 direct/inline-chunked/resource-chunked window 响应（含零帧）返回响应级元数据（非 window `Meta=nil`，`RequestImages` 仍委托 `.Images` 保持不变），`degradedReasons` 清洗为小写 `[a-z0-9_]`、每条 1..64 字节、最多 16 条、去重保序，非法/超长/空 token 丢弃。`agentbackend` 仅在零帧 `ImageWindow` 且 `Degraded` 或带 `DegradedReasons` 时追加空 `Images` 加防御性拷贝 `ImageMeta` 的 `ContextImages`（不伪造帧、不递增 `ImagesReceived`、不改变动作/授权语义）；`latest`/`last_n`/`since`/legacy/非降级空窗口仍不追加。`agentopenai` 对带 `ImageMeta` 的空 `ContextImages` 渲染单行确定性有界文本（`images: [] window requestedWindowMs=... endMs=... availableWindowMs=... degraded=...`，按需附加 `oldestCapturedAtUs`/`newestCapturedAtUs`/`truncated=true`/`staleGeometry=true`/`degradedReasons=...`；无 `image_url`/伪造图片），`ImageMeta=nil` 保持旧通用行；工具描述与规则 8 说明零帧 `degradedReasons` 仅视觉历史上下文、不得作为动作目标/坐标校验或屏幕内容证据、不要无限重试。能力 `media.images.pull.window.zeroFrameDegradedMetadata:true`（additive，保留既有其他键）。**限制**：仅文本元数据行、无逐原因计数器/遥测/状态卡展示；重复相同空窗口重试守卫仍推迟；包装 adapter 若实现 `ImageResultRuntime` 却未转发会回退旧无元数据行为；原因 token 受限/有界；仅静态/单测（`gofmt -l` clean、`go vet`/`go test` 上述四包通过、`git diff --check` exit 0），**无真实 WGC/真实模型 E2E**；H-11 全量/legacy/Node 回归待 H-10/H-9 泳道稳定后统一重跑。详见 [`20261220-2355-skydive-h11-empty-window-degraded-metadata.md`](../../histories/2026-12/20261220-2355-skydive-h11-empty-window-degraded-metadata.md)。

## 0. 背景与问题

- 现有图片缓冲是有界内存缓冲，支持 `latest`/`lastN`/`since`（按 `frameId` 游标）（`apps/OpenComputerUseWindows/internal/rtmedia/buffer.go:151-202`；拉取种类见 `internal/rtmedia/turn.go:27-51`；协议参数见 `internal/rtproto/image_pull.go:9-20`）。
- 默认容量远小于 30 秒：`DefaultBufferMinFps=5`、`DefaultMaxBufferImages=8`、`DefaultMaxBufferBytes=16<<20`、`DefaultMaxFrameAgeMs=2000`（`internal/rtmedia/config.go:31-39`）——8 帧 @5fps 约 1.6 秒，且 2 秒帧龄淘汰会先清空更老帧。
- 能力文档已公布缓冲参数与拉取种类 `latest`/`lastN`/`since`（`internal/rtproto/version.go:181-222`），但没有时间窗种类；模型工具只暴露 `latest`/`last_n`（`internal/agentopenai/provider.go:979-994`），adapter 也只映射这两种（`internal/agentbackend/runtime.go:71-83`、`internal/runtimeadapters/image_pull.go:79-111`）。
- 超预算帧走 v0.2 分块资源传输，但当前只保留**单个最新**的 session-local 资源且 30 秒 TTL（`internal/runtimecmd/rt_v2_windows.go:26`、`:915-951`、`:982-1009`），多帧历史请求会与之交互（见 §4）。
- 因此“模型可请求更早的帧”在草案阶段没有可用路径：既没有时间窗请求，也没有足够长的保留窗口；默认配置下最近 N 帧最多约 1.6 秒。（2026-12-20 实现后：以上为草案基线背景，实际默认值/契约以文首状态、§2–§9 为准。）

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

## 2. 最终契约与接口（additive，2026-12-20 实现）

- **`request_images`（模型工具，`internal/agentopenai/provider.go`）**：在既有 `kind: latest|last_n` 基础上新增 `window`（`sinceMs` 未采用，避免与 `sinceFrameId` 混淆）：
  - `{kind:"latest"}`：不变，默认（省略 kind 时等价）。
  - `{kind:"last_n", count:N}`：不变（`count` 上限 8）。
  - `{kind:"window", windowMs?:int, endMs?:int, maxFrames?:int}`：`windowMs` 为回看窗口（默认 30000，范围 100..30000）；`endMs` 为相对最新缓冲帧的结束偏移（默认 0，必须 `>=0` 且 `< windowMs`）；`maxFrames` 为本次返回帧数上限（默认 8，范围 1..16）。`kind:"window"` 不允许携带 `count`；`latest`/`last_n` 不允许携带 window 字段。
  - provider 解析器把省略/显式 0 的 `windowMs`/`maxFrames` 归一为默认值；混用字段原样传给 backend 拒绝（`agent/invalid_image_request`，静态单测覆盖）。backend `DefaultMaxImagesPerRequest=16`；adapter `DefaultMaxImageFrames=16` 并映射/拒绝窗口参数。
- **`images.pull`（v0.2 协议，`internal/rtproto/image_pull.go`）**：additive 字段，closed schema 仍严格拒绝未知/重复字段及非整数：
  - `kind:"window"` + `windowMs`（省略/0 归一为 30000，范围 100..30000）、`endMs`（默认 0，`0 <= endMs < windowMs`）、`maxFrames`（省略/0 归一为 8，范围 1..16）；既有 `maxBytes` 继续生效。latest/lastN/since 携带任何 window 字段、window 携带 `count`/`sinceFrameId`/`max`、或字段混用均被拒绝。
  - 时间基准明确为**最新缓冲帧的 `CapturedAtUs`**（`timeBasis:"newest_buffered_frame_captured_at"`），不是墙钟“现在”，避免采集暂停时窗口漂移。闭区间选择 `[newestCapturedAtUs - effectiveLookbackMs, newestCapturedAtUs - endMs]`，其中 `effectiveLookbackMs = min(windowMs, 配置 historyWindowMs 当 >0)`。
  - `historyWindowMs=0` 时窗口请求返回空帧与 `history_disabled`；`latest`/`last_n` 仍正常工作。v0.1/legacy 不变。
  - **排序与去重**：按 `CapturedAtUs` 升序（最旧→最新），同一时间戳按 `frameId` 稳定排序；按 `frameId` 去重；同一帧不重复返回。
- **逐帧与响应元数据**：复用既有 `FrameMeta`（`frameId`、`ptsUs`、`capturedAtUs`、`geometryRevision`、`sourceWidth/Height`、`imageWidth/Height`、`scalePercent`、`format`、`byteSize`、`quality`、显示器 bounds/DPI）。window 响应在所有分支（空/direct/chunked/失败）顶层附加：`requestedWindowMs`、`endMs`、`availableWindowMs`、`oldestCapturedAtUs`、`newestCapturedAtUs`、`degraded`、`degradedReasons`、`staleGeometry`。`oldest/newestCapturedAtUs` 描述裁剪后**实际返回**的帧（空时为 0）；`availableWindowMs = min(请求 windowMs, 配置 historyWindowMs, 当前保留缓冲跨度)`（空/禁用时按实际可用值）。降级原因同时并入既有 `limitations` 列表。非 window 响应不包含任何 window 字段。
  - 降级原因闭合集合（能力与实现顺序）：`history_shorter_than_requested`、`history_disabled`、`history_empty`、`no_frames_in_window`、`frames_omitted_for_max_frames`、`frames_omitted_for_max_bytes`、`frames_omitted_for_control_budget`、`history_stale_geometry`、`invalid_window_request`（后者为直接缓冲调用的防御性原因；HTTP/协议入口通常先校验拒绝）。`maxBytes` 裁剪保留最新帧并追加 `frames_omitted_for_max_bytes` 与既有 `request_max_bytes_truncated`；`maxFrames` 裁剪保留最新帧并置 `truncated=true`。
- **`latest` 仍为默认**：不传 kind 或 `kind:"latest"` 时返回单帧最新画面，语义不变；未协商 v0.2 的客户端看不到新字段。
- **Turn-gated**：历史帧仍只在模型 turn 内、由显式请求拉取，不主动推送（既有 `TurnController.Pull` 是唯一投递路径）。
- **能力声明**：`media.images.pull.kinds` 包含 `"window"`；`media.images.pull.window` 声明 `status:"available"`、`timeBasis:"newest_buffered_frame_captured_at"`、`defaultWindowMs:30000`、`minWindowMs:100`、`maxWindowMs:30000`、`defaultMaxFrames:8`、`maxFrames:16`、`endOffsetSupported:true`、`memoryOnly:true`、`notForActionValidation:true` 及完整 `degradedReasons` 列表；`media.config.buffer.historyWindowMs` 公布 min0/max30000/default30000。v0.1 不变。

## 3. 有界内存与容量数学（2026-12-20 采用默认值）

- 历史按**写入缓冲的采样率**保留，即 `bufferMinFps`（默认 5），不是 `maxFps`（默认 30）。近似占用：
  `bytes ≈ windowSec × bufferMinFps × avgFrameBytes`，帧数 `≈ windowSec × bufferMinFps`。
- 30 秒窗口的帧数：5fps → 150 帧；10fps → 300 帧；30fps → 900 帧。
- 在 16 MiB（当前 `maxBufferBytes`）下的每帧平均预算：150 帧 → 约 109 KiB；300 帧 → 约 55 KiB；900 帧 → 约 18.2 KiB。
- 参考实测 JPEG（1280×800）：低质量约 39–46 KiB（`media-probe-1797723277443`/`media-probe-1797720037962` 记录 39,470–45,550 字节）。据此 16 MiB 可容纳约 356–420 帧：5fps 约 71–84 秒，30fps 约 12–14 秒。若平均 100 KiB/帧，则 16 MiB 约 163 帧：5fps 约 33 秒，30fps 约 5.5 秒。
- 结论：**30 秒是保留目标，不是按字节保证的承诺**。默认配置（5fps + 16MiB）在常见帧大小下可接近 30 秒；高 fps/高质量/大分辨率时会先触发字节淘汰，必须如实降级（`availableWindowMs` 与 `history_shorter_than_requested`）。
- **已采用默认配置（`internal/rtmedia/config.go`）**：
  - `historyWindowMs=30000`（允许 `0` 关闭窗口查询；否则 100..30000）。
  - `DefaultMaxFrameAgeMs=35000`（原 2000；跟随历史窗口并留 5s 余量）；`DefaultMaxBufferImages=160`（原 8；覆盖 30s × 5fps 的 150 帧并留余量）；`DefaultMaxBufferBytes=16 MiB`、`DefaultBufferMinFps=5` 保持不变。
- 淘汰策略：沿用最旧优先（年龄 → 数量 → 字节），新帧始终优先；采集/取消/控制通道绝不被缓冲阻塞。
- 单次请求再有界：`maxFrames`（默认 8、最大 16）+ `maxBytes` 双重上限；超限时丢弃最旧帧并置 `truncated=true`（newest wins），绝不截断单帧 base64。
- 降级语义：保留跨度 < 请求窗口时返回现有帧，`degraded=true`、原因 `history_shorter_than_requested`，并给出 `requestedWindowMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`；空缓冲返回空列表 + 原因（`history_empty`）；`historyWindowMs=0` 返回 `history_disabled`；窗口内无帧返回 `no_frames_in_window`（保持既有空列表语义）。

## 4. 与分块资源传输的交互（已采用方案 A + 60s TTL）

- **已采用方案 A（单资源多帧 manifest）**：`images.pull` 超 64KiB 控制预算时创建/替换单个最新 session-local `rtImageResource`，资源内保存本次响应全部帧的 manifest（每帧一个 transfer，`img_0`…）；descriptor 的 `chunkCount`/`totalBytes` 为各帧之和、`chunkSizeBytes=16384`；adapter 按 manifest 顺序拉完全部块并复用严格组装。资源 TTL 提升为 **60s**（原 30s），仍为“单个最新资源”、下一次 `images.pull` 会替换旧资源；上限 16 帧且 ≤4096 块。不新增多资源环/并行传输（方案 B 后续）。
- **window 响应路径**：若全部所选帧作为 direct base64 能装入控制预算（`MaxControlMessageBytes - 1024`，即 64KiB 预算减 1KiB 保留，`directResultSize <= 64512`），直接返回 `frames`；否则整组帧走上述单个多帧 manifest chunked resource（同一响应不混用 frames 与 resource）。`PlanImageTransfer` 失败时回退为丢弃最旧帧并标 `frames_omitted_for_control_budget`，仍受控制预算约束。非 window 单帧超预算行为保持既有 manifest+`images.chunk` 语义。
- **`images.chunk` 校验**：resourceId/transferId/chunkIndex 范围、过期/被替换/清除均返回 `images/unavailable`；TTL 60s 需静态实现，真实长序列拉取耗时未实测。
- **部分拉取失败**：结构化错误，不返回半套帧（沿用现有 adapter 行为）。

## 5. 隐私与安全（硬约束，已实现静态/单测）

- **内存-only、无录制**：历史只在既有 `ImageBuffer` 内存中，不写磁盘；不新增录制、回放、导出、DVR 或磁盘缓存。session 结束释放。
- **同一授权范围**：历史帧仍是显示器采集数据，必须经过既有采集授权/Grant/指示器（见 18 §4），不得用历史请求绕过授权、暂停或受保护目标确认；不扩大 scope。
- **敏感内容**：历史可能包含“现在已经不可见”的内容（已关闭的密码管理器、私聊、通知、剪贴板弹窗）。规则与实时帧一致：仅在模型显式请求时发给用户配置的提供方；不做 OCR/明文提取；受保护目标与安全桌面策略继续适用。
- **已实现清理/门控**：`media.start`、`media.configure` 重建、确认后恢复、`pauseCaptureForConfirm`、媒体丢失/降级、自有 overlay fail-closed 保护门控、`media.stop`/session 结束清空缓冲与 chunk 资源；**`control.pause` 清空 v2 图片缓冲与 chunk 资源但不递增 `geometryRevision`**；paused/suppressed/degraded 期间抑制 helper image-tap 摄取。
- **自有 overlay 排除不变**：历史帧与实时帧走同一采集路径，Skydive 自有 overlay 仍必须被排除（H-8）；不得因历史缓存而保存未排除的 overlay 像素。历史帧尚未做真实 WGC overlay 像素采样（见 §8/§9）。
- **不跨 session**：不跨 session/epoch 保留；断连、pause、session clear 清理。
- **日志/指标**：只记录计数、时间戳、窗口与字节、降级原因；绝不记录帧字节、图像内容、窗口标题或敏感文本。
- **用户控制**：`historyWindowMs=0` 可关闭窗口查询（返回 `history_disabled`/无帧），`latest`/`last_n` 仍可用；单次请求上限由配置控制；历史不能用于动作授权。

## 6. 坐标、几何与动作校验（已实现）

- 每帧携带 `ptsUs`/`capturedAtUs`/`geometryRevision` 与显示器 bounds/DPI；显示设置变化、缩放变化或窗口移动后，历史帧的几何可能已过期。
- **历史帧只作视觉上下文，绝不作动作校验**：动作目标仍必须来自最新 `observe` 的 `snapshotId`/元素身份/几何版本（与 18 §5 相同原则）；不得用历史帧计算点击坐标或验证目标。模型工具 schema/prompt 明文要求。
- **staleGeometry 已实现**：当任一返回帧的 `geometryRevision` 小于当前会话 v2 几何版本时，响应置 `staleGeometry=true`，降级原因与 limitations 追加 `history_stale_geometry`；帧仍可查看但不用于坐标换算/动作校验。adapter 将该布尔值传播到每个 `ImageRef`，provider 上下文明示。
- 时间语义：`ptsUs` 为会话单调时钟（用于排序），`capturedAtUs` 为采集墙钟（用于展示窗口/时间窗基准）；不混用两种时钟做窗口计算（window 相对最新缓冲帧的 `CapturedAtUs`）。
- `scalePercent` 与源尺寸逐帧记录，坐标换算只在边界做一次并绑定该帧元数据。

## 7. 指标与可观测性（已实现）
- `BufferStats` additive 新增：`historyWindowMs`、`historyPulls`、`historyFramesReturned`、`historyBytesReturned`、`historyDegradedPulls`、`historyTruncatedPulls`；在 v0.2 `images.pull` 与 `media.configure` 的 `stats` 中可见。既有 pushed/evicted/rejected/cleared 计数语义保留。
- v0.2 `media.state` 顶层新增 `historyWindowMs`（未协商 v0.2 的 v0.1 响应不变）；`media.configure` 的 `requested`/`effective`/`defaults` 与 `stats` 均包含 `historyWindowMs`。
- 指标不含帧内容、路径、窗口标题或提示词；遵循既有脱敏 EVENT/`TurnMetrics` 风格。未新增独立远程遥测/上传。
- 未实现（后续可观测性增强）：逐原因计数、拉取耗时/最旧帧年龄直方图、chunk 传输耗时、在 diagnostics/状态卡中展示历史占用与降级统计。

## 8. 验收标准与测试期望（单元已完成，真实 E2E 待补）

- **已完成单元（`rtmedia`，`window_test.go` 等）**：时间窗边界（含/不含端点、`endMs`）、升序与 `frameId` 去重、`maxFrames`/`maxBytes` 截断（保留最新）、空缓冲、`historyWindowMs=0`、窗口大于保留跨度时 `degraded` 与原因、`maxFrameAgeMs` 与历史交互、`Reconfigure` 收缩、`Clear`/`Stop` 后为空、统计计数与 JSON。
- **已完成单元（`rtproto`）**：closed schema 按 kind 接受/拒绝字段、混合字段拒绝、范围校验、`windowMs`/`maxFrames` 省略/0 默认、能力声明（含 `window` degradedReasons 顺序）、v0.1 行为不变。
- **已完成单元（`agentbackend`/`agentopenai`/`runtimeadapters`）**：工具 schema → `ImageRequest` → `ImagePullParams` 映射、非法请求拒绝（混用/越界/`endMs>=windowMs`/`count` 非法）、adapter 多帧 chunked manifest 拉取与组装、元数据传播、拒绝混用 frames/resource 或 chunks/resource、畸形响应失败、provider 上下文元数据渲染、空结果语义保持。
- **已完成单元（`runtimecmd`，`rt_history_windows_test.go`）**：window direct/chunked/空/失败分支顶层元数据、`maxFrames`/`maxBytes` 降级、`staleGeometry`、`historyWindowMs=0`、非 window 响应省略 window 字段、`control.pause` 清空窗口与 chunk 资源且几何版本不变、多帧 chunked resource 拉取。
- **待补真实 WGC E2E（本轮未运行）**：真实采集 ≥30 秒后请求 `windowMs:30000`，校验帧 `frameId` 升序、`capturedAtUs` 落在窗口内、最旧帧年龄接近 30 秒（或按字节上限诚实降级）；`latest`/`last_n` 行为不变；多帧 chunked 资源端到端拉取并组装；历史帧中不含自有 overlay 像素（复用 `overlay-exclusion.mjs` 思路）；采集授权/受保护确认路径不受影响；session 结束后缓冲为空、无媒体落盘。
- **待补真实模型 E2E**：真实模型按 prompt 发起一次 window 请求、正确理解元数据、不把历史帧用于动作目标校验；空/降级时诚实报告且不无限重试。
- **零回归**：v0.1 协议、legacy `mcp`/`call`/REPL、现有 `latest`/`lastN`/`since` 与缓冲测试不变（已由静态单测覆盖；旧路径 golden 通过）。

## 9. 限制、非目标与已决/剩余问题

- **非目标**：不做录制/回放/DVR/导出/磁盘持久化；不做全屏视频或全双工视频模态（见 [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)，仍为草案）；不做多显示器/指定窗口扩展（仍为 L-2）；不做音频；不做 OCR/明文提取；不跨 session 保留；不允许用历史帧执行或校验动作。
- **限制**：30 秒只是保留目标，受 `maxBufferImages=160`/`maxBufferBytes=16 MiB`/`maxFrameAgeMs=35000` 约束；高 fps/高质量/大分辨率时实际窗口更短并必须降级；chunked 仍为单最新资源（每次新 pull 替换旧资源、无多资源环/并行传输）、TTL 60s、≤16 帧/≤4096 块；无 since-last-pull 游标；历史内容可能已过期或被用户关闭。
- **0 帧响应语义限制**：当返回 0 帧时，原始 v0.2 协议/运行时响应携带 `degradedReasons`，但 adapter 返回空 `[]ImageRef`，backend 保持既有空结果语义（不追加 `ContextImages`/空结果项），模型不会单独看到原因码；空窗口验证仅在 Go 单测层。
- **已决问题（2026-12-20 实现定案）**：
  1. 命名/字段：采用 `kind:"window"` + `windowMs`/`endMs`/`maxFrames`；不采用 `sinceMs` 或 `endFrameId`。
  2. 默认上限：`maxBufferBytes` 保持 16 MiB；`maxFrameAgeMs` 默认改为 35000、`maxBufferImages` 默认改为 160；默认历史窗口 30000ms。
  3. 历史默认开启（30 秒）；用户/配置可用 `historyWindowMs=0` 关闭窗口查询；模型上下文成本由 `maxFrames`（默认 8、最大 16）+ 既有 16 MiB 提示图片上限控制。
  4. 采集暂停/受保护确认/`control.pause`/媒体降级/overlay 保护降级时清空历史与资源（确认期间不回看确认前帧）。
  5. 分块传输采用方案 A（单资源多帧 manifest）+ 60s TTL；单次最多 16 帧/≤4096 块。
  6. 不新增“自上次请求以来（since last pull）”游标；仅提供时间窗请求与既有 `sinceFrameId`。
  7. 几何失效判定采用 `frame.GeometryRevision < 当前 geometryRevision` → `staleGeometry=true` + `history_stale_geometry`；高 DPI/多显示器/HDR 仍为 L-2。
- **剩余问题/待验证**：真实设备 ≥30s 保留与 60s TTL 长序列拉取实测；历史帧真实 WGC overlay 排除采样；多帧 chunked 在真实模型/适配器链路的端到端表现；是否需要在后续迭代增加逐原因指标/状态卡展示与 since-last-pull 去重游标。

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
- H-11 历史显示器帧实现记录（静态/单测）：[`../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)

> **2026-12-21 真实 E2E 收敛（覆盖此前“仅静态/单测/真实 E2E 待补”记录，旧记录保留为历史）**：授权真机测试后新增（随后已提交）`scripts/tests/skydive/history-telemetry.mjs` 与 `stub-overlay-history.mjs`。`history-telemetry-run3`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`，真实 runtime + Electron + native helper/WGC + WPF fixture 1700x1100 + consent driver（约 50s）；验证 H-1 媒体遥测缓存进入 `media.state`/`frame.meta`/`images.pull`/帧元数据与 `media.configure` 重置；H-11 真实约 36s 采集后 `kind:"window"` 分块多帧 manifest 16 帧（`img_0..img_15`、总计约 485,626 字节、16 KiB 块、JPEG SOI/EOI、采集时间升序、oldest/newest 边界）、`history_shorter_than_requested`、`frames_omitted_for_max_frames`、`endMs` 排除、短窗口、`historyWindowMs:0` 返回 `history_disabled`、`control.pause` 清空缓冲/资源（`history_empty`、旧 chunk 返回 `images/unavailable`）。`stub-overlay-history-run3`（确定性 host + runtime + Electron + 脚本化 OpenAI SSE stub + WPF fixture 520x360 + consent driver，仅 dummy key）：`PASSED=true`、`failedChecks=[]`；零帧窗口 `requestedWindowMs=100 endMs=99 degradedReasons=no_frames_in_window` 以模型上下文字行 `images: [] window ...` 到达且无伪造 image parts，并验证 H-10 overlay revision/幂等/clear 与最终 `MODEL_OVERLAY_HISTORY_DONE`。验证：Node 121/121、`node --check` main/preload/renderer、Go vet/build、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` pass（0.096s）、`git diff --check` exit 0；`runtime.ps1`/Go 本阶段未改；`OCU_MODEL_API_KEY` 缺失故无真实模型 window E2E。**残余限制**：不宣称未压缩/高 FPS 容量；多显示器/混合 DPI 仍不变；仍单个最新 chunked 资源（无多资源环/并行/since-last-pull 游标）；历史帧真实 WGC overlay 像素采样未单独执行（沿用实时帧排除矩阵）；H-2 延后、H-6 CI runner 未验证、M-7 Start/搜索延后。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。
