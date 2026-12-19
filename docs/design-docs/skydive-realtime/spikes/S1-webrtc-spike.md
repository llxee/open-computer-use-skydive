# S1 Spike：Electron/Chromium ↔ Pion 本机 WebRTC

> 状态：2026-12-15 创建；**计划文档，尚未执行**。这是 MVP 阻断级 spike（对应 [`../12-mvp.md`](../12-mvp.md) §6 S1 与 [`../adr/0001-webrtc-pion-local-transport.md`](../adr/0001-webrtc-pion-local-transport.md)）。本轮不写实现代码、不改脚本。
>
> 事实前提（2026-12-16 更新）：仓库已有 Electron `45.7.0` 依赖/锁文件、M0 隔离宿主和 Pion fake-track/命名管道 signaling 代码；Electron↔runtime offer/answer 与 `ocu.control` `initialize`/`ping` 已实测，但真实 H.264 媒体、候选策略抓包与无外部流量证据仍未验证。`go` 仍不在全局 PATH（`.go-version` 为 `1.26.1`，本机临时工具链可用）。以下 S1 步骤仍为待执行计划，不得把计划条目当作已验证结论。

---

## 1. 目标与阻断关系

**目标**：证明单机 Electron/Chromium 参考宿主经本地命名管道信令与 Go/Pion `PeerConnection` 建立连接后，能够：

1. 完成命名管道认证（token/DACL/hello）与 `controller`/`ui` 角色隔离，`webrtc.createOffer` 返回 `connectionId + answerSdp + 过期时间`；
2. 在**禁用 STUN/TURN** 下冻结实际的 ICE 候选策略（loopback 是否可用、Electron 启动参数、是否允许本机接口 host candidate 并过滤非本机地址）；
3. 实测 SDP `a=max-message-size`，验证 `ocu.control`（ordered/reliable）上的双向 JSON-RPC 2.0 行帧、请求级取消，以及 64 KiB 控制消息上限与超限拒绝；
4. 验证 Pion 的 H.264 发送路径（profile/level/fmtp、Annex-B、90 kHz RTP 时间戳、启动 IDR、PLI→IDR）能在 Electron `<video>` 中**真实连续解码 ≥5 分钟**；
5. 用 SDP/候选/抓包/日志证明不存在外部地址或公网流量；
6. 记录 signal→DataChannel、首帧延迟、解码 FPS、最大帧间隔、CPU/内存基线，并把选定的候选策略、Electron 参数、packetization 方案、消息上限写回 ADR-0001。

**阻断关系**：S1 未通过前，不进入 M1 真媒体验收，也不得宣称 Electron↔Pion 视频链路可用。S1 可用静态/合成 Annex-B 样本独立完成，不依赖 S2 真采集；S2 的真媒体最终验收必须经过 S1 冻结的 Electron 解码链路。不能用 DataChannel open、RTP 包已发送、Go 收到样本或 fake 视频替代真实 `<video>` 解码证据。

---

## 2. 前置条件

### 2.1 已核实环境事实（非验证结果）

| 项 | 已核实事实 | 需要做什么 |
| --- | --- | --- |
| OS/桌面 | Windows 11 build 26220 交互桌面、双显示器 | 记录显示器布局/主屏分辨率/缩放/DPI；5 分钟测试期间保持解锁、不休眠 |
| GPU | RTX 4080 Laptop + Intel UHD（混合显卡） | 记录 Chromium GPU 状态；观察 Electron 解码路径（硬解/软解）与资源占用，不假设硬解 |
| VS/MSVC/CMake/SDK | VS 18 / MSVC 14.51 / CMake / Windows SDK 10.0.26100 已装但不在默认 PATH | S1 不强制使用 C++ 工具链；若生成/校验样本需要，按 S2 的 `vswhere`/`vcvars` 方式引导并记录 |
| Go | `.go-version` = `1.26.1`；当前 `go` 不在 PATH | 安装 Go 1.26.1 并验证 `go version`；记录 `GOROOT`/模块版本 |
| Node/npm | Node `v24.11.0` / npm `11.6.2` | 记录版本；用于 Electron 实验宿主与指标脚本 |
| Electron | `clients/electron/` 已锁定 `45.7.0` 并完成 M0 宿主；本机二进制经镜像安装 | S1 仍需在 spike 工作区记录 lockfile/integrity/许可/`process.versions`，并验证真实 H.264 解码、候选策略与无外部流量 |
| 代码现状 | 仓库无 Electron/Pion/WebRTC 代码 | 仅建临时最小实现，不改旧 `mcp` 路径 |

### 2.2 权限与工具链

- 当前用户可运行交互式桌面应用、创建当前用户作用域命名管道；不要求管理员。
- 抓包需要管理员权限（`pktmon` 或 Wireshark/Npcap）；如无法抓包，必须按 §6 记录证据缺口，不能假称“无外部流量已证明”。
- 防火墙/杀毒软件不得关闭；不要为 spike 永久添加宽松防火墙规则。
- 需要能够查看端口/进程（PowerShell `Get-Process`、`Get-NetUDPEndpoint`、`Get-NetTCPConnection`、`netstat -ano`）。
- 具备可用的 H.264 Annex-B 测试样本来源（见 §5.6），不下载来源不明码流，不捆绑未授权编码器。

---

## 3. 待回答问题

| 编号 | 问题 | 证据形式 |
| --- | --- | --- |
| Q1 | 命名管道 DACL（仅当前用户+SYSTEM）、首帧 `hello {token, role, clientName, protocolVersion}`、`controller`/`ui` 角色限制、错误 token/重复 controller/跨角色/过期 offer 是否按设计拒绝？ | SDDL、连接/拒绝日志、负例结果表 |
| Q2 | 无 STUN/TURN 时 Chromium/Electron 实际收集哪些候选（loopback、本机接口 IPv4/IPv6、mDNS `.local`、其他）？`iceServers: []` 下是否产生 srflx/relay 或公网候选？ | offer SDP、gathered candidates、Pion answer/候选、抓包 |
| Q3 | 哪种候选集合与 Electron 参数可稳定连通且满足“无外部地址流量”？是否必须 `--disable-features=WebRtcHideLocalIpsWithMdns`？loopback-only 是否被 Chromium 接受/选择？允许本机接口 host candidate 但禁 STUN/TURN 是否安全可证明？ | 多方案对比表、selected candidate pair、抓包/日志 |
| Q4 | Chromium 与 Pion 各自 SDP 的 `a=max-message-size` 实际值是多少？DataChannel 实际可发送边界在哪？MVP 控制上限 `min(实际值, 64 KiB)` 的行为（等于/超过边界）如何？ | SDP 字段、边界发送测试结果、错误码 |
| Q5 | `ocu.control` 是否严格 ordered/reliable？双向 JSON-RPC 2.0 行帧、并发请求、`notifications/cancelled` 的请求级取消语义是否按预期工作？ | 控制通道测试结果 JSON、日志、时序 |
| Q6 | Pion H.264 发送使用 `TrackLocalStaticRTP` + 自建 packetizer，还是 `TrackLocalStaticSample`/受控 timestamp 的自定义 TrackLocal？静态样本循环是否影响时间戳、PLI→IDR、SDP fmtp？ | 实现方案对比、SDP fmtp、NAL/时间戳抓包或日志 |
| Q7 | H.264 的 profile/level、`packetization-mode`、payload type、SPS/PPS 携带方式、marker/FU-A、90 kHz 时间戳步进是否被 Chromium `<video>` 接受？ | offer/answer SDP、RTP/RTCP 摘要、`videoWidth/videoHeight`、错误日志 |
| Q8 | PLI→IDR 闭环是否成立？延迟多少？启动首帧是否 IDR？ | RTCP PLI 记录、IDR NAL 时间戳、延迟统计 |
| Q9 | 720p30 与 1080p30 H.264 在 Electron `<video>` 连续解码 ≥5 分钟是否无卡顿？`requestVideoFrameCallback` 帧计数、FPS、最大帧间隔、首帧延迟、CPU/内存基线是多少？ | video stats JSON、rVFC 日志、进程采样 CSV |
| Q10 | 整个建连/播放/控制/等待窗口期间是否无外部地址/公网流量、无 STUN/TURN、无外部 HTTP/WS 资源加载？ | 抓包摘要、SDP/候选、进程连接表、Electron 网络/CSP 记录 |
| Q11 | 控制面大消息/取消/并发是否影响视频连续性？ | 并发测试期间 rVFC 最大间隔与帧计数 |
| Q12 | 失败时备选路径（允许本机 host candidate、替换 packetizer/WebRTC adapter）是否已在 ADR-0001 明确？ | ADR 决策与修订记录 |

---

## 4. 建议工作区与最小实现范围

> 仅为 spike 计划；**不改动** `apps/OpenComputerUseWindows/` 的旧 `mcp`/`call`/`snapshot`/旧测试路径，不改 `scripts/build-open-computer-use-windows.sh` 行为。

- 建议在临时分支/worktree 中建立 `experiments/s1/`（也可用等价临时目录，但需记录分支/commit/文件清单）：
  - `go/`：独立 Go module（或临时 module），最小实现：
    - 命名管道服务端：创建随机后缀管道、设置仅当前用户+SYSTEM DACL、校验 `hello`、维护 `connectionId`/过期时间、转发信令；依赖（如 `golang.org/x/sys/windows`、`github.com/Microsoft/go-winio` 或纯 Win32 调用）固定版本并记录许可；
    - Pion `PeerConnection`：绑定回答方（answer），`iceServers` 为空/不配置 STUN/TURN，按实验方案过滤候选；创建 `ocu.control` DataChannel（ordered/reliable）与 H.264 视频轨；
    - 静态/合成 Annex-B H.264 样本发送器 + 可控 RTP 时间戳（90 kHz，按 30fps 步进 3000 ticks/帧），支持启动 IDR 与收到 PLI 后请求/插入 IDR；
    - 最小 JSON-RPC 行帧控制处理器（用于双向请求/响应/取消/超限用例，不需要完整 SessionCore）；记录指标到本地 JSON；
  - `electron-app/`：最小 vanilla Electron 应用（无构建链），`main` 读管道/连 pipe/转发信令、创建窗口、加载本地页面；`preload` 白名单桥（仅信令/状态消息，不暴露 token/pipe）；renderer 仅用浏览器原生 `RTCPeerConnection`、DataChannel、`<video>` 与统计脚本；`contextIsolation: true`、`nodeIntegration: false`、严格 CSP、禁止任意导航；实验性启动参数按 §5.3 走可切换配置并记录。
  - `samples/`：测试用 H.264 Annex-B 码流/生成脚本及其来源、版本、许可/生成方式记录（不放来源不明二进制）。
  - 本地证据输出到仓库根 `artifacts/spikes/S1/`，保持未跟踪。
- 版本锁定：在 `go/go.mod` / `go.sum` 与 `electron-app/package.json` / `package-lock.json` 中固定精确版本；`run-meta.json` 记录 Go/Pion/Electron/Chromium/Node/依赖许可与 tarball 完整性信息。是否把实验目录合入主仓库由执行计划决定，本任务不创建这些文件。

### 4.1 依赖安装与 npm 安全边界（计划）

- Go：安装 Go 1.26.1（由官方渠道/公司镜像，核对校验和），验证 `go version go1.26.1 windows/amd64`；在 `experiments/s1/go` 中固定 Pion 版本（记录具体版本号、`go.sum`、MIT/BSD 等许可），避免使用未固定 `@latest` 的最终结果。
- Electron：在 `experiments/s1/electron-app` 中：
  - `clients/electron/` 已锁定 `electron@45.7.0` 并完成 M0 pipe/DC 闭环；S1 spike 仍需独立记录该版本的 lockfile/integrity/许可/`process.versions`，不要用 M0 结果替代真实媒体证据。
  - 不关闭 postinstall（Electron 需要下载运行时）；安装前确认 npm registry/配置与脚本来源，安装后记录 `npx electron --version`、`process.versions`（Electron/Chromium/Node/V8）、`package-lock.json` 的 integrity 与来源 URL；
  - 不添加其他 npm 运行时依赖；不发布到 npm；不把 `node_modules/` 提交；`electron` 只作为 devDependency 存在于实验工作区；
  - 页面不加载任何远程资源（禁止 CDN/外部字体/远程脚本）；需要时记录 `session.defaultSession.webRequest` 或抓包证明无外部 HTTP(S) 请求。

---

## 5. 执行步骤（分步、预期证据）

> 每步完成后先把原始证据写入 `artifacts/spikes/S1/<step>/`，在 `gate-checklist.md` 记录 PASS/FAIL/BLOCKED/NOT VERIFIED 与命令/退出码。

### 步骤 0：记录环境与版本基线

1. 记录：
   - UTC 时间、Windows 版本/构建（`[Environment]::OSVersion.Version`、`Get-ComputerInfo` 或注册表）、交互式会话确认（非 Session 0/服务）、电源计划（`powercfg /getactivescheme`）；
   - 显示器布局/主屏物理分辨率/DPI 缩放/HDR 状态、GPU 适配器与驱动版本；
   - Go/Node/npm/Electron（安装后）/Pion/依赖版本、commit、实验工作区路径（相对路径/commit 即可，避免写入个人用户名）；
   - 当前分支/commit、修改文件清单（证明未改旧路径）。
2. 预期证据：`artifacts/spikes/S1/run-meta.json`、`env/` 下的命令输出（脱敏）。
3. 退出条件（本步骤）：版本/环境已记录；若 Go/Electron 未安装，先完成 §4.1；若无法安装，标记 `BLOCKED` 并停止，不得继续声称进度。

### 步骤 1：命名管道握手、DACL 与角色校验

1. 启动最小 Go 信令服务：生成随机 token 与管道名，写入仅当前用户 ACL 的临时 `endpoint.json`（含管道名/协议版本/token/PID/过期时间；spike 放本地临时目录，不落仓库；记录文件 ACL）。
2. 用 PowerShell/自定义工具检查管道 DACL：尝试获取命名管道安全描述符/SDDL，确认仅当前用户与 SYSTEM；测试其他用户（若本机可构造）或无权限句柄被拒绝。
3. Electron main 读 `endpoint.json` 连接命名管道，首帧发送 `hello {token, role, clientName, protocolVersion}`：
   - 正例：`controller` 握手成功；`ui` 角色连接成功（如需同时复用 main，使用独立连接/消息类型并记录）；
   - 负例：错误 token、缺失 token、错误 `protocolVersion`、超时未 hello、重复 `controller`、非当前用户连接（如可测）、`ui` 调用 `webrtc.createOffer`、`controller` 发送 `ui.decision` 等跨角色请求；
   - 记录服务端/客户端错误与是否关闭连接，确认无 PeerConnection/DataChannel 被创建。
4. 预期证据：`pipe/` 下的 SDDL/ACL 输出、正负例结果表 `results.json`、脱敏日志；`endpoint.json` 样例（token 替换为 `<redacted>`）。

### 步骤 2：`webrtc.createOffer`/answer/ICE 信令流程

1. renderer 创建 `RTCPeerConnection({iceServers: []})`（按实验方案设置 `iceTransportPolicy`；不要配置任何 stun/turn URL），添加 `recvonly` 视频 transceiver（或按实测可用方式），创建 `ocu.control` DataChannel（`ordered: true`），调用 `createOffer`/`setLocalDescription` 等待 ICE gathering（或 trickle，按实验分别记录）。
2. renderer 经 preload 白名单把 offer SDP 交给 main，main 通过命名管道发送：
   `webrtc.createOffer {offerSdp}`；服务端校验角色/连接状态/过期，创建 Pion `PeerConnection`（无 STUN/TURN），设置 remote offer，生成 answer，返回 `{connectionId, answerSdp, expiresAt}`（**不返回 sessionId**）；后续 `webrtc.ice {connectionId, candidate}` 双向转发候选，`webrtc.close {connectionId}` 关闭。
3. 记录 `webrtc.createOffer` 请求/响应时间、`connectionId`、过期时间 TTL；测试：
   - 重复/并发 `createOffer` 行为（按实现约定拒绝/替换，记录）；
   - 过期 `connectionId`/offer（用专门缩短 TTL 的测试配置或等待过期；记录配置，不影响未来默认值）后提交 answer/ICE/后续操作被拒绝；
   - 非法 SDP、缺失字段、未知 `connectionId` 的错误码/行为。
4. 预期证据：`signaling/` 下的脱敏 JSON-RPC 消息序列、`timing.json`（createOffer 耗时、过期用例结果）、`connectionId` 关联记录。

### 步骤 3：ICE 候选实验与无外部流量验证（核心决策项）

> 不预设 loopback-only；按候选方案逐组实测并比较。

1. **候选观测**：对每组 Electron 启动参数/候选过滤策略，记录：
   - Chromium 本地候选（`icecandidate` 事件/offer SDP 中的候选）：类型（host/srflx/relay）、地址类别（loopback `127.0.0.1`/`::1`、本机接口 RFC1918/ULA/link-local、mDNS `*.local`、公网）、端口、协议；
   - Pion 候选（answer SDP / `OnICECandidate`）：同上，以及 `SettingEngine` 的 loopback/filter 配置（以 pinned Pion 版本实际 API 为准并记录代码位置/配置）；
   - ICE 最终选中的 candidate pair（安全日志/客户端 `getStats()` 的 `selectedCandidatePair`）与是否成功连通；
   - SDP 中不得出现 `stun:`/`turn:` 配置或 srflx/relay 候选（除非实验明确观察到并记录失败原因）。
2. **建议的对照方案**（至少尝试并保留结果，不要求都通过）：
   - A：默认 Electron（无额外开关）+ `iceServers: []`，观察是否出现 mDNS `.local`、能否连通、是否只走本机；
   - B：Electron 加 `--disable-features=WebRtcHideLocalIpsWithMdns`（通过 `app.commandLine.appendSwitch` 在 ready 前设置或实验配置），观察真实 host candidate；如使用，记录精确开关与安全评估；
   - C：Pion 仅提供/接受 loopback 候选（如 `SetIncludeLoopbackCandidate(true)` + 地址过滤，按实际 API），观察 Chromium 是否接受并选中 loopback；
   - D：允许 loopback + 本机接口 host candidate，但在 Pion 信令/候选层过滤所有非本机/公网地址（拒绝 srflx/relay/公网 IP），记录选中 pair 与实际流量；
   - 记录本机“允许集合”的明确规则（按地址类别而非只按接口名），例如：仅允许 `127.0.0.0/8`、`::1`、本机枚举接口的私有/link-local 地址，拒绝默认路由/公网地址；具体集合以本机实测 + ADR 为准。
3. **抓包/连接证明无外部流量**：
   - 开始前拍一次进程/连接基线：`Get-NetUDPEndpoint`、`Get-NetTCPConnection`（记录所有 Electron/main/renderer/Go PID 的端点；Chromium 多进程需按进程树捕获 PID）；
   - 抓包：优先 `pktmon`（需管理员；`pktmon start --capture ...` → 运行建连/5 分钟播放/控制测试 → `pktmon stop` → `pktmon etl2pcap`）或 Wireshark/Npcap（loopback 捕获需相应适配器/权限）；记录工具、过滤器、起止时间；
   - 分析：与本 spike 进程/端口关联的流中，目的/源地址只能落在被 ADR 允许的本机地址集合；不得出现 STUN/TURN 端口（3478/5349 等）、公网 IP、外部 DNS 查询或其他外联；应同时记录 Electron 页面无外部资源请求；
   - 若 `pktmon` 无法关联 PID 或本机无管理员权限：使用现有可用工具补充并明确标记证据限制；**证据不足不得判 PASS**。
4. 预期证据：`ice/` 下的方案矩阵（参数、候选列表、选中 pair、连通结果、SDP 摘要）、`pcap/` 下的抓包文件与脱敏 `flow-summary.md`、进程端点前后快照。最终选定方案写入 ADR-0001。

### 步骤 4：SDP `a=max-message-size` 与 64 KiB 控制上限

1. 在 offer 与 answer SDP 中分别解析并记录 `a=max-message-size:<value>`（若缺失也如实记录）；记录 SCTP 端口、`sctp-port`、DataChannel 协商参数。
2. 按协议要求计算应用层控制消息上限：`min(实测 max-message-size, 65536 bytes)`（UTF-8 编码后的帧大小）；测试双向、边界值：
   - 小消息（1 KiB、16 KiB）；
   - 接近上限：上限-1、上限、上限+1；
   - 64 KiB 边界（65535/65536/65537）与 `max-message-size` 本身边界（若大于 64 KiB，验证应用层仍拒绝 >64 KiB；若小于 64 KiB，验证采用更小值）；
   - 超限必须返回明确错误（如 `protocol/message_too_large`），不截断、不静默丢弃、不导致进程崩溃；记录 DataChannel 是否仍可用/是否被 SCTP 关闭；
   - 测试非法 UTF-8/非法 JSON 行与跨分片行帧解析（按 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md) 的行帧/UTF-8 规则）。
3. 预期证据：`control/max-message-size.json`（含 SDP 原文行、边界输入大小、结果、错误码/通道状态）、脱敏日志。

### 步骤 5：`ocu.control` 双向 JSON-RPC 2.0 与请求级取消

1. 在 DataChannel `ocu.control` 上使用可靠有序模式（`ordered: true`，不配置 `maxRetransmits`/`maxPacketLifeTime`），实现/测试 v0.1 定义的 JSON-RPC 2.0 行帧：
   - client→server 请求 + server→client 响应；服务端通知与客户端通知（含 `notifications/cancelled`、`notifications/turn-ended`）；v0.1 不发起 server→client RPC 请求，原生授权/确认由独立 `ui` 命名管道决策通道完成；并发不同 `requestId` 不串包、顺序与帧边界正确；
   - 通知（无 `id`）与错误响应（method not found / invalid params / 自定义错误）行为；
   - 大消息边界按步骤 4 复用；视频运行期间注入控制消息，验证控制/视频互不阻塞。
2. 请求级取消语义（对应 [`../12-mvp.md`](../12-mvp.md) §4.2 与 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md)）：
   - 排队取消：请求已到达服务端但尚未派发（用测试用延迟处理器/队列模拟），客户端发送 `notifications/cancelled {requestId}`；期望该请求被移除、不执行、**不回响应**；
   - 已派发取消：请求已派发（模拟一段异步工作），收到 `notifications/cancelled {requestId}` 后工作可完成但结果被抑制、不回响应、不重试；**不修改 stream/动作队列、不触发 held 释放**；
   - 取消不存在的 requestId、重复取消、取消后同 requestId 复用等边界（记录行为）；
   - 与动作级取消（`actions.cancel`/`control.stop`，不属 S1 完整实现范围，可用 stub 语义对照）区分记录。
3. 预期证据：`control/rpc-tests.json`、`control/cancel-cases.json`（各时点时间线）、脱敏线帧样例/日志、并发期间视频 rVFC 计数摘要。

### 步骤 6：Pion H.264 发送路径与时间戳/PLI→IDR

1. 准备测试码流：使用 H.264 Annex-B 访问单元（含 SPS/PPS/IDR/P 帧），分辨率至少覆盖 1280×720 与 1920×1080，30fps 时间基准；来源可为本地生成的 MF/编码工具输出（记录工具/版本/许可）或经审查的测试样本，**不下载来源不明码流**。如使用重复静态样本，必须记录其局限（重复同一 P 帧/IDR 与真实连续画面的差异）。
2. 实现/对比至少两条 Pion 发送路径（以 S1 结论为准）：
   - 路径 A：`TrackLocalStaticRTP`（或等价按样本写入 RTP 包的 track）+ 自建 H.264 packetizer（分片 FU-A、STAP-A/SPS+PPS 处理、marker 位置等）并显式控制每帧 RTP timestamp（90 kHz，30fps 步进 3000；处理 32-bit 回绕）；
   - 路径 B：`TrackLocalStaticSample` + Pion 内置 H.264 payloader/sample writer（如采用，验证其时间戳推进与取消/阻塞行为是否满足可控要求）；
   - 路径 C（按需）：自定义 `TrackLocal` 从有界队列读取样本、显式映射 frameId↔RTP timestamp，便于后续 `FrameMeta`/关键帧事件。
   - 记录：`TrackLocalStaticRTP`/自建 packetizer 与静态 sample/内置 packetizer 的差异（时间戳控制、阻塞/重试、重复样本、PLI 触发 IDR 的可行性、marker/FU-A/SPS-PPS 行为）；**这些差异尚未验证，必须实测**。
3. SDP/fmtp 与包行为：
   - 记录最终 negotiation 的 H.264 `a=rtpmap`（payload type）与 `a=fmtp`（`packetization-mode`、`profile-level-id`、`sprop-parameter-sets` 等，以实际出现为准）；确认与测试码流 profile/level 匹配；
   - 记录 RTP 包/RTCP 摘要或日志：timestamp 步进、marker、SPS/PPS 是否随 IDR/启动发送、FU-A 重组无缺片；首帧必须是 IDR（NAL type 5）；无 B 帧。
4. PLI→IDR：
   - Electron/接收端触发 PLI（例如接收端请求关键帧、通过丢包/重协商/Chromium 行为触发；记录实际触发方式，不依赖偶然）；
   - Pion 读取 RTCP PLI，映射为码流源“请求关键帧”，下一合适访问单元输出 IDR；
   - 记录 PLI 收到时间 → 下一个 IDR 发出时间 → Electron 端看到关键帧/画面恢复时间，确认延迟与最多允许的帧间隔，并验证 IDR 后画面恢复正常（无长期花屏/停帧）。
5. 预期证据：`h264/` 下的发送方案说明与配置、offer/answer SDP 的 fmtp 摘录、RTP/RTCP 摘要或日志、`pli-idr.json`（触发方式、时间戳/延迟、IDR NAL 验证）、所选 NAL 检查结果。

### 步骤 7：Electron `<video>` 真解码证据与 5 分钟稳定性

1. 最小 Electron 页面：
   - `pc.ontrack` 将视频轨绑定到 `<video autoplay muted playsinline>`（`srcObject = new MediaStream([track])`）；显示/记录 `videoWidth`、`videoHeight`、`readyState`、`video.error`；
   - `requestVideoFrameCallback` 循环：每帧记录收到时间（`performance.now()`/DOMHighResTimeStamp）、`mediaTime`、`presentedFrames`、`expectedDisplayTime`、`processingDuration`、`presentationTime`；持续到手动停止或 5 分钟结束；计算总帧数、窗口 FPS、相邻帧间隔 p50/p95/max、长间隔次数；
   - 用 `video.getVideoPlaybackQuality()` 记录 totalVideoFrames/droppedVideoFrames/corruptedVideoFrames（如可用）；记录 `app.getGPUFeatureStatus()`/相关 GPU 信息（如可用）以及可观察到的解码行为。
2. 运行矩阵：
   - 720p30（1280×720 或按样本实际，记录）× 5 分钟；
   - 1080p30（1920×1080）× 5 分钟；
   - 每轮前重新建立连接（或记录是否复用），开始时记录 `signal` 起点（管道收到 createOffer/开始信令）、DataChannel open、首个 rVFC 帧时间，计算 `signal_to_datachannel_ms`、`signal_to_first_frame_ms`；
   - 5 分钟期间同步执行步骤 5 的控制/取消消息注入（中等频率，记录次数），确认视频帧计数持续增长、控制响应正常；
   - 可选：短暂中断/PLI 测试后确认恢复，不替代连续 5 分钟门槛。
3. 资源采样：
   - 每 1–5 秒采样 Electron 各进程（main/renderer/gpu/utility）与 Go/Pion 进程的 CPU、WorkingSet/PrivateMemory（PowerShell `Get-Process` 或 `Get-Counter`），记录峰值/均值/趋势；记录测试前后系统可用内存；
   - 观察是否出现明显卡顿/花屏/黑屏/停止（画面内容可用测试图案或计时器验证变化，避免“假解码”误判；记录测试画面来源）。
4. 预期证据：`video/` 下每轮 `video-stats-720p30.json`、`video-stats-1080p30.json`、原始 rVFC 采样日志（可压缩）、`gpu.json`、`perf/process-samples.csv`、`decode-notes.md`（含视频画面可见性/是否存在卡顿的人工观察记录）。

### 步骤 8：过期/错误/安全负例与最终无外部流量复核

1. 覆盖：
   - 错误 token/缺失 token/协议版本不匹配/重复 controller/跨角色请求；
   - 过期 offer/`connectionId`、错误/未知 `connectionId` 的 ICE/close；
   - SDP 中无 STUN/TURN、ICE 配置无 STUN/TURN、运行中无 srflx/relay；
   - 超 64 KiB/`max-message-size` 控制消息拒绝且不截断；
   - 源/信令中不允许的候选被过滤（包括人为注入公网/不允许候选被拒绝或忽略）；
   - Electron 页面无外部资源加载/无任意导航（若最小宿主已配置 CSP/导航限制则验证；否则记录为 S1 范围外但已记录风险）。
2. 在完整 5 分钟播放+控制负载期间按步骤 3 再做一次进程端点/抓包复核，确认与基线一致：无外部地址/公网流量、无 STUN/TURN。
3. 预期证据：`negative/results.json`、`pcap/` 最终摘要与端点表、`gate-checklist.md` 条目更新。

---

## 6. 通过门槛

> 门槛依据 [`../12-mvp.md`](../12-mvp.md) §6 S1 与 [`../adr/0001-webrtc-pion-local-transport.md`](../adr/0001-webrtc-pion-local-transport.md)。数值中标注“暂定”的阈值在首次基线后写入 ADR-0001；但不得降低“真实解码且连续 ≥5 分钟”和“无外部流量”的硬要求。

| 编号 | 门槛 | 证据要求 |
| --- | --- | --- |
| G1 | 命名管道认证与角色 | token/DACL/hello/`controller`+`ui` 正例通过；错误 token、版本不匹配、重复 controller、跨角色请求、过期 offer/`connectionId` 全部按约定拒绝 |
| G2 | 候选策略与无 STUN/TURN | 无 `iceServers` STUN/TURN；候选集合/Electron 参数/允许集合已冻结；SDP、候选、选中 pair、抓包/端点证明无外部地址/公网流量、无 STUN/TURN 流量；抓包缺失视为未证明 |
| G3 | 消息上限 | 记录 offer/answer `a=max-message-size` 实际值；双向边界测试通过；应用层控制上限 `min(实际值, 64 KiB)` 生效，超限明确错误不截断 |
| G4 | `ocu.control` 行为 | ordered/reliable DataChannel；双向 JSON-RPC 2.0 行帧正确；排队/已派发请求级取消语义按 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md) 验证；控制负载下视频连续 |
| G5 | H.264 发送与反馈 | H.264 SDP `rtpmap`/`fmtp` 与码流匹配并记录；Annex-B 输入、时间戳 90 kHz 单调/步进正确、首帧 IDR、marker/FU-A/SPS/PPS 正确；PLI→IDR 闭环成立并记录延迟；发送路径（TrackLocal/packetizer/时间戳）已选定 |
| G6 | Electron 真解码 5 分钟 | 720p30 与 1080p30 各连续运行 ≥5 分钟：`videoWidth > 0`、`requestVideoFrameCallback` 帧计数严格递增、画面内容可见且持续更新；暂定硬门槛：平均解码 FPS ≥27，5 分钟内无单次 >500ms 帧间隔；若实测未达标，必须定位复测并在 ADR-0001 记录调整后的能力上限/验收阈值，不能直接判通过；不得出现致命 `video.error`/停帧 |
| G7 | 指标基线 | 记录 `signal_to_datachannel_ms`、首帧延迟、两分辨率 FPS/帧计数、最大帧间隔、CPU/内存采样；写入 ADR-0001 作为后续验收基线 |
| G8 | 证据与结论回写 | `artifacts/spikes/S1/` 证据完整、脱敏合规；ADR-0001 更新状态与具体参数/结论；相关设计/执行计划同步 |

> 若 1080p30 仅能部分通过而 720p30 全通过：必须按“失败/备选路径”处理并在 ADR 明确是否接受降级（例如能力声明上限 720p30），**不得**把 1080p30 写成通过。

---

## 7. 失败/备选路径

| 失败现象 | 备选路径（必须记录并回写 ADR-0001/设计） |
| --- | --- |
| loopback-only 无法连通（Chromium 拒绝/忽略 loopback 候选、mDNS 显示 `.local` 却无法配对等） | 评估允许本机接口 host candidate 但**仍禁 STUN/TURN**：Pion/信令过滤掉所有非本机/公网候选，实测选中 pair 并抓包证明路径不出本机；冻结允许集合与 Electron 参数，写回 ADR-0001 与 `01`/`12` |
| Chromium mDNS 混淆导致候选不可控 | 评估并记录启动参数（如 `--disable-features=WebRtcHideLocalIpsWithMdns`）的影响与安全理由；同时验证不产生 STUN/TURN/外部流量；若不可接受则评估其他候选过滤方式或替代 adapter |
| `a=max-message-size` 实际值过小或超限行为不稳定 | 采用实际值与应用上限的较小值（可能 <64 KiB），更新 `01`/`07`/`12` 的控制预算并同步协议文档；验证超限拒绝；若 SCTP 通道被关闭，评估重连/重协商需求（MVP 无重连，需明确错误处理） |
| Pion H.264 在 Chromium 无法解码/花屏/卡顿 | 按顺序排查 `fmtp`/profile-level-id/packetization-mode、payload type、SPS/PPS 携带与顺序、首帧 IDR、marker/FU-A、时间戳与时钟回绕、码流本身可解码性；对比 TrackLocalStaticRTP+自建 packetizer 与 TrackLocalStaticSample/自定义 TrackLocal。仍不通过则按 ADR 评估替换 WebRTC adapter（如 libwebrtc adapter），不改变协议/Core/helper IPC 契约；**不得用 DC open 或 fake 视频冒充解码通过** |
| PLI→IDR 未触发或延迟不可接受 | 检查 RTCP PLI 接收与 IDR 强制方式；若静态样本/编码源不支持即时 IDR，改用可控样本源/编码源或明确 GOP/恢复时延限制；在 ADR 记录实际行为与最大恢复时延 |
| 5 分钟运行出现卡顿/帧间隔尖峰/解码资源异常 | 记录触发条件（GC、电源计划、GPU 降频、控制消息负载、样本循环等），按受控变量复测；如仅高分辨率/特定条件不达标，明确降级上限并写能力限制；若仍失败则不通过，触发替换 adapter 决策 |
| 无法抓包/无管理员权限 | 补充进程端点、防火墙/WFP 审计、Electron 网络请求记录等证据；在 ADR 明确证据缺口，不宣称“已证明无外部流量”，必要时安排有权限的机器复跑 |
| 测试期间锁屏/分辨率变化/其他异常 | 该次运行作废，记录原因，恢复环境后完整重跑 5 分钟；不得拼接不同运行数据充当连续证据 |

---

## 8. 证据产物与记录格式

本地根目录：`artifacts/spikes/S1/`（**不提交仓库、不公开**；保存前做脱敏）。

| 路径 | 内容 |
| --- | --- |
| `run-meta.json` | 环境与运行元数据（见下方 schema） |
| `env/` | OS/会话/显示器/GPU/电源计划/版本/命令原始输出（脱敏） |
| `pipe/` | 管道 ACL/SDDL、握手正负例 `results.json`、脱敏日志 |
| `signaling/` | 脱敏 JSON-RPC 信令序列、createOffer/过期用例结果、时序 |
| `ice/` | 候选方案矩阵、候选列表、选中 pair、SDP 候选摘要、抓包分析前结果 |
| `pcap/` | 原始抓包（本地）、脱敏 `flow-summary.md`、进程端点快照 |
| `control/` | `max-message-size.json`、`rpc-tests.json`、`cancel-cases.json`、线帧样例（脱敏） |
| `h264/` | 发送方案配置、SDP fmtp 摘录、RTP/RTCP 摘要、`pli-idr.json`、NAL/时间戳检查结果 |
| `video/` | `video-stats-720p30.json`、`video-stats-1080p30.json`、原始 rVFC 采样、`gpu.json`、`decode-notes.md` |
| `perf/` | 进程 CPU/内存采样 CSV、系统信息摘要 |
| `negative/` | 错误 token/跨角色/过期/超限/外部候选拒绝等结果 |
| `gate-checklist.md` | 逐条门槛 PASS/FAIL/BLOCKED/NOT VERIFIED + 证据路径 + 命令/退出码 |
| `summary.md` | 结论、选定参数、失败/重试、待决策项、脱敏摘要 |

建议 `run-meta.json` 字段（字段值按实际填写，敏感项脱敏或留空）：

```json
{
  "spike": "S1",
  "startedAtUtc": "2026-12-15T00:00:00Z",
  "finishedAtUtc": "2026-12-15T00:00:00Z",
  "gitCommit": "<commit>",
  "workspace": "experiments/s1",
  "os": {"product": "Windows 11", "build": "26220", "interactiveDesktop": true},
  "display": {"monitors": 2, "primary": {"width": 0, "height": 0, "scalePercent": 0, "hdr": false}},
  "gpu": [{"name": "RTX 4080 Laptop GPU", "driver": "<version>"}, {"name": "Intel UHD Graphics", "driver": "<version>"}],
  "powerPlan": "<name-guid>",
  "versions": {
    "go": "go1.26.1 windows/amd64",
    "pion": "<pinned version>",
    "node": "v24.11.0",
    "npm": "11.6.2",
    "electron": "45.7.0",
    "chromium": "<from process.versions>"
  },
  "commands": [{"step": "step-6", "command": "<cmd>", "exitCode": 0}],
  "result": "PASS|FAIL|BLOCKED|PARTIAL"
}
```

`summary.md` 必须包含：选定候选策略与 Electron 参数、允许候选集合规则、`a=max-message-size` 实际值与采用的控制上限、Pion/依赖版本、H.264 packetization/时间戳/PLI 方案、5 分钟运行结论、延迟/FPS/最大帧间隔/CPU/内存基线、无外部流量证据索引与缺口、失败/重试记录、结论回写清单。

---

## 9. 结论回写位置

- **主决策记录**：[`../adr/0001-webrtc-pion-local-transport.md`](../adr/0001-webrtc-pion-local-transport.md)
  - 更新状态（通过：`Accepted for MVP`；否则保留 `Proposed` 或按决策修订）；
  - 回写：允许候选集合规则与 Electron 启动参数、Pion/辅助库精确版本与许可、H.264 发送路径/时间戳/PLI→IDR 方案、`a=max-message-size` 实际值与控制上限、Electron 参数与安全边界、5 分钟解码/性能基线（含最大帧间隔阈值）、无外部流量证据摘要；
  - 未通过时写明备选路径决策（候选策略调整 / 替换 WebRTC adapter）及后续验证项。
- **协议/设计同步**：
  - [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md)：若消息上限、错误码或行帧/取消边界实测需要补充（规范性来源）；
  - [`../01-session-core-and-protocol.md`](../01-session-core-and-protocol.md)：ICE 候选集合、Electron 参数、`webrtc.*` 行为与限制；
  - [`../02-media-pipeline.md`](../02-media-pipeline.md)：若 packetization/时间戳/PLI→IDR 结论影响媒体管线描述；
  - [`../12-mvp.md`](../12-mvp.md)：§6 S1 结论/参数、§4.1、§7.1 验收条件与基线阈值（如最大帧间隔）；
  - 必要时同步 [`../11-design-review.md`](../11-design-review.md) 中 N7/N10 等条目的验证状态（若文档维护规则允许）。
- **执行计划/基线**：按 [`../../../PLANS_GUIDE.md`](../../../PLANS_GUIDE.md) 在 `docs/exec-plans/`（相对路径 `../../../exec-plans/`）更新/建立 execution plan，写入可执行命令、退出码、证据路径、回归阈值；`summary.md` 只留指针与脱敏摘要。
- **仓库文档/历史**：同步 [`../../index.md`](../../index.md)、相关 `ARCHITECTURE`/`SECURITY`/`QUALITY_SCORE`（按需），按 [`../../../HISTORY_GUIDE.md`](../../../HISTORY_GUIDE.md) 记录 history（遵循 [`../../../REPO_COLLAB_GUIDE.md`](../../../REPO_COLLAB_GUIDE.md)）。

---

## 10. 清理与安全注意事项

1. **结束清理**：
   - 停止并确认退出 Electron（含 renderer/gpu/utility 子进程）与 Go spike 进程；确认无残留 PeerConnection/监听端口/管道；删除本次临时 `endpoint.json` 与 spike 临时目录；验证无残留 UDP/TCP 连接；
   - 停止抓包工具并保存/脱敏产物；若临时添加过防火墙/系统设置立即恢复；恢复之前临时修改的电源/休眠设置（`powercfg /change` 对照初始值）；
   - 如需保留实验分支，仅保留代码/锁文件；`artifacts/spikes/S1/` 保持未跟踪或移出仓库；不提交 `node_modules/`、原始抓包、SDP、token、截图。
2. **安全边界**：
   - 不关闭 Windows Defender/防火墙，不添加持久宽松规则；不要为方便测试把 `iceServers` 配成公共 STUN/TURN（本 spike 明确禁 STUN/TURN）；
   - Electron 测试宿主保持 `contextIsolation: true`、`nodeIntegration: false`、严格 CSP、禁任意导航；token/管道只在 main，preload 只暴露最小消息白名单；页面不加载远程内容；
   - 不打印 token/密码/个人路径到共享文档；`endpoint.json` 仅当前用户 ACL；管道 DACL 仅当前用户+SYSTEM；不在命令行明文传 token（如实现方式需要传递，记录并评审是否符合后续设计）；
   - 不把本机网络接口地址、主机名、MAC、SID、用户名写进提交文档；不提交原始 pcap/SDP/截图；
   - 如使用管理员权限抓包，仅用于抓包并在结束后关闭；不要在未授权企业设备上更改网络/安全策略。
3. **可重复性**：重跑前确认没有旧进程占用管道名/端口/GPU，重新生成 token/管道；每次 5 分钟测试用新的 `run-meta`/输出子目录，不覆盖历史失败记录。
