# Skydive 浏览器搜索真实模型 E2E 与 v0.2 紧凑观察

日期：2026-12-20

## 用户请求

> ok，我的下一条指令为：
> 请你在我当前浏览器网页的搜索栏里搜索“堂吉诃德有声书”并点击进入详细页

用户随后要求先让 Skydive 的 LLM agent 自行检查/操作页面，再用 computer-use MCP 查看成功与否，并继续记录 TTFT 与操作时延。

## 实现

- **v0.2 动作能力可见化**：`apps/OpenComputerUseWindows/runtime.ps1` 的 `ConvertTo-RealtimeElement` 透传 `actions`（`Get-TreeRecord` 产生的 UIA pattern 列表：Invoke/Toggle/Select/ScrollIntoView/Scroll/SetValue/Expand/Collapse）。v0.1 协议响应形状不变。
- **v0.2 紧凑观察**：`internal/runtimecmd/rt_observe_windows.go`
  - `attachV02ObservationText` 改用 `encodeWireResponse` 检查实际 64KiB 控制帧 fit（此前的 `encodeRTResultResponse` 会把超限转换成 fallback error envelope，导致超限被误判成功）。
  - 完整响应放不下时，`buildV02ObserveResult` 返回紧凑元素列表：保留原始元素索引，仅保留有 name/value/automationId、可交互 UIA pattern 或可操作动作的元素；只发送可操作动作（省略 ScrollIntoView/Scroll）；仅在元素无标签时保留 frame。快照仍保留完整观察树，动作目标按原始 index 校验。
  - `buildObservationText` 为无名称但可操作的控件增加 `actions=...`（及可用时的 `automationId=...`）行，文本仍受 12KiB 上限及整帧 64KiB 约束；若仍超限则逐步裁剪文本或紧凑元素并保留更新标记/文本截断标记。
- **适配器/host**：`AgentRuntimeOptions` 增加 `MaxElements`（0..1000）与 `TextLimit`（0..10000），`observe` 参数映射并在 `AgentRuntimeAdapter` 校验；host 增加 `--max-elements`。适配器将 `actions` 白名单解析进 `ObservationElement.Actions`，并拒绝非法动作元数据。
- **provider 提示**：`internal/agentopenai` 的 element context 带入 `actions`，提示模型在浏览器/网页 Edit 上优先用 `set_value`（而非键盘 `type_text`），提交搜索优先点击 `actions` 含 `Invoke` 的已观察按钮；不重复请求已知为空的图片。
- **能力声明**：`internal/rtproto` v0.2 `extensions.observation` 增加 `compactElements: true`、`compactElementActions: true`（保留 `text/maxTextBytes=12288/passwordValuesWithheld`；limitations 不变）。v0.1 初始化响应、能力和元素/观察响应形状保持不变（无 `text`、紧凑字段或 `actions`）。
- **测试**：新增 `internal/runtimecmd/rt_observe_text_test.go`（无名可操作控件文本、紧凑过滤）；补充 `observe_elements_test.go`（actions 映射、非法 actions 拒绝、MaxElements/TextLimit 边界与参数映射）；补充 `rtproto_test.go` 能力字段断言。

## 真实浏览器尝试

所有证据在仓库外 `<TEMP>\opencode\skydive-test\`，API key 仅从本地 OpenCode auth 读入并通过子进程 env 传递，不打印、不写入仓库或证据；Edge 保持打开；无关进程 pid 44472 未触碰。

- `real-browser-20261220-034928`：默认 `maxElements=200` 观察不到网页搜索栏，模型反复 `request_images` 后以 `agent/invalid_image_request` 结束，无动作。
- `real-browser-20261220-035152`：传入 `--max-elements 1000` 但因 `encodeRTResultResponse` 超限判断 bug 返回 `protocol/message_too_large`，失败后修复为 `encodeWireResponse` fit 检查。
- `real-browser-20261220-035353`：模型尝试 `click`（delivered）后 `type_text` 失败（browser 内容区焦点不支持键盘消息，delivery unknown），host 以 `agent/action_delivery_unknown` 结束；确认需要在浏览器文本输入中使用 `set_value` 并提供 `actions` 提示。
- 最终修复后：`real-browser-20261220-040209` 通过，`passed=true, failedChecks=[]`（runner 使用 runtime 1.1.7、Electron 45.7.0 UI-only 模式、`skydive-agent-host`、DeepSeek V4.1 Flash/OpenCode Go、v0.2 协商、windowId 3869244）。
  - 模型 5 个 provider steps（4 个动作 + `finish`）：`set_value`（5381.509ms, delivered）、`click` 提交搜索（4488.550ms, delivered）、`wait` 2000.836ms、`click` 结果页首个匹配视频（4070.988ms, delivered）、`finish`。
  - `turnDurationMs=63500.936`；observations=5 / total 20101.054ms / max 5352.209ms；images.pull=5 / total 2.299ms / max 0.618ms（全部 0 帧，`image_tap_not_wired` + `chunked_resource_not_wired` 限制）；actionTotalMs=15941.883ms；consentWaitTotalMs=0。
  - 各 provider step TTFT：3903.055 / 2480.509 / 2227.332 / 3856.906 / 2260.441 ms；totalMs：5616.703 / 4811.013 / 5688.751 / 5356.229 / 5983.005 ms；输入/输出 tokens：20326/183、38981/221、45371/267、59427/178、77629/365。
  - 最终回答：搜索“堂吉诃德有声书”后进入结果页，点击首个匹配结果，详情页标题“有声书：堂吉诃德 杨绛译本_哔哩哔哩_bilibili”。computer-use MCP 只读复查确认 Edge 活动窗口/地址栏为 `https://www.bilibili.com/video/BV1bEcHePEgt/?spm_id_from=333.337.search-card.all.click&vd_source=...`，与模型结论一致；未操作/修改用户页面内容。完整结果与指标写入 `real-browser-summary.json`、`host-result.json`、`latency-metrics.json`、`consent-dialog-state.json`（证据目录在 `<TEMP>\opencode\skydive-test\real-browser-20261220-040209`）。

## 清理与静态验证

- electronExit code 0、runtimeExit code 0、runtime stop JSON `stopped`；endpoint/protected-targets 文件均不存在；无 helper/新增匹配进程；CDP 不再响应；Edge 窗口保持打开；无关 `open-computer-use.exe mcp` pid 44472 仍在。
- `gofmt -l internal cmd` 0；`go build ./...` exit 0；`go vet ./...` exit 0；`go test ./internal/... -count=1 -timeout 180s` 全部通过；`go test . -run TestLegacyMCP -count=1` ok。
- `node --test scripts/node-repl/*.test.mjs scripts/supply-chain/*.test.mjs` → 73 pass / 0 fail；`Test-SupplyChainStatic.ps1` → 87 checks passed；`node --check`（harness、real-model、Electron main、test-kit mjs）通过；PowerShell parser（runtime.ps1 + test-kit ps1）0 errors；`git diff --check` exit 0。

## 诚实限制

- `images.pull` 仍只有空的内存缓冲（native helper Image Tap 与专用 chunked resource 通道未接入）；模型仍可请求图片，但结果 0 帧，依赖 v0.2 observation text/elements（UIA + 紧凑文本 + actions）完成任务。
- `media.configure` 仍未应用到 helper capture/encoder；真实模型其他网站、真实模型多轮取消/抢占/受保护目标原生确认组合、状态卡片自身 WGC 像素采样、真实签名/MSIX 安装/交互式 CI 仍未验证；本轮未操作/修改用户浏览器页面内容，只通过 Skydive agent 执行搜索/点击并由 MCP 只读确认结果。

## 后续跟进

- 用户反馈本轮延迟比预期大得多（turn 63.5s、5 步 TTFT 约 2.3–3.9s、observations 约 20.1s、4 个动作约 15.9s），认为下一条指令尝试关闭 reasoning 可能更好。本轮仅将此记录为后续选项，未修改 provider 请求、未实现 reasoning 开关，也未验证其延迟/正确性影响；后续如实施需单独验证工具调用与完成质量不回退。
