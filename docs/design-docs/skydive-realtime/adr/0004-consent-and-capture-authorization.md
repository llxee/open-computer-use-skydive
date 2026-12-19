# ADR-0004：采集授权与受保护目标确认

- 状态：`Accepted for MVP`
- 日期：2026-12-15
- 关联：[`../12-mvp.md`](../12-mvp.md) §4.4、[`../06-safety-and-consent.md`](../06-safety-and-consent.md)、[`../11-design-review.md`](../11-design-review.md) P0-5/P1-13/N5/N8

## 背景

采集本地屏幕与执行受保护目标上的动作都需要真实本地用户授权，模型参数、客户端请求或 renderer DOM 都不能自报批准。旧设计把采集指示/确认面板放在 helper chrome（阶段 4/5），但 MVP 的 media.start 依赖这些 UI 会产生阶段倒置；设计评审因此把授权与确认 UI 前移到 Electron main，并要求采集 grant 与动作确认在协议与信任边界上都不可被客户端伪造。

## 决策

1. **采集授权（pipe-only 决策）**：`media.start` 不接受任何客户端/模型提供的授权标识。无内存 `CaptureGrant` 时，Core 通过认证命名管道向 `ui` 角色发 `ui.captureConsent {requestId, sessionId, epoch, scope, message}`；Electron main 弹**原生模态对话框**，说明将采集主显示器、显示采集指示、可随时停止；main 经同一管道回 `ui.decision {requestId, decision:"allow"|"deny"|"cancel"}`。Core 校验 requestId/角色/未过期后写入内存 `CaptureGrant {sessionId, epoch, scope(primaryMonitor)}`；拒绝/取消/超时/关闭不启动采集。grant 不落盘、不经 renderer/模型；MVP 仅接受 `primaryMonitor`。
2. **受保护目标确认**：`SafetyGate` 做确定性不变量 deny + 本地只读配置 `protectedTargets` 精确匹配（进程名/窗口类/标题）命中确认；可选对 Shift+Delete 等组合做确认。命中后创建一次性内存挑战：高熵 `consentId` + `nonce` + TTL 60s + canonical `actionDigest`。
3. **Digest 绑定**：canonical JSON + SHA-256/HMAC 覆盖 `sessionId, epoch, snapshotId, observationRevision, geometryRevision, actionSeq, actionId, type, normalizedTarget, normalizedParams, targetIdentity`；排除 `sessionRevision`、`nonce`、`expiresAt`、展示文案。`type_text`/`set_value` 正文等敏感参数不直接对裸值哈希，使用 runtime 进程启动时生成、不落盘不写日志的临时 HMAC key，或只记录长度/类型；展示给用户的 summary/target/impact 必须由同一 normalized action 生成且不回显敏感值。
4. **确认通道**：Core 经 `ui` 管道发 `ui.confirm {requestId, consentId, actionId, summary, target, impactPreview, expiresAt}`，Electron main 原生对话框只提供“允许一次/拒绝”；renderer 只收提示性 `notifications/consent.required`，没有批准能力；`consent.required` 不携带可自批 token。
5. **执行前重校验**：批准后、实际派发前重新解析目标身份/焦点/几何/快照并重算 digest；任何变化返回 `safety/consent_stale` 不执行；批准一次性消费；拒绝/关闭/超时 → `denied/not_started` 并按策略暂停/取消该 stream 后续。停止入口、`control.pause`/`stop`、`session.stop`、断连立即取消挑战。
6. **MVP 范围**：不做 Windows Hello、helper 本地确认面板、宿主 `policy.evaluate` policy hook、广谱启发式文本规则（external_send/payment/CAPTCHA 等留待阶段 5 校准；CAPTCHA/2FA 明确转 deny 或用户接管）。MVP 无物理输入监控/接管，`awaiting_consent` 期间媒体可继续。
7. **受保护应用诚实报告**：Windows 目前没有现成的受保护应用 denylist；MVP 至少内置最小常见密码管理器进程/窗口特征，并在能力与 limitations 中如实说明，不声称继承 macOS denylist。

## 后果

- **正向**：批准只可能来自本地可信进程与本地管道角色，模型/客户端/renderer 均无法伪造；digest 绑定观察上下文避免无关 `sessionRevision` 变化误失效；采集与动作确认都集中到 Electron main 原生 UI，避开 helper chrome 阶段倒置。
- **代价**：Electron main 必须实现模态对话框、管道决策通道与采集指示；MVP 仅单一参考宿主，其他宿主需后续实现同等通道；受保护目标列表在 MVP 较小。
- **风险**：原生对话框与采集画面是否重叠被 WGC 捕获需联调验证；管道角色/requestId 校验缺陷可能导致伪造决策；HMAC/digest 若 Go/TS 实现不一致会导致误拒。需在 M3 用共享测试向量与篡改用例覆盖。

## 备选方案

- **模型/客户端传 `approved`/consentId 授权**：与“模型不参与批准”根本冲突，拒绝。
- **helper chrome 本地面板/Windows Hello 作为 MVP 前置**：阶段倒置且增加原生 UI/认证范围，后置到阶段 5。
- **接受任意 form/sessionRevision 绑定确认**：会导致无关队列/媒体变化使批准误失效，不采用。
- **MVP 依赖 macOS 式受保护应用 denylist**：Windows 端当前不存在，不能虚报；改为最小内置列表 + 诚实能力报告。

## 验证 / 后续

- M1/M3 验收：无 grant 触发 main 原生框、拒绝/超时/关闭不采集；批准后指示可见、grant 仅内存；受保护目标弹窗拒绝/超时无输入；批准仅一次；重放/重复响应/跨 session/epoch 失败；目标变化返回 `safety/consent_stale`；伪造批准参数无效；无关 `sessionRevision` 不使确认失效；renderer 无法应答；digest Go/TS 向量一致。
- 后续阶段 5 补 Windows Hello、helper 面板、policy hook 与更完整受保护应用列表时，需修订本 ADR 或新开 ADR，并保持 pipe-only 决策与一次性挑战语义。
