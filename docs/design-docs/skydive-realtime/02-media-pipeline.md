# Windows 连续媒体管线

> 状态：详细设计基线（2026-12-15）。相关模块：`01`（会话/协议/WebRTC）、`08`（helper 与 IPC）、`10`（验收/基线）。
>
> 目标：在 Windows 交互式桌面上提供**持续、低延迟、默认不落盘**的屏幕视频（可选音频）采集与编码；动作执行期间不中断；失败、受限表面与权限问题可检测、可解释。

> **MVP 边界**：本文描述长期媒体扩展。当前 MVP 只做主显示器 WGC→D3D11→Media Foundation H.264 和单视频轨，不做音频、多屏、HDR、ABR、帧环形存储或窗口/桌面 scope。原生采集授权/确认 UI 与指示是否进入 WGC 像素尚未验证，S2 必须实测后才能冻结实现策略；本文关于确认 UI 排除的长期目标不构成 MVP 事实。见 [`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)。

> **2026-12-20 交叉引用**：全双工视频模态（模型持续看屏、边看边动作，区分拉取/推送/原生全双工）的支持与设计草案见 [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)。该文为**未实现草案**，不改变本文的媒体管线契约；**H-11 的 30 秒有界历史帧已在共享 `ImageBuffer` / v0.2 `window` 请求路径实现（仅静态/单测）**，见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md) 与 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)；22 号文的推送/原生全双工/视频模态及其他数值仍为提案，不是当前实现。

---

## 1. 当前基线与硬约束

| 现状 | 影响 |
| --- | --- |
| 截图只通过 `runtime.ps1` 的 `PrintWindow(PW_RENDERFULLCONTENT)` 按目标 HWND 抓取，失败时省略 image | 只能按需、单次、同步；PowerShell/进程边界和 30s 超时不适合连续帧；`PrintWindow` 对硬件加速/受保护表面可能空白 |
| 坐标与窗口/DPI 语义已验证为物理像素：UIA/截图以顶层窗口为基准，Win32 输入按物理坐标 | 新管线必须沿用物理像素和窗口几何，不得引入 DIP 二次缩放 |
| 无连续采集、无编码器、无帧缓存、无媒体元数据 | 全部新增；helper 技术栈与 WGC/DXGI/Media Foundation 行为需 spike 验证 |
| 覆盖层尚未实现 | 覆盖层排除从第一天纳入管线设计，不能等覆盖层做完再补像素隔离 |
| 目标基线：Windows 10 2004+ / Windows 11；旧系统明确降级按需快照 | 不能承诺所有 Windows 版本/Wayland 等同类能力 |

必须遵守的不变量：

1. 采集线程、编码线程、Go 协议/动作线程互不阻塞；慢 UIA/确认/覆盖层/网络不拖住最新帧。
2. 未显式 `media.start` 且获得本地采集授权前不打开采集；会话空闲、暂停接管、锁屏/安全桌面、受保护内容时停止或标记中断。
3. 默认媒体只在内存环形缓冲；默认不写磁盘，不因 `get_app_state` 或工具调用重启管线。
4. 模型视频流中不得出现本仓库自己的 agent 光标、标注、确认面板或采集指示器；系统真实光标可配置是否纳入。
5. 只上报检测到的真实能力：编码器、采集后端、分辨率/DPI/多屏限制、黑屏/不可捕获都写入能力与 `media.state`。

---

## 2. 框架设计

### 2.1 进程内模块（helper 侧）

```text
┌─────────────── ocu-native-helper.exe ───────────────┐
│ SessionCoordinator（control pipe 命令解析/生命周期） │
│                                                    │
│ CaptureSource 接口                                  │
│  ├─ WgcCaptureSource（window / monitor / desktop） │
│  └─ DxgiDesktopSource（整桌面可选/回退）            │
│          │ D3D11 texture (BGRA)                    │
│          ▼                                         │
│ FrameComposer：多屏虚拟画布、裁剪、缩放、HDR→SDR、   │
│                 系统光标合成、overlay 排除校验       │
│          │ NV12 纹理                                │
│          ▼                                         │
│ MediaFoundationEncoder：H.264 硬编（DXGI device    │
│   manager）→ OS 软件 MFT 回退；低延迟无 B 帧        │
│          │ EncodedVideoSample（Annex-B AU + SPS/PPS）│
│          ▼                                         │
│ EncodedSampleQueue + FrameRingBuffer（内存）         │
│          │ media pipe（独立写线程）                 │
└──────────┼──────────────────────────────────────────┘
           ▼
Go MediaController / WebRTCPublisher（见 01）
  分配 frameId + RTP timestamp → 视频轨发送 → 元数据通知 / ABR 反馈
```

- helper 不持有 PeerConnection、不解析 SDP、不接触网络；它只输出编码后的访问单元和帧事件。这样 WebRTC 栈（Pion/替代实现）与采集编码解耦。
- 原始 GPU 纹理只在 helper 进程内的 D3D11 设备/共享纹理之间流转，**不经过 IPC 或系统内存**（除非必需软件编码路径）。
- `EncodedSampleQueue` 有界；满时按 2.6 的丢弃策略处理，绝不阻塞采集线程。

### 2.2 采集范围与后端选择

`CaptureScope`（协议字段）：

| 值 | 目标 | 实现基线 | 说明 |
| --- | --- | --- | --- |
| `window` | `windowId`（顶层 HWND，必须属于当前会话可见窗口） | WGC `GraphicsCaptureItem`（HWND）；失败/不支持时明确报错，不偷偷改成桌面像素 | 窗口最小化/cloaked/关闭/被 DWM 合成替换时上报中断；窗口内容不含遮挡物 |
| `monitor` | `monitorId`（如 `display-<deviceId>` 或 DXGI 输出序号） | WGC 单显示器 item | 采集物理像素；包含该显示器上的窗口，排除覆盖层 |
| `desktop` | 整个虚拟桌面（多显示器包围盒） | 优先 WGC 每显示器 item → D3D11 合成到虚拟画布；spike 评估 DXGI Desktop Duplication 作为可选后端 | 支持负坐标/混合 DPI；合成几何与 `DesktopRect` 一致；性能不足时显式降级为 `monitor` 并要求重新授权 |

选择策略：`CaptureSourceFactory` 探测 WGC 可用性、GPU 适配器、屏幕数量与边界；`media.start` 结果必须返回实际 `captureBackend`、`captureRect`、`pixelSize`、`scaleFactor` 和 `limitations`。WGC 是主路径（支持窗口与显示器且能排除 `WDA_EXCLUDEFROMCAPTURE`）；DXGI Desktop Duplication 仅作为整桌面低延迟备选/回退，必须在 `10` 的 spike 中验证覆盖层排除与 HDR/多屏行为，未通过则不启用。

**捕获边界与失败语义**

- 锁屏/UAC 安全桌面/会话切换：helper 收到 `WM_WTSSESSION_CHANGE`、`WM_DISPLAYCHANGE`、DWM 通知与 `WTSQuerySessionInformation` 检查；立即停止出帧，发 `media.interrupted {reason}`（`session_locked`/`secure_desktop`/`display_changed`），保留会话但进入 `media=degraded`，恢复需重新验证 scope/授权。
- DRM/受保护/独占全屏/硬件覆盖：WGC 可能返回黑帧或捕获失败。以首帧+采样亮度/错误码+可选 DRM 检测（受保护内容不一定公开 API）给出 `media.content_unavailable`，不把全黑帧伪装成正常画面；持续全黑可保留但标记 `possibly_protected`，由能力/元数据告知宿主。
- 无交互桌面（SSH/服务会话）与窗口不存在：`media/unavailable` 或 `media/target_not_found`，明确原因。
- 采集范围或几何变化：`window` 移动时 WGC 自动输出新尺寸；若窗口消失/最小化则中断；`monitor` 分辨率/DPI 变更重建 capture item 并发送新的几何元数据；`desktop` 显示器增减时重新计算虚拟画布，必要时触发 IDR。

### 2.3 几何、DPI 与覆盖层排除

- 统一以虚拟桌面物理像素为画布坐标（per-monitor v2 DPI awareness，helper 进程启动即设置，避免虚拟化）。`CaptureFrame` 携带：
  `frameId, captureRect{desktop physical}, pixelSize, scaleFactor, monitors[], sourceKind, sourceId, windowBounds?, dpiScales[]`。
- `window` 模式：`captureRect` 是窗口物理 rect，截图坐标系沿用现有窗口相对语义；`monitor`/`desktop`：`captureRect` 是显示器或虚拟桌面物理 rect。
- 若输出分辨率被限制（例如超过 `maxLongEdge`），先将物理像素等比缩放到编码尺寸，同时把 `scaleFactor = pixelWidth / captureRect.width` 写入元数据；客户端/动作坐标使用**原始几何**换算，不能把缩放图当 1:1。
- **覆盖层排除**：所有本仓库覆盖层/标注/确认/指示器窗口创建时设置 `SetWindowDisplayAffinity(hwnd, WDA_EXCLUDEFROMCAPTURE)`（Win10 2004+），并在 helper 内维护“排除窗口 HWND 集合”。采集前/后校验：若某后端无法排除（例如部分 DXGI/旧系统/WGC 已知行为差异），禁用该后端或禁用覆盖层同时采集，并向能力报 `overlay.excludedFromCapture=false`。`10` 必须包含 WGC/DXGI 像素级回归：覆盖层高对比色块不得出现在模型帧，但必须在用户屏幕上可见。
- 系统真实光标：WGC `IncludeSecondaryWindows`/光标开关按配置处理；若纳入需在合成层绘制（DXGI 不自动包含指针），确保与物理指针位置一致；agent 光标永远不纳入。

### 2.4 编码与包格式

- 基线编码：**Media Foundation H.264**，优先硬件 MFT（`MFTEnumEx` + `CODECAPI_AVLowLatencyMode`、DXGI device manager 直接吃 D3D11 纹理），不可用/驱动失败时回退系统软件 H.264 MFT；不随包捆绑第三方编码器（避免许可/供应链负担）。HEVC 仅在明确许可与能力探测通过后作为可选，不作为 v1 要求。
- 低延迟参数：无 B 帧、可选单 slice/低延迟码控、合理 GOP（默认 2s 或按场景自适应）、启动/恢复/PLI/scope 变化强制 IDR；SPS/PPS 随 IDR 缓存并随码流交付；不因网络抖动累积延迟。
- 输出码流：Annex-B 访问单元（AU），每个 sample 带 `isKeyframe`、`ptsUs`、`captureLatencyUs`、`encodeLatencyUs`、`sizeBytes`；Go 层用 Pion 打包为 RTP，映射单调 PTS → 90 kHz RTP timestamp，设置 marker；接收 PLI/NACK 反馈通过 `media.feedback` 发回 helper 请求 IDR/重传策略（重传取决于 WebRTC 栈能力与延迟预算）。
- 编码配置初始默认：`fpsMax=30`（可 1–60 按能力）、`maxLongEdge=1920`（可配置）、`bitrateMaxKbps=6000`（可 300–12000), `keyframeIntervalMs=2000`。实际以 `media.state` 返回为准；不要把这些默认写死成所有屏幕的承诺。

### 2.5 帧元数据与关联

`FrameMeta`（JSON 对象，高频通道 `ocu.events` 发送，关键摘要可通过 `notifications/media.state` 或 `media.state` 查询）：

```json
{
  "frameId": 10241,
  "sessionId": "ses_...",
  "epoch": 3,
  "rtpTimestamp": 123456789,
  "ptsUs": 12345678,
  "captureStartUs": 12340000,
  "encodeDoneUs": 12346000,
  "width": 1920,
  "height": 1080,
  "captureRect": {"x": 0, "y": 0, "width": 1920, "height": 1080},
  "pixelSize": {"width": 1920, "height": 1080},
  "scaleFactor": 1.0,
  "sourceKind": "monitor",
  "sourceId": "display-0",
  "captureBackend": "wgc",
  "encoder": "mf_h264_hw",
  "keyframe": false,
  "droppedFrames": 0,
  "queueDelayUs": 500,
  "captureToEncodeUs": 6000,
  "limitations": []
}
```

- `frameId` 在 Core 打包时分配并与 helper 的 sample 序号一一对应；`rtpTimestamp` 决定接收端与视频帧的关联。元数据事件可能因高频队列合并被丢弃，最新值必须可从 `media.state` 获取；`keyframe` 变化/scope 变化/媒体中断属关键事件，走控制通道可靠发送。
- 时间统一：helper 用 QPC 微秒；Core 建会话媒体起点；不把墙钟当排序依据。丢帧计数在采集源（WGC 未送帧）、编码器（拒绝/超时）和 Go 发送队列三层分别上报，避免重复统计。

> **2026-12-20 追加（H-1 帧元数据遥测字段，additive，仅静态/单测）**：`notifications/frame.meta`（普通与中断元数据）与 v0.2 `images.pull` 每帧/结果元数据在既有字段之外 additive 携带 `measuredFps`、`skippedFrames`、`droppedFrames`、`imageTapEncoded`、`imageTapDropped`。其中 helper 反馈计数来自 runtime 缓存的 `rtMediaTelemetry`（TTL 5s，仅在 streaming `media.state` 查询 helper `MediaStatus`/`media.feedback` 时刷新；`media.start` 与确认暂停后恢复的成功结果也会记录；start/stop/媒体丢失/降级/确认暂停/configure 失效）。`frame.meta`/`images.pull` 路径不发起新的 helper RPC；未知、未刷新、已重置或超过 5s TTL 的值如实报 0，`droppedFrames` 仍由实时 sample header/status 维护且 configure 后重置为 0 直到新观测。详见 [`../../histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md`](../../histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md)。

### 2.6 内存环形缓冲、背压与自适应

- **FrameRingBuffer**（Go 侧，默认上限：最近 90 帧或 32 MiB 编码字节，以先到为准；保留最近一个 IDR 及其后样本）：供最新帧查询、断线重连首帧、确认预览、诊断；默认不写盘。超过上限按“保留关键帧 + 最近连续帧”淘汰，不保留无限 GOP。
- **队列与丢弃**：
  - helper → Go 的 media pipe 队列：满时丢弃非关键 P 帧并累加 `droppedFrames`，保留关键帧；若连续丢弃导致无法解码，标记需要 IDR 并在有 credit 时重发。
  - Go 发送队列：RTP 发送缓冲高水位时优先丢旧非关键帧/跳过过期帧，不阻塞控制通道；不把采集线程叫停。
  - 编码器反馈：WebRTC RTCP Receiver Reports/REMB/TWCC（按栈实际支持）与本地编码耗时/队列延迟一起输入 `AdaptiveBitrateController`：先调目标码率（降到下限），再降 fps，最后降分辨率并重建编码器/请求 IDR；恢复要缓慢、避免抖动。
- **指标**：`captureFrameDropTotal`、`encodeDropTotal`、`sentFrameDropTotal`、`encodeLatencyUs`、`captureToSendLatencyUs`、`queueDepth`、`bitrateKbps`、`fps`、`keyframeCount`；由 `07` 暴露给本地诊断，不上传。

### 2.7 隐私与生命周期

1. `runtime serve` 启动：helper 启动但 **capture stopped**；无设备占用、无采集指示。
2. `media.start`：Core 校验 scope、会话状态（attached）与本地采集授权（`06` 的 `CaptureGrant`：session/epoch/scope 绑定；默认每次新 session 首次某 scope 需本地确认，已配置的可信 scope 规则可简化；不接受模型工具参数里自报同意）。授权通过后向 helper 发 `capture.start`，helper 才初始化 WGC/D3D/MF。
3. 采集期间：helper 显示可见且排除出采集的隐私指示器（小浮窗/托盘图标+文字，见 `08`）；Core 在 `media.state`/能力中报告实际采集范围。
4. 停止路径：`media.stop`、`session.stop`、`control.pause`（切换本地预览/释放设备，按配置）、用户接管（默认 `media.pauseOnTakeover=true`）、锁屏/安全桌面、helper 崩溃。停止顺序：停止送帧→销毁 capture item/encoder→释放 GPU 资源→隐藏指示器；释放失败记录诊断但不假装成功。
5. 音频（阶段 6，可选，不阻塞视频）：WASAPI 麦克风/系统回环（loopback）→ Opus 编码 → 独立音频轨 + 元数据；设备选择、静音、权限/隐私指示、错误（设备被拔/被占用）与视频相同生命周期；默认关闭；不落盘、不做语音识别。

> **2026-12-20 追加（H-11 共享图片缓冲的历史默认值与生命周期，仅静态/单测）**：§2.6 所述长期 FrameRingBuffer 是编码视频环形缓冲；H-11 历史帧复用现有内存 `ImageBuffer`（非视频编码环形缓冲，不落盘、不录制/回放/DVR）。默认值更新为 `DefaultBufferMinFps=5`、`DefaultMaxBufferImages=160`、`DefaultMaxBufferBytes=16 MiB`、`DefaultMaxFrameAgeMs=35000`、`DefaultHistoryWindowMs=30000`、`MinHistoryWindowMs=100`、`MaxHistoryWindowMs=30000`、`DefaultWindowFrames=8`、`MaxWindowFrames=16`；`buffer.historyWindowMs` 允许 0（关闭窗口查询，返回 `history_disabled`，`latest`/`last_n` 仍可用）或 100..30000（默认 30000）。30 秒是保留目标，受 16 MiB/160 帧/35s 帧龄先到淘汰约束，高 FPS/高质量/大分辨率下会提前降级（`history_shorter_than_requested`）。v0.2 `images.pull kind:"window"` 以最新缓冲帧 `CapturedAtUs` 为基准闭区间取帧（`windowMs`/`endMs`/`maxFrames`，升序去重，`maxFrames`/`maxBytes` 保留最新帧），响应顶层携带 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`（降级原因并入 limitations；`GeometryRevision` 低于当前几何版本时 `staleGeometry=true`+`history_stale_geometry`；非 window 响应不含）。window 全帧可装入 64KiB 时 direct base64，否则走单个最新 session-local chunked 资源（多帧 manifest、16KiB 块、≤16 帧/≤4096 块、TTL **60s**，新 pull 替换旧资源）。生命周期：`media.start`、`media.configure` 重建、确认恢复、`pauseCaptureForConfirm`、媒体丢失/降级、overlay fail-closed 保护门控、`media.stop`/session 结束清空缓冲与资源；**`control.pause` 不清空底层媒体但清空 v2 图片缓冲与 chunk 资源且不递增 `geometryRevision`**；paused/suppressed/degraded 期间抑制 helper image-tap 摄取。v0.2 `media.state` 顶层新增 `historyWindowMs`，`media.configure` requested/effective/defaults/stats 与 `images.pull` stats 包含历史计数（`historyPulls`/`historyFramesReturned`/`historyBytesReturned`/`historyDegradedPulls`/`historyTruncatedPulls`）。历史帧只作视觉上下文，不得用于动作校验/坐标映射；无真实 WGC ≥30s/真实模型 window E2E。详见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md) 与 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。

---

## 3. 修改方案

### 新增文件/目录

- `apps/OpenComputerUseNativeWindows/src/media/capture_wgc.*`、`capture_dxgi.*`、`frame_composer.*`、`mf_encoder.*`、`sample_queue.*`、`media_session.*`：helper 采集编码实现；具体目录名随 `08` 的工程骨架落地。
- `apps/OpenComputerUseWindows/internal/media/controller.go`、`webrtc_publisher.go`、`ring_buffer.go`、`adaptive.go`、`metadata.go`：Go 侧状态、RTP 打包、buffer/ABR、元数据事件。
- `apps/OpenComputerUseWindows/internal/capabilities/media.go`：WGC/编码器/旧系统探测与限制原因码。
- `scripts/tests/windows-realtime-media.*`（PowerShell/Go 混合）与 `scripts/tests/realtime/media-*.mjs`：像素排除、范围/DPI/多屏、持续出帧、环形缓冲与不落盘断言。

### 分步落地

1. **阶段 2a（spike + 采集骨架）**：helper 仅实现 `capture.start` 单显示器 WGC 抓帧到内存，不编码；写 `media.state` 与诊断样本；验证 Windows 10 2004+/11 x64/arm64、多显示器、混合 DPI、窗口最小化、锁屏中断。同步完成 ADR-002 的 helper 构建链。
2. **阶段 2b（编码 + IPC + Go 发包）**：接 Media Foundation H.264（硬编+软回退）、media pipe 样本帧、Go `MediaController` 与 Pion 视频轨；实现 `frameId/rtpTimestamp` 元数据、IDR 请求、环形缓冲与最新帧读取。用本地测试客户端验证“动作执行中持续出帧”；抓包确认无 STUN/TURN 外部流量。
3. **阶段 2c（范围与排除）**：`window`/`monitor`/`desktop`、多屏合成、`WDA_EXCLUDEFROMCAPTURE` 像素回归、系统光标开关、隐私指示器、采集授权接线（`06` 提供接口，先可用本地测试面板）。
4. **阶段 2d（自适应与降级）**：ABR、队列丢弃、编码器热切换/重建、错误原因码、受限表面诊断；把测得基线写入 `10`。
5. **阶段 6**：WASAPI/Opus 可选音频轨道与设备协商；不在前面阶段抢占关键路径。

### 对现有代码的影响

- `internal/automation` 的 `PrintWindow` 快照保持原样，作为低权限/旧系统/按需 grounding 路径；媒体管线不替换 `get_app_state` 图片返回格式。
- `main.go` 的 `get_app_state` 不直接调用媒体管线；需要最新帧时经 `MediaController` 的只读接口取帧，不复用 PowerShell bridge。
- npm/打包脚本需要把 `ocu-native-helper.exe` 与主程序一并分发（见 `08`/`10`），而不是把 helper 塞进 Go 二进制临时目录。

---

## 4. 验收与风险

**必须验证**

- 动作/UIA 慢调用、确认等待、覆盖层动画期间，视频帧持续输出（无停顿超过约定阈值）；取消/接管时采集停止与指示器状态正确。
- 采集范围：单屏、窗口、整虚拟桌面、负坐标、多显示器混合 DPI、显示器插拔/分辨率变化；坐标元数据与快照几何一致。
- 覆盖层像素排除：在 WGC 和启用的每个后端上，用户可见但模型帧不可见；高对比色块/标注/确认面板逐像素检查。
- 失败语义：最小化窗口、锁屏、UAC 安全桌面、无交互会话、DRM/黑屏、编码器缺失、GPU 设备丢失均产生明确状态/错误，不返回伪造画面。
- 生命周期/隐私：未授权/未 `media.start` 不采集；默认无媒体文件写入（用文件系统监视/临时目录断言）；退出/hleper 崩溃后无残留采集与指示器。

**风险与 spike 门槛**

- WGC/DXGI 在 Windows 10 2004+ 的覆盖层排除、HDR、混合 DPI、GPU 切换行为需实机验证；不达标的后端标 `unavailable`，不要用 CPU 截屏冒充低延迟连续媒体。
- Pion H.264 RTP 互通与拥塞/反馈能力是 ADR-001 的关键路径；如视频质量/延迟不达门槛，替换 WebRTC adapter，不改变采样/IPC 契约。
- 100% 绝对延迟数字不作承诺；先按 `10` 建本机基线，再设回归阈值（同一硬件/构建比较）。
