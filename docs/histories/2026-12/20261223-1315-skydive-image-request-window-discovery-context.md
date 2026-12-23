# 修复 request_images 参数错误、空转动作与最小 agent 上下文

## 用户反馈

> agent/invalid_image_request - latest image request count must be 0 or 1, got 2
> 刚才我运行了一个任务，报最后报出了这个错误，请检查这个问题。另外，在上一次任务中，我发现了有大量空转的，就是那个执行动作。就是 LM 状态显示正在执行动作，但是什么都没有发生的情况。请你重点修复这两个问题，因为我发现。上当前最小 agent 的上下文管理也存在问题。请你检查一下最小 agent 的上下文构建。

## 日志证据（2026-12-23 04:55 UTC / 本地 12:55）

- 25 个 provider steps：24 个 action + 第 25 步 `request_images`，最终失败 `agent/invalid_image_request`（`latest image request count must be 0 or 1, got 2`）。
- 24 个 action 中：6 次 `action/stale_target`（主要是同一 `desktopElement` index 114 在 fresh snapshot 上反复点击失败）、5 次 `protocol/invalid_params`（`type_text`/`press_key` 使用 `desktopPoint`/`desktopElement`，或 `type_text` 缺少 target）、其余 13 次 delivered（含多次 `desktopPoint` 点击等待 5s 窗口发现，但无窗口打开）。
- 上下文 input tokens 约 28.8k→31k；桌面 observation 同时渲染 `text:` 行和 `elements:` JSON（同一批 shell 元素重复）。

## 根因

1. `request_images`：provider schema 允许 `count` 0..8 对所有 kind 生效，但 backend `validateImageRequest` 要求 `latest` count 只能 0/1；provider 未做 per-kind 校验/归一化，模型传 `{"kind":"latest","count":2}` 时 backend 直接以 `agent/invalid_image_request` 终止整轮。
2. 空转动作：
   - runtime 的 `action.result` 已包含 `windowDiscovery`/`boundWindowId`，但 `runtimeadapters` 未解析、`agentbackend.ActionResult` 无字段、provider 上下文不渲染；系统提示要求模型检查 `windowDiscovery`，但模型实际永远看不到，导致 `delivered` 点击后不知道窗口未打开而反复点击。
   - provider schema/提示让模型以为 `type_text`/`press_key` 可用 `desktopPoint`/`desktopElement`，但 runtime 只接受 `element` target（`type_text`/`press_key`/`set_value`/`scroll`），导致 5 次无效动作；`agentbackend.validateAction` 还缺少 `hover`/`move` 类型。
3. 上下文构建：
   - 桌面 observation 的 `text:` 由同一批 `elements` 生成，provider 又渲染 `elements` JSON，重复占用上下文。
   - 历史 action 中的旧 snapshotId 容易干扰最新 observation 的 targeting 指引；缺少 windowDiscovery 结果反馈。

## 修复

- `internal/agentopenai/provider.go`
  - 新增 `parseRequestImages`：`latest` count>1（≤8）归一为 `last_n`；`window` 禁止 count；校验 `last_n` count 1..8、windowMs/endMs/maxFrames 范围；非法参数返回 error（调用方转为 ToolError 上下文，模型可纠正，不再终止整轮）；更新 `request_images` schema/描述与系统提示。
  - 新增 `validateModelActionTarget`：校验 action 类型与 target.kind（`type_text`/`press_key`/`set_value`/`scroll` 必须 `element`；`hover`/`drag`/`move` 必须 `desktopPoint`/`desktopElement`；`click` 允许 `element`/`desktopPoint`/`desktopElement`；`wait` 不允许 target），在 `perform_action` 与 `perform_actions` 解析时返回 ToolError。
  - `buildMessages`：ActionResult 渲染 `windowDiscovery={status,windowFound,reused,newWindow,foregroundChanged,waitedMs[,windowId]}` 与 `boundWindowId`；桌面 observation 在 elements 非空时跳过重复 `text:` 行（窗口 observation 保留 text 的 value 信息）；系统提示补充旧 snapshotId 不可用、windowDiscovery 解读、target kind 规则与失败目标不要重复点击。
- `internal/agentbackend/runtime.go` / `backend.go` / `metrics.go` / `action_trace.go`
  - 新增 `WindowDiscovery` 结构与 `ActionResult.WindowDiscovery`/`BoundWindowID`。
  - 新增 `ActionHover`/`ActionMove` 并纳入 `validateAction`。
  - `ActionMetrics` 增加 `windowDiscovery`/`boundWindowId` 摘要，供日志/结果指标查看。
- `internal/runtimeadapters/events.go`
  - `parseActionResultNotification` 解析并校验 `windowDiscovery`（status/windowFound/reused/newWindow/foregroundChanged/waitedMs/windowId）与 `boundWindowId`，写入 ActionResult。
- `cmd/skydive-agent-host/main.go`
  - `action_finished`/`action_latency` 增加 `window_discovery=`/`bound_window_id=`。
- 测试
  - `agentopenai`：request_images 归一化/非法参数、ToolError 转换、target kind 校验、windowDiscovery 上下文渲染、桌面 observation 不重复 text。
  - `agentbackend`：ActionResult windowDiscovery 透传到 provider 上下文与 metrics、hover/move validateAction。
  - `runtimeadapters`：action.result windowDiscovery/boundWindowId 解析。
- 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,220,672 字节，2026-12-23 13:13:37）；`open-computer-use.exe` 与 `ocu-native-helper.exe` 未改。

## 验证

- Go：`gofmt` clean；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过。
- Node：`node --test scripts/node-repl/*.test.mjs` **157/157 通过**。
- 真实日常 E2E（默认模型 `deepseek-v4.1-flash`）：`daily-context-fix2-20261223-131343` `passed=true failedChecks=[]`（结果 `OCU Daily Use Fixture`，清理 OK、证据无密钥）。
- 未重跑导致本次失败的同一真实桌面任务；修复已由单测覆盖并在新 host 上完成真实日常回归。

## 复测后修正：桌面到窗口与 Reasoning

- 用户再次遇到空转，要求检查未执行的动作、独立启动测试，并在设置中控制 Reasoning。最新一次用户运行有三次 `action/stale_target`，均为 `not_started`；一次前台变化、两次元素所在点命中其他窗口。事后只读核对可以重现遮挡，不足以确定历史元素的应用身份。
- `runtime.ps1` 在观察时按整数矩形中心过滤遮挡的 shell 目标，不放宽实际输入校验。已在前台的普通窗口经身份和资格复核后可在发现期限结束时复用；被点击而激活的窗口也可绑定。保留延迟新窗口的发现机会。`agentopenai` 按最新观察检查快照与目标类型，说明画面只覆盖主屏；`agentbackend` 在第三次未变化的无进展点击前停止，并限制连续工具错误。
- Electron 增加独立自动保存的 Reasoning 开关。隔离配置实测：旧配置默认开启；关闭不丢失未保存的自定义模型，重启后仍关闭。向本地 stub 的实际请求分别包含 `reasoning_effort=none`、重新打开后省略该字段。未验证外部提供方是否采纳请求。
- 重建 Windows runtime 和交互 host。首次完整桌面测试发现脚本误用了 runtime 的 `ok`，修正为 adapter 归一化后的 `delivered` 后，`daily-use.mjs --mode desktop` 通过：未预绑定 → 点击测试窗口 → 复用相同前台窗口 → 窗口观察有 15 个元素 → `verifyButton` 触发一次，窗口标题与点击标记均变化。共两次动作、三次本地模型请求，进程和 endpoint 清理通过。此测试不等于复现原始任务，也不覆盖真实多屏应用启动。
- 本轮 `go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`、`go test . -run TestLegacyMCP -count=1 -timeout 240s`、`go vet ./...`、变更文件 gofmt 与 JS 语法检查通过；`node --test scripts/node-repl/*.test.mjs` 159/159 通过。

## 再次复测：反复取图与浏览器窗口选择

- 关闭推理后用户要求打开浏览器访问 OpenCode 文档。六次动作仅一次送达并发现一个窗口，不能确定它是否为浏览器。另有前台变化、显示器空隙、坐标越界、无效桌面索引、窗口点击携带桌面发现参数。16 次 `requesting_images` 包含自动刷新，旧日志不足以确定每次实际附图数和质量。
- `observe_window` 只接受当前桌面快照中列出的普通窗口，显式观察在本轮保持，回复匹配 HWND 才补全旧协议省略的窗口作用域，不写入自动绑定。加入显示器空隙校验、目标与参数预检；窗口点击的零发现等待作为无效默认值剥离。显式请求保留最近一批图并反馈空帧，新增交互 host 结构化 `model_step`。混合无进展计数不依赖固定目标或固定工具。
- 使用同模型与 `none` 请求测试合成 JPEG，成功读出两组随机数；使用原指令和合成副屏 Edge 观察，模型先选择窗口，再选择地址栏。未发送实际桌面给外部模型，未在真实浏览器中验证导航。首次 `inspect` 回归暴露显式窗口响应省略 scope，修正适配层后 `daily-use.mjs --mode inspect` 通过：三次本地请求各附一张自动帧，先读到 15 个控件，仅一次按钮点击，状态变化和清理通过。

## 成功任务后的输入与观察优化

- 用户反馈写入后第一次 Enter 未执行。旧日志表明控件身份校验失败，不能仅凭最终索引变化断定历史误拦。按用户选择，模型可免填动作快照 ID，内部检查保留；未加关闭围栏的设置。新增同窗口刷新、无变化限制、分段计时和无结果退出事件。
- v0.2 普通 Enter 在预检发现索引变化时要求唯一稳定控件身份、几何和窗口匹配；派发直接核验实时焦点而非再次遍历整棵树。未改冻结协议或 legacy。负例覆盖身份替换、几何变化、前台及焦点不匹配、密码和无法确认焦点。
- 修正测试窗口抢占授权对话框的时序后，独立运行 `daily-use.mjs --mode enter` 两次通过；模拟模型省略两个快照 ID，真实 WPF 写入后插入控件，`enter_reindexed=true`，焦点框恰好收到一次 Enter，清理通过。最终一次写入 3224 ms、Enter 3251 ms（预检 1794 ms、派发 1457 ms）。非真实浏览器时延基准，不能估计实际误拦率。Go internal、host、Legacy MCP、vet、变更文件语法、Node 161/161 通过；补充固定窗口作用域后重测 adapter、host、vet 和实际 Enter。

## 限制/行为说明

- `request_images kind=latest,count>1` 被解释为等价的 `last_n`；非法参数（window count、window 字段混用、超范围 count/windowMs/maxFrames）会变成模型可纠正的 ToolError，而不是直接结束 turn。
- `desktopPoint`/`desktopElement` 点击仍可能因真实前台/窗口变化返回 `action/stale_target`（fail-closed）；现在 action_result 会带回 windowDiscovery/boundWindowId，模型可据此判断是否真的打开/激活窗口并停止重复点击。
- 桌面 observation 不再输出重复 `text:` 行；窗口 observation 仍保留 text 行（其中包含 elements JSON 没有的控件 value）。
