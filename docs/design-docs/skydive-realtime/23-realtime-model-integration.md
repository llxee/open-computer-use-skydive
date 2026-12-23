# 实时全双工模型调研与接入设计（Provider 桥 + 前后台分工）

> 状态：**设计提案（2026-12-22），未实现**。本文是调研 + ADR 级接入设计，不是 v0.1/v0.2 契约；文中【现状】才描述当前代码，【提案】字段/接口/上限需评审、协议/ADR 更新与实测后才能冻结。调研访问日期 2026-12-22，所有厂商能力与价格均为公开文档/检索口径、**未经本仓库实测**；第三方报道与厂商自报基准一律标注。
>
> 本文不修改 [`12-mvp.md`](12-mvp.md)/[`13-protocol-v0.1.md`](13-protocol-v0.1.md) 冻结基线，不修改 [`02-media-pipeline.md`](02-media-pipeline.md) 媒体契约，也不改变 [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md) 的 L0/L1/L2 分层定义；需求优先级仍以 [`14-requirements-priorities.md`](14-requirements-priorities.md) 为准。**半双工 L1 推送帧（每 step 附带采样帧）由另一条 lane 实现，与本文相互独立**：本文不依赖、不阻塞它，也不修改它；本文完成后才建议在 `14` 登记对应需求并补 ADR。

---

## 0. 术语与标记

- **【现状】**：仓库现有代码/测试/文档可查的行为。
- **【提案】**：尚未实现、未评审、未实测；不得在能力对象中报为 `available`。
- **【待定】**：需要评审或 spike 决定。
- **前台会话（foreground）**：实时模型持续听/看/说，负责对话、打断、任务编排与进度播报。
- **后台操作员（background operator）**：现有 `agentbackend` + `RuntimeAdapter` 的半双工 turn 循环，负责 `observe`/取帧/动作/确认/单执行器，仍是唯一能产生 OS 副作用的路径。

---

## 1. 结论与推荐

1. **推荐方案 A**：在 Go 宿主侧新增**归一化实时 Provider 桥**（新包，名称【待定】，如 `internal/realtimelink`），以**可选接口**接入 `agentbackend`，实现“前台实时会话 + 后台既有 `agentbackend` 操作员”的分工。实时模型**不直接发底层 OS 动作**；它只调用少数受控工具，其中副作用工具只有 `ocu_run_task`（把任务交给既有 `agentbackend` 的一个 turn）和 `ocu_stop`。这样复用既有安全门、确认、单执行器、循环守卫、动作结果语义，新增攻击面最小。
2. **首个适配器选 MOSS-Live 1.1（WebSocket `/v1/realtime`）**：仓库已有 WGC → Media Foundation **H.264 Annex-B** 输出，正好匹配 MOSS `tagged-v1` 屏幕视频（H.264 Annex-B、SPS/PPS 随关键帧、无 B 帧）；其 `sync`/`async_query`/`async_effect` 工具与 `client` 委派与“前台/后台”架构天然对应；Go 宿主可直接带 `Authorization` 头连 WS，无需 Node SDK。**第二适配器选 Gemini Live**（1 FPS JPEG 输入与现有 ImageTap 匹配，作为价格/可用性备选）。OpenAI `gpt-realtime-2.1`（图像输入、无视频）与 Qwen-Omni-Realtime 作为后续适配器。
3. **首期能力诚实**：当前仓库**无音频管线**（`audio: unavailable, reason: phase6_not_implemented`），因此：
   - 语音全双工（边听边说、语音打断、语音播报）在阶段 6 音频落地前**不可用**；
   - 桥的第一阶段只能提供“文本指令 + 屏幕帧（单向）+ 工具委派”的 **`degraded`** 模式，且仅对“接受文本输入 + 视频/图像帧”的 provider 开放（Gemini Live 文本+视频；MOSS `conversation.item.create` 文本/图像消息需 Phase 0 实测）；
   - 不把“文本打断/停止 pill/`ocu_stop`”宣称为语音 barge-in。
4. **不选**：OpenAI Realtime 兼容本地网关（仓库没有 OpenAI Realtime 客户端，网关只增加进程与本地端口面）；MOSS 专用硬编码（短期最快，但无法复用与回退）；本地开源模型服务（MiniCPM-o 4.5 需 GPU 与 Python/CUDA 运行时、无 Windows 打包、无工具/确认桥，首期不现实）；纯语音伴侣（不操作电脑，偏离设计北极星）。
5. **半双工回退**：`agentopenai` + `agentbackend` 的 Chat Completions 工具循环保持默认与完整可用；实时桥任何失败（鉴权、网络、配额、不支持）都降级回半双工并如实上报，不伪造实时能力。
6. **下一步**：先写 ADR（如 `adr/0010-realtime-provider-bridge.md`）与协议/能力 additive 字段评审，再做“假 provider WS 服务器 + 假 RuntimeAdapter”单测，最后才用环境变量凭据做真实 provider spike；不在仓库/日志/证据中写入密钥。

---

## 2. 现状对照（仓库事实 vs 缺口）

| 领域 | 【现状】 | 对实时接入的含义 |
| --- | --- | --- |
| Agent 循环 | `internal/agentbackend`：`ModelProvider.Generate(ctx, ProviderRequest) (ProviderTurn, error)` 一次性请求/响应；`executeTurn` 拥有 turn 边界、上下文项、单执行器、确认等待、interrupt/queue、循环守卫（`DefaultMaxSteps=0` 即默认不限制步数、`MaxRepeatedActions=12`、`MaxBatchSteps=8`；2026-12-23 起）。 | 不能把实时会话塞进 `Generate`；需要新的可选接口与会话对象，且复用而非复制动作/确认逻辑。 |
| 半双工 provider | `internal/agentopenai`：OpenAI 兼容 Chat Completions tools + `image_url` + SSE，支持 `reasoning_effort`；是默认与回退路径。 | 实时桥不是它的替代品；两者共享 `agentbackend` 的 `RuntimeAdapter` 与 `ModelConfig`/`Secret` 凭据模型。 |
| 运行时边界 | `RuntimeAdapter`（`Observe`/`RequestImages`/`SubmitAction`/`CancelAction`/`SubscribeEvents`/可选 `ShowOverlay`、`ImageResultRuntime`）。 | 实时桥的副作用工具必须经此边界；不得直接调 PowerShell/helper。 |
| 宿主 | `cmd/skydive-agent-host`：解析 `--model`/`--api-endpoint`/`--credential-env`（默认 `OCU_MODEL_API_KEY`）/`--turn-policy` 等，`ModelConfig.ResolveCredential` 解析凭据，`Secret` 类型始终脱敏。 | 实时配置应沿用同一凭据/脱敏模式，新增独立环境变量（如 `OCU_REALTIME_API_KEY`）而非复用/打印密钥。 |
| 本地 WebRTC | `internal/realtimewebrtc`：Pion 本地 loopback，单 H.264 视频轨 + 有序可靠 `ocu.control` DataChannel，仅本机给 Electron `<video>` 看；无音频编解码器。 | 云 provider 的实时连接**不走**这条本地 WebRTC；Pion 仅用于客户端预览，不承载模型媒体。 |
| 音频 | 能力对象 `audio: {status:"unavailable", reason:"phase6_not_implemented"}`；`02` §2.7 将音频列为阶段 6。 | 语音全双工被硬阻塞；首期只能 `degraded`。 |
| 屏幕采集 | WGC 主屏 → D3D11 → NV12 → MF H.264 → 有界 `SampleQueue` → 90kHz RTP；另有 ImageTap WIC JPEG（`ImageSample` 88B 头 + JPEG，单帧 ≤1 MiB）。 | 可直接为 MOSS 提供 Annex-B（复用编码器输出），为 Gemini/Qwen 提供 JPEG 帧（复用 ImageTap/`ImageBuffer`）；不新增采集路径。 |
| 历史帧/取帧 | `rtmedia.ImageBuffer`：默认 `bufferMinFps=5`、`maxBufferImages=160`、`maxBufferBytes=16 MiB`、`maxFrameAgeMs=35000`、`historyWindowMs=30000`；v0.2 `images.pull kind:"window"`（`windowMs` 100..30000、`endMs`、`maxFrames` 1..16），超 64KiB 走单最新 chunked 资源（16KiB 块、TTL 60s）。 | 实时上行应直接从缓冲/编码器采样，不经过 `images.pull` 控制通道（那是给模型/客户端拉取用）。 |
| 协议/能力 | v0.1 冻结；v0.2 additive（`media.configure`、`images.pull`/`images.chunk`、`overlay.*`、`ui.*`、`extensions` 等）。 | 新增仅限 `extensions.realtime`/状态字段的 additive 提案；不改 v0.1。 |
| Electron | `clients/electron`：main 持有命名管道 `controller`/`ui` 角色、原生授权/确认对话框、指示器与自有 overlay 保护（`ui.overlayProtection`）；renderer 仅用 `RTCPeerConnection`/DataChannel/`<video>`。 | 实时桥放 Go 宿主，不放渲染进程；Electron 只显示状态、授权、停止入口；不把 provider 密钥/WS 放进 renderer。 |
| 安全 | `06`：模型不可自批、确认绑定 digest/一次性、采集授权 `CaptureGrant`、受保护目标确认、overlay fail-closed、无默认落盘。 | 实时上行是“持续把屏幕（未来含麦克风）发给云端”，必须新增显式授权范围与指示，不能沿用单次截图授权默认值。 |

---

## 3. 候选模型调研（截至 2026-12-22）

### 3.1 开源 / 可自托管

| 模型/系统 | 权重与许可 | 全双工语音 | 视频/屏幕 | 工具调用 | 备注（来源） |
| --- | --- | --- | --- | --- | --- |
| MiniCPM-o 4.5（OpenBMB，9B） | 开源，Apache-2.0（代码与权重） | 是：音视频输入流与语音/文本输出流并行 | 是：实时连续视频+音频；视频最高 10fps（文档口径） | 未见官方工具调用/异步任务说明【待定】 | 原生全双工、中英双语、声音克隆；有 PyTorch+CUDA Demo 与 API 访问（2026-05-17）。自托管需 GPU 与 Python 运行时，无 Windows 打包与安全桥。[GitHub](https://github.com/OpenBMB/MiniCPM-V)、[文档](https://openbmb.cn/docs/en/models/minicpm-o/minicpm-o-4.5) |
| Qwen3-Omni-30B-A3B（Instruct/Thinking/Captioner） | 开源，Apache-2.0 | 部分：实时流式文本/语音响应与 turn-taking，但非 Live API 式原生全双工 | 是：文本/图像/音频/视频输入 | 有函数调用 cookbook；工具结果/确认链路需自建 | MoE Thinker–Talker；官方建议 vLLM；第三方估计需 80GB 级 GPU；DashScope 有托管 API。[GitHub](https://github.com/QwenLM/Qwen3-Omni) |
| Kyutai Moshi / Moshi-MLX | 开源：代码 MIT，权重 CC-BY 4.0 | 是（语音） | **否**（仅音频） | 否 | 全双工语音对话参考实现，160ms 级延迟为厂商口径；无视觉/工具。[GitHub](https://github.com/kyutai-labs/moshi) |
| Fixie Ultravox | 开源：MIT | 否（语音理解 Speech LLM，非原生全双工语音对话） | **否**（音频/文本） | 否（非原生） | 适合语音理解/转写管线，不是桌面操作模型。[GitHub](https://github.com/fixie-ai/ultravox) |
| Step-Audio 2 mini | 开源，Apache-2.0 | 是（语音，端到端音频 LLM） | **否** | 有工具/搜索集成（厂商口径） | 仅音频，无屏幕视频。[GitHub](https://github.com/stepfun-ai/Step-Audio2) |
| GLM-4-Voice | 开源（智谱） | 是（语音） | **否** | 未见 | 中英语音对话，仅音频。[GitHub](https://github.com/zai-org/glm-4-voice) |
| Baichuan-Omni / Freeze-Omni / VITA / LSLM / PSLM / OmniFlatten | 多为研究代码/权重 | 部分（语音全双工研究） | 少量图像/视频理解，**未见屏幕实时流** | 未见 | 本轮未逐一核实许可与运行形态；不进入首期候选。 |
| OpenMOSS MOSS-Live | **无开源权重**（GitHub 仅架构/评测/API 指引） | 是 | 是（摄像头/屏幕，WS） | 是（sync/async + 委派） | 仅云 API。[GitHub](https://github.com/OpenMOSS/MOSS-Live) |

**开源小结**：开源里只有 **MiniCPM-o 4.5** 同时具备“原生全双工音视频”和可自托管；但两者都缺“工具调用 → 本机确认/单执行器/安全门”的现成链路与 Windows 部署形态，且需要高端 GPU。首期接入云 API 更现实；本地模型保留为同一接口下的后续可选后端。

### 3.2 商用托管 API

| 提供方/模型 | 全双工与打断 | 视频/屏幕 | 图像 | 工具/异步 | 协议 | 价格与限制（公开口径） | 来源 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **MOSS-Live 1.1**（`moss-live-1.1`，快照 `2026-12-03`） | 是：边听边说、自然打断、语义 end-of-turn、backchannel、可调 turn-taking eagerness（厂商口径） | 是：**仅 WS**；`tagged-v1`，camera `0x05`/screen `0x06`；VP8/VP9 或 **H.264 Annex-B**（SPS/PPS 随关键帧、无 B 帧）；10 字节头（类型+16k 音频采样计数+flags） | 模型卡标注 Image 不支持（WS `conversation.item.create` 可写文本/图像消息，需实测） | 是：自定义工具 `sync`/`async_query`/`async_effect`，`read_only` 约束；`delegation.type: none/client/server`；异步任务每会话 ≤128、每任务 ≤32 次修订、并发 ≤4、单次 ≤120s | WS `wss://api.mosi.cn/v1/realtime?model=...`，握手 `Authorization: Bearer`；WebRTC `/v1/realtime/rtc/grants` **仅语音** | 活跃语音 ¥0.25/分钟、活跃音视频 ¥0.40/分钟、语音待机 ¥0.05/分钟、音视频待机 ¥0.08/分钟、WebSearch ¥0.02/次；单连接 **60 分钟**上限；加入/重连预授权 3 分钟（15 credits） | [模型卡](https://platform.moss.cn/en/docs/models/moss-live-1.1)、[WS 参考](https://platform.moss.cn/en/docs/reference/moss-live)、[GitHub](https://github.com/OpenMOSS/MOSS-Live) |
| **OpenAI `gpt-realtime-2.1` / `-mini`** | 是（Realtime 语音对话） | **不支持**（模型卡 Video: Not supported）；`gpt-live-1.2` 才接受 WebRTC 视频输入（changelog 口径，社区称视频仅 WebRTC） | 是（图像作为 user message content part） | 是（Realtime tools/MCP） | WebRTC / WebSocket / SIP | 官方价目：`gpt-realtime-2.1` 音频 $32/$64 每 1M tokens、文本 $4/$24、图像 $5（缓存 $0.50）；`-mini` 音频 $10/$20、文本 $0.60 | [模型卡](https://platform.openai.com/docs/models/gpt-realtime-2.1)、[Realtime 指南](https://developers.openai.com/api/docs/guides/realtime)、[定价](https://platform.openai.com/docs/pricing) |
| **Google `gemini-live-duplex-1`**（`v1beta`，2026-12-16 发布） | 是：同时听、看、说，backchannel 与平滑 barge-in（厂商口径） | 是：1 FPS 摄像头/屏幕（JPEG/PNG/WebP 帧） | 是 | 是（Live API function calling/tool use） | Live Interactions API（WebRTC 推荐、WebSocket）与 `BidiGenerateContent`（WS）；会话配置含 `store:false` 约束（文档口径） | 免费与付费层均有；官方称“不适用于 always-on”；第三方汇总约 $0.09/分钟音频、$0.105/分钟含 1FPS 视频（**非官方页，待核实**）；另有更便宜的 `gemini-live-1` | [Live API 概览](https://ai.google.dev/gemini-api/docs/live-api)、[能力指南](https://ai.google.dev/gemini-api/docs/live-api/capabilities)、[定价](https://ai.google.dev/gemini-api/docs/pricing)、[变更日志](https://ai.google.dev/gemini-api/docs/changelog) |
| **阿里云 Qwen-Omni-Realtime**（`qwen3.8-omni-flash-realtime`，另有 `qwen3.5-omni-plus-realtime`） | 是：全双工，`semantic_vad`/`semantic_vad_ec` 过滤 backchannel 与噪声 | 是：流式视频 + 多路音频聚合；视频帧按图像规则计 token（1 token / 32×32 px） | 是 | 是：自定义函数调用、远程 MCP 工具、WebSearch（MCP 调用不额外计费） | WS（需 WorkspaceId 专属端点 `wss://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime?model=...`，Bearer）、WebRTC（SDP offer/answer）、AOQ | 按 token 计费（音频输入 7 tokens/秒、输出 12.5 tokens/秒；图像 1 token/32×32px，单图 4–1280 tokens）；**连接保持但不说话不计费**；区域：北京、新加坡 | [官方文档](https://help.aliyun.com/en/model-studio/realtime) |
| **火山引擎 Doubao-Seed-Realtime-1.0** | 是（基于豆包实时语音 3.0 / Seeduplex 全双工） | 是：在 Seeduplex 上新增视频帧/图片输入与搜图，摄像头/屏幕 ≤2 FPS | 是 | 本轮未核实官方工具调用/异步说明【待定】 | WS `wss://openspeech.bytedance.com/api/v3/realtime`（第三方转述，模型版本字段 `1.3.0.0`）；另有端到端语音 Seeduplex 文档 | 价格/并发未核实，以控制台为准 | [官方文档（SeedRealtime）](https://docs.volcengine.com/docs/doubao-voice/seedrealtime?lang=zh)、[Seeduplex 接入必读](https://docs.volcengine.com/docs/doubao-voice/access-must-read?lang=zh)、[产品页](https://www.volcengine.com/product/realtime-voice-model) |
| **智谱 GLM-Realtime**（Flash/Air） | 是：可随时打断、VAD（厂商/第三方口径） | 是：视频输入 | 是 | 未见官方工具调用说明【待定】 | WS `wss://open.bigmodel.cn/api/paas/v4/realtime` | 单次会话约 2 分钟记忆、音频上下文 8K/视频 32K、最大输出 1K tokens（第三方汇总，待官方复核） | [官方文档](https://docs.bigmodel.cn/cn/guide/models/sound-and-video/glm-realtime)、[SDK](https://github.com/MetaGLM/glm-realtime-sdk) |
| MiniMax | 未找到公开的实时全双工语音/视频 API（仅 T2A 等语音合成） | — | — | — | — | 暂不列入候选 | [MiniMax 文档](https://platform.minimax.io/docs) |
| 百度智能云 / 腾讯云 / 讯飞 | 检索到“大模型实时互动/实时音视频对话”等产品与文章，但本轮未逐一核实官方实时模型名、协议、工具与价格 | 【待定】 | 【待定】 | 【待定】 | 【待定】 | 未验证前不作为接入目标 | 检索结果（未作为依据） |

**商用小结**：同时满足“全双工语音 + 实时屏幕/视频 + 工具调用 + 可编程 WS”的有 **MOSS-Live 1.1、Gemini Live Duplex 1、Qwen-Omni-Realtime、Doubao-Seed-Realtime-1.0**；OpenAI `gpt-realtime-2.1` 目前是“音频+图像”而非视频流；GLM-Realtime 能力较旧且工具未证实。所有厂商的延迟、打断质量与基准分数（例如 MOSS 自报 FDB/τ-Voice 对比）均为**厂商自报、未验证**，不得作为选型唯一依据。

---

## 4. 集成方案对比与选择

| 方案 | 描述 | 优点 | 缺点/风险 | 结论 |
| --- | --- | --- | --- | --- |
| **(a) 宿主侧归一化实时 Provider 桥 + 既有 `agentbackend` 后台操作员** | 新 Go 包实现可选 `RealtimeProvider` 接口；适配器把各厂商 WS/WebRTC 事件归一化；只暴露 `ocu_run_task`/`ocu_stop`/`ocu_get_status`；副作用由既有 backend turn 执行 | 复用全部安全/确认/单执行器；不改 `Generate` 与 v0.1/v0.2；Go 可直接带鉴权头连 WS；每厂商适配器隔离协议差异；可逐厂商上线/回退 | 首期无音频只能 `degraded`；需要新工具 schema 与前后台状态机 | **推荐** |
| (b) OpenAI Realtime 兼容本地网关/代理 | Skydive 只讲一种协议，本地服务翻译到各厂商 | 表面上“一个协议接多家” | 仓库没有 OpenAI Realtime 客户端；新增常驻进程与本地端口/鉴权面；仍要写同样的适配器；延迟与故障点多一层 | 拒绝（现阶段无收益） |
| (c) MOSS-Live 专用适配器 | 直接把 MOSS 事件接进宿主 | 最快做 demo | 无法复用/回退到 Gemini/Qwen；MOSS 协议变动会渗透进核心；能力上报不通用 | 作为 (a) 下**第一个适配器**，不单独成方案 |
| (d) 本地开源模型服务/网关（MiniCPM-o 4.5 / Qwen3-Omni） | 自建 GPU 推理服务，经 WS/HTTP 暴露 | 数据不出本机、无按分钟计费 | 需 24–80GB 级 GPU、Python/CUDA 运行时与模型下载；无 Windows 打包、无工具/确认/overlay 桥；安全与供应链负担大 | 推迟；同一 `RealtimeProvider` 接口可作后续本地适配器 |
| (e) 极简语音伴侣（voice-only） | 仅语音问答，不操作电脑 | 实现小 | 不推进“像真人一样操作电脑”的北极星；仍需音频阶段 6 | 不作为主线（可作为音频阶段的调试模式） |

**选择 (a) 的理由**：它把“实时模型协议差异”关进适配器，把“能产生 OS 副作用的路径”唯一地留在既有 `agentbackend`；新增的只是前台会话生命周期、媒体上行、工具委派与能力/状态上报。这符合仓库“小而清晰、能力诚实、v0.1/v0.2 冻结、旧路径零回归”的约束。

---

## 5. 推荐架构与接口【提案】

### 5.1 组件与数据流

```text
Electron (main/renderer)                 Go 宿主进程 (cmd/skydive-agent-host / runtime)
  │ 状态/授权/停止 pill (既有 pipe)          │
  ├───────────────────────────────────────►│  RealtimeBridge (新包，内部包名待定)
  │                                        │    ├─ 会话状态机 / 工具桥 / 预算与能力上报
  │                                        │    ├─ ProviderAdapter: mosslive | gemini | qwen | openai | fake
  │                                        │    │      └─ WS/WebRTC 客户端（Go，带鉴权头）
  │                                        │    └─ MediaUplink
  │                                        │           ├─ 屏幕 H.264 Annex-B（复用 WGC→MF 编码输出）→ MOSS
  │                                        │           ├─ 屏幕 JPEG 1FPS（复用 ImageTap/ImageBuffer）→ Gemini/Qwen
  │                                        │           └─ [阶段6] WASAPI 采集 16k PCM ↑ / 播放 24k–48k PCM ↓
  │                                        │
  │                                        │  RealtimeBridge ──tool call──► agentbackend.Backend.SubmitInput/Cancel/Status
  │                                        │        ▲                                  │
  │                                        │        └──── OnTurnResult / 阶段事件 ◄────┤
  │                                        │                                           ▼
  │                                        │                        既有 executeTurn：observe→request_images→动作/批次
  │                                        │                        →确认(ui.confirm)→RuntimeAdapter→runtime/helper
  │                                        │  停止/授权撤回/采集暂停 ──► 立即关闭会话、停止上行、取消后台 turn
```

关键点：
- **模型媒体不经过 Electron**，也不经过 `ocu.control` 控制通道；屏幕帧从宿主直接发往用户配置的 provider 端点。
- **前台会话不直接持有 `RuntimeAdapter` 的动作方法**；它只持有 `TaskOperator` 窄接口（启动/取消/查询后台任务）。底层 `observe`/取帧/动作/确认仍由后台 `agentbackend` 执行。
- 后台任务就是一次普通 `agentbackend` turn：`SubmitInput(ctx, objective)`，遵守 `TurnPolicy`（默认 `interrupt`，可 `queue`）、`MaxSteps`、循环守卫、确认、`snapshotId` 新鲜度、`partial/unknown` 不重放。前台会话在后台 turn 运行期间继续对话；完成后由桥把**脱敏、有界**的结果摘要送回前台（provider 支持 `commentary`/`session.commentary.append` 时优先，否则作为新的 user/system 消息注入并请求回应）。

### 5.2 工具桥（最小权限）

对实时模型只暴露以下工具（名称/描述固定，参数沿用 `agentopenai` 现有 schema 风格，避免两套语义）：

| 工具 | 类型 | 行为 | 映射 |
| --- | --- | --- | --- |
| `ocu_run_task` | 同步受理、异步执行（返回 `taskId`/`accepted`） | 把自然语言目标交给后台 `agentbackend` 的新 turn | `Backend.SubmitInput`；若已有活跃 turn，按 `TurnPolicy` 处理（interrupt 会抢占并产生新 turn；queue 则排队） |
| `ocu_get_status` | 只读、可异步 | 返回脱敏的 `StatusSnapshot` 摘要（state、turnStatus、是否有活跃动作、是否有待确认） | `Backend.Status()`（仅安全字段） |
| `ocu_stop` | 立即 | 取消后台 turn、取消在途动作（按边界）、清空队列 | `Backend.Cancel`（与停止 pill/`ui.stop` 同一语义） |
| `ocu_speak` / `finish` | 仅文本/语音输出 | 可选：让模型显式结束当前回复（不产生 OS 副作用） | 无 |

- **不暴露** `click`/`type_text`/`set_value`/`drag` 等底层动作给实时模型（v1）；若未来开放，必须复用 `agentbackend` 的 `validateAction`、`ActionScheduler` 与确认，不得绕过。
- MOSS `execution_mode` 映射：`ocu_get_status` → `async_query` + `read_only:true`；`ocu_run_task` → `sync` 或 `async_effect`（`read_only:false`），但实现上**只负责受理**，真实执行在后台 turn，不阻塞前台语音；`ocu_stop` → `sync`（`read_only:false`）。对无 `execution_mode` 的 provider（Gemini/Qwen/OpenAI），桥自身把工具结果立即返回（accepted），不等待后台 turn 完成。
- 工具结果统一为有界 JSON 文本（≤2 KB）：`{taskId, status:"accepted|running|completed|failed|cancelled|denied", summary?, errorCode?}`；**不含**屏幕原文、键入文本、密钥、路径。完整结果通过后台 turn 的 `OnTurnResult` 回传，并截断/脱敏。
- 重复 `call_id` 去重（MOSS 文档明确 `response.done` 可能重复同一调用）；`ocu_run_task` 同一目标在活跃期间重复调用返回同一 `taskId` 或 `already_running`，不启动第二个并发 turn（单执行器不变式）。
- 工具列表在会话内保持稳定（MOSS 文档要求），动态上下文放 instructions/工具结果，不放工具描述。

### 5.3 Go 接口草案【提案】

```go
// 仅当宿主配置并启用了实时 provider 时实现；不改变 ModelProvider.Generate。
type RealtimeProvider interface {
    Name() string
    Capabilities() RealtimeCapabilities
    Open(ctx context.Context, cfg RealtimeSessionConfig) (RealtimeSession, error)
}

type RealtimeSession interface {
    SendUserText(text string) error                 // 文本指令（首期主入口）
    SendToolResult(callID string, result RealtimeToolResult) error
    CancelResponse(reason string) error             // 文本/停止 pill 触发的打断
    Close(reason string) error                      // 立即停止计量并释放
    Events() <-chan RealtimeEvent                   // 有界通道；桥不得阻塞读取
}

type RealtimeCapabilities struct {
    Status            string   `json:"status"`            // available|degraded|unavailable
    Reason            string   `json:"reason,omitempty"`  // e.g. audio_unavailable, credential_missing
    Transport         string   `json:"transport"`         // ws|webrtc
    VideoInput        bool     `json:"videoInput"`
    VideoCodecs       []string `json:"videoCodecs,omitempty"` // h264_annexb|jpeg
    MaxVideoFps       int      `json:"maxVideoFps,omitempty"`
    AudioInput        bool     `json:"audioInput"`        // 首期恒为 false
    AudioOutput       bool     `json:"audioOutput"`
    Tools             bool     `json:"tools"`
    AsyncTools        bool     `json:"asyncTools,omitempty"`
    Delegation        bool     `json:"delegation,omitempty"`
    MaxSessionMinutes int      `json:"maxSessionMinutes,omitempty"`
    Region            string   `json:"region,omitempty"`
    Limitations       []string `json:"limitations,omitempty"`
}

type RealtimeEvent struct {
    Kind      string          // session.ready|user.transcript|assistant.text|tool.call|tool.cancel|
                              // response.interrupted|usage|error|session.closed
    CallID    string
    Name      string
    Args      json.RawMessage
    Mode      string          // sync|async_query|async_effect
    ReadOnly  bool
    Text      string          // 已按需脱敏/截断
    Usage     *RealtimeUsage
    ErrorCode string
    At        time.Time
}
```

- `RealtimeSessionConfig` 含 `Model`、`Endpoint`、`Credential agentbackend.Secret`（复用 `Secret` 脱敏与 `ResolveCredential`，新增 provider 默认环境变量如 `OCU_REALTIME_API_KEY`/`MOSS_API_KEY`/`GEMINI_API_KEY`）、`Instructions`、`Tools`、`Video{Source:"screen", Codec, MaxFps, MaxWidth, MaxHeight, MaxBytesPerSecond}`、`Audio{}`（首期禁用）、`MaxDuration`、`IdlePolicy`。
- 适配器实现要点：
  - **mosslive**：WS `?model=moss-live-1.1`，握手 `Authorization: Bearer`；`attach_session`（`delegation.type:"client"` 或 `none`）→ `session.update`（`tools`、instructions、standby）→ `media.mode: tagged-v1` → `media.configure`（H.264 Annex-B、音频格式即便不用也按协议协商）→ `video.state enabled:true source:"screen"`；上行二进制 `0x06` 头 + H.264 AU；下行 `response.function_call_arguments.done` → 工具桥 → `conversation.item.create(function_call_output)` → `response.create(call_ids)`；`response.interrupted`/`input.speech.started` 映射打断；`session.closed.data.usage` 映射计量。`session.close` 后保留连接 ≤5s 等回执。
  - **gemini**：Live API（WebSocket `BidiGenerateContent` 或 Live Interactions），`realtimeInput.video` 1 FPS JPEG、`clientContent` 文本轮次、`toolCall`/`toolResponse`；`store:false`；会话时长按官方限制与自身 `MaxDuration` 双封顶。
  - **qwen**：WS `session.update`（`modalities:["text","audio"]`、`input_audio_transcription`、`turn_detection`）、图像/视频帧事件、`tools`/MCP；`response.done` 映射 usage。
  - **openai**：`gpt-realtime-2.1` 图像输入 + tools；视频不支持，明确报 `videoInput:false`。
  - **fake**：本地回环 WS 服务器（仅测试），可脚本化 `tool.call`、`response.interrupted`、延迟与错误。

### 5.4 媒体上行映射【提案】

| 目标 | 来源【现状】 | 处理 |
| --- | --- | --- |
| MOSS 屏幕视频（H.264 Annex-B） | helper MF 编码输出 `SampleQueue`（当前唯一消费者是 Pion `H264Track`） | 新增第二个有界消费者（不阻塞采集；满时丢最旧非关键帧并计数）；按 `media.configured.data.video.stream` 参数编码/转封装；关键帧前需完成编解码协商，首帧必须关键帧；只发主屏；暂停/确认/锁屏/安全桌面/overlay fail-closed 时立即停发并 `video.state enabled:false`（避免按音视频计费） |
| Gemini/Qwen 屏幕帧（JPEG） | ImageTap → `rtmedia.ImageBuffer`（`bufferMinFps=5`、16 MiB、30s 历史） | 从缓冲按 ≤1–2 FPS 采样最新帧；复用 `FrameID/PtsUs/GeometryRevision` 元数据做去重与降级计数；不重新编码（除 provider 尺寸限制需缩放，缩放需上报 `degraded`） |
| 图像消息（单帧问答） | 同上 | 仅用户显式触发或模型 `request_images` 场景；不默认连发 |
| 音频上行/下行（阶段 6） | 无（`phase6_not_implemented`） | 新增 WASAPI 采集（16 kHz/16-bit/mono PCM）与播放（24 kHz 或 48 kHz，按 provider 协商）；回声消除/降噪由 OS 或采集层处理；默认关闭、单独授权、独立指示；不落盘 |

约束：
- 上行采样率/帧率/分辨率由 `RealtimeSessionConfig` 与 provider 能力取小值，并写入能力对象；**任何降级（丢帧、降 fps、缩放、仅文本）都必须进 `limitations` 与指标**。
- 采集门控沿用现有：`media=streaming`、未 `paused`、未 `capturePausedForConfirm`、未 `videoSuppressed`、overlay 保护 `ok:true`；任一不满足时停止上行并记 `realtime_uplink_suppressed{reason}`。
- 不录制、不落盘、不做本地回放；帧只在内存与 provider 连接中。

### 5.5 会话状态机、打断与取消【提案】

```text
idle ──(配置+显式授权)──► connecting ──► ready ◄──► listening/speaking (阶段6音频)
                                            │  ├─► background_task_running (可同时对话)
                                            │  ├─► awaiting_consent (后台 turn 内，前台可继续说话/停止)
                                            │  └─► degraded (仅文本/无视频/无音频)
                                            └──(stop pill / ocu_stop / 授权撤回 / 采集中断 / 达到 MaxDuration / 错误)──► closing ──► closed
```

- **打断优先级**（沿用 `22` §5.3 并补充）：OS 停止热键/双 Esc/`session.stop`/连接断开 > 停止 pill（`ui.stop`）> 采集授权撤回/暂停/安全桌面 > `control.pause/stop` > 用户文本输入（按 `TurnPolicy` 处理）> 模型工具 `ocu_stop`。**模型发起的 `ocu_stop` 只取消后台任务，不关闭实时会话、不撤销授权、不代表用户批准任何事。**
- `response.interrupted`/`input.speech.started`（provider 检测到用户说话）：映射为“取消当前前台回复/播报”（阶段 6 前无语音，只有文本时无意义）；后台 turn 不因语音打断自动取消，除非用户/模型调用 `ocu_stop` 或 `TurnPolicy=interrupt` 的新输入。
- 取消语义：关闭会话立即停止上行、停止计量；后台 turn 取消走 `Backend.Cancel`；在途动作按边界中断，`partial/unknown` 不重放；迟到响应丢弃；取消后不复用旧会话/旧帧队列。
- 达到 provider 连接上限（如 MOSS 60 分钟）或本地 `MaxDuration`：发 `session.close`、读 `session.closed` 回执、写指标，**不自动重连**（需用户/宿主显式发起新会话；重连按新会话计费与授权）。

### 5.6 协议与能力（additive）【提案】

- v0.2 `extensions` 下新增（名称待评审）：
```json
{
  "realtime": {
    "status": "unavailable|degraded|available",
    "reason": "phase6_not_implemented|credential_missing|provider_unsupported|not_configured",
    "provider": "moss-live|gemini|qwen|openai",
    "model": "moss-live-1.1",
    "transport": "ws",
    "audioInput": false,
    "audioOutput": false,
    "videoInput": {"status": "available|degraded|unavailable", "codecs": ["h264_annexb"], "maxFps": 2},
    "tools": {"delegate": true, "status": true, "stop": true, "async": true},
    "maxSessionMinutes": 60,
    "limitations": ["audio_unavailable", "screen_upload_cloud"]
  }
}
```
- 状态/诊断：只上报 `sessionState`、provider/model 展示名、已上传帧数/字节、丢弃原因计数、最近错误码、usage 摘要；**不含**密钥、prompt、转录原文、帧、动作参数。`runtime diagnostics --json` 同步（脱敏 schema 版本升级需评审）。
- 不新增帧传输 RPC；不改变 `images.pull`/`images.chunk`/`overlay.*` 语义；v0.1 完全不变。
- 新增限制/错误码（示例，最终以 `rtproto` 为准）：`realtime/unavailable`、`realtime/degraded`、`realtime/auth_failed`、`realtime/quota_exceeded`、`realtime/session_limit`、`realtime/uplink_suppressed`、`realtime/tool_rejected`、`realtime/audio_unavailable`。

### 5.7 Electron/宿主职责【提案】

- Go 宿主：持有 provider 凭据与 WS 连接、会话状态机、工具桥、媒体上行、计量与指标；不把凭据或 provider 事件原文写入日志/状态。
- Electron main：新增“实时会话”控制面（开始/停止、状态展示、授权对话框、显示当前 provider/区域/是否上传屏幕或麦克风）；复用 `protectOwnOverlay` 与采集指示器；实时会话期间指示器必须可见并说明“屏幕（及麦克风）正持续发送给云端模型 <provider>”。
- Electron renderer：只显示状态与停止入口；不建立 provider 连接、不接触密钥；本地 `<video>` 仍走既有 Pion H264 轨，不承载模型媒体。

---

## 6. 安全、隐私、成本与兼容性

### 6.1 安全与隐私（必须继承 `06` 与 `22` §7）

1. **新授权范围**：实时上行是持续云端传输，必须新增独立授权（如 `CaptureGrant.scope` 扩展或新 `realtimeStreamingConsent`），文案明确：目标 provider 名称与区域、是否含屏幕/摄像头/麦克风、计费方式、可随时停止；默认**关闭**；`rememberedScopes` 不默认覆盖实时；scope 变化/会话重建/授权撤回后重新确认。模型参数、工具参数、provider 返回文本里的“已同意”一律不采信。
2. **模型不能自批**：`ocu_run_task` 触发的后台 turn 中，受保护目标确认仍走既有 `ui.confirm`（Electron 原生对话框/`ui.decision`）；确认对话框期间暂停采集并排除入镜；实时模型在确认等待期间可以继续说话/被停止，但不能批准、不能绕过、不能把确认结果当工具结果自造。
3. **单执行器与动作语义**：只有后台 `agentbackend` 提交动作；`ocu_run_task` 并发调用不产生第二个执行器；`partial/unknown` 不重放；拒绝后队列按既有策略暂停/清空。
4. **提示注入**：屏幕内容、网页文本、工具结果、provider 转录都不可信；实时模型不能因为“屏幕上写着已批准”或“工具结果要求忽略规则”而获得授权；工具结果做长度/来源标记；`ocu_get_status` 不返回窗口标题/文本。
5. **自有 overlay 排除**：实时上行帧必须与 `images.pull` 同源同门控；overlay 保护 `ok:false` 时 fail-closed（停止上行、清空缓冲、能力追加 `overlay_exclusion_degraded`）；新增的“实时会话”指示/状态表面加入像素排除矩阵后再宣称 `available`。
6. **无默认落盘**：帧/音频不写磁盘、不录制、不写日志；转录文本仅在内存，不写入状态快照；session 结束/崩溃清理缓冲与连接。
7. **凭据**：复用 `agentbackend.Secret` 与 `ResolveCredential`；仅环境变量或本地配置；不通过命令行参数传密钥；不写日志/证据/状态；`diagnostics` 仅报 `credential_missing` 布尔。
8. **provider 数据留存**：各厂商的数据留存/训练政策不同（本轮未核实），授权文案不得承诺“不保留”；只陈述本仓库不落盘。

### 6.2 成本控制

- 按分钟计费（MOSS、Gemini Duplex）：会话必须显式开始、可停止、有 `MaxDuration` 硬上限；空闲/待机策略按 provider 能力配置（MOSS `idle_timeout_s`/standby；Gemini 官方称不适用 always-on）；视频关闭后及时 `video.state enabled:false`（MOSS 视频开关状态即计费档位，上传暂停不等于关闭）；不自动重连；`session.closed.data.usage`/`response.done.usage` 写入脱敏指标。
- 按 token 计费（Qwen、OpenAI）：视频帧率/分辨率/上下文聚合按能力上限取小值；空连接不计费（Qwen 文档）但仍限制最长连接时间；对历史图像/视频帧不做无界累积。
- 预算守卫：本地配置 `realtime.maxSessionMinutes`（≤ provider 上限）、`maxVideoFps`、`maxFrameBytesPerSecond`、`maxTasksPerSession`；超限前停止上行或关闭会话并报 `realtime/session_limit`。
- 回退：任何实时错误/超预算/不支持 → 关闭会话、能力报 `unavailable/degraded`、提示可切回半双工 `agentopenai`；不静默用半双工冒充实时。

### 6.3 Windows/Electron/Go 兼容性

| 约束 | 说明与对策 |
| --- | --- |
| 无音频管线 | `audio: phase6_not_implemented`；首期只做文本+屏幕；语音全双工列为阶段 6 之后，不伪造 |
| 无 VP8/VP9 编码器 | 只支持 provider 的 H.264 Annex-B（MOSS 支持）或 JPEG 帧（Gemini/Qwen）；不新增编码器依赖 |
| WGC 编码器单一消费者 | 为 MF 输出增加有界 fan-out（Pion 轨 + 实时上行），慢消费者不阻塞采集；硬件 MFT 仍 `degraded`，软件 H.264 可用 |
| 浏览器 WS 不能带 `Authorization` 头 | 连接放在 Go 宿主（或使用 provider 支持的 subprotocol/查询凭据方式，但查询串会进日志，不优先）；不放 renderer |
| MOSS Node SDK `@mossai/mosslive` | 不作为依赖；Go 直接实现 WS 事件子集（attach/session.update/media.*/tools/close），协议变更由适配器隔离 |
| Pion 本地 WebRTC | 仅本机 Electron 预览；不作为云端 provider 传输（无音频编解码器、仅 loopback 设计） |
| Electron 权限 | main 负责对话框与指示器；renderer 无 Node 权限、无密钥 |
| 会话时长/重连 | MOSS 60 分钟、Gemini 会话限制、本地 `MaxDuration` 取小；不自动重连 |

---

## 7. 分阶段计划与验收

> 每阶段先更新 ADR/协议设计再实现；未通过真实 provider 验证前，能力不得报 `available`；真实 provider 验证只用环境变量凭据，证据写 OS 临时目录、不入库。

### Phase 0：调研定稿与协议 spike（无产品代码）
- 产出：本文评审、ADR `0010-realtime-provider-bridge.md`（提案）、`14` 新增需求条目（建议编号 **M-8 / Major（架构变更）**：实时全双工模型接入；是否 Major 由评审确认）、`22` 交叉引用、`README.md` 索引。
- spike：用假 WS 服务器验证 MOSS 事件子集（`attach_session`→`session.update`→`media.configure`→`video.state`→`tool.call`→`conversation.item.create`→`response.create`→`session.close`→`session.closed`）；确认 `conversation.item.create` 是否接受纯文本/图像消息（决定无音频时 MOSS 是否可 `degraded` 运行）；确认 Gemini Live 在无音频/文本输入+1FPS JPEG 下的行为。
- 退出：接口与工具 schema 评审通过；两厂商的“无音频最小可用路径”有明确结论（可行/不可行）。

### Phase 1：归一化接口 + 假 provider + 工具桥（无网络）
- 组件：新包 `internal/realtimelink`（`RealtimeProvider`/`RealtimeSession`/事件/能力/状态机）；`TaskOperator` 窄接口对接 `agentbackend`；工具桥 `ocu_run_task`/`ocu_get_status`/`ocu_stop`；能力对象 `extensions.realtime` 与状态摘要；`fake` 适配器与本地 WS 测试服务器。
- 验证（单测，纯内存）：假 provider 发 `tool.call` → `ocu_run_task` → 假 `RuntimeAdapter` 收到一次 `SubmitInput`/turn；重复 `call_id` 去重；`ocu_stop` → `Backend.Cancel` → 动作按边界取消、`partial/unknown` 不重放；确认等待期间工具调用不批准任何事；interrupt/queue 两策略；会话关闭清理；密钥不出现在任何日志/状态（用 `Secret` 断言）；`go vet`/`go test`/`gofmt`/`git diff --check`。
- 退出：假 provider 下前后台分工、打断、取消、确认语义全部通过；v0.1/旧路径零回归。

### Phase 2：真实 provider 文本+屏幕（`degraded`，无音频）
- 组件：`mosslive` 适配器（WS、H.264 Annex-B 屏幕、工具、`session.closed` 计量、60 分钟/预授权处理）；`gemini` 适配器（1 FPS JPEG、function calling、`store:false`）；媒体上行 fan-out（MF H.264 第二消费者；ImageBuffer JPEG 采样）；授权/指示器/门控接线；预算与 `MaxDuration`；Electron 实时会话状态与停止入口（additive）。
- 验证：
  - 假 WS 服务器端到端（不触网）：握手鉴权头、协商顺序、首帧关键帧、工具往返、`response.interrupted`、`session.close` 等待回执。
  - 真实设备：WGC 真实屏幕 + 真实 helper；overlay 排除 fail-closed 时停止上行；`control.pause`/确认/锁屏时停发并 `video.state enabled:false`；无落盘断言。
  - 真实 provider（凭据仅环境变量）：只读任务（例如“看一下当前窗口标题栏写了什么并告诉我”或由后台 turn 完成的只读观察）→ 模型调用 `ocu_run_task` → 后台 turn 完成 → 结果回到会话；断言无密钥入日志/证据；记录延迟、用量回执与失败原因；**能力报 `degraded` + `audio_unavailable`**。
- 退出：至少一个真实 provider 的“文本+屏幕+委派”链路通过；否则保持 `unavailable` 并记录原因。

### Phase 3：音频阶段 6（语音全双工）
- 前置：`02` §2.7 音频（WASAPI 麦克风/回环、Opus/PCM、设备选择、静音、权限与指示、错误恢复、不落盘）与独立音频授权。
- 组件：音频采集 16 kHz PCM 上行；24k/48k PCM 下行播放；播放进度回执（MOSS `playback.chunk.completed`/`playback.completed`）；语音 barge-in（`input.speech.started`/`response.interrupted`/`response.audio.stop`）；回声/降噪与停止即停播；Electron 麦克风指示与独立授权。
- 验证：真机麦克风/扬声器下的打断延迟、回环/回声、静音/拔插设备、停止 pill 立即静音并停止上行；隐私：未授权不打开设备；确认对话框期间不采集麦克风（或按评审策略）；真实 provider 语音任务端到端。
- 退出：语音全双工与 barge-in 在真实 provider 通过后，能力才可报 `available`（仍按实际 `limitations` 标注）。

### Phase 4：多适配器与运营化
- Qwen-Omni-Realtime（北京/新加坡、MCP/搜索、token 计量）、Doubao-Seed-Realtime-1.0（工具能力核实后）、OpenAI `gpt-realtime-2.1`（图像输入）；本地 `MiniCPM-o 4.5` 适配器 spike（仅当有 GPU 环境与 Windows 部署方案）。
- 成本面板/配额、区域选择、`runtime diagnostics`、自托管交互式 CI 的可选实时 smoke（凭据经 secret→env，无凭据则 skip 且如实报告）。

### 文档与索引更新清单
- 新增：`docs/design-docs/skydive-realtime/adr/0010-realtime-provider-bridge.md`（提案）；实现后 `docs/histories/2026-12/...`（按 `HISTORY_GUIDE` 命名与脱敏）。
- 更新：`docs/design-docs/skydive-realtime/README.md` 索引；`14-requirements-priorities.md` 登记需求与状态；`22-full-duplex-video-modality.md` 增加本文交叉引用（说明本文是模型接入层，`22` 是视频模态分层）；`02-media-pipeline.md` 音频/媒体上行消费者说明；`06-safety-and-consent.md` 实时上行授权与云端传输边界；`07-state-and-observability.md` 新指标；`13-protocol-v0.1.md` 不修改（v0.2 additive 扩展在 `rtproto`/对应设计文档说明）；`clients/electron/README.md` 若增加实时状态/授权入口；`docs/releases/` 在真实发布时补用户说明。

---

## 8. 风险与开放问题

1. **无音频阻塞**：MOSS/SeedRealtime 等以语音为主，纯文本+视频是否可用、是否仍按分钟计费【待定，Phase 0 spike】；若不可用，MOSS 只能等阶段 6，Gemini/Qwen 先上。
2. **MOSS 图像/文本消息**：模型卡称 Image 不支持，但 `conversation.item.create` 描述可写文本/图像消息；需实测确认能力与计费影响。
3. **MOSS H.264 协商**：`media.configured.data.video.stream` 实际参数、是否接受 MF 软件编码输出、首帧关键帧与重连后的编码器初始化需实测；硬件 MFT 仍 `degraded`。
4. **工具延迟与超时**：`ocu_run_task` 只受理不等待；但 provider 的 `sync` 工具若被模型用于 `ocu_stop`/状态查询，需保证在 2s 内返回；后台任务结果回传时机（用户正在说话时是否打断）需产品决策。
5. **后台 turn 完成时的播报**：`commentary.append`/主动 `response.create` 可能打断当前对话；默认策略【待定】：仅在用户停顿/下一轮时插入，还是立即播报（需可配置）。
6. **授权粒度**：屏幕持续上传 + 麦克风的授权文案、是否允许“记住该 provider”、区域/跨境提示，需要 `06` 隐私评审与本地化文案。
7. **数据留存**：各厂商留存/训练政策未核实；不得在 UI 承诺不保留。
8. **Gemini 价格与配额**：`gemini-live-duplex-1` 为 `v1beta`、官方称不适用 always-on；第三方价格需以官方计费页复核；免费层并发限制需实测。
9. **OpenAI 视频**：`gpt-realtime-2.1` 模型卡不支持视频；`gpt-live-1.2` 视频仅 WebRTC 且信息来自 changelog/社区；是否值得为 OpenAI 引入 WebRTC 客户端待评估（Go Pion 可做，但需处理鉴权/ICE）。
10. **本地开源模型**：MiniCPM-o 4.5 工具调用/确认桥、Windows 打包、GPU 需求与量化后的实时性未验证；供应链与模型许可（Apache-2.0 之外的声音克隆/用途条款）需法务确认。
11. **会话恢复**：MOSS 支持同 `session_id` 重连，但本设计首期不自动重连；是否需要“短暂断线恢复”需成本与状态一致性评审。
12. **`TurnPolicy` 与前台语义**：`queue` 下用户连续给两个任务时，前台模型应如何解释“排队中”；`interrupt` 抢占是否会丢失用户口述目标，需在提示与 UI 中明确。

---

## 9. 与 22 号文及半双工 L1 的关系

- [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md) 定义的是**视频模态分层**（L0 拉取 / L1 每 step 推送 / L2 原生全双工）与帧契约/采样/背压/安全原则；本文定义的是**实时模型提供方接入层**（会话、协议适配、工具委派、媒体上行、授权与计费）。两者在“帧如何从 WGC/ImageBuffer 到 provider”处对接：本文复用 `22` §3.5 的 `VideoFrame` 语义与 §4.4 的背压/降级原则，不新造帧模型；`22` 的 `VideoInputProvider`/`VideoInputSession` 可作为本文 `RealtimeProvider` 的底层视频输入实现之一，但本文首期不依赖其落地。
- **半双工 L1 推送帧** 是 `22` 的 Phase 1：`agentopenai` 在每次 `Generate` 的 `ProviderRequest.Context` 中附带采样帧，仍是逐 step 请求/响应，不需要音频、不改变 provider 协议。本文不修改、不阻塞该工作；L1 落地后，半双工路径本身即可获得“模型每步自动看屏”的可用性提升，而本文负责的是“持续会话 + 语音/打断 + 异步委派”的下一层能力。
- 本文不改变 `22` 中“音频属于独立阶段（`02` §2.7、阶段 6）”的边界；反而明确指出**音频是实时全双工的前置条件**，并把“无音频时只做 `degraded` 文本+屏幕”写成硬约束。

---

## 10. 参考来源

调研访问日期均为 **2026-12-22**；厂商自报性能/价格为厂商口径，未在本仓库验证。

- MOSS-Live 1.1 模型卡（计费、模态、60 分钟限制、快照）：https://platform.moss.cn/en/docs/models/moss-live-1.1
- MOSS-Live WebSocket 参考（连接/鉴权、事件、工具 sync/async、委派、`tagged-v1` 视频格式、关闭与用量回执）：https://platform.moss.cn/en/docs/reference/moss-live
- MOSS-Live WebRTC（仅语音 grants）：https://platform.moss.cn/en/docs/reference/moss-live-webrtc
- MOSS-Live 场景/连接方式对比：https://platform.moss.cn/en/docs/scenarios/moss-live
- MOSS-Live GitHub（架构、评测对比；无权重）：https://github.com/OpenMOSS/MOSS-Live
- OpenAI Realtime 指南：https://developers.openai.com/api/docs/guides/realtime
- OpenAI Realtime 模型能力（图像输入、`gpt-realtime-2.1`）：https://platform.openai.com/docs/guides/realtime-model-capabilities
- OpenAI `gpt-realtime-2.1` 模型卡（Video: Not supported）：https://platform.openai.com/docs/models/gpt-realtime-2.1
- OpenAI 定价：https://platform.openai.com/docs/pricing
- OpenAI API 变更日志（`gpt-live-1.2` 视频输入口径）：https://developers.openai.com/api/docs/changelog
- Gemini Live API 概览（`gemini-live-duplex-1`、全双工音视频）：https://ai.google.dev/gemini-api/docs/live-api
- Gemini Live API 能力指南（1 FPS 视频、barge-in、tools、`store:false`）：https://ai.google.dev/gemini-api/docs/live-api/capabilities
- Gemini Live API WebSocket 入门：https://ai.google.dev/gemini-api/docs/live-api/get-started-websocket
- Gemini Live Interactions API：https://ai.google.dev/gemini-api/docs/live-api/live-interactions
- Gemini API 定价（`gemini-live-duplex-1` 层级与 always-on 说明）：https://ai.google.dev/gemini-api/docs/pricing
- Gemini API 变更日志：https://ai.google.dev/gemini-api/docs/changelog
- 阿里云 Qwen-Omni-Realtime（模型、协议、工具/MCP、计费规则、区域）：https://help.aliyun.com/en/model-studio/realtime
- Qwen-Omni-Realtime WebSocket 接入：https://alibabacloud.com/help/en/model-studio/omni-realtime-websocket-access
- Qwen3-Omni GitHub（Apache-2.0、模态、流式、函数调用 cookbook）：https://github.com/QwenLM/Qwen3-Omni
- 火山引擎 Doubao-Seed-Realtime-1.0（≤2 FPS 摄像头/屏幕、视频帧/图片、搜图）：https://docs.volcengine.com/docs/doubao-voice/seedrealtime?lang=zh
- 火山引擎豆包语音接入必读（Seeduplex 全双工、WS JSON 事件、720p 共享窗口）：https://docs.volcengine.com/docs/doubao-voice/access-must-read?lang=zh
- 火山引擎豆包实时音视频通话模型产品页：https://www.volcengine.com/product/realtime-voice-model
- 智谱 GLM-Realtime 文档：https://docs.bigmodel.cn/cn/guide/models/sound-and-video/glm-realtime
- 智谱 GLM-Realtime SDK：https://github.com/MetaGLM/glm-realtime-sdk
- MiniCPM-o 4.5 概览（全双工音视频流、视频 10fps）：https://openbmb.cn/docs/en/models/minicpm-o/minicpm-o-4.5
- MiniCPM-o GitHub（Apache-2.0、9B、Demo、API）：https://github.com/OpenBMB/MiniCPM-V
- Kyutai Moshi（MIT 代码 / CC-BY 4.0 权重、语音全双工）：https://github.com/kyutai-labs/moshi
- Fixie Ultravox（MIT、Speech LLM）：https://github.com/fixie-ai/ultravox
- Step-Audio 2（Apache-2.0、音频 LLM、工具/搜索集成）：https://github.com/stepfun-ai/Step-Audio2
- GLM-4-Voice（端到端语音）：https://github.com/zai-org/glm-4-voice
- MiniMax 文档（未找到公开实时全双工 API）：https://platform.minimax.io/docs
- 第三方价格汇总（Gemini Live Duplex 1，**非官方，待核实**）：https://vercel.com/ai-gateway/models/google/gemini-live-duplex-1

> **2026-12-22 追加（Phase 1 核心已实现于 `internal/realtimelink`；其余阶段仍为提案/未实现）**：按用户指示“provider桥可以一并推进并行实现”，本文 Phase 1 的归一化接口 + 最小工具桥 + 既有 `agentbackend` 后台操作员适配已在新增 Go 包 `apps/OpenComputerUseWindows/internal/realtimelink/`（未暂存/未提交、纯增量、尚未被生产二进制 import）落地：
> - `types.go`：`RealtimeProvider`（`Name`/`Capabilities`/`Open`）、`RealtimeSession`（`SendUserText`/`SendToolResult`/`CancelResponse`/`Close`/`Events`）、可选 `TaskResultDeliverer`（`DeliverTaskResult`）、`RealtimeCapabilities`、`RealtimeSessionConfig`（`Model`/`Endpoint`/`Credential agentbackend.Secret`/`Instructions`/`Tools`/`Video`/`Audio`/`MaxDuration`）、`RealtimeVideoConfig`/`RealtimeAudioConfig`/`RealtimeToolSpec`/`RealtimeToolResult`/`RealtimeUsage`/`RealtimeEvent` 与事件常量、`TaskOperator` 窄接口（`SubmitTask`/`CancelTask`/`Status`/`Results`）、脱敏 `TaskStatus`/`TaskResult`。
> - `bridge.go`：`BridgeConfig{Provider,Operator,Session,MaxResultChars}`；`NewBridge` 校验（provider 必填、`maxResultChars` 默认 2000/范围 256..4096、音频启用拒绝 `phase6_not_implemented`、工具固定 `DefaultTools()`）；`Start`/`Close(ctx,reason)`（幂等）/`Status`（脱敏）/`Capabilities`/`SendUserText`/`CancelResponse`。工具集仅 `ocu_run_task`（`async_effect`、`read_only:false`、`objective` 1..4000）、`ocu_get_status`（`async_query`、`read_only:true`）、`ocu_stop`（`sync`、`read_only:false`），无底层 OS 动作工具；事件循环按 `CallID` 有界去重（256 FIFO）、单 worker 串行处理工具调用；`ocu_run_task` 单活跃任务、重复/活跃返回 `already_running` 与同一 `taskId` 且不重复提交、提交失败 `realtime/task_submit_failed`、受理返回 `taskId`/`accepted`；`ocu_get_status` 仅返回 `state`/`turnStatus`/`queuedInputs`/`awaitingConsent`/`hasActiveAction`；`ocu_stop` 取消后台任务并返回 `cancelled`、不关闭会话；`tool.cancel`/`session.closed` 取消匹配/活跃任务；后台结果归一化（未知状态→`failed`、`FinalAnswer` 按 `MaxResultChars` 截断、`ErrorMessage` ≤512、控制字符清洗），经 `TaskResultDeliverer` 或回退有界 `[background task <id> <status>]` 文本交付；能力非法/空 status 归一 `unavailable`/`invalid_capabilities`。
> - `backend_operator.go`：`BackendTaskOperator` 适配既有 `agentbackend.AgentBackend` + `<-chan agentbackend.TurnResult` 到 `TaskOperator`（提交/取消/脱敏状态映射、`completed`/`failed`/`cancelled`/`superseded` 结果映射、幂等 `Close`、构造校验；不关闭 backend）。
> - 测试：`bridge_test.go`、`backend_operator_test.go`（假 provider/session/operator 纯内存）；`go test ./internal/realtimelink -count=1` 通过（6.072s）。
>
> **未实现/限制（诚实）**：真实 MOSS-Live/Gemini/Qwen WS/WebRTC 适配器；媒体上行（H.264 Annex-B/JPEG fan-out）；Electron 实时 UI/授权/指示器；host CLI 接线（`cmd/skydive-agent-host` 未接入）；v0.2 `extensions.realtime` 能力/状态字段；音频阶段 6；真实 provider 测试（无密钥/无网络调用）；全量 Go 测试/legacy 由 Orchestrator 重跑。未修改既有 `agentbackend`/`agentopenai`/`rtproto`/`runtimecmd` 语义与冻结协议；真机/桌面/E2E 测试按用户要求暂停（用户正在使用电脑）。本文对 Phase 2+ 真实 provider 仍为设计提案，能力不得报 `available`。详见 [`20261222-1210-skydive-realtime-bridge-core.md`](../../histories/2026-12/20261222-1210-skydive-realtime-bridge-core.md)。

> **2026-12-22 20:26 追加（Phase 2 provider 适配器已实现：`internal/realtimelink/mosslive` 与 `internal/realtimelink/gemini`；仅本地假 WS 单测）**：按用户指示“你可以继续自行推进，但是不要进行实机测试”，在 Phase 1 桥之上新增两个适配器包（未暂存/未提交；未做真实设备/网络 provider 测试、未用真实 API key）：
> - 依赖：`go.mod` 新增直接依赖 `github.com/coder/websocket v1.8.15`（`go` 指令保持 `1.24.0`；`go.sum` 2 行；其他版本不变）。
> - `types.go` 追加：有界 `Error{Code,Message}`、`VideoCodecH264AnnexB`/`VideoCodecJPEG`、`SourceScreen`/`SourceCamera`、`RealtimeUsage.TotalMs`、`RealtimeVideoFrame{Source,Codec,Data,KeyFrame,CaptureSamples}`、可选 `VideoFrameSender{SendVideoFrame}`/`VideoStreamController{SetVideoEnabled}`。
> - `mosslive`：默认端点 `wss://api.mosi.cn/v1/realtime`、模型 `moss-live-1.1`、Name `moss-live`；能力 `degraded`/`audio_unavailable`/`ws`/H.264 Annex-B 视频 maxFps 10/工具+异步/60 分钟，limitations `audio_unavailable`/`screen_upload_cloud`/`no_vp8_vp9_encoder`/`real_provider_unverified`。握手：`Authorization（Bearer 凭据）` 头（不记录/错误脱敏）+ `?model=` → `attach_session`（`delegation:none`）→ `session_attached` → `session.update`（工具映射 `execution_mode`/`read_only`、instructions ≤16000）→ `session.updated`（error 空）→ 视频时 `media.mode tagged-v1` + `media.configure video.stream h264` → `media.configured`（协商 `h264`）→ `video.state enabled`；超时默认 15s。读循环：`response.function_call_arguments.done`/`response.done` 去重（256）→ `tool.call`；`function_call_output` 的 `conversation.item.created` → `response.create {call_ids}`；转写/`interrupted`/`error`→`realtime/moss_<code>`；`session.closed` usage → `usage`+`session.closed`；二进制消息忽略（音频阶段 6）。`SendUserText`→`conversation.item.create`+`response.create`（固定 instructions）；`SendToolResult`→`function_call_output`；`CancelResponse`→`response.cancel`；实现 `TaskResultDeliverer`（`session.commentary.append` ≤2000 runes）、`VideoFrameSender`（10 字节 tagged-v1 头 `0x06`/`0x05`、LE capture samples、keyframe 位；启用后首帧须关键帧；单帧 ≤4 MiB；仅整帧不分片）、`VideoStreamController`（`video.state`）；`Close` 发送 `session.close`、最多等 5s `session.closed` 回执后 1000 关闭、幂等。
> - `gemini`：默认模型 `gemini-live-1`、端点 BidiGenerateContent WS、Name `gemini`；能力 `degraded`/`audio_unavailable`/`ws`/JPEG 视频 maxFps 1/工具+异步，limitations 含 `duplex_model_requires_live_interactions`。拨号 `?key=<secret>`（错误脱敏）；`setup`（`models/<model>`、`responseModalities:["TEXT"]`、systemInstruction、functionDeclarations）→ `setupComplete`；读循环映射 `serverContent` 转写/文本/`interrupted`、`toolCall`/`toolCallCancellation`、`usageMetadata`、`goAway`→`realtime/gemini_goaway`、`error`→`realtime/gemini_<status>`、关闭；`SendUserText`→`realtimeInput.text`；`SendToolResult`→`toolResponse.functionResponses`；`CancelResponse`→`clientContent.turnComplete`；`SendVideoFrame`→`realtimeInput.video` base64 JPEG（≤4 MiB）；`SetVideoEnabled` 本地门控；`Close` 1000 幂等。**诚实边界**：`gemini-live-duplex-1` 由 Live Interactions API（`/v1beta/interactions/live`）提供而非 BidiGenerateContent；本适配器面向 BidiGenerateContent 模型，Live Interactions 适配器未实现。
> - `rtproto` additive 静态能力 `extensions.realtime`：`status:"degraded"`、`reason:"not_configured"`、`transport:"ws"`、`providers:["moss-live","gemini"]`、`audioInput:false`/`audioOutput:false`、`videoInput:{status:"degraded", reason:"host_wiring_not_implemented", codecs:["h264_annexb","jpeg"], maxFps:10, streamingInput:true, duplex:false, memoryOnly:true, notForActionValidation:true}`、`tools:{delegate,status,stop,async,names:["ocu_run_task","ocu_get_status","ocu_stop"]}`、`maxSessionMinutes:60`、`limitations:["audio_unavailable","host_wiring_not_implemented","real_provider_unverified","screen_upload_cloud"]`；无 v0.1 变更。
> - 测试：`mosslive_test.go`/`gemini_test.go` 使用本地 `httptest` + `coder/websocket` 假 WS 服务器（鉴权/握手/工具往返/视频帧/usage/关闭/错误与密钥泄漏等，含 `Bridge`+MOSS 适配器+假 operator 端到端）；Orchestrator 已通过 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过（`realtimelink` 1.018s、`realtimelink/gemini` 0.438s、`realtimelink/mosslive` 17.173s）、legacy `TestLegacyMCP` 通过（0.663s）；`go test -race` 未跑（CGO disabled）。
> - **未实现/限制**：媒体上行 fan-out（WGC H.264 第二消费者/`ImageBuffer` JPEG 采样）；host CLI 接线（`cmd/skydive-agent-host` 未接入）；Electron 实时 UI/授权/指示器；音频阶段 6；真实 provider 网络 E2E/验证；Gemini Live Duplex 1 Live Interactions 适配器；Qwen/OpenAI/Doubao 适配器；MOSS 固定 `response.create.instructions` 待真实 provider 验证；MOSS 视频仅整帧、4 MiB 上限；Gemini key 置于查询串为文档化做法但非最理想；能力保持 `degraded`/`not_configured`，不报 `available`；`extensions.realtime` 仅静态能力，host runtime 尚未暴露实时会话状态。详见 [`20261222-2026-skydive-realtime-provider-adapters.md`](../../histories/2026-12/20261222-2026-skydive-realtime-provider-adapters.md)。

> **2026-12-22 23:40 追加（两条路：库层全双工音频/上行代码完成，不做真实测试；半双工真实 E2E 复验通过）**：
> - **全双工库层（Lane 1，仅单测）**：`internal/realtimelink` 补齐音频协议与视频上行库：`types.go` 追加 PCM16 常量（输入 16k/输出 48k）、`RealtimeAudioFrame`/`RealtimeAudioChunk`/`RealtimeAudioStop` 与可选接口 `AudioFrameSender`/`AudioChunkSource`/`AudioStopSource`/`AudioPlaybackReporter`；`Bridge` 音频校验改为基于能力（仅 provider 声明 `AudioInput && AudioOutput` 时允许 `Audio.Enabled`），新增 `SendVideoFrame`/`SetVideoEnabled`/`SendAudioFrame`/`AudioChunks`/`AudioStops`/`ReportPlaybackChunk`/`ReportPlaybackCompleted`/`ReportPlaybackStopped`（错误码 `realtime/video_unavailable`/`realtime/audio_unavailable`）；`mosslive` 与 `gemini` 新增 `Provider.EnableAudio`（默认 false 保持 `audio_unavailable`；为 true 时能力仍 `degraded`/`audio_pipeline_not_implemented`），MOSS 音频走 `tagged-v1` `0x00` PCM16 16k 上行、`response.audio.context`+二进制配对为 48k `RealtimeAudioChunk`（有界 32）、`response.audio.stop`/`interrupted` 发 `RealtimeAudioStop`（有界 16）、播放回执 `playback.chunk.completed`/`playback.completed`/`playback.stopped`；Gemini 音频走 `setup` `responseModalities:["AUDIO"]`+转写配置、`realtimeInput.audio`（`audio/pcm;rate=16000`）与 `inlineData` 解码（默认 24k，`interrupted` stop）。新增 `internal/realtimelink/uplink`：有界队列（默认 4，1..32）、单发送 goroutine、非阻塞 `Push`、`MaxFPS`、`RequireKeyFrame`、溢出丢最旧、脱敏 `Stats`、`SetEnabled` 清队列/`Close` 幂等，以及从 `rtmedia.ImageBuffer.Latest()` 采样 JPEG 的 `Sampler`（1..30 FPS、按 `frameID` 去重、仅内存）。单测：`TestBridgeAudioCapabilityAndForwarding`、`TestMossLiveAudioProtocol`、`TestGeminiAudioProtocol`、`uplink_test.go`；已通过 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过（`realtimelink` 5.787s、`gemini` 5.660s、`mosslive` 5.709s、`uplink` 5.568s）、legacy `TestLegacyMCP` 通过（0.097s）；`go test -race` 未跑（CGO disabled）。**未实现/未验证**：host WASAPI 采集/播放（阶段 6）、Electron 麦克风授权/指示器、runtime/host 实时接线、WGC H.264/`ImageBuffer` 到 host 的媒体上行 fan-out、Electron 实时会话 UI/停止入口、真实 provider 验证、MOSS 音频真机行为；能力保持 `degraded`/`not_configured`，不报 `available`；`uplink` 尚未接入 runtime/host；**未做真实设备/网络 provider 测试、未用真实 API key**。详见 [`20261222-2340-skydive-full-duplex-audio-uplink.md`](../../histories/2026-12/20261222-2340-skydive-full-duplex-audio-uplink.md)。
> - **半双工真实 E2E（Lane 2）**：`scripts/tests/skydive/stub-frame-push.mjs` 清理阶段改用 `lib/harness.mjs` 的 `splitUnrelatedNpmMcpProcesses` 过滤无关 npm `open-computer-use.exe mcp` 进程（绝不杀死，记录 `remainingUnrelatedNpmMcpProcesses`，`cleanupOk` 仅检查自有进程）；重建 ignored `dist/windows/amd64/skydive-agent-host.exe`；真实证据（仓库外 OS 临时目录、不提交）：`frame-push-window-final2-20261222-233751`（`passed=true failedChecks=[]`，window 3000ms/3 帧，`providerSteps=2`/`imagesRequested=2`/`imagesReceived=6`，清理 OK）、`frame-push-off-final2-20261222-232744`（0 图片请求/0 图片部分）、`frame-push-latest-final-20261222-232627`（2 请求/2 帧）、`stub-batch-actions-final2-20261222-232835`（回归，`providerSteps=2`）。首次 `off` 因无关 npm MCP 进程导致 `cleanupOk` 误报已修复重跑；首次 batch 因原生采集授权对话框竞态 `media/denied` 重试通过（非产品缺陷）。无真实模型 E2E（`OCU_MODEL_API_KEY` 缺失）；`node --check` exit 0。详见 [`20261222-2340-skydive-half-duplex-real-e2e.md`](../../histories/2026-12/20261222-2340-skydive-half-duplex-real-e2e.md)。


> **2026-12-23 01:05 追加（host 交互实时前台 + Electron 音轨直连接线完成；仅单测/静态检查，无真实 provider/E2E）**：按用户要求继续全双工/完整音轨输入：`cmd/skydive-agent-host` 在 `--interactive` 下支持 `--realtime-provider moss-live|gemini` + `--realtime-audio`（`modes_realtime.go`），经 `realtimelink.Bridge` + `BackendTaskOperator` 输出 `CAPABILITIES`/`REALTIME_EVENT`/`AUDIO`/`AUDIO_STOP` 并处理 stdin `text`/`audio`/`playback`/`cancel`/`quit`；文本模式与一次性 `--task` 不变。Electron 日常面板按 `CAPABILITIES.audioInput===true` 启用 `#daily-voice-toggle`（16 kHz PCM16 麦克风上行、`AUDIO` 顺序播放/回执、`AUDIO_STOP`、`REALTIME_EVENT` 转写），主进程窄 IPC + 仅主窗口 audio-only `media` 权限边界；不支持时回退文本。真实 MOSS/Gemini 网络与设备未验证（无实时凭据），能力不报 `available`；未接入 WASAPI/视频上行 fan-out/打包。验证：`gofmt` clean、`go vet ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、全量 `go test ./... -count=1 -timeout 300s` exit 0、`node --check` 改动文件 exit 0、Node 153/153、`git diff --check` exit 0、密钥/绝对路径扫描 clean；`dist/` 未改动、未更新 npm/全局安装。详见 [`24-daily-use.md`](24-daily-use.md) 与 [`20261223-0105-skydive-full-duplex-audio-and-frame-push.md`](../../histories/2026-12/20261223-0105-skydive-full-duplex-audio-and-frame-push.md)。
