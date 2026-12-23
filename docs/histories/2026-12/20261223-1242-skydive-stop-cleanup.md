# 修复停止后模型状态/采集指示不消失

## 用户反馈

> 还有几个 bug 需要你修复。
> 首先是手动点击右下角的停止按钮之后呢，最上方的。那个模型状态的提示不会消失。
> 然后是在窗口里面手动点击停止之后，右下角的“正在采集主显示器”的提示不会消失。

## 根因

1. **右下角停止按钮（stop pill）只停媒体，不停每日任务**：stop pill 点击经 Electron main 发送运行时 `ui.stop`，只停止 capture/media；`skydive-agent-host` 的 backend turn 仍在运行，状态循环继续发送 `overlay.status` 活跃阶段，所以最上方 LLM 状态 overlay 不消失。
2. **窗口内每日面板“停止”只取消 backend，不停媒体**：`DAILY_CANCEL_CHANNEL` 只调用 `dailyController.cancel()`；host 的 session/media 为跨任务复用继续 streaming，Electron main 也没有在 `ui.chrome stop.visible=false` 或 host 退出时销毁 capture indicator，因此右下角“正在采集主显示器”不消失。
3. **host-exit 清理不完整**：host 退出事件只清 `dailyVoicePermissionGranted`，未重置 LLM 状态/消息 overlay、stop pill 与 capture indicator。

## 修复

- `clients/electron/src/main.js`
  - `applyUiChrome`：`stop.visible=false`（运行时媒体停止/中断/会话结束）时同时 `hideStopPill()` 与 `updateCaptureIndicator(false)`，保证采集停止后指示窗不残留。
  - `handleDailyControllerEvent` 的 `host-exit` 分支：重置 LLM 状态 overlay 与 LLM 消息 overlay、隐藏 stop pill、销毁 capture indicator。
  - 新增 `stopDailyHostForUser()`：等待 host 进程退出（有界）后合成 `host-exit` 事件，清空 renderer 忙状态/能力/overlay/指示。
  - stop pill 点击：`ui.stop` 成功后，在每日模式下调用 `await stopDailyHostForUser()`，取消当前 turn（host 关闭）并重置媒体/会话；下一次任务重新懒启动 host 并走采集授权。
  - 每日面板停止按钮（`DAILY_CANCEL_CHANNEL`）：
    - 文本模式：先通过 UI role 发送 `ui.stop` 停止 runtime media（等待其完成以保证采集先停、指示后隐藏），再 `await stopDailyHostForUser()`；下一次任务重新启动 host/session/media。
    - 实时模式（`capabilities.realtime === true`）：保持原行为 `dailyController.cancel()`，不停止媒体/音轨会话。
- `clients/electron/src/daily/host-controller.mjs`
  - 新增 `shutdownAndWait(timeoutMs)`：写入 `quit` 并等待子进程退出（有界），避免用户停止后立刻提交新任务与旧 runtime session 清理竞态。
- `scripts/node-repl/daily-model.test.mjs`
  - 新增 main 源检查：stop pill 触发 `stopDailyHostForUser`、host-exit 清理 overlay/indicator、`applyUiChrome(false)` 隐藏 indicator、每日停止在文本/实时模式分支正确。
  - 新增 `shutdownAndWait` 单测。

## 验证

- Node：`node --check clients/electron/src/main.js`、`node --check clients/electron/src/daily/host-controller.mjs` exit 0；`node --test scripts/node-repl/*.test.mjs` **155/155 通过**。
- 新版 stub 日常 E2E（正常流程回归）：`daily-stopfixed2-20261223-123951` `passed=true failedChecks=[]`（两顺序任务复用 host/session/media、单次授权、清理 OK）。
- 本轮仅改 Electron 源码与测试，不需要重建 Go 二进制；`dist/windows/amd64/skydive-agent-host.exe` 仍为 2026-12-23 12:29:37 版本（8,203,264 字节），`open-computer-use.exe` 未改；之前运行中的旧实例已通过 `WM_CLOSE` 关闭，`skydive-agent-host.exe.old` 已删除。
- 未运行真实 GUI 点击 stop pill / 每日停止按钮的自动化 E2E（需要点击独立 overlay 窗口）；行为由 main 源检查与 `shutdownAndWait` 单测覆盖，正常日常 E2E 回归通过。

## 行为变化/限制

- 每日文本模式下点击停止（stop pill 或每日面板停止）会结束当前 host 进程并停止媒体/会话；下一次任务会重新启动 host、建立新 session/media 并再次请求采集授权。这是为了确保采集指示与授权状态一致、且下一任务不会在媒体已停的旧 session 上运行。
- 实时模式每日面板停止仍只取消当前回复/后台任务，保持媒体与音轨会话存活。
