# Skydive H-10 host 排队回复策略（`--turn-policy`）

日期：2026-12-20

## 背景

`agentbackend` 早已支持 `TurnPolicy`（`interrupt`/`queue`），但 `cmd/skydive-agent-host` 从未选择它，始终使用默认中断策略；同时 host 在首个 turn 结果到达后即关闭 backend，queue 策略下这会取消已经排队的用户回复。本记录归档把排队策略暴露给 host，并修正等待/关闭时序的实现与单测。

## 主要改动

- **`cmd/skydive-agent-host/main.go`**：新增 `--turn-policy` 参数（`interrupt`|`queue`，默认 `interrupt`，help：how user replies are handled during an active turn: interrupt or queue）；`parseTurnPolicy` 做小写/去空格归一化校验，非法值报错并以 exit 2 退出；校验后的策略传入 `agentbackend.Options.TurnPolicy`。
- **`waitTurn`/`turnSettled`**：抽出 `waitTurn`。interrupt 策略保持首个非 superseded 结果即返回（superseded 为中间抢占，跳过）；queue 策略下继续等待，直到 backend 没有 running turn、没有排队输入且结果属于最新 turn（`turnSettled`），不再在排队回复启动前关闭 backend。context 取消路径仍在有界时间内 `Cancel` 并取回结果。
- **`cmd/skydive-agent-host/main_test.go`**：新增 `TestParseTurnPolicy`、`TestQueuePolicyReplyIsQueuedThenStartsAfterTurn`、`TestQueuePolicyStopCancelsQueuedReply`、`TestWaitTurnQueuePolicyWaitsForQueuedTurn`。

## 测试

- Go（`cmd/skydive-agent-host`）：`TestParseTurnPolicy` 覆盖合法/非法 flag 值；`TestQueuePolicyReplyIsQueuedThenStartsAfterTurn` 验证 turn 运行中的回复先入队、当前 turn 完成后排队 turn 才启动；`TestQueuePolicyStopCancelsQueuedReply` 验证 stop 取消排队回复；`TestWaitTurnQueuePolicyWaitsForQueuedTurn` 覆盖“首个 turn 已完成但仍有排队输入时 `waitTurn` 不提前返回”的回归。
- Go（`internal/agentbackend`）：既有队列/取消语义测试保持通过。

## 验证

```text
go test ./cmd/skydive-agent-host -count=1   -> ok
go test ./internal/agentbackend -count=1    -> ok
git diff --check                           -> exit 0
```

## 剩余限制

- queue 策略没有真实模型端到端验证：尚无 E2E 覆盖“模型运行中用户回复 → 排队 → 下一 turn”的完整链路。
- queue 语义仅在 host/backend 单测层验证（stub adapter/provider），不代表所有真实模型/overlay 交互组合。
- 默认仍为 `interrupt`；queue 需显式 `--turn-policy queue` 才启用。

## 受影响文件

- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main_test.go`
- `docs/design-docs/skydive-realtime/20-overlay-communication-requirements.md`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
- `docs/exec-plans/active/20261220-medium-plus-implementation.md`
- `scripts/tests/skydive/README.md`
