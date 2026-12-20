# Skydive H-3 真实取消与陈旧场景 E2E 补齐

日期：2026-12-20

## 背景

H-3（观察与流式动作真实链路）此前只有 `set_value`/`type_text` 的 WPF 真实 E2E，需求表明确记录“真实取消/其他陈旧场景待补”。本轮只改测试脚本与 fixture（不动 runtime 生产代码），在真实桌面上补齐：

- `actions.cancel`：取消一个正在执行的慢点击，同时取消队列中的第二个点击；
- 陈旧快照：排队动作后重新 observe，提交时快照已过期；
- 陈旧几何：排队动作后移动 fixture 窗口，提交时窗口几何已变化。

## 主要改动

- **`scripts/tests/skydive/fixtures/wpf-fixture.ps1`**：`-ClickDelayMs > 0` 时，点击处理器在 `Start-Sleep` **之前**把 `lastEvent=click_started` 写入 `-StateFile`，让取消测试确认 UIA invoke 已到达按钮后再取消。`ClickDelayMs=0` 时不写该标记，默认行为不变。
- **`scripts/tests/skydive/slow-uia.mjs`**：新增 `--cancel-after-ms <ms>`（默认关闭，原慢 UIA 流程不变）。取消模式下 fixture 以 `-ClickDelayMs`（该模式默认 4000）和 `-StateFile` 启动，排队两次点击并提交；等到 `click_started` 标记 + 两条 accepted 行后点击 `#action-cancel`。断言：cancel 详情为 `actions.cancel OK` 且 `inFlightActionId=id1`、`cancelledActionIds` 含 `id2`；每个 id 恰好一条终态行（id1 `interrupted/unknown` 且永不 `ok/delivered`，id2 `cancelled/not_started`）；`clickDelayMs+2000` 以及再一个完整 delay 之后终态行无重复/无覆盖；fixture `verifyClicks==1`、点击文件仅一行、标题已变为 clicked（id2 从未派发）；媒体仍 `streaming`。参数校验要求 `--cancel-after-ms` 至少比 `--click-delay-ms` 小 1000ms。
- **`scripts/tests/skydive/actions-text.mjs`**：在原有 happy path 之后追加两段（新增 `submitAndWaitForRejectedResult`，不因 renderer 的流级错误提前退出，而是等待终态 `action.result` 行）：
  - 陈旧快照：observe S3 → 排队 `set_value` → observe S4 → 提交；断言 `error/not_started` + `action/snapshot_expired`，edit 文件/状态仍为预期最终文本；
  - 陈旧几何：observe S5 → 排队 `set_value` → `window-move.ps1 -Dx 60` 移动窗口（校验 rect 已变化）→ 提交；断言 `error/not_started` + `action/stale_target`，edit 文本不变。
- **`scripts/tests/skydive/README.md`**：记录新选项、取消/陈旧场景说明与实测结果；**`docs/design-docs/skydive-realtime/14-requirements-priorities.md`**：更新 H-3 与 M-3 的验证状态。

## 测试与验证

在交互式 Windows 桌面上顺序执行（共享桌面，不并行；证据在仓库外 `%TEMP%\opencode\skydive-test\`，不提交）：

```text
node scripts\tests\skydive\slow-uia.mjs --cancel-after-ms 0            -> exit 0 (3/3 runs)
node scripts\tests\skydive\slow-uia.mjs                                -> exit 0 (default slow-UIA regression)
node scripts\tests\skydive\actions-text.mjs                            -> exit 0 (extended, 29 checks)
node --check scripts\tests\skydive\slow-uia.mjs                        -> exit 0
node --check scripts\tests\skydive\actions-text.mjs                    -> exit 0
wpf-fixture.ps1 PowerShell parser check                                -> parse OK
```

结果要点：

- 取消：`cancelClickedMsAfterMarkerWritten` 8-17ms；id1 `interrupted/unknown`，id2 `cancelled/not_started`；`verifyClicks=1`、点击行 1 条；媒体持续 streaming；`media.stop`/`session.stop` 与清理检查全部通过。
- 陈旧快照：`staleSnapshotErrorCode=action/snapshot_expired`，edit 文本仍为 `OCU set value OK typed`。
- 陈旧几何：窗口 `x=60 -> x=120`，`staleGeometryErrorCode=action/stale_target`，edit 文本不变。
- 现有检查全部保留并通过（无点击副作用、无新媒体文件、端点/受保护配置清理、无残留进程）。

## 发现与限制

- 本轮新增 E2E 没有因 runtime 缺陷停止用例，也没有改 runtime。
- 一个值得记录的时序现象（非缺陷）：动作在 runtime 侧被立即拒绝时，renderer 的 `actions.finish` 可能先收到 `action/invalid_stream`（流已被标记 `cancelled`），而 `action.result` 通知稍后才到。测试因此等待终态行并把该 renderer 错误记录进 evidence。
- 取消场景依赖“点击 handler 已开始、但动作仍在执行”的窗口：WPF `Invoke` 会在 handler 开始时返回，取消请求需赶在 PowerShell 动作进程退出之前到达。实测标记写入后 8-17ms 发出取消，3/3 通过；如需极慢机器上的稳定性，可继续减小轮询间隔或延长 fixture 的阻塞逻辑。
- 剩余限制（2026-12-20，H-3 调查发现，新 E2E 未覆盖）：**observe 请求不可取消**——`rt_observe_windows.go` 以 `context.Background()` 调用 observation，且从不检查 `isRequestCancelled`；`notifications/cancelled` 只被记录（`rt_session_windows.go`），仅 media 读取它；请求是 inline 处理的（`protocol_server.go`、`datachannel_windows.go`），因此慢 observe 也会阻塞取消通知本身。可取消化需要异步/有界架构改动。
- 剩余限制（2026-12-20，H-3 调查发现，新 E2E 未覆盖）：**取消待确认的 consent 不会关闭 UI 对话框**——取消只解决 challenge（`resolveUIRequestLocked`），不通知 UI 关闭对话框；用户稍后的决定会返回 `safety/consent_stale`。

## 受影响文件

- `scripts/tests/skydive/fixtures/wpf-fixture.ps1`
- `scripts/tests/skydive/slow-uia.mjs`
- `scripts/tests/skydive/actions-text.mjs`
- `scripts/tests/skydive/README.md`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
