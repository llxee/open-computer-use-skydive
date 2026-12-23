# 长任务：默认不限制步数与上下文/循环守卫优化

## 用户要求

> 现在默认的 max step 太短了，我认为完全没有必要设置这个值，因为呃我们可能需要在助手的协助下做一些比较长的任务。所以说你可能还要再做一些，呃针对长任务的优化。

## 背景

- 此前 `agentbackend.DefaultMaxSteps=12`，host `--max-steps` 默认 `10`；长任务（多步观察/操作/确认）会在达到步数上限时以 `agent/max_steps` 失败。
- 上一轮已把上下文中的旧 observation 裁剪为只保留最新一条，并将 provider HTTP 超时提升到 300s；长任务仍需要解除默认步数上限，并处理随步数累积的守卫/内存/脱敏边界。

## 改动

- `internal/agentbackend/backend.go`
  - `DefaultMaxSteps` 12 → **0**（0 = unlimited）；`Options.MaxSteps` 允许 0，负数归一为 0；循环仅在 `MaxSteps > 0 && steps >= MaxSteps` 时触发 `CodeMaxSteps`。
  - `DefaultMaxRepeatedActions` 4 → **12**；仍只统计连续相同动作指纹，防止原地打转，不限制任务总步数；合法重复等待（例如轮询外部长任务）不会被过早中断。
  - 单动作 `ActionResult` 写入历史时清空 `Observation` 指针（最新 observation 已单独作为 `ContextObservation` 保存），避免长任务中历史项持有旧 observation/image 数据。
  - 脱敏敏感值列表上限 `maxSensitiveValues` 256 → **1024**，覆盖长任务中逐步累积的输入/观察/动作文本。
- `cmd/skydive-agent-host/main.go`
  - `--max-steps` 默认改为 `agentbackend.DefaultMaxSteps`（0），帮助说明 `(0 = unlimited)`；仅拒绝负数（exit 2）。
- `scripts/skydive-daily.mjs`
  - 新增 `--max-steps <n>`（0..100000，0 = unlimited），映射 `OCU_DAILY_MAX_STEPS`；帮助文本更新。
- `scripts/tests/skydive/real-model.mjs`
  - `--max-steps` 校验允许 0（`0 = unlimited`），与产品默认一致。
- 测试
  - `TestDefaultMaxStepsIsUnlimited`：默认配置下执行 15 个动作后完成，验证不受旧 10/12 步上限影响。
  - `TestDefaultRepeatedActionsAllowsLongWaitSequence`：默认配置允许连续 8 次相同 wait。
  - `TestContextKeepsOnlyLatestObservation` 增加断言：历史 `ActionResult` 不保留旧 observation 指针。
- 文档
  - 更新 `docs/design-docs/skydive-realtime/24-daily-use.md`（默认 unlimited、启动器选项、验证记录）与 `23`/`16` 中旧默认值说明。
- 重建 ignored `dist/`（未发布 npm/未 push）：
  - `dist/windows/amd64/skydive-agent-host.exe`：8,182,272 字节，2026-12-23 11:24:56。
  - `dist/windows/amd64/open-computer-use.exe`：12,559,872 字节，2026-12-23 11:24:59（版本 1.1.7）。
  - `ocu-native-helper.exe` 未改。

## 验证

- Go：改动文件 `gofmt` clean；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全部通过；legacy `TestLegacyMCP` 通过。
- Node：`node --test scripts/node-repl/*.test.mjs` 153/153 通过；`node --check scripts/skydive-daily.mjs scripts/tests/skydive/real-model.mjs clients/electron/src/daily/daily-model.mjs` exit 0。
- 启动器：`--help` 显示 `--max-steps`；`--max-steps -1` 被拒绝（exit 1）。
- 新版 stub 日常 E2E（显式 `--max-steps 0`）：`daily-longtask-20261223-112530` `passed=true failedChecks=[]`（两顺序任务复用 host/session/media、单次授权、清理 OK）。
- 重建前已通过 `WM_CLOSE` 关闭运行中的旧实例，确认启动器/Electron/host/runtime 退出且 `endpoint.json` 清理；测试后无残留自有进程。

## 限制

- 默认不限制步数不等于无限资源：上下文仍保留有界历史（`MaxContextItems=64`，observation 仅最新一条），循环守卫仍会拦截连续重复同一动作（>12 次）；显式正数 `--max-steps` 仍可用于测试或受控运行。
- 本轮未重跑真实模型长任务；真实模型/实时音轨网络与设备 E2E 仍缺独立凭据。
