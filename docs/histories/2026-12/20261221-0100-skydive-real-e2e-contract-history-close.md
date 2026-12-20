## [2026-12-21 01:00] | Task: 真实 E2E 收敛 H-1/H-3/H-8/H-9/H-10/H-11 并修复 H-9 思维摘要同步

### 🤖 Execution Context
* **Agent ID**: `DeepSeek V4.1 Flash 1214`
* **Base Model**: `DeepSeek V4.1 Flash 1214`
* **Runtime**: `OpenCode`

### 📥 User Query
> 本阶段用户明确授权真机/PC/Electron 测试，要求把之前仅静态/单测的 H-1/H-3/H-8/H-9/H-10/H-11 能力放到真实 runtime + Electron + WGC/helper 环境验证；修复实测中发现的真实产品缺陷；把新增真实 E2E 脚本与验证记录收敛到仓库文档；不修改代码/测试（除产品缺陷与回归断言外）、不暂存/提交、不运行桌面/E2E 之外的操作、不触碰未跟踪测试脚本。

### 🛠 Changes Overview
**Scope:** `clients/electron`（H-9 同步缺陷修复 + 回归断言）、`scripts/tests/skydive`（新增真实 E2E 脚本，保持未跟踪/未修改）、`docs/design-docs/skydive-realtime`、`docs/exec-plans/active`、`docs/ARCHITECTURE.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md`、`docs/histories`。

**Key Actions:**
- **H-9 真实产品缺陷修复（`clients/electron/src/main.js`）**：`sendUiThinkingSummaryRequest` 原先直接返回 `sendPipeRequest` 的原始包装响应 `{ok:true, value: validatedResult}`；`drainThinkingSummarySync` 随后读取 `response.policy` 得到 `undefined`，导致运行时策略被破坏、每次 `applyLlmOverlayStatus` 都被拒绝，H-9 运行时状态 overlay 因此无法显示、同步表现为失败。修复为在成功时解包 `response.value || { ok:false, error:'invalid_result' }`，失败响应原样保留。`scripts/node-repl/thinking-summary.test.mjs` 新增回归断言 `assert.match(sendRequest, /response\.value/)`。
- 本轮仅 Electron main 修复与该断言改动；Go 与 `runtime.ps1` 未改；用于 host E2E 的 ignored `dist` 可执行文件早先按 HEAD Go 代码重建（23:37）后复用。
- 真实 E2E 新增 4 个脚本：`overlay-contract.mjs`、`history-telemetry.mjs`、`stub-overlay-history.mjs`、`request-close.mjs`（无模型/凭据或仅明显假的占位 key）。
- 各活跃需求/设计/README/执行计划追加 2026-12-21 真实 E2E 证据与残余限制；早期“静态/单测/未验证”记录保留为历史。

### 真实 E2E 脚本与证据（证据位于仓库外 OS 临时目录，仅记相对名）
- **`scripts/tests/skydive/overlay-contract.mjs`** — raw controller v0.2 + observer UI pipe + 真实 Electron UI-only + CDP；无模型/夹具。证据 `overlay-contract-run14`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`。覆盖 H-9 真实 Electron 开关/状态 overlay/关闭过滤/不恢复/自动恢复/关闭能力跨 session 重启持久；H-10 真实 Electron 消息 overlay DOM、显式 revision/幂等/更新/陈旧冲突不通知/重复缓存/幂等冲突/clear 隐藏消息与回复窗口；H-8 runtime 门控经真实 UI pipe fail-closed 返回 `images/unavailable`、重复上报忽略、恢复清除 limitation。
- **`scripts/tests/skydive/history-telemetry.mjs`** — 真实 runtime + Electron + native helper/WGC + WPF fixture 1700x1100 + consent driver，约 50s。证据 `history-telemetry-run3`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`；真实 WGC 采集。覆盖 H-1 缓存媒体遥测进入 `media.state`/`frame.meta`/`images.pull`/帧元数据、`media.configure` 重置缓存；H-11 真实 36s 历史分块多帧 manifest 16 帧（`img_0..img_15`、总计约 485,626 字节、16 KiB 分块、JPEG SOI/EOI、采集时间升序、oldest/newest 边界）、`history_shorter_than_requested`、`frames_omitted_for_max_frames`、`endMs` 排除、短窗口、`historyWindowMs:0` 返回 `history_disabled`、`control.pause` 清空缓冲/资源（`history_empty`、旧 chunk 返回 `images/unavailable`）。
- **`scripts/tests/skydive/stub-overlay-history.mjs`** — 确定性 host（`skydive-agent-host.exe`）+ runtime + Electron + 可脚本化 OpenAI SSE stub + WPF fixture 520x360 + consent driver；仅 dummy key。证据 `stub-overlay-history-run3`：`PASSED=true`、`failedChecks=[]`，全部 7 个脚本化 provider step 通过；fixture 仅 overlay/history（`HoldForeground`）。覆盖零帧窗口 `requestedWindowMs=100 endMs=99 degradedReasons=no_frames_in_window` 以模型上下文字行 `images: [] window ...` 到达且无伪造 image parts；模型 `show_overlay` revision 1/幂等 key 投递、duplicate 结果、更新 revision 2、陈旧 revision 冲突、clear 结果 `status=cleared`/delivered 且无确认 note；最终 `MODEL_OVERLAY_HISTORY_DONE`。run2 仅因 consent driver 漏掉对话框（`media/denied`）失败，重跑通过；run1 因脚本断言（上下文行/图片存在性）假设错误失败，修正测试假设，非产品缺陷。
- **`scripts/tests/skydive/request-close.mjs`** — raw controller v0.2 + observer UI pipe + 真实 Electron 挂起原生 consent 对话框。证据 `request-close-run2`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`；挂起原生对话框可见，`media.stop` 后待批 `media.start` 被拒/取消、v0.2 `ui.requestClosed reason=cancelled`、原生对话框关闭、迟到 `ui.decision` 返回 `safety/consent_stale`；第二个挂起对话框 + `session.stop` 返回 `reason=session_ended`、对话框关闭、待批 `media.start` 在 session 结束后被抑制/超时。run1 产品检查通过但脚本等待待批 `media.start` 且清理检查有 bug，run2 修复。无关的既有 npm MCP 进程未触碰。
- **回归基线真实 E2E（重建 HEAD 二进制）**：`real-baseline-stub-batch3`（`stub-batch-actions.mjs --host-exe` `PASSED=true` 18/18）、`real-overlay-reply-baseline2`（`overlay-reply.mjs` `PASSED=true`）。
- 证据位于仓库外 OS 临时目录 `skydive-test/`，不提交；未写入任何真实 API key 或绝对机器路径。

### 验证命令与结果
- `node --check clients/electron/src/main.js`、`preload.cjs`、`renderer/renderer.js`：exit 0。
- `node --test scripts/node-repl/*.test.mjs`：121/121 pass。
- Go（`apps/OpenComputerUseWindows`）：`go vet ./...` exit 0、`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全部通过、legacy `TestLegacyMCP` pass（0.096s）。
- `git diff --check`：exit 0（本轮文档/历史提交前运行，见最终报告）。
- `runtime.ps1`/Go 本阶段未改；`OCU_MODEL_API_KEY` 缺失，未运行真实模型网络 E2E；未 push；未 stage/commit。

### 残余限制 / 待验证（诚实记录）
- H-3 真实 E2E 覆盖 `requestClosed` 对话框关闭/`media.stop`/session 结束；observe 异步取消仍仅单测/静态（无真实时序取消 E2E）。
- H-8 Electron 实际 `setContentProtection` 抛错路径仍仅单测注入（runtime 门控 UI-pipe 路径已真实 E2E）。
- H-9 真实模型 `thinkingSummary` 思维文本未做 E2E（本轮覆盖运行时开关/同步/状态 overlay 显示路径）。
- H-10 clear/revision 经 stub/模型上下文与 raw controller/真实 Electron 验证，无真实模型 provider E2E。
- H-11 真实 WGC 约 36s 采集验证了 16 帧上限/`maxFrames`/分块等，不宣称未压缩/高 FPS 容量；多显示器/DPI 限制不变；仍为单个最新 chunked 资源；无持久化设置/UI 多所有者；H-2 延后；H-6 CI runner 未验证；M-7 Start/搜索 延后。

### 🧠 Design Intent (Why)
H-9 的运行时/UI 摘要同步依赖 `sendPipeRequest` 的 `{ok, value}` 包装边界；同步辅助函数未解包导致策略读取为 `undefined`，是真实的跨层契约错误，必须在产品代码而非测试中修复并加回归断言。其余能力在真实设备上存在时序、原生对话框、WGC、Electron 窗口加载等只有真实环境才会暴露的问题，本轮用确定性脚本 + 真实 runtime/Electron/helper 组成分层验证矩阵，并保持不伪造模型/凭据、不夸大覆盖范围。

### 📁 Files Modified
- `clients/electron/src/main.js`
- `scripts/node-repl/thinking-summary.test.mjs`
- `docs/design-docs/skydive-realtime/README.md`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
- `docs/design-docs/skydive-realtime/15-next-phase-requirements-baseline.md`
- `docs/design-docs/skydive-realtime/01-session-core-and-protocol.md`
- `docs/design-docs/skydive-realtime/05-overlay-and-annotations.md`
- `docs/design-docs/skydive-realtime/06-safety-and-consent.md`
- `docs/design-docs/skydive-realtime/07-state-and-observability.md`
- `docs/design-docs/skydive-realtime/18-display-capture-requirements.md`
- `docs/design-docs/skydive-realtime/19-llm-status-overlay-requirements.md`
- `docs/design-docs/skydive-realtime/20-overlay-communication-requirements.md`
- `docs/design-docs/skydive-realtime/21-historical-display-frames-requirements.md`
- `docs/ARCHITECTURE.md`
- `docs/exec-plans/active/20261220-medium-plus-implementation.md`
- `scripts/tests/skydive/README.md`
- `clients/electron/README.md`
- `docs/histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md`（新增）
- 未跟踪（未修改）：`scripts/tests/skydive/overlay-contract.mjs`、`history-telemetry.mjs`、`stub-overlay-history.mjs`、`request-close.mjs`
