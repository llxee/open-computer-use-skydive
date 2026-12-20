## [2026-12-20 23:55] | Task: 补齐 H-11 零帧窗口降级元数据回传模型（仅文本元数据行）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `deepseek-v4.1-flash`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求：收敛 H-11 历史显示器帧的已知限制——当 `kind:"window"` 请求返回 0 帧时，原始 v0.2 响应携带 `degradedReasons`，但 adapter 返回空 refs、backend 不追加上下文，模型无法单独看到降级原因。需要在不伪造帧、不改变 latest/last_n/since/legacy 语义、不引入动作/授权语义的前提下，把零帧窗口的有界降级元数据以文本形式回传给模型，并如实说明仅文本元数据、无逐原因遥测/重试守卫等剩余限制。（压缩/脱敏摘要，基于未提交工作树代码）

### 🛠 Changes Overview
**Scope:** `apps/OpenComputerUseWindows/internal/{agentbackend,agentopenai,runtimeadapters,rtproto}`；文档 `docs/histories/2026-12/`、`docs/design-docs/skydive-realtime/`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md`。未改 `runtimecmd`、`runtime.ps1`、Electron 源码、v0.1 冻结协议或旧路径；未新增 E2E 脚本或 dist 构建物。

**Key Actions:**
- **`agentbackend/runtime.go`（optional additive 能力）**：新增可选接口 `ImageResultRuntime{RequestImagesResult(ctx, req) (ImageResult, error)}`（不替代 `ObservationRuntime.RequestImages`，未实现该接口的 adapter 继续回退旧路径）；新增 `ImageResult{Images []ImageRef, Meta *ImagePullMeta}` 与有界 `ImagePullMeta`（`Kind`、`RequestedWindowMs`、`EndMs`、`AvailableWindowMs`、`OldestCapturedAtUs`、`NewestCapturedAtUs`、`Truncated`、`Degraded`、`DegradedReasons`、`StaleGeometry`）。
- **`agentbackend/provider.go`**：`ContextItem` 新增 `ImageMeta *ImagePullMeta`（`json:"-"`），仅作模型上下文，不进入状态事件/日志/序列化输出。
- **`agentbackend/backend.go`**：图像执行优先使用可选 `ImageResultRuntime`，否则回退既有 `RequestImages`；图像用量/会计仍按实际帧数（`ImagesReceived` 不因元数据增加）；仅当 `requested` 为空、请求为 `ImageWindow` 且 `Meta` 标记 `Degraded` 或带 `DegradedReasons` 时，追加一个 `Images` 为空切片、带防御性深拷贝 `ImageMeta`（含 reasons 切片拷贝）的 `ContextImages` 上下文项；`latest`/`last_n`/`since`/legacy/非降级空窗口不追加任何空结果项；不伪造帧、不改变动作/受保护确认语义。
- **`runtimeadapters/image_pull.go`**：实现 `RequestImagesResult`；`RequestImages` 委托 `RequestImagesResult(...).Images` 且返回值不变；direct/inline-chunked/resource-chunked 三类 window 响应（含零帧）都由 `imagePullMetaFor` 生成响应级元数据，非 window 请求 `Meta=nil`；`requestedWindowMs`/`endMs` 缺省时回退请求参数；`degradedReasons` 经 `sanitizeDegradedReasons` 归一：`lowercase+trim`、仅 `[a-z0-9_]`、每条 1..64 字节、最多 16 条、按首次出现顺序去重，空/超长/非法 token 丢弃；per-ref 非空帧元数据传播保持不变。
- **`agentopenai/provider.go`**：空 `ContextImages` 且 `ImageMeta != nil` 时渲染单行确定性有界文本：`images: [] <kind> requestedWindowMs=... endMs=... availableWindowMs=... degraded=...`，按需追加 `oldestCapturedAtUs`/`newestCapturedAtUs`（非 0）、`truncated=true`、`staleGeometry=true`、`degradedReasons=...`（渲染前再次用同规则防御性限界）；不生成 `image_url`/伪造图片；`ImageMeta==nil` 保持旧通用行 `images: [] (runtime returned no frames or reported a capture limitation)`；`request_images` 工具描述与系统提示规则 8 补充：零帧窗口的 `degradedReasons` 必须如实报告、仅作视觉历史上下文、不得作为屏幕内容证据或用于动作目标/坐标校验、不要无限重试。
- **`rtproto/version.go`（additive 能力）**：`media.images.pull.window` 新增 `zeroFrameDegradedMetadata: true`，保留 H-11 既有 `status`/`timeBasis`/默认与范围/`endOffsetSupported`/`memoryOnly`/`notForActionValidation`/`degradedReasons` 全部键；`rtproto` 能力测试同步断言该布尔键。
- **测试**：`agentbackend/image_window_test.go` 新增零帧降级窗口元数据上下文（含 reasons 深拷贝防后续变更）、空结果不追加（latest/非降级空 window）、非空 window 结果不变且不带 `ImageMeta`；`agentopenai/image_window_test.go` 新增零帧元数据文本行（含各可选字段与 reasons 限界）、`ImageMeta=nil` 旧行为、工具描述/规则 8 指引；`runtimeadapters/image_window_test.go` 新增 direct/manifest/resource 零帧 window 元数据、请求窗口回退、非 window 空结果 `Meta=nil`、`sanitizeDegradedReasons` 规则；`rtproto/rtproto_test.go` 断言 `zeroFrameDegradedMetadata:true`。
- **文档**：新建本 history；为 H-11 需求文档（21）、优先级表（14）、下一阶段基线（15）、设计总览 README、`01` 协议状态、`scripts/tests/skydive/README.md`、执行计划与 `docs/ARCHITECTURE.md` 追加 2026-12-20 补丁说明；未改写既有历史条目，未改冻结的 `13-protocol-v0.1.md`。

### 🧠 Design Intent (Why)
- 零帧窗口本身不是错误，而是历史不足/禁用/窗口内无帧等真实状态；把原始协议中已有的有界 `degradedReasons` 回传为**纯文本元数据行**，让模型能诚实解释“为什么没看到历史帧”，而不靠空 `images: []` 猜测。
- 用可选 `ImageResultRuntime` 与 `Meta=nil` 保持兼容：不实现新接口或未转发 `RequestImagesResult` 的 wrapper adapter 自动回退旧空结果行为；非 window、非降级空结果与 v0.1/legacy 形状不变。
- 不伪造 `ImageRef`/图片 part，不增加 `ImagesReceived`，不引入新动作或授权语义；元数据仅为视觉历史上下文，仍不得用于动作目标/坐标校验。
- `degradedReasons` 来自 runtime/adapter 边界，按大小写归一、字符合集、长度/数量上限与去重处理后再进入模型上下文，避免无界 prompt 扩张或注入任意文本。

### 🔒 隐私、安全与边界
- `ImageMeta` 仅含窗口毫秒、时间戳、布尔降级标志与受限原因 token；不含帧字节、图像内容、窗口标题、提示词或机器路径。
- `ContextItem.ImageMeta` 为 `json:"-"`，不写入状态卡/事件/日志；不新增远程遥测或逐原因计数。
- 不改变采集授权、指示器、受保护目标确认、`control.pause`/媒体生命周期清理或内存-only 历史策略；不新增录制/回放/DVR/落盘。

### 🧪 验证证据（本轮泳道，静态/单测）
- `gofmt -l`（本轮触及的 Go 文件）→ clean（exit 0）
- `go vet ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters ./internal/rtproto` → exit 0
- `go test ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters ./internal/rtproto -count=1 -timeout 240s` → 全部 ok
- `git diff --check` → exit 0
- **本轮未运行任何真实桌面/WGC/Electron/真实模型 E2E，未接管电脑**；`runtime.ps1` 无改动，无新 E2E 脚本/dist 重建。
- H-11 全量 `go test ./internal/...`、legacy `TestLegacyMCP` 与 Node 回归将由最终收口在 H-10/H-9 泳道稳定后统一重跑；本泳道仅报告上述静态/单测结果。

### ⚠️ 已知限制（诚实说明）
- **仅静态/单元验证**：无真实 WGC ≥30s 历史 E2E、无真实模型零帧 window/降级原因理解 E2E，不宣称真实设备或真实模型验收通过。
- **仅文本元数据行**：模型只看到单行 `images: [] ... degradedReasons=...` 文本；不生成图片/占位图片，不改变 `ImageRef` 逐帧元数据渲染；不保证真实模型一定遵守指引。
- **无逐原因计数器/遥测**：不新增 per-reason 计数、状态卡/diagnostics 展示、直方图或远程上报；`degradedReasons` 仅进入模型上下文。
- **重复相同空窗口重试守卫仍推迟**：本轮未新增“重复相同空 window 请求”去重/硬性重试限制；仅依赖既有循环保护与 prompt 规则 8 要求“不无限重试”，后续可单独评估。
- **可选接口兼容边界**：包装/自定义 adapter 若实现 `ImageResultRuntime` 但内部未转发 `RequestImagesResult`，会回退旧无元数据行为；只实现旧 `RequestImages` 的 adapter 仍返回旧语义（不追加空上下文项）。
- **原因 token 受限**：`degradedReasons` 每 token 仅 `[a-z0-9_]`、1..64 字节、最多 16 条、去重且保持首次出现顺序；非法/超长/空值会被丢弃，模型看到的原因码是清洗后的子集。
- 30 秒历史仍是保留目标（受 16 MiB/160 帧/35s 帧龄约束）；仍为单最新 session-local chunked 资源（60s TTL，新 pull 替换旧资源），无多资源环/并行传输/since-last-pull 游标；`historyWindowMs=0`、`control.pause` 清空等 H-11 边界不变。
- 本文档同步了列入本泳道的 H-11 文档；其他文档中较早的历史限制描述保留为历史记录，以本 history 与对应 2026-12-20 追加为准。

### 📁 Files Modified
- 代码（未提交工作树）：`apps/OpenComputerUseWindows/internal/agentbackend/{runtime.go,provider.go,backend.go,image_window_test.go}`、`apps/OpenComputerUseWindows/internal/agentopenai/{provider.go,image_window_test.go}`、`apps/OpenComputerUseWindows/internal/runtimeadapters/{image_pull.go,image_window_test.go}`、`apps/OpenComputerUseWindows/internal/rtproto/{version.go,rtproto_test.go}`
- 文档：本 history；`docs/design-docs/skydive-realtime/{21-historical-display-frames-requirements.md,14-requirements-priorities.md,15-next-phase-requirements-baseline.md,README.md,01-session-core-and-protocol.md}`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md`
- 前序 H-11 记录：[`20261220-2345-skydive-h11-historical-display-frames.md`](20261220-2345-skydive-h11-historical-display-frames.md)
