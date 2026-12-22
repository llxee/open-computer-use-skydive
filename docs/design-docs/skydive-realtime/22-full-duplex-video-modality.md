# 全双工视频模态 LLM 支持与设计（草案）

> 状态：**草案（2026-12-20），未实现**。本文是支持/设计文档，不是 v0.1/v0.2 契约，也不代表任何模型提供方已支持视频输入。文中标【提案】的字段、方法、上限与默认值均需评审、协议/ADR 更新与实测后才能冻结；标【现状】的内容才描述当前代码。
>
> 本文不改变 [`12-mvp.md`](12-mvp.md)/[`13-protocol-v0.1.md`](13-protocol-v0.1.md) 的冻结基线，不改变 [`02-media-pipeline.md`](02-media-pipeline.md) 的媒体契约，也不涉及优先级登记（仍以 [`14-requirements-priorities.md`](14-requirements-priorities.md) 为准，本文不修改 `14`）。
>
> 关联现状：[`02`](02-media-pipeline.md) 连续媒体管线、[`05`](05-overlay-and-annotations.md) 覆盖层、[`06`](06-safety-and-consent.md) 安全与采集授权、[`07`](07-state-and-observability.md) 状态/诊断、[`18`](18-display-capture-requirements.md) 显示器捕捉、[`19`](19-llm-status-overlay-requirements.md) 状态 overlay、[`20`](20-overlay-communication-requirements.md) overlay 沟通。

> **2026-12-20 追加（H-11 交叉引用，仅静态/单测）**：H-11 历史显示器帧已在共享 `rtmedia.ImageBuffer` 与 v0.2 `images.pull kind:"window"` 路径实现（`windowMs` 100..30000 默认30000、`endMs` 默认0、`maxFrames` 1..16 默认8；`latest`/`last_n` 不变；默认 `bufferMinFps=5`/`maxBufferImages=160`/`maxBufferBytes=16 MiB`/`maxFrameAgeMs=35000`/`historyWindowMs=30000`；响应顶层 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`；window 超 64KiB 走单个最新 session-local chunked 资源承载多帧 manifest，**TTL 60s**）。**未新增 since-last-pull 游标**；历史帧仅作视觉上下文、不得用于动作校验；验证仅静态/单测，无真实 WGC ≥30s/真实模型 window E2E。**本文描述的全双工视频模态（推送/原生全双工/视频帧流、`VideoInputSession` 等）仍为 draft / not implemented**，本追加不改变该状态。文中“当前不存在 30s 帧历史”“另一 lane 的草案”“单 session 最新资源 30s TTL”等现状描述已被 H-11 实现取代（详见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md) 与 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)）；其余提案内容仍待评审/实测。

---

## 0. 术语与标记

- **【现状】**：仓库里已有代码/测试/文档可查的行为。
- **【提案】**：尚未实现、未评审、未实测的设计；不得在能力对象中报为 `available`。
- **【待定】**：需要评审或 spike 才能决定的问题。

本文中的“帧”默认指**采样后的 JPEG 屏幕帧**（`helperipc.ImageSample` / `rtmedia.EncodedImage`），不是 WGC 的每个原始帧，也不是 H.264 码流访问单元。需要区分时会显式写明。

---

## 1. 背景与目标

### 1.1 什么是这里的“全双工视频模态”

“全双工视频模态”指模型在**持续接收屏幕/视频输入**的同时，仍能**持续产出**推理、文本、动作（以及后续阶段的语音输出），不要求严格的“请求 → 等结果 → 下一请求”轮次边界。它不是：

- 让模型逐帧处理 30/60fps 原始画面（成本和延迟都不可行）；
- 取消 turn、确认、安全门或单执行器约束；
- 把 WebRTC 视频轨直接塞进模型上下文（该轨是给人看的，见 `realtimewebrtc`）。

按能力成熟度分三层：

| 层 | 名称 | 模型如何获得画面 | 是否与输出并行 | 状态 |
| --- | --- | --- | --- | --- |
| L0 | 拉取（pull） | 模型显式调用 `request_images`，runtime 经 `images.pull` 返回缓冲帧 | 否（调用发生在 provider step 之间） | 【现状】 |
| L1 | 推送（push） | runtime 在每个 provider step 自动附带采样帧，模型不必请求 | 否（仍是逐 step 请求/响应） | 【提案】Phase 1 |
| L2 | 原生全双工（duplex） | provider 会话在生成过程中持续接收帧，模型可边看边想/边动作 | 是 | 【提案】Phase 2 |

### 1.2 为什么重要

本仓库的设计北极星是让 LLM 像真人一样操作电脑（见 `README.md` §2.0、`18` §1）。真人操作是**边看边动**的闭环：

- 点击菜单后要看到菜单展开、加载动画、焦点变化，而不是等下一次 `observe`；
- 拖拽、悬停、滚动、等待对话框需要连续的视觉反馈；
- 用户纠偏（“不是这个按钮”“停下”）应能在模型动作中途生效；
- 动态 UI（动画、Toast、自动消失的菜单、视频/游戏画面）用一次性快照很容易错过。

当前的 `observe`（UIA 结构化快照）、`get_app_state`（单次截图）与 `images.pull`（有界缓冲的按需帧）都是**离散观察**。它们适合作为快速可靠的子集加速器，但不构成连续闭环。全双工视频模态是朝“真人式看屏操作”补齐时间维度的一步，而不是替代 UIA/窗口解析。

### 1.2.1 与现有能力的关系

| 能力 | 输入形态 | 时机 | 模型是否需要请求 | 备注 |
| --- | --- | --- | --- | --- |
| `observe` | UIA 元素/文本快照（无图片） | 模型主动调用 | 是 | `snapshotId` 是动作目标权威 |
| `get_app_state`（旧路径） | 单次窗口截图 | 模型主动调用 | 是 | 走 PowerShell bridge，不是连续媒体 |
| `images.pull` | 缓冲 JPEG（latest/lastN/since） | 模型主动调用 | 是 | 【现状】唯一的模型取帧路径；`rtmedia` 明确“no push/automatic delivery path” |
| WebRTC H.264 视频轨 | 连续 H.264 | 会话建立后持续 | 否 | 给人看的 `<video>`；不进入模型上下文 |
| 全双工视频模态 | 采样帧流 + 元数据 | 持续/按 step | 否（L1/L2）或可选（L0） | 【提案】本文主题 |

### 1.3 目标与非目标摘要

目标：

1. 在不破坏 v0.1/v0.2 与安全边界的前提下，让模型获得**有界、可解释、可取消**的连续视觉上下文；
2. 能力协商诚实：provider/model/runtime 不支持时明确 `unavailable`，不伪造画面；
3. 保留单执行器、确认、采集授权、指示器、自有 overlay 排除等不变量；
4. 为将来的原生全双工（边看边动、用户 barge-in）留出协议与状态机位置。

非目标摘要（详见 §11）：不训练/托管模型、不猜造 provider API、不做音频模态、不录制落盘、不扩大多显示器范围、不替代 `observe`。

---

## 2. 当前基础与缺口

### 2.1 已有基础【现状】

| 基础 | 位置 | 当前行为 |
| --- | --- | --- |
| WGC 视频轨 | `apps/OpenComputerUseNativeWindows/src/media/media_session.{h,cpp}`；Go 侧 `internal/realtimewebrtc` | 主显示器 WGC → D3D11 staging → NV12 → Media Foundation H.264 → 有界 `SampleQueue` → media pipe → Pion `H264Track`（90kHz RTP）。`notifications/frame.meta` 经控制通道低频发送。 |
| 图像 tap | `src/media/image_tap.{h,cpp}`；`src/ipc/frame.h` `ImageHeader` | WGC 帧在采集线程 `Submit`；严格 `bufferMinFps/maxFps` 限速；单 pending 槽，worker 忙时新帧覆盖旧帧并计数；独立线程 WIC 缩放/JPEG 编码；不落盘、不阻塞采集。 |
| 图像 IPC | `internal/helperipc/wire.go` `ImageSample` | 88 字节头 + JPEG：`frameId`/`ptsUs`/`capturedAtUs`/`geometryRevision`/源与图像尺寸/显示器 bounds/DPI/`scalePercent`/`format`/`quality`/`droppedImages`/`payloadBytes`；单帧最大 1 MiB。 |
| 有界缓冲 | `internal/rtmedia/buffer.go`、`config.go` | 内存 `ImageBuffer`：默认 8 帧 / 16 MiB / 2s 帧龄；按数量/字节/年龄淘汰；`Push` 校验；`Latest`/`LastN`/`Since`；计数（pushed/evicted by count/bytes/age/rejected/cleared）；`Stop` 后拒绝。 |
| 限帧 | `internal/rtmedia/limiter.go` | 严格最小间隔抽帧，无 burst、无追赶；配置变更产生 invalidation token（下一帧需关键帧并递增 `geometryRevision`）。 |
| 模型取帧 | `internal/rtmedia/turn.go`；`internal/agentopenai/provider.go` | `PullRequest` 仅 latest/lastN/since，`MaxBytes` 可截断；`request_images` 工具当前只映射 latest/lastN；`agentopenai` 把 `ContextImages` 映射为 `image_url` 内容块（提示内图片总字节上限 16 MiB）。 |
| 图像资源传输 | `internal/runtimecmd/rt_v2_windows.go` | `images.pull` 在 64KiB 控制预算内直接 base64；超预算走 manifest + `images.chunk`（16KiB 块）；**单 session 最新资源、60s TTL**（`imageResourceTTL`，2026-12-20 由 30s 提升；可承载多帧 window manifest） |
| 图像运行时状态 | `rt_v2_windows.go` | 仅当 `media=streaming` 且未 paused/suppressed 时摄入 tap 帧；`geometryRevision`；tap 接受/非法/抑制/限速丢弃/缓冲拒绝/helper 丢弃计数。 |
| Overlay 表面 | Electron 参考宿主；`19`、`20`、`05` | 采集指示器、状态卡、LLM 状态 overlay（等待FT/思考中/设计动作中）、消息 overlay + 回复面板、agent 光标、标注、停止 pill；均要求 `WDA_EXCLUDEFROMCAPTURE`/`setContentProtection`。 |
| v0.2 协议 | `internal/rtproto`、`internal/runtimecmd` | additive：`media.configure`、`images.pull`/`images.chunk`、`overlay.status`/`overlay.show`、`ui.overlayReply`、`ui.stop`、agent cursor/annotation/stop chrome；能力对象 `rtproto.ExtensionCapabilities()`。v0.1 冻结。 |
| Provider 计时 | `internal/agentbackend/metrics.go`、`provider.go`；`internal/agentopenai` | `ProviderTiming{headersMs,ttftMs,firstContentMs,totalMs,streamed}`；阶段 `waiting_ft`/`thinking`/`designing_action`；`TurnMetrics`/`ProviderStepMetrics`/`ActionMetrics`。 |
| 轮次策略 | `internal/agentbackend/backend.go`、`status.go`；`internal/rtmedia/turn.go` | `TurnPolicyInterrupt`（默认，立即取消当前 turn/动作并开新 turn）与 `TurnPolicyQueue`（安全边界后再开）；`rtmedia.TurnController` 实现同一语义与 turn 边界清缓冲，但当前 runtime 主路径只接了 `ImageBuffer`/`FrameLimiter`，未接 `TurnController`。 |
| 停止路径 | `04`、`13`、`20`；`ui.stop`/停止 pill | 用户停止/接管/`control.pause`/`control.stop`/`session.stop` 立即取消挑战与队列；动作按边界中断，`partial`/`unknown` 不重放。 |

### 2.2 缺口

- **G1 无推送路径**：模型只能通过 `request_images` 主动拉取；`turn.go` 明确“no push/automatic delivery path”。全双工要求 runtime 能持续提供帧。
- **G2 无视频模态契约**：`ModelProvider.Generate` 是一次性请求/响应；`ProviderRequest` 只有文本上下文与 `[]ImageRef`，没有帧流、时间戳或能力协商。
- **G3 无帧 token 核算**：没有 provider 声明的帧 token 成本，也没有连续帧的上下文预算；`agentopenai` 只有 16 MiB 提示图片字节上限。
- **G4 无流式输入会话**：provider 请求在生成期间不能继续接收新帧；取消只有 turn 级 context cancel。
- **G5 历史不足（部分已由 H-11 收敛）**：草案时默认缓冲 8 帧 / 2s 帧龄，不足以支持“最近 30s”回看；30s 当时只是 chunked image resource 的 TTL，与帧历史无关。**2026-12-20 更新**：H-11 已实现共享 `ImageBuffer` 默认 `maxBufferImages=160`/`maxFrameAgeMs=35000`/`historyWindowMs=30000` 与 `images.pull kind:"window"`（静态/单测；无真实 WGC ≥30s/真实模型 window E2E）；30s 仍是保留目标（受 16 MiB/160 帧/35s 帧龄约束），非按字节保证；chunked resource TTL 现为 60s。本节的推送式连续模态缺口（G1–G4、G6–G10）仍属本文草案范围。
- **G6 无跨 turn 策略**：`TurnController` 在 turn 边界清缓冲（未接线）；连续模态需要明确“历史是否跨 turn 保留”的隐私与成本决策。
- **G7 无 `since` 模型入口**：`rtmedia`/`images.pull` 支持 `since`，但 `request_images` 工具只暴露 latest/lastN。
- **G8 无消费端背压语义**：现有背压只覆盖 helper→Go 缓冲和 WebRTC 发送队列；没有“provider 消费慢时丢哪些帧”的策略与指标。
- **G9 无全双工状态/overlay 语义**：现有阶段是 waiting_ft/thinking/designing_action；没有“正在看/边看边动作/被打断”的模型，也没有 barge-in 在 provider 层的状态机。
- **G10 无视频指标**：`TurnMetrics` 没有帧数/字节/token 估算/上传耗时等字段。

---

## 3. 提议的模型/提供方契约【提案】

### 3.1 原则

1. **不假设任何厂商 API 是标准**。本仓库的 `agentopenai` 只是 OpenAI 兼容 chat completions 的一个适配器；视频输入能力必须由适配器显式声明，不能从“支持图片”推断“支持视频”，也不能从某个厂商的字段名推断通用语义。
2. **additive only**：不改变 `ModelProvider.Generate` 的既有调用方；新增可选接口/能力对象/上下文项。未知字段按现有规则处理（请求闭合 schema 拒绝；响应忽略未知字段）。
3. **能力诚实**：provider/model/runtime 任一层不支持，就报 `unavailable` 并附原因；部分支持报 `degraded` 并列出限制。
4. **帧不携带授权**：模型不能通过帧内容、时间戳或元数据自报同意；采集授权与动作确认仍由本地 `ui` 通道完成。
5. **帧是上下文，不是目标证明**：动作目标仍必须来自最新 `observe` 的 `snapshotId` + 身份/几何校验。

### 3.2 能力对象【提案】

在现有 `rtproto.ExtensionCapabilities()` 的 `media` 下增加（字段名待评审）：

```json
{
  "videoInput": {
    "status": "available|degraded|unavailable",
    "reason": "provider_unsupported|runtime_unsupported|model_unsupported|...",
    "modes": ["pull", "push"],
    "formats": ["jpeg"],
    "maxFrameRate": 5,
    "minFrameRate": 1,
    "maxFrameWidth": 1280,
    "maxFrameHeight": 800,
    "maxFrameBytes": 524288,
    "maxFramesPerRequest": 8,
    "maxContextTokens": 128000,
    "frameTokenAccounting": {"kind": "provider_defined|tokens_per_frame|tokens_per_megapixel", "value": 0, "known": false},
    "timestampKinds": ["ptsUs", "capturedAtUs"],
    "geometryRevision": true,
    "streamingInput": false,
    "historyWindowMs": 30000
  }
}
```

约束：

- 上例数值仅示意字段形状，**不是任何模型的能力声明**；真实值只能来自 provider 探测与实测。
- `modes` 只列真实能力；`streamingInput=true` 必须由真实 duplex provider 验证后才能声明（此时才可列 `duplex`）。
- `frameTokenAccounting.known=false` 时 runtime 只能按帧数/字节保守封顶，并必须在限制中说明“token 成本未知”，不得伪造精确 token 数。
- 上限是**协商上限**，不是承诺：实际值还要受采集分辨率、缩放、缓冲与 provider 响应限制。
- 不支持的格式/模式直接不出现；不要用空数组表示支持。

### 3.3 Provider 适配器接口【提案】

保持现有：

```go
type ModelProvider interface {
    Generate(ctx context.Context, req ProviderRequest) (ProviderTurn, error)
}
```

新增**可选**接口（未实现、名称待定）：

```go
// 仅当 provider/model 真实支持流式视频输入时实现。
type VideoInputProvider interface {
    OpenVideoInput(ctx context.Context, caps VideoInputCapabilities) (VideoInputSession, error)
}

type VideoInputSession interface {
    PushFrame(frame VideoFrame) error   // 非阻塞、有界；返回 ErrBackpressure 表示丢弃
    Close(reason string) error
}
```

- `agentbackend` 用类型断言探测；未实现则 L2 能力为 `unavailable`，L1 仍可通过 `ProviderRequest.Context` 附带帧实现。
- provider 负责把帧映射到自己的请求格式；runtime 不构造厂商私有 JSON。
- 任何 `OpenVideoInput` 失败都要降级到 L1/L0 或明确 `unavailable`，不能静默假装。

### 3.4 拉取 / 推送 / 全双工

| 模式 | 契约入口 | 是否需要 provider 流式输入 | 备注 |
| --- | --- | --- | --- |
| pull | 现有 `request_images` → `images.pull` | 否 | 【现状】 |
| push | `ProviderRequest.Context` 新增 `ContextVideoFrames` | 否 | 【提案】每 step 附带，仍有 turn 边界 |
| duplex | `VideoInputProvider`/`VideoInputSession` | 是 | 【提案】生成中持续推帧；没有真实 provider 就保持 `unavailable` |

### 3.5 数据形状【提案】

`VideoFrame`（runtime 内部，不直接进控制通道）：

```go
type VideoFrame struct {
    VideoSeq         uint64 // runtime 分配，单调
    FrameID          uint64 // helper tap 分配
    PtsUs            int64  // 采集起点为 0 的单调时间
    CapturedAtUs     int64  // runtime 摄入时间（单调）
    GeometryRevision uint64
    Width, Height    int
    SourceWidth      int
    SourceHeight     int
    ScalePercent     int
    Format           string // "jpeg"
    Data             []byte // 只读共享；不进日志/JSON
}
```

- 不新增供应商私有字段。
- `Data` 永不经过控制通道 JSON、状态、事件或日志；它只进入 provider 请求。
- 帧元数据可以进入 `media.state`/指标（不含像素）。

---

## 4. 运行时与协议设计

### 4.1 端到端数据流

```text
WGC capture (primary monitor)
   │  BGRA staging
   ├──► MF H.264 encoder ──► SampleQueue ──► media pipe ──► Pion H264Track ──► <video>（人看，现状）
   │
   └──► ImageTap (WIC JPEG, bufferMinFps/maxFps, latest wins)
             │ FrameTypeImage (88B header + JPEG)
             ▼
      Go helperipc ──► rt_v2 ingest（streaming 且未 suppressed 才接收）
             │
             ▼
      ImageBuffer（有界、内存、按数量/字节/年龄淘汰）──► FrameLimiter（严格间隔）
             │
             ├──► images.pull（模型显式拉取，现状）
             │
             └──► VideoSampler / HistoryRing【提案】
                        │ 采样、去重、预算、几何修订
                        ▼
                 ProviderRequest.Context / VideoInputSession【提案】
                        │
                        ▼
                 Model provider（HTTPS/用户配置端点；帧只去这里）
                        │
                        ▼
                 ProviderTurn（文本/动作/请求图片）
                        │
                        ▼
                 ActionScheduler（单执行器）──► 动作/观察/确认（现状安全门）
```

关键分离：**模型帧不经过 Electron 客户端**。`images.pull` 是客户端/宿主可调用的模型入口；全双工帧由 runtime 直接放进发往 provider 的请求。因此协议新增主要是能力、配置、状态，而不是新的帧传输通道。

### 4.2 帧摄入与采样

- **摄入**：沿用 `rt_v2_windows.go` 的门控：只在 `media=streaming`、未 `paused`、未 `capturePausedForConfirm`、未 `captureReconfigInFlight`、未 `videoSuppressed` 时接收；其余计数为 `suppressed`。
- **采样**：沿用 `FrameLimiter` 的严格最小间隔（无 burst、无追赶）。【提案】增加 `VideoSampler`：
  - 基础速率 `baseFps`（默认建议 2，范围 1–5）；
  - 动作刚派发/结果返回的短窗口可临时提升到 `maxFps`（建议 ≤5），带冷却与上限，避免长时间满速；
  - 画面无变化时可降速（可选：帧哈希/差异阈值；【待定】是否值得做）；
  - 采样速率必须在能力对象中公布，并计入 `degraded` 原因。
- **不阻塞**：采样、预算计算、队列放入都在独立 goroutine；绝不阻塞采集、动作调度、控制通道或取消路径。
- **最新优先**：缓冲满时先丢旧帧；最新帧永远保留，供下一次 grounding。

### 4.3 序号、时间戳、几何修订

- `FrameID` 来自 helper 图像头，单调递增；runtime 不得重排、不得把旧帧标成新帧。
- `VideoSeq` 由 runtime 在进入模型上下文时分配，单调递增；同一 `FrameID` 不重复提交（除非 manifest 明确重传同一帧且消费者可去重）。
- `PtsUs` 是采集起点为 0 的单调时间；`CapturedAtUs` 是 runtime 摄入时间。**不使用墙钟排序**，也不把系统时间暴露给模型作为因果依据。
- **几何修订**：`media.configure` 改变缩放/限帧/分辨率、显示器变化、DPI 变化、capture 重建时递增 `geometryRevision`。`FrameLimiter` 的 invalidation token 要求下一帧按关键帧处理并携带新 revision（【现状】为图片路径提供此语义）。
- 消费者（provider adapter/模型提示）在 revision 变化处插入明确边界标记；旧 revision 帧不得与新帧混排为“同一坐标系”。动作坐标仍以最新 `observe` 的窗口几何为准，不得只凭帧像素换算后直接执行。
- JPEG 帧本身是全内帧，`key` 字段（`FrameMeta.Key`）表示该帧是否适合作视觉重置点；几何变化后的首帧必须标记。

### 4.4 背压与丢弃策略

分四层，全部有界，任何一层都不得阻塞上一层：

| 层 | 生产者 | 消费者 | 满时策略 | 计数 |
| --- | --- | --- | --- | --- |
| helper ImageTap | WGC 采集线程 | WIC worker | 单 pending 槽覆盖旧帧（latest wins） | `droppedImages`/`overwritten` |
| Go ImageBuffer | helperipc 读线程 | 采样器/拉取 | 按数量/字节/年龄淘汰最旧 | `evictedByCount/Bytes/Age`、`rejectedFrames` |
| 采样/预算队列 | 采样器 | provider 提交 | 丢最旧的非最近帧；保留最新帧与动作边界帧 | 【提案】`videoSampleDropped` |
| provider 提交 | runtime | 模型 provider | 单请求帧数/字节/token 预算封顶；超限丢最旧历史 | 【提案】`videoFramesTruncated` |

规则：

1. 永远不因模型消费慢而暂停 WGC 采集或动作执行。
2. 上下文超预算时，先丢历史帧，再降采样率，再降分辨率，最后才报 `degraded`/`unavailable`；不得悄悄超预算。
3. 丢弃必须可解释：每一类丢弃有计数器与 `degraded` 原因；模型提示中说明“部分早期帧已省略”，不得声称看过全部帧。
4. 重传/重放不做；丢帧后依靠下一次 `observe` 和新帧恢复。

### 4.5 动作、观察与连续帧的交错

- `ProviderRequest.Context` 是**有序**条目列表：`observation`、`images`、`action`、`action_result`、`overlay_result`、`tool_error`，以及【提案】`video_frames`。每个条目带单调序号；帧条目带 `VideoSeq` 与时间范围。
- 一个 provider step 看到的是“截至该 step 的最新有界窗口”，而不是自上次 step 以来所有帧。建议窗口包含：最近 N 帧、动作派发前后各若干帧、几何变化边界帧。
- 动作执行仍是**单执行器**：帧只是输入，不能并行注入输入、不能绕过 `ActionScheduler`。
- 动作结果返回后，下一次 step 同时看到结果文本与新帧；模型必须先 `observe` 再发下一个依赖目标的动作（现有 `snapshotId` 新鲜度规则不变）。
- 观察与帧的关系：帧元数据可带“采集时最新 `observationRevision`”作为参考标签；但帧本身不产生 `snapshotId`，不能作为目标身份。

### 4.6 历史帧（30s 默认）【提案 — H-11 拉取式历史已实现】

> 注意（2026-12-20 更新）：下文“当前不存在 30s 帧历史”“`imageResourceTTL=30s`”等表述为早期草案现状，已被 H-11 取代——共享 `rtmedia.ImageBuffer` 已实现默认 `historyWindowMs=30000` 的有界内存历史与 v0.2 `images.pull kind:"window"`（`windowMs` 100..30000 默认30000、`endMs` 默认0、`maxFrames` 1..16 默认8，响应顶层 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`，默认 `bufferMinFps=5`/`maxBufferImages=160`/`maxBufferBytes=16 MiB`/`maxFrameAgeMs=35000`）；chunked resource TTL 已为 **60s**，单最新资源可承载多帧 window manifest。**仅静态/单测验证**，无真实 WGC ≥30s/真实模型 window E2E；**未新增 since-last-pull 游标**，历史帧不得用于动作校验。详见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md) 与 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。本节以下及后续的推送式/全双工帧流设计仍为本文草案提案。

提案：

- 新增 `HistoryRing`（或扩展 `ImageBuffer` 配置）保存最近 `historyWindowMs=30000` 的**缓冲帧**，而不是原始 30/60fps 帧。历史按缓冲摄入速率保留（`bufferMinFps`，默认 5fps → 30s 约 150 帧），模型上下文另经 `VideoSampler` 以更低速率（默认 2fps）选取；两者不是同一层。（H-11 已选择扩展现有 `ImageBuffer`，未引入独立 `HistoryRing`。）
- 双上限：帧数（`windowSec × bufferMinFps`）与字节（沿用/扩展 `maxBufferBytes`，默认 16 MiB）。以先到为准淘汰最旧；30s 是保留目标，不是按字节保证。
- 历史是**内存 only**；session 结束、采集中断、用户停止、几何重建、隐私清理时清空；不落盘。
- 历史只用于：`images.pull since/lastN/window` 回看、barge-in 后重建上下文、动作前后对比。模型上下文只取其中一小段（最近 N 帧 + 关键边界），不是把整个历史塞进去。
- 更细的历史帧契约、容量数学与降级原因见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md)（**H-11 已实现静态/单测，不再只是另一 lane 草案**）；本文只描述它在全双工中的位置。
- 跨 turn 保留与否是隐私/成本决策：【待定】。现有 `TurnController.BeginTurn` 会在边界清缓冲；若启用历史，需要显式配置 `retainAcrossTurns` 并经 `06` 隐私评审，不能默认跨 turn 保留。
- 30s 是可配置默认，不是协议承诺；能力对象必须报告实际 `historyWindowMs`（H-11 已提供 `media.images.pull.window`/`media.config.buffer.historyWindowMs` 与 `media.state.historyWindowMs`）。

### 4.7 协议表面（additive）【提案】

只在 v0.2/下一版扩展，不改变 v0.1：

1. `initialize`/`session.start` 能力：`media.videoInput`（§3.2）。
2. `media.configure`（或【待定】独立 `video.configure`）增加闭合 schema 字段：
   `sampling: {baseFps, maxFps, historyWindowMs, maxFramesPerRequest, retainAcrossTurns}`；
   仍会校验 `bufferMinFps <= maxFps` 等交叉约束，超范围返回 `protocol/invalid_params`。
3. `media.state` 增加只读摘要：
   `videoInput: {mode, samplingFps, framesSent, framesDropped, historyFrames, historyBytes, lastFrameAgeMs, geometryRevision, limitations[]}`。
4. `images.pull` 已支持 `since`；【提案】让 `request_images` 工具也暴露 `since`（G7），无需新 RPC。
5. 不新增帧字节传输：帧去 provider，不去客户端；若将来需要客户端预览，走现有 WebRTC 视频轨，不复制帧。
6. 限制码（示例，最终以 `rtproto` 为准）：`video_input_unavailable`、`video_input_degraded`、`video_context_truncated`、`video_capture_lost`、`video_geometry_stale`、`video_overlay_exclusion_failed`。

### 4.8 客户端/宿主职责

- Electron/宿主只负责：显示状态、采集授权/确认对话框、停止入口、能力展示；不接收模型帧副本。
- 宿主不得根据帧自行批准动作或采集。
- 外部 controller 若要读取模型帧，必须走 `images.pull` 的既有授权与预算，不得旁路。

---

## 5. 轮次、打断与全双工状态【提案】

### 5.1 现状

- `agentbackend.TurnPolicy`：`interrupt`（默认）立即取消当前 turn（provider context、当前动作、队列），`queue` 等到安全边界。
- `rtmedia.TurnController`：同一语义 + turn 边界清缓冲；已实现并有单测，但未接 runtime 主路径。
- 停止路径：`ui.stop`/停止 pill、`control.pause`/`control.stop`、`session.stop`、双 Esc/全局热键（按 `04`）、连接断开。
- 取消语义：provider `Generate` 必须在 ctx 取消后尽快返回；backend 丢弃迟到响应（`provider.go` 注释）；在途动作按边界中断，`partial`/`unknown` 不重放。

### 5.2 全双工状态机（提案）

在现有 turn 状态上增加“视频输入”维度，而不是替换：

```text
idle
  │ session.start + media.start
  ▼
watching ──(provider step 开始)──► thinking / designing_action
  ▲                                    │
  │                                    ├──► acting ──► awaiting_consent（命中受保护目标）
  │                                    │                 │
  │                                    │                 ├─ allow ──► acting
  │                                    │                 └─ deny/cancel ──► paused
  │                                    └──► waiting_ft（下一 step）
  │
  └── 帧持续到达（L2 时生成期间也继续）
```

- `watching` 是【提案】的可选 overlay 状态：有帧持续到达、且没有活跃的 provider 请求/动作时显示；**不替代**必须的 `等待FT`/`思考中`/`设计动作中`。
- 帧流与生成可并行（L2）；动作仍串行。
- 状态来自受信任的 backend/main 快照，不由模型自报；overlay 更新沿用 coalescer（目标 ≤5Hz、latest wins、非阻塞）。

### 5.3 Barge-in 来源与优先级

从高到低：

1. OS/全局停止热键、双 Esc、连接断开、`session.stop`；
2. 停止 pill 点击（`ui.stop`）；
3. 采集授权撤回/采集暂停/安全桌面/锁屏；
4. `control.pause`/`control.stop`；
5. 用户文本输入（overlay 回复面板或宿主输入）→ 按 `interrupt`/`queue` 策略处理；
6. overlay 快捷回复（`ignore`/`stop`/`clarify`/`ack`）→ `stop` 同停止，其余同用户输入。

注意：overlay 回复是**普通用户输入**，不是动作授权，也不能替代 `ui.decision`（`20` §3）。

### 5.4 interrupt vs queue

- `interrupt`（默认）：立即取消 provider 生成与在途动作，丢弃队列，递增 turn，清空本 turn 的帧窗口（历史按 §4.6 策略），开始新 turn。帧采集可按媒体策略继续（`control.pause` 保留媒体）。
- `queue`：当前 turn 继续到安全边界（动作完成/确认结束/step 结束），再以排队输入开新 turn；在 L2 中，“queue”不停止观看，但不在边界前插入新指令。
- 两种策略都必须：不自动重放已执行动作、不把 `partial`/`unknown` 当成功、不遗漏释放 held input（MVP 无 held input）。

### 5.5 取消在途 provider 工作

- `activeTurn.stop()` → `context.Cancel` → provider HTTP 请求取消；provider 必须返回 ctx 错误或尽快结束。
- backend 丢弃迟到响应，不提交动作、不更新 turn 结果（现有行为）。
- 已产生但未派发的 tool call：丢弃，不执行。
- 已派发的动作：`requestCancelAction(actionID, "turn_interrupted")`；结果按边界 `interrupted` + `not_started`/`partial`/`unknown`。
- 取消超时：若 provider 在约定时间内不返回，记录 `cancel_timeout` 并保持 turn 为 cancelling，不开始依赖旧流的新 turn；【待定】是否需要强制关闭连接。
- 取消后不得复用旧 provider 流或旧帧队列。

### 5.6 Overlay 状态阶段

- 必须保留：`等待FT`（请求已发、首 token 前，含 headers/TTFT）、`思考中`（reasoning/content delta）、`设计动作中`（tool-call delta/动作构造）。
- 【提案】可选补充：`观看中`（watching）、`执行动作中`、`等待确认`、`请求图片`、`已取消`/`已暂停`/`出错`、`已完成`。
- 阶段事件带 turn/epoch/provider-step/序号；乱序/过期丢弃；跨 turn 重置；摘要仅真实 reasoning 且脱敏、截断、限频、可关闭，不伪造。
- 状态更新不得拖慢 agent loop、SSE 读取、动作派发或取消释放。

### 5.7 停止 pill 与停止路径

【现状】停止 pill 是常驻 chrome，点击驱动 `ui.stop` → runtime 停止媒体（证据见 `18`/`README` 的 31/31 矩阵）。【提案】全双工下保持同一入口：

- 点击停止 pill：取消当前 turn、停止帧推送、按 `media.stop`/session 策略停止采集；
- 不等待模型确认；
- overlay 显示真实结果（已停止/已取消），不显示陈旧“思考中”；
- 停止后帧缓冲清理，历史清理（除非显式调试保留，且仍不落盘）。

---

## 6. 延迟与成本预算

### 6.1 链路分段与观测

| 段 | 来源 | 现有指标 | 备注 |
| --- | --- | --- | --- |
| capture（WGC 到 staging） | helper | `captureLatencyUs`（媒体 sample） | 帧时间戳来自 QPC |
| JPEG tap 编码 | helper ImageTap | `encoded`/`dropped`/`overwritten` | 编码耗时未上报，需新增【提案】 |
| IPC/media pipe | helper → Go | `queueDelayUs`（视频 sample） | 图片头没有独立队列延迟字段 |
| Go 摄入 | `rt_v2` | tap 计数、`geometryRevision` | `CapturedAtUs` 为摄入时间 |
| 采样/预算 | `VideoSampler`【提案】 | 无 | 需新增 |
| provider 上传/排队 | provider | `headersMs`/`ttftMs`/`firstContentMs` | TTFT 语义已有 |
| 模型 prefill/首 token | provider | `ttftMs` | 含网络往返与 prefill |
| 动作设计/派发 | backend/runtime | `ActionMetrics.SubmitMs`/`TotalMs` | 确认等待单列 |
| 动作执行/结果 | runtime | `ActionMetrics.TotalMs`、`delivery` | 边界中断 |
| overlay 可见 | Electron | 无统一指标 | 目标 ≤100ms 量级，需实测 |

### 6.2 帧 token 成本【提案】

不要在协议里写死某家模型的换算。能力对象要求 provider 声明核算方式（`tokens_per_frame`/`tokens_per_megapixel`/`provider_defined`）。runtime 侧只做保守预算：

```text
frameTokens     = provider 声明的核算方式(帧尺寸)
videoBudget     = maxContextTokens × videoTokenBudgetRatio
videoByteBudget = 每请求图片字节上限（帧与观察截图共享）
maxFrames       = min(
                    maxFramesPerRequest,
                    floor(videoBudget / max(frameTokens, 1)),
                    floor(videoByteBudget / avgFrameBytes)
                  )
contextBudget   = maxContextTokens
                  - reservedOutputTokens
                  - systemPromptTokens
                  - observationTokens
                  - actionHistoryTokens
```

- `frameTokenAccounting.known=false` 时，`frameTokens` 取保守上限（例如按字节/像素上限估算），并在 limitations 里明确“token 成本为估算”。
- 仅为算术示例（**不是真实模型费率**）：640×400 = 0.256 MP；若 provider 声明 1500 tokens/MP，则一帧约 384 tokens；2fps × 30s = 60 帧约 23,040 tokens。任何具体费率都必须来自 provider，不得由本文假设。
- 成本控制沿用 `adr/0009-cost-control-sampling-and-fps.md` 的方向：先降采样，再降尺寸，再降历史，最后才拒绝。

### 6.3 预算建议【提案，待实测】

| 项 | 建议 | 说明 |
| --- | --- | --- |
| 每请求帧数 | ≤8（与当前缓冲默认一致） | 超过需 provider 明确上限 |
| 每帧字节 | ≤512 KiB（tap 默认） | 1 MiB 为硬上限 |
| 每请求图片字节 | 沿用 `agentopenai` 16 MiB 提示上限并更小 | 帧+观察截图共享 |
| 视频 token 占上下文比例 | ≤50% | 预留观察/动作/输出 |
| 历史窗口 | 30s（默认）/ 按 `bufferMinFps` 保留 / 字节沿用缓冲上限 | 双上限，先到先淘汰；30s 不是按字节保证 |
| 采样 | 1–5fps，默认 2 | 不超过 `maxFps=30` |
| 本地 capture→ingest | 建立基线后设回归阈值 | 不承诺绝对毫秒 |

所有数字都是提案；以 `10` 的本机基线和真实测量为准，不用绝对延迟承诺。

### 6.4 自适应与降级阶梯

从高到低：

1. 全速采样 + 完整历史；
2. 降采样率（5 → 2 → 1 fps）；
3. 降分辨率/缩放（100% → 50%，步进 5）；
4. 缩短历史（30s → 10s → 2s）；
5. 只保留最新帧；
6. `degraded`（仍可文本/观察）；
7. `unavailable`（停止帧输入，明确原因）。

触发条件：provider 背压/延迟、上下文将满、缓冲压力、网络错误、采集受限。恢复要慢（滞回），避免抖动；每次降级写入 `degraded` 原因与能力对象。

---

## 7. 安全与隐私

### 7.1 采集授权

- 沿用 `06`/`13`：`CaptureGrant{sessionId, epoch, scope}` 只能由本地 `ui.captureConsent` → `ui.decision(allow)` 写入；模型参数里的“同意”一律不采信。
- 连续采集比单次截图持续更久：授权文案必须说明**持续采集、可见指示、可随时停止**；scope 仍绑定 session/epoch；scope 变化或中断后重新确认（按配置）。
- 全双工不得以“模型需要更多上下文”为由自动延长授权或跳过指示器。

### 7.2 指示器与自有 overlay 排除

- 采集指示器必须始终对用户可见，并设置 `WDA_EXCLUDEFROMCAPTURE`/`setContentProtection`。
- 所有 Skydive 自有表面（指示器、状态卡、状态/消息/回复 overlay、agent 光标、标注、停止 pill、授权/确认对话框）都必须排除出模型帧；排除失败必须 fail-closed（隐藏 overlay 或暂停采集/拒绝供帧），并报 `degraded`/`unavailable`。
- 当前 `media.images.tap.overlayExclusion` 为 `"partial"`（已实现 Electron 表面已像素验证，残余限制见 `18`/`19`/`20`）。全双工不得降低该保证；新增任何 overlay 表面都必须加入像素排除矩阵。
- 只排除 Skydive 自有 overlay；用户的应用、任务栏、开始菜单、桌面内容按其真实呈现捕获。

### 7.3 受保护目标与安全桌面

- 受保护目标确认（`ui.confirm`/`ui.decision`）语义不变；帧不能替代确认，也不能绕过确认。
- 确认对话框显示期间沿用现有暂停采集/排除策略；帧不得包含对话框。
- 锁屏、UAC 安全桌面、会话切换、DRM/受保护内容：WGC 中断或黑帧时必须报 `media.interrupted`/`media.content_unavailable`，停止供帧；不得把黑帧当正常画面。
- 无交互桌面/SSH 服务会话：`media/unavailable`，不假装可采集。

### 7.4 内存 only、不录制

- 帧只在内存环形缓冲与 provider 请求中；默认不写磁盘、不录制、不回放、不建立媒体库。
- 日志/状态/指标只含计数、尺寸、耗时、原因码；不含帧字节、base64、OCR 文本或窗口内容。
- session 结束/停止/崩溃清理：释放缓冲、历史、pending 帧；不得残留临时文件。
- 外部传输只到用户配置的模型 provider 端点；不新增遥测/上传目标。

### 7.5 敏感内容与提示注入

- 沿用密码字段保护与 observe 的 withheld 语义；不新增 OCR/密码读取。
- 屏幕帧可能包含密码、令牌、个人信息：只在采集授权范围内发给 provider；不记录；用户必须能停止；限制在能力中说明。
- 屏幕内容是不可信数据：其中的文本可能诱导模型执行危险操作。确定性安全门、受保护目标确认、UIPI、动作目标校验仍是最后防线；模型不能因为“屏幕上写着已批准”而获得授权。
- 帧中的文字不得被渲染成 overlay 的安全/确认 UI；模型消息必须标明来源。

### 7.6 停止、取消与接管

- 用户停止/接管/取消/会话结束：立即停止采集、停止帧推送、取消 provider 请求、取消在途动作、清理缓冲与历史。
- 停止路径不依赖模型参与；停止 pill/热键/`control.stop` 本地立即生效。
- 取消后不得自动恢复旧帧流或重放旧动作。

---

## 8. 可观测性与指标

### 8.1 指标（不含量内容）

沿用 `media.state`、`TurnMetrics`、`ProviderStepMetrics`、`ActionMetrics`，新增【提案】：

| 名称 | 含义 |
| --- | --- |
| `video.framesIngested` | Go 摄入的 tap 帧数 |
| `video.framesSuppressed` | 因 paused/confirm/reconfigure 等未摄入 |
| `video.framesSampled` | 通过采样的帧数 |
| `video.framesDropped{reason}` | 限速/缓冲/预算/provider 背压 |
| `video.frameBytes` | 已发送/已缓冲字节 |
| `video.historyFrames` / `video.historyBytes` | 历史占用 |
| `video.geometryRevision` | 当前几何版本 |
| `video.providerFramesSent` | 送 provider 的帧数 |
| `video.providerFramesRejected` | provider 拒绝/超限 |
| `video.providerUploadMs` | 帧进入请求到响应头的耗时（可与 TTFT 分开） |
| `video.tokensEstimated` | 估算 token（注明是否估算） |
| `video.backpressureEvents` | 背压次数 |

- `ProviderStepMetrics` 可新增 `videoFrames`/`videoBytes`/`videoTokensEst`（additive，omitempty）。
- 所有指标脱敏；不含帧、提示、动作参数、用户输入。

### 8.2 状态与能力

`media.state` 只读摘要（§4.7）+ 能力对象（§3.2）必须能回答：

- 视频输入是否可用？哪种模式？
- 采样率/历史上限/每请求上限是多少？
- 当前是否降级？为什么？
- 最近一帧多旧？几何版本多少？

### 8.3 诚实报告规则

- 未实现/未协商：`unavailable` + reason，不得用空对象或静默忽略表示。
- 部分实现：`degraded` + limitations（例如“仅 JPEG”“仅 push，不支持 duplex”“token 成本未知”）。
- 只有真实 provider 实测通过后才报 `available`。
- 错误不得伪装成正常画面：黑帧、丢帧、截断、过期几何都必须显式。

---

## 9. 失败模式

| 失败 | 检测 | 行为 | 上报 |
| --- | --- | --- | --- |
| provider/model 不支持视频 | 能力探测 | 回退 pull/文本；不发送帧 | `videoInput.status=unavailable`，reason `provider_unsupported`/`model_unsupported` |
| provider 拒绝帧/格式 | HTTP 错误/响应 | 停止该模式，指数退避后最多重试一次配置变更；不风暴 | `video_input_degraded`，`providerFramesRejected` |
| 上下文溢出 | provider 错误/预算 | 丢最旧历史→降采样→降分辨率 | `video_context_truncated` |
| 采集中断（锁屏/安全桌面/DRM） | helper 中断/黑帧 | 停止供帧；保留 session 但 `media=degraded` | `media.interrupted`/`video_capture_lost` |
| helper 崩溃 | IPC 错误 | 媒体不可用；文本/观察可继续；不自动恢复采集 | `helper/unavailable` |
| 缓冲溢出 | 计数 | 丢旧帧，保留最新；不阻塞 | `video_buffer_overflow`（degraded） |
| 几何变化/过期 | `geometryRevision` 不匹配 | 标记旧帧失效；要求重新观察；不混排 | `video_geometry_stale` |
| 用户停止/取消 | `ui.stop`/cancel | 取消 provider、动作、帧流；清理 | `cancelled`/`interrupted` |
| provider 取消超时 | 超时 | 保持 cancelling，不启动依赖旧流的新 turn | `cancel_timeout` |
| overlay 排除失败 | 内容保护状态/像素校验 | fail-closed：隐藏 overlay 或暂停采集/拒帧 | `video_overlay_exclusion_failed` |
| 网络/上传慢 | 延迟/错误 | 自适应降级；有界重试 | `video_input_degraded` |
| 帧被模型误读/幻觉 | 无法完全检测 | 提示必须引用帧元数据；动作仍靠 observe；不声称未看过的内容 | 记录截断/丢帧，不伪造 |

---

## 10. 分阶段实施计划

> 每个阶段都必须先更新 ADR/协议设计、再实现、再有真实验证；未通过不得把能力报为 `available`。

### Phase 0：拉取式历史（不改变 provider 契约）

**目标**：把现有 pull 路径扩展到有界的 30s 历史与 `since` 游标，模型仍显式请求。详细历史契约见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md)。

**仓库组件**：

- `internal/rtmedia`：`ImageBuffer` 历史配置（数量/字节/年龄上限）或独立 `HistoryRing`；保留 `Since`/`LastN`；单测覆盖淘汰顺序、年龄、计数。
- `internal/runtimecmd/rt_v2_windows.go`：摄入后保留历史；`images.pull` 的 `since` 可用；资源 TTL 曾为 30s 但与历史区分（2026-12-20 更新：H-11 已实现拉取式历史并接入 `media.images.pull.kind=window`；`imageResourceTTL` 现为 60s，用于多帧 window manifest；清理路径包含 `control.pause` 清空缓冲/资源且不递增 `geometryRevision`）；
- `internal/rtproto`：能力对象增加 `historyWindowMs`/`maxFramesPerRequest`（或复用现有 `media.config.buffer` 上限）；闭合 schema。
- `internal/agentopenai`：`request_images` 支持 `since`（G7）；提示说明“只看到返回的帧，不代表全部历史”。
- `cmd/skydive-agent-host`/测试脚本：E2E 取帧。

**验证想法**：

- 单测：30s 窗口内按配置的帧数（5fps 约 150 帧）、超字节/超数量、年龄淘汰、`since` 游标、turn/session 清理。
- E2E：真实/假模型在动作后请求 `lastN`/`since`，断言返回帧的 `frameId/ptsUs/geometryRevision` 单调且不重复；无 push；无落盘断言。
- 零回归：v0.1 默认行为、空缓冲返回 `[]`、chunked resource 语义不变。

**退出条件**：模型能在 30s 窗口内按需回看，内存有界，能力诚实，无 v0.1 回归。

### Phase 1：推送式帧（每 step 自动附带）

**目标**：runtime 在每个 provider step 自动附带采样帧，模型不必请求；仍是一次性 `Generate`。

**仓库组件**：

- `internal/agentbackend`：新增 `ContextItemKind`（如 `ContextVideoFrames`）与 `ImageRef`/`VideoFrame` 上下文；`ProviderRequest` additive 字段；不改变现有 provider 的必需实现。
- `internal/agentopenai`：把帧映射为 `image_url` 内容块（沿用现有图片格式），与 `ContextImages` 共享 16 MiB 上限；能力声明 `modes:["pull","push"]`，`duplex:false`。
- `internal/rtmedia`：`VideoSampler`（基础采样、动作窗口提升、预算）。
- `internal/runtimecmd`：在 provider step 前从缓冲/历史取帧并注入；不向 Electron 发帧。
- `internal/rtproto`：`media.videoInput` 能力、`media.configure` 采样字段、`media.state` 摘要。
- 指标：§8.1。

**验证想法**：

- 假 provider 记录收到的有序帧：数量、时间戳、几何修订、去重；断言不超预算。
- 背压：provider 慢/上下文满时按 §4.4 丢弃，计数正确。
- 抑制：`paused`/确认期间/采集中断时不注入帧。
- 真实模型（若其支持图片输入）用 JPEG 帧完成一个视觉任务；**不得**声称支持视频/全双工。
- pull 仍可用作为回退；v0.1 不变。

**退出条件**：自动帧注入有界、可解释、可关闭，能力诚实，成本可控。

### Phase 2：原生全双工与 barge-in

**目标**：在真实支持流式视频输入的 provider 上，生成期间持续推帧；用户可在中途打断。

**仓库组件**：

- `internal/agentbackend`：可选 `VideoInputProvider`/`VideoInputSession`；duplex turn 状态机（watching/thinking/designing/acting/cancelling）；barge-in 与 `TurnPolicy` 组合；取消超时。
- `internal/agentopenai`：仅当实际 provider 支持时实现；否则保持 `unavailable`（不得发明 API）。
- `internal/runtimecmd`：duplex 帧泵；与动作调度、确认、媒体状态联动；停止清理。
- `internal/realtimewebrtc`：保持人看的视频轨不变（不把模型帧混入）。
- Electron overlay：可选 `观看中` 阶段、barge-in 反馈、停止 pill；保留三个必需标签。
- `06`/`04`：连续采集授权文案、停止/接管路径复核。

**验证想法**：

- 假 duplex provider：生成中推帧、收到帧后继续输出、barge-in 取消、迟到响应丢弃、动作不重放。
- 策略：interrupt 立即取消；queue 在安全边界后开新 turn；`partial`/`unknown` 如实。
- Overlay：等待FT→思考中→设计动作中→观看中/执行动作中→取消/完成；≤5Hz、无闪烁、非阻塞。
- 真实 provider 支持时才做真实验证；否则文档和实现保持 `unavailable`，不伪造演示。

**退出条件**：真实 provider 上端到端验证通过；否则只保留接口与 `unavailable` 报告。

---

## 11. 非目标

- 不训练、托管或微调模型；不实现推理引擎。
- 不假设/复制任何厂商私有的视频 API、事件或字段；未验证的能力不声明。
- 不做音频（麦克风/系统声音/TTS）模态；音频属于独立阶段（`02` §2.7、阶段 6），本文件不改变。
- 不录制、不落盘、不做媒体库/回放/云同步。
- 不扩大多显示器/窗口/桌面 capture 范围（L-2 不在本文自动升级）；主显示器之外仍按现有能力诚实报告。
- 不替代 `observe`/UIA 窗口解析；帧不是动作目标权威。
- 不绕过采集授权、指示器、受保护目标确认、UIPI、单执行器或用户接管。
- 不做远程桌面/推流/多用户共享。
- 不承诺固定 fps/延迟/token 成本；以能力对象与实测为准。

---

## 12. 开放问题

1. 首个真实支持视频输入的 provider/model 是谁？它接受 JPEG 帧、视频片段还是编码流？
2. 帧 token 如何核算？是否按 MP、按帧、按时间？没有声明时如何保守估算？
3. 30s 历史的内存上限（帧数/字节）与默认值？是否需要压缩/降采样存储？
4. 历史是否跨 turn 保留？如何在 `06` 隐私边界内让用户理解与关闭？
5. 动作执行期间模型应看多少帧？动作前后窗口如何选取？
6. L2 的“全双工”是否需要 provider 真正流式输入，还是“每 step 推帧 + 用户 barge-in”已足够称为 L2？命名需评审。
7. Barge-in 时已 `delivered` 的动作如何处理？只报告，还是允许补偿动作？（默认：不补偿、不重放。）
8. `queue` 策略在 duplex 中是否保留“继续观看但不下发新指令”？
9. overlay `观看中` 是否必要，还是只保留三个必需阶段 + 执行状态？
10. 帧与 `observe` 快照冲突时如何呈现？是否需要把 `snapshotId` 关联到帧元数据？
11. 屏幕中的提示注入如何进一步缓解（提示分层、来源标记、动作前强制 observe）？
12. 是否需要客户端预览采样帧？若需要，走 WebRTC 轨还是 pull？

---

## 13. 关联文档

- 媒体管线：[`02-media-pipeline.md`](02-media-pipeline.md)
- 覆盖层：[`05-overlay-and-annotations.md`](05-overlay-and-annotations.md)
- 安全与采集授权：[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 状态与可观测性：[`07-state-and-observability.md`](07-state-and-observability.md)
- 协议冻结基线：[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 显示器捕捉（H-8）：[`18-display-capture-requirements.md`](18-display-capture-requirements.md)
- 历史显示器帧（H-11，另一 lane）：[`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md)
- LLM 状态 overlay（H-9）：[`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md)
- Overlay 沟通（H-10）：[`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 输入接管：[`04-input-takeover.md`](04-input-takeover.md)
- 交付/测试/基线：[`10-delivery-testing-roadmap.md`](10-delivery-testing-roadmap.md)
- 图片优先感知与成本控制 ADR：[`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md)、[`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)
- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)

> **2026-12-22 追加（L1 半双工 host 编排推送帧已实现；L2 仍为草案；模型接入见 23 号文）**：本文 Phase 1 的“每 step 自动附带采样帧”已按**半双工、host 编排**落地（与本文 L2 原生全双工/流式输入无关，L2 仍为 draft/not implemented，能力 `streamingInput:false`/`duplex:false`）：`agentbackend.FramePushPolicy{Mode off|latest|window, WindowMs 100..30000 默认 3000, MaxFrames 1..8 默认 3}`（默认 `latest` 保持旧行为，非法值 `ErrInvalidOptions`）；`ContextItem.FramePush` 为每步临时有界元数据（每次上下文重建替换、不累积进历史，仅单次响应内按 `FrameID` 去重）；`latest` 取最新 1 帧，`window` 经 `images.pull kind:"window"`（可选 `ImageResultRuntime`，否则回退 `RequestImages`）并按 `maxFrames` 保留最新帧，零帧降级时回传元数据项；`off` 跳过自动拉取而显式 `request_images` 仍可用；自动拉取沿用 `ImagesRequested`/`ImagesReceived` 语义。指标：`ProviderStepMetrics.PushedFrames/PushedBytes`、`TurnMetrics.FramePushMode/FramePushes/FramePushFrames/FramePushBytes/FramePushSkippedDuplicates/FramePushDegraded/FramePushTotalMs`。`agentopenai` 渲染确定性 `auto_frames: ...`/`auto frame metadata: ...` 并共用 16 MiB 预算，system prompt 新增规则 16（自动帧仅视觉上下文、不作动作目标权威、零帧/降级如实处理；旧规则 1–15 编号不变）。host 新增 `--frame-push off|latest|window`（默认 `latest`）、`--frame-push-window-ms`（默认 3000）、`--frame-push-max-frames`（默认 3），结果 JSON 增加 `framePushMode`/`framePushWindowMs`/`framePushMaxFrames`，非法值 exit 2。`rtproto` 仅 additive 能力 `media.videoInput`（`status:"degraded"`、`reason:"half_duplex_host_orchestrated"`、`orchestration:"host"`、`modes:["pull","push"]`、`streamingInput:false`、`duplex:false`、`notForActionValidation:true`、`frameTokenAccounting.known:false` 等），无 v0.1/v0.2 schema 变更。**与本文草案的偏差/限制**：仅 host 编排，runtime 不推送；未引入 runtime `VideoSampler`/动作窗口提速/`media.configure` 采样字段；未使用草案名 `ContextVideoFrames`（实际为 `ContextImages.FramePush`）；去重仅单次响应内；`window` 最多 8 帧（默认 3），100% 缩放 3 帧约 550KB 且字节可能较大；确定性 stub E2E 通过（`frame-push-window-run4`/`frame-push-off-run1`/`frame-push-latest-run1`，证据在仓库外 OS 临时目录、不提交），**无真实模型网络 E2E**。实时模型提供方接入（MOSS-Live/Gemini/Qwen 等）属另一层设计，见 [`23-realtime-model-integration.md`](23-realtime-model-integration.md)（**设计提案，未实现**；音频阶段 6 是语音全双工前置）。详见 [`20261222-1205-skydive-half-duplex-frame-push.md`](../../histories/2026-12/20261222-1205-skydive-half-duplex-frame-push.md) 与 [`20261222-1206-skydive-realtime-model-research.md`](../../histories/2026-12/20261222-1206-skydive-realtime-model-research.md)。
