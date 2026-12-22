## [2026-12-22 12:06] | Task: 实时全双工模型调研与接入设计文档（23 号文，仅设计提案）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求（中文）：“请你搜索是否有类似的模型可用，无论是否开源。并选择一个合理的实现来让我们的skydive可以接入这些模型，提高可用性，编写相关文档。让Subagent去做吧，我们继续推进半双工的实现。” 即调研与 MOSS-Live 类似的全双工实时音视频交互模型（开源与商用），给出 Skydive 接入的实现选择，并产出设计文档；另一 lane 继续半双工 L1 推送帧实现。

### 🛠 Changes Overview
**Scope:** 仅文档：新增 `docs/design-docs/skydive-realtime/23-realtime-model-integration.md`（完整设计提案），并在设计索引/需求/基线/架构/执行计划/测试 README 中追加 2026-12-22 引用与状态。**未修改任何 Go/JS/测试/协议代码；未调用任何真实模型或 provider API；未使用任何密钥；未暂存/提交。**

### 调研范围与口径
- 访问日期 2026-12-22，来源为公开官方文档/检索结果；所有厂商能力、价格、延迟与基准均为公开口径或厂商自报，**未在本仓库验证**；第三方汇总价格标注为待核实。
- 开源/自托管候选：MiniCPM-o 4.5（9B，Apache-2.0，原生全双工音视频，有 API/Demo，工具调用未见官方说明）、Qwen3-Omni-30B-A3B（Apache-2.0，音视频理解+流式语音+函数调用 cookbook，需高端 GPU）、Kyutai Moshi（MIT 代码/CC-BY 4.0 权重，仅音频）、Fixie Ultravox（MIT，语音理解 Speech LLM，无全双工/视频）、Step-Audio 2 mini（Apache-2.0，仅音频+工具/搜索）、GLM-4-Voice（仅音频）；Baichuan-Omni/Freeze-Omni/VITA 等研究模型未逐一核实；OpenMOSS MOSS-Live **无开源权重**。
- 商用候选：MOSS-Live 1.1（WS `/v1/realtime`，`tagged-v1` 屏幕视频 H.264 Annex-B/VP8/VP9，sync/async 工具与 client/server 委派，WebRTC grants 仅语音，60 分钟/连接，活跃语音 ¥0.25/分钟、音视频 ¥0.40/分钟、待机 ¥0.05/¥0.08/分钟）、Gemini Live Duplex 1（`v1beta`，1 FPS 摄像头/屏幕，WS/WebRTC，免费+付费层，官方称不适用 always-on）、Qwen-Omni-Realtime（`qwen3.8-omni-flash-realtime`，WS/WebRTC/AOQ，视频+工具+MCP，北京/新加坡，token 计费）、Doubao-Seed-Realtime-1.0（WS，≤2 FPS 屏幕/摄像头，工具能力待核实）、OpenAI `gpt-realtime-2.1`（图像输入、模型卡不支持视频；`gpt-live-1.2` 视频输入口径来自 changelog/社区）、智谱 GLM-Realtime（WS 音视频，较旧，工具未证实）；MiniMax 未找到公开实时全双工 API；百度/腾讯/讯飞未逐一核实。

### 推荐结论（写入 23 号文）
- 在 Go 宿主侧新增**归一化实时 Provider 桥**（可选接口，不改 `ModelProvider.Generate`，不改 v0.1/v0.2 冻结语义），采用“**前台实时会话 + 既有 `agentbackend` 作为后台操作员**”：实时模型只调用少数受控工具（`ocu_run_task`/`ocu_get_status`/`ocu_stop`），真正 `observe`/动作/确认/单执行器仍走现有安全链路。
- 首个适配器：**MOSS-Live 1.1 WS**（仓库 WGC→MF H.264 Annex-B 匹配其屏幕视频；异步工具/客户端委派匹配前后台分工；Go 宿主可直接带鉴权头连 WS，不需要 Node SDK）。第二适配器：**Gemini Live**（1 FPS JPEG 匹配 ImageTap）。`agentopenai` 半双工保持默认回退。
- **音频阶段 6 是语音全双工前置**：当前 `audio: unavailable (phase6_not_implemented)`，首期只能做“文本+屏幕+工具委派”的 `degraded` 形态，不宣称语音打断/barge-in。
- 拒绝替代方案：OpenAI Realtime 兼容本地网关（仓库无该客户端，只增进程与端口面）、MOSS 专用硬编码、首期本地开源模型服务（GPU/Python/Windows 打包/工具与确认桥缺失）、纯语音伴侣。

### 验证命令与结果
- 文档 diff 已扫描：无绝对机器路径、无 API key/鉴权凭据或密钥前缀。
- `git diff --check`：exit 0。
- 未运行任何模型调用、桌面或 E2E；设计提案未实现，能力不得报 `available`。

### 残余限制
- 23 号文为**设计提案（2026-12-22），未实现**；无 ADR 定稿、无协议字段冻结、无代码/测试。
- 模型调研为公开资料检索，未做真实 provider 连通性/延迟/价格验证；部分厂商工具调用/价格/协议细节标注待核实。
- 与半双工 L1 推送帧 lane 相互独立：L1 已实现（见 `20261222-1205-skydive-half-duplex-frame-push.md`）；23 号文的实时桥不依赖 L1。

> **2026-12-22 12:10 追加（Phase 1 核心已实现，覆盖上文“未实现/无代码”表述中的 Phase 1 部分；其余阶段仍为提案）**：用户指示“provider桥可以一并推进并行实现”后，新增 Go 包 `apps/OpenComputerUseWindows/internal/realtimelink/`（`types.go`/`bridge.go`/`backend_operator.go` + 测试；纯增量、尚未被生产二进制 import）：归一化 `RealtimeProvider`/`RealtimeSession`/可选 `TaskResultDeliverer`、`TaskOperator` 窄接口与脱敏 `TaskStatus`/`TaskResult`；`Bridge` 固定最小工具集 `ocu_run_task`/`ocu_get_status`/`ocu_stop`（无底层 OS 动作工具）、`CallID` 去重、单 worker、单活跃后台任务（`already_running` 不重复提交）、结果截断/清洗与 `TaskResultDeliverer`/文本回退、音频启用拒绝 `phase6_not_implemented`；`BackendTaskOperator` 适配既有 `agentbackend.AgentBackend` + `TurnResult` 通道。定向测试 `go test ./internal/realtimelink -count=1` 通过（6.072s）；真实 MOSS-Live/Gemini/Qwen 适配器、媒体上行、Electron 实时 UI/授权/指示器、host CLI 接线、v0.2 `extensions.realtime`、音频阶段 6 与真实 provider 测试仍未实现；真机/E2E 按用户要求暂停。详见 `20261222-1210-skydive-realtime-bridge-core.md`。
