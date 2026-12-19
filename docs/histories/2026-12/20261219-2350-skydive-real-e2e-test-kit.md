# Skydive 实时 MVP：仓库内真实 E2E 测试包与 S1/S2 实测结果

日期：2026-12-19

## 范围

专用测试 subagent 在 `scripts/tests/skydive/` 新增可复用的参数化 Windows 真实 E2E 测试包并执行一次受控真实设备验证。**未修改生产代码、CI 或既有文档**；本轮改动仅为新增测试包与该历史记录/文档状态同步。

## 新增测试包（`scripts/tests/skydive/`，19 个文件）

- `e2e.mjs`：`node scripts\tests\skydive\e2e.mjs --out <证据目录> [--endurance-ms 12000]` 参数化编排 preflight → runtime serve → Electron → WPF fixture → 授权/采集/观察/确认/动作/视频采样/耐力/收尾/证据导出；不默认触碰无关进程（保留既有 npm 安装的 `open-computer-use.exe mcp` pid 44472）。
- CDP CLIs：`status.mjs`、`connect-negotiate.mjs`、`session-start.mjs`、`media-start.mjs`、`observe.mjs`、`click-action.mjs`、`sample-video.mjs`、`rvfc-stats.mjs`、`sdp-evidence.mjs`、`stop-session.mjs`。
- 库：`lib/cdp.mjs`、`lib/args.mjs`。
- Fixtures：`fixtures/wpf-fixture.ps1`（真实 UIA Button 验证路径）、`fixtures/winforms-fixture.ps1`（已知 UIA Pane 限制）。
- Windows helpers：`windows/window-info.ps1`（DPI/物理矩形）、`windows/dialog-driver.ps1`（保持对话框+SAS 发送键）、`windows/sockets.ps1`（UDP/TCP JSON 证据）。
- `README.md`：用法、选项、手工步骤、安全/清理、实测结果与限制。

验证（均在仓库根目录执行）：

- 全部 13 个 `.mjs` 的 `node --check` → `NODE_OK`，`VALIDATION_FAILS=0`（exit 0）。
- 全部 5 个 `.ps1` 的 PowerShell `[System.Management.Automation.Language.Parser]::ParseFile` → `PARSE_OK`（exit 0）。

## 真实 E2E 结果

命令：`node scripts\tests\skydive\e2e.mjs --out C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-final2 --endurance-ms 12000` → **exit 0**。证据（22 文件）保留在 `C:\Users\25563\AppData\Local\Temp\opencode\skydive-test\e2e-final2\`（含 `summary.json`、`video-dialog-samples.json`、`confirm-dialog.json`、`s1-evidence.json`、`s1-sockets.json`、`endurance-rvfc.json`、`media-files-check.json`、`fixture-clicked.txt`、进程日志）。

### 通过的链路

- 进程/会话：runtime pid 21144、Electron pid 18204、helper pid 35576、fixture pid 36300；`session.start` → `ses_018f5287bf8a2f88`、`epoch=1`。
- `initialize` + `ping` OK；controller/ui 命名管道认证通过。
- 采集授权原生框：`+{TAB}{ENTER}` allow（hwnd 2166810、rect 856×356）；`media.start` → `streaming`、`captureBackend=wgc`、`encoder=h264_sw`、requested/actual `1920x1200@30/5000kbps`；`<video>` 真实解码 `videoWidth=1920`、`videoHeight=1200`。
- 观察/动作：`observe` 返回 `snap_1`、3 元素（index 1 为 WPF `ControlType.Button`/`verifyButton`）；`protectedTargets` 命中 powershell + 标题 `OCU Real Verify Fixture`；受保护目标确认原生框（hwnd 2035796、class `#32770`、rect 856×428、标题“受保护目标确认”）allow；动作流结果 `st_1_84a8d5b092:0 click ok delivered`；fixture 写入 `clicked 2026-12-19T22:25:45.3585662+08:00` 且窗口标题变为 `OCU Real Verify Fixture Clicked`。
- 指示窗排除：physical rect `{x:2136,y:1499,w:414,h:94}` → video rect `{x:1602,y:1124,w:311,h:71}`；流式/采样期间 avgRGB `22.79,22.79,22.79`、redPixels 0、slatePct 0，`indicatorExcluded=true`。

### S2 阻塞发现：原生对话框进入 WGC 视频（像素排除失败）

测试包在受保护目标确认框保持打开时对真实 `<video>` 做两次独立采样（`video.currentTime` 约 4.61s 与 6.09s，期间 driver 状态均为 `found`，对话框未关闭）：

- 对话框对应视频区域 `{x:631,y:406,w:642,h:321}`（物理 rect 856×428 × 0.75）：
  - 打开期间：avgLuma **206.89**、brightPct **80.94**、whitePct **79.56**、darkPct 16.37；两次采样一致。
  - 关闭后同区域：avgLuma **33.04**、brightPct 8.38、whitePct 4.83、darkPct 85.45。
  - ΔavgLuma **+173.85**、ΔbrightPct +72.56、ΔwhitePct +74.73。
- 同期非重叠背景区域 avgLuma 约 26.33（打开）vs 26.36（关闭），基本不变。
- 结论：`setContentProtection(true)` 仅保护采集指示窗，**不覆盖 Electron 原生受保护目标确认对话框**；WGC 真实采集把确认框画面送入视频。`dialogInVideo=true`，S2 像素排除失败。计划已明确：需先回写并评审修改 `12-mvp`/ADR-0002 的交互或采集策略（如确认期间暂停/屏蔽视频输出、受保护模态等）并复测，解决前不得进入 M1/M3 验收。

### S1 证据：无外部 ICE 配置但严格隔离未证明

- 配置/候选：renderer `iceServers: []`；候选类型仅 `host`，无 `srflx`/`relay`/`prflx`；selected pair 为 `127.0.0.1:62488 → 127.0.0.1:62494`（`succeeded`/nominated）；runtime UDP 仅绑定 `127.0.0.1:62494`；无外部 TCP 远端连接。
- 缺口：
  - Chromium `localDescription` 仍通告非 loopback host 候选：LAN `192.168.3.77:62488/62490` 与 global IPv6 `240e:47f:...:62489/62491`（4 条）。
  - Electron network service 子进程（pid 35332）绑定通配 UDP `0.0.0.0:62488` 与 `[::]:62489`。
  - 本次非管理员（`isAdmin=false`），未执行 `pktmon`/抓包；结论依赖 SDP 与套接字枚举，因此“无外部地址/流量”严格隔离尚未证明；后续需 mDNS/host 候选抑制或更严格绑定策略并抓包验收。

### 耐力与收尾

- 12s rVFC（`endurance-rvfc.json`）：660 次回调、55.0 fps、max gap 41.7ms、p99 33.3ms、0 gaps >100ms、mediaTimeAdvance 11.997s、保持 `streaming`、video 1920×1200。
- `media.stop` → `stopped` ~25ms；指示窗销毁 ~713ms；helper 退出 ~447ms；`session.stop` → `ended`（revision 13）。
- 仓库与证据目录均无新增媒体文件（图片/视频/音频扩展）；Electron/fixture/runtime 均退出；endpoint 与 `protected-targets.json` 不存在；无残留 helper/electron/runtime 进程；CDP 端口已关闭。唯一留下的 `open-computer-use.exe mcp`（pid 44472，npm 安装路径）为测试前既有无关进程，未触碰。
- 其他限制：像素采样来自解码后 `<video>`（canvas 内存，不落盘）而非 raw WGC；S2 采样覆盖对话框保持期间约 1.5s 的两帧；中文标题在部分 PowerShell JSON 证据中可能乱码，ASCII 字段（hwnd/rect/class/state）为权威。

## 结论与下一步

- 生产代码无变更；测试包可重复运行，但尚未接入 CI 交互式 runner。
- 必须先处理两个阻塞：① 原生确认框入镜（S2）交互/采集策略修订与复测；② S1 候选/绑定隔离与抓包证据。
- 之后继续慢 UIA 连续性、5 分钟稳定性、性能基线 JSON 与 CI 自动化；上述结果未改变当前 MVP 未达到完整验收的结论。
