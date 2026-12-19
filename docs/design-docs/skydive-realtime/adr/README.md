# Skydive 形态实时运行时 ADR 索引

> 状态：2026-12-15 建立，2026-12-19 新增 MR-2/MR-3 提案 ADR（Proposed）；对应设计基线 [`../README.md`](../README.md)、评审记录 [`../11-design-review.md`](../11-design-review.md)、MVP 范围 [`../12-mvp.md`](../12-mvp.md) 与需求优先级 [`../14-requirements-priorities.md`](../14-requirements-priorities.md)。本目录只记录架构决策，不改运行时代码。
>
> 事实优先级：MVP 范围/验收以 `../12-mvp.md` 为准，协议字段/方法/错误/权限以 `../13-protocol-v0.1.md` 为准；其余设计冲突按 `../11-design-review.md` 和 ADR 决策处理，`01`–`10` 是长期架构且不自动构成 MVP 承诺。

## 1. 状态约定

| 状态 | 含义 |
| --- | --- |
| `Accepted for MVP` | MVP 按此决策实施；若依赖验证项未通过，按 ADR 内“验证/后续”降级或回到 `Proposed` |
| `Accepted for MVP（实现前须按执行计划验证）` | 决策方向已定，但具体参数/行为须由 execution plan 中的 spike 或回归验证回写 |
| `Proposed — pending S1 spike` | 方向已选，但以 S1 阻断 spike 证据为生效前提 |
| `Proposed — pending S2 spike` | 方向已选，但以 S2 阻断 spike 证据为生效前提 |
| `Proposed — 待设计评审/原型验证` | 后续里程碑方向与主要约束已记录，尚未评审通过或实现；需完成协议扩展草案、安全评审与原型验证后才能升级状态 |
| `Deferred` | 明确不在 MVP 实现；进入对应阶段前需做 spike 或复核，必要时新开 ADR |
| `Superseded` | 已被后续 ADR 替代（保留历史，不删除） |

## 2. 模板约定

每篇 ADR 至少包含：标题、状态、日期（`2026-12-15`）、背景、决策、后果（正向 / 代价 / 风险）、备选方案、验证/后续。新增 ADR 规则：

- 文件命名 `NNNN-kebab-case-title.md`，编号连续不复用；被替代的 ADR 只改状态并链接新 ADR。
- 只写与现状/已冻结决议一致的内容；未验证的数字或行为必须显式标为“待 spike 回写”，不得写成既成事实。
- 引用其他文档使用仓库相对路径；跨模块链接指向 `../01-...` 至 `../13-...`。
- 涉及协议语义的规范性内容不在 ADR 内重写，统一引用 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md)。

## 3. 决策清单

| 编号 | 主题 | 状态 | 主要依据/关联文档 | 验收/依赖 |
| --- | --- | --- | --- | --- |
| [`0001`](0001-webrtc-pion-local-transport.md) | 本机 WebRTC 传输：Go 内嵌 Pion | `Proposed — pending S1 spike` | [`../01-session-core-and-protocol.md`](../01-session-core-and-protocol.md)、[`../02-media-pipeline.md`](../02-media-pipeline.md)、[`12-mvp.md §6 S1`](../12-mvp.md) | S1：Chromium↔Pion H.264/DataChannel、候选集合、`a=max-message-size`、无外部流量 |
| [`0002`](0002-native-helper-media-pipeline.md) | 原生 helper 与 MVP 媒体管线 | `Proposed — pending S2 spike` | [`../02-media-pipeline.md`](../02-media-pipeline.md)、[`../08-windows-native-helper.md`](../08-windows-native-helper.md)、[`12-mvp.md §6 S2`](../12-mvp.md) | S2：WGC→D3D11→MF H.264→双管道→Pion→Electron 解码、Job Object |
| [`0003`](0003-runtime-and-electron-host-model.md) | 运行时会话模型与 Electron 参考宿主 | `Accepted for MVP（实现前须按执行计划验证）` | [`../09-client-sdk-and-compat.md`](../09-client-sdk-and-compat.md)、[`12-mvp.md §3`](../12-mvp.md)、[`../README.md §3`](../README.md) | M0/M3/M4 验收：单实例、三进程信任边界、旧路径零回归 |
| [`0004`](0004-consent-and-capture-authorization.md) | 采集授权与受保护目标确认 | `Accepted for MVP` | [`../06-safety-and-consent.md`](../06-safety-and-consent.md)、[`12-mvp.md §4.4`](../12-mvp.md) | M1/M3 验收：pipe-only 决策、一次性挑战、digest/HMAC、重校验 |
| [`0005`](0005-persistent-store-deferred.md) | 持久化存储（SQLite）后置 | `Deferred`（阶段 5 前复核） | [`../07-state-and-observability.md`](../07-state-and-observability.md)、[`11-design-review.md P1-15`](../11-design-review.md) | MVP 用内存接口 + stderr 日志；阶段 5 前 spike/ADR 复核 |
| [`0006`](0006-native-uia-worker-deferred.md) | 原生 UIA worker 后置 | `Deferred`（不阻塞 MVP） | [`../08-windows-native-helper.md §2.5`](../08-windows-native-helper.md) | 保留 PowerShell bridge；后续独立 worker 逐项等价迁移 |
| [`0007`](0007-protocol-v0.1-freeze.md) | 协议 v0.1 冻结 | `Accepted for MVP` | [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md)、[`11-design-review.md`](../11-design-review.md)、[`12-mvp.md §6`](../12-mvp.md) | 实现前补 Go/TS 共用测试向量；变更走新 ADR/协议版本 |
| [`0008`](0008-image-first-perception.md) | 图片优先感知与有界图像缓冲 | `Proposed — 待设计评审/原型验证` | [`../14-requirements-priorities.md §3.3`](../14-requirements-priorities.md)、[`../02-media-pipeline.md`](../02-media-pipeline.md)、[`../08-windows-native-helper.md`](../08-windows-native-helper.md)、[`../06-safety-and-consent.md`](../06-safety-and-consent.md) | 协议扩展草案、Image Tap/缓冲/取图接口设计、受保护窗口图像策略、像素排除与原型验收；先于实现 |
| [`0009`](0009-cost-control-sampling-and-fps.md) | 成本控制：手动下采样与最大 FPS | `Proposed — 待设计评审/原型验证` | [`../14-requirements-priorities.md §3.2`](../14-requirements-priorities.md)、[`../02-media-pipeline.md`](../02-media-pipeline.md)、[`../08-windows-native-helper.md`](../08-windows-native-helper.md)、[`0008`](0008-image-first-perception.md) | 协议扩展草案、缩放/抽帧语义与动态配置边界测试、requested/effective 上报；不修改 v0.1 |

## 4. 协议规范性内容位置

实时协议 v0.1 的方法、通知、状态权限矩阵、错误码、canonical digest/HMAC 与测试向量要求，以 [`../13-protocol-v0.1.md`](../13-protocol-v0.1.md) 为规范性来源（由协议冻结任务维护）。本目录的 ADR 只记录“为什么这样定”及跨模块约束，不复制协议字段表。
