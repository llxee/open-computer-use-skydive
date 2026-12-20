## [2026-12-20 23:45] | Task: 实现 H-11 历史显示器帧（有界内存历史与 `window` 时间窗请求）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `deepseek-v4.1-flash`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求：LLM 可能请求比上一帧/当前帧更早的屏幕帧；runtime 应保留有界内存历史（默认 30 秒），使模型可以请求非当前显示器帧。复用既有 H-8 显示器帧（Image Tap）/`images.pull` 路径，不新增录制、回放、DVR 或磁盘持久化，不改变 v0.1/legacy 行为；历史帧只作视觉上下文，绝不能用于动作目标校验或坐标换算。（压缩/脱敏摘要）

### 🛠 Changes Overview
**Scope:** `apps/OpenComputerUseWindows/internal/{rtmedia,rtproto,agentbackend,agentopenai,runtimeadapters,runtimecmd}`；文档 `docs/design-docs/skydive-realtime/`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/`、`scripts/tests/skydive/README.md`。未改 `runtime.ps1`、`clients/electron` 源码、v0.1 冻结协议或旧路径；未新增 dist 构建物或 E2E 脚本。

**Key Actions:**
- **`rtmedia`（有界历史缓冲与默认值）**：默认值更新为 `DefaultBufferMinFps=5`、`DefaultMaxBufferImages=160`（原 8）、`DefaultMaxBufferBytes=16 MiB`、`DefaultMaxFrameAgeMs=35000`（原 2000），新增 `DefaultHistoryWindowMs=30000`/`MinHistoryWindowMs=100`/`MaxHistoryWindowMs=30000`/`DefaultWindowFrames=8`/`MaxWindowFrames=16`。`BufferConfig` 新增 `historyWindowMs`（允许 `0` 关闭，否则 100..30000，默认 30000）。`ImageBuffer.Window(windowMs, endMs, maxFrames)` 按最新缓冲帧 `CapturedAtUs` 为时间基准，闭区间选择 `[newestCaptured - effectiveLookbackMs, newestCaptured - endMs]`，`effectiveLookbackMs = min(windowMs, 配置 historyWindowMs 若 >0)`；按 `CapturedAtUs` 升序、再按 `FrameId` 排序并去重；`maxFrames` 超限保留最新帧并置 `truncated=true` + `frames_omitted_for_max_frames`；`availableWindowMs = min(requested windowMs, 配置 historyWindowMs, 当前保留跨度)`；降级原因含 `history_disabled`、`history_empty`、`no_frames_in_window`、`history_shorter_than_requested`、`frames_omitted_for_max_frames`，以及防御性直接缓冲调用的 `invalid_window_request`。`TurnController.Pull` 为 window 增加 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`；`maxBytes` 裁剪保留最新帧并追加 `frames_omitted_for_max_bytes`。`BufferStats` 新增 `historyWindowMs`、`historyPulls`、`historyFramesReturned`、`historyBytesReturned`、`historyDegradedPulls`、`historyTruncatedPulls`（保留既有累计计数语义）。
- **`rtproto`（v0.2 additive 契约）**：`ImagePullParams` 新增闭合字段 `windowMs`/`endMs`/`maxFrames`（未知/重复字段仍拒绝；latest/lastN/since 携带 window 字段、window 携带 count/sinceFrameId/max 或混用字段均拒绝；window 的 `windowMs` 省略/0 归一为 30000，`maxFrames` 省略/0 归一为 8，范围与 `endMs < windowMs` 校验）。`MediaConfigureBufferParams` 新增 `historyWindowMs`，`media.configure` 的 `requested`/`effective`/`defaults`/`stats` 包含该字段。`media.images.pull.kinds` 增加 `"window"`；新增 `media.images.pull.window` 能力对象（`status:"available"`、`timeBasis:"newest_buffered_frame_captured_at"`、默认/最小/最大窗口、默认/最大帧数、`endOffsetSupported`、`memoryOnly`、`notForActionValidation` 与完整 `degradedReasons` 列表，顺序以 `version.go` 为准：`history_shorter_than_requested`、`history_disabled`、`history_empty`、`no_frames_in_window`、`frames_omitted_for_max_frames`、`frames_omitted_for_max_bytes`、`frames_omitted_for_control_budget`、`history_stale_geometry`、`invalid_window_request`）；`media.config.buffer.historyWindowMs` 公布 min0/max30000/default30000。v0.1 不变。
- **`agentbackend`/`agentopenai`（模型工具契约）**：`request_images` schema `kind` 枚举扩展为 `latest`/`last_n`/`window`，新增 `windowMs`（100..30000，默认 30000）、`endMs`（min 0，默认 0，必须 < windowMs）、`maxFrames`（1..16，默认 8）；`count` 仍仅用于 `last_n` 且上限 8 不变。provider 解析器对 window 将省略/0 的 `windowMs`/`maxFrames` 归一为默认，并把混用字段交给 backend 拒绝。backend `DefaultMaxImagesPerRequest` 8→16；`validateImageRequest` 拒绝 latest/last_n 携带 window 字段以及 window 携带 count；校验 window 范围、`endMs < windowMs`、`maxFrames <=` 限制。`ImageRef` 新增 `capturedAtUs`、`staleGeometry`、`historyDegraded`、`historyDegradedReasons`、`windowRequestedMs`、`windowAvailableMs`；`ContextImages` 仅在字段存在时渲染这些附加元数据（不渲染字节）；系统提示规则 8 更新：说明 window 语义、历史帧仅视觉上下文、不得用于动作目标/坐标校验、如实报告空/降级/staleGeometry、不无限重试。
- **`runtimeadapters`（窗口参数映射与响应元数据）**：`DefaultMaxImageFrames` 8→16；映射 window 参数/默认值并拒绝非法组合，后端拒绝直接传递；解析响应并将 window 顶层元数据传播到 direct/inline-chunked/resource-chunked 返回的每个 `ImageRef`；从帧元数据填充 `CapturedAtUs`；resource manifest 支持多帧条目（`img_0`…），逐帧读取块并按严格 decoder 组装，拒绝混用 frames/resource 或 chunks/resource。
- **`runtimecmd`（历史缓冲、窗口响应、多帧 chunked 资源与生命周期）**：`media.configure` 更新缓冲配置（含 `historyWindowMs` 重建/生效语义）；v0.2 `images.pull` 新增 `kind:"window"` 响应顶层 `requestedWindowMs`、`endMs`、`availableWindowMs`、`oldestCapturedAtUs`、`newestCapturedAtUs`、`degraded`、`degradedReasons`、`staleGeometry`（空/direct/chunked/失败分支均携带；`oldest/newestCapturedAtUs` 描述裁剪后实际返回帧，空为 0）；任意返回帧 `GeometryRevision < 当前 geometryRevision` 时置 `staleGeometry=true` 并追加 `history_stale_geometry`；降级原因同时并入 `limitations`；非 window 响应不包含任何 window 字段。window 响应优先 direct base64；若全部帧超出 64KiB 控制预算，则安装单个最新 session-local `rtImageResource`，manifest 每帧一条（`img_0`…），descriptor 的 `chunkCount`/`totalBytes` 为各帧之和，`chunkSizeBytes=16384`，TTL **60s**（原 30s），最多 16 帧/≤4096 块；planning 失败时回退丢弃最旧帧并标 `frames_omitted_for_control_budget`。`media.state` v0.2 顶层新增 `historyWindowMs`；`images.pull`/`media.configure` 的 `stats` 可见新增计数。生命周期：内存-only；`media.start`、configure 重建、确认恢复、`pauseCaptureForConfirm`、媒体丢失/降级、overlay fail-closed 保护门控、`media.stop`/session 结束清理缓冲与资源；**新增 `control.pause` 清空 v2 图片缓冲与 chunk 资源但不递增 `geometryRevision`**；paused/suppressed/degraded 时抑制 helper image-tap 摄取。`historyWindowMs=0` 时窗口查询返回 `history_disabled`/空，latest/last_n 仍可用。
- **测试**：新增 `rtmedia/window_test.go`、`rtproto/rtproto_test.go` 扩展、`agentbackend/image_window_test.go`、`agentopenai/image_window_test.go`、`runtimeadapters/image_window_test.go`、`runtimecmd/rt_history_windows_test.go`，覆盖时间窗端点/排序去重/`maxFrames`/`maxBytes` 截断、配置与统计、closed schema 与能力、工具 schema 与解析、拒绝混用字段、adapter 多帧 chunk 资源拉取与元数据传播、`control.pause` 清空窗口与资源且不递增几何版本、空缓冲降级、非 window 响应不含 window 字段、v0.1 不变。
- **文档**：新建本 history；为 H-11 需求文档、优先级表、下一阶段基线、02/01/07/06/05、`README.md`、`ARCHITECTURE.md`、执行计划、测试 README 与 22 号全双工草案添加 2026-12-20 追加，明确静态/单测状态与限制；冻结的 `13-protocol-v0.1.md` 与既有 histories 未改。

### 🧠 Design Intent (Why)
- 时间窗以**最新缓冲帧的 `CapturedAtUs`** 而不是墙钟为基准，避免采集暂停/停顿时窗口漂移；只返回实际保留的帧并诚实降级，不伪造 30 秒完整历史。
- 默认历史窗口 30 秒是**保留目标**，不是按字节保证：受 16 MiB、160 帧、35s 帧龄上限约束，高 FPS/高质量/大分辨率下会提前淘汰并如实报告可用窗口与原因。
- 复用单一最新 session-local chunked 资源承载多帧 `window` manifest（每帧一条 transfer），TTL 提升到 60 秒以覆盖 ≤16 帧/≤4096 块的顺序拉取；不做多资源环/并行传输/记录产品。
- 历史帧与实时帧共享同一采集、授权、指示器与自有 overlay 排除路径；历史仅作视觉上下文，动作仍以最新 `observe` 的 `snapshotId`/几何版本为准。
- 旧 v0.1/legacy 与非 window 请求形状保持不变；新字段全部 additive。

### 🔒 隐私、安全与生命周期
- **内存-only**：不落盘、不录制、不回放、不做 DVR/导出，不跨 session；仅用户配置的模型提供方在显式取图请求下获得所选历史帧。
- **同一授权范围**：沿用 `CaptureGrant`/采集指示器/受保护目标确认；`historyWindowMs=0` 可关闭窗口查询；采集暂停、受保护确认、`media.stop`、session 结束、overlay fail-closed 降级时清空。
- **`control.pause`**：清空 v2 图片缓冲与 chunk 资源，防止暂停后取回暂停前画面；不递增 `geometryRevision`（不改变既有几何语义）。
- **历史帧非动作依据**：不用于目标定位、坐标换算、动作校验或安全授权；`staleGeometry=true` 明确标注任何低于当前几何版本的返回帧。
- **指标/日志**：仅计数、时间戳、窗口与字节、降级原因；不记录帧字节、图像内容、窗口标题或提示词。

### 🧪 验证证据（最终工作树）
- `gofmt -l`（本轮触及的 Go 文件）→ clean（exit 0）
- `go vet ./...` → exit 0
- `go build ./...` → exit 0
- `go test ./internal/... -count=1 -timeout 240s` → exit 0（关键包：`agentbackend` 2.427s、`agentopenai` 1.252s、`rtmedia` 0.289s、`rtproto` 0.059s、`runtimeadapters` 2.100s、`runtimecmd` 1.966s；`helperipc`/`input`/`localstate`/`overlay`/`rtcore` 等亦通过）
- 旧路径 `go test . -run TestLegacyMCP -count=1 -timeout 240s` → exit 0（`ok ... 0.192s`）
- `node --check clients/electron/src/main.js` → exit 0（Node 源码未改）
- `node --test scripts/node-repl/*.test.mjs` → 111 tests / 111 pass / 0 fail（Node 源码未改）
- `git diff --check` → exit 0；新增文档 diff 已扫描，无绝对机器路径、API key 或密钥。
- **本轮未运行任何真实桌面/WGC/Electron/真实模型 E2E，未接管电脑**；`runtime.ps1` 无改动，无需重建 dist，无新 E2E 脚本。

### ⚠️ 已知限制
- 仅静态/单元验证：**无真实 WGC ≥30s 历史 E2E、无真实模型 window E2E、无历史帧 overlay 像素采样**。
- 30 秒是保留目标，受 16 MiB / 160 帧 / 35s 帧龄上限约束，高 FPS/高质量/大分辨率下实际窗口更短并降级。
- 仍为单 session-local chunked 资源，新 `images.pull` 会替换旧资源；无多资源环/并行传输；无 since-last-pull 游标。
- 返回 0 帧时：原始协议/运行时响应包含 `degradedReasons`，但 adapter 返回空 refs，backend 保持既有空结果语义（不追加 `ContextImages`/空结果项），模型不会单独看到原因码；空窗口验证仅在 Go 单测层。
- 历史帧可能包含已关闭/已消失的敏感画面；沿用既有采集授权、指示器、受保护目标确认与清理策略，不新增 OCR/明文提取。
- 相关文档已同步 H-11 状态；冻结的 `docs/design-docs/skydive-realtime/13-protocol-v0.1.md` 与既有 histories 未修改。

### 📁 Files Modified
- `apps/OpenComputerUseWindows/internal/rtmedia/{buffer.go,buffer_test.go,config.go,config_test.go,helpers_test.go,turn.go,turn_test.go}`；新增 `apps/OpenComputerUseWindows/internal/rtmedia/window_test.go`
- `apps/OpenComputerUseWindows/internal/rtproto/{image_pull.go,media_configure.go,rtproto_test.go,version.go}`
- `apps/OpenComputerUseWindows/internal/agentbackend/{backend.go,runtime.go}`；新增 `apps/OpenComputerUseWindows/internal/agentbackend/image_window_test.go`
- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`；新增 `apps/OpenComputerUseWindows/internal/agentopenai/image_window_test.go`
- `apps/OpenComputerUseWindows/internal/runtimeadapters/{image_pull.go,runtime_adapter.go}`；新增 `apps/OpenComputerUseWindows/internal/runtimeadapters/image_window_test.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/{rt_media_windows.go,rt_session_windows.go,rt_v2_windows.go}`；新增 `apps/OpenComputerUseWindows/internal/runtimecmd/rt_history_windows_test.go`
- 文档：`docs/design-docs/skydive-realtime/{21-historical-display-frames-requirements.md,14-requirements-priorities.md,15-next-phase-requirements-baseline.md,18-display-capture-requirements.md,02-media-pipeline.md,01-session-core-and-protocol.md,07-state-and-observability.md,06-safety-and-consent.md,05-overlay-and-annotations.md,README.md,22-full-duplex-video-modality.md}`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md`、本 history。
