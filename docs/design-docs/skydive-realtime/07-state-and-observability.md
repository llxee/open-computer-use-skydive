# 本地状态、配置、任务资源与可观测性

> 状态：详细设计基线（2026-12-15）。依赖：`01`（会话/恢复/协议）、`03`（动作/journal 钩子）、`08`（helper 诊断事件）。相关：`05`（overlay checkpoint）、`06`（隐私/确认审计）、`09`（CLI 诊断入口）。
>
> 目标：让实时运行时可崩溃恢复但不自动重放副作用；保存用户明确的任务/笔记资源；统一配置与能力；提供本地可读的性能/健康诊断且默认不上传、不存敏感内容或媒体。

> **MVP 边界**：本文描述长期 SQLite、journal/checkpoint、resources、配置扩展与恢复方案。MVP 不实现持久化、跨连接恢复、任务/笔记资源、DPAPI 或完整 diagnostics；只使用进程内 `Journal`/`ConsentBroker`/状态摘要和脱敏结构化 stderr 日志。MVP 断连直接结束 session，所有后置恢复语义以 [`12-mvp.md`](12-mvp.md) 和 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

---

## 1. 当前基线

| 现状 | 位置 | 差距 |
| --- | --- | --- |
| Node 配置路径 `~/.config/ocu/config.json`，优先级 ENV > file > defaults；只有 `image.*` 段 | `scripts/node-repl/ocu-config.mjs`、`docs/configuration.md` | Go 运行时暂无共享配置读取；新增 realtime/media/overlay/takeover/safety/state/bridge 段需统一 schema/校验与兼容 |
| 快照缓存只在进程内 `service.snapshots`；动作失败失效快照 | `apps/OpenComputerUseWindows/main.go` | 无跨重启状态；实时 session 需要 journal/checkpoint，但不把旧快照/旧动作自动恢复执行 |
| 无本地数据库、无任务/笔记资源、无结构化诊断/指标 | 全仓库 | 全部新增；注意供应链/许可/体积与 Windows 权限 |
| 现有 macOS 有 history/notes 等思维（文档），Windows 无实现 | `docs/` | 不引入云同步/附件/历史录制；只做本地有限状态 |

---

## 2. 框架设计

### 2.1 存储选型与数据目录

- **基线**：嵌入式 SQLite，Go 使用纯 Go 驱动（`modernc.org/sqlite`，避免 CGO/外部 DLL），经 `state.Store` 接口隔离；若阶段 0 spike 发现二进制体积/依赖/许可/性能不适配，可替换为等价 bbolt/文件存储，但保留表/记录语义与迁移版本。ADR-004 记录最终选择，SBOM 记录依赖。
- **路径**（Windows）：
  - 配置：沿用跨平台 `~/.config/ocu/config.json`（保持 `docs/configuration.md` 兼容），不因 Windows 改路径造成配置丢失；
  - 数据：`%LOCALAPPDATA%\OpenComputerUse\runtime\`：`state.db`、`runtime\endpoint.json`（见 `01`）、可选诊断日志 `logs/`；目录/文件 DACL 仅当前用户，禁止 ACL 继承给其他用户；不写 Program Files/系统目录。
  - 不创建 Windows 服务，不写 HKLM；配置默认不登录自启（见 `10`）。
- 默认不保存媒体、屏幕帧、原始输入事件序列；DB 只存结构化元数据与用户资源。

### 2.2 数据模型（逻辑表）

SQLite 开启 WAL、foreign_keys、busy_timeout；迁移用 `schema_migrations(version, applied_at)`，启动时先迁移再开放服务。表结构基线：

| 表 | 关键列 | 语义/隐私 |
| --- | --- | --- |
| `sessions` | `id TEXT PK`, `started_at_us`, `ended_at_us`, `epoch INTEGER`, `last_revision INTEGER`, `phase TEXT`, `ended_reason TEXT`, `metadata_json TEXT` | 会话生命周期元数据；metadata 只放 scope/配置摘要，不放帧/输入 |
| `actions` | `id TEXT PK`（actionId）, `session_id`, `stream_id`, `seq`, `command_id?`, `type TEXT`, `target_digest TEXT`, `target_summary TEXT`（脱敏）, `status TEXT`, `delivery TEXT`, `revision INTEGER`, `created_at_us`, `started_at_us`, `finished_at_us`, `error_code TEXT`, `error_detail_redacted TEXT`, `consent_id?`, `metadata_json?` | journal；**不存敏感参数正文/密码/`type_text`/`set_value` 内容**（默认只存长度或存在性）；命令幂等缓存可带动作类型/目标摘要，不落敏感值 |
| `consents` | `id TEXT PK`, `session_id`, `action_id?`, `action_digest TEXT`, `decision TEXT`, `channel TEXT`, `rule_id`, `risk`, `created_at_us`, `decided_at_us`, `expires_at_us` | 确认审计；**不存 nonce、完整批准凭据**；一次性批准只在内存，不持久化可重放记录 |
| `checkpoints` | `id INTEGER PK`, `session_id`, `epoch`, `revision`, `phase`, `payload_json TEXT`, `created_at_us` | 最近 N 个检查点（默认每 session 保留 5 个）；payload 仅状态摘要（scope、overlay document、队列 ID/流元数据、pending consent ID 仅活会话内存态），**不存可自动重放的输入参数** |
| `resources` | `uri TEXT PK`, `kind TEXT`（task/note/...）, `mime TEXT`, `content BLOB`, `size_bytes`, `version INTEGER`, `created_at_us`, `updated_at_us`, `encrypted INTEGER` | `ocu://tasks`、`ocu://notes/{id}` 等本地资源；notes 可按配置 DPAPI 加密；有限大小（默认单资源 ≤ 1 MiB，总量 ≤ 32 MiB 可配） |
| `schema_migrations` | `version PK`, `applied_at_us` | 迁移控制 |

写入策略：

- 普通动作 accepted/executing 结果可批量异步写，队列有界；确认类决策、批准消费、拒绝及 `delivery=unknown/partial` 必须**同步落库**（有界超时默认 50ms）。若 DB 不可写：启动失败或进入只读降级并拒绝需要审计的高风险动作/确认，不静默吞日志（错误码 `state/journal_unavailable`）。
- 保留策略默认：actions 30 天或每 session 最多 20,000 条（先到为准），sessions/checkpoints 有界；启动/定期清理过期行，VACUUM/尺寸上限保护；不把“有界保留”做成无限增长。
- 损坏恢复：启动做完整性检查；失败时把损坏 DB 重命名备份并新建（不删用户 notes？优先按表可读性决定；若打开失败给出明确诊断与备份路径，禁止自动删除唯一副本资源）。迁移失败回滚并拒绝启动实时模式。
- 命名约定：协议/JSON/Go 对外字段统一 **camelCase**（如 `commandId`、`observationRevision`），SQLite 列名用 snake_case（如 `command_id`）；映射集中在 `internal/state/store` 并有字段/枚举一致性测试，避免跨层混用。

### 2.3 Journal / checkpoint 与恢复语义

**记录生命周期**：动作创建（`accepted`）→ 目标解析/安全门（`resolving`/`awaiting_consent`/`denied`）→ `executing` → 结果 `delivered|failed|partial|unknown|interrupted|cancelled|timeout`。journal 的记录只作审计/恢复依据，**不作为自动重放队列**。

- 运行时重启或 session 恢复（新 `epoch`）：
  1. 旧 session 中尚未调用执行后端的 `accepted`/`resolving`/`awaiting_consent`/排队项改为 `cancelled`（或 `interrupted`），`delivery=not_started`；只有已调用后端但无法确认是否生效的 `executing` 项标 `interrupted` 且 `delivery=unknown`（已验证无副作用才可 `not_started`）；所有结果都不自动重放；
  2. pending consent 失效（内存不存在，DB 审计保留过期/失效状态）；旧草稿/队列中未执行项默认清空并通知客户端需重新发起（可由客户端用新观察重建）；
  3. overlay 文档可从 checkpoint 恢复为静态文档（若 helper 可用），但动画/光标不恢复；不自动重开媒体/采集（`media=stopped`）；
  4. 新 `epoch` 使旧 snapshotId/命令幂等键/批准失效；`CommandId` 幂等缓存默认在 session/runtime 内存，跨重启不保证重放相同结果（客户端需使用新 epoch）。
- 同一活 runtime 内传输重连：`session.resume` **只重附 transport**（`attachment=recovering→attached`，`execution` 保持 `paused`），保留内存中的 session 状态与 pending consent 挑战（若未过期可重发 `consent.required`/重新发起 elicit）；只有显式 `control.resume` + 新观察后才允许新动作；队列恢复为“元数据可见但 blocked”，客户端可用 `actions.cancel` 清除或按新快照重提，服务端不自动重新派发被中断/等待确认期间已取消项。
- checkpoint 触发：状态变更、overlay 文档修订、确认挑战创建/关闭；debounce（如 250ms）写入，避免每帧/每动画写盘；`revision` 随 checkpoint 保存。

### 2.4 本地任务/笔记资源（MCP resources）

- 标准 `resources/list` / `resources/read` 暴露只读/可读 JSON/Markdown：
  - `ocu://tasks`、`ocu://tasks/{id}`：本地任务列表/详情（title、status、notes、updated_at；由用户/CLI/宿主显式维护，不是模型自动记忆库）；
  - `ocu://notes/{id}`：本地笔记（人可读文本/小文件；`resources/write` 或 CLI 显式写入）；
  - `ocu://sessions/{id}/summary`、`ocu://sessions/{id}/journal`：当前/历史 session 的摘要与脱敏 journal（不含敏感参数/媒体/密码；旧 session 读取受保留策略限制）。
- 写入通过扩展 `resources/write {uri, mime, content | blobRef}`（仅 `ocu://tasks...`/`ocu://notes...`；不接受任意文件路径/URI scheme；最大 1 MiB；URI 规范化防目录穿越/路径注入）。写入不自动注入模型上下文，不做云同步/附件上传/外部抓取。读取结果以普通资源内容返回，是否加入 context 由宿主决定。
- 可选 DPAPI：对 `resources` 的 notes 内容加密（`CryptProtectData` 当前用户）；加密失败/不可用退回不落敏感内容或报错，不静默明文；journal/summary 不做字段级明文敏感记录。

### 2.5 统一配置

- 单一配置文件沿用 `~/.config/ocu/config.json`；新增 JSON Schema（建议 `config/ocu-config.schema.json`）作为 Go 与 Node (`ocu-config.mjs`) 共同契约；优先级保持 **CLI flags > 环境变量（现有 `OCU_*`/`OPEN_COMPUTER_USE_*`）> 配置文件 > 默认值**。现有 `image.*` 键与默认值不动，未知段/字段在兼容模式下忽略并警告（strict 校验错误报告字段路径），不能导致旧配置失效。
- 新增段（示例，实际字段进 schema）：

```json
{
  "image": { "...": "保持现有" },
  "realtime": { "profile": "io.opencomputeruse/realtime/v1", "maxControlMessageBytes": 262144, "idleTimeoutSec": 0 },
  "media": {
    "scopeDefault": "monitor", "fpsMax": 30, "maxLongEdge": 1920, "bitrateMaxKbps": 6000,
    "pauseOnTakeover": true, "includeSystemCursor": true, "fingerprint": { "enabled": false }
  },
  "overlay": { "cursor": { "speedPreset": "balanced", "idleTimeoutMs": 3000 }, "limits": { "canvases": 8, "shapesPerCanvas": 500 } },
  "takeover": { "mouseDistancePx": 4, "mouseWindowMs": 150, "doubleEscWindowMs": 1000, "stopHotkey": "Ctrl+Alt+Shift+Esc", "stopPill": true },
  "input": { "maxHoldMs": 10000 },
  "safety": { "mode": "strict", "consentTtlMs": 60000, "hostPolicy": { "mode": "off", "timeoutMs": 500 }, "requireUserPresence": false, "rememberedScopes": [] },
  "state": { "journalRetentionDays": 30, "maxActionsPerSession": 20000, "dpapi": { "notes": false } },
  "bridge": { "autoStartRuntime": false, "runtimePipeTimeoutMs": 5000 }
}
```

- 配置文件不存秘密（密码/token/云密钥）；`endpoint.json` 的运行时随机 token 单独受 ACL 管理，不写进用户配置。`ocu config get/set` 或文档示例只展示有效配置的脱敏视图。
- 能力发现与配置分离：`CapabilityRegistry` 报告“此平台/构建/当前配置下是否可用及原因”；配置要求但能力缺失（例如 `stopHotkey` 冲突、encoders 不可用）在 `ocu runtime status`/`capabilities`/`doctor` 中明确 degraded/unavailable，不静默退回无提示状态。

### 2.6 日志、指标与诊断

**日志**

- Go 使用 `log/slog` JSON；兼容模式/stdio 模式日志只写 **stderr**（stdout 保持协议纯净）；实时运行时写 stderr（若由服务/启动器托管则丢弃/重定向）以及可选本地文件 `logs/runtime-YYYYMMDD.log`（默认环形/限额，如保留 7 天或 20 MiB）。
- 字段：`ts`、`level`、`component`、`sessionId`、`epoch`、`revision`、`actionId`、`commandId`、`traceId`、`event`、`durationUs`、`error.ocuCode`、`reason`；不默认记录动作参数正文、密码/type_text 内容、媒体 payload、原始输入序列；target 用摘要/脱敏标题。debug 级别可显式开启更多结构信息但仍有敏感值脱敏清单，不提供“把密码写入日志”的开关。
- helper 诊断事件通过 control pipe 的 `log/event` 有界转发到 Core 聚合，helper 自身不写独立大日志（崩溃转储/Dump 默认关闭，仅诊断开关下生成并明确提示敏感）。

**指标与延迟记录**

统一 `metrics.Registry`（进程内计数器/直方图快照，非远程上报），至少包含：

| 指标 | 说明 |
| --- | --- |
| `signal_to_datachannel_ms` | 命名管道信令到数据通道可用 |
| `capture_to_encode_us` / `encode_to_send_us` | 采集→编码→发送阶段（帧元数据聚合） |
| `fps` / `bitrate_kbps` / `dropped_frames_total` / `keyframes_total` | 媒体健康 |
| `action_parse_to_dispatch_us` | delta 解析完成到执行器派发 |
| `action_success_total` / `action_error_total{ocuCode}` / `action_outcome_total{delivery}` | 动作结果 |
| `cancel_to_release_us` / `takeover_to_release_us` | 停止/接管到释放完成 |
| `consent_latency_us` / `consent_outcome_total` | 确认等待与结果（不含敏感内容） |
| `pipe_roundtrip_us` / `webrtc_rtt_ms` | 本地 IPC/媒体传输 |
| `overlay_fps` / `overlay_dropped_frames` | 覆盖层健康 |

- 暴露方式：`runtime.state`（内部诊断字段）、`ocu diagnostics --json`、`ocu runtime status`、`ocu doctor` 从运行中 runtime 通过命名管道只读拉取；不新增 TCP/HTTP 端口，不上传遥测。指标/日志里不包含可回放桌面的信息。
- `ocu diagnostics --json` 结构稳定（版本化 schema）：`{version, runtime:{pid,version,helper:{version,path,hash,signature}}, session:{phase,epoch,revision,media}, capabilities, metrics, recentEvents[]}`；`recentEvents` 为内存环形缓冲（默认最近 500–1000 条脱敏事件）。诊断本身不改变会话状态/不触发采集。
- 诊断事件与 journal 的边界：journal 是持久审计记录，metrics/log 是运行时可观测；两者可关联 traceId/actionId，但都不作为自动重放来源。

> **2026-12-20 追加（H-11 历史显示器帧指标与状态，仅静态/单测）**：`BufferStats` additive 增加 `historyWindowMs`、`historyPulls`、`historyFramesReturned`、`historyBytesReturned`、`historyDegradedPulls`、`historyTruncatedPulls`（并保留既有 pushed/evicted/rejected/cleared 计数）；这些字段在 v0.2 `images.pull` 响应顶层 `stats` 与 `media.configure` 的 `stats` 中可见。`media.configure` 的 `buffer` 新增 `historyWindowMs`（0 或 100..30000，默认 30000），`requested`/`effective`/`defaults` 与 `stats` 包含该值。v0.2 `media.state` 顶层新增 `historyWindowMs`（v0.1 响应不变）；窗口响应顶层另含 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldestCapturedAtUs`/`newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry`，用于诊断实际可用窗口与降级原因（`history_shorter_than_requested`/`history_disabled`/`history_empty`/`no_frames_in_window`/`frames_omitted_for_max_frames`/`frames_omitted_for_max_bytes`/`frames_omitted_for_control_budget`/`history_stale_geometry`；`invalid_window_request` 仅直接缓冲调用防御）。隐私：计数/状态/日志只含计数、时间戳、窗口毫秒、字节与原因码，绝不含帧字节/base64、图像内容、窗口标题、提示词或敏感文本；不新增上传/远程遥测，历史缓冲仍为内存-only（无磁盘/录制/回放）。注意：0 帧响应在原始协议层携带原因，但 adapter 返回空 refs、backend 保持既有空结果语义（不追加 `ContextImages`），模型不单独看到原因码。未新增 diagnostics/状态卡历史展示与逐原因计数/耗时直方图。详见 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。

> **2026-12-20 追加（H-11 零帧窗口降级元数据回传，仅静态/单测；收敛前文 0 帧限制）**：前文“adapter 返回空 refs、backend 不追加 `ContextImages`、模型不单独看到原因码”的限制已由后续补丁收敛：能力新增 `media.images.pull.window.zeroFrameDegradedMetadata:true`（additive，保留既有其他键）；adapter 实现 optional `ImageResultRuntime.RequestImagesResult` 返回 direct/inline-chunked/resource 零帧 window 的响应级元数据（非 window `Meta=nil`，`RequestImages` 保持返回 `.Images` 不变），`degradedReasons` 清洗为小写 `[a-z0-9_]` token、每条 ≤64 字节、最多 16 条、去重保序（非法/超长/空丢弃）；backend 仅对零帧 `ImageWindow` 且降级或带原因时追加空 `Images` + 防御性拷贝 `ImageMeta` 的 `ContextImages`（`ContextItem.ImageMeta` 为 `json:"-"`，仅作模型上下文，不进状态/事件/日志），不伪造帧、不递增 `ImagesReceived`、不改动作/授权语义；`latest`/`last_n`/`since`/legacy/非降级空窗口仍不追加；provider 渲染单行确定性有界文本元数据（`images: [] window requestedWindowMs=... endMs=... availableWindowMs=... degraded=...`，按需附加时间戳/`truncated=true`/`staleGeometry=true`/`degradedReasons=...`，无 `image_url`/伪造图片），`ImageMeta=nil` 保持旧通用行，工具描述/规则 8 说明零帧原因仅视觉历史上下文、不得作为动作目标/坐标校验或屏幕内容证据、不无限重试。**隐私/可观测性边界不变**：进入模型上下文与既有协议的仅窗口毫秒、时间戳、降级布尔与受限原因 token，绝不含帧字节/base64、图像内容、窗口标题、提示词或敏感文本；仍内存-only、无录制/回放/落盘、不新增远程遥测、无逐原因计数器/耗时直方图、无 diagnostics/状态卡历史展示。**限制**：仅静态/单测，**无真实 WGC/真实模型/Electron E2E**；仅文本元数据行；重复相同空窗口重试守卫仍推迟；包装 adapter 未转发 `RequestImagesResult` 回退旧无元数据行为。详见 [`20261220-2355-skydive-h11-empty-window-degraded-metadata.md`](../../histories/2026-12/20261220-2355-skydive-h11-empty-window-degraded-metadata.md)。

> **2026-12-20 追加（H-9 摘要开关与 H-10 overlay clear 的可观测性语义，仅静态/单测）**：host 结果 JSON 新增 `thinkingSummaryPolicy`（`auto`/`off`）与 `limitations`；`thinkingSummaryLimitations` 在策略 `off` 或归一化 `reasoning_effort=none` 时输出去重 `thinking_summary_unavailable`（`auto`+非 `none` 不输出），仅表示摘要不可展示，不宣称模型不支持、也不包含推理原文/提示词/凭据。`--thinking-summary` 仅为 host CLI 策略，未新增 runtime capability/UI 设置或 diagnostics 字段。H-10 `overlay_result` 上下文与模型结果新增 `status=cleared`（`delivery=delivered`、`delivered=N`、note 明确不确认用户已读/理解/同意/回复；clear 结果无 `overlayId`）；clear 仍计入 `OverlayMaxMessagesPerTurn=8`；`delivered==0` 映射 `overlay/ui_unavailable` rejected/not_started。模型消息 clear 与标注文档 `overlay.clear` 不同：不修改标注文档 revision、不涉及 cursor 状态；不新增持久化/日志原文或远程遥测。**限制**：仅静态/单测，未运行真实桌面/Electron/真实模型 E2E；无 id/revision 替换/更新、无幂等键/摘要去重；既有 E2E 证据早于本次后续变更。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。

> **2026-12-20 追加（H-10 overlay 消息 revision/幂等状态的可观测性与隐私边界，仅静态/单测）**：runtime 新增 per-session/turn 内存 `rtOverlayMessageState`（有界 32-id FIFO revision 表仅存 revision/digest/delivered；有界 64-key FIFO 幂等缓存仅存请求摘要与安全结果元数据，10 分钟 TTL；**不存消息/图形文本、不落盘、不写日志原文、不新增远程遥测**），在 turn-ended、session shutdown/cleanup 与新 session 重置，runtime 重启不保留。模型可见 `overlay_result` 上下文新增按需字段 `revision`、`currentRevision`（>0 时）、`duplicate=true`（仅幂等重放无新通知，不代表用户已读/同意）；冲突 `overlay/revision_conflict`/`overlay/idempotency_conflict` 映射为 rejected/not_started 并附固定安全消息与有界 `currentRevision`，不回显原始错误文本/key/摘要。能力 `extensions.overlay` additive 新增 `messageId`/`messageRevision`/`messageIdempotency`/`maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/`maxTrackedMessages:32`；`overlay.show`/`ui.overlayMessage` 仅新增可选 `revision`/`duplicate` 结果与通知元数据，不新增状态卡/diagnostics 字段或逐消息展示。**限制**：仅静态/单测，无真实 Electron/WGC/真实模型 E2E；缓存淘汰/过期后不再去重；clear 不支持按 id/revision 定向清除或自动 turn-end 显示清除；既有 overlay E2E 证据早于本次变更。详见 [`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](../../histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md)。

---

## 3. 修改方案

### 新增文件/模块

- Go：`internal/state/{store,sqlite,migrations,journal,checkpoint,resources}.go`；`internal/config/{schema,load,validate,effective}.go`；`internal/observability/{logger,metrics,diagnostics,ring}.go`；`internal/capabilities` 与配置/探测联动。
- 共享 schema：`config/ocu-config.schema.json`、协议/诊断 JSON 示例；Node `scripts/node-repl/ocu-config.mjs` 接入同一 schema/默认值校验，保留现有 `image.*` API 与 ENV 覆盖行为。
- CLI/脚本：`scripts/node-repl/open-computer-use-cli.mjs` 增加配置段/诊断/运行时状态展示（具体命令在 `09`）；`docs/configuration.md` 同步字段、默认值、优先级和隐私说明。
- 测试：`internal/state/*_test.go`（迁移/损坏/保留清理/journal 不存敏感参数/checkpoint 恢复不重放/资源 URI 校验/DPAPI 不可用路径）、`internal/config/*_test.go` 与 Node 配置测试共享默认值期望；fixture 验证无默认媒体/输入落盘与 DB DACL。

### 分步落地

1. **阶段 0/3**：先定义 `Store` 接口与内存实现，让 `03` scheduler/`06` consent 可注入 journal 钩子；实现配置文件 schema 与 Go/Node 双端校验测试（不依赖 DB）。
2. **阶段 5（或阶段 1 先极简文件 journal）**：实现 SQLite store/migrations/journal/checkpoint/resources；启动迁移/损坏策略、DACL、保留清理；接入 session/action/consent 事件；用测试证明重启/断连不自动重放。
3. **阶段 5 可观测性**：slog/metrics/诊断环形缓冲、helper 诊断转发、`ocu diagnostics/runtime status` 管道读取；在 `10` 的基线脚本中开始记录指标。
4. **阶段 6**：可选 DPAPI notes、日志轮转/安装目录权限、SBOM/许可、诊断导出支持包（用户主动导出脱敏诊断，不上传）。

### 对现有代码的影响

- 兼容模式默认不打开实时运行时 DB，不改变 `open-computer-use mcp` 的 stdout/文件副作用；若未来兼容模式写 journal，需单独开关，不悄悄创建本地数据库。
- Node `ocu-config.mjs` 现有 `image` 读写函数/配置路径不变；只扩展新段并加共享校验；`docs/configuration.md` 更新要与实际代码一致（同一提交）。
- `docs/RELIABILITY.md`、`docs/SECURITY.md` 需在阶段 5 同步恢复语义、数据保留/隐私边界；不把设计文档当成已实现能力。

---

## 4. 验证与风险

- **恢复**：运行中 kill/重启后，旧 `accepted/executing` 变 `interrupted/unknown`，pending consent 失效，overlay 恢复静态文档，media 不自动打开，客户端新 epoch 操作正常；同一 runtime 断连重连需显式 resume，队列不自动执行。
- **隐私**：文件系统监视断言默认不产生媒体文件；DB 查不到 `type_text`/`set_value` 原文、密码、确认 nonce；日志/诊断不含敏感正文/原始输入；notes DPAPI 配置生效且不可用时报错而非明文降级（若选择该模式）。
- **配置兼容**：旧 `config.json`（仅 image 或空）加载后默认值/优先级不变；ENV/CLI 覆盖行为与 `docs/configuration.md` 一致；Node/Go 默认值一致性测试通过；非法配置报字段路径，不静默忽略 strict 模式下关键段。
- **风险**：SQLite 纯 Go 驱动体积/许可/SBOM 需 ADR 验证；WAL 在高频写入下的延迟/磁盘占用需基线；DPAPI 只保护当前用户上下文，不能替代最小权限 ACL；journal 保留/清理要避免用户误以为“删除历史会停止运行”。诊断文件/DB 备份可能含元数据，安装器卸载/隐私说明需透明。

> **2026-12-20 追加（H-9 runtime/UI 思维摘要开关的可观测性与隐私，仅静态/单测）**：runtime `overlay.status` 结果新增 `thinkingSummaryPolicy`（`auto`/`off`）与 `limitations`（`off` 时 `["thinking_summary_unavailable"]`、`auto` 时 `[]`），v0.2 能力新增 `extensions.overlay.thinkingSummaryPolicy`，`off` 时 `extensions.limitations` 追加固定 `thinking_summary_unavailable`（severity `info`）条目；host 结果 JSON 的 `thinkingSummaryPolicy`/`limitations` 为 host CLI/reasoning 与成功 `overlay.status` 学习结果的去重合并（仅接受白名单 `thinking_summary_unavailable`，畸形/未知/旧缺失忽略，`off` 必报）。策略仅存于 runtime `pipeServer` 与 Electron main 内存，**不落盘、不写用户配置、不写日志原文、不新增远程遥测**；runtime/Electron 重启重置 `auto`（同一 Electron 存活期间 UI 重连重同步其本地偏好）。能力/通知/结果只含策略枚举与固定 limitation 代码/安全消息，绝不含摘要原文、提示词或凭据；`ui.overlayStatus` 通知 schema 不变，`off` 时省略 `thinkingSummary` 但保留 `phase`/`turnId`/`step`/`seq`/`updatedAt`。**限制**：仅静态/单测，无真实桌面/Electron/WGC/真实模型 E2E；无持久化/多 UI 仲裁（last-write-wins）；runtime 仅明确 `off` 才输出 limitation（不因缺失摘要自动产生），host 仅从成功的 `overlay.status` 学习 runtime 策略（退出前无调用则只报告 host/reasoning 策略）；`runtime.ps1` 未改、无 dist 重建。验证（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）：实现泳道 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed、`node --check` main/preload/renderer passed、Node 121/121 pass；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）。详见 [`20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`](../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md)。

> **2026-12-21 真实 E2E 可观测性/状态收敛（覆盖前文“仅静态/单测”；旧记录保留为历史）**：授权真机测试后 `scripts/tests/skydive/history-telemetry.mjs` 证据 `history-telemetry-run3`（`PASSED=true`、`failedChecks=[]`、`cleanupOk`）：H-1 缓存媒体遥测进入 `media.state`/`frame.meta`/`images.pull` 与帧元数据、`media.configure` 重置缓存；H-11 真实约 36s WGC 采集验证 window 响应的 `requestedWindowMs`/`endMs`/`availableWindowMs`/`oldest/newestCapturedAtUs`/`degraded`/`degradedReasons`/`staleGeometry` 等元数据、16 帧 chunked manifest（约 485,626 字节、16 KiB 块、JPEG SOI/EOI、升序）、`history_shorter_than_requested`/`frames_omitted_for_max_frames`/`endMs` 排除/短窗口、`historyWindowMs:0` 返回 `history_disabled`、`control.pause` 清空缓冲/资源（`history_empty`/旧 chunk `images/unavailable`）。`stub-overlay-history.mjs` 证据 `stub-overlay-history-run3`：零帧窗口元数据行 `images: [] window requestedWindowMs=100 endMs=99 ... degradedReasons=no_frames_in_window` 到达模型上下文且无伪造图片；H-10 `overlay_result` 渲染 revision/duplicate/冲突/cleared。**真实缺陷修复**：Electron `sendUiThinkingSummaryRequest` 未解包 `sendPipeRequest` 的 `{ok:true,value}`，导致 H-9 策略/状态同步失败；修复并加回归断言（见新 history）。验证：Node 121/121、`node --check` main/preload/renderer exit 0、Go vet/build exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` pass、`git diff --check` exit 0；`runtime.ps1`/Go 未改；`OCU_MODEL_API_KEY` 缺失，无真实模型 E2E。**残余限制**：不宣称未压缩/高 FPS 容量；多显示器/DPI 不变、仍单最新 chunked 资源；无逐原因计数器/状态卡历史展示、无持久化设置/多 UI 所有权、H-2 延后、H-6 CI runner 未验证。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。
