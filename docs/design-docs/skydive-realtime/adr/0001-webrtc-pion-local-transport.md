# ADR-0001：本机 WebRTC 传输采用 Go 内嵌 Pion

- 状态：`Proposed — pending S1 spike`
- 日期：2026-12-15
- 关联：[`../12-mvp.md`](../12-mvp.md) §6 S1、[`../01-session-core-and-protocol.md`](../01-session-core-and-protocol.md)、[`../02-media-pipeline.md`](../02-media-pipeline.md)

## 背景

MVP 需要在单机 Electron 参考宿主与 Go runtime 之间同时传输高带宽视频和可靠控制消息。仓库现有 Windows 主程序是 Go，新增一套 C++/libwebrtc 栈会引入独立网络状态机、构建链与 ABI 维护成本，并让协议/会话状态分散到两个进程。同时，本机链路不需要公网穿透，但仍必须证明“无外部网络流量”，不能只靠口头约定。

## 决策

1. **Go runtime 内嵌 Pion**：由 Go 侧持有 `PeerConnection`、DTLS/SCTP、DataChannel、RTP 打包与 RTCP 反馈（PLI 等）。Helper 不持有 PeerConnection、不解析 SDP、不接触网络。
2. **helper 只负责采集与编码**：helper 通过 `control`/`media` 命名管道把 Annex-B 访问单元与关键帧/时间信息交给 Go；Go 负责 RTP 发送与时间戳映射。
3. **仅本机 WebRTC**：禁用 STUN/TURN；不把“仅 loopback”写死在实现里，而是先由 S1 实测 Chromium/Electron 在无 STUN/TURN 下的行为，冻结允许的本机候选集合（如 loopback 与/或本机接口 host candidate，并过滤所有非本机地址）。最终允许集合与 Electron 启动参数写回本 ADR。
4. **信令与连接标识**：命名管道负责握手与 SDP 交换；`webrtc.createOffer` 只返回 `connectionId` + `answerSdp` + 过期时间，`sessionId`/`epoch` 由 DataChannel 上的 `session.start` 返回。
5. **通道与消息上限**：MVP 只有一条可靠有序 `ocu.control` DataChannel 和一路 H.264 视频轨（客户端 `recvonly`），无 `ocu.events`/`ocu.blob`。控制消息上限取 SDP `a=max-message-size` 与 64 KiB 的较小值，超限明确拒绝不截断。
6. **媒体互通参数**：视频采用 H.264，S1 必须验证 SDP `a=fmtp`（profile-level-id、packetization-mode 等）、Annex-B 输入、90 kHz RTP 时间戳映射、PLI→helper 请求 IDR 的闭环，以及 Electron `<video>` 真实解码；全过程抓包/日志证明无外部地址流量。
7. **失败切换边界**：若 S1 证明 Pion 无法达到门槛，只替换 `internal/transport/webrtc` adapter（评估 libwebrtc adapter 等方案），不改 Session Core、协议或 helper IPC 契约。

## 后果

- **正向**：单一 Go 进程掌控协议、会话与网络状态；helper 保持无网络、职责简单；Pion 为纯 Go，便于交叉编译、测试与 SBOM 记录；出现互通问题时替换面被限制在 transport adapter。
- **代价**：需要自行验证 Pion 与 Chromium 的 H.264 fmtp、时间戳与反馈行为；缺少 libwebrtc 的成熟拥塞控制与自动重传策略，MVP 以固定码率/参数为准；Pion 依赖需纳入许可与 SBOM。
- **风险**：Chromium 的 mDNS/候选收集或 loopback 策略可能阻断连接；SCTP 实际 `max-message-size` 可能低于预期；PLI/IDR 或时间戳映射不正确会导致花屏或解码停滞。以上均由 S1 阻断门槛兜底。

## 备选方案

- **C++ libwebrtc 或独立 adapter 进程**：互通成熟，但带来大型构建链、二进制体积、许可/SBOM 与跨进程状态同步成本；仅在 S1 失败时评估。
- **自研 UDP/QUIC 或命名管道传视频**：失去浏览器原生解码与标准反馈机制，且违背“浏览器/Electron 可直接消费”的目标。
- **写死 loopback-only**：看似安全，但未验证 Electron/Chromium 行为，可能直接阻断首要链路；改为 S1 证据冻结候选集合。

## 验证 / 后续

- S1 必须产出：可用候选策略与 Electron 参数、`a=max-message-size` 实测值、H.264 fmtp/Annex-B/时间戳/PLI→IDR 验证、DataChannel 双向 JSON-RPC 与取消验证、连续解码 ≥5 分钟证据、延迟/CPU/内存基线、无外部流量的抓包/日志证据。
- S1 通过后把状态改为 `Accepted for MVP` 并回写具体参数；不通过则按 §6 调整候选过滤或切换 adapter，并新开/修订 ADR。
