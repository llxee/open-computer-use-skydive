# Skydive High+/Major 纵向切片实现与真实验证

日期：2026-12-20

## 背景

用户要求继续推进此前以需求文档记录的 High+/Major 能力（M-6 组合键、M-7 桌面鼠标开窗、H-1 成本控制、H-5 诊断、H-8 显示器捕捉/Image Tap、H-9 状态 overlay、H-10 overlay 沟通），并保持既有安全/确认/UIPI/用户接管/能力诚实与 v0.1/旧路径零回归。本轮由 orchestrator 完成实现与真实验证；本记录负责文档归档与提交（源码/测试未在文档步骤改动）。

## 实现切片

- **M-6 组合键**：`internal/rtcore` 严格 chord 解析/校验（`ctrl`/`shift`/`alt`/`win` 归一化、单基础键、重复/非法拒绝）；`runtime.ps1` 新增专用 `Send-KeyChord`（`SendInput` 硬件级注入，注入前/每键前做前台/可见/响应/UIPI/完整性等检查，`finally` 逆序释放修饰键，修复 `MapVirtualKey` 扫描码；不开放通用 `method:"global"`）；`runtimecmd` 增加 chord 风险分类/确认策略与能力 `actions.keyboard.chords`；新增 `rt_chords_windows_test.go` 等测试。旧单键 `press_key auto` 行为与实时 `method:"global"` 拒绝（`safety/global_input_disabled`）保持不变。
- **M-7 桌面鼠标/开窗**：runtime observe v0.2 增加 `scope:"window"|"desktop"|"auto"` additive 桌面快照（虚拟屏、顶层窗口、任务栏/开始菜单/桌面 shell、桌面图标 listview、元素、64KiB 裁剪）；动作新增 `desktopPoint`/`desktopElement` 目标，经专用 PowerShell 桌面预检 + `SendInput` 鼠标点击（命中/前台/完整性/UIPI/安全桌面拒绝、受保护目标原生确认、有界窗口发现与重绑 `waitForWindowMs`）；provider schema/提示更新；能力新增 `desktop` 对象与 `observe.scopes`；kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0`（默认 available，与需求草案 17 的默认关闭表述不同，记为待评审决策）。新增 `rt_desktop_windows.go`/测试、`observe_desktop_test.go`、`desktop_test.go` 等。**未实现/未验证**：完整 LLM 经开始菜单/任务栏/UWP 开窗、桌面 hover/drag。
- **H-1 成本控制**：native helper `convert`/`media_session` 支持 `scalePercent`/`maxFps`/`bufferMinFps` 实际缩放/限帧与实时 `capture.configure`/反馈（measured FPS/skipped counters）；Go `helperipc` 增加 options 校验与 `CaptureConfigure`；runtime v0.2 `media.start`/`media.configure` 下发 helper（缩放变化时重启采集），`requested`/`effective`/`actual` 如实上报与 degraded。synthetic tests 增至 **142 checks passed**。v0.1 无选项行为不变。
- **H-5 诊断**：新增 `runtime diagnostics [--json]` CLI，输出确定性脱敏 schema `ocu.runtime.diagnostics.v1`（version/build/protocol/platform/runtime/status/capabilities/limitations/flags/warnings/recentErrors；不含密钥/token/路径/prompt/图片/日志原文）；真实 CLI（未运行状态）输出合法、`runtime.running=false`；live helper handshake/recent-error ring 不可用时给出原因。新增 `diagnostics.go`/平台实现/测试。
- **M-5/IMG + H-8 显示器捕捉/Image Tap**：native helper 新增 WIC JPEG `image_tap`（从 WGC 主屏 BGRA 按 scale/maxFps/bufferMinFps/quality/maxBytes 有界输出最新帧与计数），经独立 `FrameTypeImage (3)` media 管道帧 + Go `helperipc` wire 解码/`onImage` 上送；`rtproto` 增 `media.images.tap` 能力、`transport: direct_base64_frames`、`chunkedResourceSupported: false`；runtime `ImageBuffer`/limiter 摄取与暂停/清空，`images.pull` 在 64KiB 内以有界 base64 直传帧（必要时确定性重编码/缩放并标 `image_reencoded_for_control_budget`）；诚实 limitations 保留 `chunked_resource_not_wired`、`overlay_exclusion_unverified`，移除过期 `image_tap_not_wired`/`media_configure_not_applied_to_helper`。新增 image tap/media config 测试与 native image worker。
- **H-9 状态 overlay / H-10 overlay 沟通**：`agentbackend` 新增细分阶段事件 `waiting_ft`/`thinking`/`designing_action` 与可选 sanitized/capped thinking summary（仅来自真实 `reasoning_content`），`ProviderRequest.OnPhase`；`agentopenai` SSE 阶段回调；状态 schema v2 additive llm 字段；runtime v0.2 RPC `overlay.status`；Electron 新增非焦点/点击穿透/内容保护 `llm-status-overlay`，显示精确标签“等待FT”“思考中”“设计动作中”。H-10 新增 provider 工具 `show_overlay`（消息+简单图形严格 schema/上限）、runtime `overlay.show`/`ui.overlayReply` RPC、Electron `llm-message-overlay` + `llm-message-reply` 显式安全回复面板（快捷回复 ack/ignore/stop/clarify + 文本），host 将回复路由到 backend `SubmitInput`/`Cancel`；自有 overlay 均设内容保护并 fail-closed；`rtproto` 增 overlay 能力（`statusPhases`/`message`/`graphics`/`userReply`/max limits）。新增 `phase.go`/`overlay.go`（agentbackend/provider/runtimeadapters/runtimecmd）与 Electron overlay 模块、Node `llm-status-overlay.test.mjs`/`llm-message-overlay.test.mjs`。
- **rtproto 清理**：移除过期 `media_configure_not_applied_to_helper`，新增 overlay 能力；测试向量更新。通用 `globalInput` 仍为 `unavailable`（`global_input_disabled`），v0.1 行为保持不变。
- **测试 harness/fixture**：`scripts/tests/skydive/real-model.mjs` 的 `runtimeEnv` 增加 `OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK=1`；`scripts/tests/skydive/fixtures/wpf-fixture.ps1` 增加 `ChordOutFile`/`ChordSpec`/`HoldForeground` 参数与 `PreviewKeyDown` chord 跟踪（忽略修饰键、SystemKey 归一、焦点/激活定时器），state 增 `lastChord`/`chordCount`。

## 真实验证（证据位于仓库外 `<TEMP>\opencode\skydive-test\`，不提交；API key 未打印/写入）

- **M-6 组合键**：runtime `press_key` chord action 返回 delivered；直接 PowerShell fixture 验证 `Ctrl+A`、`Ctrl+Shift+E` delivered（`MapVirtualKey` 扫描码修复后）。`Ctrl+Alt+E` 未被 WPF `PreviewKeyDown` fixture 观察到（可能 AltGr/系统键语义），API 层支持但受全局热键限制；后台进程中前台自动化不稳定，已记录为环境/自动化限制。
- **M-7 桌面观察/点击 probe**：desktop observe 返回 `scope: desktop`、virtualScreen 5120x1600、26 个窗口/79 个元素、fixture 前台；`desktopPoint` click 返回 delivered ok，windowDiscovery `no_window`（`waitForWindowMs=0`）。
- **H-1 媒体配置 probe**：`media.configure {scalePercent:50,maxFps:5,bufferMinFps:2}` 返回 `appliedToCapture=true`、actual width=1280 height=800 maxFps=5、limitations `[]`；随后 `media.state` 显示 requested/actual 1280x800 fps5。**已知跟进**：`media.state.measuredFps` 仍为 0（缓存的启动结果），实时 live FPS 上报后续完善。
- **H-5 诊断 CLI**：`runtime diagnostics --json`（runtime 未运行）输出合法脱敏 JSON，`runtime.running=false`；live helper handshake 与 recent-error ring 的运行中路径因未启动 runtime 只验证不可用原因输出。
- **H-8 图像拉取/受保护目标真实验证**：`real-model-image-20261220-054421` passed（`imagesRequested=2`、`imagesReceived=2`，受保护目标点击 delivered，protected confirm 等待 4017ms，turn 18.97s）；media-probe latest 帧为 JPEG 1280x800 quality10 byteSize 45550（含 `pushedFrames` 等 stats）。**仍未验证**：自有 overlay 在 helper WGC image tap 帧中的真实像素排除（limitation `overlay_exclusion_unverified`）、完整 chunked resource 传输。Electron 侧使用 `setContentProtection`。
- **H-9/H-10 overlay 真实验证**：`real-overlay-20261220-054924` `PASSED=true`——CDP 捕获状态 overlay 文本切换 `思考中→请求图片→等待FT→设计动作中`，消息 overlay 显示 `H-10 overlay OK` 与 target/box 标签，回复面板控件存在；host `ok`/`done`、2 provider steps、`imagesReceived=1`、turn 15.66s。**未验证**：真实用户点击回复的端到端链路；元素锚点目前使用中心点 fallback（2026-12-20 后续更正：runtime 已解析 element frame；仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点）；另一次无关 chord 测试中模型生成了畸形 `show_overlay` 参数触发 `provider_error`，记为健壮性测试缺口。
- **真实模型 `type_text` 检查**：真实 WPF `type_text` 功能通过（`editText=OCU TYPE_ACTION_OK` 精确匹配、verify click delivered、fixture `verifyClicks=1`、标题变化）；临时 runner 的通用检查因禁用 protected config 返回非零（`consentsRequested`/`actionLatencyRecorded` 未满足），记为测试脚本配置差异而非动作失败。

## 静态验证（最终代码后）

- `gofmt -l internal cmd` 0；`go build ./...` exit 0；`go vet ./...` exit 0；`go test ./internal/... -count=1 -timeout 240s` 全部包 ok；`go test . -run TestLegacyMCP -count=1` ok。
- `runtime.ps1` 与全部 test-kit `.ps1` PowerShell parser 0 errors；`node --test scripts/node-repl/*.test.mjs scripts/supply-chain/*.test.mjs` **85 pass / 0 fail**（含新 `llm-status-overlay`/`llm-message-overlay` 测试）；`Test-SupplyChainStatic.ps1` **87 checks passed**；native `ocu-native-helper-tests.exe` **142 checks passed**；`git diff --check` exit 0（仅 CRLF 提示）。

## 限制与后续跟进

- **M-7 默认策略**：桌面鼠标当前默认 available，仅以 `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` 关闭；需求草案 17 原提案为默认关闭/显式 opt-in，此差异需评审确认并收敛文档/实现。完整 LLM 开始菜单/任务栏/UWP 开窗流程、desktop hover/drag 未实现/未验证；键盘 chord 的前台自动化在后台进程中不稳定，`Ctrl+Alt+E` 受 AltGr/全局热键语义影响未被 WPF PreviewKeyDown 观察到。
- **H-1**：`media.state.measuredFps` 实时上报仍为缓存值 0，待后续接通；v0.1 无选项行为不变。
- **H-8**：chunked resource 传输未接线（`chunked_resource_not_wired`）；自有 overlay 在真实 WGC image tap 帧中的像素排除仍未验证（`overlay_exclusion_unverified`），仅依赖 Electron `setContentProtection`/显示亲和性，多显示器/窗口/桌面范围扩展仍为 L-2；Image Tap 为有界直传 base64（64KiB 预算内重编码/缩放回退）。
- **H-9/H-10**：真实用户点击回复的端到端链路未测试；overlay 图形元素锚点使用中心点 fallback（2026-12-20 后续更正：runtime 已解析 element frame；仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点）；模型畸形 `show_overlay` 参数目前走 `provider_error`，建议补健壮性恢复/提示测试；思考摘要仅真实 `reasoning_content`，禁用/不支持时不伪造；自有 overlay 像素排除未实测。
- **既有未闭环**：硬件 H.264 MFT 仍 degraded；H-6 交互式 CI 仍未建立；Windows 实时构建仍以单窗口元素/UIA 为主路径（M-6/M-7/M-5/H-8/H-9/H-10 为 additive 扩展，窗口策略未废弃，设计北极星为真人式键鼠操作）。
- 文档同步：`14-requirements-priorities.md`（M-6/M-7/H-1/H-5/H-8/H-9/H-10 状态、§5.14 摘要、§6 链接）、`15-next-phase-requirements-baseline.md`、`docs/ARCHITECTURE.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`docs/design-docs/skydive-realtime/README.md`、`16`–`20` 需求文档状态说明、`scripts/tests/skydive/README.md`、`clients/electron/README.md`。

## 2026-12-20 追加：H-1 实时媒体遥测刷新与 H-6 交互式 E2E workflow 骨架

> 以下内容覆盖上文对应旧限制（H-1 `measuredFps` 缓存 0、H-6 交互式 CI 未建立）；原记录作为历史保留。

- **H-1 实时媒体 telemetry**：`internal/helperipc` 新增 `Helper.MediaStatus(ctx)`（只读查询 `media.feedback`，不修改 bitrate/fps/requestKeyframe；非 Windows 返回 unsupported），runtime `handleMediaState` 在 `media == "streaming"` 时以 500ms context timeout 查询 helper `MediaStatus` 并刷新缓存 `s.actual`/`droppedFrames`（仅在 session 未结束、仍 streaming 且 helper 未变时写入）。真实 probe `media-probe-1797720037962`：`media.state` 在 streaming 时报告实时 `measuredFps=7`、`imageTapEncoded=7`、`imageTapDropped=29`（此前为缓存 0）。后续 `media.configure(scalePercent=50,maxFps=5,bufferMinFps=2)` 返回 `appliedToCapture=true`、actual 1280x800/maxFps=5，`images.pull` 返回 JPEG 1280x800（39,470 字节，quality15 重编码），limitations 为 `chunked_resource_not_wired`/`overlay_exclusion_unverified`/`image_reencoded_for_control_budget`；该 post-configure 快照的 `media.state.measuredFps` 恰为 0——仅记录 streaming 实时刷新证据，**不宣称 configure 后 FPS 非零**。验证：`go test ./internal/helperipc ./internal/runtimecmd` 与 `go build ./...` 通过。
- **H-6 交互式 E2E workflow 骨架**：新增 `.github/workflows/windows-interactive-e2e.yml`，仅 `workflow_dispatch` 手动触发，runs-on `[self-hosted, windows, interactive-desktop]`，`timeout-minutes: 75`；构建 native helper、runtime 与 `skydive-agent-host`、Electron `npm ci`，依次运行 `e2e.mjs`（12s endurance）、`actions-text.mjs`、`protected-negative.mjs` 4 模式（deny/close/stale-target/timeout）与 `real-model.mjs`（从 `secrets.OCU_MODEL_API_KEY` 注入 env 且为空即失败），`if: always()` 上传证据 artifact（保留 7 天）。workflow 已做静态检查（LF、无 tab），**尚未在 GitHub/自托管 runner 上执行**，本地也未运行交互式 CI；实际 CI 运行仍待具备解锁交互桌面、VS/SDK 工具链与 secret 的专用 runner。
- **M-7 桌面 probe 标识**：`desktop-probe-1797719598160` 记录 observe `scope=desktop`、virtualScreen 5120x1600、26 个窗口/79 个元素、fixture 前台；`desktopPoint` click delivered ok，windowDiscovery `no_window_observed`（`waitForWindowMs=0`）。完整 LLM 开始菜单/任务栏/UWP 开窗与 hover/drag 仍未实现/未验证；桌面鼠标默认 available + kill switch 的策略差异仍待评审。
- **M-6 组合键证据细节**：真实模型 host run 中 `press_key` chord action 返回 delivered；`MapVirtualKey` 扫描码修复后直接 PowerShell 组合键 fixture 记录 `Ctrl+A` 与 `Ctrl+Shift+E` delivered；`Ctrl+Alt+E` 仍未被 WPF `PreviewKeyDown` fixture 观察到（AltGr/系统键语义，API 支持但受全局热键限制）。后台进程下前台自动化不稳定；批量内组合键未做真实端到端验证。
- **本次提交范围**：orchestrator 的 3 个 Go 文件（`helperipc/client_windows.go`、`helperipc/client_other.go`、`runtimecmd/rt_media_windows.go`）与 `.github/workflows/windows-interactive-e2e.yml`，加文档/历史与 test-kit README 同步；文档步骤未修改任何 source/test/workflow。
