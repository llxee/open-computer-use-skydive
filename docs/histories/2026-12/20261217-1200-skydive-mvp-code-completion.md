# Skydive 实时 MVP 代码收尾（除真实桌面/真实媒体验收）

日期：2026-12-17

## 范围与实现

在保持既有 `mcp`/`call`/`snapshot`/`doctor`/JS REPL 路径不变的前提下，完成 Skydive Windows 实时 MVP 的代码与构建接线：

- **`internal/rtcore`**：Unicode NFC/严格 JSON、canonical JSON、`actionDigest` HMAC、命令摘要辅助、动作 schema 与 NDJSON 行缓冲；共享向量落于 `testdata/realtime/`。
- **`internal/helperipc`**：native helper 双命名管道客户端（CreateProcess + Job Object、token、hello/seq 帧、控制/媒体读取、错误映射）；`go test ./internal/helperipc/...` 通过（真实 helper 尚未联调）。
- **`internal/realtimewebrtc`**：真实 Annex-B H.264 `H264Track`（90kHz 时间戳、分片、marker、PLI/FIR→`OnKeyframeRequested`）与 `WriteVideoSample`；候选过滤仍为临时 loopback-only（待 S1 冻结）。
- **`internal/runtimecmd`**：v0.1 实时状态机
  - 数据面：controller/ui 管道与 `ocu.control` 共用帧解析/错误形状；`initialize` profile 协商、方法×状态矩阵、`session.start/state/stop` 与 `commandId` 幂等/tombstone/冲突/in-flight；`runtime.state`；`ui.decision` 仅 ui 角色。
  - 媒体：`media.start/stop/state`、闭合 scope 校验（拒绝授权字段）、无 grant 时 60s `ui.captureConsent` 原生授权流程、内存 `CaptureGrant`、helper 启动/CaptureStart/停止/中断降级、`notifications/frame.meta`、PLI→`media.feedback(requestKeyframe)`。
  - 观察与动作：`observe`（`snap_<seq>`、observationRevision/geometryRevision、最新快照失效）、单 open stream NDJSON 流（appendSeq 幂等/冲突/缺口/背压锁存、actionSeq/actionId、global 输入拒绝与 schema 错误停流、finish 幂等/半行拒绝、cancel/pause/stop/turn-ended 取消语义）、单调度器目标新鲜度/身份/几何复核、受保护目标顺序确认挑战（`consentId`/nonce TTL 60s、一次性消费、canonical HMAC digest、执行前重校验、`safety/consent_*` 结果并暂停 `consent_denied`）、`wait` 本地屏障。
  - 安全：实时 PS 子进程剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`；文本/值不回显到 summary/error；内置最小密码管理器 `protectedTargets` + 本地只读配置 + Shift+Delete 确认。
  - 能力与 CLI：`runtimeCapabilities` 基于 helper 握手/运行时探测/UI 连接/PS 可用性构建；`status.go` 使用同一事实；新增 `runtime start` 别名与 `ocu capabilities --json`。
- **`runtime.ps1`**：新增 `realtime_observe`/`realtime_action` 分支、`skip_post_snapshot`、内部 `windowClass`（不进入 observe 响应）；PowerShell parser `PARSE_OK`；legacy 默认路径未改。
- **`apps/OpenComputerUseNativeWindows/`**：C++20/WinRT/CMake helper（WGC 主屏 → D3D11 → MF H.264，control/media 管道，Job Object）。审计修复 3 个真实缺陷：
  1. `win_util.cpp` `PrimaryMonitor()` 回调返回 `FALSE` 导致始终 `nullptr`；
  2. `control_server.cpp/.h` 序号分配与媒体线程 `capture.interrupted` 竞争产生乱序，新增 `controlWriteMutex_` 并改为致命帧错误关闭管道；`capture.start` 补 `droppedFrames:0`；
  3. `mf_encoder.cpp` `MFT_MESSAGE_SET_D3D_MANAGER` 错传 `resetToken`；
  4. 修正构建脚本 PowerShell `$matches` 自动变量冲突并忽略 `build/`。
- **`clients/electron/`**：main 持 endpoint/token 与 controller/ui 双 hello、64KiB 行帧、原生模态 `ui.captureConsent`/`ui.confirm` + `ui.decision`、无边框 alwaysOnTop 指示窗；preload 白名单；renderer 真实 WebRTC/DataChannel/`<video>` 与全量控制方法、NDJSON 流、无条件批准按钮。`node --check` 全部通过。
- **构建/CI**：`scripts/build-open-computer-use-windows.sh` 在 Windows 调用 helper 构建并校验 `--version`；`scripts/npm/build-packages.mjs` 在 Windows 打包时校验 helper 存在；`.github/workflows/windows-observation.yml` 增加 paths、`go vet` 与 native helper 构建/版本检查。

## 验证证据

- Go（`apps/OpenComputerUseWindows`，go1.26.1）：
  - `go build ./...` → exit 0
  - `go vet ./...` → exit 0
  - `go test ./internal/runtimecmd -run TestRealtime -count=1` → pass（新增单元测试：初始化/未协商拒绝/tools 拒绝、session.start 幂等与状态、observe 版本与快照过期、流语义、global/schema 停流、背压锁存、control.pause 取消 wait、媒体授权/停止/复用 grant/capture_lost、无 UI/非法 scope/授权字段拒绝、protectedTargets 一次性批准与拒绝暂停、session.stop tombstone、命令摘要）
  - `go test ./... -count=1 -timeout 240s`（最终状态，单独运行）→ 全部 `ok`：主包 104.365s、`helperipc` 0.565s、`rtcore` 0.067s、`runtimecmd` 0.138s（`realtimewebrtc` 无 Go 测试文件）。此前与并行构建重叠的一次主包测试出现既有窗口集成用例 `TestRealSecondaryAndNestedModalWindows` 超时；清空并发后复跑通过，未改动该既有用例。
  - `GOOS=linux GOARCH=amd64 go build ./internal/runtimecmd` → exit 0（跨平台编译兜底）。
  - `gofmt -l internal/runtimecmd internal/rtcore internal/helperipc internal/realtimewebrtc main.go` → 无输出；`git diff --check` → 无空白错误。
  - `ocu-check.exe capabilities --json` 与 `runtime status` 输出真实能力/limitations（临时目录无 helper 时如实 `helper_missing`）。
- Native helper：
  - `cmake --build apps\OpenComputerUseNativeWindows\build\amd64 --config Release --target ocu-native-helper ocu-native-helper-tests --parallel` → exit 0
  - `ocu-native-helper-tests.exe` → exit 0（`synthetic tests passed (86 checks)`）
  - `ocu-native-helper.exe --version` → exit 0（`ocu-native-helper 0.1.0`）
  - 构建脚本输出 SHA256 且 `--version` exit 0
- Electron：`node --check` 对 `src/main.js`、`src/preload.cjs`、`src/renderer/renderer.js`、`src/indicator/indicator.js` 均 exit 0；`npm ls` 仅 `electron@45.7.0`。
- PowerShell：`runtime.ps1` parser → `PARSE_OK`。

## 未验证/已知缺口

> 注：同日晚后续执行了一次简单真实设备验证并修复 2 个真实缺陷，详见 [`20261217-2345-skydive-real-device-verification.md`](20261217-2345-skydive-real-device-verification.md)。随后 2026-12-19 继续完成真实 Electron E2E（`<video>` 真解码、采集授权 allow/deny、受保护目标确认 allow、指示窗像素排除）与 Go/Node 共享向量、legacy golden 子集、Windows Node 基线 55/55，并修复指示窗入镜与 `FocusedSummary` 误判两个真实缺陷，详见 [`20261219-2200-skydive-real-e2e-verification.md`](20261219-2200-skydive-real-e2e-verification.md)。以下仍成立的缺口（S1/S2、硬件 MFT、原生对话框像素排除、5 分钟稳定性/性能基线等）仍未验证。

- **未执行真实桌面/真实媒体测试**：WGC 真采集、真实 Media Foundation H.264 硬件编码（硬件 MFT 异步枚举当前有意跳过，`status=degraded`、`reason=hw_encoder_async_not_supported`；软件编码可用但未做真实出帧验收）、真实 helper↔runtime↔Pion↔Electron `<video>` 解码、S1 抓包与候选策略冻结、S2 helper 链路、慢 UIA 期间视频连续性、确认框/指示是否入帧（像素排除）均未实测；不宣称 MVP 完整验收。
- Go 与原生 helper 的真实管道/解码集成未运行（仅契约审计、临时命名管道 harness 与 C++ synthetic tests；`capture.interrupted` 运行时触发未验证）。
- `runtimecmd` 单元测试使用 fake PSEngine/fake UI/fake helper，不替代真实 WPF/UIA 动作、真实 Electron 原生模态对话框与真实管道 E2E。
- 旧 M0 缺口仍在：未解除协商 profile 的旧 `initialize`/`tools/list`/`tools/call` 逐字段 golden diff 未完成；Node 侧共享协议向量消费未完成；Node 基线白名单仍有 `ocu-config`（2）、`cli`（3）、`repl`（1）红项。
- 实时解析层对 `actions.append.delta` 中孤立的 `\uD800` 代理转义在帧解析阶段即按严格 JSON 帧处理（`protocol/invalid_frame`），`action/invalid_utf8` 仅在直接处理/行缓冲路径覆盖；若需严格区分需后续调整传输层与 delta 校验边界。
- `runtime status` CLI 仍只探测进程/端点（`runtime.state` 有运行时摘要但 CLI 未通过管道拉取），该 M0 缺口保留。
