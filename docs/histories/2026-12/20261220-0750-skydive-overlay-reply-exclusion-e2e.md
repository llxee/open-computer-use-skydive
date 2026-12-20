# Skydive overlay 回复点击 E2E、窗口呈现修复与像素排除验证

日期：2026-12-20

## 背景

High+/Major 纵向切片提交后，仍有两条 overlay 相关验证缺口：H-10 真实用户点击回复的端到端链路未测；H-9/H-10 自有 overlay 在真实 helper WGC image-tap 帧中的像素排除未测（`overlay_exclusion_unverified`）。本轮由 orchestrator 修复 Electron overlay 窗口呈现问题并补充两项持久 E2E；本记录归档文档与提交（文档步骤未修改源码/测试）。

## 根因与修复（`clients/electron/src/main.js`）

- **现象/根因**：严格 overlay-reply 测试观察到回复面板 DOM 已 complete/可交互，但 `document.visibilityState === 'hidden'`。Electron 在 `loadFile()` 后可能立即报告 `webContents.isLoading() === false`（导航尚未开始）；原逻辑仅按 `isLoading()` 判断，未等待加载即调用 `showInactive()`，导致 LLM 回复/状态/消息窗口可能保持隐藏。
- **修复**：新增 `waitForWebContentsLoad(win, onLoaded, onFailed)`，把 `webContents.isLoading() || !webContents.getURL()` 视为加载未完成，等待 `did-finish-load`/`did-fail-load` 后再呈现；应用于状态 overlay、消息 overlay 与回复面板（`ensureLlmOverlayStatusVisible`、`ensureLlmMessageVisible`）。修复后严格回复测试连续 3 次通过。

## 新增持久测试与真实证据（证据在仓库外 `<TEMP>\opencode\skydive-test\`，不提交）

- **`scripts/tests/skydive/overlay-reply.mjs`**：无需模型提供方/凭据；runtime serve + Electron UI-only + v0.2 controller + `overlay.show`，通过 CDP 在可见的显式回复面板中真实点击。验证快捷回复 ack、文本回复 `"reply text OK"`、快捷 stop、快捷 ignore 均转发 `notifications/user_reply`，每条 `version=1`/`source=overlay`/`seq>0`；不产生 consent/decision 通知；ignore 隐藏消息 overlay 与回复面板；清理确认 endpoint 不存在、runtime/Electron 退出。证据目录：`overlay-reply-2026-12-19T22-54-23-322Z`、`overlay-reply-2026-12-19T22-55-00-065Z`、`overlay-reply-2026-12-19T22-55-06-540Z`（连续 3 次通过）。
  - 此结果关闭此前“真实用户点击回复 E2E 未测”的 runtime/Electron/UI 点击层缺口；**host `handleUserReply` → backend `SubmitInput`/`Cancel` 的真实模型回复打断路由仍未单独 E2E 测试**。
- **`scripts/tests/skydive/overlay-exclusion.mjs` + `scripts/tests/skydive/windows/compare-jpeg-region.ps1`**：真实 WGC image-tap 1280x800（50%，primaryMonitor）与位于顶部中央 overlay 下方的 WPF 白色 fixture；先取基线 JPEG，再显示真实 H-9 状态 overlay 与 H-10 消息 overlay 取新帧并比较对应区域像素（JPEG 区域比较辅助脚本输出压缩 JSON 统计）。
  - H-9 状态 overlay 可见（`思考中`），屏幕矩形 `[1014,40,1552,161]` → 图像 `[507,20,776,81]`：显示前后 avg luma 244.59，avgChannelDiff 0，changedPct 0。
  - H-10 消息 overlay 气泡可见，屏幕矩形 `[895,28,1667,114]` → 图像 `[448,14,834,57]`：avg luma 205，avgChannelDiff 0，changedPct 0。
  - 底层 fixture 保持明亮（avg luma ~233）；清理后无 helper/新增进程。证据目录：`overlay-exclusion-2026-12-19T22-54-29-570Z`。
  - 此结果关闭此前“LLM 状态/消息 overlay 真实 WGC 像素排除未验证”的缺口；但**并非全部自有 overlay 已验证**：状态卡、回复面板、agent 光标/标注/停止 overlay 及完整矩阵尚未做真实 WGC 像素采样。

## 静态检查（本轮）

- `node --check clients/electron/src/main.js` 与两个新 `.mjs` 通过；`compare-jpeg-region.ps1` PowerShell parser 0 errors。
- `node --test scripts/node-repl/*.test.mjs scripts/supply-chain/*.test.mjs` → **85 pass / 0 fail**；`git diff --check` exit 0（仅 CRLF 提示）。
- 本轮无 Go 源码改动。

## 限制与后续跟进

- **H-8**：runtime/能力中的 `overlay_exclusion_unverified` / `overlayExclusion:"unverified"` 保守保留不变，因为尚未对全部自有 overlay（状态卡、回复面板、agent 光标/标注/停止 overlay 等完整矩阵）完成真实 WGC 像素采样；上述状态/消息 overlay 两个实测通过不等于全矩阵已证明。专用 chunked resource 传输仍未接线（`chunked_resource_not_wired`）。
- **H-9/H-10**：状态/消息 overlay 的 WGC 像素排除已实测通过；回复面板真实点击的 runtime→Electron `notifications/user_reply` 链路 3 次通过，但 host `handleUserReply` → backend `SubmitInput`/`Cancel` 的真实模型端到端路由仍未单独验证；元素锚点中心点 fallback、畸形 `show_overlay` 参数 robustness 测试缺口仍在。（2026-12-20 后续更正：元素锚点 frame 已由 runtime 解析；仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点。）
- **其他未闭环**：H-2 硬件 H.264 MFT 仍 degraded；H-6 `.github/workflows/windows-interactive-e2e.yml` 尚未在自托管交互桌面 runner 实际执行；M-7 完整 LLM 开始菜单/任务栏/UWP 开窗与 hover/drag 未实现/未测试（默认 available + kill switch 策略仍待评审）；M-6 `Ctrl+Alt+E` 仍未被 WPF PreviewKeyDown fixture 观察到（AltGr/系统键语义；`Ctrl+A`/`Ctrl+Shift+E` delivered）。
- 文档同步：`14-requirements-priorities.md`（顶部进展与 §5.14 追加、§6 链接）、`15-next-phase-requirements-baseline.md`、`docs/ARCHITECTURE.md`、`18`/`19`/`20` 需求文档状态说明、执行计划、`scripts/tests/skydive/README.md`、`clients/electron/README.md`。
