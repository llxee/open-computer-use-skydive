# Skydive 内部日常试用（文本 + 全双工音轨）使用与设计说明

> 状态：**内部日常试用路径（2026-12-23，未打包/未签名）**。目标是在本机“run 起来能用”：通过 Electron 日常面板 + Go 交互式 host（`skydive-agent-host --interactive`）+ 既有 runtime/helper 执行文本任务；在配置实时 Provider 后，同一交互 host 可进入全双工前台并直接收发 PCM16 音轨。默认仍为文本模式，跨任务复用同一 session/media/backend；文本输入/结果始终可用，音轨能力按 `CAPABILITIES` 诚实声明。本文是使用/开发说明，不改变 [`12-mvp.md`](12-mvp.md)/[`13-protocol-v0.1.md`](13-protocol-v0.1.md) 冻结基线与既有安全边界。
>
> 关联：[`23-realtime-model-integration.md`](23-realtime-model-integration.md)（实时 Provider 桥与适配器）、[`22-full-duplex-video-modality.md`](22-full-duplex-video-modality.md)（视频模态分层）、[`14-requirements-priorities.md`](14-requirements-priorities.md)、[`15-next-phase-requirements-baseline.md`](15-next-phase-requirements-baseline.md)、[`ARCHITECTURE.md`](../../ARCHITECTURE.md)、[`20261223-0035-skydive-daily-use-text-mode.md`](../../histories/2026-12/20261223-0035-skydive-daily-use-text-mode.md)、[`20261223-0105-skydive-full-duplex-audio-and-frame-push.md`](../../histories/2026-12/20261223-0105-skydive-full-duplex-audio-and-frame-push.md)。

---

## 1. 一句话上手

在仓库根目录（Windows，已构建 `dist/windows/amd64/open-computer-use.exe`、同目录 `ocu-native-helper.exe`、`dist/windows/amd64/skydive-agent-host.exe` 与 Electron 依赖）：

```powershell
npm run skydive:daily
# 等价：node scripts\skydive-daily.mjs [options]
```

1. 启动器复用已有 runtime 或自行启动 `runtime serve`，再以 UI-only 日常模式启动 Electron（主窗口可见）。
2. 在窗口顶部“每日助手”面板输入任务，按 **Enter 发送**（Shift+Enter 换行）或点“发送任务”。
3. **首个任务**会懒启动 Go 交互式 host，并弹出原生**采集授权**对话框；允许后开始执行。host 在任务之间保持存活（同一 session/media/backend），所以同一 host 生命周期内只需一次采集授权；host 退出后下次任务会重新启动并再次请求授权。
4. 运行中可点“停止”（或直接关闭窗口退出）。文本模式下等待期间状态显示忙；一次只允许一个活动任务。实时模式提交文本后保持交互，可继续打字或说话。
5. 关闭 Electron 窗口即停止；启动器只清理自己启动的 runtime/Electron，不触碰已有 runtime 与无关进程。

### 启用全双工音轨（可选，需实时 Provider 凭据）

默认启动仍使用 `opencode-go` / `deepseek-v4.1-flash` 文本模型（不支持音轨输入，面板会提示回退到输入框打字）。要启用实时前台与直接音轨：

```powershell
$env:OCU_DAILY_REALTIME_PROVIDER = 'moss-live'   # 或 gemini
$env:OCU_DAILY_REALTIME_AUDIO = '1'
$env:OCU_REALTIME_API_KEY = '<你的实时 Provider 密钥>'   # 或用 OCU_DAILY_REALTIME_CREDENTIAL_ENV 指定其他环境变量名
npm run skydive:daily
```

- 首次仍可先发一条文本任务启动 host 并完成原生采集授权；`CAPABILITIES` 返回 `audioInput:true` 后“开始语音输入”按钮启用。
- 点击“开始语音输入”才请求麦克风权限并开始发送 16 kHz 单声道 PCM16 音轨；再次点击停止。未授权或 Provider 不支持时按钮禁用并提示回退文本输入。
- 模型返回的音频按顺序播放并上报播放回执；`AUDIO_STOP` 会立即停止当前回复播放。
- 实时 Provider 凭据只经子进程环境变量传递，不写入命令行、日志、renderer 或证据；缺失时 host 以脱敏错误 `realtime/credential_missing` 失败，不打印密钥。实时 Provider 的真实网络/设备行为尚未验证（见第 7 节）。

---

## 2. 前提与凭据

- **可执行文件**（未打包，直接运行 dist；不提交）：
  - runtime：`dist/windows/amd64/open-computer-use.exe`（同级必须有 `ocu-native-helper.exe`），可用 `--runtime-exe` 覆盖；
  - host：`dist/windows/amd64/skydive-agent-host.exe`，可用 `--host-exe` 覆盖；
  - Electron：`clients/electron` 下已安装的 Electron，可用 `--electron-exe` 覆盖。
- **文本模型凭据**：`OCU_MODEL_API_KEY` 环境变量优先；否则读取 `~/.local/share/opencode/auth.json` 的 `opencode-go.key`（可用 `--auth-file` 指定其他路径）。密钥仅通过子进程环境传给 Electron/host，**不写入命令行参数、日志、renderer 或证据**；缺失时启动器仍会启动并警告 host 可能报鉴权错误。
- **实时 Provider 凭据**：host 使用 `--realtime-credential-env`（默认 `OCU_REALTIME_API_KEY`）解析；Electron 可经 `OCU_DAILY_REALTIME_CREDENTIAL_ENV` 改为 `MOSS_API_KEY`/`GEMINI_API_KEY` 等。不要把文本模型 key 当作实时 key；两者用途分离。
- **默认模型**：`opencode-go` / `deepseek-v4.1-flash`（与 `agentopenai.DefaultModel`、real-model 脚本默认一致）。该模型返回明文 `reasoning_content`，思维摘要文本可用（H-9 限制仍按模型能力诚实展示），且不支持音轨输入。每步 provider 默认 `max_tokens=32768`（可用 `--max-tokens` / `OCU_DAILY_MAX_TOKENS` 调整）；旧的 4096 上限对 reasoning 模型偏小，推理耗尽后可能返回空 content/tool call。
- **设置页面（模型与 Reasoning）**：在每日助手右上角打开“设置”。模型从列表选择或填写自定义 ID 后手动保存；Reasoning 独立自动保存，不提交未保存的模型选择。偏好写入 Electron `userData/daily-settings.json`，不含密钥。任务运行时禁止切换（`daily/busy`）；空闲时变更会关闭旧 host，下一次任务重新启动并请求采集授权。
- **Reasoning**：默认开启，使用提供方默认行为；关闭请求 `--reasoning-effort none`，实际效果取决于提供方和模型。启动时 `OCU_DAILY_MODEL` 和 `OCU_DAILY_REASONING_EFFORT`（`none`、`low`、`high`、`max`）分别优先于已保存值；手动修改后本次会话以对应设置为准。
- **原生输入（默认）**：未固定窗口且开启自动帧的日常文本助手使用 `--native-input`。模型只看最新主屏图、桌面范围、前台窗口及操作反馈，不调用 `observe_window`。每次只发一个动作：按主屏物理坐标移动、悬停、点击、拖动，或向当前焦点键入文字、按键，也可等待。此模式暂不支持滚轮、批次和 `set_value`。打开尚未运行的程序时，提示词给出明确流程：按 `win+r` 打开 Windows Run（可能弹出原生确认）→ 等新截图确认 Run 对话框 → 分步输入程序名并回车 → 核对新前台/窗口；未知程序名时可用 `shell:AppsFolder` 在可见应用列表中选择。裸 `win`、缺少 `params.key`/`params.text` 或参数类型不符会在 Provider 侧返回可纠正的错误，不记录输入内容。任务栏自动隐藏时只允许悬停底边一次后依据新截图操作，不反复空转；不会通过系统 API 直接还原窗口。
- **输入安全**：运行时与 host 在 v0.2 之外单独协商 `io.opencomputeruse/skydive-native-input/v2`，须同步更新。Native 模式只使用自动截图帧及其绑定的最小桌面安全快照，不调用 `observe`、`observe_window` 或显式 `request_images`，也不遍历 shell 控件树；键盘输入仍依赖 Windows 能提供明确的前台和焦点身份。焦点变动、密码字段、权限不符或无法验证时拒绝。唯一例外是单 Win 修饰键组合（如 `win+r`）在 Win 按下后目标切换到系统 Run 对话框，仍保留派发前焦点校验和 `finally` 释放；普通组合键的中间焦点漂移继续拒绝。Win 组合键沿用原生确认门槛。`OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` 同时禁用该模式的真实键鼠。`daily-host.log` 的 `model_step` 包含 `native_input` 与固定分类 `blocker`。
- **可选控件加速**：在设置勾选“控件加速（Observe）”切回以下控件模式；独立保存，忙时不能切换，空闲切换后下次任务重启 host。`OCU_DAILY_NATIVE_INPUT=1/0` 可覆盖启动偏好；固定窗口、实时音频或关闭自动帧时不传原生标记。

#### 控件加速模式

- **桌面与窗口**：未绑定时桌面只列出 shell 元素和窗口摘要。观察跳过中心被其他窗口遮挡的 shell 元素并报告 `shell_elements_occluded`，派发仍检查前台、命中和身份。画面只覆盖主屏，不能按整个虚拟桌面缩放。桌面点击后先核对发现结果及下一次窗口快照，再使用该窗口的控件。已有前台应用内的预期点击可用 `waitForWindowMs:0` 立即检查；正等待仍允许延迟新窗口优先。复用前台窗口不代表打开了新窗口，也不能证明操作生效。
- **只读窗口选择**：若目标应用已经打开，模型可用 `observe_window` 传入最新桌面快照 ID 和其中列出的普通窗口 ID。进入窗口后可指定当前快照和同一窗口 ID 刷新；无变化刷新计入无进展保护。仅本轮后续观察选择该窗口，不激活、不发送输入，不表示应用已启动。最小化、无效或未列出的目标不适用。屏幕外接矩形内部的显示器空隙也不能作为输入目标。
- **输入目标**：模型调用 `perform_action` / `perform_actions` 可省略 `target.snapshotId`，由提供方适配层按最新观察补全；显式过期 ID 不会被改写。仍需提供控件索引或适用的坐标。运行时协议仍校验快照。v0.2 普通 Enter 可在控件索引变化后按唯一 UIA 身份、窗口和几何信息核验同一控件，发送前还需前台、焦点、密码检查通过。不提供跳过安全校验的开关。
- **诊断**：日常启动器自启的 runtime 在 `runtime.stderr.log` 写入 `action_timing`（预检、派发、总耗时、Enter 是否跨索引匹配）。普通 Native 点击省略 `waitForWindowMs` 时按 0ms 做即时检查；仅预期延迟弹出的新窗口才请求正等待时长。桌面预检及鼠标落点派发都会检查实时命中窗口；点击 Electron 停止浮窗会以 `safety/protected_target` 失败，运行时绝不伪称送达。活动任务未收到 `RESULT` 就关闭时，`daily-host.log` 记录带固定来源的 `task-closed-without-result source=...`；UI 明确提示未收到最终结果、最后输入送达状态未知，应核对目标窗口。退出码 0 不代表任务成功。
- **停止条件**：同一未变化的桌面目标出现两次未开始的 `action/stale_target` 或已派发但未发现窗口（`timed_out` / `no_window_observed`），第三次同目标点击前以 `agent/loop_guard` 停止。换快照、改发现等待时间、插入等待或请求图片不算进展。另对显式取图、工具错误与未开始的失败操作等混合序列计数，累计 3 次提醒、6 次停止；成功选择窗口或有效动作重置，自动帧不计入。不限制正常任务总步数。
- **图像诊断**：界面“更新观察”包含自动刷新和显式取图。交互 host 的 `model_step` 中 `decision=request_images` 才是主动取图决策，`auto_frames`、`explicit_frames` 是本次上下文中的帧数，`attached` 为实际附到请求中的图片数，`last_size` 是最后一帧像素尺寸，并不能证明模型理解了画面。只保留最新一批显式帧，刷新观察时清除，空帧或未附图均明确提示模型。
- **长任务默认不限制步数**：`agentbackend.DefaultMaxSteps=0`、host `--max-steps` 默认 `0`（0 = unlimited）；仍可显式传正数上限。上下文只保留最新 observation（历史 action/result 保留且有界），长任务 prompt 不随步数线性膨胀；循环守卫仅拦截连续重复同一动作（默认 `MaxRepeatedActions=12`，可防止原地打转而非限制任务长度）。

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
| `--max-steps <n>` | 映射 `OCU_DAILY_MAX_STEPS`（0 = unlimited，默认 0；0..100000） |
| `--max-tokens <n>` | 映射 `OCU_DAILY_MAX_TOKENS`（1..1000000；默认 32768） |
| `--frame-push <mode>` | 映射 `OCU_DAILY_FRAME_PUSH`（`off`/`latest`/`window`） |
| `-h` / `--help` | 帮助（不列出语音/实时参数；实时配置用环境变量） |

Electron 侧还识别 `OCU_DAILY_INSTRUCTIONS`、`OCU_DAILY_MAX_STEPS`（默认不设置即交给 host 默认 0 = unlimited；显式 `0` 同样表示不限制）、`OCU_DAILY_MAX_TOKENS`、`OCU_DAILY_REALTIME_PROVIDER`、`OCU_DAILY_REALTIME_MODEL`、`OCU_DAILY_REALTIME_ENDPOINT`、`OCU_DAILY_REALTIME_CREDENTIAL_ENV` 与 `OCU_DAILY_REALTIME_AUDIO`（`1` 时传 `--realtime-audio`）。Electron 主进程把 `OCU_DAILY_*` 环境变量改写为 host 参数；`OCU_DAILY_ENABLED=1` 或 `OCU_DAILY_HOST_EXE` 设置时日常模式才启用，否则面板隐藏、既有 UI/测试不变。

**生命周期**：若 `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json` 已存在，启动器复用该 runtime 并在退出时保持其运行；否则启动自有 `runtime serve`（等待 endpoint 最多 15s），在 Electron 退出或启动器被中断时仅停止自有 runtime。启动器不创建测试 fixture、`protected-targets.json` 或对话框 driver。启动 Electron 时**不能传 `windowsHide: true`**：Windows 上它会把 `STARTUPINFO SW_HIDE` 传给 Electron，导致主 `BrowserWindow` 在 `ready-to-show` 调用 `show()` 后仍不可见；当前启动器显式使用 `windowsHide: false`。

---

## 4. UI 行为（Electron 参考宿主）

- 默认隐藏的 `#daily-panel`：`#daily-capability`（provider/model、当前为文本输入模式或全双工音轨模式）、`#daily-voice-toggle`（开始/停止语音输入）、`#daily-voice-status`（能力/回退/录音状态）、任务输入框（多行文本，Enter 发送、Shift+Enter 换行，最长 8000 runes）、`#daily-submit`（发送任务）、`#daily-stop`（停止）、`#daily-status`（空闲/提交中/运行中/实时会话进行中等）、`#daily-result`（有界结果）、`#daily-transcript`（有界事件/结果记录）。
- **能力路由**：只有 `CAPABILITIES.audioInput === true` 时启用语音按钮并允许麦克风；否则显示“当前模型不支持音轨输入，已回退到输入框打字输入”，文本输入始终可用。不自动开启麦克风，只有用户显式点击“开始语音输入”才请求权限。
- **语音输入**：`getUserMedia({audio:true})` → 16 kHz `AudioContext` → 2048 帧 `ScriptProcessorNode`（CSP `worker-src 'none'`，不使用 AudioWorklet）→ Float32 转 PCM16 LE 单声道 base64（单帧 ≤64 KiB）→ 窄 preload IPC 写入 host stdin `{"type":"audio",...}`。停止时停止轨道、断开节点、关闭上下文并撤销主进程麦克风授权。
- **音频输出**：解析 host `AUDIO` 行的 PCM16 base64，按 `sampleRateHz` 创建 `AudioBuffer` 顺序播放；`chunk` 播完上报 `playback`，`AUDIO_STOP` 停止匹配回复并上报 `stopped`。播放失败不影响文本 UI。
- **实时事件**：`REALTIME_EVENT` 的助手/用户转写与错误进入有界 transcript；文本模式 `EVENT`/`RESULT` 行为不变。host 退出时清理录音与播放、撤销麦克风授权并重置能力/忙状态。
- `#daily-settings-panel` 通过窄 IPC `skydive:daily:get-settings`、`skydive:daily:set-model`、`skydive:daily:set-reasoning` 读写偏好；preload 暴露 `getDailySettings()`、`setDailyModel(model)` 和 `setDailyReasoning(enabled)`，不读取或写入凭据。
- 主进程职责：首次提交或语音启动时懒启动 `skydive-agent-host --interactive`；解析 `CAPABILITIES`/`EVENT`/`RESULT`/`REALTIME_EVENT`/`AUDIO`/`AUDIO_STOP` 行协议（有界/清洗）；文本模式一次一个活动任务，实时模式提交后保持交互；取消写入 `cancel`；退出时写 `quit` 后有限时间强杀；host 退出后清除能力/忙状态，下次提交重新拉起。preload 仅暴露窄方法 `getDailyState`/`submitDailyTask`/`cancelDailyTask`/`getDailySettings`/`setDailyModel`/`startDailyVoice`/`stopDailyVoice`/`sendDailyVoicePcm`/`reportDailyPlayback`/`onDailyEvent`。
- **诊断日志**：启动器把日志目录经 `OCU_DAILY_LOG_DIR` 传给 Electron；主进程把脱敏后的 host 事件（含实时 `action_started`/`action_finished`、回合结束的 `provider_step`/`action_latency`/`turn_metrics`/`turn_failed`）、结果摘要（`ok`/`errorCode`/`errorMessage`/`state`/`turnStatus`/`usage`/`metrics`，不含 `finalAnswer`）、错误、能力与 host-exit 写入 `<日志目录>/daily-host.log`；日志追加串行化，保持快速连续事件顺序。`action_started`/`action_finished` 在每个动作提交前与解析后立即输出，包含 `step`/`action_id`/`type`/`target_kind`/`target`/`params`/`batch`（`target` 仅含 `kind`/`snapshot`/`elementIndex`/`x`/`y` 等安全定位字段，`params` 仅含白名单结构字段与 `text_len`/`value_len`/`key_len` 或命名键/组合键，不含输入文本、原始单键字符或 observation 内容）；`action_latency` 同样附带这些摘要与 `status`/`delivery`/`error_code`/`error_message`/`window_discovery`/`bound_window_id`/耗时。Provider 空响应错误会附带 `finish_reason`、`stream_done`、content/reasoning 计数与 token 用量；`agent/action_delivery_unknown` 会附带 action 的 `status`/`delivery`/`code`/`message` 以及 runtime 后端错误详情。
- **麦克风权限边界**：默认拒绝所有权限；仅当日常模式启用、显式 `voice-start` 已获 `audioInput:true` 授权、请求来自主窗口 renderer 且媒体类型仅为 `audio` 时允许 `media`；voice-stop、host-exit、窗口关闭、退出时撤销。
- 既有的采集指示器、原生授权/受保护目标确认、overlay 状态与停止 pill 继续沿用；日常面板不绕过确认、不新增 OS 输入通道。

---

## 5. 架构与 host 行协议

```text
Electron main (daily mode)
  ├─ 懒启动 skydive-agent-host --interactive [--realtime-provider moss-live|gemini --realtime-audio ...]
  │    （文本/实时凭据仅经子进程 env）
  ├─ stdin JSON lines:
  │    {"type":"task","task":"..."} | {"type":"text","text":"..."}
  │    {"type":"audio","pcmBase64":"..."}          （16 kHz 单声道 PCM16，≤64 KiB）
  │    {"type":"playback","kind":"chunk|completed|stopped",...}
  │    {"type":"cancel"} | {"type":"quit"}（或 EOF）
  └─ stdout lines:
       CAPABILITIES <json> / EVENT ready|submitted|cancel_requested|idle
       RESULT <单行 hostResult JSON>（文本任务/错误；忙时 host/busy）
       REALTIME_EVENT <json> / AUDIO <json> / AUDIO_STOP <json>（实时模式）
Go interactive host（cmd/skydive-agent-host --interactive，modes.go / modes_realtime.go）
  ├─ 文本模式：保持 runtime session / media / backend 跨任务存活
  └─ 实时模式：realtimelink.Bridge + 既有 agentbackend 作为 BackendTaskOperator
       前台事件/工具调用走 Provider 桥；工具任务仍由后台 backend/agentopenai 执行
  清理时关闭 bridge/operator、backend/状态/回复 goroutine、overlay clear、media.stop、session.stop；
  一次性 --task 行为不变
既有 runtime serve + native helper + agentbackend/agentopenai + runtimeadapters
```

- 文本模式 `CAPABILITIES`：`textInput:true`、`audioInput:false`、`audioOutput:false`、`transport:"text"`、`provider`、`model`、`realtime:false`。
- 实时模式 `CAPABILITIES`：`textInput:true`、`transport:"realtime"`、`realtime:true`、`provider`、`model`、`status`/`reason`，以及 Provider 声明的 `audioInput`/`audioOutput`；能力不升级为 `available`（真实 provider 未验证）。
- `REALTIME_EVENT` 仅含脱敏后的 `kind`/`callId`/`name`/`text`/`errorCode`/`usage`/`mode`/`readOnly`，不包含原始工具 Args；`AUDIO` 含 `dataBase64`/`sampleRateHz`/`channels`/`format`/`runId`/`turnId`/`chunkId`/`durationMs`；`AUDIO_STOP` 含 `runId`/`turnId`/`reason`。
- 任务输入经 trim、非空、≤8000 runes 校验；音频命令 base64 解码后 ≤64 KiB；播放回执与音频格式严格校验；`host/busy` 表示文本模式已有活动任务。`--realtime-provider` 仅支持 `moss-live`/`gemini` 且要求 `--interactive`，`--realtime-audio` 要求配置 provider；不支持的 flag 组合以 exit 2 拒绝。
- 既有安全边界不变：单执行器、受保护目标确认、采集授权、overlay 排除、无默认落盘、v0.1/legacy 零回归。半双工 L1 自动推送帧仍按每步临时上下文工作（见 [`20261223-0105-skydive-full-duplex-audio-and-frame-push.md`](../../histories/2026-12/20261223-0105-skydive-full-duplex-audio-and-frame-push.md) 中的 `MaxBytes`/去重优化）。

---

## 6. 测试、证据与验证

- **日常 E2E**：`node scripts/tests/skydive/daily-use.mjs --mode stub|real [--out <dir>] [--host-exe <path>] [--task <text>] [--instructions <text>] [--model <id>] [--provider <id>] ...`（runtime + WPF fixture + UI-only Electron 日常面板 + 交互 host）。
  - stub 模式（无真实 key）：两个顺序任务 `DAILY_STUB_ONE_OK`/`DAILY_STUB_TWO_OK`，证明 host/session/media 复用与单次采集授权。
  - real 模式：使用本地持久化 auth key 与默认模型，执行只读前台窗口标题任务。
- 2026-12-23 00:35 文本路径真实证据（仓库外 `skydive-test/`，不提交；仅相对名）：`daily-use-stub-20261223-003032`（`passed=true`，两顺序任务复用 host/session/media、consent driver 0、清理 OK）、`daily-use-real-20261223-003058`（`passed=true`，结果 `OCU Daily Use Fixture`，能力 `opencode-go / subq-savant-1.4-free` 文本模式，证据无密钥）、`real-model-regression-20261223-003147`（既有一次性 `real-model.mjs` 回归 `passed=true`）、`daily-launcher-20261223-003136`（启动器 smoke）。
- 2026-12-23 01:05 本轮验证：
  - Go：`gofmt` clean、`go vet ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；全量 `go test ./... -count=1 -timeout 300s` exit 0。
  - Node：`node --check` main/preload/renderer/daily 模块/启动器/测试文件 exit 0；`node --test scripts/node-repl/*.test.mjs` **153/153 通过**。
  - 启动器窗口修复 smoke：真实启动 `node scripts/skydive-daily.mjs` 后检测到原生窗口 `visible=true`；发送 `WM_CLOSE` 后启动器 exit 0、自有 runtime 停止、`endpoint.json` 消失、无残留 Electron/runtime。
- 2026-12-23 01:25 追加验证（max_tokens 提升 + 诊断日志 + 新版 dist 重建）：
  - 源码：`DefaultMaxTokens=32768`（`--max-tokens` / `OCU_DAILY_MAX_TOKENS`，1..1000000）；`agentopenai` 空响应错误附 `finish_reason`/`stream_done`/reasoning/token 元数据；`agentbackend`/`runtimecmd` 保留 `action_delivery_unknown` 底层状态/错误详情；Electron 写 `<日志目录>/daily-host.log`。
  - 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,181,248 字节，2026-12-23 10:45:28）与 `dist/windows/amd64/open-computer-use.exe`（12,559,872 字节，2026-12-23 10:45:31；版本 1.1.7）；`ocu-native-helper.exe` 未改。未更新 npm/全局安装。
  - 2026-12-23 10:48 追加修复：provider HTTP 超时 120s→300s 并报告超时详情；上下文仅保留最新 observation（避免长任务 input tokens 膨胀到 15 万+）；桌面元素匹配允许 shell 元素索引漂移下的唯一稳定身份匹配；`action_latency` 日志增加 `target_kind`/`error_message`。新版 stub 日常 E2E `daily-newbuild3-20261223-104540` `passed=true`。
  - 验证：`go vet ./...`、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`、legacy `TestLegacyMCP` 通过；Node 153/153、`node --check` 改动文件 exit 0；`skydive-agent-host.exe --help` 显示 `-max-tokens`，`--max-tokens 0` exit 2；`open-computer-use.exe --version` 为 `1.1.7`。
  - 新版 stub 日常 E2E：`daily-newbuild-stub2-20261223-012646` `passed=true failedChecks=[]`（两顺序任务复用 host/session/media、单次授权、清理 OK；首次 `daily-newbuild-stub-20261223-012448` 因原生授权对话框竞态 `media/denied` 失败，重跑通过，属既有测试竞态）。
  - 新版启动器 smoke：窗口 `visible=true`，`WM_CLOSE` 后 exit 0、endpoint 清理、无残留 Electron/runtime。
  - `git diff --check` exit 0，密钥/绝对路径扫描 clean。
- 2026-12-23 11:26 长任务默认不限制步数 + 长任务优化：
  - 源码：`agentbackend.DefaultMaxSteps=0`（0 = unlimited，正数显式上限仍生效）、host `--max-steps` 默认 0、启动器新增 `--max-steps`（0..100000，映射 `OCU_DAILY_MAX_STEPS`）；`DefaultMaxRepeatedActions=4→12`（仅防连续重复同一动作，不限制任务长度）；单动作 `ActionResult` 历史不再保留旧 observation 指针，敏感值脱敏列表上限 256→1024；`real-model.mjs` 允许 `--max-steps 0`。
  - 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,182,272 字节，2026-12-23 11:24:56）与 `dist/windows/amd64/open-computer-use.exe`（12,559,872 字节，2026-12-23 11:24:59；版本 1.1.7）；`ocu-native-helper.exe` 未改。未更新 npm/全局安装。
  - 验证：`gofmt` clean；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过；Node `node --test scripts/node-repl/*.test.mjs` 153/153、`node --check` 改动文件 exit 0；新增 Go 测试覆盖默认 15 步任务、8 次重复 wait、最新 observation 保留与旧 observation 指针清理。
  - 新版 stub 日常 E2E（显式 `--max-steps 0`）：`daily-longtask-20261223-112530` `passed=true failedChecks=[]`（两顺序任务复用 host/session/media、单次授权、清理 OK）；启动器 `--help` 显示 `--max-steps`，`--max-steps -1` 按预期拒绝（exit 1）。
  - 重建前已对运行中的旧实例发送 `WM_CLOSE`，确认启动器/Electron/host/runtime 退出且 `endpoint.json` 清理；测试后无残留自有进程。
- 2026-12-23 12:30 LLM 动作实时诊断日志：
  - 新增 `OnAction` 生命周期回调与 `EVENT action_started` / `EVENT action_finished`：在动作提交前与解析后立即输出 `step`/`action_id`/`type`/`target_kind`/`target`/`params`/`batch`/`status`/`delivery`/`error_code`/`error_message`/耗时；`target`/`params` 仅含白名单结构字段与 `text_len`/`value_len`/`key_len`（命名键/组合键除外），不记录输入文本、原始单键字符或 observation 内容。回合结束的 `action_latency` 同步追加这些摘要。
  - 修复连续相同失败 `error_message` 被自身脱敏为 `[REDACTED]`（不再把上一条 error message 加入敏感值列表；输入/观察/动作参数中的敏感文本仍会脱敏）；Electron `appendDailyHostLog` 串行写入 `daily-host.log`，保持事件顺序。
  - 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,203,264 字节，2026-12-23 12:29:37）；`open-computer-use.exe` 与 `ocu-native-helper.exe` 未改。当前用户日常实例仍在运行长任务，因此将旧 host 文件重命名为 `skydive-agent-host.exe.old` 后替换新文件（运行中的进程继续使用旧映像；实例退出后可删除 `.old`）。
  - 验证：`gofmt` clean；`go vet ./...` exit 0；`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过；legacy `TestLegacyMCP` 通过；Node `node --test scripts/node-repl/*.test.mjs` 153/153、`node --check clients/electron/src/main.js` exit 0；新增 `action_trace_test.go` 与 `action_log_test.go`（含 OnAction→EVENT 实时输出集成测试）。本轮未运行会抢前台/复用 runtime endpoint 的 GUI stub E2E（避免干扰当前运行中的长任务）。
- 2026-12-23 12:42 修复停止后模型状态/采集指示不消失：
  - stop pill 点击在每日模式下等待 host 退出并清空模型状态/消息 overlay、stop pill、capture indicator；每日面板停止在文本模式先发 `ui.stop` 停止 media 再结束 host（实时模式仍只 cancel 保留媒体/音轨）；`ui.chrome stop.visible=false` 同步销毁 capture indicator；`host-exit` 统一清理 overlay/indicator；新增 `shutdownAndWait` 等待 host 退出避免下一次任务与旧 session 清理竞态。
  - 仅改 Electron 源码/测试，未重建 Go 二进制（`skydive-agent-host.exe` 仍为 12:29:37 版本 8,203,264 字节；`open-computer-use.exe` 未改）；旧实例已关闭并删除 `skydive-agent-host.exe.old`。
  - 验证：`node --check clients/electron/src/main.js`、`host-controller.mjs` exit 0；Node `node --test scripts/node-repl/*.test.mjs` **155/155**；新版 stub 日常 E2E `daily-stopfixed2-20261223-123951` `passed=true failedChecks=[]`。
- 2026-12-23 12:50 默认启动模型改为 DeepSeek V4.1 Flash：
  - `agentopenai.DefaultModel`、`real-model.mjs`、`real-model-overlay-reply.mjs` 默认改为 `deepseek-v4.1-flash`；host `--model` 默认跟随；更新 `24-daily-use.md` 与 `scripts/tests/skydive/README.md` 当前默认文案（明文 reasoning，思维摘要可用）。
  - 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,203,264 字节，2026-12-23 12:46:40）；`open-computer-use.exe` 与 `ocu-native-helper.exe` 未改。
  - 验证：`gofmt` clean、`go vet ./...`、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`、legacy `TestLegacyMCP` 通过；Node 155/155、`node --check` 两个 real-model 脚本 exit 0；`skydive-agent-host.exe --help` 显示 `-model` 默认 `deepseek-v4.1-flash`；真实日常 E2E（默认模型）`daily-deepseek-default2-20261223-124742` `passed=true failedChecks=[]`（能力 `opencode-go / deepseek-v4.1-flash`，结果 `OCU Daily Use Fixture`，清理 OK、无密钥）。
- 2026-12-23 12:55 设置页面（Agent 模型选择）：
  - 新增 Electron 设置页（`#daily-settings-panel`）、preload `getDailySettings()`/`setDailyModel(model)`、main IPC `skydive:daily:get-settings`/`skydive:daily:set-model`；模型列表含 33 个 OpenCode Go 模型选项并支持自定义 ID；保存至 `userData/daily-settings.json`（仅模型 ID）；空闲时切换模型会关闭旧 host，下次任务按新模型启动；任务运行中返回 `daily/busy`。
  - 仅改 Electron 源码/测试，未重建 Go 二进制（`skydive-agent-host.exe` 仍为 12:46:40 的 8,203,264 字节版本）。
  - 验证：Node `node --test scripts/node-repl/*.test.mjs` **157/157**、`node --check` main/preload/renderer/daily-model exit 0；stub 日常 E2E `daily-settings-smoke-20261223-125211` `passed=true failedChecks=[]`；独立设置页 UI smoke 验证设置页打开/模型下拉 34 项（33 模型 + 自定义）/默认选中 `deepseek-v4.1-flash`/保存 `glm-5.4` 与自定义 `custom-model-x` 持久化到 `daily-settings.json`/关闭返回每日面板（测试后已删除临时设置文件恢复用户配置）。
- 2026-12-23 13:15 修复 `agent/invalid_image_request`、空转动作与最小 agent 上下文：
  - `request_images`：provider 解析阶段校验/归一化——`latest` count>1（≤8）归一为 `last_n`，`window` 禁止 count，校验 windowMs/endMs/maxFrames 与 count 范围；非法参数转为 ToolError 让模型纠正，不再整轮失败（backend 仍保留严格校验）。
  - 空转动作：`runtimeadapters` 解析 `action.result` 的 `windowDiscovery`/`boundWindowId` 并传入 `agentbackend.ActionResult`；provider 在 `action_result` 上下文渲染 `windowDiscovery={status,...}` 与 `boundWindowId`，系统提示明确据此判断点击是否真的打开/激活窗口且不要重复无效点击；provider 在解析 `perform_action`/`perform_actions` 时校验 action 类型与 target kind（`type_text`/`press_key`/`set_value`/`scroll` 必须 `element`，`hover`/`drag`/`move` 必须 `desktopPoint`/`desktopElement`，`wait` 不能带 target），非法调用返回 ToolError；`agentbackend` 补齐 `hover`/`move` action 类型校验。
  - 上下文构建：桌面 observation 在已有 `elements` JSON 时不再重复渲染由同一批 shell 元素派生的 `text:` 行（窗口 observation 仍保留带 value 的 text 行）；系统提示补充历史 action 的旧 snapshotId 不可用于 targeting、窗口文本行 vs 桌面 elements JSON、windowDiscovery 解读与 target kind 规则。
  - 重建 ignored `dist/windows/amd64/skydive-agent-host.exe`（8,220,672 字节，2026-12-23 13:13:37）；`open-computer-use.exe` 与 `ocu-native-helper.exe` 未改。
  - 验证：`gofmt` clean、`go vet ./...`、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`、legacy `TestLegacyMCP` 通过；Node 157/157；真实日常 E2E（默认模型）`daily-context-fix2-20261223-131343` `passed=true failedChecks=[]`。
- **未运行/未验证**：真实模型/真实 MOSS-Live/Gemini 网络会话与真实麦克风/扬声器；真实音频设备 E2E；`go test -race`（CGO disabled）；交互式 CI。

---

## 7. 范围与限制（诚实边界）

- **默认仍为文本路径**：默认模型 `opencode-go / deepseek-v4.1-flash` 仅文本；全双工/音轨输入需配置 `OCU_DAILY_REALTIME_PROVIDER=moss-live|gemini`、`OCU_DAILY_REALTIME_AUDIO=1` 与实时凭据。能力按 `CAPABILITIES` 声明，不支持时自动回退文本输入。
- **实时 Provider 未做真实网络验证**：适配器与 host/Electron 接线仅通过本地单测/静态检查；MOSS/Gemini 真实握手、音频格式、播放回执与计费行为未验证，能力不报 `available`。真实 Provider 需要网络与独立密钥，密钥不入 git/日志/证据。
- **音频范围**：Electron 侧直接音轨为 16 kHz 单声道 PCM16 输入（单帧 ≤64 KiB）与 Provider 返回 PCM16 输出顺序播放；未接入系统 WASAPI 原生采集/播放、未接入视频上行 fan-out；MOSS 输出 48 kHz、Gemini 输出 24 kHz 由适配器声明，播放器按 chunk 的 `sampleRateHz` 解码。
- **未打包**：不提供安装器、签名、自动更新或桌面快捷方式；直接运行 dist 可执行文件与 Electron 依赖。
- 首次任务需要原生采集授权；host 退出/重启后再次授权。真实日常测试仍是文本只读标题任务，未覆盖受保护目标确认路径（既有 E2E 覆盖）。
- 默认模型 `deepseek-v4.1-flash` 返回明文 reasoning，思维摘要可按策略展示；真实模型/网络依赖用户本地凭据（不入 git）。
- 交互式 CI 未建立；`runtime.ps1` 未改、v0.1/legacy 行为不变；`dist/windows/amd64/skydive-agent-host.exe` 与 `open-computer-use.exe` 已按当前源码重建（ignored，不提交），`ocu-native-helper.exe` 未改。
