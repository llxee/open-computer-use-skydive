# S2 Spike：最小 Windows 原生 helper 媒体链路

> 状态：2026-12-15 创建；**计划文档，尚未执行**。这是 MVP 阻断级 spike（对应 [`../12-mvp.md`](../12-mvp.md) §6 S2、[`../02-media-pipeline.md`](../02-media-pipeline.md)、[`../08-windows-native-helper.md`](../08-windows-native-helper.md) 与 [`../adr/0002-native-helper-media-pipeline.md`](../adr/0002-native-helper-media-pipeline.md)）。本轮不写实现代码、不改脚本。
>
> 事实前提：当前机器 Windows 11 build 26220 交互桌面、双屏、RTX 4080 Laptop + Intel UHD；VS 18 / MSVC 14.51 / CMake / Windows SDK 10.0.26100 已安装但**不在默认 PATH**；Go 不在 PATH（`.go-version` 为 `1.26.1`）；Node `v24.11.0` / npm `11.6.2`；仓库**没有** C++/WinRT/WGC/Media Foundation/WebRTC/helper 代码；`.github/workflows/windows-observation.yml` 未包含 helper/Electron 路径。以下所有步骤均为待执行计划，不得把计划条目当作已验证结论。

---

## 1. 目标与阻断关系

**目标**：验证 MVP 所需的最小原生 helper 媒体纵切：

1. 仅用 PowerShell 引导 VS/MSVC/CMake/Windows SDK（`vswhere`/`vcvars`），可重复构建 C++20/WinRT 的 `ocu-native-helper.exe` 最小工程；
2. 主显示器 **WGC** 采集 → D3D11 合成/缩放（及 BGRA→NV12）→ **Media Foundation H.264** 编码（硬编优先、软编回退/能力标注），固定参数：`fps=30`、长边 ≤1920、码率 4–6 Mbps、GOP 2s、无 B 帧、启动 IDR、PLI 请求 IDR；
3. `control` + `media` 双命名管道（token/DACL/hello/version/capabilities/health.ping/capture.start/capture.stop/media.feedback；media 管道定长帧头 + Annex-B 访问单元元数据）与 Go helper client；
4. Go helper client → Pion → S1 Electron `<video>` 端到端真实解码，且能确认视频来自真实主屏内容（画面变化/像素证据）；
5. Job Object `KILL_ON_JOB_CLOSE` 生命周期、杀旧 helper 并等待退出后再重启、重启不自动恢复采集；helper 缺失/版本不匹配/编码器不可用/主屏缺失明确错误；
6. 无媒体落盘验证；用实际像素检查 Electron main 原生确认对话框/采集指示是否进入视频。若会进入且无法可靠排除，阻断 M1 并先评审、回写 MVP/ADR 的交互或采集策略；
7. 记录 capture→encode→Go receive 的 p50/p95、丢帧、CPU/内存与构建/运行证据，写入 ADR-0002 并决定是否降级/软件回退/设置平台门槛。

**阻断关系**：S2 是 M1 真媒体纵切的阻断项；最终通过必须经过 S1 的 Pion↔Electron 真实解码链路。S2 的构建链、WGC 抓帧、MF 编码、双管道可与 S1 部分并行；控制面/管道可先用 fake helper 或预编码样本验证，但**fake 视频只能先验控制面，不能宣称真媒体完成**。未通过前，不得用 `PrintWindow`/CPU 截屏/伪造画面冒充连续媒体，也不得把未实现能力写成 `available`。

---

## 2. 前置条件

### 2.1 已核实环境事实（非验证结果）

| 项 | 已核实事实 | 对 S2 的要求 |
| --- | --- | --- |
| OS/桌面 | Windows 11 build 26220，交互式桌面、双显示器 | 记录主屏/副屏布局、物理矩形、DPI/缩放、HDR 开关；需已解锁交互桌面（非 Session 0/服务），测试期间不锁屏 |
| GPU | RTX 4080 Laptop + Intel UHD（混合显卡） | 必须确认主显示器对应哪个 DXGI adapter，以及硬件编码 MFT/D3D11 设备是否匹配；记录 adapter LUID/厂商/驱动版本与跨适配器拷贝（如有） |
| VS/MSVC/CMake/SDK | VS 18 / MSVC 14.51 / CMake / Windows SDK 10.0.26100 已装但不在默认 PATH | 用 PowerShell 引导 `vswhere`/`vcvars`；实测 CMake 生成器、`cl`/`link`/SDK 版本与 C++/WinRT 头是否可用；写入 ADR-0002 |
| Go | `.go-version` 为 `1.26.1`；当前 `go` 不在 PATH | 安装/引导 Go 1.26.1 用于 helper client/Pion；记录版本与依赖许可证 |
| Node/npm | Node `v24.11.0` / npm `11.6.2` | 用于 S1 Electron 宿主/指标脚本；本 spike 不新增 npm 运行时依赖 |
| Electron | `clients/electron/` 已锁定 Electron `45.7.0` 并完成 M0 fake-track 闭环；本机二进制经镜像安装 | S2 最终仍依赖 S1 的真实 H.264 媒体解码，不能把 M0 fake track 当作媒体证据（版本锁定见 [`S1-webrtc-spike.md`](S1-webrtc-spike.md)） |
| 原生代码 | 仓库无 C++/WinRT/WGC/MF/helper/IPC 实现 | 从实验工作区最小工程开始；不修改旧 `apps/OpenComputerUseWindows` mcp/call/snapshot 与 `runtime.ps1` |
| 构建脚本/CI | 现有 `scripts/build-open-computer-use-windows.sh` 为 Bash、只产单个 Go exe；`windows-observation.yml` 无 helper/Electron 路径 | S2 需验证仅 PowerShell 的原生构建脚本（实验分支）；CI 接线留待执行计划，不在本轮修改 |

**明确未验证/未实现**：WGC 抓帧、D3D11 VideoProcessor/颜色转换、MF 硬编/软编、Annex-B 输出/强制 IDR、双管道、Job Object、Electron 原生对话框像素排除均未实现；不得声称已通过。

### 2.2 权限与工具条件

- 当前用户可运行交互式桌面进程、创建当前用户作用域命名管道、`CreateProcess` 启动当前目录/实验目录下的 helper；不要求管理员，不创建服务/计划任务/开机启动项。
- 使用 PowerShell 7（或仓库既有 PowerShell 环境）执行构建与编排；不依赖 Bash/macOS 工具（不得把 `.sh` 作为 S2 构建/验收路径）。
- 不关闭 Windows Defender/防火墙；不下载第三方编码器/来源不明的 helper 二进制；不捆绑未经许可的编码器。
- GPU/驱动稳定可用；测试期间接通电源、关闭锁屏/休眠/屏保，关闭其他占用 GPU/编码器的应用；记录电源计划。
- 若需人工操作（检查原生对话框/采集指示、锁屏/UAC 等），按 runbook 明确记录为人工步骤，不伪装成自动测试。

---

## 3. 待回答问题

| 编号 | 问题 | 证据形式 |
| --- | --- | --- |
| Q1 | `vswhere`/`vcvars` 在该机 VS 18 上能否正确定位 MSVC 14.51/CMake/SDK 10.0.26100？CMake 生成器/工具集名称是什么？能否只靠 PowerShell 重复构建 x64 Release？ | `vswhere`/`vcvars`/`cmake --help`/构建日志、两次干净构建产物与哈希 |
| Q2 | C++/WinRT 头文件、Windows SDK 10.0.26100 与 WGC/WinRT API 是否能直接编译链接？`/MT` 静态 CRT 与 MF/WinRT 是否兼容？产物依赖哪些 DLL（`dumpbin /dependents`）？ | compile/link 日志、`dumpbin`、build-info |
| Q3 | 主显示器对应哪个 DXGI adapter？在混合显卡（RTX 4080 Laptop + Intel UHD）下 WGC 采集用哪个 D3D11 device？硬件编码 MFT 是否可用、是否接受该 D3D11 纹理（NV12、DXGI device manager）？ | GPU/adapter 枚举、`MFTEnumEx` 列表、编码器选择日志、能力报告 |
| Q4 | WGC 主显示器采集能否稳定以 30fps 输出真实画面（非黑屏/陈旧帧）？主屏分辨率/DPI/HDR 状态如何影响格式与缩放？ | 抓帧统计、首帧亮度/颜色检查、测试图案变化像素证据、显示器元数据 |
| Q5 | D3D11 合成/缩放与 BGRA→NV12（VideoProcessor 或 shader/staging）在实际主屏分辨率下性能/颜色是否正确？超过长边 1920 时如何缩放且保持偶数尺寸/比例？ | 缩放/颜色测试图案对比、GPU/CPU 开销、实际编码尺寸 |
| Q6 | Media Foundation H.264 实际输出哪些编码器（HW/SW）、vtable/参数如何？无 B 帧、2s GOP、30fps、4–6 Mbps、启动 IDR 是否可强制并验证？输出是 Annex-B 还是 AVCC？SPS/PPS 如何携带？ | `encoder-capabilities.json`、编码参数/码流 NAL 检查、IDR/关键帧时间戳 |
| Q7 | PLI（RTCP）→ Go `media.feedback` → helper 强制下一帧 IDR 的闭环延迟和成功率？ | `pli-idr.json`、关键帧时间戳/码流证据 |
| Q8 | control/media 双管道（token/DACL/hello/version/capabilities/health.ping/capture.start/stop/media.feedback；media 定长帧头 + Annex-B AU）在真实负载下是否正确、无阻塞、坏帧安全？ | 握手/负例结果、共享帧头向量、吞吐/延迟、管道日志 |
| Q9 | Job Object、强杀 runtime/helper、旧 helper 终止并等待退出后重启、重启不自动采集是否成立？缺失/版本不匹配/编码器不可用/主屏缺失是否明确错误、无虚假画面？ | 生命周期时间线、进程/管道快照、错误用例结果 |
| Q10 | Electron main 原生确认对话框/采集指示是否出现在 WGC 捕获画面中？若出现能否用 `WDA_EXCLUDEFROMCAPTURE`/contentProtection/移屏/暂停等方式排除？对 MVP 方案有何影响？ | 实际像素/帧对比、截图/坐标记录、MVP 调整结论 |
| Q11 | 固定参数连续 5 分钟的真实媒体链路（capture→encode→Go receive→Pion→Electron 解码）是否稳定？capture→encode→Go receive 的 p50/p95、丢帧、CPU/内存基线是多少？ | 5 分钟指标 JSON/CSV、Electron rVFC 证据（复用 S1）、失败/重试记录 |
| Q12 | 是否存在任何媒体文件落盘/默认写入？helper 是否不监听/不发起任何网络连接？ | 文件系统前后快照/ProcMon 证据、端口/连接检查 |

---

## 4. 前置引导与建议工作区

### 4.1 PowerShell 引导 VS/MSVC/CMake/SDK（计划命令）

```powershell
# 1) 定位 VS（VS 18 若为 Preview/BuildTools，按实际加 -prerelease 或 -products *）
$vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
& $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath -format json

# 2) 通过 vcvars 环境检查 MSVC 与 SDK 是否就绪（在 cmd 子进程里 call，再回到 PowerShell）
$vsPath = '<vswhere 返回的安装路径>'
cmd /c "call `"$vsPath\VC\Auxiliary\Build\vcvars64.bat`" && where cl && cl && cmake --version && echo %WindowsSdkDir% && echo %WindowsSDKVersion%"

# 3) 检查 SDK 10.0.26100 头/库与 C++/WinRT 头
Get-ChildItem (Join-Path ${env:ProgramFiles(x86)} 'Windows Kits\10\Include') -Directory | Select-Object Name
Get-ChildItem (Join-Path ${env:ProgramFiles(x86)} 'Windows Kits\10\Include\10.0.26100.0') -Directory | Select-Object Name

# 4) CMake 若不在 PATH，记录其完整路径/版本；列出可用生成器以确定 VS 18 对应名称
$cmake = Get-Command cmake -ErrorAction SilentlyContinue
if (-not $cmake) { $cmake = Join-Path $vsPath 'Common7\IDE\CommonExtensions\Microsoft\CMake\CMake\bin\cmake.exe' }
& $cmake --version
& $cmake --help | Select-String -Pattern 'Visual Studio|Ninja'
```

- 把实际得到的 VS 安装路径/版本、MSVC `cl` 版本（14.51 实测）、CMake 版本与生成器名称、SDK 版本、`vcvars` 是否可用记录到 `run-meta.json`/`build/`。
- 若 VS 18 生成器 CMake 尚不支持，记录错误并评估：用 `vcvars64.bat` 初始化后用 Ninja/相对支持的生成器，或安装/使用支持该工具集的 CMake 版本；不得依赖 Bash 或手改路径硬编码进正式脚本。
- 上述命令为待执行计划，环境事实仅说明“已安装但不在默认 PATH”，**未验证可编译**。

### 4.2 建议工作区与最小实现范围（仅 spike）

- 建议临时分支/worktree 中建 `experiments/s2/`（名称可调整但需与旧路径隔离）；不要修改 `apps/OpenComputerUseWindows/` 旧 mcp/call/snapshot 逻辑、`runtime.ps1` 与旧测试期望。
- 最小 C++ 工程（`experiments/s2/native/`，后续可晋升到 `apps/OpenComputerUseNativeWindows/`）：
  - `CMakeLists.txt`：C++20、Release x64、`/W4`/`/permissive-`/`/utf-8`，测试 `/MT` 静态 CRT（记录结论）或明确的运行时方案；链接系统库（`windowsapp`、`d3d11`、`dxgi`、`mf`、`mfplat`、`mfuuid`、`ole32`、`user32`、`shcore`、`advapi32` 等，按实际编译错误增补并记录）；WinRT/Win32 用 Windows SDK 自带头，不引入大型第三方框架；若使用 `wil`/C++/WinRT NuGet 等必须固定版本、记录许可进 SBOM 计划。
  - 最小源文件：`main/ipc`（双命名管道、帧编解码、hello/version/capabilities/health/capture.start/stop/media.feedback）、`win`（会话/显示器/错误/SID/ACL）、`media`（WGC 主屏、D3D11 合成缩放/BGRA→NV12、MF H.264 编码、样本队列）；单测/共享向量（帧头/坏帧/队列）可放 `tests/`。
  - 只启动/采集主显示器，不实现覆盖层/输入/确认面板/网络/业务状态机/持久化；不做音频/窗口/多屏/HDR/ABR/编码器热切换。
- Go 最小 client（`experiments/s2/go/` 或与 S1 共用实验 module）：
  - 创建 Job Object + `CreateProcess` 隐藏控制台（`CREATE_NO_WINDOW`）启动 helper；随机管道后缀与 token（通过环境块或继承句柄传递，**不写命令行明文**，记录方式）；hello/版本协商/capabilities/health.ping；双管道读取；media 帧头解析；调用 Pion 视频轨（复用 S1 的发送路径/最小 Pion 代码）；向 Electron 提供媒体（复用 S1 的 Electron 最小宿主）。
  - helper 缺失/版本不匹配/编码器不可用/主屏缺失的明确错误映射与日志；不修改旧 Go 入口行为。
- 构建脚本（实验分支中，如 `experiments/s2/scripts/build-open-computer-use-native-windows.ps1`；正式位置/命名由执行计划定）：
  - 仅 PowerShell；内部引导 `vswhere`/`vcvars`、调用 CMake 配置/构建、复制 helper 到本地输出目录（实验阶段放 `experiments/s2/out/amd64/` 或 `artifacts/spikes/S2/bin/`，不污染 `dist/`/`apps/`，若需验证最终路径需另行评审）；输出 build-info（版本、哈希、依赖 DLL、时间、命令退出码）。
  - 验收要求：不依赖 Bash/macOS；可在干净 build 目录连续构建两次成功。
- S1 依赖：S2 最终端到端需 S1 Electron `<video>` 解码证据；若 S1 尚未可用，可先用 S1 的静态视频/最小 Electron 宿主或 fake helper 预编码样本验证控制面/管道，但必须标明 **fake 控制面预验，不算 S2 真媒体通过**。

---

## 5. 执行步骤（分步、预期证据）

> 每步证据写入 `artifacts/spikes/S2/<step>/`，在 `gate-checklist.md` 逐项记录 PASS/FAIL/BLOCKED/NOT VERIFIED 与命令/退出码。失败保留原始记录；任何伪造/静态假画面都必须明确标记并不得用于通过判定。

### 步骤 0：环境、GPU/显示器与构建链探测

1. 记录：
   - UTC 时间、Windows 版本/构建、确认交互式桌面会话（非 Session 0/服务）、电源计划、测试期间电源/锁屏策略；
   - 双显示器布局：主屏/副屏 HMONITOR、物理矩形（含负坐标）、分辨率、缩放/DPI、HDR 状态（`DISPLAYCONFIG_GET_ADVANCED_COLOR_INFO` 或系统设置人工确认，记录方式）；
   - GPU 适配器列表：`Get-CimInstance Win32_VideoController | Select Name, DriverVersion, VideoModeDescription, AdapterCompatibility`，DXGI adapter LUID/厂商/显存，以及主显示器与适配器关系（辅助用 PowerShell/C++ 探测小程序或 `dxdiag` 输出，记录命令）；
   - VS/CMake/SDK/MSVC 按 §4.1 引导后的实际版本；Go/Node/npm/Electron/Pion 版本；git commit/实验工作区。
2. 运行 §4.1 命令并保存输出到 `env/`、`build/toolchain.txt`；确认 `cl`、`cmake`、SDK 10.0.26100 与 C++/WinRT 头可用。
3. 预期证据：`run-meta.json`、`env/display-gpu.json`、`build/toolchain.txt`；若任一工具链不可用，标记 `BLOCKED` 并先解决/记录，不得假定可用。

### 步骤 1：最小 C++20/WinRT CMake 工程与 PowerShell 构建

1. 建立最小工程（单 exe，先只实现 `main` + 版本/自检/`capabilities`/命名管道骨架，不含真实采集），`CMakeLists.txt` 启用 C++20、`WIN32`/控制台子系统按隐藏启动需求选择并记录、`/MT` 实验、目标 `ocu-native-helper.exe`（或实验名），链接必要 WinRT/Win32/MF 系统库。
2. 编写/运行仅 PowerShell 的构建脚本（§4.2）：干净 build 目录 → 配置 → Release x64 构建 → 输出 helper 与 `build-info.json`。
3. 验证：
   - 两次删除 build 目录后构建均成功、退出码 0；记录配置/编译/链接日志与耗时；
   - `dumpbin /headers` 确认 x64；`dumpbin /dependents` 列出依赖 DLL（全部为系统 DLL 或无未声明第三方 DLL）；记录 `/MT` 是否成功及运行时依赖结论（写入 ADR-0002）；
   - 确认构建脚本仅用 PowerShell，无 Bash/macOS 工具调用；`Get-ChildItem` 检查输出目录无多余源码/临时文件；
   - 运行 `--version`（或等价）验证可执行文件能在当前交互桌面启动。
4. 预期证据：`build/configure.log`、`build/build.log`、`build/dumpbin-headers.txt`、`build/dumpbin-dependents.txt`、`build/build-info.json`、两次构建哈希/结果；失败尝试与修正保留。

### 步骤 2：双命名管道骨架、hello/版本/capabilities/health

1. helper 启动后创建两条命名管道（名称含 runtime pid/随机后缀；`control` 与 `media` 分离），设置 DACL 仅当前用户 + SYSTEM（记录构造方式/SDDL），拒绝远程客户端（按 Win32 `PIPE_REJECT_REMOTE_CLIENTS` 等实际 API），首帧要求 `hello {token, protocolVersion, runtimePid, ...}`；token 由 Go runtime 生成并通过环境块/继承句柄传入（不写命令行明文，记录并评审），校验失败/超时退出。
2. 实现最小 control 命令：`hello`/`hello.ack`（含 helperVersion/apiVersion/capabilities）、`capabilities.get`、`health.ping`/`health.pong`、`capture.start {scope, options}`、`capture.stop`、`media.feedback {requestKeyframe?, targetBitrateKbps?, fps?}`、`shutdown`；未知命令明确返回 `helper/unsupported_command`，不静默忽略。
3. media 管道帧格式：外层固定头（`magic/version/type/flags/seq/len`，可含可选校验）+ 样本头（`frameSeq/ptsUs/captureStartUs/encodeDoneUs/width/height/isKeyframe/sizeBytes/droppedFrames` 等，固定小端布局）+ payload（Annex-B AU，含 SPS/PPS）；在 C++/Go 两端共享 golden 向量（小端/对齐/大小/坏 magic/截断/超大 len/坏长度），越界/畸形帧拒绝并安全关闭，不崩溃。
4. 测试：
   - 正确 token/角色正例；错误/缺失 token、错误 protocolVersion、未知命令、超大/截断/坏帧被拒绝并关闭/退出；
   - 管道 DACL/SDDL 检查；`health.ping` 周期/延迟；`capabilities.get` 如实报告（无编码器时 unavailable，不夸大）；
   - `capture.start` 前不初始化 WGC/MF（用日志/资源/设备占用确认）；`capture.stop` 幂等。
5. 预期证据：`pipe/` 下 SDDL/ACL、握手/负例 `pipe-tests.json`、帧格式共享向量与测试输出、`capabilities.json`（骨架阶段）、脱敏日志。

### 步骤 3：WGC 主显示器采集与 D3D11 合成/缩放

1. 采集准备：
   - 进程启动早期设置 per-monitor v2 DPI awareness；枚举显示器找到主显示器（`MONITORINFOF_PRIMARY` 或物理原点），记录 HMONITOR/rect/DPI；
   - 选择与该主屏关联的 DXGI adapter，创建 D3D11 硬件设备（记录 adapter LUID/厂商/feature level、设备创建失败时的明确错误）；创建 WinRT `IDirect3DDevice`；检查 `GraphicsCaptureSession::IsSupported()`，不支持/失败明确报错（不得回退到 CPU 截屏/PrintWindow 冒充）；
   - 用 `IGraphicsCaptureItemInterop` 创建主显示器 `GraphicsCaptureItem`；`Direct3D11CaptureFramePool::CreateFreeThreaded`（B8G8R8A8_UNorm，主屏物理尺寸）→ `GraphicsCaptureSession::StartCapture`；`FrameArrived` 回调只取帧引用/时间戳并入队，不做重活；记录 WGC 实际帧间隔与丢帧。
2. 实际画面验证（先不做编码也可）：
   - 采集 10–30 秒，验证帧数/帧间隔、`capture_stop` 后停止出帧；
   - 首帧/周期帧像素检查：读取回读样本或 GPU 统计确认不是全黑/恒定假帧；在主屏显示已知高对比测试图案（合成 WPF/Electron 色块窗口，含变化计时器/移动色块），验证视频内容随之变化（像素差异、颜色块位置）且**只包含主屏范围**（副屏窗口内容不进入主屏帧）；
   - 实测分辨率/缩放：若主屏超出长边 1920，GPU 等比缩放至长边 ≤1920 且宽高为偶数（记录原始 rect/编码尺寸/scaleFactor）；若主屏 ≤1920，记录是否 1:1 或按目标缩放；
   - 记录当前是否启用 HDR：MVP 不做 HDR→SDR；若 HDR 开启导致格式/颜色不符合预期，按能力/错误记录并评估测试时关闭 HDR 或在能力中标 `unavailable/limitation`，不得假装正确。
3. BGRA→NV12：用 D3D11 VideoProcessor（或等效 GPU shader/转换路径）完成缩放/色彩转换输出 NV12 纹理；记录所用路径、色彩空间/范围（BT.709/Limited 等，按实际实现）与测试色块颜色偏差（允许编码损失，但不能明显错色/黑屏/倒置）；记录该路径在混合显卡下是否正常工作。
4. 预期证据：`capture/` 下捕获统计（帧数/FPS/间隔/丢帧）、首帧/周期帧亮度或颜色统计、测试图案像素差异/截图（本地、仅合成图案）、`display-gpu.json`、主屏/编码尺寸/scaleFactor 记录、缩放选择说明。

### 步骤 4：Media Foundation H.264 编码与固定参数

1. 枚举/探测编码器：
   - 用 `MFTEnumEx`（`MFT_CATEGORY_VIDEO_ENCODER`，输出 `MFVideoFormat_H264`，输入 `MFVideoFormat_NV12`，枚举硬件/软件/同步/异步标志）列出全部 MFT：名称、CLSID、flags（是否 HW）、支持格式；记录到 `encoder-capabilities.json`；
   - 硬件优先：尝试与采集 D3D11 设备同 DXGI adapter 的硬件 MFT（DXGI device manager + D3D11 纹理 NV12 输入，按实际 API/属性设置；异步 MFT 按需 `MF_TRANSFORM_ASYNC_UNLOCK` 等）；硬件不可用/失败明确记录失败原因并回退到系统软件 H.264 MFT（通过 staging copy 喂 NV12 系统内存输入）；能力中如实标注 `encoder=mf_h264_hw` / `mf_h264_sw` 与 limitations；
   - 如本机有多个硬件编码器（RTX 与 Intel UHD 可能各有），分别探测并记录选择依据与结果。
2. 参数配置（固定基线，实际以 `media.state`/记录为准）：
   - 输出类型：`MFMediaType_Video`/`MFVideoFormat_H264`、`MF_MT_FRAME_SIZE`（如 1920×1080 或按主屏等比长边 ≤1920；720p 对应 1280×720 或等比长边 1280）、`MF_MT_FRAME_RATE = 30/1`（`fpsMax=30`）、逐行、`MF_MT_AVG_BITRATE` 设为 4–6 Mbps 内明确值（例如 5,000,000；记录实际值与码控模式）、`MF_MT_MPEG2_PROFILE`（先按实测与 Chromium 兼容选 Main/High，记录 `profile-level-id`）；
   - 编码属性：`CODECAPI_AVEncMPVDefaultBPictureCount=0`（无 B 帧）、`CODECAPI_AVEncMPVGOPSize=60`（2s@30fps）、`CODECAPI_AVLowLatencyMode=TRUE`、码控/平均/最大码率设置（`CODECAPI_AVEncCommonRateControlMode`、`CODECAPI_AVEncCommonMeanBitRate` 等，记录实际支持）、启动时强制关键帧（`CODECAPI_AVEncVideoForceKeyFrame` 或等价机制，按实际 MFT 验证）；输入类型 `MFVideoFormat_NV12` 对应尺寸/帧率；记录所有设置成功的属性与不支持的属性；
   - 实际验证输出：解析码流起始码/NAL 类型，确认 Annex-B 或若为 AVCC 则转换为 Annex-B；确认 SPS(7)/PPS(8) 可用并在 IDR 前随流发送/缓存；首帧/首个可解码访问单元为 IDR(5)；检查 GOP 约 2s（60 帧）、无 B 帧（解析 SPS `max_num_reorder_frames`/`max_dec_frame_buffering` 或 slice header 断言，或记录未能直接解析的部分并辅以解码测试）；记录码率/帧大小实测；
   - 时间戳/元数据：基于 QPC 记录 `captureStartUs`、`encodeDoneUs`、单调 `ptsUs`、`frameSeq`、`width`、`height`、`isKeyframe`、`sizeBytes`、`droppedFrames`；验证单调、30fps 步进约 33.3ms、启动 IDR 与 GOP 关键帧间隔；
   - 如 MF 输出 SPS/PPS 位于 `MF_MT_MPEG_SEQUENCE_HEADER` 而码流不含，按实际记录并在发送 AU 前 prepend（不得省略导致 Chromium 解码失败）。
3. 编码测试：
   - 对测试图案编码 ≥30 秒，检查输出 NAL 统计/关键帧间隔/码率/无 B 帧/无错误；尝试收到强制 IDR 请求后下一帧为 IDR；
   - 验证硬编失败时的软件回退路径确实切到 `mf_h264_sw` 且能力如实标注；若本机无法让硬编失败，则通过可控测试注入/测试构建（非生产后门）覆盖失败分支并记录；记录硬/软编实际测试结果。
4. 预期证据：`encode/` 下 `encoder-capabilities.json`、`encoder-params.json`、`nal-stats.json`、`keyframe-timestamps.csv`、`bitrate.csv`、硬/软路径结果与失败日志、SPS/PPS/IDR 检查记录。

### 步骤 5：media 管道传输、Go helper client 与 Pion/Electron 端到端

1. helper 将编码后的 Annex-B AU + 样本头通过 media 管道独立写线程发送；有界队列满时按设计丢非关键帧/保留关键帧并累计 `droppedFrames`，绝不阻塞采集/编码线程；control 通道的 `media.feedback` 不阻塞 media 写；管道断开/EOF 立即停止采集并释放资源退出。
2. Go helper client：
   - 通过命名管道连接并完成 hello/version/capabilities/health；读取 media 帧头/Annex-B AU 并校验帧头/长度/顺序；向 Pion 视频轨提供真实样本（复用 S1 选定的发送路径、90 kHz 时间戳映射、首帧 IDR/PLI 处理）；
   - 收到接收端 PLI 时经 control 发 `media.feedback {requestKeyframe:true}`；记录 helper 收到 feedback → 下一个 IDR 输出/发送的延迟；
   - 验证 helper 无网络：`Get-NetTCPConnection`/`Get-NetUDPEndpoint`（按 helper PID）无监听/连接；只有 Go/Pion 的本机 WebRTC 流量（按 S1 结论）。
3. 端到端（依赖 S1 Electron `<video>` 解码）：
   - Electron 收到 Pion H.264 视频并真实解码：`videoWidth > 0`、rVFC 帧计数；主屏上切换/移动合成测试图案（色块/计时器），验证视频内容同步变化（截取帧/像素颜色对比），排除静态假视频；
   - 验证 PLI→IDR 在端到端链路中恢复画面（如通过接收端触发 PLI/模拟丢包并观察下一 IDR）；
   - 若 S1 暂时未就绪：可用 fake helper/预编码 Annex-B 样本验证 Go/Pion 管道与控制面，但明确标注“**仅控制面/管线预验，不是真媒体 S2 通过**”；最终必须补真实 WGC→MF→Pion→Electron 证据。
4. 预期证据：`pipe-media/` 帧头向量/吞吐结果、`end-to-end/` 端到端日志、Electron 视频 stats（引用 S1 格式）、测试图案像素/帧对比、`pli-idr.json`、网络端点检查。

### 步骤 6：生命周期、Job Object、旧 helper 回收与错误用例

1. **Job Object / 启动**：
   - Go runtime 创建 Job Object 并设置 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`；以 `CREATE_NO_WINDOW`（必要时 `CREATE_SUSPENDED` 后先 Assign 再 Resume）启动 helper 并加入 Job；token/管道名随机化；等待 hello/版本协商完成；
   - 验证：helper 空闲（未 `capture.start`）不占用采集设备/不显示窗口/不高 CPU；`capture.start/stop` 启停正确。
2. **强杀与重启语义**：
   - 强杀（`Stop-Process -Force`/TerminateProcess）runtime 进程 → 验证 helper 经 Job Object 被终止，无残留 helper 进程/管道/窗口/采集；记录时间线；
   - 强杀/挂起 helper（如挂起进程模拟无响应）→ runtime 检测管道 EOF/health 超时，报告 `media=degraded/unavailable`（明确原因），**先终止并等待旧 helper 退出**（`TerminateProcess` + `WaitForSingleObject`，确认进程/管道消失）再重启；重启后保持 capture stopped，**不自动恢复采集**，需重新 `media.start`/授权；
   - 验证 kill 旧 helper 后新 helper PID 不同、旧管道不可用；重复进程/句柄检查无残留。
3. **明确错误用例**：
   - helper 缺失（改名/移动到不存在路径）→ `helper/unavailable`（明确、旧 mcp 不受影响）；
   - 版本不匹配（测试用不同 apiVersion/测试构建或 fixture 篡改 hello，不改生产逻辑）→ `helper/version_mismatch`，拒绝启动/终止不半兼容运行；
   - 编码器不可用（硬件与软件都不可用的受控测试注入/测试构建，不添加生产假成功开关）→ 明确 `media/unavailable`/编码器错误，不伪造画面；同时单独验证“硬件不可用→软件回退成功且能力标注 `mf_h264_sw`”；
   - 主屏缺失（显示器枚举器故障路径通过可注入测试/单测或等效非交互会话验证；不要添加生产后门；物理移除显示器若无法安全执行则记录为需人工/单测覆盖）→ 明确 `media/unavailable`/主屏缺失错误，不伪造画面；
   - `capture.start` 非法 scope/参数 → 明确拒绝；`capture.stop` 幂等且停止出帧（记录延迟）；
   - 坏帧/超大 len/截断/错误 token → 拒绝并安全清理，不崩溃；
   - 锁屏/UAC/安全桌面/主屏丢失按 MVP 设计应停采集并报告原因：能人工执行的场景（如 UAC/锁屏，注意恢复）在记录中单列；不可自动化的标记为后续 M1 人工验收项，不谎称已测。
4. 预期证据：`lifecycle/` 下进程/管道快照与时间线、`errors/` 下各错误用例结果/错误码/退出码、无残留检查输出。

### 步骤 7：无媒体落盘与原生对话框/采集指示像素排除

1. **无媒体落盘**：
   - 将 helper 工作目录/临时目录指向专用的空目录；开始前拍摄目标目录（工作目录、`%TEMP%` 中与 spike 相关目录、`%LOCALAPPDATA%\OpenComputerUse` 若存在）文件列表快照；运行 5 分钟采集编码+端到端；结束后对比新增文件，确认无 `.h264/.264/.mp4/.bin/.yuv` 等媒体文件落盘；
   - 如有 Process Monitor/句柄工具，过滤 helper 进程的写文件操作作为补充证据（记录工具）；确认 helper 不写数据库/不写媒体缓存；
   - 注意：本 runbook 允许为像素检查保存**合成测试图案**截图/原始帧到 `artifacts/spikes/S2/` 本地作为证据，但必须明确这是测试证据而非媒体管线默认落盘，且不提交仓库。
2. **Electron main 原生确认对话框 / 采集指示像素检查**：
   - 准备工作：在主屏显示已知合成色块/网格测试画面（例如全屏 WPF/Electron 测试窗口含多个高对比色块和可识别坐标），记录主屏几何；启动采集与端到端解码，保存基线帧像素/截图（本地证据）；
   - 触发 Electron main 原生模态确认对话框（`dialog.showMessageBox`/`showMessageBoxSync`，置于主屏）以及 MVP 设计中的可见采集指示（窗口/托盘或浮窗，置于主屏可捕获区域）；在对话框/指示可见期间捕获连续多帧；
   - 对比对话框/指示所在矩形区域的像素与基线：若出现对话框/指示的像素内容 → **确认会被 WGC 捕获进视频**；若像素保持不变 → 确认未进入视频；同时检查用户屏幕上确实可见（人工确认/截图）；
   - 测试排除手段并记录结果：
     - Electron 窗口 `win.setContentProtection(true)`（对应 Windows 的 `WDA_EXCLUDEFROMCAPTURE` 行为，按实际 Electron/Windows 行为验证）对自定义指示窗口是否有效；
     - 对原生对话框窗口：尝试定位其 HWND（同进程/模态窗口枚举）并调用 `SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE)`（可能需 native/主进程调用；验证 WGC 显示器采集是否尊重）；
     - 或将对话框/指示放到**未被采集的副屏**（本机双屏可用；但需评估 MVP 单主屏场景/单屏用户不适用）；
     - 或采集期间调整策略（暂停/隐藏该区域/改用非采集表面；注意 [`../12-mvp.md`](../12-mvp.md) §4.3 规定 `awaiting_consent` 期间媒体保持，若需暂停或改变设计必须在 ADR/设计中显式评审）；
   - 记录实际行为、证据帧/像素差异、最终可行方案；若均无法排除，明确标记为 **MVP 方案阻断/需调整**，回写 `12-mvp.md` §8 与 ADR-0002，不得简单声称“系统对话框不会进采集”。
3. 预期证据：`disk/` 文件快照差异与工具输出、`dialog-pixels/` 测试图案/对比图（本地）/坐标/像素差异结果、人工可见性说明、排除手段测试矩阵。

### 步骤 8：5 分钟固定参数稳定性、端到端指标与最终无外部流量复核

1. 运行矩阵（真实 WGC 主屏→D3D11→MF H.264→双管道→Go→Pion→Electron 解码 + rVFC）：
   - 长边 1920（若主屏 16:9 则 1920×1080；否则按主屏比例等比缩放且长边 ≤1920，记录实际尺寸/width/height/scaleFactor）× 30fps × 5 分钟；
   - 长边 1280（优先 1280×720，按比例等比缩放）× 30fps × 5 分钟；
   - 参数保持：码率 4–6 Mbps（记录实际设置/实测平均/峰值）、GOP 2s、无 B 帧、启动 IDR、PLI 可触发 IDR。
2. 采集指标（每轮独立 JSON/CSV）：
   - helper 侧：capture→encode（captureStartUs→encodeDoneUs）p50/p95；WGC 帧间隔/丢帧；编码丢帧/队列深度；实际编码宽高/fps/码率/GOP/关键帧数；pts 单调性；
   - Go 侧：pipe receive 到 Go 收到样本的延迟（QPC 同机可比；记录公式与字段）；capture→encode→Go receive p50/p95；Go send 队列丢弃/发送 fps；PLI 收到次数与 PLI→IDR 延迟；
   - 端到端 Electron：`videoWidth > 0`、rVFC 帧计数严格递增、平均 FPS、最大帧间隔、首帧延迟、`getVideoPlaybackQuality` 丢帧（复用 S1 指标格式）；
   - 资源：helper、Go/Pion、Electron 进程的 CPU、WorkingSet/PrivateMemory（定时采样，记录均值/峰值/趋势）；GPU 适配器/编码器类型（hw/sw，实际 MFT 名称）与是否出现过载/降频；
   - 运行期间在主屏播放合成测试图案（色块/移动块/计时器）以验证画面真实变化；记录连续 5 分钟是否出现停帧、崩溃、黑屏、明显花屏、重连/重启；任何一次失败运行保留记录并重跑。
3. 无外部流量最终复核：按 [`S1-webrtc-spike.md`](S1-webrtc-spike.md) 步骤 3 的抓包/端点方法，确认 helper 无网络端点/TCP/UDP 监听，Go/Pion 仅按 S1 冻结策略的本机流量、无 STUN/TURN/公网流量。
4. 5 分钟结束后：停止采集、验证 `capture.stop` 停止出帧/释放设备、无残留进程/窗口/管道；磁盘快照复核无媒体落盘。
5. 预期证据：`metrics/` 下 `5min-1920.json`/`.csv`、`5min-1280.json`/`.csv`、`latency-summary.json`、`process-samples.csv`、`pli-idr.json`、`gate-checklist.md`；无外部流量复核记录；失败/重试记录。

---

## 6. 通过门槛

> 门槛依据 [`../12-mvp.md`](../12-mvp.md) §6 S2 与 [`../adr/0002-native-helper-media-pipeline.md`](../adr/0002-native-helper-media-pipeline.md)。暂定数值在首次基线后结合 [`../10-delivery-testing-roadmap.md`](../10-delivery-testing-roadmap.md) §4.2 校准并写入 ADR-0002/执行计划；不得用 fake 视频或未验证声明代替。

| 编号 | 门槛 | 证据要求 |
| --- | --- | --- |
| G1 | 可重复 PowerShell 构建 | 仅 PowerShell 引导 `vswhere`/`vcvars`/CMake/MSVC/SDK；x64 Release 两次干净构建成功、退出码 0；无 Bash/macOS 依赖；记录版本、生成器、`/MT` 或运行时方案、依赖 DLL/哈希 |
| G2 | 最小 helper IPC 与安全 | control/media 双管道；DACL 仅当前用户+SYSTEM、随机 token（非命令行明文）、hello/version/capabilities/health；缺失/错 token/错版本/未知命令/坏帧/超大帧安全拒绝；`capture.start` 前不初始化 WGC/MF |
| G3 | 真实 WGC 主屏采集与合成缩放 | 主显示器 WGC 真实帧（非黑屏/陈旧/假画面），合成测试图案变化在输出中可见；主屏几何/DPI/adapter 记录；缩放至长边 ≤1920 且宽高偶数；颜色/方向正确；副屏不混入主屏；HDR 状态如实记录/处理 |
| G4 | MF H.264 固定参数与能力诚实 | 硬编优先、软编回退可用且能力明确标注 `mf_h264_hw`/`mf_h264_sw`/limitations；30fps、长边 ≤1920、4–6 Mbps、GOP 2s、无 B 帧、启动 IDR；输出 Annex-B（或正确转换）+ SPS/PPS；参数/码流证据齐全；PLI→下一帧 IDR 成立并记录延迟 |
| G5 | 双管道与 Go→Pion→S1 Electron 端到端 | 帧头/向量/坏帧测试通过；helper 无网络端点；真实 WGC→MF 码流经 Go/Pion 在 Electron `<video>` 真实解码（`videoWidth > 0`、rVFC 递增、主屏测试图案变化可见）；不得以 fake helper/预编码样本宣称真媒体通过 |
| G6 | 5 分钟固定参数稳定 | 长边 1920 与长边 1280 两组各连续 ≥5 分钟：30fps 参数稳定、无崩溃/停帧/明显花屏/黑屏；暂定硬门槛：平均解码 FPS ≥27、5 分钟内无单次 >500ms 帧间隔、丢帧率 <1%；capture→encode→Go receive 暂定目标 p50 ≤30ms、p95 ≤80ms。任一数值未达标须保留证据、定位复测，并在 ADR-0002 明确降级能力/调整阈值，未经决策不得将该档位判通过 |
| G7 | 生命周期与错误 | Job Object `KILL_ON_JOB_CLOSE` 强杀 runtime 后 helper 退出无残留；kill/挂起 helper 被检测并先终止等待旧进程退出再重启、重启不自动恢复采集；helper 缺失/版本不匹配/编码器不可用/主屏缺失明确错误、无伪造画面；`capture.stop` 幂等/及时停帧 |
| G8 | 无媒体落盘与原生对话框/指示排除 | 文件系统快照/工具证据确认无默认媒体文件写入（仅本地合成测试图案证据除外）；实际像素检查确认 Electron main 原生确认对话框与采集指示的可见性。若会进入视频且无法可靠排除，必须阻断 M1 并完成 MVP 方案调整评审，不可忽略 |
| G9 | 证据与结论回写 | `artifacts/spikes/S2/` 证据完整且脱敏；ADR-0002 状态/参数/基线/限制更新；相关设计/协议/执行计划同步；未测/失败项如实标注 |

> 若 1920 档位无法稳定而 1280 档位可稳定：按失败/备选路径处理，在 ADR 明确能力上限（例如长边 1280 或降帧率/软件编码）并同步能力报告与 MVP 范围，**不得**把 1920 写成通过。

---

## 7. 失败/备选路径

| 失败现象 | 备选路径（必须记录并回写 ADR-0002/设计） |
| --- | --- |
| VS 18 / CMake / C++/WinRT 工具链无法编译 | 检查 `vswhere` 路径/Preview/BuildTools、CMake 生成器与版本、SDK 10.0.26100 头文件与 `vcvars` 环境；使用 `vcvars64.bat` + Ninja 或升级/切换 CMake 版本；仍不可行则在 ADR 记录工具链前置/平台门槛，不以 Bash/macOS 替代、不跳过可重复构建要求 |
| CRT/依赖或 WinRT 链接问题 | 验证 `/MT` 与 MF/WinRT 兼容性；不兼容则采用明确 app-local VC runtime 方案并记录依赖/分发要求（更新 SBOM/打包计划）；不得在缓存/临时目录静默依赖未声明 DLL |
| WGC 无法采集/黑屏/混合显卡问题 | 确认 Windows 版本支持（Win10 2004+）、主屏 HMONITOR、对应 DXGI adapter/D3D11 device、`GraphicsCaptureSession::IsSupported()`、帧池格式/尺寸；检查驱动/隐私/HDR/受保护内容；如硬件/驱动限制定为能力 `unavailable`/降级，**不得用 CPU 截屏/PrintWindow 冒充连续媒体**；必要时在 ADR 记录是否评估 DXGI Desktop Duplication 作为后续后端（MVP 主线仍是 WGC） |
| D3D11 缩放/颜色转换不可用或性能不足 | 改用等效 shader/两阶段 GPU 路径（记录许可/实现）；仍不足则降低编码分辨率上限（明确写能力限制/ADR），确保宽高偶数与颜色方向正确 |
| 硬件编码器不可用/失败/跨适配器不可用 | 回退系统软件 MF H.264 MFT，明确标注 `mf_h264_sw` 与能力限制；若软件编码无法维持 30fps，按降分辨率/降 fps 记录并写入平台门槛/ADR；不捆绑未授权第三方编码器 |
| MF 输出格式/强制 IDR/无 B 帧属性不被某 MFT 支持 | 记录实际支持属性；AVCC→Annex-B 转换、从 `MF_MT_MPEG_SEQUENCE_HEADER` 提取并 prepend SPS/PPS、改用周期性 IDR/GOP 满足恢复时延；若仍无法保证无 B 帧/启动 IDR/PLI 响应，则在 ADR 明确限制或更换 MFT/平台门槛 |
| 管道吞吐/反压/阻塞导致采集丢帧 | 检查 control/media 独立线程与有界队列；media 写不阻塞采集/编码；监测三层丢帧计数；优化帧头/拷贝/队列大小；如仍不达标，按平台门槛/分辨率降级记录 |
| 原生确认对话框/采集指示被 WGC 捕获进视频 | 实测 `WDA_EXCLUDEFROMCAPTURE`/Electron `setContentProtection`/对对话框 HWND 设置排除是否有效；评估把对话框/指示放到非采集副屏（双屏可用但单屏不通用）；评估采集期间隐藏/暂停/改用非采集表面（注意与 `12-mvp.md` §4.3 `awaiting_consent` 媒体保持的冲突，需在 ADR/设计中显式修订）；在找到并实测通过可行方案前标记为阻塞，不得忽略 |
| 主屏缺失/锁屏/UAC 无法自动实测 | 用可注入单元测试覆盖枚举失败/错误映射路径（不添加生产假成功后门），人工记录锁屏/UAC 实测（若无法安全执行则列为后续 M1 人工验收项）；能力中明确未验证限制 |
| 5 分钟稳定性或性能不达标 | 保留失败数据并定位瓶颈（WGC 帧率、GPU 缩放、硬/软编码、管道、Pion、Electron 解码、电源/温控）；按受控变量复测；必要时按 ADR 降级（分辨率/软件编码/明确平台门槛）并更新能力声明；未达实媒体门槛不可用 fake 结果替代 |

---

## 8. 证据产物与记录格式

本地根目录：`artifacts/spikes/S2/`（**不提交仓库、不公开**；测试图案截图/原始帧也仅本地保留，保存前脱敏/裁剪）。

| 路径 | 内容 |
| --- | --- |
| `run-meta.json` | 系统/会话/显示器布局/主屏矩形/DPI/HDR/GPU 适配器与驱动/电源计划/工具链/Go/Node/Pion/Electron 版本/commit/命令与结果 |
| `env/` | 工具链、显示/GPU、电源、进程/端口原始输出（脱敏） |
| `build/` | `toolchain.txt`、`configure.log`、`build.log`、`dumpbin-headers.txt`、`dumpbin-dependents.txt`、`build-info.json`（两次构建哈希/命令/退出码） |
| `pipe/` | 管道 SDDL/ACL、握手/DACL/版本/坏帧测试 `pipe-tests.json`、共享帧头 golden 向量与输出 |
| `capture/` | 主屏/adapter/编码尺寸记录、抓帧统计、首帧/周期亮度/颜色统计、合成测试图案差异/截图（本地） |
| `encode/` | `encoder-capabilities.json`、`encoder-params.json`、`nal-stats.json`、`keyframe-timestamps.csv`、`bitrate.csv`、硬/软编码与失败路径结果 |
| `pipe-media/` | 帧头向量、吞吐/延迟测量、管道日志摘要 |
| `end-to-end/` | Go 接收/发送日志、PLI→IDR 记录、Electron 视频 stats（引用 S1 格式）、测试图案像素/帧对比、无网络端点检查 |
| `lifecycle/` | Job Object/强杀/挂起/重启时间线、进程/管道快照、无残留检查 |
| `errors/` | helper 缺失、版本不匹配、编码器不可用、主屏缺失、非法 scope 等用例结果/错误码/退出码 |
| `disk/` | 文件系统快照差异、无媒体落盘检查输出 |
| `dialog-pixels/` | 原生对话框/采集指示像素排除测试：合成测试图案、坐标、基线/对比帧（本地）、人工可见性说明、可行方案矩阵 |
| `metrics/` | `5min-1920.json`/`.csv`、`5min-1280.json`/`.csv`、`latency-summary.json`、`process-samples.csv`、`pli-idr.json` |
| `gate-checklist.md` | 逐条 G1–G9 PASS/FAIL/BLOCKED/NOT VERIFIED + 证据路径 + 命令/退出码 |
| `summary.md` | 结论、选定工具链/CRT/编码器/参数/排除方案、延迟/丢帧/CPU/内存基线、失败/重试、未测项、回写清单 |

建议 `run-meta.json` 字段（按实际填写，敏感项脱敏）：

```json
{
  "spike": "S2",
  "startedAtUtc": "2026-12-15T00:00:00Z",
  "finishedAtUtc": "2026-12-15T00:00:00Z",
  "gitCommit": "<commit>",
  "workspace": "experiments/s2",
  "os": {"product": "Windows 11", "build": "26220", "interactiveDesktop": true},
  "display": {
    "monitors": 2,
    "primary": {"width": 0, "height": 0, "scalePercent": 0, "hdr": false},
    "encodedTarget": {"longEdge": 1920, "width": 0, "height": 0}
  },
  "gpu": [{"name": "RTX 4080 Laptop GPU", "driver": "<version>", "adapterLuid": "<redacted>"}, {"name": "Intel UHD Graphics", "driver": "<version>"}],
  "powerPlan": "<name-guid>",
  "toolchain": {
    "vs": "VS 18 <edition/version>",
    "msvc": "14.51.<build>",
    "cmake": "<version>",
    "windowsSdk": "10.0.26100.0",
    "generator": "<actual CMake generator>",
    "crt": "/MT|<app-local>"
  },
  "versions": {
    "go": "go1.26.1 windows/amd64",
    "pion": "<pinned version>",
    "node": "v24.11.0",
    "npm": "11.6.2",
    "electron": "45.7.0"
  },
  "helper": {"path": "<relative>", "sha256": "<hash>", "apiVersion": "<ver>", "helperVersion": "<ver>"},
  "commands": [{"step": "step-1", "command": "<cmd>", "exitCode": 0}],
  "result": "PASS|FAIL|BLOCKED|PARTIAL"
}
```

`summary.md` 必须包含：工具链/生成器/CRT/依赖 DLL 结论、WGC 主屏/adapter/HDR/缩放与颜色转换方案、MF 编码器能力（HW/SW 实际名称与标注）、固定参数实际值/实测速率、Annex-B/SPS-PPS/IDR/PLI 行为、双管道/帧头/Go/Pion/Electron 端到端证据索引、5 分钟两档指标与 p50/p95/丢帧/CPU/内存基线、生命周期与错误用例结论、无媒体落盘证据、原生对话框/指示像素排除结论与任何 MVP 调整、失败/重试/未测项、结论回写清单。

---

## 9. 结论回写位置

- **主决策记录**：[`../adr/0002-native-helper-media-pipeline.md`](../adr/0002-native-helper-media-pipeline.md)
  - 更新状态（通过：`Accepted for MVP`；否则保留 `Proposed` 或按决策修订）；
  - 回写：VS/MSVC/CMake/SDK/生成器/CRT/依赖方案、WGC/D3D11/MF 路径与实际编码器能力标注、固定参数与实测基线、双管道/帧头/错误码与能力报告、Job Object/旧 helper 回收/重启不自动采集、原生对话框/指示像素排除结论与 MVP 调整、无媒体落盘与平台限制。
- **设计/协议同步**：
  - [`../02-media-pipeline.md`](../02-media-pipeline.md)：编码参数/输出格式（Annex-B/AVCC 转换、SPS/PPS）、D3D11 转换/颜色/缩放、PLI→IDR、能力/限制（按实测修订）；
  - [`../08-windows-native-helper.md`](../08-windows-native-helper.md)：IPC 帧头布局/字段、token 传递方式、线程/队列、生命周期与错误处理实测结论；
  - [`../12-mvp.md`](../12-mvp.md)：§6 S2 结论/参数、§8 中原生对话框/采集指示像素排除结论及必要调整、§7.1 验收基线；
  - 如涉及控制消息/错误码扩展，同步 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md) 相关来源（不复制规范到 ADR）。
- **执行计划/基线**：按 [`../../../PLANS_GUIDE.md`](../../../PLANS_GUIDE.md) 更新 `docs/exec-plans/`（相对路径 `../../../exec-plans/`）中的构建命令、退出码、证据路径、性能/回归阈值与 M1 验收步骤；`summary.md` 仅作本地证据索引与脱敏摘要。
- **仓库文档/历史**：同步 [`../../index.md`](../../index.md)、相关 `ARCHITECTURE`/`SECURITY`/`QUALITY_SCORE`（按需），按 [`../../../HISTORY_GUIDE.md`](../../../HISTORY_GUIDE.md) 记录 history，遵循 [`../../../REPO_COLLAB_GUIDE.md`](../../../REPO_COLLAB_GUIDE.md)；依赖/许可证/CRT 方案进入 SBOM 计划（[`../../../SUPPLY_CHAIN_SECURITY.md`](../../../SUPPLY_CHAIN_SECURITY.md)）。

---

## 10. 清理与安全注意事项

1. **运行与清理**：
   - 结束前执行 `capture.stop` → 停采集/编码 → 关闭 media/control 管道 → 退出 helper；结束 Go/Pion 与 Electron 进程；确认无残留 helper/子进程、无命名管道/窗口/采集指示、无残留 GPU 占用；
   - 验证 runtime 被杀时 Job Object 会终止 helper；若手工强杀测试造成残留，记录并清理，不把残留留给后续测试；
   - 停止抓包/监视工具；恢复测试期间临时修改的电源/休眠/分辨率/HDR 等系统设置；删除本次临时 token/管道/工作目录；`artifacts/spikes/S2/` 保持未跟踪或移出仓库；
   - 不提交 `experiments/` 中的临时构建产物、`node_modules/`、原始截图/帧/pcap/带 token 日志。
2. **安全边界**：
   - 不关闭 Windows Defender/防火墙；不授予 helper 管理员权限；不创建服务/计划任务/开机启动项；helper 不监听/不发起网络连接；不添加宽泛管道 ACL（仅当前用户+SYSTEM，拒绝远程客户端）；
   - token 不落盘、不写命令行明文、不写入日志/截图；不把本机用户名、SID、主机名、IP、MAC、路径写入提交文档；合成测试图案优先，避免采集/保存个人桌面内容；
   - 不在生产构建添加“伪造成功/伪造画面/跳过安全/隐藏测试开关”；测试注入/失败模拟仅限测试构建或可注入测试接口，并记录其不进入生产路径；
   - 不捆绑来源不明或未授权的编码器/helper 二进制；不写入系统目录/注册表启动项；不滥用管理员权限，抓包/系统设置操作按需最小化并在结束后恢复。
3. **可重复性**：每次运行使用新的输出子目录/随机管道名/token；构建使用干净 build 目录并记录哈希；锁屏/分辨率变化/休眠/异常中断的运行作废并完整重跑，不拼接运行数据。
