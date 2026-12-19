# Skydive 形态实时 Computer Use Runtime 指导文档

用户要求探索当前项目并回答如何重构为类似 Codex Skydive 的形态：除需要 LLM 支持的部分（如 chunked prefill）外尽量实现，连接方式考虑基于 WebRTC 的 MCP；同时明确本项目是 MCP 服务而非集成产品。随后要求将报告整理为项目指导文档，并加入平台优先级：首要支持 Windows，在条件允许时再考虑 macOS。

- 新增 `docs/design-docs/skydive-realtime-computer-use.md`：详细记录 Skydive 官方事实与第三方静态拆解、MCP 服务与宿主/模型职责边界、Windows 优先的当前基线与差距、目标全双工 WebRTC-MCP Runtime 架构、只改本项目的还原度矩阵、分阶段重构路线、风险与非目标、参考来源。
- 更新 `docs/design-docs/index.md`：登记该方向文档与状态。
- 本轮未修改运行时代码；未新增 execution plan，进入实现前按 `docs/PLANS_GUIDE.md` 另建。

Windows 优先体现在目标架构、媒体/覆盖层/输入接管实现要点、还原度评估与阶段路线均以 Windows 为第一个完整交付；macOS 现有实现与光标/输入监控经验作为后续机会性复用资产，Linux 仅保持兼容。
