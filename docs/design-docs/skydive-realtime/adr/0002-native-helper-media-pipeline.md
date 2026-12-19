# ADR-0002：原生 helper 与 MVP 媒体管线

- 状态：`Proposed — pending S2 spike`
- 日期：2026-12-15
- 关联：[`../12-mvp.md`](../12-mvp.md) §6 S2、[`../02-media-pipeline.md`](../02-media-pipeline.md)、[`../08-windows-native-helper.md`](../08-windows-native-helper.md)

## 背景

WGC 采集、D3D11 合成/缩放、Media Foundation H.264 编码依赖 WinRT/Win32/COM/GPU，不适合塞进 Go 控制面。仓库当前没有原生 helper、没有长度前缀 IPC、没有 C++ 构建/分发链。MVP 又只需要一条“主显示器连续视频”最小链路，不能同时铺开多屏、HDR、ABR、覆盖层、输入钩子与音频。

## 决策

1. **技术栈**：C++20 + WinRT/Win32 + Media Foundation，CMake + MSVC/Windows SDK，产出 side-by-side 签名可执行文件 `ocu-native-helper.exe`，与 `open-computer-use.exe` 同目录分发；不嵌入主 exe 运行时解压。CRT 链接方式（`/MT` 或 app-local）由 S2 验证后固定并记录 SBOM。
2. **MVP 仅媒体**：helper 只实现 health/version/capabilities 与采集编码；不实现覆盖层、输入、确认面板、网络、业务状态机、安全判定或数据库。采集授权/受保护动作确认对话框与可见采集指示由 Electron main 承担；原生对话框/指示是否进入主屏 WGC 像素尚未验证，S2 必须实测，无法可靠排除时先评审并回写 MVP 的交互或采集策略。
3. **MVP 媒体链路**：主显示器 WGC 采集 → D3D11 合成/缩放 → Media Foundation H.264 编码（硬件优先，软件编码可选且能力如实标注）→ `control`/`media` 双命名管道 → Go helper client → Pion。
4. **固定编码参数**：`fpsMax=30`、长边 ≤1920、码率 4–6 Mbps、GOP 2s、无 B 帧、启动及 PLI 请求 IDR；`media` 管道承载带定长帧头的 Annex-B AU（关键帧标记、PTS、尺寸、延迟等）。参数与基线以 S2 记录为准，不承诺 ABR/编码器热切换。
5. **IPC 边界**：两条命名管道，token 与仅当前用户 + SYSTEM 的 DACL；control 走版本化 JSON 命令/事件，media 走二进制帧；无采集时不初始化 WGC/编码器。
6. **生命周期**：helper 加入以 runtime 为父的 Job Object（`KILL_ON_JOB_CLOSE`）；失控或崩溃重启前先终止并等待旧进程、管道与窗口退出，再启动新 helper；**重启不自动恢复采集**，必须重新走 `media.start` 与本地授权。
7. **长期扩展边界**：覆盖层、输入监控/注入、held-input、音频仍按 [`../08-windows-native-helper.md`](../08-windows-native-helper.md) 与相关详细设计约束演进，但不进入 MVP；MVP 不启用物理输入监控/全局注入/held input，避免与 Job Object 强杀风险冲突。

## 后果

- **正向**：采集/编码与 Go 控制面解耦，helper 可独立重启降级；MVP 范围收敛成一个可直接验证的媒体纵切；无网络、无数据库让 helper 攻击面可控。
- **代价**：需要在仓库内建立首个 C++/WinRT 构建链（PowerShell + CMake/MSVC），并维护 side-by-side 版本协商与打包；固定编码参数牺牲画质自适应能力。
- **风险**：WGC/MF 在混合 DPI、主屏切换、锁屏/UAC、DRM 表面的行为需真实 runner 验证；硬编不可用或性能不达标可能需要软件回退；helper 强杀时仍无法保证任何未来输入状态的释放，因此 MVP 明确不启用相关能力。

## 备选方案

- **Go 内 cgo/COM 直接调用 WGC/MF**：把高交互 COM/GPU 风险引入控制面，进程崩溃即拖垮会话，且难以独立降级。
- **使用现成屏幕编码器/第三方框架**：引入体积、许可与安全审查成本，并可能掩盖能力限制；MVP 不采用。
- **在 helper 内实现完整 WebRTC/覆盖层/输入**：超出 MVP，且破坏“Go 持有协议与网络、helper 无网络”的边界。

## 验证 / 后续

- S2 必须验证并产出：C++20/CMake/MSVC 可重复构建（无 Bash/macOS 依赖）、主屏 WGC→D3D11→MF H.264 硬编优先/软编可选、双管道握手/DACL/token、Go→Pion→Electron 端到端解码、PLI→IDR、Job Object 与旧 helper 终止/重启不自动采集、缺失/版本不匹配/编码器不可用错误码、固定参数稳定性与延迟/丢帧/CPU/内存基线、对话框/指示的实际像素证据。暂定性能门槛见 S2 runbook；未达门槛必须明确降级并回写，不得直接判通过。
- S2 通过后状态改为 `Accepted for MVP` 并回写 CRT、参数与基线；不通过则先降分辨率/软件编码或明确平台门槛，不得以 CPU 截屏/假画面冒充真实媒体。
