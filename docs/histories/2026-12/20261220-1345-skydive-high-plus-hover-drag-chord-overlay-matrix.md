# Skydive High+ 收尾：M-7 hover/drag、M-6 组合键 E2E、H-8 自有 overlay 像素矩阵扩展、H-6 CI 静态校验

日期：2026-12-20

## 背景

用户要求完成 High 及以上需求（H-2 硬件编码经用户决定暂缓，保持 `h264_sw` 基线并如实 `degraded`），并以真实 runtime/helper/Electron/桌面 fixture 验证、发现问题即修复。本轮在此前 M-6/M-7 切片基础上补齐桌面 hover/drag、固化组合键 E2E、扩展自有 overlay 的 WGC 像素排除矩阵，并对交互式 CI workflow 做静态校验。

## 主要改动

### M-7 桌面 hover / drag

- `internal/rtcore/action.go`：`hover`/`drag` 归一化与严格校验。两者仅接受 `desktopPoint`/`desktopElement` 目标且 `method` 仅 `auto`（`global` 仍被全局检测先拒绝）；`hover.durationMs` 0–5000（默认 300，仅移动指针并停留，不按键）；`drag` 必填 `toX`/`toY`（±100000）、`button` left/right/middle（默认 left）、`durationMs` 1–5000（默认 400）；`waitForWindowMs`/窗口发现仍仅 `click`。新增 `TestActionDesktopHoverDragValidation` 覆盖合法/非法/global 拒绝。
- `internal/runtimecmd/rt_desktop_windows.go`：新增 `validateDesktopEndpointAgainstObserved`，`dispatchRealtimeDesktopAction` 支持 `click`/`hover`/`drag`；`rt_actions_windows.go` 对 drag 起点/终点做 preflight、受保护目标确认与重校验并生成 consent 摘要；`rt_capabilities_windows.go` 将 desktop `hover`/`drag` 标为 true、加入 `supportedTypes` 并移除 `hover_drag_unavailable` limitation。
- `internal/rtproto/version.go`：新增 `MaxDesktopMoveDurationMs=5000`、`DefaultDesktopHoverDurationMs=300`、`DefaultDesktopDragDurationMs=400`，移除 `desktop_mouse_drag_hover_unavailable`，desktop mouse 能力增加 hover/drag 与 duration/button/toX/toY 字段。
- `internal/agentopenai/provider.go`：`perform_action` schema 增加 hover/drag 枚举、`toX`/`toY`、描述与系统提示规则。
- `runtime.ps1`：`Invoke-RealtimeDesktopAction` 支持 click/hover/drag；指针落点校验改为有界轮询 `Wait-DesktopPointerAt`（200ms 超时、15ms 间隔），未命中时重发一次 `MouseMoveAbsolute` 并在错误中带实际坐标（修复偶发 `action/pointer_move_failed`）。
- WPF fixture 增加 `hoverTarget`/`dragTarget`，记录 hover enter/leave、drag start/move/complete 与起止坐标；`desktop-window.mjs` 增加 hover/drag 步骤（drag 位移 150 物理像素）。

### M-6 组合键真实 E2E

- 新增 `scripts/tests/skydive/chord-action.mjs`：真实 runtime + WPF fixture（`-HoldForeground`、`-ChordSpec ctrl+alt+k`）验证 `ctrl+a`/`ctrl+shift+e` 仅 delivered，`ctrl+alt+k` 被 fixture 实际观察到（`chordCount=1`、`lastEvent=chord_match`）。
- `ctrl+alt+e` 在本机被预装 Everything 的全局热键抢占前台；runtime 的前台变化检测会拒绝注入并释放按键，属环境冲突而非 runtime 缺陷，不修改用户软件。E2E 因此使用无冲突样例。

### H-8 自有 overlay 像素矩阵扩展

- `scripts/tests/skydive/overlay-exclusion.mjs`：WPF 白色 fixture 扩为全屏，基线帧后依次显示并采样 H-9 状态 overlay、H-10 消息 overlay + 回复面板、状态卡片（经 renderer 真实 toggle 按钮）、采集指示器；每块区域要求与基线像素零变化且底层 fixture 保持明亮。fixture 亮度对照改用有界采样区域，避免全屏逐像素比较超时。

## 真实验证（证据在仓库外，不提交）

- **M-7**：`desktop-window-2026-12-20T05-10-17-603Z`，13 项 checks 全 true（doubleClick/hover/drag delivered+observed、开窗发现、重绑、清理）；hover `hoverEnters=1`/`lastEvent=hover_enter`；drag `dragStarts=1`/`dragMoves=20`/`dragCompletes=1`，起点 `{253,265}` → 终点 `{353,265}`。
- **M-6**：`chord-action-2026-12-20T05-08-10-352Z`，checks 全 true（三组 delivered/observed、`safeChordMatched`、`foregroundHeld`、`cleanupOk`）；`ctrl+a`/`ctrl+shift+e` 为 `chordCount=0`（仅 delivered），`ctrl+alt+k` 为 `chord_match`/`chordCount=1`。
- **H-8**：`overlay-exclusion-2026-12-20T05-42-54-699Z`，19 项 checks 全 true。各 surface 区域相对基线 `avgChannelDiff=0`、`maxChannelDiff=0`、`changedPct=0`、`darkPctDuring` 低：状态 overlay avg luma 244.57、消息气泡 204.67、回复面板 255、状态卡片 244.38、采集指示器 250.73（指示器在基线中已可见，区域为明亮 fixture 而非深色指示器）。清理通过（Electron/runtime/fixture 退出、endpoint 移除、无残留 helper/新进程）。
- **H-6**：`.github/workflows/windows-interactive-e2e.yml` 静态校验通过——YAML 可解析（1 job、12 steps、`runs-on: [self-hosted, windows, interactive-desktop]`）；引用的 node/go 版本文件、native helper 构建脚本、runtime/host 包、Electron `package.json`/`package-lock.json`、4 个 E2E 脚本均存在；脚本参数（`--endurance-ms`、`--host-exe`、`--mode`、`--out`）均被对应脚本支持；LF、无 tab、无内联密钥，`OCU_MODEL_API_KEY` 仅经 `secrets`→env 注入且为空时失败。**真实 CI 运行仍被阻塞**：需要专用、已解锁交互桌面的自托管 GitHub runner。

## 回归检查

- `node --check scripts/tests/skydive/overlay-exclusion.mjs` 通过；该脚本真实运行通过（上）。
- 本轮仅修改测试脚本与文档；此前提交的 Go 改动（commit `914b6af`）已通过 `gofmt -l internal cmd` 为空、`go vet ./...`、`go build ./...`、`go test ./internal/... -count=1 -timeout 240s` 全包 ok。
- 提交前对最终状态重跑：`gofmt -l internal cmd` 无输出；`go build ./...`/`go vet ./...` exit 0；`go test ./internal/... -count=1 -timeout 240s` 全部包 ok；legacy `go test . -run TestLegacyMCP` ok；`node --test scripts/node-repl/*.test.mjs` 75 pass / 0 fail；`git diff --check` exit 0。

## 限制与未闭环

- **H-8**：状态卡、回复面板、指示器已与状态/消息 overlay 一起像素验证；但 agent 光标/标注/停止浮层在当前 Electron 参考宿主尚未实现（`internal/overlay` 仍是静态领域，Win32 渲染/helper IPC 未接），无法采样；采集授权/受保护确认对话框在采集未开始或 `pauseCaptureForConfirm` 暂停期间出现，按设计不进入帧，未做像素采样。`overlay_exclusion_unverified`/`overlayExclusion:"unverified"` 因完整规范矩阵尚未全部存在/采样而保守保留。
- **H-6**：workflow 只能静态校验；自托管交互式 runner 缺失，无法真正执行。
- **M-7**：完整 LLM 经桌面快捷方式/开始菜单/任务栏/UWP 打开未运行程序的流程仍受该机 `HideIcons=1`、任务栏自动隐藏、全屏 Edge 与 Start11 影响而无法验证；默认 available + kill switch 与草案 17 默认 opt-in 的差异仍待评审。
- **M-6**：`ctrl+alt+e` 受 Everything 全局热键影响，只能以 `ctrl+alt+k` 作为成功样例。
- **H-2**：硬件 H.264 编码按用户决定暂缓，能力保持 `degraded`/`h264_sw`。

## 受影响文件

- `apps/OpenComputerUseWindows/internal/{rtcore,rtproto,runtimecmd,agentopenai}/**`
- `apps/OpenComputerUseWindows/runtime.ps1`
- `scripts/tests/skydive/{chord-action.mjs,desktop-window.mjs,overlay-exclusion.mjs,fixtures/wpf-fixture.ps1}`
- `.github/workflows/windows-interactive-e2e.yml`（仅校验）
