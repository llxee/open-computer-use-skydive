# Provider/Action 诊断日志、max_tokens 提升与新版 dist 构建

## 用户要求

> 请你检查一下原因，然后如果真的是 Max Tokens 的问题，就把它提高到一般agent的水平。然后把你说的那些日志也顺便加进去，然后打一个新版吧。

背景：日常试用连续出现两类错误：
1. `agent/provider_error - model provider failed: agentopenai: model returned no tool call`（一次首步失败，一次首步 tool call/action 成功后的下一步失败）；
2. `agent/action_delivery_unknown - write action delivery is unknown or partial; not retried`（模型尝试打开浏览器并新建标签页时出现）。

## 原因核查

- **不是同一个问题**：
  - `model returned no tool call` 是 provider 流式响应结束时既无 `tool_calls` 又无 `content`；`subq-savant-1.4-free` 的加密 reasoning 与最终 tool call 共用 completion 预算，原默认 `max_tokens=4096` 偏小；流被截断/空流也会表现相同错误。实测同 key/model/endpoint 在 `max_tokens=8192/16384/32768` 均 HTTP 200 且 `finish_reason=tool_calls`。
  - `agent/action_delivery_unknown` 发生在模型已发出 write action 之后：`agentbackend.submitAndResolveAction` 在 action 为 write（除 `wait` 外）且 runtime 返回 `status=unknown`/`delivery=unknown|partial` 或提交错误时，保守拒绝重试以避免重复副作用。它不是 max_tokens 问题。旧实现把底层 `status`/`delivery`/`code`/`message` 替换为通用文案，且 `runtimecmd` 丢弃 PowerShell backend 错误详情，导致日志无法定位具体原因。
- 运行中的旧 host 仍是 01:07 启动的旧 `dist` 二进制；本轮按用户要求关闭旧实例、重建 dist 并验证。

## 改动

### max_tokens
- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`
  - `DefaultMaxTokens` 4096 → **32768**（一般 reasoning agent 留出足够 completion 余量；`Config.MaxTokens` 1..1,000,000 覆盖保持）。
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`
  - 新增 `--max-tokens` flag（默认 32768，范围 1..1,000,000，非法 exit 2），传入 `agentopenai.Config`。
- `clients/electron/src/daily/daily-model.mjs`：`OCU_DAILY_MAX_TOKENS` → `--max-tokens`。
- `scripts/skydive-daily.mjs`：新增 `--max-tokens <n>` 选项（1..1000000）、帮助文案与 `OCU_DAILY_MAX_TOKENS` 映射。

### 诊断日志
- `internal/agentopenai/provider.go`：流式空响应错误附脱敏元数据：`finish_reason`、`stream_done`、`content_chars`、`reasoning_chars`、`reasoning_details_chunks`、`tool_call_deltas`、`completion_tokens`、`reasoning_tokens`；不记录原始内容或密钥。`chatUsage` 解析 `completion_tokens_details.reasoning_tokens`；`chatStreamDelta` 统计 `reasoning_details` chunk（仅计数）。
- `internal/agentbackend/backend.go`：`agent/action_delivery_unknown` 错误信息保留 `status`/`delivery`/底层 `code`/`message`（经既有脱敏/截断）。
- `internal/runtimecmd/rt_actions_windows.go`：新增 `newActionBackendFailure`，对 dispatch 阶段 PowerShell backend 失败保留经 `sanitizeDiagnosticMessage` 脱敏/截断的 `resp.Error` 或 `dispatchErr`；不再只返回通用 `Action backend failed`。
- `clients/electron/src/main.js`：新增 `appendDailyHostLog`，在 `OCU_DAILY_LOG_DIR` 下写 `<logDir>/daily-host.log`；记录脱敏后的 host event（含 `provider_step`/`action_latency`/`turn_metrics`/`turn_failed`）、result 摘要（`ok`/`errorCode`/`errorMessage`/`state`/`turnStatus`/`usage`/`metrics`，**不含 `finalAnswer`**）、error、host-exit、capabilities 与 realtime-event 元数据（不含 text）。
- `scripts/skydive-daily.mjs`：向 Electron 子进程传 `OCU_DAILY_LOG_DIR=config.outDir`。

### 新版构建
- 关闭旧日常实例（`WM_CLOSE`，启动器 exit 0、runtime/endpoint 清理）。
- 重建 ignored dist：
  - `dist/windows/amd64/skydive-agent-host.exe`：8,172,032 字节，2026-12-23 01:24:05（`-trimpath -ldflags "-s -w"`）。
  - `dist/windows/amd64/open-computer-use.exe`：12,556,288 字节，2026-12-23 01:24:08（`-trimpath -ldflags "-s -w -X main.version=1.1.7"`，版本 1.1.7）。
  - `ocu-native-helper.exe` 未改。
- **未更新 npm 包/全局安装**；仅重建仓库 ignored dist 可执行文件。

## 验证

- Go：改动文件 `gofmt` clean；`go vet ./internal/agentopenai ./internal/agentbackend ./internal/runtimecmd ./cmd/skydive-agent-host` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` 通过。
- 新增测试：`TestGenerateHonorsCustomMaxTokens`、`TestStreamingEmptyResponseIncludesDiagnostics`（断言元数据存在且不泄漏 raw reasoning/密钥）。
- Node：`node --check` main/daily-model/启动器/测试 exit 0；`node --test scripts/node-repl/*.test.mjs` **153/153 通过**。
- 二进制检查：`skydive-agent-host.exe --help` 含 `-max-tokens`；`--interactive --max-tokens 0` exit 2；`open-computer-use.exe --version` 输出 `1.1.7`。
- 新版 stub 日常 E2E：`daily-newbuild-stub2-20261223-012646` `passed=true failedChecks=[]`（两顺序任务 `DAILY_STUB_ONE_OK`/`DAILY_STUB_TWO_OK`、host/session/media 复用、单次 consent、cleanup OK）。首次 `daily-newbuild-stub-20261223-012448` 因原生采集授权对话框竞态 `media/denied` 失败，重跑通过（既有测试竞态，非产品缺陷）。
- 新版启动器 smoke：窗口 `Skydive Reference Host (v0.1 Control Plane)` `visible=true`；`WM_CLOSE` 后 launcher exit 0、endpoint 清理、无残留 Electron/runtime。
- `git diff --check` exit 0；密钥/绝对路径扫描 clean；测试后无残留进程/endpoint；未打印密钥。

## 限制

- `action_delivery_unknown` 仍是 write action 的保守安全策略（不自动重试）；本轮只增强错误详情和日志，未改变 runtimecmd 对 dispatch 阶段异常的 unknown 归类。下次出现时可从 `daily-host.log` 的 `result` errorMessage / metrics 与 `action_latency` 看到底层 PowerShell/runtime 错误。
- `daily-host.log` 的写入路径已通过静态/单测接线与代码检查，尚未用真实任务触发后检查文件内容（stub E2E 的 harness 不传 `OCU_DAILY_LOG_DIR`）；真实模型/全双工真实 Provider E2E 未重跑。
- 提高 `max_tokens=32768` 降低 reasoning 耗尽概率，但若模型/上游仍返回空流，需依赖新增的 `finish_reason`/token 诊断进一步定位；本轮未加空响应自动重试。
