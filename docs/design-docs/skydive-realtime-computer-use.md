# Windows 优先的 Skydive 形态实时 Computer Use MCP Runtime 指导文档

> 状态：方向指导文档（2026-12-15）。本轮只新增文档，不修改运行时代码；进入实现前应另建 execution plan 并同步架构、安全与质量文档。
>
> 平台优先级：**P0 Windows**；**P1 macOS（在 Windows 主线稳定且条件允许时再考虑）**；Linux 保持现有行为不回归，不承诺新增实时能力。
>
> 定位：把 `open-computer-use` 从“按需快照式 Computer Use MCP 服务”演进为“全双工实时 Computer Use MCP Runtime”。我们参考 Skydive 的工程原理，但**不把本项目做成 ChatGPT/Skydive 式的集成产品**，也不复制其私有协议或未公开实现。
>
> **设计北极星 / 目标层次（2026-12-20 强调）**：本项目的基本/首要设计目标是让 **LLM 像真人一样操作电脑**——真实键盘输入（打字、按键序列、组合键）、移动与使用鼠标（移动、点击、拖拽、悬停）来操纵真实的桌面/窗口 UI（包括通过桌面 UI 打开程序/窗口、观察显示器画面等），并在用户授权与既有安全/确认边界内进行；这是设计目的本身，不是附加便利功能。当前基于窗口/元素解析与 UIA 观察的策略（`observe` 快照/元素/window 内动作）快速、可靠，**应保留并持续优化**，但它只是达成真人式操作目标的**加速器与子集**，不是产品边界或最终目标；不得以 UIA/窗口解析缺失为由把合法的人类式 UI 操作排除在路线图之外，后续应以显示器帧/桌面与窗口集合观察、系统级鼠标/键盘路径（M-6 组合键、M-7 鼠标开窗、H-8 显示器捕捉、批量动作等）补齐，同时保持显式能力协商、受保护目标确认、UIPI、用户接管与诚实 `unavailable` 上报。当前实时测试构建仍只支持单窗口元素/UIA 与受限窗口内动作，组合键/鼠标开窗/显示器帧等尚未实现；窗口解析策略不废弃。

---

## 0. 核心结论

1. Skydive 的速度不只来自模型。它把本地计算机使用改造成一条**持久全双工实时链路**：连续桌面视频/音频采集、常驻 WebRTC 会话、数据通道事件协议、流式动作批次、本地即时接管与输入释放、独立光标/标注覆盖层，再叠加宿主侧的模型与推理栈优化。
2. 作为 MCP 服务，本仓库能高保真还原的是 **Skydive 的本地实时运行时**：Windows 原生连续感知与编码、WebRTC 传输、数据通道上的 MCP 控制面、流式动作调度、覆盖层、本地接管与释放、规则安全门与人工确认、轻量恢复状态。
3. 本仓库**不能也不应还原**：模型推理与 chunked prefill、语音/音频 token 化、模型驱动的两级实时安全监控、语音/聊天界面、账号计费、云端任务同步、Remote Desktop 与录制库。这些属于 MCP host、模型或推理服务层。
4. **Windows 是第一优先级。** 目标架构、媒体管线、覆盖层、物理输入接管、打包与验证首先在 Windows 落地；macOS 现有实现和资产（`ScreenCaptureKit` 经验、软件光标运动模型、Locked Use 输入监控思路、Unix socket 信任边界）作为可复用的参考，在 Windows 主线和协议稳定后按条件补齐；Linux 只保持兼容。
5. 最硬的边界在宿主侧：**标准 MCP 没有 WebRTC transport，现有 stdio/Streamable HTTP MCP 宿主通常也不消费视频轨，也不会把模型尚未生成完的工具参数流式交给服务端。** 本仓库可以同时提供服务端、客户端 SDK/桥接器、参考客户端和完整协议规范，但无法让未升级的宿主自动获得 Skydive 的端到端体感。
6. “尽力”的含义是：在 MCP 服务职责内把本地实时闭环做到高保真、可观测、可降级、诚实声明能力与限制；不靠增加 MCP 工具数量冒充实时能力，不用本地规则冒充模型安全监控，不承诺官方公布的端到端速度倍数。
7. **设计目的不是仅做窗口解析自动化**：最终目标是让模型以真人式键盘/鼠标操作电脑；窗口/元素解析 + UIA 是当前最快、最可靠的主路径与加速器，但只是所需能力的子集；当 UI 元素不可解析时，路线图应通过受安全门控的视觉/桌面/鼠标/键盘能力补足，而不是排除该类任务。

---

## 1. Skydive 原理拆解

### 1.1 官方确认的事实

依据 OpenAI 发布博客 [Meet Skydive](https://openai.com/index/meet-skydive/)（2026-12-14）、[Skydive 使用文档](https://learn.chatgpt.com/docs/features/skydive) 与 [GPT-6.1 Terra 系统卡附录](https://deploymentsafety.openai.com/gpt-6-1-terra/skydive)：

- **形态**：Skydive 是 ChatGPT 桌面端（首发 macOS）中的实时计算机使用界面，由 GPT-6.1 Terra 驱动；用户可以用语音或文字驱动跨应用操作，在用户还在描述完整任务时模型就可以开始第一步，并可在任意时刻打断、改口、接管。
- **连续感知取代截图请求循环**：不再每轮“请模型要截图 → 返回 → 再请求截图”；Skydive 把整个桌面的实时视频流持续送入模型，**动作执行期间也不停止**。语音也直接以流式音频进入模型。模型因此能感知时间流逝、界面响应和动作结果。
- **全双工与动作流**：官方说明重建了计算机使用的实现、优化了推理栈以尽可能快地流式传输音频与图像，并重建了“连接模型与电脑”的软件；动作不是一轮一个的独立调用，而是持续产生、持续执行。官方把模型速度与鼠标移动速度作为两个独立设置。
- **用户优先与可控**：用户移动鼠标或在别的应用里打字即可拿回控制权，Skydive 可等用户停顿后恢复；Stop 取消当前动作；1 秒内按两次 Esc 退出；有屏幕上的停止按钮和启动快捷键。
- **屏幕内呈现**：模型可在用户屏幕上叠加文字、简单图形、回形标注，用来指示点击位置或讲解；用户可以通过指令自定义覆盖层样式。
- **实时安全**：官方确认安全监控经过重构，采用同步运行的两级机制——更快的一级探针检查响应与电脑动作，可疑项升级到二级推理监控，在内容说出或动作发生前阻止；发送消息、永久删除等敏感动作会先暂停等待用户确认。默认不保存屏幕视频和音频；如触发安全检查，可能保留提示/语音转录、屏幕文字摘要与动作记录。
- **公开性能口径**：相对同一模型（GPT-6.1 Terra）的既有 ChatGPT computer use，官方称响应速度在 Default 档快 17 倍、Fastest 档快 26 倍；OSWorld 2.1 从约 11 分钟/任务降到约 2 分钟/任务，准确率相近。这些数字是模型、推理栈、协议与本地执行共同作用的结果，**不是 MCP 服务单方面能复现的指标**。
- **未公开**：具体推理实现、chunked prefill、调度策略、token/音频 token 格式、服务端协议、提示词模板等官方资料均未公开。它们不能作为本仓库协议设计的依据。

### 1.2 第三方静态逆向补充的本地执行面

第三方开源项目 [OpenSkydive](https://github.com/wr-web/openskydive) 对公开分发的 ChatGPT macOS bundle（其文档记录为版本 `26.1212.21740`）做了静态拆解，并区分“直接观察 `[O]`”与“推断 `[I]`”。这**不是 OpenAI 官方确认**，版本变化后可能失效，也不意味着可以直接照搬其私有协议。但它对理解本地运行时的工程结构很有参考价值：

| 层 | 第三方观察或推断 |
| --- | --- |
| 媒体采集 | macOS `ScreenCaptureKit` 持续 `SCStream` 采集；`VideoToolbox` 低延迟硬件 H.264/HEVC/JPEG 编码；麦克风与系统音频混合为 48 kHz 立体声 PCM 后编码为 Opus |
| WebRTC 传输 | 使用 libwebrtc/LiveKitWebRTC 承载视频轨、音频轨与 SCTP 数据通道；HTTPS 信令；会话预热、状态快照与重连 |
| 数据通道事件 | 结构化事件而非纯粹请求/响应 JSON-RPC：动作批次与结果、安全检查开始/结束、标注更新、状态快照、任务/记忆请求等，带 `command_id`、`batch_seq`、状态版本等关联字段 |
| 动作协议 | 紧凑的逐行文本动作 DSL（`move`、`click`、`drag`、`scroll`、`press`、`hotkey`、`text`、`sleep`、`wait`、`confirm`、`review`、`stop`、`release`、`inspect` 等）以及独立画布绘图语法 |
| 本地覆盖层 | 独立 agent 光标（多档速度策略）与标注画布：框、线、圆、折线、标签、文字、画笔、清除、多画布等 |
| 人工接管 | 物理输入监控识别真实硬件输入；用户动鼠标/键盘即中断动作、跳过后续回复、释放按住的键/修饰键/鼠标按钮/drag，并允许恢复 |
| 确认与安全 | 动作前确认与具体动作绑定；Touch ID/系统认证作为存在性证明；本地敏感应用（密码管理器、终端、浏览器等）保护列表 |
| 本地状态 | SQLite 保存任务、历史、笔记、附件与会话状态；媒体流默认不持久化，录制为可选功能；任务有状态版本与恢复机制 |

这些观察揭示的核心结构是：**本地运行时负责“感知—执行—呈现—控制—确认—恢复”，服务端模型负责“理解与决策”。**

### 1.3 速度来源拆解

Skydive 的加速是多层共同消除往返的结果，拆开后才能对应到我们的设计：

1. **感知延迟**：连续视频流取代“调用工具截图 → 编码 → 返回 → 再次请求”，且动作期间持续观察。
2. **会话延迟**：持久 WebRTC 会话与预热，避免每条指令重新建连。
3. **模型与推理延迟**：模型能力、推理栈优化、流式输入/输出与模型速度分级——**这部分不属于本仓库**。
4. **协议延迟**：动作指令持续到达并增量执行，不等完整回复结束。
5. **执行延迟**：本地输入/UI 路径、光标运动速度、后台动作路径与目标窗口适配。
6. **控制延迟**：物理输入监控在本地立即中断并释放，不等宿主或服务端指示。
7. **安全延迟**：轻量同步一级检查，只有可疑内容进入二级推理——**模型监控部分不属于本仓库**；我们能做的是低延迟确定性规则门与确认门。

一个容易忽略的工程要点：**媒体采集、界面呈现、动作执行与 AX/UIA 读取必须是独立调度单元**，不能因一次慢 UIA 调用或工具调用阻塞光标动画、连续帧或取消/释放路径。

### 1.4 可迁移的设计原则

- **设计北极星**：让 LLM 像真人一样用真实键盘/鼠标操作桌面与窗口；窗口/元素解析 + UIA 是应保留并优化的子集加速器，不是产品边界；缺失解析能力不等于排除合法 UI 操作，但所有真人式输入必须在用户授权/既有安全确认/UIPI/接管边界内，并通过显式能力协商与诚实限制上报（未实现即 `unavailable`）。
- 连续感知是默认形态，按需快照是兼容与降级路径。
- 数据通道与媒体轨道分离：控制走可靠消息，画面走媒体轨，避免把大截图塞进 JSON-RPC。
- 服务端（本地运行时）持有动作调度、取消、释放、会话状态与安全门；不把本地控制权外包给宿主。
- 用户物理输入永远高于模型输入；中断和释放必须在本地立刻发生。
- 能力与限制显式上报；旧客户端不因新协议而失效。
- 不复制私有协议细节，自定义版本化、可协商、可测试的协议。

---

## 2. 职责边界：MCP 服务 vs 宿主/模型

### 2.1 分工表

| 能力 | 归属 | 本仓库策略 |
| --- | --- | --- |
| 模型推理、chunked prefill、模型调度、权重与速度档 | MCP host / 上游模型与推理服务 | 不实现；只定义宿主需要的流式协议契约 |
| 语音识别、音频 token 化、语音合成、语音/聊天界面 | MCP host / 上游模型 | 不实现；可选上传音频轨给宿主消费，不提供对话 UI |
| 模型驱动的一级/二级实时安全监控 | MCP host / 上游安全系统 | 不实现、不冒充；只做确定性规则门、人工确认门与可插拔宿主策略 hook |
| ChatGPT 账号、订阅计费、云端任务同步、Remote Desktop、录制库 | 集成产品职责 | 不做 |
| 连续屏幕视频与可选音频的采集、编码、帧缓存 | **本仓库** | Windows 优先的原生媒体平面 |
| WebRTC 传输、信令、重连与会话恢复 | **本仓库** | 本地信令默认安全、无公网依赖；远程模式显式 opt-in |
| MCP JSON-RPC 会话、工具/资源/通知与实时扩展协议 | **本仓库** | 数据通道承载，保留 stdio 兼容 adapter |
| 结构化 AX/UIA 感知、查询、窗口/几何 grounding | **本仓库** | 现有优势，继续保留并与视频流互补 |
| 动作批次流式解析、执行调度、条件等待、取消、释放 | **本仓库** | 核心重构区；不依赖模型即可工作 |
| 光标覆盖层、标注画布 | **本仓库** | Windows 原生覆盖层优先；默认不进入模型视频流 |
| 物理输入接管、停止快捷键、暂停/恢复 | **本仓库** | 本地直接生效，不依赖宿主响应 |
| 规则安全门、确认流程、本地认证（Windows Hello 等） | **本仓库** | 默认 fail-closed；确认绑定动作摘要 |
| 轻量动作日志、恢复 checkpoint、任务/笔记资源 | **本仓库** | 可选、默认不持久化媒体；是否放入模型上下文由宿主决定 |
| Windows 签名、打包、最小权限引导与能力报告 | **本仓库** | 作为 Windows 主平台交付的一部分，不是越界做集成产品 |

### 2.2 关于 chunked prefill 等推理层概念

- 官方资料没有披露 Skydive 的具体推理实现；“chunked prefill”属于大模型推理引擎对长输入分块预填充、调度与显存优化的技术，不是 MCP 协议或客户端可实现的机制。
- 对 MCP 服务而言，能配合推理层的是：**持续、低延迟、带时序与几何元数据地提供媒体帧与结构化感知信号；以可增量解析的动作流接收输出；在本地立即执行、取消与释放**。我们不应在 MCP 协议里假装实现或模拟 prefill。
- 如果宿主/模型侧愿意做流式和实时消费，宿主应保证：持续消费视频/音频轨、在生成过程中把动作输出切片送入扩展方法、在用户打断时取消生成并把用户输入重新送入模型。这是宿主升级项，不是本仓库能单方面完成的。

### 2.3 在 MCP 服务边界内“尽力”的定义

- **必须做到**：Windows 本地实时闭环完整（采集推流、控制面、流式动作、覆盖层、接管/释放、规则确认门、恢复与诊断），标准 MCP 兼容路径不回归，能力与限制可被客户端准确发现。
- **尽量做到**：可选音频轨、标注样式与多画布、更完善的本地任务/记忆资源、原生 UIA 热路径、低延迟预暖与自适应码率。
- **不假装做到**：模型实时观看视频后的理解速度、模型级安全泛化、chunked prefill、ChatGPT 式对话界面、云端同步；也不宣称达到 Skydive 的 17×/26× 指标。
- **无法单方面做到**：未升级 MCP 宿主的端到端实时体感。必须明确：我们交付“实时 MCP Runtime + 协议 + 参考客户端/SDK + 兼容桥”，宿主接入扩展后才形成完整体验。

---

## 3. 当前仓库基线与差距（Windows 第一视角）

### 3.1 已有骨架

- **平台运行时**：`apps/OpenComputerUse`（Swift/macOS）、`apps/OpenComputerUseWindows`（Go/Windows，内嵌 PowerShell UIA bridge）、`apps/OpenComputerUseLinux`（Go/Linux，AT-SPI2 + X11/portal）。三端暴露核心工具：`list_apps`、`get_app_state`、`click`、`perform_secondary_action`、`scroll`、`drag`、`type_text`、`press_key`、`set_value`；macOS 还包含 `query`、`select_text`、`list_windows`，Windows 包含 `list_windows`。
- **共享核心**：`packages/OpenComputerUseKit` 提供 MCP stdio 服务、工具分发与调度、AX/窗口快照、输入模拟、软件光标覆盖层等（Swift）。
- **Codex 插件/JS REPL**：`plugins/open-computer-use` 与 `scripts/node-repl/` 把原生 MCP 包成持久 Node.js REPL，只暴露 `js` / `js_reset`，提供 `cua.getApp` 等异步 app-bound API、超时重建、循环/卡住检测、settle-aware polling；`ocu js` / `ocu repl` 也可用。
- **当前 MCP 语义**：JSON-RPC 2.0 逐行 framing；方法包括 `initialize`、`notifications/initialized`、`notifications/turn-ended`、`ping`、`tools/list`、`tools/call`；处理 `notifications/cancelled`（排队请求移除；已开始动作完成后丢弃响应），通知不回复；stdout 仅用于协议。
- **现有视觉层**：macOS `SoftwareCursorOverlay.swift` 已有软件光标运动模型、点击脉冲、窗口锚定与 `turn-ended` 清理；`experiments/CursorMotion`、`experiments/StandaloneCursor` 保存了运动模型实验。
- **测试与分发**：三端大量 unit/smoke/fixture 测试；npm 跨平台包、多宿主安装脚本、`ocu capabilities`。

### 3.2 Windows 的真实起点（主战场）

Windows 是首要支持平台，但当前 Windows runtime 距离实时形态比 macOS 更远，需要正视现状而不是直接照搬 macOS：

- **语言与 UIA 架构**：Go `.exe` 为主边界，通过内嵌的 `runtime.ps1` 使用 Windows UI Automation / Win32 window message；已有预热 bridge（`prewarmed_bridge.go`）降低冷启动，但仍受 PowerShell/.NET 序列化、进程边界与单次调用模型影响，不适合承担连续媒体、高频光标动画或实时取消。
- **输入默认非侵入**：默认 UIA 优先 + 窗口消息；`click`/`scroll`/`drag` 等按场景回退；真实指针/真实按键通过 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1` 显式 opt-in，`type_text` 不提供 global fallback；组合键窗口消息会退化为单键，因此默认拒绝、需全局路径。真实输入用 `SendInput`，发送前校验进程/窗口/几何/前台/命中，UIPI 完整性级别更高时 fail-closed，异常时释放本次按下的键/按钮。
- **截图而非连续媒体**：`PrintWindow(PW_RENDERFULLCONTENT)` 抓目标窗口，DPI 感知与物理像素坐标已有验证；但硬件加速、受保护或特殊表面可能返回空白/不完整内容，窗口遮挡、最小化、cloaked 有明确拒绝或图像省略逻辑；目前没有 `Windows.Graphics.Capture` / DXGI Desktop Duplication、Media Foundation 硬件编码与连续帧管线。
- **覆盖层缺失**：macOS 有软件光标与标注基础（标注也尚未实现），Windows 没有原生透明覆盖层、agent 光标或标注画布；质量文档已把视觉覆盖层列为 Windows TODO。
- **接管与释放**：当前只在单次调用/异常路径内释放本次输入；没有跨调用的物理输入监控、held-input 集中表、用户接管状态机、Esc 两次或全局停止快捷键。
- **安全确认**：有 UIPI 检查、密码字段保护等底层安全，但缺少动作前确定性风险分级、确认暂停、一次性批准、本地认证与敏感应用策略扩展。
- **交付形态**：Windows runtime 有 Go 测试、`scripts/tests/windows-*.ps1` fixture/冒烟、npm 分发；但 installer、代码签名、最小权限引导、Apple 平台对应的完整 onboarding 尚不齐全。作为 Windows 第一优先项目，这些交付项需要在实时运行时之外同步补齐。

### 3.3 差距矩阵（按领域）

| 领域 | 当前已有 | 实时 Skydive 形态的差距 | Windows 优先下的含义 |
| --- | --- | --- | --- |
| 传输 | stdio 逐行 JSON-RPC；通知/取消/turn-ended | 无 WebRTC、媒体轨、双向实时扩展方法、服务端主动事件流；REPL adapter 尚未完整处理取消通知 | Windows 控制面与 SDK 先行定义协议，不能只做 macOS |
| 感知 | 按调用返回 UIA/AX 树 + 窗口截图；`include_ax`/`include_screenshot` 选择性观察、树预算、`query`/`list_windows` | 无持续采集、硬件编码、帧缓存、时间戳/RTT 元数据、音频、窗口/显示器就绪与变更信号 | 需为 Windows 引入 WGC/DXGI + Media Foundation 原生管线，并保留 UIA grounding 优势 |
| 动作 | 9 个核心原生工具、后台/受控全局路径、动作后读回/验证、元素身份与陈旧检查；JS REPL 批量调用与 loop guard | 无流式动作批次/增量解析；运行中取消只能在动作后丢弃响应；无显式 move/速度/等待条件/release 调度器；无进度通知 | 调度器、流式解析、取消边界、held-input 注册表须在 Go/原生侧实现，不能被 PowerShell 单次调用模型卡住 |
| 视觉层 | macOS 软件光标覆盖层与运动模型；Windows 无覆盖层 | 无持久 agent 光标 API、速度 preset、标注画布、清空/多画布、暂停/停止；覆盖层未参与实时调度 | Windows 透明置顶覆盖层（不抢焦点）是主平台核心项；可移植 macOS 运动模型思路 |
| 接管与停止 | macOS Locked Use 的物理输入监控经验；Linux 信号释放；Windows 仅单次调用异常释放 | 正常模式无物理输入抢占、无跨调用 held-input 释放、无双重 Esc/全局停止快捷键、无 pause/resume 状态机 | Windows 低级钩子/Raw Input + 注入事件过滤 + 集成 UIPI/会话限制是主平台必做项 |
| 安全确认 | 提示词约束、个别应用阻止、全局输入开关、密码字段不回读、UIPI | 无确定性动作分级、动作前确认门、一次性批准绑定、Windows Hello、本地确认 UI、宿主策略 hook | Windows 原生确认入口（最小覆盖层或宿主 elicitation）+ 绑定摘要的批准要先做 |
| 状态与记忆 | 内存 snapshot/query 缓存、JS 顶层绑定、循环守卫 | 无持久动作 journal/checkpoint/恢复、无任务/笔记资源、无诊断指标导出 | 轻量 SQLite journal + 恢复 + 本地 metrics；媒体默认内存环形缓冲不落盘 |
| macOS/Linux | macOS 能力最完整；Linux 已有 AT-SPI2 + X11/portal | macOS 无 WebRTC/连续视频/接管；Linux Wayland 限制多 | macOS 现有功能保留、后续机会性补齐实时能力；Linux 保持兼容，不承诺新范围 |

---

## 4. 设计目标

1. **Windows 优先，协议统一**：先定义跨平台协议与 Session Core 规范，但第一个完整实现、验证基准与打包交付是 Windows；不给 Windows 做一个临时 Demo 再等 macOS 反推。
2. **保留 MCP 兼容面**：现有 stdio MCP 的 9 个核心工具、JS REPL、CLI 与 fixture 测试继续工作；新增能力通过 `initialize` 能力协商与实时扩展提供，旧客户端自动降级。
3. **持久全双工会话**：一次建立 WebRTC PeerConnection，视频轨（可选音频轨）与可靠数据通道常驻；支持会话预热、重连、epoch/revision、幂等命令与恢复快照。
4. **感知从 pull 变 push，与结构化 grounding 互补**：本地持续采集、编码并推流；UIA 树、查询、窗口几何继续作为 Windows 的结构化感知优势存在，而不是被视频流替代。
5. **执行从单次调用变流式调度**：动作批次可在未生成完时增量解析并执行完整动作；支持步骤间取消、暂停、等待条件、显式 `move`/速度控制与集中释放。
6. **本地控制优先**：用户物理输入、停止快捷键、暂停/释放必须本地生效并通知宿主，不等宿主往返。
7. **补齐本地呈现表面**：Windows 原生透明覆盖层承载持久 agent 光标与标注画布；默认不进入模型视频流，不抢焦点，不阻塞后台动作路径。
8. **安全默认 fail-closed**：高危动作前暂停并绑定确认；确认不能由模型在普通参数中自批；媒体默认不落盘；UIPI/完整性/受保护内容等限制诚实暴露。
9. **诚信能力报告**：`ocu capabilities` / MCP initialize 准确声明平台支持（连续视频、音频、流式动作、覆盖层、接管、确认、编码器等）；不支持时报错并降级，不静默假装。

---

## 5. 目标架构：Windows 优先的全双工 WebRTC-MCP Runtime

### 5.1 总体结构

```text
MCP Host / Realtime Client SDK / 兼容 Bridge
                    │
          WebRTC PeerConnection
   ┌────────────────┼────────────────────┐
   │ video track    │ audio track(可选)   │ SCTP data channel
   │ 连续桌面画面    │ 麦克风/系统音频      │ MCP JSON-RPC + 实时扩展
   └────────────────┴────────────────────┘
                    │
          OCU Session Core（常驻本地运行时）
   ├─ SessionState：epoch/revision/checkpoint、连接与恢复
   ├─ Media Pipeline：连续采集 → 硬件编码 → 帧缓存/时序元数据
   ├─ Perception Service：最新帧、UIA/AX 快照与查询、窗口几何、就绪信号
   ├─ Action Scheduler：流式解析、队列、条件等待、取消边界、释放
   ├─ Overlay Service：agent 光标、标注画布、速度与窗口锚定
   ├─ Input Takeover：物理输入监控、停止快捷键、pause/resume
   ├─ Safety Gate / Consent Gate：确定性规则 + 人工确认 + 本地认证
   └─ Local State Store：动作 journal、checkpoint、任务/笔记资源、诊断
                    │
   Windows 原生自动化后端：UIA + Win32 后台输入；可选显式全局输入；WGC/DXGI + Media Foundation
```

现有 stdio MCP 是同一个 Session Core 的另一个 transport adapter，不是另起一套实现。macOS 在主线稳定后复用同一 Session Core 规范与协议，替换平台后端（`ScreenCaptureKit`/`VideoToolbox`/既有软件光标/Locked Use 输入监控思路）。

### 5.2 媒体平面（WebRTC tracks）

- **视频轨**：Windows 首选 `Windows.Graphics.Capture`（窗口或显示器）与 DXGI Desktop Duplication（整桌面、低延迟），由 D3D11 纹理直接进入 Media Foundation 硬件编码（H.264/HEVC 等），不可用时回退软件编码；低帧率/低码率自适应，优先保证延迟、清晰度与稳定关键帧。需先做技术选型 spike 验证编码器/分辨率/多显示器/HDR/混合 DPI 行为。
- **画面范围**：会话协商捕获范围，支持整个虚拟桌面、单显示器或目标窗口；对齐 Skydive 的“整桌面连续观察”作为可选模式。开启前明确用户授权并显示采集指示，默认最小权限，不把某一范围硬编码成所有用户场景。
- **排除自身覆盖层**：Windows 覆盖层使用 `WDA_EXCLUDEFROMCAPTURE`（或等价隔离）并且视频管线在合成前校验排除；模型视频流中不得出现我们自己的光标、标注、确认框，避免自反馈。Windows 10 2004+ / Windows 11 为目标基线，旧系统明确降级为按需快照。
- **音频轨（可选，非核心阻塞项）**：WASAPI 采集麦克风/系统回环音频，编码 Opus；设备选择、静音、权限与采集指示单独协商。是否理解语音、语音合成与对话由宿主/模型负责；本仓库不做语音 UI，也不把音频落盘。
- **帧元数据**：通过数据通道发送与帧关联的元数据事件：`frameId`、单调时钟 PTS、采集→编码耗时、画布几何、缩放/DPI、显示器/窗口 ID、丢帧计数、是否前台/最小化等。用元数据而非烧录像素传达时间与坐标。
- **本地帧缓存**：内存环形缓冲保存最近帧/关键帧引用，用于确认预览、断线恢复与诊断；默认不写磁盘，不因快照工具而重启采集。已有 `PrintWindow` 快照、UIA 树、`query`、`list_windows`、选择性观察保留，作为结构化 grounding 与降级路径。
- **Windows 不可捕获边界**：UAC 安全桌面、锁屏、受 DRM 保护的表面、部分独占全屏/硬件覆盖或权限更高进程可能不可捕获或为黑屏；必须检测并如实上报，不假装整桌面已完整可见。SSH/服务会话无交互桌面时同样明确失败。

### 5.3 控制平面：SCTP 数据通道上的 MCP + 实时扩展

- 建立可靠有序数据通道承载 JSON-RPC 2.0。标准 MCP 方法保持语义：`initialize`、`notifications/initialized`、`ping`、`tools/list`、`tools/call`、`notifications/cancelled`、`notifications/turn-ended` 等；`initialize` 协商扩展能力 profile（例如 `io.opencomputeruse/realtime/v1`，正式命名以协议规范为准），报告媒体轨、流式动作、覆盖层、接管、确认、编码器与平台限制。
- 补齐标准 MCP 中缺失的会话语义：`resources/*`（任务/笔记/快照引用）、`notifications/progress`、`notifications/logging`，以及本仓库会话扩展。以下为**建议命名**，落地前写成版本化协议规范与一致性测试向量：
  - `session.start` / `session.stop` / `session.resume` / `session.state`（epoch、revision、checkpoint）
  - `actions.append { streamId, seq, delta }` / `actions.finish` / `actions.cancel`
  - 服务端通知：`notifications/action.accepted|progress|result`、`notifications/user-takeover`、`notifications/consent.required`、`notifications/frame.meta`（也可用轨道旁路事件）
  - `cursor.move` / `cursor.stop` / `overlay.annotate` / `overlay.clear`
  - `control.pause` / `control.resume` / `control.stop` / `control.release-all`
- **为什么需要实时扩展**：标准 MCP `tools/call` 的参数通常要等模型生成完整 JSON 才发出，服务端无法在模型继续生成时拿到半个动作批次。实时扩展让宿主/适配器把模型动作输出分片持续送入 `actions.append`，本地增量解析并执行已完整的动作；同时保留“一次提交整批动作”的标准 `tools/call` 降级路径。
- **动作协议不照抄私有 DSL**：定义自己的版本化结构化动作 schema（JSON/NDJSON 行），覆盖 `move`、`click`、`drag`、`scroll`、`press`、`text/type`、`hotkey`、`hold/release`、`sleep`、`wait`（画面稳定/指定 UIA 状态/时长上限）、`observe`、`confirm`、`review`、`stop`、`inspect`、`clear` 等；可选紧凑文本 DSL 作为 token 优化语法。现有 9 个工具和 macOS 额外工具在内部映射到同一执行器，保持外部行为兼容。
- **消息与背压**：SCTP 有单消息大小与发送缓冲限制；数据通道上大截图/大资源不应继续 base64 塞进 JSON，而应引用帧 ID/资源 URI 或分块流式传输。必须定义应用层分块、最大消息限制、背压与慢消费者策略；队列满时优先丢弃可合并的帧元数据/旧进度，不丢命令与确认。
- **幂等与结果语义**：命令带 `command_id`、`streamId/seq`、`state_revision` 等；重复发送去重。取消时已部分投递的动作必须报告 `delivered`/`partial`/`unknown`，禁止自动重放可能已有副作用的部分；恢复以状态快照为准而非重放未知动作。
- **流式解析语义**：每个完整动作必须先过语法校验与安全门再执行；流中途出现语法错误时停止后续解析并上报，但已执行动作不回滚（因此高危动作必须走确认门与 journal）。标准 `tools/call` 仍一次校验整批，语义边界写入协议文档。

### 5.4 信令与兼容平面

- **本地信令默认走命名管道**（Windows `\\.\pipe\...`，带随机后缀、每用户 DACL、同用户/完整性校验与一次性 nonce 握手），延续“不暴露 TCP 监听端口”的安全默认。信令只交换 SDP/ICE/会话控制；WebRTC 媒体与数据通道走本机回环/主机候选，默认禁用 STUN/TURN 与外部网络，验证无公网流量。若未来开放远程模式，必须显式配置、配对认证、TLS/mTLS、STUN/TURN 与审计，不内置公共云。
- **保留 stdio MCP 兼容入口**，提供轻量桥接器：
  - 对只支持 stdio/Streamable HTTP 的宿主：桥接器连接本地 Session Core，能力降级为按需快照工具与整批动作，通知与 `turn-ended` 语义保持一致；
  - 对支持实时扩展的客户端：直接消费视频/音频轨并使用实时方法；
  - 仓库内提供 **Node/TypeScript 参考客户端 SDK**（贴合现有 REPL/plugin 生态）与本地回环测试客户端；同时把 `ocu` CLI 扩展为可检查/调试实时会话与能力报告的工具。若插件宿主仍只支持 stdio，插件启动器可以先作为兼容桥存在，但不能宣称模型因此具备实时视频消费能力。
- **宿主侧边界再强调**：只改本仓库无法升级 Codex/Claude 等宿主。宿主需要支持该实时 profile（或由独立适配层把连续媒体送入模型、把模型动作增量转发到数据通道）；否则完整 Skydive 体验只能由本仓库参考客户端/本地 Agent 演示，属于降级与验证路径，不是标准 MCP 的既有能力。
- **能力降级矩阵**：客户端 `initialize` 未协商实时 profile → stdio/整批工具；协商但无视频消费 → 数据通道控制 + 按需截图资源；协商无音频权限 → 仅视频/控制；无覆盖层权限 → 只执行动作不显示 agent 光标；无物理输入监控能力 → 明确报告 takeover 不可用并保留显式 stop/release。

### 5.5 Windows 原生实现要点

- **模块拆分而非全量重写**：
  - `apps/OpenComputerUseWindows` 的 Go 进程负责 MCP/控制面、Session Core 状态机、动作调度、安全门、journal、stdio 兼容；
  - Windows 媒体/覆盖层/输入监控等高交互、高频、D3D/COM 密集的部分放到独立原生 helper（首选 C++/WinRT 或 Rust；也可评估 Go + Win32 syscall + DirectComposition 的可行性）。helper 与 Go 之间用本地 IPC 传递编码样本/帧元数据/覆盖层命令/物理输入事件，不得让媒体线程等待 UIA 调用；
  - WebRTC 传输需技术选型：Pion（Go，生态一致、便于控制面）或原生 libwebrtc helper（与 macOS 思路对齐、媒体管线成熟但二进制/供应链/构建重）。建议先做 spike 对比，再在 execution plan 中形成 ADR；不要在文档阶段把任一方案写成既成事实。
  - UIA 热路径：短期保留预热 PowerShell bridge 保障后台 UIA 与安全语义兼容；持续评估把高频 UIA 调用迁到原生 COM helper/Go 绑定。迁移以现有安全约束（UIPI、窗口/元素几何、陈旧检查、拒绝而非静默切到全局输入）与测试等价为前提。
- **Windows 覆盖层**：无边框透明置顶分层窗口（`WS_EX_LAYERED`/`WS_EX_TRANSPARENT`/`WS_EX_TOOLWINDOW`/`WS_EX_NOACTIVATE`，DirectComposition/Direct2D 或等效渲染），不抢焦点、不拦截鼠标；按每显示器 DPI v2 与虚拟桌面坐标定位；通过 `SetWinEventHook` 等跟踪目标窗口移动/缩放/最小化/切桌面并隐藏或重锚；`WDA_EXCLUDEFROMCAPTURE` 排除出采集并做像素级回归测试。
- **Windows 会话与权限现实**：实时 profile 要求交互式登录桌面；SSH/服务会话、锁屏、UAC 安全桌面不可用或不可捕获；管理员完整性级别更高的目标受 UIPI 限制必须拒绝而不是绕过；受保护内容可能黑屏。新能力沿用现有完整性/响应性探测与失败关闭原则。
- **隐私与生命周期**：采集前明确启动与屏幕指示；helper 按需预热但不常驻采集；会话结束/崩溃清理覆盖层与采集；默认不写媒体；启动失败/单实例/崩溃恢复/版本协商纳入测试。

### 5.6 会话状态机与动作调度

- 显式状态：`idle → attached/streaming → acting → awaiting_consent → paused/taken_over → ended`（可含 `recovering`）。每个状态转换记入会话事件与 revision。
- 连接建立时预热媒体管线与运行时，减少第一次动作才启动编码器/权限路径的延迟；但预热不得在无会话时偷偷采集。
- 维护单调时钟、帧序号、动作队列、held-input 表、状态 revision；断线重连后客户端按 revision 获取状态快照/checkpoint，恢复覆盖层、队列与未完成确认，媒体只从当前帧继续不补发旧帧。
- 动作调度与媒体采集解耦：采集线程/管线绝不被动作、UIA 读取或快照阻塞；最新帧始终可读，动作执行期间持续推流。
- 取消语义：收到 `actions.cancel` / `control.stop` / 用户接管 / 安全拦截时，在下一个安全边界停止队列并释放按住状态；若正在不可中断的 UIA/系统调用中，完成/超时当前原子步骤但不继续后续步骤，准确报告 `delivered`/`partial`/`unknown` 与已释放状态，不自动重放。
- 等待条件不要只靠固定 `sleep`：支持“画面变化后稳定”、“指定 UIA 状态/焦点/选区出现”、“最多等待 N 毫秒”等，复用现有 settle-aware polling 与循环守卫经验；超时/不满足时明确失败而非继续盲点。
- 运行中可入队或抢占新动作批次，用于模型根据用户补充指令纠偏；用户语音/文字的理解与重新规划仍属宿主模型。

### 5.7 用户接管、停止与释放（Windows 优先）

这是 MCP 服务必须自己承担、不能指望宿主实时响应的部分：

- **物理输入监控**：Windows 低级键盘/鼠标钩子与 Raw Input 等组合识别真实用户输入，过滤本进程注入事件（注入标志/事件来源校验），避免把 agent 自己的输入误判为接管；兼容常见重映射/虚拟机/自动化测试注入边界，无法区分时保守处理并测试记录。钩子受 UIPI 限制（前台为高完整性窗口时可能收不到），需诚实记录限制。
- **接管行为**：真实鼠标移动/点击、键盘输入或触摸触发后立即：
  1. 停止当前光标动画与动作队列；
  2. 释放我们按住的键、修饰键、鼠标按钮与 drag 会话（集中 held-input 表 + 验证）；
  3. 将进行中动作标为 `interrupted_by_user` / 结果未知，不自动重试；
  4. 进入 `paused/taken_over` 并发送 `notifications/user-takeover`；
  5. 只有显式恢复指令才继续，且恢复前重新观察当前界面状态。
- **停止入口**：1 秒内两次 Esc（窗口/全局可配置以避免冲突）、可配置全局停止快捷键（`RegisterHotKey` 等并处理冲突）；可选极小本地状态/停止浮层，保证宿主卡住时用户仍能中止。这个浮层不是聊天输入框，也不做语音交互。
- **释放保证**：所有平台动作后端接入统一 held-input 跟踪；取消、确认拒绝、会话结束、进程信号/退出、崩溃恢复清理都走同一释放路径；现有 Windows 单次调用异常释放升级为跨调用集中管理，同时保持每次动作的发送前校验与 UIPI fail-closed。
- **默认不改用户指针**：`move` 与 agent 光标默认只驱动覆盖层视觉呈现，不移动真实系统指针；现有后台/窗口消息路径仍为默认，真实指针/按键只在显式 opt-in 或明确 `global` 方法且通过检查时使用。

### 5.8 安全门与人工确认

把“提示词里请模型先问用户”升级为服务端可执行、可测试的机制：

1. **确定性风险门**：动作进入执行器前按动作类型、目标进程/窗口/URL/标题/焦点、UIA 文本与参数做规则判定；高危类别对齐行业共识：永久删除、权限/账号变更、CAPTCHA/二次认证、安装或运行软件、代发消息/对外表达、订阅/支付、系统设置等。常规操作快速放行；不确定、目标歧义、快照陈旧或关键上下文缺失时 fail-closed。保留并可按配置扩展敏感应用保护（密码管理器等）；全局输入 flag 语义不变。
2. **确认暂停与绑定**：高危动作进入 `awaiting_consent`，携带动作摘要、目标、影响预览、过期时间；通过 MCP elicitation（宿主支持时由宿主展示真实用户 UI）或 Windows 本地最小确认面板确认。**不信任模型在普通工具参数里自报“用户已批准”**；确认响应绑定 `action_digest + session/epoch + revision + nonce`，一次性、短过期，目标/焦点/参数在批准后变化必须重新确认或拒绝（防 TOCTOU 与重放）。
3. **本地认证可选**：Windows Hello（`UserConsentVerifier` 等）作为高风险动作的用户存在性证明；认证失败/不可用时不放行，不静默降级为自动同意。
4. **规则之外**：提供可插拔的宿主策略 hook / 拦截点，允许上游模型安全监控同步判定并阻止动作；本仓库不实现也不冒充训练出的模型级安全监控，不承诺官方召回率。
5. **默认隐私**：媒体与音频只在内存环形缓冲，默认不落盘；提示/动作记录可配置；若实现可选录制必须显式 opt-in、明确路径与删除方式，并延续“不保留媒体”的默认承诺。第三方网页/应用中的指令不视作用户授权。
6. **安全测试**：模型伪造确认文本无效；确认后目标变化拒绝；拒绝/取消/超时释放所有 held input；规则门失败关闭；采集默认不落盘；命名管道 DACL/握手拒绝其他用户；注入事件不被误判/真实输入能接管。

### 5.9 光标与标注覆盖层

- 将 macOS 现有“工具调用触发的动画附件”思路升级为跨平台 `OverlaySession`，**Windows 先实现**：
  - 持久 agent 光标状态，`cursor.move` / 点击脉冲 / pause / stop / 清除，速度 preset（如 deliberate/balanced/fast）与缓动/spring 运动模型可由 macOS 已有模型/实验参数移植和校准；
  - 窗口锚定与多显示器/DPI 坐标转换，目标窗口移动、最小化、切换虚拟桌面时同步隐藏/重锚；不移动真实指针、不抢焦点、点击穿透；
  - 标注画布：框、线、箭头、圆、文字、标签、折线、画笔、颜色/线宽、清除、多画布与上限；由动作或宿主显式绘制，`turn-ended` / 会话结束按策略清除；
  - 覆盖层不进入默认模型视频/截图，不阻塞后台动作路径；可在显式演示/跟随模式下由动作调度器编排光标节奏。
- macOS 后续如条件允许，复用既有 `SoftwareCursorOverlay` 与 `CursorMotion` 资产接入同一 Overlay Service；Linux 不作为承诺目标，只记录能力边界。

### 5.10 轻量本地状态

- **动作 journal 与恢复 checkpoint**：记录动作 ID、摘要、状态（accepted/executed/partial/unknown/interrupted/denied）、revision 与关键结果，支持断线恢复与审计，避免重放危险动作；SQLite 或等价本地存储，敏感字段按需加密；默认不存媒体。
- **可选任务/笔记资源**：通过 MCP `resources` 暴露 tasks/notes/preferences，是否进入模型上下文由宿主决定；不复制 Skydive 完整服务端任务系统、多设备同步或附件同步。
- **统一配置**：实时会话开关、捕获范围、帧率/码率/编码器偏好、音频设备、覆盖层与速度 preset、安全策略、敏感应用列表、快捷键等进入统一配置与 `ocu capabilities` 报告，避免散落私有环境变量；现有 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1` 等兼容开关保留语义。
- **本地诊断指标**：会话建立/信令→数据通道时间、采集→编码→首帧延迟、帧率/丢帧/码率、动作解析→调度延迟、动作→稳定观察时间、取消/接管→held input 释放时间；默认仅本地暴露/诊断命令输出，不上传云端。

---

## 6. 只修改本项目能还原到什么程度

下表以 **Windows 为第一目标**，并诚实标注模型/宿主侧边界：

| Skydive 能力 | Windows 可达程度 | 实现路径与边界 |
| --- | --- | --- |
| WebRTC 持久会话 + SCTP 数据通道 MCP | **高，可完整实现** | 自定义版本化实时 MCP profile + 本地命名管道信令 + 参考 Node/TS SDK；标准 MCP 宿主需接入该 profile，不能假设即插即用 |
| 连续桌面视频采集与低延迟硬件编码 | **高** | WGC/DXGI + Media Foundation 原生 helper；受 DRM/安全桌面/独占全屏/权限更高窗口限制，必须检测并如实报告；旧系统可降级按需快照 |
| 可选麦克风/系统音频轨 | **中** | WASAPI + Opus，权限/设备协商/采集指示；语音识别与 TTS 属于宿主/模型，不做语音对话 UI |
| 流式动作批次、增量解析与执行调度 | **高，可完整实现** | 数据通道实时扩展 + 结构化动作流；标准 `tools/call` 保留整批降级；前提是宿主/模型愿意按流发送动作片段 |
| 取消、暂停、用户接管与按键/鼠标释放 | **高（受 UIPI/安全桌面限制）** | Windows 低级钩子/Raw Input + 注入过滤 + 集中 held-input 表；高完整性前台窗口可能观察不到真实输入，明确记录；现有后台输入与 UIPI 安全语义保留 |
| 持久 agent 光标、速度控制与标注画布 | **高（Windows 工程量较大）** | 原生透明无焦点覆盖层 + DirectComposition/Direct2D 或等效；多显示器/DPI/窗口跟踪；排除出模型视频流；不移动真实指针 |
| 结构化 UIA grounding 与查询 | **已有优势，继续保留** | 现有 UIA 树、树预算、`query`/`list_windows`、元素身份与陈旧检查、选择性观察与后台动作是相比纯截图方案的强项；需优化热路径延迟但不牺牲安全语义 |
| 确定性规则安全门 + 人工确认 + 本地认证 | **高，规则层可完整实现** | 风险分级、确认暂停、一次性批准绑定动作摘要、Windows Hello、敏感应用保护；**无法复刻官方模型驱动的一/二级实时安全监控的泛化能力** |
| 本地任务/笔记/恢复状态 | **中高，按需实现** | 轻量 journal/checkpoint/resources 足够；不做云同步、完整任务服务端与录制库 |
| 模型持续观看视频/音频并边听边行动 | **本仓库不可实现** | 依赖宿主模型持续消费 WebRTC 媒体轨、实时推理与流式输出；本仓库只提供轨道与协议 |
| chunked prefill、推理栈优化、模型速度档 | **不可且不应实现** | 推理服务/模型层职责；官方未公开，MCP 服务无法触及 |
| 模型级实时安全监控 | **不可实现同等泛化** | 属于上游安全系统；本仓库只提供同步规则门、确认门与宿主策略 hook |
| ChatGPT 式语音/聊天 UI、账号计费、云端同步、Remote Desktop、录制库 | **不做** | 超出 MCP 服务边界；仅保留必要的本地停止/确认浮层与最小权限引导 |

**综合判断**：只修改本项目时，Windows 本地侧的“感知传输—协议控制—流式动作—视觉呈现—接管释放—规则确认—恢复观测”可以做到高保真，且有现有 UIA 后台自动化、安全性检查、工具语义和测试基础设施作为底座。主要上限与风险集中在三处：

1. **宿主/模型接入**：未升级的 MCP 宿主不会消费视频轨，也不会流式转发工具参数；这是端到端实时体感能否成立的决定因素。
2. **Windows 原生媒体与覆盖层工程**：需要新引入连续采集/硬件编码/WebRTC/透明覆盖层/物理输入监控，并处理多显示器、DPI、编码器可用性、受保护内容、UIPI 等真实 Windows 限制；同时要把热路径从 PowerShell UIA bridge 的阻塞模型中解耦。
3. **安全监控边界**：规则与确认可以做到可靠且可验证，但模型安全监控的泛化能力只能由宿主/上游模型承担，不能靠本地规则冒充。

---

## 7. Windows 优先的分阶段重构路线

> 每个阶段先写 execution plan 与验收标准；不要求一次性合并全部改动，但每阶段结束时 stdio MCP、JS REPL、CLI 与现有测试必须保持兼容。macOS 现有功能不因协议重构而回归；macOS 实时能力放在主线稳定之后按条件推进。

### 阶段 0：协议与 Session Core 规范（无平台媒体实现）

- 抽出传输无关的会话/工具分发边界，定义实时 profile 能力协商、JSON-RPC 与会话扩展、动作 schema、错误码、幂等与取消语义、结果状态、版本兼容规则；写入协议文档（可先落 `docs/design-docs/`/`docs/references/`）并准备一致性测试向量。
- 基线测量现有 Windows stdio MCP、UIA 预热 bridge、动作延迟与内存占用；明确不能回归的安全语义清单（UIPI、窗口/元素校验、默认非侵入输入、截图校验、旧 stdio 限制）。
- 产出 Windows 实时运行时 execution plan，记录 WebRTC/媒体 helper 技术选型 spike（Pion vs 原生 libwebrtc、WGC/DXGI+Media Foundation 管线、Go 与原生 helper IPC、覆盖层渲染方案）的决策标准与结果。

### 阶段 1：Windows 控制面纵切片（数据通道 + 兼容桥 + 参考 SDK）

- Windows 命名管道本地信令与同用户认证；建立 WebRTC PeerConnection 与可靠数据通道，在其上运行标准 MCP 方法与扩展握手；
- Node/TypeScript 参考客户端 SDK 与本地回环测试客户端，通过数据通道调用现有工具并接收通知；stdio 兼容桥继续工作、能力降级明确；
- 用测试 fixture 验证：`initialize` 协商/不协商、工具列表与调用、`turn-ended`、取消、断线重连、非法消息与大消息分块/背压；测量信令→数据通道建连延迟。

### 阶段 2：Windows 连续媒体平面

- 原生媒体 helper 接入 WGC/DXGI 连续采集、Media Foundation 硬件编码（软件回退）、WebRTC 视频轨、内存环形缓冲、帧元数据（PTS/几何/DPI/丢帧/延迟）与最新帧查询；
- 采集范围/开关/采集指示/权限与会话生命周期；覆盖层排除规则与像素回归测试；UAC 安全桌面/受保护内容/无交互会话失败语义与诊断；
- 验证：动作执行期间视频持续输出；采集/编码/推流延迟与资源占用基线；多显示器、混合 DPI、窗口移动/最小化/遮挡、不同分辨率/GPU 降级路径；无默认落盘。

### 阶段 3：流式动作调度、取消与本地接管

- 实现 `actions.append/finish/cancel` 增量解析与执行调度、动作队列、安全边界取消、等待条件（稳定帧/UIA 状态/超时）、显式 `move`/速度控制、集中 held-input 表与跨调用释放；现有 9 工具与 macOS 额外工具映射到同一执行器，`tools/call` 整批降级；
- Windows 物理输入监控（低级钩子/Raw Input、注入事件过滤）、用户接管状态机、双重 Esc/全局停止快捷键、pause/resume/stop 通知；接管/取消/拒绝/退出/异常路径全部验证释放；
- 验证：流式半批次增量执行、语法错误 mid-stream、取消 `partial/unknown` 语义、不自动重放、后台动作与真实物理输入抢占测试、UIPI/高完整性目标拒绝测试。

### 阶段 4：Windows 覆盖层与标注

- Windows 透明置顶无焦点覆盖层：持久 agent 光标、速度 preset、显式 move/stop、窗口跟踪与多显示器/DPI 坐标；标注画布（框/线/箭头/圆/文字/标签/画笔/颜色/清除/多画布上限）；
- 覆盖层不进入模型视频/截图、不抢焦点、点击穿透、`turn-ended`/会话结束清理；移植/校准 macOS 运动模型参数到 Windows；
- 验证：覆盖层像素排除（WGC/DXGI 与快照路径）、多显示器负坐标与 DPI 变化、目标窗口移动/最小化/关闭、后台动作不被动画阻塞、性能与帧率影响。

### 阶段 5：安全确认门、本地状态与诊断

- 确定性风险分级、敏感目标策略、动作前确认暂停、一次性批准绑定摘要、Windows Hello 可选认证、MCP elicitation 接入（宿主支持时）、本地最小确认面板；宿主策略 hook；
- 动作 journal/checkpoint/session resume、可选 `resources` 任务/笔记、统一配置与 `ocu capabilities` 能力报告、本地诊断指标；默认不落盘媒体与可选录制的隐私路径；
- 验证：伪造确认/重放/批准后目标变化/CAPTCHA/永久删除/安装软件/对外发送等风险用例、fail-closed、拒绝/超时释放、命名管道访问控制、journal 恢复不重放未知动作。

### 阶段 6：Windows 交付、可选音频与 macOS 机会性补齐

- Windows 打包/代码签名/SmartScreen/最小权限引导/能力检查/启动与崩溃恢复/架构（x64、arm64）与供应链审查（SBOM/依赖来源/体积/编码器许可评估）；npm 运行时与安装器更新；
- 可选 WASAPI 麦克风/系统音频 Opus 轨道、设备协商与静音/指示，不阻塞核心视频路径；
- macOS 在 Windows 主线稳定、协议有真实客户端验证之后按条件推进：复用 `ScreenCaptureKit`/`VideoToolbox`/既有软件光标运动模型/Locked Use 输入监控思路/Unix socket 信任边界接入同一 Session Core 与实时 profile；不阻塞 Windows，不承诺时间表。Linux 保持现状与协议重构兼容，明确不承诺实时新能力。

### 阶段验收原则

- 每阶段有可重复的自动化 fixture/回归命令与明确结果证据（含 Windows 桌面测试条件、权限/会话前提、失败边界记录）；不以“单机手动演示成功”替代回归。
- 平台能力差异写入文档与 `ocu capabilities`；未能达到的能力不得静默降级为不安全行为。
- 延迟/资源指标先建立本地基线与回归阈值，写入 execution plan；不直接对照官方 17×/26× 或 OSWorld 数字作验收，因为那由模型与推理栈共同决定。

---

## 8. 风险、反模式与非目标

### 8.1 主要风险

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| 标准 MCP 宿主不支持 WebRTC / 视频轨消费 / 流式参数 | 无法端到端呈现 Skydive 体感，只得到本地演示 | 协议/服务端 + 参考 SDK + 兼容桥并行；能力协商与降级明确；不夸大标准 MCP 能力 |
| Windows 原生媒体/编码/覆盖层复杂度高 | 工期与稳定性风险，GPU/驱动/多显示器差异 | 先 spike 验证，原生 helper 隔离故障，软件回退与能力探测，fixture 像素/延迟回归 |
| 把 PowerShell UIA bridge 继续放在实时热路径 | 动作延迟、取消不及时、媒体/动画被阻塞 | 媒体/覆盖层/物理输入原生 helper 独立；调度器解耦；评估 UIA 原生热路径迁移 |
| 破坏现有 Windows 安全语义或后台能力 | 回归风险：UIPI、校验、非侵入默认、截图边界 | 阶段 0 固化安全语义清单与测试；新旧动作路径共用校验层，拒绝而非静默切全局 |
| UIPI/安全桌面/DRM/受保护内容/无交互会话 | 部分窗口不可观察、不可操作、不可捕获 | 明确检测并 fail-closed，能力与限制可见；不宣称通用支持 |
| 私有协议照搬或与官方版本耦合 | 维护风险、兼容/法律与安全边界问题 | 自定义开放版本化 schema，不复制私有实现；第三方观察仅作设计参考 |
| 隐私与凭据泄露 | 连续录屏/音频、确认伪造、媒体落盘、管道跨用户访问 | 默认内存、显式采集指示、每用户 DACL/握手、一次性确认绑定、默认不落盘、审计测试 |
| 供应链与打包体积 | libwebrtc/编码依赖带来审计与分发负担 | 选型阶段评估依赖/许可/SBOM/签名/二进制体积；限制组件边界与版本更新流程 |
| 断线重连/半执行动作 | 重复副作用或状态不一致 | 幂等 ID、revision/checkpoint、`partial/unknown` 不自动重放、恢复前重新观察 |

### 8.2 反模式

- 不断增加 MCP 工具数量，却不改变截图请求循环、执行调度与呈现方式。
- 让 `tools/call` 同步阻塞媒体、光标动画、截图或取消/释放路径。
- 把连续视频帧塞进 JSON-RPC/`tools/call` 或默认 base64 传输；用模型自报字段作为用户批准。
- 在隐藏/无会话状态下偷偷预热采集或默认落盘媒体。
- 默认移动用户真实指针、抢占前台或绕过 UIPI 来“让演示成功”。
- 宣称自己实现了模型级两级安全监控或 chunked prefill。
- 为 Windows 做临时方案却把 macOS 当作唯一参考实现；或反过来承诺 macOS 先完成再启动 Windows。

### 8.3 非目标

- 不做 ChatGPT/Codex 式聊天、语音输入法或 TTS 对话界面。
- 不做账号、订阅计费、云端任务同步、Remote Desktop、媒体录制库。
- 不在本仓库实现模型权重/推理引擎、chunked prefill、模型安全分类器。
- 不复制第三方逆向出的私有事件/命令格式或其专有实现。
- 不承诺 Linux/Wayland 与所有第三方工具的完整实时能力。
- 不把“支持所有 Windows 应用/受保护表面/高完整性窗口”作为承诺；以可检测、可拒绝、可解释为交付标准。

---

## 9. 参考来源

- 官方发布：[Meet Skydive | OpenAI](https://openai.com/index/meet-skydive/)（2026-12-14）
- 官方使用文档：[Skydive](https://learn.chatgpt.com/docs/features/skydive)
- 官方系统卡附录：[Addendum to GPT-6 Astra System Card: GPT-6.1 Terra — Skydive](https://deploymentsafety.openai.com/gpt-6-1-terra/skydive)
- 第三方静态拆解：[OpenSkydive](https://github.com/wr-web/openskydive)（尤其 `docs/REVERSE_ENGINEERING.md`、`docs/FULL_DUPLEX.md`、`docs/LATENCY_AND_TIERS.md`、`docs/SAFETY.md`；其中观察与推断均为第三方资料，非官方规范）
- 公共 API 实时复刻参考：[OpenSky](https://github.com/saadkamal/opensky)（第三方站在公开实时模型 API 限制下的工程实现与延迟记录，仅供对照，不代表本仓库承诺）
- 仓库内部依据：`docs/ARCHITECTURE.md`、`docs/SECURITY.md`、`docs/QUALITY_SCORE.md`、`docs/windows-input.md`、`docs/windows-targeting.md`、`docs/selective-observation.md`、`docs/references/js-repl.md`、`docs/design-docs/core-beliefs.md`、`apps/OpenComputerUseWindows/`、`packages/OpenComputerUseKit/`、`scripts/node-repl/`
