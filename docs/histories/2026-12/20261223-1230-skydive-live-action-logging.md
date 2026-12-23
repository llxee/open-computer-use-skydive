# LLM 动作实时诊断日志（action_started / action_finished）

## 用户要求

> 检查一下，我们现在究竟有没有为LLM 具体执行的动作，添加日志记录，这样方便我们 debug。

## 现状检查（修复前）

- `daily-host.log` 中确实有 `action_latency`，但只在**回合结束**时由 `emitMetrics` 一次性输出；长任务运行中、卡住或取消前看不到任何动作日志。
- `action_latency` 只有 `step/type/target_kind/status/delivery/error_code/error_message/耗时`，没有具体动作定位信息（snapshot/elementIndex/坐标/参数摘要/actionId/batch 信息），且 `BatchIndex/BatchSize` 虽在 `ActionMetrics` 中但未输出。
- `clients/electron/src/main.js` 的 `appendDailyHostLog` 对每条事件直接调用异步 `appendFile` 不串行，回合结束时连续事件会乱序写入日志（实际观察到 step 顺序被打乱）。
- 之前的修复把 `result.ErrorMessage` 也加入 `sensitive` 脱敏列表，导致连续相同失败（如多次 `action/stale_target` 同一原因）的后续 `error_message` 被整体替换为 `[REDACTED]`，反而妨碍 debug。

## 改动

- `internal/agentbackend/metrics.go`
  - `ActionMetrics` 新增 `ActionID`、`TargetSummary`、`ParamsSummary`（仅安全摘要，不含原始文本/参数 map）。
  - 新增 `ActionEvent{Phase, ActionMetrics}`，`Phase` 为 `started`（SubmitAction 前）或 `finished`（动作解析/失败/取消后）。
- `internal/agentbackend/action_trace.go`（新增）
  - `summarizeActionTarget`：仅允许 `kind`/`snapshotId`（安全 token）/`elementIndex`/`x`/`y`/`windowId` 数字字段。
  - `summarizeActionParams`：仅允许 `method`/`button`/`direction` 安全枚举与数值字段；`text`/`value` 仅记录 rune 长度 `text_len`/`value_len`；`key` 仅记录命名键（enter/tab/escape/方向键/F1-F12 等）或修饰键组合，普通单字符仅 `key_len`；不记录原始输入文本、原始单键字符或未知字段。
- `internal/agentbackend/backend.go`
  - `Options.OnAction func(ActionEvent)`：动作开始时立即回调 `started`，结束时（含失败/取消/consent 等待）回调 `finished`；回调带 recover，不阻塞主循环。
  - `submitAndResolveAction` 在开始时填充安全摘要并触发 `started`；defer 设置 `TotalMs` 后触发 `finished`；各失败路径补齐脱敏后的 `ErrorMessage`。
  - 不再把 `result.ErrorMessage` 加入 `sensitive` 脱敏列表，避免相同错误信息自我脱敏；输入/observation/action target+params 仍在列表中，错误信息中的敏感文本仍会脱敏。
- `cmd/skydive-agent-host/main.go`
  - 注册 `OnAction: emitActionEvent`，实时输出 `EVENT action_started ...` / `EVENT action_finished ...`（带 step/action_id/type/target_kind/target/params/batch/status/delivery/error_code/error_message/耗时）。
  - 回合结束的 `action_latency` 追加 `action_id`/`target`/`params`/`batch` 摘要。
- `clients/electron/src/main.js`
  - `appendDailyHostLog` 用串行 Promise 链写 `daily-host.log`，保持事件写入顺序；仍为 best-effort，不影响 UI。
- 测试
  - `agentbackend/action_trace_test.go`：摘要白名单与脱敏（含 text/value/key）、生命周期 started/finished 回调、metrics 不泄漏输入文本、连续相同错误信息不再变 `[REDACTED]`、错误信息中的输入文本仍脱敏。
  - `cmd/skydive-agent-host/action_log_test.go`：`formatActionEventLine` 的 started/finished 输出字段与 batch 格式。
- 文档：更新 `docs/design-docs/skydive-realtime/24-daily-use.md` 诊断日志说明。

## 验证

- Go：改动文件 `gofmt` clean；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过；新增 `action_trace_test.go`（摘要白名单/脱敏、生命周期回调、连续错误信息不自我脱敏）与 `action_log_test.go`（含 `OnAction`→`EVENT action_started`/`action_finished` 实时输出集成测试）。
- Node：`node --check clients/electron/src/main.js` exit 0；`node --test scripts/node-repl/*.test.mjs` 153/153 通过。
- 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,203,264 字节，2026-12-23 12:29:37）；`open-computer-use.exe`（12,559,872 字节，11:24:59）与 `ocu-native-helper.exe` 未改。当前用户日常实例仍在运行长任务，采用重命名旧 host 为 `skydive-agent-host.exe.old` 后替换新文件，运行中进程不受影响；实例退出后可删除 `.old`。
- 本轮未运行 GUI stub E2E：当前日常实例正在执行长任务，测试 fixture/Electron 会抢前台并复用同一 runtime endpoint，避免干扰；待实例关闭后可按常规重跑 `daily-use.mjs --mode stub` 验证日志落盘。

## 限制

- 为避免泄漏敏感内容，日志不包含输入文本、`set_value` 值、原始单键字符、observation 文本/元素名；只包含结构化定位字段与长度/命名键/组合键，足够定位动作目标与失败原因。
- `provider_step` 汇总仍在回合结束时输出；动作本身现在已实时输出。
- 运行时内部解析后的 owner window/实际命中坐标未新增到日志（需要 runtime 侧额外埋点，本轮未改 runtime 协议/日志）。
