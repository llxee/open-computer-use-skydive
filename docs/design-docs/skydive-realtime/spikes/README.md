# Skydive 实时运行时阻断 Spike 索引与执行约定

> 状态：2026-12-15 创建；**仅计划文档，S1/S2 尚未执行，仓库尚无对应实现**。对应设计基线 [`../12-mvp.md`](../12-mvp.md) §6、评审记录 [`../11-design-review.md`](../11-design-review.md)、决策记录 [`../adr/README.md`](../adr/README.md)。本轮只新增本目录三份文档，不修改任何运行时代码、脚本或依赖锁文件。
>
> 目的：把 S1（Electron/Chromium ↔ Pion 本机 WebRTC）与 S2（最小 Windows 原生 helper 媒体链路）写成**可直接照着执行、证据可复核、结论可回写 ADR**的手工/半自动 runbook。两份 runbook 的执行结果决定 MVP 是否开工、按什么参数/降级策略开工。

---

## 1. 文档索引

| 文档 | 主题 | 对应 ADR | 阻断范围 | 状态 |
| --- | --- | --- | --- | --- |
| [`S1-webrtc-spike.md`](S1-webrtc-spike.md) | Electron/Chromium ↔ Pion 本机 WebRTC：命名管道信令/角色、ICE 候选、无 STUN/TURN、`ocu.control`、H.264 发送/PLI→IDR、Electron `<video>` 真实解码、无外部流量 | [`../adr/0001-webrtc-pion-local-transport.md`](../adr/0001-webrtc-pion-local-transport.md) | MVP 全部实时传输/视频互通路径 | 计划，未执行 |
| [`S2-helper-media-spike.md`](S2-helper-media-spike.md) | 最小 helper 媒体链路：VS/MSVC/CMake 引导、C++20/WinRT、WGC 主屏采集、D3D11 合成/缩放、MF H.264、control/media 双管道、Go→Pion→S1 Electron 解码、Job Object、原生对话框/指示像素实测及策略回写 | [`../adr/0002-native-helper-media-pipeline.md`](../adr/0002-native-helper-media-pipeline.md) | M1 真媒体纵切与 MVP 媒体能力声明 | 计划，未执行 |

关联设计：

- 媒体管线与编码参数：[`../02-media-pipeline.md`](../02-media-pipeline.md)
- helper 技术栈、线程/IPC/生命周期：[`../08-windows-native-helper.md`](../08-windows-native-helper.md)
- 测试分层、性能基线与阶段门：[`../10-delivery-testing-roadmap.md`](../10-delivery-testing-roadmap.md)
- 协议冻结（控制消息上限、取消语义、错误码等）：[`../13-protocol-v0.1.md`](../13-protocol-v0.1.md)

---

## 2. 阻断顺序与并行关系

```text
S1（WebRTC 传输/视频互操作，ADR-0001）
 ├─ 可独立先用静态 Annex-B 样本 + Electron 完成，不依赖 S2 真采集
 ├─ 部分工作可与 S2 并行：S2 的 C++/WinRT 构建链、WGC 抓帧、MF 编码、双管道
 └─ 必须先把候选策略 / Electron 参数 / max-message-size / H.264 发送路径 / 解码基线写回 ADR-0001

S2（真采集→编码→IPC→Pion→Electron，ADR-0002）
 ├─ 控制面与管道可用 fake helper/预编码样本先验，但只能证明控制面/管线，不能宣称真媒体完成
 ├─ 最终通过必须经过 S1 的 Electron `<video>` 真实解码证据（S1 的解码链路可复用）
 └─ 必须把工具链/CRT、编码器能力、固定参数、延迟/丢帧/资源基线、错误与生命周期写回 ADR-0002
```

准入规则：

1. **两者都是 MVP 开工前/中的阻断项**（见 [`../11-design-review.md`](../11-design-review.md) §1、§7 与 [`../12-mvp.md`](../12-mvp.md) §6）。未通过时不得把对应能力标为 `available`，不得进入 M1 媒体验收。
2. **S1 不能被 S2 的 fake 视频替代**：DataChannel open、RTP 已发送、Go 端收到样本都不算通过；必须看到 Electron `<video>` 的 `videoWidth > 0` 与连续 `requestVideoFrameCallback` 帧计数。
3. **S2 的 fake 视频只证明控制面与管道**：可用预编码 Annex-B 样本或假 helper 验证握手/版本/管道/Job Object/Pion 转发，但真媒体门槛必须使用 WGC 实际采集的主屏内容与真实的画面变化证据。
4. 任一 spike 未达门槛时，按各 runbook 的“失败/备选路径”做显式决策并回写 ADR；**禁止静默降低门槛或修改口径**。

---

## 3. 已核实的共享环境事实（explorer，2026-12-15）

以下是当前机器与仓库的**事实基线**，不是已实现的验证结果。执行 spike 前先重新核对并在 `run-meta.json` 留痕；如有变化（尤其 Electron/Go/Pion 版本），以实际记录为准。

| 项 | 已核实事实 | 对 spike 的含义 |
| --- | --- | --- |
| OS/会话 | Windows 11 build 26220，当前为交互桌面会话；双显示器 | 具备 WGC/MF/Electron GPU 条件；但**构建链与媒体链路均未验证**。双屏布局、主屏物理矩形、DPI 与 HDR 状态需在 S2 记录 |
| GPU | RTX 4080 Laptop + Intel UHD（混合显卡） | 需确认主显示器挂在哪个 DXGI adapter、硬件编码 MFT 与 D3D11 设备是否同适配器；跨适配器可能需拷贝 |
| VS/MSVC/CMake/SDK | VS 18 / MSVC 14.51 / CMake / Windows SDK 10.0.26100 已安装，**均不在默认 PATH** | S2 必须用 PowerShell 引导 `vswhere`/`vcvars`；CMake 生成器名称、组合是否可用需实测并写入 ADR-0002 |
| Go | 仓库 `.go-version` 为 `1.26.1`；本机已有临时工具链，但 **`go` 不在全局 PATH** | S1/S2 需固定并记录 `go version`；M0 已用临时 Go 1.26.1 完成 build/vet |
| Node/npm | Node `v24.11.0` / npm `11.6.2` | 可运行 Electron 参考宿主/脚本；注意 Node 既有 Windows 测试红项不属于本 spike 通过证据（见 [`../10-delivery-testing-roadmap.md`](../10-delivery-testing-roadmap.md) §3.3） |
| Electron | `clients/electron/` 已固定 Electron `45.7.0`、`package-lock.json` 与隔离宿主；本机二进制经镜像安装 | M0 已实测 pipe/offer-answer/DataChannel initialize+ping；S1 仍需在 spike 工作区验证真实 H.264 媒体与候选策略，不得把 M0 当成 S1 |
| 原生/WebRTC 代码 | 已有 Go Pion fake-track adapter 与 M0 signaling 代码；仍**没有** C++/WinRT/WGC/MF 采集/编码代码 | S1 剩余项为真实 H.264 RTP/PLI/IDR、mDNS/候选与抓包；S2 需从最小 helper 实验开始；不得改动旧 `apps/OpenComputerUseWindows` mcp/call/snapshot 行为 |
| 现有构建/CI | `scripts/build-open-computer-use-windows.sh` 是 Bash 脚本，只产出单个 Go Windows exe；`.github/workflows/windows-observation.yml` 使用 `windows-2025` + Node 24 + `setup-go` 读 `.go-version`，paths 不含 helper/Electron | S2 需新增仅 PowerShell 的原生构建脚本（实验分支验证）；CI 接线不是本轮任务，后续按执行计划纳入 |

**明确未验证/未实现（不得假称）**：Go 1.26.1 仅在本机临时工具链可用、未进全局 PATH；Pion v4.2.30 的 fake-track loopback 闭环已实测，但真实 H.264 RTP 帧、PLI→IDR、时间戳映射、mDNS 默认行为、SCTP `a=max-message-size` 实际值、WGC/D3D11/MF 硬编/软编、双管道和 Job Object 均未实现或验证。

---

## 4. 共享环境准备

> 以下准备工作在两个 spike 的工作区/分支中执行；**不要在本轮文档任务中安装依赖或改动仓库根配置**。若后续执行任务需要修改根 `package.json`/锁文件/CI，应按仓库协作与执行计划单独立项并评审。

### 4.1 建议工作区与隔离

- 使用临时分支或 git worktree，实验代码放在独立目录，例如 `experiments/s1/`、`experiments/s2/`（名称可调整，但必须与旧运行路径隔离）。S2 后期若晋升为正式实现，再迁移到 `apps/OpenComputerUseNativeWindows/`，并单独评审。
- **禁止修改/依赖旧路径行为**：不修改 `apps/OpenComputerUseWindows/` 中 `mcp`/`call`/`snapshot`/`capabilities`/`runtime.ps1` 的默认行为；不在默认路径启动 helper/采集/辅助进程；不修改现有 Windows smoke 期望输出。
- Electron 依赖只放在 S1 实验工作区（如 `experiments/s1/electron-app/package.json`），不发布到 npm 主包，不提交 `node_modules/`；如需入库仅提交最小 `package.json` + `package-lock.json`（且仅限实验分支，最终是否保留由执行计划决定）。
- 证据产物写到本地 `artifacts/spikes/S1/`、`artifacts/spikes/S2/`；当前 `.gitignore` 只忽略 `artifacts/codex-dumps/`，**未全局忽略 `artifacts/spikes/`**。执行 spike 时必须保持这些产物未跟踪/不提交，必要时另行在实现任务中加忽略规则（本任务不改 `.gitignore`）。

### 4.2 工具链引导（PowerShell）

1. **Go 1.26.1**：按仓库 `.go-version` 安装 Go 1.26.1，加入当前会话 `PATH`；验证并记录：
   ```powershell
   go version                      # 期望 go1.26.1 windows/amd64
   (Get-Command go).Source
   go env GOROOT GOPATH GOMODCACHE GOVERSION
   ```
   CI 已有 `actions/setup-go` 读取 `.go-version`；本机缺失只能说明尚未满足前置，不得假设可用。
2. **Node/npm**：已核实 `node v24.11.0`、`npm 11.6.2`；记录实际版本与 npm registry。Electron 安装见 [`S1-webrtc-spike.md`](S1-webrtc-spike.md) §3.2，必须锁定精确版本并记录完整性/下载来源。
3. **VS/MSVC/CMake/Windows SDK**（S2 必需）：用 `vswhere` 定位 VS 18，再在 `cmd` 中调用 `vcvars64.bat`（或 `VsDevCmd.bat -arch=amd64`）后检查 `cl`/`cmake`/SDK 版本；详见 [`S2-helper-media-spike.md`](S2-helper-media-spike.md) §4。不要在未记录环境的情况下声称“VS 可用”。
4. **依赖安全边界**：
   - 只从官方/组织允许的 registry 获取 Go 模块与 npm 包；固定精确版本并记录许可证与校验信息；不要使用来源不明的预编译 helper/编码器/WebRTC 二进制。
   - Electron 的 postinstall 需要下载运行时，不能用 `--ignore-scripts` 假装安装成功；应审查脚本来源并记录下载 URL/版本，安装后核对 `electron.exe --version` 与 `process.versions`。
   - 不引入与 spike 无关的依赖；Pion/命名管道/Windows API 辅助库的版本与许可必须写进 `run-meta.json` 与 ADR（纳入后续 SBOM 范围，见 [`../../../SUPPLY_CHAIN_SECURITY.md`](../../../SUPPLY_CHAIN_SECURITY.md)）。

### 4.3 交互式桌面、GPU 与电源条件

- 必须在**已登录的交互式用户桌面**运行，不能是服务/Session 0、无交互 SSH 或锁屏/安全桌面；执行前人工确认屏幕解锁。
- 双显示器：记录主屏/副屏布局、坐标（含负坐标）、分辨率、缩放/DPI、HDR 开关。S1 的 Electron 窗口位置与 S2 的“主屏采集”都受此影响。
- 5 分钟稳定性测试期间：
  - 接通电源并使用已知电源计划（用 `powercfg /getactivescheme` 记录；如临时修改，测试后恢复）；
  - 关闭休眠/锁屏/屏保（Electron 可用 `powerSaveBlocker` 仅覆盖自身；系统级修改必须记录并恢复）；
  - 关闭占用 GPU/编码器/录屏的重型程序，避免其他应用抢占硬件 MFT；
  - 不运行 Windows Update 重启、不要锁屏或切换用户；如发生锁屏/分辨率变化/合盖，该次 5 分钟运行作废并重跑。
- 建议测试前用简单页面/测试图案验证视觉与 GPU 工作正常；S2 需记录主屏当前是否 HDR（MVP 不做 HDR→SDR；如开启须记录并按能力/错误处理，不可假装正常）。

---

## 5. 证据产物与脱敏规则（共享）

- **本地路径**：`artifacts/spikes/S1/` 与 `artifacts/spikes/S2/`。所有原始日志、SDP、抓包、CSV/JSON 指标、测试 PNG、构建日志都只保存在本机（或受限的内部 CI artifact），**不提交到 git、不上传到公开位置**。仓库内只提交脱敏后的结论（ADR/设计/执行计划更新）。
- **必须脱敏**：
  - `endpoint.json`/hello/日志中的 token、secret、nonce、管道随机后缀、用户 SID/sAMAccountName、主机名、用户名、`%LOCALAPPDATA%` 完整路径；
  - 抓包中的 MAC、IP、DNS 查询、其他进程流量；SDP 中的本机 IP/mDNS 主机名/DTLS 指纹可作为技术证据保留在本地，但提交到文档时只写候选类型与地址类别；
  - 屏幕截图/录屏可能包含个人内容、窗口标题、通知：优先用合成测试图案；确需桌面画面时只保存裁剪/模糊后的本地证据，不提交。
- **记录格式**：
  - 每个 spike 根目录放 `run-meta.json`（机器/系统/版本/命令/开始结束时间 UTC/结果），分项证据放子目录，`summary.md` 写结论与证据索引，`gate-checklist.md` 逐条勾选门槛并附证据文件路径。
  - 每个数值指标必须来自原始输出文件（命令、退出码、时间戳、采样口径可复核）；不得凭记忆填数。
  - 失败、重试、环境异常、未测项必须如实保留并标注 `FAIL` / `BLOCKED` / `NOT VERIFIED`；不得把未执行写成通过，不得删除失败运行记录只留成功记录。
- **原始文件 vs 提交内容**：ADR/设计文档只写结论、参数、阈值与脱敏后的摘要（如“p95=xx ms，同机基线见本地 artifacts/spikes/S2/metrics/...”）；不把原始 pcap、SDP、token、截图或本机隐私字段贴进仓库。

---

## 6. 完成定义（DoD）

> 这是后续 spike **执行完成**的定义；当前仅创建计划文档，未满足 DoD。

1. **S1 完成**：
   - [`S1-webrtc-spike.md`](S1-webrtc-spike.md) 的门槛全部有证据（通过或按备选路径形成明确决议）；
   - [`../adr/0001-webrtc-pion-local-transport.md`](../adr/0001-webrtc-pion-local-transport.md) 状态更新（通过则 `Accepted for MVP`，未通过则记录降级/替换决策），写回候选策略、Electron 参数、Pion/依赖版本、packetization/时间戳/PLI 方案、`a=max-message-size` 实际值与 64 KiB 上限、解码/延迟/CPU/内存基线、无外部流量证据摘要；
   - 相关设计/协议/执行计划同步（至少 [`../12-mvp.md`](../12-mvp.md) §4.1/§6/§7.1、需要时的 `01`/`02`、执行计划与本机基线阈值）。
2. **S2 完成**：
   - [`S2-helper-media-spike.md`](S2-helper-media-spike.md) 的门槛全部有证据；真实主屏采集→编码→双管道→Go→Pion→S1 Electron 解码闭环成立，而非仅 fake 控制面；
   - [`../adr/0002-native-helper-media-pipeline.md`](../adr/0002-native-helper-media-pipeline.md) 状态更新并写回工具链/生成器/CRT、编码器硬/软能力与实际选择、固定参数实测、延迟/丢帧/CPU/内存基线、Job Object/旧 helper 回收/错误码、原生对话框与采集指示的像素排除结论（含必要时的 MVP 调整）；
   - 可重复的 PowerShell 原生构建脚本与构建证据存在（实验分支阶段），不依赖 Bash/macOS。
3. **共同收尾**：
   - 两个 ADR 的“验证/后续”逐项有结论，失败/降级项如实写入：能力报告、风险、MVP 范围影响；
   - 更新文档索引 [`../../index.md`](../../index.md) 与必要的 `ARCHITECTURE`/`SECURITY`/`QUALITY_SCORE`（按 [`../../../REPO_COLLAB_GUIDE.md`](../../../REPO_COLLAB_GUIDE.md)），建立/更新 execution plan（[`../../../PLANS_GUIDE.md`](../../../PLANS_GUIDE.md)），并按 [`../../../HISTORY_GUIDE.md`](../../../HISTORY_GUIDE.md) 记录 history；
   - 确认旧路径（`mcp`/`call`/`snapshot`、旧 Windows smoke、默认无采集/无 helper）未回归；清理测试进程/临时依赖/系统设置；本地敏感证据未进入 git。
4. **不得替代**：S1/S2 文档写完不等于门槛通过；使用 fake 视频、只看 DataChannel open、没有实际像素/解码证据、没有无外部流量证明、没有 5 分钟连续运行证据，均不得标记完成。
