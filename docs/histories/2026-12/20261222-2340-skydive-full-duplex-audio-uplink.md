## [2026-12-22 23:40] | Task: 全双工相关库层代码完成（realtimelink 音频协议转发 + mosslive/gemini 音频编解码 + uplink 包；不做真实测试）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户指示：“分两条路：1. 完成全双工相关代码，但是不进行真实测试 2. 完成半双工相关代码和真实测试”。本记录为 **Lane 1（全双工库层代码，仅单元测试）**；Lane 2 见 `20261222-2340-skydive-half-duplex-real-e2e.md`。

### 🛠 Changes Overview
**Scope:** 代码改动已存在于工作树（未暂存/未提交）：在 `internal/realtimelink` 既有 Phase 1/2 桥与适配器上补齐**库层**音频协议与视频上行队列/采样器；未改既有 `agentbackend`/`agentopenai`/`rtproto`/`runtimecmd`/`runtime.ps1` 语义；未改冻结 v0.1/v0.2 协议；未改 Electron/脚本；未新增依赖。**未做任何真实设备/桌面/Electron/runtime/网络 provider 测试，未用真实 API key，未调用真实 provider。**

**`internal/realtimelink/types.go` 追加：**
- 常量 `AudioFormatPCM16="pcm16"`、`AudioSampleRateInput16K=16000`、`AudioSampleRateOutput48K=48000`；类型 `RealtimeAudioFrame{Data,SampleRateHz,Channels,Format}`、`RealtimeAudioChunk{RunID,TurnID,ChunkID,SampleRateHz,Channels,Format,DurationMs,Data}`、`RealtimeAudioStop{RunID,TurnID,Reason}`；可选接口 `AudioFrameSender{SendAudioFrame}`、`AudioChunkSource{AudioChunks}`、`AudioStopSource{AudioStops}`、`AudioPlaybackReporter{ReportPlaybackChunk,ReportPlaybackCompleted,ReportPlaybackStopped}`。

**`internal/realtimelink/bridge.go`：**
- `NewBridge` 音频校验改为基于能力：仅当 provider 能力声明 `AudioInput && AudioOutput` 时才允许 `Session.Audio.Enabled`，否则 `ErrInvalidConfig`（未声明音频的既有假 provider 仍被拒绝）。
- 新增转发方法 `SendVideoFrame`、`SetVideoEnabled`、`SendAudioFrame`、`AudioChunks`、`AudioStops`、`ReportPlaybackChunk`、`ReportPlaybackCompleted`、`ReportPlaybackStopped`（活跃状态检查、可选接口断言；错误码 `realtime/video_unavailable`/`realtime/audio_unavailable`；记录发送/播放错误）。

**`internal/realtimelink/mosslive`：**
- `Provider.EnableAudio bool`（默认 false，保持既有 `degraded`/`audio_unavailable` 能力与测试）；为 true 时能力仍 `degraded`、reason `audio_pipeline_not_implemented`、`AudioInput/Output:true`、limitations 含 `audio_pipeline_not_implemented` 与 `real_provider_unverified`；`Open` 仅在 `EnableAudio` 时允许 `Audio.Enabled`；握手在视频或音频时发 `media.mode tagged-v1`，音频时发 `mic_state {enabled:true}`。
- 会话实现 `SendAudioFrame`（PCM16 16k 单声道 ≤64KiB；tagged-v1 下带 `0x00` 前缀；校验格式/采样率/声道/启用状态）；读循环把 `response.audio.context` 与随后的二进制消息配对为 48k 单声道 PCM16 `RealtimeAudioChunk`（有界通道 32，拷贝字节）；`response.audio.stop`/`response.interrupted` 发出 `RealtimeAudioStop`（有界 16）；`response.audio.done` 清理待配对 context；播放回执经 `playback.chunk.completed`、`playback.completed`、`playback.stopped {played_audio_ms, reason:"client_stopped"}`；读循环退出时关闭音频通道。

**`internal/realtimelink/gemini`：**
- `Provider.EnableAudio bool`；为 true 时能力 `degraded`、reason `audio_pipeline_not_implemented`、`AudioInput/Output:true`；`Open` 允许音频；启用音频的 `setup` 使用 `generationConfig.responseModalities:["AUDIO"]` + `inputAudioTranscription:{}` + `outputAudioTranscription:{}`。
- 会话实现 `SendAudioFrame` → `realtimeInput.audio` base64 `audio/pcm;rate=16000`（PCM16 16k 单声道 ≤64KiB）；读循环把 `modelTurn.parts[].inlineData` 的 `audio/*` base64 解码为 `RealtimeAudioChunk`（采样率从 mime `rate=` 解析，默认 24000）；`serverContent.interrupted` 发 `RealtimeAudioStop{Reason:"interrupted"}`；读循环退出关闭音频通道；不实现播放回执（BidiGenerateContent 无播放 ack）。

**新包 `internal/realtimelink/uplink`（`uplink.go`、`uplink_test.go`）：**
- `Uplink`：有界队列（默认 4，范围 1..32）、单发送 goroutine、非阻塞 `Push`、`MaxFPS` 限速、`RequireKeyFrame`（首个关键帧前及重新启用后丢弃非关键帧）、队列溢出丢最旧非关键帧（否则丢最旧）、脱敏 `Stats`（`Enqueued`/`Sent`/`DroppedQueue`/`DroppedRate`/`DroppedKeyFrame`/`SendErrors`/`BytesSent`/`LastErrorCode`）、`SetEnabled` 转发给可选 `VideoStreamController` 且禁用时清空队列、`Close` 幂等。
- `Sampler`：从 `rtmedia.ImageBuffer.Latest()` 以 1..30 FPS 有界采样 JPEG，按 `frameID` 去重，忽略非 JPEG/空帧，仅内存；`ImageSource` 接口。

### 测试与验证
- 新增/扩展单测：`bridge_test.go` `TestBridgeAudioCapabilityAndForwarding`；`mosslive_test.go` `TestMossLiveAudioProtocol`（能力、`media.mode`/`mic_state`、`0x00` PCM 帧、context+binary 48k chunk、stop、播放回执、`session.closed`）；`gemini_test.go` `TestGeminiAudioProtocol`（`setup` AUDIO/转写配置、`realtimeInput.audio` base64、inlineData 24k chunk、`interrupted` stop、关闭）；`uplink_test.go`（关键帧/队列丢弃/发送错误/限速/启用/关闭/校验、采样器限速/去重/格式）。
- 验证已运行并通过（实现泳道/Orchestrator）：`gofmt` clean；`go vet ./...` exit 0；`go build ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过（`realtimelink` 5.787s、`realtimelink/gemini` 5.660s、`realtimelink/mosslive` 5.709s、`realtimelink/uplink` 5.568s）；legacy `TestLegacyMCP` 通过（0.097s）；`go test -race` 未跑（CGO disabled）。
- **无真实设备/Electron/runtime/网络 provider 测试；无真实 API key；无真实 provider 调用；本 lane 无新依赖。**

### 残余限制
- 音频协议代码存在，但 **host WASAPI 采集/播放（阶段 6）、Electron 麦克风授权/指示器、runtime/host 实时接线、WGC H.264/`ImageBuffer` 到 host 的媒体上行 fan-out、Electron 实时会话 UI/停止入口、真实 provider 验证、MOSS 音频真机行为** 仍未实现/未验证。
- 能力保持 `degraded`/`not_configured`，不报 `available`；`EnableAudio` 默认 false 保持 `audio_unavailable`；MOSS 音频期望 PCM16 16k 单声道；Gemini 音频经 BidiGenerateContent（Duplex 1 仍为 Live Interactions，未实现）；`uplink` 库尚未接入 runtime/host。
- 既有半双工 `agentopenai`/`agentbackend` 默认路径与 v0.1/legacy 行为不变。

### Files
- 修改：`apps/OpenComputerUseWindows/internal/realtimelink/types.go`、`bridge.go`、`bridge_test.go`、`mosslive/provider.go`、`mosslive/session.go`、`mosslive/mosslive_test.go`、`gemini/provider.go`、`gemini/session.go`、`gemini/gemini_test.go`
- 新增：`apps/OpenComputerUseWindows/internal/realtimelink/uplink/uplink.go`、`uplink_test.go`
- 文档：`docs/design-docs/skydive-realtime/23-realtime-model-integration.md`、`14-requirements-priorities.md`、`15-next-phase-requirements-baseline.md`、`README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md` 追加 2026-12-22 23:40 记录；本 history。
