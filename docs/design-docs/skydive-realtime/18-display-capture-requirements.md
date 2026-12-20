# 显示器捕捉需求（Display/Monitor Capture，忽略本程序自带 overlay，H-8）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计。**2026-12-20 已实现主显示器 Image Tap + 有界 chunked 图片资源传输并真实验证**：native helper WIC JPEG `image_tap`（WGC 主屏 BGRA→有界 JPEG，`FrameTypeImage` 独立管道帧 + 计数/限帧/有界缓冲）、Go `helperipc` wire 解码/`onImage`、`rtproto` `media.images.tap`/`direct_base64_frames` + `chunkedResourceSupported:true`/`chunkedResourceMethod:"images.chunk"`/`chunkedResourceChunkBytes:16384`；runtime `ImageBuffer`/limiter 与 `images.pull` 在 64KiB 内直接 base64，超预算帧走 v0.2 分块资源（单最新 session-local 资源、30s TTL、生命周期清除、`images.chunk` 16KiB 块保留精确 JPEG 字节/元数据，不再强制重编码；仅 `PlanImageTransfer` 失败时保留 `image_reencoded_for_control_budget` 回退）；adapter 顺序拉块校验并组装（≤4096 块）；移除过期 `image_tap_not_wired`/`chunked_resource_not_wired`，limitations 保留 `overlay_exclusion_unverified` 等。真实 `real-model-image-20261220-054421` passed（`imagesRequested=2/imagesReceived=2`、受保护确认 allow 后点击 delivered、protected confirm 等待 4017ms、turn 18.97s）；`media-probe-1797723277443` 真实 WGC 1280x800@50% 返回 manifest+resource（limitations 仅 `overlay_exclusion_unverified`）；`real-model-chunked-20261220-073505` passed（真实模型 `imagesRequested=2/imagesReceived=2`、受保护点击 delivered、`turnDurationMs=17440.758`、TTFT 3790.040/3298.731ms）。**2026-12-20 追加像素排除验证**：`scripts/tests/skydive/overlay-exclusion.mjs` + `windows/compare-jpeg-region.ps1` 在真实 WGC image-tap 1280x800（50%，primaryMonitor）下验证 H-9 状态 overlay（`思考中`）与 H-10 消息 overlay 气泡可见时对应帧区域 `avgChannelDiff=0`/`changedPct=0`，底层 WPF fixture 保持明亮（avg luma ~233），证据 `overlay-exclusion-2026-12-19T22-54-29-570Z`/`23-26-00-498Z`；**2026-12-20 扩展**：指示器、状态卡与回复面板也在真实 WGC image-tap 中验证为像素零变化（全屏 WPF fixture，19 项 checks 全 true，证据 `overlay-exclusion-2026-12-20T05-42-54-699Z`）。**2026-12-20 矩阵完成**：agent 光标/标注/停止 pill 已由 Go runtime 生产者（`cursor.move`/`cursor.stop`/`overlay.annotate`/`ui.stop`）与 Electron 参考宿主实现，并在真实 WGC image-tap 中验证为像素零变化（最终复跑 `overlay-exclusion-2026-12-20T09-37-42-966Z`，PASSED=true、36/36 checks；早前 `...08-16-34-467Z` 31/31；停止 pill 经真实桌面鼠标点击驱动 media streaming→stopped），全部已实现 Electron 表面（指示器、状态卡、状态/消息/回复 overlay、agent 光标、标注、停止 pill）的像素排除缺口关闭；能力 `media.images.tap.overlayExclusion` 现为 `"partial"`（原 `"unverified"`），runtime limitation 代码 `overlay_exclusion_unverified` 为兼容保留、消息已更新为已验证矩阵与残余缺口。**仍保留限制**：光标运动轨迹已在 renderer 几何层采样（`cursor.move` 800ms、19 次 CDP 采样、7 个中间位置、x/y 单调、最终落点精确），但 WGC 像素排除仍只在最终静止位置证明、未做动画中间帧采样；停止 pill 真实鼠标命中/不激活已在本机验证（经 runtime 真实桌面鼠标点击，前台窗口前后不变）；内容保护失败关闭路径已有注入单测（成功/缺失 API/抛错/注入失败 → 永不 ok）；多显示器/混合 DPI 为 L-2、原生授权/确认对话框在采集暂停期间显示；direct base64 仍用于可装入预算；单 session 仅最新资源、adapter ≤4096 块。详见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.11/§5.14 与 [`20261220-0740-skydive-chunked-image-resource-transport.md`](../../histories/2026-12/20261220-0740-skydive-chunked-image-resource-transport.md)。
>
> 优先级：**H-8 / High**（见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.11）。用户于 2026-12-20 要求：“顺便，请支持显示器捕捉（忽略本程序自带的overlay显示）”。
>
> **设计北极星 / 目标层次（2026-12-20 强调）**：本项目基本目标是让 **LLM 像真人一样操作电脑**（真实键盘/鼠标操纵真实桌面与窗口 UI）。窗口/元素解析 + UIA 观察是当前快速可靠的**子集加速器**，不是产品边界；**H-8 显示器捕捉提供“像真人一样看屏幕”的视觉上下文**（含排除 Skydive 自有 overlay），是补齐 UIA/窗口解析未覆盖 UI 与支撑 M-7 鼠标开窗的关键步骤，不是孤立展示功能。安全/授权/受保护确认/UIPI/用户接管/能力诚实不变；当前 `images.pull` 已有界直传帧并接线 chunked resource，自有 overlay 已在全部已实现 Electron 表面完成真实 WGC 像素排除（`overlayExclusion:"partial"`，残余限制见下）；窗口策略不废弃。
>
> 优先级理由：现有 native helper 已实现主显示器 WGC 采集（真实设备 5 分钟视频链路已实测），仓库已有 overlay 像素排除机制（Electron `setContentProtection(true)` / Windows `WDA_EXCLUDEFROMCAPTURE` 等效路径、受保护确认/采集授权对话框暂停采集与指示窗排除、相关像素采样测试），且 v0.2 `media.configure`/`images.pull` 与 `internal/rtmedia` 内存缓冲/缩放/限帧接口已有；将既有主屏媒体/观察路径扩展到“模型可见的显示器帧”并保证 Skydive 自有 overlay 排除，不改变核心架构，因此定为 **High** 而非 Major。多显示器/指定窗口/桌面范围扩展仍属于 **L-2 / Low**（见 14 表），不在本需求内自动升级。
>
> 锚点：既有 MVP 基线 `12-mvp.md`、协议 `13-protocol-v0.1.md` 与后续需求 [`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md) 均不因本文改变；批量/组合键与桌面鼠标开窗见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)、[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)。本需求必须保证 v0.1 与旧 `mcp`/`call`/`snapshot`/JS REPL 行为零回归。

> **2026-12-20 追加（历史帧交叉引用）**：图像路径的下一步扩展是允许模型请求比当前/上一帧更早的显示器帧（有界内存历史，默认 30 秒窗口），见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md)（H-11 提案，**未实现**）。当前 `images.pull`/`request_images` 仍只返回最新或最近 N 帧；历史帧仅作视觉上下文，不得用于动作校验。

> **2026-12-20 追加（H-1 帧/图片遥测字段，additive，仅静态/单测）**：v0.2 `images.pull` 每帧元数据及全部顶层结果（direct frames、空缓冲、chunked manifest、失败）现 additive 携带 `measuredFps`/`skippedFrames`/`droppedFrames`/`imageTapEncoded`/`imageTapDropped`（既有字段与 chunked manifest 结构不变）。这些值来自 runtime 缓存的 `rtMediaTelemetry`（TTL 5s，由 streaming `media.state` 的 helper `MediaStatus`/`media.feedback` 刷新；start/stop/媒体丢失/降级/确认暂停/configure 失效），图片路径不发起新 helper RPC；未知、未刷新、已重置或过期时报 0 诚实上报，`media.configure` 会将 `droppedFrames` 重置为 0 直到新观测。仅静态/单测验证，真实桌面 E2E 本轮未重跑。详见 [`20261220-2145-skydive-h1-frame-media-telemetry.md`](../../histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md)。

> **2026-12-20 追加（H-8 fail-closed overlay 保护门控运行时接线，仅静态/单测）**：Electron 现通过 UI-role 请求 `ui.overlayProtection`（闭合 schema `{version:1, seq, ok, surface, reason?}`，能力声明 `media.images.tap.overlayProtectionGate:true`）上报 7 个自有 overlay 表面（`indicator`/`status_card`/`llm_status_overlay`/`llm_message_overlay`/`llm_message_reply`/`agent_overlay`/`stop_pill`）的内容保护聚合状态（聚合转换才发送；snapshot 带新 seq；主进程 7 个保护位点统一经 `protectOwnOverlay`；采集指示器保护失败在 best-effort try/catch 之外销毁窗口并返回 null）。runtime 收到 `ok:false` 后锁存 server 级 degraded：清空图片缓冲与 chunked 资源（`resetImageBufferLocked(true)`）、抑制 helper image-tap 摄取（`tapSuppressed`）、v0.2 `images.pull`/`images.chunk` 返回 `images/unavailable`（details `{reason:"overlay_exclusion_degraded", surface, failureReason}`）、capabilities 动态追加 `overlay_exclusion_degraded`（severity `unavailable`）；恢复 `ok:true` 仅接受失败连接本身或失败连接断开后的新 UI 连接，UI 断开保留锁存；未上报时默认不降级，正常 limitations 与 v0.1 不变。该门控覆盖 §3 Fail-closed 与 §6 Fail-closed 验收的运行时部分（新增 Go 测试 `rt_overlay_protection_windows_test.go` 与扩展 Electron 单测 `content-protection.test.mjs` 14 项）。**限制**：本轮仅静态/单测验证，未运行真实 Electron/WGC/真实模型 E2E（用户要求不接管电脑）；真实 `setContentProtection` 失败触发降级/恢复路径未在真实桌面验证；视频/WebRTC 流本身不暂停（仅扣留图片帧）。详见 [`20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md`](../../histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md)。

## 0. 背景与问题

- 当前视频/媒体链路：原生 helper 已通过 Windows Graphics Capture（WGC）采集**主显示器**画面并编码为 H.264 视频轨，经 runtime/WebRTC 在 Electron `<video>` 中播放；真实设备上已验证 5 分钟连续播放、像素排除与无落盘等（见 H-2/H-4 与历史记录）。这是“人看视频/状态卡”的路径；模型可读取显示器帧由后续 Image Tap + `images.pull`/`images.chunk` 实现（见下文与状态说明；本轮前模型调用 `request_images`/`images.pull` 曾得到 0 帧 `image_tap_not_wired`/`chunked_resource_not_wired`，只能依赖 UIA 观察文本/元素）。
- 用户需要模型能够获取**显示器画面帧**作为视觉上下文，用于桌面/窗口类任务（包括 M-7 的桌面/任务栏/开始菜单鼠标开窗）：看到真实桌面上的其他应用与窗口内容，同时**绝不能看到 Skydive 自己叠加的 overlay 显示**。
- 仓库已有 overlay 排除基础：Electron 侧指示窗、状态卡、确认/授权对话框调用 `setContentProtection(true)`（Windows 上为 `WDA_EXCLUDEFROMCAPTURE` 等效排除），且已有实测 `dialogInVideo=false`、`indicatorExcludedFromVideo=true`、S2/5min/负向场景像素采样与暂停采集逻辑；但状态卡自身在采集期间的 WGC 像素排除仍未实测，显示器帧尚未接入模型图片路径。
- 目标不是新增一套捕获架构：复用现有主屏 WGC 采集、媒体配置/缓冲与图片拉取路径，补齐“显示器帧对模型可见 + 排除 Skydive 自有 overlay + 安全/能力诚实”。

## 1. 目标与用户体验

- LLM 可获取**显示器/屏幕帧**（首期范围：**主显示器**，复用现有 WGC 主屏采集路径）作为视觉上下文；不要求以 WebRTC/视频/`<video>` 作为模型取帧前提，模型侧仍走既有图片/观察接口或 additive 新方法。
- 帧内容显示真实桌面与底层应用/窗口；**Skydive 自带的 overlay 显示不得出现在捕获帧中**。需排除的自有 overlay 包括但不限于：采集指示器/指示窗、状态卡片、agent 光标/标注/停止浮层（overlay）、连接/提示（toast）等自有表面，以及自有采集授权/受保护目标确认/其他确认对话框（与既有像素排除一致：受保护确认期间可暂停采集并保证对话框不入镜）。在 `WDA_EXCLUDEFROMCAPTURE` 等系统排除机制支持下，overlay 下方/后面的真实应用内容应保持可见，而不是挖出黑块/空洞。
- **不得混淆用户自己的应用/窗口**：只排除 Skydive 自有 overlay，不排除或隐藏用户打开的其他程序、系统 UI（任务栏/开始菜单/桌面）或用户文档内容。
- 如实报告：帧不可用、overlay 排除失败、采集被暂停/拒绝、格式/尺寸受限等情况必须明确返回限制/错误，不返回伪帧或把未见过的画面描述为已看到。

## 2. 契约与接口（additive）

- **能力协商**：作为 v0.2/下一版 additive 能力声明（例如 `displayCapture`/`displayFrames` capability 及 limitations，待评审定名），公布是否可用、支持范围（首期 `primaryMonitor`）、格式/缩放/限帧/缓冲上限与原因码（如 `display_capture_unavailable`、`overlay_exclusion_unverified`、`overlay_exclusion_degraded`）；未实现/未协商时明确 `unavailable`，不改写 v0.1 字段/行为。
- **取帧接口**：优先复用既有观察/图片拉取路径（`request_images`/`images.pull` 的 `latest`/`lastN`/`since`/count，或等价 additive 方法）；不破坏既有空缓冲返回 `[]` 与 v0.2 manifest/chunk 语义；若新增专用显示器帧请求，必须为 additive 且不替代既有接口。
- **帧元数据**：每帧至少包含 `frameId`、`ptsUs`/单调采集时间、显示器/监视器标识与边界（desktop/monitor bounds）、DPI/缩放、`geometryRevision`、源尺寸与图像尺寸、`scalePercent`、格式（JPEG/PNG，提案默认 JPEG）与字节长度；可选 capturedAt/采集耗时；元数据不含敏感文本/凭据。
- **有界配置**：复用既有 `scalePercent`（10–100/步进 5）、`maxFps`、`bufferMinFps`、`maxBufferImages`/`maxBufferBytes` 与内存缓冲/淘汰策略；帧尺寸/数量/字节/速率有明确上限，超限拒绝或按已公布策略裁剪/淘汰并如实报告 `degraded`/限制码；不默认落盘。
- **当前状态诚实**：native helper Image Tap 与专用 chunked resource 传输均已接线（`images.chunk`，能力 `chunkedResourceSupported:true`；direct base64 用于 64KiB 可装入帧）；自有 overlay 已在全部已实现 Electron 表面完成真实 WGC 像素排除（`media.images.tap.overlayExclusion:"partial"`；limitation 代码 `overlay_exclusion_unverified` 兼容保留，残余：光标动画中间帧的 WGC 像素采样、多显示器/混合 DPI；停止 pill 真实鼠标命中已在本机验证，失败关闭路径已有注入单测），多显示器/窗口/桌面范围仍为 L-2；能力/limitations 须如实上报，不得将视频链路可用误报为所有显示器范围可取帧。

## 3. Overlay 排除保证（核心要求）

- 所有 Skydive 自有 overlay 窗口/表面（指示器、状态卡片、agent 光标/标注/停止浮层、连接/toast、自有确认/授权对话框等）必须统一设置并保持捕获排除：例如 `SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE)`、Electron `setContentProtection(true)`（Windows 等效）或经 WGC/DWM 验证的等效机制；禁止仅靠“在采集前隐藏一下”作为唯一长期保证（可作降级补充）。
- **实际 WGC 像素验证**：排除必须通过真实 WGC 采集像素/差异采样验证，而非仅检查 API 调用或布尔标志；要求覆盖指示器、状态卡片、agent 光标/标注/停止浮层及自有对话框（状态卡自身在采集期间显示时的 WGC 像素排除已在 `overlay-exclusion-2026-12-20T05-42-54-699Z` 实测）。验证需包含 overlay 下方真实应用内容仍可见，不出现鬼影（ghost）、黑块/空洞、旧 overlay 残留像素或颜色污染；若系统/硬件不支持真实透明排除并产生黑块/残留，必须明确记录并 fail-closed（见下）。
- **生命周期稳健**：排除在 overlay 显示/隐藏、销毁/重建、DPI/显示设置变化、切换对话框、会话重启/恢复等过程中持续有效；重新创建或重新定位的 overlay 不得出现未排除窗口；确认/授权对话框弹出期间沿用暂停采集/像素排除策略（对话框不入镜），关闭后恢复采集且指示器排除仍有效。
- **Fail-closed**：若目标 Windows 版本/环境/桌面合成不支持可靠排除（`SetWindowDisplayAffinity` 失败、Electron `contentProtection` 失败/被标记 degraded、像素校验发现残留），必须隐蔽 overlay（不显示）或暂停采集/拒绝对模型提供帧，上报 `degraded`/`unavailable` 原因码；不得在可能暴露 overlay 的情况下继续向模型发送显示器帧。`statusCardContentProtectionFailed` 等现有失败状态需接入帧提供门控。**2026-12-20 追加（运行时门控，仅静态/单测）**：Electron 7 个自有 overlay 表面的保护状态经 `ui.overlayProtection` 上报后，runtime 在 `ok:false` 时锁存 degraded；degraded 期间 v0.2 `images.pull`/`images.chunk` 返回 `images/unavailable`（`reason:"overlay_exclusion_degraded"`）、清空已有图片缓冲/资源并抑制 image-tap 摄取，capabilities 追加 `overlay_exclusion_degraded`（severity `unavailable`）；`ok:true` 仅接受失败连接本身或失败连接断开后的新 UI 连接；未上报时默认不降级，v0.1 不变。真实桌面失败注入 E2E 未运行（仅注入单测）。
- **不遮挡底层内容**：排除机制不得改变 overlay 布局/命中测试或把底层内容替换为不可读块；自有 overlay 也不应阻塞底层窗口接收输入/显示（沿用既有 overlay 设计）。

## 4. 安全与隐私（硬约束）

- 既有**采集授权/Grant/session/scope 授权**与**采集指示器**要求继续适用：向模型提供显示器帧属于采集/观察，必须经过已有授权流程（`ui.captureConsent`/`ui.decision`、内存 `CaptureGrant` 绑定 session/scope），并保持指示器可见与排除；不得用显示器帧路径绕过采集授权或引入自动上传。
- 既有**受保护目标/受保护窗口像素排除、确认暂停策略**继续适用：受保护目标确认与采集授权对话框期间暂停采集或保证不入镜；确认拒绝/超时/目标变化既有安全语义不变；显示器帧不得绕过 `protectedTargets`/确认门控。
- **自有 overlay 排除不是扩大采集权限**：不得捕获 UAC 安全桌面、锁屏、受保护/DRM 表面、提升权限/受保护内容或绕过既有安全/完整性边界；此类情况应拒绝/暂停并明确报告。
- 用户停止/接管/取消/会话结束必须立即停止采集与帧提供；无默认媒体落盘/录制/回放（仅内存有界缓冲，按既有策略淘汰与清理）；帧只经用户配置的模型提供方上下文发送，不发送到其他网络目标；留在 runtime/helper 的帧按既有清理策略释放。
- 敏感/密码字段仍按既有安全策略（观察/元数据 withheld；显示器帧若出现密码框等由既有策略/用户授权与限制约束，不新增明文提取/OCR 能力）；帧请求有界（数量/尺寸/字节/频率），响应与日志不含凭据或帧原文；`unknown`/失败不自动重试。
- 与 M-7 桌面鼠标开窗配合时，显示器帧可帮助模型定位桌面/任务栏/开始菜单，但仍须满足 M-7 的显式能力/opt-in/确认/前台命中/UIPI 等安全门；显示器捕捉本身不授予鼠标控制权，反之亦然。

## 5. 坐标、动作与指标

- 显示器帧像素坐标到桌面/屏幕坐标的映射必须准确并显式声明空间：以物理像素/DPI 感知的显示器 bounds 与 `scalePercent` 关系给出可逆映射（例如 50% 帧到 1920×1200 源屏的换算）；多 DPI/HDR/颜色管理场景需如实标注限制，不得静默二次缩放或错位。
- Overlay 排除（排除窗口捕获）不得改变桌面/窗口几何或坐标换算；帧元数据携带 `geometryRevision`/`ptsUs`，动作仍须以最新 `observe`/`snapshotId`/目标身份/窗口几何校验为准，不得仅凭过期帧直接执行动作；帧与 observe 不一致时以新鲜校验/拒绝为准。
- 指标：记录显示器帧请求/返回次数、首帧延迟、采集/编码/传输耗时（P50/P95 如可统计）、帧尺寸/字节、overlay 排除像素校验结果（通过/失败/降级）与限制原因；沿用既有脱敏、安全 EVENT/`TurnMetrics` 风格；TTFT 语义不变。
- 延迟/字节预算：单帧与单次请求/缓冲有上限，超限拒绝或按公布策略裁剪/淘汰并记录 `degraded`；模型侧帧数/频率受现有成本控制（H-1/MR-2）与图片请求上限约束。

## 6. 验收标准与测试期望（后续真实设备验证项，本轮不执行）

- **真实设备主屏帧（真人式视觉任务流）**：WGC 主显示器捕捉能生成模型可见帧，内容包含真实桌面上的其他应用/窗口内容（包括任务栏/开始菜单/桌面图标等系统 UI，按既有采集授权 scope），尺寸/格式/元数据与 `scalePercent`/`geometryRevision` 一致；评估需包含真实人类式“看屏幕→定位 UI→操作”的任务流（如 M-7 桌面鼠标开窗），而不只是接口单元检查。
- **自有 overlay 像素排除**：在采集指示器、状态卡片、agent 光标/标注/停止浮层、回复面板及自有确认/授权对话框分别显示时，对真实 WGC 帧做像素/差异采样，确认这些 Skydive 自有 overlay 均未出现（无鬼影/黑块/旧像素），同时底层真实应用内容保持可见；覆盖显示/隐藏、销毁/重建、DPI/显示变化与对话框弹出/关闭场景。当前进展：状态/消息 overlay、指示器、状态卡片与回复面板均已在真实 WGC image-tap 帧中像素验证为区域零变化（`overlay-exclusion-2026-12-19T22-54-29-570Z`/`23-26-00-498Z`/`2026-12-20T05-42-54-699Z`）；agent 光标/标注/停止 pill 也已实现并验证（最终复跑 `overlay-exclusion-2026-12-20T09-37-42-966Z`，PASSED=true、36/36 checks，三表面区域零差异；停止 pill 经 runtime 真实桌面鼠标点击，点击前后前台窗口不变；光标运动经 19 次 CDP 采样、7 个中间位置、最终落点精确，但未做动画中间帧的 WGC 像素采样；内容保护失败关闭路径已有注入单测），`overlayExclusion:"partial"`，limitation 代码 `overlay_exclusion_unverified` 兼容保留（消息描述已验证矩阵与残余缺口）；自有确认/授权对话框在采集未开始或暂停期间显示（按设计不入镜）；chunked resource 传输已接线（`images.chunk`）。
- **Fail-closed 与降级**：当排除不可用/被标记失败（如 `contentProtection` 失败）时，overlay 隐藏或暂停采集/拒绝提供帧，并上报 `degraded`/`unavailable` 原因码，不泄漏 overlay 帧。**2026-12-20 追加（运行时门控，仅静态/单测）**：Electron 报告 `ok:false` 后 runtime 锁存 degraded，v0.2 图片路径返回 `images/unavailable`（`overlay_exclusion_degraded`）、清空缓冲/资源、抑制 image-tap 摄取，并在 capabilities 动态追加 `overlay_exclusion_degraded`（severity `unavailable`）；恢复需失败连接本身或失败连接断开后的新 UI 连接上报 `ok:true`；单测 `rt_overlay_protection_windows_test.go` 覆盖门控/恢复/锁存/seq 去重/限流/v0.1 不受影响。真实桌面失败注入/恢复 E2E 本轮未运行。
- **授权与安全**：采集授权 deny/停止/暂停/恢复正确；受保护目标确认期间暂停采集/不入镜与确认语义不变；安全桌面/UAC/受保护内容拒绝或明确限制；用户接管/停止/取消立即停止帧提供并清理；无媒体落盘。
- **稳定性/异常**：畸形/超限帧请求（过大尺寸/字节/数量/频率/未知 scope）被拒绝；帧缓冲淘汰/清理正确；不出现格式/尺寸元数据与像素不符。
- **零回归**：v0.1 协议/观察/动作、legacy `mcp`/`call`/REPL/legacy golden 行为不变；现有视频 `<video>` 链路与 overlay 排除不回退。
- **能力诚实**：未实现/未协商/环境不支持时能力报 `unavailable`/`degraded` 并附 limitations；当前 Image Tap 与 `images.chunk` chunked resource 已接线，`media.images.tap.overlayExclusion` 为 `"partial"`（全部已实现 Electron 表面已像素验证；limitation 代码 `overlay_exclusion_unverified` 兼容保留，消息描述残余缺口）与 L-2 范围限制。
- **真实任务使用**：模型在真实任务（例如 M-7 鼠标打开未运行程序/窗口）中成功使用显示器帧作为视觉上下文，记录 observe/取帧/动作/open 检测延迟与帧字节在预算内；仅根据实测记录结果，不夸大。

## 7. 限制与非目标 / 待确认问题

- 首期仅**主显示器**；多显示器、指定窗口/桌面范围扩展仍属 **L-2 / Low**，不在本需求内自动实现；不捕获安全桌面/UAC/锁屏/DRM/受保护表面；不保证所有应用/游戏/硬件叠加层（如其他软件自己的 overlay）被排除——本需求只排除 **Skydive 自有 overlay**，用户/第三方应用内容按其真实呈现捕获。
- 不录制/落盘/回放；不新增明文 OCR/密码读取；不绕过采集授权、指示器、受保护目标确认；不把显示器帧当作通用远程桌面/推流/多用户共享能力。
- 多 DPI/HDR/广色域下帧颜色/坐标可能有系统级差异，需在 limitations 中说明并给出 `geometryRevision`/DPI 映射；WebRTC 视频与图片帧是不同消费路径，不要求模型依赖 `<video>`。
- 待确认问题：显示器帧入口用 `images.pull` 的 display scope 还是 additive 方法；帧格式/质量/默认缩放与最大字节；自有 overlay 清单与像素采样矩阵（已实现表面已验证；光标动画中间帧的 WGC 像素采样仍待补；停止 pill 真实鼠标命中已在本机验证、失败关闭路径已有注入单测）；确认对话框期间沿用暂停采集还是依赖排除；坐标映射与多 DPI/HDR 的权威约定；显示设置/DPI 变化时 `geometryRevision` 递增与帧失效语义；chunked resource 的进一步扩展（单 session 多资源/更大 TTL/并行传输，当前为单最新资源 30s TTL 顺序拉块）。

## 8. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`02-media-pipeline.md`](02-media-pipeline.md)、[`05-overlay-and-annotations.md`](05-overlay-and-annotations.md)
- 安全与隐私：[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 批量动作/组合键与桌面鼠标开窗：[`16-batched-input-requirements.md`](16-batched-input-requirements.md)、[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)
- 图像优先感知与成本控制（M-5/IMG-1、H-1/MR-2、H-4、L-2）：[`14-requirements-priorities.md`](14-requirements-priorities.md) §2、§3、[`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md)、[`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)
- 历史显示器帧（有界内存历史，H-11 提案，未实现）：[`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md)
