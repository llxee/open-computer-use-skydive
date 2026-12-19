# Skydive M-7 桌面窗口发现/重绑 E2E 与桌面图标预算、双击修复

日期：2026-12-20

## 背景

M-7 已实现桌面观察与 `desktopPoint` 点击 v0.2 纵向切片，但仍缺少“点击后新窗口被发现并重绑到当前 session”的真实设备验证，以及桌面图标列表在任务栏/开始菜单 shell 元素之前被截断、多击序列在两次点击间重新校验导致双击间隔过长的问题。本轮由 orchestrator 修复并在真实设备验证；本记录归档文档与提交（文档步骤未修改源码/测试）。

## 实现/修复

- **`apps/OpenComputerUseWindows/runtime.ps1`（嵌入 runtime 二进制）**：
  - 桌面 shell 观察预算：`DesktopMaxElements` 由 120 提升到 256，新增 `DesktopMaxIconElements=160`；desktop root 获得最多 `min(160, max(8, maxElements-64))` 个元素，避免桌面图标列表被任务栏/开始菜单 shell 元素挤占而截断在 32。实机 observe 现返回 139 个元素并包含新建桌面快捷方式（index 105，此前 120/32 图标预算会截断）。
  - 桌面多击序列：`Invoke-RealtimeDesktopAction` 在初始指针移动 + 命中校验后，不再在每次点击之间调用昂贵的 `Get-DesktopHitInfo` 重新校验；`clickCount>1` 时点击间隔 50ms（25ms down/up），使 `clickCount=2` 落在系统双击间隔内。真实测试 `desktop-window.mjs` 对 WPF fixture 双击得到 `doubleClicks=1`、`verifyClicks=0`，action `ok/delivered`。
- **`scripts/tests/skydive/fixtures/wpf-fixture.ps1`**：新增 `-ChildTitle`（默认 `OCU Fixture Child Window`）、`openWindowButton`（追加在 `recordEditButton` 之后，保持既有元素 index 不变；点击后打开/复用带 `ChildTitle` 的 WPF 子窗口）、state 字段 `openClicks`/`doubleClicks` 与 `PreviewMouseDoubleClick` 计数。既有 `actions-text.mjs` 在 fixture 变更后仍通过（证据 `actions-text-m7-20261220-071335`，exit 0，全部检查 true 含 `set_value`/`type_text` 与无 verify click 副作用）。
- **新增 `scripts/tests/skydive/desktop-window.mjs`**：真实 M-7 窗口发现/重绑 E2E（无需模型提供方）：runtime serve + WPF fixture → 窗口 observe 获取 `openWindowButton` 的 window-local frame → 新鲜桌面 observe → 在最新桌面 snapshot 下对 fixture 空白区域 `desktopPoint` 双击 → fixture `doubleClicks=1` → 以绝对 fixture 按钮坐标 `desktopPoint` 点击并 `waitForWindowMs:12000` → action `ok/delivered`、`windowDiscovery.status=window_found`、`newWindow=true`、`foregroundChanged=true`、`windowTitle` 含 `OCU M7 Child Window`、存在 `boundWindowId`；随后 `observe scope:auto` 返回 `scope=window`、相同 `windowId`、`binding.source=desktop_discovery`、elements/text 存在；fixture `openClicks=1`。证据 `desktop-window-2026-12-19T23-12-31-612Z`（位于 `<TEMP>\opencode\skydive-test\`，不提交）；清理确认 runtime/fixture 退出、endpoint 不存在、无 helper/新增进程。

## 静态/回归检查（本轮）

- `node --check scripts/tests/skydive/desktop-window.mjs` 通过；`runtime.ps1` 与 `wpf-fixture.ps1` PowerShell parser 0 errors；`go build ./...` 通过；`go test ./internal/runtimecmd ./internal/rtproto` 重跑通过（首次合并运行出现既有 `TestV2DesktopClickValidationAndRefusals` 一次 3s wait 瞬态超时，单独重跑 0.03s 且完整 runtimecmd 1.34s 通过）；Node tests 85 pass / 0 fail；`actions-text` E2E 通过；`git diff --check` exit 0。
- 本地重建 `dist/windows/amd64/open-computer-use.exe`（ignored，不提交）。

## 限制与未验证（诚实记录）

- **桌面快捷方式点击未能端到端验证**：该工作站用户桌面图标处于隐藏状态（注册表 `Explorer\Advanced\HideIcons=1`，截图仅壁纸），任务栏自动隐藏且被全屏 Edge 覆盖，开始菜单观察/命中测试受 cloaked/Start11 shell 表面影响；因此“通过隐藏桌面图标/开始菜单/任务栏/UWP 真正打开未运行程序”的完整 LLM 鼠标开窗流程仍是环境测试缺口，不宣称通过。未永久修改任何用户设置，未残留快捷方式/临时文件。
- 本轮真实验证覆盖的是 `desktopPoint` 双击与“点击已观察按钮 → 新子窗口被发现 → `scope:auto` 重绑到 `desktop_discovery` 窗口”路径；完整桌面/开始菜单/任务栏/UWP 开窗、多显示器/隐藏图标/Start11 场景、desktop hover/drag（仍 `desktop_mouse_drag_hover_unavailable`）仍未实现/未验证。
- 桌面鼠标默认 available + `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` kill switch 与需求草案 17 默认关闭/opt-in 的策略差异仍待评审；通用 `method:"global"` 仍拒绝/`globalInput=unavailable`。
- 既有未闭环：M-6 `Ctrl+Alt+E` 未被 WPF PreviewKeyDown 观察到（AltGr/系统键语义；`Ctrl+A`/`Ctrl+Shift+E` delivered）；H-8 chunked resource 未接线；H-6 自托管交互式 workflow 未实际运行；H-2 硬件 H.264 MFT degraded；H-10 host 真实模型回复打断路由未单独 E2E；状态卡/回复面板等完整自有 overlay 像素矩阵未全部采样（`overlay_exclusion_unverified` 保守保留）。
- 文档同步：`14-requirements-priorities.md`（顶部进展、§5.14 M-7 追加、§6 链接）、`15-next-phase-requirements-baseline.md`、`docs/ARCHITECTURE.md`、`17-desktop-mouse-window-opening-requirements.md`、执行计划、`scripts/tests/skydive/README.md`。
