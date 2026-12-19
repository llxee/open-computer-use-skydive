# Skydive Medium+ 需求静态并行实现

日期：2026-12-20

## 用户请求

> 请你自主推进medium及以上的需求实现，在本轮goal中只使用静态测试，不要实际操作pc。另外，请你优先拆分需求和实现，派发subagent，尽可能保证本轮实现的并行度以提高效率。如果尚未给所有需求评级，优先评级

## 评级核对

需求已在 [`14-requirements-priorities.md`](../../design-docs/skydive-realtime/14-requirements-priorities.md) 全部评级：Major = M-1～M-5、X-1；High = H-1～H-7；Medium = MD-1～MD-6；Low = L-1～L-5。MR-1=MD-1、MR-2=H-1、MR-3=M-5、MR-4=MD-2，无需补充评级。

## 并行拆分与产出

本轮按文件范围拆为 8 条并行 subagent 泳道 + orchestrator 集成，全部只做静态测试（未启动真实桌面、helper、Electron、CUA 或输入自动化，未实际操作 PC）：

- **A（MR-3 图片缓冲 + MR-2 成本控制核心）** `apps/OpenComputerUseWindows/internal/rtmedia/**`：`scalePercent` 10–100/步进 5/roundEven 线性缩放、`maxFps` 严格间隔限帧、JPEG/PNG 编码与 `FrameMeta`、有界内存 `ImageBuffer`（latest/lastN/since、淘汰计数）、`TurnController` `interrupt`/`queue` 与 turn-gated pull。领域包，未接 helper/协议。
- **B（MR-1 最小 Agent 后端核心）** `internal/agentbackend/**`：`AgentBackend`/`ModelProvider`/`RuntimeAdapter` 契约、观察/取图/动作/确认循环、抢占/排队、确认等待不自动批准、迟到响应丢弃、写动作 `unknown` 不重试、状态事件与脱敏。
- **C（MD-5 本地状态/恢复/资源）** `internal/localstate/**`：stdlib 文件后端（非 SQLite，接口可替换）、校验和原子快照 + NDJSON journal、恢复语义（执行中 `interrupted/unknown` 不重放）、损坏隔离、保留策略、严格配置与诊断脱敏、严格 `ocu://` 资源。
- **D（MR-4 状态卡片）** `clients/electron/**` + `scripts/node-repl/status-card.test.mjs`：版本化 `StatusSnapshot` 归一化/脱敏/≤5Hz 合并，`src/card/*` 只读无焦点窗口（无审批控件、`setContentProtection(true)`）、main/preload/renderer IPC 接线；保持既有 DOM ID/E2E 流程。
- **E（MD-3 覆盖层/标注/光标 Go 侧）** `internal/overlay/**`：文档/事务 ops/revision/幂等与上限、窗口锚点/坐标换算、确定性光标状态机。
- **F（MD-4 输入接管/held-input 策略 Go 侧）** `internal/input/**`：held-input registry/lease/TTL/逆序释放、takeover/stop/resume（resume 增 epoch 且不自动重放）、输入分类与热键冲突语义。
- **G（H-2/H-4/H-6 静态夹具补齐）** `scripts/tests/skydive/**`：WPF `set_value`/`type_text` 控件与 `actions-text.mjs`、`protected-negative.mjs`（deny/close/timeout/stale-target）、`job-object-kill.mjs`、`window-move.ps1`、dialog-driver close/timeout 模式；仅语法检查，未执行 E2E。
- **H（MD-6 打包/供应链与静态 CI）** `scripts/supply-chain/**`、`packaging/windows/**`、`.github/workflows/windows-static-supply-chain.yml`：确定性 CycloneDX SBOM/provenance 生成、MSIX 清单/占位资源与 `-ValidateOnly` 构建脚本、静态校验脚本；未签名/无证书/占位资源。
- **Orchestrator 集成**：`internal/runtimecmd/status_snapshot_windows.go` 与测试实现 owner-only 原子 `status.json` 热快照（`activeConnectionId`/`session`/QPC 指标，`probeStatus` 读取，退出清理），`protocol_server.go` 复用 `runtimeStateResult()`；legacy golden 增 5 条代表性 `tools/call` 纯错误/边界样例（click missing target、click accessibility requires element、type_text missing text、set_value non-string、set_value no snapshot）。

## 静态验证证据

（工作目录 `apps/OpenComputerUseWindows`，Go 1.26.1，`GOTOOLCHAIN=local`）

- `go test ./internal/rtmedia -count=1` → ok（0.275s）；`go vet ./internal/rtmedia` → exit 0
- `go test ./internal/agentbackend -count=1` → ok（0.068s）；`go vet ./internal/agentbackend` → exit 0；`-count=5` 通过
- `go test ./internal/localstate -count=1` → ok（4.604s）；`go vet ./internal/localstate` → exit 0
- `go test ./internal/overlay -count=1` → ok（0.107s）；`go vet ./internal/overlay` → exit 0
- `go test ./internal/input -count=1` → ok（0.079s）；`go vet ./internal/input` → exit 0
- `go test ./internal/runtimecmd -run 'TestRuntimeStatusSnapshot|TestApplyRuntimeStatus|TestRuntimeStateResult|TestRuntimeMetrics|TestRealtimeConfirm' -count=1 -timeout 90s` → ok（0.470s）
- `go test . -run TestLegacyMCP -count=1 -timeout 120s` → ok（0.109s）
- `go build ./...` → exit 0；`go vet ./...` → exit 0；`gofmt -l internal` → 无输出
- `node --test scripts/node-repl/status-card.test.mjs` → 6 pass / 0 fail
- `node --test scripts/supply-chain/*.test.mjs` → 9 pass / 0 fail
- `node --test scripts/node-repl/*.test.mjs` → **61 pass / 0 fail**
- `scripts/tests/skydive/**/*.mjs` 全部 `node --check` → 0 failures；`scripts/tests/skydive/**/*.ps1` 全部 PowerShell parser 检查 → 0 failures
- `pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/supply-chain/Test-SupplyChainStatic.ps1` → 69 checks passed / 0 failed
- `scripts/supply-chain/build-msix.ps1 -Arch amd64 -DistDir dist/windows/amd64 -ValidateOnly` → exit 0（仅静态校验，不打包/不签名）
- `clients/electron/src/main.js`、preload/renderer/card 全部 `node --check` → exit 0
- `git diff --check` → exit 0（仅 CRLF 警告）

## 局限与后续

- 本轮严格遵守“仅静态测试、不实际操作 PC”：**未运行**真实桌面/helper 采集/Electron UI/真实模型/鼠标键盘自动化或真实设备 E2E；未宣称像素排除、受保护目标负向路径、Job Object 强杀或 OS 输入的设备验收通过。
- `rtmedia`、`agentbackend`、`localstate`、`overlay`、`input` 均为独立领域包/接口实现，**尚未接入**真实 helper Image Tap/WGC 采集、runtime CLI/控制面、协议 v0.2/能力协商、持久化存储、Windows hook/覆盖层渲染或真实模型提供方。
- Electron 状态卡片已完成纯逻辑/静态接线，真实 WGC 像素排除未验证；agent 状态在参考宿主中默认 `unconfigured`。
- 供应链 MSIX/打包脚本未签名、无证书、使用占位资源，未内嵌 Electron 运行时/安装器。
- 新 test-kit 脚本已完成语法校验，真实设备执行仍待后续手动/CI 阶段；执行计划见 [`docs/exec-plans/active/20261220-medium-plus-implementation.md`](../../exec-plans/active/20261220-medium-plus-implementation.md)。
