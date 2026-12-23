# 修复长任务 provider 120s 超时、上下文膨胀与桌面元素索引漂移

## 用户要求

> 我刚才让他执行一个任务，又失败了，请你检查。

## 日志证据

最新 `daily-host.log`（2026-12-23 02:29–02:36 UTC / 本地 10:29–10:36）显示：

- 模型 7 个 action 步骤正常返回（`max_tokens=32768` 生效；provider_step 1–7 均成功，tokens_in 从 28,801 增长到 157,517，tokens_out 最高 6,341）。
- 6 次 `click` 均返回 `status=failed delivery=not_started error_code=action/stale_target`（`submitMs` 约 2.6s），1 次 `wait` delivered/not_started；未执行任何输入注入。
- 第 8 步 `provider_step step=8 kind=error totalMs=120005.012`，最终 `result ok=false code=agent/provider_error message=model provider failed: agentopenai: read response failed`；turn 总时长 423.5s，observations=8、imageRequests=8、inputTokens 总计 652,159。
- 原 `defaultHTTPTimeout = 120s` 被精确命中（120005ms），且 `readStreamResponse` 丢失了超时原因。

## 根因

1. **Provider HTTP 超时过短**：reasoning 模型在 157k input tokens 的第 8 步响应超过 120s，`http.Client.Timeout` 中断读取；错误被笼统包装为 `read response failed`。
2. **历史 observation 无界累积**：backend `history` 保留每一步完整的桌面 observation（每步约 2 万 tokens），8 步后 input tokens 膨胀到 157k，导致请求越来越慢并最终超时；同时上下文里存在多个旧 snapshotId/旧元素索引，易诱发模型使用过期目标（`action/stale_target`）。提示词本身要求只用 latest observation。
3. **桌面元素索引匹配过严**：`resolveDesktopClickPoint` 仅按 `elementIndex` 在新 observation 中查找并要求完整 identity 相同；动态 shell 根（Start/search/taskbar）变化导致索引漂移时会直接 `action/stale_target`。
4. **action 失败日志不足**：`ActionMetrics` 仅记录 errorCode，不记录 targetKind/errorMessage，无法从日志区分是 foreground 变化、元素索引漂移还是 hit window 变化。

## 修复

- `internal/agentopenai/provider.go`
  - `defaultHTTPTimeout` 120s → **300s**。
  - 流式读取超时返回 `agentopenai: read response timed out after <timeout> (content_chars=... tool_call_deltas=...)`；非超时读取失败附带脱敏 cause（`sanitizeError`）；新增 `isTimeoutError`。不泄露密钥/原文。
- `internal/agentbackend/backend.go` / `metrics.go`
  - 新增 `appendObservationContextItem`：写入新 observation 时移除旧的 `ContextObservation`，只保留最新 observation；action/result/overlay/tool-error 历史与显式图片请求保留。
  - `ActionMetrics` 新增 `TargetKind` / `ErrorMessage`（经 `RedactAndBound` 脱敏截断）；`submitAndResolveAction` 填充。
- `cmd/skydive-agent-host/main.go`
  - `action_latency` 日志增加 `target_kind=` 与 `error_message=`。
- `internal/runtimecmd/rt_desktop_windows.go`
  - 新增 `findFreshDesktopElement`：优先同 index 精确匹配；否则按 WindowID/ControlType/AutomationID/NameDigest/Name 稳定字段查找唯一匹配（frame 或 runtimeId 唯一），索引漂移时可解析到同一元素；歧义或真实变化仍 fail closed 返回 `action/stale_target`。
  - `resolveDesktopClickPoint` 与 `validateDesktopTargetAgainstObserved` 使用匹配后的 fresh 元素 frame/window。
- 测试：
  - `agentbackend`: `TestContextKeepsOnlyLatestObservation`（第二请求不含 snap_1、含 snap_2 且保留 action result）。
  - `agentopenai`: `TestStreamingReadTimeoutReportsTimeout`（超时错误含 `read response timed out` 且不泄漏 key）。
  - `runtimecmd`: `TestFreshDesktopElementMatchAllowsStableIdentityAcrossIndexShift`（索引漂移可匹配、真实变化不匹配）。
- 重建 ignored dist：
  - `dist/windows/amd64/skydive-agent-host.exe`：8,181,248 字节，2026-12-23 10:45:28。
  - `dist/windows/amd64/open-computer-use.exe`：12,559,872 字节，2026-12-23 10:45:31（版本 1.1.7）。
  - `ocu-native-helper.exe` 未改。

## 验证

- Go：改动文件 `gofmt` clean；`go vet ./internal/agentbackend ./internal/agentopenai ./internal/runtimecmd ./internal/runtimeadapters ./cmd/skydive-agent-host` exit 0；`go test ./internal/agentbackend ./internal/agentopenai ./internal/runtimecmd ./internal/runtimeadapters ./cmd/skydive-agent-host -count=1 -timeout 240s` 全部通过。
- 新版 stub 日常 E2E：`daily-newbuild3-20261223-104540` `passed=true failedChecks=[]`（两顺序任务 `DAILY_STUB_ONE_OK`/`DAILY_STUB_TWO_OK`、host/session/media 复用、单次授权、cleanup OK）。
- 另一次 stub batch E2E（`stub-batch-newhost2-20261223-104604`）因原生采集授权对话框竞态 `runtime/media_start_failed` 未进入模型阶段；属既有测试 harness 竞态，未改产品媒体/授权逻辑。
- 未重跑真实模型“执行任务”完整场景；修复后下一次失败会带有 `target_kind`/`error_message`（如 `Foreground window changed`、`Desktop element...` 等），便于继续定位；provider 超时错误会明确显示超时与已接收内容计数。

## 限制

- `action/stale_target` 对真实变化的桌面目标仍会 fail closed（不注入输入）；本次允许索引漂移下的稳定元素匹配，但 foreground/hit window 真实变化仍拒绝。
- 上下文只保留最新 observation 是行为变化：模型不再看到历史 observation，只保留 action/result 历史与最新观察；若后续需要对比前后画面，应显式使用历史帧/图片请求。
- 300s 仍是有限超时；极端长上下文/慢 provider 仍可能超时，但不再在 120s 误杀。
