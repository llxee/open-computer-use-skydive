# ADR-0005：持久化存储（SQLite）后置

- 状态：`Deferred`（阶段 5 前做 spike/ADR 复核）
- 日期：2026-12-15
- 关联：[`../07-state-and-observability.md`](../07-state-and-observability.md)、[`../12-mvp.md`](../12-mvp.md) §2.2、[`../11-design-review.md`](../11-design-review.md) P1-15/P1-16

## 背景

长期方案需要保存动作 journal、checkpoint、任务/笔记资源与配置，`07` 提出的基线是嵌入式 SQLite（纯 Go `modernc.org/sqlite` 或等价实现，经 `state.Store` 接口隔离）。但 SQLite/journal 原计划在阶段 5 才实现，而 MVP 的取消/确认/结果语义已经需要可审计的事件记录；如果在 MVP 提前引入数据库，会把依赖、许可、SBOM、体积、迁移与损坏恢复问题带进首个纵切片。

## 决策

1. **长期方案不变**：SQLite（`modernc.org/sqlite` 或等价纯 Go 驱动，避免 CGO/外部 DLL）+ journal/checkpoint/resources 表作为阶段 5 目标；经 `state.Store` 接口隔离，若复核发现体积/许可/性能不适配可替换为等价 bbolt/文件存储，但保留记录语义与迁移版本。
2. **MVP/早期内存实现**：阶段 1–4 及 MVP 使用内存 `Journal`、`ConsentBroker`、`Checkpoint` 接口实现，配合 stderr 结构化 JSON 日志作为诊断/审计输出；不提前引入 SQLite 依赖，不持久化确认 nonce、敏感参数正文或媒体。
3. **恢复语义不依赖重放**：未派发的 `accepted`/`resolving`/`awaiting_consent`/`queued` 在恢复/中断时记为 `cancelled` 或 `interrupted` + `delivery=not_started`；已调用后端且无法确认副作用的 `executing` 记为 `interrupted` + `delivery=unknown`；已确认 `delivered` 保留。任何 `partial`/`unknown` 永久禁止自动重放，MVP 本身不支持恢复/重连。
4. **日志与隐私**：MVP 的 stderr 结构化日志只记录事件摘要、规则/决策结果、actionId、revision、耗时与脱敏目标；不记录 `type_text`/`set_value` 正文、密码、token 或媒体数据。默认不落盘媒体。
5. **阶段 5 复核项**：采用前必须做 spike 并重新确认或修订本 ADR：依赖许可与 SBOM、二进制体积、WAL/高频写入性能与磁盘占用、损坏备份/恢复、迁移机制、表列命名映射（JSON camelCase ↔ SQLite snake_case）、DPAPI/ACL 与保留清理策略。

## 后果

- **正向**：MVP 无数据库依赖与迁移负担，启动简单且默认零落盘；接口先行让阶段 5 接入 SQLite 不改变上层调用语义；恢复矩阵把“不重放”原则在内存日志阶段就固定下来。
- **代价**：MVP 重启后无历史 journal/checkpoint/资源恢复；诊断主要依赖 stderr 日志，跨会话查询能力有限；内存实现不能替代持久化审计。
- **风险**：阶段 5 引入 SQLite 时若接口设计不足可能需要补字段/迁移；纯 Go SQLite 的体积、许可与性能可能不达预期；日志若实现不慎可能泄露敏感参数。均需在阶段 5 spike 与代码评审中复核。

## 备选方案

- **MVP 直接引入 SQLite**：提前承担依赖/迁移/损坏处理复杂度，与“不提前引入数据库依赖”的评审结论冲突，不采用。
- **MVP 用 JSONL 文件落盘 journal**：仍需定义轮转、权限、损坏与保留策略，且容易演变成未经验证的持久化契约，MVP 只用 stderr 结构化日志。
- **使用 CGO SQLite 或外部数据库服务**：引入 CGO/工具链/常驻服务负担，违背纯 Go 便携目标，不采用。

## 验证 / 后续

- MVP 验收只验证：内存 Journal/ConsentBroker 行为、结构化 stderr 日志字段完整且无敏感正文、无默认媒体文件落盘、结果/取消语义不重放。
- 阶段 5 前安排 SQLite spike 并更新本 ADR（状态转为 `Accepted` 或替换方案），补齐迁移/损坏恢复/权限/保留测试与 SBOM 记录；在此之前不得把 SQLite 写成已实现能力。
