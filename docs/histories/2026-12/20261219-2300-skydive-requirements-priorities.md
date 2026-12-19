# Skydive 需求优先级与 2026-12-19 新增需求

日期：2026-12-19

## 背景

用户提出四项新需求并要求给当前需求文档各部分排优先级（Major / High / Medium / Low）。本轮只做需求收口与设计边界记录，不改动已冻结的 MVP/v0.1 协议，也不在本轮直接实现新功能。

## 优先级分层与新需求归属

- **Major（必须优先做，涉及框架/协议/安全设计）**：
  - M-1 Session Core 与协议/版本协商；
  - M-2 媒体平面与传输架构；
  - M-3 动作调度与取消语义；
  - M-4 安全与信任边界；
  - M-5 图片优先感知（**新增需求 MR-3**）；
  - X-1 旧路径零回归（Major 约束）。
- **High**：
  - H-1 成本控制（**新增需求 MR-2**：手动画面采样率 + 最大 FPS）；
  - H-2 真实媒体 S1/S2、无外部流量、像素排除、性能基线；
  - H-3 `observe` + 流式动作实机链路；
  - H-4 原生确认/采集授权与失败/取消路径；
  - H-5 能力/诚实降级/可观测性；
  - H-6 测试基线/向量/fixture/自动化；
  - H-7 Electron 参考宿主与最小 CLI。
- **Medium**：
  - MD-1 最小 Agent 后端（**新增需求 MR-1**）；
  - MD-2 程序与 LLM 状态卡片（**新增需求 MR-4**）；
  - MD-3 覆盖层/标注/agent 光标；
  - MD-4 物理输入接管/held input/停止热键；
  - MD-5 本地状态/恢复/资源；
  - MD-6 打包/签名/供应链。
- **Low**：
  - L-1 音频；L-2 多显示器/窗口/缩放/DPI/HDR；L-3 高级编码/ABR；L-4 macOS/Linux 实时扩展；L-5 多会话/重连/资源流式。
- **非目标**：模型训练/托管/推理服务、账号/计费/云同步、模型层安全判断、自批准、控制协议直接传输私有模型内容。

新增需求详细验收与开放问题见 [`14-requirements-priorities.md`](../../design-docs/skydive-realtime/14-requirements-priorities.md)。

## 关键设计决议（文档层）

1. **MR-3 图片优先感知为 Major**：必须先完成框架/协议/安全设计再写代码；与 WebRTC/`<video>` 解耦，作为独立图片感知路径（helper Image Tap → 下采样图片帧 → 有界内存图像缓冲 → turn-gated pull 投递），不改变 v0.1 已冻结协议；图片帧默认内存驻留、不落盘、不阻塞关键路径；缓冲上限（帧数/字节）、最小等待帧率、用户新请求插队/重开策略可配置（`interrupt` 建议默认，需 ADR 定稿；也支持 `queue`）。
2. **MR-2 成本控制为 High**：`scalePercent` 按宽高线性缩放（如 50% 将 1920×1200 变为 960×600，像素数 25%，保持宽高比与坐标换算元数据）；`maxFps` 在采集与投递两侧强制（丢帧/抽取、不积压不突发），通过新协商能力/`media.configure` 或后续协议版本提供，不破坏既有 v0.1。
3. **MR-1 最小 Agent 后端为 Medium**：产品自带本地参考 agent loop/model adapter，通过 `AgentBackend` 契约调用用户配置的模型提供方/本地模型；不把模型推理或托管放进 runtime/renderer；默认优先走 MR-3 图片路径，遵守安全门、成本控制与用户取消/抢占；凭证仅本地。
4. **MR-4 状态卡片为 Medium**：紧凑非阻塞卡片展示 runtime/program 状态与 LLM/agent 状态（如流式/采集/图像缓冲、thinking/requesting_images/acting/awaiting_consent/error）；脱敏、限频、对采集内容保护/像素排除、无任何授权按钮，不能替代原生确认。
5. **当前 MVP 与真实媒体验收不降级**：新需求作为后续里程碑优先级池；已有 S1/S2、原生对话框像素排除、5 分钟稳定性、性能基线等 MVP 收尾门槛继续保留。

## 修改文件

- 新增 `docs/design-docs/skydive-realtime/14-requirements-priorities.md`（优先级矩阵、MR-1~MR-4 规格/验收/依赖/开放决策）。
- 更新 `docs/design-docs/skydive-realtime/README.md`（增量需求说明、文档表、不对非目标误解 MR-1）。
- 更新 `docs/design-docs/index.md`（新增文档索引与状态）。
- 更新 `docs/design-docs/skydive-realtime/12-mvp.md`（顶部注明增量需求后置，不改冻结范围与 v0.1 协议）。
- 更新 `docs/exec-plans/active/20261215-skydive-realtime-mvp.md`（新增“后续需求与优先级（2026-12-19 增量）”与决策记录）。
- 更新 `docs/ARCHITECTURE.md`（实施门槛与文档链接补充 14 号文档）。

## 验证与遗留

- `git diff --check` → exit 0（仅既有 CRLF 提示）；文档内部链接与新增文件已确认存在；本轮未改生产代码。
- 待评审的开放决策：采样比例取整/default、`maxFps` 刷新上限、图片格式/质量与 Image Tap 放置（helper 或过渡解码）、缓冲默认上限、抢占默认策略/provider cancel 边界、图片外发与受保护窗口图片策略/原生对话框像素排除、后续协议版本命名与外部宿主接入。
- 后台专用测试 subagent 仍独立运行其真实设备测试包（写 `scripts/tests/skydive/**` 与临时证据目录），与本次文档改动不重叠。
