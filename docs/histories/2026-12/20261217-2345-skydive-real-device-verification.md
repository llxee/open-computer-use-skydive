# Skydive 实时 MVP 简单真实设备验证

日期：2026-12-17

## 目的与范围

按用户要求做一次**简单真实设备验证**（非完整 MVP 验收）：在真实 Windows 交互桌面上验证 native helper 的真实 WGC + Media Foundation H.264 软件采集出帧，以及真实 `runtime serve` 命名管道下的 controller/ui hello、`observe`、动作流真实 UIA 点击、采集授权流程与 `media.start/stop`、`session.stop`。验证只操作测试自建的 WinForms fixture，不写入仓库持久测试依赖，验证后删除临时测试/客户端文件。

## 环境与构建

- Go 1.26.1（`C:\Users\25563\AppData\Local\Temp\opencode\go1261\go\bin`，`GOTOOLCHAIN=local`）。
- runtime 重建：`go build -trimpath -ldflags "-s -w -X main.version=1.1.7" -o ..\..\dist\windows\amd64\open-computer-use.exe .` → exit 0；`--version` 输出 `1.1.7`。
- 发现 `dist/windows/amd64/ocu-native-helper.exe` 是旧构建（首次真实采集失败 `primary_monitor_unavailable`）；用修复后的 `apps/OpenComputerUseNativeWindows/build/amd64/Release/ocu-native-helper.exe` 覆盖（SHA256 `3C837E2562D2EB0048B0ADB6065811C476A79865D9862EC525931F223CD7E9C9`，`--version` 输出 `ocu-native-helper 0.1.0`）。

## 验证 1：真实 helper 媒体采集（通过）

临时 opt-in Go 测试（已删除）通过环境变量 `OCU_REAL_HELPER` 调用真实 helper：

`go test ./internal/helperipc -run TestRealHelperCapture -v -count=1 -timeout 60s` → exit 0，PASS（1.758s）。

证据：

- helper `hello`：pid 19872，version `0.1.0`。
- `capabilities.get`：primaryMonitor `status=degraded`、`reason=hw_encoder_async_not_supported`、`encoders=["h264_sw"]`、`captureBackends=["wgc"]`、`params={fpsMax:30,maxLongEdge:1920,bitrateKbpsMin:4000,bitrateKbpsMax:6000,gopSeconds:2,bFrames:false}`。
- `capture.start` 返回 `state=streaming`、`scope=primaryMonitor`、`captureBackend=wgc`、`encoder=h264_sw`、requested/actual `{width:1920,height:1200,fps:30,bitrateKbps:5000}`、`droppedFrames:0`。
- 媒体管道收到 17 个样本、2 个关键帧、共 473675 字节，帧序号连续无错误；NAL 统计 `{nal_1:15, nal_5:2, nal_6:2, nal_7:2, nal_8:2, nal_9:17}`；首个关键帧 seq=1、ptsUs=423187、size=231530、1920x1200，Annex-B 以 `00 00 00 01 67`（SPS）开始。
- `media.feedback` 请求关键帧成功；`capture.stop`、`shutdown {ok:true}`、`Wait` 干净退出，进程已退出。

## 验证 2：真实 runtime 管道 + UIA 观察/点击 + 媒体授权/采集（通过，修复 2 个真实缺陷）

临时 Go 客户端（已删除）通过 `go-winio` 连接 `endpoint.json` 的管道；临时 WinForms fixture 位于 `C:\Users\25563\AppData\Local\Temp\opencode\ocu-fixture.ps1`（窗口 “OCU Real Verify Fixture”，按钮 “Verify Click”，点击后写文件并改标题）。

发现并修复的真实缺陷：

1. **controller pipe peer 身份比较失败**（`internal/runtimecmd`）：controller 管道每帧都新建 `pipePeer` 指针，`rt.peer != peer` / `existing.peer != peer` 永远为真，导致 `session.start` 后立即 `observe` 返回 `session/invalid_state details.reason=no_active_session`。修复：`pipePeer` 方法改为值接收者，创建处改为值类型，`ownerForPeer` 通过 `pipePeer` 值断言取回 `pc`。重建 runtime 后真实 `observe` 恢复。
2. **真实运行中把子控件 HWND 误判为 popup 窗口**（`runtime.ps1`）：WinForms 子按钮元素的 `windowHandle` 是子控件 HWND（符合协议 §5.1“元素映射到子 HWND 时携带 windowHandle”），但 `Find-Element` 与 `Invoke-RealtimeAction` 将任意 `windowHandle != 主窗口句柄` 当顶层 popup 查找，找不到 popup 导致预检失败，Go 侧映射为 `action/stale_target`。修复：新增 `Test-RealtimePopupHandle($process, [long]$handle)`，仅当 HWND 确为该进程顶层 popup 窗口（`Get-PopupWindows` 匹配）时才按 popup 根查找/偏移；真实元素且非 popup 时按主窗口根查找。`Find-Element` 同时保留 legacy 记录（带 `nativeWindowHandle` 属性）原有的 popup-closed 报错语义，legacy 路径不变。

最终完整真实运行（日志 `C:\Users\25563\AppData\Local\Temp\opencode\real-runtime-client3.log`）：

- fixture pid 43272 / 窗口句柄 1838264；runtime pid 12404。
- `observe` 两次返回 windowId 1838264、pid 43272、bounds `{x:965,y:635,width:630,height:330}`、3 个元素：index 0 Window；index 1 label Pane（automationId 2100744）；index 2 button Pane（automationId 1641706，nameDigest d750...，windowHandle 1641706）；focusedSummary `"pane Verify Click"`。
- `actions.append` seq=0 → `{acceptedAppendSeq:0,parsedCount:1,queueDepth:1}`；`notifications/action.result`：`{actionId:"verify1:0", actionSeq:0, status:"ok", delivery:"delivered", type:"click", observationRevision:2, releasedHeldInputs:[]}`；fixture 点击文件生成（`clicked 2026-12-17T23:45:14.0257864+08:00`）。
- `ui` 管道 hello 成功；`ui.captureConsent` 请求（requestId `req_669d...`）；`ui.decision` 返回 `{accepted:true,outcome:"allow",requestId:...}`；`media.start` 返回 `streaming`、`captureBackend:wgc`、`encoder:h264_sw`、actual `1920x1200@30/5000kbps`；`media.state` 同状态；`media.stop` 返回 stopped；`session.stop` 返回 `{phase:"ended",reason:"verify_done",sessionRevision:10}`；客户端退出码 0（`AUTH_OK`）。之后已停止 runtime 与 fixture，endpoint 已清理。

## 修复后回归

- `powershell.exe`/pwsh parser 检查 `runtime.ps1` → `PARSE_OK`。
- `go test ./internal/rtcore ./internal/helperipc ./internal/runtimecmd ./internal/realtimewebrtc -count=1 -timeout 120s` → exit 0（rtcore/helperipc/runtimecmd ok，realtimewebrtc 无测试文件）。
- 删除临时文件 `internal/helperipc/zz_realverify_windows_test.go` 与 `tmp_realverify/`；`git diff --check` → exit 0（仅 CRLF 提示）。
- 全量 `go test ./... -count=1 -timeout 240s` → exit 0：主包 `ok` 100.115s、`helperipc` `ok` 0.500s、`rtcore` `ok` 0.056s、`runtimecmd` `ok` 0.126s（`realtimewebrtc` 无测试文件）。

## 仍未验证（不得宣称完整 MVP）

- **Electron ↔ runtime ↔ Pion ↔ `<video>` 解码端到端**未在本轮验证：真实 WebRTC H.264 打包/解码、Electron main 原生 `ui.captureConsent`/`ui.confirm` 对话框、指示窗像素排除未测；本轮的使用的是真实管道客户端 + 内嵌 `runtime.ps1` + 真实 helper 媒体采集，`media.start` 采集到 helper 样本但未经过 Pion/Electron 解码显示。
- **硬件 H.264 MFT（`h264_hw`）**仍为 `degraded` / `hw_encoder_async_not_supported`，仅验证软件编码 `h264_sw`。
- **S1 抓包/候选策略冻结**、**S2 helper 链路完整验收**、慢 UIA 下视频连续性、`capture.interrupted` 运行时触发未验证。
- legacy M0 缺口（legacy `initialize`/`tools`/`call` 逐字段 golden diff、Node 消费共享向量、Node 基线白名单红项）仍未处理。
