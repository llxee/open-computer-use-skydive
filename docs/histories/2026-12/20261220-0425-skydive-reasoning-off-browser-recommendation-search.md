# Skydive 关闭 reasoning 与浏览器“低 TTFT 模型推荐”搜索 E2E

日期：2026-12-20

## 用户任务

> 请帮我找一找有没有低TTFT模型推荐

前一真实浏览器任务（20261220-0415 history）中用户反馈延迟偏高，建议下一条指令尝试关闭 reasoning 以降低时延，并继续记录 TTFT 与操作时延。用户另说明：此前一次尝试中 `media/denied` 失败是用户在输入时误按空格键造成，不是程序缺陷。

## 实现（已提交代码）

- **provider reasoning 控制**：`apps/OpenComputerUseWindows/internal/agentopenai/provider.go` 新增 `Config.ReasoningEffort`（允许 `""`/`none`/`low`/`high`/`max`，归一化为小写并校验），请求体 `chatRequest` 增加 `reasoning_effort,omitempty`；默认空值不发送该字段。模型目录只列出 `low`/`high`/`max`，`none` 属于未公告但实测端点接受的行为（见下）。新增 `internal/agentopenai/provider_reasoning_test.go` 覆盖校验/编码/默认省略。
- **host 参数与结果**：`cmd/skydive-agent-host/main.go` 新增 `--reasoning-effort` 参数，传入 provider，并在结果 JSON 增加 `reasoningEffort,omitempty`。
- **适配器确定性拒绝处理**：`internal/runtimeadapters/actions.go` 新增 `rejectedAppendResult`，仅当 runtime 对 `actions.append` 返回 `protocol/invalid_params` 且消息为 `Invalid action line` 时，视为动作行在 schema 校验阶段被确定性拒绝、未入队未派发：返回 failed/not_started 的 ActionResult（错误码 `protocol/invalid_params`，`field`/`reason` 详情长度受限并脱敏），移除映射、不标记 uncertain，调用方可安全继续；其他传输/上下文/畸形响应错误保持原 uncertain 处理。`actions_events_test.go` 补充对应测试。

## 关闭 reasoning 实测记录

证据位于仓库外 `<TEMP>\opencode\skydive-test\real-browser-20261220-041905`（不提交）。API key 仅经 OpenCode auth 文件与子进程 env 传递，未打印、未写入仓库。

- 链路：runtime 1.1.7 + Electron 45.7.0 UI-only + `skydive-agent-host` + DeepSeek V4.1 Flash/OpenCode Go，v0.2 协商，windowId 3869244，`--reasoning-effort none`。
- 结果：host 结果 `reasoningEffort:"none"`、`ok=true`、`state=done`、`turnStatus=completed`；runner `passed=true, failedChecks=[]`。
- 模型行为：5 个 provider steps。
  - TTFT：4793.069 / 1823.522 / 2362.643 / 3137.551 / 2993.116 ms。
  - headersMs：4721.671 / 1788.884 / 2333.910 / 3077.706 / 2970.736 ms。
  - firstContentMs 与 TTFT 每步相等（无推理间隔）；totalMs：5572.757 / 2128.515 / 3157.955 / 3455.381 / 6316.298 ms。
  - tokens in/out：17494/109、24074/60、33943/109、49785/60、65600/270；合计输入 190896、输出 608。
- 时延汇总：turn 47672.123 ms；observations 5 次总 15529.321 ms（最大 3862.856 ms）；images.pull 5 次总 2.767 ms、0 帧（`image_tap_not_wired`/`chunked_resource_not_wired`）；actions：`click` 4657.519 ms delivered、`wait` 1500.719 ms delivered/not_started、`click` 3849.707 ms delivered、`wait` 1500.671 ms delivered/not_started，action 总 11508.616 ms；consent wait 0。
- 与默认 reasoning 的 20261220-040209 浏览器任务对比（不同任务，仅作实验观察，不宣称提速结论）：默认 run 的 firstContent 5020.674/4108.185/5381.879/4614.931/3904.817 ms、TTFT 与 firstContent 间隔约 0.47–3.15 s、输出 tokens 合计 1214、turn 63500.936 ms、action 总 15941.883 ms；`none` run 的 firstContent 等于 TTFT、输出 tokens 608、turn 47672.123 ms、action 总 11508.616 ms。关闭 reasoning 后 TTFT 仍为 1.8–4.8 s，且每步 headersMs 与 TTFT 相差 50–70 ms（第 1 步 header 4.72 s），说明该 run 的 TTFT 主要由 HTTP 首包/网络与请求侧占主导，而非推理输出；单次不同任务样本不足以量化加速比。
- live 探针：`reasoning_effort:"none"` 被端点接受，推理长度 0、`reasoning_tokens` 0。因模型目录未列出 `none`，记为实验性/未公告但已验证的行为，不承诺长期可用。

## 任务结果（如实）

- Bing 搜索 `https://cn.bing.com/search?q=低TTFT模型推荐` 的结果页**没有直接给出具体低 TTFT 模型推荐**。
- 页面仅出现第三方 API 站 APInex 的摘要（声称覆盖 46 个热门模型的实时遥测、提供 TTFT/TPS 的 P50/P95），未列出具体低 TTFT 模型名称、数值或方法论，且该站自述为商业代理站点，未进一步打开验证：`https://apinex.bond/zh/benchmarks`（未打开）。
- CSDN《大模型推理速度优化》（`https://blog.csdn.net/weixin_29048775/article/details/171625031`）与知乎《LLM 流式输出…》（`https://zhuanlan.zhihu.com/p/2053775002785339097`）摘要只提到优化路径，未给出具体模型。
- computer-use MCP 只读复核：Edge 窗口标题“低TTFT模型推荐 - 搜索 - Microsoft Edge”、地址栏 `https://cn.bing.com/search?q=低TTFT模型推荐`，与操作结果一致；Edge 保持打开。

## 过程尝试与清理

- 早期失败尝试（证据在仓库外，均已清理）：`041217` 窗口定位/提交失败；`041354` click 已投递但 `scroll` 在 `actions.append` 被拒（invalid action line）；`041500` stale_target；`041622` 多步后 `scroll` 再次 invalid action line；`041840` host `media_started_failed`/`media/denied`（0.56 s）——用户说明是其输入时误按空格导致的环境干扰，**不是程序缺陷**，不记为代码 bug。实现 `rejectedAppendResult` 与简化指令/`wait` 后，`041905` 通过。
- 清理：electronExit 0、runtime stop `stopped`、endpoint/protected-targets 不存在、helper 0、新增匹配进程 0、CDP 已关闭；无关 npm mcp pid 44472 保持运行未触碰。

## 验证与静态检查

- `gofmt -l internal cmd` 0；`go build ./...` exit 0；`go vet ./...` exit 0；`go test ./internal/... -count=1` 全部包通过；`go test . -run TestLegacyMCP -count=1` ok；`node --test scripts/node-repl/*.test.mjs scripts/supply-chain/*.test.mjs` 73 pass / 0 fail；`Test-SupplyChainStatic.ps1` 87 checks passed；`git diff --check` exit 0。
- 本轮仅做文档/静态检查与提交，未重新运行真实桌面 E2E，未修改源码/测试。

## 限制与跟进

- native helper Image Tap/原始帧/chunked resource 仍未接入（`images.pull` 0 帧），模型仍依赖 v0.2 观察文本与 UIA 动作。
- `reasoning_effort:"none"` 未被模型目录公告，属实验性参数；仅验证 DeepSeek V4.1 Flash/OpenCode Go 单端点。
- 关闭 reasoning 的延迟对比来自不同任务，不足以得出稳定提速比例；TTFT 当前主要受 HTTP 首包/网络影响，后续可另行拆分请求/网络与模型首字时延，并对同一任务做对照测量。
- 搜索本身未找到可信的具体低 TTFT 模型推荐；如需模型选型数据应以可复核的公开基准/自测为准，而非未验证的第三方代理站摘要。
- v0.1 协议/观察行为与既有默认（未传 `reasoning_effort`）行为保持不变；其他网站、多轮取消/抢占/受保护目标组合仍未验证。
