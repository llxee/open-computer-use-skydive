# 默认启动模型改回 DeepSeek V4.1 Flash

## 用户要求

> 将默认启动模型改成 DeepSeek V 4.1。

## 改动

- `apps/OpenComputerUseWindows/internal/agentopenai/provider.go`
  - `DefaultModel` 由 `subq-savant-1.4-free` 改为 `deepseek-v4.1-flash`（OpenCode Go 默认端点；host `--model` 默认跟随）。
- `scripts/tests/skydive/real-model.mjs`
  - 默认 `model` 改为 `deepseek-v4.1-flash`。
- `scripts/tests/skydive/real-model-overlay-reply.mjs`
  - 用法注释与默认 `model` 改为 `deepseek-v4.1-flash`。
- 文档
  - `docs/design-docs/skydive-realtime/24-daily-use.md`：当前默认模型文案改为 `opencode-go / deepseek-v4.1-flash`；说明该模型返回明文 `reasoning_content`、思维摘要可用（仍不支持音轨输入）。
  - `scripts/tests/skydive/README.md`：real-model/daily-use 当前默认模型文案同步为 `deepseek-v4.1-flash`。
- 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,203,264 字节，2026-12-23 12:46:40）；`open-computer-use.exe` 与 `ocu-native-helper.exe` 未改。未更新 npm/全局安装。

## 验证

- Go：`gofmt` clean；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过。
- Node：`node --check scripts/tests/skydive/real-model.mjs`、`real-model-overlay-reply.mjs` exit 0；`node --test scripts/node-repl/*.test.mjs` **155/155 通过**。
- 新 host 二进制：`skydive-agent-host.exe --help` 显示 `-model` 默认 `deepseek-v4.1-flash`。
- 真实日常 E2E（默认模型，本地 auth 文件，证据仓库外、不提交）：`daily-deepseek-default2-20261223-124742`，`passed=true`、`failedChecks=[]`；能力 `opencode-go / deepseek-v4.1-flash` 文本模式，只读标题任务结果 `OCU Daily Use Fixture`，清理 OK，证据无密钥。

## 限制

- 真实模型仍依赖本地 `~/.local/share/opencode/auth.json` 的 `opencode-go.key`（不入 git/日志/证据）；可通过 `--model` / `OCU_DAILY_MODEL` 覆盖默认模型。
- 默认模型仍为文本模型，不支持音轨输入；全双工真实 MOSS/Gemini 网络/音频设备 E2E 仍缺实时凭据。
