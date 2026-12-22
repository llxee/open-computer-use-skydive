# 全双工音轨接线、半双工推送帧优化与日常启动器窗口修复

## 用户原始要求

> 请让这个NPM 一直保持，呃不动，除非我叫你主动去更新它。然后接下来你的代码，无论是编译出来的变化还是什么都不要，除非我让你更新，都不要更新这个 Skydive。
> 然后呢，你可以继续去做这个全双工，然后呃完整音轨输入。还有，呃，当前半双工的一些优化，你也可以做。
> 还有就是，请你还是优先使用子代理完成上面的这两个要求。呃，因为我在使用的时候，还是要向你问一些实现上的问题，或者。呃，要求你去查一些 bug 什么的。

随后报告：

> 呃我已经用 NPM 启动了这个 Skydive，但是。呃，并没有任何的 window 弹出来。

约束：不更新 npm 包/全局安装，不重建或覆盖 `dist/` 可执行文件，不提交密钥；并行子代理完成全双工 host、Electron 音轨 UI 与半双工优化；本轮只做源码与隔离单测/静态检查，不跑实机/桌面 E2E。

## 改动摘要

### 1. Go 交互式 host 实时前台 + 完整音轨协议

- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`
  - 移除 `--realtime-provider`/`--realtime-audio` 的“不支持”拒绝；`validateRealtimeFlags` 要求 `--realtime-provider moss-live|gemini` 与 `--interactive` 同时使用，`--realtime-audio` 必须配合 provider；非法组合 exit 2。
  - 文本 `--interactive` 与一次性 `--task` 路径保持不变；实时模式进入 `runInteractiveRealtimeMode`。
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/modes.go`
  - `stdinCommand` 增加 `pcmBase64`/`kind`/`runId`/`turnId`/`chunkId`/`playedAudioMs`；新增 `realtimeCapabilitiesLine`（文本模式 `CAPABILITIES` 不变）；`hostModeEnv` 增加 `fail` 回调。
- 新增 `apps/OpenComputerUseWindows/cmd/skydive-agent-host/modes_realtime.go`
  - 使用 `realtimelink.NewBackendTaskOperator` 将既有 `agentbackend` 作为后台 TaskOperator；实时凭据通过 `agentbackend.ModelConfig{...}.ResolveCredential(os.LookupEnv)` 解析（默认 env `OCU_REALTIME_API_KEY`，不打印/不落盘 key）。
  - 创建 `mosslive.Provider`/`gemini.Provider`（`EnableAudio` 跟随 `--realtime-audio`）与 `realtimelink.NewBridge`，`Start` 后输出 `CAPABILITIES <json>`（`textInput`/`audioInput`/`audioOutput`/`transport:"realtime"`/`provider`/`model`/`realtime:true`/`status`/`reason`）与 `EVENT ready`。
  - `OnEvent` 输出 `REALTIME_EVENT <json>`（仅 `kind`/`callId`/`name`/`text`/`errorCode`/`usage`/`mode`/`readOnly`，文本有界清洗，不含原始 Args）；后台 goroutine 将 `bridge.AudioChunks()`/`AudioStops()` 输出为 `AUDIO <json>`/`AUDIO_STOP <json>`。
  - stdin 支持 `task`/`text`（`bridge.SendUserText`，trim/非空/≤8000 runes）、`audio`（base64 解码 ≤64 KiB → `SendAudioFrame` 16 kHz 单声道 PCM16；音频未启用/不支持输出 `EVENT audio_rejected` 不崩溃）、`cancel`（`CancelResponse` + `operator.CancelTask`）、`playback`（`ReportPlaybackChunk/Completed/Stopped` 校验）、`quit`/EOF（`bridge.Close` + `operator.Close` + 音频 goroutine 等待 + 既有 cleanup）。
  - 新增 `modes_realtime_test.go`：flags 校验、默认模型、实时 CAPABILITIES、事件脱敏/字段/usage、AUDIO/AUDIO_STOP 行、音频/播放命令解析与上限、输出格式。

### 2. Electron 日常面板全双工音轨 I/O

- `clients/electron/src/daily/daily-model.mjs`
  - 新增严格 base64 编解码与有界校验（`bytesToBase64`/`decodeBase64Bytes`/`float32ToPcm16Base64`/`decodePcm16Base64ToFloat32`/`validateDailyVoicePcmBase64` 64 KiB、`validateDailyPlaybackPayload`）、`routeDailyInputMode` 与 `resolveDailyInputMode` 别名、`validateRealtimeEventPayload`/`validateAudioChunkPayload`/`validateAudioStopPayload`。
  - `parseHostLine` 解析 `REALTIME_EVENT`/`AUDIO`/`AUDIO_STOP`；格式错误只返回 `malformed` 不泄露原文。
- `clients/electron/src/daily/host-controller.mjs`
  - 转发 `realtime-event`/`audio`/`audio-stop`；实时能力模式 `submit()` 写 `{"type":"text",...}` 并保持 idle（文本模式仍 `task` 且 busy 等 `RESULT`）；能力到达 `realtime:true` 清除陈旧 busy；新增 `sendVoicePcm()`/`reportPlayback()`。
- `clients/electron/src/main.js`
  - 新增 IPC `skydive:daily:voice-start`/`voice-stop`/`voice-pcm`/`playback`，严格校验 sender frame 与 payload；`voice-start` 懒启动 host 并等待 `CAPABILITIES`（70s），仅 `audioInput === true` 时授予 `dailyVoicePermissionGranted`；`voice-pcm` 仅授权 + 能力为真时转发；`playback` 校验后转发。
  - 权限处理器从全拒绝改为仅允许：日常模式启用 + 显式 voice grant + 主窗口 renderer + 仅 audio 的 `media` 请求；其余全部拒绝；voice-stop/host-exit/窗口关闭/退出重置授权。
- `clients/electron/src/preload.cjs`
  - 新增 `startDailyVoice`/`stopDailyVoice`/`sendDailyVoicePcm`/`reportDailyPlayback`，preload 侧先校验 PCM/回执再 invoke。
- `clients/electron/src/renderer/index.html` / `renderer.js` / `styles.css`
  - 新增 `#daily-voice-toggle` 与 `#daily-voice-status`；能力为 `audioInput:true` 时启用并显示“当前模型支持音轨输入：直接发送麦克风音频”，否则禁用并提示“当前模型不支持音轨输入，已回退到输入框打字输入”。
  - 显式点击后才 `getUserMedia({audio:true})`；16 kHz `AudioContext` + 2048 帧 `ScriptProcessorNode`（不使用 AudioWorklet，满足 CSP `worker-src 'none'`）→ PCM16 LE 单声道 base64 → `sendDailyVoicePcm`；停止时释放轨道/节点/上下文并调用 `stopDailyVoice`。
  - 收到 `AUDIO` 后按 `sampleRateHz` 解码 PCM16、顺序调度 `AudioBufferSourceNode` 播放并上报 chunk 播放回执；`AUDIO_STOP` 停止匹配回复并上报 `stopped`；`REALTIME_EVENT` 转写/错误进入有界 transcript；host 退出清理录音/播放/能力状态。
- `scripts/node-repl/daily-model.test.mjs`
  - 新增 PCM/base64、能力路由、播放/音频/实时事件校验、新行解析、realtime submit、controller 音频/回执命令、preload 校验与 main/renderer 静态接线测试。

### 3. 半双工 L1 推送帧优化

- `apps/OpenComputerUseWindows/internal/agentbackend/frame_push.go`
  - `FramePushPolicy.MaxBytes`：默认 `2 MiB`（`DefaultFramePushMaxBytes = 2 << 20`），范围 `64 KiB..16 MiB`，`0` 归一为默认，越界 `ErrInvalidOptions`；`FramePushMeta` 增加 `MaxBytes`/`OmittedFrames`。
  - `latest` 模式：`obs.Image` 非空时直接使用并跳过冗余 `RequestImages(latest)` 拉取；`obs.Image.FrameID` 加入去重集合，避免与拉取帧重复；零字节 ref 不交付并计入 omitted/truncated。
  - `window` 模式：保留 `MaxFrames` 语义；按 `MaxBytes` 仅保留最新连续帧，超预算丢弃最旧帧并设置 `Truncated`/`Degraded` + 原因 `frames_omitted_for_frame_push_budget` + `OmittedFrames`；单帧超预算时零帧交付但保留降级元数据项。
  - `TurnMetrics.FramePushOmittedFrames` 指标。
- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`
  - `auto_frames:` 元数据新增 `maxBytes=`/`omittedFrames=`（仅非零渲染，旧精确断言保持）；system prompt 规则 16 提及 `omittedFrames`。
- 测试：`frame_push_test.go` 新增 latest 跳拉取/去重、零字节过滤、MaxBytes 归一、window 预算裁剪与降级、latest 超预算零帧元数据、provider 元数据渲染等。

### 4. 日常启动器窗口不可见修复

- 根因：`scripts/skydive-daily.mjs` 的 `launchElectron` 使用 `windowsHide: true`；Windows 下 Node 向子进程传 `STARTUPINFO SW_HIDE`，Electron 继承后使首个 `BrowserWindow` 即使 `ready-to-show` 调用 `show()` 仍保持不可见（窗口存在但 `IsWindowVisible=false`）。最小 Electron 复现确认 `windowsHide:true` 时 `w.isVisible()` 为 false，`windowsHide:false` 为 true。
- 修复：`launchElectron` 改为 `windowsHide: false` 并加注释；未改 dist/npm。
- 验证：真实启动 `node scripts/skydive-daily.mjs`，原生窗口 `Skydive Reference Host (v0.1 Control Plane)` 检测为 `visible=true`；发送 `WM_CLOSE` 后 Electron 正常退出、启动器 exit 0、自有 runtime 停止、`endpoint.json` 移除、无残留 Electron/runtime。

## 验证结果

- Go：`gofmt -l` 无输出；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；全量 `go test ./... -count=1 -timeout 300s` exit 0（root 包 102.517s，`cmd/skydive-agent-host` 5.914s，`agentbackend` 7.014s，`agentopenai` 5.920s，`realtimelink` 6.061s，`gemini` 5.828s，`mosslive` 5.920s，`uplink` 5.765s，其余包通过）。
- Node：`node --check` 全部改动 JS/preload/renderer/daily 模块/启动器/测试文件 exit 0；`node --test scripts/node-repl/*.test.mjs` **153/153 通过**（0 failed）。
- 启动器 smoke：`windowVisible=true`、`WM_CLOSE` 后 launcher exit 0、`endpointAfter=False`、无残留 Electron/runtime。
- 卫生：`git diff --check` exit 0；diff/新增文件密钥与绝对机器路径扫描 clean。
- 未运行：真实 MOSS-Live/Gemini 网络会话、真实音频设备/麦克风 E2E、真实模型 E2E、桌面 E2E、`go test -race`（CGO disabled）；未重建/未改动 `dist/` 二进制，未更新 npm 包/全局安装。

## 限制与后续

- 全双工/音轨输入接线已完成到 host 行协议 + Electron 麦克风/播放层，但真实 Provider 凭据缺失且本轮按用户要求不跑实机；MOSS/Gemini 真实握手、音频回执、音质与网络行为未验证，能力保持诚实（不报 `available`）。
- 默认模型 `subq-savant-1.4-free` 为文本模型，不支持音轨；需用 `OCU_DAILY_REALTIME_PROVIDER=moss-live|gemini`、`OCU_DAILY_REALTIME_AUDIO=1` 与 `OCU_REALTIME_API_KEY`（或 `OCU_DAILY_REALTIME_CREDENTIAL_ENV` 指定）启用实时模式。
- 语音按钮需先由首个任务启动 host 并获 `CAPABILITIES` 后才启用；未支持时回退文本输入。
- 未接入 WASAPI 原生采集/播放、视频上行 fan-out、打包/签名/设置 UI；既有 one-shot `--task` 与 v0.1/legacy 行为保持不变。
- 下一步若要实机验证，需用户明确允许更新/运行并准备实时 Provider 密钥；届时再重建 ignored host 并跑真实 provider/设备 E2E。
