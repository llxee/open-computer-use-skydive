# Skydive 形态实时运行时详细设计文档

用户要求先了解当前项目，读取 `docs/design-docs/skydive-realtime-computer-use.md`，并生成可支持后续开发的详细设计文档（按模块拆分），在文档中标明各功能的框架设计和简要修改方案。

- 新增 `docs/design-docs/skydive-realtime/README.md`：详细设计总览、必须保持的约束、进程/模式边界、模块拓扑、跨模块身份/时钟/坐标/结果语义、模块文档地图与 ADR/spike 清单。
- 新增 10 份模块设计文档：
  - `01-session-core-and-protocol.md`：Session Core 正交状态机、命名管道信令与发现、WebRTC 数据通道（`ocu.control`/`ocu.events`/`ocu.blob`）、实时 profile 方法/通知/幂等/背压/取消/恢复约定与修改方案。
  - `02-media-pipeline.md`：Windows WGC/DXGI + Media Foundation 连续采集编码、帧元数据、内存环形缓冲、自适应码率、采集授权/隐私指示器、覆盖层排除与修改方案。
  - `03-action-scheduler.md`：统一 Action 模型、NDJSON 增量解析、单执行器队列/抢占、WaitEngine、目标身份/陈旧检查、取消结果语义与 legacy 工具适配。
  - `04-input-takeover.md`：物理输入监控/注入分类、接管流程、停止入口（双 Esc/全局热键/停止浮层）、HeldInputRegistry/lease/TTL/释放守护与限制。
  - `05-overlay-and-annotations.md`：Windows 透明无焦点覆盖层、窗口锚定、光标运动规范/金样本、标注文档与协议、采集排除和清理策略。
  - `06-safety-and-consent.md`：SafetyGate 分层规则、canonical action digest、一次性确认挑战/TOCTOU 重校验、宿主 elicitation/本地面板/Windows Hello、policy hook、采集授权与 compat/strict 迁移。
  - `07-state-and-observability.md`：SQLite journal/checkpoint/resources、恢复不自动重放语义、统一配置 schema、日志/指标/本地诊断与隐私边界。
  - `08-windows-native-helper.md`：原生 helper 职责、双命名管道 IPC 协议、线程/COM 模型、生命周期/崩溃降级、构建分发与 PowerShell UIA bridge 迁移边界。
  - `09-client-sdk-and-compat.md`：Node/TS 参考 SDK、`mcp --via-runtime` 兼容桥、Node REPL 取消/server-request 修正、`ocu` CLI 扩展与单一 CapabilityRegistry。
  - `10-delivery-testing-roadmap.md`：构建/签名/安装/引导、测试分层与 fixture/人工 runbook、性能基线方法、阶段 0–6 交付内容与验收门槛。
- 更新 `docs/design-docs/index.md`：保留既有方向文档条目，新增“详细设计”分区登记总览与 10 份模块文档。
- 本轮只改文档，未修改运行时代码、配置或测试脚本；未执行完整测试（无代码变更）。
- 关键决策基线：同一 Go 二进制的兼容模式与单实例 `runtime serve` 并存；原生 helper 负责 WGC/Media Foundation、DirectComposition 覆盖层/输入监控，不接触网络/数据库/业务状态机；WebRTC 基线为 Go 内嵌 Pion（ADR-001 spike 验证）；协议 profile 为 `io.opencomputeruse/realtime/v1`；安全确认绑定 epoch/revision/snapshot/action digest，批准仅来自宿主 elicitation 或本地确认面板；恢复/取消不自动重放 `partial/unknown` 动作。
- 下一步：按 `10` 阶段 0 建立 execution plan，先完成协议/状态机向量、包边界抽取与 ADR-001~006 spike，再进入实现。
