# ADR-0007：冻结实时协议 v0.1

- 状态：`Accepted for MVP`
- 日期：2026-12-15
- 关联：[`../13-protocol-v0.1.md`](../13-protocol-v0.1.md)、[`../11-design-review.md`](../11-design-review.md)、[`../12-mvp.md`](../12-mvp.md) §4/§6、[`../01-session-core-and-protocol.md`](../01-session-core-and-protocol.md)

## 背景

设计评审发现旧详细设计在协议层存在多处相互矛盾（全局 `revision` 同时承担新鲜度/确认失效、信令 `sessionId` 与 `session.start` 冲突、取消语义混用、`appendSeq`/`actionSeq` 混用、采集授权字段自相矛盾、消息上限与 SDP 不符等）。若不在实现前冻结统一基线，Go 与客户端会按不同理解分叉，且两个阻断 spike 也无法验证稳定契约。规范性协议文本由独立文档 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md) 承载，本 ADR 记录冻结决定与边界。

## 决策

1. **采纳 `../13-protocol-v0.1.md` 为 v0.1 协议冻结基线**，profile 标识为 `io.opencomputeruse/realtime/v1`，MVP 实现其中最小子集；未实现字段/方法/能力必须明确 `unavailable`，不静默忽略。规范性字段、方法、错误码与权限表以该文档为准，ADR 不复制全文。
2. **关键冻结决定**：
   - **标识分离**：`webrtc.createOffer` 返回 `connectionId` + `answerSdp` + 过期时间；`sessionId`/`epoch` 只由 DataChannel 上的 `session.start` 生成。`connectionId` 标识 PeerConnection，`sessionId` 标识逻辑会话。
   - **版本拆分**：`sessionRevision`（协议字段 `sessionRevision`/`revision`）只做客户端状态同步与 `expectedRevision` CAS；目标新鲜度由 `snapshotId` + `observationRevision` + `geometryRevision` + 目标身份/焦点/几何决定；确认 digest 不纳入全局 revision。
   - **epoch 固定**：`epoch` 仅在新的 `session.start`（含 runtime 重启后新 session）生成；同一存活 session 的断连/重连、pause、用户接管、确认拒绝、`control.resume` 不改 epoch，只递增 revision 并清除一次性批准。MVP 无 resume，断连即结束 session。
   - **流式序号**：`appendSeq` 为 append 消息序号，从 0 连续；`actionSeq` 为完整动作序号，从 0 连续；`actionId=<streamId>:<actionSeq>`；`finish` 带 `finalAppendSeq` 与幂等/冲突规则。
   - **delta 语义**：`actions.append.delta` 固定为合法 JSON Unicode 字符串（非原始字节分片），服务端拒绝非法 UTF-8/孤立 surrogate；拼接后按行缓冲解析 NDJSON，残留半行在 finish 时标错且不补执行。
   - **观察接口**：新增无图片紧凑 `observe`，返回 `snapshotId`/`observationRevision`/`geometryRevision`/窗口、PID、几何与元素数组；实时动作只接受该 `snapshotId`，不改变旧 `get_app_state`/旧工具输出。
   - **两层取消**：`notifications/cancelled` 仅按请求 ID 取消未派发请求/抑制已派发响应，不改 stream/队列；`actions.cancel`、`control.pause`、`control.stop` 作用于 stream/会话队列，返回明确结果并按步骤边界释放。
   - **结果语义**：结果同时含 `status` 与 `delivery`（`not_started | delivered | partial | unknown`）；`partial`/`unknown` 禁止自动重放；写动作 PS 错误/超时/坏 JSON 保守映射 `delivery=unknown`。
   - **方法 × 状态权限**：协议文档附 `attachment`/`media`/`execution` 权限表与统一媒体状态机；`awaiting_consent` 期间媒体可继续，但原生确认 UI 是否入帧须以 S2 像素实测决定；`capture_lost` 默认 `media=degraded`。
   - **消息预算**：控制消息上限取 SDP `a=max-message-size` 与 64 KiB 的最小值；超限返回 `protocol/message_too_large`，不截断；MVP 无 blob 分块。
   - **幂等**：`commandId` 摘要先经 schema + 默认值规范化且排除自身；缓存作用域 `sessionId+epoch`，同 ID 在途重复立即返回 `session/command_in_flight`（不等待），不同摘要 `session/command_conflict`；`finish` 按 `streamId+finalAppendSeq` 幂等；streamId/actionId 作用域含 session+epoch。
   - **确认两层绑定**：高熵 `consentId` + 一次性内存 `nonce` 挑战（TTL 60s）+ canonical `actionDigest`（SHA-256/HMAC，敏感参数使用 runtime 临时 HMAC key），排除 `sessionRevision`/nonce/expiresAt/展示文案；批准一次性消费，执行前重校验，变化返回 `safety/consent_stale`。
   - **MVP 不做**：实时 `tools/call`、截图 base64、`ocu.blob`、`ocu.events`、重连/恢复、多 stream 抢占、`elementPath` 等；通知仅保留 MVP 列出的最小集。
3. **优先级**：若旧 `01`–`10` 与 `../13-protocol-v0.1.md` 冲突，以冻结协议与 `../12-mvp.md` 为准，并在实现/测试中按新约定。

## 后果

- **正向**：Go runtime、测试与 Electron 客户端有唯一协议基线；评审 P0/P1 与 N1/N2/N5/N11/N12 全部有确定落点；spike 与控制面开发可并行且不互相等待字段定义。
- **代价**：`13-protocol-v0.1.md` 成为持续维护的规范与共享向量来源；旧详细设计 `01`–`10` 中存在被 MVP 裁剪或覆盖的内容，阅读时需以评审与 MVP 为准。
- **风险**：协议文档与实现/测试向量若不同步仍会分叉；canonical JSON/HMAC 在 Go 与 TS 间差异会导致确认失败或误拒；若未来需要 blob/重连/实时 tools/call，必须显式扩展版本而不能私加字段。

## 备选方案

- **边实现边定协议**：已被评审证明会产生多处矛盾，拒绝。
- **把完整长期协议直接作为 v0.1**：包含 blob/events/重连/tools/call 等未验证能力，超出 MVP 且放大风险，不采用。
- **为 MVP 另发明简化 JSON 协议而不复用实时 profile**：会导致后续兼容断裂与双协议维护，不采用；改为冻结 v0.1 子集并明确 `unavailable`。

## 验证 / 后续

- 实现前必须补齐 Go/TS 共用测试向量并通过 `../12-mvp.md` §6/§7 门槛：CJK/emoji 分片与 JSON 转义、非法 UTF-8/孤立 surrogate、重复/缺口、取消四时点、stream finish 幂等、canonical digest/HMAC、目标过期/变化、超限拒绝、未协商 initialize 与旧工具输出不变。
- 协议后续变更必须新开 ADR 或升级协议版本（如 v0.2），同步更新 `../13-protocol-v0.1.md`/新规范、共享向量与能力声明；不得在本 ADR 冻结基线上静默改字段语义。
