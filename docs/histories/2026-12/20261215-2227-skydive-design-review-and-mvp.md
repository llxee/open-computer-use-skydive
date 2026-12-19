# 2026-12-15 22:27 Skydive 实时设计评审与 MVP

## 用户诉求

> 下一步，同步做两件事
> 1. 检查实现文档是否合理
> 2. 设计MVP
>
> 记得派发subagent帮你

## 本轮工作

- 先阅读 `docs/design-docs/skydive-realtime-computer-use.md` 与现有 `docs/design-docs/skydive-realtime/` 的 01–10 详细设计，再用两个只读 subagent 交叉检查：
  - `oracle`：架构与协议评审，核对一致性、失败语义、并发和 MVP 收敛。
  - `explorer`：核对 `apps/OpenComputerUseWindows/main.go`、`mcp_transport.go`、`prewarmed_bridge.go`、`runtime.ps1`、`scripts/node-repl/`、npm 打包与现有测试/CI 的真实实现。
- 新增：
  - `docs/design-docs/skydive-realtime/11-design-review.md`：评审结论、P0/P1/N1–N13 处置、代码事实核对、修订记录与待冻结项。
  - `docs/design-docs/skydive-realtime/12-mvp.md`：Windows 本地实时纵切片 MVP 的范围、信任边界、v0.1 最小协议、里程碑与可执行验收。
- 修订现有设计文档以消除契约矛盾：
  - `README.md`：epoch 生命周期（同一活 session 内重连/接管/恢复不改 epoch）、revision 与目标新鲜度分离、`appendSeq`/`actionSeq`、`actionId=<streamId>:<actionSeq>`、snapshotId additive 暴露、安全绑定去掉全局 revision。
  - `01-session-core-and-protocol.md`：`connectionId` 与 `sessionId` 分离；`attachment=recovering` 与 `execution=paused` 组合；`session.resume` 只重附、`control.resume` 才恢复执行；媒体控制消息 256 KiB/按 SCTP 协商；单 control owner/只读诊断；两层取消（请求级 `notifications/cancelled` 与动作级 `actions.cancel/control.*` 语义分离）；并说明 ICE 候选集合由 ADR-001/S1 实测定稿。
  - `03-action-scheduler.md`：`appendSeq`/`actionSeq` 分离；delta 明确为合法 Unicode JSON 字符串；NDJSON 行缓冲/行边界 finish；实时动作不强制等待完整 post-snapshot；snapshotId 兼容暴露；目标陈旧仅看快照/观察/几何/身份/焦点，不看全局 revision。
  - `04-input-takeover.md`：`awaiting_consent` 时抑制常规鼠标/键盘 takeover（避免点确认 UI 误判），但停止入口/显式控制/断连仍立即取消挑战；停止浮层点击按 trusted chrome 走 stop；UIPI 修正；MVP 不把 global 注入迁入 helper，受 PS one-shot 限制 held 仅限单原子动作，跨动作 held/权威镜像后移。
  - `05-overlay-and-annotations.md`：`overlay.clear` 增加 commandId/revision CAS/幂等；标题笔误修正为 chrome 与确认面板区分；cursor settled 通知与 01 对齐。
  - `06-safety-and-consent.md`：确认绑定去掉 session.revision；digest 覆盖观察/几何/身份/动作参数规范化；nonce 与 consentId 内存一次性/TTL；敏感参数用临时 HMAC key 或省略值；Windows 暂无受保护应用 denylist 需补或能力诚实标注；captcha/2FA 改为 deny/转用户接管；配置路径统一。
  - `07-state-and-observability.md`：恢复语义精确化（未派发=not_started，executing 未确认=unknown，不自动重放）；`session.resume` 仅重附、`control.resume` 恢复执行；协议 camelCase 与 SQLite snake_case 映射；控制消息 262144。
  - `09-client-sdk-and-compat.md`：MVP 先用 Electron main/preload/renderer 参考客户端，main 代理命名管道信令并持 token，renderer 只跑原生 RTCPeerConnection；TS SDK/Node provider/stdio 桥/REPL 实时后移；修正 Windows 10 tools、ACTION_READ_BACK 在 Windows 当前为 no-op 等事实。
  - `10-delivery-testing-roadmap.md`：阶段 2 拆为 MVP 主屏纵切与后续扩展；测试向量改为 Unicode 分片/appendSeq 缺口/actionSeq 稳定；记录 Windows 既有测试红项与 workflow paths 更新要求。
- 同步 `docs/design-docs/index.md` 的“详细设计”列表与状态。

## 核心评审结论

- 方向与职责边界成立；原 01–10 存在多处协议级矛盾，不能直接全量开工。
- **有条件进入 MVP**：先完成 v0.1 协议冻结（ADR-P）与两个阻断 spike（S1 Electron/Chromium ↔ Pion 本机 WebRTC；S2 helper WGC→D3D11→Media Foundation H264→media pipe→Pion），再按 M0–M4 纵切片实施。
- MVP 收敛为“Windows 本地全双工纵切片（开发者预览）”：
  - 单用户、单 runtime、单活动 session、单 WebRTC 连接、无重连；断连结束 session。
  - Electron 参考客户端（`clients/electron/`，vanilla ESM）的 main 进程读端点/持 token、代理命名管道信令、弹原生采集授权与确认对话框；renderer 仅用原生 RTCPeerConnection/DataChannel/`<video>`。
  - 仅 `ocu.control` 数据通道 + 一路 H.264 视频；不做 `ocu.events`/`ocu.blob`、不提供 tools/call over realtime；新增紧凑 `observe` 返回 snapshotId/observationRevision/geometryRevision/结构化元素（无图片，图片由视频承载）。
  - 媒体仅主显示器 WGC + D3D11 → MF H264 硬编优先/软编可选，固定 30fps/长边 1920/4–6Mbps/2s GOP/无 B 帧；不做多屏/窗口采集/HDR/ABR/音频/覆盖层/光标/物理接管/held input/helper chrome。
  - 动作流仅单活动 stream：click（element/windowPoint，强制 snapshotId）、type_text、press_key（仅 auto）、set_value、scroll（element）、可选 wait(duration)；复用现有 PowerShell UIA/窗口消息后端，实时模式强制禁用 global 注入（即使外层设 env），避免与 held mirror 双写。
  - 安全仅保留平台不变量 + 本地 `protectedTargets` 确认；确认走 Electron main 原生模态框，pipe-only 决策；一次性内存挑战/TTL 60s/规范化 HMAC digest；确认后执行前重校验目标/几何/观察，变化则 `safety/consent_stale`。
  - 默认无媒体落盘；能力诚实上报未实现项。
- 后置：overlay/光标/标注、多屏/window/desktop/HDR/ABR/音频、物理输入接管/双 Esc/停止浮层/长按 held、reconnect/resume、SQLite/journal/checkpoint/resources、policy hook/Windows Hello/helper 面板、stdio bridge/REPL 实时、原生 UIA worker、安装器/签名/arm64、macOS/Linux 实时。

## 验证与说明

- 本轮只改文档（设计文档、索引、history），未修改任何运行时 Go/C++/PowerShell/Node 代码或配置，因此未运行完整测试套件；现有 Windows Node 测试红项已记录在评审/MVP/路线文档中，作为 M0 前置。
- 收尾已用脚本检查所有设计文档的相对 Markdown 链接与代码围栏成对，并扫描已知笔误关键字；结果以当轮命令输出为准。

## 下一步

1. 执行 S1/S2 spike，按证据更新 ADR-0001/0002 与实现门槛。
2. 按 execution plan 和 `12-mvp.md` 的 M0–M4 与不可妥协验收逐项落地。
3. 代码开工后同步更新 `docs/ARCHITECTURE.md`、`docs/SECURITY.md`、`docs/QUALITY_SCORE.md` 与测试/冒烟门禁。

## 2026-12-15 后续收敛

### 用户诉求

> 请你审查skydive计划的文档，修复其中不合理和矛盾的地方。如果你认为存在更好的实现，你可以进行更改。

### 本轮补充

- 新增 ADR-0001–0007、S1/S2 spike runbook、M0–M4 execution plan 与 `13-protocol-v0.1.md`；spike 明确为计划、尚未执行，ADR 仅按各自状态标记 Proposed/Accepted/Deferred。
- 为 `README` 与长期设计 `01`–`10` 补充 MVP 边界护栏，明确长期恢复、overlay、物理接管、持久化、SDK 等不构成 MVP 承诺；同步 ADR 映射与 `11` 的幂等/状态说明。
- 对齐协议、MVP 与 spike：在途相同 `commandId` 立即返回 `session/command_in_flight`；`control.stop` 只暂停动作、保留媒体且不结束 session；`session.stop` 负责结束；采集授权等待不进入动作 `awaiting_consent`。
- 将原生确认对话框/采集指示的 WGC 像素排除改为 S2 未验证阻断项；若无法可靠排除，必须先评审并回写采集/确认策略，不能声称天然不入帧。
- 修复 S1/S2 对 `13-protocol-v0.1.md` 尚不存在的过期文字，并更新 spikes 索引链接；将 S1/S2 真解码/性能条件与 MVP 门槛统一为连续 5 分钟与显式暂定阈值，达不到须先经 ADR 决策降级。
- 同步长期媒体、路线、输入接管、协议优先级、ADR 索引与设计目录，防止规划描述误读为既成实现或当前 MVP 承诺。

### 验证与状态

- 仅更新计划与设计文档，无运行时代码变更；S1/S2 未执行，本轮未运行项目测试。
- Markdown 相对链接扫描：28 个文档，缺失链接 0；围栏未闭合 0。
- `git diff --check` 退出码 0；仅文档范围变更，无运行时代码修改；S1/S2 未执行、本轮未运行项目测试；所有变更尚未提交/推送。
