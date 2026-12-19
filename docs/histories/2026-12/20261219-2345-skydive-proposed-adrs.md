# Skydive 新需求架构决策提案（ADR-0008 / ADR-0009）

日期：2026-12-19

## 范围

等待专用真实设备测试 subagent 期间推进文档工作：为 2026-12-19 新增的 Major（MR-3 图片优先感知）与 High（MR-2 成本控制）需求建立 Proposed ADR，明确设计门禁与开放决策；不改生产代码、不改冻结的 MVP / v0.1 协议，也不触碰测试 subagent 的 `scripts/tests/skydive/**` 范围。

## 新增与更新

- 新增 `docs/design-docs/skydive-realtime/adr/0008-image-first-perception.md`（状态 `Proposed — 待设计评审/原型验证`）：
  - 独立于 WebRTC 的图片感知路径，首选 helper Image Tap 从同一授权 WGC 采集生成下采样图片；过渡期解码方案须同元数据/授权模型。
  - 有界内存 Visual Frame Buffer：`bufferMinFps <= maxFps`，`maxBufferImages`/`maxBufferBytes`/帧龄上限，最旧淘汰，不落盘，session 结束/抢占清空。
  - Turn-gated Pull：模型 busy 期间只入缓冲，不主动发送；显式请求最新/最近 N/`sinceFrameId`，图片字节不通过高频 `ocu.control` JSON。
  - 用户新请求可配置 `interrupt`（建议默认，安全边界取消不重放 + 新 turn 当前上下文）或 `queue`。
  - 帧元数据与新鲜 `observe` 坐标校验、方法/版本化（v0.1 冻结，新协议版本/协商能力）、隐私外发告知、受保护窗口图像策略与像素排除前置。
- 新增 `docs/design-docs/skydive-realtime/adr/0009-cost-control-sampling-and-fps.md`（状态 `Proposed — 待设计评审/原型验证`）：
  - `scalePercent` 为宽高线性缩放（整数 10–100 步长 5 默认 100；50% = 1920×1200→960×600，像素 25%，奇数取整待定稿）。
  - `maxFps`（1..30 待定稿）在采集与投递两侧强制抽取/丢帧，不补帧、不积压、不突发；源低帧率不伪造提高。
  - 同时作用于视频轨与图片路径；`bufferMinFps <= maxFps`；配置通过新协商能力/后续协议版本（`media.configure` 或下版选项），不改冻结 v0.1。
  - `requested`/`effective` 与实际宽高/FPS/丢帧上报，能力与不支持情况下 `unavailable`/`degraded`；安全不变量不变。
- 更新 `docs/design-docs/skydive-realtime/adr/README.md`：新增状态 `Proposed — 待设计评审/原型验证`，决策清单加入 0008/0009。
- 更新 `docs/design-docs/skydive-realtime/14-requirements-priorities.md`：Major 设计门与关联文档链接加入 0008/0009 提案。
- 未修改 `13-protocol-v0.1.md`（保持冻结）与 `12-mvp.md` 冻结验收范围。

## 验证

- 新增/更新文档链接已写入并检查存在；`git diff --check` 退出码 0（仅既有 CRLF 提示）。
- 新增 ADR 均为 `Proposed`，未宣称已实现或已评审通过；后续需协议扩展草案、安全评审（受保护窗口图像策略/对话框像素排除）与原型验收后再升级状态。

## 遗留

- ADR-0008/0009 待评审项：`scalePercent` 范围/默认/取整、`maxFps` 上限与抽帧算法、图片格式/质量与 Image Tap 放置、缓冲默认上限、抢占默认策略与 provider cancel 边界、外发告知/受保护窗口图片策略、新协议版本/能力命名、动态重配置边界。
- 专用真实设备测试 subagent `ses_d71620ddaffeptY5oH804vHXsO` 仍在后台运行，其结果待回收后补充测试文档与历史记录。
