# 物理输入接管、停止与 held-input 释放

> 状态：详细设计基线（2026-12-15）。依赖：`01`（状态/取消/恢复）、`03`（执行器/取消边界）、`08`（helper 输入职责）。相关：`06`（确认/安全）。
>
> 目标：用户只要移动鼠标、按键或点击，就能**本地、立即**中断 agent 动作；停止入口可发现且可配置；任何中断都不会留下卡住的按键/鼠标按钮。

> **MVP 边界**：本文件描述长期物理输入接管、停止热键/浮层和 helper held-input guardian。MVP 不启用物理输入监控、全局注入、接管、热键、停止浮层或跨动作 held input；实时模式拒绝所有 global 方法/参数，动作只在既有 UIA/posted 后端的单次操作边界内取消。`control.stop` 仅暂停并清空动作，不结束 session；`session.stop` 才结束会话。详细范围以 [`12-mvp.md`](12-mvp.md) 和 [`13-protocol-v0.1.md`](13-protocol-v0.1.md) 为准。

---

## 1. 当前基线与差距

| 现状 | 位置 | 约束 |
| --- | --- | --- |
| 真实鼠标/键盘路径只在显式 `click_method=global` / 按键 `global` 且 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1` 时启用 | `apps/OpenComputerUseWindows/runtime.ps1`、`docs/windows-input.md` | 默认不移动真实指针的约束不变；实时接管要覆盖**所有** agent 动作（含 UIA/posted/drag），不仅 global |
| 每次 `SendInput` 定义一组按键/按钮 down/up，`SendInput` 异常时释放本次按键/按钮 | `runtime.ps1` | 已处理单次调用内异常，但跨调用 hold、拖拽被取消、进程崩溃时没有统一持有表 |
| 无物理输入监控、无注入事件分类、无全局停止热键/浮层、无接管后的恢复流程 | 全仓库 | 全部新增；helper 侧需要独立线程/隐藏消息窗口 |
| 现有 UIPI 检查拒绝向更高完整性目标发送输入/消息；真实输入钩子在更高完整性前景/安全桌面上可能收不到 | `runtime.ps1`、`docs/SECURITY.md` | 不伪装“任何应用中都能接管”；能力必须诚实标注限制 |

必须保持的默认：**不移动真实指针**；实时光标/标注用覆盖层（`05`）。只有动作显式要求 global 注入时才使用 `SendInput`，且走 `04` 的 held-input 登记与释放守护。

---

## 2. 框架设计

### 2.1 职责拆分

```text
Core（Go）                                   helper（C++）
────────────────────────────────────────    ─────────────────────────────────────────
InputController（会话级状态/策略）            PhysicalInputMonitor（UI/输入线程）
HeldInputRegistry 逻辑表（lease 归属/日志）◄─► HeldInputMirror（实际按下的 key/button）
ActionScheduler / CancellationCoordinator    Injector（SendInput，标记我方 extraInfo）
        │  命令/事件                          ReleaseGuardian（watchdog/TTL/断连释放）
        └──────────── control pipe ─────────► HotkeyManager / StopPill（chrome）
                                             输入事件: input.takeover / input.stop / input.injectedIgnored
```

- **helper 是物理输入与释放的权威**：它知道实际按下的 scancode/button，能在本地立即执行 release，不等 Core 往返。
- **Core 是逻辑归属**：记录 `leaseId → actionId/target/reason`，用于结果、journal、诊断；不直接调用 `SendInput`。两边通过命令 ack 保持同一份 lease 集合；不一致时以 helper 实际状态为准并记录 `input/state_mismatch`。
- 覆盖层本地动画（agent 光标）不是物理输入，不触发接管；默认不驱动真实指针。

### 2.2 物理输入识别与注入过滤

helper 在专用隐藏消息窗口/输入线程上组合：

1. **Raw Input**：`RegisterRawInputDevices`（键盘、鼠标，`RIDEV_INPUTSINK` 以便后台/非前台时仍可观察；触控/笔经 WM_POINTER/指针消息补充）。用于获取设备来源与原始移动量；不用于拦截/吞掉输入。
2. **低级钩子**：`WH_KEYBOARD_LL` / `WH_MOUSE_LL` 仅用于读取 `LLKHF_INJECTED` / `LLMHF_INJECTED`、扫描码/按钮与时间戳，辅助区分注入；钩子回调必须快速返回 `CallNextHookEx`，不阻塞、不修改用户输入。
3. 两路事件按时间戳/设备句柄去重，统一成 `InputActivity {kind, code, dx, dy, timestampUs, injected, source}`。

**注入分类 `InputClassifier`**（默认保守）：

- 我方注入（可信）：helper 的 Injector 调用 `SendInput` 时设置每事件 `dwExtraInfo = OCU_INJECT_MAGIC`（每进程随机生成并只存在内存/通过 IPC 取得，避免其他进程伪造；仍不视作安全边界），且当前调用带有待发送标记。只有 *标记匹配 + 事件由我方注入路径发出* 才判为 injected。
- 其他注入：看到 `LL*_INJECTED` 或系统注入签名（如 `0xFF515700` 系列 `GetMessageExtraInfo` 值）时，如果非我方 magic，按 **真实用户活动** 处理（保守：外部自动化/远程控制也可能抢控制，停比不停安全）。不要再尝试识别“某个合法工具”的注入。
- 无法判断来源、字段缺失、时间戳异常：按物理输入处理（fail-safe 暂停）。`InputClassifier` 是纯函数接口，可用单测覆盖所有事件组合；不要为了测试在生产路径增加“把注入伪装成真实输入”的后门。
- **触发阈值**（`takeover.*` 可配）：鼠标移动累计物理像素 ≥ 4 且在 150ms 窗口内、或任意真实按键 down、鼠标按钮 down/up、滚轮、触控/笔接触，立即触发接管。阈值只过滤微抖动，不减少按键/点击触发。注入事件永不触发。
- 监控启动/停止：helper 启动即可创建消息窗口，但只在实时 session attached 且控制权允许时启用接管监控（`input.monitor.start`）；兼容模式绝不安装。

**已知限制**：UIPI/更高完整性前台、UAC 安全桌面、锁屏、其他桌面下，低级钩子/Raw Input 可能收不到或不全；helper 检测会话/桌面切换并上报 `input.monitor.limited` / `media.interrupted`。能力报告 `takeover.physicalInput` 为 `available` 但 `limitations` 列出 `elevated_foreground_limited`、`secure_desktop_limited`；不承诺这些场景下自动接管。全局停止热键 `RegisterHotKey` 在安全桌面也不可用。

### 2.3 用户接管流程（本地优先）

```text
物理输入事件（helper 输入线程）
  │ 分类确认 = 物理/非我方
  ▼
helper 本地立即执行（不等 Core）：
  1) 定住/停止本地光标动画（OverlayHost.stopAnimation）
  2) HeldInputMirror.releaseAll("user_takeover")：逆序释放所有 held key/button
  3) 若配置据此暂停采集，则停/暂停 capture（可在 Core 确认后执行）
  4) 发控制事件 input.takeover {timestampUs, released[], failed[]}
  ▼
Core InputController.onTakeover：
  - execution=paused, pauseReason=user_takeover；control=user
  - 取消所有未开始动作；对执行中的原子步骤发取消信号，按边界收尾
  - 合并 helper released 与逻辑表，更新结果 releasedHeldInputs
  - 默认 media.pauseOnTakeover=true → media=stopped/degraded 并隐藏隐私指示
  - 清除任何 pending consent（旧批准失效；revision 递增，普通接管不改变 epoch）
  - 发 notifications/user-takeover {releasedHeldInputs, pauseReason}
```

- 接管后**不自动恢复**，即使物理输入停止/用户停顿。必须由宿主/用户调用 `control.resume {commandId, expectedEpoch}`；恢复时 `control=agent`、`execution=idle`、revision 递增，要求先重新观察（后续 Target 必须引用新 snapshot）再接收新动作。恢复不重放中断/未知动作，也不恢复旧 stream（旧 stream 关闭为 `interrupted`）。
- 接管时若某个动作正在注入并已部分生效：不强行打断当前系统调用，但执行器上下文被取消；结果 `cancelled` 或 `interrupted`，`delivery` 标 `partial`/`unknown`，`releasedHeldInputs` 列出结果；绝不自动重试。
- 用户接管后继续操作桌面是正常的：控制权保持 `user`，Core 不发送任何动作；若接管期间仍有残留采集允许规则，默认按 `media.pauseOnTakeover` 停止（隐私），可由配置改为保留（需在能力/状态中明示）。
- 接管发生在 `awaiting_consent`：为避免用户点击宿主/Electron 确认 UI 或本地确认面板时被误判为接管，**`execution=awaiting_consent` 期间暂停常规鼠标/键盘的 takeover 触发**（分类器在产生 takeover 前检查该状态；面板/宿主窗口内点击只作为确认交互，不是批准，也不能替代 `elicitation/create` 响应或本地面板按钮）。停止入口（双重 Esc/全局热键/停止浮层）、显式 `control.pause/stop`、断连和 `session.stop` 仍立即生效：取消挑战、清空队列并进入对应 `paused`/`ended`，不把用户输入当作批准。确认前目标/焦点/快照变化仍由 `06` 的重新解析与 `safety/consent_stale` 拒绝；用户在面板外点击导致目标变化不会触发完整 takeover，但也不会被当作有效确认。普通接管（非 awaiting_consent）仍立即清除 pending consent 并进入 `paused(user_takeover)`。

### 2.4 停止入口

长期设计中的三路入口统一转成 `control.stop` 等价语义（取消当前+队列、释放 held input、`execution=paused(stop)`、`control=user`/none、清理覆盖层、按策略停媒体；**不杀掉运行时/不结束 session**，用户可显式 resume 或 session.stop）。MVP 不实现这些入口；其 `control.stop` 只取消动作并暂停执行，保留媒体与 session，不释放 held input，也没有 resume：

1. **双重 Esc**：helper 低级键盘钩子识别两次 Esc down，间隔 ≤ 1000ms（可配 `takeover.doubleEscWindowMs`），两次之间无其他按键；触发本地 stop。默认启用；可在配置关闭但能力中显示当前设置。
2. **全局热键**：`RegisterHotKey`（默认 `Ctrl+Alt+Shift+Esc` 或配置组合）注册于专用消息窗口；注册失败（被占用）时记录 `takeover/hotkey_conflict`，能力 `takeover.stopHotkey=degraded` 并保留双重 Esc/停止浮层，不静默假装成功；支持解绑/重绑，冲突时提示用户改键。
3. **停止浮层**：极小、始终置顶、可点击的 `chrome` 窗口（例如屏幕角落“停止”胶囊，默认仅在实时 session 活动/动作执行或采集期间显示；可配置最小化）。它是唯一需要命中测试的覆盖层窗口，仅按钮区域可点，其余透明；与模型采集隔离（`WDA_EXCLUDEFROMCAPTURE`），点击后同样本地 release 再通知 Core。停止浮层不得抢占焦点；**它的点击属于受信任 chrome 交互，直接触发 stop 语义，不按普通物理输入触发 takeover**（即使处于 `awaiting_consent` 也有效）。

所有停止入口都执行同一 helper `StopSequencer`：停动画 → `releaseAll` → 通知 Core `input.stop {source:"double_esc"|"hotkey"|"stop_pill", released[], failed[]}`，然后 Core 走 `control.stop` 状态迁移。停止触发的释放失败必须上报告警并保留在 `releasedHeldInputs`/`failed` 中；`stop` 仍返回但不能伪称全部释放。

### 2.5 `HeldInputRegistry` 与 `HeldLease`

- 结构：`HeldLease { leaseId, actionId, kind: "key"|"mouse_button"|"modifier"|"drag", code: scanCode/vk/button, target?, acquiredAtUs, ttlMs, state: "held"|"releasing"|"released"|"failed" }`。
- 规则：
  1. **先登记、后按下**：任何后端/Injector 发送 down 前必须在 helper `HeldInputMirror.acquire(lease)` 登记并拿到 ack；Core 逻辑表同步记录。对于 `press_key` 这类瞬按，down+up 在同一原子调用内也应短暂登记，确保中途异常/取消可释放。
  2. **up 后注销**：正常 up 后立即 mark released 并移除（保留最近结果供当前 action 汇报）；不允许“先 up 后登记”。
  3. **拖拽/长按**：`drag` 从按下到抬起是一个 lease 生命周期；等待/慢动作期间也保持登记；默认 `hold TTL = 10s`（`input.maxHoldMs` 可配，硬上限 30s），到期由 helper `ReleaseGuardian` 自动释放并通知 `input/lease_expired`。需要更长按住必须拆成显式、可观察的步骤或配置上限，不允许无限期 held。
  4. **释放顺序**：逆序（后按先放），修饰键在鼠标按钮之后释放（先结束拖拽/选择，再放 Shift/Ctrl/Alt/Win），避免释放修饰键造成意外组合。
  5. **幂等**：`input.releaseAll` 可重复调用；已释放项不重复发送 up；返回 `{released:[...], failed:[...], unknown:[...]}`。对未知状态优先尝试按 scancode/button 补发 up。
  6. **观察页面/应用状态变化**：动作被取消/接管时，`ReleaseAll` 必须在汇报结果前完成或有明确失败项；不要让释放与下一动作/锁屏交叠。
- helper 侧 `ReleaseGuardian`：独立 watchdog 线程（或输入线程内的严格优先级路径）在以下情况自动释放全部 held：控制管道 EOF/心跳超时、`releaseAll` 命令、lease TTL 到期、会话断开/切换、`WM_ENDSESSION`/控制台关闭，以及 helper 自己准备退出时。任何阻塞操作都不允许运行在持有 lease 的线程上。
- helper 崩溃/被强杀：Windows 不会因为发送按键的进程退出而自动抬起已按下按键。处理：
  - Core 维护逻辑表副本；检测 helper 死亡后立即把相关 action 标 `interrupted/unknown`，`releasedHeldInputs` 含 `unknown` 项并告警；
  - 重启新 helper 后，Core 把上次未确认释放的 scancode/button 集合交给新 helper 执行 `input.releaseAll(force)`（按上次已知状态尝试补 up；无法确定是否仍按下则写诊断事件，提示人工检查）；
  - 这是残余风险，文档/质量报告必须注明；通过 TTL、尽量缩短按住窗口、守护线程以及不让 helper 做耗时任务来降低概率。

### 2.6 与现有全局输入开关/UIPI 的关系

- 现有 `OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1`、`ALLOW_APP_LAUNCH`、`ALLOW_FOCUS_ACTIONS` 等仍是硬前置：未开启时 `click_method=global`/真实按键仍被拒绝（`input/global_disabled`），不因为实时模式存在而放宽。
- UIPI、更高完整性前台、安全桌面、无效/不可见目标：动作前检查拒绝或暂停，不尝试用更底层方式绕过；真实输入监控在这些区域受限时上报 `takeover.limited` 并至少维持 `control.pause/stop` 可用（可用的停止入口取决于运行桌面）。
- 默认不使用全局钩子捕获/阻断用户输入；钩子只观察。不要为了“接管”而把 agent 自己的全局输入也当物理输入：分类器必须排除我方 magic，否则自己触发暂停。

---

## 3. 修改方案

### 新增文件/模块

- helper：`src/input/input_monitor.*`（Raw Input + LL hooks + 隐藏窗口）、`input_classifier.*`、`input_injector.*`、`held_mirror.*`、`release_guardian.*`、`hotkeys.*`；`src/chrome/stop_pill.*`。目录骨架与构建见 `08`。
- Go：`internal/input/controller.go`（状态机接线）、`registry.go`（`HeldInputRegistry`）、`hotkey.go`（配置/事件）、`ipc_events.go`；接口 `contract.InputHost` 供 scheduler 调用 `Acquire/Release/ReleaseAll`。
- 扩展 helper IPC 控制消息：`input.monitor.start/stop`、`input.hold`、`input.release`、`input.releaseAll`、`hotkey.configure`、`chrome.stopPill.show/hide`，以及事件 `input.takeover`、`input.stop`、`input.lease_expired`、`input.state_mismatch`。
- 测试：`internal/input/*_test.go`（状态机/分类器/lease 逆序/TTL/释放失败/接管时点）；`scripts/tests/windows-realtime-input.*`（fixture 验证注入过滤、双 Esc/热键/停止浮层、取消后释放、UIPI 限制路径）；模拟物理输入通过 `InputClassifier` 单测 + fixture 注入我方标记事件确认被忽略，真实硬件接管走人工验收清单（不引入生产后门）。

### 分步落地

1. **阶段 3 先行**：定义 `HeldInputRegistry` 接口与内存实现，接入 `03` 的 executor/cancel 路径，先覆盖现有 global `click/press_key`/拖拽的 down/up 登记与取消释放结果；MVP 中释放仍由 Go/PS bridge 完成，不声称跨动作保持物理按住，不加物理监控。PS bridge 每个进程只执行一个 operation 的约束意味着同一 `drag` 的按下/移动/抬起在一个同步进程内完成，取消只能在该原子步骤结束后收尾并如实标 `partial/unknown`。
2. **阶段 3/4 并行**：helper 输入线程 + Raw Input/钩子 + `InputClassifier` + `held_mirror`/`release_guardian`；Core `InputController` 接 `input.takeover`，替换释放路径为 helper 权威实现。
3. **停止入口**：双重 Esc → hotkey（冲突处理）→ 停止浮层（依赖 `08` chrome/覆盖层基础）；每个入口独立测试后再汇总。
4. **恢复/诊断**：`control.resume` 新观察校验、旧 stream 关闭、`media.pauseOnTakeover` 策略、UIPI/受限场景检测与能力 limitation 上报；日志/诊断记录释放耗时、失败项（不记录按键内容明文之外的输入序列，可只记 lease 类型/动作 ID）。

### 对现有代码的影响

- `runtime.ps1` 的 global 输入路径保留 UIPI/校验语义；**MVP 先不把 global 注入搬进 helper**，保持 PowerShell 为 UIA/auto/window-message/global 的唯一权威，避免在 helper 尚未稳定的同时改动安全关键路径。当前 PS one-shot 模型无法跨动作保持真实按下状态，所以 MVP 的 held 记录只围绕单个原子动作的 down/up/释放结果和取消路径汇总，不承诺跨动作长按；helper 权威 `HeldInputMirror`/注入/释放守护放到后续阶段，迁移时由 `PowerShellBridgeBackend` 把需要 helper 注入/释放的动作路由到 helper 并逐动作等价测试（点击/拖拽/按键 down-up/修饰键/失败回滚）。
- 兼容模式不加载 `InputController`/helper，物理输入监控不存在；旧 `call`/`mcp` 行为不变。
- 实时模式 `control.stop` 不再只是取消队列，还会强制释放；旧 STDIO 路径没有该行为，不把新默认带入旧模式。

---

## 4. 验证与风险

- **接管测试**：移动超过阈值触发；单次按键/点击/滚轮/触摸触发；注入事件（含我方标记与外部注入）不误触/保守触发规则；接管后 `control=user`、队列清空、媒体策略、旧确认失效、旧 stream 不可继续、必须显式 `control.resume` 且新观察后才能动作；接管发生在执行中/确认中/等待中各自结果正确。
- **释放测试**：修饰键+点击、拖拽中取消、TTL 到期、管道 EOF、helper 正常退出、helper 被强杀后重启补释放（记录 unknown 残余）；释放幂等；释放失败列出项；任何 release 路径不阻塞输入线程。
- **停止测试**：双 Esc 时间窗边界（999ms 触发、>1s 不触发、中间有其他按键不触发）；热键占用冲突；停止浮层点击/焦点/采集排除；停止后不自动恢复。
- **限制测试**：高完整性前台/安全桌面下列表限制与能力报告一致；不把“监控不到”写成“接管成功”；不因测试在 helper 里加伪装物理输入的后门。
- **风险**：低级钩子/ Raw Input 的注入标志在不同 Windows 版本/驱动/远程桌面下不一致，需实机矩阵验证；分类器按保守规则可能被某些远程控制/输入法注入触发暂停（可接受，用户可显式 resume）；helper 崩溃残留按键是已知残余风险，必须通过文档与诊断暴露。
