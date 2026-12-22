## [2026-12-22 12:10] | Task: 实时 Provider 桥 Phase 1 核心实现（internal/realtimelink：归一化接口 + 工具桥 + backend 操作员适配）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户在 23 号文设计提案后指示“provider桥可以一并推进并行实现”，即在半双工 L1 推送帧 lane 之外并行推进 `docs/design-docs/skydive-realtime/23-realtime-model-integration.md` 的 Phase 1 核心（归一化实时 Provider 接口、最小工具桥、既有 `agentbackend` 作为后台操作员）。本轮工作期间用户因正在使用电脑而暂停真机/桌面测试，仅继续单元测试与文档/提交准备工作。

### 🛠 Changes Overview
**Scope:** 新增 Go 包 `apps/OpenComputerUseWindows/internal/realtimelink/`（未暂存/未提交，纯新增，尚未被任何生产二进制 import）；未修改既有 `agentbackend`/`agentopenai`/`rtproto`/`runtimecmd`/`runtime.ps1` 语义；未改冻结 v0.1/v0.2 协议；未改 Electron/测试脚本。

**Files (new package):**
- `types.go`：`RealtimeProvider`（`Name`/`Capabilities`/`Open`）、`RealtimeSession`（`SendUserText`/`SendToolResult`/`CancelResponse`/`Close`/`Events`）、可选 `TaskResultDeliverer`（`DeliverTaskResult`）、`RealtimeCapabilities`、`RealtimeSessionConfig`（`Model`/`Endpoint`/`Credential agentbackend.Secret`/`Instructions`/`Tools`/`Video`/`Audio`/`MaxDuration`）、`RealtimeVideoConfig`、`RealtimeAudioConfig`、`RealtimeToolSpec`、`RealtimeToolResult`、`RealtimeUsage`、`RealtimeEvent` 与事件常量（`session.ready`/`user.transcript`/`assistant.text`/`tool.call`/`tool.cancel`/`response.interrupted`/`usage`/`error`/`session.closed`）；`TaskOperator` 窄接口（`SubmitTask`/`CancelTask`/`Status`/`Results`）、`TaskStatus`（脱敏摘要）、`TaskResult`；常量 `DefaultMaxResultChars=2000`（256..4096）、`MaxObjectiveChars=4000`、`MaxTrackedCallIDs=256`、`MaxToolQueue=64`。
- `bridge.go`：`BridgeConfig{Provider,Operator,Session,MaxResultChars}`；`NewBridge` 校验（provider 必填、`maxResultChars` 默认 2000/范围 256..4096、音频启用直接拒绝 `phase6_not_implemented`、工具固定为 `DefaultTools()`）；`Bridge.Start`/`Close(ctx,reason)`（幂等）/`Status`（脱敏）/`Capabilities`/`SendUserText`/`CancelResponse`。`DefaultTools()` 固定最小工具集：`ocu_run_task`（`async_effect`、`read_only:false`、`objective` 1..4000 严格 JSON 参数）、`ocu_get_status`（`async_query`、`read_only:true`、无参数）、`ocu_stop`（`sync`、`read_only:false`、无参数）；**不暴露任何底层 OS 动作工具**。事件循环按 `CallID` 有界去重（256 FIFO），工具调用入单 worker 队列串行处理；`ocu_run_task` 同一时刻只允许一个活跃后台任务，重复/活跃时返回 `already_running` 与同一 `taskId` 且不重复提交，提交错误返回 `realtime/task_submit_failed`，受理返回 `taskId`/`status:"accepted"`；`ocu_get_status` 返回脱敏 `state`/`turnStatus`/`queuedInputs`/`awaitingConsent`/`hasActiveAction`（绝不含 objective/prompt/屏幕）；`ocu_stop` 调 `operator.CancelTask`、清空活跃任务并返回 `cancelled`，**不关闭会话**；未知工具/非法参数返回固定错误码的 `failed`；`tool.cancel` 取消匹配的活跃任务；`session.closed` 取消活跃任务并关闭桥。后台 `TaskResult` 归一化（未知状态→`failed`），`FinalAnswer` 按 `MaxResultChars` 截断、`ErrorMessage` ≤512、控制字符清洗；结果经可选 `TaskResultDeliverer` 交付，否则回退为有界 `[background task <id> <status>]` 文本 `SendUserText`。`usage`/`error` 事件脱敏记录；`Status()` 返回 provider/model/能力/活跃任务/工具调用计数/完成任务计数/`lastErrorCode`/`lastUsage`，不含 prompt/objective/凭据；能力对象非法/空 status 归一为 `unavailable`/`invalid_capabilities`。
- `backend_operator.go`：`BackendTaskOperator` 适配既有 `agentbackend.AgentBackend` + `<-chan agentbackend.TurnResult` 到 `TaskOperator`：`SubmitInput`/`Cancel`/`Status` 映射（`State`/`TurnStatus`/`QueuedInputs`/`AwaitingConsent`/`HasActiveAction`），结果泵把 `TurnStatus` `completed`/`failed`/`cancelled`+`superseded` 映射为 `TaskResult` 及错误码/消息；`Close` 幂等停止结果泵；构造校验 backend 与结果通道非 nil；不关闭 backend。
- `bridge_test.go`、`backend_operator_test.go`：假 provider/session/operator 纯内存测试（见下）。

### 测试与验证
- `go test ./internal/realtimelink -count=1`：通过（6.072s）。覆盖：run/status/stop/去重/`already_running`/结果截断与交付/usage/error/状态脱敏/关闭；非法参数/未知工具/operator 为 nil；配置校验/音频拒绝/能力归一/`SendUserText`/`CancelResponse`；无 `TaskResultDeliverer` 时的有界文本回退；`tool.cancel` 与 `session.closed` 取消任务；backend 操作员的提交/取消/状态映射、completed/failed/cancelled/superseded 结果映射、`Close` 幂等/通道关闭/校验错误。
- 全量 `go vet`/`go build`/`go test ./internal/...`/legacy `TestLegacyMCP` 由 Orchestrator 统一重跑（本记录只声明定向包测试通过）。
- `git diff --check` exit 0；文档 diff/新 history 扫描无绝对机器路径、无 API key/鉴权凭据或密钥前缀。

### 残余限制
- **未实现**：真实 MOSS-Live/Gemini/Qwen WS/WebRTC 适配器；媒体上行（H.264 Annex-B / JPEG fan-out）；Electron 实时 UI/授权/指示器；host CLI 接线（`cmd/skydive-agent-host` 未接入 `realtimelink`）；v0.2 `extensions.realtime` 能力/状态字段；音频阶段 6；真实 provider 测试（无密钥、无网络调用）。
- 新包为纯增量且**尚未被生产二进制 import**；既有半双工 `agentopenai`/`agentbackend` 默认行为与 v0.1/v0.2 协议不变。
- 真机/桌面/E2E 测试本轮按用户要求暂停（用户正在使用电脑），未运行 Electron/runtime/WGC 测试。
- 设计提案（23 号文）状态对真实 provider 阶段仍成立；能力不得报 `available`。详见 `docs/design-docs/skydive-realtime/23-realtime-model-integration.md`。
