# Skydive 需求优先级与新增需求（Major / High / Medium / Low）

> 状态：需求与优先级增量文档（2026-12-19；2026-12-20 静态审查、真实设备 E2E、真实模型验证、延迟指标与只读桌面任务更新）。本文件为 `docs/design-docs/skydive-realtime/` 下现有需求（方向文档、`01`–`10` 长期设计、`12-mvp.md` 与 `13-protocol-v0.1.md`）提供统一优先级视图，并纳入 2026-12-19 提出的四项新需求（MR-1～MR-4）。
>
> 本文件**不改写**已冻结的 `12-mvp.md` 范围与 `13-protocol-v0.1.md` 协议；新增需求属于后续迭代，涉及框架设计的新增需求（Major）必须先完成框架/协议/安全设计与测试向量，再进入实现。在未实现前，相关能力仍必须按现有约定报告为 `unavailable`/`degraded`，不得伪报。
>
> 2026-12-20 需求整理：下一阶段**初步代码设计**输入已整理至 [`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)；MVP 代码基线锚定 commit `fe59642` / tag `skydive-mvp-2026-12-20`。本文件继续作为优先级主表，`15` 作为设计输入基线；若与冻结的 `12`/`13` 冲突，以冻结范围/协议为准。
>
> 2026-12-20 追加：批量键盘/鼠标动作需求草案见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)；其中用户明确要求的组合键（modifier chord）支持因改变实时输入/安全架构，按 **Major（架构变更）** 记录为 M-6（§2.6、§5.9），当前未实现、能力保持 `unavailable`。
>
> 2026-12-20 追加：用户要求允许 LLM 通过真实鼠标 UI 操作打开未运行程序/窗口（而非 `launch_app`/tool call），因需桌面/任务栏/开始菜单观察、系统级指针控制与多窗口发现/重绑等实时观察/输入/安全架构变更，按 **Major（架构变更）** 记录为 M-7（§5.10、[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)），当前未实现、能力保持 `unavailable`。
>
> 2026-12-20 追加：用户要求支持显示器捕捉并忽略本程序自带 overlay 显示，按 **H-8 / High** 记录（§5.11、[`18-display-capture-requirements.md`](18-display-capture-requirements.md)）——复用既有主屏 WGC 采集与 overlay 排除机制，属现有媒体/观察路径扩展而非架构变更；当前模型可见显示器帧未实现（`images.pull` 仍 0 帧，能力保持 `unavailable`）。多显示器/指定窗口/桌面范围扩展仍为 L-2/Low。
>
> 2026-12-20 追加：用户要求在 overlay 上实时显示大模型当前状态，至少包含精确标签“等待FT”“思考中（支持时可选思维缩略）”“设计动作中”，按 **H-9 / High** 记录（§5.12、[`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md)）——在既有 agent 状态事件/Electron 状态卡与 overlay 基础上做 additive 扩展，不改变核心架构；当前细分阶段事件/overlay 实时展示/思维缩略尚未实现。
>
> 2026-12-20 追加：用户要求让 overlay 支持 LLM 与用户沟通（模型在 overlay 输出短消息与简单图形指示/交流，用户回复/快捷回复送达 agent），按 **H-10 / High（不改变核心架构）** 记录（§5.13、[`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md)）——基于既有 `internal/overlay` 文档/ops/标注/光标模型、Electron main 受信任 overlay/状态卡与 `agentbackend` 事件/输入队列做 additive 扩展；当前 LLM overlay 消息/图形/双向回复尚未实现、无真实设备验证。
>
> **2026-12-20 实现与真实验证进展（覆盖上文早期“未实现”表述）**：已完成 High+/Major 纵向切片并真实验证——M-6 组合键（专用 `Send-KeyChord`/`SendInput`、能力 `actions.keyboard.chords`、风险确认）、M-7 桌面观察/`desktopPoint` 点击切片（observe `scope`、桌面快照、有界窗口发现，桌面鼠标默认 available + `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` kill switch）、H-1 helper 实际缩放/限帧与 `media.configure` 生效、H-5 `runtime diagnostics [--json]`、M-5/H-8 native helper WIC JPEG `image_tap` + `images.pull` 有界 base64 直传（真实 `real-model-image` passed）、H-9/H-10 阶段事件与 Electron `llm-status-overlay`/`llm-message-overlay`/回复面板（真实 `real-overlay` passed）。**追加**：H-1 已接通 helper 只读 `MediaStatus`/`media.feedback` 实时刷新，streaming probe 报告 `measuredFps=7`/`imageTapEncoded=7`/`imageTapDropped=29`（post-configure 快照 `measuredFps` 恰为 0，不宣称 configure 后 FPS 非零）；H-6 新增手动 `workflow_dispatch` 自托管交互桌面 E2E workflow 骨架（`.github/workflows/windows-interactive-e2e.yml`，静态检查但**尚未在 GitHub/自托管 runner 执行**）。各能力当前状态、真实验证与限制见上表行、§5.14 与 [`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)；剩余限制（M-7 完整开窗流程/hover/drag 未验证或未实现、H-8 chunked resource 未接线、交互式 CI 实际运行未验证等）仍须诚实上报。
>
> **2026-12-20 追加（overlay 呈现修复与回复/排除 E2E）**：修复 Electron `waitForWebContentsLoad`（`isLoading() || !getURL()` 均等待加载完成后再 `showInactive()`，避免回复/状态/消息窗口加载竞态保持隐藏）；新增持久 E2E `overlay-reply.mjs`（真实回复面板 CDP 点击 ack/文本/stop/ignore → `notifications/user_reply`，连续 3 次通过）与 `overlay-exclusion.mjs` + `compare-jpeg-region.ps1`（真实 WGC image-tap 下 H-9 状态 overlay 与 H-10 消息 overlay 区域像素零变化，底层 fixture 保持明亮）。H-8/H-9/H-10 仅按实测范围声明；全自有 overlay 矩阵（状态卡/回复面板/agent 光标/标注/停止）仍未全部像素采样，`overlay_exclusion_unverified` 保守保留；host 真实模型回复打断路由仍未单独 E2E。详见 [`20261220-0750-skydive-overlay-reply-exclusion-e2e.md`](../../histories/2026-12/20261220-0750-skydive-overlay-reply-exclusion-e2e.md)。
>
> **2026-12-20 追加（M-7 窗口发现/重绑 E2E 与桌面图标预算/双击修复）**：`runtime.ps1` 桌面 shell 观察预算 `DesktopMaxElements` 120→256 并新增 `DesktopMaxIconElements=160`（desktop root 获 `min(160,max(8,maxElements-64))` 元素，实机 observe 现返回 139 元素且含 index 105 的桌面快捷方式）；修复桌面多击序列在两次点击间重复昂贵 `Get-DesktopHitInfo` 的问题（初始命中校验后多击间隔 50ms，WPF 实测 `doubleClicks=1`/`verifyClicks=0`）；WPF fixture 新增 `-ChildTitle`、`openWindowButton`、`openClicks`/`doubleClicks` 与 `PreviewMouseDoubleClick`（距既有按钮之后追加以保持旧 index，`actions-text` 仍通过）；新增 `scripts/tests/skydive/desktop-window.mjs` 真实验证 `desktopPoint` 双击与点击已观察按钮 → `window_found`/`newWindow=true`/`boundWindowId` → `observe scope:auto` 以 `binding.source=desktop_discovery` 重绑（证据 `desktop-window-2026-12-19T23-12-31-612Z`）。**仍未验证/未实现**：该机桌面图标被隐藏（`HideIcons=1`）、任务栏自动隐藏且被全屏 Edge 覆盖、开始菜单受 cloaked/Start11 影响，经桌面图标/开始菜单/任务栏/UWP 打开未运行程序的完整 LLM 开窗流程仍缺真实环境验证；hover/drag 未实现。详见 [`20261220-0715-skydive-m7-window-discovery-e2e.md`](../../histories/2026-12/20261220-0715-skydive-m7-window-discovery-e2e.md)。

> **设计北极星 / 目标层次（2026-12-20 强调）**：本项目的基本设计目标是让 **LLM 像真人一样操作电脑**——真实键盘输入（打字、按键序列、组合键）、移动/使用鼠标（移动、点击、拖拽、悬停）操纵真实桌面/窗口 UI（含通过桌面 UI 打开程序/窗口、观察显示器画面），在用户授权与既有安全/确认边界内进行。当前窗口/元素解析 + UIA 观察策略快速可靠，应保留并优化，但只是实现该目标的**加速器与子集**，不是产品边界或最终目标；不得因 UIA/窗口解析缺失而排除合法真人式 UI 操作。**M-6 组合键、M-7 桌面鼠标开窗、H-8 显示器捕捉（忽略自有 overlay）与批量动作（16）都是朝该目标推进的步骤，不是孤立附加功能**；所有真人式输入仍须显式能力协商、受保护目标确认/UIPI/用户接管、诚实 `unavailable`，当前实时构建已完成 M-6 组合键、M-7 桌面观察/点击切片、M-5/H-8 Image Tap 直传帧与 H-9/H-10 overlay 等纵向切片（详见 §5.14）；窗口解析仍是主路径与子集加速器，窗口策略不废弃，M-7 完整桌面开窗流程、chunked resource 与自有 overlay 像素排除等限制保持诚实记录。

## 1. 优先级定义

| 档位 | 含义 | 处理规则 |
| --- | --- | --- |
| **Major** | 必须优先做，涉及框架、协议、数据模型或跨模块边界的系统级设计 | 先收敛 ADR、协议/接口、安全与测试向量；未定案前不得用局部补丁绕过或静默改变已冻结 v0.1；实现可复用既有符合边界的 MVP 代码 |
| **High** | 下一可用迭代必须完成；缺失会直接造成成本、可用性、安全或验收缺口 | 在 Major 边界确定后优先实现并验收；与 Major 冲突时回到 Major 设计 |
| **Medium** | 产品完整性与体验所需，可在核心链路稳定后实现 | 不阻塞核心媒体/动作/安全链路，但应保留接口与状态模型位置 |
| **Low** | 后续扩展或可选能力 | 不进入近期验收；保持能力诚实上报 |
| **非目标（不做）** | 当前产品边界外事项 | 不作为 backlog；若业务变更需先修改本文件与方向文档 |

判定原则：**框架设计级/跨模块契约 > 成本与安全可用性 > 产品完整度 > 长尾扩展**；旧路径零回归是跨切面硬约束（按 Major 级约束执行）。优先级排序服务于设计北极星——真人式键鼠操作是目标，窗口/元素解析是子集与加速器；不能因某个真人式能力不在当前窗口解析覆盖内而降级或排除其需求（但实现仍受安全/确认/能力诚实与分阶段约束）。

## 2. 现有需求各部分优先级

| 编号 | 需求域 | 范围摘要 | 优先级 | 当前状态（2026-12-20；静态实现、审查修复与真实设备 E2E 进展见单元格与 §5.1–§5.5） | 主要文档 |
| --- | --- | --- | --- | --- | --- |
| M-1 | Session Core、协议与版本协商 | 单一执行器/状态机/revision/epoch、可协商 profile、错误码与幂等 | **Major** | v0.1 已实现并有 Go/Node 共用向量；扩展新能力需新版本/协商，不修改 v0.1 | `01`、`09`、`13` |
| M-2 | 媒体平面与传输架构 | WGC/DXGI 采集、编码、视频轨、帧元数据、无默认落盘、采集与执行/呈现独立调度 | **Major** | 主屏 WGC + MF 软件 H.264 + Pion/WebRTC + Electron <video> 已实测；S1 按用户决定豁免（RTC 仅本机 loopback 设计）；S2 原生对话框/指示窗像素排除、动作投递、5min 连续播放（16985 帧/56.62fps/maxGap 91.7ms）、慢 UIA、grant-reuse 与清理/无落盘均实测通过；硬件 H.264 MFT 仍 degraded | `02`、`08`、`12` |
| M-3 | 动作调度与结果语义 | 单 stream 解析、队列/抢占/取消边界、`status`/`delivery`、不自动重放、坐标换算一次 | **Major** | MVP 实现 + Go 单测/共享向量 + 真实 WPF 点击已验证；真实 GUI 取消/陈旧目标场景待补 | `03`、`13` |
| M-4 | 安全与信任边界 | 本地 pipe-only 授权/确认、`protectedTargets`、一次性挑战与 digest、实时模式禁用 global 输入、Electron 隔离 | **Major** | MVP 已实现；采集授权 allow/deny、受保护目标 allow、原生确认对话框暂停采集像素排除与指示窗预显示/排除（e2e-s2fix4/5min/grant-reuse）、2026-12-20 真实 E2E 受保护目标 deny/close/stale-target/timeout 均通过（timeout 首次异常提前允许未复现，保留记录）；真实模型 E2E（DeepSeek V4.1 Flash）经采集授权与受保护目标原生确认（allow）后点击成功 | `06`、`12`、`13` |
| M-5 | 图片优先感知与图像上下文（**新增 MR-3**） | 不依赖 WebRTC/视频输入的图片帧管线、受限图像缓冲、turn-gated 投递与抢占 | **Major** | 2026-12-20 实现：native helper WIC JPEG `image_tap`（WGC 主屏 BGRA→有界 JPEG，FrameTypeImage 媒体管道直传，`media.images.tap` 能力/`direct_base64_frames`）；runtime `ImageBuffer`/limiter 与 `images.pull` 64KiB 内有界 base64 直传（必要时确定性重编码/缩放并标 `image_reencoded_for_control_budget`），移除过期 `image_tap_not_wired`；真实 `real-model-image-20261220-054421` passed（`imagesRequested=2/imagesReceived=2`、受保护确认 allow 后点击 delivered、turn 18.97s）；media-probe latest JPEG 1280x800 quality10 45,550 字节。限制：专用 chunked resource 传输未接线（`chunked_resource_not_wired`），自有 overlay 在真实 WGC image tap 帧中的像素排除未验证（`overlay_exclusion_unverified`）；v0.1 不变 | 本文件 §3.3、§5.14、`01`、`02`、`09` |
| M-6 | 组合键（modifier chord）输入支持（**2026-12-20 用户要求；Major（架构变更）**） | 实时支持 `ctrl`/`shift`/`alt`/`win` 组合键（如 `ctrl+alt+e`），可独立或作为批量步骤；硬件级注入（`SendInput`/等效）+ 目标/前台/UIPI 校验、修饰键释放保证、风险分类/确认、held input 集成与 additive 能力协商 | **Major（架构变更）** | 2026-12-20 实现：`rtcore` 严格 chord 解析/校验；`runtime.ps1` 专用 `Send-KeyChord`（`SendInput`、前台/可见/响应/完整性/UIPI 检查、`finally` 修饰键逆序释放、`MapVirtualKey` 扫描码修复），不开放通用 `global`；`runtimecmd` 风险分类/确认与能力 `actions.keyboard.chords`；真实 runtime chord action delivered，直接 PS fixture 记录 `Ctrl+A`/`Ctrl+Shift+E` delivered（`MapVirtualKey` 修复后）。限制：`Ctrl+Alt+E` 未被 WPF PreviewKeyDown fixture 观察到（疑似 AltGr/系统键语义），API 支持但受全局热键限制；后台进程下前台自动化不稳定；`method:"global"` 仍拒绝/`globalInput=unavailable`；批量组合键未做真实端到端验证 | 本文件 §5.9、`16` §2.6、`04`、`06` |
| M-7 | 桌面鼠标开窗（LLM 用鼠标打开程序/窗口）（**2026-12-20 用户要求；Major（架构变更）**） | 桌面级/窗口集合观察（桌面、任务栏、开始菜单、顶层/新窗口）+ 系统级鼠标移动/点击/hover/drag + 点击后发现/重绑新窗口并处理启动延迟/模态；不提供 `launch_app`/shell；独立能力、显式 opt-in、安全确认/UIPI/前台命中/接管清理 | **Major（架构变更）** | 2026-12-20 部分实现（v0.2 additive 切片）：observe `scope:"window"|"desktop"|"auto"` 桌面快照（virtualScreen、窗口、任务栏/开始菜单/桌面 shell、桌面图标、元素、64KiB 裁剪）；`desktopPoint`/`desktopElement` 点击经 PowerShell 桌面预检 + `SendInput`（命中/前台/完整性/UIPI/安全桌面拒绝、受保护目标确认、有界窗口发现/重绑）；provider schema/提示、能力 `desktop`/`observe.scopes`、kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0`（默认 available，与草案 17 默认关闭不同，待评审）。真实 probe：desktop observe scope=desktop、virtualScreen 5120x1600、26 窗口/79 元素、fixture 前台；desktopPoint click delivered ok（windowDiscovery `no_window`，`waitForWindowMs=0`）。限制：完整 LLM 开始菜单/任务栏/UWP 开窗流程未端到端验证；hover/drag 未实现（`desktop_mouse_drag_hover_unavailable`）；`method:"global"` 仍拒绝/`globalInput=unavailable` | 本文件 §5.10、`17`、`04`、`06` |
| X-1 | 旧路径零回归（跨切面硬约束） | 旧 `mcp`/`call`/`snapshot`/`doctor`/REPL/CLI 默认行为与输出不变；兼容模式无 helper/采集/端口副作用 | **Major（约束）** | Go 全量测试、legacy MCP golden 子集、共享向量与 Node 基线 63/63（含状态卡 6 项）通过；5 条 legacy `tools/call` 纯错误/边界 golden 与 `runtime status` 实时摘要 sidecar 已落地，2026-12-20 真实 `runtime serve/status/stop` 与 E2E cleanup 复验通过；v0.2 `observe.text` 为加法扩展且测试断言 v0.1 无 text/原始 name/value | `01`、`09`、`12` |
| H-1 | 成本控制（**新增 MR-2**） | 手动下采样比例（50% 宽高各一半）+ 最大 FPS，覆盖采集与投递并上报有效值 | **High** | 2026-12-20 实现：native helper `convert`/`media_session` 实际应用 `scalePercent`/`maxFps`/`bufferMinFps`、实时 `capture.configure`/反馈（measured FPS/skipped counters）；`helperipc` options 校验/`CaptureConfigure`；runtime v0.2 `media.start`/`media.configure` 下发 helper（缩放变化重启采集），`requested`/`effective`/`actual` 如实上报/degraded；synthetic tests 142 checks passed。真实 probe：`media.configure {scalePercent:50,maxFps:5,bufferMinFps:2}` 返回 `appliedToCapture=true`、actual 1280x800、maxFps=5、limitations `[]`，`media.state` requested/actual 1280x800 fps5。**追加**：`helperipc.Helper.MediaStatus` 只读 `media.feedback` + runtime `handleMediaState` streaming 时 500ms 超时刷新缓存 `actual`/`droppedFrames`；probe `media-probe-1797720037962` streaming `media.state` 报告实时 `measuredFps=7`、`imageTapEncoded=7`、`imageTapDropped=29`，configure 后 `images.pull` 返回 JPEG 1280x800（39,470 字节，quality15 重编码，limitations `chunked_resource_not_wired`/`overlay_exclusion_unverified`/`image_reencoded_for_control_budget`）；该 post-configure 快照 `measuredFps` 恰为 0，不宣称 configure 后 FPS 非零。`go test ./internal/helperipc ./internal/runtimecmd` + `go build` 通过；v0.1 无选项不变 | 本文件 §3.2、§5.14、`01`、`02` |
| H-2 | 真实媒体验收与性能基线 | S1 抓包/候选策略冻结、S2 链路、连续 5 分钟稳定性、慢 UIA 持续出帧、无落盘、Job Object、基线 JSON | **High** | S1 按用户决定豁免（RTC loopback-only）；S2 像素排除/动作投递/慢 UIA（3.5s 阻塞 197 帧/49.25fps/maxGap 33.4ms）/grant-reuse/5min（16985 帧/56.62fps/maxGap 91.7ms/0 gaps>100ms）/无落盘与清理通过；QPC 短场景 `e2e-metrics-smoke2` 已实测（signal 672ms、首帧 3741.5ms、capture→encode→Go receive p50 13.783ms/p95 18.325ms、parse→dispatch 0.489ms n=1）；2026-12-20 真实 E2E：Job Object 单 PID 强杀 runtime 后 helper 859ms 自行退出，e2e 12s rVFC 602 帧/50.17fps；硬件 MFT 仍 degraded，交互式 CI/真实模型测试待后续 | `10`、`12`、`spikes` |
| H-3 | 观察与流式动作真实链路 | `observe`、快照身份/几何失效、UIA 读回、Unicode 流、背压/幂等、powerShell 实时分支 | **High** | MVP 代码 + 单测/向量 + 真实 Electron/WPF observe/click 已通过；2026-12-20 真实 E2E：`set_value`/`type_text` 在 WPF `editTarget` 上均 `ok/delivered` 且 fixture 文本/状态精确匹配、无点击副作用；真实取消/其他陈旧场景待补 | `03`、`12` |
| H-4 | 原生确认/采集授权与失败路径 | Electron main 原生对话框、ui pipe 决策、拒绝/超时/关闭/丢焦点、像素排除方案 | **High** | 采集授权 allow/deny、受保护目标 allow、原生确认对话框暂停采集像素排除、指示窗预显示/排除与 grant-reuse 无二次授权均已实测（e2e-s2fix4/5min/grant-reuse）；2026-12-20 真实 E2E：deny/close/stale-target/timeout 全部通过（held timeout 约 60s 返回 `safety/consent_stale`，暂停期间无新 rVFC 帧，恢复后继续出帧，无点击副作用；首次 timeout 异常提前允许未复现，保留记录） | `06`、`12` |
| H-5 | 能力诚实、诊断与可观测性 | `capabilities --json`、真实探测、结构化错误、指标/日志/性能基线、未实现项 `unavailable` | **High** | 2026-12-20 实现/补齐：`runtime diagnostics [--json]` 确定性脱敏 schema `ocu.runtime.diagnostics.v1`（version/build/protocol/platform/runtime/status/capabilities/limitations/flags/warnings/recentErrors；不含密钥/token/路径/prompt/图片/日志原文），真实 CLI（未运行）输出合法且 `runtime.running=false`，live helper handshake/recent-error ring 不可用原因如实输出；此前能力/limitations、结构化日志、`runtime.state` QPC 指标、`runtime status` sidecar、真实模型 SSE `headersMs`/`ttftMs`/`firstContentMs`/`totalMs`/动作/确认/turn 延迟指标与只读设置页验证均保留 | 本文件 §5.14、`07`、`09` |
| H-6 | 测试基线与自动化 | Go/Node 共享向量、legacy golden、fixtures、真实 E2E 脚本、CI 分层 | **High** | 共享向量、legacy golden 子集、Node 基线 63/63（含状态卡 6 项）、`scripts/tests/skydive` E2E 套件与 5min 实测已完成；2026-12-20 真实设备执行 `e2e`/`grant-reuse`/`slow-uia`/`actions-text`/`protected-negative`（4 模式）/`job-object-kill` 全部 exit 0，新增 5 条 legacy `tools/call` 纯错误/边界 golden 与真实模型脚本 `real-model.mjs`（DeepSeek V4.1 Flash 经 OpenCode Go 连续 4 次 PASS，1 次早期模型动作被拒异常记录，见 §5.4）；2026-12-20 增加流式 SSE/TTFT 与动作/确认延迟指标并在真实只读设置页任务验证（§5.5）；**追加**：新增 `.github/workflows/windows-interactive-e2e.yml` 手动 `workflow_dispatch` 自托管 runner（`[self-hosted, windows, interactive-desktop]`）骨架，构建 native helper/runtime/host/Electron 并依次运行 e2e/actions-text/protected-negative 4 模式/real-model（`OCU_MODEL_API_KEY` secret 注入 env，为空失败），上传证据 artifact；LF/无 tab 静态检查通过，**尚未在 GitHub/自托管 runner 或本地实际执行**，实际交互式 CI 运行仍待专用解锁桌面 runner | `10`、`14` |
| H-7 | Electron 参考宿主与最小 CLI | 隔离壳、pipe 客户端、`<video>`、`runtime serve/status/stop`、`capabilities` | **High** | 参考宿主已实现并真实 E2E；`runtime status` 实时会话摘要（owner-only `status.json` sidecar）于 2026-12-20 真实 `serve/status/stop` 复验通过；capture/actions/负向/Job Object 场景均实测；新增 `OCU_ELECTRON_UI_ONLY=1` 仅 UI 管道模式供外部 controller host（真实模型测试）使用 | `09`、`12` |
| H-8 | 显示器捕捉与自有 overlay 排除（**2026-12-20 用户要求；High**） | 主显示器帧作为模型视觉上下文（复用现有 WGC 主屏采集与图片/观察路径），Skydive 自有 overlay（指示器/状态卡/agent 光标/标注/停止浮层/连接 toast/自有对话框）不得入镜；采集授权/指示器/受保护目标策略不变；有界帧元数据/缩放/限帧/缓冲/坐标映射与真实 WGC 像素排除验证 | **High** | 2026-12-20 部分实现：native helper WIC JPEG `image_tap` 从 WGC 主屏输出有界 JPEG，经独立 image 管道帧直传；runtime `images.pull` 提供有界 base64 帧（64KiB 窗口内确定性重编码/缩放回退），能力 `media.images.tap`/`transport: direct_base64_frames`/`chunkedResourceSupported:false`，真实 `real-model-image-20261220-054421` passed（`imagesReceived=2`、受保护点击 delivered）；`images.pull` 不再 0 帧。**限制**：专用 chunked resource 传输未接线（`chunked_resource_not_wired`）；自有 overlay 在真实 WGC image tap 帧中的像素排除仍未验证（`overlay_exclusion_unverified`，依赖 Electron `setContentProtection`/显示亲和性，未做 fail-closed 像素证明）；多显示器/窗口/桌面范围扩展仍为 L-2/Low | 本文件 §5.11、§5.14、`18`、`02`、`05`、`06` |
| H-9 | LLM 状态 overlay（**2026-12-20 用户要求；High**） | Overlay 实时显示模型状态：必需精确标签“等待FT”（请求已发、等待首 token/TTFT）、“思考中”（推理/内容流；providers 支持且允许时可选显示脱敏截断的“思维缩略”，禁用/不支持时仅显示“思考中”不得伪造）、“设计动作中”（tool-call/动作规划构造到派发前）；可选补充执行动作中/等待确认/完成/出错等；受信任 backend/main 状态事件、合并限频无闪烁、非阻塞/非抢焦点/点击穿透、不入镜（H-8）、不泄漏敏感信息；additive 协议/能力协商，v0.1/legacy 冻结 | **High** | 2026-12-20 实现：`agentbackend` 细分阶段事件 `waiting_ft`/`thinking`/`designing_action` + 可选 sanitized/capped thinking summary（仅真实 `reasoning_content`），`ProviderRequest.OnPhase`；`agentopenai` SSE 阶段回调；状态 schema v2 additive llm 字段；runtime v0.2 RPC `overlay.status`；Electron 独立非焦点/点击穿透/内容保护 `llm-status-overlay`（精确标签“等待FT”“思考中”“设计动作中”）；能力 `overlay.statusPhases`。真实 `real-overlay-20261220-054924` passed（CDP 捕获状态 overlay 文本切换与消息 overlay 回复面板控件，host ok/done，2 provider steps，`imagesReceived=1`，turn 15.66s）。限制：自有 overlay 在真实 WGC image tap 像素排除未验证；真实用户点击回复端到端未测试；畸形 `show_overlay` 参数 robustness 测试缺口 | 本文件 §5.12、§5.14、`19`、`05`、`07` |
| H-10 | LLM-用户 overlay 沟通（**2026-12-20 用户要求；High**） | Overlay 显示 LLM 短消息文本与简单图形（arrow/rect/circle/line/highlight/label/pointer/可选步骤列表），锚定最新观察元素/window/screen 坐标用于指示或交流；用户可在显式安全面板回复文本/有界快捷回复作为认证用户输入送达 agent（与原生确认/授权不同通道，不得绕过）；additive 模型契约、严格上限/校验、安全矢量渲染/转义、非焦点点击穿透、TTL/turn 清理、自有 overlay 排除（H-8）、会话本地不落盘/不泄漏敏感信息、验收含真实任务/用户回复/XSS/无焦点窃取/不入镜 | **High** | 2026-12-20 实现：provider `show_overlay` 工具（短消息+简单图形严格 schema/上限），runtime v0.2 `overlay.show`/`ui.overlayReply` RPC，Electron `llm-message-overlay` + `llm-message-reply` 显式安全回复面板（快捷回复 ack/ignore/stop/clarify + 文本），host 回复路由 backend `SubmitInput`/`Cancel`；自有 overlay 内容保护 fail-closed；能力 `overlay`（`message`/`graphics`/`userReply`/`maxTextRunes=500`/`maxGraphics=8`/`maxMessagesPerTurn=8`/`maxTtlMs=60000`）。真实 `real-overlay-20261220-054924` passed：消息 overlay 显示 `H-10 overlay OK` 与 target/box 标签、回复面板控件可见，host ok/done。限制：真实用户点击回复端到端未测试；元素锚点用中心点 fallback；一次无关 chord 测试中模型畸形 `show_overlay` 参数导致 `provider_error`（健壮性测试缺口）；`internal/overlay` 仍为静态领域（Win32 helper 渲染/helper IPC 未接，当前由 Electron 参考宿主 overlay 实现） | 本文件 §5.13、§5.14、`20`、`05`、`06`、`07` |
| MD-1 | 最小 Agent 后端（**新增 MR-1**） | 产品自带、可替换模型提供方的本地最小 agent loop，仍支持外部 agent | **Medium** | 2026-12-20 真实模型 E2E 通过：`internal/agentopenai`（OpenAI-compatible Chat Completions tools）、`internal/runtimeadapters` 的 Windows named-pipe `ControlTransport` 与 `AgentRuntimeAdapter`、`cmd/skydive-agent-host` 与 `real-model.mjs`；DeepSeek V4.1 Flash（`deepseek-v4.1-flash`，OpenCode Go）完成 observe→click（受保护目标原生确认 allow）→delivered→finish，连续 4 次 PASS（1 次早期模型动作被拒异常已记录）；`images.pull` 返回 0 帧时回退 UIA 元素完成；新增真实 SSE 流式、TTFT/观察/图片拉取/动作/确认延迟指标，并在真实只读 Windows 设置页任务上完成三项信息读取（§5.5）；真实取消/抢占与原生图片路径待补 | 本文件 §3.1、§5.4、§5.5、`09` |
| MD-2 | 状态卡片（**新增 MR-4**） | 展示程序/runtime 与 LLM/agent 状态的小卡片 | **Medium** | 2026-12-20 静态：Electron 状态卡片主进程可信快照、渲染端窄 telemetry、排除门控/失败关闭、Node 测试；真实 WGC 像素采样未测 | 本文件 §3.4、`05`、`07` |
| MD-3 | 覆盖层、标注与 agent 光标 | 透明无焦点覆盖层、窗口锚定、光标运动、标注模型 | **Medium** | 2026-12-20 静态：`internal/overlay` 文档/ops/锚点/光标领域包与单测；Win32 渲染/helper IPC 未接 | `05` |
| MD-4 | 物理输入接管、held input 与停止热键 | Raw Input 分类、用户接管、双重 Esc/停止热键/浮层、释放守护 | **Medium** | 2026-12-20 静态：`internal/input` registry/controller/classifier/hotkey 领域包与单测；真实 hook/helper 未接 | `04`、`06` |
| MD-5 | 本地状态、恢复与任务资源 | SQLite journal/checkpoint/resources、配置与诊断 | **Medium** | 2026-12-20 静态：`internal/localstate` 文件后端、恢复/隔离/资源/配置/脱敏与 `runtimeadapters.LocalStateRecorder`；未采用 SQLite 驱动、未接真实 runtime 持久化 | `07` |
| MD-6 | 打包、安装器与供应链 | 签名、安装/升级/卸载、x64/arm64、SBOM/provenance | **Medium** | 2026-12-20 静态：确定性 SBOM/provenance、MSIX 清单/脚本（未签名/占位资源）与静态 CI；真实签名/安装/arm64 运行时未做 | `10` |
| L-1 | 音频轨（可选） | WASAPI/系统音频采集与编码，可选音频轨 | **Low** | 未实现；MVP 不做 | `02`、`10` |
| L-2 | 多显示器/指定窗口/桌面范围扩展 | 扩展采集 scope、混合 DPI/HDR 支持 | **Low** | 未实现；MVP 仅 primaryMonitor | `01`、`02`、`12` |
| L-3 | 高级编码与自适应码率 | HEVC/AV1、HDR、动态 ABR、编码器热切换 | **Low** | 未实现；MVP 固定 H.264 软件编码且硬编 degraded | `02` |
| L-4 | 跨平台实时运行时 | macOS/Linux 的实时模式与客户端 | **Low** | 仅长期方向；当前 P0 为 Windows | 方向文档、`10` |
| L-5 | 多会话/恢复/重连与扩展工具生态 | 长连接重连、多 session、事件/blobs 扩展、回放库 | **Low** | 当前明确不做；若修改需先修订范围 | `01`、`12` |

### 非目标（明确不做）

- 不实现模型训练、模型推理托管、模型权重分发、chunked prefill、TTS/ASR、账号/计费/云同步、Remote Desktop、录制库。
- 不实现模型级实时安全监控；保持确定性本地规则 + 人工确认 + 可插拔宿主策略。
- 不复制私有事件/动作协议；新能力必须版本化、可协商、可测试。
- 不接受模型/renderer 自报批准、伪造 `consentId`/token，或任何绕过 `ui` 管道与运行时安全门的捷径。
- 不以压缩/下采样为由降低目标身份核对、确认挑战、采集授权或指示器要求。

## 3. 新增需求详述

### 3.1 MR-1 最小 Agent 后端（Medium）

**目标**：产品自带一个最终最小可用的本地 agent 后端（不是仅支持外部宿主/模型），能独立完成一次受控任务；同时保持原有“外部 agent/host 可接入”定位不丢失。模型推理本身仍属于所配置的模型提供方或本地模型进程，本仓库不训练或托管模型权重。

**边界与接口要求**：

- Agent 后端位于受信任本地侧（不在 Electron renderer，不接触未经授权的 pipe/token）；通过运行时公开接口使用 `observe`、图片/视频上下文、动作流与安全确认，**不直接调用 PowerShell/helper/OS 输入**。
- 定义最小 `AgentBackend` 契约（后续语言/进程形态可调整）：用户输入与取消入口、模型提供方配置（本地/远端）、按步骤请求视觉上下文、提交结构化动作、订阅运行时会话/确认/错误事件、上报状态与用量、退出清理。
- 默认优先走图片上下文（MR-3）：模型不支持原生视频时，用受限图片帧而不是要求视频轨；支持原生视频的模型可作为可选适配。
- 强制遵守成本控制（`scalePercent`、`maxFps`、图像缓冲上限）、取消/抢占语义（用户新输入可中断/排队）、写动作不自动重放、受保护目标必须等待真实 UI 确认、采集授权拒绝/超时不得自行重试绕过。
- 凭据只在本地配置/环境读取，不写入日志、状态卡片、renderer 或错误消息。
- 最小模型工具循环：观察/请求图片 → 产出动作或结束 → 观察结果/错误 → 继续或结束；不生成任意直接输入。

**验收口径**：在真实 runtime + fixture 上，用可脚本化的模型适配器完成“用户请求→观察/请求图片→点击安全 fixture→确认结果→结束”的全流程；用户取消/新请求接管可停止当前 turn；需要确认时暂停等待且绝不自动批准；配置缺失/模型失败时诚实报错；日志不含密钥/正文。

### 3.2 MR-2 成本控制：手动采样率与最大 FPS（High）

**现状核对**：长期 `01` 的 `media.start` options 与 `02` 的 `fpsMax`/`maxLongEdge` 只是部分概念，MVP v0.1 冻结为闭合参数；当前没有用户可手动设置的采样百分比、产品级最大 FPS 限制与成本上报。因此本需求**作为新增强制需求**纳入后续协议版本/能力扩展，不修改 v0.1 语义。

**要求**：

1. **手动画面采样率/缩放比例** `scalePercent`：整数，建议范围 10–100（步进 5，默认 100 保持兼容）；按**线性宽高比例**下采样，例如 50% 表示宽高各为原来的 50%（1920×1200 → 960×600，像素数 25%），保持宽高比，奇数取整规则固定并写入协议；图像与视频路径统一适用。每帧/每次观察必须带 `sourceWidth/sourceHeight`、`scalePercent`、`imageWidth/imageHeight`，坐标换算只在边界做一次并绑定几何版本。
2. **最大 FPS** `maxFps`：整数 1–30（上限不超过采集源/硬件能力），同时在采集编码侧与投递侧节流；采用丢弃/抽取最旧帧而非排队积压，上限严格不突发；配置变更触达编码器/发送器时触发关键帧/新几何元数据；不得通过回放旧帧伪装帧率。如果编码器/平台无法达到请求值，必须如实返回实际值与 `degraded` 原因，不能伪报。
3. **配置面**：会话级手动配置（主机 UI/CLI/API），可运行期调整或在 `media.start` 指定；新增/扩展接口（如 `media.configure` 或下一协议版本字段）必须经协商并返回 `requested` 与 `actual` 生效值；`media.state`、`frame.meta`、图片元数据与 `capabilities` 暴露有效值与丢弃计数。实现细节与字段命名在 v0.2/扩展协议草案确定，不静默改动 v0.1。
4. **安全不变量不变**：采集前仍需采集授权；下采样/限帧不降低确认、像素排除、指示器、受保护目标与 UIPI 规则；暂停/停止后不产生新帧且不积压。
5. **与图片缓冲的关系**：图片缓冲抓帧速率由 `bufferMinFps` 控制且不得超过 `maxFps`；若配置冲突则拒绝（`protocol/invalid_params`/领域错误）或明确夹取并在实际值中报告，不能静默忽略。

**验收口径**：源 1920×1200、`scalePercent=50` 产出的图片元数据/尺寸为 960×600（或约定取整）；`maxFps=5` 在 10 秒窗口内交付帧率 ≤ 5（允许 1 帧起始误差）且无队列突发；`bufferMinFps > maxFps` 被拒绝或夹取并报告；`media.state`/`frame.meta` 显示实际值；动态调整后新帧生效、旧几何失效；停止/降级状态无帧输出。

### 3.3 MR-3 面向无原生视频模型的图片优先感知（Major）

**问题与目标**：大量模型不支持视频输入，不能把“模型看屏幕”绑定在 WebRTC 视频轨或 `<video>` 能力上。系统必须提供**一等图片感知路径**：从采集源提取可控分辨率/帧率的图像帧，在内存中缓冲，按模型/agent 的请求以受控节奏送入下一轮上下文，同时保留对原生视频模型的可选视频路径。

**框架设计**（不照搬参考流程，按职责边界重构）：

1. **传输解耦与 Image Tap**：图片路径不依赖 WebRTC/DataChannel 或浏览器 `<video>`。在原生 helper/媒体平面提供从同一已授权采集源（主屏 WGC 或未来 scope）生成下采样静帧的能力（建议支持 JPEG 默认、PNG 可选，质量/尺寸可配；也可在过渡期由 H.264 帧解码生成，但不应要求 WebRTC 存在）。图像帧带单调递增 `frameId`、采集单调时间、`ptsUs`、`geometryRevision`、源窗口/屏幕几何、`scalePercent`、图像尺寸与格式。
2. **有界内存图像缓冲（Visual Frame Buffer）**：每个 session 一个内存环形缓冲，捕获在等待/忙碌期间按可配置 `bufferMinFps`（≤`maxFps`，受 `scalePercent` 影响）写入；限制 `maxBufferImages` 与 `maxBufferBytes`（超限淘汰最旧帧并计数），可选最大帧龄；绝不默认落盘，session 停止/结束即清理；缓冲写入不得阻塞采集、取消或控制通道，图像字节不塞进高频 JSON-RPC/base64 通知（维持控制/媒体分离约束）。
3. **Turn-Gated 投递（不无请求推送）**：图片何时进入模型上下文由**Agent 后端/Host 的 turn 生命周期**控制；运行时只负责提供“按请求取图”的服务。模型 turn 进行中（busy/thinking/acting）时，帧只进缓冲，**不自动追加到模型上下文、不向模型推送新图**；当模型/Host 显式请求新画面或到达下一步上下文构建点时，再拉取当前最新帧或指定数量/窗口的帧并附带元数据。这样既不烧 token，也保证模型在需要时可获取最新上下文。
   - 请求策略：至少支持 `latest`（最新一帧）、`lastN`（最近 N 帧，N 受缓冲上限限制）、可选时间窗；对无变化场景可去重/合并；响应大小预算纳入现有消息上限/分块设计。
   - 运行时不保存模型对话历史；turn 上下文、图片块组装与 token 预算由 Agent 后端/Host 负责，外部 Host 经协议扩展或适配器调用同一取图接口。
4. **用户新输入抢占（可配置）**：抢占策略（如 `interrupt` 立即抢占/重开，或 `queue` 排队等待当前 turn 到安全边界；默认建议 `interrupt` 但必须可配置且写入约定）由 agent/host 层选择：
   - `interrupt`：新用户请求立即启动新 turn，以**当前上下文**为基础（使用最新快照/最新图片缓冲，不沿用过期上下文）；正在进行的模型生成被取消；正在执行的动作按既有取消边界处理（`interrupted` + `partial/unknown` 不自动重放；待确认挑战失效）；先释放任何已占用输入/取消排队项。
   - `queue`：当前 turn 在安全边界完成后再处理新用户请求；新用户输入优先级高于继续缓存帧。
   - 两种模式下缓冲都有上限并持续淘汰；会话停止/切换时丢弃旧图，防止跨 turn 泄漏旧画面。
5. **协议与版本化**：v0.1（`13-protocol-v0.1.md`）保持冻结；图片配置、取图、状态与扩展能力进入**新的协议版本/协商能力**（例如 v0.2 草案与 ADR 评审，具体 profile/能力标识在协议草案中定稿）。外部客户端不协商时保持原有视频轨能力；未实现时明确返回 `unavailable`/相应错误，不能伪装已支持。图片传输到外部 Host/模型提供方必须遵循消息预算与专用资源/分块路径（可复用/扩展未来 `ocu.blob` 设计），不得把整图高频广播到 `ocu.control`。
6. **坐标、动作与安全**：下采样图片的模型坐标必须基于同帧元数据（原始空间、缩放与窗口边界）一次性换算回可验证目标；动作仍必须基于新鲜 `observe`/快照身份和几何版本，图片坐标不得绕过目标校验。图片内容会离开本机发送给用户配置的模型提供方，属于明确的数据外发：必须在用户配置提供方/启用模型时透明呈现，绝不自动启用外部上传；采集授权、指示器与原生对话框/受保护目标像素排除必须先满足（S2 已实测修复：受保护目标确认期间 runtime 暂停 helper 采集并在决策后恢复，原生确认对话框不入镜（e2e-s2fix4 dialogInVideo=false，delta avgLuma 0.07）；采集授权前/采集开始时指示窗预显示并 setContentProtection(true)，像素采样 indicatorExcluded=true；图像外发前必须继续遵守此像素排除方案并复测，见 ADR-0008 与 20261219-2355 history）；受保护目标窗口（如密码管理器）出现在画面时的图像外发/遮罩/暂停策略需在 v0.2 安全设计 ADR 中明确，不得默认把敏感画面发送给模型。
7. **与图片缓冲相关的成本控制**：`scalePercent`、`maxFps`、`bufferMinFps`、`maxBufferImages`、`maxBufferBytes`、图像格式/质量均为可配置/可上报项；默认值需按真实测量确定（不在本需求里先固定不可变的常量）。内存上限耗尽时丢最旧帧并上报计数，不造成 OOM/无界增长。

**验收口径**：用图片专用（无原生视频）模型适配器在真实 runtime 上跑通：模型 busy 期间按 `bufferMinFps` 持续进缓冲、不收到任何未请求图片；模型显式请求时拿到最新/最近 N 帧及完整元数据；缓冲超过 `maxBufferImages`/`maxBufferBytes` 时淘汰最旧并计数；`interrupt` 模式下用户新请求立即取消当前 turn、动作按安全边界取消且不重放、新 turn 拿到当前最新画面；`queue` 模式在安全边界后切换；`scalePercent=50`/`maxFps=5` 约束生效；无磁盘写入、session 结束后缓冲清空；能力协商缺失时诚实报不可用。

### 3.4 MR-4 程序与 LLM 状态小卡片（Medium）

**目标**：一个紧凑、不打扰的状态卡片，让用户一眼看到程序/runtime 当前在做什么以及 LLM/agent 状态，而不是只能猜黑盒。

**要求**：

- **双域状态**：
  - 程序/runtime：运行状态（停止/监听/attached/streaming/capturing/paused/ended/error）；会话 phase/media/encoder、生效 `scalePercent`/`maxFps` 与实际 FPS、图片缓冲占用/上限、最近错误码；
  - LLM/agent：未配置/unavailable/idle/thinking/requesting_images/acting/awaiting_consent/paused/error，当前模型显示名（不含密钥）、turn 状态（含新用户输入抢占/排队提示）。
- **呈现**：可作为独立紧凑置顶卡片或集成到现有采集指示窗旁；无焦点/不阻塞用户操作与确认对话框，不提供任何批准/拒绝/绕过确认的控件；数据由受信任侧（Electron main/后端事件）提供，仅渲染状态标签，不读取密钥、完整 prompt、页面正文或用户凭据。
- **采集排除**：卡片自身启用内容保护/排除采集（`setContentProtection` 或等价方式），在采集开始前预创建/显示或按 S2 方案暂停/重启采集（参照 2026-12-19 指示窗 S2 实测：采集授权 allow 前预显示 + `setContentProtection(true)`），并通过视频帧像素采样验证不进入 WGC 画面；同时不得遮挡或替代原生确认/授权对话框。
- **数据与刷新**：状态用版本化、最小化的 `StatusSnapshot`（状态枚举、时间戳、非敏感计数）以低频合并事件更新（建议 ≤5Hz）；断连/错误显示明确状态而非保持“正常”；未启用 agent 后端时显示未配置而不伪造 LLM 活动。
- **验收口径**：状态切换（idle→thinking→requesting_images→acting→awaiting_consent→done/error）在卡片上 250–500ms 内正确显示；无 token/密钥/提示词/用户文本泄漏；卡片不拦截输入也不可审批；视频像素采样确认卡片不入镜。

## 4. 实施顺序与门禁

1. **当前 MVP 收尾（High，已有主线）**：S1 按用户决定豁免（RTC 仅本机 loopback 设计）；S2 原生确认对话框暂停采集像素排除、指示窗预显示/排除、动作投递、5 分钟耐久（16985 帧/56.62fps/maxGap 91.7ms）、慢 UIA、grant-reuse、无落盘/清理与性能基线 JSON 均已实测完成（见 20261220-0030 history）；QPC/渲染端延迟已埋点并在 6 秒短场景 `e2e-metrics-smoke2` 实测（signal 672ms、首帧 3741.5ms、capture→encode→Go receive p50 13.783ms/p95 18.325ms、parse→dispatch 0.489ms n=1），5 分钟 QPC 联合重跑按用户 2026-12-20 决定跳过并直接收尾；负向 GUI/set_value/type_text、Job Object 强杀、legacy `tools/call` golden 与 `runtime status` 摘要已于 2026-12-20 补齐，并在用户解除静态约束后完成真实设备 E2E 验证（§5.3；一次未复现 timeout 异常保留记录）；真实设备验收、交互式 CI、硬件 MFT（degraded）与真实模型测试保留为已知限制/后续里程碑，不宣称 §7.1 全部闭环。
2. **Major 设计门（先做）**：为 MR-3 及 MR-2 的协议字段与 cost 语义建立 ADR/协议扩展草案（新版本/可协商能力、不以兼容名义改 v0.1）、helper Image Tap 方案、内存缓冲与取图接口、turn/抢占状态机、安全与隐私（外发告知、受保护窗口图像策略、像素排除）与测试向量；评审通过前不写绕过接口的临时实现。已登记提案 [`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md) 与 [`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)（均为 `Proposed — 待设计评审/原型验证`，待评审）。（S2 已验证暂停采集规避确认框入镜、指示窗预显示+内容保护，见 20261219-2355 history）
3. **High 实现门**：MR-2 成本控制 + MR-3 Image Tap/缓冲/取图 API 在单元与 fixture 验证；随后与真实媒体链路/S2 像素排除基线联合验证（S1 豁免）。
4. **Medium 产品化**：MR-1 最小 Agent 后端接入 MR-3/MR-2；MR-4 状态卡片接入运行时与 agent 状态事件；其余 Medium 项按路线推进。
5. **Low 与可选扩展**：按资源与需求再排期；不阻塞上述主线。

## 5. 待评审/待定项

- `scalePercent` 的取整、最小/最大值与默认值；`maxFps` 上限是否固定 30 或跟随显示器刷新率。
- 图片格式与默认质量（JPEG 质量/PNG 切换）、编码在 helper（WIC/D3D）还是过渡期 Go 解码；最大单帧尺寸。
- 图像缓冲默认上限（帧数/字节/最大帧龄）及淘汰策略细节；改动配置时是否保留旧帧还是清空以保证新鲜度。
- turn 抢占默认策略（建议 `interrupt`，需确认是否按 agent 单独配置）与模型生成取消协议（模型提供方无法真正取消时的资源/计费边界）。
- 外部模型发送告知形式、受保护目标窗口的图像外发遮罩/暂停策略、图片/状态卡等新 UI 像素排除方案；原生授权/确认对话框与指示窗像素排除已验证（暂停 helper 采集 + 指示窗预显示/setContentProtection，S2 e2e-s2fix4/5min dialogInVideo=false、indicatorExcluded=true，见 20261219-2355/20261220-0030 history），grant-reuse 已验证（20261220-0000 history），后续图片路径需复测；2026-12-20 真实 E2E 已验证受保护目标 deny/close/stale-target/timeout 路径（见 §5.3），状态卡片自身显示时的 WGC 像素排除仍未测。
- 新协议版本/能力标识命名、与现有 `ocu.blob`/未来资源传输的边界；外部 Host 接入方式（MCP 工具 vs 实时扩展）。

## 5.1 2026-12-20 Medium+ 静态实现进展

> 约束：本阶段仅做**静态验证**（编译、vet、纯单元测试、Node/PowerShell 语法与静态检查），不启动真实桌面/helper/Electron、不操作 PC；协议 v0.2 运行时接入见 §5.2；用户解除静态约束后的真实设备 E2E 见 §5.3。本节保留静态阶段记录。

- **MR-3 / MR-2 核心（`internal/rtmedia`，静态完成）**：`scalePercent` 10–100/步进 5/roundEven 线性缩放校验、`maxFps` 严格间隔限帧、JPEG/PNG 编码与 `FrameMeta`、有界内存 `ImageBuffer`（latest/lastN/since、淘汰与计数）、`TurnController` `interrupt`/`queue` 与 turn-gated pull；未接真实 WGC/helper Image Tap 或协议 v0.2。
- **MR-1 最小 Agent 后端核心（`internal/agentbackend`，静态完成）**：`AgentBackend`/`ModelProvider`/`RuntimeAdapter` 契约、观察/取图/动作/确认循环、`interrupt`/`queue` 抢占、模型迟到响应丢弃、确认等待不自动批准、写动作 `unknown` 不重试、状态事件与脱敏；未接真实 runtime/模型提供方/CLI。
- **MR-4 状态卡片（`clients/electron`，静态完成）**：`status-model.mjs` 版本化快照归一化/脱敏/≤5Hz 合并，只读无焦点卡片窗口与 main/preload IPC、`setContentProtection(true)`；Node 纯逻辑与语法测试通过，像素排除未在真实设备验证，agent 状态默认 `unconfigured`。
- **MD-3 覆盖层/标注/光标（`internal/overlay`，静态完成）**：文档/ops 事务与 revision/幂等、窗口锚点与坐标换算、有界 cursor 状态机；未接 Win32 渲染/helper IPC。
- **MD-4 输入接管/held-input（`internal/input`，静态完成）**：held-input registry/lease/TTL/逆序释放、takeover/stop/resume 状态机（resume 增 epoch 且不自动重放）、输入分类与热键冲突语义；未接真实钩子/helper。
- **MD-5 本地状态/恢复/资源（`internal/localstate`，静态完成）**：stdlib 文件后端（非 SQLite）、校验和原子快照 + NDJSON journal、崩溃恢复语义（执行中 `interrupted/unknown` 不重放）、隔离恢复、保留策略、严格配置与诊断脱敏；未接 runtime 持久化。
- **MD-6 打包/供应链（静态完成）**：确定性 CycloneDX SBOM/provenance 生成、MSIX 清单/占位资源与 `-ValidateOnly` 构建脚本、静态 CI 工作流；未签名、无证书、占位资源与未内嵌 Electron 运行时。
- **H-2/H-4/H-6 静态补齐**：`scripts/tests/skydive` 新增 `actions-text.mjs`、`protected-negative.mjs`、`job-object-kill.mjs`、`window-move.ps1` 并扩展 WPF fixture/dialog driver（当轮仅语法校验；随后 2026-12-20 真实 E2E 全部通过，见 §5.3）；`runtime status` 增加 owner-only 原子 `status.json` 热快照（`activeConnectionId`/`session`/QPC 指标）并在退出清理；legacy `tools/call` golden 新增 5 条纯错误/边界样例。
- **静态验证摘要**：Go 各新包 `go test`/`go vet`、`go build ./...`、`gofmt -l internal` 通过；Node 基线 61/61（当轮；审查修复后 63/63、供应链 10/10 + 87 项，见 §5.2）、所有 test-kit `.mjs` 与 `.ps1` 语法检查、`git diff --check` 通过。执行计划见 [`../../exec-plans/active/20261220-medium-plus-implementation.md`](../../exec-plans/active/20261220-medium-plus-implementation.md)，证据见 [`../../histories/2026-12/20261220-0200-skydive-medium-plus-static-implementation.md`](../../histories/2026-12/20261220-0200-skydive-medium-plus-static-implementation.md)。

### 5.2 2026-12-20 审查修复与协议 v0.2 运行时接入（仅静态）

- 三轮只读审查发现并修复：`rtmedia` 跨 turn 清理/忙时 BeginTurn/maxFps 失效报告/IntervalUs；`agentbackend` 确认后过期定时器/Close 等待/负 Count；`localstate` PhaseRecovered 写入限制/`sk-*` 脱敏/journal 失败回滚；`overlay` 双 Esc/命令缓存失效/尾随 JSON/释放失败/关闭原因；Electron 状态卡片主进程拥有状态快照与 fail-closed 排除门控；供应链移除 argv 密码、provenance dirty/unsigned、purl、go.mod 指令检查与静态 CI 扩展；`runtimecmd` status snapshot 绑定 pipeName/version/PID 并清理过期/临时文件；protected-negative 暂停期采样与 actions-text WPF-only。
- runtime v0.2 静态接入：`experimental[Profile].specVersion` 可为 `0.1`/`0.2`（v0.1 响应与错误形状不变）；v0.2 session capabilities 增加 `extensions: rtproto.ExtensionCapabilities()`；新增受 v0.2 gating 的 `media.configure`（严格参数、`requested/effective/defaults`、冲突拒绝、逻辑配置生效但未应用到 native helper capture）与 `images.pull`（latest/lastN/since，返回 manifest/chunk 元数据、不含原始字节、明确限制）；新增 CLI `runtime capabilities` 输出可用 spec 版本、v0.1 capabilities 与 v0.2 extensions；新增 `internal/runtimeadapters` 的 Agent `RuntimeAdapter` 与 `LocalStateRecorder` 适配层。
- 静态验证：`go test ./internal/runtimecmd -count=1` ok 1.249s、`go test ./internal/runtimeadapters -count=1` ok 0.617s、`go test ./internal/rtmedia ./internal/rtproto ./internal/agentbackend ./internal/localstate ./internal/overlay ./internal/input ./internal/rtcore ./internal/helperipc` 全通过、`go build ./...` / `go vet ./...` / `gofmt -l internal` 通过、legacy `TestLegacyMCP` ok、Node 63/63、supply-chain 10/10 + 87 checks、`git diff --check` exit 0。
- 仍未验证/未接入：native helper Image Tap / H.264 decoded image tap、media.configure 实际应用到 helper capture、images.pull 专用 chunked resource 传输、真实模型提供方、OS hooks/overlay 渲染/本地状态 runtime 持久化、真实 Electron/helper/桌面 E2E 与状态卡片 WGC 像素采样；全部仍按诚实限制上报。


### 5.3 2026-12-20 真实设备 E2E 验证（解除静态约束后）

- 用户解除静态约束后，重建当前 runtime（1.1.7）并在交互式 Windows 桌面执行完整测试套件。
- `e2e.mjs --endurance-ms 12000` exit 0：WGC + `h264_sw` 1920x1200@30/5000kbps；`dialogInVideo=false`、`indicatorExcludedFromVideo=true`；受保护目标允许后点击 `ok/delivered`；12s rVFC 602 帧/50.17fps/maxGap 33.5ms；无残留进程/媒体文件，既有 npm mcp 进程未被触碰。
- `actions-text.mjs` exit 0：`set_value` → `OCU set value OK`，`type_text` → `OCU set value OK typed`，均 `ok/delivered`，fixture 文件/state 精确匹配，无点击副作用，media 保持 streaming。
- `protected-negative.mjs` 四模式（deny/close/stale-target/timeout）全部 exit 0：dialog 持有期间 capture 暂停（rVFC frames=0、mediaTimeAdvance=null；`<video>.currentTime` 随播放时钟前进约 1.2s，因此检查改用 rVFC/mediaTime）、session paused(consent_denied) 且 media streaming、释放后恢复出帧、无点击副作用；结果码为 `safety/consent_denied`（deny/close）与 `safety/consent_stale`（stale-target/timeout）。首次 timeout 尝试曾异常提前允许（约 21s）并 `ok/delivered`，两次重跑（含相同参数）均按 60s TTL 返回 `safety/consent_stale` 且无点击副作用；该单次未复现异常保留待查。
- `job-object-kill.mjs` exit 0：仅强杀 runtime PID 后 helper 859ms 经 Job Object 退出，无孤儿进程/新进程；endpoint 清理完成。
- 回归与 CLI：`grant-reuse.mjs`、`slow-uia.mjs` 全通过；`runtime serve` + `runtime status` + `runtime capabilities` + `runtime stop` 实测 `running=true`/`state=running`/`namedPipe=available`/`version=1.1.7`，capabilities 列出 `0.1`/`0.2`，stop 后 endpoint 移除。
- 复跑静态验证：Go build/vet/gofmt/全部 internal 单测/legacy golden 通过；Node 73 pass（node-repl 63 + supply-chain 10）；supply-chain 静态检查 87 项通过；`git diff --check` 通过（仅 CRLF 提示）。
- 仍未完成：native helper Image Tap/chunked resource 传输、`media.configure` 应用到 helper capture、真实模型/OS hooks/overlay 渲染/runtime 本地状态持久化、状态卡片自身 WGC 像素采样、真实签名/MSIX 安装、交互式 CI 与硬件 H.264 MFT（仍 degraded）。

### 5.4 2026-12-20 真实模型（DeepSeek V4.1 Flash）E2E

- **提供方接入**：新增 `internal/agentopenai`（OpenAI-compatible Chat Completions `tools`/`tool_choice=required`，默认模型 `deepseek-v4.1-flash`，默认端点 `https://opencode.ai/inference/go/openai/v1`，`x-opencode-session` 稳定会话头；解析 `perform_action`/`request_images`/`finish`、usage，凭据仅在请求头使用且错误脱敏，不打印请求体/密钥/正文）。新增 `internal/runtimeadapters` Windows named-pipe `ControlTransport`（读取 owner-only `endpoint.json`、`hello` 鉴权、换行 JSON-RPC 分帧、严格响应/通知路由、超时与清理）与 `cmd/skydive-agent-host`（controller 角色，v0.2 协商、session/media、backend loop、状态事件与安全结果文件）。
- **观察/图片路径**：`observe` 适配层新增 `windowId`/元素映射（UIA `index/controlType/automationId/nameDigest/frame/windowHandle`）供模型按 `snapshotId`+`elementIndex` 定向；修正 runtime `images.pull` 空缓冲时 `manifest`/`chunks` 返回 `[]` 而非 `null`。真实模型每轮请求图片得到 0 帧（`image_tap_not_wired`、`chunked_resource_not_wired`）后依据观察元素完成任务，未伪装图片可用。
- **Electron**：新增 `OCU_ELECTRON_UI_ONLY=1` 仅连接 `ui` 管道模式（默认仍为 controller+ui 双角色，旧流程不变），使外部 controller host 能与 Electron 原生采集授权/受保护目标确认对话框协作；`real-model.mjs` 通过 `dialog-driver.ps1` 回答两次原生对话框，不在 renderer 注入输入或点击。
- **真实设备结果**：`node scripts/tests/skydive/real-model.mjs --out <dir> --host-exe dist\windows\amd64\skydive-agent-host.exe`（OpenCode Go 本地凭据仅经环境传入 host，不落盘/日志）在参考桌面运行：`initialize` 协商 spec 0.2，session/media stream，模型 2 个 provider steps、`inputTokens=5690`/`outputTokens=173~247`；`perform_action` 点击受保护目标 `verifyButton` → 原生确认 allow（`consent.required`/`consentsRequested=1`）→ `ok/delivered` → `finish`；fixture `verifyClicks=1`、`lastEvent=verify_click`、标题变为 `... Clicked`、`clicked` 文件写入；采集授权与保护确认 dialog 状态 `phase=sent`，清理后 endpoint/protected config 缺失、无新 helper/进程、CDP 关闭、既有无关进程 pid 44472 未动。脚本修复 scoping/runtime 检查后连续 4 次 PASS（`real-model-4/5/6/7`；其中 7 为去掉临时调试输出后的最终干净运行）。
- **异常记录**：`real-model-3` 在模型首次动作提交时 `actions.append` 被 runtime 拒绝，host 报 `agent/action_delivery_unknown`，未出现确认/点击，清理干净；后续 4 次未复现（调试模式捕获的 3 次动作均为 `click`/`element`/`elementIndex=5`/`snapshotId=snap_1`，auto/left/1）。保留为待查异常，不计入通过结果。
- **静态证据**：`go build ./...`/`go vet ./...`/`gofmt -l internal cmd` 通过；`go test ./internal/... -count=1`（新增 `agentopenai`、pipe transport、observe 元素映射、空 `images.pull` 数组断言全部通过）；legacy `TestLegacyMCP` 通过；`node --check`（Electron main、harness、real-model）通过；Node 73/73、supply-chain 静态 87 项通过；`git diff --check` 通过。
- **仍受限**：`images.pull` 仍无 helper Image Tap/真实像素（模型回退元素上下文）；`media.configure` 未应用到 helper；真实模型取消/抢占、多步纠错、其他 provider 未验证；状态卡自身 WGC 像素采样仍待真机补测。

### 5.5 2026-12-20 TTFT/操作时延观测与真实只读桌面任务

- **延迟指标**：`internal/agentbackend/metrics.go` 定义 `ProviderTiming`、`ProviderStepMetrics`、`ActionMetrics`、`TurnMetrics` 与 `ProviderTurn.Timing`/`TurnResult.Metrics`；`backend.go` 记录 turn 总耗时、`observe`/`images.pull` 次数/总耗时/最大耗时、每个 provider step、动作 `SubmitMs`/`ConsentWaitMs`/`TotalMs`；字段不含提示词、观察正文、动作参数、图片或凭据。`agentopenai` 改为真实 SSE 流式 Chat Completions（`stream:true`、`stream_options.include_usage:true`），记录 `headersMs`、首个非空 delta `ttftMs`、首个非推理输出 `firstContentMs`、`totalMs`、`streamed`，兼容非流式 JSON，并解析分片 `tool_calls`/usage；错误脱敏不打印请求体/密钥。`skydive-agent-host` 输出固定安全 `EVENT provider_step/action_latency/turn_metrics` 并写入结果 `metrics`；`real-model.mjs` 校验并产出 `latency-metrics.json`。
- **v0.2 只读观察文本（v0.1 不变）**：`runtime.ps1` 的 PowerShell 观察元素新增 `name`/`value`（密码字段的 value 继续 withheld）；`internal/rtproto` 声明 `extensions.observation {text,maxTextBytes:12288,passwordValuesWithheld}`；`runtimecmd` 仅对协商 v0.2 的 `observe` 生成紧凑 `text`（含元素名称/值与索引，清理控制字符，上限 12KiB，若 64KiB 帧放不下则裁剪并置 `textTruncated`，必要时移除）；v0.1 响应无 `text` 或元素原始 name/value，`TestV2ObserveTextAdditiveOnly` 断言。设置页实测 PowerShell 内部 JSON 52,523 字节/178 元素/treeTruncated；紧凑文本 5,469 字节（约 5.3KiB）UTF-8，适配器成功读取。
- **真实只读设置页任务**：用户在主屏打开 Windows 设置 WLAN 页面后，以 runtime 1.1.7 + Electron 45.7.0 UI-only + `skydive-agent-host` + `deepseek-v4.1-flash`（OpenCode Go，v0.2 协商，window-id 绑定设置窗口）执行“读取当前 Wi-Fi 名称、IPv4 地址、IPv4 DNS 地址”的只读指令；原生采集授权对话框 `phase=sent` 且 driver exit 0；host exit 0、`ok=true`、`state=done`、`turnStatus=completed`。模型仅以 `finish` 返回包含页面全部所需值的中文结果（实际网络值不写入仓库文档）。`actionsSubmitted=0`、`consentsRequested=0`、无点击/输入，`images.pull` 1 次返回 0 帧（`image_tap_not_wired`/`chunked_resource_not_wired`），模型基于 v0.2 观察文本完成。
- **延迟结果**：`turnDurationMs=5623.899`；observation `1` 次、`observationTotalMs=1774.810`（max 1774.810）；images 请求 `1` 次、`imageTotalMs=0.562`；provider step 1（`kind=finish`、`streamed=true`）`headersMs=2383.345`、`ttftMs=2975.554`、`firstContentMs=2975.554`、`totalMs=3848.526`、tokens `20391/202`；无动作因此 `actionTotalMs=0`、`consentWaitTotalMs=0`（JSON 零值字段省略，EVENT 打印 0.000）。TTFT 以请求开始到首个非空流式 delta 计；只读观察阶段 1774.810 ms + 图片取回 0.562 ms 为操作时延。媒体采集授权等待从 host connected 到 media_started 约 2.67s（原生对话框由测试驱动应答，单列）。
- **清理与验证**：Electron/runtime 正常退出、endpoint 与 protected-targets 均不存在、helper 0、新增匹配进程 0、CDP 不再响应；设置进程保持运行未关闭；既有无关 npm mcp pid 44472 未触碰。静态验证：`go build ./...`/`go vet ./...`/`gofmt -l internal cmd` 通过；`go test ./internal/... -count=1` 全通过；legacy `TestLegacyMCP` ok；`runtime.ps1` 语法 0 errors；Node 73/73、supply-chain 静态 87 项通过；Electron main/harness/real-model `node --check` 通过；`git diff --check` exit 0。证据在仓库外 `<TEMP>\opencode\skydive-test\real-settings-1`（`real-settings-summary.json` `passed=true, failedChecks=[]`、`host-result.json`、`latency-metrics.json`、`consent-dialog-state.json`）。
- **限制**：helper Image Tap/chunked resource 与原始帧仍未接入，`images.pull` 仍为 0 帧；`media.configure` 仍未应用到 helper；真实模型取消/抢占/多步纠错与其他 provider 未验证；只读任务未覆盖动作确认/点击延迟（前序 WPF 真实模型 E2E 覆盖点击路径）；临时只读编排脚本位于仓库外，日志打印阶段出现一次变量作用域错误但不影响 host/结果/清理；状态卡片自身 WGC 像素采样、overlay/input 原生 hooks、真实签名/MSIX 安装与 CI 交互式 E2E 仍未完成。

### 5.6 2026-12-20 浏览器搜索真实模型 E2E 与 v0.2 紧凑观察

- **任务**：让 Skydive 的 LLM agent 在当前浏览器网页搜索栏搜索“堂吉诃德有声书”并点击进入详细页；由 agent 自己观察/操作，随后用 computer-use MCP 只读确认结果。记录 TTFT 与操作时延。
- **实现**：`runtime.ps1` 观察元素透传 UIA `actions`（Invoke/Toggle/Select/ScrollIntoView/Scroll/SetValue/Expand/Collapse）；`rtproto` v0.2 `extensions.observation` 声明 `compactElements`/`compactElementActions`（`text/maxTextBytes=12288/passwordValuesWithheld` 与 limitations 不变，v0.1 不变）；`runtimecmd/rt_observe_windows.go` 修复超限 fit 检查（改用 `encodeWireResponse`，避免 `encodeRTResultResponse` 的 fallback error envelope 误判），完整响应超过 64KiB 时返回保留原始 index、带可操作 `actions` 的精简元素（仅无名控件保留 frame），并为无名可操作控件补充 `automationId`/`actions` 文本行，快照仍保留完整观察树用于动作校验；`AgentRuntimeOptions`/host 新增 `MaxElements`/`TextLimit`/`--max-elements`，适配器解析并校验 `actions`；provider 将 actions 带入上下文并指导网页输入优先 `set_value`、提交优先点击 `Invoke` 搜索按钮，不重复请求已知为空/受限的图片。
- **真实浏览器结果**：`<TEMP>\opencode\skydive-test\real-browser-20261220-040209`，DeepSeek V4.1 Flash/OpenCode Go，v0.2，windowId 3869244；`passed=true, failedChecks=[]`。模型 5 个 provider steps：`set_value`（5381.509ms，delivered）、`click` 提交搜索（4488.550ms）、`wait`（2000.836ms）、`click` 首个匹配视频（4070.988ms）、`finish`。turn 63500.936ms；observations 5 次总 20101.054ms（最大 5352.209ms）；images.pull 5 次总 2.299ms、0 帧（`image_tap_not_wired`/`chunked_resource_not_wired`）；action 总 15941.883ms；consent wait 0。各步 TTFT 为 3903.055 / 2480.509 / 2227.332 / 3856.906 / 2260.441 ms，totalMs 为 5616.703 / 4811.013 / 5688.751 / 5356.229 / 5983.005 ms。模型搜索后进入结果页并点击首个结果，详情页标题“有声书：堂吉诃德 杨绛译本_哔哩哔哩_bilibili”；computer-use MCP 只读复查确认 Edge 标题与地址栏 URL（bvid BV1bEcHePEgt）一致。
- **过程异常与修复**：首次默认 `maxElements=200` 未观察到网页搜索栏，模型反复请求图片后 `agent/invalid_image_request`；第二次 `maxElements=1000` 因超限 fit 判断 bug 返回 `protocol/message_too_large`；修复后模型 `type_text` 在浏览器内容区失败并触发 `agent/action_delivery_unknown`；最终通过透传 actions + 指导 `set_value`/点击 `Invoke` 按钮成功。历史尝试均清理干净，Edge 保持打开，无关 npm mcp pid 44472 未动。
- **清理与静态验证**：Electron/runtime 正常退出、endpoint/protected 配置不存在、helper/新增进程 0、CDP 关闭；Go build/vet/gofmt、全部 internal 单测、legacy TestLegacyMCP、Node 73/73、supply-chain 静态 87 项、`node --check`、全部 `.ps1` parser、`git diff --check` 均通过。
- **限制**：native helper Image Tap/原始帧/chunked resource 仍未接入，模型仍依赖 UIA 文本/动作；`media.configure` 仍未应用到 helper capture；其他网站/多轮取消/抢占/受保护目标组合、状态卡 WGC 像素采样、签名/MSIX 安装与交互式 CI 仍未验证。
- **后续跟进**：用户反馈本轮延迟比预期大得多（turn 63.5s、5 步 TTFT 约 2.3–3.9s、observations 约 20.1s），建议下一条指令尝试关闭 reasoning 以降低时延；本轮仅记录建议，未改代码也未验证效果。v0.1 观察/协议行为保持不变。

### 5.7 2026-12-20 关闭 reasoning 实验与“低 TTFT 模型推荐”浏览器搜索

- **任务**：用户要求搜索“请帮我找一找有没有低TTFT模型推荐”，并延续上一轮记录 TTFT/操作时延的建议，尝试下一条指令关闭 reasoning。用户补充说明：此前一次尝试的 `media/denied` 失败是用户输入时误按空格造成，不是程序缺陷（记为环境干扰，不记为代码 bug）。
- **实现**：`internal/agentopenai` 新增 `Config.ReasoningEffort`（允许 `""`/`none`/`low`/`high`/`max`，归一化校验；请求 `reasoning_effort,omitempty`，默认不发送），`provider_reasoning_test.go` 覆盖；`skydive-agent-host` 新增 `--reasoning-effort` 与结果字段 `reasoningEffort,omitempty`。模型目录仅列 `low`/`high`/`max`，`none` 为未公告但实测端点接受（推理长度 0、`reasoning_tokens` 0），记为实验性行为。`internal/runtimeadapters` 新增 `rejectedAppendResult`：仅 `actions.append` 返回 `protocol/invalid_params` 且消息为 `Invalid action line` 时视为确定性 schema 拒绝、未入队未派发，返回 failed/not_started（脱敏 field/reason、移除映射、不标 uncertain），其他传输/畸形错误保持 uncertain；`actions_events_test.go` 补充测试。
- **关闭 reasoning 实测**：`<TEMP>\opencode\skydive-test\real-browser-20261220-041905`（DeepSeek V4.1 Flash/OpenCode Go，v0.2，windowId 3869244，`--reasoning-effort none`）：`passed=true, failedChecks=[]`，host `reasoningEffort:"none"`、`ok=true`、`state=done`。5 个 provider steps：TTFT 4793.069 / 1823.522 / 2362.643 / 3137.551 / 2993.116 ms，headersMs 4721.671 / 1788.884 / 2333.910 / 3077.706 / 2970.736 ms，firstContentMs 逐步等于 TTFT，totalMs 5572.757 / 2128.515 / 3157.955 / 3455.381 / 6316.298 ms，tokens 合计输入 190896/输出 608。turn 47672.123 ms；observations 5 次总 15529.321 ms（最大 3862.856 ms）；images.pull 5 次总 2.767 ms、0 帧；actions（2 click delivered + 2 wait）总 11508.616 ms；consent wait 0。与 040209 默认 reasoning run（firstContent 与 TTFT 间有 0.47–3.15s 推理间隔、输出 1214 tokens、turn 63500.936 ms）相比，firstContent==TTFT、输出减半，但任务不同且 TTFT 仍 1.8–4.8s（headers 与 TTFT 仅差 50–70 ms，第 1 步 header 4.72s），主要由 HTTP 首包/网络影响；仅记录为单次实验观察，不宣称提速结论。
- **如实结果**：Bing 搜索 `低TTFT模型推荐` 结果页未直接给出具体低 TTFT 模型推荐；仅出现第三方 API 站 APInex 摘要（自称覆盖 46 个模型 TTFT/TPS P50/P95 遥测，无具体模型名/数值/方法论，商业代理站未打开验证，`https://apinex.bond/zh/benchmarks` 未访问），以及 CSDN/知乎优化文章摘要（无具体模型）。computer-use MCP 只读复核 Edge 标题“低TTFT模型推荐 - 搜索 - Microsoft Edge”与地址栏 `https://cn.bing.com/search?q=低TTFT模型推荐` 一致，Edge 保持打开。未找到可复核的具体推荐，不将第三方站点摘要当作选型依据。
- **过程与清理**：早期尝试 `041217`/`041354`/`041500`/`041622` 出现 stale_target、click 后 `scroll` 被 `actions.append` 以 invalid action line 拒绝等失败问题；`041840` 的 `media/denied` 经用户确认为误按空格的环境干扰而非程序缺陷。实现 `rejectedAppendResult` 与简化指令/`wait` 后 `041905` 通过。清理：Electron/runtime 退出、endpoint/protected 不存在、helper/新增进程 0、CDP 关闭、无关 pid 44472 未动。
- **验证与限制**：`gofmt -l internal cmd` 0；`go build ./...`/`go vet ./...` exit 0；`go test ./internal/... -count=1` 全通过；legacy `TestLegacyMCP` ok；Node 73/73；supply-chain 静态 87 项通过；`git diff --check` exit 0（本轮仅文档与静态检查，未重跑真实桌面 E2E，未改源码）。限制：Image Tap/chunked resource 未接入（images.pull 0 帧）；`reasoning_effort:none` 未公告、仅单端点验证；跨任务对比不足以量化提速；未找到具体低 TTFT 模型推荐；v0.1 协议/观察与默认 reasoning 行为不变。

### 5.8 2026-12-20 批量键盘/鼠标动作需求（草案，未实现）

- 用户提出当前每步仅一个 toolcall、输入文字后还需再发一次模型请求才能按 Enter，要求允许 LLM 对键盘/鼠标操作进行批处理，并询问每轮只有两三个操作是否由指令或设置导致。需求/规格草案见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)：单 provider step/单工具调用内有序批量动作（`click`/`type_text`/`press_key`/`set_value`/`scroll`/`wait`），保留单动作兼容、严格逐步校验与上限、顺序执行、逐步安全/受保护确认不得绕过、首错即停且剩余 `not_started`、unknown 不重试、无事务回滚、逐步结果与指标、additive 能力协商；尚未实现。
- 关于“每轮只有 2–3 个操作”：代码无 2–3 步限制（`agentbackend.DefaultMaxSteps=12`、host `--max-steps` 默认 10、循环仅在 `steps >= MaxSteps` 报 `CodeMaxSteps`；`DefaultMaxRepeatedActions=4` 仅约束连续重复同一动作）；`perform_action` 单步单动作提示与临时浏览器 runner 指令（“只取首个结果”“收集完即 finish”）加模型决策（含 `reasoning none` 更直接）导致提前 `finish`，属指令/模型行为而非后端 cap。
- 本节仅文档记录，未改源码/测试。

### 5.9 2026-12-20 组合键（modifier chord）支持需求 — **Major（架构变更）**（草案，未实现）

- 用户明确要求：“必须添加组合键支持，如果设计架构更改请标记为major，否则标记为high”。评审结论：实时组合键支持需要改变输入注入与安全架构，定为 **M-6 / Major（架构变更）**，需求见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md) §2.6。M-6 是“LLM 像真人一样键盘操作”设计目标下的关键步骤（真人式输入需要修饰键组合），不是孤立附加功能。
- 架构理由：实时 `press_key auto` 仅通过 PowerShell `Send-Key` 发送 `PostMessage(WM_KEYDOWN/WM_KEYUP)`，posted 消息不更新修饰键状态，`runtime.ps1` 对 `auto` 组合键直接拒绝；兼容模式 PowerShell 的 `key_method:"global"`（`SendInput`）路径受环境开关门控，而实时模式由 `internal/rtcore` 拒绝任何 `method:"global"`（`safety/global_input_disabled`）、剥离 fallback 环境变量，能力报 `globalInput=unavailable`。因此需实时硬件级注入（`SendInput`/等效）、目标/前台与 UIPI/完整性校验、修饰键逆序释放与 held-input/接管守护、风险分类/确认及 additive 协议/能力协商，不是单纯 schema 扩展。
- 要求覆盖：`ctrl+alt+e` 等规范化语法（`ctrl`/`shift`/`alt`/`win`，别名归一，单个非修饰键基础键）、独立与批量内使用、受保护目标确认不得绕过、高风险组合确认、前台/焦点泄漏防护、finally 必释放且释放失败如实上报、批次首错即停/剩余 `not_started`/unknown 不重试、逐步骤结果与指标、未实现/未协商报 `unavailable`、真实设备安全快捷键/清理/确认/UIPI/批处理/零回归验收；明确 `ctrl+alt+e` 可能被 OS/第三方全局热键拦截，不假设总送达目标应用。
- 当前代码仍不支持实时组合键，能力保持 `unavailable`；v0.1 协议/旧 MCP/call/REPL 行为不变。本轮仅文档记录，未改源码/测试。

### 5.10 2026-12-20 桌面鼠标开窗需求（LLM 用鼠标打开程序/窗口）— **M-7 / Major（架构变更）**（草案，未实现）

- 用户要求将该 Major 需求加入需求文档：让 LLM 通过真实鼠标操作（桌面快捷方式、任务栏、开始菜单或应用菜单）打开尚未运行/未打开的程序与窗口，而不是调用 `launch_app` 或 shell/脚本工具。需求见 [`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)。这是“LLM 像真人一样使用鼠标操纵电脑”设计目标下的关键步骤（窗口解析是子集加速器，不能覆盖桌面/开始菜单等真人式开窗），不是孤立功能。
- 架构理由：当前实时 `observe`/动作绑定单个固定 `--window-id` 窗口，只允许该窗口内 UIA/窗口坐标点击；实时 `method:"global"` 与全局指针被拒/禁用（`safety/global_input_disabled`、`globalInput=unavailable`），无桌面/任务栏/开始菜单/顶层窗口集合观察，无自由鼠标移动/hover/drag，也无点击后新窗口/复用窗口发现与重绑。需新增桌面观察、系统级指针控制、多窗口发现/跟随/重绑、前台/命中/UIPI/确认/接管清理与独立能力协商，属实时观察/输入/安全架构变更，故为 **Major（架构变更）** 而非 High。
- 要求覆盖：模型先观察后点击观察到的 UI 控件、找不到/打不开如实报告、不提供直接启动 API；桌面级/窗口集合结构化观察（隐私脱敏）；鼠标移动/点击/hover/drag 与有界启动等待/模态处理；区分 click `delivered` 与窗口确认结果；独立 capability + 显式 opt-in、`unavailable` 诚实上报；通用 `method:"global"` 仍拒绝；受保护目标确认不得绕过；UIPI/UAC/安全桌面拒绝；前台/命中防泄漏；用户接管/停止/取消与指针清理；v0.1/旧路径冻结；与 M-6 关系（纯鼠标不要求 Win 键，键盘组合键走 M-6）；真实设备安全 fixture 开窗/拒绝/确认/取消/零回归/指标验收。
- 当前实现仍不支持桌面鼠标开窗，能力保持 `unavailable`；v0.1 协议/旧 MCP/call/REPL 行为不变。本轮仅文档记录，未改源码/测试。

### 5.11 2026-12-20 显示器捕捉（忽略本程序自带 overlay）需求 — **H-8 / High**（草案，未实现）

- 用户要求：“顺便，请支持显示器捕捉（忽略本程序自带的overlay显示）”。需求见 [`18-display-capture-requirements.md`](18-display-capture-requirements.md)。显示器帧是“像真人一样看屏幕并操作电脑”的视觉基础（为 M-7 等桌面/窗口任务提供上下文，补齐 UIA/窗口解析未覆盖的 UI），属于真人式操作设计目标的一步，不是孤立展示功能。
- 优先级判定 **High**（非 Major）：现有 native helper 已实现主显示器 WGC 采集（视频链真实设备 5 分钟实测），已有 Electron `setContentProtection(true)`/`WDA_EXCLUDEFROMCAPTURE` 等效 overlay 排除与指示器/对话框像素采样验证，且 `internal/rtmedia`/v0.2 `media.configure`/`images.pull` 接口已有；扩展模型可见显示器帧并保证排除 Skydive 自有 overlay 属现有媒体/观察路径扩展，架构不变，故为 High。多显示器/指定窗口/桌面范围扩展仍属 L-2 / Low。
- 要求覆盖：首期主显示器帧作为模型视觉上下文（复用 WGC/图片路径，不要求 WebRTC/`<video>`）；Skydive 自有 overlay（指示器、状态卡、agent 光标/标注/停止浮层、连接/toast、自有授权/确认对话框）不得入镜且底层真实应用内容保持可见；真实 WGC 像素/差异验证与生命周期（显示/隐藏/重建/DPI/对话框）稳健；排除不支持时 fail-closed（隐藏 overlay/暂停采集/报 degraded/unavailable）；additive 能力协商与帧元数据（`frameId`/`ptsUs`/monitor bounds/DPI/`geometryRevision`/尺寸/格式/字节）及有界缩放/限帧/缓冲；采集授权/指示器/受保护目标确认/无落盘/模型提供方外发限制不变；显示器帧像素到桌面坐标准确映射且不因排除错位；真实设备主屏帧/overlay 排除/授权/异常/零回归/真实任务（如 M-7）指标验收。
- 当前实现仍不支持模型可见显示器帧（`images.pull` 0 帧，native helper Image Tap/chunked resource 未接线；状态卡自身 WGC 像素采样未测），能力保持 `unavailable`/`degraded`；v0.1 与旧路径不变。本轮仅文档记录，未改源码/测试。

### 5.12 2026-12-20 LLM 状态 overlay（等待FT/思考中/设计动作中）需求 — **H-9 / High**（草案，未实现）

- 用户要求：“在overlay上显示大模型当前的状态，至少包含如下状态：‘等待FT’, ‘思考中（如果支持可显示思维缩略）’, ‘设计动作中’”。需求见 [`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md)。
- 优先级判定 **High（不改变核心架构）**：`internal/agentbackend` 已有状态快照/事件与合并（粗粒度 `StateIdle/Thinking/RequestingImages/Acting/AwaitingConsent/Paused/Error/Done`），Electron main 已有受信任状态卡片/overlay 基础、coalescer 与 `setContentProtection` 排除，`internal/agentopenai` 已解析 SSE `reasoning_content`/`content`/`tool_calls` 与 TTFT/firstContent 计时；本需求是在既有状态/overlay 路径上做 additive 阶段事件、展示与可选摘要扩展，不改媒体/动作/安全核心架构，故为 High。
- 必需精确标签：**“等待FT”**（请求已发出、等待首个 token/首个流式输出，含网络/TTFT 等待，FT 含义确认但不改标签）；**“思考中”**（推理/内容流阶段；仅当 provider/模型确实提供且策略允许时可选显示脱敏、截断、限频、可关闭、不落盘的“思维缩略”，`reasoning_effort:none` 或不支持时仅显示“思考中”，绝不伪造）；**“设计动作中”**（tool-call/动作规划 delta/动作构造校验到派发前）。可选补充：执行动作中、等待确认、请求图片、已完成、出错、已暂停/取消、空闲。
- 要求覆盖：状态机（idle→等待FT→思考中→设计动作中→派发/确认/下一 provider step/finish/error/timeout/cancel，跨 turn 重置、事件有序/版本化、丢弃过期、≤5Hz 合并无闪烁、事件→UI 低延迟且非阻塞不拖慢 agent loop）；可信 backend/main 状态源（renderer 不可伪造，overlay 不直接渲染原始 LLM 输出）；不泄漏 API key/token/prompt/完整观察/动作全文/密码；overlay 非焦点/点击穿透/可读中文/DPI/主题/无障碍；自有 overlay 按 H-8 排除不入镜且内容保护失败 fail-closed；additive 协议/能力（摘要不可用诚实上报，v0.1/legacy 冻结，UI-only 参考宿主支持）；验收含 SSE→状态映射单测、`reasoning none` 不伪造摘要、真实设备 overlay 标签切换/摘要脱敏/不入镜/时延指标/零回归。
- 当前实现尚未支持细分阶段实时事件、overlay 上述标签展示与思维缩略，无真实设备验证；现有粗粒度状态卡/事件基础保留。窗口/元素解析策略与真人式操作目标不变（overlay 是可观测性界面，不替代两者）。本轮仅文档记录，未改源码/测试。

### 5.13 2026-12-20 Overlay 沟通（LLM 与用户交流）需求 — **H-10 / High**（草案，未实现）

- 用户要求：“让overlay多一个功能：支持llm和用户沟通。允许llm在overlay上输出消息，文字和简单图形，方便llm指示，或是和用户交流。”需求见 [`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md)。
- 优先级判定 **High（不改变核心架构）**：`internal/overlay` 已有静态领域模型（文档/revision/ops/标注形状 rect/line/arrow/circle/ellipse/text/label 等、锚点与 agent 光标），Electron main 已有受信任状态卡/指示器/overlay 窗口与 `setContentProtection`，`agentbackend` 已有事件/输入队列与 additive 协议能力基础；本需求是在既有 overlay/通信路径上增加模型消息/图形输出与用户回复的 additive 扩展，不改媒体/动作/安全核心架构，故为 High。H-9 仍负责状态显示，H-10 负责模型主动消息/图形与用户回复。
- 要求覆盖：模型侧 additive 契约（`message {text,severity?,ttlMs?}` + 有界 `graphics[] {kind, anchor/target|window|screen coords, label?, style?, ttlMs?}`；支持 arrow/rect/circle/ellipse/line/highlight/label/pointer/可选步骤列表，严格 schema/长度/数量/TTL/坐标/频率上限；元素锚定最新观察 `snapshotId`/`elementIndex`，DPI/缩放/坐标空间校验；结果仅表示 rendered 不等于用户已读/同意；幂等/更新/clear/revision；不阻塞动作/确认、不是输入注入）；用户→LLM 回复（文本/有界快捷回复，认证用户来源，下一输入/turn 或既有队列/中断策略，延迟/顺序/未送达明确；`awaiting_consent` 时不得自动批准或绕过原生确认/授权）；透明置顶非焦点/点击穿透/显式安全回复面板；纯文本/安全矢量渲染、中文 Unicode 清洗、禁止任意 HTML/脚本/URL；TTL/手动关闭/turn 结束清理、无障碍/DPI/主题/多显示器；自有 overlay 按 H-8 排除不入镜且失败 fail-closed；模型输出/用户输入均视为不可信内容、防 XSS/钓鱼/点击劫持/凭据泄漏，不伪造系统/原生确认；会话本地有界不落盘、不记录原文；additive 协议/能力/v0.1 与 legacy 冻结；验收含真实浏览器/WPF 任务箭头高亮/不抢焦点/清理、用户回复送达与响应、XSS/超限拒绝、不入镜、零回归与指标。
- 当前实现仍未支持 LLM overlay 消息/简单图形渲染与双向用户回复，无真实设备验证；现有 `internal/overlay` 静态领域与 Electron 状态卡/指示器基础保留。本轮仅文档记录，未改源码/测试。

### 5.14 2026-12-20 High+/Major 纵向切片实现与真实验证摘要

- **M-6 组合键**：`rtcore` 严格 chord 解析/校验；`runtime.ps1` 专用 `Send-KeyChord`（`SendInput`、前台/可见/响应/完整性/UIPI 校验、`finally` 修饰键逆序释放、`MapVirtualKey` 扫描码修复），不开放通用 `method:"global"`；`runtimecmd` 风险分类/确认与能力 `actions.keyboard.chords`。真实：runtime chord action delivered，直接 PS fixture `Ctrl+A`/`Ctrl+Shift+E` delivered；`Ctrl+Alt+E` 未被 WPF PreviewKeyDown fixture 观察到（疑似 AltGr/系统键语义），API 支持但受全局热键限制，后台进程下前台自动化不稳定。
- **M-7 桌面鼠标/开窗切片**：v0.2 observe `scope:"window"|"desktop"|"auto"` additive 桌面快照（virtualScreen、windows、taskbar/Start/desktop shell、桌面图标、elements、64KiB 裁剪）；`desktopPoint`/`desktopElement` 点击经 PowerShell 桌面预检 + `SendInput`（命中/前台/完整性/UIPI/安全桌面拒绝、受保护目标确认、有界窗口发现/重绑）；provider schema/提示；能力 `desktop`/`observe.scopes`；kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0`（默认 available，与草案 17 默认关闭/opt-in 不同，待评审收敛）。真实 probe：desktop observe `scope=desktop`、virtualScreen 5120x1600、26 窗口/79 元素、fixture 前台；`desktopPoint` click delivered ok（windowDiscovery `no_window`，`waitForWindowMs=0`）。限制：完整 LLM 开始菜单/任务栏/UWP 开窗未端到端验证，hover/drag 未实现（`desktop_mouse_drag_hover_unavailable`）；`globalInput` 仍 unavailable。
- **H-1 成本控制**：native helper WIC/convert/media_session 实际应用 `scalePercent`/`maxFps`/`bufferMinFps`、实时 `capture.configure`/反馈计数；`helperipc` options 校验/`CaptureConfigure`；runtime v0.2 `media.start`/`media.configure` 下发 helper（缩放变化重启采集）；synthetic tests 142 checks passed。真实 `media.configure {50,5,2}` 返回 `appliedToCapture=true`、actual 1280x800、maxFps=5、limitations `[]`；`media.state` requested/actual 1280x800 fps5。限制：`media.state.measuredFps` 仍为缓存启动值 0（live FPS 上报后续）；v0.1 不变。
- **H-5 诊断**：`runtime diagnostics [--json]` 确定性脱敏 schema `ocu.runtime.diagnostics.v1`（version/build/protocol/platform/runtime/status/capabilities/limitations/flags/warnings/recentErrors；不含密钥/token/路径/prompt/图片/日志原文）；真实 CLI（未运行）合法输出 `runtime.running=false`；live helper handshake/recent-error ring 不可用原因如实输出（运行中路径未单独实测）。
- **M-5 / H-8 Image Tap 与显示器捕捉**：native helper WIC JPEG `image_tap`（WGC 主屏 BGRA→有界 JPEG + `FrameTypeImage` 独立管道帧），`rtproto` `media.images.tap`/`direct_base64_frames`/`chunkedResourceSupported:false`；runtime `ImageBuffer`/limiter 与 `images.pull` 64KiB 内有界 base64 直传（必要时确定性重编码/缩放并标 `image_reencoded_for_control_budget`），移除过期 `image_tap_not_wired`/`media_configure_not_applied_to_helper`，limitations 保留 `chunked_resource_not_wired`、`overlay_exclusion_unverified`。真实 `real-model-image-20261220-054421` passed（`imagesRequested=2/imagesReceived=2`、受保护确认 allow 后点击 delivered、protected confirm 等待 4017ms、turn 18.97s）；media-probe latest JPEG 1280x800 quality10 45,550 字节。限制：专用 chunked resource 未接线；自有 overlay 在真实 WGC image tap 帧中的像素排除未验证（依赖 Electron `setContentProtection`/显示亲和性，未做 fail-closed 像素证明）；多显示器/窗口/桌面范围扩展仍为 L-2/Low。
- **H-9 状态 overlay / H-10 沟通 overlay**：`agentbackend` 阶段事件 `waiting_ft`/`thinking`/`designing_action` + 可选 sanitized/capped thinking summary（仅真实 `reasoning_content`），`agentopenai` SSE 回调，状态 schema v2 additive llm 字段，runtime v0.2 `overlay.status`；Electron 非焦点/点击穿透/内容保护 `llm-status-overlay`（精确“等待FT”“思考中”“设计动作中”）；H-10 `show_overlay` 工具、`overlay.show`/`ui.overlayReply`、`llm-message-overlay` + 显式安全回复面板（ack/ignore/stop/clarify + 文本），host 路由 backend `SubmitInput`/`Cancel`，能力 `overlay`（`statusPhases`/`message`/`graphics`/`userReply`/`maxTextRunes=500`/`maxGraphics=8`/`maxMessagesPerTurn=8`/`maxTtlMs=60000`）。真实 `real-overlay-20261220-054924` passed：CDP 捕获状态文本切换 `思考中→请求图片→等待FT→设计动作中`，消息 overlay 显示 `H-10 overlay OK` 与 target/box 标签、回复面板控件可见；host ok/done、2 provider steps、`imagesReceived=1`、turn 15.66s。限制：真实用户点击回复端到端未测试；元素锚点中心点 fallback；一次无关 chord 测试中模型畸形 `show_overlay` 参数触发 `provider_error`（健壮性测试缺口）。
- **H-1 实时遥测与 H-6 workflow 追加**：`helperipc.Helper.MediaStatus`（只读 `media.feedback`）与 runtime `handleMediaState` streaming 时 500ms 超时刷新已接通；`media-probe-1797720037962` streaming `measuredFps=7`/`imageTapEncoded=7`/`imageTapDropped=29`，configure 后 `images.pull` JPEG 1280x800 39,470 字节（quality15 重编码），post-configure 快照 `measuredFps` 恰为 0 不宣称非零；`.github/workflows/windows-interactive-e2e.yml` 手动自托管交互桌面 E2E workflow 骨架已添加并静态检查，但**尚未在 GitHub/自托管 runner 或本地实际执行**。
- **Overlay 追加（H-8/H-9/H-10）**：`clients/electron/src/main.js` 新增 `waitForWebContentsLoad`（`isLoading() || !getURL()` 等待 `did-finish-load` 后再呈现），修复回复/状态/消息窗口偶发 `visibilityState=hidden` 的加载竞态；新增 `scripts/tests/skydive/overlay-reply.mjs`（runtime serve + UI-only Electron + v0.2 controller + `overlay.show` + CDP 点击可见回复面板：ack/文本 `"reply text OK"`/stop/ignore 均转发 `notifications/user_reply`，`version=1`/`source=overlay`/`seq>0`，无 consent/decision 通知，ignore 隐藏消息 overlay 与回复面板，清理通过；连续 3 次通过：`overlay-reply-2026-12-19T22-54-23-322Z`/`overlay-reply-2026-12-19T22-55-00-065Z`/`overlay-reply-2026-12-19T22-55-06-540Z`）与 `overlay-exclusion.mjs` + `windows/compare-jpeg-region.ps1`（真实 WGC image-tap 1280x800 50%，H-9 状态 `思考中` 区域 avg luma 244.59→244.59、avgChannelDiff 0、changedPct 0；H-10 消息气泡 avg luma 205→205、avgChannelDiff 0、changedPct 0；底层 fixture avg luma ~233；证据 `overlay-exclusion-2026-12-19T22-54-29-570Z`）。关闭“真实用户点击回复”（runtime/Electron/UI 层）与“状态/消息 overlay 真实 WGC 像素排除”缺口；**仍未覆盖**：host `handleUserReply`→backend `SubmitInput`/`Cancel` 的真实模型回复打断路由、完整自有 overlay 像素矩阵（状态卡/回复面板/agent 光标/标注/停止等，`overlay_exclusion_unverified` 保守保留）、chunked resource 传输。
- **M-7 追加（窗口发现/重绑 E2E、icon budget、多击）**：`runtime.ps1` `DesktopMaxElements` 120→256 + `DesktopMaxIconElements=160`（desktop root 预算 `min(160,max(8,maxElements-64))`；实机 observe 139 元素含 index 105 桌面快捷方式）；`Invoke-RealtimeDesktopAction` 多击在初始指针移动/命中校验后不再逐击重新 `Get-DesktopHitInfo`，间隔 50ms（真实 `desktop-window.mjs` WPF 双击 `doubleClicks=1`/`verifyClicks=0`、action `ok/delivered`）；WPF fixture 新增 `-ChildTitle`/`openWindowButton`/`openClicks`/`doubleClicks`/`PreviewMouseDoubleClick`（`actions-text` 仍通过，证据 `actions-text-m7-20261220-071335`）；新增 `desktop-window.mjs` 真实通过（证据 `desktop-window-2026-12-19T23-12-31-612Z`）：`desktopPoint` 点击观察按钮后 `windowDiscovery.status=window_found`/`newWindow=true`/`foregroundChanged=true`/`windowTitle` 含 `OCU M7 Child Window`/`boundWindowId`，`observe scope:auto` 返回 `scope=window`、相同 windowId、`binding.source=desktop_discovery`、elements/text、fixture `openClicks=1`，清理通过。**限制**：此工作站桌面图标隐藏（`HideIcons=1`）、任务栏自动隐藏被全屏 Edge 覆盖、Start 菜单受 cloaked/Start11 影响，经桌面图标/开始菜单/任务栏/UWP 打开未运行程序的完整 LLM 开窗流程仍未验证（不宣称通过）；hover/drag 未实现（`desktop_mouse_drag_hover_unavailable`）；默认 available+kill switch 策略待评审。
- **静态验证**：`gofmt -l internal cmd` 0；`go build ./...`/`go vet ./...` exit 0；`go test ./internal/... -count=1 -timeout 240s` 全部 ok；legacy `TestLegacyMCP` ok；`runtime.ps1` 与 test-kit `.ps1` parser 0 errors；Node 85 pass/0 fail；supply-chain 静态 87 项通过；native helper tests 142 checks passed；`git diff --check` exit 0（仅 CRLF）。详见 [`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)。

## 6. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`02-media-pipeline.md`](02-media-pipeline.md)、[`03-action-scheduler.md`](03-action-scheduler.md)
- 安全与客户端：[`06-safety-and-consent.md`](06-safety-and-consent.md)、[`09-client-sdk-and-compat.md`](09-client-sdk-and-compat.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 架构决策草案：[`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md)、[`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)、[`adr/README.md`](adr/README.md)
- 下一阶段需求基线（初步代码设计输入）：[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 执行与证据：[`../../exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md)、[`../../histories/2026-12/20261219-2200-skydive-real-e2e-verification.md`](../../histories/2026-12/20261219-2200-skydive-real-e2e-verification.md)
- 下一阶段静态实现（2026-12-20）：[`../../exec-plans/active/20261220-medium-plus-implementation.md`](../../exec-plans/active/20261220-medium-plus-implementation.md)、[`../../histories/2026-12/20261220-0200-skydive-medium-plus-static-implementation.md`](../../histories/2026-12/20261220-0200-skydive-medium-plus-static-implementation.md)
- 本轮审查与 v0.2 接入记录：[`20261220-0500-skydive-review-fixes-v02-runtime-integration.md`](../../histories/2026-12/20261220-0500-skydive-review-fixes-v02-runtime-integration.md)
- 真实模型 E2E 记录：[`20261220-0315-skydive-ds4-real-model-e2e.md`](../../histories/2026-12/20261220-0315-skydive-ds4-real-model-e2e.md)
- 延迟指标与只读设置页任务记录：[`20261220-0345-skydive-latency-v02-observe-read-settings.md`](../../histories/2026-12/20261220-0345-skydive-latency-v02-observe-read-settings.md)
- 浏览器搜索真实模型与紧凑观察记录：[`20261220-0415-skydive-browser-observe-compact-real-search-e2e.md`](../../histories/2026-12/20261220-0415-skydive-browser-observe-compact-real-search-e2e.md)
- 关闭 reasoning 实验与低 TTFT 模型推荐搜索记录：[`20261220-0425-skydive-reasoning-off-browser-recommendation-search.md`](../../histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md)
- 批量键盘/鼠标动作与组合键需求（草案；含 Major（架构变更）M-6）：[`16-batched-input-requirements.md`](16-batched-input-requirements.md)
- 桌面鼠标开窗需求（草案；Major（架构变更）M-7）：[`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md)
- 显示器捕捉与自有 overlay 排除需求（草案；High H-8）：[`18-display-capture-requirements.md`](18-display-capture-requirements.md)
- LLM 状态 overlay（等待FT/思考中/设计动作中）需求（草案；High H-9）：[`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md)
- LLM-用户 overlay 沟通（消息/简单图形/回复）需求（草案；High H-10）：[`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md)
- High+/Major 实现与真实验证记录：[`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)
- Overlay 回复点击 E2E、呈现修复与像素排除记录：[`20261220-0750-skydive-overlay-reply-exclusion-e2e.md`](../../histories/2026-12/20261220-0750-skydive-overlay-reply-exclusion-e2e.md)
- M-7 窗口发现/重绑 E2E 与桌面图标预算/双击修复记录：[`20261220-0715-skydive-m7-window-discovery-e2e.md`](../../histories/2026-12/20261220-0715-skydive-m7-window-discovery-e2e.md)
