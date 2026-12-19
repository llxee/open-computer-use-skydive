# Skydive QPC 延迟指标埋点与 MVP 收尾

日期：2026-12-19（记录于 2026-12-20）

## 背景与用户决定

- 前序 5 分钟耐久与性能基线已完成（`docs/histories/2026-12/20261220-0030-skydive-5min-endurance-and-baseline.md`），但基线中 QPC 级 `signal_to_datachannel_ms`、首帧延迟、`capture→encode→Go receive` p50/p95、动作 `parse→dispatch` 尚未埋点，标为 `null`。
- 用户要求："跳过稳定性测试吧，我看mvp可以直接收尾了？"
  - 本轮补齐 QPC/渲染端延迟埋点并完成短场景真实 E2E 验证与最终回归；
  - 按用户决定不再重跑 5 分钟稳定性/QPC 联合基线（进行中的 `e2e-5min-metrics` 已中止并清理，未作为证据）；既有 5 分钟耐久/CPU/内存基线仍有效，但 QPC 指标来自短场景（6 秒 endurance）运行，不能宣称为 5 分钟 QPC 基线。
  - 其余未闭环长尾项保留为明确的已知限制/后续里程碑，不宣称 `12-mvp.md` §7.1 全部通过。

## 代码改动

- **Helper C++**（`apps/OpenComputerUseNativeWindows/`）
  - `src/media/media_session.h/.cpp`：`StartResult` 新增 `baseQpcUs`；`Impl` 保存 capture 线程启动时的 QPC base。
  - `src/ipc/control_server.h/.cpp`：helper 内部 `capture.start` 响应新增 `baseQpcUs`（不进入冻结的 `ocu.control`，仅用于 runtime 与 helper 的同一 QPC 时钟对齐）。
  - 重建命令：`pwsh -NoProfile -ExecutionPolicy Bypass -File scripts\build-open-computer-use-native-windows.ps1 -Arch amd64`（exit 0）；`ocu-native-helper-tests.exe` 86 checks 通过；helper 版本保持 `0.1.0`，新 SHA256：`B0DCA3D215D989115ECC83B46989729195C57C6EF51D3C67C216D69EF2D7485D`。
- **Go runtime**（`apps/OpenComputerUseWindows/internal/runtimecmd/`）
  - 新增 `rt_metrics_windows.go`：Windows QPC 绝对微秒时钟、有界延迟直方图（上限 65536 样本，超出后近似采样并标记 `approximate`）、`rtRuntimeMetrics`。
  - `rt_media_windows.go`：`onHelperSample` 入口取 QPC 接收时间；被确认暂停抑制的帧计入 `framesSuppressed`；正常帧记录 `captureToEncode`、`encodeToGoReceive`、`captureToGoReceive`；`media.start` / 确认后恢复采集记录新的 helper `baseQpcUs`。
  - `rt_actions_windows.go`：动作完整行到达后记录 `arrivedQpcUs`；`parseToDispatch` 在调用后端前记录，并扣除受保护目标确认（含采集暂停/恢复、确认后复验）与派发前 UIA 观测时间；这是按 `10-delivery-testing-roadmap.md` 的双轨口径，避免把约 8.9 秒的确认/观察等待误报为解析派发延迟。
  - `protocol_server.go`：内部 controller 管道 `runtime.state` 的 session 摘要增加 `metrics`；冻结 `ocu.control` 协议不变。
  - 新增 `rt_metrics_windows_test.go`（QPC 单调、样本延迟、动作扣除等待与下界钳制、直方图有界分位）。
- **Electron main**（`clients/electron/src/main.js`）：`validateRuntimeStateResult` 校验并透传可选 `session.metrics`（QPC 延迟统计数值边界检查）；畸形指标返回空。
- **测试套件**（`scripts/tests/skydive/`）
  - `lib/cdp.mjs`：Renderer `performance.now()` 记录 `#start-negotiation` 点击到 DataChannel open、`#media-start` 点击到首个 rVFC 解码帧；新增 `getStatusSnapshot` 读取 `runtimeState.session.metrics`。
  - `e2e.mjs`：evidence/checks 记录 `signalToDatachannelMs`、`firstFrameLatencyMs`、`runtime-metrics.json` 与 QPC 样本数。
  - `lib/harness.mjs`：grant-reuse/slow-uia 复用定时点击、首帧计时与 runtime metrics 捕获。
- 重建 runtime：`go build -trimpath -ldflags "-s -w -X main.version=1.1.7" -o ..\..\dist\windows\amd64\open-computer-use.exe .`（exit 0）。

## 短场景真实 E2E 证据

命令：`node scripts\tests\skydive\e2e.mjs --out C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-metrics-smoke2 --endurance-ms 6000 --hold-ms 3000` → **exit 0**

- 既有链路全部通过：wgc/h264_sw 1920x1200@30/5000kbps、采集授权 allow、受保护目标确认 allow、动作 `click ok/delivered`、点击文件与标题更新、`dialogInVideo=false`（delta avgLuma 0）、`indicatorExcluded=true`（red 0/slate 0/avgRGB 22.81）、6s rVFC 335 帧/55.82fps/maxGap 33.5ms、无媒体落盘、清理无残留（预存无关 npm `mcp` pid 44472 未触碰）。
- 延迟指标（`e2e-metrics-smoke2\runtime-metrics.json` 与 `summary.json`）：
  - `signal_to_datachannel_ms=672`（renderer 点击→DataChannel open；另一短/中止运行测得 757.9ms；首次冷启动冒烟为 1548ms，存在冷启动方差）。
  - `first_frame_latency_ms=3741.5`（点击 `media.start`→首个 rVFC 解码帧，含约 400ms 授权 hold、指示窗准备与 helper 启动；另一运行 3534ms）。
  - `captureToEncode`: count 1358, p50 13.651ms, p95 18.124ms, p99 23.837ms, max 33.608ms。
  - `encodeToGoReceive`: count 1358, p50 0.124ms, p95 0.268ms, max 0.872ms。
  - `captureToGoReceive`: count 1358, p50 13.783ms, p95 18.325ms, p99 24.004ms, max 33.919ms（满足目标 p50 ≤30ms / p95 ≤80ms）。
  - `actionParseToDispatch`: count 1, p50/p95 0.489ms（满足目标 p95 ≤10ms；仅 1 个样本，短场景证据；已扣除确认/采集暂停恢复/派发前 UIA 观测）。
  - 初始未扣除等待的冒烟测得 `parseToDispatch=8905.8ms`，确认/预检观测主导；随后修正边界并复测得到 0.489ms，原值不作为基线。
- 观察项：请求 30fps，但 6 秒短运行期间 runtime 收到 1358 帧（约 50fps 量级，与之前 5 分钟 rVFC 56.62fps 一致）；helper 按 WGC 到达编码而未强制 30fps。该项记录为现有行为/后续成本控制（MR-2）输入，本轮未修改。

## 跳过稳定性重跑与清理

- 按用户决定中止进行中的 `e2e-5min-metrics`（刚开始 300s rVFC 阶段），未产生可用 summary；已终止本次测试的 node/runtime/electron/helper/fixture 进程，删除临时 `endpoint.json` 与 `protected-targets.json`，确认无残留相关进程，预存 npm `mcp` pid 44472 保持运行。
- 旧的 `C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-5min` 与 `perf-5min-samples.jsonl` 仍为有效 5 分钟耐久/CPU/内存证据；QPC 指标基线值来自 `e2e-metrics-smoke2`。

## 最终回归（本轮 QPC 改动后）

- `go test ./... -count=1 -timeout 240s`（`apps/OpenComputerUseWindows`）→ **exit 0**（主包 86.966s，internal 全部通过）
- `go vet ./...`、`go build ./...` → exit 0
- `node --test scripts/node-repl/*.test.mjs` → **55 pass / 0 fail**
- `scripts/tests/skydive`：16 个 `.mjs` `node --check` 全通过；5 个 `.ps1` parser 全通过
- `git diff --check` → exit 0（仅 CRLF 提示）

## MVP 收尾结论与已知限制

- 真实链路主路径、S2 像素排除、授权复用、慢 UIA、5 分钟耐久/CPU 内存、QPC 延迟短场景指标与性能基线 JSON 已落地；按用户决定 MVP 直接收尾并等待真实模型测试。
- 以下不宣称已完成，列为已知限制/后续里程碑：
  - 硬件 H.264 MFT 仍 `degraded`（`hw_encoder_async_not_supported`），当前软件 H.264；
  - QPC 指标仅短场景（6s）与单次动作样本，未重跑 5 分钟 QPC 联合基线；
  - 受保护目标拒绝/超时/关闭/`consent_stale` 与 `set_value`/`type_text` 真实 GUI 夹具 E2E 部分仅 Go 单测覆盖；
  - Job Object 强杀独立验收、legacy 代表性 `tools/call` golden、`runtime status` 实时摘要、交互式 CI 未完成；
  - 真实 E2E 为本地脚本，未接入 CI；MR-1~MR-4 新需求仍未实现（仅优先级与 Proposed ADR）。
