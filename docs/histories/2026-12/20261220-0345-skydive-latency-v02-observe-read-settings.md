# Skydive 真实模型 TTFT/操作时延观测与只读桌面任务验证

日期：2026-12-20

## 用户请求原文

> 我们在真实情况下测试以下运行情况吧，这次你要记录ttft和操作时延。我会在你准备好之后给你指令，请你让llm操纵我们的skydive尝试执行并返回结果

随后给出的任务：

> 任务指令如下：
> 我在主屏幕打开了windows自带的设置程序，请你帮我找到当前wifi页面所指的wifi的名字，IPv4地址以及IPv4DNS地址

约束：真实设备测试（前序已解除仅静态约束）；任务为只读信息读取，不点击、不输入、不修改设置；不触碰既有无关进程（npm mcp pid 44472）；完成后不关闭用户打开的设置窗口。实际测得的网络名称/地址/DNS 只用于本轮答复，不写入仓库文档或提交。

## 本轮实现

### 1. 后端与 provider 延迟指标

- `apps/OpenComputerUseWindows/internal/agentbackend/metrics.go`（新增）：
  - 定义 `ProviderTiming{HeadersMs, TTFTMs, FirstContentMs, TotalMs, Streamed}`、`ProviderStepMetrics{Step, Kind, TTFTMs, FirstContentMs, HeadersMs, TotalMs, Streamed, InputTokens, OutputTokens}`、`ActionMetrics{Step, Type, Status, Delivery, ErrorCode, SubmitMs, ConsentRequired, ConsentWaitMs, TotalMs}`、`TurnMetrics{TurnDurationMs, Observations, ObservationTotalMs, ObservationMaxMs, ImageRequests, ImageTotalMs, ImageMaxMs, ProviderSteps, Actions, ActionTotalMs, ConsentWaitTotalMs}`。
  - 字段不含提示词、观察正文、动作参数、图片或凭据；仅固定数值/状态/错误码。`SubmitMs` 为适配器 `SubmitAction` 调用（append/finish 至 immediate result 或 `consent.required`），`ConsentWaitMs` 为等待确认结果（含人工确认期间，runtime 无审批瞬间时间戳，不能单独剥离批准后注入时间），`TotalMs` 为从提交前到最终动作结果。
  - `ProviderTurn` 增加可选 `Timing`，`TurnResult` 增加可选 `Metrics`。
- `internal/agentbackend/backend.go`：`activeTurn` 在互斥锁下保存/深拷贝每 turn 指标；`executeTurn` 记录总时长、每次 observe 与 images.pull 次数/总耗时/最大耗时、provider step 的 timing/usage、动作提交/确认等待/总耗时；`emitTurnResult` 附带指标。`backend_test.go` 与新增 `metrics_test.go` 验证 TTFT/动作等待/聚合及无敏感内容。
- `internal/agentopenai/provider.go`：改为真实 SSE 流式请求（`stream:true`、`stream_options.include_usage:true`、`Accept: text/event-stream`），解析 `delta.content`/`delta.reasoning_content`/分片 `delta.tool_calls`/usage/`[DONE]`；以请求开始的单调时间记录 `headersMs`、首个非空 delta 的 `ttftMs`、首个非推理输出（content 或 tool_calls）的 `firstContentMs`、总耗时 `totalMs`、`streamed`。保留非流式 JSON 兼容解析（`streamed=false`），错误脱敏/截断、凭据不回显/不打印请求体。`provider_test.go` 覆盖 SSE 推理+分片工具调用+usage 与 timing 顺序。
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`：结果文件增加 `metrics`，仅打印固定安全 `EVENT provider_step ...`、`EVENT action_latency ...`、`EVENT turn_metrics ...`；不输出提示词、观察、动作参数、密钥、endpoint token。
- `scripts/tests/skydive/real-model.mjs`：增加指标校验并输出 `latency-metrics.json` 与 summary 的 `latency` 块；覆盖 `metricsPresent`、`turnDurationRecorded`、`providerStepMetricsPresent`、`ttftRecorded`、`actionLatencyRecorded`、`consentLatencyRecorded`。

### 2. v0.2 只读观察文本扩展（兼容 v0.1）

- 由于当前 helper Image Tap 未接线、`images.pull` 始终返回 0 帧，而旧 `observe` 对元素仅返回 `nameDigest`（无文本），模型无法读取设置页中的文字值；新增仅 v0.2 生效的加法字段 `text`：
  - `apps/OpenComputerUseWindows/runtime.ps1`：内部元素的 `ConvertTo-RealtimeElement` 增加 `name`/`value`（`value` 仅非密码字段；密码值继续在 `Get-TreeRecord` 阶段 withheld）。
  - `internal/rtproto/version.go`：新增 `MaxObservationTextBytes = 12288`；v0.2 `extensions.observation` 声明 `text:true`、`maxTextBytes:12288`、`passwordValuesWithheld:true`；既有 limitations 不变。
  - `internal/runtimecmd/rt_observe_windows.go`：解析 `name`/`value`；仅当协商 `specVersion==0.2` 时生成紧凑 `text`（每行 `[index] Role name=... value=...`，跳过空项，省略与 name 相同的值，清理控制字符，保留密码不下发）；上限 12KiB，若编码后超出 64KiB 控制帧则按 512 字节递减裁剪并设置 `textTruncated`；若仍放不下则移除 text。v0.1 观察响应不包含 `text` 或元素原始 `name`/`value`。
  - `internal/runtimecmd/rt_session_windows.go`/`rt_server_windows.go`：会话保存协商版本并在 `session.start` 传入。
  - 测试：`internal/rtproto/rtproto_test.go` 校验观察能力字段；`internal/runtimecmd/rt_v2_windows_test.go` 新增 `TestV2ObserveTextAdditiveOnly`，验证 v0.1 无 text/无原始 name，v0.2 text 含元素 name/value 而 wire 元素不泄露原始值。
  - 实测调整前设置页 v0.1 响应约 45,918 字节；扩展后 PowerShell 内部观察 JSON 52,523 字节/178 元素/treeTruncated=true，紧凑文本 147 行/4,035 字符/5,469 UTF-8 字节，仍在 64KiB 控制帧预算内；控制台代码页显示乱码不影响 UTF-8 内容。

## 静态验证（2026-12-20，本轮全部改动后）

- Go（`apps/OpenComputerUseWindows`，Go 1.26.1，`GOTOOLCHAIN=local`）：
  - `gofmt -l internal cmd` → 0 未格式化
  - `go build ./...` → exit 0
  - `go vet ./...` → exit 0
  - `go test ./internal/... -count=1 -timeout 180s` → exit 0（agentbackend、agentopenai、rtproto、rtmedia、runtimeadapters、runtimecmd 等全部通过）
  - `go test . -run TestLegacyMCP -count=1 -timeout 120s` → ok（legacy golden 零回归）
  - PowerShell parser 检查 `runtime.ps1` → 0 errors
- Node / 脚本：
  - `node --check`：Electron `src/main.js`、`scripts/tests/skydive/lib/harness.mjs`、`scripts/tests/skydive/real-model.mjs` → 均 exit 0
  - `node --test scripts/node-repl/*.test.mjs scripts/supply-chain/*.test.mjs` → 73 pass / 0 fail
  - `Test-SupplyChainStatic.ps1` → 87 checks passed / 0 failed
  - `git diff --check` → exit 0（仅 CRLF 提示）

### 流式探针（本阶段前序验证）

通过新 Go provider 对真实 OpenCode Go / `deepseek-v4.1-flash` 端点做最小流式探测成功：`Streamed=true`，`HeadersMs=2010.355`、`TTFTMs=2011.865`、`FirstContentMs=2903.485`、`TotalMs=3093.753`，usage 为 1350 input / 111 output；临时探针目录已删除，密钥未打印/未落盘。

## 真实桌面只读任务执行

- 目标：用户已打开的主屏幕 Windows 设置 WLAN 页面（`SystemSettings`，宿主 `ApplicationFrameHost`，窗口 HWND 133578），仅读取“Wi-Fi 名称/SSID、IPv4 地址、IPv4 DNS 服务器地址”三项；不关闭设置窗口。
- 链路：`runtime serve`（runtime 1.1.7）+ Electron 45.7.0 UI-only（`OCU_ELECTRON_UI_ONLY=1`，原生采集授权对话框由 `dialog-driver.ps1` `+{TAB}{ENTER}` 应答）+ `skydive-agent-host`（controller pipe、initialize 协商 spec 0.2、session/media、真实 `deepseek-v4.1-flash`、window-id 133578）。临时编排脚本位于仓库外，密钥仅通过子进程环境传入，未写入证据或日志。
- 结果：
  - 采集授权对话框 `phase=sent`、driver exit 0；host exit 0；`hostResult.ok=true`、`state=done`、`turnStatus=completed`、`specVersion=0.2`。
  - 模型只调用 `finish` 工具，直接返回包含 SSID、IPv4、两个 IPv4 DNS 服务器（含页面“未加密”标记）的中文答案；四项值与设置页实际显示一致。为保护用户网络信息，实际 SSID/IP/DNS 不写入本仓库文档。
  - 只读任务未提交任何输入动作：`actionsSubmitted=0`、`actions=[]`、`consentsRequested=0`、`actionTotalMs=0`、`consentWaitTotalMs=0`；模型请求 `images.pull` 1 次得到 0 帧（`image_tap_not_wired`/`chunked_resource_not_wired`），依据 v0.2 observation `text`/元素完成。
  - **延迟指标**：`turnDurationMs=5623.899`；观察 `observations=1`、`observationTotalMs=1774.810`、`observationMaxMs=1774.810`；图片拉取 `imageRequests=1`、`imageTotalMs=0.562`、`imageMaxMs=0.562`；provider step 1（`kind=finish`）`headersMs=2383.345`、`ttftMs=2975.554`、`firstContentMs=2975.554`、`totalMs=3848.526`、`streamed=true`、`inputTokens=20391`、`outputTokens=202`。TTFT 从 HTTP 请求开始计到首个非空流式 delta（本任务中首个非空 delta 与首个非推理输出时间一致，均为 2975.554 ms，首个非推理输出即最终文本）；操作时延为只读观察阶段 1774.810 ms（加图片拉取 0.562 ms），无写入/输入动作时延；`actionTotalMs`/`consentWaitTotalMs` 在 JSON 中为零值省略、host EVENT 打印 0.000。
  - 事件时间线（host stdout）：connected 19:39:10.864Z → media_started 19:39:13.538Z（约 2.674 s，含原生采集授权等待）→ submitted 19:39:13.538Z → state=done 19:39:19.163Z；`provider_step` 19:39:19.164Z，`turn_completed` 19:39:19.228Z。
  - 清理：Electron/runtime 正常退出；endpoint 与 protected-targets 均不存在；helper 0、剩余新匹配进程 0、CDP 不再响应；设置进程（SystemSettings pid 19212 / ApplicationFrameHost pid 24496）保持运行且窗口未关闭；既有无关 npm mcp 进程 pid 44472 全程未触碰。
  - 证据目录（仓库外）：`<TEMP>\opencode\skydive-test\real-settings-1\`，含 `real-settings-summary.json`（`passed=true, failedChecks=[]`）、`host-result.json`、`latency-metrics.json`、`consent-dialog-state.json`、host/runtime/Electron 日志等；临时编排脚本在证据与 PASSED 写出后打印日志时出现一次变量作用域错误（不影响 host exit 0、结果与清理），脚本在仓库外未提交。
- 仍未完成 / 限制：
  - helper Image Tap/原始图像与 chunked resource 未接入；`images.pull` 仍为 0 帧，只读文本来自 UIA 观察（密码值 withheld）。`media.configure` 仍仅运行时逻辑配置，未应用到 helper 采集/编码器。
  - `agentopenai` streaming 与延迟指标只验证了 DeepSeek V4.1 Flash/OpenCode Go；取消/抢占/多步纠错、其他 provider 未在真实设备验证。
  - 状态卡片自身 WGC 像素采样、overlay/input OS hooks、真实签名/MSIX 安装与交互式 CI、硬件 H.264 MFT（仍 degraded）仍待后续。
