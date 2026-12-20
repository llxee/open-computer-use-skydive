# Skydive H-10 元素锚点 frame 解析与 host 回复路由单测

日期：2026-12-20

## 背景

H-10 overlay 沟通此前元素锚点只能回退到视口中心：runtime 快照里已有元素几何，但转发给 Electron 的 `ui.overlayMessage` 没有携带。同时 host 的回复路由只有真实模型 E2E 覆盖，缺少针对默认中断语义、stop、ignore/无效 payload 与快捷回复映射的单元测试。本记录归档本轮实现与测试，并如实记录仍未解决的队列策略限制。

## 主要改动

- **`internal/runtimecmd/rt_overlay_show_windows.go`**：对已通过闭合 schema 校验的 element anchor，从当前 session 快照（窗口元素或桌面元素）解析元素 frame，并向 `ui.overlayMessage` 中的 anchor 附加 additive `frame:{x,y,width,height}`（屏幕物理像素）。解析要求 snapshot id、session id 与 epoch 全部匹配；快照缺失/过期、未知 element index 或 frame 不可转发（零/负尺寸、坐标或尺寸越界）时不附加 frame。客户端自带的 `frame` 仍被闭合请求 schema 拒绝。
- **`clients/electron/src/overlay/llm-message-model.mjs`**：严格校验 `frame`（仅允许 element anchor，键集合固定，整数坐标/尺寸有界）；`resolveOverlayGraphics` 用 `window.screenX/screenY/devicePixelRatio` 把屏幕物理像素映射为 overlay 本地 CSS 像素。缺失或完全在视口外的 frame 保持既有中心点 fallback（`resolved:false`、`fallback:true`），部分可见的 frame 夹取到视口边缘。
- **`clients/electron/src/overlay/llm-message-overlay.js`**：渲染时把 `window.screenX`、`window.screenY`、`window.devicePixelRatio` 作为 viewport 信息传给 `resolveOverlayGraphics`。
- **`cmd/skydive-agent-host/main_test.go`**（新增）：以 stub adapter/provider 构建真实 `agentbackend.Backend`，覆盖 host 回复路由的默认中断语义、stop→Cancel、ignore/无效 payload 无副作用、ack/clarify 映射到 `SubmitInput`。

## 测试

- Go（`internal/runtimecmd`）：新增 `TestOverlayShowElementAnchorFrameComesFromLatestSnapshot`，覆盖最新快照解析 frame、未知 index、过期 snapshotId、windowPoint 不带 frame、零尺寸元素 frame 不转发；`TestOverlayShowRequiresV2AndValidates` 增加客户端自带 `frame`（element/windowPoint）拒绝用例。
- Go（`cmd/skydive-agent-host`）：`TestHandleUserReplyTextInterruptsByDefault`、`TestHandleUserReplyStopCancelsTurn`、`TestHandleUserReplyIgnoreAndInvalidPayloadsAreInert`、`TestHandleUserReplyQuickAckAndClarifyMapToSubmitInput`。
- Node：`scripts/node-repl/llm-message-overlay.test.mjs` 增加 frame 严格校验与解析/拒绝用例（缺失键、多余键、非整数、越界、非正尺寸、windowPoint 带 frame；视口映射、screen origin 偏移、视口外回退、部分可见夹取），9/9 通过。

## 验证

```text
go test ./internal/runtimecmd ./internal/agentbackend   -> ok
go test ./cmd/skydive-agent-host                          -> ok
node --test scripts/node-repl/llm-message-overlay.test.mjs -> 9 pass / 0 fail
git diff --check                                          -> exit 0
```

## 剩余限制

- host 从未选择 queue `TurnPolicy`（`agentbackend` 支持它并有其自身测试）；在 queue 策略下 host 的 `waitTurn` 会在首个 turn 完成后关闭 backend，从而取消排队回复；支持 queue 需要 host 改动。
- 标准的排队/非中断回复策略未暴露，也未单独 E2E 测试（默认中断语义已由真实模型 E2E 覆盖）。
- 元素锚点仅在快照缺失/过期或 frame 不在 overlay 视口内时回退中心点。

## 受影响文件

- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_show_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_show_windows_test.go`
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main_test.go`
- `clients/electron/src/overlay/llm-message-model.mjs`
- `clients/electron/src/overlay/llm-message-overlay.js`
- `scripts/node-repl/llm-message-overlay.test.mjs`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
- `docs/design-docs/skydive-realtime/20-overlay-communication-requirements.md`
- `docs/exec-plans/active/20261220-medium-plus-implementation.md`
