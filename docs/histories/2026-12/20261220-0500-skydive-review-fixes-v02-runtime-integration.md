# Skydive Medium+ 需求并行实现、审查修复与协议 v0.2 运行时接入

日期：2026-12-20

## 用户请求

> 请你自主推进medium及以上的需求实现，在本轮goal中只使用静态测试，不要实际操作pc。另外，请你优先拆分需求和实现，派发subagent，尽可能保证本轮实现的并行度以提高效率。如果尚未给所有需求评级，优先评级

后续请求：

> 发派审查，并基于审查结果进行修复

初始约束：本 goal 仅做静态验证（编译、vet、纯单元测试、Node 测试、语法/文档检查），不启动真实桌面、helper 采集、Electron UI 或输入自动化，不实际操作 PC。后续用户解除静态约束，见“真实设备 E2E 验证”章节。

## 并行拆分与领域实现

优先级在 `docs/design-docs/skydive-realtime/14-requirements-priorities.md` 已覆盖 Major/High/Medium/Low，无需补充评级。并行泳道：

- **A / rtmedia**（`internal/rtmedia`）：MR-3/MR-2 领域模型——`scalePercent`（10–100/步进 5/round-even）、`maxFps` 限帧、JPEG/PNG 编码与 `FrameMeta`、有界内存图像缓冲（latest/lastN/since、计数、超限淘汰）、turn-gated `Pull`/`interrupt`/`queue`。
- **B / agentbackend**（`internal/agentbackend`）：MR-1 最小 Agent 后端——模型提供方契约、步骤循环、`interrupt`/`queue`、确认等待不自动批准、写动作 `unknown/partial` 不重试、状态事件与凭据/错误脱敏。
- **C / localstate**（`internal/localstate`）：MD-5 文件持久化——校验和原子快照、append-only journal 恢复、会话/动作/确认/检查点/资源、严格配置、脱敏与损坏隔离（非 SQLite，接口可替换）。
- **D / Electron 状态卡**（`clients/electron/src/card/**`、`status-card.test.mjs`）：MR-4 只读无焦点状态卡、版本化 `StatusSnapshot` 归一化/脱敏、≤5Hz 合并、`setContentProtection(true)` 与只读 preload。
- **E / overlay**（`internal/overlay`）：MD-3 覆盖层文档、事务 ops/revision/幂等、锚点与坐标换算、cursor 状态机。
- **F / input**（`internal/input`）：MD-4 held-input registry/lease/TTL/顺序释放、takeover/stop/resume（epoch、无自动重放）、输入分类与热键语义。
- **G / test-kit**（`scripts/tests/skydive/**`）：WPF `set_value`/`type_text` 夹具扩展、`protected-negative.mjs`、`actions-text.mjs`、`job-object-kill.mjs`、dialog-driver close/timeout 与 README（未执行真实 E2E）。
- **H / supply-chain**（`scripts/supply-chain/**`、`packaging/windows/**`、静态 CI）：确定性 CycloneDX SBOM、provenance、MSIX 清单/`-ValidateOnly`、静态检查与 workflow。
- **集成（orchestrator）**：runtime status 热快照、legacy `tools/call` golden、协议 v0.2 协商与运行时接口、CLI、适配层、文档。

## 三轮审查与修复

1. **Review-1**（rtmedia / agentbackend / localstate，10 项）：
   - rtmedia：移除 `KeepBufferOnBoundary`，所有 turn 边界强制清空缓冲；忙时 `BeginTurn` 走 interrupt 语义；新增 `FrameInvalidation`/`FrameLimiterReport`/`ConfigureMaxFps` 路径（配置变化触发下一帧关键帧与几何版本递增）；`IntervalUs` 改为向上取整。
   - agentbackend：确认批准后停止过期定时器（批准后延迟结果不再误超时）；`Close` 有界等待 turn/cancel goroutine；`latest` 图片请求拒绝非法 Count。
   - localstate：公开写接口拒绝 `PhaseRecovered`；`sk-*`/常见 token 模式脱敏；journal 失败不再留下孤儿条目并标记 fatal。
2. **Review-2**（overlay / input / Electron / supply-chain）：
   - input：双 Esc 状态跨 takeover 保留，第二次 Esc 触发 `input.stop`；`ReleaseAttempt` 可上报 failed/unknown 且保留失败租约。
   - overlay：`TurnEnded` 清理 clear command 缓存；`ParseDocument` 拒绝尾随 JSON 与重复键（嵌套）；`WindowRegistry.Close` 原因判断修正。
   - Electron 状态卡：main 信任边界——renderer 只能上报窄数值遥测，runtime/agent/connection/exclusion 状态由 main 决定；采集开始前预创建/保护卡片，`setContentProtection` 失败 fail-closed；schema v2 增加 exclusion 状态。
   - supply-chain：禁止 PFX 密码出现在 signtool argv（改用证书库指纹 `/sha1`）；go.mod `replace`/`exclude` 拒绝；provenance 记录 dirty/平台/unsigned 标记；scoped npm purl 编码；Node 版本固定 24.11.0；静态 CI 覆盖新 Go 包测试、Electron `node --check` 与路径过滤。
3. **Review-3**（runtimecmd / docs / testkit）：
   - status 快照绑定 `pipeName`+PID+version，启动时清理 stale 快照/临时文件，先发布初始快照再写 endpoint，`probeStatus` 严格匹配。
   - 修正执行计划相对链接与需求表静态进展；`protected-negative.mjs` 在暂停阶段采样 helper PID；`actions-text.mjs` 仅接受 WPF fixture。

## 协议 v0.2 静态运行时接入

- **能力协商与 gating**：`internal/rtproto` 提供 `NegotiateVersion`（仅 0.1/0.2）、`ExtensionCapabilities` 与严格参数解码。`rtHandshake` 记录协商版本；`decodeInitializeParams` 使用 `rtproto.NegotiateVersion` 并保留原有错误形状；v0.1 能力映射与响应形状不变，v0.2 在能力映射中附加 `extensions`（媒体配置范围/默认值、图片 pull 契约、诚实 limitations）。`media.configure` 与 `images.pull` 仅在 v0.2 协商后可用，v0.1 返回 `protocol/unsupported_method`。
- **`media.configure`**：严格解析/校验参数，更新会话逻辑配置并返回 `requested`/`effective`/`defaults`；明确报告 `appliedToCapture=false` 与 `media_configure_not_applied_to_helper`（尚未重配真实 helper 采集编码）。
- **`images.pull`**：严格解析 latest/lastN/since，在内存图像缓冲上读取；返回 manifest/chunk 元数据与 buffer stats，不把图片字节塞进 JSON；明确 limitations `image_tap_not_wired`、`chunked_resource_not_wired`。
- **CLI**：`open-computer-use runtime capabilities` 输出确定性 JSON（protocolVersion/profile/availableSpecVersions/capabilities/extensions）。
- **Arp/持久化适配层**（`internal/runtimeadapters`）：`AgentRuntimeAdapter` 实现 `agentbackend.RuntimeAdapter`（observe/images.pull/actions.append+finish/actions.cancel/事件订阅、图片 base64 限制与脱敏）；`LocalStateRecorder` 将 session/action/consent/recovery 摘要写入 `localstate.Store`（仅白名单字段，不存媒体/正文/nonce）。
- **诚实 limitations**：`rtproto` 当前 limitations 更新为 `image_tap_not_wired`、`media_configure_not_applied_to_helper`、`chunked_resource_not_wired`；真实 helper Image Tap、媒体配置下发到编码器、专用 chunked 资源传输仍未实现。

## 静态验证证据

（所有命令均为静态/本地无桌面执行，未启动 Electron、helper 或 runtime serve，未操作真实 PC。）

- Go（`apps/OpenComputerUseWindows`；Go 1.26.1，`GOTOOLCHAIN=local`）：
  - `go build ./...` → exit 0
  - `go vet ./...` → exit 0
  - `gofmt -l internal` → 无输出
  - `go test ./internal/rtmedia ./internal/rtproto ./internal/agentbackend ./internal/localstate ./internal/overlay ./internal/input ./internal/rtcore ./internal/helperipc ./internal/runtimeadapters -count=1 -timeout 120s` → exit 0（runtimeadapters 0.617s）
  - `go test ./internal/runtimecmd -count=1 -timeout 180s` → ok 1.249s（含 v0.2 协商/能力/媒体配置/图片拉取/CLI、状态快照、QPC 指标、确认采集暂停）
  - `go test . -run TestLegacyMCP -count=1 -timeout 120s` → ok（legacy MCP golden 零回归）
- Node：
  - `node --test scripts/node-repl/*.test.mjs` → **63 pass / 0 fail**
  - `node --test scripts/supply-chain/*.test.mjs` → **10 pass / 0 fail**
  - Electron main/preload/renderer/card 与 test-kit `.mjs` 全部 `node --check` 通过
  - `pwsh scripts/supply-chain/Test-SupplyChainStatic.ps1` → **87 checks passed / 0 failed**
  - `build-msix.ps1 ... -ValidateOnly` → exit 0（未打包/未签名）
  - test-kit 全部 `.ps1` PowerShell parser 通过
- 文档/仓库：`git diff --check` exit 0（仅既有 CRLF 警告）；执行计划、14/15、ARCHITECTURE 与 history 已同步。

## 真实设备 E2E 验证（2026-12-20，解除静态约束后）

用户指示“可以进行实际测试了。若测试通过可以commit”。重建当前树 runtime（1.1.7），在交互式 Windows 桌面执行完整测试：

- `e2e.mjs --endurance-ms 12000` exit 0：WGC + `h264_sw` 1920x1200@30/5000kbps；受保护目标确认允许后点击 `ok/delivered`；`dialogInVideo=false`、`indicatorExcludedFromVideo=true`；12s rVFC 602 帧/50.17fps/maxGap 33.5ms；清理干净、无新媒体文件，既有 npm `open-computer-use.exe mcp`（pid 44472）未触碰。
- `actions-text.mjs` exit 0：`set_value` → `OCU set value OK`，`type_text` → `OCU set value OK typed`，均 `ok/delivered`，fixture 文件/state 精确匹配，无点击副作用，媒体保持 streaming。
- `protected-negative.mjs` deny/close/stale-target/timeout 四模式全部 exit 0（每模式 24 项检查）：dialog 持有期间 capture 暂停（rVFC frames=0、mediaTimeAdvance=null；`<video>.currentTime` 仍前进约 1.2s，故检查改用 rVFC/mediaTime），session paused(`consent_denied`) 且 media streaming，释放后恢复出帧，无点击副作用；结果码 `safety/consent_denied`（deny/close）与 `safety/consent_stale`（stale-target/timeout）。**异常记录**：首次 timeout 尝试在约 21s 对话框提前关闭并产生 `ok/delivered`，未复现；随后两次 timeout 重跑（含相同参数）均按 60s TTL 返回 `error/not_started` + `safety/consent_stale (Confirmation expired)` 且 `verifyClicks=0`，保留待排查。
- `job-object-kill.mjs` exit 0：仅 `Stop-Process -Force` runtime 单 PID（无 `/T`、无 `runtime stop`）后，helper 经 Job Object 859ms 自行退出，无孤儿 helper/新进程，endpoint 清理。
- 回归：`grant-reuse.mjs`、`slow-uia.mjs` 全部 exit 0，全部检查通过。
- 真实 CLI：`runtime serve` + `runtime status` + `runtime capabilities` + `runtime stop`：`running=true`、`state=running`、`namedPipe=available`、`version=1.1.7`，capabilities 返回 `availableSpecVersions:0.1,0.2`，stop 后 endpoint 移除。
- 修复与复跑：`protected-negative.mjs` 暂停检查从 `currentTimeAdvance` 改为 rVFC `frames`/`mediaTimeAdvance` 后重跑通过；Go build/vet/gofmt/`go test ./internal/...`/legacy golden 通过；Node 73 pass（node-repl 63 + supply-chain 10）；supply-chain 静态检查 87 项通过；`git diff --check` 通过（仅 CRLF 提示）。

## 仍未完成/未验证（诚实限制）

- 真实 helper Image Tap/解码图片帧与 `images.pull` 专用 chunked resource 传输未接线；`images.pull` 仅验证内存缓冲 manifest/元数据；`media.configure` 仅逻辑配置（`appliedToCapture=false`），未应用到 helper capture/编码器。
- 真实模型提供方、Windows overlay/input hooks、runtime 本地状态持久化接线未实现；localstate 使用文件后端（非 SQLite）。
- 状态卡片自身在采集中显示时的 WGC 像素排除未单独验证（本次 e2e 验证原生对话框与指示窗排除）；MSIX 仍占位/未签名、未内嵌 Electron 运行时；硬件 H.264 MFT 仍 degraded；真实签名/安装/arm64 与交互式 CI 未测。
- 本轮变更随后提交到 `main`（提交见 git log）；冻结 MVP 基线 `fe59642` / tag `skydive-mvp-2026-12-20` 保持不变。
