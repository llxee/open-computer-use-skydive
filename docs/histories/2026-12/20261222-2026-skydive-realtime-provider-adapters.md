## [2026-12-22 20:26] | Task: 实时 Provider 适配器 Phase 2 实现（internal/realtimelink/mosslive + gemini，仅本地假 WS 单测）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户在 Phase 1 核心实现后指示“你可以继续自行推进，但是不要进行实机测试”——继续推进 `docs/design-docs/skydive-realtime/23-realtime-model-integration.md` 的 Phase 2 provider 适配器，但不做任何真实设备/桌面/网络 provider 测试。

### 🛠 Changes Overview
**Scope:** 代码改动已存在于工作树（未暂存/未提交）：在既有 Phase 1 `internal/realtimelink` 之上新增两个 provider 适配器包与最小类型/能力扩展；未修改既有 `agentbackend`/`agentopenai`/`runtimecmd`/`runtime.ps1` 语义；未改冻结 v0.1/v0.2 schema；未改 Electron/测试脚本。**未进行真实设备/Electron/runtime/网络 provider 测试，未使用真实 API key，未调用任何真实 provider。**

**Dependency:**
- `apps/OpenComputerUseWindows/go.mod`：新增直接依赖 `github.com/coder/websocket v1.8.15`（`go` 指令保持 `1.24.0`）；`go.sum` 新增 2 行；其他依赖版本不变。

**`internal/realtimelink/types.go` 追加：**
- 有界错误类型 `Error{Code, Message}`（适配器脱敏错误码）；常量 `VideoCodecH264AnnexB="h264_annexb"`、`VideoCodecJPEG="jpeg"`、`SourceScreen="screen"`、`SourceCamera="camera"`；`RealtimeUsage.TotalMs`；`RealtimeVideoFrame{Source, Codec, Data, KeyFrame, CaptureSamples}`；可选接口 `VideoFrameSender{SendVideoFrame}` 与 `VideoStreamController{SetVideoEnabled}`（桥不强制要求）。

**新包 `internal/realtimelink/mosslive`（`provider.go`、`session.go`、`mosslive_test.go`）：**
- `Provider{Endpoint, HandshakeTimeout, CloseWait}`；默认端点 `wss://api.mosi.cn/v1/realtime`，默认模型 `moss-live-1.1`，`Name()="moss-live"`；能力 `degraded`/`audio_unavailable`/`ws`/`videoInput:true`（codecs `["h264_annexb"]`、maxFps 10）/`tools:true`/`asyncTools:true`/`delegation:false`/`maxSessionMinutes:60`，limitations `audio_unavailable`、`screen_upload_cloud`、`no_vp8_vp9_encoder`、`real_provider_unverified`。
- 握手顺序：带 `Authorization（Bearer 凭据）` 头（secret 不记录，传输错误脱敏）与 `?model=...` 拨号 → `attach_session`（`session_id:null`、`delegation:{type:"none"}`）→ 等 `session_attached`（拒绝非 `none` 委派）→ `session.update`（工具映射为 `{type:"function", name, description, parameters, execution_mode, read_only}` + instructions ≤16000 runes）→ 等 `session.updated` 且 `data.error` 为空 → 若请求视频：`media.mode binary_protocol:"tagged-v1"` + `media.configure video.stream{codecs:["h264"], fps?, bitrate_kbps?, max_long_side?}`（夹取）→ 等 `media.configured`（要求 error 为空且协商 codec `h264`）→ `video.state {source, enabled:true}`；握手超时默认 15s。
- 读循环：`response.function_call_arguments.done` 与 `response.done`（按 `call_id` 有界去重 256）→ `tool.call`；`conversation.item.created`（`function_call_output`）→ `response.create {response:{call_ids:[call_id]}}`；transcript done → `user.transcript`/`assistant.text`；`response.interrupted`；`error` → `realtime/moss_<code>`；`session.closed` usage 字段（total/audio/video/standby audio/standby audio+video/web_search）→ `usage` + `session.closed`；二进制消息忽略（音频属阶段 6）。
- 方法：`SendUserText` → `conversation.item.create`（role user，≤8000 runes）+ `response.create {response:{instructions:"Respond to the user's latest message."}}`；`SendToolResult` → `conversation.item.create` `function_call_output`；`CancelResponse` → `response.cancel`；实现 `TaskResultDeliverer`（`session.commentary.append`，completed/failed，内容 ≤2000 runes）；实现 `VideoFrameSender`（10 字节 `tagged-v1` 头：`0x06` screen/`0x05` camera、LE uint64 capture samples、flags keyframe bit0；启用后首帧非关键帧拒绝；单帧上限 4 MiB；仅整帧、不分片）；实现 `VideoStreamController`（`video.state`）；`Close` 发送 `session.close`，最多等待 5s 的 `session.closed` 回执后以 1000 关闭 WS，幂等。

**新包 `internal/realtimelink/gemini`（`provider.go`、`session.go`、`gemini_test.go`）：**
- `Provider{Endpoint, HandshakeTimeout, CloseWait}`；默认模型 `gemini-live-1`，默认端点 Gemini BidiGenerateContent WS，`Name()="gemini"`；能力 `degraded`/`audio_unavailable`/`ws`/`videoInput:true`（codecs `["jpeg"]`、maxFps 1）/`tools:true`/`asyncTools:true`/`delegation:false`，limitations `audio_unavailable`、`screen_upload_cloud`、`duplex_model_requires_live_interactions`、`real_provider_unverified`。
- 拨号使用文档化的 `?key=<secret>` 查询参数（错误脱敏，secret 不出现在错误中）；发送 `setup {model:"models/<model>", generationConfig.responseModalities:["TEXT"], systemInstruction.parts, tools.functionDeclarations}`；等待 `setupComplete`；发出 `session.ready`。
- 读循环：`serverContent` 输入/输出转写、`modelTurn.parts[].text`（忽略 inlineData/音频）、`interrupted`；`toolCall.functionCalls` → `tool.call`（原始 args JSON；pending 名称有界 256；readOnly 取工具规格）；`toolCallCancellation.ids` → `tool.cancel`；`usageMetadata` prompt/response tokens → `usage`；`goAway` → 错误 `realtime/gemini_goaway`；`error` → `realtime/gemini_<status>`；连接关闭 → 错误/`session.closed`。
- 方法：`SendUserText` → `realtimeInput.text`；`SendToolResult` → `toolResponse.functionResponses`（id/name/response，JSON 对象或包装）；`CancelResponse` → `clientContent.turnComplete:true`；`SendVideoFrame` → `realtimeInput.video` base64 JPEG（`mimeType:"image/jpeg"`，≤4 MiB）；`SetVideoEnabled` 本地门控；`Close` 以 1000 关闭 WS，幂等。
- **诚实边界**：`gemini-live-duplex-1` 由 Live Interactions API（`/v1beta/interactions/live`）提供而非 BidiGenerateContent；本适配器面向 BidiGenerateContent 模型（如 `gemini-live-1`/`gemini-4-live`），Live Interactions 适配器未实现。

**`internal/rtproto/version.go` additive 静态能力：**
- `extensions.realtime`：`status:"degraded"`、`reason:"not_configured"`、`transport:"ws"`、`providers:["moss-live","gemini"]`、`audioInput:false`、`audioOutput:false`、`videoInput:{status:"degraded", reason:"host_wiring_not_implemented", codecs:["h264_annexb","jpeg"], maxFps:10, streamingInput:true, duplex:false, memoryOnly:true, notForActionValidation:true}`、`tools:{delegate:true, status:true, stop:true, async:true, names:["ocu_run_task","ocu_get_status","ocu_stop"]}`、`maxSessionMinutes:60`、`limitations:["audio_unavailable","host_wiring_not_implemented","real_provider_unverified","screen_upload_cloud"]`；无 v0.1 变更，`rtproto_test.go` 断言。

### 测试与验证
- 适配器单测（本地 `httptest` + `coder/websocket` 假 WS 服务器，不触网）：`mosslive_test.go` 覆盖鉴权头/model 查询/工具映射/媒体协商/`video.state`、工具调用与 `response.done` 去重、工具结果 created → `response.create`、用户文本、取消、`interrupted`、视频 10 字节头/flags/关键帧要求、视频禁用、commentary 有界、错误码、usage/`session.closed`、`Close` 发送 `session.close` 并等待回执、配置拒绝（`session.update`/`media.configured`）、`Bridge`+MOSS 适配器+假 operator 端到端、错误/密钥泄漏与握手拒绝；`gemini_test.go` 覆盖 key 查询/setup 模型/模态/指令/声明、`setupComplete`、转写/文本/`interrupted`、工具调用/响应、用户文本、JPEG 视频、取消、`toolCallCancellation`、usage、`goAway`、错误、关闭、错误/密钥泄漏与 setup 拒绝。
- 已由 Orchestrator 运行并通过：`gofmt`（改动/新增 Go 文件）clean；`go vet ./...` exit 0；`go build ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过（`realtimelink` 1.018s、`realtimelink/gemini` 0.438s、`realtimelink/mosslive` 17.173s）；legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` 通过（0.663s）。
- `go test -race` 未运行（CGO disabled）。**未运行真实设备/Electron/runtime/真实 provider 网络测试；未使用真实 API key；无真实 provider 调用。**

### 残余限制
- **未实现**：媒体上行 fan-out（WGC H.264 第二消费者 / `ImageBuffer` JPEG 采样）；host CLI 接线（`cmd/skydive-agent-host` 未接入 `realtimelink`）；Electron 实时 UI/授权/指示器；音频阶段 6；真实 provider 网络 E2E/验证；Gemini Live Duplex 1 的 Live Interactions 适配器；Qwen/OpenAI/Doubao 适配器。
- MOSS 文本回复使用固定 `response.create.instructions`，需真实 provider 验证；MOSS 视频仅整帧不分片；单帧上限 4 MiB；Gemini 将 key 放在查询串是文档化做法但非最理想。
- 能力保持 `degraded`/`not_configured`，不报 `available`；`extensions.realtime` 为静态能力块，host runtime 尚未暴露实时会话状态。
- 既有 Phase 1 桥与半双工 `agentopenai` 默认路径不变；v0.1/旧路径零回归。

### Files
- 修改：`apps/OpenComputerUseWindows/go.mod`、`go.sum`、`internal/realtimelink/types.go`、`internal/rtproto/version.go`、`internal/rtproto/rtproto_test.go`
- 新增：`apps/OpenComputerUseWindows/internal/realtimelink/mosslive/{provider.go,session.go,mosslive_test.go}`、`apps/OpenComputerUseWindows/internal/realtimelink/gemini/{provider.go,session.go,gemini_test.go}`
- 文档：`docs/design-docs/skydive-realtime/23-realtime-model-integration.md`、`14-requirements-priorities.md`、`15-next-phase-requirements-baseline.md`、`README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md` 追加 2026-12-22 20:26 记录；本 history。
