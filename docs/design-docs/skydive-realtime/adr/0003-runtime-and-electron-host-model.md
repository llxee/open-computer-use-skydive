# ADR-0003：运行时会话模型与 Electron 宿主信任边界

- 状态：`Accepted for MVP（实现前须按执行计划验证）`
- 日期：2026-12-15
- 关联：[`../12-mvp.md`](../12-mvp.md) §3、[`../09-client-sdk-and-compat.md`](../09-client-sdk-and-compat.md)、[`../README.md`](../README.md) §3、[`../11-design-review.md`](../11-design-review.md) P1-11/P1-12/P1-14

## 背景

Windows 低级钩子、全局热键、覆盖层与采集在未来都要求每个交互式用户会话只有一个所有者；多个 MCP host 各自启动会冲突。另一方面，旧 `open-computer-use mcp` 必须保持短生命周期与零回归，不能因为升级就悄悄常驻、采集或安装钩子。浏览器/网页无法直接访问 Windows 命名管道，需要一个可信本机宿主代理信令与本地确认 UI。

## 决策

1. **`runtime serve` 单实例**：同一 Go 可执行文件新增 `runtime serve` 入口，按当前交互式用户会话命名互斥体保证单实例，endpoint.json 与管道仅当前用户 ACL；不建 Windows 服务、默认不自启。MVP **不先全量重构旧 `main.go`/`service`**，新增路径直接复用 `prewarmedBridge`/`runPowerShell`/`psRequest`/`psResponse`，兼容模式代码路径保持原样。
2. **Electron 参考宿主**：新建 `clients/electron/`，使用 vanilla ESM/JS（不带 React/Vite/TS 构建链），三进程信任边界：
   - **main**：完整 Node 权限、可信 UI；读取 endpoint.json/token、连接认证命名管道、转发信令；托管原生采集授权对话框、原生确认对话框、托盘/窗口采集指示。
   - **preload**：仅 `contextBridge` 白名单转发必要的信令/状态消息，不向 renderer 暴露 token、管道路径或任意 IPC。
   - **renderer**：仅持有 `RTCPeerConnection`、`ocu.control` DataChannel、`<video>` 与 UI；无 Node 集成、无 token；开启 `contextIsolation`、严格 CSP、禁止任意导航/新窗口与弹窗。
3. **角色最小集**：MVP 仅 `controller` + `ui` 两个管道角色（Electron main 可同时持有，但使用独立消息类型与校验），拒绝重复 controller；不提供 `stdio-bridge`、只读 `diagnostic` 角色，也不实现 `mcp --via-runtime` 桥。
4. **会话模型**：单 session、无重连/恢复；WebRTC 或管道控制断连、Electron 关闭即停采集、取消队列/挑战并结束 session。`connectionId` 标识 PeerConnection，`sessionId`/`epoch` 只由 `session.start` 生成。
5. **实时子进程隔离**：`runtime serve` 启动 PowerShell bridge/helper 时剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS` 等全局注入环境，并在 Core 动作校验层拒绝全部 global 方法/参数；兼容模式 `mcp`/`call`/`snapshot` 行为不变。
6. **旧路径零回归**：兼容模式不启动 helper、不采集屏幕、不安装钩子、不监听网络；未协商实时 profile 的 `initialize`/`tools/list`/`tools/call` 输出与现有一致。

## 后果

- **正向**：单实例避免多 host 抢占输入/采集所有权；Electron 三进程边界把 token/pipe/原生 UI 放进可信进程，renderer 只做协议与渲染；旧程序改动面被压到新增入口。
- **代价**：MVP 仅支持一个参考宿主与单 session，不能服务多客户端或断线续传；复用旧 Go 内部函数而非先抽接口，未来抽取时需要额外整理；Electron 引入独立依赖/缓存与 CI 任务。
- **风险**：实现若把 `runtime serve` 逻辑过早抽包可能引入旧路径回归；renderer/网页逃避隔离配置会破坏信任边界；PowerShell 子进程若未正确清理环境仍可能接受 global。需在 M0/M3/M4 用回归测试与隔离测试验证。

## 备选方案

- **把实时能力塞进 `mcp` 进程**：多 host 冲突、无法跨 stdio 生命周期、容易默认启动副作用，不采用。
- **浏览器直连 runtime**：无法访问 Windows 命名管道，必须宿主代理；MVP 只做 Electron。
- **先重构 `main.go`/`service` 再新增入口**：扩大回归面、延迟首个纵切片，MVP 明确不做。
- **支持 stdio-bridge/diagnostic/多客户端共存**：超出 MVP，且与单 session、无重连假设冲突，后续另立 ADR。

## 验证 / 后续

- 按 execution plan 在 M0/M3/M4 验证：旧测试与 smoke 全通过；默认模式无 helper/采集/钩子/端口副作用；单实例互斥与 endpoint ACL；Electron 无 Node/token/pipe 暴露、CSP 与禁导航验证；外层设置 global env 仍全部拒绝；renderer 无法自动应答授权/确认。
- 后续若引入 `stdio-bridge`、诊断角色、多 session 或 TS SDK，应基于本 ADR 修订或新开 ADR，不静默扩展角色。
