# H-8 收尾：agent 光标/标注/停止 pill 自有 overlay 矩阵完成与 `overlayExclusion:"partial"`

日期：2026-12-20

## 背景

H-8（显示器捕捉）要求 Skydive 自有 overlay 绝不进入模型可见的 WGC 帧。此前已对采集指示器、状态卡、H-9 状态 overlay、H-10 消息 overlay 与回复面板做过真实 WGC 像素采样，但 agent 光标/标注/停止 pill 在 Electron 参考宿主尚未实现（`internal/overlay` 仍为静态领域），完整规范矩阵无法采样，runtime 因此保守保留 limitation `overlay_exclusion_unverified` 与 `media.images.tap.overlayExclusion:"unverified"`。本轮补齐 Go runtime 生产者与 Electron 参考宿主 surface，并对全部已实现 Electron 表面做真实 WGC image-tap 像素验证，据实收敛能力声明。

## 主要改动

### Go runtime 生产者与能力（`internal/runtimecmd`、`internal/rtproto`）

- 新增 `rt_overlay_agent_windows.go`：v0.2-gated `cursor.move`（x/y ±100000，`durationMs` 0–5000 默认 300）、`cursor.stop`、`overlay.annotate`（复用 `overlay.show` 有界图形 schema，仅绝对锚点；元素锚点明确拒绝）、UI-role `ui.stop`，以及 runtime→UI 的 `ui.agentCursor`、`ui.overlayAnnotation`、`ui.chrome`（停止 pill 可见性）通知。
- `ui.stop` 与 controller `media.stop` 共用 `stopMediaLocked`（取消待决采集授权/启动尝试、停止 helper、幂等），要求活动 v0.2 session；`media.start` 成功、停止或媒体丢失时发送 `ui.chrome` 过渡。
- turn 结束、session stop、断连时统一隐藏光标并清除标注（`resetAgentOverlayLocked`）。
- `rtproto`：新增 `MaxAgentCursorDurationMs=5000`、`DefaultAgentCursorDurationMs=300`、`MaxOverlayAnnotationGraphics=8`；`extensions.overlay` 增加 `agentCursor`（available、max/default duration）、`annotation`（available、maxGraphics）、`stopChrome`（available、requiresCapture）；`media.images.tap.overlayExclusion` 由 `"unverified"` 改为 `"partial"`；limitation 代码 `overlay_exclusion_unverified` 为兼容保留，message 更新为已验证矩阵与残余缺口。

### Electron 参考宿主

- 全屏点击穿透、非焦点、内容保护的 `agent-overlay`（光标 glyph + 安全 SVG 标注）与小型可鼠标交互、非焦点、内容保护的 `stop-pill`；内容保护失败关闭；`ui.stop` IPC 并校验 sender frame。
- `clients/electron/src/overlay/agent-overlay-model.mjs` 严格校验 payload、seq 单调、坐标映射（`screen` 物理像素 → overlay CSS 像素；`windowPoint` 归一化）、完全离屏几何丢弃，并复用 `cleanDisplayText`。

### 测试与 E2E

- `scripts/tests/skydive/overlay-exclusion.mjs` 扩展：显示 agent 光标、标注与停止 pill 并采样对应图像区域；停止 pill 最后点击（触发真实 `ui.stop`，之后不再取帧）。

## 真实验证（证据在仓库外，不提交）

- **Go**：`go test ./internal/rtproto ./internal/runtimecmd` 通过；新增 `TestOverlayAgentSurfacesRequireV2`、`TestOverlayAgentRequestsValidateClosedSchemas`、`TestOverlayAgentNotificationsDeliverToUI`、`TestOverlayAgentWithoutUISucceedsWithZeroDelivery`、`TestUIStopRequiresV2Session`、`TestUIStopStopsMediaAndIsIdempotent`、`TestOverlayAgentStateClearedAtTurnAndSessionEnd`。
- **Node**：`node --test scripts/node-repl/agent-overlay.test.mjs` 11/11（含 normalized payload 重新校验 round-trip）。
- **真实 WGC image-tap E2E**：`overlay-exclusion-2026-12-20T08-16-34-467Z` `PASSED=true`、31/31 checks；agent cursor 图像区域 `[319,207,337,225]`、annotation `[383,124,638,207]`、stop pill `[1145,710,1269,744]` 均与基线零区域差异；点击停止 pill 后 media `streaming→stopped`。
- 本地重建 dist runtime exe（ignored，不提交）。

## 限制与未闭环

- 光标运动轨迹未逐像素采样（仅验证静态落点/放置）。
- 停止 pill 的真实鼠标命中与“不激活”行为未验证（E2E 经 CDP 点击，沿用显式 UI 先例）。
- 内容保护失败关闭路径仅单测覆盖。
- 多显示器/混合 DPI 不在范围（L-2）。
- 原生授权/确认对话框在采集开始前或暂停期间显示（按设计不入镜，未做像素采样）。

## 受影响文件

- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_agent_windows.go`（新）
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_agent_windows_test.go`（新）
- `apps/OpenComputerUseWindows/internal/runtimecmd/{protocol_server.go,rt_media_windows.go,rt_server_windows.go,rt_session_windows.go,rt_v2_windows.go}`
- `apps/OpenComputerUseWindows/internal/rtproto/{version.go,rtproto_test.go}`
- `clients/electron/src/main.js`
- `clients/electron/src/overlay/{agent-overlay-model.mjs,agent-overlay.html,agent-overlay.css,agent-overlay.js,agent-overlay-preload.cjs,stop-pill.html,stop-pill.css,stop-pill.js,stop-pill-preload.cjs,llm-message-model.mjs}`
- `scripts/node-repl/agent-overlay.test.mjs`（新）
- `scripts/tests/skydive/overlay-exclusion.mjs`
- 文档：`docs/design-docs/skydive-realtime/{05-overlay-and-annotations,14-requirements-priorities,18-display-capture-requirements,README}.md`、`clients/electron/README.md`、`scripts/tests/skydive/README.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`

## 2026-12-20 追加：停止 pill 真实鼠标点击、光标运动采样与失败关闭注入单测

> 以下内容覆盖上文“限制与未闭环”中的对应旧表述（光标运动轨迹未采样、停止 pill 真实鼠标命中/不激活未验证、内容保护失败关闭仅单测）；原记录作为历史保留。提交：`dca59d8 test(skydive): verify H-8 stop click, cursor motion and fail-closed protection`。

- **停止 pill 真实鼠标点击**：E2E 不再经 CDP 点击停止 pill，而是经 runtime 的真实桌面鼠标点击（`observe(desktop)` → `actions.append` desktopPoint 点击 → `actions.finish`）；点击前后前台窗口均为 `OCU Exclusion Probe`（同一 hwnd，未被激活/抢焦点）。证据 `overlay-exclusion-2026-12-20T09-34-35-345Z` 与最终复跑 `overlay-exclusion-2026-12-20T09-37-42-966Z` 均 `PASSED=true`、36/36 checks。
- **光标运动轨迹采样**：`cursor.move` `durationMs=800`，经 CDP 采样 19 次（7 个不同中间位置），x/y 单调推进，最终位置精确等于期望的 overlay CSS 坐标 `(1020,385)`。WGC 像素排除仍只在最终静止位置证明，未对动画中间帧做 WGC 像素采样。
- **失败关闭内容保护注入单测**：新增 `clients/electron/src/overlay/content-protection.mjs`（`applyContentProtection`，main.js 用于 agent overlay 与 stop pill 的创建/呈现）；`scripts/node-repl/content-protection.test.mjs` 覆盖成功、缺失 `setContentProtection`、`setContentProtection` 抛错、注入 protect 失败 → 永不 ok。Node 测试总计 24/24 通过。
- **受影响文件（追加）**：`clients/electron/src/overlay/content-protection.mjs`（新）、`scripts/node-repl/content-protection.test.mjs`（新）、`clients/electron/src/main.js`、`scripts/tests/skydive/overlay-exclusion.mjs`。
