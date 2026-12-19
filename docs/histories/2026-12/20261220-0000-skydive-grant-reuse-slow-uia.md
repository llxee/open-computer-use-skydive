# Skydive 采集授权复用与慢 UIA 视频连续性真实 E2E

日期：2026-12-19（夜间验证，记录于 2026-12-20）

## 范围与产出

测试 subagent 仅修改 `scripts/tests/skydive/**` 与临时证据目录，未改动生产代码、文档或 CI；在工作树内新增/更新：

- 新增 `scripts/tests/skydive/grant-reuse.mjs`、`slow-uia.mjs`、`lib/harness.mjs`；
- `fixtures/wpf-fixture.ps1` 新增 `-ClickDelayMs`（点击处理器内延迟后写文件/改标题，模拟慢 UIA 阻塞）；
- `windows/dialog-driver.ps1` 加固前台获取（`AttachThreadInput`/`BringWindowToTop`/`SetForegroundWindow`，确保对话框真正持有前台再发送按键，并保留 token 间 160ms 延迟），修复按键被主窗口抢占导致默认“拒绝”的偶发问题；
- 更新 `scripts/tests/skydive/README.md` 新场景、选项、证据与清理说明。

## 命令与结果

- `node scripts\tests\skydive\grant-reuse.mjs --out C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\grant-reuse-final` → **exit 0**，`passed=true`。
- `node scripts\tests\skydive\slow-uia.mjs --out C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\slow-uia-final` → **exit 0**，`passed=true`。
- 回归：`node scripts\tests\skydive\e2e.mjs --out ...\skydive-test\e2e-regression --skip-endurance` → exit 0（`dialogInVideo=false`，delta avgLuma -0.01，`indicatorExcludedFromVideo=true`，动作 `ok/delivered`，清理通过）。
- 校验：`node --check` 全部 16 个 `.mjs` 0 失败；PowerShell parser 全部 5 个 `.ps1` `PARSE_OK`；`git diff --check` exit 0。
- 收尾后 endpoint/protected-targets 不存在，无新增 runtime/Electron/fixture/helper 残留；未触碰既有无关 npm `open-computer-use.exe mcp` 进程（pid 44472）。

## 采集授权复用（`grant-reuse-final`）

证据文件：`grant-reuse-evidence.json`、`grant-baseline.json`、`grant-restart-shortly.json`、`grant-restart-settled.json`、`restart-dialog-watch.json`、`consent-1-state.json`（均在 `C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\grant-reuse-final\`）。

- 会话 `ses_ea5b9eab0adfeb51`（`epoch=1`），首次采集 streaming `wgc`/`h264_sw` 1920x1200@30/5000kbps。
- 首次指示窗区域基线（视频 rect `1602,1124,311x71`）：`avgLuma=22.01`、`redPixels=0`、`slatePct=0.12`，`excluded=true`（control luma 16.89）。
- `media.stop` 后：state=`stopped`；指示窗销毁 1024ms；helper 退出 666ms；session 仍保留（`attached`，media=`stopped`）；旧 helper pid 29516，重启后新 pid 4288。
- 经 `#media-start` 重新调用 `startMedia()`/`prepareCaptureIndicator`：点击后 **56ms** 即出现指示窗 CDP target；2007ms 检测到 streaming；对话框监视 `phase=not_found` exit 2、`dialogSeen=false`（没有第二次授权对话框）；指示窗重新出现。
- 重启后对解码视频指示窗区域采样：较早（3728ms）`avgLuma=22.02`、`redPixels=0`、`slatePct=0.14`，`excluded=true`（control 16.89）；稳态（6747ms）`avgLuma=22.02`、`redPixels=0`、`slatePct=0.16`，`excluded=true`（control 16.88）；同一会话 media 保持 `streaming`。
- 清理：指示窗销毁 1340ms、helper 退出 803ms、`session.stop`→`ended`、cleanup 全通过。

## 慢 UIA 期间视频连续性（`slow-uia-final`）

证据文件：`slow-uia-evidence.json`、`slow-uia-rvfc.json`、`fixture-clicked.txt`、`consent-state.json`（均在 `C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\slow-uia-final\`）。

- 参数：`clickDelayMs=3500`、`rvfcMs=4000`；动作 `st_1_45da59c96a:0` → `ok/delivered`。
- 阻塞中采样（1208ms）：media `streaming`、session execution `running`、动作行 accepted、点击文件尚未出现、视频 `currentTime=8.29s`。
- 4000.3ms 阻塞期间 rVFC：**197 帧、49.25 fps、最大帧间隔 33.4ms**，p95 25.1ms、p99 33.3ms，`>100ms` 间隔 0，mediaTime 推进 3.991s，分辨率 1920x1200。
- 动作结果在提交后 5601ms 观测到；点击文件在提交后 8949ms 写入（`clicked 2026-12-19T23:20:32.3696406+08:00`），fixture 标题变为 `OCU Slow UIA Fixture Clicked`；解除阻塞后 media 仍 `streaming`。
- 清理：指示窗销毁 1372ms、helper 退出 827ms、`session.stop`→`ended`、cleanup 全通过。

## 结论与遗留

- 两个真实场景均未发现新生产缺陷：授权复用不重复弹授权框、指示窗在采集恢复前已显示并被排除；慢 UIA 3.5s 阻塞期间视频持续以 49 fps 出帧且动作正确交付。
- 观察项：慢 UIA 运行中动作结果延迟约 4.6–5.6s；测试记录了 `midSample`、`actionResultElapsedMs`、`clickedFileElapsedMs`，但未把延迟拆分归因到 runtime 派发与 fixture 3.5s 事件处理。
- 待完成：5 分钟连续播放/性能基线 JSON（进行中）、最终全量 Go/Node 回归；S1 已按用户决定豁免（RTC 本机 loopback 设计，不宣称强隔离），硬件 H.264 MFT 仍 `degraded`；WinForms UIA Pane 既有注记不变。
