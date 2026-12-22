## [2026-12-22 12:05] | Task: 半双工 L1 每步推送屏幕帧实现（host 编排，off/latest/window）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求继续推进 `docs/design-docs/skydive-realtime/22-full-duplex-video-modality.md` 中 L1 推送帧（半双工、每 provider step 自动附带采样帧），并由另一 subagent 并行做实时全双工模型调研与接入设计（见 `20261222-1206-skydive-realtime-model-research.md` 与 `23-realtime-model-integration.md`）。

### 🛠 Changes Overview
**Scope:** 代码改动已存在于工作树（未暂存/未提交）；本轮文档记录追加，不修改冻结的 v0.1/v0.2 协议语义；`runtime.ps1` 未改；未改 `internal/realtimewebrtc`。

**Code changes (uncommitted, described only):**
- `apps/OpenComputerUseWindows/internal/agentbackend/frame_push.go`（新增）：`FramePushPolicy{Mode off|latest|window, WindowMs 100..30000 默认 3000, MaxFrames 1..8 默认 3}`，`NormalizeFramePushPolicy` 在 `New` 中归一（默认 `latest` 保持旧行为；非法值返回 `ErrInvalidOptions`）；`FramePushMeta` 有界元数据挂在 `ContextItem.FramePush`，自动推送帧是每步临时上下文（每次上下文重建替换，不累积进历史；仅在单次响应内按 `FrameID` 去重）；`latest` 模式取最新 1 帧（并保留 legacy `obs.Image`），`window` 模式经可选 `ImageResultRuntime.RequestImagesResult`（或回退 `RequestImages`）拉取 `images.pull kind:"window"`，防御性按 `maxFrames` 保留最新帧，零帧且有降级原因时生成降级元数据项；`off` 模式跳过自动拉取，显式 `request_images` 仍可用。
- `apps/OpenComputerUseWindows/internal/agentbackend/{provider.go,backend.go,metrics.go}`：`ContextItem.FramePush`、`Options.FramePush`、自动推送接线；`ProviderStepMetrics.PushedFrames/PushedBytes`；`TurnMetrics.FramePushMode/FramePushes/FramePushFrames/FramePushBytes/FramePushSkippedDuplicates/FramePushDegraded/FramePushTotalMs`；自动拉取沿用 `ImagesRequested`/`ImagesReceived` 既有语义（按返回帧计）。
- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`：带 `FramePush` 的 `ContextImages` 渲染确定性 `auto_frames: mode=... returned=... delivered=...` 行（按需带 `windowMs`/`maxFrames`/`skippedDuplicates`/`truncated`/`degraded`/`staleGeometry`/`availableWindowMs`/`degradedReasons`）与 `auto frame metadata: ...` 行，图片部分共用既有 16 MiB 提示预算；显式图片仍用 `image metadata:`；system prompt 新增规则 16（旧规则 1–15 编号不变），说明自动帧仅作视觉上下文、不作动作目标权威、零帧/降级需如实处理。
- `apps/OpenComputerUseWindows/internal/rtproto/version.go`：additive 能力 `media.videoInput`（`status:"degraded"`、`reason:"half_duplex_host_orchestrated"`、`orchestration:"host"`、`modes:["pull","push"]`、`formats:["jpeg","png"]`、`maxFrameBytes`、`maxFramesPerRequest:16`、`historyWindowMs:30000`、`streamingInput:false`、`duplex:false`、`memoryOnly:true`、`notForActionValidation:true`、`frameTokenAccounting:{kind:"provider_defined",known:false}`）；无 v0.1/v0.2 schema 变更。
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`：flags `--frame-push off|latest|window`（默认 `latest`）、`--frame-push-window-ms`（默认 3000）、`--frame-push-max-frames`（默认 3）；host 结果新增 `framePushMode`/`framePushWindowMs`/`framePushMaxFrames`；非法值 exit 2。
- 测试：`internal/agentbackend/frame_push_test.go`（策略归一、off/latest/window、去重、有界、零帧降级、回退、临时上下文）、`internal/agentopenai/frame_push_test.go`（元数据渲染/零帧/显式标签）、`internal/rtproto/rtproto_test.go`（能力）、`cmd/skydive-agent-host/main_test.go`（结果 JSON）；新增确定性 E2E 脚本 `scripts/tests/skydive/stub-frame-push.mjs`（runtime + WPF fixture + UI-only Electron + consent driver + host + 脚本化 stub LLM，支持 off/latest/window，无 API key）。

### 确定性 E2E 证据（仓库外 OS 临时目录 `skydive-test/`，不提交）
- `frame-push-window-run4`：`PASSED=true`、`failedChecks=[]`（window 3000ms/3 帧；step1 请求 3 帧返回 3；step2 仍 3 帧且为临时有界上下文；`framePushes=2`/`framePushFrames=6`/`framePushBytes` 约 1,105,728；清理 OK）。
- `frame-push-off-run1`：`PASSED=true`（0 次图片请求/0 帧、0 个图片部分，`framePushMode=off` 且 `framePushes` 省略；清理 OK）。
- `frame-push-latest-run1`：`PASSED=true`（2 steps，每步 1 张最新图；清理 OK）。
- 早期 `run1`/`run3` 命中已知的 native consent 对话框竞态（`media/denied`）；`run2` 因自动帧跨 step 累积触发脚本有界断言失败，实现改为每步临时上下文后 `run4` 通过。

### 验证命令与结果
- 定向 Go 测试通过：`internal/agentbackend`、`internal/agentopenai`、`internal/rtproto`、`cmd/skydive-agent-host`（含新增 frame-push 用例）。
- `node --check scripts/tests/skydive/stub-frame-push.mjs`：exit 0。
- 全量 `go test ./internal/... ./cmd/skydive-agent-host` 与 legacy `TestLegacyMCP` 最终结果以仓库当前工作树为准（文档 lane 未重跑）；`git diff --check` exit 0。
- 文档 diff 扫描无绝对机器路径/API key/密钥。

### 残余限制
- 无真实模型网络 E2E（本阶段仅确定性 stub）；无 L2 原生全双工/流式输入；仅 host 编排（runtime 不推送；无 runtime `VideoSampler`/动作窗口提速；`media.configure` 无采样字段）；未采用草案名 `ContextVideoFrames`，实际为 `ContextImages.FramePush`；去重仅限单次响应内；`window` 模式最多 8 帧（默认 3），100% 缩放下 3 帧约 550KB 且字节可能较大，provider 16 MiB 预算不变；v0.1/legacy 不变；`runtime.ps1` 未改；硬件 H.264 MFT 仍 degraded。
