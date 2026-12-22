# Skydive 形态实时运行时详细设计总览

> 状态：详细设计基线（2026-12-15）；MVP Windows 实时核心已实现并冻结于 commit `fe59642` / tag `skydive-mvp-2026-12-20`（2026-12-20），后续迭代仍在设计阶段。上游方向与职责边界见 [`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)；进入下一阶段实现前按最新需求基线完成协议/ADR 评审并建立 execution plan，把结果回写到仓库。
>
> 平台优先级沿用方向文档：**P0 Windows**；P1 macOS 在 Windows 主线稳定后机会性复用；Linux 保持现有行为不回归。
>
> 本文回答“怎么落地”：进程边界、模块职责、协议与数据结构、线程/并发模型、安全边界、修改落点和验收口径。方向文档回答“做什么、为什么、边界在哪”。

> **范围优先级（必须遵守）**：本文及 `01`–`10` 描述长期架构，保留恢复、覆盖层、物理接管、资源存储和多通道扩展。当前实现目标是 [`12-mvp.md`](12-mvp.md) 的 Windows 单用户、单 runtime、单 session、单连接、无重连 MVP；`12` 决定范围/验收，[`13-protocol-v0.1.md`](13-protocol-v0.1.md) 是该范围内协议字段、方法与错误的规范性来源。若两者发生实质冲突，以 `12` 的 MVP 范围为准并回改 `13`；`11` 记录评审依据，`01`–`10` 仅作长期设计。未列入 MVP 的能力必须标记 `unavailable`，不能推导为已实现或本轮承诺。
>
> **2026-12-19 增量需求与优先级**：新增的最小 Agent 后端、成本控制、图片优先感知/图像缓冲与状态卡片，以及现有需求各部分的 **Major/High/Medium/Low** 排序与框架设计门禁，统一见 [`14-requirements-priorities.md`](14-requirements-priorities.md)。其中图片优先感知为 Major，必须先完成框架/协议/安全设计与测试向量；新需求属于后续迭代，不改写冻结的 `12`/`13` 基线，未实现前仍须按能力诚实原则报 `unavailable`。
>
> **2026-12-20 下一阶段需求基线**：面向初步代码设计的需求整理见 [`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)（锚定 MVP 快照 commit `fe59642` / tag `skydive-mvp-2026-12-20`）；`14` 继续作为优先级主表，`15` 作为设计输入与待确认问题清单。
>
> **2026-12-20 追加（批量输入与组合键需求）**：允许 LLM 在单个 provider step 内顺序提交多个键盘/鼠标/UIA 动作、以及必须支持组合键（如 `ctrl+alt+e`）的需求与规格见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)。**批量动作已于 2026-12-20 实现**（`extensions.agent.batchActions`、`perform_actions`、顺序 `actions.append`/`actions.finish`；确定性 stub E2E 通过，真实模型批量 E2E 未跑；见 `14` §5.8/§5.14 与 [`20261220-2035-skydive-batch-actions-and-stub-llm.md`](../../histories/2026-12/20261220-2035-skydive-batch-actions-and-stub-llm.md)）。组合键因需实时硬件级键注入与安全架构变更，按 **M-6 / Major（架构变更）** 记录于 [`14-requirements-priorities.md`](14-requirements-priorities.md)（§2.6 与 §5.9），已实现纵向切片并验证；未实现/未协商能力仍须报 `unavailable`，v0.1/旧路径不变。
>
> **2026-12-20 桌面鼠标开窗需求（草案）**：允许 LLM 用真实鼠标操作（桌面快捷方式、任务栏、开始菜单、应用菜单）打开未运行的程序/窗口，而非 `launch_app`/shell；因需桌面/窗口集合观察、系统级鼠标指针控制与点击后新窗口发现/重绑，按 **M-7 / Major（架构变更）** 记录于 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.10，需求见 [`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)；尚未实现，能力须报 `unavailable`。
>
> **设计北极星 / 目标层次（2026-12-20 强调）**：本项目的基本/首要设计目标是让 **LLM 像真人一样操作电脑**——真实键盘输入（打字、按键序列、组合键）、移动与使用鼠标（移动、点击、拖拽、悬停）来操纵真实桌面/窗口 UI（包括通过桌面 UI 打开程序/窗口、观察显示器画面），在用户授权与既有安全/确认边界内进行；这是设计目的，不是附加便利。当前基于窗口/元素解析与 UIA 观察的策略（`observe` 快照/元素/窗口内动作）快速可靠，**应保留并持续优化**，但它只是达成目标的**加速器与子集**，不是产品边界或最终目标；UIA/窗口解析缺失不得成为排除合法真人式 UI 操作的理由。后续 M-6（组合键）、M-7（桌面鼠标开窗）、H-8（显示器捕捉 + 排除自有 overlay）、批量动作（16）都是朝该目标推进的步骤，需显式能力协商、受保护目标确认、UIPI、用户接管与诚实 `unavailable`；当前实时测试构建仍仅支持单窗口元素/UIA 与受限窗口内动作，M-6/M-7/H-8 尚未实现；窗口策略不废弃。
>
> **2026-12-20 显示器捕捉需求（草案）**：支持主显示器帧作为模型视觉上下文并排除 Skydive 自有 overlay（指示器/状态卡/agent 光标/标注/停止浮层/自有对话框等），按 **H-8 / High** 记录于 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.11，需求见 [`18-display-capture-requirements.md`](18-display-capture-requirements.md)（复用既有 WGC 采集与 overlay 排除机制，架构不变；多显示器/窗口/桌面范围扩展仍为 L-2）；当前 `images.pull` 仍 0 帧、未实现，能力须报 `unavailable`/`degraded`。
>
> **2026-12-20 LLM 状态 overlay 需求（草案）**：在 overlay 上实时显示模型状态，必需精确标签“等待FT”“思考中（支持时可选显示脱敏截断的思维缩略）”“设计动作中”，按 **H-9 / High** 记录于 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.12，需求见 [`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md)；属于既有 agent 状态/Electron 状态卡/overlay 的 additive 扩展（不改变核心架构），但细分阶段事件/overlay 展示/思维缩略尚未实现、无真实设备验证，须诚实报 `unavailable`/限制。
>
> **2026-12-20 Overlay 沟通需求（草案）**：让 LLM 通过 overlay 与用户沟通——模型输出短消息文本与简单图形（箭头/矩形/圆/线/高亮/标签/指针等，锚定观察元素/window/screen 坐标）用于指示或交流，用户在显式安全面板回复文本/有界快捷回复作为认证用户输入送达 agent（不得替代/绕过原生确认或授权）；按 **H-10 / High（不改变核心架构）** 记录于 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.13，需求见 [`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md)；当前 LLM overlay 消息/图形/双向回复未实现、无真实设备验证，能力须报 `unavailable`。
>
> **2026-12-20 High+/Major 实现与真实验证进展（覆盖上文早期“未实现”表述）**：已完成纵向切片并真实验证——M-6 组合键（`Send-KeyChord`/`SendInput`、能力 `actions.keyboard.chords`、风险确认）；M-7 桌面观察/`desktopPoint` 点击切片（observe `scope`、桌面快照、有界窗口发现、能力 `desktop`/`observe.scopes`、kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` 默认 available）；H-1 helper 实际缩放/限帧与 `media.configure` 生效（`measuredFps` 仍缓存 0 待补）；H-5 `runtime diagnostics [--json]`（`ocu.runtime.diagnostics.v1` 脱敏）；M-5/H-8 native helper WIC JPEG `image_tap` + `images.pull` 有界 base64 直传与 v0.2 `images.chunk` 分块图片资源（`media.images.tap`、`chunkedResourceSupported:true`、`chunkedResourceMethod:"images.chunk"`、16KiB 块、真实 `real-model-chunked-20261220-073505` passed；`overlay_exclusion_unverified` 保守保留）；H-9/H-10 阶段事件与 Electron `llm-status-overlay`（等待FT/思考中/设计动作中）及 `llm-message-overlay`/回复面板（`overlay.status`/`overlay.show`/`ui.overlayReply`）。真实验证：`real-model-image-20261220-054421` passed（`imagesReceived=2`、受保护点击 delivered、turn 18.97s）；`real-overlay-20261220-054924` passed（状态/消息 overlay/回复面板控件可见、host ok/done、turn 15.66s）。限制：M-7 完整 LLM 开始菜单/任务栏/UWP 开窗与 hover/drag 未实现/验证且默认策略待评审；H-8 chunked resource 已接线（`images.chunk`），完整自有 overlay 像素矩阵仍未全部采样（`overlay_exclusion_unverified` 保守保留）；H-9/H-10 状态/消息 overlay 像素排除与真实点击回复（含真实模型 host 回复路由）已验证，元素锚点仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点（2026-12-20 起 runtime 解析 frame）、畸形 `show_overlay` 参数 robustness 测试缺口、host 标准排队策略未测仍在；硬件 MFT 仍 degraded、H-6 交互式 CI workflow 未实际运行。详见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.14 与 [`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)。
>
> **2026-12-20 追加（M-7 hover/drag、M-6 组合键 E2E、H-8 自有 overlay 矩阵）**：M-7 桌面 hover/drag 已实现并真实验证（仅 `desktopPoint`/`desktopElement`、`method` 仅 `auto`；hover `durationMs` 0–5000 默认 300；drag 必填 `toX`/`toY`、`button` left/right/middle 默认 left、`durationMs` 1–5000 默认 400；drag 起止点有 preflight + 受保护目标确认 + 复核；`waitForWindowMs`/窗口发现仍仅 click）；证据 `desktop-window-2026-12-20T05-10-17-603Z` 13 项 checks 全 true，hover enter=1，drag start/move/complete=1/20/1（`{253,265}`→`{353,265}`）。经桌面快捷方式/开始菜单/任务栏/UWP 打开未运行程序的完整 LLM 流程仍未验证（该机 `HideIcons=1`、任务栏自动隐藏且被全屏 Edge 覆盖、Start11/cloaked 表面）。M-6 真实组合键 E2E `chord-action.mjs` 通过（证据 `chord-action-2026-12-20T05-08-10-352Z`：`ctrl+a`/`ctrl+shift+e` delivered，`ctrl+alt+k` 被 fixture 观察为 `chord_match`；`Ctrl+Alt+E` 为本机 Everything 全局热键环境冲突，非 runtime 缺陷）。H-8 `overlay-exclusion.mjs` 自有 overlay 像素矩阵已扩展（全屏 WPF fixture；H-9 状态 overlay、H-10 消息 overlay + 回复面板、经真实 renderer toggle 的状态卡、采集指示器）；证据 `overlay-exclusion-2026-12-20T05-42-54-699Z` 19 项 checks 全 true，所有采样区域 `avgChannelDiff=0`/`changedPct=0`，指示器区域 avg luma 250.73（明亮 fixture，非深色指示器）；agent 光标/标注/停止 overlay（Electron host 未实现，`internal/overlay` 为静态领域）与原生授权/确认对话框（采集开始前或暂停时显示）仍未采样，`overlay_exclusion_unverified` 保守保留。硬件 MFT 仍 degraded、H-6 交互式 workflow 未实际运行。
>
> **2026-12-20 追加（H-8 自有 overlay 矩阵完成）**：agent 光标/标注/停止 pill 已由 Go runtime 生产者（`cursor.move`/`cursor.stop`/`overlay.annotate`/`ui.stop`；能力 `extensions.overlay.agentCursor`/`annotation`/`stopChrome`）与 Electron 参考宿主实现，并在真实 WGC image-tap 中验证像素排除：`overlay-exclusion-2026-12-20T08-16-34-467Z` PASSED=true、31/31 checks，agent cursor `[319,207,337,225]`、annotation `[383,124,638,207]`、stop pill `[1145,710,1269,744]` 均零区域差异（点击停止 pill 驱动 media streaming→stopped）。`media.images.tap.overlayExclusion` 由 `"unverified"` 改为 `"partial"`；limitation 代码 `overlay_exclusion_unverified` 为兼容保留，消息更新为已验证矩阵与残余缺口（光标轨迹未逐像素采样、停止 pill 真实鼠标命中/不激活未验证、失败关闭路径仅单测、多显示器/混合 DPI 为 L-2、原生授权/确认对话框在采集暂停期间显示）。

> **2026-12-20 追加（`desktop-open-run17`：任务栏揭示、时钟浮出、Start 点击与 UWP 观察边界；更正 `desktop-open-run7`）**：`scripts/tests/skydive/desktop-open.mjs`（本地未提交测试脚本改动）现端到端通过：`passed=true`、`failedChecks=[]`，checks 共 10 项：7 项布尔为 true（`taskbarRevealedOnHover`/`hotkeyActivatedProgram`/`clockFlyoutOpened`/`flyoutClosed`/`startMenuOpened`/`taskbarHiddenAfterLeave`/`cleanupOk`；`appClosed`/`hotkeyOpenedNewWindow` 为 `not-applicable`，`appOpenedFromStart="blocked"`）。主任务栏确为自动隐藏（隐藏时 `IsWindowVisible` 仍为 true 且 rect 保持 `{0,1492,2560,108}`，此前“基线即完整可见/被全屏 Edge 遮挡阻塞”判断有误）：`SendInput` `ABSOLUTE|VIRTUALDESK` 单次绝对移动到主任务栏中心所在最后一行 `(1280,1599)`（须由主任务栏 rect 推导，非虚拟屏中心 x=`2560`）揭示 `Shell_TrayWnd`，移到 `(1280,800)` 隐藏；时钟 `(2500,1546)` 点击 `ok`/`delivered`（前台 Everything→`通知中心`，关闭点击 delivered，关闭后前台 `Shell_TrayWnd`，再经授权 `Ctrl+Alt+E` 激活已运行 Everything 释放前台）；Start `(41,1546)`（已观察 `StartButton`）点击 `ok`/`delivered`（与 hover 同一快照），点击后前台 `Windows.UI.Core.CoreWindow` 标题 `搜索`（pid 20120、SearchHost、hwnd 132026），但 runtime 观察 `startMenu.visible=false`/`foregroundWindow=null`，`observe(windowId=132026)` 为 `action/target_not_found`（UWP/compositor Start/搜索 CoreWindow 非可见顶层窗口枚举范围），无法安全选择应用（`appOpenedFromStart="blocked"`，无盲点/盲输入）；Start 经带守卫原始 `SendInput` Escape 关闭（`closedCleanly=true`，关闭后前台 Everything），未启动 Notepad。`Ctrl+Alt+E` 结果 `{status:"ok", delivery:"delivered", foregroundChanged:true, limitations:["foreground_changed_after_chord_delivery"]}`，采样器 fixture→Everything→fixture；`hotkeyOpenedNewWindow="not-applicable"`（Everything 已运行，pids 5948/27052 不变）。`cleanupOk=true`，未改用户设置，清理后任务栏保持隐藏。**残余限制**：完整 M-7 经开始菜单打开未运行程序的 LLM 流程仍未验证，失败点在 Start/搜索 UWP 窗口不可观察（及 cloaked 窗口命中测试），而非任务栏揭示或 Start 点击投递；经 Everything 搜索 UI 或 `Win+R` 开程序本轮未测试；不宣称程序打开通过。证据 id `desktop-open-run17`（OS 临时目录，不提交）；详见 [`20261220-2115-skydive-m7-taskbar-start-clock-probe.md`](../../histories/2026-12/20261220-2115-skydive-m7-taskbar-start-clock-probe.md)。

> **2026-12-20 追加（H-1 帧/图片媒体遥测暴露，仅静态/单测）**：前述“`measuredFps` 仍缓存 0 待补”已被 additive 遥测暴露收敛：runtime 以 5s TTL 缓存 `rtMediaTelemetry`（helpers streaming `media.state` 的 `MediaStatus`/`media.feedback` 刷新，start/stop/lost/degraded/确认暂停/configure 失效），将 `measuredFps`/`skippedFrames`/`droppedFrames`/`imageTapEncoded`/`imageTapDropped` 合并进 `notifications/frame.meta`（普通与中断元数据）与 v0.2 `images.pull` 每帧元数据及全部顶层结果（direct/empty/chunked/failure）；per-frame/`images.pull` 不发新 helper RPC，未知/过期/重置报 0，`media.configure` 将 `droppedFrames` 重置为 0。仅静态/单测验证，真实桌面 E2E 本轮未重跑。详见 [`20261220-2145-skydive-h1-frame-media-telemetry.md`](../../histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md)。

> **2026-12-20 追加（H-3 observe 取消/UI 请求关闭 + H-8 fail-closed 保护门控，仅静态/单测）**：H-3：runtime 新增 per-request 取消上下文（`beginRequest`/`requestCancels`/`handleRequestCancelled`/`shutdownLocked`），`observe` 校验内联后改为 goroutine + `observeMu` 执行并使用可取消 ctx（取消/结束/取消 key 命中时抑制响应且不修改 snapshot/revision/binding，auto 绑定窗口取消不回退桌面观察）；待确认的 `ui.captureConsent`/`ui.confirm` 在取消/超时/turn 结束/失效/session 结束时向 UI 发送仅 v0.2 的 `ui.requestClosed {requestId, reason}`（能力 `ui.requestClosed:true`；显式 UI allow/deny/cancel 与 `ui_unavailable` 不发送），Electron 新增 `clients/electron/src/ui-request-state.mjs`（闭合原因校验、512 FIFO closed-id 集合、对话框 AbortController 注册表），`main.js` 向 `dialog.showMessageBox` 传 AbortSignal、处理 `ui.requestClosed`、对已关闭请求短路决定。H-8：Electron 7 个自有 overlay 表面（`indicator`/`status_card`/`llm_status_overlay`/`llm_message_overlay`/`llm_message_reply`/`agent_overlay`/`stop_pill`）统一经 `protectOwnOverlay` 并上报 `ui.overlayProtection`（闭合 schema `{version:1,seq,ok,surface,reason?}`、单飞合并 RPC、重连重发 snapshot；采集指示器保护失败销毁窗口返回 null）；runtime 收到 `ok:false` 锁存 server 级 degraded（清空图片缓冲/资源、抑制 image-tap 摄取、v0.2 `images.pull`/`images.chunk` 返回 `images/unavailable` details `reason:"overlay_exclusion_degraded"`、动态追加 `overlay_exclusion_degraded` limitation，能力 `media.images.tap.overlayProtectionGate:true`），恢复 `ok:true` 仅接受失败连接本身或失败连接断开后的新 UI 连接，UI 断开保留锁存，未上报默认不降级，v0.1 不变。测试：Go `rt_cancel_windows_test.go`/`rt_overlay_protection_windows_test.go`；Node `ui-request-state.test.mjs` 8/8、`content-protection.test.mjs` 14 项（目标 42/42、全量 111/111）。**限制**：本轮仅静态/单测，未运行真实 Electron/WGC/真实模型 E2E（用户要求不接管电脑）；AbortSignal 被忽略时仍由 closed-id 集合与 runtime `safety/consent_stale` 兜底；命令 context 只终止直接 powershell.exe 子进程；视频流不因 overlay 降级暂停。详见 [`20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md`](../../histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md)。

> **2026-12-20 追加（H-11 历史显示器帧已实现，仅静态/单测）**：默认 30 秒有界内存历史与 `kind:"window"` 时间窗请求已落地（`windowMs` 100..30000 默认30000、`endMs` 0..<windowMs 默认0、`maxFrames` 1..16 默认8；`latest`/`last_n` 不变；不采用 `sinceMs`）。`rtmedia` 默认 `bufferMinFps=5`/`maxBufferImages=160`/`maxBufferBytes=16 MiB`/`maxFrameAgeMs=35000`/`historyWindowMs=30000`；窗口以最新缓冲帧 `CapturedAtUs` 闭区间取帧、升序去重，`maxFrames`/`maxBytes` 保留最新并降级；v0.2 `images.pull` window 响应顶层携带 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`（非 window 不含，v0.1 不变）；能力 `media.images.pull.kinds` 含 `window`、`media.images.pull.window` 为 available + `timeBasis:"newest_buffered_frame_captured_at"` + `notForActionValidation:true` + 完整原因码，`media.config.buffer.historyWindowMs` min0/max30000/default30000；`media.configure` requested/effective/defaults/stats 与 v0.2 `media.state` 顶层新增 `historyWindowMs`；`BufferStats` 增加 `historyWindowMs`/`historyPulls`/`historyFramesReturned`/`historyBytesReturned`/`historyDegradedPulls`/`historyTruncatedPulls`。window 全帧可装入 64KiB 时 direct base64，否则单个最新 session-local chunked 资源承载多帧 manifest（每帧 `img_0`…，16KiB 块、≤16 帧/≤4096 块），**TTL 30s→60s**；窗口裁剪/降级原因并入 limitations。模型侧 `request_images` 支持 `window`，`ImageRef` 增加 `capturedAtUs`/`staleGeometry`/`historyDegraded`/`historyDegradedReasons`/`windowRequestedMs`/`windowAvailableMs` 并由 provider 上下文按需渲染（无字节），prompt 规则 8 明确历史帧仅视觉上下文、不得用于动作目标/坐标校验、如实报告空/降级/staleGeometry、不无限重试；backend `DefaultMaxImagesPerRequest=16`、adapter `DefaultMaxImageFrames=16`。隐私/生命周期：内存-only、无录制/回放/DVR/导出/落盘、不跨 session、同采集授权/指示器/受保护目标确认范围；`media.start`/configure 重建/确认恢复/`pauseCaptureForConfirm`/媒体丢失或降级/overlay fail-closed 门控/`media.stop`/session 结束清空，**新增 `control.pause` 清空 v2 图片缓冲与 chunk 资源且不递增 `geometryRevision`**。验证（仅静态/单测）：`gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... -count=1 -timeout 240s` 全通过（关键包 `agentbackend`/`agentopenai`/`rtmedia`/`rtproto`/`runtimeadapters`/`runtimecmd`）、legacy `TestLegacyMCP` ok 0.192s、`node --check clients/electron/src/main.js` exit 0、Node 111/111、`git diff --check` exit 0。**未运行真实 WGC ≥30s 历史 E2E、真实模型 window E2E、历史帧 overlay 像素采样**；`runtime.ps1` 未改、无新 E2E 脚本。限制：30s 是保留目标（受 16 MiB/160 帧/35s 帧龄约束，高 FPS/高质量/大分辨率时更短并降级）、仍单最新 chunked 资源（无多资源环/并行传输/since-last-pull 游标）、0 帧时 adapter 返回空 refs/backend 保持既有空结果语义（原始响应含 `degradedReasons`，模型不单独看到原因码；空窗口仅 Go 单测）。详见 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。

> **2026-12-20 追加（H-11 零帧窗口降级元数据回传模型，仅静态/单测；收敛前文 0 帧限制）**：新增 optional additive `agentbackend.ImageResultRuntime{RequestImagesResult}`、有界 `ImageResult`/`ImagePullMeta` 与 `ContextItem.ImageMeta`（`json:"-"`，不进状态/事件/日志，仅作模型上下文）；`runtimeadapters` 为 direct/inline-chunked/resource 零帧 window 响应返回元数据（非 window `Meta=nil`，`RequestImages` 保持返回 `.Images` 不变），`degradedReasons` 清洗为小写 `[a-z0-9_]`、每条 ≤64 字节、最多 16 条、去重保序，非法/超长/空 token 丢弃；`agentbackend` 仅对零帧 `ImageWindow` 且降级或带原因时追加空 `Images` + 深拷贝 `ImageMeta` 的 `ContextImages`（不伪造帧、不递增 `ImagesReceived`、不改动作/授权语义，`latest`/`last_n`/`since`/legacy/非降级空窗口不追加）；`agentopenai` 渲染单行确定性有界文本 `images: [] window requestedWindowMs=... endMs=... availableWindowMs=... degraded=...`（按需附加时间戳/`truncated`/`staleGeometry`/`degradedReasons`，无 `image_url`/伪造图片），`ImageMeta=nil` 保持旧通用行，工具描述/规则 8 说明零帧原因仅视觉历史上下文、不得作动作目标/坐标校验或屏幕内容证据、不无限重试；能力 `media.images.pull.window.zeroFrameDegradedMetadata:true`（additive，保留其他键）。验证（仅静态/单测）：`gofmt -l` clean、`go vet ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters ./internal/rtproto` exit 0、`go test` 同四包 `-count=1 -timeout 240s` 全通过、`git diff --check` exit 0。**未运行真实 WGC/真实模型/Electron E2E**；H-11 全量/legacy/Node 回归待 H-10/H-9 泳道稳定后重跑。限制：仅文本元数据行、无逐原因计数器/遥测/状态卡展示；重复相同空窗口重试守卫仍推迟；包装 adapter 未转发 `RequestImagesResult` 回退旧无元数据行为；原因 token 受限/有界。详见 [`20261220-2355-skydive-h11-empty-window-degraded-metadata.md`](../../histories/2026-12/20261220-2355-skydive-h11-empty-window-degraded-metadata.md)。

> **2026-12-20 追加（H-9 摘要开关与 H-10 模型侧 overlay clear，仅静态/单测）**：H-9：`cmd/skydive-agent-host` 新增 `--thinking-summary auto|off`（默认 `auto`，trim/大小写不敏感，非法值 exit 2），`off` 经既有 `agentbackend.Options.DisableThinkingSummary` 仅丢弃 `thinkingSummary`、保留 `thinking` 阶段（摘要只来自真实 provider `reasoning_content`，绝不伪造）；host 结果 JSON 新增 `thinkingSummaryPolicy`、`limitations`，`thinkingSummaryLimitations` 在 `off` 或归一化 `reasoning_effort=none` 时输出去重 `thinking_summary_unavailable`（`auto`+非 `none` 不输出）。H-10：既有 runtime v0.2 `overlay.show {version:1,clear:true}` 与 Electron `ui.overlayMessage` clear 已能清除显示的模型消息 overlay 与回复面板（既有测试 `rt_overlay_show_windows_test.go`、`scripts/node-repl/llm-message-overlay.test.mjs`）；本次补齐模型侧闭环——`agentbackend.OverlayMessage.Clear`、`NormalizeOverlayMessage` 接受仅 clear 并拒绝 clear+message/graphics、`ValidateOverlayAnchors` clear no-op、`OverlayResultStatusCleared="cleared"`、`OverlayClearedResult(delivered)`（no-consent/no-read note）、`dispatchOverlay` 保留 cleared 状态；`agentopenai` `show_overlay` 新增可选 boolean `clear`（properties + `anyOf` required clear；`clear:true` 混用或 `clear:false` 无 body 拒绝；规则 10 更新；`overlay_result` 渲染 `status=cleared`）；`runtimeadapters.ShowOverlay` RPC 前归一化、clear 仅发 `{"version":1,"clear":true}`、严格解码、非空 `id` malformed、`delivered==0`→`overlay/ui_unavailable` rejected/not_started；clear 计入每 turn 8 次上限且不映射 OS 输入/consent。验证：`gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过（`agentbackend` 1.305s、`agentopenai` 0.120s、`runtimeadapters` 0.966s、`runtimecmd` 1.914s、host 0.088s）、legacy `TestLegacyMCP` ok 0.093s、`node --check clients/electron/src/main.js` exit 0、Node 111/111 pass、`git diff --check` exit 0。**限制**：仅静态/单测，无真实桌面/Electron/WGC/真实模型 E2E 重跑（既有 E2E 早于本次变更）；H-9 仅 host CLI 策略（无 runtime capability/UI 设置）；H-10 无 id/revision 替换/更新、无幂等键/摘要去重，每条 show 替换单条最新消息且 clear 结果无 id；`runtime.ps1` 未改、无 dist 重建。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。

> **2026-12-20 追加（H-10 overlay 消息 id/revision 更新与幂等去重，仅静态/单测）**：模型可经 `show_overlay` 可选 `id`/`revision`/`idempotencyKey` 更新/替换单条显示消息并安全重试；`agentbackend` 严格校验（`id` 1..64 `[A-Za-z0-9._-]` 拒绝 `ovl-` 前缀、`revision` 1..1,000,000 须带 id、`idempotencyKey` 1..64 `[A-Za-z0-9._:-]`、clear 拒绝任一 presence）并新增 `OverlayResult` `revision`/`duplicate`/`currentRevision` 与 `overlay/revision_conflict`/`overlay/idempotency_conflict`；`agentopenai` schema/解析/提示词与 `overlay_result` 渲染更新；`runtimeadapters` 仅按需传参、clear 精确不变、严格解码、安全映射冲突；runtime `overlay.show` 新增 per-session/turn 内存状态（有界 32-id FIFO revision 表 + 有界 64-key FIFO/10 分钟 TTL 幂等缓存，仅存摘要与安全结果元数据）、revision/幂等/冲突/duplicate 语义、仅 `delivered>0` 提交、turn/session 重置与 `server.mu`→`state.mu` 锁序；能力 `extensions.overlay` 新增 `messageId`/`messageRevision`/`messageIdempotency`/`maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/`maxTrackedMessages:32`；Electron `llm-message-model.mjs` 接受可选 revision（要求 id、clear 拒绝、未知/`idempotencyKey` 拒绝）且 `main.js` timer 身份含 revision，Node 测试 10 项。验证（实现泳道，仅静态/单测）：`gofmt -l` clean、`go test`/`go vet` 五包 pass、`node --check clients/electron/src/main.js` pass、Node 10 项 pass、`git diff --check` exit 0；完整回归待 H-9 泳道稳定后重跑，**未运行真实 Electron/WGC/真实模型 E2E**。限制：状态仅 turn/session 内存并重置、缓存淘汰/过期后不再去重、无跨重启持久化；clear 不支持按 id/revision 定向清除，多消息堆叠/自动 turn-end 显示清除/回复面板 id 关联推迟；旧 Electron 校验器会拒绝 revision 直到更新。详见 [`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](../../histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md)。

> **2026-12-21 真实 E2E 收敛（H-1/H-3/H-8/H-9/H-10/H-11；覆盖此前“仅静态/单测/未验证”记录，旧记录保留为历史）**：用户本阶段明确授权真机 PC/Electron 测试。新增真实 E2E 脚本（随后已提交）`scripts/tests/skydive/overlay-contract.mjs`、`history-telemetry.mjs`、`stub-overlay-history.mjs`、`request-close.mjs`；证据位于仓库外 OS 临时目录（仅相对名）：`overlay-contract-run14`、`history-telemetry-run3`、`stub-overlay-history-run3`、`request-close-run2`，以及基线复跑 `real-baseline-stub-batch3`、`real-overlay-reply-baseline2` 均 `PASSED=true`/`failedChecks=[]`。**发现并修复真实产品缺陷**：`clients/electron/src/main.js` 的 `sendUiThinkingSummaryRequest` 未解包 `sendPipeRequest` 的 `{ok:true,value}`，使 `drainThinkingSummarySync` 读取 `response.policy` 为 `undefined`、破坏运行时策略并拒绝所有 `applyLlmOverlayStatus`（H-9 状态 overlay 不显示、同步看似失败）；现成功时返回 `response.value || {ok:false,error:'invalid_result'}`、失败响应保留，`scripts/node-repl/thinking-summary.test.mjs` 增 `response.value` 回归断言。验证：`node --check` main/preload/renderer exit 0、Node 121/121 pass、Go `go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过、legacy `TestLegacyMCP` pass（0.096s）、`git diff --check` exit 0；`runtime.ps1`/Go 未改，ignored `dist` 可执行文件按 HEAD Go 重建后用于 host E2E；`OCU_MODEL_API_KEY` 缺失，未跑真实模型网络 E2E。覆盖摘要：`overlay-contract-run14`（H-9 真实 Electron 开关/状态 overlay/关闭过滤/不恢复/自动恢复/关闭能力跨 session 重启；H-10 消息 overlay DOM、revision/幂等/更新/冲突/duplicate/clear；H-8 runtime 门控 fail-closed `images/unavailable` 与恢复）；`history-telemetry-run3`（H-1 遥测进入 `media.state`/`frame.meta`/`images.pull` 与 configure 重置；H-11 真实 36s WGC 16 帧 chunked manifest 约 485,626 字节、`img_0..img_15`、JPEG SOI/EOI、升序时间、`history_shorter_than_requested`/`frames_omitted_for_max_frames`/`endMs` 排除/短窗口/`historyWindowMs:0` 返回 `history_disabled`/`control.pause` 清空缓冲与资源）；`stub-overlay-history-run3`（7 个脚本化 provider step：零帧窗口元数据行 `images: [] window ... degradedReasons=no_frames_in_window` 无伪造图片、模型 `show_overlay` rev1/幂等/duplicate/rev2/陈旧冲突/clear `status=cleared`）；`request-close-run2`（挂起原生 consent 可见；`media.stop`→`ui.requestClosed cancelled`、对话框关闭、迟到决定 `safety/consent_stale`；`session.stop`→`session_ended`、对话框关闭、待批 `media.start` 被抑制）。残余限制：H-3 observe 异步取消仍仅单测/静态；H-8 Electron 实际 `setContentProtection` 抛错路径仅单测注入（runtime UI-pipe 门控已真实 E2E）；H-9 真实模型思维摘要文本未 E2E；H-10 无真实模型 provider E2E；H-11 不宣称未压缩/高 FPS 容量、多显示器/DPI 不变、仍单最新 chunked 资源；无持久化设置/UI 多所有者；H-2 延后、H-6 CI runner 未验证、M-7 Start/搜索延后。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。

> **2026-12-21 追加（真实模型 E2E 解锁：H-9 摘要/状态 overlay、H-10 回复路由；覆盖此前 `OCU_MODEL_API_KEY` 缺失/真实模型网络 E2E 未跑记录，旧记录保留为历史）**：用户本轮通过 `OCU_MODEL_API_KEY` 提供真实 OpenCode Go key 并指示用它运行真实模型 E2E（key 从未写入仓库/证据/日志）。测试脚本改动（未提交，仅描述）：`real-model.mjs` 新增真实 Electron 状态 overlay CDP 观察器与 `--thinking-summary auto|off`/`--expect-thinking-summary`；`lib/harness.mjs` 新增无关 npm MCP 进程分离 helper，`real-model-overlay-reply.mjs` 修复清理误报并收紧真实模型指令为一次 `wait` 后立即 `finish`。提供方事实：流式需 `x-opencode-session`；`subq-savant-1.4-free` 仅返回加密 reasoning（无明文摘要），`deepseek-v4.1-flash` 返回明文 `reasoning_content`。证据（仓库外 OS 临时目录，相对名）：`real-model-subq-run1`（PASS；2 steps、images 2/2、consent+confirm 后点击 delivered、cleanup OK）；`real-overlay-reply-queue-subq-run4`（queue；`user_reply`+`new_input_queued`/`queued_input_started`、turnsStarted=2/turnsCompleted=2/turnsSuperseded=0、`ACK_RECEIVED`）；`real-overlay-reply-interrupt-subq-run1`（interrupt；`new_input_interrupt`+`turn_superseded`、`ACK_RECEIVED`）；`real-model-subq-off-run2`（off；limitation `thinking_summary_unavailable` 通告、状态阶段 `requesting_images,waiting_ft,designing_action,acting,awaiting_consent`、visibleSummaryCount=0；run1 因一次性原生确认对话框竞争超时重跑通过，非产品缺陷）；`real-model-deepseek-auto-summary-run1`（auto；状态阶段含 `thinking`、visibleSummaryCount=2 真实有界摘要样本）；`real-model-deepseek-off-run1`（off；visibleSummaryCount=0 虽有明文 reasoning）。静态：`node --check` 三个改动脚本 exit 0、Node 121/121、`git diff --check` exit 0、证据/仓库密钥扫描 clean；无 Go/`runtime.ps1` 改动（dist 按 HEAD Go 构建）、预装 npm MCP 未触碰、未 push。限制：H-9 摘要文本仅 deepseek 明文 reasoning 验证（subq 加密 reasoning 无摘要）；H-10 revision/幂等/冲突/clear 与 H-11 chunked 历史仍仅 stub/raw/WGC E2E；不宣称高 FPS/高分辨率容量；H-3 observe 异步取消、H-8 实际 `setContentProtection` 抛错仍仅单测；H-6 CI runner/H-2 硬件 H.264/M-7 Start/搜索延后；多显示器/DPI 限制不变；真实模型时序非确定（观察到一次原生对话框竞争）。详见 [`20261221-0130-skydive-real-model-e2e.md`](../../histories/2026-12/20261221-0130-skydive-real-model-e2e.md)。

---

## 1. 文档地图

| 文档 | 模块 | 核心产出 |
| --- | --- | --- |
| [`01-session-core-and-protocol.md`](01-session-core-and-protocol.md) | Session Core、WebRTC/管道/stdio 传输、实时协议 | 会话状态机、transport adapter、数据通道、方法/错误/幂等/背压/恢复约定 |
| [`02-media-pipeline.md`](02-media-pipeline.md) | Windows 连续媒体管线 | WGC/DXGI + Media Foundation 编码、帧元数据、环形缓冲、自适应码率与失败语义 |
| [`03-action-scheduler.md`](03-action-scheduler.md) | 流式动作解析与执行调度 | 结构化动作流、队列/抢占、等待条件、取消边界、结果语义、现有工具适配 |
| [`04-input-takeover.md`](04-input-takeover.md) | 物理输入接管、停止与释放 | 输入分类、用户接管状态机、held-input 注册表、双重 Esc/全局热键/停止浮层 |
| [`05-overlay-and-annotations.md`](05-overlay-and-annotations.md) | Windows 覆盖层、光标与标注 | 透明无焦点覆盖层、窗口锚定、光标运动模型、标注文档与协议 |
| [`06-safety-and-consent.md`](06-safety-and-consent.md) | 确定性安全门与人工确认 | 规则分级、确认挑战与一次性绑定、Windows Hello、宿主策略 hook、隐私 |
| [`07-state-and-observability.md`](07-state-and-observability.md) | 本地状态、配置与诊断 | journal/checkpoint、任务与笔记资源、SQLite 边界、统一配置、日志与指标 |
| [`08-windows-native-helper.md`](08-windows-native-helper.md) | Windows 原生 helper 与 IPC | helper 职责、进程/线程模型、命名管道协议、PowerShell UIA bridge 的保留与迁移边界 |
| [`09-client-sdk-and-compat.md`](09-client-sdk-and-compat.md) | 客户端 SDK、stdio 桥、CLI 与 REPL | Node/TS 参考 SDK、兼容桥、REPL 取消/server-request 修正、`ocu` 命令与能力报告 |
| [`10-delivery-testing-roadmap.md`](10-delivery-testing-roadmap.md) | 交付、测试与阶段路线 | 打包签名、安装/引导、测试分层与 fixture、指标基线、阶段依赖与验收门槛 |
| [`11-design-review.md`](11-design-review.md) | 设计评审与修订记录 | 严重度分级的问题清单、证据、已修订项与后续行动 |
| [`12-mvp.md`](12-mvp.md) | MVP 定义与实施边界 | 可落地的第一个 Windows 纵切片、非范围、里程碑、验收与风险 |
| [`13-protocol-v0.1.md`](13-protocol-v0.1.md) | v0.1 最小协议冻结规范 | 方法/通知/错误码/状态权限/动作流/取消/确认摘要与测试向量；MVP 实现与 Go/TS 共用契约 |
| [`14-requirements-priorities.md`](14-requirements-priorities.md) | 需求优先级与新增需求（2026-12-19） | Major/High/Medium/Low 全量需求排序；最小 Agent 后端、成本控制、图片优先感知与图像缓冲、状态卡片的范围/框架门禁/验收口径 |
| [`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md) | 下一阶段需求基线（2026-12-20） | 初步代码设计输入：MR-3 图片优先感知、MR-2 成本控制、MR-1 最小 Agent 后端、MR-4 状态卡片的约束、验收、设计顺序与待确认问题；锚定 MVP 快照 `fe59642` / tag `skydive-mvp-2026-12-20` |
| [`16-batched-input-requirements.md`](16-batched-input-requirements.md) | 批量键盘/鼠标动作与组合键需求（草案，2026-12-20） | 单 provider step/单工具调用内有序动作批次：契约、上限、顺序执行、逐步安全/确认、首错即停/无回滚、逐步结果与指标、additive 协议协商与验收；**§2.6 组合键支持为 M-6 / Major（架构变更）**（实时硬件级注入、目标/前台/UIPI、修饰键释放、确认与能力协商）；含“每轮只有 2–3 个操作”的分析（指令/模型决策而非后端上限）；M-6 已实现纵向切片并验证（`actions.keyboard.chords`、`Send-KeyChord`）；**批量动作已实现**（`extensions.agent.batchActions`、`perform_actions`、顺序 `actions.append`/`actions.finish`、确定性 stub E2E 通过；限批内不刷新观察/无回滚/超时按步骤边界检查、真实模型批量 E2E 未跑） |
| [`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md) | 桌面鼠标开窗需求（草案，2026-12-20；**M-7 / Major（架构变更）**） | LLM 用真实鼠标操作打开未运行程序/窗口（桌面/任务栏/开始菜单/应用菜单）：桌面与窗口集合观察、系统级指针控制、点击后新窗口发现/重绑、启动等待/模态、结果区分 click delivered 与 window confirmed、独立能力/opt-in/安全确认/UIPI/前台命中/接管清理、验收与限制；不提供 `launch_app`/shell；M-7 已实现 v0.2 桌面观察/`desktopPoint` 点击 + hover/drag 纵向切片并 probe 验证（`desktop-open-run17`：任务栏悬停揭示/离开隐藏、时钟浮出、Start 点击、`Ctrl+Alt+E` 投递通过；更正 `desktop-open-run7` “任务栏基线即完整可见”判断），完整 LLM 经开始菜单打开未运行程序仍受 Start/搜索 UWP `CoreWindow` 不可观察边界阻塞（未验证），默认策略待评审 |
| [`18-display-capture-requirements.md`](18-display-capture-requirements.md) | 显示器捕捉需求（草案，2026-12-20；**H-8 / High**） | 主显示器帧作为模型视觉上下文（复用 WGC/图片路径，不要求 WebRTC）；Skydive 自有 overlay 排除保证与真实 WGC 像素验证、fail-closed、生命周期/DPI 稳健；帧元数据/有界缩放限帧缓冲/坐标映射；采集授权/受保护目标/无落盘不变；已实现 native helper WIC JPEG `image_tap` + `images.pull` 有界 base64 直传 + v0.2 `images.chunk` 分块资源（16KiB 块、单最新资源 60s TTL（可承载多帧 window manifest）、保留精确 JPEG 字节，`chunkedResourceSupported:true`），真实 `real-model-image`/`real-model-chunked-20261220-073505` passed；自有 overlay 像素排除已在全部已实现 Electron 表面实测通过（含 agent 光标/标注/停止 pill，`overlay-exclusion-2026-12-20T08-16-34-467Z` 31/31 checks；`media.images.tap.overlayExclusion:"partial"`，limitation 代码 `overlay_exclusion_unverified` 兼容保留）；多显示器/窗口/桌面范围扩展仍为 L-2 |
| [`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md) | LLM 状态 overlay 需求（草案，2026-12-20；**H-9 / High**） | Overlay 实时显示“等待FT”“思考中”（支持时可选脱敏截断、限频、可关闭、不落盘的思维缩略；不支持/禁用时不得伪造）“设计动作中”；状态机/事件映射（SSE→阶段→展示，≤5Hz 合并无闪烁、非阻塞、跨 turn 重置）、可信 backend/main 状态源、非焦点/点击穿透/中文可读/不入镜（H-8）、不泄漏敏感信息、additive 协议/能力与验收；已实现阶段事件（`waiting_ft`/`thinking`/`designing_action`、可选真实 reasoning 摘要）、Electron `llm-status-overlay` 与真实 `real-overlay` 验证（CDP 捕获标签切换），真实用户点击回复端到端未测 |
| [`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md) | Overlay 沟通需求（草案，2026-12-20；**H-10 / High**） | LLM 在 overlay 输出短消息文本与简单图形（arrow/rect/circle/line/highlight/label/pointer/可选步骤列表；锚定最新观察元素/window/screen），用户在显式安全面板回复文本/有界快捷回复送达 agent；additive 契约/严格上限/安全矢量渲染/非焦点点击穿透/自有 overlay 排除（H-8）/会话本地不落盘/不伪造原生确认/验收；已实现 `show_overlay`、`overlay.show`/`ui.overlayReply`、Electron 消息 overlay/回复面板与真实 `real-overlay` 验证（元素锚点仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点、真实用户点击回复端到端未测、畸形 `show_overlay` 参数 robustness 测试缺口） |
| [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md) | 历史显示器帧需求（2026-12-20；**H-11 / High（提案，编号可修订）**） | 有界内存历史（默认 30 秒）让 LLM 请求非当前/更早的显示器帧：**已实现静态/单测**——`kind:"window"` 时间窗请求（`windowMs` 100..30000 默认30000、`endMs` 默认0、`maxFrames` 1..16 默认8；`latest`/`last_n` 仍默认且不变；不采用 `sinceMs`）、最新缓冲帧 `CapturedAtUs` 闭区间取帧、升序（`CapturedAtUs` 再 `FrameId`）去重、`maxFrames`/`maxBytes` 保留最新并降级；响应顶层 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`（非 window 不含）；capacity 数学与默认值 `bufferMinFps=5`/`maxBufferImages=160`/`maxBufferBytes=16 MiB`/`maxFrameAgeMs=35000`/`historyWindowMs=30000`（0 关闭窗口查询）；单最新 chunked 资源 **60s TTL** 承载多帧 window manifest（≤16 帧/≤4096 块）；内存-only/无录制/同采集授权范围/生命周期清空（含 `control.pause` 不递增几何版本）；`staleGeometry` 已实现且历史帧不得用于动作校验；指标/stats/`media.state.historyWindowMs` 已接线。**验证**：Go 全量 internal/legacy、`node --check`、Node 111/111、`git diff --check` 通过；**未运行真实 WGC ≥30s 历史 E2E、真实模型 window E2E、历史帧 overlay 像素采样**；仍单最新资源（无多资源环/并行/since-last-pull 游标）、0 帧时 adapter 返回空 refs（模型不单独看到原因码）。详见 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md) |
| [`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md) | 全双工视频模态支持需求（草案，2026-12-20；并行需求 lane） | 支持模型同时接收与发送视频/连续视觉输入的全双工视频模态需求草案：契约、边界与验收以该文档为准；**L2 原生全双工/流式输入仍为 draft / not implemented**，能力保持 `unavailable`；**2026-12-22 追加**：L1 半双工每步推送帧已按 host 编排实现（`FramePushPolicy off|latest|window`、`ContextItem.FramePush` 临时每步上下文、`media.videoInput` additive 能力 `degraded`/`streamingInput:false`/`duplex:false`、确定性 stub E2E 通过、无真实模型网络 E2E） |
| [`23-realtime-model-integration.md`](23-realtime-model-integration.md) | 实时全双工模型调研与接入设计（提案，2026-12-22；**M-8 / 提案**） | 调研开源/商用全双工实时音视频模型（MOSS-Live 1.1、Gemini Live Duplex 1、Qwen-Omni-Realtime、Doubao-Seed-Realtime-1.0、OpenAI gpt-realtime-2.1、GLM-Realtime、MiniCPM-o 4.5、Qwen3-Omni、Moshi、Ultravox、Step-Audio 2、GLM-4-Voice 等；访问日期 2026-12-22，厂商口径未实测）并给出接入提案：宿主侧归一化实时 Provider 桥 + 既有 `agentbackend` 后台操作员、MOSS-Live WS 首适配器/Gemini 次适配器/`agentopenai` 回退、音频阶段 6 为语音全双工前置；**2026-12-22 追加**：Phase 1 核心（归一化接口、最小工具桥 `ocu_run_task`/`ocu_get_status`/`ocu_stop`、`BackendTaskOperator`）已实现于新增 `internal/realtimelink`；**2026-12-22 20:26 追加**：Phase 2 适配器 `internal/realtimelink/mosslive`（MOSS-Live WS）与 `internal/realtimelink/gemini`（BidiGenerateContent WS）已实现（仅本地假 WS 单测通过，新增 `coder/websocket v1.8.15`），`rtproto` 新增静态 `extensions.realtime` 能力（`degraded`/`not_configured`）；**尚未接入 host CLI/媒体上行/Electron UI/授权/指示器/音频**，无真实设备或真实 provider 测试，不宣称任何 provider 已接入或已验证；**2026-12-22 23:40 追加**：库层音频协议转发与 `mosslive`/`gemini` 音频路径、`internal/realtimelink/uplink`（有界视频上行队列 + JPEG 采样器）已实现（仅单测，`EnableAudio` 默认 false 保持 `audio_unavailable`），host WASAPI/Electron/runtime 接线/真实 provider 验证仍未实现；半双工 L1 真实 E2E 复验通过（`frame-push-window/off/latest` 与 `stub-batch-actions` 回归均 `passed=true`，修复测试清理对无关 npm MCP 进程的误报；无真实模型 E2E） |
| [`24-daily-use.md`](24-daily-use.md) | 内部日常试用（文本 + 全双工音轨）使用与设计说明（2026-12-23） | 本机可运行、不打包的日常路径：`npm run skydive:daily` / `node scripts/skydive-daily.mjs` 启动 runtime + Electron 日常面板 + Go 交互式 host（`--interactive`，跨任务复用 session/media/backend）；文本任务输入/结果、停止、原生采集授权；**2026-12-23 追加**：实时模式 host（`--realtime-provider moss-live|gemini` + `--realtime-audio`）接入 `realtimelink.Bridge`，Electron 增加能力驱动的音轨直连输入（16 kHz PCM16）与顺序播放/回执，不支持时回退文本；半双工推送帧新增 `MaxBytes` 预算/去重优化；修复启动器 `windowsHide` 导致主窗口不可见；真实 Provider/设备 E2E 未跑（无密钥/未重建 dist）；无设置 UI（env/CLI 覆盖）；证据 `daily-use-stub`/`daily-use-real`/`real-model-regression`/`daily-launcher`（仓库外）；未打包/未签名、无交互式 CI |
| [`adr/README.md`](adr/README.md) | 架构决策记录（ADR 0001–0007） | WebRTC/helper/runtime/确认/存储/UIA/协议冻结决策与 spike 门槛 |
| [`spikes/README.md`](spikes/README.md) | S1/S2 阻断 spike 计划 | Electron↔Pion 本机 WebRTC 与 helper WGC/MF 媒体链路的可执行验证 runbook |

阅读顺序建议：先读本文和 `01`，再按实现模块读对应文档；`08` 是媒体、覆盖层、输入三个 helper 侧模块的公共基础。

---

## 2. 必须保持的约束

这些约束优先于局部实现便利；如果某模块设计与之冲突，以本节为准。

0. **设计北极星（目标层次）**：让 LLM 像真人一样键盘输入、移动/使用鼠标操纵电脑是设计目的；窗口/元素解析与 UIA 观察是快速可靠的子集加速器，应保留优化而非产品边界；真人式路径仍须遵守下述安全/能力诚实/旧路径约束，未实现能力如实 `unavailable`。
1. **旧路径零回归**：`open-computer-use mcp`、`call`、`snapshot`、JS REPL、fixture 与现有 smoke 的默认行为保持不变。旧客户端不协商实时 profile 时，不启动 helper、不安装输入钩子、不采集屏幕、不打开覆盖层。
2. **单一执行器**：同一条桌面会话中同一时刻只有一个动作执行器持有输入语义；不同 stream 只能排队或抢占“尚未开始的队列项”，不会并行交错输入。
3. **采集、执行、呈现独立调度**：一次慢 UIA 调用、动作确认、覆盖层动画或 IPC 重试都不能阻塞连续采集、取消/释放路径或最新帧读取。
4. **本地控制优先**：用户物理输入、停止快捷键、确认拒绝和会话结束在本地立即生效，不等待宿主/模型往返；任何中断先释放 held input，再汇报。
5. **媒体与控制分离**：大截图/资源不进入 JSON-RPC 或 base64 锋面；视频/音频走媒体轨，控制走可靠数据通道，高频元数据走可合并旁路。
6. **默认不落盘、不移动真实指针、不抢前台**：媒体只在内存环形缓冲；agent 光标只驱动覆盖层；真实指针/键盘必须显式 `global` 且通过现有环境开关与 UIPI 检查；覆盖层不抢焦点、点击穿透、排除出采集。
7. **安全 fail-closed**：目标过期/歧义、确认缺失/过期/目标变化、UIPI 阻断、受保护桌面、能力不可用都明确拒绝或暂停，不静默降级到更强权限/更侵入路径。
8. **能力诚实**：所有平台/构建/配置差异由 `CapabilityRegistry` 探测并上报为 `available` / `degraded` / `unavailable`，附原因码；不能只按 OS 版本推断或向未升级宿主宣称端到端实时能力。
9. **不照搬私有协议**：本设计中的 profile、方法、动作 schema 都是自定义、版本化、可协商、可测试的开放契约；不把第三方逆向细节写成实现前提。
10. **坐标只换算一次**：桌面物理像素、截图/窗口像素、覆盖层坐标各有明确单位；只在边界处转换并带几何版本，禁止在多个模块重复乘除 DPI 缩放。

---

## 3. 进程与模式

### 3.1 两种运行模式

同一个 Windows Go 可执行文件 `open-computer-use.exe` 提供两种模式，避免重新实现两套工具语义：

| 模式 | 入口 | 拥有的组件 | 能力声明 |
| --- | --- | --- | --- |
| 兼容模式（默认） | `mcp`、`call`、`snapshot`、`list-apps`、`doctor` | 进程内 Session Core（只有工具/会话子集）、PowerShell UIA bridge、内存快照缓存 | 只声明既有 MCP tools；**不声明**实时 profile、连续视频、覆盖层、接管、确认 |
| 实时模式（Windows 第一优先，长期结构） | `runtime serve`（单实例，按需启动） | Session Core、命名管道服务端、WebRTC PeerConnection（Pion）、`ocu-native-helper.exe`；覆盖层/输入钩子/停止浮层/本地状态存储为后续阶段 | MVP 只声明 `13` 规定的最小子集；未实现项显式 `unavailable` |

不把实时能力直接塞进每次 `open-computer-use mcp` 启动的进程，原因是：

- 长期 Windows 低级输入监控、全局停止热键、透明覆盖层和采集指示器都要求**每个交互式用户会话只有一个所有者**；MVP 不安装这些组件。
- 长期实时会话需要跨越单个 stdio 宿主进程的重连和恢复；MVP 明确不做重连，断连即结束 session。常驻运行时仍提供单实例控制面。
- `mcp` 兼容模式仍保持短生命周期、无后台常驻的安全默认，不因为升级而悄悄安装钩子或启动采集。

`open-computer-use.exe mcp --via-runtime` 作为 stdio 兼容桥，把标准 MCP JSON-RPC 请求转发给已运行的实时运行时（详见 `09`），不把 WebRTC 能力暴露给不支持它的宿主。

> **MVP 状态**：`mcp --via-runtime`、只读诊断连接、跨连接恢复和 SDK 均后置；当前 MVP 只有 Electron 参考宿主的单 controller 与本地 ui 决策角色，连接断开即结束 session。

### 3.2 目标结构

```text
┌────────────────────────────────────────────────────────────────────┐
│ MCP host / Codex plugin(REPL) / 浏览器或 Node 实时客户端 SDK        │
│   stdio MCP（兼容）      │     命名管道信令 + WebRTC（实时 profile） │
└──────────────────────────┼─────────────────────────────────────────┘
                           ▼
┌────────────────────────────────────────────────────────────────────┐
│ open-computer-use.exe（Go；兼容模式或 runtime serve）               │
│  Transport Adapters：stdio MCP / named-pipe signal / WebRTC        │
│  ┌──────────────────────────────────────────────────────────────┐  │
│  │ Session Core                                                 │  │
│  │  SessionManager / RevisionClock / CapabilityRegistry         │  │
│  │  CommandRouter / IdempotencyStore                             │  │
│  │  ActionScheduler（流式解析、队列、等待、取消、HeldInput 逻辑表）│  │
│  │  SafetyGate / ConsentBroker / OverlayService / MediaController │  │
│  │  ActionJournal / CheckpointStore / ResourceStore / Config     │  │
│  └──────────────────────────────────────────────────────────────┘  │
│  AutomationBackend：PowerShell prewarmed bridge（保留）              │
│  HelperClient：命名管道（control + media）                          │
└──────────────────────────┬─────────────────────────────────────────┘
                           ▼
┌────────────────────────────────────────────────────────────────────┐
│ ocu-native-helper.exe（C++20 / WinRT + Win32；无网络监听）           │
│  Media：WGC/DXGI 采集 → D3D11 合成/缩放 → Media Foundation 编码     │
│  Overlay/Chrome：DirectComposition 透明无焦点层、光标、标注、指示器  │
│  Input：Raw Input/低级钩子监控、注入分类、释放守护、全局热键         │
└────────────────────────────────────────────────────────────────────┘
```

职责边界：

- **Go 运行时**长期持有协议、会话、动作调度、安全判定、确认绑定、状态存储、WebRTC PeerConnection 与 RTP；MVP 不实现自适应反馈、持久任务/笔记、覆盖层或物理输入钩子。
- **原生 helper**长期可承载媒体、覆盖层与输入；MVP 只负责主屏媒体编码/IPC/健康状态，不发送输入事件、不实现覆盖层或本地确认面板，也不接触网络。
- **PowerShell UIA bridge**在阶段 1–3 继续作为结构化观察和动作后端的唯一实现，保持现有 UIA 安全语义；原生 UIA 只作为后续独立 worker 的可选迁移，不和媒体线程混在一起（见 `08`）。
- **现有快照/UIA 能力是优势，不被视频替代**：连续视频负责时间感知；`get_app_state` / `list_windows` / `query` 继续提供元素身份、焦点、选区和可验证动作目标。

> 2026-12-19 S2 实测：受保护目标原生确认期间 runtime 暂停 helper 采集并在决策后恢复，对话框不入镜（e2e-s2fix4 dialogInVideo=false）；采集授权前/采集开始时指示窗预显示并 setContentProtection(true)，像素采样确认 indicatorExcluded=true（见 histories/2026-12/20261219-2355-skydive-s2-dialog-indicator-fix.md）。

### 3.3 进程与生命周期

- `runtime serve` 使用当前交互式用户会话作用域的命名互斥体保证单实例；端点名、临时文件和管道 DACL 仅允许当前用户。不创建 Windows 服务，不在无交互桌面/SSH 服务会话里假装可用。
- 运行时默认**不在登录时自启**；由 CLI `ocu runtime start`、SDK 或显式配置启动。启动后 helper 可预热进程（无采集），但不打开采集设备、不安装钩子以外的副作用；采集必须经过 `media.start` 和本地采集确认。
- 长期运行时退出会清理采集、held input、覆盖层、helper 与持久状态。MVP 的清理顺序为停采集 → 取消队列/挑战 → 停 helper → 结束 session；没有 held input、覆盖层或持久 journal，Job Object 仅用于防止 helper 孤儿进程。
- MVP helper 崩溃时媒体进入明确 degraded/unavailable，当前未知写动作不重试；先终止并等待旧 helper/管道退出，再按需重启，重启不自动恢复采集。

---

## 4. 跨模块约定

### 4.1 身份、序号与时钟

| 名称 | 约定 |
| --- | --- |
| `sessionId` | 运行时生成的不可猜测短标识，例如 `ses_` + 随机 128-bit base32；不是安全凭据 |
| `epoch` | 逻辑 session 的 fencing generation：只在新的 `session.start`（含 runtime 重启后新建的 session）产生。同一存活 session 的断连/重连、pause、user takeover、consent 拒绝、`control.resume` 不改变 epoch，只递增 `revision` 并清除一次性批准；旧 epoch 的命令、批准、快照失效。建议同时返回 `runtimeInstanceId` 区分 runtime 重启 |
| `revision` | 单个 session 内单调递增 `uint64`，任何状态/队列/覆盖层/确认变更都递增；仅用于客户端视图同步与 `expectedRevision` 比较交换，**不表示目标新鲜度，也不作为确认摘要失效条件**（由 `observationRevision`/`snapshotId` 负责） |
| `commandId` | 客户端生成、session 内唯一；同一 `commandId` 同摘要重复发送返回缓存结果，不同摘要返回 `command_conflict` |
| `streamId` / `appendSeq` / `actionSeq` | 每个动作流独立；`appendSeq` 是 append 消息序号，从 0 连续递增；重复的相同 `(appendSeq, delta)` 幂等，缺口或冲突使该流停止解析；`delta` 是完整 JSON Unicode 字符串。每个完整行动作分配从 0 递增的 `actionSeq` |
| `actionId` | 运行时分配；`<streamId>:<actionSeq>`，单次工具调用生成不透明 ID；不要把 append 消息序号当动作序号 |
| `frameId` | 媒体管线内单调递增 `uint64`；与 RTP 时间戳、帧元数据关联 |
| 时钟 | 延迟/排序用 QPC 单调微秒；日志附墙钟；媒体 PTS 以 session 媒体起点为 0，RTP 使用 90 kHz 换算。媒体协商/自适应以单调时钟为准 |

### 4.2 结果语义

一次动作结果至少包含：

```json
{
  "actionId": "st_...:0",
  "type": "click",
  "status": "ok | error | denied | cancelled | interrupted | timeout",
  "delivery": "not_started | delivered | partial | unknown",
  "releasedHeldInputs": ["lease_..."],
  "observationRevision": 42,
  "error": { "ocuCode": "action/stale_target", "retryable": false, "message": "..." }
}
```

- `status` 表示调度层对本次动作的结论；`delivery` 单独表示副作用是否可能已经发生，避免把“取消”误写成“未执行”。
- 任何 `partial` / `unknown` 动作都**禁止自动重放**；调用方必须先重新观察再决定新动作。
- 取消/接管/确认拒绝后若存在 held input 释放失败，必须在结果和通知中列出未确认释放项，不能只报 `cancelled`。

### 4.3 坐标与几何

统一使用三套显式类型，接口字段必须注明空间：

| 类型 | 单位/原点 | 产生者 | 消费者 |
| --- | --- | --- | --- |
| `DesktopRect/DesktopPoint` | 物理像素，虚拟桌面坐标（可为负），per-monitor DPI v2 | 原生 helper、窗口枚举 | 覆盖层、媒体范围、输入落点 |
| `WindowRect/WindowPoint` | 物理像素，相对观察到的顶层窗口左上角（含窗口边框），与现有 Windows 快照一致 | 现有 UIA/截图快照 | 元素点击、窗口锚定 |
| `ScreenshotPoint` | 截图像素，与返回图片尺寸一致；可能因缩放与窗口物理像素不同 | `get_app_state` 截图 | coordinate 工具入口，进入执行前按图片/窗口比例换算一次 |

跨模块传递必须带 `geometryRevision` 或 `snapshotId`；helper 不做隐式 DIP 换算，Go 侧也不按 DPI 二次缩放。覆盖层协议接收桌面物理坐标；需要窗口锚定时额外传 `anchor: {windowId, offsetX, offsetY}` 由 helper 跟随窗口移动。

现有 Windows 快照没有公开 `snapshotId`；由 `Session` 的 `ObservationStore` 为每次观察分配 `snap_<seq>`，旧工具输出文案和 schema 保持不变，仅在新实时协议（或显式协商新 profile 的 `tools/call`）通过 additive 的 `structuredContent.snapshotId` 暴露。元素 `index` 只在所属 `snapshotId` 内有效。

### 4.4 状态与权限不变量

- `session.state`、命令结果与通知中的 `phase` 是**派生字段**；内部由正交状态机组合（连接/媒体/执行/控制权），避免“正在执行且仍在推流”被压成互斥状态而丢失事实。详见 `01`。
- 安全判定、确认和 journal 以 `epoch + snapshotId + observationRevision + target identity + actionDigest`（批准另绑定一次性 `nonce`/TTL）为绑定依据；不再使用全局 `session.revision` 做新鲜度或确认失效判断，避免队列/媒体/覆盖层变化造成误失效。
- 可执行动作的入口只有 `ActionScheduler`；`tools/call`、流式 `actions`、覆盖层演示模式都走同一执行器、同一安全门和同一 held-input 逻辑表。
- 首个可落地纵切片与取舍见 [`12-mvp.md`](12-mvp.md)；评审中发现的约定冲突与修正记录见 [`11-design-review.md`](11-design-review.md)。

### 4.5 错误码前缀

统一在 JSON-RPC `error.data.ocuCode` 中返回命名空间错误码，消息可本地化但错误码稳定：

- `protocol/*`（坏消息、版本、方法/参数）
- `session/*`（状态、revision、epoch、幂等冲突）
- `media/*`（scope、采集中断、编码器不可用、受保护内容）
- `action/*`（schema、stream 缺口、目标过期、超时、未知结果）
- `safety/*`（规则拒绝、确认必需/过期/失效、宿主策略）
- `input/*`（接管、不可释放、UIPI/完整性、监控受限）
- `overlay/*`（文档冲突、超限、锚点丢失）
- `state/*`（journal/资源/配置）
- `helper/*`（IPC、版本不匹配、崩溃、重启中）

---

## 5. 模块依赖与实施顺序

```text
01 protocol/contract ──► 01 session-core ──► 03 action-scheduler ──► 06 safety-consent
        │                       │                    │
        │                       ├──► 02 media ───────┼──► 08 helper/IPC
        │                       ├──► 05 overlay ─────┘
        │                       ├──► 04 input-takeover ┘
        │                       └──► 07 state/config/diagnostics
        └──────────────────────────────► 09 SDK/bridge/CLI/REPL
                                         10 delivery/testing
```

建议按方向文档阶段 0–6 实施，但每阶段内部可并行：

| 阶段 | 主要文档 | 产出 | 必须保留的验证 |
| --- | --- | --- | --- |
| 0 协议与边界 | 01、07、10 | Go 包边界、协议类型/状态机单测、JSON 向量、基线测量、ADR/spike | `go test ./...`、`swift test`、`node --test`、现有 Windows smoke |
| 1 控制面纵切片 | 01、08（IPC 骨架）、09 | `runtime serve`、命名管道信令、Pion 数据通道、stdio 桥、SDK core、假 helper | 旧 `mcp`/`call`/REPL 不回归；信令/重连/取消/背压回归 |
| 2 连续媒体 | 02、08 | helper 采集编码、视频轨、元数据、环形缓冲、采集确认/指示器、覆盖层排除 | 动作期间持续出帧；多显示器/DPI/窗口范围；无默认落盘 |
| 3 流式动作与接管 | 03、04、06（规则接口） | 增量解析/调度、等待/取消、held-input、物理输入接管、停止热键/浮层 | 半批次、语法错误、`partial/unknown` 不重放、释放与 UIPI 用例 |
| 4 覆盖层与标注 | 05、08 | helper 透明覆盖层、光标运动、窗口锚定、标注画布 | 像素排除、负坐标/混合 DPI、窗口移动/最小化、动画不阻塞动作 |
| 5 安全确认与状态 | 06、07 | 风险规则、确认面板/elicit/Hello、策略 hook、journal/恢复/resources/诊断 | 伪造/重放/TOCTOU/超时释放/journal 不重放/管道 DACL |
| 6 交付与可选音频 | 10、02（音频） | 安装、签名、引导、能力检查、x64/arm64、可选 WASAPI 音频、macOS 机会性接入 | 打包/安装/卸载/升级/崩溃恢复；macOS/Linux 无回归 |

---

## 6. 关键 ADR / spike（实施前必须收敛）

| 编号 | 主题 | 本文建议基线 | spike 验证点 |
| --- | --- | --- | --- |
| ADR-001 | WebRTC 栈 | Go 内嵌 Pion 负责 PeerConnection/DataChannel/RTP；媒体采集编码在 helper | 与浏览器/Node SDK 的 H.264 RTP 互通、NACK/PLI/RTX（如启用）、CPU/内存、许可与二进制体积；不达门槛再评估 libwebrtc adapter |
| ADR-002 | helper 技术栈 | C++20 + WinRT/Win32 + DirectComposition/D2D + Media Foundation，CMake/MSVC，side-by-side 签名 exe | Win10 2004+/Win11 x64/arm64 构建、WGC/DXGI 混合 DPI/HDR、CRT/依赖与签名 |
| ADR-003 | 进程模型 | 每交互式用户会话单实例 `runtime serve`；旧 `mcp` 独立不变 | 多 host 同时连接、stdio 桥重连、Job Object/单实例/权限边界 |
| ADR-004（决策见 ADR-0005） | 本地存储 | SQLite/Store 是长期目标；MVP 使用内存状态与脱敏 stderr 日志，持久化后置 | 依赖/许可/SBOM/体积、性能、损坏恢复、WAL |
| ADR-005（决策见 ADR-0006） | 原生 UIA 迁移 | 阶段 3 前不改 UIA 后端；后续独立 `ocu-uia-worker` 逐项迁移 | 与 PowerShell bridge 输出等价、安全语义、悬空 provider 隔离 |
| ADR-006（决策见 ADR-0004） | 确认交互 | 长期可考虑 elicitation/helper 面板；MVP 由 Electron main 原生对话框经认证 `ui` pipe 决策 | 对话框/指示窗像素排除（2026-12-19 S2 已实测：暂停采集+指示窗预显示/内容保护，见历史 20261219-2355）、焦点/遮挡/点击劫持 |

各 ADR 的决策结果应在阶段 0 写入 `docs/references/` 或本目录相邻文档，并同步更新 `docs/ARCHITECTURE.md`、`docs/SECURITY.md`、`docs/QUALITY_SCORE.md`。

---

## 7. 明确不做

- 不实现模型推理、chunked prefill、语音识别/TTS、聊天界面、账号/计费/云同步、Remote Desktop、录制库。
- 不实现模型级实时安全监控；只做可解释的确定性规则、人工确认、本地认证和可插拔宿主策略 hook。
- 不复制 Skydive 私有事件/动作 DSL；只定义并版本化本仓库的开放协议。
- 不承诺所有 Windows 应用、高完整性窗口、UAC 安全桌面、锁屏、DRM/受保护表面、无交互 SSH 服务会话可用。
- 不把“覆盖层动画”“确认面板”或“连续视频”塞进标准 MCP `tools/call` 的同步等待路径。

> 2026-12-19 补充：最小 Agent 后端（MR-1）指产品自带的本地参考 agent 循环与模型适配器（调用用户配置的模型提供方/本地模型，遵守 runtime 接口、安全门与成本控制），不等同于托管/训练模型或聊天应用界面；图片优先感知、成本控制与状态卡片的优先级和验收见 [`14-requirements-priorities.md`](14-requirements-priorities.md)。

> **2026-12-20 追加（H-9 runtime/UI 思维摘要开关，仅静态/单测）**：runtime v0.2 新增仅内存思维摘要显示策略（`auto` 默认/`off`；`extensions.overlay.thinkingSummaryControl {default:"auto", values:["auto","off"], scope:"runtime", persisted:false}`；跨 session stop/start 保留、进程重启重置、不落盘），UI-role 闭合 `ui.setThinkingSummary`（闭合结果含 `applied`/`limitations`，仅变化时广播闭合 `ui.overlayThinkingSummary`；无活动会话 UI 也接受，其他角色/controller/活动 v0.1 拒绝 unsupported），`overlay.status` 请求/通知 schema 不变且 `off` 时省略 `thinkingSummary` 保留元数据、从不伪造，结果 additive 带 `thinkingSummaryPolicy`/`limitations`；v0.2 动态能力 `thinkingSummaryPolicy` + `off` 时 `extensions.limitations` 追加 `thinking_summary_unavailable`（info；v0.1 不变）。Host CLI 保留既有 `--thinking-summary auto|off` 并从成功的 `overlay.status` 结果只学习白名单字段（未知/畸形/旧缺失忽略），有效策略为 host `off` 或 runtime `off`，结果 `limitations` 去重合并且 `off` 必报；限制：退出前无状态调用则只反映 host/reasoning 策略。Electron 参考宿主新增本地显示开关（`llm-status-model.mjs` 冻结策略/严格校验/纯过滤；`main.js` 闭合校验+allowlist、单飞 latest-wins 同步/5s 超时/失败不重试、处理 `ui.overlayThinkingSummary`、存储/发送前过滤、切 `off` 立即重滤并推送、切回 `auto` 不恢复旧摘要；受信任主窗口 IPC 与 preload 窄 API；控制面“Thinking summary overlay”子面板开关与诚实详情），`llm-status-overlay.html` 仍只读无控件。验证（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）：实现泳道 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed、`node --check` main/preload/renderer passed、Node 121/121 pass；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）；`runtime.ps1` 未改、无 dist 重建。限制：仅内存无持久化（重启重置 `auto`，同一 Electron 存活期间 UI 重连重同步本地偏好）、last-write-wins 无多 UI 所有权/序号、仅门控显示不改 provider/consent/输入、runtime 仅明确 `off` 才报 limitation、host 仅从成功 `overlay.status` 学习。详见 [`../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`](../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md)。

> **2026-12-22 追加（半双工 L1 推送帧已实现；实时全双工模型接入设计 23 号文）**：`22` 的 Phase 1 L1 推送帧已按半双工 host 编排落地（`agentbackend.FramePushPolicy off|latest|window`，默认 `latest`；`ContextItem.FramePush` 为每步临时有界上下文；`latest` 1 帧 / `window` 经 `images.pull kind:"window"` 默认 3000ms/3 帧最多 8 帧；`agentopenai` 渲染 `auto_frames:` 元数据并新增规则 16；host `--frame-push*` flags；`rtproto` additive `media.videoInput` `degraded`/`half_duplex_host_orchestrated`/`streamingInput:false`/`duplex:false`；确定性 stub E2E 通过，无真实模型网络 E2E；runtime 不推送、无 L2 原生全双工）。另新增 [`23-realtime-model-integration.md`](23-realtime-model-integration.md)（**设计提案，2026-12-22，未实现**）：调研开源/商用全双工实时音视频模型并推荐宿主侧归一化实时 Provider 桥 + 既有 `agentbackend` 后台操作员（MOSS-Live WS 首适配器、Gemini 次适配器、`agentopenai` 回退、音频阶段 6 为语音全双工前置）；不改变 v0.1/v0.2 冻结契约与本文 L0/L1/L2 定义。详见 [`../../histories/2026-12/20261222-1205-skydive-half-duplex-frame-push.md`](../../histories/2026-12/20261222-1205-skydive-half-duplex-frame-push.md) 与 [`../../histories/2026-12/20261222-1206-skydive-realtime-model-research.md`](../../histories/2026-12/20261222-1206-skydive-realtime-model-research.md)。

> **2026-12-22 追加（23 号文 Phase 1 核心已实现：`internal/realtimelink`）**：按用户指示“provider桥可以一并推进并行实现”，新增 Go 包 `apps/OpenComputerUseWindows/internal/realtimelink/`（纯增量、未暂存/未提交、尚未被生产二进制 import）：`RealtimeProvider`/`RealtimeSession`/可选 `TaskResultDeliverer`、`RealtimeCapabilities`、`RealtimeSessionConfig`（凭据 `agentbackend.Secret`、视频/音频配置、`MaxDuration`）、`TaskOperator` 窄接口与脱敏 `TaskStatus`/`TaskResult`；`Bridge`（`NewBridge` 校验、`Start`/`Close`/`Status`/`Capabilities`/`SendUserText`/`CancelResponse`）固定最小工具集 `ocu_run_task`（`async_effect`、objective 1..4000）/`ocu_get_status`（`async_query`、`read_only`）/`ocu_stop`（`sync`），无底层 OS 动作工具；`CallID` 有界去重（256 FIFO）、单 worker 串行工具调用、单活跃后台任务（重复/活跃返回 `already_running` 且不重复提交）、`ocu_stop` 仅取消后台任务不关闭会话、`tool.cancel`/`session.closed` 取消任务、后台结果归一化并按 `MaxResultChars`（默认 2000，256..4096）截断/清洗，经 `TaskResultDeliverer` 或回退有界文本交付；音频启用拒绝 `phase6_not_implemented`；能力非法/空 status 归一 `unavailable`/`invalid_capabilities`。`BackendTaskOperator` 适配既有 `agentbackend.AgentBackend` + `<-chan TurnResult` 到 `TaskOperator`（提交/取消/状态与结果映射、幂等 `Close`、不关闭 backend）。定向测试 `go test ./internal/realtimelink -count=1` 通过（6.072s）；全量 Go/legacy 由 Orchestrator 重跑。**未实现**：真实 MOSS-Live/Gemini/Qwen 适配器、媒体上行、Electron 实时 UI/授权/指示器、host CLI 接线、v0.2 `extensions.realtime` 能力/状态字段、音频阶段 6、真实 provider 测试；真机/桌面/E2E 测试按用户要求暂停（用户正在使用电脑）；既有 `agentbackend`/`agentopenai`/`rtproto`/`runtimecmd` 语义与冻结协议不变，能力不得报 `available`。详见 [`../../histories/2026-12/20261222-1210-skydive-realtime-bridge-core.md`](../../histories/2026-12/20261222-1210-skydive-realtime-bridge-core.md)。

> **2026-12-22 20:26 追加（Phase 2 provider 适配器已实现：`mosslive` + `gemini`，仅本地假 WS 单测）**：按用户指示“你可以继续自行推进，但是不要进行实机测试”，新增 `internal/realtimelink/mosslive`（MOSS-Live WS：默认 `moss-live-1.1`，`Authorization` 头握手、`attach_session`/`session.update`/`media.configure h264`/`video.state`、工具调用/结果续答、`session.commentary.append` 结果交付、tagged-v1 10 字节头视频帧、`session.close` 等待回执）与 `internal/realtimelink/gemini`（BidiGenerateContent WS：默认 `gemini-live-1`，`setup`/`setupComplete`、`toolCall`/`toolResponse`、`realtimeInput` 文本与 JPEG 视频、`usageMetadata`/`goAway`）；`types.go` 追加 `Error`、视频 codec/source 常量、`RealtimeUsage.TotalMs`、`RealtimeVideoFrame`、可选 `VideoFrameSender`/`VideoStreamController`；`go.mod` 新增 `github.com/coder/websocket v1.8.15`（`go` 指令保持 `1.24.0`）；`rtproto` 新增 additive 静态能力 `extensions.realtime`（`status:"degraded"`、`reason:"not_configured"`、providers `["moss-live","gemini"]`、`videoInput` `degraded`/`host_wiring_not_implemented`、`audioInput:false`、工具名 `ocu_run_task`/`ocu_get_status`/`ocu_stop`、limitations 含 `host_wiring_not_implemented`/`real_provider_unverified`），无 v0.1 变更。测试：本地假 WS 单测通过；Orchestrator 已通过 `gofmt`/`go vet ./...`/`go build ./...`/`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`（全过；`realtimelink` 1.018s、`realtimelink/gemini` 0.438s、`realtimelink/mosslive` 17.173s）与 legacy `TestLegacyMCP`（0.663s）；`go test -race` 未跑（CGO disabled）。**未实现**：媒体上行 fan-out、host CLI 接线、Electron 实时 UI/授权/指示器、音频阶段 6、真实 provider 网络 E2E/验证、Gemini Live Duplex 1 Live Interactions 适配器、Qwen/OpenAI/Doubao 适配器；**未做真实设备/网络 provider 测试、未用真实 API key**；能力保持 `degraded`/`not_configured`，不报 `available`。详见 [`../../histories/2026-12/20261222-2026-skydive-realtime-provider-adapters.md`](../../histories/2026-12/20261222-2026-skydive-realtime-provider-adapters.md)。

> **2026-12-22 23:40 追加（两条路：全双工库层音频/上行代码完成不做真实测试；半双工真实 E2E 复验通过）**：**全双工库层（Lane 1，仅单测）**：`internal/realtimelink` 追加音频常量/类型/可选接口（PCM16 16k 输入/48k 输出、`RealtimeAudioFrame`/`RealtimeAudioChunk`/`RealtimeAudioStop`、`AudioFrameSender`/`AudioChunkSource`/`AudioStopSource`/`AudioPlaybackReporter`），`Bridge` 音频校验改为基于 provider 能力（仅 `AudioInput && AudioOutput` 时允许 `Audio.Enabled`）并新增 `SendVideoFrame`/`SetVideoEnabled`/`SendAudioFrame`/`AudioChunks`/`AudioStops`/`ReportPlayback*` 转发（错误码 `realtime/video_unavailable`/`realtime/audio_unavailable`）；`mosslive`/`gemini` 新增 `Provider.EnableAudio`（默认 false 保持 `audio_unavailable`；true 时能力仍 `degraded`/`audio_pipeline_not_implemented`）与音频协议路径（MOSS `tagged-v1` `0x00` PCM16 16k 上行、`response.audio.context`+二进制配对 48k chunk、`RealtimeAudioStop`、播放回执；Gemini `setup` AUDIO+转写、`realtimeInput.audio`、`inlineData` 解码、`interrupted` stop）；新增 `internal/realtimelink/uplink`（有界队列默认 4/1..32、单发送 goroutine、非阻塞 `Push`、`MaxFPS`、`RequireKeyFrame`、溢出丢最旧、脱敏 `Stats`、`SetEnabled`/`Close`；`Sampler` 从 `rtmedia.ImageBuffer.Latest()` 采样 JPEG 1..30 FPS、按 `frameID` 去重、仅内存）。单测 `TestBridgeAudioCapabilityAndForwarding`/`TestMossLiveAudioProtocol`/`TestGeminiAudioProtocol`/`uplink_test.go` 通过；`gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过（`realtimelink` 5.787s、`gemini` 5.660s、`mosslive` 5.709s、`uplink` 5.568s）、legacy `TestLegacyMCP` 通过（0.097s）；无新依赖。**未实现/未验证**：host WASAPI 采集/播放（阶段 6）、Electron 麦克风授权/指示器、runtime/host 实时接线、WGC H.264/`ImageBuffer` 到 host 的媒体上行 fan-out、Electron 实时会话 UI/停止入口、真实 provider 验证、MOSS 音频真机行为；`uplink` 未接入 runtime/host；能力保持 `degraded`/`not_configured`，不报 `available`；**未做真实设备/网络 provider 测试、未用真实 API key**。详见 [`../../histories/2026-12/20261222-2340-skydive-full-duplex-audio-uplink.md`](../../histories/2026-12/20261222-2340-skydive-full-duplex-audio-uplink.md)。**半双工真实 E2E（Lane 2）**：`scripts/tests/skydive/stub-frame-push.mjs` 清理改用 `lib/harness.mjs` 的 `splitUnrelatedNpmMcpProcesses` 过滤无关 npm `open-computer-use.exe mcp` 进程（绝不杀死，记录 `remainingUnrelatedNpmMcpProcesses`，`cleanupOk` 仅查自有进程）；重建 ignored `dist/windows/amd64/skydive-agent-host.exe`；真实证据（仓库外 OS 临时目录、不提交）：`frame-push-window-final2-20261222-233751`（`passed=true failedChecks=[]`，window 3000ms/3 帧，`providerSteps=2`/`imagesRequested=2`/`imagesReceived=6`）、`frame-push-off-final2-20261222-232744`（0 图片请求/0 图片部分）、`frame-push-latest-final-20261222-232627`（2 请求/2 帧）、回归 `stub-batch-actions-final2-20261222-232835`（`providerSteps=2`），均清理 OK；首次 `off` 因无关 npm MCP 进程 `cleanupOk` 误报已修复重跑，首次 batch 因原生采集授权对话框竞态 `media/denied` 重试通过（非产品缺陷）；无真实模型 E2E（`OCU_MODEL_API_KEY` 缺失）；`node --check scripts/tests/skydive/stub-frame-push.mjs` exit 0。详见 [`../../histories/2026-12/20261222-2340-skydive-half-duplex-real-e2e.md`](../../histories/2026-12/20261222-2340-skydive-half-duplex-real-e2e.md)。

> **2026-12-22 23:45 追加（用户授权“可以运行真实测试了”：真实设备 E2E 套件通过；无代码改动）**：重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（不提交）后运行真实 runtime/WGC/Electron E2E，证据（仓库外 OS 临时目录 `skydive-test/`，不提交；仅相对名）：`real-frame-push-window-20261222-234306`（`stub-frame-push.mjs` window 模式，`passed=true failedChecks=[]`，window 3000ms/3 帧，`providerSteps=2`/`imagesRequested=2`/`imagesReceived=6`）、`real-batch-20261222-234306`（`stub-batch-actions.mjs`，`passed=true`，`providerSteps=2`）、`real-actions-text-20261222-234359`（`actions-text.mjs`，`passed=true`，全部 checks true：media streaming、`set_value`/`type_text` delivered 且 fixture 匹配、陈旧快照 `action/snapshot_expired`、陈旧几何 `action/stale_target`、media stop/session ended/指示器销毁/helper 退出/无新媒体文件/清理 OK）、`real-overlay-reply-20261222-234359`（`overlay-reply.mjs`，`passed=true`，清理 OK）；均清理 OK。**未运行**：真实模型 E2E（`OCU_MODEL_API_KEY` 缺失）；全双工真实 provider/设备测试（`OCU_REALTIME_API_KEY`/`MOSS_API_KEY`/`GEMINI_API_KEY` 缺失，且 host/runtime/Electron 实时接线、媒体上行、实时 UI/授权/指示器、host CLI 接入 `realtimelink` 尚未实现）；未用真实 API key、无真实 provider 网络调用。无源码改动、未暂存/未提交；全双工能力保持 `degraded`/`not_configured`，不报 `available`。详见 [`../../histories/2026-12/20261222-2345-skydive-real-e2e-suite.md`](../../histories/2026-12/20261222-2345-skydive-real-e2e-suite.md)。

> **2026-12-23 00:05 追加（本地持久化 OpenCode Go key、默认模型改为 `subq-savant-1.4-free`、真实模型 E2E 通过）**：用户提供 OpenCode Go key 并指示本地持久化且不入 git、默认模型使用 `subq-savant-1.4-free`（密钥值/前缀未写入仓库、证据、文档或日志）。密钥仅存于仓库外 `~/.local/share/opencode/auth.json` 的 `opencode-go.key` 条目（保留既有条目；非 git 追踪、未备份）；`agentopenai.DefaultModel`、`real-model.mjs`、`real-model-overlay-reply.mjs` 默认与测试 README 文案改为 `subq-savant-1.4-free`（host CLI 默认跟随）；重建 ignored `dist/windows/amd64/skydive-agent-host.exe`。验证：`gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` 通过、`node --check` 两 real-model 脚本 exit 0、Node 121/121；`go test -race` 未跑（CGO disabled）。真实模型 E2E（本地 auth 文件 + 默认模型；证据仓库外 `skydive-test/`、不提交）：`real-model-subq-key-20261223-000045` `passed=true failedChecks=[]`，`model=subq-savant-1.4-free`/`provider=opencode-go`/`ok=true`，`providerSteps=2`/`imagesRequested=2`/`imagesReceived=2`/`actionsSubmitted=1`/`consentsRequested=1`，点击 Verify Click 一次、确认对话框已应答、清理 OK、证据无密钥；另 `real-model-overlay-reply.mjs`（同本地 auth 文件与默认模型）`real-overlay-reply-subq-key-20261223-000439` `passed=true failedChecks=[]`，`user_reply` 中断路径（`turn_superseded`/`new_input_interrupt`）与清理 OK、证据无密钥。限制：本地 auth 文件未备份；旧 DeepSeek 证据仅为历史；`subq-savant-1.4-free` 返回加密 reasoning，思维摘要文本仍不可用；无全双工真实 provider 测试（缺 realtime 凭据与 host/runtime/Electron 接线），能力不报 `available`；v0.1/legacy 不变。详见 [`../../histories/2026-12/20261223-0005-skydive-local-key-default-model.md`](../../histories/2026-12/20261223-0005-skydive-local-key-default-model.md)。

> **2026-12-23 00:35 追加（内部日常试用文本路径落地；不打包；不含全双工/直接音轨输入）**：按用户目标“本机保证用户级别的基本可用，可以不打包，run起来能用就行”与澄清“本机可用不包含全双工和直接音轨输入”，落地**文本模式**日常路径，详见使用/设计说明 [`24-daily-use.md`](24-daily-use.md)：Go 交互式 host（`skydive-agent-host --interactive`，`modes.go`）跨任务保持 runtime session/media/backend 存活，stdin JSON 行 `task`/`text`/`cancel`/`quit`/EOF，stdout `CAPABILITIES`/`EVENT ready|submitted|cancel_requested|idle`/`RESULT`（每任务一条，忙时 `host/busy`），一次性 `--task` 不变，实时/语音 flags 在本构建显式拒绝；Electron 日常面板默认隐藏（仅 `OCU_DAILY_ENABLED=1` 或 `OCU_DAILY_HOST_EXE` 时启用），文本输入/发送/停止/有界结果与 transcript，main 懒启动 host 并经子进程 env 传凭据（不写日志/argv/renderer），preload 仅窄方法；启动器 `scripts/skydive-daily.mjs` + 根 `package.json` `skydive:daily` 一键复用/启动 runtime 并 UI-only 启动 Electron，仅清理自有进程；`realtimelink` 仅新增可选 `BridgeConfig.OnEvent`（additive，不用于文本路径）。证据（仓库外 `skydive-test/`、不提交）：`daily-use-stub-20261223-003032`（`passed=true`，两顺序任务复用 host/session/media、consent driver 0、清理 OK）、`daily-use-real-20261223-003058`（`passed=true`，只读标题任务结果 `OCU Daily Use Fixture`，`opencode-go / subq-savant-1.4-free` 文本模式，证据无密钥）、`real-model-regression-20261223-003147`（一次性 `real-model.mjs` 回归 `passed=true`）、`daily-launcher-20261223-003136`（启动/强杀 Electron/停自有 runtime/无残留；smoke 退出码 1 为强制 taskkill 预期）。验证：`gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` 通过、`node --check` 相关文件 exit 0、Node 140/140；`go test -race` 未跑（CGO disabled）。限制：仅文本、无全双工/音轨输入、无打包/签名/设置 UI；首次任务弹原生采集授权（每 host 一次，host 重启后再授权）；`subq-savant-1.4-free` 加密 reasoning 使思维摘要文本不可用；无交互式 CI；v0.1/legacy 不变。详见 [`../../histories/2026-12/20261223-0035-skydive-daily-use-text-mode.md`](../../histories/2026-12/20261223-0035-skydive-daily-use-text-mode.md)。

> **2026-12-23 01:05 追加（全双工音轨接线 + 半双工推送帧优化 + 启动器窗口修复；未重建 dist/未更新 npm；无真实 provider/E2E）**：按用户“继续做全双工/完整音轨输入/半双工优化”与“不要更新 npm/Skydive、优先子代理”要求：Go 交互 host 新增 `--realtime-provider moss-live|gemini` + `--realtime-audio`（仅 `--interactive`），经 `realtimelink.Bridge` + `BackendTaskOperator` 输出 `CAPABILITIES`（`realtime:true`/`transport:"realtime"`/`audioInput`/`audioOutput`/`status`/`reason`）、`REALTIME_EVENT`（脱敏、无 Args）、`AUDIO`/`AUDIO_STOP`，stdin 支持 `task`/`text`/`audio`（16 kHz 单声道 PCM16 ≤64 KiB）/`playback`/`cancel`/`quit`；文本模式与一次性 `--task` 不变。Electron 日常面板增加 `#daily-voice-toggle`/`#daily-voice-status`，仅在 `CAPABILITIES.audioInput===true` 时启用麦克风（16 kHz `AudioContext` + 2048 `ScriptProcessor`，不使用 AudioWorklet），PCM16 上行、`AUDIO` 顺序播放与播放回执、`AUDIO_STOP` 停止、`REALTIME_EVENT` 转写；主进程新增窄 IPC 与仅主窗口 audio-only 的 `media` 权限边界，voice-stop/host-exit/窗口关闭/退出撤销；不支持时回退文本。半双工 `FramePushPolicy.MaxBytes`（默认 2 MiB、64 KiB..16 MiB）、latest 复用 `obs.Image` 并去重/跳过冗余拉取、零字节过滤、window 预算裁剪 `frames_omitted_for_frame_push_budget`、`FramePushOmittedFrames` 指标与 `maxBytes=`/`omittedFrames=` 元数据。修复 `scripts/skydive-daily.mjs` `windowsHide:true` 导致 Windows 上 Electron 主窗口不可见（改 `false`）。验证：`gofmt` clean、`go vet ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、全量 `go test ./... -count=1 -timeout 300s` exit 0、`node --check` 改动文件 exit 0、Node 153/153、`git diff --check` exit 0、密钥/绝对路径扫描 clean；启动器 smoke 窗口 `visible=true`、`WM_CLOSE` 后 exit 0、endpoint 清理、无残留；`dist/` 未改动、未更新 npm/全局安装、未跑真实 provider/设备/桌面 E2E、`go test -race` 未跑（CGO disabled）。详见 [`24-daily-use.md`](24-daily-use.md) 与 [`20261223-0105-skydive-full-duplex-audio-and-frame-push.md`](../../histories/2026-12/20261223-0105-skydive-full-duplex-audio-and-frame-push.md)。
