# 动作解析、执行调度与等待

> 状态：详细设计基线（2026-12-15）。依赖：`01`（协议/状态/取消语义）、`06`（安全确认）、`08`（helper/自动化后端）。相关：`04`（held input）、`07`（journal）。
>
> 目标：在不破坏现有 9 个工具语义的前提下，引入模型边输出边执行的流式动作、单执行器串行化、可取消边界、可验证的等待条件和可知的结果。

> **MVP 边界**：本文件描述长期动作模型，包含 `global`、`drag`、`launch_app`、`focus`、`select_text`、等待条件、抢占和 held-input 等后置能力。MVP 只实现单活动 stream 的 `click`、`type_text`、`press_key(auto)`、`set_value`、`scroll(element)` 和可选 `wait(duration)`；所有 global/物理输入/held-input/多 stream 抢占均拒绝或后置。协议字段和错误码以 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

---

## 1. 当前基线与差距

| 现状 | 位置 | 约束 |
| --- | --- | --- |
| 9 个工具由 `callTool` 一次性整参分发；Windows 另有 `list_windows` | `apps/OpenComputerUseWindows/main.go` | 参数必须先完整到达；没有 JSON 分片解析、流式动作和队列 |
| 动作结果由 `actionResult` 包装，基于上一份 `appSnapshot` 绑定 `ExpectedPID/WindowHandle`，执行后 `refreshSnapshot`，失败时 `invalidateSnapshot` 并提示先重新观察 | `main.go` | 目标身份/陈旧检查和“结果未知不重试”是已有优势，必须继承到统一 Action 模型 |
| `service` 串行处理 MCP 请求；`prewarmedBridge` 一次进程只处理一个 PowerShell 请求（约 30s 超时），写入动作超时/失败提示可能已投递 | `mcp_transport.go`、`prewarmed_bridge.go` | 动作执行天然串行且成本高；等待/取消不能阻塞读线程与控制通道 |
| 取消：未开始删除，执行中完成一次丢弃响应、不重试 | `mcp_transport.go` | 与流式动作共用同一取消边界 |
| 无动作队列、无等待条件、无安全门、无 held-input 逻辑登记、无目标一致性统一抽象 | 全仓库 | 全部新增；旧工具路径在阶段 3 前继续原样可用 |
| Windows 快照元素用 RuntimeId/控件类型/AutomationId/Name 哈希等做身份校验；UIA 动作前校验 PID/HWND/几何/前台/命中 | `runtime.ps1`、`docs/windows-targeting.md` | 新 Target 模型必须能携带这些身份字段，后端做最终校验 |

---

## 2. 框架设计

### 2.1 统一 Action 模型

所有入口（流式 JSONL、MCP `tools/call`、覆盖层演示动作）都转换成 `contract.ActionEnvelope`，再进入同一 `ActionScheduler`、同一 `SafetyGate`、同一 `InputExecutor`：

```json
{
  "type": "click",
  "target": {
    "kind": "element",
    "snapshotId": "snap_...",
    "elementIndex": 12,
    "elementIdentity": {
      "runtimeId": ["42", "123456"],
      "controlType": "Button",
      "automationId": "submit",
      "nameDigest": "sha256:...",
      "windowHandle": 1234,
      "pid": 5678,
      "frame": {"x": 100, "y": 200, "width": 80, "height": 32}
    }
  },
  "params": { "method": "auto", "clickCount": 1 },
  "idempotencyKey": "optional-client-key"
}
```

`target.kind` 取值与重量级参数：

| `kind` | 字段 | 解析/校验由谁完成 |
| --- | --- | --- |
| `element` | `snapshotId`, `elementIndex` 或 `elementPath` + 可选 `elementIdentity` | 执行前从 `ObservationStore` 重取快照，按索引解析并比对身份；后端再做 runtime id/几何/前台/命中校验 |
| `windowPoint` | `windowId`, `x`, `y`（WindowPoint 物理像素）+ 必需 `snapshotId`（目标窗口） | 校验窗口仍存在、PID 一致、窗口几何未变；坐标在窗口物理 rect 内 |
| `desktopPoint` | `x`, `y`（DesktopPoint 物理像素）+ 可选 `snapshotId` | 解析命中的顶层窗口与前台；仅当 scope/安全规则允许全局坐标路径 |
| `window` | `windowId` | 窗口 PID/HWND/可见性校验 |
| `focused` | 无（指向当前前台控件/窗口） | 必须在快捷观察中确认前台 PID/窗口未变；高风险或陈旧时拒绝 |
| `app` | `appId`/进程/窗口标题匹配 | 沿用现有 `list_apps`/窗口解析规则，要求唯一匹配，否则 `action/target_ambiguous` |

动作类型与现有工具的映射：

| `type` | 参数要点 | 现有对应/后端 |
| --- | --- | --- |
| `observe` | `target`, `includeScreenshot`, `includeTree`, `maxDepth`, `maxElements` | `get_app_state`/`list_windows`；走只读观察路径，不受安全确认阻塞 |
| `click` | `target`, `method`（`auto/accessibility/app_post/sky_click/global`）, `button`, `clickCount` | `click`；`global` 仍需现有环境开关与 UIPI 检查 |
| `set_value` | `target`, `value` | `set_value`；值只在参数生命周期内使用，不默认写 journal |
| `select_text` | `target`, `start/end` 或文本范围 | `select_text` |
| `press_key` | `keys`/`key`, `method`（`auto/sky_key/global`）, `target?` | `press_key` |
| `type_text` | `target?`, `text`, `method` | `type_text` |
| `scroll` | `target`, `direction`, `amount` | `scroll` |
| `drag` | `from`, `to`, `method`, `durationMs?` | `drag`/`mouse_drag`（按现有工具名适配），需要 held lease |
| `launch_app` | `appId`, `arguments?` | 仅在 `OPEN_COMPUTER_USE_WINDOWS_ALLOW_APP_LAUNCH` 开启时可用；安全确认按规则 |
| `wait` | `condition`（见 2.5）, `timeoutMs` | 新增；由 `WaitEngine` 执行，不占输入执行器 |
| `focus` / `bring_to_front` | `windowId` | 仅当 `OPEN_COMPUTER_USE_WINDOWS_ALLOW_FOCUS_ACTIONS` 开启；否则拒绝 |
| `journal_note`（可选扩展） | `text`（截断/脱敏） | 仅记录到任务笔记，不执行输入 |

动作对象必须严格校验：未知 `type`/字段（除非扩展命名空间标记）、数值越界、缺失 target、无效坐标、超长字符串（默认 text ≤ 100 KB，单条动作 JSON ≤ 256 KB）在入队前失败，**不执行同流后续动作**（流标记 error）。

### 2.2 流式 delta 解析（`actions.append`）

- 每个 `streamId` 有独立 `StreamParser`，状态 `open → finished | error`。`appendSeq` 是 **append 消息序号**，从 0 连续递增；重复相同 `(appendSeq, delta)` 幂等返回已接受结果；冲突或缺口立即返回 `action/stream_conflict` / `action/stream_sequence_gap`，停止解析并不执行缺口后的动作。
- `delta` 是 JSON 字符串字段：JSON 解析器交到服务端时它已经是完整的 Unicode 字符序列，**不承载半截多字节 UTF-8 字节**。解析器按 chunk 顺序把 delta 文本追加到行缓冲，只在遇到 `\n` 后对完整行做严格 UTF-8/JSON 解析；行尾 `\r\n` 容忍，空行忽略。未来如需要原始字节分片，必须另加 `deltaBase64`/二进制字段，不复用本字段语义。
- 编码固定为 UTF-8 NDJSON，一行一个完整动作对象（不允许一行多对象）；默认限定每行 ≤ 256 KB。`actions.finish {streamId, finalAppendSeq}` 校验最后一个 append 消息的 `appendSeq`、行边界且缓冲只剩可选空白，否则流失败且残留半动作**不执行**。
- 每解析出一条合法动作：分配从 0 递增的 `actionSeq` 和 `actionId = <streamId>:<actionSeq>`（如 `st_ab12:3`），立即进入 `Schema Validate`/`SafetyGate` 与队列；append 消息序号不进入 `actionId`。已执行的前序动作不会因后续行语法错误而回滚；客户端会收到对应结果和 `notifications/action.result`。
- 解析上限：单流未完成缓冲上限 256 KB、每流最多排队 256 动作、每 session 共 1024 动作（可配）；超限返回 `action/queue_full` 或 `action/stream_too_large`，不丢弃已受理项。

### 2.3 队列、串行执行与抢占

```text
actions.append/finish ─► StreamParser ─► Schema Validate ─► Target resolve + SafetyGate
                                                              │ allow
                                                              ▼
      legacy tools/call ─────► LegacyToolAdapter ──────► ActionQueue(s)
                                                              │ dequeue
                                                              ▼
                                                      InputExecutor（单实例）
                                        observe / wait / UIA / posted / global
                                                              │
                                                              ▼
                                        refresh/invalidate observation → journal → result
```

- **唯一执行器**：每个实时 session 只有一个 `InputExecutor` goroutine；不同 stream 的动作绝不并行交错。覆盖层光标/标注走独立 overlay 通道，不占 executor；`wait` 的定时轮询也不占 executor 等待（只在满足条件或超时后回到队列）。
- **队列项状态**：`accepted → resolving → awaiting_consent → executing → delivered/failed/denied/cancelled/interrupted/unknown`。只有 `accepted`/`resolving` 且尚未调用执行后端的项可被安全移除（仍要返回 `cancelled`/`not_started`）。
- **默认策略 `enqueue`**：新 stream 的动作按到达顺序追加到 session 队尾；旧队列未清空前不抢占。已有活动 stream 时可并发追加另一个 stream，但结果严格按 executor 顺序发生。
- **抢占策略 `interrupt`**：新 stream 首条动作可带 `queuePolicy:"interrupt"`（或调用 `control.preempt` 等价命令）；仅移除所有**尚未开始**的旧队列项并标记 `cancelled/not_started`，当前正在执行的原子步骤不被打断；其后续项同样移除。抢占不释放 held input（若当前步骤持有），由步骤自身结束或停止路径处理；需要立即释放必须用 `control.stop`/`actions.cancel`。
- **批内暂停条件**：任一动作进入 `awaiting_consent` 时整个 executor 暂停，后续队列项不解析为新执行（已解析的保留在队列，标记 blocked）；用户拒绝则拒绝该项并按策略继续还是取消？默认：该流后续项取消，其他流恢复前需 `control.resume` 或用户确认；实现基线选择**整个 session execution=paused(consent_denied)**，避免绕过确认执行替代动作（见 `06`）。
- **动作后读回**：区分两条路径——兼容 `tools/call` 默认沿用现有行为，执行后刷新完整快照并保持旧输出；实时流式动作**不强制等待完整 `get_app_state` 刷新**（否则每步多等约 120ms 的 post-snapshot 会拖慢连续动作），只对需要读回验证的 `set_value`/`type_text` 等做后端验证，并在需要时由后续显式 `observe`/`wait` 刷新；失败/超时后快照仍按现有语义失效。MVP 的 `runtime.ps1` 需增加跳过动作后 `Build-Snapshot` 的开关，legacy 默认不变；后端报告“动作已投递但未观察”与“读取失败/未知”分开，不伪造成功。
- **取消/中断统一处理**：`notifications/cancelled`、`actions.cancel`、`control.pause/stop`、物理接管、控制链断连都调用 `CancellationCoordinator`：
  1. 标记 stream/队列项取消，尚未开始项直接 `cancelled/not_started`；
  2. 若当前原子步骤已调用输入后端，设置取消信号但不强杀；完成或到达超时后丢弃该步骤之后的动作；
  3. 调用 `HeldInputRegistry.ReleaseAll(reason)`，等待逐项结果；
  4. 根据后端回报填充 `delivery`：未发出=`not_started`；发出且验证完成=`delivered`；已知部分输入生效=`partial`；无法确认=`unknown`；
  5. 汇报结果后触发 `refreshSnapshot`（若仍可观察）。

### 2.4 目标解析、身份与陈旧检查

- `ObservationStore` 按 `snapshotId` 保存最近快照（窗口列表/元素树/截图/几何/`observationRevision`/`geometryRevision`），并给每个快照分配 session 内唯一的 `snap_<seq>`；默认每 session 保留最近 8 个窗口快照或按字节上限淘汰；淘汰后引用返回 `action/snapshot_expired`。现有 Windows 快照尚无 `snapshotId`：由新 session/ObservationStore 在兼容包装层分配，**不改旧 content 文案/字段**；新实时协议返回它，`tools/call` 仅在协商新 profile 且显式开启时以 additive `structuredContent.snapshotId` 暴露（不拼进文本、不改旧工具 `additionalProperties:false` 的 schema、不新增 `snapshot_id` 参数）。元素 `index` 只在所属 snapshot 内有效。
- 解析步骤（在 SafetyGate 之前完成可解析部分，执行前再做一次）：
  1. 查 `snapshotId` 属于当前 session/epoch；检查 `Snapshot.epoch`；跨 epoch 一律失效；
  2. `elementIndex`/路径找到节点，比对 `elementIdentity`（规范化 RuntimeId、ControlType、AutomationId、Name SHA-256、所在窗口 PID/HWND）；不匹配 → `action/stale_target`；
  3. 窗口类 Target 校验窗口仍存在、PID 相同、可见/未最小化、几何与快照一致（允许配置的像素容差，默认 0 或 2px 防抖动）；变化 → 重新观察后重试或拒绝；
  4. 坐标类 Target 换算为窗口物理坐标（若来自 ScreenshotPoint 应用图片/窗口比例一次），校验在窗口/可见工作区范围内；
  5. 写 `ResolvedTarget` 附加到执行上下文，**不信任客户端自报的几何/PID**。后端（`runtime.ps1` 或未来原生 UIA）在动作前再次执行 UIPI、命中、前台、焦点、控件 enabled/readonly 检查。
- 动作执行前按**目标相关版本**而非全局 `session.revision` 检查新鲜度：`target.snapshotId` 过期/被淘汰/属于旧 epoch、目标身份/焦点/几何与解析时相比变化、或绑定的 `observationRevision`/`geometryRevision` 已过期，则返回 `action/stale_target`（客户端可用新快照重新发起，不自动重放旧动作）。`session.revision` 因队列、媒体、覆盖层等无关变化或本命令被受理而递增，**本身不使动作陈旧**；它只用于客户端状态同步和 `expectedRevision` 命令 CAS。执行前后端仍按 2.4 第 5 步重做 UIPI/命中/焦点/enabled 检查。

### 2.5 等待条件（`WaitEngine`）

`wait` 动作由 scheduler 调度，但等待本身不占用 InputExecutor；每次轮询通过只读观察（`get_app_state` 轻量参数）或媒体元数据/窗口查询获取条件状态，满足或超时后继续队列。轮询默认 100–250ms 退避，最长 `timeoutMs` 默认 10s、上限 60s（可配）。

| `condition.kind` | 判定来源 | 参数 | 失败/超时 |
| --- | --- | --- | --- |
| `duration` | 单调时钟 | `ms` | 到点即满足 |
| `frame_stable` | 连续帧哈希/截图差异或像素差阈值（优先轻量窗口截图，避免每秒全屏编码采样干扰媒体） | `stableMs`（默认 300）, `maxDiff` | 超时 `timeout`，`delivery=not_started` |
| `ax_contains` | 只读 UIA 树文本/属性包含 | `text`, `caseSensitive?` | 超时 |
| `focused` | 前台窗口/进程/控件匹配 | `windowId?`, `pid?`, `automationId?` | 超时 |
| `element_present` | 在最新观察中按身份/selector 找到元素 | `elementIdentity`/selector, `snapshotId?` | 超时 |
| `window_present` / `window_gone` | 窗口枚举（现有 `list_windows` 数据源） | `windowId` 或 `title`/`app` | 超时 |

- 等待期间若发生用户接管/停止/取消，立即结束等待；结果按边界标记 `cancelled`/`interrupted`。
- 复用 `scripts/node-repl/loop-guard.mjs` 的“防止模型无进展循环”思路但不共用代码：同一个 stream/session 连续超时或重复相同动作可配置最大次数/总时长（`action/loop_guard`），默认只告警并在能力/日志体现，不静默改变模型行为。
- 等待条件不得作为安全确认的替代：`ax_contains`/文本匹配不是身份校验，只用于稳定性判断。

### 2.6 `AutomationBackend` 接口与现有工具适配

```go
type AutomationBackend interface {
    ListWindows(ctx context.Context, req ObserveRequest) (*WindowList, error)
    Observe(ctx context.Context, req ObserveRequest) (*Observation, error)
    ResolveTarget(ctx context.Context, t contract.Target, obs *Observation) (*ResolvedTarget, error)
    Execute(ctx context.Context, action contract.ActionEnvelope, resolved ResolvedTarget) (ExecutionReport, error)
}
```

- 阶段 1–3 唯一实现是 `PowerShellBridgeBackend`：包装 `prewarmedBridge` + `runtime.ps1`，把现有 `psRequest/psResponse` 与 JSON 输出转成 `Observation`/`ExecutionReport`；**不改变 `.ps1` 的动作、安全和校验语义**，只是把调用从根包 `service` 移到适配层。`prewarmedBridge` 的 30s 超时、只读回退 one-shot、写入超时提示“可能已投递”、每个进程只处理一次请求的约束全部保留。
- `ExecutionReport` 至少包含：`delivery`、`observation`（可选刷新后快照）、`changed`/验证信息、`errorCode`、`heldLeases`（若后端直接管理）、`warnings`。后端负责在动作前/后做最终 UIPI、命中、焦点与读回验证；Go 调度器不重复实现 Win32 细节。
- `LegacyToolAdapter` 把 `tools/call` 映射为单条 `ActionEnvelope`，按 `actionId` 驱动 scheduler，最后用 `LegacyResultFormatter` 还原现有 MCP content 结构（文本、JSON 片段、base64 图片、isError），保证旧测试逐字段兼容；`get_app_state` 等只读工具默认绕过确认门，但仍登记 observation/generation。
- `tools/call` 在实时 session 中同样受 `SafetyGate` 与 `HeldInputRegistry` 管理；在兼容模式可配置 `safety.mode=compat` 保持现有行为（见 `06`），避免升级后旧宿主无法处理确认请求而突然阻断普通操作。

---

## 3. 修改方案

### 新增/修改文件

- 新增 `internal/actions/{envelope,stream_parser,validator,queue,scheduler,executor,wait,adapter}.go`；`internal/actions/target.go` 依赖 `internal/automation` 的观察接口。
- 新增 `internal/automation/{backend.go,powershell_backend.go,observation_store.go,formatter.go}`；从 `main.go` 迁移 `service` 的快照缓存/刷新/失效逻辑到 `observation_store.go`，`main.go` 保留薄包装。
- 修改 `main.go:callTool`、`handleMCPRequest`：兼容模式委托 `LegacyToolAdapter`（先用开关灰度并跑旧测试对照），实时模式走 `CommandRouter`。
- 修改 `mcp_transport.go` 的取消处理：保留现有请求队列语义，通过接口通知 `CancellationCoordinator`，不在传输层直接改 action 状态。
- 新增测试：`internal/actions/*_test.go`（Unicode chunk 拼接/断行/缺口/冲突/队列/抢占/取消边界/wait fake clock）、`internal/automation/*_test.go`（快照陈旧/身份不匹配/只读失败/写入未知）；`scripts/tests/realtime/actions-*` 桌面 fixture。

### 分步落地

1. **阶段 3a（模型与兼容包装）**：定义 `ActionEnvelope`/`Observation`/`ExecutionReport`/`AutomationBackend`；实现 `PowerShellBridgeBackend` 与 `LegacyToolAdapter`，证明同一 `click/press_key/type_text/get_app_state` 输入输出与旧 `main.go` 一致（含截图 base64 裁剪、tree 文本、action result 文案）。
2. **阶段 3b（流解析 + 队列 + 取消）**：实现 `StreamParser`、`ActionQueue`、单 `InputExecutor`、取消边界与结果对象；先接只读 `observe` 与 `wait`，再接鼠标/键盘；取消/抢占/超时用 fake backend 确定性测试。
3. **阶段 3c（安全/held-input 接线）**：SafetyGate 接口与 `HeldInputRegistry` 接口先在 scheduler 中调用空实现/内存实现，阶段 4/5 替换为真实实现；确保所有动作出口都登记 lease。
4. **阶段 3d（观察触发/身份强化）**：`ResolvedTarget` 与 `ObservationStore` 刷新接入执行前校验；为等待条件 `frame_stable` 提供只读截图适配，避免依赖媒体 helper（媒体未启用时 wait 仍可用轻量快照）。

### 对现有代码的影响

- 旧 `main.go` 的 `actionResult`/`invalidateSnapshot` 文案保持原样（通过 formatter），不因新结构改变错误提示或成功返回 schema。
- `prewarmedBridge` 的单进程一次请求模型保留；流式动作不试图在一个 PowerShell 进程内连续执行多条（避免 provider 缓存/超时问题），每步仍按需发起/预热下一进程。
- 实时模式执行延迟会增加 JSON 解析、队列与安全门毫秒级开销；预期 `parse→dispatch` 在基线内（见 `10`），不改变 UIA 本身耗时。

---

## 4. 验证与风险

- **必须测试**：多字节 Unicode（中文/emoji）在任意 JSON 字符串 chunk 边界拼接后不损坏动作；缺少换行/半 JSON 在 `finish` 时不执行；append 消息序号重复幂等、冲突/缺口停止流；`actionSeq`/`actionId` 稳定且与 append 消息序号解耦；`interrupt` 只清除未开始项；取消发生在 queued/resolving/awaiting_consent/executing 四类时点的 `status/delivery/releasedHeldInputs`；超时写入动作标 `unknown` 且后续不自动重放；目标窗口移动/关闭/焦点变化导致 `stale_target`；无关 `session.revision` 变化不导致 stale；等待条件超时与接管中断。
- **兼容回归**：旧 9 工具（含 `list_windows`）与现有 observation/input/target/pattern-readback/popup/dialog/keyboard-focus smoke 全部通过；Node REPL `cua.*` 调用结果不变。
- **风险**：现有 UIA 快照对“元素身份足够稳定”的覆盖有限，某些应用 RuntimeId 不稳定会误报 stale；先用 `elementIdentity` 容错策略（RuntimeId 变化但类型/AutomationId/名称/几何在容差内可接受，需后端确认）并在测试中记录；不为了降低误报而放弃 UIPI/陈旧保护。
- 流式解析器不要用“每个 delta 重试 JSON.parse”的取巧方式处理半对象；按行缓冲是确定性、可测试的契约。
