# Windows 原生 helper、IPC 与自动化后端边界

> 状态：详细设计基线（2026-12-15）。依赖：`README.md`（进程模型）、`02`（媒体）、`04`（输入）、`05`（overlay/chrome）、`07`（诊断）。相关：`01`（Go runtime）、`10`（构建/分发）。
>
> 目标：定义 `ocu-native-helper.exe` 的职责、线程模型、本地 IPC 协议、生命周期/崩溃恢复，以及与现有 PowerShell UIA bridge 的共存/迁移边界。避免为了“实时”重写已验证的 UIA 行为，也避免把 COM/媒体线程暴露给 Go 业务逻辑。

> **MVP 边界**：本文描述 helper 的长期媒体/覆盖层/输入/chrome 架构。MVP helper 只实现主显示器 WGC→D3D11→Media Foundation H.264、双命名管道、health/version/capabilities、capture start/stop/feedback 与 Job Object 生命周期；不实现覆盖层、输入钩子/注入/held mirror、停止浮层、helper 确认面板、Windows Hello 或持久化。采集授权/动作确认由 Electron main 原生对话框经独立认证 `ui` pipe 决策。协议细节以 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

---

## 1. 当前基线与为什么需要 helper

| 现有组件 | 位置 | 保留/替换 |
| --- | --- | --- |
| Go MCP 运行时 + `prewarmedBridge`（PowerShell `-Serve`，单请求进程/30s 超时/只读回退） | `apps/OpenComputerUseWindows/prewarmed_bridge.go`、`runtime.ps1` | **保留**为阶段 1–3 及以后默认 `AutomationBackend`，不因新 helper 重写 UIA 语义；逐步抽成接口 |
| `runtime.ps1` 提供 UIA/窗口枚举/目标校验/动作/截图；通过 `go:embed` 注入主程序 | `main.go`、`runtime.ps1` | 保留 `//go:embed` 方式；helper 不负责 UIA 主路径 |
| 无原生媒体/覆盖层/输入钩子进程；无长度前缀 IPC；无 helper 构建/分发 | 全仓库 | 新增 `apps/OpenComputerUseNativeWindows/` 与 helper client/打包变更 |
| 现有构建脚本 `scripts/build-open-computer-use-windows.sh` 只产单个 Go exe；npm `build-packages.mjs` 每平台单文件 | `scripts/` | 保持旧产物可用，同时增加 side-by-side helper 产物与目录/归档分发 |

需要原生 helper 的原因：WGC/DXGI/Media Foundation、DirectComposition/D2D 覆盖层、Raw Input/低级钩子/全局热键都依赖原生消息循环/COM/GPU，放在 Go 进程内（cgo/COM 线程）会把高交互风险引入主控制面。helper 与 Core 通过明确 IPC 解耦：Core 可重写/测试，helper 可单独重启降级。

**不放进 helper 的东西**：WebRTC PeerConnection/SDP/DTLS/RTP 打包（在 Go，见 `01`/`02`）、协议校验、动作调度/安全门/确认状态机、SQLite/journal、任务/笔记资源、MCP/CLI 路由、模型/宿主交互、网络连接。helper 不能读写状态数据库，不能自己决定动作策略。

---

## 2. 框架设计

### 2.1 工程与产物

- 目录：`apps/OpenComputerUseNativeWindows/`
  - `src/ipc/`：命名管道服务端/帧编解码/握手/版本
  - `src/media/`：WGC/DXGI、FrameComposer、Media Foundation encoder、sample queue（`02`）
  - `src/overlay/`：覆盖层窗口/DirectComposition/D2D/光标动画/标注绘制/窗口跟踪（`05`）
  - `src/input/`：输入监控/分类/Injector/held mirror/release guardian/hotkeys（`04`）
  - `src/chrome/`：采集指示器、停止浮层、确认面板/Windows Hello（`04`/`05`/`06`）
  - `src/win/`：Win32/WinRT 薄封装、会话/桌面事件、锁屏检测、错误映射
  - `tests/`：C++ 单测、金样本（光标、分类器、帧头/分帧）、fixture
- 工具链基线（ADR-002）：**C++20 + WinRT/Win32 + CMake + MSVC/Windows SDK**，支持 x64/arm64；静态链接 CRT（`/MT`）或明确 app-local VC runtime 方案以避免目标机额外安装，最终以 spike 验证并写 ADR；避免引入大型第三方框架，若使用 C++/WinRT/`wil` 等头文件库必须固定版本、记录许可进 SBOM。
- 产物：`ocu-native-helper.exe` 放在 `dist/windows/<arch>/`，与 `open-computer-use.exe` **同目录、同签名**分发；不嵌入 Go 主 exe 运行时解压到临时目录（AV/SmartScreen/签名链风险）。Go 侧启动时通过相对路径定位并校验存在/版本/可选签名，缺失时实时能力 `unavailable`，旧 `mcp` 仍可用。
- 版本协商：主 exe 构建时记录期望 helper API 版本/最低版本；启动握手互相报告 `protocolVersion`/`helperVersion`/能力；不匹配拒绝启动 helper并上报 `helper/version_mismatch`，不尝试半兼容运行。

### 2.2 进程生命周期与安全边界

- `runtime serve` 启动 helper（可惰性首用时启动，但建议在 runtime 启动时预热，空闲不采集）：
  - `CreateProcess` 隐藏控制台（`CREATE_NO_WINDOW`），桌面为当前交互式窗口站/桌面（不能跨服务会话创建 UI）；
  - 把 helper 加入以 runtime 为父的 **Job Object**（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`），runtime 退出/崩溃时系统终止 helper；
  - helper 在每次启动时接收/派生随机 IPC token（不落盘、不写命令行明文；通过环境块或继承句柄传递），管道名带随机后缀；管道 DACL 仅当前用户 SID + SYSTEM，客户端（runtime）连接时用 token/自身 PID 校验，helper 只接受来自当前用户/父 runtime 的连接；
  - helper 不接受网络连接、不放宽 ACL、不写数据库；不要求管理员权限；不创建计划任务/服务/开机启动项。
- helper 启动后状态：`idle`（MVP 不占用采集/不显示窗口）。收到 `capture.start`（Core 已完成 Electron main 采集授权）才初始化 WGC/D3D/MF；收到 `capture.stop`/EOF/会话结束释放全部设备。输入监控/覆盖层只属于后续阶段。
- 管道 EOF / runtime 退出 / `WM_ENDSESSION`：helper 立即执行紧急清理（按 `04` 释放全部 held input、`05` 隐藏销毁覆盖层/chrome、`02` 停止采集并释放 GPU/设备），然后退出；Job Object 兜底杀进程。
- 心跳：控制管道 ping/health 默认 1s；超时（例如连续 3 次）时 Core 认为 helper 不健康，记录 `helper/unresponsive`、降级媒体/覆盖层/接管能力并重启；正在执行的动作按 `03`/`04` 结果语义处理（unknown/interrupted），不重试。helper 退出码/崩溃由 watchdog 处理；连续崩溃采用退避，避免重启风暴。
- helper 崩溃后新 helper：Core 传入上次未确认释放的按键/按钮集合，执行 `input.releaseAll(force)`，再根据会话配置决定是否恢复媒体（需重新验证/授权，不自动重启采集）与覆盖层（静态 doc 可按 checkpoint 恢复，光标动画不恢复）。

### 2.3 IPC 通道与线协议

使用两条独立命名管道，避免高频视频样本阻塞控制/释放/确认命令：

| 管道 | 方向 | 内容 | 背压策略 |
| --- | --- | --- | --- |
| `\\.\pipe\ocu-helper-<runtimePid>-<random>-control` | 双向 JSON 行/帧（UTF-8，默认最大 1 MiB） | `hello`、命令/ack、事件（输入接管/停止/窗口/错误/健康/日志）、overlay/chrome、media 控制/反馈 | 控制/释放/确认命令永不丢弃；事件低优先级可合并/有界丢弃（除关键 input.takeover/stop/error 必达） |
| `\\.\pipe\ocu-helper-<runtimePid>-<random>-media` | helper→Core 二进制帧（加少量 ack 走 control） | 编码后视频样本（Annex-B AU + SPS/PPS）+ 帧头 | 有界队列；满时按 `02` 丢非关键 P 帧、保留关键帧并请求 IDR；绝不阻塞采集线程 |

**帧格式**（两条管道统一的外层 framing）：

```text
+--------+---------+------+-------+-------+--------+------------+------------------+
| magic  | version | type | flags | seq   | len    | headerCrc? | payload          |
| 4B     | u16     | u16  | u16   | u64   | u32    | 可选       | JSON 或样本字节  |
+--------+---------+------+-------+-------+--------+------------+------------------+
```

- `magic` 固定标识；`version` 外层帧版本；`type` 命令/ack/event/样本；`seq` 每方向单调；`len` 限制（control 1 MiB，media 样本默认 ≤ 8 MiB 可配）；读写端校验长度/溢出，坏帧报告 `helper/protocol_error` 并关闭连接（不尝试猜测/越界读）。
- 握手：连接后第一个 control 消息必须 `hello {token, protocolVersion, runtimePid, capabilities?}`；helper 校验 token/协议版本/调用者 SID 后回 `hello.ack {helperVersion, apiVersion, capabilities, sessionId?}`；超时/失败拒绝并退出。JSON 控制消息 schema 版本化，未知命令返回 `helper/unsupported_command`，不要静默忽略。
- **control 消息类型**（JSON 行，`id` 请求关联、`ack`/`event` 明确带类型）：
  - 基础：`hello` / `hello.ack`、`capabilities.get`、`health.ping`/`health.pong`、`shutdown`
  - 媒体控制：`capture.start {scope, options, grantRef}`、`capture.stop`、`capture.update`、`media.feedback {targetBitrateKbps?, fps?, requestKeyframe?}`、`media.ack {frameId, accepted, dropped?}`（或由 Core 确认接收窗口）
  - 覆盖层：`overlay.annotate {documentId, revision, ops}`、`overlay.clear`、`overlay.state`、`cursor.move`、`cursor.stop`、`window.track/unwatch`
  - 输入：`input.monitor.start/stop`、`input.hold {lease}`、`input.release {leaseId}`、`input.releaseAll {reason}`、`input.inject {action}`（具体动作注入/结果回报；迁移期 Global 输入可仍由 PowerShell 路径承担，但 held 登记必须一致）、`hotkey.configure`
  - Chrome：`chrome.captureIndicator.show/hide`、`chrome.stopPill.show/hide`、`chrome.consent.show {challenge}`、`chrome.consent.cancel {consentId}`
  - 事件（helper→Core）：`input.takeover`、`input.stop`、`input.lease_expired`、`input.state_mismatch`、`overlay.anchorLost`、`capture.interrupted {reason}`、`consent.decision {consentId, decision, channel, helloVerified?}`（仅本地真实 UI 结果；Core 校验 consentId/摘要/TTL）、`window.event`、`error {ocuCode, message, details?}`、`log.event`。
- **media 样本头**（二进制 payload 前固定结构，版本化、小端）：
  `magic/version/type/flags/seq/frameSeq/ptsUs/captureStartUs/encodeDoneUs/width/height/isKeyframe/sizeBytes/...`；payload 为 Annex-B AU（含必要 SPS/PPS）。具体字段以 `02` 的 `FrameMeta` 为准，header 只放关联/时间/大小/关键帧等需要零拷贝解析的字段，完整元数据可走 control/事件或扩展 header；pack 对齐/大小在 C++/Go 两端用共享测试向量验证。
- **media 反馈流控**：Core 通过 control 发 `media.feedback`（码率/fps/请求 IDR）与接收 credit/ack；helper 写 media 队列满时按策略丢帧并在下一帧 header/事件累计 `droppedFrames`，不能阻塞等待 control 写（独立线程/队列）。重启/重新协商后 `seq`/`frameSeq` 重新开始，Core 用新 IPC 会话重置映射。

### 2.4 线程与 COM 模型

helper 明确划分线程，所有共享状态只通过无锁/有界队列或明确锁保护，回调不得阻塞：

| 线程/执行单元 | COM 模型 | 职责 |
| --- | --- | --- |
| main/IPC 读线程 | 不初始化 COM（或 MTA） | 读 control pipe、解析/校验、分发命令到队列、写 ack；不执行 UIA/媒体/覆盖层 UI 操作 |
| IPC 写线程（每管道） | — | 有界写队列；control 优先队列，media 样本队列；断开时通知清理 |
| UI/message 线程 | STA（`RoInitialize`/`OleInitialize` 按需） | 创建隐藏消息窗口；overlay/chrome 窗口、WinEventHook、Raw Input/低级钩子、RegisterHotKey、D3D/DirectComposition/D2D 绘制提交；消息循环不阻塞 |
| Capture 线程 | MTA / WinRT 线程 | D3D11 设备/WGC FramePool/DXGI 捕获、FrameComposer；只把纹理/事件交给编码线程 |
| Encode 线程 | MTA（MF 异步回调） | Media Foundation MFT 初始化/编码/参数更新；回调轻量入队，不在回调里做重活 |
| ReleaseGuardian/watchdog 线程 | — | 独立超时/心跳/lease TTL 检查；紧急释放 held input（通过输入线程安全接口/原子标志），检测 control EOF 触发清理 |

- COM 资源（WGC/MediaFoundation/DirectComposition/Windows Hello）在其创建线程使用/释放，不跨 STA 调用；Windows Hello 调用在 UI/确认线程异步进行，不阻塞消息循环。
- 禁止在媒体回调、钩子回调、WndProc 中调用 Core/写管道阻塞等待；失败通过事件上报。
- helper 无独立 console/stdout 协议；诊断日志经 control pipe 上报（有界），避免产生额外文件默认落盘。

### 2.5 PowerShell UIA bridge 的保留与原生 UIA 迁移边界

- 阶段 1–3：`AutomationBackend` 主实现是现有 PowerShell bridge（`prewarmedBridge` + `runtime.ps1`）。所有 UIA 语义、失败提示、目标校验、读回结果以现有代码为行为基线；Go 只做接口包装与统一 Action 适配（`03`），不在 helper 里偷偷复制 UIA 逻辑。
- 为什么暂不迁移：现有 `runtime.ps1` 经过大量 Windows fixture/边界验证（UWP/模态/DPI/目标解析/模式读回等）；PowerShell 进程隔离规避了 UIA provider 缓存/挂起问题（`prewarmedBridge` 每进程一次请求就是为此）；把 UIA 塞进 helper UI/IPC 线程会把 provider 挂起扩大为整个实时会话卡死。
- 后续原生 UIA 方案（ADR-005，必须先 spike）：
  - 做成**独立 worker 进程**（例如 `ocu-uia-worker.exe` 或独立可重启子进程，而非与媒体/覆盖层同进程线程），保持 provider 卡死隔离；
  - 经 `AutomationBackend` 接口按能力逐项替换，顺序：①窗口/目标身份与几何查询 ②元素身份再校验/动作前检查 ③UIA pattern 动作（invoke/set value/select 等） ④完整 snapshot（树+格式化）；每一步必须有与 PowerShell 输出/安全语义/测试等价的证明，未达等价不切换；
  - 原生 UIA 不使用 helper 的 WebRTC/媒体状态机；失败时回退到 `PowerShellBridgeBackend`（按工具/能力配置），回退不弱化安全校验；
  - 不把 `runtime.ps1` 改写成前置条件；PowerShell bridge 至少保留为 fallback/兼容直到多版本 fixture 与性能证明成熟。

### 2.6 构建与分发集成

- 新增 PowerShell 构建脚本（如 `scripts/build-open-computer-use-native-windows.ps1`，最终命名随 `10`）调用 CMake/MSVC 生成 x64/arm64 helper；CI Windows job 构建并跑 C++ 单测/产物校验；主 Go 构建脚本可依赖/验证 helper 存在，但旧构建只需 Go exe 时应继续成功并上报实时能力不可用（除非发布任务要求 helper）。
- npm `build-packages.mjs` 与发布归档加入 helper 文件、校验和/签名/版本；launcher 解析路径优先同目录 helper，缺失/版本不符明确提示运行 `ocu doctor`/安装包；不要剥离签名或修改已签 exe。
- SBOM/许可：记录 CMake/Windows SDK/纯 Go 依赖/任何第三方头文件库/GitHub Actions 工具；Pion 与 pure-Go SQLite 进入 SBOM；不捆绑未授权编码器。

---

## 3. 修改方案

### 新增/修改文件

- 新增 `apps/OpenComputerUseNativeWindows/` 工程骨架（CMakeLists.txt、src/ipc、src/win、src/media、src/overlay、src/input、src/chrome、tests）；阶段 1 先只实现 IPC/health/capabilities 的最小 helper，媒体/覆盖层/输入按 `02/04/05` 逐步填充。
- Go：`internal/helperipc/{client,frame,protocol,manager}.go`，负责启动/握手/双管道/心跳/重启/版本校验；`internal/automation` 保持 PowerShell backend，并定义 `AutomationBackend` 接口供未来 worker 替换。
- 脚本/文档：native build script、`scripts/npm/build-packages.mjs`、launcher/版本检查、`10` 中的打包/签名脚本；`docs/ARCHITECTURE.md`/`SECURITY.md`/`RELIABILITY.md` 在阶段 2/5 同步更新 helper 边界与限制。
- 测试：C++ 单测（帧编解码/长度攻击/handshake/样本队列丢弃/lease mirror/金样本运动/输入分类）；Go `helperipc` 集成测试用 fake helper + 真 helper（非交互/交互 job）；桌面 fixture 验证 helper 启动/退出/崩溃/Job Object/管道 DACL/无采集空闲/版本不匹配拒绝。

### 分步落地

1. **阶段 0/1**：搭工程与最小 helper（仅 IPC control pipe + health/version + 紧急退出）；Go 实现 helper 启动/握手/心跳/fake helper 测试框架；不启用 capture/overlay/input 功能，能力报 unavailable。
2. **阶段 2**：helper media 管道 + WGC/MF 编码骨架（`02`）；Job Object、崩溃/重启降级、媒体反馈/样本队列。
3. **阶段 3–4**：control 扩展 overlay/input/chrome；按 `04`/`05` 实装模块；验证线程隔离（媒体/UI/输入互不阻塞）。
4. **阶段 5–6**：Windows Hello、辅助诊断转发、x64/arm64 构建/签名/打包（`10`）；启动原生 UIA spike（独立 worker，不在关键路径）。

### 对现有代码的影响

- 主 Go 构建/测试路径不强制依赖 helper（可缺省构建）；默认 `open-computer-use mcp` 不启动 helper/不连管道。
- `prewarmedBridge` 的 `runtime.ps1` 嵌入和调用路径保留；不因架构重构删除现有 Windows smoke 依赖的入口。
- 发布产物从单 exe 变为“同目录两个签名的 exe”（以及安装包），需要更新 `scripts/npm/build-packages.mjs`、README/安装说明/版本检查，确保旧用户升级后旧入口仍能运行。

---

## 4. 验证与风险

- **IPC 安全/健壮**：无 token/错误 token/跨用户/非父进程连接拒绝；坏 magic/超大 len/截断帧不越界、不崩溃；版本不匹配明确拒绝；管道 DACL 验证；helper 不监听任何 TCP/UDP、不访问网络；JSON 线协议/媒体 header 共享向量双端一致。
- **进程/线程**：空闲 helper 不占用采集、不显示窗口/指示器；媒体/overlay/输入命令并发下 UI 线程不阻塞（用注入长延时/压力测试）；EOF/Job Object 终止时无残留窗口/采集/held input；helper 崩溃重启后动作结果 unknown/interrupted 不重试、overlay/media 降级可见。
- **兼容**：旧 Go exe（无 helper）构建/测试/旧 MCP 全通过；带 helper 实时模式下 PowerShell UIA 行为不变（对照 `03` 的旧工具测试）。
- **风险**：C++/WinRT 工具链/Windows SDK 版本、arm64 交叉/原生构建、静态 CRT 与 Media Foundation/DirectComposition 兼容需 CI 实机验证；helper 签名/更新与主 exe 版本同步是发布风险，必须版本协商并在诊断中暴露；原生 UIA worker 若 spike 不过不进入主线，不以“性能”为由让 provider 挂起拖垮实时会话。
