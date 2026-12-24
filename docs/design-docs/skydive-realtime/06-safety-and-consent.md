# 安全门、人工确认与隐私边界

> 状态：详细设计基线（2026-12-15）。依赖：`01`（会话/协议/状态）、`03`（动作解析与目标身份）、`08`（原生确认面板/系统认证）。相关：`04`（接管）、`07`（journal/隐私）。
>
> 目标：在“模型决定动作”与“真实桌面副作用”之间增加可解释、fail-closed 的确定性安全层；高风险动作需要真实用户一次性确认；模型输出、网页内容和普通工具参数都不能自报批准。

> **MVP 边界**：本文保留长期的宿主 elicitation、helper chrome、Windows Hello、policy hook、广谱风险规则和 remembered scope 设计。MVP 只实现平台不变量、精确本地 `protectedTargets` 确认，以及主显示器采集授权；两者均由 Electron main 原生对话框通过认证 `ui` 管道处理。MVP 不使用 helper 面板、Windows Hello、宿主 policy hook、模型可见的批准凭据或基于关键词的广谱规则；具体协议以 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

> **2026-12-20 追加（待确认 UI 请求的取消关闭与 frame 门控，仅静态/单测）**：当待确认的 `ui.captureConsent`/`ui.confirm` 因用户/动作取消、超时、turn 结束、失效或 session 结束而解决时，runtime 在 v0.2 会话向 UI 发送 `ui.requestClosed {requestId, reason}`（能力 `ui.requestClosed:true`；`timeout`→`expired`、`cancelled`/`cancel_requested`→`cancelled`、`turn_ended`→`turn_ended`、`invalidated` 结束时→`session_ended` 否则→`invalidated`；显式 UI allow/deny/cancel 与 `ui_unavailable` 不发送；v0.1 不发送）。Electron 用 `clients/electron/src/ui-request-state.mjs` 校验闭合参数、记住有界 closed requestId（512 FIFO）并向 `dialog.showMessageBox` 传入 `AbortSignal`，收到通知后中止/清理对应原生对话框，并在排队入口、显示前、对话框返回后与发送决定前短路已关闭请求；runtime 仍消费 challenge 并以 `safety/consent_stale` 拒绝迟到决定，安全语义（一次性确认、目标/摘要重校验、fail-closed）不变且不扩大任何授权。H-8 方面，Electron 经 `ui.overlayProtection` 上报 7 个自有 overlay 表面的内容保护聚合状态；runtime 收到 `ok:false` 锁存 degraded 并扣留 v0.2 图片帧（`images/unavailable`、`reason:"overlay_exclusion_degraded"`）、清空图片缓冲/资源、抑制 image-tap 摄取并在 capabilities 追加 `overlay_exclusion_degraded`（severity `unavailable`）；恢复仅接受失败连接本身或失败连接断开后的新 UI 连接；未上报默认不降级，v0.1/legacy 不变。**限制**：真实 Electron 对话框中止与真实保护失败门控 E2E 本轮未运行（仅静态/单测）；若对话框忽略 AbortSignal 仍由 closed-id 集合与 runtime `safety/consent_stale` 兜底。详见 [`20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md`](../../histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md)。

> **2026-12-20 追加（H-11 历史显示器帧隐私与安全边界，仅静态/单测）**：历史帧完全为**内存-only**（不落盘、不录制/回放/DVR/导出、不跨 session），复用同一主屏采集路径与 `CaptureGrant`/采集指示器/受保护目标确认范围；不得用 window 请求绕过采集授权、暂停、受保护目标确认或安全桌面策略。默认 `historyWindowMs=30000`，设 0 可关闭窗口查询（返回 `history_disabled`/无帧，`latest`/`last_n` 仍可用）。生命周期清理已实现：`media.start`、configure 重建、确认恢复、`pauseCaptureForConfirm`、媒体丢失/降级、overlay fail-closed 保护门控、`media.stop`/session 结束清空缓冲与 chunk 资源；**新增 `control.pause` 清空 v2 图片缓冲与 chunk 资源（不递增 `geometryRevision`）**，paused/suppressed/degraded 期间抑制 helper image-tap 摄取。历史帧仅作视觉上下文，**永不作为动作授权、目标定位、坐标映射或动作校验依据**；几何版本低于当前版本的返回帧标 `staleGeometry=true` 与 `history_stale_geometry`。日志/指标/状态只含脱敏计数、时间戳、窗口毫秒、字节与降级原因，不含帧字节/图像内容/窗口标题/提示词。**限制**：本轮仅静态/单元验证，未运行真实 WGC ≥30s 历史 E2E、真实模型 window E2E 或历史帧自有 overlay 像素采样；原始 0 帧响应携带 `degradedReasons` 但 adapter 返回空 refs、backend 保持既有空结果语义（模型不单独看到原因码）。详见 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。

> **2026-12-20 追加（H-11 零帧窗口降级元数据回传的隐私与安全边界，仅静态/单测；收敛前文 0 帧限制）**：前文“原始 0 帧响应含 `degradedReasons` 但模型不单独看到原因码”的限制已由后续补丁收敛：能力 `media.images.pull.window.zeroFrameDegradedMetadata:true`（additive）已公布；adapter 实现 optional `ImageResultRuntime.RequestImagesResult` 返回响应级窗口元数据（非 window `Meta=nil`，`RequestImages` 行为不变），零帧窗口的 `degradedReasons` 清洗为小写 `[a-z0-9_]` token、每条 ≤64 字节、最多 16 条、去重保序（非法/超长/空丢弃）；backend 仅对零帧 `ImageWindow` 且降级或带原因时追加空 `Images` 的 `ContextImages`，其 `ImageMeta` 带防御性拷贝且 `json:"-"`（仅作模型上下文，不进状态事件/日志）；provider 渲染单行确定性有界文本元数据（无 `image_url`/伪造图片，`ImageMeta=nil` 保持旧行），工具描述与规则 8 明确零帧原因仅作视觉历史上下文、不得作为动作目标/坐标校验或屏幕内容证据、不无限重试。**不伪造帧、不递增 `ImagesReceived`、不改变动作/授权/受保护确认语义**；隐私边界不变：进入模型上下文的仅窗口毫秒、时间戳、降级布尔与受限原因 token，不含帧字节、图像内容、窗口标题、提示词或机器路径，仍内存-only、无录制/回放/DVR/落盘、无新增远程遥测/逐原因计数。**限制**：仅静态/单测，**无真实 WGC/真实模型/Electron E2E**；仅文本元数据行、无逐原因计数器/遥测/状态卡展示；重复相同空窗口重试守卫仍推迟；包装 adapter 未转发 `RequestImagesResult` 回退旧无元数据行为。详见 [`20261220-2355-skydive-h11-empty-window-degraded-metadata.md`](../../histories/2026-12/20261220-2355-skydive-h11-empty-window-degraded-metadata.md)。

> **2026-12-20 追加（H-9 摘要关闭与 H-10 overlay clear 的安全语义，仅静态/单测）**：H-9 `--thinking-summary off` 只隐藏 `thinkingSummary`（保留 `thinking` 阶段），摘要仍只来自 provider 真实 `reasoning_content`，不编造；结果 `limitations` 仅含固定代码 `thinking_summary_unavailable`（策略 `off` 或 `reasoning_effort=none`），不含提示词/推理原文/凭据，也不改变任何安全/确认门。H-10 模型侧 clear 只清除本地模型消息 overlay（含回复面板），结果 `status:"cleared"` 的 note 明确 `"local model overlay cleared; this does not confirm the user read, understood, agreed or replied"`；clear **绝不**代表用户已读/理解/同意/回复，不产生 `ui.confirm`/`ui.captureConsent` 决定、不批准受保护动作、不提交任何 OS 输入/held input；`clear:true` 与 message/graphics 混用在本地 normalization 拒绝（adapter 不发起 RPC），`delivered==0` 如实映射 `overlay/ui_unavailable` rejected/not_started；clear 仍计入每 turn 8 次消息上限。模型消息 clear 与标注文档 `overlay.clear`、`ui.overlayReply`→`notifications/user_reply` 分属不同通道，不能互相替代或绕过确认。**限制**：仅 Go/Node 单测，未运行真实 Electron/WGC/真实模型 E2E；既有 E2E 证据早于本次后续变更。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。

> **2026-12-20 追加（H-10 overlay 消息 id/revision 与幂等的安全边界，仅静态/单测）**：新增可选 `id`/`revision`/`idempotencyKey` 仅用于单条模型消息的更新与幂等重放，绝不代表用户已读/理解/同意/回复，不产生 `ui.confirm`/`ui.captureConsent` 决定、不批准受保护动作、不提交任何 OS 输入/held input；`clear:true` 仍拒绝与 message/graphics/id/revision/idempotencyKey 任一字段混用（provider/normalization/adapter/runtime 多层拒绝）。`duplicate:true` 仅表示幂等重放未产生新 overlay 通知；冲突结果 `overlay/revision_conflict`/`overlay/idempotency_conflict` 带匹配 ErrorCode 与有界 `currentRevision`/固定安全消息，不回显原始错误文本、幂等 key、摘要或请求正文；状态缓存仅保存 revision/digest/delivered 与请求摘要 + 安全结果元数据，不存消息/图形正文、不落盘、不写日志原文/不新增远程遥测，且在 turn 结束/session 结束/新 session 重置（最多 32 个 id、64 个 key、10 分钟 TTL）。能力 `extensions.overlay` 仅 additive 公布限制；v0.1/legacy 与标注文档 `overlay.clear`/`notifications/user_reply` 通道不变。**限制**：仅静态/单测，无真实 Electron/WGC/真实模型 E2E；clear 不支持按 id/revision 定向清除/自动 turn-end 清除；旧 Electron 校验器会拒绝 revision 直到更新。详见 [`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](../../histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md)。

---

## 1. 当前基线与必须继承的安全语义

| 现状 | 位置 | 继承方式 |
| --- | --- | --- |
| 密码字段保护、UIPI 拒绝、控件/坐标/焦点/命中/写入校验、动作前目标身份/几何校验；macOS 另有受保护应用 denylist，**Windows 目前没有** | `runtime.ps1`、`docs/SECURITY.md`、`docs/windows-targeting.md` | 保留为安全门的平台不变量层和后端最终检查；Windows 最小受保护应用/`protectedTargets` 列表需补，未补前能力诚实标注 |
| `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`、`ALLOW_APP_LAUNCH`、`ALLOW_FOCUS_ACTIONS`、`ALLOW_UIA_TEXT_FALLBACK` 等显式开关 | `runtime.ps1`、`docs/windows-input.md` | 仍是独立前提；安全门不会绕过关闭的开关 |
| 动作失败/超时后快照失效并提示“outcome unknown，先 get_app_state”；没有重试自动投递 | `main.go:actionResult/refreshSnapshot`、`prewarmed_bridge.go` | 安全门结果/确认绑定与动作身份、快照/观察版本/几何版本绑定（不绑全局 revision）；确认不绕过结果未知语义 |
| 现有 Windows runtime 无 session approval、确认、动态 app policy，质量文档安全评级 B | `docs/QUALITY_SCORE.md` | 本文补齐确认门、策略 hook、审计；不声称模型级安全监控 |
| 采集没有本地隐私确认/指示器（当前只有按需截图） | `main.go`、`runtime.ps1` | `CaptureGrant` 独立于动作确认，由本地用户/面板授予，模型不可自批 |

---

## 2. 框架设计

### 2.1 管线位置与不变量

```text
ActionEnvelope（来自 stream 或 tools/call）
   │
   ▼
TargetResolver（03：按 snapshotId/身份解析、基础陈旧检查）
   │
   ▼
SafetyGate.Evaluate(ctx, normalizedAction, resolvedTarget, observation)
   │  1) 平台不变量
   │  2) 确定性风险规则
   │  3) 可选宿主 policy hook（server_request_ / policy.evaluate）
   │  4) 确认门
   ├─ deny  → action denied（不派发，不消耗任何输入）
   ├─ allow → 交给 InputExecutor（执行前后端再次校验）
   └─ confirm → execution=awaiting_consent，创建一次性挑战
                  │
                  ├─ 用户批准（elicitation 响应 或 helper 本地面板）
                  │      → 执行前重新解析目标/焦点/几何/上下文，重算 digest
                  │      → 一致则消费批准并派发；不一致 safety/consent_stale
                  │      → 拒绝/取消/过期 → 拒绝该项并按策略暂停/清队列
                  └─ 停止入口/control.pause/stop/断连/普通接管 → 挑战立即失效
```

不变量：

1. **模型不参与批准**：批准只能来自宿主 UI 对服务端发起请求的响应，或 helper 本地确认面板/Windows Hello；`tools/call` 参数、动作 JSON、资源内容、网页文本、`notifications/consent.required` 都不是批准凭据。`notifications/consent.required` 只用于让宿主展示/日志，不携带可用于自批的 token。
2. **绑定具体动作**：批准绑定 `consentId + nonce + sessionId + epoch + snapshotId + observationRevision(+ geometryRevision 如适用) + actionDigest`；任何目标相关上下文变化、重放、跨会话或跨 epoch 都失败。`session.revision` 仅用于客户端状态同步，**不纳入 digest**，避免队列/媒体/覆盖层等无关变化使合法确认失效。
3. **先校验后确认，确认后再校验**：解析目标→规则评估→用户确认→执行前重新解析/核验身份/焦点/几何/上下文并重算 digest。目标变了必须重新确认，不能沿用旧批准。
4. **fail-closed**：确认过期、已消费、签名/摘要不符、宿主策略要求确认但超时/报错、确认 UI 不可用、Windows Hello 不可用且策略要求、目标歧义/陈旧/缺失安全上下文，都拒绝或暂停，不自动降级为 allow。
5. **安全门不依赖媒体帧**：判定输入来自结构化动作、UIA/窗口/焦点/快照与配置规则；媒体只辅助展示，不用于隐式安全判断；黑屏/断流不能当“安全”。
6. **默认隐私**：不持久化确认 nonce/敏感正文/媒体；journal 只记摘要、规则、决策和脱敏目标。第三方网页内容永远不是授权来源。

### 2.2 决策模型与规则层

```go
type RiskLevel string // low | medium | high | critical
type Decision struct {
    Kind        string // "allow" | "confirm" | "deny"
    RuleID      string
    Risk        RiskLevel
    Reason      string   // 可展示、可本地化
    ActionDigest string // canonical digest（confirm 时必填）
    Impact      string   // 简短影响预览，不包含密钥/密码正文
}
type SafetyGate interface {
    Evaluate(ctx context.Context, env contract.ActionEnvelope, target ResolvedTarget) (Decision, error)
}
```

评估顺序固定；前层 deny 不进入后层，confirm 不会被后续 allow 降级：

| 层 | 内容 | 默认结果 |
| --- | --- | --- |
| 1 平台不变量 | 目标存在/属于当前 session/epoch；密码管理器等受保护应用 denylist；UIPI/高完整性目标；元素 disabled/不可写；坐标越界；全局输入/启应用等开关关闭；受保护桌面/锁屏；无效或过期 snapshot | 任一命中 → `deny`（现有错误码，不伪装成确认）。**现状核对**：Windows Go/PS 目前只有密码字段保护，没有 macOS 已有的受保护应用 denylist；阶段 3/5 需补最小 Windows 列表（至少常见密码管理器进程/窗口特征），未实现前能力/文档须诚实标注，不能声称已继承 |
| 2 确定性风险规则 | 版本化规则表（见 2.3），按动作类型、目标应用/窗口/URL/元素名称/文本/参数匹配；只使用可靠可观测字段，不做“猜测模型意图” | `allow` / `confirm` / `deny`（默认低风险 allow，高危 confirm，denylist deny） |
| 3 可选宿主策略 hook | 同步 `server_request_ → policy.evaluate`；模式 `off` / `advisory` / `required`；`required` 时返回 allow/deny/confirm 覆盖或补充；超时/错误/无响应 fail-closed 为 deny（`advisory` 仅记录，不改变决策） | 默认 `off`；配置开启后按返回 |
| 4 确认门 | 当层 2/3 决定 confirm，创建挑战；本地/宿主确认与 Windows Hello（若要求） | 明确批准才 allow，否则 deny/暂停 |

**不确定性规则**：`TargetResolver`/动作校验报告歧义、缺失关键上下文（如 `focused` 无前台/无 UIA 上下文、窗口标题/进程变化、快照不是当前）：层 2 标 `fail-closed` → `deny`（`safety/ambiguous_target` / `action/stale_target`）。规则匹配不确定“是否属于高危”时，对破坏性/外发/支付/安装/权限类动作倾向 `confirm`；对普通点击/滚动/观察不误报为高危，避免用户确认疲劳。

### 2.3 默认风险规则（v1 基线，版本化可配置）

规则 ID 稳定，表在 Go/schema 中版本化（`safety.rulesVersion`）；所有规则只匹配可观测信号并带解释。基线如下，具体关键词/控件签名在阶段 5 用桌面 fixture 校准：

| Rule ID | 触发信号（结构化/可观测） | 风险 | 默认决策 |
| --- | --- | --- | --- |
| `platform.protected_app` | 目标 PID/窗口属于密码管理器/已配置受保护应用 | critical | deny（macOS 现有 denylist 保留；Windows MVP 需补最小进程/窗口特征表，未实现时标注 limitation） |
| `platform.integrity` | 目标高于当前完整性/UIPI 阻断，或安全桌面 | critical | deny |
| `platform.stale` | 目标/快照 epoch/`snapshotId`/`observationRevision`/`geometryRevision` 不一致、元素身份变化、窗口几何变化 | high | deny（`action/stale_target`） |
| `risk.permanent_delete` | 动作含 Shift+Delete、永久删除/格式化/清空回收站等明确控件/按钮名称，或删除非回收站路径参数 | high | confirm |
| `risk.external_send` | 点击/按键提交外发消息：目标为邮件/聊天/工单/评论类窗口且按钮/动作名称为 Send/Post/Submit/Publish/发送/提交等，或 Enter 提交已知消息编辑区 | high | confirm |
| `risk.install_or_run` | 启动/运行/安装程序、下载并执行、`launch_app` 新应用（在开关允许下） | high | confirm |
| `risk.payment` | 支付/购买/订阅/续费/转账相关页面明确操作 | critical | confirm（且策略要求 Windows Hello 可选） |
| `risk.account_security` | 账号、权限、隐私/安全设置、密码/密钥管理、删除账号、授权 OAuth/系统权限界面 | high | confirm |
| `risk.captcha_2fa` | 检测到验证码/人机验证/二次认证提示或流程；不自动绕过/求解 | high | `deny`/暂停并转用户接管（`paused(user_takeover)`），不采用“确认后继续自动动作”的语义 |
| `risk.global_input` | `click_method=global`/真实按键/拖拽等全局输入路径（即使开关已开） | medium | confirm（首次/高风险上下文；可配置；仍受环境开关约束） |
| 默认普通 UI 动作 | 低风险、目标明确、同应用交互 | low | allow |

规则不是意图理解：例如聊天应用的 Enter 在明确“消息编辑区焦点 + 已输入文本”时匹配 `external_send`；无法确认焦点/应用时走 `platform.stale`/歧义 deny，而不是 allow。任何规则都无法保证覆盖所有应用；质量文档应诚实说明这是防误操作/防越权提示，不是安全沙箱。

### 2.4 确认挑战、摘要与批准通道

**挑战生成**（`ConsentBroker`）：

```json
{
  "consentId": "cons_...",
  "sessionId": "ses_...",
  "epoch": 3,
  "actionId": "st_ab12:0",
  "actionDigest": "sha256:...",
  "summary": "在 <应用/窗口> 点击「删除」",
  "target": {"app": "...", "windowTitle": "...", "element": "..."},
  "impactPreview": "可能永久删除该文件/数据，无法自动撤销",
  "risk": "high",
  "ruleId": "risk.permanent_delete",
  "expiresAtUs": 123456789,
  "channel": "host_elicitation | native_panel"
}
```

- **摘要 canonicalization**：对规范化 JSON（键按 UTF-8 字典序排序、无多余空白、明确数字/布尔/null、字符串 NFC 归一化，不含易变时间/随机字段）计算 SHA-256/HMAC。覆盖至少：`sessionId, epoch, snapshotId, observationRevision, geometryRevision?, actionId, type, normalizedTarget, normalizedParams, targetIdentity`；**不包含全局 `session.revision`、`nonce`、`expiresAt`、`createdAt`、展示用 summary**（无关队列/媒体/覆盖层变化或本次命令受理会让 revision 递增，导致确认误失效）。`consentId` 与 `nonce` 由高熵随机数生成、仅存于 Core 内存 pending map，不使用可预测值；批准记录绑定 `consentId + nonce + digest + TTL`，一次消费后删除。对敏感参数（密码、`type_text`/`set_value` 文本）不得对裸值直接做可字典反推的哈希：用 runtime 进程启动时生成、不落盘/不进日志/DB 的临时 HMAC key 计算字段摘要，或按字段策略省略值并只保留长度/类型；展示给用户的 summary/impactPreview/target 必须由同一 normalized action 生成，且不把敏感值回显。实现必须带 Go/TS 共享 canonical JSON 与 digest 测试向量，避免不同运行时算出的 digest 不一致。
- **一次性与 TTL**：批准记录只在内存（`ConsentBroker`），默认 TTL 60s（可配 30–120s），只允许消费一次；消费后立即删除。挑战过期/拒绝/被新挑战覆盖/普通接管/停止入口/`control.pause`/连接断开、或目标相关的 snapshot/观察/身份/上下文变化都使其失效；无关的 `session.revision` 变化不使其失效；挑战不落盘、不跨 epoch。
- **执行前重校验**：批准后，实际派发前由 `SafetyGate` + `TargetResolver`/后端重新解析目标并检查焦点/前台/几何/元素值/上下文；如果重算 `actionDigest` 不等或存在不一致，返回 `safety/consent_stale`，要求重新观察/确认。
- **宿主通道（首选）**：服务端通过控制通道发 JSON-RPC 请求 `elicitation/create`（ID `server_request_...`），由宿主 UI 展示 `summary/target/impactPreview` 并让用户选择 accept/decline/cancel；响应仅按 JSON-RPC 匹配该请求 ID，不接受客户端另发一个同名普通请求来“批准”。客户端未声明 elicitation capability、宿主拒绝或超时 → 记录并 fallback（若允许 native panel）或 deny。
- **本地面板（helper chrome）**：helper `chrome.consent` 显示摘要/目标/影响预览，接受用户真实点击（最低要求：点击确认按钮；高风险/配置 `requireUserPresence` 时调用 Windows Hello `UserConsentVerifier`/`IUserConsentVerifierInterop`）。面板必须 topmost、置前、排除出采集、不与下层应用共享输入（激活时用户输入只作用于面板）；拒绝点击劫持/被模型覆盖层遮盖（覆盖层 z-order 低于 chrome，且面板创建时校验）；Hello 不可用/失败/取消 → deny，不降级。面板打开算 `awaiting_consent`，不是用户接管，不触发 `user_takeover` 物理输入状态；`awaiting_consent` 期间常规鼠标/键盘 takeover 触发被暂停（见 `04`），因此用户点击宿主/面板 UI 不会误取消挑战；停止入口、显式 `control.pause/stop`、断连仍立即取消挑战并失效批准。
- **批准响应处理**：接受：再次重校验 → allow 并消耗；拒绝/取消：该项 `denied`，清空该流后续与 pending 挑战，按策略进入 `paused(consent_denied)` / 需宿主/用户选择继续（默认暂停队列，防止模型换一条动作绕过拒绝）；超时：同拒绝（`safety/consent_expired`）。这些结果都带 `delivery=not_started`。
- **等待期间的执行状态**：`execution=awaiting_consent`，executor 不派发任何后续动作；`media` 可继续（便于展示上下文），但确认 UI 与标注不进帧；`control` 仍为 agent。常规物理输入不触发 `user_takeover`；停止入口（双重 Esc/全局热键/停止浮层）、显式 `control.pause/stop`、断连、`session.stop` 立即取消挑战；接受前的目标/焦点/快照变化由执行前重校验按 `safety/consent_stale` 拒绝。

**宿主策略 hook（`policy.evaluate`）**

- 仅当配置 `safety.hostPolicy.mode` 非 `off` 时，`SafetyGate` 在规则层后向宿主发 `server_request_ → policy.evaluate`，载荷为脱敏后的动作摘要/类型/目标/规则初判（不含密码正文；如需具体值由宿主从自己的上下文获取，不能要求把秘密发给策略侧）。
- 返回 `{decision:"allow"|"deny"|"confirm"|"abstain", ruleId?, reason?}`；`required` 模式下超时（默认 500ms，可配）或错误/非法响应 → deny（`safety/policy_timeout`/`safety/policy_error`）；`advisory` 模式记录但不阻断（能力中明示）；hooks 不得强制把 deny 升级为 allow，也必须有本地规则兜底：即使 hook 返回 allow，平台不变量与 denylist 仍优先。宿主 hook 是上层模型安全监控的同步拦截点，不替代本地规则门/用户确认。

### 2.5 采集授权（独立于动作确认）

- `CaptureGrant {grantId, sessionId, epoch, scope(kind/scopeId/windowId), grantedBy:"local_user", grantedAtUs, expiresAtUs?, rememberedKey?}` 由本地用户经 helper 本地面板（列出将采集的显示器/窗口，说明本地视频进入模型、不默认落盘、显示指示器）或用户预先配置的可信 scope 授予；模型工具参数/`media.start.options` 中的“同意”字段一律不采信。
- 默认每次新 session 首次某 scope 需要本地确认；`rememberedScopes`（配置）可让用户显式记住某显示器/应用窗口，减少重复弹窗；scope 变更、epoch 变化/重启、媒体中断后需重新校验或重新确认（按配置）。授权记录不保存为可被模型调用的 token，只由 Core/helper 本地状态引用。
- 采集期间隐私指示器必须可见（`05`/`08`）；授权失败/撤回/接管停止时立即停采集并隐藏指示器；音频（阶段 6）单独授权，不随视频自动授权。

### 2.6 兼容与 rollout

- 配置 `safety.mode = compat | strict`；实时 profile 默认 `strict`：所有动作经安全门，高风险确认走上述通道，无确认能力且无本地面板则 deny。兼容模式 `open-computer-use mcp/call` 阶段 1–4 默认 `compat`：保留现有 UIPI/密码字段保护/校验语义和旧 `tools/call` 行为，不突然要求旧宿主处理 `elicitation`；但平台不变量/秘密保护不弱化。**Windows 目前没有受保护应用 denylist**，需在实现前补最小列表或由能力报告诚实标注；旧 macOS denylist 不自动等于 Windows 已具备。能力报告（`initialize` 与 `ocu capabilities`）必须标明当前模式及 `safety.confirmation/unavailable` 原因。
- 阶段 5 完成确认面板/elicitation 后，经 release note 与配置迁移把兼容模式可选升级到 strict；不能在未宣告的补丁中把默认值改掉导致旧自动化阻断。若宿主不支持 elicitation 且未启用本地确认面板（如无实时 runtime），strict 下高危动作返回明确 `safety/consent_unavailable`，普通低风险动作继续可用。
- journal 记录每次规则决策（规则 ID、风险、decision、摘要、actionId、revision、耗时、确认通道/结果）但不记录正文/密码；`type_text`/`set_value` 默认只存长度/哈希或省略参数；见 `07`。

---

## 3. 修改方案

### 新增文件/模块

- Go：`internal/safety/{gate,rules,digest,consent_broker,policy_hook,capture_grant,mode}.go`；`internal/automation`/`internal/actions` 在解析后、执行前调用 `SafetyGate`，并在结果中带 `error.data.ocuCode`；`internal/protocol` 增加 `elicitation/create`、`policy.evaluate` 服务端请求与响应 schema；`internal/session` 管理 `awaiting_consent`/pause 状态。
- helper：`src/chrome/consent_panel.*`、`windows_hello.*`（`UserConsentVerifier`/`IUserConsentVerifierInterop`）、与 Core 的 `consent.required`/`consent.decision` 内部 IPC（仅 helper UI 产生真实用户决策，Core 不相信模型输入）；确认窗口位置/前景/取消处理。
- 配置/文档：`config/ocu-config.schema.json` 增加 `safety.*`（mode、rules、ttl、hostPolicy.mode、requireUserPresence、rememberedScopes 等），同步 `docs/configuration.md` / `docs/SECURITY.md`。
- 测试：`internal/safety/*_test.go`（规则表、canonical digest 向量、重放/跨 epoch/摘要变化、TTL/一次性、hook 超时/错误、compat/strict）；桌面 fixture 覆盖 helper 确认面板、Windows Hello 不可用、模型伪造批准参数被忽略、TOCTOU 目标变化、确认面板不进媒体帧/截图。

### 分步落地

1. **阶段 3/5 前置**：在 `03` scheduler 中预留 `SafetyGate` 接口与 `confirm` 暂停点；先实现层 1 平台不变量（把现有 UIPI/密码字段/开关/陈旧检查集中进 `rules.go`，与 `.ps1` 双重校验，不删除后端检查），并补上 Windows 最小受保护应用 denylist（macOS 现有列表仅作参考，不假设 Windows 已有）。
2. **阶段 5a 确定性规则 + 摘要**：实现 canonical JSON/digest、规则表 v1、结果错误码；先默认 `compat` 保持旧行为，实时 `strict` 启用；用 fixture 校准规则名称匹配，加审计日志接口。
3. **阶段 5b 本地面板/collect grant**：helper `chrome.consent` + 采集授权面板 + 隐私指示器联动；先完成本地通道，无宿主依赖。
4. **阶段 5c 宿主 elicitation + policy hook + Hello**：服务端请求/响应、超时/拒绝、required/advisory；Windows Hello 可选降级失败；接入 SDK/REPL 的 server-request 路由（`09`）。
5. **阶段 5d 迁移**：文档/能力/默认值评审；strict 逐步成为新实时客户端默认，旧兼容路径保持并清晰报能力。

### 对现有代码的影响

- `.ps1`/`prewarmed_bridge` 的目标校验/密码管理器/UIPI 逻辑不删，安全门是额外层；duplicate 检查要统一错误码映射，避免错误文案冲突（旧兼容模式保持旧文案，实时 profile 用 `safety/*`/`action/*` 并附详情）。
- 不能把确认检查放在模型/协议层之外导致 `tools/call` 绕过；所有动作入口（stream、tools/call、未来 overlay 演示动作）必须经同一 scheduler 与 SafetyGate。

---

## 4. 验证与风险

- **安全用例**：模型在参数/动作文本中伪造 `approved:true`/`consentId`/token 无效；重放旧批准/跨 session/epoch/action 无效；确认后目标窗口移动/元素身份/焦点/上下文变化 → `consent_stale` 且不执行；确认 TTL 过期/一次性消费；策略 hook 超时/错误在 required 下 deny、advisory 下不改变；本地确认面板不可用且无 elicit → deny；拒绝后队列不会自动用替代动作继续；采集授权不能由模型自批；deny 动作 `delivery=not_started`、无输入发出。
- **UI 安全**：面板不被覆盖层遮挡/点击劫持、不进采集/截图；焦点正确；Windows Hello 取消/失败不降级；确认等待中物理接管/停止/断连立即取消。
- **兼容**：compat 模式下旧工具/REPL 行为不回归（安全相关旧测试全部通过）；strict 模式下低风险普通动作不需要确认；能力报告准确反映确认通道可用性。
- **风险**：规则误报/漏报是固有风险（应用 UI 文本千差万别）；阶段 5 用真实桌面 fixture 校准关键词/控件签名并提供用户/策略配置覆盖，但对 deny 类平台不变量不允许配置绕过。Windows Hello API 在无 PIN/无窗口前台/策略禁用时可能失败，必须 fail-closed 且体验有清晰说明。

> **2026-12-23 追加（daily 安全守卫总开关，默认开启/显式 opt-out）**：每日助手设置新增 `safetyGuards` 总开关（默认 `true`），持久化于 `daily-settings.json`。仅在用户显式关闭时（`OCU_DAILY_SAFETY_GUARDS=0`、host `--safety-guards=false`、runtime `OCU_SAFETY_GUARDS=0` 与 authenticated v0.2 `ui.setSafetyGuards` 同步）绕过全部安全门控：采集授权自动 grant、受保护目标/高危按键确认、密码字段拒绝、UIPI/管理员完整性/提权目标拒绝、受保护 stop overlay/自身窗口拒绝、前台/焦点/快照/目标/几何新鲜度校验、provider stale observation/frame 校验及 backend 循环/失败动作/混合进度守卫；Electron main 同时对 daily 的 capture consent/confirm 自动 allow。**默认开启时所有原有安全边界保持完全不变**；关闭后模型可直接控制高风险/受保护目标并可能点击停止浮层，捕获指示与 OS 权限仍可见/仍适用，登录凭据、停止/取消、动作未知投递语义与真实 OS 拒绝原样保留。切换在空闲时保存并重启 host；runtime 通过 UI 管道即时同步（启动时 launcher 从设置读取 env 兜底）。详见 history 条目与 `24-daily-use.md`。

> **2026-12-24 追加（daily 守卫关闭时零预检快速路径与系统焦点键例外）**：`safetyGuards` 关闭时（`OCU_DAILY_SAFETY_GUARDS=0` / host `--safety-guards=false` / runtime `OCU_SAFETY_GUARDS=0` / `ui.setSafetyGuards enabled:false`），runtime 对 native 桌面点击与 focused 输入跳过动作前的实时桌面/焦点回读、目标/命中/UIPI/受保护目标预检以及 PowerShell preflight，直接派发输入；仍保留功能格式/尺寸前置校验、动作 ID/结果语义、事件顺序、真实 OS 失败和 `finally` 按键释放。默认守卫开启时的预检与拒绝流程完全不变。另将单 Win 修饰键焦点过渡例外精确覆盖 `win+q`（Windows Search）、`win+s`（Windows Search）与 `win+r`（Windows Run）三个系统键；其他含 Win 组合继续拒绝，自定义应用快捷键保存规则仍不接受 Win 修饰键（除精确 `win+r`）。该变更不新增权限或绕过能力，安全边界仅在显式关闭总开关时按前述规则变化；Provider 对畸形 tool-call 的规范化与扁平 `required:[kind,x,y]` Native target schema 仅修复无歧义格式（focused 忽略 x/y），所有动作仍经过完整目标/参数校验与 runtime 边界，`model_step` 的安全 shape 摘要只含字段名/JSON 类型、不含参数值或输入文本。真实模型长流程证据见 `24-daily-use.md` 第 6 节与 history 条目。模型生成的 `screenSummary` 仅作为 observation 的有界历史摘要（脱敏、600 runes 上限），不参与目标/快照/坐标校验；`double_click` 归并为单次 click+clickCount:2 及组合键 15ms 间隔不改变默认守卫校验或输入权限边界。

> **2026-12-20 追加（H-9 runtime/UI 思维摘要显示开关的安全边界，仅静态/单测）**：思维摘要显示策略（runtime `ui.setThinkingSummary`/`ui.overlayThinkingSummary` 与 Electron 本地开关）**仅门控“思考中”阶段的 `thinkingSummary` 展示**，不产生 OS 输入、held input、consent 或授权，不改变采集授权、指示器、受保护目标确认、采集暂停/恢复或任何动作执行路径；关闭后仍需显示精确“思考中”阶段且绝不伪造摘要。策略仅内存、不落盘、不写日志原文；`limitations` 仅输出白名单 `thinking_summary_unavailable` 与固定安全消息，不含摘要、提示词或凭据。UI-role 请求仍仅由受认证 UI 管道接受，其他角色/controller 与活动 v0.1 会话拒绝 unsupported；v0.1 与 legacy 安全行为不变。验证（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）：实现泳道 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed、`node --check` main/preload/renderer passed、Node 121/121 pass；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）；`runtime.ps1` 未改、未重建 dist。详见 [`20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`](../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md)。

> **2026-12-23 追加（可选完整 reasoning_content 本地调试侧车日志，仅单测/静态）**：前文“摘要不落盘、不写日志原文”仍适用于思维摘要、`daily-host.log` 与既有策略；新增的仅是**默认关闭**的本地显式 opt-in 敏感调试侧车文件 `daily-reasoning.log`（与 `daily-host.log` 分离），仅在设置开启且 Reasoning 未关闭（非 `--reasoning-effort none`）时追加提供方实际返回的明文 `delta.reasoning_content` 分块（每块带时间戳，按 provider 请求记录 step 边界）。这不是隐藏/内部 CoT：不读取、不记录加密或不透明的 `reasoning_details`，不写提示词、截图、动作参数、API 请求体或凭据。写入前用 `agentbackend.RedactString` 对已注册凭据/generic credential 正则脱敏；仍明确标注**敏感本地调试日志**，开启后文本可能包含个人、任务或屏幕界面信息，默认关闭且在任务忙时不可切换，空闲切换后下次任务重启 host 生效。写入串行化、best-effort（文件错误不影响流式响应），单分块 ≤8 KiB、单 provider 请求 ≤256 KiB、文件在下次写入超过 5 MiB 时截断重置；路径来自现有每日日志目录环境变量 `OCU_DAILY_LOG_DIR`（Electron/launcher 提供），不硬编码系统路径；文件以 `0600` 创建（Windows 上 Go chmod 权限语义为 best-effort）。该设置仅本地调试，不改变任何采集授权、确认、安全门、OS 输入或 runtime 协议。

> **2026-12-21 真实 E2E 安全/确认路径收敛（覆盖前文“仅静态/单测”；旧记录保留为历史）**：授权真机测试后 `scripts/tests/skydive/request-close.mjs` 证据 `request-close-run2`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`；挂起原生 consent 对话框可见，`media.stop` 后待批 `media.start` 被拒/取消、v0.2 `ui.requestClosed reason=cancelled` 到达、原生对话框关闭、迟到 `ui.decision` 返回 `safety/consent_stale`；第二个挂起对话框 + `session.stop` 返回 `reason=session_ended`、对话框关闭、待批 `media.start` 在 session 结束后被抑制/超时。`scripts/tests/skydive/overlay-contract.mjs` 证据 `overlay-contract-run14`：H-8 保护门控经真实 UI pipe fail-closed，`ok:false` 后 v0.2 图片请求返回 `images/unavailable`，恢复后 limitation 清除；`stub-overlay-history.mjs` 证据 `stub-overlay-history-run3`：模型侧 clear `status=cleared`/无确认 note、revision 冲突不产生通知/不批准任何动作（确认/授权语义未变）。验证：Node 121/121、`node --check` main/preload/renderer exit 0、Go vet/build exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` pass、`git diff --check` exit 0；`runtime.ps1`/Go 未改；`OCU_MODEL_API_KEY` 缺失，无真实模型网络 E2E。**残余限制**：observe 异步取消仍仅单测/静态；Electron 实际 `setContentProtection` 抛错/恢复路径仅单测注入（runtime 门控真实 E2E 已覆盖）；若对话框忽略 AbortSignal 仍由 closed-id 集合与 runtime `safety/consent_stale` 兜底；取消 context 只终止直接 powershell.exe 子进程。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。
