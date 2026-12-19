# Skydive 实时运行时 MVP：Windows 本地全双工纵切片

> MVP 代码快照：commit `fe59642` / tag `skydive-mvp-2026-12-20`（2026-12-20 冻结）；下一阶段初步代码设计的需求输入见 `docs/design-docs/skydive-realtime/15-next-phase-requirements-baseline.md`。

> 状态：MVP 收尾（2026-12-20 用户决定跳过重跑 5 分钟稳定性并直接收尾，等待真实模型测试；不宣称 `12-mvp.md` §7.1 全部闭环）。S1 按用户决定豁免（RTC 仅本机回环设计）；S2 真实链路（Electron 45.7.0 ↔ runtime 1.1.7 ↔ helper 0.1.0）与像素排除、动作投递、授权复用、慢 UIA、5 分钟耐久/CPU 内存、无媒体落盘/清理已实测通过（`e2e-s2fix4`、`grant-reuse-final`、`slow-uia-final`、`e2e-5min`）；QPC/渲染端延迟已埋点并在 6 秒短场景 `e2e-metrics-smoke2`（exit 0）实测：`signal_to_datachannel_ms=672`、首帧 3741.5ms、`capture→encode→Go receive` p50 13.783ms/p95 18.325ms、动作 `parse→dispatch` 0.489ms（n=1，已扣除确认/采集暂停恢复/预检 UIA 观测）；5 分钟 QPC 联合基线重跑按用户决定跳过。性能基线 JSON 已更新（`docs/design-docs/skydive-realtime/baselines/2026-12-19-mvp-windows.json`；decode/CPU/内存为 5min 数据，QPC/首帧为短场景数据）。已知限制/未闭环：硬件 H.264 MFT 仍 `degraded`（`hw_encoder_async_not_supported`，当前 `h264_sw`）；请求 30fps 但短运行观测约 50fps 接收；负向受保护目标 GUI/`set_value`/`type_text` 真实夹具、Job Object 强杀独立验收、legacy 代表性 `tools/call` golden、`runtime status` 实时摘要、交互式 CI 与真实模型测试未完成；MR-1~MR-4 未实现。证据见 `docs/histories/2026-12/20261219-2355-skydive-s2-dialog-indicator-fix.md`、`20261220-0000-skydive-grant-reuse-slow-uia.md`、`20261220-0030-skydive-5min-endurance-and-baseline.md` 与 `20261220-0045-skydive-qpc-metrics.md`。创建：2026-12-15。
>
> 目标文档：[`12-mvp.md`](../../design-docs/skydive-realtime/12-mvp.md)、[`11-design-review.md`](../../design-docs/skydive-realtime/11-design-review.md)、[`13-protocol-v0.1.md`](../../design-docs/skydive-realtime/13-protocol-v0.1.md)、[`spikes/README.md`](../../design-docs/skydive-realtime/spikes/README.md)、[`adr/README.md`](../../design-docs/skydive-realtime/adr/README.md)。
>
> 本文把 MVP 范围转成可执行步骤、精确验证命令与证据要求。任何范围变化先改 `12-mvp.md` / 协议规范，再更新本计划，不在实现中悄悄扩展。

## 目标

在单用户、单 Windows 交互桌面、单 runtime、单 session、无重连的约束下交付一个**开发者预览纵切片**：Electron 参考宿主经认证命名管道信令，通过 WebRTC 接收 Pion 转发的**主显示器连续 H.264 视频**；通过唯一可靠有序的 `ocu.control` 通道调用 `observe` 获取带 `snapshotId`/`observationRevision`/`geometryRevision` 的紧凑 UIA 观察，提交单 stream 的 NDJSON 动作流，由 Go `runtime serve` 复用现有 PowerShell UIA/posted 后端执行并可靠回报结果；`protectedTargets` 命中时由 Electron main 原生对话框确认，采集前由 main 原生对话框授权；全程可停止并清理，默认无媒体落盘、无外部网络流量、实时模式禁用全部 global 输入。

同时必须保持：旧 `open-computer-use mcp` / `call` / `snapshot` / `doctor`、JS REPL、现有 Windows smoke 与 macOS/Linux 行为零回归。

## 范围

### 包含（MVP 唯一范围，以 `12-mvp.md` 为准）

- Go `open-computer-use.exe runtime serve`：单实例互斥体 + `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json`（当前用户 ACL）+ 命名管道 token/DACL/hello；`webrtc.createOffer/ice/close` 信令只返回/使用 `connectionId`。
- Pion PeerConnection：单路 H.264 视频轨（客户端 recvonly）+ 单个 ordered/reliable `ocu.control` DataChannel；禁 STUN/TURN，候选策略按 S1 证据冻结，抓包证明无外部地址流量；控制消息上限取 SDP `a=max-message-size` 与 64 KiB 的最小值。
- 协议 `io.opencomputeruse/realtime/v1` v0.1 最小子集：`initialize`（能力协商）、`ping`、`session.start/state/stop`、`media.start/stop/state`、`observe`、`actions.append/finish/cancel`、`control.pause/stop`、请求级 `notifications/cancelled`、`notifications/session.state|action.accepted|action.result|frame.meta|consent.required|turn-ended`。**无** session.resume/control.resume/recovering、无 `ocu.events`/`ocu.blob`、无实时 `tools/call`、无 blob/截图 base64。
- 原生 helper `ocu-native-helper.exe`（C++20 / WinRT/Win32 / CMake+MSVC）：MVP 只做媒体与 health/version/capabilities；主显示器 WGC 采集 → D3D11 合成/缩放 → Media Foundation H.264（硬编优先、软编可选且能力标注）→ `control` + `media` 两条命名管道（token/DACL/hello/version、capture.start/stop/feedback、定长帧头 + Annex-B AU）；Job Object kill-on-close 与杀旧 helper 后等待退出；无网络、无业务状态机、默认无落盘。
- 结构化观察 `observe {windowId?, maxElements?, textLimit?}`：复用现有 `service`/`prewarmedBridge`/`runtime.ps1`，不改变旧 `get_app_state`/`tools/call` 输出或 schema；`snapshotId=snap_<seq>`、`observationRevision`、`geometryRevision`；无图片、有字节预算。
- 动作集：`click`（element 或 windowPoint，强制 snapshotId，方法不含 global）、`type_text`、`press_key`（仅 auto）、`set_value`、`scroll`（element）、可选 `wait(duration)`；实时子进程剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`，Core 也拒绝任何 global 请求（`safety/global_input_disabled`）；`runtime.ps1` 仅新增供实时路径使用的 skip-post-snapshot 开关，legacy 默认不变。
- 单 stream 动作流：合法 Unicode JSON `delta`、NDJSON 行缓冲、`appendSeq` 与 `actionSeq` 分离、`actionId=<streamId>:<actionSeq>`、同号幂等/异内容或缺口停流、`finish` 幂等、背压后同号重试。
- 取消/结果：请求级 `notifications/cancelled` 与动作级 `actions.cancel`/`control.*` 分离；status/delivery 矩阵、MVP 无 held（`releasedHeldInputs: []`）；写动作 PS 错误/超时/坏 JSON 保守 `delivery=unknown`，不自动重试/重放。
- 安全与确认：现有 UIPI/目标身份/几何/前台/密码字段/写入读回校验 + Core 版本/目标校验；`protectedTargets` 精确匹配确认（可选 Shift+Delete 组合确认）+ 最小常见密码管理器受保护目标特征；采集授权与确认只走 Electron main 原生对话框 + 认证管道 `ui` 决策通道；`CaptureGrant`/一次性内存挑战（TTL 60s）/修订版 canonical digest/HMAC/执行前重校验；模型和 renderer 均不能自报批准。
- Electron 参考宿主 `clients/electron/`（vanilla ESM，无 TS 构建链）：main 读 endpoint/token、管命名管道与原生对话框/托盘指示；preload 白名单；renderer 仅原生 RTCPeerConnection/DataChannel/`<video>`/UI，`contextIsolation: true`、`nodeIntegration: false`、严格 CSP、禁导航/新窗口，无 token/pipe 路径；不进 npm 主包。
- 最小 CLI/构建：`ocu runtime start/status/stop` 或 Go 开发启动方式；`ocu capabilities --json` 真实最小能力/limitations；新增 helper 构建脚本输出到 `dist/windows/amd64/`；现有 WPF fixture 扩展实时用例；新脚本/路径接进 `.github/workflows/windows-observation.yml`。

### 不包含（全部后置）

- 采集：`window`/`desktop`、DXGI Desktop Duplication、多显示器/混合 DPI 多屏、HDR→SDR、系统光标合成、helper 采集指示。
- 媒体进阶：ABR、编码器热切换、完整环形缓冲、音频/WASAPI/Opus、HEVC、逐帧 FrameMeta↔RTP 强关联。
- 覆盖层/输入：overlay/cursor/annotate、窗口锚定、停止浮层、helper chrome/确认面板、Windows Hello、DirectComposition、物理输入监控/钩子/接管/双 Esc/全局热键、held input 租约/释放 guardian。
- 恢复/存储：reconnect/recovering/`session.resume`/`control.resume`/checkpoint 恢复、SQLite/journal/resources/notes/tasks/DPAPI/完整 diagnostics/配置管理/`mcp --via-runtime`/只读诊断连接。
- 其他：`ocu.events`/`ocu.blob`、实时 `tools/call`/截图 base64、`elementPath`/focused/app/desktopPoint 目标、多 stream 抢占、UIA/画面稳定 wait、TS SDK 构建链/Node 原生媒体 provider/stdio bridge/REPL 实时改造/插件默认行为修改、MSI/安装器/签名/SmartScreen/SBOM/arm64/自启、macOS/Linux 实时、policy hook、广谱关键词安全规则、MQ*/原生 UIA worker。

## 背景

- 设计基线（2026-12-15）：`docs/design-docs/skydive-realtime/README.md`、`01`–`10`；评审与修订依据 `11-design-review.md`；范围/验收 `12-mvp.md`；协议冻结 `13-protocol-v0.1.md`；ADR `docs/design-docs/skydive-realtime/adr/`；阻断 spike `docs/design-docs/skydive-realtime/spikes/`。
- 相关现有代码路径：
  - `apps/OpenComputerUseWindows/main.go`（入口/工具分发/快照缓存，当前约 10 个 Windows tools 含 `list_windows`）、`mcp_transport.go`（旧取消语义）、`prewarmed_bridge.go`（每进程只处理一次请求，预热/超时 30s）、`runtime.ps1`（UIA/Win32/动作后固定 Sleep 120ms + Build-Snapshot，需加 skip-post-snapshot 开关）。
  - `scripts/build-open-computer-use-windows.sh`、`scripts/npm/build-packages.mjs`（已递归复制 `dist/windows/<arch>/`，仍需 helper 存在/版本/哈希校验）、`scripts/node-repl/`、`scripts/tests/windows-*.ps1`、`.github/workflows/windows-observation.yml`。
- 已核实的环境/基线事实（2026-12-15）：
  - `.go-version` 为 `1.26.1`，当前机器 `go` 不在 PATH；VS 18 / MSVC 14.51 / CMake / Windows SDK 10.0.26100 已装但默认 PATH 未配置，需 `vswhere`/`vcvars` 引导。
  - 当前 Win11 26220 交互桌面、双屏、RTX 4080 Laptop + Intel UHD；Node v24.11.0 / npm 11.6.2；仓库尚无 Electron/C++ helper/Pion 实现与依赖锁文件。
  - 当前 Windows Node 测试存在既有红项：`ocu-config`（2：Windows 路径分隔符、权限位）、`cli`（3：shebang fake-native spawn ENOENT）、`repl`（1：native 子进程退出/EPIPE 时序）；`loop-guard` 4/4 通过。M0 必须修复或显式平台白名单，不能把红项带入新验收。
  - `runtime.ps1` 当前无受保护应用 denylist（macOS 才有）；`type_text` 无 global 路径；`drag` 整段同步；`OPEN_COMPUTER_USE_ACTION_READ_BACK` 在 Windows Go/PS 当前 no-op。

## 前置阻断门槛（M1 前必须收敛）

| 编号 | 门槛 | 产出/证据 | 阻塞 |
| --- | --- | --- | --- |
| G0-a | v0.1 协议冻结 | `13-protocol-v0.1.md` + Go/TS 共用 canonical JSON/取消/分片/digest/超限向量；旧未协商 `initialize`/tools 输出黄金样本不变 | M0 协议 skeleton、M2/M3 |
| G0-b | S1 — Electron/Chromium ↔ Pion 本机 WebRTC spike（ADR-0001） | 本机连上、1080p30/720p30 H.264 解码 ≥5 分钟、signal→DC/首帧/延迟/CPU/内存记录；候选允许集合与 Electron 参数；SDP `a=max-message-size`；抓包无外部流量；回写 ADR-0001 | M1 真媒体退出 |
| G0-c | S2 — 最小 helper 媒体链路 spike（ADR-0002） | CMake/MSVC 可重复构建、WGC 主屏→D3D11→MF H264→双管道→Go→Pion→Electron 解码；p50/p95/丢帧/CPU/内存；helper 缺失/版本/编码器不可用错误；回写 ADR-0002 | M1 真媒体退出 |

详细步骤见 `spikes/S1-webrtc-spike.md`、`spikes/S2-helper-media-spike.md`。S1/S2 可部分并行（S2 最终复用 S1 解码端），但未通过前不得宣称“真实媒体 MVP 完成”；可先用 fake 视频验证控制面（M0）。

## 里程碑

1. **M0：工具链、基线、协议骨架与 fake 媒体**（无真实采集）
2. **M1：真媒体纵切**（主显示器 WGC → MF H264 → IPC → Pion → Electron `<video>` 解码）
3. **M2：观察 + 流式动作纵切**（现有 PS 后端，无 global）
4. **M3：最小安全确认 + Electron 完整参考宿主**
5. **M4：开发打包、能力、CI 与验收收尾**

### M0 工具链、基线与协议骨架（无媒体）

- [ ] 工具链引导（文档/脚本）：按 `.go-version` 安装 Go 1.26.1；提供/记录 PowerShell 引导 `vswhere`/`vcvars` 以发现 VS/MSVC/CMake/SDK；验证 Node/npm。记录版本到本计划或 `artifacts/skydive-realtime/env.json`（不提交本机敏感路径/凭证）。
- [ ] 旧路径绿色基线：
  - [x] `go -C apps/OpenComputerUseWindows test ./...` 与 `go -C apps/OpenComputerUseWindows vet ./...` 退出码 0（Go 1.26.1；2026-12-19 最终状态：主包 60.752s、helperipc 0.499s、rtcore 0.053s、runtimecmd 0.133s 全部 ok）。
  - [x] 修复或显式平台过滤 Windows Node 既有红项（`ocu-config`、`cli`、`repl`）：修复三个测试/夹具（不改生产代码），使 `node --test scripts/node-repl/*.test.mjs` 有明确可复现基线；2026-12-19 结果 55 tests / 55 pass / 0 fail；`scripts/tests/app-variant.test.mjs`（POSIX shell 脚本依赖）仍按平台未改动。
  - [ ] 采集旧 MCP 黄金样本：未协商实时 profile 时 `initialize`、`tools/list`、`tools/call`（代表 read/click/set_value）逐字段/文案比较；兼容模式运行前后无 helper 进程、无采集、无管道/端口/钩子副作用。已新增 `legacy_mcp_golden_test.go` + `testdata/golden/legacy-mcp/` 覆盖 `initialize`/`tools/list`/未知与非法参数 `tools/call`/`ping`/未知方法/stdio 帧；代表性 read/click/set_value `tools/call` 黄金样本仍待补。
- [x] 协议与测试向量：`internal/rtcore` + `testdata/realtime/` 落 v0.1 schema/类型/校验；Go 测试与新增 `scripts/node-repl/realtime-protocol.mjs`/`realtime-protocol.test.mjs`（纯 ESM）共同消费 `canonical-digest.json`/`action-schema.json`/`stream-lines.json` 全部用例并通过；覆盖 CJK/emoji、JSON 转义/换行边界、非法 UTF-8/孤立 surrogate、重复/缺口 appendSeq、actionSeq/actionId、`finish` 幂等/冲突、取消、digest/HMAC（固定测试 key 仅测试用）、超大消息拒绝。
- [x] 新入口骨架（已实现并实测）：`runtime serve/status/stop`、单实例互斥体、owner-only endpoint、当前用户+SYSTEM pipe DACL、token/hello/角色限制、M0 session 方法及 `webrtc.createOffer/ice/close` + `runtime.state`；controller/ui 管道认证、offer/answer、`ocu.control` `initialize`/`ping` 已由 Electron 45.7.0 实测。候选策略仍为临时 loopback，未通过 S1；`runtime status` 只探测进程/端点，`activeConnectionId`/`session` 不从运行中 runtime 拉取（已知缺口，需按 `09-client-sdk-and-compat.md` 通过管道读取 `runtime.state`）。
- [x] Pion `ocu.control` DataChannel JSON-RPC + fake-track 协商 adapter 已实现并实测：仅支持 `initialize`/`ping`，session 方法仍留在 controller pipe（M1 迁移）；track 不产生媒体帧；主控制消息上限 codec 固定 64 KiB，LF 终止帧与超限拒绝已实测。
- [x] `clients/electron/`（已实现并实测）：main 读 endpoint/token 并完成 controller/ui pipe hello；preload 白名单与 hardened shell、Electron 45.7.0 lock/install；renderer 真实 `RTCPeerConnection`、非 trickle offer、`ocu.control` initialize/ping、video track 占位显示 `track negotiated, no frames (fake)`。Electron 二进制在本机需镜像安装（默认下载失败）。
- [x] 旧能力/CLI 黄金样本：`ocu capabilities --json` 返回真实最小能力/limitations，未实现字段为 `unavailable` 并附原因；`ocu runtime start/status/stop`（`start` 为 `serve` 别名）最小路径不影响旧 CLI 命令；`capabilities --json` 与 `runtime status` 已执行验证。
- **M0 退出（基本达到，遗留两项）**：Electron 经命名管道完成 WebRTC signaling、DataChannel round-trip 与真实媒体 E2E 已实测通过；旧 `initialize`/`tools/list`/错误 `tools/call` 及 stdio 帧已由 `legacy_mcp_golden_test.go` 锁定，全部 Go 测试与 Node 基线（55/55）通过；共享 Go/Node 向量消费完成。遗留：代表性 read/click/set_value `tools/call` 黄金样本未补；`runtime status` CLI 仍未通过管道拉取运行中 `runtime.state` 实时摘要。证据见 `docs/histories/2026-12/20261216-0800-skydive-m0-implementation.md` 与 `docs/histories/2026-12/20261219-2200-skydive-real-e2e-verification.md`。

### M1 真媒体纵切（主显示器 WGC → MF H264 → Pion → Electron 解码）

- [x] S1 按用户决定豁免（RTC 仅本机 loopback 设计，保留主机候选/套接字证据，不宣称严格隔离）；S2 真实链路（WGC/D3D11/MF 软件 H.264、Go helper/管道、Pion/WebRTC、Electron 真解码）与原生对话框/指示窗像素排除、动作投递已实测通过（e2e-s2fix4）；硬件 H.264 MFT 保持如实 degraded / hw_encoder_async_not_supported，5 分钟稳定性/慢 UIA/性能基线在 M1/M4 跟踪。
- [x] 创建 `apps/OpenComputerUseNativeWindows/` 最小 CMake/MSVC C++20/WinRT 工程（代码与合成测试已完成，真实硬件编码与链路未验证）：control/media 双命名管道（token/DACL/hello/version/capabilities/health.ping/capture.start/stop/feedback）；media pipe 定长帧头 + Annex-B AU、关键帧标记、pts、延迟、尺寸；WGC 主显示器 → D3D11 → MF H264（硬编枚举保留为 degraded，软编可用）；Job Object kill-on-close；单实例/资源释放。
- [x] 新增 PowerShell helper 构建脚本（`scripts/build-open-computer-use-native-windows.ps1`），输出 `dist/windows/amd64/ocu-native-helper.exe`；不依赖 Bash/macOS；已记录可重复构建命令/退出码。
- [x] Go helper manager：启动、Job Object kill-on-close、pipe 握手/版本校验/反馈；helper 崩溃/挂起/超时标 `media=degraded`，不自动恢复采集；helper 缺失/版本不匹配错误 `helper/*`。
- [x] Go `MediaController` 代码 + Pion H.264 视频轨（真实 Annex-B 样本打包、90kHz 时间戳、PLI/FIR→helper 关键帧请求）；`media.start/stop/state`；仅 primaryMonitor；默认无媒体落盘；`frame.meta` 关键/低频事件走 control 通道。硬件编码、真实出帧与 S1 基线未实测。
- [x] Electron main 采集授权原生模态对话框（pipe `ui.captureConsent`/`ui.decision`）+ 可见采集指示（托盘/窗口）；Core 内存 `CaptureGrant` 绑定 sessionId+epoch+primary monitor，`media.start` 不接受客户端/模型授权字段；拒绝/超时/关闭不采集；批准后显示指示；停止/结束/崩溃后指示与采集停止。
- [x] 联调检查：受保护目标确认期间暂停 WGC 采集+视频帧抑制，真实 Electron E2E（e2e-s2fix4、e2e-5min）验证 `dialogInVideo=false`（e2e-s2fix4 delta avgLuma 0.07；e2e-5min delta avgLuma 0）；采集指示窗通过 `setContentProtection(true)` + 同意前 `ensureCaptureIndicatorVisible`/重启前 `prepareCaptureIndicator` 在捕获前显示，`indicatorExcludedFromVideo=true`（e2e-s2fix4、grant-reuse-final、e2e-5min）；慢 UIA（3.5s 阻塞）连续出帧 197 帧/49.25fps/maxGap 33.4ms/0 gaps>100ms；5 分钟连续 rVFC 16985 帧/56.62fps/maxGap 91.7ms/0 gaps>100ms/0 gaps>250ms；采集授权复用无二次弹窗且同一 session 保持；授权 deny 不采集、受保护目标 allow 等已有真实 E2E/单测覆盖。
- [x] 失败路径代码：无交互桌面、锁屏/UAC/安全桌面、主屏丢失、编码器不可用、helper 缺失/版本不匹配 → `media/unavailable`/`media/denied`/`media/capture_lost`/`helper/*`，不伪造画面、不用 CPU 截屏冒充连续媒体（单元测试覆盖 media/denied 与 capture_lost）。
- **M1 退出（已达成，遗留项如实记录）**：真实 Electron `<video>` 实测 `videoWidth=1920`/`videoHeight=1200`、5 分钟连续 `requestVideoFrameCallback` 16985 帧/56.62fps、maxGap 91.7ms、0 gaps>100ms（满足平均 FPS≥27、maxGap≤500ms 暂定门槛）；慢 UIA 3.5s 阻塞期间 197 帧/49.25fps/maxGap 33.4ms；确认/指示窗像素排除、授权 deny 不采集、无媒体落盘、`media.stop`/`session.stop` 清理与指示销毁、helper 退出均通过。硬件 H.264 MFT 仍 degraded（`hw_encoder_async_not_supported`，按软件 H.264 基线运行）并已如实上报；受保护目标拒绝/超时/关闭与 `consent_stale` 真实 GUI 用例仍为单测覆盖，列入后续收口。

### M2 观察 + 流式动作纵切（现有 PowerShell 后端，无 global）

- [x] 新增 `observe {windowId?, maxElements?, textLimit?}` 代码（单元测试用 fake PS 引擎验证；真实 WPF 观察未执行）：复用 `runtime.ps1` 实时分支，返回 `{snapshotId, observationRevision, geometryRevision, sessionId, epoch, windowId, pid, windowBounds, elements[{index,runtimeId,controlType,automationId,nameDigest,frame,windowHandle?}], focusedSummary?, selectedText?, treeTruncated?}`；`snap_<seq>` 分配；无图片；响应字节预算；旧 `get_app_state`/`tools/call` 文案/schema 不变。
- [x] `runtime.ps1` 新增实时路径专用 skip-post-snapshot/observe-action 分支（legacy 默认仍固定完整刷新）；保留 `set_value` 写入读回验证与现有 UIPI/前台/几何/命中/密码字段保护；旧工具回归结果未改动。
- [x] 流式调度：单活动 stream/session；`actions.append {streamId, appendSeq, delta}` 合法 Unicode 字符串 + 严格 UTF-8 校验；NDJSON 行缓冲；完整动作立即分配 `actionSeq`/`actionId`；单队列单执行器；`finish` 行边界/无残留/幂等；背压 `session/backpressure` 后停发更高 appendSeq 同号重试；传输读线程不阻塞于确认/执行。
- [x] 动作集与适配：click（element 或 windowPoint，强制 snapshotId；无 global）、type_text、press_key（仅 auto，禁止 global）、set_value、scroll（element）、可选 wait(duration)；目标解析/身份/几何/焦点陈旧检查（`action/stale_target`/`action/snapshot_expired`/`action/target_not_found`）；客户端自报 PID/HWND/几何不作信任依据（后端实时复核）。
- [x] 取消与结果：`notifications/cancelled`（请求级）与 `actions.cancel`/`control.pause`/`control.stop`（动作级）分离；排队取消 `cancelled/not_started` 永不执行；执行中安全边界后停止/后续不执行/`interrupted` + `delivery`；PS 写动作 `ok:false`/超时/坏 JSON/连接失败保守 `error/unknown`，预检/安全拒绝 `not_started`；不自动重试/重放；`releasedHeldInputs: []`；`control.stop` 只暂停动作执行、不停媒体/不结束 session，只有 `session.stop` 后旧命令返回 `session/ended`。
- [x] 实时模式剥离启动 PS 子进程环境中的 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`，且 Core 在校验层拒绝任何 global 方法/参数（`safety/global_input_disabled`）；兼容模式保持现状。
- [ ] WPF fixture 扩展实时动作用例（脚本/夹具）；覆盖后 `observe`→两动作在 fixture 生效、Unicode 分片/多行 actionSeq 不冲突、非法 UTF-8/半行/缺口/异内容停流、陈旧快照/窗口移动/关闭/身份变化拒绝且不发送输入、排队取消/执行中取消、单执行器串行。已由真实 Electron + 临时 WPF fixture 验证 `observe`（3 元素）与 Button 点击 `ok/delivered`；流语义由 Go 单测与 Go/Node 共享向量覆盖；可复现的仓库内 fixture/E2E 脚本与真实 GUI 取消/陈旧目标场景仍待补。
- **M2 退出**：上述实时动作测试全部通过；旧 Windows Go 单测、旧 smoke（见验证方式）与旧 `get_app_state`/工具输出无回归。

### M3 最小安全确认 + Electron 完整参考宿主

- [x] SafetyGate 最小规则：保留现有平台不变量；Core 增加 snapshotId/observationRevision/geometryRevision/epoch/目标身份/窗口几何变更检查；`protectedTargets` 本地精确配置（进程名/窗口类/标题，内置最小密码管理器列表）+ 可选 Shift+Delete 组合确认；无广谱关键词/policy hook/Windows Hello/helper 面板。
- [x] 确认挑战/摘要：高熵 `consentId` + 一次性内存 nonce（TTL 60s）+ 修订版 canonical actionDigest（按 `13-protocol-v0.1.md`；敏感 type_text/set_value 正文经 runtime 临时 HMAC key，非裸 SHA-256；不含 sessionRevision/nonce/expiresAt/summary）；批准仅消费一次；执行前重新解析目标/身份/焦点/几何并重算 digest，变化 `safety/consent_stale` 不执行；拒绝/关闭/超时无输入 `denied/not_started`，取消该 stream 后续并暂停。
- [x] Electron main `ui.confirm` 原生对话框：显示规范化 summary/target/impactPreview；只允许“允许一次/拒绝”；response 仅来自 ui pipe 角色；renderer 只收提示性 `notifications/consent.required`（不能批准）；模型/工具参数中的 `approved`/`token`/`consentId` 自报字段拒绝。
- [x] Electron 安全基线收口：renderer 无 `process`/`require`/token/pipe 路径；contextIsolation/CSP/禁导航/新窗口；preload 仅白名单；主进程原生框不可被 DOM 覆盖/自动回答；采集授权走同一 pipe-only 机制（拒绝/超时/关闭不采集）。
- [ ] 安全测试（真实 GUI/Electron 已部分执行）：真实 Electron E2E 已通过采集授权原生框 allow/deny、受保护目标确认原生框 allow（WPF UIA Button `ok/delivered`+点击文件+标题变化）、对话框/指示窗像素排除（e2e-s2fix4: dialogInVideo=false、indicatorExcluded=true；e2e-5min 复核 delta avgLuma 0）、采集授权复用（grant-reuse-final 无第二次授权框、指示窗在流重启前预显示且像素排除）；Go 单元测试覆盖拒绝/超时/关闭/一次性挑战/digest 重校验/stale 与无关 sessionRevision 不误失效；Go/Node 共用同一 `testdata/realtime/` 向量通过。仍待：受保护目标拒绝/关闭/超时与上下文变化 `consent_stale` 真实 GUI E2E；WPF fixture 的 `set_value`/`type_text` 代表性真实 E2E。
- **M3 退出**：以上安全确认与 Electron 隔离测试通过；动作确认期间媒体按经 S2 实测并回写 ADR/MVP 的采集策略运行，不以未经验证的“确认框必定不入视频”作为退出条件。

### M4 开发打包、能力、CI 与验收收尾

- [x] 构建：`scripts/build-open-computer-use-windows.sh`（Windows 上调用 PowerShell helper 脚本）与 `scripts/build-open-computer-use-native-windows.ps1` 输出 Go exe + helper 到 `dist/windows/<arch>/`；npm 打包脚本在 Windows 上校验 helper 存在（MVP 不发布 npm）。
- [x] `ocu capabilities --json` 真实最小能力/limitations；`ocu runtime start/status/stop`（start 为 serve 前台别名）文档化；未实现字段全部 `unavailable` 并给原因。
- [x] 实时 fixture 与 E2E 脚本：`scripts/tests/skydive/` 已加入 WPF/WinForms fixtures、Electron CDP 驱动、原生对话框驱动、视频/像素采样、SDP/端口证据与 teardown 检查；真实 E2E 场景 `e2e.mjs`（含 5min `--endurance-ms 300000`）、`grant-reuse.mjs`、`slow-uia.mjs` 均 exit 0 且关键 checks 全真（5min：16985 帧/56.62fps/maxGap 91.7ms/无媒体落盘/清理干净；grant-reuse：无二次授权、指示窗首帧前显示且排除；slow-uia：3.5s 阻塞 197 帧/49.25fps/maxGap 33.4ms、动作 ok/delivered+文件/标题更新）。工作流 paths 与 native helper 构建/版本检查已加入 `.github/workflows/windows-observation.yml`；交互式真实 E2E 仍未自动加入 CI（手工/受控运行）。
- [x] 性能基线 artifact JSON 已更新：`docs/design-docs/skydive-realtime/baselines/2026-12-19-mvp-windows.json`（原始 5min 证据 `e2e-5min/perf-5min-samples.jsonl`；QPC 短场景证据 `e2e-metrics-smoke2/runtime-metrics.json`）。5min rVFC 16985 帧/56.62fps/gap p50 16.9ms/p95 25.1ms/p99 33.3ms/max 91.7ms/0 gaps>100ms、`droppedFrames=0`、CPU/内存采样与生命周期墙钟保留；QPC 级 `signal_to_datachannel_ms=672`、首帧 3741.5ms、`capture→encode→Go receive` p50 13.783ms/p95 18.325ms、动作 `parse→dispatch` 0.489ms（n=1，短场景；已扣除确认/预检 UIA 观测）写入基线 JSON；5 分钟 QPC 联合重跑按用户决定跳过并明确标注。同机 provisional 阈值保留（5min rVFC ≥27fps 且 ≥45.3fps，maxGap ≤500ms，>500ms 0；helper 稳态内存/CPU ≤1.2x 且无单调增长；QPC 目标另有说明）。
- [x] MVP 收尾回归完成（QPC 改动后）：干净全量 `go test ./... -count=1 -timeout 240s` exit 0（主包 86.966s）、`go vet`/`go build` exit 0、Node `node --test scripts/node-repl/*.test.mjs` 55/55、test kit 16 个 `.mjs` check 与 5 个 `.ps1` parser 通过、`git diff --check` exit 0；真实短场景 E2E `e2e-metrics-smoke2` exit 0 且清理无残留；既有 5min/grant-reuse/slow-UIA/S2 证据保留。按用户决定跳过 5min 稳定性重跑并直接收尾；以下已知限制保留为后续里程碑，不宣称 `12-mvp.md` §7.1 全部通过：硬件 H.264 MFT degraded、负向受保护目标 GUI/WPF set_value/type_text 真实夹具、Job Object 强杀独立验收、legacy 代表性 tools/call golden、runtime status 实时摘要、交互式 CI 与真实模型测试。
- [x] 文档收尾：更新 `docs/ARCHITECTURE.md`/`docs/SECURITY.md`/`docs/QUALITY_SCORE.md`/`docs/RELIABILITY.md`/`docs/CICD.md` 与 `docs/histories/2026-12/`（如实标注未验证的真实媒体/S1/S2/legacy golden/Node 向量与基线红项）。
- **M4 退出**：`12-mvp.md` §7.1 全部通过并留可复现证据，旧路径回归全通过，本计划可移入 `docs/exec-plans/completed/`。

## 验证方式

### 工具链与单元/基线命令（在具备 Go/Node 的环境执行；当前机器需先引导 PATH）

- Go（工作目录仓库根）：
  - `go -C apps/OpenComputerUseWindows test ./...`（期望退出码 0）
  - `go -C apps/OpenComputerUseWindows vet ./...`（期望退出码 0）
- Node（仓库根）：
  - `node --test scripts/node-repl/*.test.mjs scripts/tests/*.test.mjs`（M0 后按绿色/平台白名单基线通过；PowerShell 通配符由 shell 展开，Windows 可用 Node 自带 glob 或先列出文件逐个运行，M0 固定命令）
- 旧入口对比：用固定输入分别运行旧构建与新增 `runtime serve` 构建的 `open-computer-use.exe mcp`/`call`/`snapshot`/`doctor`，保存 JSON 输出（脱敏，不带用户桌面内容）做逐字段 diff；未协商 profile 必须完全一致，默认模式不出现 helper/采集/钩子/监听端口。

### 现有 Windows 测试/冒烟（交互式已登录桌面；Windows PowerShell 5.1 + pwsh 7、WPF、Node、无锁屏；真实输入测试运行期间不要操作鼠标键盘）

- 单测（按脚本自身参数运行，具体参数在 M0 固化并记录）：
  - `pwsh -NoProfile -File scripts/tests/windows-action-observation.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-app-resolution.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-element-resolution.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-elevated-target.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-hung-window.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-input.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-keyboard-focus.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-observation.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-observation-selection.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-pattern-readback.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-set-value.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-target.test.ps1`
  - `pwsh -NoProfile -File scripts/tests/windows-tree-budget.test.ps1`
  - 说明：如果某脚本需要特定 fixture/参数，M0 在证据清单中补完整命令与退出码；不得跳过或删减。
- 真实桌面 smoke（构建 `dist/windows/amd64/open-computer-use.exe` 后，按现有脚本方式运行并记录实际参数/退出码；运行可能操作真实窗口）：
  - `pwsh -NoProfile -File scripts/tests/windows-observation-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-input-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-target-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-tree-budget-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-dialog-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-popup-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-set-value-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - `pwsh -NoProfile -File scripts/tests/windows-keyboard-focus-smoke.ps1 -NativePath dist/windows/amd64/open-computer-use.exe`
  - 可选（需要浏览器，若现有 CI 未启用则记录为 M4 前人工/专门环境）：`windows-observation-browser-smoke.ps1`、`windows-input-js-smoke.mjs`、`windows-observation-js-smoke.mjs`。
- 说明：所有 `-NativePath` 路径以实际构建输出为准；PowerShell 脚本存在 Windows PowerShell 5.1 与 pwsh 7 差异，M0 逐脚本核实并记录所需宿主。

### 实时 E2E 与不可妥协验收（M1–M4 每项留命令/退出码/日志/截图或 JSON 证据）

1. **WebRTC/媒体**：Electron main 经命名管道 token 握手；错误 token/过期 offer/跨角色拒绝；SDP/ICE/日志/抓包证明无 STUN/TURN/外部地址流量（允许候选集合按 ADR-0001）；`a=max-message-size` 生效，超 64 KiB 明确 `protocol/message_too_large`；`<video>` 真解码 `videoWidth > 0`、`requestVideoFrameCallback` 连续 5 分钟严格递增且最大帧间隔 ≤ S1 基线；慢 UIA 期间帧仍增长；采集授权拒绝/超时/关闭不采集，批准显示指示；原生确认 UI 像素排除按 S2 结论验证；停止/退出/强杀后指示消失、helper 退出、无媒体文件落盘；helper 缺失/编码器不可用/主屏丢失/锁屏/UAC 明确错误或停采。
2. **观察/动作/取消**：`observe` 返回完整字段；WPF fixture 的 click/set_value/type_text 经 append/finish 生效；CJK/emoji 跨 append 分片（含换行/JSON 转义边界）正确，非法 UTF-8/孤立 surrogate/残留半行/重复异内容/缺口停流且不执行后续，同号同内容幂等；一条 append 多动作 actionSeq/actionId 不碰撞；陈旧/关闭/移动/身份变化/跨 epoch/过期 snapshotId 拒绝且不发送输入；排队取消永不执行；执行中取消安全边界、不重放；写动作 PS 错误/超时 `delivery=unknown`；单执行器串行；`session.stop` 后旧命令 `session/ended`；断连即结束 session（无假 recovering）。
3. **安全/客户端隔离**：protectedTargets 命中→main 原生框；拒绝/关闭/超时无输入；批准只执行一次，重复响应/重放/复用 consentId/跨 session/epoch 失败；目标变化 `safety/consent_stale`；digest Go/TS 向量一致；无关 sessionRevision 变化不使批准失效；伪造 approved/consentId 无效；实时模式外层设 global env 仍拒绝全部 global 方法/参数且无物理钩子/监控；renderer 无 `process`/`require`/token/pipe，contextIsolation/CSP/禁导航/preload 白名单；renderer 无法自动回答审批。
4. **生命周期/性能**：强杀 runtime 后 helper 经 Job Object 退出、无残留指示/窗口/子进程；强杀/挂起 helper 后媒体降级、旧进程回收、重启不自动采集；记录基线 JSON：`signal_to_datachannel_ms`、首帧延迟、`capture→encode→Go receive` p50/p95、解码 FPS、CPU/内存、动作 `parse→dispatch`；首次基线后写回归阈值，不承诺外部固定倍数。
5. **文档同步**：协议/ADR/S1/S2 结论、架构/安全/质量/运维/CI 文档、history 与实现偏差同轮更新。

## 风险

- **S1 候选策略/互通（高）**：Chromium mDNS/loopback/本机接口候选、Electron 参数、Pion H.264 打包与时间戳/PLI 未实测，可能阻断首要链路。缓解：按 `spikes/S1-webrtc-spike.md` 先做最小闭环，允许候选策略调整（仍禁 STUN/TURN 且抓包无外部流量），不通过则替换 WebRTC adapter（不改 Session Core/协议）。
- **S2 构建与 WGC/MF（高）**：C++/WinRT、CMake/MSVC PATH、WGC 主屏采集、硬/软编与 GPU 设备丢失。缓解：最早做最小可编译 helper；硬编优先软编回退/能力标注；不通过则降分辨率/软编/明确平台门槛，fake 视频只先验控制面。
- **确认对话框入镜（中）**：Electron main 原生对话框/窗口若被 WGC 主屏采集，可能出现在视频帧。缓解：M1/M3 用实际像素断言确认，必要时采集期间隐藏/暂停局部或采用非采集表面，并回写 MVP/ADR。
- **Node 既有红项与工具链（中）**：Go 不在 PATH、VS 工具不在 PATH、Node 现有 Windows 红项可能掩盖新回归。缓解：M0 明确绿色/白名单基线与证据，不把红项带入验收。
- **旧路径回归（高）**：修改 `runtime.ps1` 的 skip-post-snapshot 或启动逻辑可能改变旧工具行为。缓解：默认值不变、开关只供实时路径；旧 initialize/tools/call 黄金样本与全部旧 Windows smoke 回归；`runtime serve`/Electron/helper 全部新目录/新入口。
- **安全确认语义（中）**：模型/网页/文本伪造批准、TOCTOU、幂等与 digest 跨语言不一致。缓解：pipe-only 决策、一次性内存挑战、执行前重校验、Go/TS 共用向量。
- **Electron 依赖体积/供应链（低-中）**：新增 Electron 依赖与下载缓存；参考宿主不发布 npm 主包，锁版本并记录来源；后续发布再走签名/SBOM。

## 进度记录

- [ ] 完成设计评审、MVP 收敛与 v0.1 协议/ADR/spike 文档准备，进入执行计划评审。
- [x] G0-a v0.1 协议冻结与 Go/TS 共用测试向量（Go `rtcore` 测试与 Node `realtime-protocol.test.mjs` 消费同一 `testdata/realtime/*.json` 全部通过）。
- [x] G0-b S1 spike 按用户决定豁免（RTC 仅本机 loopback 设计，不再作为 MVP 门槛）。
- [x] G0-c S2 spike 通过：真实媒体链路 + 原生对话框/指示窗像素排除与动作投递已实测（e2e-s2fix4）；硬件 H.264 MFT 如实 degraded，5 分钟/慢 UIA/性能基线仍按 M1/M4 收尾。
- [ ] M0 工具链/基线/协议骨架/fake 媒体退出（Go test/vet、legacy golden 子集、Node 基线 55/55、共享向量已完成；代表性 `tools/call` golden 与 `runtime status` 实时摘要保留为已知限制）。
- [x] M1 真媒体纵切退出（S1 豁免；5min/慢 UIA/grant-reuse/像素排除/清理与 QPC 短场景延迟已实测；硬件 MFT 如实 degraded；部分负向 GUI 用例仍以单测覆盖）。
- [ ] M2 观察 + 流式动作纵切退出（核心实现与真实 click/observe 主路径通过；WPF `set_value`/`type_text` 真实夹具保留为已知限制）。
- [ ] M3 最小安全确认 + Electron 参考宿主退出（核心确认/授权/像素排除与 grant-reuse 通过；受保护目标拒绝/超时/关闭/`consent_stale` 真实 GUI 未覆盖，保留为已知限制）。
- [ ] M4 打包/能力/CI/验收收尾（用户 2026-12-20 决定跳过 5min 稳定性重跑并直接收尾；`12-mvp.md` §7.1 仍非全部通过，已知限制见状态行）。
- [x] 2026-12-20 MVP 收尾（用户选择跳过重跑稳定性，等待真实模型测试；QPC 指标短场景补齐，已知限制与未闭环项如实保留）。

## 后续需求与优先级（2026-12-19 增量）

新增需求与现有需求全量优先级见 [`docs/design-docs/skydive-realtime/14-requirements-priorities.md`](../../design-docs/skydive-realtime/14-requirements-priorities.md)。本节把增量需求接入执行计划，但**不改变当前 MVP 冻结范围与验收**（`12-mvp.md` / `13-protocol-v0.1.md`）；相关新能力在实现前仍须如实上报 `unavailable`/`degraded`。

- **Major（必须优先做，框架设计级）**：**MR-3 图片优先感知与图像上下文**——先完成 v0.2/扩展协议与能力协商草案、ADR、helper Image Tap（下采样静帧）、内存有界图像缓冲、turn-gated 取图接口、用户新输入抢占（可配置）、外发隐私告知与受保护窗口/对话框像素排除策略、坐标映射与测试向量；设计评审通过前不得以局部补丁绕过。现有 M-1～M-4（Session/协议、媒体平面、动作调度、安全信任）与旧路径零回归（X-1）作为既定 Major 边界持续维护。
- **High**：**MR-2 成本控制**（手动 `scalePercent` 下采样百分比 + `maxFps` 真实限帧/丢弃不积压 + `media.state`/元数据有效值上报；`bufferMinFps <= maxFps` 校验）；当前 MVP 收尾已完成 S1 豁免、S2 像素排除、真实 E2E（5min/慢 UIA/授权复用）与性能基线 JSON（部分 QPC 指标待埋点）；剩余收口项见 M4 与 §7.1。
- **Medium**：**MR-1 最小 Agent 后端**（依赖 MR-3/MR-2 接口，仍支持外部 agent，不托管/训练模型）；**MR-4 程序/LLM 状态卡片**（最小化状态、内容保护不入镜、不可审批）；其余长期 Medium（覆盖层/标注、物理输入接管与停止热键、本地持久化/恢复、打包签名与安装器）。
- **Low**：音频轨、多显示器/窗口范围扩展、高级编码/ABR、跨平台实时、多会话/重连与资源生态扩展。
- **非目标（不做）**：模型训练/推理托管、账号计费/云同步、模型级实时安全监控、私有协议复刻、模型/renderer 自报批准。
- **门禁**：MR-3/MR-2 必须经新协议版本或可协商能力扩展并保留 v0.1 兼容，不修改冻结的 `13` 语义；新能力不得跳过采集授权、`ui` 管道确认、`protectedTargets`、实时模式禁用 global 输入、指示器与像素排除要求；后续实现需另立执行/设计任务并同步测试向量与文档。

## 决策记录

- 2026-12-15：冻结 `12-mvp.md` 的 Windows 单用户/单 runtime/单 session/无重连纵切片为 MVP；不按原阶段 2 全量范围开工，媒体先主屏 WGC+MF H264 固定参数，后续再扩 scope/ABR/覆盖层/输入。
- 2026-12-15：协议 v0.1 按 `13-protocol-v0.1.md` 冻结；`connectionId` 与 `sessionId` 分离，`epoch` 只在 `session.start` 生成，拆分 sessionRevision/observationRevision/geometryRevision，`appendSeq`/`actionSeq` 分离，取消拆请求级/动作级，无实时 tools/call/blob/events/reconnect。
- 2026-12-15：MVP 先不让 PowerShell global 注入与 helper held mirror 双写；实时模式强制剥离 global env 并在 Core 拒绝 global，兼容模式不变。
- 2026-12-15：MVP 采集授权与高危确认走 Electron main 原生对话框 + 认证管道 `ui` 决策通道，不依赖 helper chrome/Windows Hello/helper 面板；采集 grant 与确认挑战只驻留内存。
- 2026-12-15：MVP 不先做 `main.go`/`service` 全量抽包，新增 `runtime serve` 复用 `prewarmedBridge`/`runtime.ps1`；仅给 `runtime.ps1` 加实时路径 skip-post-snapshot 开关，legacy 默认不变。
- 2026-12-15：MVP 存储用内存日志/挑战记录 + stderr 结构化日志；SQLite/checkpoint/resources 延后，不提前引入数据库依赖。
- 2026-12-15：S1/S2 为 M1 前阻断门槛；完成前只可验证控制面/fake 视频，不得宣称真实媒体 MVP 完成。
- 2026-12-17：完成除真实桌面/真实媒体测试外的 MVP 代码与构建接线。Go `runtimecmd` 以 `rtSession` 单状态机承载 `ocu.control` 与 controller pipe 兼容会话；媒体 helper 通过可注入 `rtHelper` 接口管理；`protectedTargets` 内置最小密码管理器进程列表并支持 `%LOCALAPPDATA%\OpenComputerUse\protected-targets.json` 只读追加。真实 WGC/MF 硬件编码、S1 抓包、S2 链路、Electron 真解码与 legacy golden/Node 向量仍待验证，相关计划项保持未勾选。
- 2026-12-17：按要求完成简单真实设备验证（详见 `docs/histories/2026-12/20261217-2345-skydive-real-device-verification.md`）：真实 helper 以 WGC + Media Foundation 软件 H.264（`h264_sw`）输出 17 个样本/2 个关键帧（1920x1200@30，5000 kbps）；真实 `runtime serve` 管道完成两台角色 hello、`observe`、真实 UIA 点击（`status=ok`/`delivery=delivered`）、UI `captureConsent`/`decision allow`、`media.start`→`streaming`、`media.stop`、`session.stop`。验证中发现并修复两个真实缺陷：controller `pipePeer` 指针身份比较导致 observe 报 `no_active_session`；`runtime.ps1` 将子控件 HWND 误当 popup 根导致实时动作 stale_target（新增 `Test-RealtimePopupHandle`，并保留 legacy 记录原有 popup-closed 语义）。硬件 MFT 仍 degraded（`hw_encoder_async_not_supported`）；Electron↔Pion↔`<video>` 端到端解码、S1/S2 完整验收未执行，计划项保持未勾选。
- 2026-12-19：继续推进并实测真实 Electron E2E（详见 `docs/histories/2026-12/20261219-2200-skydive-real-e2e-verification.md`）：Electron 45.7.0 ↔ runtime 1.1.7 ↔ helper 0.1.0 完成管道认证、`ocu.control` initialize/ping、`session.start`、采集授权原生对话框 allow/deny、`media.start`(wgc/h264_sw 1920x1200@30/5000kbps)、`<video>` 真实解码（videoWidth=1920/videoHeight=1200；requestVideoFrameCallback 约 1652→3942，FPS 43–57）、`frame.meta`、`media.stop`（指示窗销毁、helper 退出）、`session.stop`、renderer observe 表单与真实动作点击。修复两个真实缺陷：① 采集指示窗进入 WGC 视频（修复前指示窗区域 141 个红像素、底色均值偏差；`createCaptureIndicatorWindow` 调 `win.setContentProtection(true)` 后红像素 0、均值 22.8 且指示窗仍显示）；② 原生确认框抢焦点导致 `FocusedSummary` 变化被误判为目标身份变化（`validateTargetAgainstObserved` 移除 `FocusedSummary` 校验，新增 `TestRealtimeTargetValidationIgnoresFocusChange`），真实 WPF Button 受保护目标确认 allow 后动作 `st_3...:0 click ok delivered` 并写入点击文件。同步完成 Go/Node 共享向量消费（`realtime-protocol.mjs` + 测试，55/55 pass）、legacy MCP golden 子集（`legacy_mcp_golden_test.go`）、Windows Node 三项基线红项修复；最终 `go build ./...`、`go vet ./...`、`go test ./...`（主包 60.752s）全部 exit 0。未完成并保持未勾选：S1 抓包/候选策略冻结、S2 完整链路、硬件 MFT、原生确认/授权对话框像素排除、慢 UIA/5 分钟稳定性/无落盘快照/性能基线 JSON、CI 交互式 E2E、代表性 `tools/call` golden、`runtime status` 实时摘要；另记录 WinForms 无 InvokePattern 按钮在后台 posted-click 不触发但回报 delivered 的已知边界，真实 WPF/UIA Button 不受影响。
- 2026-12-19：纳入用户新增需求与全量优先级（见 [`docs/design-docs/skydive-realtime/14-requirements-priorities.md`](../../docs/design-docs/skydive-realtime/14-requirements-priorities.md)）：MR-1 最小 Agent 后端（Medium）、MR-2 成本控制/手动采样率与最大 FPS（High）、MR-3 图片优先感知与图像缓冲（Major，必须优先完成框架/协议/安全设计）、MR-4 程序/LLM 状态卡片（Medium）；同时按 Major/High/Medium/Low 为现有需求各域排序。新需求属于后续迭代，不改冻结 v0.1/MVP；MR-3 的协议版本/能力标识、图像编码与缓冲默认值、抢占默认策略、外发告知与受保护窗口图像策略留待 ADR/v0.2 草案评审。已登记提案 ADR-0008（图片优先感知与图像缓冲）与 ADR-0009（成本控制采样/FPS），状态均为 `Proposed — 待设计评审/原型验证`，见 `docs/design-docs/skydive-realtime/adr/README.md`。
- 2026-12-19：专用测试 subagent 新增仓库内参数化真实 E2E 测试包 `scripts/tests/skydive/`（19 个文件：e2e.mjs、CDP/CLI、WPF/WinForms fixture、窗口/对话框/套接字驱动、README；全部 `.mjs` `node --check` 与 `.ps1` parser 通过）。执行 `node scripts\tests\skydive\e2e.mjs --out C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-final2 --endurance-ms 12000` → exit 0：真实 session `ses_018f5287bf8a2f88`、runtime 21144/Electron 18204/helper 35576；采集授权 allow、`media.start` wgc/h264_sw 1920x1200@30/5000、受保护目标确认 allow 后 `click` `ok/delivered` + fixture 点击文件/标题变更；12s rVFC 660 次回调/55fps/max gap 41.7ms/0 gaps>100ms；media.stop→stopped ~25ms、指示窗销毁 ~713ms、helper 退出 ~447ms、session.stop→ended、无媒体落盘、清理干净。**阻塞发现（见 `docs/histories/2026-12/20261219-2350-skydive-real-e2e-test-kit.md`）**：① 原生受保护目标确认对话框被 WGC 捕获入镜（dialog 区两次保持打开采样 avgLuma 206.89/whitePct 79.56 vs 关闭后 33.04/4.83，ΔavgLuma +173.85），S2 对话框像素排除失败，需先评审修改确认交互/采集策略（如暂停输出或受保护模态）并复测；② S1 无配置 ICE servers、仅 host 候选、selected pair loopback，但 localDescription 含 LAN `192.168.3.77` 与 global IPv6 host 候选、Electron network service 绑定通配 UDP，非管理员未抓包，严格隔离未证明；③ 硬件 MFT 仍 degraded。生产代码本轮未改。

- 2026-12-19（S2/指示窗修复与 S1 豁免）：用户决定 S1 不做抓包门槛（RTC 仅本机自回环设计，保留 host 候选证据但不宣称强隔离）。修复真实 S2 对话框入镜：Go `runtimecmd` 在 `ui.confirm` 前暂停 helper 采集、解析后恢复（`captureOpMu` 串行、`videoSuppressed` 丢帧、协议 media 保持 streaming、修复 confirm 流程在持锁下调用 `actionCancelled` 的自死锁），并新增 `rt_confirm_capture_windows_test.go`（stop/resume/stop 防重启）且 runtimecmd 定向测试 1.070s 通过。修复指示窗入镜首帧竞态：Electron `ensureCaptureIndicatorVisible` 在发送 `ui.decision allow` 前加载并展示 content-protected 指示窗；新增内部 IPC `skydive:capture:prepare-indicator` + grant 记录，renderer `startMedia` 在发送 `media.start` 前预载/按已批准 grant 先显示指示；测试工具 `dialog-driver.ps1` 将 `+{TAB}{ENTER}` 分步延时发送。真实 E2E `e2e-s2fix4` 退出 0，`dialogInVideo=false`、`indicatorExcludedFromVideo=true`、动作 `st_1_bc158f4587:0 click ok delivered`、点击文件/标题变化、12s endurance 695 frames/57.91fps/maxGap33.5ms、无媒体文件、清理无残留。待补：grant-reuse+慢 UIA 真实 E2E（测试 subagent 进行中）、5 分钟稳定/性能基线 JSON、干净全量 go test、代表性 tools/call golden、交互式 CI；硬件 MFT 仍 degraded。

- 2026-12-19（5 分钟耐久/慢 UIA/授权复用/性能基线/最终回归）：`node scripts\tests\skydive\e2e.mjs --out ...\e2e-5min --endurance-ms 300000` exit 0；慢 UIA 与授权复用 subagent 场景均 exit 0。详见 `docs/histories/2026-12/20261220-0030-skydive-5min-endurance-and-baseline.md` 与 `20261220-0000-skydive-grant-reuse-slow-uia.md`。5min rVFC 16985 帧/56.62fps/maxGap 91.7ms/0 gaps>100ms/0 gaps>250ms，像素排除 dialogInVideo=false/indicatorExcluded=true、动作 ok/delivered、点击文件/标题更新、`droppedFrames=0`、无媒体落盘、清理无残留；慢 UIA 3.5s 阻塞 197 帧/49.25fps/maxGap 33.4ms；grant-reuse 无二次授权、指示窗首帧前显示且排除；CPU/内存采样完成（helper ≈153.2% 单核、稳态约 504MB WS/884MB private 无单调增长；Electron ≈39.6%；runtime ≈4.5%）；性能基线 JSON 与同机阈值写入 `docs/design-docs/skydive-realtime/baselines/2026-12-19-mvp-windows.json`；干净全量 `go test ./... -count=1 -timeout 240s` exit 0（主包 113.197s）、`go vet`/`go build` exit 0、Node 55/55、`.mjs` check 与 `.ps1` parser 通过。未埋点指标（signal_to_datachannel_ms、首帧延迟、capture→encode→Go receive p50/p95、动作 parse→dispatch）在基线 JSON 中标 null 并记录方法/下一步；硬件 MFT 仍 degraded；负向 GUI/真实夹具 set_value+type_text/Job Object 强杀/legacy tools/call golden/runtime status 摘要/交互式 CI 仍未完成。等待真实模型测试；MR-1~MR-4 未实现。
- 2026-12-20（QPC 延迟埋点与 MVP 收尾）：按用户"跳过稳定性测试吧，我看mvp可以直接收尾了？"决定：补齐 helper `baseQpcUs`、Go `rtRuntimeMetrics`（controller `runtime.state` 暴露、有界直方图）、Electron 指标校验与 test kit renderer timing/QPC 证据；修正 `action parse→dispatch` 边界（扣除确认/采集暂停恢复/预检 UIA 观测，原 8905.8ms 作废，修正为 0.489ms n=1）。真实短场景 `e2e-metrics-smoke2` exit 0：`signal_to_datachannel_ms=672`、首帧 3741.5ms、`capture→encode` p50/p95 13.651/18.124ms、`capture→go receive` p50/p95 13.783/18.325ms、动作 `parse→dispatch` 0.489ms；既有 5min/grant-reuse/slow-UIA/S2 证据保留；5 分钟 QPC 联合重跑按用户决定中止并清理（endpoint/protected config 不存在、无残留进程、预存 pid 44472 未触碰）。基线 JSON、RELIABILITY/QUALITY_SCORE/SECURITY/ARCHITECTURE/index/14-requirements/CICD 与历史 `20261220-0045-skydive-qpc-metrics.md` 同步；QPC 改动后干净全量 `go test ./...`（86.966s）exit 0、`go vet`/`go build` exit 0、Node 55/55、test kit 16 mjs/5 ps1 检查通过、`git diff --check` exit 0。未完成长尾项（硬件 MFT degraded、负向 GUI/WPF set_value/type_text 真实夹具、Job Object 强杀独立验收、legacy tools/call golden、runtime status 实时摘要、交互式 CI、真实模型测试）保留为已知限制；MR-1~MR-4 未实现。