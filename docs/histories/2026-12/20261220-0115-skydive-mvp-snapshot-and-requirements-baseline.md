# Skydive MVP 代码快照冻结与下一阶段需求整理

日期：2026-12-20

## 用户请求

> 保留当前mvp代码版本，整理需求，我们准备完成初步代码设计

## 处理结果

### 1. 保留当前 MVP 代码版本

- 将此前所有已实现但未提交的 Windows 实时 MVP 变更（Go runtime、原生 helper、Electron 参考宿主、协议向量、legacy golden 子集、真实 E2E 测试套件、QPC 指标、性能基线与设计/历史文档，共 185 个文件）提交到 `main`：
  - commit：`fe59642` — `feat(skydive): deliver Windows realtime MVP baseline`
  - annotated tag：`skydive-mvp-2026-12-20` — `Skydive Windows realtime MVP baseline snapshot (2026-12-20)`
- 提交后工作区干净；本地快照可随时检出/回滚，未推送到远端。
- 未将 `dist/`、`clients/electron/node_modules/`、`apps/OpenComputerUseNativeWindows/build/` 等已忽略产物纳入提交；无机器绝对路径或临时证据写入仓库。

### 2. 整理需求（初步代码设计输入）

- 新增 [`docs/design-docs/skydive-realtime/15-next-phase-requirements-baseline.md`](../../design-docs/skydive-realtime/15-next-phase-requirements-baseline.md)，作为初步代码设计的需求基线：
  - 明确 MVP 快照锚点、冻结协议 v0.1 不可改、旧路径零回归、S1 豁免（RTC loopback-only）、安全不变量与能力诚实约束；
  - 按优先级整理 MR-3 图片优先感知（IMG-1～IMG-7）、MR-2 成本控制（COST-1～COST-4）、MR-1 最小 Agent 后端（AGT-1～AGT-3）、MR-4 状态卡片（CARD-1～CARD-3）及各自验收口径；
  - 给出设计门顺序（MR-3/MR-2 契约与协议/安全设计先行，随后 High 实现，再接入 MR-1/MR-4）；
  - 汇总初步代码设计前需确认的 8 个开放问题（Q1～Q8）：`scalePercent` 范围/取整、图片格式与编码位置、v0.2/能力命名与图片传输通道、缓冲默认值与动态配置、turn 抢占默认与模型取消边界、受保护目标外发/告知策略、Agent 后端进程形态、状态卡片宿主与状态事件通道；
  - 保留 MVP 已知限制清单（硬件 H.264 MFT degraded、约 50fps 接收、负向 GUI/`set_value`/`type_text` 夹具、Job Object 强杀、legacy `tools/call` golden、`runtime status` 实时摘要、交互式 CI、5 分钟 QPC 重跑跳过等），不因新需求掩盖。
- 同步更新：
  - [`docs/design-docs/skydive-realtime/14-requirements-priorities.md`](../../design-docs/skydive-realtime/14-requirements-priorities.md)：标注快照锚点与设计输入文档 `15`，保留原优先级主表；
  - [`docs/design-docs/index.md`](../../design-docs/index.md)：补充文档 15、MVP 快照与需求整理状态；
  - [`docs/design-docs/skydive-realtime/README.md`](../../design-docs/skydive-realtime/README.md)：更新实现状态与文档地图；
  - [`docs/exec-plans/active/20261215-skydive-realtime-mvp.md`](../../exec-plans/active/20261215-skydive-realtime-mvp.md)：在状态区固定快照 commit/tag 与下一阶段需求输入。

## 验证

- `git log -1 --oneline` 输出 `fe59642 feat(skydive): deliver Windows realtime MVP baseline`
- `git tag -n2 skydive-mvp-2026-12-20` 显示 annotated tag 说明
- 提交后 `git status --short` 为空（上述需求整理文档作为后续独立文档提交）
- 需求文档检查：存在 `IMG-1`～`IMG-7`、`COST-1`～`COST-4`、`AGT-1`～`AGT-3`、`CARD-1`～`CARD-3`、`Q1`～`Q8` 与基线 commit/tag 引用

## 下一步

等待用户/评审确认 `15-next-phase-requirements-baseline.md` 中的优先级顺序与开放问题（至少 Q1～Q6 的契约级决定）后，开始完成下一阶段初步代码设计（协议 v0.2/可协商能力草案、采样与图片管线、图像缓冲与 turn 状态机、Agent 接口/状态事件模型）。
