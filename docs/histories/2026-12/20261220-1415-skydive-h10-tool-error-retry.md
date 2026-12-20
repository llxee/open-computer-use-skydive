# Skydive H-10 工具错误回传与重试加固（畸形 tool 参数不再中止 turn）

日期：2026-12-20

## 背景

H-10 overlay 沟通切片的真实测试中曾出现：无关 chord 测试里模型生成的 `show_overlay` 参数畸形，整个 turn 以 `provider_error` 中止，被记为 H-10 健壮性测试缺口。本记录归档修复：把畸形工具调用参数/无效工具 payload 从“终止整个 turn”改为“作为工具错误回传给模型，并在有界步数内允许纠正重试”。

## 主要改动

- **`internal/agentbackend`**：
  - `ProviderTurn` 新增 `ToolError *ToolError`；新增 `ToolError{Tool, Message}` 与上下文类型 `ContextToolError`。
  - agent loop 收到 `ToolError` 时把工具错误追加到历史，并在既有有界 step loop（`MaxSteps`）内继续，让模型可以用修正后的参数重试；不提交任何 runtime 动作，action/overlay 计数不推进。
  - 下一次 provider 请求渲染 `tool=<name> error=<bounded message>` 并附重试指令；message 上限 300 字符，绝不回显原始参数或凭据。
- **`internal/agentopenai`**：流式与非流式路径都把畸形 tool-call 参数（无效 JSON）或无效工具 payload（例如 `show_overlay` 的未知/超限字段）转换为 `ToolError` turn，而不是返回 error；该 turn 的 usage/timing 仍按原逻辑记录。
- **测试**：`agentopenai` 新增 `TestMalformedToolCallBecomesToolError`、`TestGenerateStreamMalformedOverlayArgumentsBecomesToolError`；`agentbackend` 新增 `TestToolErrorIsFedBackAndTurnContinues`。

## 验证

- `go vet ./...` exit 0。
- `go test ./internal/... -count=1 -timeout 240s` 全部包 ok。
- legacy `go test . -run TestLegacyMCP` ok。
- `gofmt` clean。

## 剩余限制

- H-10 元素锚点仍使用中心点 fallback（2026-12-20 后续更正：runtime 已按最新快照解析 element frame；仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点）。
- 排队/非中断回复策略仍未单独测试。

## 受影响文件

- `apps/OpenComputerUseWindows/internal/agentbackend/**`
- `apps/OpenComputerUseWindows/internal/agentopenai/**`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
- `docs/design-docs/skydive-realtime/20-overlay-communication-requirements.md`
- `docs/exec-plans/active/20261220-medium-plus-implementation.md`
