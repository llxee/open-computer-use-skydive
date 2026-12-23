# 修复 actions.finish 与快速 preflight 失败竞态导致 action_delivery_unknown

## 用户要求

> 刚才我让他启动浏览器，然后任务又失败了，请你修复。

## 日志证据

最新 `daily-host.log`（2026-12-23 02:15–02:21 UTC 对应本地 10:15–10:21）显示：

- `provider_step step=1 kind=action streamed=true ... tokens_in=28782 tokens_out=911`：模型成功返回 action，且新的 `max_tokens=32768` 已生效（输出 911 tokens，不再出现空响应）。
- `action_latency step=1 type=click status=failed delivery= submit_ms=0.515`：失败发生在 action 提交阶段（约 0.5ms），不是 action 执行后 unknown。
- `result ok=false code=agent/action_delivery_unknown message=action submission failed: runtimeadapters/transport_error: actions.finish call failed; delivery unknown, not retried`。

## 根因

- 运行时在 `actions.append` 解析出完整 action 行后会立即 `signalWake()` 启动执行（协议允许完整行即触发调度），而 adapter 随后才发送 `actions.finish`。
- 当 action 在 Go 侧快速 preflight 失败（例如 `action/snapshot_expired`、`action/stale_target`、目标类型与 snapshot scope 不匹配等）时，runtime `completeAction` 发送 `notifications/action.result`（`status=error`, `delivery=not_started`）并以 `cancelStream:true` 把 stream 置为 `error`。
- 随后到达的 `actions.finish` 按协议对非 open stream 返回 `action/invalid_stream`；`runtimeadapters.wrapCallError` 将其包装为 `runtimeadapters/transport_error: actions.finish call failed`。
- `SubmitAction` 在 finish 失败时直接返回 transport error，未取回已到达的 `action.result`；`agentbackend.submitAndResolveAction` 对 write action 的提交错误保守归类为 `agent/action_delivery_unknown`，覆盖了本应明确的 `failed/not_started` preflight 结果，导致整个 turn 失败而不是把可纠正的 action 失败交还模型继续。

## 修复

- `apps/OpenComputerUseWindows/internal/runtimeadapters/actions.go`
  - 抽取 `parseActionWaitNotification`（统一解析 `action.result` / `consent.required`）。
  - 当 `actions.finish` 返回错误时，在 250ms 有界宽限窗口内等待 waiter channel 上匹配的 `action.result`/`consent.required`；若到达则返回真实结果（如 `failed/not_started` + 具体 `errorCode`），否则才返回原始 finish 错误。
  - 不改变“真正 transport 错误仍按 uncertain delivery 处理”的安全语义。
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`
  - `action_latency` 事件增加 `error_code=` 字段，便于从 `daily-host.log` 直接看到失败 action 的错误码。
- `apps/OpenComputerUseWindows/internal/runtimeadapters/actions_events_test.go`
  - 新增 `TestSubmitActionPrefersActionResultWhenFinishRacesFastPreflightFailure`：模拟 finish 返回错误同时发出 `action/snapshot_expired`/`not_started` 结果，断言 `SubmitAction` 返回 action.result 而非 transport error。
- 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,176,128 字节，2026-12-23 10:26:28）；runtime exe 保持 01:24:08 的 12,556,288 字节版本（本轮 runtimecmd 未改）。

## 验证

- Go：改动文件 `gofmt` clean；`go vet ./internal/runtimeadapters ./internal/agentbackend ./cmd/skydive-agent-host` exit 0；`go test ./internal/runtimeadapters ./internal/agentbackend ./cmd/skydive-agent-host -count=1 -timeout 180s` 通过。
- 新版 host 的确定性 batch E2E `stub-batch-newhost-20261223-102634`：功能 checks 全部 true（`hostExitZero`/`hostResultOk`/`providerStepsTwo`/`batchResultCompleted`/`fixtureRecordClicked`/`fixtureEditTextMatches`/`consentDriverZero` 等）；`cleanupOk=false` 仅因测试期间无关的预装 npm MCP 进程 `open-computer-use.exe mcp` 新 pid 被计入 `remainingNewProcesses`（未杀、非自有；自有 runtime/fixture/Electron 均退出，`remainingHelperPids=[]`，endpoint 已清理）。
- 测试后无自有残留进程/endpoint；未打印/写入密钥。

## 限制

- 未在本轮重新让真实模型执行“启动浏览器”完整任务；修复保证同类快速 preflight 失败会作为明确的 failed/not_started action 结果交还模型/后端，而不是 `action_delivery_unknown`。
- 若 action 确实在 dispatch 后发生 transport 中断且没有 action.result，仍按 write delivery unknown 保守处理（不自动重试），符合既有安全策略。
