# Windows 覆盖层、光标与标注

> **MVP 边界**：本文件是长期覆盖层设计；MVP 不实现 overlay/cursor/annotations 或 helper chrome，采集指示和授权/确认由 Electron main 承担。本文中的 overlay 方法、事件和采集排除设计不属于 v0.1 可用能力；见 [`12-mvp.md`](12-mvp.md) 与 [`13-protocol-v0.1.md`](13-protocol-v0.1.md)。

> 状态：详细设计基线（2026-12-15）。依赖：`02`（覆盖层排除出采集）、`08`（helper overlay/chrome 线程）、`06`（确认面板共用 chrome 约束）。相关：`01`（方法/状态）、`07`（checkpoint 恢复）。
>
> 目标：在 Windows 上提供透明、不抢焦点、不拦截输入、**不进入模型视频帧**的 agent 光标与标注；保持动作执行不被动画阻塞；把 macOS 已有光标运动语义以可测试规范移植，而不是逐行复制。

---

## 1. 当前基线与可复用资产

| 资产 | 位置 | 复用方式 |
| --- | --- | --- |
| 软件光标覆盖层、运动模型与窗口锚定已完成 macOS 版本：heading-driven candidate（直接/转弯/刹车/绕行）、spring progress、visual dynamics、idle wobble、点击脉冲、窗口锚定、turn-ended 清理 | `packages/OpenComputerUseKit/.../SoftwareCursorOverlay.swift`、`CursorMotionModel.swift`、`CursorWindowAnchor.swift`、`SoftwareCursorGlyphRenderer.swift`、`experiments/CursorMotion` | 提炼运动规范与金样本向量，helper 用 C++ 重实现并交叉校验；不复用 Swift 代码，不依赖 macOS 渲染细节 |
| Windows 无覆盖层/标注/光标层；现有截图排除了隐藏/最小化/离屏窗口 | `apps/OpenComputerUseWindows/runtime.ps1`、`main.go` | 全新增；必须验证覆盖层不出现在 `get_app_state` 截图与媒体帧 |
| 现有坐标语义：窗口相对/物理像素；`docs/windows-targeting.md` | — | 覆盖层以桌面物理像素为规范坐标，窗口锚定额外带 `windowId/offset`，避免 DIP 二次缩放 |
| 现有 `notifications/turn-ended` 清理钩子 | `main.go`、`mcp_transport.go` | 扩展为同时清理光标动画/覆盖层/keep-alive，并保持不结束 session |

---

## 2. 框架设计

### 2.1 模块划分

```text
Go: OverlayService（逻辑文档 + 协议校验）
   ├─ OverlayDocumentStore：documentId/revision/canvases/shapes，内存 + checkpoint
   ├─ CursorController：高层 cursor.move/stop、速度 preset、awaitSettled 超时
   └─ 通过 helper control pipe 发 overlay.* / cursor.* / chrome.* 命令
            ▼
helper: OverlayHost（专属 UI 线程/消息循环）
   ├─ PerMonitorOverlayWindow ×N（DirectComposition visual tree + D3D11/D2D 绘制）
   ├─ CursorAnimator（本地 60fps 动画循环；接收高层目标/速度）
   ├─ AnnotationRenderer（rect/line/arrow/...；纯绘制，不做业务判断）
   ├─ WindowTracker（SetWinEventHook 跟踪目标窗口移动/最小化/销毁）
   └─ ChromeWindows（采集指示器、停止浮层、确认面板；确认面板交互见 06）
```

- Go 的 `OverlayService` 是文档/命令的唯一状态机：校验、revision 冲突、限额、turn-ended/session 清理；helper 仅根据命令接收“期望的最终视觉状态/动画指令”。helper 崩溃时逻辑文档可保留在 checkpoint，但渲染不可用并上报 `helper/overlay_unavailable`；不假装已显示。
- 覆盖层不影响 `ActionScheduler` 执行时序；`cursor.move` 默认异步（`awaitSettled=false`）立即返回 accepted；只有显式 `awaitSettled=true` 才在 scheduler 里等待完成（带超时，可取消）。任何动作/取消/接管都先停止光标动画并释放任何动画资源。

### 2.2 Windows 窗口技术方案

每个显示器一个或多个顶层窗口（按 canvas 的 monitor 归属），基线属性：

- 窗口样式：`WS_POPUP`（无边框、不显示任务栏），扩展样式：`WS_EX_TRANSPARENT | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE | WS_EX_TOPMOST`，可叠加 `WS_EX_NOREDIRECTIONBITMAP`（DirectComposition 标准用法，避免 DWM 重定向位图，具体组合由 spike 验证）；不取得激活，不进入 Alt+Tab。
- 命中测试：`WM_NCHITTEST` 返回 `HTTRANSPARENT`（或对透明窗口设置鼠标穿透），点击落到下层应用；`WM_MOUSEACTIVATE` 返回 `MA_NOACTIVATE`；不抢焦点、不捕获鼠标/键盘。
- 捕获排除：`SetWindowDisplayAffinity(hwnd, WDA_EXCLUDEFROMCAPTURE)`；同时验证 `PrintWindow`/`get_app_state` 与 WGC/DXGI 媒体帧都不包含覆盖层。若当前系统/后端不支持，覆盖层服务不启用该功能并在能力报告 `overlay.captureExcluded=false`；不能为了展示接受“标注进模型帧”。
- 分层与置顶：`WS_EX_TOPMOST` 保证在普通窗口之上；遇到其他 topmost 窗口/全屏独占游戏/安全桌面，允许覆盖层被遮挡或隐藏，不尝试注入更高权限；不覆盖 UAC 安全桌面。对全屏独占/受保护内容上报 `overlay/unavailable` 或隐藏。
- 渲染：DirectComposition + D3D11/D2D（或 D2D 文本/矢量），按显示器 DPI 感知（per-monitor v2，坐标全物理像素）；不通过 `SetProcessDpiAwareness` 之后的 DIP 坐标再换算。窗口覆盖该显示器的虚拟桌面物理矩形，负坐标/混合 DPI 通过桌面包围盒与 per-monitor 坐标映射处理。
- 线程模型：所有窗口创建/消息循环/WinEventHook 回调/DirectComposition 提交都在 helper 的 UI 线程或专属 overlay 线程；D3D 设备与编码器设备分离或共享由 spike 决定，但绘制提交不得阻塞 capture/encode 线程。动画时钟使用 `DwmFlush`/高精度等待，目标 60fps，掉帧时降级（不加速追赶造成跳变）。

### 2.3 坐标与窗口锚定

- 协议入口支持两种坐标：
  - `space:"desktop"`：`x,y` 为虚拟桌面物理像素（可为负），helper 直接使用；
  - `space:"window"`：`windowId + x,y`（窗口相对物理像素，沿用现有快照语义）；Core 根据最新窗口几何换算成桌面坐标，同时下发 `anchor {windowId, offsetX, offsetY}`。
- helper `WindowTracker` 使用 `SetWinEventHook`（`EVENT_OBJECT_LOCATIONCHANGE`、`EVENT_OBJECT_DESTROY`、`EVENT_OBJECT_HIDE`、`EVENT_SYSTEM_MINIMIZESTART`、`EVENT_SYSTEM_DESKTOPSWITCH` 等）+ 低频轮询（应对 hook 丢失/跨进程事件稀疏）跟踪锚点窗口：窗口移动时整层形状/光标跟随偏移；最小化/隐藏/销毁/切换桌面/目标窗口被 cloaked 时立即隐藏相关 canvas/cursor 并发 `overlay.anchorLost {windowId, reason}`；窗口恢复后默认不自动重新出现（需上层重新下发/重新锚定，避免指向错误窗口）。
- anchor 失效时 Go `OverlayService` 将依赖该 anchor 的 shapes 标脏或保留待重锚策略；高层动作结果不会因覆盖层锚点丢失而假装成功，`cursor.move` 的 `overlay/anchor_lost` 可被客户端感知。
- 几何来源：窗口枚举/WinEventHook/现有快照；禁止用截图缩放后的像素反推窗口物理坐标；图片坐标按 `02`/README 规则换算一次。

### 2.4 实体与协议模型

`OverlayDocument`（每个 session 默认一个文档，可扩展多 document）：

```json
{
  "documentId": "doc_1",
  "revision": 7,
  "canvases": [
    {
      "canvasId": "c1",
      "monitorId": "display-0",
      "anchor": {"kind": "desktop"} | {"kind": "window", "windowId": 1234, "offsetX": 10, "offsetY": 20},
      "shapes": [
        {
          "id": "s1", "type": "rect",
          "rect": {"x": 100, "y": 120, "width": 240, "height": 80},
          "style": {"stroke": "#FF3B30", "fill": null, "strokeWidth": 3, "opacity": 1.0}
        }
      ]
    }
  ]
}
```

- `overlay.annotate {documentId, revision, ops[]}`：`ops` 支持 `put`（按 id upsert canvas/shape）、`remove`、`clear`；`revision` 是本次变更后的文档版本，必须等于当前 `revision+1`（新文档首次只能为 1）。同一 `(documentId, revision, ops 哈希)` 重复提交幂等返回首次 ack；同 revision 不同 ops 或旧/跳跃 revision 返回 `overlay/revision_conflict` 并附当前 revision。未知文档首次 `annotate` 可创建（`documentId` 不能为空）。
- 形状类型：`rect`、`line`、`arrow`、`circle`、`ellipse`、`text`（`text`, `fontSize`, `maxWidth`）、`label`（带底色/引线）、`polyline`、`brush`（点序列/简化后）；样式颜色（`#RRGGBB`/`#AARRGGBB`）、线宽、填充、透明度、圆角（可选）；文本只允许短标注（默认 ≤ 2 KB，避免大段落覆盖层）。
- 限额（默认，可配并由 `Capabilities` 上报）：每 session 8 canvases、每 canvas 500 shapes、shape 点数/文本长度上限、总序列化文档 ≤ 1 MiB；超限返回 `overlay/limit_exceeded`，不清空现有内容。
- `overlay.clear {commandId, documentId?, all?, revision?}` 清 shapes/canvas：带 `commandId` 幂等；可选 `revision` 为 CAS（必须等于当前 revision+1，不匹配返回 `overlay/revision_conflict`）；未带 `revision` 时服务端以当前 revision+1 原子应用并返回新 revision；与 `overlay.annotate` 串行在 Core OverlayService 中应用，不按到达网络时序竞争。`all=true` 清除全部文档并同步递增各文档 revision/状态。`overlay.state` 返回 revision/canvas/shape 数量摘要（不返回大文档全文；需要完整文档由 Core checkpoint/资源读取）。
- 所有 op 由 Core 应用到 document 后，以 coalescing 方式推给 helper（高频 brush 可合并为最新状态；结构化变更可靠按序发送），helper ack `{documentId, revision}`；ack 丢失不导致文档回滚，重发最新 revision 即可。

**高层光标命令与运动**

- `cursor.move` 目标可以是 `desktop` 或 `window` 坐标/`element`（动作调度器解析后的坐标），可选 `durationMs`、`speedPreset`（`deliberate`/`balanced`/`fast`）、`awaitSettled`（默认 false）、`anchor`。Core 解析目标并下发；helper 本地生成轨迹和渲染，不经每帧 IPC。
- 运动模型（以 macOS `CursorMotionModel` 为行为来源）：
  - 位置/朝向候选（直接、转弯、刹车、绕行选择）、spring progress、视觉动态（加速/减速/过冲回稳）、idle wobble、点击脉冲、窗口锚定；
  - 移植策略：把模型提炼为**与语言无关的运动规范**（输入：起点/终点/路径约束/速度 preset/时间步序列；输出：位置/缩放/透明度/朝向/脉冲状态），用同一组金样本向量在 Swift 参考实现与 C++ 实现上比对（容差例如位置 ≤ 0.5px、状态机事件相等）；不把 Swift 代码逐行翻译进 C++ 后无测试地宣称等价。
  - 动画状态：`moving → settling → idle`；`pulse` 为短暂视觉事件；`stop` 立即停在当前位置并隐藏/停靠（按策略）；`idleTimeout` 默认数秒后淡出或静止（可配），不无限占用 GPU。
  - 光标视觉层始终是 helper 自有绘制，`WDA_EXCLUDEFROMCAPTURE`；不要用系统 SetCursorPos/真实指针绘制 agent 光标，否则会被用户物理操作接管并出现在系统光标中。
- `notifications/cursor.settled`（若 `awaitSettled=true`）或命令超时；覆盖层命令失败不自动重试物理动作，只在状态/错误中说明。

**标注辅助 API（可选，不替代核心协议）**

- 可在 `scripts/node-repl`/SDK 提供 helper 函数 `annotateRect/arrow/label/clear`，本质构造 `overlay.annotate`；标注不自动注入模型上下文，也不作为动作目标/安全确认依据。
- `notifications/turn-ended`：清除标注、停止并隐藏光标动画、取消未完成 `awaitSettled`；保留 session（连接继续）；`session.stop`/接管停止时同样清理（接管按配置可保留静态标注到 resume，但默认清除以免误导用户/后续模型）。

### 2.5 chrome 与确认面板区分

- `chrome` 家族（见 `08`）：采集指示器、停止浮层、确认面板、可选引导提示。它们与标注共享“排除出采集、不抢普通焦点、per-monitor v2”的基础设施，但**行为不同**：
  - 采集指示器：只读小窗/托盘，始终可见于用户屏幕，`WDA_EXCLUDEFROMCAPTURE`，不可被捕获；`media.start` 后出现，停止后消失。
  - 停止浮层：唯一可点击的常驻 chrome，见 `04`；点击是停止触发器，不依赖模型参与。
  - 确认面板：必须接受用户输入（键盘/鼠标/Windows Hello），激活时取得必要焦点但不同时让下层应用接收；带可见操作摘要，不可被遮挡/点击劫持（置顶并校验前景/窗口位置，具体见 `06`）。确认面板不属于 `overlay.annotate` 文档，模型不能通过标注 API 伪造确认 UI。
- 所有 chrome 与 agent 覆盖层都不能进入 `get_app_state` 截图/视频帧；像素回归测试同时覆盖 overlay 与 chrome。

---

## 3. 修改方案

### 新增/修改文件

- `apps/OpenComputerUseNativeWindows/src/overlay/{overlay_host,overlay_window,d2d_renderer,cursor_animator,annotation_renderer,window_tracker,cursor_motion_spec}.{h,cpp}`；`src/chrome/{capture_indicator,stop_pill,consent_panel}.*`（consent 交互规范在 `06`）。
- Go `internal/overlay/{service,document,ops,geometry,client}.go`；`internal/overlay/motion_vectors_test.go` 读取 `testdata/cursor-motion/*.json` 金样本（与 Swift/JS 校验共用数据）。
- 修改 `01` 的 CommandRouter 路由 `overlay.*`/`cursor.*`，修改 `05` 不需要碰 `main.go` 的旧工具；`notifications/turn-ended` 处理扩展到 OverlayService。
- 辅助脚本：`scripts/tests/realtime/overlay-*`、像素排除回归脚本（与 `02` 共用采集 fixture）；独立的小演示 `scripts/node-repl`/SDK 示例仅演示 `overlay.annotate`，不改变现有 REPL 默认输出。
- 金样本：在 `packages/OpenComputerUseKit` 或独立 `testdata/cursor-motion` 生成/确认轨迹向量；Swift 侧增加对同一向量的测试，C++ 侧通过 helper 单测消费；具体目录在阶段 0 ADR 里定，但**规范/向量只有一份**。

### 分步落地

1. **阶段 4a（透明窗口基础）**：helper 创建单显示器透明置顶层，绘制测试色块；验证不抢焦点/点击穿透/`WDA_EXCLUDEFROMCAPTURE`/多屏负坐标/混合 DPI/关闭清理；确认 DirectComposition + 样式组合在 Win10 2004+/Win11 可用，不通过的样式降级/取消。
2. **阶段 4b（文档与绘制）**：Go `OverlayService` + ops/revision/限额 + helper annotation renderer；窗口锚定与 WinEventHook/最小化/anchorLost；与 `02` 联调像素排除（`get_app_state` + 视频帧双验证）。
3. **阶段 4c（光标运动）**：先移植确定性 2D 运动与金样本测试，再在 helper 动画线程跑 60fps；实现 `cursor.move/stop`、`awaitSettled`、idle/pulse、turn-ended/接管清理；性能不达标时先降轨迹复杂度/绘制层，不阻塞采集。
4. **阶段 4d（chrome 联动）**：采集指示器与停止浮层接入（确认面板随 `06` 落地），统一清理路径与能力报告。

### 对现有代码的影响

- 现有 macOS `SoftwareCursorOverlay` 行为不强行改造成跨平台框架；先提炼规范与测试，再评估是否让 Swift 实现共享规范测试。Windows 实现独立但行为/金样本一致。
- `get_app_state`/截图返回 base64 图片格式不变；覆盖层不会被截图捕获，不需要修改旧截图路径。
- 无新增后台窗口进入兼容模式；`runtime serve` 只在会话活动/采集/有覆盖层时显示对应窗口。

---

## 4. 验证与风险

- **窗口行为**：不抢焦点、不激活、不进入 Alt+Tab；点击落在下层应用；多屏混合 DPI/负坐标定位准确；屏保/锁屏/安全桌面/全屏独占时隐藏且不报错卡死。
- **像素排除**：WGC/window/monitor/desktop 及 `get_app_state` 截图中覆盖层/光标/标注/确认/指示器均不可见；用户屏幕上可见；后端不支持时能力失败而非静默泄漏。
- **锚定/生命周期**：目标窗口移动/缩放/最小化/关闭/桌面切换触发正确跟随或 `anchorLost`；turn-ended/session.stop/接管/helper 崩溃后无残留窗口/动画/高频定时器；checkpoint 重连不重放动画但恢复静态文档（按策略）。
- **运动等价**：C++ 与 Swift 参考实现在金样本上的位置/状态机差异在容差内；`awaitSettled` 超时可取消；动画期间动作/Cancel/释放延迟不增加（测量 UI 线程不被阻塞）。
- **风险**：顶层透明窗口 + DirectComposition + `WDA_EXCLUDEFROMCAPTURE` + 点击穿透在不同 Windows 版本/显卡驱动组合行为可能不同（尤其顶层窗口层级、全屏优化）；必须实机矩阵验证，不支持的组合由 `CapabilityRegistry` 报 `unavailable/degraded`，并确保永不把覆盖层泄漏进视频；Direct2D/D3D 设备与编码器共享/抢占 GPU 可能影响采集延迟，采用独立设备或降级路径并在基线中测量。

> **2026-12-20 实现注记（有界 v0 子集）**：Electron 参考宿主已实现 H-8 的 v0 子集 agent overlay（光标 glyph + 安全 SVG 标注）与停止 pill，由 Go runtime `cursor.move`/`cursor.stop`/`overlay.annotate`/`ui.stop` 生产者经 `ui.agentCursor`/`ui.overlayAnnotation`/`ui.chrome` 驱动；光标支持绝对 `screen` 与归一化 `windowPoint` 坐标，标注仅绝对锚点、≤8 图形、有界文本/点数。这是有界 v0 子集，**不等于**本文的完整 OverlayService 文档/revision/canvas/checkpoint、helper 专属 overlay 线程、窗口锚定/`anchorLost` 与运动模型设计；`internal/overlay` 仍为静态领域，Win32 helper 渲染/helper IPC 未接。真实 WGC 像素排除见 `overlay-exclusion-2026-12-20T08-16-34-467Z`（31/31 checks，`media.images.tap.overlayExclusion:"partial"`；残余：光标轨迹未逐像素采样、停止 pill 真实鼠标命中/不激活未验证、多显示器/混合 DPI 为 L-2）。

> **2026-12-20 追加（H-3 UI 请求关闭 + H-8 保护状态上报，仅静态/单测）**：runtime 现对 v0.2 会话发送 `ui.requestClosed {requestId, reason}`（能力 `ui.requestClosed:true`），当待确认的 `ui.captureConsent`/`ui.confirm` 因取消/超时/turn 结束/失效/session 结束被关闭时通知 UI；Electron 通过 `clients/electron/src/ui-request-state.mjs` 维护有界 closed-id 集合并向 `dialog.showMessageBox` 传入 `AbortSignal`，收到关闭通知即中止/清理对应原生对话框，并对之后到达的 UI 决定短路（runtime 侧仍以 `safety/consent_stale` 拒绝迟到决定）；显式 allow/deny/cancel 不发送关闭通知，v0.1 不发送。H-8 方面，Electron 通过 UI-role `ui.overlayProtection` 上报全部 7 个自有 overlay 表面（`indicator`/`status_card`/`llm_status_overlay`/`llm_message_overlay`/`llm_message_reply`/`agent_overlay`/`stop_pill`）的聚合内容保护状态（`content-protection.mjs` 新增 `createOverlayProtectionTracker`，仅状态转换时发 `{version:1,seq,ok,surface,reason}`，重连时重发 snapshot；主进程 7 个保护位点统一走 `protectOwnOverlay`，采集指示器保护失败在 best-effort try/catch 外销毁窗口返回 null）；runtime 收到 `ok:false` 后锁存 degraded 并扣留 v0.2 图片帧、清空缓冲/资源、抑制 image-tap 摄取、追加 `overlay_exclusion_degraded` limitation，恢复只接受失败连接本身或失败连接断开后的新 UI 连接；无上报默认不降级。测试：Go `rt_cancel_windows_test.go`/`rt_overlay_protection_windows_test.go`；Node `ui-request-state.test.mjs` 8/8、`content-protection.test.mjs` 14 项。**限制**：真实 Electron 对话框中止/真实内容保护失败门控的 E2E 本轮未运行（仅静态/单测）；若底层忽略 AbortSignal 仍由 closed-id 集合与 runtime 校验兜底。详见 [`20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md`](../../histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md)。

> **2026-12-20 追加（H-11 历史帧与自有 overlay 排除，已实现静态/单测）**：H-11 历史显示器帧与实时显示器帧走同一 H-8 主屏采集/自有 overlay 排除路径；历史仅保留同一已授权、已排除自有 overlay 的画面路径产生的缓冲帧，绝不携带未排除的 overlay 像素；`control.pause`、媒体丢失/降级与 overlay fail-closed 保护门控会清空历史缓冲/chunk 资源。历史帧仅作视觉上下文，不得用于动作校验或坐标映射。**未做历史帧的真实 WGC overlay 像素采样**（真实 E2E 待补）。详见 [`21-historical-display-frames-requirements.md`](21-historical-display-frames-requirements.md) 与 [`20261220-2345-skydive-h11-historical-display-frames.md`](../../histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md)。

> **2026-12-20 追加（H-9 摘要开关与 H-10 模型消息 overlay clear，仅静态/单测）**：参考宿主 Electron 的 `llm-status-overlay` 继续仅由受信任 `ui.overlayStatus` 驱动；H-9 新增的 `--thinking-summary auto|off` 是 host CLI 策略（`off` 经既有 `Options.DisableThinkingSummary` 丢弃 `thinkingSummary`、保留 `thinking` 阶段，结果 `limitations` 报 `thinking_summary_unavailable`），未新增 runtime capability 或 UI 设置，Electron 源码/CSP/内容保护路径未改，`ai.overlayStatus`/`overlay.status` 语义不变。H-10 的模型消息清除复用既有 runtime `overlay.show {version:1,clear:true}` 与 Electron `ui.overlayMessage` clear（清空显示的消息 overlay 与回复面板）；与本文标注文档 `overlay.clear`（`documentId`/`all`/`revision`，清 shapes/canvas）不同，模型消息 clear 只清除单条最新模型消息、不携带 id/revision、无幂等键/摘要去重，也**不触及标注文档或 agent 光标**。模型侧 clear 结果 `status=cleared` 的 note 明确不确认用户已读/理解/同意/回复；clear 不产生 OS 输入、held input 或 consent，计入 `OverlayMaxMessagesPerTurn=8`。**限制**：仅 Go/Node 单测，未重跑真实 Electron/WGC/真实模型 E2E；既有 overlay 像素排除证据早于本次后续变更。详见 [`20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`](../../histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md)。

> **2026-12-20 追加（H-10 overlay 消息 id/revision 更新与幂等去重，仅静态/单测）**：在上文模型消息 clear 之上，`overlay.show`/`show_overlay` 新增可选消息身份与幂等字段：`id`（1..64 字符 `[A-Za-z0-9._-]`，拒绝 `ovl-` 前缀）、`revision`（1..1,000,000，仅与 `id` 同用）、`idempotencyKey`（1..64 字符 `[A-Za-z0-9._:-]`），仅非 clear 允许；clear 仍只清空模型消息 overlay 与回复面板，保持原有精确参数/结果/通知，拒绝携带新字段，也**不触及标注文档 `overlay.clear` 或 agent 光标**。同一 `id` 的更新仍替换单条显示消息、不新增堆叠；重复同内容/同幂等键的重放返回 `duplicate:true` 且无新通知/不递增 seq；revision 或幂等冲突分别返回 `overlay/revision_conflict`/`overlay/idempotency_conflict`（不盲重试）；`duplicate:true` 与所有更新/冲突结果都不确认用户已读/理解/同意/回复，不产生 OS 输入、held input 或 consent，仍计入每 turn 8 条上限。状态为 turn/session 内存有界缓存（32 ids/64 keys/10 分钟 TTL），turn 结束/session 结束重置，无持久化。**限制**：仅静态/单测，无真实 Electron/WGC/真实模型 E2E；clear 不支持按 id/revision 定向清除；多消息堆叠、自动 turn-end 显示清除、回复面板与消息 id 关联仍推迟。详见 [`20261220-2359-skydive-h10-overlay-revision-idempotency.md`](../../histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md)。

> **2026-12-20 追加（H-9 runtime/UI 思维摘要开关，仅静态/单测）**：runtime v0.2 新增仅内存思维摘要显示策略（`auto` 默认/`off`；跨 session stop/start 保留、进程重启重置、不读写磁盘配置），UI-role 闭合 `ui.setThinkingSummary` 与仅变化广播的闭合 `ui.overlayThinkingSummary`；`overlay.status` 请求/通知 schema 不变，`off` 时省略 `thinkingSummary` 保留阶段与元数据、从不伪造，结果 additive 带 `thinkingSummaryPolicy`/`limitations`。Electron 参考宿主 `llm-status-model.mjs` 新增冻结策略枚举/严格校验/纯过滤（`off` 置 `thinkingSummary:null`、不恢复/不伪造，`describeLlmOverlayStatus` 仍显示精确“思考中”标签且摘要为空）；`main.js` 在去重/存储/发送前过滤 `llmOverlayStatus`，切 `off` 立即重滤已存状态并推送过滤后载荷、切回 `auto` 不恢复旧摘要（仅等下一次真实 runtime 事件），UI 连接/策略变化时单飞 latest-wins 同步（5s 超时、失败仅标未同步不重试循环）；控制面 renderer 新增“Thinking summary overlay”子面板开关与诚实策略/同步/limitation 详情，受信任主窗口 IPC `skydive:thinking-summary:get/set/changed` + preload 窄 API；`llm-status-overlay.html` 保持只读、无控件、无内联脚本。`extensions.overlay.thinkingSummaryControl {default:"auto", values:["auto","off"], scope:"runtime", persisted:false}` 为 additivity 能力声明。**限制**：仅静态/单测，无真实桌面/Electron/WGC/真实模型 E2E；策略仅内存不持久化（runtime/Electron 重启重置 `auto`，同一 Electron 存活期间 UI 重连重同步本地偏好）；last-write-wins 无多 UI 所有权/序号；仅显示门控，不改变 provider/consent/输入或既有标注文档/agent 光标；runtime 仅在明确 `off` 时输出 limitation；`runtime.ps1` 未改、无 dist 重建。验证（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）：实现泳道 `gofmt` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed、`node --check` main/preload/renderer passed、Node 121/121 pass；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）。详见 [`20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`](../../histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md)。

> **2026-12-21 真实 E2E 收敛（覆盖前文“无真实桌面/Electron/WGC E2E”；旧记录保留为历史）**：授权真机测试后 `scripts/tests/skydive/overlay-contract.mjs`（raw controller v0.2 + observer UI pipe + 真实 Electron UI-only + CDP，无模型/夹具）证据 `overlay-contract-run14`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`；覆盖 H-9 真实 Electron 开关/状态 overlay/关闭过滤/不恢复旧摘要/自动恢复/关闭能力跨 session 重启持久，H-10 真实消息 overlay/revision/幂等/duplicate/冲突/clear 隐藏消息与回复窗口，H-8 runtime UI-pipe 门控 fail-closed 与恢复。`scripts/tests/skydive/stub-overlay-history.mjs` 证据 `stub-overlay-history-run3`：`PASSED=true`，7 个脚本化 provider step 覆盖模型侧零帧历史元数据行与 `show_overlay` rev1/幂等/duplicate/rev2/陈旧冲突/clear `status=cleared`。**真实缺陷修复**：`clients/electron/src/main.js` `sendUiThinkingSummaryRequest` 未解包 `sendPipeRequest` 的 `{ok:true,value}`，导致 `drainThinkingSummarySync` 读 `response.policy=undefined`、破坏运行策略并使所有 `applyLlmOverlayStatus` 被拒（H-9 状态 overlay 不显示、同步似失败）；修复为返回 `response.value || {ok:false,error:'invalid_result'}` 并保留失败响应，`scripts/node-repl/thinking-summary.test.mjs` 增 `response.value` 回归断言。验证：Node 121/121、`node --check` main/preload/renderer exit 0、Go vet/build exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` pass、`git diff --check` exit 0；`runtime.ps1`/Go 未改；`OCU_MODEL_API_KEY` 缺失，无真实模型网络 E2E。限制：仅静态/单测覆盖的旧边界仍保留（元素锚点回退中心点、光标动画中间帧 WGC 采样、失败关闭仅单测注入等）；真实模型思维摘要文本/clear/revision 未 E2E；`internal/overlay` 仍为静态领域，当前 overlay 渲染由 Electron 参考宿主实现。详见 [`20261221-0100-skydive-real-e2e-contract-history-close.md`](../../histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md)。
