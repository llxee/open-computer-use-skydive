# ADR-0006：原生 UIA worker 后置

- 状态：`Deferred`（不阻塞 MVP）
- 日期：2026-12-15
- 关联：[`../08-windows-native-helper.md`](../08-windows-native-helper.md) §2.5、[`../03-action-scheduler.md`](../03-action-scheduler.md)、[`../12-mvp.md`](../12-mvp.md) §2.1

## 背景

现有 `runtime.ps1` + `prewarmedBridge` 经过大量 Windows fixture 与边界验证（UWP/模态/DPI/目标解析/模式读回），并且每请求一个 PowerShell 进程天然隔离了 UIA provider 缓存与挂起问题。把 UIA 移入原生代码可以降低延迟、简化分发，但若放进 helper 的媒体/UI 线程，会把单个应用 provider 挂起扩大成整个实时会话卡死，也可能在迁移中悄悄改变目标解析、校验与安全语义。

## 决策

1. **阶段 3 前不改 UIA 后端**：PowerShell bridge 继续作为阶段性 `AutomationBackend` 唯一实现，保留 `//go:embed`、现有输出/错误文案、目标校验、读回与安全不变量；MVP 直接复用 `prewarmedBridge`，不先做全量抽包。
2. **近期小改动**：仅为实时路径增加 `skip-post-snapshot` 开关，跳过动作后的固定 `Sleep 120ms + Build-Snapshot` 以支撑流式动作延迟；legacy 默认行为不变。其余 UIA 语义不在 MVP 改动范围内。
3. **后续原生方案做成独立进程**：`ocu-uia-worker.exe`（独立可重启子进程，而非 helper 内线程），经 `AutomationBackend` 接口按能力逐项替换，保持 provider 卡死隔离与独立重启/回退能力。
4. **迁移顺序与等价门槛**：①窗口/目标身份与几何查询 → ②元素身份再校验/动作前检查 → ③UIA pattern 动作（invoke/set value/select 等）→ ④完整 snapshot（树 + 格式化）。每一步都必须证明输出、错误语义、安全校验与现有 PowerShell 行为等价，并复用多版本 fixture/回归；未达等价不得切换。
5. **失败回退**：worker 失败/挂起/超时时回退到 `PowerShellBridgeBackend`（按工具/能力配置），回退不得弱化安全校验；原生 UIA 不使用 helper 的 WebRTC/媒体状态机。
6. **不阻塞 MVP**：MVP 的能力声明与验收均不依赖原生 UIA worker；在能力中如实标注 UIA 由 PowerShell bridge 提供。

## 后果

- **正向**：MVP 保留经过验证的 UIA 行为，不引入新的 provider 挂起爆炸半径；实时路径通过最小开关获得足够动作延迟；后续迁移有清晰顺序与等价门槛。
- **代价**：PowerShell 往返延迟与进程启动开销在阶段 1–3 持续存在；同时存在 Go/PowerShell 与未来原生两套语义，需要维护等价测试与回退配置。
- **风险**：若迁移时复用 helper 线程或把 `runtime.ps1` 提前改写，会引入卡死/语义漂移；若 worker 内容器输出差异未被 fixture 捕获，可能导致动作目标解析变化。需在阶段 3 后独立 spike 验证。

## 备选方案

- **MVP 即把 UIA 迁入 helper**：扩大 MVP 范围、引入 provider 挂起拖垮媒体/会话的风险，且与保留 PowerShell bridge 的评审结论冲突，不采用。
- **在 helper 同进程线程运行原生 UIA**：无法隔离 provider hang，不采用。
- **保留 PowerShell 永不迁移**：延迟与依赖长期存在；作为 fallback 长期保留，但允许后续独立 worker 逐项替换。

## 验证 / 后续

- MVP/阶段 3 只验证：PowerShell bridge 行为不回归、`skip-post-snapshot` 开关按实时路径生效且 legacy 默认不变、现有 fixture 与安全用例通过。
- 阶段 3 后如需启动迁移：先写 spike/ADR（状态改为 `Proposed — pending spike`），定义等价证明矩阵、worker IPC/超时/重启策略、provider hang 隔离测试与回退开关；未通过等价门槛前保持 PowerShell 主路径。
