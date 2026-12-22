# 提高 provider 默认 max_tokens 并开放日常配置

## 用户要求

> 为什么 max tokens 那么低？你不能设高一点吗？

背景：日常试用中模型偶发 `agent/provider_error - model provider failed: agentopenai: model returned no tool call`；其中一次发生在首个 tool call/action 成功后的下一步 provider 调用。`subq-savant-1.4-free` 返回加密 reasoning，推理 token 与最终 tool call 共用 completion 预算，原默认 `max_tokens=4096` 偏小。

## 根因

- `internal/agentopenai/provider.go` 的 `DefaultMaxTokens` 是早期保守默认值 `4096`，并非模型或端点限制；`Config.MaxTokens` 已支持 1..1,000,000 覆盖，但 host CLI 和日常启动器此前没有暴露该参数，所以实际一直使用 4096。
- reasoning 模型可能在输出最终 tool call 前消耗大量 reasoning tokens；如果耗尽 completion 预算，流结束时可表现为无 tool call 且 content 为空，从而触发 `parseContentFallback` 的 `model returned no tool call`。
- 直接探测同一 key/model/endpoint：`max_tokens` 为 8192、16384、32768 均返回 HTTP 200 且 `finish_reason=tool_calls`（未打印/落盘 key），确认端点接受更高上限。

## 改动

- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`
  - `DefaultMaxTokens` 由 `4096` 提高到 `32768`，并注释 reasoning 模型需要为最终 tool call 预留余量；`Config.MaxTokens` 覆盖范围保持 1..1,000,000。
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`
  - 新增 `--max-tokens` flag（默认 `agentopenai.DefaultMaxTokens`），校验范围 1..1,000,000（非法 exit 2），并传给 `agentopenai.Config{MaxTokens: ...}`。
- `clients/electron/src/daily/daily-model.mjs`
  - `DAILY_ENV_FLAGS` 新增 `OCU_DAILY_MAX_TOKENS` → `--max-tokens`。
- `scripts/skydive-daily.mjs`
  - 新增 `--max-tokens <n>` 选项（1..1000000），映射为 Electron 子进程环境 `OCU_DAILY_MAX_TOKENS`，并在帮助文案中说明默认 32768。
- 测试与文档
  - `internal/agentopenai/provider_test.go` 断言默认请求 `max_tokens=32768`，新增 `TestGenerateHonorsCustomMaxTokens` 验证自定义值透传。
  - `scripts/node-repl/daily-model.test.mjs` 的 `buildHostArgs` 断言覆盖 `OCU_DAILY_MAX_TOKENS` → `--max-tokens`。
  - `docs/design-docs/skydive-realtime/24-daily-use.md` 更新启动器选项、环境变量与默认值说明。

## 验证

- `gofmt` clean；`go test ./internal/agentopenai ./cmd/skydive-agent-host -count=1 -timeout 120s` 通过；`go vet ./internal/agentopenai ./cmd/skydive-agent-host` exit 0。
- `node --check scripts/skydive-daily.mjs`、`node --check clients/electron/src/daily/daily-model.mjs` exit 0；`node --test scripts/node-repl/*.test.mjs` 153/153 通过。
- 临时构建（仓库外、未覆盖 dist）：`go build -o <temp>/skydive-agent-host-32768.exe ./cmd/skydive-agent-host` exit 0，产物 11,679,232 字节。
- 未打印/未写入任何 key；未更新 npm/全局安装。

## 生效状态与限制

- 当前用户正在运行的 host（旧 `dist/windows/amd64/skydive-agent-host.exe`）仍使用 4096，且 Windows 上运行中的 exe 被占用；按此前约束未强制结束窗口或覆盖 dist。需要关闭当前 Electron 窗口后重建 ignored `dist/windows/amd64/skydive-agent-host.exe`，再重启日常启动器才会生效。
- 后续 2026-12-23 01:30：已关闭旧实例并重建 `dist` host/runtime（含诊断日志与 action 错误详情），验证与限制见 [`20261223-0130-skydive-provider-action-diagnostics-new-build.md`](20261223-0130-skydive-provider-action-diagnostics-new-build.md)。
- 提高默认上限可降低 reasoning 耗尽导致空响应的概率，但本轮未增加空响应自动重试/finish_reason 诊断；若仍出现 `model returned no tool call`，下一步应补充脱敏诊断与一次安全重试。
