# 设计文档索引

用这个目录集中管理架构设计和产品设计文档。

建议约定：

- 一个主题一份文档。
- 每份文档写清当前状态和简短摘要。
- 关联引入它的 execution plan 或 spec。

## 初始文档

- `core-beliefs.md`

## 方向文档

- `skydive-realtime-computer-use.md`
  - 状态：方向指导（2026-12-15），尚未实现；Windows 优先、macOS 机会性跟进的 Skydive 形态实时 Computer Use MCP Runtime 拆解、职责边界、目标架构、还原度评估与分阶段重构路线。进入实现前需另建 execution plan。

## 详细设计

- `skydive-realtime/README.md`
  - 状态：长期详细设计基线（2026-12-15）；MVP Windows 实时核心已实现并冻结于 commit `fe59642` / tag `skydive-mvp-2026-12-20`（2026-12-20）；当前 MVP 范围以 `12-mvp.md` 为准、协议以 `13-protocol-v0.1.md` 为准；进程/模式边界、模块地图、跨模块约定与 ADR/spike 清单。
  - 评审与交付：`skydive-realtime/11-design-review.md`、`skydive-realtime/12-mvp.md`、`skydive-realtime/13-protocol-v0.1.md`、`skydive-realtime/adr/README.md`、`skydive-realtime/spikes/README.md`、`../exec-plans/active/20261215-skydive-realtime-mvp.md`。
  - 模块文档：
    - `skydive-realtime/01-session-core-and-protocol.md`：Session Core、正交状态机、命名管道信令、WebRTC 数据通道与实时协议。
    - `skydive-realtime/02-media-pipeline.md`：WGC/DXGI + Media Foundation 连续视频、帧元数据、环形缓冲与自适应码率。
    - `skydive-realtime/03-action-scheduler.md`：动作流解析、队列/抢占、等待条件、取消边界与 legacy 工具适配。
    - `skydive-realtime/04-input-takeover.md`：物理输入监控/分类、接管状态机、held-input 注册表、停止入口与释放守护。
    - `skydive-realtime/05-overlay-and-annotations.md`：Windows 透明覆盖层、窗口锚定、光标运动与标注模型。
    - `skydive-realtime/06-safety-and-consent.md`：确定性安全规则、动作摘要/一次性确认、宿主 elicitation/策略 hook、采集授权与兼容策略。
    - `skydive-realtime/07-state-and-observability.md`：SQLite journal/checkpoint/resources、统一配置、日志/指标/诊断。
    - `skydive-realtime/08-windows-native-helper.md`：原生 helper 线程/进程模型、双管道 IPC、生命周期与 UIA bridge 迁移边界。
    - `skydive-realtime/09-client-sdk-and-compat.md`：Node/TS SDK、stdio 兼容桥、REPL 取消/server-request 修正、CLI 与能力报告。
    - `skydive-realtime/10-delivery-testing-roadmap.md`：打包/签名/引导、测试分层与 fixture、性能基线、阶段 0–6 路线与验收门槛。
    - `skydive-realtime/11-design-review.md`：设计评审结论、P0/P1 与 N1–N13 处置、Oracle/Explorer 核对结果、遗留冻结项与 MVP 建议。
    - `skydive-realtime/12-mvp.md`：Windows 本地实时纵切片 MVP（Electron 参考客户端 + runtime serve + 原生媒体 helper）、最小协议、里程碑与可执行验收。
    - `skydive-realtime/13-protocol-v0.1.md`：v0.1 最小实时协议冻结规范（方法/通知/错误/状态权限/动作流/取消/确认摘要与测试向量）。
    - `skydive-realtime/14-requirements-priorities.md`：需求优先级与 2026-12-19 新增需求（Major/High/Medium/Low；最小 Agent 后端、成本控制、图片优先感知/图像缓冲、状态卡片及框架门禁）。
    - `skydive-realtime/15-next-phase-requirements-baseline.md`：下一阶段初步代码设计输入（2026-12-20）；整理 MR-3 图片优先感知、MR-2 成本控制、MR-1 最小 Agent 后端、MR-4 状态卡片的需求、边界、验收、设计顺序与待确认问题，锚定 MVP 快照 `fe59642` / tag `skydive-mvp-2026-12-20`。
    - `skydive-realtime/adr/README.md`：ADR 0001–0007（WebRTC、helper、runtime/Electron、确认、存储、UIA、协议冻结）。
    - `skydive-realtime/spikes/README.md`：S1/S2 阻断 spike 执行计划与证据/门槛。
  - 评审与 MVP 状态：评审完成（2026-12-15，有条件进入 MVP）；v0.1 协议冻结；S1 按用户决定豁免（RTC 仅本机 loopback 设计）；S2 原生确认对话框/指示窗像素排除、动作投递、5 分钟连续稳定性（16985 帧/56.62fps/maxGap 91.7ms）、慢 UIA、grant-reuse、无落盘/清理与性能基线 JSON 已实测；QPC/渲染端延迟已在 6 秒短场景实测（signal 672ms、首帧 3741.5ms、capture→encode→Go receive p50 13.783ms/p95 18.325ms、parse→dispatch 0.489ms n=1），5 分钟 QPC 联合重跑按用户决定跳过；2026-12-20 按用户决定直接收尾并等待真实模型测试；仍未完成硬件 H.264 MFT（degraded）、负向 GUI/set_value/type_text 真实夹具、Job Object 强杀独立验收、legacy tools/call golden、runtime status 实时摘要与 CI 交互式 E2E。2026-12-20 已创建 MVP 代码快照 commit `fe59642` / tag `skydive-mvp-2026-12-20`，并整理下一阶段需求基线 `skydive-realtime/15-next-phase-requirements-baseline.md`（初步代码设计输入）。
  已补充 v0.1 协议冻结规范、ADR 包、S1/S2 spike 计划与 2026-12-19 需求优先级；2026-12-16 实测 Electron 45.7.0 ↔ runtime 控制面闭环，2026-12-19 完成真实 Electron 45.7.0 ↔ runtime 1.1.7 ↔ helper 0.1.0 E2E（<video> 真解码、采集授权 allow/deny、受保护目标确认 allow、S2 确认期间暂停采集规避对话框入镜、指示窗/授权复用像素排除、慢 UIA、5 分钟耐久、无媒体落盘与清理，e2e-s2fix4/grant-reuse-final/slow-uia-final/e2e-5min 均通过）并补齐 Go/Node 共享向量、legacy golden 子集、Windows Node 基线 55/55、scripts/tests/skydive 实时 E2E 套件与性能基线 JSON（`skydive-realtime/baselines/2026-12-19-mvp-windows.json`；QPC 延迟短场景 `e2e-metrics-smoke2` 已补测）；仍缺硬件 H.264 MFT、部分负向 GUI/动作真实夹具、Job Object 强杀独立验收、legacy tools/call golden、runtime status 实时摘要、CI 交互式 E2E 与真实模型测试；执行计划见 `exec-plans/active/20261215-skydive-realtime-mvp.md`。
