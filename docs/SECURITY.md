# 安全默认约束

## 当前实现边界

- 对 MCP host 暴露的接口仍是本地 `stdio`；macOS CLI 与 `.app` app agent 之间会使用用户临时目录下的 Unix domain socket，socket 创建后会收紧为当前用户读写，且不对外监听 TCP/HTTP 端口。未设置 `OPEN_COMPUTER_USE_AGENT_SOCKET_NAMESPACE` 时继续使用历史 Socket；设置后仅以 namespace 摘要派生私有文件名，不把宿主目录或原始 namespace 写入 Socket 路径。
- Codex plugin 默认把一个本地 Node.js REPL 放在 native MCP 前面，npm CLI 的 `ocu js` / `ocu repl` 也直接使用同一 runtime。`js` 是任意本地 JavaScript 执行能力，不是受限表达式语言：代码可按启动进程权限读取文件、环境、模块和网络。只应在 host 已经具备并允许 model-code execution 的信任边界内启用；不接受这条边界的 host 应继续直连 `open-computer-use mcp` 的离散 native tools。
- REPL 里的 Computer Use 调用仍经过 native MCP，因此密码管理器 denylist、`OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS` 等 native safety gate 不会被 JavaScript adapter 绕过。JS kernel 在 Worker 中运行，超时会终止整个 Worker 并清空 bindings。
- 所有动作都必须显式带 `app` 参数；当前不会在后台自动扫描并控制任意 app。
- macOS 真实 app 路径依赖 `Open Computer Use.app` 已获得 `Accessibility` 与 `Screen Recording` 权限；终端里的 CLI / Node launcher 会把 `mcp`、`doctor`、`call`、`snapshot` 和 `list-apps` 转发给由 LaunchServices 启动的本地 app agent，避免把权限要求落到 iTerm / Terminal 身上。
- 实验性 Linux runtime 依赖已登录桌面用户的 AT-SPI2 / D-Bus session；coordinate mouse、drag、keyboard synthesis 只是 best-effort fallback，不应被视为跨 Wayland compositor 的通用后台输入授权。

## 数据处理

- 普通 app 的 screenshot 默认只在内存中编码成 PNG（可配置为 JPG 或无损 WebP），并通过 MCP `image` content block 直接回传；默认不长期持久化。
- Windows runtime 对隐藏、最小化、DWM cloaked、离屏或退化小窗口 fail closed：保留可读的 UI Automation tree，但不返回 image block，也不允许在缺少有效截图时执行 coordinate click / drag；不会用放大、补边或占位图伪造可用截图。
- Linux runtime 的 screenshot 是 best-effort；如果 GNOME Wayland 返回黑图，bridge 会省略 image block，避免把无效截图误当成真实画面。
- fixture app 的合成状态只写到本地临时 JSON 文件，目的是支撑 deterministic smoke test；当前写入走原子替换，减少测试期间的读写竞争。
- 当前仓库不引入第三方服务，也不上传截图、AX tree 或输入内容。

## 授权与最小权限

- Skydive Windows 日常文本模式的原生键鼠是单独协商的 v0.2 扩展，不开启 legacy MCP 的 global fallback。会移动真实指针、改变前台并向当前焦点发送 `SendInput`。模型只提供主屏坐标或 `focused`；内部仍要求当前安全快照，复核命中窗口或前台、焦点身份、密码属性与完整性级别，保护目标与高风险按键仍走确认。不能确认时拒绝，部分派发或结果未知不自动重放。启动 runtime 前设 `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0` 可禁用这条真实键鼠路径。
- **安全守卫总开关风险**：daily 设置 `safetyGuards` 默认开启；仅当用户显式关闭（`OCU_DAILY_SAFETY_GUARDS=0` / `--safety-guards=false` / runtime `OCU_SAFETY_GUARDS=0` / `ui.setSafetyGuards enabled:false`）时，采集授权、受保护目标/高危按键确认、密码字段拒绝、UIPI/完整性/提权拦截、stop overlay/自身窗口保护、前台焦点快照目标新鲜度、动作前实时观察/PowerShell preflight（运行时只保留直接派发与功能前置校验）、backend 循环守卫与 provider 新鲜度校验会被绕过；Electron main 会对 daily 的采集/确认自动 allow。开关关闭后模型可直接操作受保护或提权目标并可能点到停止浮层；默认开启时上述边界与预检延迟保持不变，真实 OS 权限/安全桌面等不可绕过限制仍会生效。Provider 对畸形 tool-call 的无歧义规范化与扁平 Native target schema（focused 忽略 x/y）不绕过目标/参数校验，安全 shape 日志仅含字段名/JSON 类型、不含原始参数值或输入文本；模型生成的 `screenSummary` 经脱敏/600 runes 截断后仅作历史上下文，不参与目标、快照或坐标校验；`double_click` 映射与组合键注入间隔不改变访问权限边界。
- 当前只保留一层密码管理器 bundle denylist / bundle-id gate：
  - 会阻止对 1Password、Bitwarden、Dashlane、LastPass、NordPass 和 Proton Pass 做直接 `get_app_state` / action 调用。
  - 终端类 app、Chrome / Atlas 和系统组件不再属于内置阻止目标。
  - 对 bundle identifier 直传时返回 safety denial；对 app name 查询时默认不把这些密码管理器暴露成可解析目标。
- 但当前仍然没有官方闭源实现里的 session approval / 动态 app policy。
- 这意味着开源版当前的安全边界主要由：
  - 明确的 tool 调用参数
  - 内置密码管理器 denylist
  - `Open Computer Use.app` 的系统权限
  - 本地使用场景
  共同提供。
- `click_method=global` 是显式的系统级指针路径，可能移动真实鼠标、改变前台焦点或命中坐标处的其他窗口。调用参数本身不视为足够授权；macOS、Windows 和支持该模式的 Linux runtime 还要求进程环境中设置 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1`。Windows 开启后允许 auto 点击和 scroll 的 UIA 失败回退、drag 使用真实指针；真实键盘另需显式 `press_key.key_method=global`，auto 按键保持窗口消息。Windows 物理输入核对已观察的 PID / HWND、当前几何、前台及坐标命中窗口，拒绝遮挡或无法正常切换前台的目标；不通过模拟 Alt 取得焦点。异常时 finally 释放本次按下的键 / 按钮，SendInput 失败会报错。未设置时必须在任何可见 cursor 移动或真实输入事件之前拒绝请求。
- `click_method=app_post`、`sky_click` 与 `accessibility` 不允许静默切换到 `global`。这保证调用方选择的非侵入边界在失败时仍然成立。
- `click_method=sky_click` 是显式 macOS 私有 SPI 能力，不进入 `auto`。它不移动系统指针、不改变 WindowServer frontmost app，也不 raise 或切换目标窗口；内部只让目标应用短暂进入 synthetic-active 状态，绝不向真实前台应用发送 defocus record，renderer settle 后也只撤销目标的合成状态。点击后的 action-result snapshot 禁止 activate / `AXRaise` 恢复。它仍会向指定 PID/window 注入真实输入语义，因此只允许使用当前 snapshot 的 on-screen、同 PID 窗口，并在窗口身份不匹配、target-focus record 失败或私有符号缺失时 fail closed。第一版仅支持同一 Space 内的左键单击/双击。
- `key_method=sky_key` 与 `sky_click` 共用同一套边界：显式 macOS 私有 SPI 能力，不进入 `auto`，失败不 fallback；只让目标 app 短暂进入 synthetic-active 并把目标窗口设为其进程内的 key window，绝不向真实前台应用发送任何 record，不移动指针，不 raise，不切 Space。它会向目标 PID 注入真实键盘语义，并可能通过 AX 按下目标菜单项（例如 `cmd+q` 就会退出目标 app），所以只允许当前 snapshot 的同 PID 窗口，隐藏 app 与私有符号缺失时 fail closed。
- `get_app_state` 的 occlusion keep-alive 会关闭目标窗口的 WindowServer occlusion 通知，让 app 在被遮挡时继续渲染和暴露内容。因此 macOS 工具定义不把它声明为 read-only，即使默认 `keep` 不移动窗口。它不改变窗口可见性、层级、Space 或焦点，只作用于当前 snapshot 的窗口；运行时保存原始通知状态，并在 turn-ended、MCP/REPL connection 关闭、server 正常关闭或进程退出时恢复，失败项保留以便重试。副作用是 session 内被遮挡的窗口会继续消耗渲染资源；无法捕获的强制终止仍不具备进程内清理机会。
- SkyLight ABI、raw event field 和 Chromium 接收行为不受 Apple 公共兼容性承诺保护。私有能力失败不得触发静默 global fallback。应先重新验证符号和受控目标，再决定是否更新实现。
- 下一阶段应优先补：
  - session 级审批
  - 更清楚的敏感 app / 系统设置防护策略

## Fixture Bridge 约束

- `FixtureBridge` 只用于仓库内测试夹具，不是给第三方 app 的控制平面。
- 任何面向真实 app 的能力新增，都不应该复用这条测试专用通道。

仓库级的依赖、SBOM 和 provenance 默认能力，统一写在 `docs/SUPPLY_CHAIN_SECURITY.md`。

## macOS Locked Use 实验边界

- 正常 backend 由管理员 enable 安装启用，启动时验证同团队组件签名；历史验证报告不作为用户启用门槛。用户环境和请求 metadata 不能开启管理员未安装的服务；无遮罩与 recovery probe 等诊断仍只对内部验证 profile 开放。
- 签名 Root Broker 从内核 audit token 认证原生 CLI / app agent / Guardian / Apple helper，批准绑定 UID、角色、signer 和 Team ID。SCM_RIGHTS 原客户端端点也要验证；许可绑定会话、连接与一次性 attempt，不能从请求指定任意 requirement。
- 安装器只添加自己的 OR branch，保留原密码 fallback；备份完整语义规则并在回滚前检查当前策略没有第三方变更。独立 deny-only probe 与实际验证 profile 分离。
- 解锁入口仅在双保护准备后做一次公开电源活动声明，并在 3 秒内等待完整 AX 发布。只按 Apple 签名 loginwindow 的 AXIdentifier 匹配（深度 ≤8），唯一候选写空字符串，不读取密码。验证版本随后尝试一次窗口限定点击：要求有限 AX 几何、唯一同 PID 的 on-screen 窗口包含目标点，使用 NSEvent.windowNumber、目标 PID / 窗口字段、与现有 sky_click 复用的 CGEventSetWindowLocation 私有编码及 subtype 3，在 session stage 投递鼠标 down/up，不合成全局 Return。验证 profile 可在真实 UserPasswordTextField 空写成功、字段声明支持 AXConfirm 时尝试一次 AXConfirm；是否生效独立记录，不视作解锁证据。两个会话过滤器只接受继承私有管道传递的随机一次性标记、正确 Guardian 来源、无 Shift / Control / Option / Command 点击修饰键、同目标 / 窗口 / 坐标且相隔小于 250ms 的一对点击；能力最多 5 秒，重复、接管、停止或重锁后不可恢复，不增加 PID-only 豁免。随机标记不进入 argv/env、日志或报告。硬件活动检测始终独立工作并撤销能力。此路由实际投递 / 认证效果尚待实测，queued 不是成功证据。取消禁止迟到写入，在途事件必须排空。SetResult 与真实同会话 unlocked 观察缺一不可。
- 认证策略观察在独立队列完成。双保护就绪后保持有界 authorizing 待命，不预先签发许可；仅在已验证插件首次 claim、原会话仍锁定、策略和双保护新鲜时签发。许可最多 5 秒且不得超过本轮启动截止（默认 8 秒，显式验证 profile 总待命 20 秒；准备双保护仍最多 8 秒）；取消 / 过期等待不能重启。恢复协议不能被同步 authd 查询堵塞。策略最大 2 秒新鲜度不是每条消息都做同步读取，也不覆盖第三方新规则。
- 两个保护进程各持有遮罩、输入过滤和硬件活动检测；只有撤销许可、排空动作 / 解锁事务并观测同会话锁定后才释放。停止 deadline 只结束自身 automation agent，不能提前杀保护或按时间撤罩。
- 人工 recovery-only 入口只对验证 profile 开放，在准备双保护后、签发许可前结束事务。准备失败的快速收束不能冒充双保护完整通过。
- 当前自动解锁、完整 Keychain、Secure Input、进程 / 服务故障和显示器变化仍未全部通过。两个物理屏幕 preview 和已解锁遮罩下 AX / SCK 的结果不能替代这些门槛。详见 [实验与恢复说明](locked-use.md)。

- macOS 14.4+ 的授权插件用 public LightweightCodeRequirements 对 socket audit token 建立 SecTask 验证：固定 signing ID / 团队、Developer ID validation category、动态签名有效、已签名、hardened runtime 和 Library Validation。逐项拒绝危险 entitlement，并重校验运行中的任务；现代验证失败不回退到字符串或磁盘检查。旧系统保留原 SecCode 路径。独立签名测试验证合法身份通过、错误 ID / 团队 / ad hoc / get-task-allow 被拒绝；实机锁屏表现仍须单独记录。

认证诊断采集是只读、限时、限量的辅助观察；原始 OS 字段不持久化，只保存白名单枚举，缺失日志不能作为认证 / 撤罩依据。上游报告记录插件介入后的会话级 Keychain 不可访问，未证明空输入导致重设；隔离环境是开发建议，不是 API 要求。新认证路径仍需验证系统的 Keychain 可用状态，不能从固定 AX 探针结果推出安全性。

验证 profile 的 HID 对比实验只改变鼠标投递层，继续经过同样的双会话过滤器和一次性能力校验；HID 注入不等于真实硬件活动或认证授权。生产与旧协议保持 session 层。

- 用户明确选择的无遮罩诊断是独立验证 profile 分支：只接受 Root 已批准签名探针的原锁定 session，不声明 guardsReady，不接受应用 action / 生产验证 / promotion，不恢复诊断许可。许可仍为首次同 audit session 插件 claim 后最多 5 秒且不超过 20 秒诊断截止；断开 / 策略失效 / 过期撤销不可重启。结果明确不含生产证据。正常生产保护规则不变。


受保护 Return 验证实验不开放通用 keyboard exemption。与 click 不同的随机 tag 只经继承管道交给独立 watchdog；两套 gate 对原锁定 session、来源、目标、固定 keyCode 36、无 modifiers / autorepeat、5 秒有效期及 250ms down/up 进行独立一次性检查。真实硬件输入监控继续生效，停止 / 接管同时撤销 mouse 与 Return gate。只有管理员 validation profile 创建 Return 能力，生产等待完整实测。

### Authorization host loading

The non-UI remote mechanism uses Apple's documented `,privileged` host. Broker only accepts root peers signed by Apple with the two fixed authorizationhosthelper identifiers; audit-session matching and single-use guard-bound permits remain required. Installation first runs a separate load-check right in the same host. Success requires the plug-in's extractable fixed context marker, not merely errAuthorizationDenied, before modifying system.login.screensaver. Legacy nonprivileged rules are accepted only for conservative uninstall/recovery.

A third-party plug-in cannot solve a platform host's Library Validation failure by re-signing the Apple host or adding private entitlements. A valid bundle signature alone is not proof of successful host loading. Reference: [Apple authorization plug-ins](https://developer.apple.com/documentation/security/extending-authorization-services-with-plug-ins).

After full peer admission, macOS 14.4+ revalidation pins the kernel audit token, signing identifier, exact CodeDirectoryHash and live valid/signed flags. Static entitlements and the original administrator requirement remain bound to that exact admitted code; neither a supplied identifier nor a disk-path replacement can authorize a different task. A modern kernel failure does not fall back. Older systems keep full SecCode verification. Forwarded client admission uses the bounded signature worker pool, retains fd ownership until completion, and cannot grant actions while pending.

The load-check grants only its isolated right, with `shared=false` and a fresh AuthorizationRef that is destroyed afterwards. authd does not export context on a denied result. It reads/writes no credentials and never evaluates system.login.screensaver; successful marker export is required before installation changes that policy.

## Skydive 实时运行时安全（MVP 代码与真实 Electron E2E 已验证采集授权/受保护目标 allow、像素排除、grant-reuse、慢 UIA、5 分钟耐久与 QPC 短场景延迟；S1 回环设计豁免，已知限制保留）
本节记录设计/MVP 基线与 MVP 代码实现状态，不改变上述当前安全边界。已实现命名管道认证与 controller/ui 角色隔离、严格帧校验、Electron 隔离壳与原生对话框、`ui` 管道唯一决策的采集授权/确认挑战、canonical HMAC `actionDigest`、`protectedTargets` 最小内置密码管理器列表、实时模式全量拒绝 global 输入与子进程剥离 fallback 环境。2026-12-19 真实 Electron E2E 已验证采集授权原生框 allow/deny（拒绝返回 `media/denied` 不采集）、受保护目标确认 allow（修复原生确认抢焦点导致 `FocusedSummary` 变化被误判 `safety/consent_stale` 的缺陷；WPF UIA Button 动作 `ok/delivered`），修复原生确认框被 WGC 捕获（确认期间暂停 helper 采集、解析后恢复，协议 media 保持 streaming）与采集指示窗首帧竞态（`setContentProtection(true)` + 同意前/重启前准备并显示指示窗）；e2e-s2fix4/5min 像素验证 `dialogInVideo=false`、`indicatorExcludedFromVideo=true`；grant-reuse 验证无二次授权框且指示窗在流重启前预显示并排除；慢 UIA 3.5s 阻塞与 5 分钟耐久播放均无停帧（16985 帧/56.62fps/maxGap 91.7ms）、无媒体落盘与清理通过；QPC 指标已埋点并在 6 秒短场景实测（5 分钟 QPC 联合重跑按用户决定跳过）。S1 抓包已按用户决定豁免（RTC 回环设计）。仍未完成/已知限制：受保护目标拒绝/关闭/超时与上下文变化 `consent_stale` 真实 GUI E2E、WPF `set_value`/`type_text` 真实夹具、Job Object 强杀独立验收、代表性 `tools/call` golden、runtime status 实时摘要、交互式 CI 与真实模型测试；2026-12-20 按用户决定直接收尾。详细设计见 [06-safety-and-consent.md](design-docs/skydive-realtime/06-safety-and-consent.md)、[12-mvp.md](design-docs/skydive-realtime/12-mvp.md) 与 [13-protocol-v0.1.md](design-docs/skydive-realtime/13-protocol-v0.1.md)；证据见 [20261219-2200-skydive-real-e2e-verification.md](histories/2026-12/20261219-2200-skydive-real-e2e-verification.md)、[20261219-2355-skydive-s2-dialog-indicator-fix.md](histories/2026-12/20261219-2355-skydive-s2-dialog-indicator-fix.md)、[20261220-0030-skydive-5min-endurance-and-baseline.md](histories/2026-12/20261220-0030-skydive-5min-endurance-and-baseline.md) 与 [20261220-0045-skydive-qpc-metrics.md](histories/2026-12/20261220-0045-skydive-qpc-metrics.md)。
- **本地 IPC**：命名管道 DACL 仅允许当前用户 + SYSTEM；`%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json` 使用当前用户 ACL，含随机高熵 token；首帧 `hello {token, role, ...}` 恒定时间校验并限定角色，`controller` 唯一、`ui` 负责授权/确认应答，拒绝重复 controller。helper 双管道同样要求非空 security descriptor（当前用户 + SYSTEM）与进程内 token。
- **网络与媒体**：不监听 TCP/HTTP 端口；WebRTC 禁用 STUN/TURN；S1 抓包/候选策略已由用户按 RTC 本机回环设计豁免（保留 host 候选与通配绑定证据，不宣称强隔离）。2026-12-19 真实测试包证据：`iceServers=[]`、候选类型仅 `host`、无 `srflx/relay/prflx`、selected pair 为 `127.0.0.1` 回环；local SDP 仍可能含 LAN/global IPv6 host 候选，Electron network service 绑定通配 UDP，无外部 TCP 远端连接；非管理员未做抓包。媒体默认仅在内存中，不落盘、不上传。
- **Electron 隔离**：main 进程持有 token、命名管道与原生对话框；renderer 无 Node/token，开启 `contextIsolation`/严格 CSP、禁止任意导航与新窗口，preload 仅暴露白名单通道，不能自动应答采集授权或确认。采集指示窗启用 `setContentProtection(true)` 并在采集前预显示，真实视频像素采样验证其不进入视频（redPixels 0、slatePct 0）。原生受保护目标确认对话框不被 `setContentProtection` 覆盖，因此 runtime 在 `ui.confirm` 前暂停 helper WGC 采集、决策后恢复；e2e-s2fix4/e2e-5min 像素采样确认对话框不进入视频（`dialogInVideo=false`，delta avgLuma 0–0.07）。
- **采集授权**：仅接受本地可信 UI 决策写入的内存 `CaptureGrant`（绑定 `sessionId`+`epoch`+主显示器 scope）；`media.start` 不接受客户端/模型提供的授权标识，无 grant 时经 `ui` 管道弹 Electron main 原生对话框，拒绝/超时即不采集；`media.stop` 不撤销同 session grant。
- **受保护目标确认**：`protectedTargets` 精确本地匹配（进程/窗口类/标题，内置最小密码管理器列表，可通过 `%LOCALAPPDATA%\OpenComputerUse\protected-targets.json` 追加只读规则）+ 一次性内存挑战（高熵 `consentId`/`nonce`、TTL 60s）+ 规范化 `actionDigest`（敏感参数经进程内临时 HMAC key 处理），执行前重新校验目标与 digest，变化即 `safety/consent_stale` 不执行；模型参数中的批准/consentId 字段无效。Shift+Delete 组合同样进入确认。目标身份校验不包含提示性 `FocusedSummary`（原生对话框会移动焦点），窗口几何/句柄/元素身份仍严格复核；真实 Electron+WPF 确认 allow 已实测。
- **实时模式输入边界**：实时子进程禁用全部 `global` 输入方法/参数并剥离 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS`，兼容模式保持现状。
- **诚实能力边界**：Windows 当前尚无受保护应用 denylist（macOS 已有），MVP 内置常见密码管理器进程的最小 `protectedTargets` 特征并在能力报告中如实声明；helper 本地面板、Windows Hello、宿主 policy hook 与广谱文本规则均后置。
