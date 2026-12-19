# 交付、测试、性能基线与阶段路线

> 状态：详细设计基线（2026-12-15）。依赖：全部模块文档。目标：把设计拆成可验收、可回滚的阶段；定义 Windows 打包/签名/引导、测试分层/fixture、性能基线方法和每阶段兼容门槛。

> **MVP 边界**：本文阶段 1–6 是长期路线，不代表当前交付承诺。当前范围、S1/S2 阻断门槛与可执行 M0–M4 计划分别以 [`12-mvp.md`](12-mvp.md)、[`spikes/README.md`](spikes/README.md) 和 [`../../exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md) 为准；尚未执行的 spike/性能数值不得写成通过结果或固定基线。

---

## 1. 现状基线与交付目标

| 现状 | 位置 | 本设计演进 |
| --- | --- | --- |
| Windows 构建只产 Go exe：`scripts/build-open-computer-use-windows.sh --arch amd64|arm64` → `dist/windows/<arch>/open-computer-use.exe`；npm `scripts/npm/build-packages.mjs` 每平台单文件 | `scripts/` | 保留旧构建/产物路径可用；新增原生 helper 构建与 side-by-side 分发/签名/校验 |
| 无 Windows 安装器/代码签名；`docs/QUALITY_SCORE.md` 将安装/签名/fixture 列为短板；桌面 smoke 需交互式会话 + PowerShell 7 + Node | `docs/QUALITY_SCORE.md`、`scripts/tests/` | 阶段 6 引入 per-user 安装/签名/SmartScreen 引导与 `ocu doctor`；测试分层扩展 |
| 现有测试脚本：`windows-observation-*`、`windows-input-*`、`windows-target-*`、`windows-tree-budget-*`、`windows-pattern-readback*`、`windows-popup*`、`windows-dialog*`、`windows-keyboard-focus*`、`windows-action-observation*`，含 PowerShell/WPF fixtures（如 `WindowsObservationFixture.ps1`、`WindowsInputFixture.ps1`） | `scripts/tests/` | 不删除/不改变旧用例语义；复用 fixture 模式扩展实时桌面用例与接管/覆盖层/媒体 |
| 无性能回归基线（docs 中的 17×/26× 是上游方向参考，不能当本仓库既成事实） | — | 先测量后设同机相对回归阈值；本文绝对目标标为 provisional |
| 质量文档要求供应链、history、文档同源 | `docs/` | 每阶段更新 `ARCHITECTURE/SECURITY/RELIABILITY/QUALITY_SCORE/configuration` 对应条目并记 history |

---

## 2. 交付与打包

### 2.1 产物与构建

- Windows 产物目录：`dist/windows/<arch>/` 至少包含：
  - `open-computer-use.exe`（Go 主程序；兼容模式 + `runtime serve` + stdio 桥）；
  - `ocu-native-helper.exe`（C++ helper；与主 exe 同目录、同发布版本、签名一致）；
  - 可选 `THIRD_PARTY_NOTICES`/SBOM/版本清单；不捆绑未授权编码器。
- 构建脚本：
  - 保留并验证 `scripts/build-open-computer-use-windows.sh --arch amd64|arm64` 旧行为（只构建 Go exe 时仍成功，能力中 helper 缺失可通过运行时探测体现）；
  - 新增 PowerShell 原生构建脚本（如 `scripts/build-open-computer-use-native-windows.ps1`，最终名在阶段 0 固化）调用 CMake/MSVC 产 helper；发布构建脚本同时调用两者并校对版本/签名/哈希；
  - `scripts/npm/build-packages.mjs` 支持把 helper 加入 Windows 包/归档与 launcher 清单，保持非 Windows 平台包结构不回归；任何发布前校验 helper 存在/版本匹配/签名可验证（本地开发可允许未签名并明确标注，不得在正式发布静默跳过）。
- 版本策略：主 exe 与 helper 共享产品版本/兼容 API 版本；启动握手校验（见 `08`）；升级时两者必须同包更新，禁止只换其中一个；诊断与 `capabilities` 报告双方版本/缺失原因。

### 2.2 安装、权限与引导

- 推荐阶段 6 使用 **per-user 安装器**：WiX MSI（安装到 `%LOCALAPPDATA%\Programs\OpenComputerUse`）或等价 per-user 安装方式；后续可评估 MSIX。**不要求管理员权限**、不注册 Windows 服务、不写 HKLM、不默认登录自启、不创建计划任务/启动项（除非用户显式开启；若提供自动启动选项必须是 per-user、可关闭并写文档）。
- 安装/首次运行引导：
  - 主程序/helper 均代码签名（同一证书链），说明 SmartScreen 信誉/首次提示；卸载清理程序文件与可选用户数据（DB/config 保留/删除需明确询问/文档说明，不能静默删除用户 notes）。
  - `ocu doctor` 作为统一体检：检查交互式桌面会话（拒绝服务/SSH 无交互场景并说明）、Windows 10 2004+/Windows 11、GPU/WGC/Media Foundation 探测、helper 存在/版本/签名、runtime 单实例/端点 ACL、`OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS` 等开关默认关闭、UIPI/高完整性限制说明、热键占用/默认配置；输出人类可读 + `--json`。
  - 首次实时会话/采集由 `06` 本地隐私面板授予 scope 并显示指示器；安装器不预授权采集。
  - 质量/安全文档明确：无管理员/服务是默认；需要更高完整性应用交互的已知限制不承诺绕过；不要求关闭安全软件/全局钩子免检。

### 2.3 供应链与发布

- `docs/SUPPLY_CHAIN_SECURITY.md` 约束落地：固定 Go 依赖（Pion、pure-Go SQLite）和 C++ 头文件/工具版本；生成 SBOM/许可清单；CI 可复现构建与签名步骤分离（私钥不入库）；npm/安装包校验和；Windows CI `/MT`/VC 运行时方案 spike 后固定。
- 发布说明（`docs/releases/README.md`/release notes）必须说明：新能力需要 `runtime serve` 与 helper；旧 `open-computer-use mcp` 不变；能力限制/未支持功能/隐私默认（不落盘/不移动真实指针/采集指示器/确认通道）；升级/回滚时两二进制同步。
- 不在本轮修改版本号/打 tag/发布 npm；这些动作遵循 `docs/releases/RELEASE_GUIDE.md` 的专门流程。

---

## 3. 测试策略

### 3.1 分层与工具

| 层 | 范围 | 运行环境 | 典型位置 |
| --- | --- | --- | --- |
| 纯单测 | Go 状态机/协议/解析器/安全摘要/规则/存储；Node SDK/REPL/配置/CLI；C++ 分类器/帧编解码/运动/输入镜像/lease | 全平台 CI；Windows C++ 需 MSVC job | `apps/OpenComputerUseWindows/internal/**/*_test.go`、`sdk/realtime`、`apps/OpenComputerUseNativeWindows/tests`、`scripts/node-repl/*.test.mjs` |
| 协议向量/conformance | JSON-RPC profile 消息、方法参数、错误码、canonical digest、状态迁移、取消/幂等/分片 UTF-8/缺口/背压、blob 分块、确认摘要 | 纯内存/CPU，全平台 | `apps/OpenComputerUseWindows/testdata/realtime/`、`scripts/tests/realtime/`、SDK conformance |
| 进程内集成 | fake clock/backend/media/helper；SDK 内存 transport；Go session + scheduler + safety + state + fake helper | CI（无需桌面） | Go/Node 测试 |
| 本地 IPC 集成 | 真 helper 与 runtime 的管道握手/分帧/心跳/版本不匹配/崩溃重启（不采集或 mock capture）；Job Object/DACL | Windows CI/交互 runner（无需真实桌面捕获的部分） | `scripts/tests/windows-realtime-*` |
| Windows 桌面 fixture | 复用/扩展 `WindowsObservationFixture.ps1`、`WindowsInputFixture.ps1` 等 WPF/PowerShell fixtures；新增实时 fixture 窗口/多显示器/混合 DPI/最小化/锁屏等 | 已登录交互式 Windows runner；GPU/WGC/MF 可用 | `scripts/tests/`（PowerShell/WPF + Node 驱动） |
| 人工验收 runbook | 真实物理输入接管（鼠标/键盘/触控）、Windows Hello 实际提示、UAC 安全桌面、锁屏、不同硬件/驱动/企业策略 | 人工按清单执行并记录 | `docs/references/` 或 `scripts/tests/manual/`（不伪装成自动测试） |
| 性能基线脚本 | 本机采集→编码→IPC→RTP→呈现延迟、动作 parse→dispatch、cancel/takeover→release、覆盖层 fps、内存/CPU/磁盘写入 | 同机可重复脚本，保存环境信息+原始结果 | `scripts/tests/realtime/bench-*`（输出 JSON 到 `dist/` 或临时目录，不提交机器私有数据） |

**不得制造生产后门**：模拟物理输入只能通过 `InputClassifier` 单测/fixture 对接口注入事件、验证我方 injected 过滤；不能给 helper 增加“把注入伪装为物理输入”的环境开关来跑自动接管测试。真实硬件接管由人工 runbook 验收。

### 3.2 必须的 fixture 用例（按模块汇总）

- **兼容/旧路径**：现有全部 Go/Node/Swift 测试 + Windows observation/input/target/tree-budget/pattern-readback/popup/dialog/keyboard-focus/action-observation smoke 保持通过；未协商 profile 的能力/消息字节级对照；旧 `config.json`/CLI/REPL 默认行为。
- **Session/Protocol（01）**：正交通知与 revision/epoch 迁移；命令重复/冲突；stream chunk seq 重复/缺口、Unicode delta 分片/半行 JSON/actionIndex 稳定；取消四时点（queued/resolving/awaiting_consent/executing）；断连 recovering/宽限/显式重附 `session.resume` 与 `control.resume` 分离/不重放；背压；control/events/blob 分块与校验；管道 DACL/token/拒绝；WebRTC 仅 loopback/无 STUN/TURN/DTLS 指纹。
- **Media（02）**：MVP 先覆盖主显示器 WGC + Media Foundation H.264（固定 720p/1080p ≤30fps、无 B 帧、启动 IDR）与动作期间持续出帧；完整阶段再覆盖 window/monitor/desktop（多屏/负坐标/混合 DPI/HDR→SDR）、ABR、覆盖层像素排除回归；锁屏/安全桌面/最小化/窗口关闭/无交互会话中断与恢复；DRM/黑屏不伪造；未采集前无设备/指示器；默认无媒体落盘；内存/队列上限丢帧策略；编码器缺失/GPU 设备丢失降级；音频（阶段 6）设备/权限。
- **Action（03）**：legacy 9 工具输出等价；目标身份变化/窗口移动/焦点变化/快照过期；`wait` 各条件超时/中断；`interrupt` 只清未开始；held lease 取消释放结果；后端超时写动作 `partial/unknown` 不重放；loop guard 边界。
- **Input（04）**：分类器（我方注入过滤/外部注入保守/未知按物理）；阈值/按键/点击/滚轮/触摸；双 Esc 边界（1000ms、中间其他键）、热键冲突、停止浮层/焦点/采集排除；接管时释放逆序/幂等/TTL/失败列表/helper 崩溃重启补释放；UIPI/安全桌面能力限制如实报告；`control.resume` 后旧 stream 失效/需新观察。
- **Overlay（05）**：不抢焦点/点击穿透/Alt+Tab 不显示；多屏/混合 DPI/负坐标；窗口移动/最小化/关闭/桌面切换/anchorLost；turn-ended/stop/接管/崩溃清理；C++ 与 Swift 参考运动金样本一致；动画不增动作/Cancel 延迟；覆盖层/确认/指示器排除像素回归。
- **Safety（06）**：伪造批准/重放/跨 epoch/摘要变化/TTL/一次性；TOCTOU 目标/焦点/上下文变化；本地确认面板与 Windows Hello 失败/取消/遮挡/点击劫持；elicitation 不支持/timeout/decline；policy hook advisory/required 超时/错误；采集授权不可模型自批；compat/strict 能力声明；拒绝后不自动替换动作；规则表 fixture 误报/漏报记录。
- **State/Observability（07）**：迁移/损坏恢复/保留清理/DB 权限；敏感字段不落库；重启/断连不重放；checkpoint overlay 恢复但不恢复动画/媒体；资源 URI 校验/大小/DPAPI；Go/Node 配置默认一致；日志/诊断脱敏；无敏感落盘；无新监听端口。
- **Helper/IPC（08）**：握手/版本不匹配/坏帧越界/超大长度/断连；线程并发压力（媒体/overlay/input 同时命令）；helper 空闲不采集；EOF/Job Object/kill 清理；签名/版本检测；x64/arm64 构建（可用 runner 覆盖）。
- **SDK/CLI/REPL（09）**：SDK conformance + 真 Pion 集成；桥方法/通知/取消/turn-ended/runtime 不存在/自动启动策略；REPL 取消转发/Worker 超时/elicitation decline/未知 server request；CLI runtime/diagnostics/capabilities/doctor/config 退出码/JSON schema/旧命令兼容；helper 缺失/版本不匹配显示。

### 3.3 Windows runner 与旧测试执行

- 纯 CPU 测试在 Linux/macOS/Windows 常规 CI job 运行；需交互式桌面的 Windows 测试单独 job/自托管 runner，明确标记前置条件（已登录、非 Session 0、PowerShell 7 + Node 可用、GPU/WGC 可用）；不满足环境时 fail/skip 规则要显式并在文档说明，不能把未运行当通过。
- 已知 Windows 基线红项：`ocu-config` 路径/权限、CLI fake-native shebang、REPL 子进程退出时序等既有测试在 M0 需修复或显式平台过滤，不能把当前红项带入阶段门禁或静默跳过；Go 不在 PATH 前先按 `.go-version` 配置工具链。
- 新 helper/脚本路径须加入 `.github/workflows/windows-observation.yml` 的触发 paths 与构建步骤，避免改动绕过 CI。
- 每阶段发布门槛至少：
  - `go -C apps/OpenComputerUseWindows test ./...`（及 `go vet`/构建）；
  - 现有 Windows smoke 脚本（按当前仓库 CI 已有列表，在新改动路径上至少跑 observation/input/target/树预算/readback/popup/dialog/focus 相关脚本）；
  - `node --test scripts/node-repl/*.test.mjs`（及新增实时测试脚本）；
  - macOS 改动路径相关 `swift test`（金样本/共用规范变更时）；Linux 构建/测试不回归；
  - 新代码按模块单测 + 至少一个端到端桌面 fixture 用例；所有失败必须附命令、退出码、日志/工件路径。

---

## 4. 性能基线与回归方法

### 4.1 指标采集（先测后设阈值）

- 阶段 0 先对现有 `open-computer-use mcp` 的启动、`get_app_state`、点击/按键、PowerShell bridge 请求耗时/内存/磁盘建立基线脚本与原始 JSON 记录（记录 Windows 版本、CPU/GPU、分辨率、电源模式、是否冷启动；结果输出到本地/CI artifact，不提交机器私有数据）。
- 阶段 2/3/4 分别测媒体管线、动作解析/调度、覆盖层；阶段 5 测确认/journal。统一使用 `07` 的指标名称与 QPC 时间戳，不能用墙钟/日志时间估算。
- 回归门禁：同一机器/同一电源模式比较；阈值在拿到基线后按噪声确定（例如关键路径 p95 相对基线回归超过 10–20% 且超过绝对噪声下限才阻断；内存/CPU/磁盘写入有上限）。**不承诺方向文档中的 17×/26× 官方数字**，不把未测的绝对指标写成既定能力。

### 4.2 暂定观察目标（provisional，待基线校准）

| 指标 | 暂定目标/期望 | 测量口径 |
| --- | --- | --- |
| 信令→数据通道可用 | ≤ 1s（预热 helper，本机） | pipe offer/answer → DataChannel open（`signal_to_datachannel_ms`） |
| 1080p30 采集→编码→IPC 交付 | p50 ≤ 30ms，p95 ≤ 80ms（交互式桌面基线硬件，不承诺所有 GPU） | helper QPC captureStart → Go 收到 sample（`capture_to_encode_us`+pipe）；同时记录丢帧/码率 |
| `actions.append` 解析→派发 | p95 ≤ 10ms | 完整动作行到达 → 调用执行后端前（不含安全确认/等待/UIA 执行） |
| 取消/接管→释放完成 | p95 ≤ 100ms（本地，无 UIPI/安全桌面阻塞） | cancel/input.takeover 事件 → `releaseAll` 完成/结果（`cancel_to_release_us`/`takeover_to_release_us`） |
| 覆盖层动画 | 60fps 目标；掉帧不阻塞采集/输入 | `overlay_fps`/`overlay_dropped_frames`，独立 UI 线程 |
| 空闲/兼容模式资源 | 空闲 helper 不采集、不持续占用 GPU；默认不写媒体 | 资源监视/文件系统断言 |

这些目标是方向性验收参考，实际发布门槛以阶段基线测量 + 回归阈值为准；达不到的目标要在能力/发布说明中降级或优化，不隐藏。

---

## 5. 阶段路线与验收门槛

每阶段先建 execution plan（`docs/PLANS_GUIDE.md`），阶段内可并行但需遵守依赖；任何阶段不修改旧默认路径行为。

### 阶段 0：协议、包边界与 ADR

- **内容**：`internal/contract/protocol` 类型与 schema、Go 包抽取规划；会话正交状态机单测；JSON 向量目录；config schema；现有性能/兼容基线脚本；ADR-001~006 spike 计划与初步结论（Pion 互通、helper 构建、SQLite 选择、单实例 runtime、确认通道）。
- **验收**：旧测试全通过；协议/状态机单测与向量可重复运行；`go vet` 干净；ADR 决策/风险有记录；无 helper/无采集/无后台行为进入默认路径。
- **依赖**：无。

### 阶段 1：控制面纵切片（无媒体/覆盖层/输入钩子）

- **内容**：`runtime serve` 单实例 + 命名管道信令 + Pion `ocu.control` + `session/actions/control` 核心方法 + `mcp --via-runtime` 桥 + SDK core（内存 transport/本地 signaling）+ fake helper/最小真 helper IPC 握手；`CapabilityRegistry` 骨架；Node REPL 取消/server-request 修正（可独立先行）。
- **验收**：协商/未协商 initialize 兼容；信令无 TCP/无 STUN/TURN/仅 loopback；取消/幂等/背压/重连恢复不自动重放；管道 DACL/token；旧 `mcp` 冒烟与 Node 测试通过；能力报告对未实现实时模块 `unavailable`（不夸大）。
- **依赖**：阶段 0。

### 阶段 2：连续媒体（先主屏纵切，再扩范围）

- **内容（2a MVP 纵切）**：helper 进程骨架/Job Object/双管道；主显示器 WGC → D3D11 → Media Foundation H.264（固定 720p/1080p ≤30fps、无 B 帧、启动 IDR）；Go MediaController/Pion 视频轨/FrameMeta/内存环形缓冲；本地采集授权 + 隐私指示器；`media.*` 方法。**不做**窗口/多屏/HDR/ABR/音频/覆盖层（覆盖层在阶段 4 再做像素排除回归）。
- **内容（2b 扩展）**：window/monitor/desktop 范围、多屏/负坐标/混合 DPI/HDR→SDR、ABR、编码器热切换、覆盖层排除像素回归。
- **验收**：动作/UIA 慢调用/确认等待期间持续出帧；默认不落盘、未授权不采集；主屏范围与几何元数据正确；锁屏/安全桌面/黑屏/DRM/helper 崩溃错误语义；WGC/编码器能力如实上报；perf 基线记录；旧测试不回归。
- **依赖**：阶段 1、ADR-001/002 spike 结果；精确 MVP 范围见 `12-mvp.md`。

### 阶段 3：流式动作、调度与物理接管

- **内容**：StreamParser/队列/抢占/取消结果、WaitEngine、ObservationStore 目标身份、`AutomationBackend` 重构与 legacy 适配、安全门接口/平台不变量；helper 输入监控/分类/Injector/held mirror/保护线程、双重 Esc/热键/停止浮层、`control.*`/`input.*` 接线；`cursor`/overlay 先保留接口不做完整视觉（或最简演示）。
- **验收**：legacy 工具行为等价；流式/取消/`partial/unknown` 语义全测试；目标陈旧/身份校验；输入分类器/held release/TTL/UIPI 限制/接管恢复；停止入口本地即刻释放；不新增生产后门；旧 input/target/popup 等 smoke 通过。
- **依赖**：阶段 2（媒体元数据/暂停联动）、阶段 1。

### 阶段 4：覆盖层、光标与标注

- **内容**：helper DirectComposition 透明无焦点层、D2D 渲染、WindowTracker/锚定、光标运动规范/金样本/C++ 动画、overlay document/ops/limits、`cursor.*`/`overlay.*`；采集指示器/停止浮层联通；像素排除全覆盖；turn-ended/stop/接管/崩溃清理。
- **验收**：不抢焦点/点击穿透/非 Alt+Tab；多屏/负坐标/混合 DPI/窗口跟踪/最小化/anchorLost；C++ 与 Swift 金样本一致；覆盖层/光标/标注/确认/指示器不进截图/视频；动画不阻塞采集/动作/取消；DPR 无二次缩放；性能基线。
- **依赖**：阶段 2/3（媒体排他、输入停止/chrome 基础）。

### 阶段 5：安全确认、状态与可观测性

- **内容**：完整 SafetyGate 规则表 v1、canonical digest、ConsentBroker、宿主 elicitation、helper 确认面板/Windows Hello、policy hook、capture grant 完整化；SQLite journal/checkpoint/resources、恢复语义、统一配置 schema（Go+Node）、日志/指标/诊断/`ocu diagnostics`/capabilities/doctor；SDK server-request 路由/CLI 完整化。
- **验收**：伪造/重放/TOCTOU/TTL/一次性/hook 超时/面板不可用 fail-closed 全部测试；journal 不存敏感值/重启不重放/断连恢复语义；DB DACL/迁移/损坏/保留；配置新旧兼容/优先级/双端一致；诊断无敏感内容/无 TCP/HTTP 监听；旧 compat 行为不回归；阶段性能/稳定性基线。
- **依赖**：阶段 3/4、阶段 2。

### 阶段 6：打包、引导、可选音频与机会性平台

- **内容**：原生 helper + 主 exe x64/arm64 构建/代码签名/SBOM/许可；per-user 安装器/卸载/升级、SmartScreen/首次运行、`ocu doctor` 引导、helper 缺失/版本/签名检测；npm/发布脚本更新；可选 WASAPI/Opus 音频轨与授权/指示；macOS 机会性复用协议/SDK/光标规范（不阻塞 Windows 主线），Linux 保持兼容不承诺新实时能力；原生 UIA worker spike 结论（不默认切换）。
- **验收**：干净机器安装→doctor→启动 runtime→采集授权→会话/动作/取消/覆盖/确认→退出/卸载全流程；签名/版本/升级/回滚/残留清理；无管理员/无服务/无默认自启；SBOM/许可证；发布说明/文档同步；音频（若启用）不破坏无音频默认；跨平台旧测试不回归。
- **依赖**：阶段 5。

---

## 6. 风险登记与推进原则

| 风险 | 影响 | 缓解/决策点 |
| --- | --- | --- |
| Pion H.264/RTP 与真实客户端互通/拥塞控制不足 | 视频质量/延迟不达标 | 阶段 0/2 spike；只替换 `internal/transport/webrtc` adapter，不改协议/Core；设明确门槛再决定是否引入替代栈 |
| WGC/DXGI + 覆盖层排除 + 混合 DPI/HDR 在硬件/驱动差异 | 画面缺失/覆盖层泄漏进模型帧 | 多机矩阵 fixture + 每后端像素回归；不支持则能力 `unavailable`，禁用该后端/覆盖层组合，绝不静默泄漏 |
| helper C++/WinRT 构建/依赖/arm64/签名 | 交付阻塞/体积 | ADR-002 spike、静态 CRT、CI x64/arm64、版本协商与缺失降级；旧 Go 模式不依赖 helper |
| 输入钩子/UIPI/安全桌面限制、helper 崩溃残留按键 | 接管不保证/卡键 | 本地 mirror+guardian+TTL+重启补释放/诊断暴露；能力与文档如实限制；人工 runbook 验收真实硬件；不造假后门 |
| 规则误报/漏报与确认疲劳；旧宿主无 elicitation | 阻断正常操作或漏确认 | compat/strict 分期迁移、能力声明、本地确认面板 fallback、规则 fixture 校准；平台不变量不可配置绕过 |
| 纯 Go SQLite/体积/许可/恢复 | 存储启动失败/供应链 | ADR-004 spike/Store 抽象；损坏备份/迁移测试；SBOM/许可 |
| 打包/签名/SmartScreen/安装权限 | 用户安装体验/更新不同步 | per-user 无管理员/MSI 阶段 6、两 exe 同包同签名+版本握手、doctor/发布检查 |
| 测试只在开发机通过、未覆盖交互桌面/多屏 | 回归漏检 | 明确交互式 runner 前置条件；CPU 单测与桌面 fixture 分层；每阶段旧 smoke 与新增 fixture 执行记录 |

**推进原则**：每阶段保持可发布/可回滚的增量（默认路径不启用新功能，显式 runtime/flag 启用）；先测量后设阈值；无法验证的 Windows 原生能力标为不可用/实验性而不是宣称完成；所有新增文件与决策同步更新 `docs/design-docs/index.md`、相关架构/安全/质量文档和 `docs/histories/`。
