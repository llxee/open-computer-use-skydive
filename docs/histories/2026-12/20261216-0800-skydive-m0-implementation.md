# 2026-12-16 08:00 Skydive M0 实现启动

## 用户诉求

> 非常好，请你编排subagent开始实现MVP吧

## 本轮工作

- 新增 Windows Go `runtime` 命名管道控制面骨架：endpoint/token、hello 与角色校验、status/stop、M0 session 方法及严格帧 codec 接口。
- 新增 Pion v4 fake H.264 协商适配器与 runtime `webrtc.createOffer/ice/close` pipe signaling：单连接、无 STUN/TURN，候选暂限 loopback（未获 S1 批准）；track 不生成视频帧。
- 新增 Electron 隔离宿主：main 进程读取 endpoint 并握手 controller/ui pipe；preload 仅暴露状态白名单，renderer 明确区分 pipe 状态与不可用媒体。
- 同步 execution plan、架构/安全/可靠性/CI/质量状态文档；Electron 45.7.0 lockfile 已生成。

## 设计意图

将 M0 拆成可审查的本地控制面，保持 legacy 命令隔离；在 S1/S2 实际证据到位前，不宣称媒体可用或候选策略已获批准。

## 验证与限制

- Go 1.26.1：新增文件 `gofmt -l`、`go build ./...`、`go vet ./...` 最终快照均退出码 0。
- Electron：Node 24.11.0 下 `node --check src/main.js`、`node --check src/renderer/renderer.js`、`node --check src/preload.cjs` 与 `npm ls --depth=0` 均退出码 0；确认安装 `electron@45.7.0`。
- `go mod tidy` 通过 `GOPROXY=https://goproxy.cn,direct` 完成；此前默认代理网络请求失败。
- 未添加或运行自动化测试。Electron app 尚未启动，pipe interop 未实测（后续已实测，见下节）。
- Oracle gate review 结论：M0 未达退出门槛；Electron WebRTC/DataChannel 尚未接线，session/cancellation/codec vectors 仍有缺口。Handshake 错误映射已修；S1/S2 未执行。（后续 WebRTC/DataChannel 闭环已实测；legacy golden、共享向量与 Node 基线仍未达。）

## 后续实测（2026-12-16，Electron↔runtime 闭环）

- runtime 新增 `internal/runtimecmd/datachannel_windows.go`：`ocu.control` 仅处理 `initialize`/`ping`，与 pipe 共用 doc 13 §3.1 `capabilities.experimental["io.opencomputeruse/realtime/v1"].specVersion` 解析与 MCP 风格结果；其他请求返回 `protocol/unsupported_method`，超限/坏帧分别返回 `protocol/message_too_large`/`protocol/invalid_frame`。`transport.control` 诚实标记 `degraded`/`m0_initialize_ping_only`。
- Electron renderer 完成真实 `RTCPeerConnection`、非 trickle offer、`ocu.control` DataChannel、`initialize` + `ping`；main 暴露固定 `createWebRTCOffer` 白名单桥；`<video>` 明确显示 `track negotiated, no frames (fake)`。
- 实测环境：Go 1.26.1 构建 `ocu-m0.exe runtime serve`（本机临时工具链）；Electron 45.7.0（`npm start` 默认二进制下载失败，使用 `ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/` 执行 `node node_modules/electron/install.js` 后 exit 0）。
- 实测方法：Electron 以 `--remote-debugging-port=9222` 启动，通过 CDP `Runtime.evaluate` 读取状态并点击 `#start-negotiation`。结果：pipe `connection=connected`、`bridge=signaling_ready`；协商后 `signaling="Answer applied; peer connected"`、`dc="open; initialize + ping ok"`、`track="track negotiated, no frames (fake)"`，`initialize` 返回 `protocolVersion=2025-03-26`、`server=open-computer-use@1.1.7`、realtime profile present，`ping {}` 成功。
- 旧 MCP 路径 smoke：用同一构建的 `mcp` 子命令输入 `initialize`、`tools/list`、`tools/call(list_apps)`，进程 exit 0；`protocolVersion=2025-03-26`、`server=open-computer-use@1.1.7`、10 个工具、`list_apps` 返回文本且 `isError=false`。这只证明当前构建未破坏旧入口，**尚未**与改动前构建做逐字段 golden diff。
- 生命周期：`runtime status` 在 serve 时返回 `running=true`/`endpointPresent=true`；`runtime stop` 后返回 `state=stopped`、endpoint 移除，serve 进程 exit 0。
- 已知限制：CLI `runtime status` 只探测进程/endpoint，不向运行中 runtime 拉取 `runtime.state`，因此连接活跃时 `activeConnectionId` 仍为 `null`；需按设计文档后续补齐。未添加或运行自动化测试；无真实 H.264 帧、无 WGC/helper、无 S1/S2 证据。

## 关键路径

- `apps/OpenComputerUseWindows/internal/runtimecmd/`
- `apps/OpenComputerUseWindows/internal/realtimewebrtc/`
- `apps/OpenComputerUseWindows/realtime_protocol.go`
- `clients/electron/`
- `docs/exec-plans/active/20261215-skydive-realtime-mvp.md`

变更未提交。
