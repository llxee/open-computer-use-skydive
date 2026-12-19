# Skydive 有界分块图片资源传输（images.chunk）与真实模型验证

日期：2026-12-20

## 背景

H-8/M-5 的 native helper WIC JPEG `image_tap` 已可产出显示器图像帧并经 `images.pull` 有界 base64 直传，但单帧超过 64KiB 控制帧预算时只能重编码/缩小（`image_reencoded_for_control_budget`），专用 chunked resource 传输一直标记为 `chunked_resource_not_wired`。本轮由 orchestrator 实现 additive v0.2 分块资源传输并在真实 runtime/helper/真实模型链路上验证；本记录归档文档与提交（文档步骤未修改源码/测试）。

## 设计/API（v0.2 additive，v0.1/旧路径冻结）

- **`internal/rtproto`**：
  - 新增 `ImageResourceChunkBytes = 16<<10`（16 KiB 原始块）；严格 closed-schema `ImageChunkParams{resourceId, transferId, chunkIndex}` 与 `DecodeImageChunkParams` 校验（resourceId/transferId 格式与长度、chunkIndex 范围）。
  - 能力更新：`chunkedResourceSupported: true`、`chunkedResourceMethod: "images.chunk"`、`chunkedResourceChunkBytes: 16384`；移除 limitations 中的 `chunked_resource_not_wired`（剩余限制从 `overlay_exclusion_unverified`、desktop drag/hover、desktop shell UWP 开始；overlay 像素矩阵约 10% 未覆盖的保守限制保留）。
- **`internal/runtimecmd`**：
  - `rtV2State.imageResource` 保存单个最新 session-local 图片资源（30s TTL），在 session reset/配置变更/`media.stop`/media lost/pause/session clear 时清除。
  - `images.pull` 仍优先在有界 64KiB 内使用 direct base64 帧；当单帧超过 direct 预算且无法装入时，改为返回 `manifest` + 空 `chunks` + `resource` 描述符（`resourceId`、transport `chunked`、`chunkSizeBytes`、`chunkCount`、`totalBytes`、`expiresAt`），保留**精确原始 JPEG 字节与元数据**，不再为控制预算强制重编码；仅当 `PlanImageTransfer` 失败时保留旧 `image_reencoded_for_control_budget` 回退。
  - 新增 v0.2-only `images.chunk` RPC：校验 `resourceId`/`transferId`/`chunkIndex` 与 TTL，返回有界块响应（16KiB 原始字节解码后 base64，远低于 64KiB 控制帧）及元数据；错误/被替换/过期/已清除资源返回 `images/unavailable`；新的 pull 替换前一个资源（same-session 仅保留最新一个）。
- **`internal/runtimeadapters`**：`images.pull` 响应解析可选 `resource` 描述符；在拉块前校验 resource id/transport/chunkCount/totalBytes 与 manifest counts；拒绝同时混用 frames+resource 或 inline chunks+resource；经 `images.chunk` 顺序获取每块并校验响应 `state`/`resourceId`/`transferId`/`chunkIndex`/`frameId`/`totalBytes`，复用既有严格 `decodeChunkedFrames` 组装；单次请求最多 4096 块（`max 4096 chunks/request`）。注释同步更新。
- **测试**：`rtproto` 能力期望 + `TestDecodeImageChunkParams`；runtimecmd `TestV2ImageTapStartOptionsAndDirectPull` limitations 期望、`TestV2ImagesPullOversizedFrameUsesChunkedResource`（经 chunks 精确还原完整 JPEG 字节、块元数据/offset/预算、错误资源/越界/畸形/资源变更/`media.stop` 清除）、`TestV2ImagesPullMultipleFramesBudgetDropsOldest` 处理 chunked 最新帧回退、`TestV2MethodsGatedAndConfigurePull` 门控 `images.chunk`；adapter `TestRequestImagesChunkedResourceFetch` 与 `TestRequestImagesChunkedResourceMalformedAndErrors`（count 不匹配、>4096 块、混用 inline chunks、chunk 元数据/资源不匹配）；`helperInt` 增加 uint64/uint 支持。

## 真实验证（仓库外 `<TEMP>\opencode\skydive-test\`，不提交；API key 未打印/写入）

- **`media-probe-1797723277443`**：真实 WGC helper 1280x800@50% pull 返回 manifest + resource 描述符（`chunks:[]`、resource 字段存在，limitations 仅剩 `overlay_exclusion_unverified`），证明真实 JPEG 上 runtime 的 chunked 回退路径生效。
- **`real-model-chunked-20261220-073505`**：重建 dist runtime/host 后真实模型 E2E `passed=true failedChecks=[]`；DeepSeek V4.1 Flash host usage `imagesRequested=2`/`imagesReceived=2`、`actionsSubmitted=1`（受保护点击在 consent wait 后 delivered）、`consentsRequested=1`、`turnDurationMs=17440.758`、`image_requests=2`/`image_total_ms=35.535`、TTFT 3790.040/3298.731 ms、最终 fixture clicked；证明 adapter 分块获取在真实模型/runtime/helper 链路端到端可用。

## 静态检查（本轮）

- `gofmt -l internal cmd` 0；`go build ./...` exit 0；`go vet ./...` exit 0；`go test ./internal/... -count=1 -timeout 240s` 全部通过；legacy `TestLegacyMCP` ok；`git diff --check` exit 0（仅 CRLF 提示）。本地重建 `dist/windows/amd64/open-computer-use.exe` 与 `skydive-agent-host.exe`（ignored/不提交）。本轮无 JS/Node 改动，既有 Node 85/85 不受影响。

## 剩余限制与后续

- **H-8/M-5**：`overlay_exclusion_unverified` 保守保留（完整自有 overlay 像素矩阵未全部采样，约 10% 矩阵覆盖仍需补测；状态卡/回复面板/agent 光标/标注/停止等）；多显示器/指定窗口/桌面范围扩展仍为 L-2/Low。单 session 仅保留单个最新图片资源（新 pull/生命周期/30s TTL 清除），adapter 单请求最多 4096 块；direct base64 仍用于帧可装入 64KiB 预算时。
- **其他未闭环**：H-2 硬件 H.264 MFT 仍 degraded；H-6 `.github/workflows/windows-interactive-e2e.yml` 未在自托管交互桌面 runner 实际运行；M-7 完整桌面快捷方式/开始菜单/任务栏/UWP 开窗流程与 hover/drag 未验证/未实现（该机 `HideIcons=1`、任务栏自动隐藏、Start11/cloaked 表面）；M-6 `Ctrl+Alt+E` 未被 WPF PreviewKeyDown 观察到（AltGr/系统键语义；`Ctrl+A`/`Ctrl+Shift+E` delivered）；H-10 模型被打断后重复 `show_overlay` 数次（提示词/模型行为观察，可选收紧 prompt）；host 标准排队/非中断回复策略未单独测试；通用 `method:"global"` 仍拒绝/`globalInput=unavailable`，v0.1 不变。
- 文档同步：`14-requirements-priorities.md`（顶部进展、M-5/H-8 行、§5.14 追加、§6 链接）、`15-next-phase-requirements-baseline.md`、`docs/ARCHITECTURE.md`、`18-display-capture-requirements.md`、`docs/design-docs/skydive-realtime/README.md`、执行计划、`scripts/tests/skydive/README.md`。
