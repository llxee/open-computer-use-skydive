# Skydive 内部日常试用（文本模式）使用与设计说明

> 状态：**内部日常试用路径（2026-12-23，未打包/未签名）**。目标是在本机“run 起来能用”：通过 Electron 日常面板 + Go 交互式 host（`skydive-agent-host --interactive`）+ 既有 runtime/helper 执行文本任务，跨任务复用同一 session/media/backend。**文本输入/文本结果，不含全双工与直接音轨输入**（按用户澄清，最终结果可不含这两项）。本文是使用/开发说明，不改变 [`12-mvp.md`](12-mvp.md)/[`13-protocol-v0.1.md`](13-protocol-v0.1.md) 冻结基线与既有安全边界。
>
> 关联：[`23-realtime-model-integration.md`](23-realtime-model-integration.md)（实时 Provider 桥提案/库层，**未接入本日常路径**）、[`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)（视频模态分层）、[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)、[`ARCHITECTURE.md`](../../ARCHITECTURE.md)、[`20261223-0035-skydive-daily-use-text-mode.md`](../../histories/2026-12/20261223-0035-skydive-daily-use-text-mode.md)。

---

## 1. 一句话上手

在仓库根目录（Windows，已构建 `dist/windows/amd64/open-computer-use.exe`、同目录 `ocu-native-helper.exe`、`dist/windows/amd64/skydive-agent-host.exe` 与 Electron 依赖）：

```powershell
npm run skydive:daily
# 等价：node scripts\skydive-daily.mjs [options]
```

1. 启动器复用已有 runtime 或自行启动 `runtime serve`，再以 UI-only 日常模式启动 Electron。
2. 在窗口顶部“日常任务”面板输入任务，按 **Enter 发送**（Shift+Enter 换行）或点“发送任务”。
3. **首个任务**会懒启动 Go 交互式 host，并弹出原生**采集授权**对话框；允许后开始执行。host 在任务之间保持存活（同一 session/media/backend），所以同一 host 生命周期内只需一次采集授权；host 退出后下次任务会重新启动并再次请求授权。
4. 运行中可点“停止”（或直接关闭窗口退出）。等待期间状态显示忙；一次只允许一个活动任务。
5. 关闭 Electron 窗口即停止；启动器只清理自己启动的 runtime/Electron，不触碰已有 runtime 与无关进程。

---

## 2. 前提与凭据

- **可执行文件**（未打包，直接运行 dist；不提交）：
  - runtime：`dist/windows/amd64/open-computer-use.exe`（同级必须有 `ocu-native-helper.exe`），可用 `--runtime-exe` 覆盖；
  - host：`dist/windows/amd64/skydive-agent-host.exe`，可用 `--host-exe` 覆盖；
  - Electron：`clients/electron` 下已安装的 Electron，可用 `--electron-exe` 覆盖。
- **凭据**：`OCU_MODEL_API_KEY` 环境变量优先；否则读取 `~/.local/share/opencode/auth.json` 的 `opencode-go.key`（可用 `--auth-file` 指定其他路径）。密钥仅通过子进程环境传给 Electron/host，**不写入命令行参数、日志、renderer 或证据**；缺失时启动器仍会启动并警告 host 可能报鉴权错误。
- **默认模型**：`opencode-go` / `subq-savant-1.4-free`（与 `agentopenai.DefaultModel`、real-model 脚本默认一致）。注意该模型返回加密 reasoning，**思维摘要文本不可用**（仅显示“思考中”阶段，既有 H-9 限制不变）。

---

## 3. 启动器选项（`scripts/skydive-daily.mjs`）

| 选项 | 作用 |
| --- | --- |
| `--runtime-exe <path>` | runtime 可执行文件（默认 `dist/windows/amd64/open-computer-use.exe`；同级需 `ocu-native-helper.exe`） |
| `--host-exe <path>` | 日常 agent host 可执行文件（默认 `dist/windows/amd64/skydive-agent-host.exe`） |
| `--electron-exe <path>` | Electron 可执行文件 |
| `--out <dir>` | 仓库外日志目录（默认 `<temp>/opencode/skydive-daily/<timestamp>`） |
| `--model <value>` | 映射 `OCU_DAILY_MODEL` |
| `--provider <value>` | 映射 `OCU_DAILY_PROVIDER` |
| `--api-endpoint <url>` | 映射 `OCU_DAILY_API_ENDPOINT` |
| `--auth-file <path>` | `auth.json` 路径（默认 `~/.local/share/opencode/auth.json`） |
| `--window-id <id>` | 映射 `OCU_DAILY_WINDOW_ID`（非负整数） |
| `--max-elements <n>` | 映射 `OCU_DAILY_MAX_ELEMENTS`（1..1000） |
| `--frame-push <mode>` | 映射 `OCU_DAILY_FRAME_PUSH`（`off`/`latest`/`window`） |
| `-h` / `--help` | 文本模式帮助（不列出语音/实时参数） |

Electron 侧还识别 `OCU_DAILY_INSTRUCTIONS`、`OCU_DAILY_MAX_STEPS`（及保留但本构建不启用的 `OCU_DAILY_REALTIME_*` 变量）。Electron 主进程把 `OCU_DAILY_*` 环境变量改写为 host 参数；`OCU_DAILY_ENABLED=1` 或 `OCU_DAILY_HOST_EXE` 设置时日常模式才启用，否则面板隐藏、既有 UI/测试不变。

**生命周期**：若 `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json` 已存在，启动器复用该 runtime 并在退出时保持其运行；否则启动自有 `runtime serve`（等待 endpoint 最多 15s），在 Electron 退出或启动器被中断时仅停止自有 runtime。启动器不创建测试 fixture、`protected-targets.json` 或对话框 driver。

---

## 4. UI 行为（Electron 参考宿主）

- 默认隐藏的 `#daily-panel`：`#daily-capability`（provider/model、文本模式、`audioInput:false`/`audioOutput:false`）、任务输入框（多行文本，Enter 发送、Shift+Enter 换行，最长 8000 runes）、`#daily-submit`（发送任务）、`#daily-stop`（停止）、`#daily-status`（空闲/提交中/运行中/停止请求等）、`#daily-result`（有界结果）、`#daily-transcript`（有界事件/结果记录）。
- **无麦克风/语音/音频控件或代码**；不提供实时会话 UI。
- 主进程职责：首次提交时懒启动 `skydive-agent-host --interactive`；解析 `CAPABILITIES`/`EVENT`/`RESULT` 行协议（有界/清洗）；一次一个活动任务；取消写入 `cancel`；退出时写 `quit` 后有限时间强杀；host 退出后清除能力/忙状态，下次提交重新拉起。preload 仅暴露窄方法 `getDailyState`/`submitDailyTask`/`cancelDailyTask`/`onDailyEvent`。
- 既有的采集指示器、原生授权/受保护目标确认、overlay 状态与停止 pill 继续沿用；日常面板不绕过确认、不新增 OS 输入通道。

---

## 5. 架构与 host 行协议

```text
Electron main (daily mode)
  ├─ 懒启动 skydive-agent-host --interactive（凭据仅经子进程 env）
  ├─ stdin JSON lines: {"type":"task","task":"..."} | {"type":"text","text":"..."}
  │                    {"type":"cancel"} | {"type":"quit"}（或 EOF）
  └─ stdout lines: CAPABILITIES <json> / EVENT ready|submitted|cancel_requested|idle
                   / RESULT <单行 hostResult JSON>（每任务一条；忙时返回 host/busy）
Go interactive host（cmd/skydive-agent-host --interactive，新 modes.go）
  └─ 保持 runtime session / media / backend 跨任务存活；清理时关闭 backend/状态/回复 goroutine、
     overlay clear、media.stop、session.stop；一次性 --task 行为不变
既有 runtime serve + native helper + agentbackend/agentopenai + runtimeadapters
```

- `CAPABILITIES` 内容：`textInput:true`、`audioInput:false`、`audioOutput:false`、`transport:"text"`、`provider`、`model`、`realtime:false`。
- 任务输入经 trim、非空、≤8000 runes 校验；`host/busy` 表示已有活动任务；事件与结果有界并清洗。
- 本构建**显式拒绝**实时/语音相关 flag（按用户澄清不在本轮范围）；`internal/realtimelink` 仅新增可选 `BridgeConfig.OnEvent` 回调（additive 库 API），日常文本路径不依赖实时桥。
- 既有安全边界不变：单执行器、受保护目标确认、采集授权、overlay 排除、无默认落盘、v0.1/legacy 零回归。

---

## 6. 测试、证据与验证

- **日常 E2E**：`node scripts/tests/skydive/daily-use.mjs --mode stub|real [--out <dir>] [--host-exe <path>] [--task <text>] [--instructions <text>] [--model <id>] [--provider <id>] ...`（runtime + WPF fixture + UI-only Electron 日常面板 + 交互 host）。
  - stub 模式（无真实 key）：两个顺序任务 `DAILY_STUB_ONE_OK`/`DAILY_STUB_TWO_OK`，证明 host/session/media 复用与单次采集授权。
  - real 模式：使用本地持久化 auth key 与默认模型，执行只读前台窗口标题任务。
- 2026-12-23 真实证据（仓库外 `skydive-test/`，不提交；仅相对名）：`daily-use-stub-20261223-003032`（`passed=true`，checks `dailyPanelVisible`/`firstResultOk`/`secondResultOk`/`stubRequestsTwo`/`consentDriverZero`/`capabilitiesTextMode`/`hostStillRunning`/`ownedHostStarted`/`cleanupOk`/`stubClosed` 全 true，清理 OK）、`daily-use-real-20261223-003058`（`passed=true`，结果 `OCU Daily Use Fixture`，能力 `opencode-go / subq-savant-1.4-free` 文本模式，consent driver 0，清理 OK，证据无密钥）、`real-model-regression-20261223-003147`（既有一次性 `real-model.mjs` 回归 `passed=true`）、`daily-launcher-20261223-003136`（启动器启动 runtime+Electron、强制结束 Electron 后停止自有 runtime、endpoint 不存在、无残留 runtime/helper；smoke 退出码 1 为强制 taskkill 的预期结果）。
- 已通过验证：`gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` 通过、`node --check` main/preload/renderer/daily 模块/启动器/daily-use 脚本 exit 0、`node --test scripts/node-repl/*.test.mjs` 140/140 通过；`go test -race` 未跑（CGO disabled）。ignored `dist/windows/amd64/skydive-agent-host.exe` 与 `open-computer-use.exe` 已重建（不提交）。

---

## 7. 范围与限制（诚实边界）

- **仅文本**：文本任务输入与文本/状态结果；**不含全双工、实时语音/视频会话或直接音轨输入**（按用户澄清可在最终结果中省略）；不提供模型/Provider 设置 UI（仅环境变量/CLI 覆盖）。
- **未打包**：不提供安装器、签名、自动更新或桌面快捷方式；直接运行 dist 可执行文件与 Electron 依赖。
- 首次任务需要原生采集授权；host 退出/重启后再次授权。真实日常测试是只读标题任务，未覆盖受保护目标确认路径（既有 E2E 覆盖）。
- 默认模型 `subq-savant-1.4-free` 返回加密 reasoning，思维摘要文本不可用；真实模型/网络依赖用户本地凭据（不入 git）。
- 启动器 smoke 强制结束 Electron，故其 smoke 退出码为 1（预期终止）；交互式 CI 未建立；`runtime.ps1` 未改、v0.1/legacy 行为不变。
- 全双工库层（`internal/realtimelink` 适配器/音频/uplink）仍未接入 host/runtime/Electron，能力保持 `degraded`/`not_configured`，不报 `available`。
