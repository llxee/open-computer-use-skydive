# 设计评审：Skydive 形态实时运行时

> 状态：2026-12-15 评审记录；评审对象为 [`README.md`](README.md) 与 `01`–`10` 详细设计，以及对上游 [`../skydive-realtime-computer-use.md`](../skydive-realtime-computer-use.md) 的落地一致性检查。本轮仅修订文档，不改运行时代码。
>
> 评审方式：主 agent 逐项核对，加上两个独立只读 subagent 的交叉检查——`explorer` 核对真实代码/构建/测试/环境事实（`ses_d8606e0a9ffeiS1eniRNBO7TLc`），`oracle` 对协议、状态机与安全边界做架构审查（`ses_d8606e2e4ffeLkWO4n0PmzDqyM`）。事实冲突时以直接代码证据为准（例如 Windows 受保护应用 denylist 现状）。
>
> **2026-12-20 设计北极星澄清（不改变本评审结论与冻结范围）**：项目目标是让 LLM 像真人一样用真实键盘/鼠标操作电脑（含组合键、桌面鼠标开窗、显示器画面观察）；窗口/元素解析 + UIA 观察是当前快速可靠的**子集加速器**并继续保留优化，不是产品边界或最终目标。评审中对 MVP/协议的收窄是分阶段安全落地与冻结纪律，不表示真人式操作不重要；后续 M-6/M-7/H-8/批量动作按显式能力协商、受保护确认、UIPI/接管与诚实 `unavailable` 推进，当前实现仍未支持这些扩展。

---

## 1. 结论

**方向与职责边界成立；当前详细设计“有条件进入 MVP”，不能按原阶段 2 范围直接全量开工。**

具体判断：

1. **长期架构成立**：独立 `runtime serve` 作为单实例控制面、side-by-side 原生 helper 负责采集/渲染/输入、WebRTC 承载媒体+数据通道、保守 PowerShell bridge 迁移、单一执行器、取消不重放、默认不落盘、能力诚实上报，这些边界合理，与仓库现状兼容。
2. **协议契约存在多处相互矛盾**：全局 `revision` 同时承担视图同步、目标新鲜度和确认摘要失效；信令 `sessionId` 与 `session.start` 冲突；`notifications/cancelled` 与动作级取消混用；请求/动作序号混用；采集授权字段自相矛盾；确认 UI 输入与物理接管冲突。这些问题会让实现按不同理解分叉，必须先冻结 v0.1 协议并补双端一致性向量。
3. **阶段 2 范围过大**：窗口/显示器/虚拟桌面采集、DXGI、HDR→SDR、混合 DPI 多屏、ABR、覆盖层像素排除、编码与 Pion 视频轨同时做，风险不可控。MVP 必须收敛为“主显示器 WGC + Media Foundation H.264 固定参数 + 单控制数据通道 + 现有 PowerShell UIA/posted 动作 + Electron 本地参考宿主”。
4. **原计划把一些关键模块放在后面，但依赖倒置**：
   - helper chrome/确认面板被阶段 2 依赖，却设计在阶段 4/5；MVP 改由 Electron main 原生对话框承担采集授权与确认。
   - 实时模式的 PowerShell `global` 注入与 helper held-input 镜像会形成双写竞态；MVP 直接剥离/禁用实时子进程的 global 输入能力，兼容模式保持现状，不先做错。
   - SQLite/journal/checkpoint 是阶段 5 才实现，但阶段 3 取消/确认需要审计语义；MVP 先用内存记录与结构化 stderr 日志。
5. **旧路径零重构原则必须前置**：MVP 在现有 Go 模块新增 `runtime serve` 路径，直接复用 `prewarmedBridge`/`runPowerShell`/`psRequest`/`psResponse`，不先做 `01 §3` 所写的全量 `main.go service` 抽包，以免早期引入兼容回归。

有条件进入 MVP 的前置门槛：**冻结 v0.1 协议（ADR-P）+ 完成 S1（Electron/Chromium ↔ Pion 本机 WebRTC）与 S2（WGC→D3D11→MF H264→IPC→Pion 视频）两个阻断级 spike（ADR-001/002）**。详见 [`12-mvp.md`](12-mvp.md)。

---

## 2. P0 问题（必须修订后才可冻结协议）

| 编号 | 问题与证据 | 裁定 | 处理 / 位置 |
| --- | --- | --- | --- |
| P0-1 | 全局 `session.revision` 随队列/媒体/覆盖层变化，也随动作受理变化，却同时被 `03` 用作目标陈旧判断、被 `06` 纳入确认摘要，正常动作和确认会立即自失效 | 成立；必须拆分版本语义 | `session.revision` 只做客户端状态同步和 `expectedRevision` CAS；目标新鲜度用 `snapshotId` + `observationRevision` + `geometryRevision` + 目标身份/焦点/几何；确认摘要与失效绑定观察/目标上下文，不含通用 revision。已改 `README`、`01`、`03`、`05`、`06`、`07` |
| P0-2 | `webrtc.createOffer` 返回 `sessionId`，与数据通道 `session.start` 创建 session 冲突 | 成立 | 信令只返回 `connectionId` + `answerSdp` + 过期时间；`connectionId` 标识 PeerConnection，`sessionId`/`epoch` 只由 `session.start` 返回。已改 `01`、`09` |
| P0-3 | `04` 规定任何物理输入触发接管并取消 `awaiting_consent`，`06` 又要求 helper 确认面板接受用户点击；二者互斥 | 成立 | 统一规则：`awaiting_consent` 期间暂停常规鼠标/键盘 takeover 触发，确保用户操作确认 UI 不被误判；停止入口、显式 pause/stop、断连仍立即取消挑战；停止浮层点击按 trusted chrome 处理。MVP 不做 helper 面板，确认由 Electron main 原生对话框完成。已改 `01`、`04`、`06` |
| P0-4 | `actions.append.delta` 写成 UTF-8 字符串，又说会跨任意 UTF-8 字节分片；JSON 字符串本身已经是完整 Unicode 文本 | 成立 | `delta` 固定为合法 JSON Unicode 字符串（传输层帧拆分对 JSON 不可见）；服务端拒绝非法 UTF-8/孤立 surrogate；拼接后按换行解析。若未来需要原始字节分片另设 `encoding:"base64"` + `deltaBase64`，不得混用。已改 `01`、`03`、`10` |
| P0-5 | `media.start` 参数含“可选本地采集授权标识”，而原则要求模型/客户端不能自报采集同意 | 成立 | `media.start` 不接受任何客户端/模型提供的授权标识；Core 只认本地内存 `CaptureGrant`（绑定 session/epoch/scope），无授权时通过本地可信 UI 发起采集确认（`media=starting` 等待）或拒绝。MVP 由 Electron main 原生对话框 + 认证 pipe 决策通道完成，grant 只在内存。已改 `01`、`06`、`12` |
| P0-6 | 断连同时设 `execution=paused` 和 `recovering`，相位优先级使 `recovering` 不可达；`session.resume` 与 `control.resume` 语义重叠 | 成立 | `attachment` 增加 `recovering`，`execution` 去掉 `recovering`；断连为 `attachment=recovering` + `execution=paused(host_disconnect)`；`session.resume` 只重附传输且不改变执行/控制权；`control.resume` 只从 paused 恢复执行，要求 attached 与新观察。`capture_lost` 归 `media=degraded`。MVP 不支持重连，断连即结束 session。已改 `01`、`07`、`09` |

---

## 3. P1 问题（冻结前应修，多数已改）

| 编号 | 问题 | 裁定 | 处理 |
| --- | --- | --- | --- |
| P1-7 | `actions.append` 的 `seq` 同时被当消息序号和动作行号；`actionId` 写法不一致 | 成立 | 拆分 `appendSeq`（append 消息，从 0 连续）与 `actionSeq`（完整动作，从 0 连续）；`actionId=<streamId>:<actionSeq>`；`finish` 带 `finalAppendSeq`，重复 finish 幂等/冲突规则写入 v0.1。已改 `README`、`01`、`03`、`10`、`12` |
| P1-8 | 控制消息默认 1 MiB 可能超过 SCTP 实际 `max-message-size`；`ocu.events` 的“丢弃”描述与可靠传输矛盾 | 成立 | 控制上限取 SDP `a=max-message-size` 与配置的最小值（v1 默认 256 KiB，MVP ≤64 KiB）；`ocu.events` 丢弃只发生在应用发送队列/`bufferedAmount` 层，或改为可丢通道；超限走 blob 或明确错误；拒绝后客户端不得继续更高 appendSeq。已改 `01`、`07`、`10` |
| P1-9 | `overlay.clear` 无命令/版本语义，与 `annotate` 并发不确定；`cursor.settled` 未在 01 通知表；`overlay.anchorLost` 命名不一致 | 成立 | `overlay.clear` 增加 `commandId` + 可选 CAS `revision`；01 通知表补 `notifications/cursor.settled` 并对齐 `notifications/overlay.anchorLost`；方法/通知/事件/错误码对照表在 v0.1 协议规范中冻结。已改 `01`、`05` |
| P1-10 | 阶段 2 媒体范围过大 | 成立 | 阶段 2 拆为 2a MVP 主屏纵切和 2b 扩展；MVP 固定主显示器 WGC、MF H.264、30fps/长边 1920/4–6Mbps/2s GOP/无 B 帧/启动 IDR，不做多屏/HDR/ABR/音频/窗口捕获/覆盖层。已改 `02`、`10`、`12` |
| P1-11 | 单活动 session 与 `mcp --via-runtime`、只读诊断连接关系不明 | 成立 | 定义唯一 `controller` 角色；后续可加 `stdio-bridge`（受 session/epoch 约束，不创建 session、不批高危）和只读 `diagnostic`；MVP 删除 bridge 与只读诊断客户端，仅 Electron 参考宿主。已改 `01`、`09`、`12` |
| P1-12 | 浏览器无法直接访问 Windows 命名管道，`09` 仅模糊说宿主代理 | 部分成立（Electron 可行，浏览器需宿主） | MVP 明确 Electron 三进程边界：main 读 endpoint/token、连 pipe、转发信令、展示原生对话框与可见采集指示；preload 仅白名单；renderer 只拿 RTCPeerConnection/DataChannel/`<video>`/UI，无 Node、无 token、CSP、禁导航；浏览器直连仅在未来有本机宿主桥时提供。已改 `09`、`12` |
| P1-13 | 安全规则 v1（external_send/payment/CAPTCHA）依赖启发式 UI 文本，易误报；CAPTCHA/2FA 不应仅 confirm 后自动继续 | 部分成立 | 长期规则需要真实 fixture 校准；`risk.captcha_2fa` 改为 deny/转用户接管，不自动求解。MVP 只保留确定性不变量 deny + 本地配置 `protectedTargets` confirm（以及可选 Shift+Delete 组合 confirm），无广谱文本规则/policy hook/Windows Hello。已改 `06`、`12` |
| P1-14 | 实时模式下 PS `global` 注入与 helper held-input 镜像双写竞态，可能残留按键 | 成立，阻断级 | 不要让两个输入者共享 held 状态：长期设计必须由 helper 成为唯一物理/全局注入者，或实时模式禁用 global；MVP 选择后者——实时子进程剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS` 并在动作校验层拒绝所有 global 方法/参数；兼容模式保持 PS 现有行为。已改 `04`、`12` |
| P1-15 | SQLite/journal 在阶段 5 才实现，但阶段 3 取消/确认需要记录 | 部分成立 | 阶段 1–4/MVP 使用内存 `Journal`/`ConsentBroker`/Checkpoint 接口与结构化 stderr 日志；SQLite/resources/DPAPI/持久化恢复在阶段 5 接入同一接口，不提前引入数据库依赖。已改 `07`、`10`、`12` |
| P1-16 | 恢复状态粒度不明确（`accepted/resolving/executing` 混在一起） | 成立 | 恢复矩阵：未派发的 accepted/resolving/awaiting_consent/queued → `cancelled`/`interrupted` + `delivery=not_started`；已调后端且无法确认的 executing → `interrupted` + `delivery=unknown`；已确认 delivered 保留；永不自动重放。已改 `07`、`12` |
| P1-17 | 命名/拼写不一致（`commandId` vs `command_id`、`UIPI 拼写笔误`、`chunk` 标题等） | 成立 | 协议 JSON 用 lowerCamelCase（`commandId`、`sessionId`、`appendSeq`、`actionSeq`、`snapshotId`、`geometryRevision`、`expectedEpoch`、`expectedRevision`）；SQLite 列用 snake_case 并映射测试；RPC 方法用点分 lowerCamelCase，通知用 `notifications/<domain>.<event>`，错误码用 `<namespace>/<snake_case>`；已修 `UIPI 拼写笔误`、`chunk` 标题。已改 `04`、`05`、`07`、`12` |
| P1-18 | 现有 Windows 快照没有 `snapshotId`/结构化 `pid`/窗口几何摘要，实时动作目标却依赖 `snapshotId` | 成立 | 新增实时观察方法 `observe` 返回紧凑结构（含 `snapshotId`、`observationRevision`、`geometryRevision`、窗口/PID/几何、元素数组，无图片），不改变旧 `get_app_state`/旧工具输出/schema；实时动作只接受该 `snapshotId`；旧兼容路径仍使用现有 latest snapshot 语义。`elementPath` 不进入 MVP。已改 `03`、`12` |

---

## 4. Oracle 新发现（N1–N13，已纳入结论）

| 编号 | 级别 | 发现 | 处置 |
| --- | --- | --- | --- |
| N1 | P0 | `epoch` 语义矛盾：有时说每次恢复新 epoch，又说重连保留待确认 | 冻结为：`epoch` 是 session fencing generation，只在新 `session.start`（或 runtime 重启后的新 session）生成；同活 runtime 内传输重连、pause、接管、确认拒绝、`control.resume` 均不改 epoch，只递增 `revision` 并清内存批准；`session.resume` 校验同 `sessionId+epoch` 返回同 epoch。MVP 无 resume，断连即结束。已改 `README`、`01`、`04`、`07` |
| N2 | P0 | 请求级取消与动作级取消混用 | 拆两层：①`notifications/cancelled`（请求级）只按 JSON-RPC requestId 移除未派发请求/抑制已派发响应，不改 stream/队列、不中途释放输入（沿用 `mcp_transport.go` 语义）；②`actions.cancel`/`control.pause`/`control.stop`（动作级）作用于 stream/会话队列，返回明确结果，按步骤边界停止并释放 held input。已改 `01`、`03`、`12` |
| N3 | P1 | 现有 PS 响应只有 `ok:false/error`，没有 stage/delivery | 长期给 `psResponse/ExecutionReport` 增加 `stage` + `delivery`；MVP 不改 PS：Go 适配层对写动作的错误/超时/坏 JSON 保守映射 `delivery=unknown`，只有 Go/Safety 预检拒绝为 `not_started`；不自动重试。已改 `03`、`12` |
| N4 | P1 | 流式调度需要线性化/明确背压与等待，SafetyGate 异步会乱序 | 固定流水线：解析→schema 校验→按到达顺序占位入队（分配 actionSeq/actionId）→单调度器队首做目标解析/取消检查/安全门→执行；传输读线程不等待 confirm/policy；背压拒绝后客户端不得发更高 appendSeq、须同号重试；MVP 只支持 `wait(duration)` 队首屏障或不做 wait 条件。已改 `03`、`12` |
| N5 | P1 | 确认摘要/nonce/敏感参数未定义清楚 | 两层绑定：高熵随机 `consentId` + 一次性内存挑战记录（含 nonce、TTL、digest）；`actionDigest` 覆盖规范化动作/目标/观察上下文，排除 nonce/expiresAt/createdAt/summary 及全局 revision；敏感参数（type_text/set_value 正文）不直接做裸 SHA-256，使用 runtime 进程启动生成的临时 HMAC key（不落盘/不写日志）或省略值/长度；用户展示 summary/target/impact 必须从同一 normalized action 生成。已改 `06`、`12` |
| N6 | P1 | 大截图 base64 放进控制通道不可承载 | 实时 profile 不把截图塞进控制通道：MVP 不实现 `ocu.blob`、不提供实时 `tools/call`；新增无图片 `observe`，画面由视频轨提供；长期大资源仅通过 blob/URI 引用。已改 `01`、`03`、`09`、`12` |
| N7 | P1 | 仅 loopback ICE 与 Electron/Chromium 行为未验证，可能阻断首要链路 | 作为 S1 阻断 spike；文档不再预设严格 loopback-only，改为：禁 STUN/TURN，候选集合需本机环回/本机接口 host candidate 并过滤非本机地址，最终允许集合与 Electron 参数由 S1 实测写回 ADR-001；抓包确认无外部地址流量。已改 `01`、`12` |
| N8 | P1 | 采集授权/指示器依赖阶段 4/5 helper chrome，阶段倒置；helper 重启前旧进程未回收 | MVP 将采集授权对话框与可见采集指示器放 Electron main（托盘/窗口指示），不走 helper chrome；helper 生命周期先 TerminateProcess 并等待旧进程/管道/窗口退出再重启，重启不自动恢复采集。已改 `02`、`09`、`12` |
| N9 | P1 | runtime 强杀时 Job KILL_ON_JOB_CLOSE 直接杀 helper，held input 释放无法保证 | 承认该残余风险，不把 Job Object 当释放机制；MVP 不启用物理输入监控/全局注入/held input（消除风险）；长期需要独立释放守护或明确残余风险与人工检查，另立 ADR。已改 `04`、`12` |
| N10 | P1 | FrameMeta 与 RTP 时间戳/PLI 在 Pion 的发送路径未定 | 作为 S1/S2 验证项：固定使用可控 timestamp 的 Pion 发送路径并记录 frameId↔RTP timestamp 关联；关键帧/范围/几何/中断等关键事件走控制通道，events 仅可丢延迟统计；MVP 只验收视频连续解码与固定范围，不承诺逐帧元数据强关联。已改 `02`、`12` |
| N11 | P2 | commandId/finish 幂等边界未定义 | 冻结：请求摘要先过 schema + 默认值规范化，排除 commandId 自身；缓存作用域 `sessionId+epoch`，至少保留到 session 结束（终态保留 stop tombstone）；同 ID 在途重复立即返回 `session/command_in_flight`（不等待）；`finish` 按 `streamId+finalAppendSeq` 幂等；streamId/actionId 作用域含 session+epoch。详见 `13` §7 |
| N12 | P2 | 方法×状态权限矩阵缺失，媒体在不同暂停/确认/接管状态下的行为不一致 | v0.1 协议规范附方法×状态权限表和统一媒体状态机；`capture_lost` 默认 `media=degraded` 不自动暂停执行；`awaiting_consent` 期间媒体可继续，但原生对话框/指示的像素排除必须由 S2 实测裁定，不能预设。详见 `13` §4/§10、`12` §8 |
| N13 | P2 | 验收标准不够可执行 | MVP 验收必须给出命令/退出码/条件与真实 Electron 解码证据（`videoWidth > 0`、`requestVideoFrameCallback` 连续帧计数、最大帧间隔阈值在 spike 后写成基线），并在交互式 Windows runner 上执行；见 `12-mvp.md` §7。已改 `10`、`12` |

---

## 5. 代码事实核对与遗留风险

- **`go` 不在当前机器 PATH**（`.go-version` 为 1.26.1）；VS 18 / MSVC 14.51 / CMake / Windows SDK 10.0.26100 已装但不在默认 PATH；Win11 26220 交互桌面、双显、RTX 4080 + Intel UHD；具备 spike 条件，但构建链尚未验证。
- 现有 Windows smoke 脚本与 `.github/workflows/windows-observation.yml` 需要把新 helper/Electron/脚本路径纳入 CI，且真实媒体/Electron E2E 需要交互式桌面与 GPU。
- 当前 Windows Node 测试有既有红项（`ocu-config` 路径/权限、CLI fake-native shebang、REPL 子进程退出/EPIPE 时序）；M0 必须修复或显式平台过滤，不能把“既有红项”混入新功能验收。
- 现有 Windows 没有受保护应用 denylist（macOS 有）；`06` 已改为诚实标注，MVP 增加最小本地 `protectedTargets` 列表，不能声称“继承现有 Windows denylist”。
- `runtime.ps1` 动作后固定 `Sleep 120ms + Build-Snapshot`；MVP 实时动作路径需增加跳过 post-snapshot 的开关（legacy 默认不变），否则流式动作延迟和观测分离无法成立。
- Pion↔Chromium H.264 SDP 协商与 loopback-only candidate 已由 M0 fake track 闭环实测；实际 H.264 RTP 帧、PLI/IDR、时间戳映射、mDNS 默认行为和 SCTP `max-message-size` 仍未验证，是 S1 的阻断项。
- WGC/DXGI/Media Foundation 在混合 DPI、多屏、HDR、锁屏、DRM 上的行为需要真实 runner 验证；未通过前必须在能力报告标 `unavailable`/`degraded`，不得用 `PrintWindow`/CPU 截屏冒充连续媒体。
- helper 与 runtime 强杀后的键鼠卡键风险不可用 Job Object 消除；在 MVP 禁用 global/物理注入之前，不能用“held-input 释放 guardian”作为安全承诺。

---

## 6. 已修订文档清单

- `README.md`：文档地图加评审/MVP；epoch 语义；revision 职责；appendSeq/actionSeq/actionId；snapshotId additive 说明；安全绑定去除通用 revision；文档链接。
- `01-session-core-and-protocol.md`：connectionId/sessionId 分离、单 control owner、正交状态与 recovering/priority、session.resume vs control.resume、epoch 说明、ICE 候选表述、背压重试、取消两层、字段命名、bounded 控制消息。
- `03-action-scheduler.md`：delta Unicode 语义与 UTF-8 校验；appendSeq/actionSeq；观察/目标新鲜度；snapshotId additive；PS skip-post-snapshot；线性化流水线与背压重试。
- `04-input-takeover.md`：awaiting_consent 接管触发抑制；停止浮层 trusted chrome；普通接管不改 epoch；UIPI 拼写笔误→UIPI；MVP 不迁 global、PS 仍唯一权威且 one-shot 限制。
- `05-overlay-and-annotations.md`：overlay.clear 幂等/CAS；chrome 标题修正；通知命名对齐。
- `06-safety-and-consent.md`：绑定去全局 revision；nonce/consentId 与 HMAC 敏感参数；Windows denylist 现状；captcha_2fa 转接管；配置路径统一；awaiting_consent 接管暂停。
- `07-state-and-observability.md`：恢复状态/派发矩阵；camelCase/snake_case 映射；maxControlMessageBytes 262144；重连/控制恢复分离。
- `09-client-sdk-and-compat.md`：MVP Electron 三进程与 pipe 代理；connectionId；MVP 不做 TS 构建链/stdio bridge；Windows 10 tools 文案修正；READ_BACK no-op 说明。
- `10-delivery-testing-roadmap.md`：阶段 2a/2b 拆分；fixture/断连/Unicode 用例修正；Node 基线红项、go 工具链、workflow paths 补充。

（`02` 媒体和 `08` helper 的长期设计保持不变，但其范围以 `12-mvp.md` 的裁剪为准；`11`/`12` 为新增。）

---

## 7. 下一步决策清单

1. **冻结 v0.1 协议（ADR-P）**：产出 [`13-protocol-v0.1.md`](13-protocol-v0.1.md)（ADR-P 采用，见 `adr/0007-protocol-v0.1-freeze.md`）与 Go/TS 共用 JSON 向量；解决 P0-1–6、N1/N2/N5/N11/N12；明确 MVP 不支持实时 `tools/call` 与 blob。
2. **执行 S1/S2 spike（ADR-001/002）**：按 `12-mvp.md` §6 的门槛，先验证 Electron/Chromium ↔ Pion 本机视频/DataChannel 与最小 helper 媒体链路，再决定是否全量投入。
3. **写执行计划**：基于 `12-mvp.md` 的 M0–M4 建立 execution plan，列出精确命令、退出码、证据产物与负责人；M0 先解决工具链（Go 1.26.1、VS 环境引导）与既有 Windows Node 测试红项。
4. **保持旧路径不动**：所有 MVP 新增逻辑在 `runtime serve` 新路径和独立 Electron/helper 目录落地；兼容模式不启动 helper、不采集、不安装钩子。
5. **长期 ADR 后置**：SQLite（ADR-004）、原生 UIA worker（ADR-005）、Windows Hello/helper 面板（并入 ADR-006）、覆盖层/光标/标注、物理输入接管与独立 release guardian 不在 MVP 前阻塞，但进入下一阶段前必须各自补 ADR/runbook。
