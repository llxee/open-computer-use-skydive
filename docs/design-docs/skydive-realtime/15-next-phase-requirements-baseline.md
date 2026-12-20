# 下一阶段需求基线：初步代码设计输入

> 状态：需求整理基线（2026-12-20），用于下一阶段**初步代码设计**；不含实现承诺。
>
> 基线锚点：MVP 代码快照 commit `fe59642` / tag `skydive-mvp-2026-12-20`（`2026-12-20` 冻结）。冻结范围 `12-mvp.md` 与协议 `13-protocol-v0.1.md` 不因本文改变；新能力必须进入后续协议版本/可协商扩展。需求优先级来源为 [`14-requirements-priorities.md`](14-requirements-priorities.md)，本文把其中与下一阶段设计直接相关的需求整理为可评审、可排期、可验收的输入。
>
> 2026-12-20 实现与真实设备验证进展：已完成 Medium+ 领域包（`internal/rtmedia`、`agentbackend`、`localstate`、`overlay`、`input`、`runtimeadapters`）、Electron 状态卡片（主进程可信快照/排除门控）、runtime `status.json` 绑定快照、5 条 legacy `tools/call` golden、WPF/dialog-driver 夹具扩展、供应链静态骨架，以及协议 v0.2 协商、`media.configure`/`images.pull`（仅逻辑/元数据与内存缓冲）、CLI `runtime capabilities` 接入；三轮审查问题已修复。随后在真实桌面执行 E2E：`e2e.mjs`、`actions-text.mjs`（`set_value`/`type_text`）、`protected-negative.mjs`（deny/close/stale-target/timeout）、`job-object-kill.mjs`、`grant-reuse.mjs`、`slow-uia.mjs` 与真实 `runtime serve/status/stop` 均通过（一次未复现的 timeout 提前允许异常已保留记录）。随后新增真实模型链路：`internal/agentopenai`（OpenAI-compatible Chat Completions tools，默认 `deepseek-v4.1-flash`/OpenCode Go 端点）、Windows named-pipe `ControlTransport`、`cmd/skydive-agent-host`、Electron `OCU_ELECTRON_UI_ONLY=1` UI-only 模式与 `real-model.mjs`，在真实 runtime/WPF fixture/Electron 原生对话框上以 DeepSeek V4.1 Flash 完成 observe→受保护目标确认 allow→click `ok/delivered`→finish；连续 4 次 PASS（1 次早期 `actions.append` 模型动作被拒的未复现异常保留记录）。仍缺少 native helper Image Tap、media.configure 应用到 helper、images.pull 专用 chunked resource、OS hooks/overlay 渲染、状态卡片自身 WGC 像素采样、真实签名/MSIX 安装与交互式 CI；详见 [`20261220-0500-skydive-review-fixes-v02-runtime-integration.md`](../../histories/2026-12/20261220-0500-skydive-review-fixes-v02-runtime-integration.md)、[`20261220-0315-skydive-ds4-real-model-e2e.md`](../../histories/2026-12/20261220-0315-skydive-ds4-real-model-e2e.md) ；随后新增 SSE 流式 provider 与延迟指标（TTFT/headers/firstContent/total、observe/images.pull/action/consent/turn），以及 v0.2 只读观察 text（12KiB 上限、密码值不下发，v0.1 不变），并在真实 Windows 设置 WLAN 页面只读任务上以 DeepSeek V4.1 Flash 验证 TTFT 与观察/图片拉取延迟（只读无动作）。真实记录见 [`20261220-0345-skydive-latency-v02-observe-read-settings.md`](../../histories/2026-12/20261220-0345-skydive-latency-v02-observe-read-settings.md) 与执行计划。

> 2026-12-20 后续真实浏览器任务实测：新增 v0.2 观察 actions 透传、`compactElements`/`compactElementActions` 能力、超 64KiB 时的紧凑元素回退与 fit 检查修复（v0.1 行为不变）；DeepSeek V4.1 Flash 在真实 Edge 页面通过 `set_value` + `click` 搜索“堂吉诃德有声书”并进入匹配视频详情页。用户反馈本轮延迟（turn 63.5s、TTFT 约 2.3–3.9s/步）比预期大得多，下一条指令可尝试关闭 reasoning（尚未实现/验证）。真实数据/指标与限制见 [`20261220-0415-skydive-browser-observe-compact-real-search-e2e.md`](../../histories/2026-12/20261220-0415-skydive-browser-observe-compact-real-search-e2e.md)。

> 2026-12-20 关闭 reasoning 实验与“低 TTFT 模型推荐”搜索：provider/host 新增 `reasoning_effort` 控制（`""`/`none`/`low`/`high`/`max`，默认不发送；`none` 为未公告但端点实测接受），适配器对 `actions.append` 的确定性 `protocol/invalid_params`/`Invalid action line` 返回 failed/not_started 而不再标记 uncertain。真实 Edge 搜索 run（`--reasoning-effort none`）`passed=true`，firstContent 与 TTFT 相等、输出 608 tokens、turn 47.7s（跨任务，仅单次实验观察；TTFT 仍 1.8–4.8s 且主要受 HTTP 首包/网络影响）。搜索未找到可复核的具体低 TTFT 模型推荐（仅第三方未验证摘要与优化文章）；此前一次 `media/denied` 经用户确认为误按空格的环境干扰，非程序缺陷。真实记录与限制见 [`20261220-0425-skydive-reasoning-off-browser-recommendation-search.md`](../../histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md)。

> 2026-12-20 批量输入需求（草案，未实现）：新增 [`16-batched-input-requirements.md`](16-batched-input-requirements.md)，定义单 provider step/单工具调用内有序键盘/鼠标/UIA 动作批次的契约、上限、顺序执行、逐步安全/受保护确认、首错即停、结果/指标与 additive 能力协商；现有单动作与 v0.1 行为不变。关于用户疑问“每轮只有两三个操作就结束”：当前代码无 2–3 步上限（`agentbackend.DefaultMaxSteps=12`、host `--max-steps` 默认 10、仅 `steps >= MaxSteps` 报 `CodeMaxSteps`，`DefaultMaxRepeatedActions=4` 仅防连续重复同一动作），提前 `finish` 来自单步单动作提示、临时浏览器 runner 指令与模型决策，不是后端设置。

> 2026-12-20 Overlay 沟通需求（**H-10 / High**，草案，未实现）：用户要求让 overlay 支持 LLM 与用户沟通——模型在 overlay 输出短消息文本与简单图形（箭头/矩形/圆/线/高亮/标签/指针/可选步骤列表，锚定最新观察元素/window/screen 坐标）用于指示或交流，用户可在显式安全面板回复文本/有界快捷回复作为认证用户输入送达 agent（与原生确认/授权不同通道，绝不能自动批准或绕过确认）。因 `internal/overlay` 已有静态文档/ops/标注/光标模型、Electron main 有受信任 overlay/状态卡/指示器基础、`agentbackend` 有事件/输入队列与 additive 协议能力，本需求属既有 overlay/通信路径的 additive 扩展、核心架构不变，定为 **High**；要求含严格 schema/长度/数量/TTL/坐标上限与安全矢量/纯文本渲染（无 HTML/脚本/URL）、非焦点点击穿透/显式回复面板、自有 overlay 按 H-8 排除不入镜且 fail-closed、不泄漏敏感信息/不伪造原生确认、会话本地不落盘、additive 协议/能力与 v0.1/legacy 冻结、验收含真实任务箭头高亮/用户回复/XSS/不入镜/零回归。要求见 [`20-overlay-communication-requirements.md`](20-overlay-communication-requirements.md) 与 `14` §5.13；当前 LLM overlay 消息/图形/双向回复未实现、无真实设备验证。

> 2026-12-20 LLM 状态 overlay 需求（**H-9 / High**，草案，未实现）：用户要求在 overlay 上实时显示大模型当前状态，至少包含精确标签“等待FT”“思考中（支持时可选显示思维缩略）”“设计动作中”。因 `agentbackend` 已有粗粒度状态/事件与合并、Electron main 已有受信任状态卡/overlay 与 `setContentProtection` 排除、`agentopenai` 已有 SSE delta 解析与 TTFT 计时，本需求属既有状态/overlay 路径的 additive 阶段事件与展示扩展（不改核心架构），定为 **High**；要求含状态机/事件映射与限频无闪烁、可信数据源、可选摘要仅在 provider 提供时显示且脱敏/截断/可关闭/不伪造（`reasoning_effort:none` 仅显示“思考中”）、overlay 非焦点/点击穿透/不入镜（H-8）、不泄漏敏感信息、additive 协议/能力与 v0.1/legacy 冻结、验收含真实设备标签切换与延迟指标。要求见 [`19-llm-status-overlay-requirements.md`](19-llm-status-overlay-requirements.md) 与 `14` §5.12；当前细分阶段事件/overlay 展示/思维缩略未实现（现有状态卡仅粗粒度），无真实设备验证。

> 2026-12-20 显示器捕捉需求（**H-8 / High**，草案，未实现）：用户要求支持显示器捕捉并忽略本程序自带 overlay 显示。首期主显示器帧复用现有 helper WGC 主屏采集与图片/观察路径（不要求 WebRTC/`<video>`），作为模型视觉上下文（含 M-7 桌面鼠标开窗）；Skydive 自有 overlay（指示器、状态卡、agent 光标/标注/停止浮层、连接/toast、自有授权/确认对话框）必须通过 `WDA_EXCLUDEFROMCAPTURE`/`setContentProtection` 等排除并经真实 WGC 像素验证，失败时 fail-closed，底层真实应用内容保持可见；采集授权/指示器/受保护目标/无落盘/能力诚实不变。因复用既有 WGC 采集与 overlay 排除机制、架构不变，定为 **High** 而非 Major（多显示器/窗口/桌面范围扩展仍为 L-2）。要求见 [`18-display-capture-requirements.md`](18-display-capture-requirements.md) 与 `14` §5.11；当前 `images.pull` 仍 0 帧、模型可见显示器帧未实现，能力保持 `unavailable`/`degraded`。

> 2026-12-20 桌面鼠标开窗需求（**M-7 / Major（架构变更）**，草案，未实现）：用户要求允许 LLM 用真实鼠标操作打开尚未运行/未打开的程序与窗口（桌面快捷方式/任务栏/开始菜单/应用菜单），而不是调用 `launch_app` 或 shell/脚本。因当前实时仅观察固定 `--window-id` 窗口且只允许窗口内动作，`method:"global"`/全局指针被拒/禁用，无桌面观察与自由鼠标/窗口重绑，需要桌面/窗口集合观察、系统级指针控制、点击后新窗口发现/重绑、安全/确认/接管清理与独立能力协商，按 **Major（架构变更）** 而非 High 记录。要求见 [`17-desktop-mouse-window-opening-requirements.md`](17-desktop-mouse-window-opening-requirements.md) 与 `14` §5.10；当前未实现、能力 `unavailable`，v0.1 与旧路径不变。

> 2026-12-20 组合键需求（**M-6 / Major（架构变更）**，草案，未实现）：用户要求必须支持组合键；因实时 `press_key auto` 仅 posted `WM_KEYDOWN/WM_KEYUP` 无法携带修饰键、实时模式拒绝 `method:"global"`（`safety/global_input_disabled`，`globalInput=unavailable`），需引入硬件级键注入路径并配套目标/前台/UIPI 校验、修饰键释放保证、风险分类/确认、held-input 接管与 additive 能力协商，故标记为 **Major（架构变更）** 而非 High。要求见 [`16-batched-input-requirements.md`](16-batched-input-requirements.md) §2.6 与本文件对应进度说明；当前实现仍不支持实时组合键，能力保持 `unavailable`，v0.1 与旧路径不变。

> **设计北极星 / 目标层次（2026-12-20 强调）**：本项目的首要设计目标是让 **LLM 像真人一样操作电脑**——真实键盘输入（打字、按键序列、组合键）、移动/使用鼠标（移动、点击、拖拽、悬停）操纵真实桌面/窗口 UI（包括通过桌面 UI 打开程序/窗口、观察显示器画面），在用户授权与既有安全/确认边界内进行。当前基于窗口/元素解析 + UIA 观察的策略（`observe` 快照/元素/窗口内动作）快速可靠，应保留并持续优化，但它只是实现该目标的**加速器与子集**，不是产品边界或最终目标；UIA/窗口解析缺失不得作为排除合法真人式 UI 操作的理由。下一阶段的批量动作（16）、M-6 组合键、M-7 桌面鼠标开窗、H-8 显示器捕捉（忽略自有 overlay）都是朝该目标推进的步骤，须显式能力协商/受保护确认/UIPI/用户接管与诚实 `unavailable`；当前实时构建仍以窗口/元素 UIA 为主路径，M-6 组合键、M-7 桌面观察/点击切片、M-5/H-8 Image Tap 直传帧与 H-9/H-10 overlay 已实现纵向切片（限制见上），窗口策略不废弃；验收/评估需包含真实真人式键鼠任务流。

> **2026-12-20 High+/Major 实现与真实验证进展（覆盖上文早期“未实现”表述）**：已完成纵向切片并真实验证——M-6 组合键（`rtcore` 严格 chord 校验、`runtime.ps1` 专用 `Send-KeyChord`/`SendInput` + 前台/完整性/UIPI 校验与 `finally` 修饰键释放、能力 `actions.keyboard.chords`、风险确认）；M-7 桌面观察/`desktopPoint` 点击切片（observe `scope:"window"|"desktop"|"auto"` 桌面快照、有界窗口发现、provider schema、能力 `desktop`/`observe.scopes`、kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` 默认 available，与草案 17 默认关闭不同）；H-1 helper 实际缩放/限帧/`capture.configure` 与 runtime v0.2 `media.start`/`media.configure` 下发；H-5 `runtime diagnostics [--json]`（`ocu.runtime.diagnostics.v1` 脱敏）；M-5/H-8 native helper WIC JPEG `image_tap` + `images.pull` 有界 base64 直传（`media.images.tap`、`chunkedResourceSupported:false`、`overlay_exclusion_unverified`）；H-9/H-10 阶段事件（`waiting_ft`/`thinking`/`designing_action`、可选真实 reasoning 摘要）与 Electron `llm-status-overlay`/`llm-message-overlay`/回复面板（`overlay.status`/`overlay.show`/`ui.overlayReply`、能力 `overlay`）。真实验证：`real-model-image-20261220-054421` passed（`imagesReceived=2`、受保护确认 allow 后点击 delivered、turn 18.97s）；`real-overlay-20261220-054924` passed（CDP 捕获状态 overlay 文本切换与消息 overlay/回复面板控件、host ok/done、2 provider steps、turn 15.66s）；M-6 直接 PS fixture `Ctrl+A`/`Ctrl+Shift+E` delivered（`MapVirtualKey` 修复后；`Ctrl+Alt+E` 未被 WPF PreviewKeyDown fixture 观察到，疑似 AltGr/系统键语义）；M-7 probe desktop observe 5120x1600/26 窗口/79 元素，`desktopPoint` click delivered ok；H-1 `media.configure {50,5,2}` `appliedToCapture=true`/actual 1280x800/limitations `[]`（`measuredFps` 仍缓存 0 待补）。静态验证：Go build/vet/gofmt、全量 internal、legacy golden、Node 85/85、supply 87、native 142 checks、脚本语法/`git diff --check` 全部通过。限制保持诚实：M-7 完整 LLM 开始菜单/任务栏/UWP 开窗与 hover/drag 未实现/验证且默认策略待评审；H-8 chunked resource 未接线、自有 overlay 真实 WGC 像素排除未验证；H-9/H-10 真实用户点击回复端到端未测、元素锚点仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点（2026-12-20 起 runtime 解析 frame）、畸形 `show_overlay` 参数 robustness 测试缺口；硬件 MFT 仍 degraded、H-6 交互式 CI 仍缺。详见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.14 与 [`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)。

> **2026-12-20 追加（H-1/H-6）**：H-1 新增 `helperipc.Helper.MediaStatus`（只读 `media.feedback`）并由 runtime `handleMediaState` 在 streaming 时以 500ms 超时刷新缓存 `actual`/`droppedFrames`；probe `media-probe-1797720037962` 在 streaming 时 `media.state` 报告实时 `measuredFps=7`、`imageTapEncoded=7`、`imageTapDropped=29`（此前缓存 0），configure 后 `images.pull` JPEG 1280x800（39,470 字节 quality15 重编码，limitations `chunked_resource_not_wired`/`overlay_exclusion_unverified`/`image_reencoded_for_control_budget`），post-configure 快照 `measuredFps` 恰为 0，不宣称 configure 后 FPS 非零；`go test ./internal/helperipc ./internal/runtimecmd` 与 `go build` 通过。H-6 新增 `.github/workflows/windows-interactive-e2e.yml` 手动 `workflow_dispatch` 自托管交互桌面 E2E workflow 骨架（构建 native helper/runtime/host/Electron，运行 e2e/actions-text/protected-negative 4 模式/real-model，`OCU_MODEL_API_KEY` secret 注入 env，上传证据 artifact），LF/无 tab 静态检查通过但**尚未在 GitHub/自托管 runner 或本地实际执行**，实际交互式 CI 运行待专用解锁桌面 runner。M-7 probe 标识 `desktop-probe-1797719598160`（desktop observe 5120x1600/26 窗口/79 元素、desktopPoint click delivered ok、`no_window_observed` wait0）与 M-6 细节（press_key chord action delivered、MapVirtualKey 修复后直接 PS fixture `Ctrl+A`/`Ctrl+Shift+E` delivered、`Ctrl+Alt+E` 未被 WPF PreviewKeyDown 观察到）补充见 [`14-requirements-priorities.md`](14-requirements-priorities.md) §5.14 与 [`20261220-0730-skydive-high-major-implementation.md`](../../histories/2026-12/20261220-0730-skydive-high-major-implementation.md)。

> **2026-12-20 追加（overlay 呈现修复与回复/像素排除 E2E）**：`clients/electron/src/main.js` 新增 `waitForWebContentsLoad`（`isLoading() || !getURL()` 视为加载未完成，待 `did-finish-load` 再呈现），修复 LLM 回复/状态/消息窗口偶发隐藏；新增 `scripts/tests/skydive/overlay-reply.mjs`（runtime serve + UI-only Electron + v0.2 controller + `overlay.show` + CDP 点击显式回复面板，ack/文本/stop/ignore 均转发 `notifications/user_reply`，无 consent/decision；连续 3 次通过，证据目录 `overlay-reply-2026-12-19T22-54-23-322Z` 等）与 `overlay-exclusion.mjs` + `windows/compare-jpeg-region.ps1`（真实 WGC image-tap 下 H-9 状态 overlay 与 H-10 消息 overlay 对应区域像素零变化、底层 fixture 保持明亮，证据 `overlay-exclusion-2026-12-19T22-54-29-570Z`）。据此关闭“真实用户点击回复（runtime/Electron/UI 层）”与“状态/消息 overlay 真实 WGC 像素排除”缺口；仍保留诚实限制：**全部自有 overlay 像素矩阵未完成**（状态卡/回复面板/agent 光标/标注/停止等，runtime `overlay_exclusion_unverified`/`overlayExclusion:"unverified"` 保守保留）、chunked resource 未接线、host 真实模型回复打断路由未单独 E2E、H-6 自托管交互式 workflow 未实际运行、M-7 完整开窗流程与 hover/drag 未实现/未测试、M-6 `Ctrl+Alt+E` 未被 WPF PreviewKeyDown 观察到、H-2 硬件 H.264 MFT 仍 degraded。静态检查：`node --check` main.js/两个 `.mjs`、`compare-jpeg-region.ps1` parser 0 errors、Node 85 pass/0 fail、`git diff --check` exit 0（无 Go 改动）。详见 [`20261220-0750-skydive-overlay-reply-exclusion-e2e.md`](../../histories/2026-12/20261220-0750-skydive-overlay-reply-exclusion-e2e.md)。

> **2026-12-20 追加（M-7 窗口发现/重绑 E2E 与桌面图标预算/双击修复）**：`runtime.ps1` `DesktopMaxElements` 120→256 + `DesktopMaxIconElements=160`（desktop root 获 `min(160,max(8,maxElements-64))` 元素，实机 observe 139 元素含 index 105 桌面快捷方式）；桌面多击在初始命中校验后不再逐击重新 `Get-DesktopHitInfo`，多击间隔 50ms（`desktop-window.mjs` 双击 WPF fixture 得 `doubleClicks=1`/`verifyClicks=0`、`ok/delivered`）；WPF fixture 新增 `-ChildTitle`/`openWindowButton`/`openClicks`/`doubleClicks`/`PreviewMouseDoubleClick`（旧按钮 index 不变，`actions-text` 仍通过，证据 `actions-text-m7-20261220-071335`）。新增 `scripts/tests/skydive/desktop-window.mjs` 真实通过（证据 `desktop-window-2026-12-19T23-12-31-612Z`）：`desktopPoint` 点击观察按钮后 `windowDiscovery.status=window_found`/`newWindow=true`/`foregroundChanged=true`/`windowTitle=OCU M7 Child Window`/`boundWindowId`，`observe scope:auto` 重绑 `binding.source=desktop_discovery` 并返回 elements/text，fixture `openClicks=1`，清理通过。**限制**：该机桌面图标隐藏（`HideIcons=1`）、任务栏自动隐藏且被全屏 Edge 覆盖、Start 菜单受 cloaked/Start11 影响，经桌面图标/开始菜单/任务栏/UWP 真正打开未运行程序的完整 LLM 鼠标开窗流程仍未验证；hover/drag 未实现；默认 available + kill switch 策略差异待评审。静态/回归：`node --check` 新脚本、`runtime.ps1`/`wpf-fixture.ps1` parser 0 errors、`go build ./...`、`go test ./internal/runtimecmd ./internal/rtproto` 重跑通过（首次合并运行有一次既有 `TestV2DesktopClickValidationAndRefusals` 3s wait 瞬态超时，单测/完整包重跑通过）、Node 85/0、`actions-text` E2E、`git diff --check` exit 0。详见 [`20261220-0715-skydive-m7-window-discovery-e2e.md`](../../histories/2026-12/20261220-0715-skydive-m7-window-discovery-e2e.md)。

> **2026-12-20 追加（overlay 加载追踪加固与真实模型回复路由 E2E）**：`clients/electron/src/main.js` 新增 `trackWebContentsLoad(win)` 在 `loadFile()` 前挂载并记录 `did-finish-load` 标志，`waitForWebContentsLoad` 检查该标志（状态/消息/回复窗口），替换 `isLoading()/getURL` 启发式以消除导航开始间隙的窗口隐藏竞态；`overlay-reply.mjs` 修复后连续 4 次通过（`overlay-reply-2026-12-19T23-24-06-469Z`/`...23-24-18-343Z`/`...23-24-30-369Z`/`...23-24-42-116Z`），其就绪改等 `dataset.surface==='llm-message-reply'` + 控件 enabled、可见性改查 OS 窗口列表可见标题 `回复模型`（透明置顶消息 overlay 可使 `visibilityState=hidden` 而 Windows 窗口可见），隐藏检查验证无可见 `回复模型`/`模型消息` 窗口；`overlay-exclusion.mjs` 等待 `dataset.surface` 后复验通过（`overlay-exclusion-2026-12-19T23-26-00-498Z`）。新增 `real-model-overlay-reply.mjs` 真实模型（DeepSeek V4.1 Flash/OpenCode Go）E2E 验证 host 回复路由：模型 `show_overlay` → 点击回复面板发送 `ACK_RECEIVED` → `notifications/user_reply` → host `EVENT user_reply kind=text`/`EVENT turn_superseded` → 新 turn `finalAnswer=ACK_RECEIVED`；证据 `real-overlay-reply-2026-12-19T23-25-19-589Z` `passed=true failedChecks=[]`（`turnsStarted=2`/`turnsCompleted=1`/`turnsSuperseded=1`/`providerSteps=6`/`imagesRequested=2`/`imagesReceived=2`/`consentsRequested=0`，清理通过）。仍开放：host 标准排队/非中断回复策略未单独测试；模型被打断后重复 `show_overlay` 数次才 finish（可选提示词收紧）；H-8 chunked resource 未接线、完整自有 overlay 像素矩阵未全部采样（`overlay_exclusion_unverified` 保守保留）、H-2 硬件 MFT degraded、H-6 自托管 workflow 未实际运行、M-7 全桌面快捷方式/开始菜单/任务栏/UWP 开窗与 hover/drag 未验证/未实现、M-6 `Ctrl+Alt+E` WPF 观察限制。详见 [`20261220-0750-skydive-real-overlay-reply-routing.md`](../../histories/2026-12/20261220-0750-skydive-real-overlay-reply-routing.md)。

> **2026-12-20 追加（v0.2 有界 chunked 图片资源 `images.chunk` 已接线）**：`internal/rtproto` 新增 `ImageResourceChunkBytes=16<<10`、严格 `ImageChunkParams`/`DecodeImageChunkParams`，能力 `chunkedResourceSupported:true`/`chunkedResourceMethod:"images.chunk"`/`chunkedResourceChunkBytes:16384`，移除 `chunked_resource_not_wired`（limitations 保留 `overlay_exclusion_unverified` 等）。runtime `rtV2State.imageResource` 保存单个最新 session-local 资源（30s TTL；reset/config/media.stop/media lost/pause/session clear 清除）；`images.pull` 仍优先在 64KiB 内直接 base64，单帧超预算时返回 manifest + 空 chunks + `resource` 描述符（保留精确 JPEG 字节/元数据，不再强制重编码；仅 `PlanImageTransfer` 失败时保留 `image_reencoded_for_control_budget` 回退）；新增 v0.2-only `images.chunk` RPC（16KiB 原始块，错误/过期/被替换/清除返回 `images/unavailable`）。adapter 校验 descriptor/manifest、拒绝混用 frames/resource 或 inline chunks/resource、顺序拉块校验元数据并复用严格 `decodeChunkedFrames` 组装（单请求 ≤4096 块）。真实证据：`media-probe-1797723277443` 真实 WGC 1280x800@50% 返回 manifest+resource（`chunks:[]`，limitations 仅 `overlay_exclusion_unverified`）；`real-model-chunked-20261220-073505` `passed=true failedChecks=[]`（DeepSeek V4.1 Flash `imagesRequested=2/imagesReceived=2`、`actionsSubmitted=1` 受保护点击 delivered、`consentsRequested=1`、`turnDurationMs=17440.758`、`image_requests=2`/`image_total_ms=35.535`、TTFT 3790.040/3298.731ms、fixture clicked），验证真实模型/runtime/adapter chunk 获取端到端。检查：`gofmt -l internal cmd` 0、`go build ./...`/`go vet ./...` exit 0、全量 `go test ./internal/... -count=1 -timeout 240s` 通过、legacy `TestLegacyMCP` ok、`git diff --check` exit 0。剩余限制：完整自有 overlay 像素矩阵未全部采样（`overlay_exclusion_unverified` 保守保留）、direct base64 仍用于可装入预算、单 session 仅最新资源/30s TTL/≤4096 块、多显示器/窗口/桌面范围扩展仍 L-2；其他未闭环（H-2 硬件 MFT degraded、H-6 workflow 未实际运行、M-7 完整开窗/hover/drag、M-6 `Ctrl+Alt+E` 语义、H-10 重复 overlay/标准排队策略）不变。详见 [`20261220-0740-skydive-chunked-image-resource-transport.md`](../../histories/2026-12/20261220-0740-skydive-chunked-image-resource-transport.md)。
>
> **2026-12-20 追加（M-7 hover/drag、M-6 组合键 E2E、H-8 自有 overlay 矩阵与 H-6 静态校验）**：M-7 桌面 hover/drag 已实现并真实验证（仅 `desktopPoint`/`desktopElement`，`method` 仅 `auto`；hover `durationMs` 0–5000 默认 300；drag 必填 `toX`/`toY`、`button` left/right/middle 默认 left、`durationMs` 1–5000 默认 400；drag 起止点有 preflight + 受保护目标确认 + 复核；`waitForWindowMs`/窗口发现仍仅 click）；证据 `desktop-window-2026-12-20T05-10-17-603Z` 13 项 checks 全 true，hover enter=1，drag start/move/complete=1/20/1（`{253,265}`→`{353,265}`）。M-6 新增真实组合键 E2E `scripts/tests/skydive/chord-action.mjs`（证据 `chord-action-2026-12-20T05-08-10-352Z`：`ctrl+a`/`ctrl+shift+e` delivered，`ctrl+alt+k` 被 WPF fixture 观察为 `chord_match`/`chordCount=1`）；`Ctrl+Alt+E` 未被 WPF `PreviewKeyDown` 观察到并非 runtime 缺陷，而是本机预装 Everything 的全局热键抢占前台（runtime 安全拒绝并释放按键），属环境冲突。H-8 `overlay-exclusion.mjs` 自有 overlay 像素矩阵已扩展（全屏 WPF fixture；采样 H-9 状态 overlay、H-10 消息 overlay + 回复面板、经真实 renderer toggle 的状态卡与采集指示器）；证据 `overlay-exclusion-2026-12-20T05-42-54-699Z` 19 项 checks 全 true，所有采样区域 `avgChannelDiff=0`/`changedPct=0`，指示器区域 avg luma 250.73（明亮 fixture，非深色指示器）；agent 光标/标注/停止 overlay（Electron host 未实现，`internal/overlay` 为静态领域）与原生授权/确认对话框（采集开始前或暂停时显示）仍未采样，`overlay_exclusion_unverified` 保守保留。H-6 `.github/workflows/windows-interactive-e2e.yml` 静态校验通过：YAML 可解析（1 job、12 steps、`runs-on: [self-hosted, windows, interactive-desktop]`），引用的版本文件、构建脚本、包目录与 4 个 E2E 脚本均存在、脚本参数受支持，LF/无 tab，`OCU_MODEL_API_KEY` 仅经 `secrets`→env 注入且无内联密钥；**尚未在 GitHub 自托管交互 runner 实际运行**。经桌面快捷方式/开始菜单/任务栏/UWP 打开未运行程序的完整 LLM 流程仍未验证（该机 `HideIcons=1`、任务栏自动隐藏且被全屏 Edge 覆盖、Start11/cloaked 表面）；硬件 H.264 MFT 仍 degraded（`h264_sw`）。
>
> **2026-12-20 追加（H-8 自有 overlay 矩阵完成）**：agent 光标/标注/停止 pill 已实现（Go runtime `cursor.move`/`cursor.stop`/`overlay.annotate`/`ui.stop` 生产者 + Electron 参考宿主），真实 WGC image-tap E2E `overlay-exclusion-2026-12-20T08-16-34-467Z` PASSED=true、31/31 checks，三表面区域零差异（停止 pill 点击驱动 media streaming→stopped）；`media.images.tap.overlayExclusion` 由 `"unverified"` 改为 `"partial"`，limitation 代码 `overlay_exclusion_unverified` 兼容保留，残余限制（光标轨迹未逐像素采样、停止 pill 真实鼠标命中/不激活未验证、失败关闭路径仅单测、多显示器/混合 DPI 为 L-2、采集暂停期间的原生授权/确认对话框）不变。

## 1. 设计边界与不可破坏约束

- **MVP 基线冻结**：`skydive-mvp-2026-12-20` 保留当前 Windows 实时闭环（runtime、native helper、Electron 参考宿主、v0.1 协议与测试）；已知限制见 [`../exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md) 与性能基线 [`baselines/2026-12-19-mvp-windows.json`](baselines/2026-12-19-mvp-windows.json)，不得把已知限制伪装为已闭环。
- **旧路径零回归（硬约束）**：`mcp` / `call` / `snapshot` / `doctor` / JS REPL 默认行为与输出保持兼容；兼容模式不启动 helper、不采集、不监听端口。
- **平台与部署**：Windows 优先；单用户、单交互桌面、单 runtime、单 session；S1 已按用户决定豁免（RTC 仅本机 loopback 设计，不宣称强隔离）。
- **安全不变量**：采集授权、指示窗/原生确认对话框像素排除、受保护目标确认、一次性挑战与 digest、实时模式禁用 global 输入、UIPI 边界、`setContentProtection` 与无默认媒体落盘均不得弱化。
- **诚实能力上报**：未实现/未协商能力必须返回 `unavailable` 或明确错误，并保留原因；不得伪报或静默降级。
- **版本与协议纪律**：`13-protocol-v0.1.md` 保持冻结；新增字段、方法、能力协商与资源传输进入新协议版本/扩展草案并附测试向量，不修改已接受 v0.1 语义。不复制私有事件/动作协议。
- **实现范围纪律**：本阶段只做 Windows 受控任务所需的最小完整链路；不做模型训练/托管、账号/计费/云同步、Remote Desktop、录制库或未受安全门控的任意直接 OS 输入。真人式键鼠操作是设计北极星（见上），通过受控/可协商的后续能力（M-6/M-7/H-8 等）逐步落地，不等于放开无约束全局注入。

## 2. 下一阶段需求（设计必须覆盖）

### 2.1 MR-3 / M-5 图片优先感知（Major，先做框架设计）

| 编号 | 需求 | 关键约束与验收要点 |
| --- | --- | --- |
| IMG-1 | **独立图片感知路径（Image Tap）** | 不依赖 WebRTC/DataChannel/Electron `<video>`；从同一已授权采集源（主屏 WGC，未来 scope）生成下采样静帧（JPEG 默认、PNG 可选，格式/质量/最大尺寸待设计定案）；过渡方案可解码 H.264 帧，但不得要求视频轨存在。每帧携带 `frameId`、`ptsUs`/采集单调时间、`geometryRevision`、`sourceWidth/sourceHeight`、`imageWidth/imageHeight`、`scalePercent`、格式与元数据。 |
| IMG-2 | **有界内存图像缓冲** | 每 session 一个内存环形缓冲；写入速率由 `bufferMinFps` 控制且 `bufferMinFps <= maxFps`；上限 `maxBufferImages`、`maxBufferBytes`（可选最大帧龄）；超限淘汰最旧并计数；不阻塞采集/控制/取消；绝不默认落盘；session 停止/结束/抢占时清理并防止跨 turn 泄漏。 |
| IMG-3 | **Turn-gated Pull 取图** | 模型/Host turn busy 期间帧只进缓冲，不自动追加/推送；只有显式取图请求或下一步上下文构建点才返回 `latest`/`lastN`（可扩展时间窗/`sinceFrameId`）；响应遵循消息预算与专用资源/分块路径，禁止把整图高频 base64 广播到 `ocu.control`。 |
| IMG-4 | **用户新输入与抢占** | 支持 `interrupt`（建议默认）与 `queue` 并写入约定；`interrupt` 取消当前 turn/模型生成、按现有安全边界取消动作（不自动重放、失效确认挑战、释放占用输入）、新 turn 使用最新上下文/最新图片；`queue` 在安全边界后处理且新输入优先于缓存帧；两种模式均淘汰过期图片/挑战并在状态中报告。 |
| IMG-5 | **协议与可协商能力** | 图片配置、取图、缓冲状态、能力标识进入后续协议版本/扩展草案（如 v0.2）；未协商客户端保持原视频行为，调用图片接口返回明确 `unavailable`/错误；提供 Go/Node 共享向量与兼容测试。 |
| IMG-6 | **坐标一致性与动作校验** | 图像坐标必须按同帧元数据（原始/输出尺寸、窗口边界、`scalePercent`、`geometryRevision`）在边界一次性换算；动作仍按新鲜 `observe`/`snapshotId`/`actionDigest` 校验，不得用图片绕过目标身份、几何版本或安全门禁。 |
| IMG-7 | **隐私、外发与安全** | 图片发往用户配置的模型提供方属于明确数据外发：仅用户显式配置/启用时上传，绝不自动启用；受保护目标窗口出现在画面时的遮罩/暂停/确认/排除策略必须在安全设计 ADR 中定案，默认不得把敏感画面发给模型；图片/状态卡等新 UI 必须沿用并复测 S2 像素排除（指示窗预显示 + `setContentProtection` + 确认期间暂停采集），未复测前不得宣称图片路径满足安全前置。 |

**验收口径（设计阶段需能测试）**：图片专用（无原生视频）适配器在真实 runtime 上跑通 busy 期间缓冲、显式 `latest`/`lastN` 取图与完整元数据、超限淘汰计数、`interrupt`/`queue` 行为、无磁盘写入与 session 后清空、未协商时 `unavailable`、安全像素排除采样通过。

### 2.2 MR-2 / H-1 成本控制（High，与 MR-3 统一采样管线）

| 编号 | 需求 | 关键约束与验收要点 |
| --- | --- | --- |
| COST-1 | **`scalePercent` 手动线性缩放** | 整数百分比，建议范围 10–100、步进 5、默认 100（范围/取整待协议草案确认）；**50% 表示宽高各为原来的 50%**（1920×1200 → 960×600，像素数 25%），保持宽高比，固定奇数取整规则；视频与图片路径统一适用；每帧上报源/输出尺寸、`scalePercent` 与几何版本。 |
| COST-2 | **`maxFps` 强制限帧** | 整数 1–30；同时在采集编码侧与投递侧节流；丢弃/抽取最旧帧，不排队积压、不突发、不回放旧帧伪装帧率；配置变更生效时触发关键帧/新几何元数据；无法达到请求值必须如实报告实际值与 `degraded` 原因。 |
| COST-3 | **配置面与可观测性** | 会话级手动配置（主机 UI/CLI/API），可在 `media.start` 指定或运行期调整（具体接口形式待协议草案定案）；返回 `requested`/`actual`；`media.state`、`frame.meta`、图片元数据、`capabilities` 与指标暴露有效值、实际 FPS、丢弃计数；`bufferMinFps > maxFps` 必须拒绝或夹取并报告，不静默忽略。 |
| COST-4 | **安全边界不降级** | 下采样/限帧不降低采集授权、指示器、确认对话框/受保护目标、UIPI 或像素排除要求；暂停/停止后不产生新帧且不积压；同一 `CaptureGrant`/scope/session/epoch 约束不变。 |

**验收口径**：源 1920×1200、`scalePercent=50` 的图片元数据/尺寸为 960×600（或约定取整）；`maxFps=5` 在 10 秒窗口交付 ≤5 帧/秒（允许起始 1 帧误差）且无队列突发；冲突配置被拒绝或报告；`media.state`/`frame.meta` 与实际一致；动态调整后新帧生效且旧几何失效；停止/降级无帧输出。

### 2.3 MR-1 最小 Agent 后端（Medium，依赖 MR-3/MR-2）

| 编号 | 需求 | 关键约束与验收要点 |
| --- | --- | --- |
| AGT-1 | **受信任本地最小后端** | 位于受信任本地侧（不在 Electron renderer，不接触未授权 pipe/token），只通过运行时公开接口使用 `observe`、图片/视频上下文、动作流与安全确认；不直接调用 PowerShell/helper/OS 输入；与“外部 Host/agent 可接入”定位并存。 |
| AGT-2 | **可替换模型适配与最小循环** | 定义最小 `AgentBackend` 契约：用户输入/取消、模型提供方配置（本地或远端）、按步骤请求视觉上下文、提交结构化动作、订阅会话/确认/错误事件、上报状态与用量、退出清理；默认图片优先（模型不支持原生视频时不要求视频轨）；循环为观察/请求图片 → 动作或结束 → 观察结果/错误 → 继续或结束。 |
| AGT-3 | **安全与资源纪律** | 凭据仅本地配置/环境读取，不写日志、状态卡片、renderer 或错误；写动作不自动重放；受保护目标必须等待真实 UI 确认；采集授权拒绝/超时不得自行重试绕过；取消/抢占遵循 MR-3 语义；遵守成本控制与图片缓冲上限。 |

**验收口径**：用可脚本化的模型适配器在真实 runtime + fixture 上完成“用户请求 → 观察/取图 → 点击安全 fixture → 确认结果 → 结束”全流程；用户取消/新请求可停止当前 turn；需要确认时暂停等待且绝不自动批准；配置缺失/模型失败诚实报错；日志无密钥/正文。

### 2.4 MR-4 程序与 LLM 状态卡片（Medium）

| 编号 | 需求 | 关键约束与验收要点 |
| --- | --- | --- |
| CARD-1 | **双域状态** | 程序/runtime：停止/监听/attached/streaming/capturing/paused/ended/error，会话 phase/media/encoder、生效 `scalePercent`/`maxFps` 与实际 FPS、图片缓冲占用/上限、最近错误码；LLM/agent：未配置/unavailable/idle/thinking/requesting_images/acting/awaiting_consent/paused/error，模型显示名（不含密钥）、turn 状态与抢占/排队提示。 |
| CARD-2 | **呈现与安全** | 紧凑置顶/可集成于采集指示窗旁；无焦点、不阻塞用户操作与确认对话框；**不提供任何批准/拒绝/绕过确认控件**；数据来自受信任侧（Electron main/后端事件）；卡片本身启用内容保护/预显示并沿 S2 像素排除方案验证不进入 WGC 视频帧。 |
| CARD-3 | **数据模型与刷新** | 版本化最小化 `StatusSnapshot`（枚举、时间戳、非敏感计数）；低频合并更新（建议 ≤5Hz）；断连/错误显示明确状态而非保持正常；未启用 agent 时显示未配置而不伪造活动；不读取密钥、完整 prompt、页面正文或凭据。 |

**验收口径**：状态切换（idle → thinking → requesting_images → acting → awaiting_consent → done/error）在卡片 250–500ms 内正确显示；无敏感信息泄漏；不拦截输入/不可审批；视频像素采样确认卡片不入镜。

## 3. 建议设计顺序（门禁）

1. **设计门 1（先定契约）**：MR-2/MR-3 的统一采样配置（`scalePercent`/`maxFps`/`bufferMinFps`）、图片 Image Tap 与传输/取图接口、v0.2/能力协商草案、安全/隐私（含受保护窗口图像策略）与测试向量；完成 ADR-0008/0009 评审并更新协议草案。
2. **设计门 2（实现前置）**：内存缓冲与 turn/抢占状态机；`StatusSnapshot`/事件模型；最小 `AgentBackend` 契约与凭据边界；像素排除验证计划。
3. **实现门（High）**：MR-2 成本控制 + MR-3 Image Tap/缓冲/取图在真实 runtime 验证，再接入 S2 像素排除回归。
4. **产品化门（Medium）**：MR-1 最小 Agent 后端接入 MR-2/MR-3；MR-4 状态卡片接入 runtime/agent 状态事件。

## 4. 初步代码设计需先确认的开放问题

| 编号 | 待定问题 | 建议默认/候选（待评审） |
| --- | --- | --- |
| Q1 | `scalePercent` 范围/步进/默认值与奇数取整规则 | 10–100、步进 5、默认 100；`roundEven` 或固定取整写入协议草案并加向量 |
| Q2 | 图片格式、质量、最大尺寸与编码位置 | helper WIC/D3D 生成 JPEG 默认、PNG 可选；过渡允许 Go 解码但需评估延迟/CPU；参数写入能力与元数据 |
| Q3 | 协议版本/能力命名与图片传输通道 | 新版本 v0.2 或可协商扩展标识；整图经专用资源/分块路径，不混入 `ocu.control` 高频 JSON |
| Q4 | 图像缓冲默认上限、淘汰/新鲜度规则及动态配置边界 | 帧数/字节/帧龄可配；超限淘汰最旧并计数；配置变更清空或保留旧帧需定义并由 `geometryRevision` 失效旧几何 |
| Q5 | turn 抢占默认值与模型取消边界 | 默认 `interrupt`，可配置 `queue`；无法真正取消的模型调用需明确资源/计费与迟到响应丢弃边界 |
| Q6 | 受保护目标图像外发策略与告知形式 | 先做遮罩/暂停/排除之一并在安全 ADR 定案；用户显式配置模型提供方时透明告知，不自动上传 |
| Q7 | MR-1 后端进程形态与模型提供方接口 | 受信任本地运行（Go 内部模块或独立受信任进程），模型提供方适配器可替换；不在 renderer 内运行 |
| Q8 | MR-4 状态卡片宿主与状态事件通道 | 复用 Electron 指示窗/受信任 main IPC 或独立无焦点置顶窗；统一 `StatusSnapshot` 低频事件，不混入控制协议高频路径 |

## 5. MVP 基线遗留（与 MR-1～MR-4 并行可见，不阻塞框架设计）

以下项目属于已冻结 MVP 的已知限制/后续加固，不得被新需求掩盖：

- 硬件 H.264 MFT 仍 `degraded`（`hw_encoder_async_not_supported`），当前使用 `h264_sw`；请求 30fps 时观察约 50fps 接收（MR-2 成本控制的设计输入）。
- 受保护目标拒绝/超时/关闭/`consent_stale` 与 `set_value`/`type_text` 真实 GUI E2E、Job Object 强杀独立验收、legacy 代表性 `tools/call` golden、`runtime status` 实时摘要、交互式 CI 仍未闭环。
- 5 分钟 QPC 联合重跑按用户 2026-12-20 决定跳过；5min decode/CPU/内存证据保留，QPC/渲染端延迟为 6 秒短场景证据。
- 真实模型测试、MR-1～MR-4 实现及新协议草案尚未开始。

## 6. 关联文档

- 优先级与新增需求全文：[`14-requirements-priorities.md`](14-requirements-priorities.md)
- 协议冻结：[`13-protocol-v0.1.md`](13-protocol-v0.1.md)；MVP 范围：[`12-mvp.md`](12-mvp.md)
- 图片优先感知 Proposed ADR：[`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md)
- 成本控制 Proposed ADR：[`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)
- MVP 执行计划与快照记录：[`../../exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md)
- MVP 性能基线：[`baselines/2026-12-19-mvp-windows.json`](baselines/2026-12-19-mvp-windows.json)
