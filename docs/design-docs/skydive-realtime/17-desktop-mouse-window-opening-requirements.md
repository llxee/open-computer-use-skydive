# 桌面鼠标开窗需求（LLM 用鼠标打开程序/窗口，M-7）

> 状态：需求与规格草案（2026-12-20），用于评审与后续设计。**2026-12-20 已实现 v0.2 纵向切片并真实验证**：observe `scope:"window"|"desktop"|"auto"` additive 桌面快照（virtualScreen、windows、taskbar/Start/desktop shell、桌面图标、elements、64KiB 裁剪）；`desktopPoint`/`desktopElement` 点击经 PowerShell 桌面预检 + `SendInput`（命中/前台/完整性/UIPI/安全桌面拒绝、受保护目标确认、有界窗口发现/重绑 `waitForWindowMs`）；provider schema/提示；能力 `desktop`/`observe.scopes`；kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0`（**默认 available**，与本文原提案默认关闭/显式 opt-in 不同，记为待评审决策）。真实 probe：desktop observe `scope=desktop`、virtualScreen 5120x1600、26 窗口/79 元素、fixture 前台；`desktopPoint` click delivered ok（windowDiscovery `no_window`，`waitForWindowMs=0`）。**2026-12-20 追加**：桌面 shell 观察预算 `DesktopMaxElements` 120→256 并新增 `DesktopMaxIconElements=160`（desktop root 获 `min(160,max(8,maxElements-64))`，实机 observe 139 元素含 index 105 桌面快捷方式）；桌面多击在初始命中校验后不再逐击重新 `Get-DesktopHitInfo`，多击间隔 50ms；`desktop-window.mjs` 真实验证 `desktopPoint` 双击（WPF `doubleClicks=1`/`verifyClicks=0`）与点击观察按钮 → `windowDiscovery.status=window_found`/`newWindow=true`/`windowTitle=OCU M7 Child Window`/`boundWindowId` → `observe scope:auto` 以 `binding.source=desktop_discovery` 重绑并返回 elements/text（证据 `desktop-window-2026-12-19T23-12-31-612Z`，`actions-text` 仍通过）。**尚未实现/验证（2026-12-20 后续更正，见下方 `desktop-open-run17` 追加）**：该工作站桌面图标隐藏（`HideIcons=1`）；主任务栏确为自动隐藏（隐藏时 `IsWindowVisible` 仍为 true 且 rect 保持 `{0,1492,2560,108}`，更正 `desktop-open-run7` 的“基线即完整可见”判断），可由末行绝对鼠标移动揭示/离开隐藏；开始菜单 `CoreWindow`（UWP/compositor）不被 runtime 作为可见顶层窗口观察，经桌面图标/开始菜单/任务栏/UWP 打开未运行程序的完整 LLM 开窗流程仍未验证（不宣称通过）；desktop hover/drag 已实现并真实验证（`desktop-window-2026-12-20T05-10-17-603Z`：hover enter=1；drag start/move/complete=1/20/1，起点 `{253,265}` → 终点 `{353,265}`；`durationMs`/`button`/`toX`/`toY` 严格校验，drag 终点同样 preflight/确认/重校验）；通用 `method:"global"` 仍拒绝/`globalInput=unavailable`，不提供 `launch_app`/shell。详见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.10/§5.14 与 [`20261220-0715-skydive-m7-window-discovery-e2e.md`](../../histories/2026-12/20261220-0715-skydive-m7-window-discovery-e2e.md)。
>
> 优先级：**M-7 / Major（架构变更）**（见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.10）。用户于 2026-12-20 要求把“允许 LLM 用鼠标操作打开程序/窗口而不是 `launch_app`/tool call”的 Major 需求加入需求文档。
>
> 锚点：既有 MVP 基线 `12-mvp.md`、协议 `13-protocol-v0.1.md` 与后续需求 [`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md) 均不因本文改变；批量动作与组合键见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)。本需求属于后续可协商扩展，必须保证 v0.1 与旧 `mcp`/`call`/`snapshot`/JS REPL 行为零回归。
>
> **设计北极星 / 目标层次（2026-12-20 强调）**：本项目基本目标是让 **LLM 像真人一样操作电脑**——真实键盘/鼠标操纵真实桌面与窗口 UI，包括**用鼠标点击桌面/任务栏/开始菜单来打开程序与窗口**。窗口/元素解析 + UIA 观察是当前快速可靠的**子集加速器**，应保留优化，但不是产品边界；M-7 是朝真人式键鼠操作目标推进的关键一步（补齐“解析不到的桌面/开始菜单 UI 也要能像人一样操作”），不是孤立附加功能。安全/授权/受保护确认/UIPI/用户接管/能力诚实不变；当前桌面观察/`desktopPoint` 点击与 hover/drag 已实现，完整开窗流程仍有限制；窗口策略不废弃。
>
> **2026-12-20 追加（M-7 桌面开窗真实 probe 与组合键投递语义；其中 `desktop-open-run7` 的任务栏“基线即完整可见/被遮挡阻塞/hover 不适用”判断已被下方 `desktop-open-run17` 追加更正）**：新增 `scripts/tests/skydive/desktop-open.mjs`（runtime-only：desktop observe/hover/`desktopPoint`/`desktopElement`/`press_key`，无 media 与采集授权；窗口清理仅对本 probe 打开的窗口发 `WM_CLOSE`，见 `windows/close-window.ps1`）。实机 `desktop-open-run7`：virtualScreen 5120x1600；`Shell_TrayWnd` {0,1492,2560,108} 在基线即完整可见（**更正此前“任务栏自动隐藏”的记录**：任务栏并未自动隐藏），`Shell_SecondaryTrayWnd` {2560,1368,2560,72}；因此 hover 显示/离开隐藏检查如实为 `not-applicable`，不计为通过。任务栏/开始菜单点击被**遮挡**而非安全拒绝：主任务栏命中点为 OpenCode `RuneWindow`（hwnd 24708162/pid 40576），副任务栏命中 Edge；时钟点击被 probe 自身命中守卫拦下未发送，Start 的 `desktopElement` 点击被 runtime 以 `action/stale_target`（“The window under the desktop element point changed”）拒绝；未点击/移动/关闭任何遮挡窗口，未修改任何用户设置。`Ctrl+Alt+E`（Everything 已在运行：可见 EVERYTHING 窗口 hwnd 7026446/pid 27052，pids 5948/27052；`RegisterHotKey` probe 返回 win32Error 1409/alreadyRegistered）在 chord 修复后 `press_key` 结果为 `ok`/`delivered`，约 20ms 的前台采样器捕捉 fixture→Everything→fixture，`hotkeyActivatedProgram=true`、`hotkeyOpenedNewWindow="not-applicable"`（无新窗口/进程），fixture `chordCount=0`；Everything 保持原样。`cleanupOk`，未启动 Notepad。结论：完整“打开程序”流程当前被窗口排列（任务栏被应用窗口遮挡）阻塞，而非 runtime/安全阻断；用户移开/最小化遮挡窗口后同一 probe 可继续覆盖时钟浮出与开始菜单。**组合键投递语义**：完全注入后的前台断言失败不再把已完成的投递变成 `protocol/internal_error`“Action backend failed”；`Send-KeyChord` 仅包裹投递后断言并返回 `delivered`+`foregroundChanged`（按键始终逆序释放），runtime 在 OK 路径附带结果 extra `foregroundChanged:true` 与 limitation `foreground_changed_after_chord_delivery`，序列中途中止仍报错。详见 [`20261220-1907-skydive-chord-foreground-delivery.md`](../../histories/2026-12/20261220-1907-skydive-chord-foreground-delivery.md) 与 [`20261220-1910-skydive-m7-taskbar-hotkey-probe.md`](../../histories/2026-12/20261220-1910-skydive-m7-taskbar-hotkey-probe.md)。
>
> **2026-12-20 追加（`desktop-open-run17`：任务栏揭示、时钟浮出、Start 点击与 UWP 观察边界；更正上文 `desktop-open-run7`）**：`scripts/tests/skydive/desktop-open.mjs`（本地未提交测试脚本改动）现端到端通过：`passed=true`、`failedChecks=[]`，checks 共 10 项：7 项布尔为 true（`taskbarRevealedOnHover`、`hotkeyActivatedProgram`、`clockFlyoutOpened`、`flyoutClosed`、`startMenuOpened`、`taskbarHiddenAfterLeave`、`cleanupOk`；`appClosed`/`hotkeyOpenedNewWindow` 为 `not-applicable`，`appOpenedFromStart="blocked"`）。主任务栏确为自动隐藏；隐藏时 `IsWindowVisible` 仍为 true 且完整 rect 保持 `{0,1492,2560,108}`，故此前“基线即完整可见/被窗口遮挡阻塞”的判断有误。真实揭示：用 `SendInput` `ABSOLUTE|VIRTUALDESK` 单次绝对鼠标移动到主任务栏中心所在的最后一条屏幕行 `(1280,1599)`（需由主任务栏 rect 推导，不能取虚拟屏中心 x=`2560`，那是显示器边界）→ `Shell_TrayWnd` 显示；移到 `(1280,800)` 离开后隐藏。时钟 `(2500,1546)`（`TrayNotifyWnd`→`Shell_TrayWnd` root）：`desktopPoint` 点击 `ok`/`delivered`，前台 Everything→`通知中心`；关闭点击 delivered，关闭后前台 `Shell_TrayWnd`；随后经授权的 `Ctrl+Alt+E`（激活已运行的 Everything）释放前台，使 Start 后的 Escape 能恢复应用前台。Start `(41,1546)`（已观察 `StartButton`）：`desktopPoint` 点击 `ok`/`delivered`（与 hover 同一快照、中间无长 observe），点击后前台为 `Windows.UI.Core.CoreWindow` 标题 `搜索`（pid 20120、`SearchHost`、hwnd 132026）；但随后 runtime 观察返回 `startMenu.visible=false`、`foregroundWindow=null`，`observe(windowId=132026)` 返回 `action/target_not_found`——UWP/compositor 的 Start/搜索 `CoreWindow` 不作为可见顶层窗口枚举/观察（UWP/shell 观察边界）。因此无法安全选择 Notepad/应用（`appOpenedFromStart="blocked"`，未盲点/盲输入）；Start 经带守卫的原始 `SendInput` Escape 关闭，`closedCleanly=true`，关闭后前台 Everything；未启动 Notepad。`Ctrl+Alt+E` 热键结果 `{status:"ok", delivery:"delivered", foregroundChanged:true, limitations:["foreground_changed_after_chord_delivery"]}`；约 20ms 前台采样器 fixture→Everything→fixture；`hotkeyActivatedProgram=true`、`hotkeyOpenedNewWindow="not-applicable"`（Everything 已在运行，pids 5948/27052 不变）。`cleanupOk=true`；未修改用户设置；清理后任务栏保持隐藏。**残余限制（诚实）**：完整 M-7“经开始菜单打开未运行程序”的 LLM 流程仍未验证，失败点在 Start/搜索 UWP 窗口不可观察（及 cloaked 窗口命中测试），而非任务栏揭示或 Start 点击投递；经 Everything 自身搜索 UI 或 `Win+R` 开程序本轮未测试；不宣称程序打开已通过。证据 id `desktop-open-run17`，证据文件位于 OS 临时目录（不提交）；详见 [`20261220-2115-skydive-m7-taskbar-start-clock-probe.md`](../../histories/2026-12/20261220-2115-skydive-m7-taskbar-start-clock-probe.md)。
>
> **2026-12-20 追加（桌面指针移动速度与 desktop-only `move` 动作，仅静态验证）**：新增 additive v0.2 桌面专用 `move` 动作（目标仅 `desktopPoint`/`desktopElement`，`method` 仅 `"auto"`，参数 `{"method":"auto","speedPxPerSec":N}`，speed 可选、默认 1200、范围 50..20000 px/s；以真实 `SendInput` 绝对插值移动指针且不按下任何鼠标键；与 hover 相同的桌面预检/命中/完整性/UIPI/受保护目标确认流程，到达并重新命中校验后返回 `delivered`；不做窗口发现）。桌面目标 `click`/`hover` 与 `drag` 新增可选 `speedPxPerSec`（50..20000）：click/hover 为接近目标的行进速度，drag 为按住按键的行进速度且不能与显式 `durationMs` 同时使用（否则拒绝；drag 时长由距离/速度推导）；行进时间 = 距离/速度，若计算需超过 5000ms 则在输入前拒绝。未提供 `speedPxPerSec` 时既有 teleport click 与 `durationMs` hover/drag 行为不变；非桌面目标拒绝 `speedPxPerSec`。能力 `extensions.desktop.mouse` 增 `move:true`、`minMoveSpeedPxPerSec:50`、`maxMoveSpeedPxPerSec:20000`、`defaultMoveSpeedPxPerSec:1200`；`rtproto`/`rtcore` 常量、`runtimecmd` 分发与确认展示、`agentopenai` `perform_action` schema（`move` enum + 可选 `speedPxPerSec`）与提示词规则 12 已更新；`runtime.ps1` 新增 `Get-DesktopPointerTravelDurationMs`/`Move-DesktopPointerSmooth`，`Invoke-RealtimeDesktopAction` 支持 click/hover/drag/move 与速度校验/5000ms 上限。验证仅静态：`gofmt` 干净、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/runtimecmd -run 'TestDispatchDesktopMoveAndSpeedRequests|TestV2Desktop'` 通过、新增 `scripts/tests/windows-desktop-pointer-speed.test.ps1` 在 powershell.exe 5.1 与 pwsh 均通过、`runtime.ps1` parser 0 errors、`node --check desktop-window.mjs` exit 0。`scripts/tests/skydive/desktop-window.mjs` 已加入 `desktop-move`（speed 900）与 hover 接近速度（speedPxPerSec 1200）步骤，但真实桌面/Electron E2E 本轮因用户要求不接管电脑而**未重跑**，等待真实桌面验证，不宣称通过；完整 M-7 开窗限制（Start/搜索 UWP 观察边界等）不变。详见 [`20261220-2127-skydive-desktop-pointer-speed.md`](../../histories/2026-12/20261220-2127-skydive-desktop-pointer-speed.md)。

## 0. 背景与问题

用户目标：让 LLM 能**像人一样用鼠标**打开当前尚未运行/未打开的程序与窗口——通过桌面快捷方式、任务栏、开始菜单（Start menu）或已有应用窗口/菜单——而不是调用 `launch_app`、shell 或脚本类工具。模型必须先观察、只能点击观察到的 UI 控件，找不到或打不开时如实报告。

当前实现约束（截至 2026-12-20，未改代码）：

- 实时 `observe` 与动作面向**单个固定窗口**：host 通过 `--window-id` 固定观察目标（`cmd/skydive-agent-host`、`runtimeadapters.WindowID` 在未显式传 `windowId` 时钉住观察窗口）；`windowPoint` 坐标属于该观察窗口而不是桌面，动作仅允许窗口内 UIA 元素 `element` 或窗口内 `windowPoint`，没有桌面级坐标/目标。
- 实时模式**禁止 `method:"global"`**（`internal/rtcore` 返回 `safety/global_input_disabled`），能力中 `globalInput` 为 `unavailable`（`global_input_disabled`），运行时会剥离子进程的全局输入 fallback 环境开关；实时 `click auto` 走窗口消息/UIA，没有桌面级鼠标移动、悬停（hover）、拖拽（drag）或系统级指针注入路径。
- 没有桌面/任务栏/开始菜单/顶层窗口集合观察（例如实时 `observe` 只返回当前目标窗口的 UIA 元素），也没有“点击后新窗口/复用窗口被发现并重绑到当前 session”的机制，更没有等待应用启动/启动延迟/模态对话框（modal）的语义。
- 因此仅增加参数或工具名无法达成目标：需要在实时路径新增桌面/窗口集合观察、系统级鼠标指针控制（如 `SendInput` 鼠标事件或等效机制）、多窗口发现/跟随/重绑以及相应安全边界（桌面前台/命中校验、UIPI/完整性、受保护目标确认、用户接管/释放、能力协商与诚实限制）。这改变实时观察与输入/安全架构，故定为 **Major（架构变更）** 而非 High；不应作为局部补丁或将通用 `method:"global"` 直接放开。

> 与既有“非目标”的关系：本需求仍**不是** `launch_app`/shell/脚本启动器，也不重新启用通用 `method:"global"`；它要求的是受独立能力与安全门控的“桌面鼠标 UI 操作 + 多窗口发现/重绑”架构。旧 [`03-action-scheduler.md`](03-action-scheduler.md) 中的 `launch_app`/`focus` 调用式动作不属于本需求，也不在 v0.1/实时 MVP 中开放。

## 1. 目标与交互语义

- 模型通过**显式模型步骤**（一次 `perform_action`/工具调用）执行鼠标移动/点击（必要时 hover/drag），先观察桌面/任务栏/开始菜单/窗口集合，再点击观察到的图标、按钮或菜单项以打开或激活程序/窗口。**不提供直接启动 API**（无 `launch_app`、无 shell/PowerShell/命令执行、无 `ShellExecute` 隐藏启动）。
- 支持的典型路径：点击桌面快捷方式；点击任务栏图标；点击开始菜单/开始屏幕中的已固定/已列出应用；在已打开应用的窗口内点击菜单项打开新窗口/子窗口；点击后应用启动需等待（启动延迟）并产生新窗口或复用/聚焦已有窗口。
- 观察优先与如实报告：只能点击最新观察中出现的 UI 控件/坐标；找不到目标程序、菜单项不可见、点击无效果、程序启动失败或窗口未出现时必须如实报告，不得编造“已打开”。
- **区分“点击已投递”与“程序/窗口已打开”**：click 的 `delivered` 只表示输入事件已投递，不等于应用已启动或窗口已就绪；结果需分别表达鼠标动作结果与后续窗口发现/确认结果，模型需基于新观察判断是否成功。
- 动作按明确模型步骤执行；如需在同一调用内串联多个步骤（例如 `click` + `wait` + `observe`/后续点击），可复用 [`16-batched-input-requirements.md`](16-batched-input-requirements.md) 的批量语义；批量不是本需求的必要条件。

## 2. 能力与架构需求

### 2.1 观察能力（桌面与窗口集合）

- 新增可协商的桌面级/显式窗口集合观察能力：可观察桌面范围（含桌面图标区域）、任务栏、开始菜单/开始屏幕（在打开时）、当前顶层窗口列表及新出现/复用的窗口；返回结构化、隐私保护的数据（例如窗口/元素身份、`windowId`/PID/进程名/标题摘要、frame/几何、可见/启用状态、可操作 action、是否受保护/受限于策略），尺寸有界并受元素/文本预算限制。
- 隐私与脱敏：不得采集或回传密码字段值、密钥/凭据文本；沿用既有 `nameDigest`/密码字段 withheld/观察文本裁剪与脱敏约定；开始菜单搜索框等输入仅作为普通输入控件处理，不读取敏感历史；截图/图像能力（若需要）受现有采集授权、指示窗与像素排除约束，不因本需求绕过。
- 观察结果必须可区分窗口集合变化（新窗口出现、已有窗口被激活/复用、模态对话框出现、窗口关闭），并提供稳定的窗口身份用于后续观察/动作绑定。
- 无可用桌面观察能力或权限不足时明确返回 `unavailable`/`degraded` 与原因码，不伪装已看到桌面/开始菜单。

### 2.2 桌面级鼠标指针控制

- 新增独立能力下的鼠标移动/点击（以及菜单/拖拽所需的 hover/drag，如经评审纳入）路径，作用域为桌面/全局指针或经校验的桌面坐标，而不是仅窗口消息/UIA；需要系统级指针注入（如 `SendInput` 鼠标事件或等效非 posted 机制），并配合目标校验（见 §3）。
- 支持“点击后等待新窗口/激活窗口出现”的有界语义：例如等待/轮询新窗口或目标窗口激活（提案：默认 `maxWaitForWindowMs` 约 5000–15000 ms、轮询间隔约 100–250 ms、可配置并在能力中公布；具体默认值/上限待评审）。超时返回明确未确认结果，不静默无限等待、不自动重试已投递的 unknown 点击。
- 多窗口发现/重绑：点击后 runtime 必须能发现新出现的顶层窗口或复用的已有窗口（含同一 PID 的启动延迟窗口/模态框），将其暴露给模型并在同一 session 内允许观察/操作（重绑/更新当前观察目标或提供显式切换目标）。**不得让 session 永久卡死在初始 `--window-id` 上**；原窗口仍存在/关闭时需如实报告当前活动窗口集合与绑定状态。
- 启动延迟/模态处理：支持等待窗口出现的返回语义（window found / timeout / multiple candidates / foreground changed 等），对 UAC/UIPI 提升窗口、受保护桌面或不可操作窗口拒绝并说明原因，不把“点击已送达”误报为“窗口已打开”。

## 3. 交互与结果语义

- 动作保持显式模型步骤，不做“点击后自动猜并继续操作”的隐式链路；自动发现窗口是**观察/绑定**行为，不等于自动执行下一步动作。
- 点击目标校验：`desktopPoint`/桌面元素点击必须绑定最新观察（`snapshotId` 或新的桌面快照 ID）与窗口/元素身份/几何；执行前校验坐标位于观察到的目标控件/区域、命中窗口身份与观察一致、桌面/几何未变化；过期/不匹配返回 stale/失效错误，不点击未观察位置。
- 参数与边界：桌面坐标有界且校验虚拟桌面/显示器范围；限制坐标偏移/移动距离（如需要）、调用频率与超时；所有等待/轮询有界且可中断；沿用批次上限（若用批量）与循环保护，防止模型无限重试同一位置。
- 结果需清晰区分：单步鼠标动作 `status`/`delivery`（如 `click delivered/not_started/unknown`）与窗口确认结果（如 `windowFound`+`windowId`、`no_window_observed`、`timed_out`、`activation_denied`）；未观察到窗口或确认失败时不得把应用/窗口记作已打开；每个步骤/窗口等待有独立错误码与脱敏消息；`unknown` 投递绝不自动重试。
- 对话框/拒绝/前台变化：出现模态对话框、确认/拒绝对话框或前台切换时如实返回观察结果/状态；失败/拒绝/取消后停止后续步骤并清理，不继续盲目点击。
- 指标：记录桌面 observe 次数/耗时、鼠标移动/点击耗时、窗口发现/等待耗时、每步与批量/超时结果；沿用既有 `TurnMetrics`/`ActionMetrics` 风格，字段不含敏感文本/凭据/完整桌面内容。

## 4. 安全与隐私（硬约束）

- **独立可协商能力**：桌面指针/桌面观察/鼠标开窗必须作为独立 capability（例如 `desktop.uiMouseOpening`/等价命名，待评审）在协议能力中显式声明，含支持状态 `available|degraded|unavailable` 与 limitations 原因码；**显式 opt-in 与策略/确认门控**（默认不启用，需用户/部署显式启用；具体开关与默认值评审定稿）；未实现/未协商/被策略禁用时明确报 `unavailable`，禁止伪报可用。
- **不放开通用 global 输入**：通用 `method:"global"` 仍按 v0.1/实时规则拒绝（`safety/global_input_disabled`），`globalInput` 不因此变为 available；桌面鼠标能力仅限本需求声明的桌面指针操作，不得被挪用于普通窗口内动作或其他未审计功能。
- **受保护目标确认不得绕过**：桌面/任务栏/开始菜单元素或点击命中 `protectedTargets`/受保护窗口时必须走既有原生确认（一次性挑战/目标身份/`actionDigest`/TTL），不得因桌面级路径或批量合并规避、缓存或复用批准。
- **UIPI/完整性/UAC/安全桌面**：目标更高完整性进程/提升权限窗口、UAC 安全桌面、锁屏、受保护/DRM 表面、受保护桌面必须拒绝或如实报告不可用，不静默降级；注入前校验自身与目标（含 hosted 进程）完整性；不模拟 Alt 强抢前台。
- **前台与命中校验防泄漏**：桌面点击前/执行时校验前台与 `WindowFromPoint`/命中窗口/观察目标一致；坐标或焦点/前台变化立即中止，避免点击泄漏到其他窗口或桌面图标；cursor 移动/点击失败需恢复/清理（例如恢复原指针位置或明确记录当前位置，具体策略评审定稿），不留卡住的按键/指针/拖拽状态。
- **用户接管/停止/取消**：用户物理输入接管、停止热键、取消与会话结束必须中断鼠标动作与窗口等待并清理；与 `held input`/释放守护集成；释放/清理失败如实上报。
- **无命令执行/隐藏启动**：不提供 shell/PowerShell/命令行/脚本执行、进程创建、`ShellExecute` 隐藏启动或其他绕过 UI 的启动工具；不通过文件路径/命令行参数直接启动程序；只能通过观察到的 UI 鼠标操作。
- **与 M-6 组合键的关系**：纯鼠标路径不要求 Win 键或任何键盘组合键；如果流程需要使用键盘组合键（如 `win`、`alt+...` 快捷键），必须走 [`16-batched-input-requirements.md`](16-batched-input-requirements.md) §2.6 的 M-6 组合键能力与安全规则，不能借本需求绕过。
- **版本冻结**：v0.1 协议/观察/动作与旧 `mcp`/`call`/`snapshot`/`doctor`/JS REPL/legacy golden 行为保持不变；本能力以 additive 扩展/新协商版本承载。

## 5. 限制与非目标

- 不保证对提升权限/UAC 窗口、UWP/系统加固应用、安全桌面、锁屏或受保护表面可用；此类场景必须明确拒绝/报告，不能伪装成功。
- 不绕过任何既有授权/确认/受保护目标/采集授权/指示窗/像素排除约束。
- 不实现隐藏进程启动、命令执行、shell、脚本或 `launch_app` 工具替代；本需求不是 tool-call launcher。
- 不保证在所有桌面布局、多显示器/虚拟桌面/开始菜单版本上都能找到目标应用图标/菜单项；找不到或启动失败需如实报告。
- 鼠标修饰组合（如 `Shift+Click`/`Ctrl+Click`）不在本次要求内，若需要另行设计；多显示器/虚拟桌面窗口切换如需扩展，按评审另行定义。
- 不做无界等待、无界轮询或自动重试 `unknown` 投递；不做点击后的隐式自动操作链。

## 6. 验收标准与测试期望（后续真实设备验证项，本轮不执行）

- **安全 fixture 开窗（真人式鼠标任务流）**：在真实设备上，以一个**初始未运行的非提升权限安全测试应用/fixture**为目标，通过桌面快捷方式、任务栏或开始菜单的鼠标观察+点击将其打开；runtime 在同一 session 中发现新窗口/复用窗口、暴露并可继续观察/操作，随后验证窗口内容/标题/交互结果；评估需覆盖真实人类式鼠标开窗流程（观察桌面/任务栏/开始菜单→移动/点击图标→等待窗口→操作/验证），而不只是窗口内元素点击。
- **投递与打开区分**：结果明确区分 `click delivered` 与窗口确认（`windowFound`/`windowId`/`timed_out` 等）；超时或点击后无窗口时如实报告，不得声称已打开。
- **启动延迟/模态**：模拟/选择启动较慢的应用或出现模态对话框的场景，验证有界等待、超时与模态窗口发现/处理正确，期间可取消。
- **安全拒绝**：UAC 提升窗口/高完整性目标、安全桌面、不支持/受保护表面被拒绝或明确报告；前台/命中不匹配时中止且无点击泄漏；受保护目标触发既有原生确认且不能被绕过。
- **用户接管/取消/清理**：用户接管、停止热键、取消在点击/等待窗口期间生效，指针/输入状态清理完成，无残留点击或卡住状态。
- **能力诚实与限制**：未实现/未协商/策略禁用时能力报 `unavailable`（附原因码）；limitations 列明桌面观察/指针/高权限限制；通用 `method:"global"` 仍返回 `safety/global_input_disabled`。
- **零回归**：v0.1 协议/观察/动作与 legacy `mcp`/`call`/REPL/legacy golden、窗口内既有动作均保持不变。
- **延迟/指标**：记录桌面 observe、鼠标点击、窗口发现/等待耗时与 turn/批量指标；仅声明实测结果，不泄漏桌面敏感内容/凭据。

## 7. 待确认问题

1. 能力与协议命名：桌面观察/桌面指针/开窗确认的 capability 与 action 字段名（如 `desktopPoint` 目标、`windowSet`/`desktop` observe scope）及新增协商版本/扩展点。
2. 观察来源：桌面/任务栏/开始菜单优先使用 UIA 结构化观察还是可选图像（M-5 Image Tap）辅助；开始菜单是否需要键盘搜索（若使用键盘组合键则走 M-6）或限定纯鼠标。
3. 多窗口绑定模型：点击后是自动重绑当前 session 的默认观察窗口，还是要求模型显式选择目标窗口；新窗口与服务同一进程/宿主进程的识别规则。
4. 默认策略：显式 opt-in 的粒度（会话/部署/配置）与是否需要额外点击/打开程序确认、受保护目标清单如何覆盖桌面前台/任务栏/开始菜单控件。
5. 等待参数默认值（`maxWaitForWindowMs`/轮询间隔/最大候选窗口数）与取消响应；指针位置恢复/清理策略。
6. 多显示器、虚拟桌面切换、UWP/打包应用与开始菜单搜索的边界与限制清单。

## 8. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`03-action-scheduler.md`](03-action-scheduler.md)
- 输入接管/释放与安全确认：[`04-input-takeover.md`](04-input-takeover.md)、[`06-safety-and-consent.md`](06-safety-and-consent.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 优先级与下一阶段基线：[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 批量动作与 M-6 组合键：[`16-batched-input-requirements.md`](16-batched-input-requirements.md)
- 显示器捕捉与自有 overlay 排除（H-8，供桌面视觉上下文）：[`18-display-capture-requirements.md`](18-display-capture-requirements.md)
