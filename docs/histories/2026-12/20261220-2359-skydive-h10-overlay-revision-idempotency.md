## [2026-12-20 23:59] | Task: 实现 H-10 overlay 消息 id/revision 更新与幂等去重切片

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `deepseek-v4.1-flash`
* **Runtime**: `OpenCode`

### 📥 User Query
> 用户要求收敛 H-10 overlay 沟通的已知限制：在已有 `show_overlay` 消息/图形与 clear 基础上，增加可选的模型消息 `id`/`revision` 更新替换（同一 id 单调递增 revision，重复同摘要幂等返回、冲突明确报错）与 `idempotencyKey` 幂等去重（同 key 同内容重放不重复通知、不同内容冲突），覆盖 Go 模型契约/provider/adapter/runtime 与 Electron 参考宿主校验；要求保持 single displayed message 替换、每 turn 8 条上限、无 OS 输入/consent、clear 语义/结果/通知不变、v0.1/legacy 冻结不变；仅静态与单元验证，不运行真实桌面/Electron/WGC/真实模型 E2E，不重建 runtime.ps1/dist。（压缩/脱敏摘要，基于未提交共享工作树代码）

### 🛠 Changes Overview
**Scope:** `apps/OpenComputerUseWindows/internal/{agentbackend,agentopenai,runtimeadapters,runtimecmd,rtproto}`；`clients/electron/src/{main.js,overlay/llm-message-model.mjs}`、`scripts/node-repl/llm-message-overlay.test.mjs`；文档 `docs/histories/2026-12/`、`docs/design-docs/skydive-realtime/`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`scripts/tests/skydive/README.md`、`clients/electron/README.md`。未改 `runtime.ps1`、v0.1 冻结协议或旧路径；无新 E2E 脚本或 dist 构建物。

**Key Actions:**
- **模型契约（`agentbackend/overlay.go`）**：`OverlayMessage` 新增可选 `ID`（1..64 字符 `[A-Za-z0-9._-]`，拒绝保留前缀 `ovl-`）、`Revision *int`（1..1,000,000，必须同时有 `id`）、`IdempotencyKey`（1..64 字符 `[A-Za-z0-9._:-]`）；仅非 clear 允许，`clear:true` 拒绝同时携带 `id`/`revision`/`idempotencyKey`/message/graphics 的任意 presence；`NormalizeOverlayMessage` 的严格校验/默认值/脱敏/截断策略保持；`OverlayResult` 新增 `Revision`、`Duplicate`、`CurrentRevision`；新增常量 `OverlayMaxMessageIDChars=64`、`OverlayMaxRevision=1_000_000`、`OverlayMaxIdempotencyKeyChars=64`、`OverlayErrorRevisionConflict="overlay/revision_conflict"`、`OverlayErrorIdempotencyConflict="overlay/idempotency_conflict"`、`OverlayDuplicateResultNote`；新增 `OverlayDeliveredResult`/`OverlayConflictResult` 辅助函数；`dispatchOverlay` 保留 revision/duplicate/currentRevision 字段与 duplicate note（不确认用户已读/理解/同意/回复），仍计入每 turn 8 条消息上限，不映射 OS 输入/consent。
- **Provider（`agentopenai/provider.go`）**：`show_overlay` 工具 schema 新增可选 `id`/`revision`/`idempotencyKey`（含长度/取值范围/pattern 与说明）；严格解析器拒绝未知字段、null/空/错误类型/越界/跨字段（`revision` 无 `id`、`clear:true` 与 message/graphics/id/revision/idempotencyKey 任一 presence 混用），非法 payload 仍转为 `ToolError` 供模型在后续 step 修正；工具描述与 system prompt 规则 10 更新（更新替换、幂等重放、`overlay/revision_conflict`+`currentRevision` 不盲重试、clear 不可带新字段）；`overlay_result` 上下文按需渲染 `revision=`、`currentRevision>`0、`duplicate=true`。
- **Adapter（`runtimeadapters/overlay.go`）**：`overlayShowParams` 仅在存在时附加 `id`/`revision`/`idempotencyKey`，clear 仍精确发送 `{"version":1,"clear":true}`；结果严格闭合解码（允许可选 `revision`/`duplicate`，拒绝重复 JSON 键/尾随数据/未知字段；clear 结果出现 `id`/`revision`/`duplicate` 视为 malformed）；域冲突错误 `overlay/revision_conflict`/`overlay/idempotency_conflict` 映射为 rejected/not_started 的 `OverlayResult`，保留匹配 `ErrorCode` 与有界 `CurrentRevision`，使用固定安全消息，绝不回显原始错误文本/key/digest；其他错误路径保持不变。
- **Runtime（`runtimecmd/rt_overlay_message_state_windows.go` 新增，`rt_overlay_show_windows.go`/`rt_session_windows.go`/`rt_server_windows.go`）**：新增 per-session `rtOverlayMessageState`（自持 mutex），含有界 32-id FIFO revision 表（仅存 revision/digest/delivered）与有界 64-key FIFO 幂等缓存（10 分钟 TTL，仅存请求摘要 + 缓存的安全结果元数据，不存 message/graphics 文本）；在 turn-ended、session shutdown/cleanup 与新 session 创建时重置；clear 路径保持既有精确结果/通知形状且拒绝新字段。`overlay.show` 闭合参数新增 `id`/`revision`/`idempotencyKey`；客户端 `id` 作为通知/结果 `id` 并 additive 附带 `revision`，省略 `id` 时保持 runtime `ovl-<seq>` 生成 id 且无 revision；revision 语义：新 id 省略或显式 1 → revision 1，显式 >1 → conflict（currentRevision 0）；已有 id 省略 revision → current+1，显式 current+1 → 更新，显式 current 且摘要一致 → duplicate 重放（`duplicate:true`、无通知、不递增 seq、返回原 delivered），过期/同 revision 摘要不同/跳跃过大 → conflict 附 currentRevision；仅在 `delivered>0` 时提交 revision 表与幂等缓存（delivered 0 可安全重试、不提交）；幂等键先于 revision 判定，同 key 同归一化请求摘要 → 重放缓存安全结果（`duplicate:true`、无通知、不递增 seq），不同摘要 → `overlay/idempotency_conflict`；规范化摘要用 `computeCommandDigest` 对归一化语义载荷（排除 key、runtime 元素 frame 附加前）计算 SHA-256；幂等重放/duplicate/conflict/非法请求不递增 `overlayRPCSeq`；锁顺序固定 `server.mu` 后 `state.mu`，先快照 UI 连接再用 `sendUIToUIList` 发送（无锁反转，含并发 turn-ended 回归测试）；通知仅在客户端提供 id 时含 revision；更新替换单条显示消息、不堆叠；未新增自动 turn-end clear 通知（沿用既有 clear/TTL 生命周期）。能力 `extensions.overlay` 新增 `messageId:true`/`messageRevision:true`/`messageIdempotency:true`/`maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/`maxTrackedMessages:32`。
- **Electron（`clients/electron/src/overlay/llm-message-model.mjs`、`main.js`）**：payload 校验接受可选整数 `revision`（1..1,000,000，要求非空合法 `id`）；clear 拒绝 `revision` presence；未知字段与 `idempotencyKey` 继续被拒绝；缺省/null revision 归一化为 `null`；`main.js` 消息隐藏 timer 身份加入 revision（seq 单调/单条替换语义不变）；`scripts/node-repl/llm-message-overlay.test.mjs` 扩展为 10 项测试。
- **测试**：扩展 `agentbackend/overlay_test.go`（normalize id/revision/key、helpers、`dispatchOverlay` 保留字段/duplicate note）、`agentopenai/overlay_test.go`（schema/解析/拒绝对照、prompt 与上下文渲染）、`runtimeadapters/overlay_test.go`（仅存在时传参、revision/duplicate 解码、malformed 结果、冲突安全映射）、`rtproto/rtproto_test.go`（新能力键）；新增 `runtimecmd/rt_overlay_show_windows_test.go` 用例（revision/duplicate/冲突/校验/clear 拒绝、幂等/TTL/不泄漏、delivered 0 不提交、turn/session 重置、摘要忽略 frame 附加、并发 turn-ended 不死锁）；Node 测试 10 项。
- **文档**：新建本 history；为 `20`/`05`/`06`/`07`/`01`/`14`/`15`/`README.md`、`docs/ARCHITECTURE.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md` 与执行计划追加 2026-12-20 补丁说明，仅收敛已实现限制并保留早期历史记录与诚实残余限制；未改写历史条目，未改冻结 v0.1 文档。

### 🧠 Design Intent (Why)
- 复用 H-10 单条最新消息替换模型，用可选 `id`/`revision`/`idempotencyKey` 把“更新/重试/冲突”变成确定性、可幂等、可安全重试的语义，避免模型重复调用造成重复通知/堆叠，也避免把冲突误报为已显示。
- 服务端（runtime）是 revision 与幂等判定唯一权威；adapter 只做严格传输与安全错误映射；provider 只做严格解析与提示词指引。摘要基于归一化语义载荷（排除 key、frame 附加前）以便等价请求幂等，缓存只保留有界元数据与摘要，不保存消息/图形文本。
- 状态严格限于 turn/session 内存并由 turn 结束/session 结束重置，沿用既有 clear/TTL 生命周期，不引入持久化、跨 runtime 重放或新的自动清除通知。
- 所有新字段保持 additive 与闭合 schema，双格式/旧路径零回归：v0.1/legacy、clear 路径、非 id 路径保持原行为；旧 Electron 闭合校验器会拒绝 revision，因此需要与本轮同步更新后的校验器配套。

### 🔒 隐私、安全与生命周期
- revision 表仅存 `revision`/`digest`/`delivered`，幂等缓存仅存请求摘要与安全结果元数据（结果仅含 ok/delivered/version/id/revision/duplicate），**不存消息/图形文本、不落盘、不写日志原文、不新增远程遥测**；仅内存、per-session/turn，runtime 重启不保留。
- 冲突错误映射使用固定安全文案，不拼接/回显原始错误文本、幂等 key、摘要或请求正文；`id`/`idempotencyKey` 受长度与字符集限制，`id` 拒绝保留前缀 `ovl-`，均仅作元数据，不是路径/URL/HTML。
- 新字段及重放/冲突路径**不产生 OS 输入、held input、consent 或授权**；`duplicate:true` 仅表示幂等重放未产生新通知，仍不表示用户已读/理解/同意/回复；更新替换单条显示消息不堆叠；clear 不携带新字段、结果/通知保持原样；每 turn 8 条消息上限不变。
- 锁顺序固定 `server.mu` → `state.mu` 且发送不持 `state.mu` 之外的 server 锁，避免与 turn-ended 重置发生锁反转/死锁（有并发回归测试）。

### 🧪 验证证据（H-10 实现泳道，静态/单测；本轮文档泳道未重跑）
- `gofmt -l`（触及 Go 文件）→ clean
- `go test ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters -count=1` → pass
- `go test ./internal/runtimecmd ./internal/rtproto -count=1` → pass
- `go vet` 上述包 → pass
- `node --check clients/electron/src/main.js` → pass
- `node --test scripts/node-repl/llm-message-overlay.test.mjs` → 10 pass
- `git diff --check` → exit 0
- **未运行**：完整 `go test ./internal/...`/legacy/Node 全量回归（待并行 H-9 泳道稳定后统一进行，不宣称已通过）；无真实 Electron/WGC/真实模型 E2E；未接管电脑；`runtime.ps1` 未改、未重建 dist。

### ⚠️ 已知限制与残余缺口
- **仅静态/单元验证**：无真实模型/Electron/WGC 的 revision 更新/幂等重放/冲突 E2E；既有 overlay E2E 证据早于本次变更，不宣称覆盖新路径。
- **turn/session 作用域**：revision 表与幂等缓存仅内存、在 turn 结束/session 结束/新 session 重置（新 turn revision 从头开始），runtime 重启不保留，无跨重启/跨 session 幂等保证。
- **有界缓存**：revision 表最多跟踪 32 个 id（FIFO 淘汰最旧 id），幂等缓存最多 64 个 key（FIFO）且 10 分钟 TTL；淘汰/过期后同 key 不再去重、被淘汰 id 重新按新 id 处理。
- **clear 限制**：clear 仍拒绝 `id`/`revision`/`idempotencyKey`，clear 结果保持无 id/revision；clear 不按 id/revision 定向清除、不触发自动 turn-end clear 通知；多消息堆叠、回复面板与消息 id 的关联、自动 turn-end 显示清除仍推迟。
- **客户端兼容**：旧版 Electron 闭合校验器会拒绝 `revision` 字段，需升级到本轮 Electron 校验实现；v0.1/legacy 行为不变。

### 📁 Files Modified
- 代码（未提交工作树）：`apps/OpenComputerUseWindows/internal/agentbackend/{overlay.go,overlay_test.go,backend.go}`、`apps/OpenComputerUseWindows/internal/agentopenai/{provider.go,overlay_test.go}`、`apps/OpenComputerUseWindows/internal/runtimeadapters/{overlay.go,overlay_test.go}`、`apps/OpenComputerUseWindows/internal/runtimecmd/{rt_overlay_message_state_windows.go,rt_overlay_show_windows.go,rt_overlay_show_windows_test.go,rt_server_windows.go,rt_session_windows.go}`、`apps/OpenComputerUseWindows/internal/rtproto/{version.go,rtproto_test.go}`、`clients/electron/src/{main.js,overlay/llm-message-model.mjs}`、`scripts/node-repl/llm-message-overlay.test.mjs`
- 文档：本 history；`docs/design-docs/skydive-realtime/{20-overlay-communication-requirements.md,05-overlay-and-annotations.md,06-safety-and-consent.md,07-state-and-observability.md,01-session-core-and-protocol.md,14-requirements-priorities.md,15-next-phase-requirements-baseline.md,README.md}`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md`
- 相关前序记录：[`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)
