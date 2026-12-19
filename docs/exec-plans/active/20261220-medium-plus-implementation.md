# Skydive Medium+ 需求实现计划（静态验证）

> 状态：已完成实现、审查修复、真实设备 E2E 与真实模型 E2E（2026-12-20）：8 条并行实现泳道、3 组只读审查及修复、协议 v0.2 协商/媒体配置/图片拉取运行时接口、CLI `runtime capabilities` 与 `internal/runtimeadapters` 适配层均已交付；静态检查通过后，用户解除静态约束，`e2e`/`actions-text`/`protected-negative`(4 模式)/`job-object-kill`/`grant-reuse`/`slow-uia` 与真实 `runtime serve/status/stop` 均通过（首次 timeout 异常提前允许未复现，保留记录）。随后新增真实模型链路 `internal/agentopenai`、Windows named-pipe `ControlTransport`、`cmd/skydive-agent-host`、Electron UI-only 模式与 `real-model.mjs`，以 DeepSeek V4.1 Flash 在真实 runtime/WPF fixture 上完成 observe→受保护确认 allow→click delivered→finish（连续 4 次 PASS；1 次早期 `actions.append` 被拒异常已记录）。helper Image Tap/chunked resource、media.configure 应用到 helper、状态卡片自身像素采样、真实签名/MSIX 安装与交互式 CI 仍待后续。随后补齐真实模型流式 SSE/TTFT 与操作延迟指标，以及 v0.2 只读 `observe.text`，在真实 Windows 设置 WLAN 页面上由 DeepSeek V4.1 Flash 完成只读三项信息查询（见“TTFT / 操作时延与只读桌面读取”）。
>
> 目标：在 `skydive-mvp-2026-12-20` 基线上，按 [需求优先级](../../design-docs/skydive-realtime/14-requirements-priorities.md) 与 [下一阶段需求基线](../../design-docs/skydive-realtime/15-next-phase-requirements-baseline.md) 自主推进 Medium 及以上需求实现。
>
> **验证约束与后续变更**：初始 goal 限定仅静态测试与分析（编译、vet、纯单元测试、`node --check`、Node 纯逻辑测试、文档/脚本检查），不启动真实桌面/helper/Electron/输入自动化。实现与三轮审查修复完成后，用户明确解除静态约束（“可以进行实际测试了。若测试通过可以 commit”），随后在交互式桌面执行完整真实设备 E2E，结果见下文“真实设备 E2E 验证（2026-12-20）”。

## 需求评级核对

需求优先级已在 `14-requirements-priorities.md` 全部给出：Major = M-1～M-5、X-1；High = H-1～H-7；Medium = MD-1～MD-6；Low = L-1～L-5。MR-1=MD-1、MR-2=H-1、MR-3=M-5、MR-4=MD-2 均已有等级，无需补充评级。

## 本轮并行拆分（文件范围互不重叠）

| 泳道 | 需求 | 负责范围 | 输出/静态验证 | 状态 |
| --- | --- | --- | --- | --- |
| A | MR-3 图片缓冲 + MR-2 成本控制核心 | `internal/rtmedia/**` | `scalePercent`/`maxFps`/`bufferMinFps` 校验与线性缩放、限帧与配置失效令牌/降级报告、有界图像缓冲、latest/lastN/since 拉取、但跨 turn 清空与 interrupt 语义、JPEG/PNG 编码与元数据；`go test ./internal/rtmedia`、vet | 已完成（静态）：含 Review-1 10 项修复中的 1-4 项 |
| B | MR-1 最小 Agent 后端核心 | `internal/agentbackend/**` | 模型提供方契约、最小 loop、interrupt/queue 抢占、结构化动作/确认/取消边界、凭据脱敏、状态事件；`go test ./internal/agentbackend`、vet | 已完成（静态）：含 Review-1 5-7 项修复（确认过期定时器、Close 等待、负 Count） |
| C | MD-5 本地状态/恢复/资源 | `internal/localstate/**` | 会话/动作/确认/检查点/资源持久化、校验和原子快照、崩溃恢复语义（不重放、unknown）、损坏隔离、保留策略、配置/诊断脱敏；`go test ./internal/localstate`、vet | 已完成（静态）：含 Review-1 8-10 项修复（PhaseRecovered 限制、密钥脱敏、journal 回滚） |
| D | MR-4 状态卡片 | `clients/electron/**`、`scripts/node-repl/status-card.test.mjs` | 版本化 `StatusSnapshot`、只读无焦点内容保护卡片、main-owned 快照（renderer 仅窄遥测）、捕获前预创建/失败关闭、IPC/preload、测试；Node 纯逻辑测试 | 已完成（静态）：含 Review-2 修复；真实像素排除待设备验证 |
| E | MD-3 覆盖层/标注/光标领域 | `internal/overlay/**` | `OverlayDocument`、事务 ops/revision/幂等、锚点/坐标、cursor 状态机；`go test ./internal/overlay`、vet | 已完成（静态）：含 Review-2 修复（TurnEnded 缓存失效、尾随 JSON、Close 原因） |
| F | MD-4 输入接管/held-input 策略 | `internal/input/**` | `HeldInputRegistry`/lease/TTL/释放顺序/幂等 releaseAll、takeover/stop/resume 状态机、输入分类/double-Esc、热键能力；`go test ./internal/input`、vet | 已完成（静态）：含 Review-2 修复（double-Esc 跨 takeover、release 失败上报） |
| G | H-2/H-4/H-6 真实夹具补齐 | `scripts/tests/skydive/**` | WPF `set_value`/`type_text` 控件与输出、`actions-text.mjs`、受保护目标拒绝/超时/关闭/`consent_stale` 场景、`job-object-kill.mjs`；静态语法检查与真实 E2E | 已完成：Review-3 修复后真实执行 `actions-text`、`protected-negative`(deny/close/stale-target/timeout)、`job-object-kill` 全部 exit 0；pause 检查改用 rVFC/mediaTime；首次 timeout 未复现异常已记录 |
| H | MD-6 打包/供应链与静态 CI | `scripts/supply-chain/**`、`packaging/windows/**`、`.github/workflows/windows-static-supply-chain.yml` | 确定性 SBOM、provenance（dirty/unsigned/平台标记）、MSIX 定义与无 argv 密码签名流程、静态检查、扩展 CI；Node 10/10、PowerShell 87 项、`-ValidateOnly` | 已完成（静态）：含 Review-2 修复（purl/go.mod/签名密码）；未签名、占位资源 |
| 集成 | 能力/协议 v0.2/CLI/适配层/文档 | `internal/runtimecmd/**`、`internal/rtproto/**`、`internal/runtimeadapters/**` | `runtime status` 实例绑定 sidecar；5 条 legacy `tools/call` golden；协议 v0.2 协商 (`experimental[Profile].specVersion=0.2` + 加法 `extensions`)、`media.configure`、`images.pull`（严格参数/冲突拒绝/内存缓冲元数据/诚实限制）、CLI `runtime capabilities`、`AgentRuntimeAdapter`/`LocalStateRecorder` 适配层 | 已完成（静态）：`go test ./internal/runtimecmd -count=1` ok 1.249s；`go test . -run TestLegacyMCP` ok；`go test ./internal/runtimeadapters` ok 0.617s；v0.1 语义不变 |
| 审查 | 并行只读审查与修复 | 3 个 review subagent + 修复 | 审查 1 (`rtmedia`/`agentbackend`/`localstate`) 10 项、审查 2 (`overlay`/`input`/Electron/供应链) 10 项、审查 3 (`runtimecmd` 状态/文档/夹具) 4 项；全部已修复并补静态测试 | 已完成（静态） |
| 真实模型 | MD-1 + 真实模型 E2E | `internal/agentopenai/**`、`internal/runtimeadapters/pipe_transport*`、`internal/runtimeadapters/{runtime_adapter.go,observe_elements_test.go}`、`cmd/skydive-agent-host/**`、`clients/electron/src/main.js`、`scripts/tests/skydive/{real-model.mjs,lib/harness.mjs}` | OpenAI-compatible provider（DeepSeek V4.1 Flash/OpenCode Go）、named-pipe transport（owner-only endpoint/hello/JSON-RPC 严格分帧/通知）、controller host、UI-only Electron、真实模型 E2E 脚本、observe 元素/windowId 映射、空 `images.pull` 数组修复；真实设备与静态测试 | 已完成：`real-model-4/5/6/7` 连续 PASS，真实设备确认/点击/verifyClicks=1/清理通过；`real-model-3` 早期动作被拒未复现异常已记录；详见 §真实模型 E2E |
| 后续 | helper Image Tap 采集、media.configure 应用到 helper、chunked resource 传输、真实模型取消/抢占与多步纠错、状态卡自身像素采样、真实签名/MSIX 安装、交互式 CI | 后续迭代/手动验证 | 真实设备 E2E 已覆盖当前已接线的 baseline/新场景；上述接口仍为逻辑配置/内存缓冲元数据或未接线，不得宣称设备验收通过 | 待排期 |

## 静态验证汇总（2026-12-20）

- Go（`apps/OpenComputerUseWindows`）：`go build ./...`、`go vet ./...`、`gofmt -l internal` 通过；新包 `rtmedia`、`rtproto`、`agentbackend`、`localstate`、`overlay`、`input`、`runtimeadapters` 单元测试通过；`runtimecmd` 全量测试 ok 1.249s；`go test . -run TestLegacyMCP` ok 0.113s；`rtcore`、`helperipc` 通过。
- Node / 脚本：`node --test scripts/node-repl/*.test.mjs` 63/63；`node --test scripts/supply-chain/*.test.mjs` 10/10；`Test-SupplyChainStatic.ps1` 87 项；Electron 源码与测试夹具 `node --check`/PowerShell parser 通过；`git diff --check` 通过。
- 证据文件：`docs/design-docs/skydive-realtime/14-requirements-priorities.md` §5.1/§5.2、`docs/ARCHITECTURE.md`、本计划与 `docs/histories/2026-12/20261220-0500-skydive-review-fixes-v02-runtime-integration.md`。

## 真实设备 E2E 验证（2026-12-20，解除静态约束后）

- 重建当前 runtime（`1.1.7`），交互式 Windows 桌面执行：`e2e.mjs --endurance-ms 12000`（exit 0；`dialogInVideo=false`、`indicatorExcludedFromVideo=true`、点击 `ok/delivered`、12s rVFC 602 帧/50.17fps/maxGap 33.5ms、清理干净）、`actions-text.mjs`（exit 0；`set_value`/`type_text` 均 `ok/delivered` 且 fixture 文本精确）、`protected-negative.mjs` deny/close/stale-target/timeout（全部 exit 0；暂停期间 rVFC frames=0、mediaTimeAdvance=null，恢复后 frames>0；结果码 `safety/consent_denied`/`safety/consent_stale`；无点击副作用）、`job-object-kill.mjs`（exit 0；runtime 单 PID 强杀后 helper 859ms 自行退出、无孤儿）、`grant-reuse.mjs` 与 `slow-uia.mjs`（exit 0）。
- 真实 CLI：`runtime serve` + `runtime status` + `runtime capabilities` + `runtime stop` 验证 `running=true`/`state=running`/`namedPipe=available`/`version=1.1.7`、capabilities 列出 `0.1`/`0.2`、stop 后 endpoint 移除；既有 npm mcp 进程未触碰。
- 测试脚本修复：`protected-negative.mjs` 的暂停判定由 `<video>.currentTime` 改为 rVFC `frames`/`mediaTimeAdvance`（实测暂停期间 currentTime 仍随播放时钟前进约 1.2s 但零新帧）。
- 异常记录：首次 `protected-negative --mode timeout` 在约 21s 对话框提前关闭且点击 `ok/delivered`，未复现；随后两次 timeout 重跑（含相同参数）均按 60s TTL 返回 `safety/consent_stale` 且无点击，保留记录待后续排查。
- 仍待后续：helper Image Tap/chunked resource、media.configure 应用到 helper、OS hooks/overlay/本地状态持久化接线、状态卡自身 WGC 像素采样、真实签名/MSIX 安装、交互式 CI、硬件 H.264 MFT（degraded）。

## 真实模型 E2E（2026-12-20，DeepSeek V4.1 Flash）

- 实现：`internal/agentopenai`（`chat/completions` OpenAI-compatible tools；默认端点 `https://opencode.ai/inference/go/openai/v1`、默认模型 `deepseek-v4.1-flash`；`x-opencode-session` 稳定会话 ID；工具 `perform_action`/`request_images`/`finish`；凭据只在 Authorization 头使用，错误/状态脱敏）。`internal/runtimeadapters` 新增 Windows named-pipe `ControlTransport`（owner-only `endpoint.json`、`hello` 鉴权、64KiB 帧/严格 JSON-RPC、请求超时与清理）；`observe` 适配层新增 `windowId` 与 UIA `elements` 映射，runtime `images.pull` 空缓冲返回 `[]` manifest/chunks。新增 `cmd/skydive-agent-host`（controller 连接、v0.2 `initialize`、session/media、AgentBackend loop、安全 EVENT 输出与结果文件）。Electron main 新增 `OCU_ELECTRON_UI_ONLY=1`（仅 `ui` 管道，保留原生采集授权/受保护确认对话框）；默认双角色不变。`real-model.mjs` 与 harness 支持 UI-only Electron 启动，密钥经 env `OCU_MODEL_API_KEY` 或本地 `opencode-go.key` 传入子进程，不打印/不落盘。
- 真实执行：`node scripts/tests/skydive/real-model.mjs --out <TEMP>\opencode\skydive-test\real-model-7 --host-exe dist\windows\amd64\skydive-agent-host.exe` -> exit 0，`passed=true, failedChecks=[]`。`initialize` 协商 spec 0.2；DeepSeek V4.1 Flash 完成 2 provider steps（inputTokens=5690 / outputTokens=173~247），观察元素后对受保护目标 `verifyButton` 执行 `click`；原生采集授权与受保护确认对话框均由 `dialog-driver.ps1` 以 `+{TAB}{ENTER}` 回答（state phase=sent）；action `ok/delivered`，fixture `verifyClicks=1`、`lastEvent=verify_click`、title=`OCU Skydive Real Model Fixture Clicked`、`fixture-clicked.txt` 写入 `clicked ...`；模型 `finish` 给出确认回答。清理：Electron/fixture/runtime 全退出、endpoint 与 protected config 移除、无 helper/新进程、CDP 不再响应、无关 npm mcp pid 44472 未触碰。
- 重复运行：`real-model-4/5/6/7` 连续 4 次 PASS（调试模式捕获的 3 次 action 均为 `type=click target{kind=element,snapshotId=snap_1,elementIndex=5} params{button=left,clickCount=1,method=auto}`）；`real-model-3` 曾出现模型动作在 `actions.append` 被 runtime 拒绝，host 报 `agent/action_delivery_unknown`，未弹出确认/未点击且清理干净，随后 4 次未复现，保留为待查异常。模型两次自动 `images.pull` 均因 helper Image Tap 未接线得到 0 帧（`image_tap_not_wired`/`chunked_resource_not_wired`），模型依据 UIA 元素完成，不宣称图片外发。
- 修复的脚本/宿主问题：`real-model.mjs` 变量作用域与 runtime.session phase 检查（实际 `streaming`；`runtime.state.sessionId/phase` 由 host 安全映射）、`runtime.state` 返回字段映射；debug 输出仅临时用于定位并已在最终构建移除。
- 静态验证（本轮改动后）：`go build ./...`、`go vet ./...`、`gofmt -l internal cmd` 通过；`go test ./internal/... -count=1` 全通过（新增 `agentopenai`、pipe transport、observe elements、空 `images.pull` 断言）；legacy `TestLegacyMCP` ok；`node --check`（Electron main、harness、real-model）通过；Node 73/73、supply-chain 静态检查 87 项通过；`git diff --check` 通过。
- 仍未完成：helper Image Tap/真实图片底层像素与 chunked resource 传输、media.configure 实际应用到 helper、真实模型取消/抢占/多步纠错/其他 provider、状态卡片自身 WGC 像素采样、真实签名/MSIX 安装与交互式 CI。

## TTFT / 操作时延与只读桌面读取（2026-12-20）

- 延迟指标：`internal/agentbackend/metrics.go`（`ProviderTiming`/`ProviderStepMetrics`/`ActionMetrics`/`TurnMetrics`）、`backend.go` 埋点与 `metrics_test.go`；`agentopenai` 真实 SSE `stream:true` + `stream_options.include_usage:true` 解析推理/内容/分片 tool_calls/usage 与 headers/TTFT/firstContent/total；host 输出安全 EVENT 并写入结果 `metrics`；`real-model.mjs` 校验并产出 `latency-metrics.json`。指标不含提示词、观察正文、动作参数、图片或凭据。
- v0.2 只读观察文本：`runtime.ps1` 元素增加 `name`/`value`（密码值 withheld）；`rtproto` `MaxObservationTextBytes=12288` 与 `extensions.observation`；`runtimecmd` 仅对 v0.2 `observe` 生成紧凑 `text`（12KiB 上限、超 64KiB 帧裁剪并标 `textTruncated`）；v0.1 无 `text`/原始 name/value，新增 `TestV2ObserveTextAdditiveOnly`。
- 真实只读任务：设置 WLAN 页面窗口（window-id 绑定）经 runtime 1.1.7 + Electron 45.7.0 UI-only + `skydive-agent-host` + `deepseek-v4.1-flash`（OpenCode Go，spec 0.2）；原生采集授权对话框 `phase=sent`；host exit 0、`ok=true`、state done、turn completed；仅 `finish` 返回页面 Wi-Fi 名称、IPv4 地址、IPv4 DNS 地址（实际值不写入仓库）；`actionsSubmitted=0`、`consentsRequested=0`、`images.pull` 1 次 0 帧（`image_tap_not_wired`/`chunked_resource_not_wired`），使用 v0.2 observation text 完成。
- 延迟（仅只读，无动作）：`turnDurationMs=5623.899`；observation `observationTotalMs=1774.810`（1 次）；images `imageTotalMs=0.562`（1 次）；provider step 1（finish、streamed）：`headersMs=2383.345`、`ttftMs=2975.554`、`firstContentMs=2975.554`、`totalMs=3848.526`，tokens 20391/202；`actionTotalMs=0`、`consentWaitTotalMs=0`。TTFT 为请求开始到首个非空流式 delta；媒体采集授权等待约 2.67s 单列（host connected→media_started）。
- 清理/证据：Electron/runtime 退出、endpoint/protected-targets 不存在、无 helper 或新增进程、CDP 不响应；设置进程/窗口保留、既有无关 npm mcp pid 44472 未动；证据在仓库外 `<TEMP>\opencode\skydive-test\real-settings-1\`（`real-settings-summary.json` `passed=true, failedChecks=[]`、`latency-metrics.json` 等）。
- 静态验证（本轮）：`gofmt -l internal cmd` 0；`go build ./...`/`go vet ./...` exit 0；`go test ./internal/... -count=1` 全通过；legacy `TestLegacyMCP` ok；`runtime.ps1` 语法 0 errors；Electron main/harness/real-model `node --check` 通过；Node 73/73；supply-chain 静态 87 项通过；`git diff --check` exit 0。详见 `docs/histories/2026-12/20261220-0345-skydive-latency-v02-observe-read-settings.md`。
- 仍未完成：helper Image Tap/chunked resource 与原始帧、`media.configure` 应用到 helper、真实模型取消/抢占/多步纠错/其他 provider、状态卡片自身 WGC 像素采样、OS hooks/overlay、真实签名/MSIX 安装与 CI 交互式 E2E。只读任务未覆盖动作确认/点击延迟（前序真实模型 WPF 点击 E2E 已覆盖动作路径）。
## 浏览器搜索真实模型 E2E 与 v0.2 紧凑观察（2026-12-20 实测）

- 改动：`runtime.ps1` 透传 `actions`；`rtproto` v0.2 `observation.compactElements/compactElementActions`；`runtimeadapters` observe 参数 `maxElements/textLimit` 与 actions 校验；host `--max-elements`；`runtimecmd` 修复 fit 检查并为大页面返回紧凑元素/补充无名可操作控件文本；`agentopenai` 上下文和规则指导 `set_value`/`Invoke` 搜索按钮。
- 过程：默认 200 元素观察不到网页搜索框；maxElements=1000 触发帧超限 bug（`encodeRTResultResponse` fallback 误判），改 `encodeWireResponse` 判定；纯 `type_text` 在浏览器内容区失败触发 delivery unknown，改用 actions 可见 + `set_value` 后成功。
- 最终真机运行 `<TEMP>\opencode\skydive-test\real-browser-20261220-040209`（DeepSeek V4.1 Flash/OpenCode Go，v0.2，windowId 3869244）：`passed=true`，模型 5 provider steps，`set_value`（5381.509ms）、`click` 搜索提交（4488.550ms）、`wait`（2000.836ms）、`click` 详情（4070.988ms）均完成，搜索“堂吉诃德有声书”并进入“有声书：堂吉诃德 杨绛译本_哔哩哔哩_bilibili”；computer-use MCP 只读确认标题与地址 URL（bvid BV1bEcHePEgt）一致；Edge 保持打开，清理通过，pid 44472 未动（未触碰）；证据目录不提交。
- 指标：TTFT 3903.055/2480.509/2227.332/3856.906/2260.441 ms（各步 totalMs 5616.703/4811.013/5688.751/5356.229/5983.005 ms）；turn 63500.936ms；observations 5 次总 20101.054ms（max 5352.209ms）；images.pull 5 次总 2.299ms、0 帧（image_tap_not_wired/chunked_resource_not_wired）；action 总 15941.883ms；consent wait 0。
- 静态验证：`gofmt -l internal cmd` 0；`go build ./...`/`go vet ./...` 0；`go test ./internal/... -count=1` 全通过；`go test . -run TestLegacyMCP` ok；Node 73/73；supply static 87；`node --check`/全部 `.ps1` parser/`git diff --check` 通过。限制：Image Tap/chunked resource、media.configure helper 应用等仍未完成；v0.1 协议/观察行为保持不变。
- 后续跟进：用户反馈本轮时延比预期大得多，建议下一条指令尝试关闭 reasoning（仅文档记录，未实现/未验证）。

## 关闭 reasoning 实验与低 TTFT 模型推荐搜索（2026-12-20 实测）

- 改动：`agentopenai` 新增 `ReasoningEffort`（`""`/`none`/`low`/`high`/`max` 校验，请求 `reasoning_effort,omitempty`，默认省略）与 `provider_reasoning_test.go`；host 新增 `--reasoning-effort` 与结果 `reasoningEffort,omitempty`；`runtimeadapters` 新增 `rejectedAppendResult`，仅对 `actions.append` 的 `protocol/invalid_params`/`Invalid Action line` 返回 failed/not_started（脱敏 field/reason、移除映射、不标 uncertain），`actions_events_test.go` 覆盖；其余错误保持 uncertain。
- 真实运行 `<TEMP>\opencode\skydive-test\real-browser-20261220-041905`（DeepSeek V4.1 Flash/OpenCode Go，v0.2，windowId 3869244，`--reasoning-effort none`）：`passed=true, failedChecks=[]`，host `reasoningEffort:"none"`、`ok=true`、`state=done`；5 provider steps，TTFT 4793.069/1823.522/2362.643/3137.551/2993.116 ms，headersMs 4721.671/1788.884/2333.910/3077.706/2970.736 ms，firstContent 等于 TTFT，totalMs 5572.757/2128.515/3157.955/3455.381/6316.298 ms，tokens 190896/608；turn 47672.123 ms；observations 5 次 15529.321 ms；images.pull 5 次 2.767 ms/0 帧；actions 总 11508.616 ms（2 click + 2 wait）；consent wait 0。
- 对比与边界：与 040209 默认 reasoning run（firstContent 较 TTFT 晚 0.47–3.15s、输出 1214、turn 63500.936 ms）为不同任务，仅记录单次实验观察，不宣称提速；`none` run 的 TTFT 仍 1.8–4.8s，主要由 HTTP 首包/网络主导（headers 与 TTFT 相差 50–70 ms）；`reasoning_effort:none` 未在模型目录公告，属实验性已验证行为。
- 搜索结果（如实）：Bing `低TTFT模型推荐` 结果页未给出具体低 TTFT 模型推荐；仅见未验证第三方 APInex 摘要与 CSDN/知乎优化文章摘要。computer-use MCP 只读复核 Edge 标题“低TTFT模型推荐 - 搜索 - Microsoft Edge”与地址栏 `https://cn.bing.com/search?q=低TTFT模型推荐` 一致，Edge 保持打开。
- 过程/清理：`041354`/`041622` 的 `scroll` 曾被 `actions.append` 以 invalid action line 拒绝；`041840` 的 `media/denied` 经用户确认为误按空格的环境干扰，非程序缺陷；修复后 `041905` 通过。清理：electron/runtime 退出、endpoint/protected-targets 不存在、helper 0、新增匹配进程 0、CDP 关闭、无关 pid 44472 未动；证据不提交。
- 静态验证：`gofmt -l internal cmd` 0；`go build ./...`/`go vet ./...` exit 0；`go test ./internal/... -count=1` 全通过；legacy `TestLegacyMCP` ok；Node 73/73；supply-chain 静态 87 项通过；`git diff --check` exit 0。本轮仅文档与静态检查，未重跑真实桌面 E2E。详见 `docs/histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md`。
- 限制：Image Tap/chunked resource 未接入（images.pull 0 帧）；`media.configure` 仍未应用到 helper capture；未找到可复核低 TTFT 模型推荐；`none` 仅单端点验证；v0.1 与默认 reasoning 行为不变。

## 批量键盘/鼠标动作需求（2026-12-20 文档草案，未实现，待设计）

- 需求文档：`docs/design-docs/skydive-realtime/16-batched-input-requirements.md`，允许单 provider step/单工具调用提交有序动作批次（现有 `click`/`type_text`/`press_key`/`set_value`/`scroll`/`wait`），保留单动作兼容；含提案上限（`maxBatchSteps` 默认 8/硬上限 16、`maxBatchTextBytes` 16 KiB、`maxBatchWaitMs` 60 s、`maxBatchTimeoutMs` 120 s，待评审）、严格逐步校验、顺序执行、逐步安全/受保护目标确认不得绕过、首错即停且剩余 `not_started`、unknown 不重放、无回滚、逐步结果与指标（TTFT 定义不变）、additive 能力协商（v0.1/旧路径不变）与验收标准。
- 用户疑问“每轮只有两三个操作就结束”的分析：非后端设置；`agentbackend.DefaultMaxSteps=12`、host `--max-steps` 默认 10、循环仅在 `steps >= MaxSteps` 报 `CodeMaxSteps`；`DefaultMaxRepeatedActions=4` 只约束连续重复相同动作；`perform_action` 单步单动作提示、临时浏览器 runner 指令与模型决策（含 `reasoning none`）导致提前 `finish`。
- 本轮仅新增/更新需求文档与索引引用，不修改源码/测试，不实现批量动作。
- 2026-12-20 追加 **M-6 组合键支持 — Major（架构变更）**（用户明确要求“必须添加组合键支持”）：`16` §2.6 规定 `ctrl`/`shift`/`alt`/`win` 组合键（如 `ctrl+alt+e`）独立与批量内使用、规范化语法、硬件级注入（`SendInput`/等效）、目标/前台/UIPI 校验、风险分类/确认不得绕过、修饰键逆序释放与 held-input 集成、逐步骤结果/指标、additive 能力协商（`unavailable` 诚实上报）及真实设备验收；理由为实时 `press_key auto` 仅 posted `WM_KEYDOWN/WM_KEYUP` 无法携带修饰键、实时拒绝 `method:"global"`（`safety/global_input_disabled`，`globalInput=unavailable`），需改变实时输入/安全架构，故为 Major 不是 High。`14` 优先级表新增 M-6 行与 §5.9；`15`/README 同步索引。当前实现仍不支持，能力保持 `unavailable`；本轮仅文档，不改源码/测试。
- 2026-12-20 追加 **M-7 桌面鼠标开窗 — Major（架构变更）**（用户要求）：需求 [`docs/design-docs/skydive-realtime/17-desktop-mouse-window-opening-requirements.md`](../../design-docs/skydive-realtime/17-desktop-mouse-window-opening-requirements.md)；LLM 通过真实鼠标 UI（桌面快捷方式/任务栏/开始菜单/应用菜单）打开未运行程序/窗口，不提供 `launch_app`/shell；因当前实时只观察固定 `--window-id` 窗口、仅窗口内动作、`method:"global"`/全局指针禁用且无桌面观察/自由鼠标/窗口重绑，需桌面观察、系统级指针控制、新窗口发现/重绑、确认/UIPI/前台命中/接管清理与独立能力协商，故为 Major 不是 High。`14` 新增 M-7 行与 §5.10，`15`/README 同步索引；当前未实现、能力 `unavailable`，本轮仅文档，不改源码/测试。
- 2026-12-20 追加 **H-8 显示器捕捉（忽略本程序自带 overlay）— High**（用户要求）：需求 [`docs/design-docs/skydive-realtime/18-display-capture-requirements.md`](../../docs/design-docs/skydive-realtime/18-display-capture-requirements.md)；首期主显示器帧作为模型视觉上下文，复用现有 helper WGC 主屏采集与 `images.pull`/观察路径（不要求 WebRTC/`<video>`）；Skydive 自有 overlay（指示器、状态卡、agent 光标/标注/停止浮层、连接/toast、自有授权/确认对话框）通过 `SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE)`/Electron `setContentProtection(true)` 等效机制排除并经真实 WGC 像素验证，失败 fail-closed，底层应用内容保持可见；additive 能力协商与帧元数据（`frameId`/`ptsUs`/monitor bounds/DPI/`geometryRevision`/尺寸/格式/字节）、有界 `scalePercent`/`maxFps`/缓冲、坐标映射、采集授权/受保护目标/无落盘/能力诚实与验收。因复用既有 WGC 采集与 overlay 排除机制、架构不变定为 High（非 Major）；多显示器/窗口/桌面范围扩展仍为 L-2。`14` 新增 H-8 行与 §5.11，`15`/README 同步索引；当前 `images.pull` 0 帧、native helper Image Tap/chunked resource 未接线、状态卡自身 WGC 像素采样未测，能力保持 `unavailable`/`degraded`，本轮仅文档，不改源码/测试。
- 2026-12-20 设计北极星强调（文档）：用户明确项目基本目标是让 LLM 像真人一样键盘输入、移动/使用鼠标操纵电脑；当前窗口/元素解析 + UIA 观察应保留优化，但只是达成该目标的**加速器与子集**，不是产品边界。已同步至 `docs/design-docs/skydive-realtime-computer-use.md`、skydive `README.md`/`11`/`14`/`15`/`16`/`17`/`18`、`docs/ARCHITECTURE.md` 与本计划：M-6 组合键、M-7 桌面鼠标开窗、H-8 显示器捕捉与批量动作均被框定为真人式键鼠操作目标的步骤；安全/确认/UIPI/接管/能力诚实与当前未实现状态不变（实时构建仍仅支持单窗口元素/UIA 与受限窗口内动作，M-6/M-7/H-8 未实现），窗口策略不废弃；后续验收/评估包含真实真人式键鼠任务流。本轮仅文档，不改源码/测试。

## 原则

- 不修改冻结的 `12-mvp.md` / `13-protocol-v0.1.md`；v0.2 为新协商扩展，v0.1 初始化响应/能力/方法拒绝行为保持原样。
- 旧 `mcp`/`call`/`snapshot`/`doctor`/REPL 行为零回归；不修改 legacy 输出。
- 不写机器绝对路径到仓库；不提交敏感数据；不提交 dist 产物。
- 每个泳道只跑与自身范围相关的静态测试，不运行真实桌面 E2E suite，不启动 Electron/helper/UI。
