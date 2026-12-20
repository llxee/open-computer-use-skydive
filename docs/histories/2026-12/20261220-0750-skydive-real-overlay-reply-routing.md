# Skydive overlay 加载追踪加固与真实模型回复路由 E2E

日期：2026-12-20

## 背景

此前的 `waitForWebContentsLoad`（`isLoading() || !getURL()` 启发式）仍偶发导致 LLM 回复窗口保持隐藏；同时 `overlay-reply.mjs`/`overlay-exclusion.mjs` 的就绪判断和可见性判断不够确定，且 H-10 的 host `handleUserReply` → backend `SubmitInput`/`Cancel` 真实模型回复路由尚未做端到端验证。本轮由 orchestrator 加固 Electron load tracking、使测试确定性并通过真实模型验证回复路由；本记录归档文档与提交（文档步骤未修改源码/测试）。

## 根因与修复

- **`clients/electron/src/main.js`**：移除 `isLoading()/getURL` 启发式，新增 `trackWebContentsLoad(win)` 在 `loadFile()` 之前附加（设置 `win.__ocuLoadFinished=false`，`once('did-finish-load')` 置 true）；`waitForWebContentsLoad` 检查该标志，未完成时挂 `once('did-finish-load')`/`did-fail-load`。应用于状态 overlay、消息 overlay、回复窗口。即使上一版 `isLoading() || !getURL()` 仍存在间歇性隐藏回复窗口，标志追踪消除“导航尚未开始被误判已完成”的竞态。修复后 `overlay-reply.mjs` 连续 **4 次通过**（证据：`overlay-reply-2026-12-19T23-24-06-469Z`、`overlay-reply-2026-12-19T23-24-18-343Z`、`overlay-reply-2026-12-19T23-24-30-369Z`、`overlay-reply-2026-12-19T23-24-42-116Z`）。
- **`scripts/tests/skydive/overlay-reply.mjs`**：就绪等待改为 renderer `document.documentElement.dataset.surface === 'llm-message-reply'` 且控件 enabled（避免模块监听器挂载前点击；真实模型回复点击曾偶发无效）；可见性改为通过 OS 窗口列表（`harness.getWindows` 找到可见标题 `回复模型`）而非 CDP `document.visibilityState === 'visible'`——透明置顶消息 overlay 会使 Chromium `visibilityState` 为 hidden 而 Windows 回复窗口实际 visible=true（观察到标题 `回复模型` 的 hwnd 可见）。`waitReplyHidden` 与最终 ignore 检查也验证 OS 窗口列表中不存在可见的 `回复模型`/`模型消息` 窗口，使测试确定性。
- **`scripts/tests/skydive/overlay-exclusion.mjs`**：在可见性/DOM 状态之外等待 renderer `dataset.surface`（`llm-status-overlay`/`llm-message-overlay`）再采样；重跑通过，证据 `overlay-exclusion-2026-12-19T23-26-00-498Z`。
- **新增 `scripts/tests/skydive/real-model-overlay-reply.mjs`**：真实模型 H-10 host 回复路由 E2E（DeepSeek V4.1 Flash/OpenCode Go，经既有 auth/env，不打印/写入 key）：runtime + WPF fixture + Electron UI-only + `skydive-agent-host`；consent driver；模型调用 `show_overlay` 显示消息并等待用户回复；测试等待 renderer `dataset.surface==='llm-message-reply'`，填入 `ACK_RECEIVED` 并点击发送；runtime 转发 `notifications/user_reply`；host 记录 `EVENT user_reply kind=text` 与 `EVENT turn_superseded`；新 turn 完成。

## 真实模型证据（仓库外 `<TEMP>\opencode\skydive-test\real-overlay-reply-2026-12-19T23-25-19-589Z\`，不提交）

- `real-overlay-reply-summary.json`：`passed=true failedChecks=[]`；`replyPanelClicked`/`hostExitZero`/`hostResultOk`/`stateDone`/`finalAnswerAck`/`eventUserReply`/`eventSuperseded`/`turnsSuperseded`/`providerStepsRecorded`/`consentDriverZero`/`cleanupOk` 全部 true。
- 结果：`finalAnswer` 为 `ACK_RECEIVED`；usage `turnsStarted=2`、`turnsCompleted=1`、`turnsSuperseded=1`、`providerSteps=6`、`imagesRequested=2/imagesReceived=2`、`consentsRequested=0`；回复面板状态 surface `llm-message-reply`、status `已提交给模型`；事件日志 23:25:35 `user_reply` + `turn_superseded`，23:25:50 `turn_completed`。
- 清理：runtime/fixture/Electron 退出、endpoint 不存在、无 helper/新增进程。
- 观察（模型行为）：早期 probe 显示在 `dataset.surface` 就绪前点击可能丢失回复；模型在被打断后重复调用 `show_overlay` 数次才 `finish`——路由与最终回复已验证，重复 overlay 作为提示词/模型行为观察记录（可选后续收紧 prompt）。

## 静态检查（本轮）

- `node --check`：`clients/electron/src/main.js` 与三个 overlay 脚本通过；`overlay-reply.mjs` 连续 4 次通过；`overlay-exclusion.mjs` 通过；`real-model-overlay-reply.mjs` 通过；Node tests (`scripts/node-repl/*.test.mjs` + `scripts/supply-chain/*.test.mjs`) 85 pass / 0 fail；`git diff --check` exit 0。无 Go 改动。

## 剩余限制与后续

- **H-10**：真实模型默认中断路径（`turnsSuperseded=1`、新 turn `ACK_RECEIVED`）已 E2E 验证；host 标准排队/非中断回复策略未单独测试；模型被打断后重复 `show_overlay` 的提示词收紧为可选跟进；元素锚点中心点 fallback、畸形 `show_overlay` 参数 robustness 测试缺口仍在。（2026-12-20 后续更正：元素锚点 frame 已由 runtime 解析；仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点。）
- **H-8**：专用 chunked resource 传输仍未接线；完整自有 overlay 像素矩阵（状态卡、回复面板、agent 光标/标注/停止 overlay 等）未全部采样，runtime `overlay_exclusion_unverified`/`overlayExclusion:"unverified"` 保守保留；状态/消息 overlay 像素排除与仅有的 `overlay-exclusion-2026-12-19T23-26-00-498Z` 复验有效。
- **其他未闭环**：H-2 硬件 H.264 MFT 仍 degraded；H-6 `.github/workflows/windows-interactive-e2e.yml` 尚未在自托管交互桌面 runner 实际运行；M-7 全桌面快捷方式/开始菜单/任务栏/UWP 开窗流程与 hover/drag 仍未验证/未实现（该机 `HideIcons=1`、任务栏自动隐藏、Start11/cloaked 表面）；M-6 `Ctrl+Alt+E` 未被 WPF PreviewKeyDown 观察到（AltGr/系统键语义；`Ctrl+A`/`Ctrl+Shift+E` delivered）。
- 文档同步：`14-requirements-priorities.md`（顶部进展、§5.14 H-10/H-8 追加、§6 链接）、`15-next-phase-requirements-baseline.md`、`docs/ARCHITECTURE.md`、`20-overlay-communication-requirements.md`、执行计划、`scripts/tests/skydive/README.md`、`clients/electron/README.md`。
