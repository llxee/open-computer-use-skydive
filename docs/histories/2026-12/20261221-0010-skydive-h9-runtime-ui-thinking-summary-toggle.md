## [2026-12-21 00:10] | Task: 实现 H-9 runtime/UI 思维摘要开关纵向切片（仅静态/单测）

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `deepseek-v4.1-flash`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求在既有 H-9 host CLI `--thinking-summary auto|off` 基础上，补齐 runtime 与 Electron 参考宿主的思维摘要显示开关纵向切片：runtime v0.2 能力/闭合 schema RPC/通知与状态过滤、host CLI 知晓 runtime 策略与 allowlisted limitation、Electron 本地开关与 runtime 同步/立即过滤且不恢复或伪造摘要、只读状态 overlay 仍无控件；不新增落盘配置/持久化或 OS 输入/consent 语义，保持 H-10/H-11 能力键与 v0.1/legacy 不变；仅静态与单元验证，不运行真实桌面/Electron/WGC/真实模型 E2E，不改 `runtime.ps1` 或重建 dist。（压缩/脱敏摘要，基于未提交共享工作树代码）

### 🛠 Changes Overview
**Scope:** `apps/OpenComputerUseWindows/internal/{rtproto,runtimecmd}`、`apps/OpenComputerUseWindows/cmd/skydive-agent-host`；`clients/electron/src/{overlay/llm-status-model.mjs,main.js,preload.cjs,renderer/index.html,renderer/renderer.js}`、`scripts/node-repl/{llm-status-overlay.test.mjs,thinking-summary.test.mjs}`；文档 `docs/histories/2026-12/`、`docs/design-docs/skydive-realtime/`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md`。未改 `runtime.ps1`、v0.1 冻结文档/协议或旧路径；无新 E2E 脚本或 dist 构建物。

**Key Actions:**
- **`internal/rtproto/version.go`（additive 静态能力）**：`extensions.overlay.thinkingSummaryControl = {default:"auto", values:["auto","off"], scope:"runtime", persisted:false}`，保留 H-10/H-11 既有键（`messageId`/`messageRevision`/`messageIdempotency`/revision 与幂等上限键、`zeroFrameDegradedMetadata` 等）；`rtproto_test.go` 断言该能力对象与既有键。
- **Runtime 策略与 RPC（`runtimecmd/serve_windows.go`、`protocol_server.go`、`rt_overlay_windows.go`、`rt_capabilities_windows.go`、`rt_thinking_summary_windows_test.go`）**：`pipeServer.thinkingSummaryPolicy` 由 `s.mu` 保护，默认 `auto`，仅内存、进程存活期间跨 session stop/start 保留，进程重启重置 `auto`，不读写磁盘配置。`protocol_server.go` 在 UI-role 分发新增 `ui.setThinkingSummary`；`handleUISetThinkingSummaryRequest` 闭合参数 `{version:1, policy:"auto"|"off"}`，闭合结果 `{ok:true, version:1, policy, applied, limitations}`（`limitations` 恒为数组：`auto` 为 `[]`、`off` 为 `["thinking_summary_unavailable"]`；仅策略变化时 `applied:true`，重复同值 `applied:false` 且不发通知）。策略变化时向 UI 连接广播闭合通知 `ui.overlayThinkingSummary {version:1, policy, limitations}`；UI-role 即使无活动会话也接受（可在任何会话协商前设置 runtime 策略，但不影响 v0.1 capabilities/协议），其他角色/controller 与应用到活动 v0.1 会话的调用均返回 `protocol/unsupported_method`。锁纪律：使用既有 UI 连接快照/发送 helper（`uiConnsSnapshotLocked`/`sendUIToUIList`，由既有 H-10 锁序修复引入，本次未修改该 helper）；`s.mu` 下仅快照 UI 连接，释放后发送（不持 `s.mu` 写通知，避免锁反转）。
- **`overlay.status`（`rt_overlay_windows.go`）**：请求闭合 schema 不变（`version`/`phase`/`thinkingSummary`/`turnId`/`step`/`seq`/`updatedAt`），读取当前策略；策略为 `off` 时不向 `ui.overlayStatus` 通知转发 `thinkingSummary`（即使请求携带），保留 `phase`/`turnId`/`step`/`seq`/`updatedAt` 等既有元数据；`auto` 下既有校验/脱敏/长度限制/仅 `thinking` 阶段转发逻辑不变；无论何种策略都不伪造摘要。结果 additive 新增 `thinkingSummaryPolicy` 与 `limitations`；`ui.overlayStatus` 通知 schema 不变。
- **v0.2 动态能力（`rt_capabilities_windows.go`）**：仅 v0.2 扩展视图动态写入 `extensions.overlay.thinkingSummaryPolicy`（当前策略）；策略 `off` 时向 `extensions.limitations` 追加 `{code:"thinking_summary_unavailable", severity:"info", message:"Thinking summary display is disabled by the runtime overlay setting; the thinking phase is still shown."}`；克隆 maps/slices，不修改共享静态模板；v0.1 初始化/运行时能力与 limitations 不变。
- **Host CLI（`cmd/skydive-agent-host/main.go`）**：保留既有 `--thinking-summary auto|off`（默认 `auto`，非法值 exit 2）；新增线程安全 `runtimeThinkingSummaryState` 学习 `overlay.status` 结果中的 additive 字段：仅接受 `thinkingSummaryPolicy` 为 `auto`/`off` 与 `limitations` 中白名单 `thinking_summary_unavailable`，未知/畸形/旧 runtime 缺失字段忽略且不改变状态。有效策略在 host CLI `off` 或 runtime 报 `off` 时为 `off`；`overlayStatusParams(snapshot, policy...)` 保持可变参数兼容旧默认 `auto`，`off` 时省略 `thinkingSummary` 但保留 `phase`/`turnId`/`step`/`seq`/`updatedAt`；最终 `hostResult` 的 `thinkingSummaryPolicy` 为有效策略，`limitations` 去重合并 `thinkingSummaryLimitations(hostPolicy, reasoning)`（host `off` 或归一化 `reasoning_effort=none`）与 runtime 白名单 limitation；策略 `off` 即使 runtime 未附带原因也必报 `thinking_summary_unavailable`；从不伪造/恢复摘要。限制：host 仅从成功的 `overlay.status` 结果学习 runtime 策略；若退出前没有状态调用，只报告 host CLI/reasoning 策略与自身 limitation。
- **Electron 模型（`overlay/llm-status-model.mjs`）**：导出冻结 `LLM_THINKING_SUMMARY_POLICIES=['auto','off']`、严格 `validateThinkingSummaryPolicy`（非精确字符串返回 `null`）、纯函数 `applyLlmThinkingSummaryPolicy(status, policy)`（`off` 返回 `thinkingSummary:null` 的副本，`auto` 原样返回，非法策略/非对象返回 `null`，不恢复/不伪造摘要）；`describeLlmOverlayStatus` 不变，`off` 后仍显示精确标签“思考中”且摘要为空。
- **Electron main（`main.js`）**：`UI_REQUEST_METHODS` 增加 `ui.setThinkingSummary`；内存态默认 `auto`、`runtimeSynced=false`；闭合结果校验（恰为 `ok/version/policy/applied/limitations` 五键、`version:1`、`ok:true`、布尔 `applied`、limitation allowlist 仅 `thinking_summary_unavailable`）与闭合通知校验（恰为 `version/policy/limitations` 三键、`version:1`）；UI 连接/策略变化时单飞合并（latest-wins coalesced）同步，5s 超时，失败标记 `runtimeSynced=false` 且不自动重试循环；处理 `ui.overlayThinkingSummary` 通知更新本地策略/limitations/已同步状态。`applyLlmOverlayStatus` 在去重/存储/发送前按本地策略过滤。切到 `off` 时立即重新过滤已存 `llmOverlayPayload` 并把过滤后的载荷推给状态 overlay；切回 `auto` 不恢复之前的摘要（只等下一次真实 runtime 事件）。仅接受受信任主窗口 frame 的 IPC `skydive:thinking-summary:get`/`set`/`changed`；`set` 接受布尔值或精确 `auto`/`off`，其余返回 `{ok:false,error:'invalid'}`。
- **Electron preload/renderer**：`preload.cjs` 暴露窄 API `getThinkingSummary`/`setThinkingSummary`/`onThinkingSummaryChanged`（set 在 invoke 前校验布尔或精确策略并返回 unsubscribe 订阅函数）。`renderer/index.html` + `renderer.js` 在“Thinking summary overlay”子面板新增复选框 `thinking-summary-toggle`（标签“Show thinking summary (思维缩略)”）与 `thinking-summary-detail`；bridge 缺失或请求 pending 时禁用；如实显示当前策略、runtime 同步/未同步（仅本地生效）、limitation 与失败提示。`llm-status-overlay.html` 保持只读、无控件、无内联脚本。
- **测试**：新增 Go `internal/runtimecmd/rt_thinking_summary_windows_test.go`（默认/重复/切换 RPC 与通知、闭合 schema/角色/v0.1 拒绝、`overlay.status` 在 auto/off 下过滤与元数据保留/空摘要不伪造、v0.2 能力动态与静态模板不污染/v0.1 不变/新 server 重置、跨 session 保留与无会话切换）；扩展 `cmd/skydive-agent-host/main_test.go`（runtime 状态白名单/畸形忽略/有效策略与 limitations 去重/`overlayStatusParams` 兼容与 off 过滤/空摘要不伪造）与 `internal/rtproto/rtproto_test.go`（`thinkingSummaryControl`）；Electron 扩展 `scripts/node-repl/llm-status-overlay.test.mjs`（策略 helper 与 `describeLlmOverlayStatus` 不变）并新增 `scripts/node-repl/thinking-summary.test.mjs`（模型 helper、main 校验/同步/过滤/IPC/通知、preload 窄 API、renderer 开关、状态 overlay 只读无控件）。
- **文档**：新建本 history；为 `19`、`14`（H-9 行与 §5.12）、`15`、`01`、`05`、`06`、`07`、`README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md` 追加 2026-12-20 补丁说明，收敛早期“仅 host CLI 策略/无 runtime capability 或 UI 设置”限制并保留诚实残余限制；未改写历史条目、未改冻结的 v0.1 文档。

### 🧠 Design Intent (Why)
- 把“是否显示思维缩略”从单一 host 启动参数提升为 runtime 拥有的会话级显示策略，让 UI 能在不重启 runtime/host 的情况下切换，同时保留 host CLI 覆盖与 reasoning 策略作为 OR 合并；只控制**显示**，绝不改变 provider 请求、采集/输入/确认路径或伪造摘要。
- runtime 用闭合 schema 的 UI-role RPC + 仅变化广播，策略仅在进程内存中，跨 session 保留以符合“runtime 设置”语义；v0.1 与非 UI 角色保持原错误/能力形状，新增字段全部 additive。
- host CLI 对旧 runtime 兼容：缺失/未知/畸形字段不从错误响应推断、不破坏状态；`limitations` 只接受 allowlist 并去重，避免错误或未知代码泄漏。
- Electron 本地立即过滤 + 单向不恢复，避免“关闭后再打开”暴露旧摘要；renderer 只通过受信任 main-window IPC 与 preload 窄 API 交互，状态 overlay 本身仍只读，无控件/无脚本注入面。

### 🔒 隐私、安全与生命周期
- 策略仅存于 runtime `pipeServer` 与 Electron main 内存，**不落盘、不写用户配置**；runtime/Electron 重启重置为 `auto`（Electron 同一 app 存活期间 UI 重连会重新同步其本地偏好），无跨重启持久化/多 UI 所有权/序号仲裁（last-write-wins）。
- 关闭仅门控显示：runtime 不转发 `thinkingSummary`、Electron 不展示已存摘要；从不伪造、补全或恢复摘要，也不改变 provider/consent/输入/动作路径；runtime 不会因缺失摘要自动产生 limitation，只在策略明确为 `off` 时给出。
- 新增能力/通知/结果/诊断仅含策略枚举与固定 allowlist limitation 代码/固定安全消息，不含摘要原文、提示词、凭据或机器路径；不新增日志原文/远程遥测。
- 不产生 OS 输入、held input 或 consent；不改变受保护目标确认/采集授权/指示器/overlay 内容保护与排除逻辑；v0.1/legacy 行为不变。

### 🧪 验证证据（实现泳道 + Orchestrator 最终稳定树回归，静态/单测）
- Go 最终回归（Orchestrator 在 host limitation 修复后的稳定树运行）：27 个新增/改动 Go 文件 `gofmt -l` clean；`go vet ./...` exit 0；`go build ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）；legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）。
- Electron 最终回归：`node --check clients/electron/src/main.js`、`preload.cjs`、`renderer.js` exit 0；`node --test scripts/node-repl/*.test.mjs` 121/121 passed；`git diff --check` exit 0。
- 实现泳道早期运行（`gofmt` 触及文件 clean、`go vet ./...`/`go build ./...` exit 0、定向 `go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` 与 `node --check`/Node 测试）保留为过程记录，以上述最终稳定树回归为准。
- **未运行**：真实桌面/Electron/WGC/真实模型 E2E；未接管电脑；`runtime.ps1` 未改、未重建 dist；本轮文档追加未改源码/测试、未暂存/提交。

### ⚠️ 已知限制与残余缺口
- **仅内存策略**：runtime 进程重启重置为 `auto`；Electron 重启重置本地偏好为 `auto`（同一应用存活期间 UI 重连会重新同步本地策略）；不写入磁盘/无用户设置持久化。
- **最后写入胜出**：无多 UI 连接所有权/序号/冲突仲裁，并发切换按到达顺序最后写入生效。
- **仅显示门控**：runtime/Electron 只门控 `thinkingSummary` 的展示，不影响 provider 请求、reasoning effort、采集授权、受保护目标确认、输入或动作；切回 `auto` 不恢复先前摘要，只等待下一次真实 runtime 状态事件。
- **limitation 来源有限**：runtime 仅在策略明确 `off` 时产生 `thinking_summary_unavailable`，不因模型/提供方缺失摘要而自动生成；host 只从成功的 `overlay.status` 响应学习 runtime 策略，若退出前没有状态调用，host 结果只反映 host CLI 与 reasoning 策略；host 在有效策略为 `off` 时即使 runtime 未给原因也会报该 limitation。
- **验证边界**：仅静态/单测；最终稳定树回归已由 Orchestrator 在 host limitation 修复后运行并通过（见上），仍无真实桌面/Electron/WGC/真实模型 E2E。

### 📁 Files Modified
- 代码（未提交共享工作树）：`apps/OpenComputerUseWindows/internal/rtproto/{version.go,rtproto_test.go}`、`apps/OpenComputerUseWindows/internal/runtimecmd/{serve_windows.go,protocol_server.go,rt_overlay_windows.go,rt_capabilities_windows.go,rt_thinking_summary_windows_test.go}`、`apps/OpenComputerUseWindows/cmd/skydive-agent-host/{main.go,main_test.go}`、`clients/electron/src/{overlay/llm-status-model.mjs,main.js,preload.cjs,renderer/index.html,renderer/renderer.js}`、`scripts/node-repl/{llm-status-overlay.test.mjs,thinking-summary.test.mjs}`
- 文档：本 history；`docs/design-docs/skydive-realtime/{19-llm-status-overlay-requirements.md,14-requirements-priorities.md,15-next-phase-requirements-baseline.md,01-session-core-and-protocol.md,05-overlay-and-annotations.md,06-safety-and-consent.md,07-state-and-observability.md,README.md}`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md`
- 相关前序记录：[`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)、[`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](20261220-2359-skydive-h10-overlay-revision-idempotency.md)、[`20261220-2355-skydive-h11-empty-window-degraded-metadata.md`](20261220-2355-skydive-h11-empty-window-degraded-metadata.md)
