# Skydive 5 分钟连续稳定性、遗留场景与性能基线

日期：2026-12-19（夜间验证，记录于 2026-12-20）

## 范围

本轮完成真实 Electron 45.7.0 ↔ runtime 1.1.7 ↔ helper 0.1.0 的 5 分钟连续 `requestVideoFrameCallback` 耐久测试、CPU/内存采样与性能基线 JSON；同时收尾此前测试 subagent 已完成的采集授权复用与慢 UIA 场景。生产代码在本轮 5 分钟测试前未再改动（沿用 S2 修复后的 `dist/windows/amd64/open-computer-use.exe` 与 `ocu-native-helper.exe`）。

## 5 分钟耐久与性能基线

- 命令（后台任务）：`node scripts\tests\skydive\e2e.mjs --out C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-5min --endurance-ms 300000`
- 结果：**exit 0**；`summary.json` 所有 checks 为 true；运行区间 `2026-12-19T15:24:06Z`–`15:30:09Z`（300003.3ms 采样）。
- 环境：Windows 11 Home Insider Preview 10.0.26320；i9-13900HX（24 核/32 逻辑核）；RTX 4080 Laptop GPU；主屏 2560×1600；采集 1920×1200@30/5000kbps，`wgc`/`h264_sw`（硬件 MFT 仍 degraded）。
- rVFC：**16985 帧、56.62 fps、maxGap 91.7ms**；mean 17.66ms / p50 16.9ms / p95 25.1ms / p99 33.3ms；`>100ms` 间隔 0；mediaTime 推进 299.992s、currentTime 推进 300.013s；结束时 media/session 仍 `streaming`，`droppedFrames=0`。rVFC 统计的是呈现回调（可能重复同一帧），标称采集/编码为 30 fps。
- 像素排除与动作：`dialogAppearedInVideo=false`（dialog 区 delta avgLuma 0/bright 0/white 0）、`indicatorExcludedFromVideo=true`（redPixels 0、slatePct 0、avgRGB 22.79）；动作 `st_1_c1599789c0:0 click ok delivered`，点击文件写入且 fixture 标题更新为 `OCU Real Verify Fixture Clicked`。
- CPU/内存（捕获窗口 328.554s，百分比相对单逻辑核；PowerShell/Win32_Process 约 2.7s 采样）：
  - helper：`503.3 CPU s / 328.6s ≈ 153.2%` 单核；最大 WS 507.4MB、最大 private 887.9MB；稳态约 504.3MB WS / 884.5MB private，5 分钟内平稳无单调增长；确认期间暂停采集时内存降至约 49MB WS / 79MB private，恢复采集后回到稳态（一次性捕获分配，不是持续泄漏）。
  - Electron 5 个长生命周期进程合计：`130.09 CPU s ≈ 39.6%` 单核；WS 合计最大 713MB、private 合计最大 525.1MB。
  - runtime：`14.83 CPU s ≈ 4.5%` 单核；WS 最大 28.3MB、private 最大 59.9MB。
  - 合计跟踪 CPU ≈ 197.3% 单核（该机共 32 逻辑核）。
- 生命周期与清理：`media.stop → stopped` 48ms；指示窗销毁 1110ms；helper 退出 651ms；`session.stop → ended`；repo/outDir 无新增媒体文件；endpoint/protected-targets 已清理；无新增残留进程（仅保留既有无关 npm `open-computer-use.exe mcp` pid 44472）。
- 基线 JSON（脱敏，含方法与局限）：[`docs/design-docs/skydive-realtime/baselines/2026-12-19-mvp-windows.json`](../../design-docs/skydive-realtime/baselines/2026-12-19-mvp-windows.json)。本地原始 JSONL 位于 `C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\perf-5min-samples.jsonl`。

### 基线缺口（诚实标注为 unavailable）

- `signal_to_datachannel_ms`：本轮 runner 未记录 pipe offer/answer 开始到 `ocu.control` DataChannel open 的 QPC/单调时钟时间（`run.log` 只有含轮询的墙钟里程碑，不能当该指标）。
- 首帧延迟：未记录 `media.start` 请求到首个解码 rVFC 帧的时间戳。
- `capture→encode→Go receive` p50/p95：helper 帧头已有 `CaptureStartUs/EncodeDoneUs`，但 runtime 未聚合/暴露直方图，且 helper QPC 基准未与 runtime 接收时间同步，本轮无法安全推断。
- 动作 `parse→dispatch`：流解析到执行器派发没有计时；slow-UIA 的端到端耗时包含 fixture 的 3.5s sleep，不能替代该指标。

这些字段在基线 JSON 中保留为 `null` 并记录采集方法与下一步；未把它们伪造成已有数值。首次完整 QPC 基线需在 `internal/runtimecmd` 增加内部直方图/diagnostics 导出后重跑 5 分钟。

## 已并入的慢 UIA 与授权复用结果

- 慢 UIA（`slow-uia-final`，exit 0）：`clickDelayMs=3500`、rVFC 4000.3ms → 197 帧/49.25fps/maxGap 33.4ms/0 gaps>100ms；动作 `ok/delivered`、点击文件与标题更新；详见 `20261220-0000-skydive-grant-reuse-slow-uia.md`。
- 采集授权复用（`grant-reuse-final`，exit 0）：`media.stop` 后 session 保留；第二次 `media.start` 无第二次授权对话框，指示窗在流开始前预显示且在 shortly/settled 采样均被像素排除；helper 重启，清理通过；详见同一历史。
- 慢 UIA 端到端动作结果 5601ms / 文件写入 8949ms（含 fixture 3.5s sleep），作为辅助观察写入基线 JSON。

## 最终回归与校验（本轮）

- `go test ./... -count=1 -timeout 240s`（`apps/OpenComputerUseWindows`）：**exit 0**，主包 113.197s，`internal/rtcore`/`helperipc`/`runtimecmd` 全通过；此前偶发的 `TestRealSecondaryAndNestedModalWindows` 本次在同一次全量运行中通过。
- `go vet ./...`：exit 0；`go build ./...`：exit 0；新代码 `gofmt -l` 无内部/实时新增文件；仅既有根目录旧文件未格式化（未改动无关文件）。
- `node --test scripts/node-repl/*.test.mjs`：55 pass / 0 fail（exit 0）。
- `scripts/tests/skydive`：全部 `.mjs` `node --check` 通过；全部 `.ps1` PowerShell parser 通过；`git diff --check` 通过（仅既有 CRLF 警告）。
- 未触碰既有无关 npm `open-computer-use.exe mcp` 进程。

## 结论与仍未闭环项

- 用户豁免 S1（RTC 仅本机 loopback 设计，保留 host 候选/通配绑定证据，不宣称强隔离）。
- 5 分钟真实链路、慢 UIA、授权复用、S2 对话框/指示窗像素排除、无媒体落盘与清理、长跑内存稳定性均已实测通过；性能基线 JSON 已落地（部分 QPC 字段待埋点后补测）。
- 仍未闭环：硬件 H.264 MFT（如实 `degraded`/`hw_encoder_async_not_supported`，当前走软件 `h264_sw`）；QPC 级 `signal_to_datachannel_ms`/首帧/`capture→encode→Go receive`/动作 `parse→dispatch` 埋点；受保护目标拒绝/关闭/超时/`consent_stale` 真实 GUI E2E；WPF fixture 的代表性 `set_value`/`type_text` 真实 E2E；Job Object 强杀 runtime/helper 的独立生命周期验收；legacy 代表性 `tools/call` golden；`runtime status` 实时摘要；真实桌面 E2E 尚未接入交互式 CI。
- 等待真实模型测试；MR-1~MR-4 新需求仍停留在需求/优先级/Proposed ADR，未实现。
