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
- **设置页面（模型、Reasoning、完整推理文本日志、安全守卫、输入模式与应用快捷启动）**：在每日助手右上角打开“设置”。模型从列表选择或填写自定义 ID 后手动保存；Reasoning、安全守卫总开关与原生输入开关独立自动保存，不提交未保存的模型选择；应用快捷启动规则通过结构化列表（应用名称、组合键、可选备注）手动保存。偏好写入 Electron `userData/daily-settings.json`，不含密钥；快捷规则字段 `appShortcuts` 默认空数组，旧设置文件保留原模型/Reasoning/输入模式/安全守卫并回退为空列表/默认开启。任务运行时禁止切换（`daily/busy`）；空闲时变更会关闭旧 host，下一次任务重新启动并请求采集授权。
- **安全守卫总开关（默认开启，全部安全门控）**：`daily-settings.json` 的 `safetyGuards` 默认 `true`；设置页 `#daily-safety-guards-toggle` 默认勾选，关闭后显示高风险警告。开关经 sender 校验的 `skydive:daily:set-safety-guards` IPC 持久化，preload 暴露 `setDailySafetyGuards(enabled)`；空闲保存后关闭旧 host，并向当前 runtime 发送 authenticated UI RPC `ui.setSafetyGuards {version:1,enabled}`（launcher 启动时也会按设置向 runtime 传 `OCU_SAFETY_GUARDS=0|1`、向 Electron 传 `OCU_DAILY_SAFETY_GUARDS=0|1`；host 接收 `--safety-guards=false`）。**关闭后以下安全门控全部失效**：采集授权（runtime 自动 grant，不发 `ui.captureConsent`；Electron daily captureConsent 亦自动 allow）、受保护目标/高危按键确认（Electron daily confirm 亦自动 allow）、密码字段拒绝、UIPI/管理员完整性/提权目标拒绝、受保护 stop overlay/自身窗口保护、前台/焦点/快照/目标/几何新鲜度校验、PowerShell focused/desktop/realtime_action 对应安全拒绝、provider stale observation/frame/target 校验、backend 循环守卫/失败动作守卫/混合进度守卫/tool_error 守卫。**警告**：关闭后模型可直接操作受保护或提权目标、可能点击停止浮层，且采集指示可能不可用；OS 权限/安全桌面等系统级限制仍可能生效。默认开启时所有原有安全边界保持不变。守卫关闭时 Native 桌面点击与 focused 输入走零预检快速路径：跳过动作前实时桌面/焦点回读、目标/命中/UIPI/受保护目标预检与 PowerShell preflight，直接派发输入（仍保留格式/尺寸等功能前提、动作 ID/结果语义、真实 OS 失败与 `finally` 按键释放）；守卫开启时的预检与拒绝流程保持不变。
- **应用快捷启动规则（本机环境提示词）**：最多 32 条；应用名称 1–64 字符、备注最多 120 字符，均拒绝控制字符；组合键仅接受 Go/PowerShell runtime 支持的语法：至少一个 `ctrl`/`alt`/`shift` 修饰键（不可重复）加一个受支持的按键（如 `ctrl+alt+e`），或精确的 `win+r`（仅作为 Windows Run 回退的焦点例外）；自定义应用快捷启动请勿使用 Win 修饰键，其他含 `win` 的组合键一律拒绝，不描述为可启动应用的允许快捷方式（除非另有受保护确认范围）。保存时规范化大小写和修饰键顺序，拒绝裸修饰键与 `ctrl+alt+delete`。规则只作为带分隔符的 JSON 数据块追加到 `OCU_DAILY_INSTRUCTIONS`，不改写已有环境提示词；合并后总长度超过 host 参数上限 4096 字符时拒绝保存（`daily/instructions-too-long`）。原生输入模式下模型按匹配规则先发送单个 `press_key`（`target:{"kind":"focused"}`）并核对新的截图/前台窗口，只打开或激活应用、不代表任务成功；未匹配或核对失败时优先使用 Windows Search（`win+q`，等待搜索面板新截图后输入应用名并回车或点击可见结果），仅当已知可执行名或 `shell:AppsFolder` 时才回退 Windows Run（`win+r`），禁止使用 shell/启动工具或未核对即宣称成功。`win+q`/`win+s`/`win+r` 都是系统内置焦点过渡键，不是可配置的自定义应用快捷键；自定义规则仍拒绝 Win 修饰键。
- **Reasoning**：默认开启，使用提供方默认行为；关闭请求 `--reasoning-effort none`，实际效果取决于提供方和模型。启动时 `OCU_DAILY_MODEL` 和 `OCU_DAILY_REASONING_EFFORT`（`none`、`low`、`high`、`max`）分别优先于已保存值；手动修改后本次会话以对应设置为准。
- **完整推理文本侧车日志（默认关闭，敏感调试）**：设置页可选开启“保存完整推理文本到本地侧车日志”，偏好保存到 `daily-settings.json` 的 `reasoningLog`（缺省/非法值均为关闭），任务忙时拒绝修改（`daily/busy`），空闲切换后关闭旧 host、下次任务启动生效。仅当开启且 Reasoning 未关闭时，Provider 把实际返回的非空明文 `delta.reasoning_content` 分块以时间戳和请求 step 边界追加到独立文件 `daily-reasoning.log`（不写 `daily-host.log`）；不记录 `reasoning_details`（加密/不透明）、提示词、截图、动作参数、API 请求体或凭据，写入前调用 `agentbackend.RedactString` 脱敏已注册凭据和常见凭据正则。文件可能包含个人/任务/界面文本，属于敏感本地调试日志，请勿分享。写入串行化且 best-effort；单分块 ≤8 KiB、单 provider 请求 ≤256 KiB、文件下次写入超过 5 MiB 时截断重置。路径取现有 `OCU_DAILY_LOG_DIR/daily-reasoning.log`（不硬编码系统路径），文件以 0600 创建（Windows best-effort）；`reasoning_effort=none` 时即使开启也不写任何内容。
- **原生输入（默认）**：未固定窗口且开启自动帧的日常文本助手使用 `--native-input`。模型以最新主屏截图、最新桌面范围与前台窗口为唯一 targeting 依据，并接收历史上下文与操作反馈，不调用 `observe_window`。每次只发一个动作：按主屏物理坐标移动、悬停、点击、拖动，或向当前焦点键入文字、按键，也可等待。此模式暂不支持滚轮、批次和 `set_value`。上下文保留最新 observation 与最近最多 24 个非 stale 历史 observation/screenshot（`observation_history`，标记为 HISTORY ONLY，仅用于阅读变化/记忆，禁止用其 snapshotId 或坐标 targeting 或参与校验）；上下文项上限 512，文本与图片按时间顺序交错；图片总预算 32 MiB，当前帧/最新截图优先预留，历史截图按新→旧附加。模型在每次 `perform_action` 返回 `screenSummary`（1–3 句当前截图摘要；Provider/后端脱敏并截断至 600 runes 存入当前 observation 的 `Summary`，随 `observation_history` 保留，当前/历史上下文渲染 `screenSummary:`，历史截图仍保留用于视觉回忆；模型某步遗漏摘要时用当前前台窗口元数据生成简短兜底摘要），历史无需反复重读旧图。鼠标支持 `double_click` 动作类型（归一化为 click + `clickCount:2`）在单次动作中发送真实双击，提示词与 schema 明确要求禁止用两次单独单击代替双击；键盘组合键支持空格/常见标点键名与别名，并在修饰键与基键间加入 15ms 注入间隔；`win+q` 未显示搜索面板时可尝试 `win+s`，再回退 `win+r`。打开尚未运行的程序时：先匹配本机已配置应用快捷规则；否则优先 `press_key` 发送 `win+q` 打开 Windows Search，等新截图确认搜索面板后 `type_text` 应用名、等待结果并回车或点击可见结果；仅当已知可执行名或 `shell:AppsFolder` 时才回退 `win+r` Windows Run（可能弹出原生确认，等新截图确认 Run 对话框后分步输入并回车）。裸 `win`、缺少 `params.key`/`params.text` 或非法 target 会在 Provider 侧返回可纠正的 `tool_error`（附精确 JSON shape 提示与仅含字段名/类型的安全 shape 摘要），不记录原始参数值或输入文本；Native `target` schema 扁平化为 `required:[kind,x,y]`（`kind=focused` 时 x/y 忽略）以避免模型在条件 schema 下偶发漏发坐标。`press_key`/`type_text` 省略 `target` 时规范化为 `focused`；数字/整数字符串、小数坐标取整、大小写 target 键、扁平坐标/`params.x`/`params.y`/`params.toX`/`params.toY`、`params.text` 内嵌 JSON、嵌套 `action`/`params` 包装与可明确推断的缺失 `type` 会规范化，缺失或矛盾/不安全的调用仍拒绝。若相同错误/画面/动作重复，不要原样重试（例如关闭错误框后改走其他方法或诚实结束），禁止 Enter 循环。任务栏自动隐藏时只允许悬停底边一次后依据新截图操作，不反复空转；不会通过系统 API 直接还原窗口。
- **输入安全**：运行时与 host 在 v0.2 之外单独协商 `io.opencomputeruse/skydive-native-input/v2`，须同步更新。Native 模式只使用自动截图帧及其绑定的最小桌面安全快照，不调用 `observe`、`observe_window` 或显式 `request_images`，也不遍历 shell 控件树；键盘输入仍依赖 Windows 能提供明确的前台和焦点身份。焦点变动、密码字段、权限不符或无法验证时拒绝。唯一例外是单 Win 修饰键的精确系统组合 `win+q`（Windows Search）、`win+s`（Windows Search）与 `win+r`（Windows Run）：Win 按下后目标会切换到系统 UI，仍保留派发前焦点校验和 `finally` 释放；普通组合键的中间焦点漂移继续拒绝。Win 组合键沿用原生确认门槛。`OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` 同时禁用该模式的真实键鼠。`daily-host.log` 的 `model_step` 包含 `native_input` 与固定分类 `blocker`。
- **可选控件加速**：在设置勾选“控件加速（Observe）”切回以下控件模式；独立保存，忙时不能切换，空闲切换后下次任务重启 host。`OCU_DAILY_NATIVE_INPUT=1/0` 可覆盖启动偏好；固定窗口、实时音频或关闭自动帧时不传原生标记。

#### 控件加速模式

- **桌面与窗口**：未绑定时桌面只列出 shell 元素和窗口摘要。观察跳过中心被其他窗口遮挡的 shell 元素并报告 `shell_elements_occluded`，派发仍检查前台、命中和身份。画面只覆盖主屏，不能按整个虚拟桌面缩放。桌面点击后先核对发现结果及下一次窗口快照，再使用该窗口的控件。已有前台应用内的预期点击可用 `waitForWindowMs:0` 立即检查；正等待仍允许延迟新窗口优先。复用前台窗口不代表打开了新窗口，也不能证明操作生效。
- **只读窗口选择**：若目标应用已经打开，模型可用 `observe_window` 传入最新桌面快照 ID 和其中列出的普通窗口 ID。进入窗口后可指定当前快照和同一窗口 ID 刷新；无变化刷新计入无进展保护。仅本轮后续观察选择该窗口，不激活、不发送输入，不表示应用已启动。最小化、无效或未列出的目标不适用。屏幕外接矩形内部的显示器空隙也不能作为输入目标。
- **输入目标**：模型调用 `perform_action` / `perform_actions` 可省略 `target.snapshotId`，由提供方适配层按最新观察补全；显式过期 ID 不会被改写。仍需提供控件索引或适用的坐标。运行时协议仍校验快照。v0.2 普通 Enter 可在控件索引变化后按唯一 UIA 身份、窗口和几何信息核验同一控件，发送前还需前台、焦点、密码检查通过。默认安全守卫开启时不跳过这些校验；daily `safetyGuards` 总开关（第 2 节）显式关闭时才走零预检快速路径。
- **诊断**：日常启动器自启的 runtime 在 `runtime.stderr.log` 写入 `action_timing`（预检、派发、总耗时、Enter 是否跨索引匹配）。普通 Native 点击省略 `waitForWindowMs` 时按 0ms 做即时检查；仅预期延迟弹出的新窗口才请求正等待时长。桌面预检及鼠标落点派发都会检查实时命中窗口；点击 Electron 停止浮窗会以 `safety/protected_target` 失败，运行时绝不伪称送达。活动任务未收到 `RESULT` 就关闭时，`daily-host.log` 记录带固定来源的 `task-closed-without-result source=...`；UI 明确提示未收到最终结果、最后输入送达状态未知，应核对目标窗口。退出码 0 不代表任务成功。
- **停止条件**：同一未变化的桌面目标出现两次未开始的 `action/stale_target` 或已派发但未发现窗口（`timed_out` / `no_window_observed`），第三次同目标点击前以 `agent/loop_guard` 停止。换快照、改发现等待时间、插入等待或请求图片不算进展。另对显式取图、工具错误与未开始的失败操作等混合序列计数，累计 3 次提醒、6 次停止；成功选择窗口或有效动作重置，自动帧不计入。不限制正常任务总步数。
- **图像诊断**：界面“更新观察”包含自动刷新和显式取图。交互 host 的 `model_step` 中 `decision=request_images` 才是主动取图决策，`auto_frames`、`explicit_frames` 是本次上下文中的帧数，`attached` 为实际附到请求中的图片数，`last_size` 是最后一帧像素尺寸，并不能证明模型理解了画面。只保留最新一批显式帧，刷新观察时清除，空帧或未附图均明确提示模型。
- **长任务默认不限制步数**：`agentbackend.DefaultMaxSteps=0`、host `--max-steps` 默认 `0`（0 = unlimited）；仍可显式传正数上限。上下文保留最新 observation 与最近最多 24 个历史 observation/screenshot（`DefaultMaxObservationHistory=24`；仅封存非 stale 观察，同 snapshot 去重，历史文本截断有界，历史图片总字节有界，`DefaultMaxContextItems=512`），历史 action/result/tool_error 同样保留且有界；模型生成的 `screenSummary` 随 observation 历史保留（600 runes 有界，不替代截图/目标校验）；长任务 prompt 不随步数线性膨胀；循环守卫仅拦截连续重复同一动作（默认 `MaxRepeatedActions=12`，可防止原地打转而非限制任务长度；`safetyGuards` 关闭时 backend 循环守卫按总开关语义跳过）。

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

Electron 侧还识别 `OCU_DAILY_INSTRUCTIONS`、`OCU_DAILY_MAX_STEPS`（默认不设置即交给 host 默认 0 = unlimited；显式 `0` 同样表示不限制）、`OCU_DAILY_MAX_TOKENS`、`OCU_DAILY_REALTIME_PROVIDER`、`OCU_DAILY_REALTIME_MODEL`、`OCU_DAILY_REALTIME_ENDPOINT`、`OCU_DAILY_REALTIME_CREDENTIAL_ENV` 与 `OCU_DAILY_REALTIME_AUDIO`（`1` 时传 `--realtime-audio`）。配置了应用快捷规则时，主进程保留原有 `OCU_DAILY_INSTRUCTIONS` 文本并在其后追加带 `[Configured local app launch shortcuts ...]` 分隔符的规则 JSON 与使用约束；合并结果超过 4096 字符则保存被拒绝，启动 host 时若环境已变化导致超限则保留原基础提示词而不追加。Electron 主进程把 `OCU_DAILY_*` 环境变量改写为 host 参数；`OCU_DAILY_ENABLED=1` 或 `OCU_DAILY_HOST_EXE` 设置时日常模式才启用，否则面板隐藏、既有 UI/测试不变。

**生命周期**：若 `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json` 已存在，启动器复用该 runtime 并在退出时保持其运行；否则启动自有 `runtime serve`（等待 endpoint 最多 15s），在 Electron 退出或启动器被中断时仅停止自有 runtime。启动器不创建测试 fixture、`protected-targets.json` 或对话框 driver。启动 Electron 时**不能传 `windowsHide: true`**：Windows 上它会把 `STARTUPINFO SW_HIDE` 传给 Electron，导致主 `BrowserWindow` 在 `ready-to-show` 调用 `show()` 后仍不可见；当前启动器显式使用 `windowsHide: false`。

---

## 4. UI 行为（Electron 参考宿主）

- 默认隐藏的 `#daily-panel`：`#daily-capability`（provider/model、当前为文本输入模式或全双工音轨模式）、`#daily-voice-toggle`（开始/停止语音输入）、`#daily-voice-status`（能力/回退/录音状态）、任务输入框（多行文本，Enter 发送、Shift+Enter 换行，最长 8000 runes）、`#daily-submit`（发送任务）、`#daily-stop`（停止）、`#daily-status`（空闲/提交中/运行中/实时会话进行中等）、`#daily-result`（有界结果）、`#daily-transcript`（有界事件/结果记录）。
- **能力路由**：只有 `CAPABILITIES.audioInput === true` 时启用语音按钮并允许麦克风；否则显示“当前模型不支持音轨输入，已回退到输入框打字输入”，文本输入始终可用。不自动开启麦克风，只有用户显式点击“开始语音输入”才请求权限。
- **语音输入**：`getUserMedia({audio:true})` → 16 kHz `AudioContext` → 2048 帧 `ScriptProcessorNode`（CSP `worker-src 'none'`，不使用 AudioWorklet）→ Float32 转 PCM16 LE 单声道 base64（单帧 ≤64 KiB）→ 窄 preload IPC 写入 host stdin `{"type":"audio",...}`。停止时停止轨道、断开节点、关闭上下文并撤销主进程麦克风授权。
- **音频输出**：解析 host `AUDIO` 行的 PCM16 base64，按 `sampleRateHz` 创建 `AudioBuffer` 顺序播放；`chunk` 播完上报 `playback`，`AUDIO_STOP` 停止匹配回复并上报 `stopped`。播放失败不影响文本 UI。
- **实时事件**：`REALTIME_EVENT` 的助手/用户转写与错误进入有界 transcript；文本模式 `EVENT`/`RESULT` 行为不变。host 退出时清理录音与播放、撤销麦克风授权并重置能力/忙状态。
- `#daily-settings-panel` 通过窄 IPC `skydive:daily:get-settings`、`skydive:daily:set-model`、`skydive:daily:set-reasoning`、`skydive:daily:set-reasoning-log`、`skydive:daily:set-native-input`、`skydive:daily:set-app-shortcuts` 读写偏好；preload 暴露 `getDailySettings()`、`setDailyModel(model)`、`setDailyReasoning(enabled)`、`setDailyReasoningLog(enabled)`、`setDailyNativeInput(enabled)` 和 `setDailyAppShortcuts(rules)`，不读取或写入凭据。`#daily-reasoning-log-toggle` 默认不勾选，说明文案明确标注敏感本地调试文件 `daily-reasoning.log`、仅记录实际 `reasoning_content`、不记录 `reasoning_details`、Reasoning 关闭时不写、单请求 256 KiB / 文件 5 MiB 上限及下次任务生效。应用快捷规则编辑器（添加/放弃未保存修改/保存按钮位于列表上方，列表 `#daily-app-shortcuts-list`、实时状态 `#daily-app-shortcuts-effective`、静态已保存摘要 `#daily-app-shortcuts-saved`）用 DOM `textContent`/`value` 安全渲染各行（应用名称、组合键、可选备注）：行以 `role="group"` 标注，删除按钮带上下文 `aria-label`，唯一空白行不显示删除；保存中或任务忙时所有输入、行删除与操作按钮禁用。草稿只首次加载时从已保存规则初始化，跨关闭/重开与后续异步刷新保留；草稿与已保存不一致时仅以简短实时状态提示，并提供“放弃未保存修改”显式恢复。保存前做内联成对校验（应用名称与组合键必须成对、备注不能单独成行、组合键按同一语法校验），错误以 `aria-invalid`/错误文本呈现并聚焦首个无效字段。设置读取失败时已保存摘要显示未知并禁用规则编辑，不把未知显示为 0 条；主进程仍校验列表与 4096 合并上限、拒绝 `daily/busy`、空闲时规则变化关闭旧 host，其它设置保存保留 `appShortcuts`。
- 主进程职责：首次提交或语音启动时懒启动 `skydive-agent-host --interactive`；解析 `CAPABILITIES`/`EVENT`/`RESULT`/`REALTIME_EVENT`/`AUDIO`/`AUDIO_STOP` 行协议（有界/清洗）；文本模式一次一个活动任务，实时模式提交后保持交互；取消写入 `cancel`；退出时写 `quit` 后有限时间强杀；host 退出后清除能力/忙状态，下次提交重新拉起。preload 仅暴露窄方法 `getDailyState`/`submitDailyTask`/`cancelDailyTask`/`getDailySettings`/`setDailyModel`/`startDailyVoice`/`stopDailyVoice`/`sendDailyVoicePcm`/`reportDailyPlayback`/`onDailyEvent`。
- **诊断日志**：启动器把日志目录经 `OCU_DAILY_LOG_DIR` 传给 Electron；主进程把脱敏后的 host 事件（含实时 `action_started`/`action_finished`、回合结束的 `provider_step`/`action_latency`/`turn_metrics`/`turn_failed`）、结果摘要（`ok`/`errorCode`/`errorMessage`/`state`/`turnStatus`/`usage`/`metrics`，不含 `finalAnswer`）、错误、能力与 host-exit 写入 `<日志目录>/daily-host.log`；日志追加串行化，保持快速连续事件顺序。`action_started`/`action_finished` 在每个动作提交前与解析后立即输出，包含 `step`/`action_id`/`type`/`target_kind`/`target`/`params`/`batch`（`target` 仅含 `kind`/`snapshot`/`elementIndex`/`x`/`y` 等安全定位字段，`params` 仅含白名单结构字段与 `text_len`/`value_len`/`key_len` 或命名键/组合键，不含输入文本、原始单键字符或 observation 内容）；`action_latency` 同样附带这些摘要与 `status`/`delivery`/`error_code`/`error_message`/`window_discovery`/`bound_window_id`/耗时。Provider 空响应错误会附带 `finish_reason`、`stream_done`、content/reasoning 计数与 token 用量；`agent/action_delivery_unknown` 会附带 action 的 `status`/`delivery`/`code`/`message` 以及 runtime 后端错误详情。另行可选开启的完整推理文本侧车日志写入 `<日志目录>/daily-reasoning.log`（不混入 `daily-host.log`，默认关闭，敏感本地调试用途；详见第 2 节）。`model_step` 记录 `screen_summary_chars=<n>`（仅长度，不含摘要文本），并在 `decision=tool_error` 时附加 `tool_error=<有界原因与 [shape: 字段名/类型] 摘要>`（仅 Provider 生成的参数/结构错误与有界字段名/JSON 类型，不含原始参数值、坐标或输入文本），便于定位模型偶发格式问题。
- **麦克风权限边界**：默认拒绝所有权限；仅当日常模式启用、显式 `voice-start` 已获 `audioInput:true` 授权、请求来自主窗口 renderer 且媒体类型仅为 `audio` 时允许 `media`；voice-stop、host-exit、窗口关闭、退出时撤销。
- **LLM 状态 overlay 等待提示**：初始粗粒度 `StateThinking` 尚未发布 Provider LLM phase 时映射为隐藏阶段 `idle`，不会在 Provider 请求前显示“思考中”；一旦 Provider 发布 `waiting_ft`，立即显示精确标签“等待FT”。overlay 从 `waiting_ft` 的 `updatedAt` 计算等待时长：不足 5 秒不显示额外提示，≥5 秒提示 Provider 尚未返回首个 token、仍在等待，≥30 秒提示响应异常缓慢、可继续等待或手动停止。该提示仅为本地派生信息，不新增取消按钮、取消语义或协议字段。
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
- **动作—观察新鲜度与只读恢复**：动作结果只表示投递语义；后置观察单独携带 `captureEpoch`、`observedAfterAction`、`afterActionId`、`stale` 等仅模型上下文元数据（不进入 runtime 协议/状态/日志）。写动作实际派发或观察源切换后 watermark 前进；只有比动作前基线更新的观察/帧才归属该动作成为 `afterActionId` 证据，旧/迟到数据标记 `stale=true` 且不推进基线。Native 目标校验拒绝陈旧帧或 cause 不匹配帧；非 wait 动作不能基于 stale observation 发起。只读 Observe/图像拉取遇到显式瞬时传输错误（`Temporary()==true`，仅 transport）时进行最多 3 次、100/200ms 退避的有界重试并受取消/停止即时中止；动作、确认和 overlay 永不自动重试。帧预算始终优先最新帧，最新帧单独超预算时返回 `frames_omitted_for_frame_push_budget` + `newest_frame_over_budget` 降级元数据且绝不回退到旧帧；TurnMetrics 记录 `observeRetries`/`imageRetries`/`staleObservationsDropped`/`staleFramesDropped`/`observationFreshMs`/`framePushNewestOverBudget`。该元数据仅描述采集顺序与动作关联，不替代实际截图内容判断，也不改变动作确认、输入安全、取消或写动作重试边界。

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
- 2026-12-23 15:40 应用快捷启动规则设置（本机环境提示词）：
  - `daily-model.mjs` 新增结构化 `appShortcuts` 校验/规范化（最多 32 条，应用 1–64 字符、备注 ≤120、拒绝控制字符；组合键按 runtime 语法仅接受 ctrl/alt/shift + 一个受支持按键，或精确 win+r；拒绝其他含 win 组合键、裸修饰键与 ctrl+alt+delete）、带分隔符 JSON 规则块渲染及与原有 `OCU_DAILY_INSTRUCTIONS` 合并（总长 ≤4096，超限拒绝保存）。
  - Electron 设置页新增应用快捷规则列表编辑器与 `skydive:daily:set-app-shortcuts` / preload `setDailyAppShortcuts(rules)`；持久化到 `userData/daily-settings.json` 的 `appShortcuts`，其它设置保存保留该字段，默认空列表，空闲修改重启旧 host。规则文本明确仅原生输入模式先发单个 `press_key` 并核对新截图/前台窗口，失败回退 Windows Run，禁止 shell/启动工具或未核对宣称成功；提示词说明仅 win+r 属于 Win 修饰键例外并打开 Run 而非应用。
  - UI 复核修正：保存中/任务忙禁用全部规则输入与行删除；草稿仅首次加载初始化并在关闭重开/异步刷新间保留，显示简短未保存状态与“放弃未保存修改”；保存前内联校验成对字段、备注不能单独成行、组合键语法，`aria-invalid`/错误文本并聚焦首个无效字段；行使用 `role="group"`，删除按钮带上下文标签且唯一空白行无删除，删除后保持键盘焦点；完整已保存规则摘要与简短实时状态分离；添加/放弃/保存控件移到列表上方，删除按钮为低调次级样式；设置读取失败显示未知、禁用编辑并暴露错误，不显示为 0 条。
  - 组合键复核说明：自定义应用快捷启动请勿使用 Win 修饰键（`ctrl+alt+e` 等 ctrl/alt/shift 组合为推荐用法）；Win 修饰键仅接受精确 `win+r` 作为常见 Windows Run 回退，`win+tab`、`win+e`、`win+d` 等任何其他 Win 组合均在保存前拒绝并给出明确 UI 错误/帮助说明。
  - 本轮仅改 Electron/Node 源码、测试与文档，未改 `runtime.ps1` 或 runtime 测试，未重建 Go 二进制；聚焦 Node 测试 `node --test scripts/node-repl/daily-model.test.mjs` 50/50 通过，四个改动 JS/MJS 文件 `node --check` 均 exit 0。真实模型/GUI 启动路径未在本轮复测。
- 2026-12-23 完整推理文本侧车日志设置（默认关闭，显式 opt-in，敏感本地调试）：
  - `agentopenai` 新增 `Config.ReasoningLogPath` 与独立 `reasoningLog`：仅在设置开启且 `ReasoningEffort != "none"` 时，把实际返回的非空 `delta.reasoning_content` 分块（带时间戳、按请求写 step 边界）写入独立侧车文件；不写 `reasoning_details`、提示词、截图、动作参数或凭据；写入前 `agentbackend.RedactString` 脱敏；串行化、best-effort，单分块 8 KiB / 单请求 256 KiB / 文件 5 MiB 截断重置。
  - host 新增 `--reasoning-log`，路径取 `OCU_DAILY_LOG_DIR/daily-reasoning.log`；Electron 设置项 `reasoningLog` 持久化到 `daily-settings.json`，默认关闭，新增 sender 校验 IPC `skydive:daily:set-reasoning-log` 与 preload `setDailyReasoningLog(enabled)`，忙时 `daily/busy`，空闲变更关闭旧 host，下次任务生效；renderer 设置页新增未勾选开关与敏感数据提示。
  - 验证（聚焦/静态）：`gofmt -l` clean、`go test ./internal/agentopenai -run 'TestReasoningContentLog|TestStreamingPhase' -count=1` passed、`go test ./cmd/skydive-agent-host -run TestReasoningLogPathFromEnv -count=1` passed、`node --test scripts/node-repl/daily-model.test.mjs` 52/52 passed、`node --check` main/daily-model/preload/renderer/test exit 0、`git diff --check` exit 0；未运行真实模型/Electron/GUI E2E，未重建 dist、未提交。
- 2026-12-24 01:36 多步上下文重构、守卫关闭快速路径与长流程真实模型验证（最终）：
  - 上下文：`agentbackend` 新增 `ContextObservationHistory`，默认保留最多 24 个非 stale 历史 observation/screenshot（同 snapshot 去重、文本截断、历史图片总字节有界，`DefaultMaxContextItems=512`）；Provider 按时间顺序交错文本/图片 parts，图片总预算 32 MiB 且当前帧/最新截图优先预留，历史项标记 HISTORY ONLY 且不参与最新 observation/frame/target 校验；native prompt 增加历史不重复/退出错误循环与配置快捷方式→`win+q`→`win+r` 回退指引；`model_step` 记录 `tool_error=<reason> [shape: ...]`。
  - 工具调用可靠性：native `target` schema 扁平化为 `required:[kind,x,y]`（focused 忽略 x/y）；Provider 规范化数字/整数字符串、小数取整、大小写 target 键、扁平/`params`/`params.text` 内嵌 JSON/`toX`/`toY` 坐标、嵌套 `action`/`params` 包装与明确缺失 `type`，仍走完整目标/参数校验；不可修复调用返回安全 shape 提示但不回显参数值。
  - 运行时：`safetyGuards` 关闭时 Native 桌面点击/focused 输入走零预检快速路径（跳过实时桌面/焦点回读、目标/命中/UIPI/受保护目标预检与 PowerShell preflight，直接派发；保留格式/尺寸前提、动作结果语义、OS 失败与 `finally` 释放）；`win+q`/`win+s` 与 `win+r` 同为精确系统焦点过渡例外。
  - 真实模型长流程（`node scripts/tests/skydive/long-flow-real.mjs --scenario all`，`opencode-go / deepseek-v4.1-flash`，safetyGuards off，证据仓库外 `%TEMP%\opencode\long-flow-real\final-all-005`）：`passed=true`、`errors=[]`、总耗时 255849ms；`wrong-path-recovery` 8 model steps（fastPathClicks=1、prepareClicks=1、code 4827、stepCount=6、SUCCESS）；`validation-recovery` 7 steps（attempts=2、overlayClosedCount=1、submittedValues `["0000","SAI-274"]`、stepCount=5）；`multi-step-memory` 9 steps（wrongNextClicks=1、selectedOption=B、submittedCode=K7Q2、confirmClicks=1、stepCount=8）；三场景 cleanup 均 OK，运行中出现的无关 npm `open-computer-use.exe mcp` 进程仅记录未杀死、不计泄漏。
  - 最终验证：`gofmt` 变更 Go 文件 clean、`go vet ./...`、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 300s`、legacy `TestLegacyMCP` 全通过；Node 180/180、`node --check`（main/daily-model/launcher/long-flow runner）通过；重建 `dist/windows/amd64/open-computer-use.exe`（12,677,120 字节，版本 1.1.7）与 `skydive-agent-host.exe`（8,452,096 字节），`ocu-native-helper.exe` 未改。
- 2026-12-24 09:16 图片摘要历史与双击/组合键增强（真实模型验证）：
  - 截图摘要：native `perform_action` schema/提示词要求 `screenSummary`（1–3 句当前截图信息）；`ProviderTurn.ScreenSummary`/`Observation.Summary` 经脱敏与 600 runes 截断后写入当前 observation，`observation_history` 与当前上下文均以 `screenSummary:` 渲染；模型返回 `finish` 时可为空；历史截图仍保留。`model_step` 记录 `screen_summary_chars`。
  - 双击/组合键：Native action schema/prompt 新增显式 `double_click` 动作类型（Provider 映射为 `click` + `clickCount:2`，一次动作发送真实双击，禁止用两次单击替代）；`clickCount` 描述与正文示例明确双击用途。`runtime.ps1` 支持 `Get-KeyChord` 片段去空格、常见标点/命名键别名（如 `ctrl+plus`）、`Send-KeyChord` 与 native focused 输入在 modifier/base 键间加入 15ms 间隔；`win+s` 作为 `win+q` 搜索无可见结果的备选提示。
  - 真实模型 4 场景（`node scripts/tests/skydive/long-flow-real.mjs --scenario all`，`opencode-go / deepseek-v4.1-flash`，safetyGuards off，证据 `%TEMP%\opencode\long-flow-real\final-all-new-002`）：`passed=true`、`errors=[]`、总耗时 313109ms；`wrong-path-recovery` 8 steps / 6 summary steps、`validation-recovery` 9 / 6、`multi-step-memory` 11 / 6、`double-click-chord` 3 steps / 2 summary（`tileClicks=2`、`doubleClicks=1`、`launched=true`、`chordOk=true`，实际动作日志为 `clickCount:2` 单动作双击与 `press_key key:ctrl+alt+k`）；四场景 SUCCESS、`screenSummarySteps>=1` 且 `cleanupOk=true`。`double-click-chord` fixture 对单击只选中、仅真实双击才打开面板，并在窗口 `PreviewKeyDown` 捕获 Ctrl+Alt+K；模型省略摘要的步骤由 backend 元数据兜底。
- **未运行/未验证**：真实 MOSS-Live/Gemini 网络会话与真实麦克风/扬声器；真实音频设备 E2E；受保护目标确认路径的真实模型长流程（既有 runtime/Electron E2E 覆盖）；`go test -race`（CGO disabled）；交互式 CI。

---

## 7. 范围与限制（诚实边界）

- **默认仍为文本路径**：默认模型 `opencode-go / deepseek-v4.1-flash` 仅文本；全双工/音轨输入需配置 `OCU_DAILY_REALTIME_PROVIDER=moss-live|gemini`、`OCU_DAILY_REALTIME_AUDIO=1` 与实时凭据。能力按 `CAPABILITIES` 声明，不支持时自动回退文本输入。
- **实时 Provider 未做真实网络验证**：适配器与 host/Electron 接线仅通过本地单测/静态检查；MOSS/Gemini 真实握手、音频格式、播放回执与计费行为未验证，能力不报 `available`。真实 Provider 需要网络与独立密钥，密钥不入 git/日志/证据。
- **音频范围**：Electron 侧直接音轨为 16 kHz 单声道 PCM16 输入（单帧 ≤64 KiB）与 Provider 返回 PCM16 输出顺序播放；未接入系统 WASAPI 原生采集/播放、未接入视频上行 fan-out；MOSS 输出 48 kHz、Gemini 输出 24 kHz 由适配器声明，播放器按 chunk 的 `sampleRateHz` 解码。
- **未打包**：不提供安装器、签名、自动更新或桌面快捷方式；直接运行 dist 可执行文件与 Electron 依赖。
- 首次任务需要原生采集授权；host 退出/重启后再次授权。真实日常测试覆盖只读标题任务与长流程错误恢复/多步记忆/双击+组合键场景（见第 6 节）；受保护目标确认路径由既有 E2E 覆盖，未在长流程中重复验证。
- 默认模型 `deepseek-v4.1-flash` 返回明文 reasoning，思维摘要可按策略展示；真实模型/网络依赖用户本地凭据（不入 git）。模型生成的 `screenSummary` 为有界非权威文本（不参与目标/快照校验，模型某步可能省略），历史截图仍保留。
- 交互式 CI 未建立；v0.1/legacy 行为不变；`runtime.ps1` 已按本轮快速路径、系统焦点例外与组合键注入改进更新；`dist/windows/amd64/skydive-agent-host.exe` 与 `open-computer-use.exe` 已按当前源码重建（ignored，不提交），`ocu-native-helper.exe` 未改（仍为 2026-12-20 的 400,896 字节）。
