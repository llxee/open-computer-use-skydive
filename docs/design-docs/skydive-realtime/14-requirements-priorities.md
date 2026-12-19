# Skydive 需求优先级与新增需求（Major / High / Medium / Low）

> 状态：需求与优先级增量文档（2026-12-19）。本文件为 `docs/design-docs/skydive-realtime/` 下现有需求（方向文档、`01`–`10` 长期设计、`12-mvp.md` 与 `13-protocol-v0.1.md`）提供统一优先级视图，并纳入 2026-12-19 提出的四项新需求（MR-1～MR-4）。
>
> 本文件**不改写**已冻结的 `12-mvp.md` 范围与 `13-protocol-v0.1.md` 协议；新增需求属于后续迭代，涉及框架设计的新增需求（Major）必须先完成框架/协议/安全设计与测试向量，再进入实现。在未实现前，相关能力仍必须按现有约定报告为 `unavailable`/`degraded`，不得伪报。
>
> 2026-12-20 需求整理：下一阶段**初步代码设计**输入已整理至 [`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)；MVP 代码基线锚定 commit `fe59642` / tag `skydive-mvp-2026-12-20`。本文件继续作为优先级主表，`15` 作为设计输入基线；若与冻结的 `12`/`13` 冲突，以冻结范围/协议为准。

## 1. 优先级定义

| 档位 | 含义 | 处理规则 |
| --- | --- | --- |
| **Major** | 必须优先做，涉及框架、协议、数据模型或跨模块边界的系统级设计 | 先收敛 ADR、协议/接口、安全与测试向量；未定案前不得用局部补丁绕过或静默改变已冻结 v0.1；实现可复用既有符合边界的 MVP 代码 |
| **High** | 下一可用迭代必须完成；缺失会直接造成成本、可用性、安全或验收缺口 | 在 Major 边界确定后优先实现并验收；与 Major 冲突时回到 Major 设计 |
| **Medium** | 产品完整性与体验所需，可在核心链路稳定后实现 | 不阻塞核心媒体/动作/安全链路，但应保留接口与状态模型位置 |
| **Low** | 后续扩展或可选能力 | 不进入近期验收；保持能力诚实上报 |
| **非目标（不做）** | 当前产品边界外事项 | 不作为 backlog；若业务变更需先修改本文件与方向文档 |

判定原则：**框架设计级/跨模块契约 > 成本与安全可用性 > 产品完整度 > 长尾扩展**；旧路径零回归是跨切面硬约束（按 Major 级约束执行）。

## 2. 现有需求各部分优先级

| 编号 | 需求域 | 范围摘要 | 优先级 | 当前状态（2026-12-19） | 主要文档 |
| --- | --- | --- | --- | --- | --- |
| M-1 | Session Core、协议与版本协商 | 单一执行器/状态机/revision/epoch、可协商 profile、错误码与幂等 | **Major** | v0.1 已实现并有 Go/Node 共用向量；扩展新能力需新版本/协商，不修改 v0.1 | `01`、`09`、`13` |
| M-2 | 媒体平面与传输架构 | WGC/DXGI 采集、编码、视频轨、帧元数据、无默认落盘、采集与执行/呈现独立调度 | **Major** | 主屏 WGC + MF 软件 H.264 + Pion/WebRTC + Electron <video> 已实测；S1 按用户决定豁免（RTC 仅本机 loopback 设计）；S2 原生对话框/指示窗像素排除、动作投递、5min 连续播放（16985 帧/56.62fps/maxGap 91.7ms）、慢 UIA、grant-reuse 与清理/无落盘均实测通过；硬件 H.264 MFT 仍 degraded | `02`、`08`、`12` |
| M-3 | 动作调度与结果语义 | 单 stream 解析、队列/抢占/取消边界、`status`/`delivery`、不自动重放、坐标换算一次 | **Major** | MVP 实现 + Go 单测/共享向量 + 真实 WPF 点击已验证；真实 GUI 取消/陈旧目标场景待补 | `03`、`13` |
| M-4 | 安全与信任边界 | 本地 pipe-only 授权/确认、`protectedTargets`、一次性挑战与 digest、实时模式禁用 global 输入、Electron 隔离 | **Major** | MVP 已实现；采集授权 allow/deny、受保护目标 allow、原生确认对话框暂停采集像素排除与指示窗预显示/排除（e2e-s2fix4/5min）、grant-reuse 首帧前指示窗排除均已实测；真实 GUI 受保护目标拒绝/超时/stale E2E 仍待补 | `06`、`12`、`13` |
| M-5 | 图片优先感知与图像上下文（**新增 MR-3**） | 不依赖 WebRTC/视频输入的图片帧管线、受限图像缓冲、turn-gated 投递与抢占 | **Major** | 未设计、未实现；必须先做框架/协议/安全设计 | 本文件 §3.3、`01`、`02`、`09` |
| X-1 | 旧路径零回归（跨切面硬约束） | 旧 `mcp`/`call`/`snapshot`/`doctor`/REPL/CLI 默认行为与输出不变；兼容模式无 helper/采集/端口副作用 | **Major（约束）** | Go 全量测试、legacy MCP golden 子集、共享向量与 Node 基线 55/55 通过；代表性 `tools/call` golden 与 `runtime status` 实时摘要仍待补 | `01`、`09`、`12` |
| H-1 | 成本控制（**新增 MR-2**） | 手动下采样比例（如 50%→宽高各一半）+ 最大 FPS，覆盖采集与投递并上报有效值 | **High** | 仅在长期文档中有笼统 `fps`/分辨率选项；无手动百分比、无产品化 maxFps/成本上报，未实现 | 本文件 §3.2、`01`、`02` |
| H-2 | 真实媒体验收与性能基线 | S1 抓包/候选策略冻结、S2 链路、连续 5 分钟稳定性、慢 UIA 持续出帧、无落盘、Job Object、基线 JSON | **High** | S1 按用户决定豁免（RTC loopback-only）；S2 像素排除/动作投递/慢 UIA（3.5s 阻塞 197 帧/49.25fps/maxGap 33.4ms）/grant-reuse/5min（16985 帧/56.62fps/maxGap 91.7ms/0 gaps>100ms）/无落盘与清理通过；性能基线 JSON 已更新（decode/CPU/内存/生命周期墙钟；QPC 短场景 signal 672ms、首帧 3741.5ms、capture→encode→Go receive p50 13.783ms/p95 18.325ms、parse→dispatch 0.489ms n=1）；5 分钟 QPC 联合重跑按用户决定跳过；硬件 MFT 仍 degraded；Job Object 强杀独立验收/交互式 CI/真实模型测试待后续 | `10`、`12`、`spikes` |
| H-3 | 观察与流式动作真实链路 | `observe`、快照身份/几何失效、UIA 读回、Unicode 流、背压/幂等、powerShell 实时分支 | **High** | MVP 代码 + 单测/向量 + 真实 Electron/WPF observe/click 已通过；完整 fixture 自动化与真实取消/陈旧场景待补 | `03`、`12` |
| H-4 | 原生确认/采集授权与失败路径 | Electron main 原生对话框、ui pipe 决策、拒绝/超时/关闭/丢焦点、像素排除方案 | **High** | 采集授权 allow/deny、受保护目标 allow、原生确认对话框暂停采集像素排除、指示窗预显示/排除与 grant-reuse 无二次授权均已实测（e2e-s2fix4/5min/grant-reuse）；受保护目标拒绝/超时/stale 真实 E2E 待补 | `06`、`12` |
| H-5 | 能力诚实、诊断与可观测性 | `capabilities --json`、真实探测、结构化错误、指标/日志/性能基线、未实现项 `unavailable` | **High** | 静态能力/limitations、结构化日志与性能基线 JSON 已落地；controller `runtime.state` 已暴露 QPC 媒体/动作延迟并短场景验证；`runtime status` 实时摘要与生产 diagnostics 统一导出待补 | `07`、`09` |
| H-6 | 测试基线与自动化 | Go/Node 共享向量、legacy golden、fixtures、真实 E2E 脚本、CI 分层 | **High** | 共享向量、legacy golden 子集、Node 基线 55/55、仓库内 `scripts/tests/skydive` E2E 套件（e2e/grant-reuse/slow-uia）与 5min 实测已完成；legacy 代表性 tools/call golden 与 CI 交互式 E2E 仍待补 | `10`、`14` |
| H-7 | Electron 参考宿主与最小 CLI | 隔离壳、pipe 客户端、`<video>`、`runtime serve/status/stop`、`capabilities` | **High** | 参考宿主已实现并真实 E2E；`runtime status` 实时会话摘要未接 | `09`、`12` |
| MD-1 | 最小 Agent 后端（**新增 MR-1**） | 产品自带、可替换模型提供方的本地最小 agent loop，仍支持外部 agent | **Medium** | 未设计、未实现；依赖 M-5/H-1 接口 | 本文件 §3.1、`09` |
| MD-2 | 状态卡片（**新增 MR-4**） | 展示程序/runtime 与 LLM/agent 状态的小卡片 | **Medium** | 未设计、未实现；依赖 agent 状态事件 | 本文件 §3.4、`05`、`07` |
| MD-3 | 覆盖层、标注与 agent 光标 | 透明无焦点覆盖层、窗口锚定、光标运动、标注模型 | **Medium** | 未实现（MVP 明确后置） | `05` |
| MD-4 | 物理输入接管、held input 与停止热键 | Raw Input 分类、用户接管、双重 Esc/停止热键/浮层、释放守护 | **Medium** | 未实现（MVP 明确后置；涉及安全与 UIPI 不可省略） | `04`、`06` |
| MD-5 | 本地状态、恢复与任务资源 | SQLite journal/checkpoint/resources、配置与诊断 | **Medium** | 未实现（MVP 仅内存状态 + stderr 日志） | `07` |
| MD-6 | 打包、安装器与供应链 | 签名、安装/升级/卸载、x64/arm64、SBOM/provenance | **Medium** | helper/runtime 构建与局部 CI 已有；签名/安装器未做 | `10` |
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

1. **当前 MVP 收尾（High，已有主线）**：S1 按用户决定豁免（RTC 仅本机 loopback 设计）；S2 原生确认对话框暂停采集像素排除、指示窗预显示/排除、动作投递、5 分钟耐久（16985 帧/56.62fps/maxGap 91.7ms）、慢 UIA、grant-reuse、无落盘/清理与性能基线 JSON 均已实测完成（见 20261220-0030 history）；QPC/渲染端延迟已埋点并在 6 秒短场景 `e2e-metrics-smoke2` 实测（signal 672ms、首帧 3741.5ms、capture→encode→Go receive p50 13.783ms/p95 18.325ms、parse→dispatch 0.489ms n=1），5 分钟 QPC 联合重跑按用户 2026-12-20 决定跳过并直接收尾；负向 GUI/set_value/type_text 真实夹具、Job Object 强杀独立验收、legacy tools/call golden、runtime status 摘要、交互式 CI、硬件 MFT（degraded）与真实模型测试保留为已知限制/后续里程碑，不宣称 §7.1 全部闭环。
2. **Major 设计门（先做）**：为 MR-3 及 MR-2 的协议字段与 cost 语义建立 ADR/协议扩展草案（新版本/可协商能力、不以兼容名义改 v0.1）、helper Image Tap 方案、内存缓冲与取图接口、turn/抢占状态机、安全与隐私（外发告知、受保护窗口图像策略、像素排除）与测试向量；评审通过前不写绕过接口的临时实现。已登记提案 [`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md) 与 [`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)（均为 `Proposed — 待设计评审/原型验证`，待评审）。（S2 已验证暂停采集规避确认框入镜、指示窗预显示+内容保护，见 20261219-2355 history）
3. **High 实现门**：MR-2 成本控制 + MR-3 Image Tap/缓冲/取图 API 在单元与 fixture 验证；随后与真实媒体链路/S2 像素排除基线联合验证（S1 豁免）。
4. **Medium 产品化**：MR-1 最小 Agent 后端接入 MR-3/MR-2；MR-4 状态卡片接入运行时与 agent 状态事件；其余 Medium 项按路线推进。
5. **Low 与可选扩展**：按资源与需求再排期；不阻塞上述主线。

## 5. 待评审/待定项

- `scalePercent` 的取整、最小/最大值与默认值；`maxFps` 上限是否固定 30 或跟随显示器刷新率。
- 图片格式与默认质量（JPEG 质量/PNG 切换）、编码在 helper（WIC/D3D）还是过渡期 Go 解码；最大单帧尺寸。
- 图像缓冲默认上限（帧数/字节/最大帧龄）及淘汰策略细节；改动配置时是否保留旧帧还是清空以保证新鲜度。
- turn 抢占默认策略（建议 `interrupt`，需确认是否按 agent 单独配置）与模型生成取消协议（模型提供方无法真正取消时的资源/计费边界）。
- 外部模型发送告知形式、受保护目标窗口的图像外发遮罩/暂停策略、图片/状态卡等新 UI 像素排除方案；原生授权/确认对话框与指示窗像素排除已验证（暂停 helper 采集 + 指示窗预显示/setContentProtection，S2 e2e-s2fix4/5min dialogInVideo=false、indicatorExcluded=true，见 20261219-2355/20261220-0030 history），grant-reuse 已验证（20261220-0000 history），后续图片路径需复测；受保护目标拒绝/超时/stale 真实 E2E 待补。
- 新协议版本/能力标识命名、与现有 `ocu.blob`/未来资源传输的边界；外部 Host 接入方式（MCP 工具 vs 实时扩展）。

## 6. 关联文档

- 方向与边界：[`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md)
- 总览与约束：[`README.md`](README.md)、[`01-session-core-and-protocol.md`](01-session-core-and-protocol.md)、[`02-media-pipeline.md`](02-media-pipeline.md)、[`03-action-scheduler.md`](03-action-scheduler.md)
- 安全与客户端：[`06-safety-and-consent.md`](06-safety-and-consent.md)、[`09-client-sdk-and-compat.md`](09-client-sdk-and-compat.md)
- 冻结基线：[`12-mvp.md`](12-mvp.md)、[`13-protocol-v0.1.md`](13-protocol-v0.1.md)
- 架构决策草案：[`adr/0008-image-first-perception.md`](adr/0008-image-first-perception.md)、[`adr/0009-cost-control-sampling-and-fps.md`](adr/0009-cost-control-sampling-and-fps.md)、[`adr/README.md`](adr/README.md)
- 下一阶段需求基线（初步代码设计输入）：[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)
- 执行与证据：[`../../exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md)、[`../../histories/2026-12/20261219-2200-skydive-real-e2e-verification.md`](../../histories/2026-12/20261219-2200-skydive-real-e2e-verification.md)
