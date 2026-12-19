# 客户端 SDK、stdio 兼容桥、CLI 与 REPL 修正

> 状态：详细设计基线（2026-12-15）。依赖：`01`（协议/信令/数据通道）、`03`（动作流）、`06`（server request/确认）、`07`（诊断/配置）、`08`（helper 产物检测）。相关：`10`（打包/测试）。
>
> 目标：让宿主/应用能通过参考 SDK 使用实时协议，同时保证现有 `open-computer-use mcp`、Codex plugin/REPL、`ocu` CLI 默认行为零回归，并把现有 REPL 的取消/server-request 缺口补上。

> **MVP 边界**：本文的 TS SDK、Node provider、stdio bridge、REPL 实时扩展、server request、blob/events 和恢复 API 均为长期设计。MVP 只交付 `clients/electron/` 的 vanilla ESM 参考宿主、main 进程命名管道代理、preload 白名单和 renderer 原生 WebRTC/UI；MVP 不提供实时 `tools/call`、`mcp --via-runtime`、`session.resume`/`control.resume` 或 `ocu.events`/`ocu.blob`。实现契约以 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

---

## 1. 当前基线

| 现状 | 位置 | 设计与修改约束 |
| --- | --- | --- |
| Node REPL 是 stdio MCP 服务器（对宿主暴露 `js`/`js_reset`），native 子进程设置 `OPEN_COMPUTER_USE_ACTION_READ_BACK=0`（注意：当前 Windows Go/PS 实现不读取该变量，属于 no-op）；只转发 `notifications/turn-ended` | `scripts/node-repl/open-computer-use-repl.mjs` | 默认行为/工具名/读回开关不变；补取消转发与 server-initiated requests，不能破坏现有 Worker 模型；若该开关要生效需另行实现并测试 |
| Worker 超时销毁并重建，native 动作可能已发出 | 同上 | 修正为“通知 native 取消、已投递动作不重试/不强杀结果”，保持安全语义 |
| `resolveNativeCommand` 查找 macOS/Linux 候选，Windows 仅 PATH 回退 `open-computer-use`；`open-computer-use-cli.mjs` 有 `js/repl/capabilities/install-*`；`ocu-config.mjs` 仅 image 配置 | `scripts/node-repl/` | 扩展 CLI/Runtime 发现与能力展示；不改变既有安装/启动默认 |
| 无参考实时 SDK、无 stdio→runtime 桥、无协议 conformance 客户端 | 全仓库 | 全部新增；优先支持宿主/测试，不引入重型运行时依赖 |
| MCP client `initialize` 只协商 `js`/`js_reset`，native JSON-Lines 有 16MiB 限制/坏 JSON 恢复 | 上述文件、`mcp_transport.go` | 桥接层保持 JSON-RPC 语义与错误码；不把实时 experimental capability 暴露给不支持它的旧宿主 |

---

## 2. 框架设计

### 2.1 参考 SDK（Node/TypeScript，宿主无关核心）

目录建议：`sdk/realtime/`（内部 workspace，先不强制发布；包名在阶段 0 ADR/发布计划确定，例如 `open-computer-use-realtime-sdk`）。源语言 TypeScript，构建产出纯 ESM JS + `.d.ts`；运行时核心不依赖 Node 原生模块，方便浏览器/Electron/Node 复用。

> **MVP 收敛（见 `12-mvp.md`）**：首个纵切片先做一个 vanilla ESM 的 Electron 参考客户端（`clients/electron/`，main/preload/renderer，无 TypeScript 构建链），main 进程代理命名管道信令，renderer 用原生 `RTCPeerConnection`；`sdk/realtime/` 的 TS 包、Node provider、`mcp --via-runtime` 桥与 REPL 实时扩展后移。浏览器无法直接访问 Windows 命名管道，必须由 Electron main 或本机宿主代理。

```text
sdk/realtime/src/
  transport.ts        MessageTransport 接口（send/receive/close、背压回调）
  peer-browser.ts     浏览器/Electron 原生 RTCPeerConnection 适配
  peer-node.ts        Node 可注入 provider（默认无依赖；可选 node-datachannel 适配，不作为核心强制依赖）
  pipe-signaling.ts   命名管道/本地发现客户端（Node/Electron main；浏览器/渲染进程不能直连，由本机宿主代理信令）
  protocol.ts         JSON-RPC 2.0、profile 方法/通知类型、错误码
  client.ts           RealtimeClient：connect/offer-answer/reconnect/session 生命周期
  actions.ts          动作流写入、seq/背压/取消、结果订阅
  events.ts           events 合并、frame.meta、指标、media 状态
  server-requests.ts  elicitation/policy.evaluate 路由到宿主 callback + 拒绝默认值
  blob.ts             chunk 流控/哈希校验
  conformance/        内存 transport 测试工具
```

设计要点：

- **transport 抽象**：核心只依赖 `MessageTransport`（可靠消息/JSON-RPC 与服务端请求）；WebRTC DataChannel 是默认生产适配，内存 pipe/进程内 fake 用于 conformance 测试。不要在 SDK 核心直接依赖 Pion/浏览器 API。
- **连接流程**：`connect({endpoint?, signal?, peerProvider?})` → 读取/连接本地 runtime（信令 token/hello/profile version）→ 创建 `RTCPeerConnection`（datachannel `ocu.control`，可选 `ocu.events`/`ocu.blob`；视频 recvonly 协商）→ 生成 offer → 通过命名管道发 `webrtc.createOffer` 得 `{answerSdp, connectionId}`（`connectionId` 不是 `sessionId`，session 由数据通道上的 `session.start` 创建）→ 双向 trickle ICE（仅本地候选）→ DataChannel open → 发送 MCP `initialize` 并协商 `experimental["io.opencomputeruse/realtime/v1"]`。SDK 必须校验 profile 版本、DTLS 指纹/answer 归属，连接关闭/失败要清理 PeerConnection/计时器。Electron 中命名管道只能在 main 进程访问，经 preload 暴露的受限 IPC 转发信令；renderer 只持有 WebRTC 连接与协议数据。
- **会话 API 语义**：`session.start/state/resume/stop`、`media.start/configure/stop/state`、`actions.openStream/finish/cancel`、`control.pause/resume/stop/releaseAll`、`cursor.move/stop`、`overlay.annotate/clear/state`、`resources`/`blob`；对外暴露事件订阅（`session.state`、`action.*`、`user-takeover`、`consent.required`、`media.state`、`overlay.anchorLost`、`frameMeta`）。所有命令可注入 `commandId`，SDK 自动生成本地唯一 ID 并支持调用方重试；重试不得绕过 `epoch/revision` 检查。
- **重连/恢复**：SDK 记录最后 `sessionId/epoch/revision`；断线或 `recovering` 事件后**不自动重放动作/不自动 resume**。新 PeerConnection 建立后先用 `session.resume {expectedEpoch}` 重附存活 session（`execution` 保持 paused），再由 `control.resume` 显式恢复执行；重建后要求新关键帧/新快照。`epoch` 变化清空本地 pending 动作、旧批准/旧 stream；旧 stream 句柄直接失败为 `interrupted`。**MVP 不做重连/恢复**：连接断开即结束 session（见 `12-mvp.md`）。
- **服务端主动请求路由**：`elicitation/create` 和 `policy.evaluate` 由 SDK 交给宿主回调（例如 `onElicitation(request)` 展示 UI 返回 accept/decline/cancel；`onPolicyEvaluate` 返回规则决策或 `abstain`）。未提供回调/超时/异常时：
  - elicitation 默认回 decline（fail-closed，不自动批准）；宿主可在初始化参数声明能力；
  - policy hook 若服务端 `required`，回错误或 decline 由 Core 按 fail-closed 处理；SDK 不替宿主伪造 allow。
- **背压与取消**：SDK 对 `actions.append` 在收到 `session/backpressure` 时暂停写入并退避，不丢弃已生成动作；`cancel()` 映射 `actions.cancel`/`notifications/cancelled`，区分本地排队未发与已发送（已发送不能假装未执行，等待服务端 result）；收到 `partial/unknown` 只向调用方暴露结果并提示需重新观察，不自动 retry。
- **媒体消费**：浏览器/支持 WebRTC 的宿主可把视频轨挂到 `<video>`/`MediaStream`；Node SDK 的核心测试不要求解码视频，只需消费 `frame.meta`/关键元数据；若后续 Node 示例需要取帧，通过单独 adapter（可注入 provider），不要为 SDK 核心强制引入原生媒体依赖。音频阶段 6 同理。
- **Open/vision 数据**：图片/资源大结果走 `ocu.blob`（分块 + sha256 + 流控），小结果仍 MCP content；SDK 提供 `readResource` helper。`tools/call` 标准方法也可通过 SDK 调用，返回与旧 MCP 兼容的 content 结构。

### 2.2 stdio 兼容桥（`mcp --via-runtime`）

- 入口：`open-computer-use.exe mcp --via-runtime [--pipe-timeout-ms=...]`（与默认 `mcp` 参数解析分离；默认不带此 flag 完全走旧内嵌路径，行为不变）。Go 内实现，不新增 Node 包。**MVP 不启用此桥**，作为后续能力实现；届时 `stdio.attach` 的 control owner/只读语义需先定稿。
- 映射：
  - stdin 每行 JSON-RPC → 连接 runtime 命名管道（端点发现、hello token、协议版本）→ 通过 `stdio.attach` 或等价管理请求建立逻辑客户端；**只转发标准 MCP 方法**（`initialize` 去掉/不声明实时 experimental capability、`tools/list`、`tools/call`、`ping`、`resources/*` 可配置、`notifications/cancelled`、`notifications/initialized`、`turn-ended`），不向旧宿主暴露 WebRTC/stream/overlay 扩展能力；
  - runtime 的通知（关键 action 结果/进度、`consent.required` 等 MCP 兼容通知）按 JSON-RPC 行写 stdout；stdout 只输出协议，日志到 stderr；
  - 取消：宿主 `notifications/cancelled` 原样映射到 runtime 取消路径（`notifications/cancelled`/内部 command）；初始化不可取消；响应丢弃/返回 cancelled 遵循 `01`/`03` 的 delivery 语义；
  - server-initiated requests（elicitation/policy）：stdio MCP 宿主如果没有相应能力，桥不主动发起或返回 decline/unsupported，并让 runtime 走本地确认面板（若可用）或 fail-closed；如果宿主声明支持，按标准 JSON-RPC 请求/响应双向转发并超时处理（不要让模型/普通工具结果伪造响应）。
  - runtime 不存在：默认返回明确错误（`bridge/runtime_unavailable`，提示 `ocu runtime start`），不隐式启动后台（除非显式 `--auto-start` 或配置 `bridge.autoStartRuntime=true`）；`--auto-start` 启动成功等待端点就绪超时明确报错。运行中 runtime 退出则桥返回错误/等待重连，不残留子进程或假装连接。
- 与默认 `mcp` 的区别写入 `--help` 和 `ocu capabilities`；旧 plugin/launcher 不自动加 `--via-runtime`，迁移经配置/宿主选择。

### 2.3 Node REPL 修正（不改变默认 JS 体验）

针对当前 `open-computer-use-repl.mjs`：

1. **完整转发 `notifications/cancelled`**：宿主发来的 cancel 转发给 native MCP 子进程（不吞掉/仅处理 JS Worker cancel）；保留现有队列语义：底层 native 执行中的动作完成一次丢弃响应、不重试；JS Worker 侧取消/超时与 native 取消解耦但通过 trace/顺序对应，避免“Worker 已杀但 native 还在等”无通知。
2. **Worker 超时/取消语义**：`WorkerJavaScriptSession` 超时销毁并重建保持不变，但销毁前/同时向 native 子进程转发取消正在执行的 native 请求；**不重放**已发出/可能已投递的动作；后续新 JS 调用可重新观察后再执行。
3. **server-initiated requests**：`JsonLinePeer` 正确处理来自 native 的带 `id` 请求：
   - `elicitation/create`：如果宿主（上游 MCP client）声明支持 elicitation 且 REPL 能双向转发，则持久/转发给宿主 UI；否则回 `cancel`/decline，不自动批准，不让 JS 代码/模型代替用户。
   - `policy.evaluate`：按 REPL 配置转发给宿主/策略回调或返回 abstain/错误（由 Core 按 required/advisory 处理）；绝不返回 allow 伪造宿主策略。
   - 对未知 server request 回 JSON-RPC method not found，不当作通知忽略导致 native 永久等待（加超时）。
4. **保持兼容**：默认工具仍为 `js`/`js_reset`、native 子进程仍用 `OPEN_COMPUTER_USE_ACTION_READ_BACK=0`、`resolveNativeCommand` 旧候选顺序与 macOS/Linux 行为不变；Windows 增加本地构建/安装候选（不强制要求 PATH，且找不到时错误清晰）；新增功能通过配置/能力协商或显式方法启用，不默认开启实时会话/WebRTC/helper。
5. **可选实时扩展**：后续可在 REPL 内提供 `cua.realtime`/JS 辅助函数调用 SDK，但必须是显式 opt-in，且不改变纯 JS 宿主无 WebRTC 能力时的行为；先完成核心协议与桥，再考虑 REPL 直接实时化。

### 2.4 CLI（`ocu`）与能力报告

现有 `inspectCapabilities` 把工具数量写死为 9，但 Windows 实际是 10 个工具（含 `list_windows`）；扩展时应由 `CapabilityRegistry`/后端生成，不再硬编码。

在 `scripts/node-repl/open-computer-use-cli.mjs`（以及后续 Go 运行时能力接口）扩展（**MVP 只先实现最小 `runtime start/status/stop` 与 `capabilities --json` 的诚实扩展**，完整命令见 `12-mvp.md`）：

| 命令 | 行为 |
| --- | --- |
| `ocu capabilities [--json]` | 保留既有平台/依赖能力输出；新增实时能力（来自单一 `CapabilityRegistry`，见 2.5）；不触发采集/启动 runtime；缺失 helper 时 `unavailable` + 原因，不是隐藏字段 |
| `ocu runtime start [--foreground]` | 启动单实例 `open-computer-use.exe runtime serve`；已运行则报告端点/PID；默认后台启动并等待健康；不默认开机自启 |
| `ocu runtime status [--json]` | 通过命名管道读取 `runtime.state`/诊断摘要：pid/version/helper、session phase/epoch/revision、media、能力降级、无敏感载荷 |
| `ocu runtime stop` | 发送优雅停止（清理采集/输入/覆盖层/journal），超时报告；不强制杀进程，除非显式 `--force` 并提示风险 |
| `ocu diagnostics [--json]` | 汇总 `ocu doctor` 基础检查 + runtime/helper 诊断（metrics/最近脱敏事件/版本/签名/能力），通过本地管道，不监听端口/不上传 |
| `ocu config get/set/...` | 扩展现有新段与共享 schema 校验；保持现有 `image` 行为；`--json` 输出脱敏有效配置 |
| `ocu doctor` | 引导检查：交互式桌面会话、Windows 版本（10 2004+/11）、GPU/WGC/Media Foundation 探测、helper 存在/版本/签名、runtime 单实例状态、global 开关默认关闭、UIPI/高完整性限制说明；缺失项给可执行建议 |
| 既有 `js/repl/capabilities/install-*` | 参数/默认行为不回归；capabilities 输出可增加实时 section，不破坏原字段 |

> M0 现状（2026-12-16）：仅实现 `runtime serve/status/stop`；`status` 只探测进程/endpoint，尚未通过命名管道读取 `runtime.state`，所以连接活跃时 `activeConnectionId` 仍为 `null`。`runtime start`、`capabilities` 实时 section 与 `diagnostics` 尚未实现。

帮助信息保持 code-first、不因当前环境隐藏命令；命令可在输出中标注 `available/degraded/unavailable` 及原因。CLI 诊断/状态通过命名管道读取，不新增 HTTP/TCP 监听；CLI 不把原始截图/按键/媒体内容打印到终端。

### 2.5 单一是非源：`CapabilityRegistry`

`internal/capabilities` 汇聚平台/构建/运行时探测/配置/helper 握手/权限状态，供 `initialize` experimental capability、`ocu capabilities --json`、`ocu diagnostics`、`ocu doctor` 共用，避免各入口说法不一致。结构（版本化）：

```json
{
  "profile": "io.opencomputeruse/realtime/v1",
  "platform": "windows",
  "realtime": {"status": "available"},
  "transport": {"webrtc": {"status": "available"}, "signaling": "named-pipe"},
  "media": {
    "video": {"status": "available", "encoders": ["h264_hw", "h264_sw"], "captureBackends": ["wgc"]},
    "audio": {"status": "unavailable", "reason": "phase6_not_implemented"}
  },
  "actions": {"streaming": "available", "wait": "available"},
  "overlay": {"cursor": "available", "annotations": "available", "captureExcluded": true},
  "takeover": {"physicalInput": "available", "stopHotkey": "available", "limitations": ["elevated_foreground_limited", "secure_desktop_limited"]},
  "safety": {"confirmation": {"status": "available", "channels": ["host_elicitation", "native_panel"]}, "mode": "strict"},
  "state": {"journal": "available"},
  "helper": {"version": "...", "signed": true, "status": "available"},
  "limitations": [{"code": "...", "severity": "info|degraded", "message": "..."}]
}
```

状态枚举统一 `available | degraded | unavailable` + `reason`（机器可读码如 `helper_missing`、`version_mismatch`、`not_interactive_session`、`compositor_capture_unsupported`、`hotkey_conflict`、`global_input_disabled`、`phase6_not_implemented`）。**探测必须有事实依据**：能力不能只依据 OS 版本字符串推断；运行时探测需要 helper 握手/探测结果，且不要把“旧兼容模式”报成支持实时 profile。

### 2.6 打包/launcher 对 helper 的感知

- launcher/安装器查找同目录 `ocu-native-helper.exe`（以及版本/签名校验，细节 `10`）；缺失/旧版本时 CLI `capabilities`/`doctor` 明确提示，不静默启动失败；旧 `open-computer-use mcp` 不要求 helper。
- SDK/桥连接 runtime 时验证 `runtime.state`/hello 的 profile/协议版本；不匹配明确报错并提示升级两侧，不做降级猜测。

---

## 3. 修改方案

### 新增/修改文件

- `sdk/realtime/` 新包（TS 源码、构建配置、conformance/unit 测试、示例 README）；不把编译产物/第三方依赖提交到仓库源码目录，构建由脚本/CI 完成；是否发布 npm 在阶段 1/10 决定。MVP 先建 `clients/electron/`（vanilla ESM main/preload/renderer，无打包器）和 Go 内部协议层；TS SDK/stdio 桥/REPL 实时改造按 `12-mvp.md` 后移。
- Go 入口：`main.go`/arg 解析新增 `mcp --via-runtime`（独立桥模式）与相关错误码；`internal/transport/stdio` 增加注入 runtime client 的桥；配置读取使用 `07` 的 `bridge.*`。
- `scripts/node-repl/open-computer-use-repl.mjs`：取消转发、server request 处理、Worker 超时取消联动、Windows native 候选路径（`resolveNativeCommand`）；`open-computer-use-cli.mjs`：runtime/diagnostics/capabilities/doctor/config 扩展；保持旧命令/参数/输出字段兼容。
- 测试：`scripts/node-repl/*.test.mjs` 扩展取消/server-request/Worker 超时/Windows 候选；SDK 单测 + 内存 transport conformance + Windows 真 Pion 集成（与 `01` 的协议测试共用向量）；CLI `--json` schema/能力状态测试（helper 缺失/版本不匹配/热键冲突）。

### 分步落地

1. **阶段 1（与 01 同步）**：SDK transport/protocol 核心 + 内存 conformance + 浏览器/Node provider 接口与本地 pipe signaling；stdio 桥 `--via-runtime` 最小闭环（initialize/tools/cancel/turn-ended；不暴露实时扩展给旧宿主）；`ocu runtime` 启停/状态最小版本；`capabilities` 加 realtime section（未实现功能标 unavailable）。
2. **阶段 2–4**：SDK 扩展 media/actions/overlay/events 调用与媒体轨消费；CLI capabilities/diagnostics 接真实能力/指标；REPL 完成取消/server-request 修正（独立于实时模式也可先落地，减少旧缺口）。
3. **阶段 5**：SDK server-request 路由接 elicitation/policy + native panel fallback；CLI config/diagnostics/doctor 完整化；help/能力文档同步（`docs/configuration.md`、README/release notes）。
4. **阶段 6**：packaging/launcher helper 检测与安装引导、SDK 发布/版本策略、可选的 REPL 实时扩展；根据兼容测试决定是否默认提供。

### 对现有代码的影响

- `open-computer-use mcp` 默认路径完全不改；Node REPL 默认工具/读回开关/宿主交互不变；仅修复取消与 server-request 这类已存在但缺失的协议行为（需回归测试证明不改变正常调用结果）。
- `ocu capabilities`/`inspectCapabilities` 现有字段保持兼容（新增字段/分段，不删除/重命名旧字段）；`--json` 消费方可忽略新增字段；配置路径与优先级不变。
- SDK 不要求打包进旧 plugin；plugin/launcher 默认不引入实时启动/pipe 依赖。

---

## 4. 验证与风险

- **协议一致性**：SDK 内存 transport conformance 覆盖握手降级、offer/answer/ICE/DTLS 失败、命令幂等/冲突、stream 分片/取消/背压、blob 分块、elicitation decline/timeout、epoch 变化清空状态；Windows 真 Pion 集成验证与浏览器/Node 客户端互通与无外部网络流量。
- **桥/REPL 回归**：旧 stdio MCP 冒烟与 `scripts/node-repl/*.test.mjs` 全通过；新增测试证明宿主 cancel 到达 native、native 执行中结果丢弃不重放、Worker 超时通知 cancel、server elicitation 在宿主不支持时回 decline/走本地面板而不被模型伪造、未知 server request 不挂死；默认 `--via-runtime` 未启用时行为逐字段兼容。
- **CLI/能力**：helper 缺失/版本不匹配/非交互会话/热键冲突/global 关闭/音频未实现时 `capabilities`、`doctor`、`diagnostics` 的 status/reason 一致；旧命令/输出字段不破坏；诊断不输出敏感内容/不产生后台监听端口。
- **风险**：Node 下 WebRTC 无内置栈，参考 SDK 需要宿主/适配器提供 PeerConnection；在阶段 1 用内存 transport + 浏览器/真 Pion 测试保证协议核心，不把某个 Node 原生依赖强塞进所有用户。`ocu` CLI 目前是 Node 脚本，runtime 管理/诊断接入 Go runtime 管道时需定义清晰错误/超时/退出码，跨平台（macOS/Linux 无实时 runtime）显示 `unavailable` 且既有命令正常。REPL 的 Worker 与 native 取消映射在边界情形（响应晚到、重复 cancel、超时）需幂等与不重放测试。
