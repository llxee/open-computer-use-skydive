# Skydive H-1：帧与图片元数据暴露只读运行时媒体遥测

Date: 2026-12-20

## Background

H-1 已让 native helper 通过 `media.feedback`（`helperipc.Helper.MediaStatus`）提供实时媒体计数，并由 runtime 在 streaming `media.state` 时以 500ms 超时刷新缓存 `actual`/`droppedFrames`。但此前这些计数只出现在 `media.state`：`notifications/frame.meta` 与 v0.2 `images.pull` 的帧/结果元数据不携带真实 `measuredFps`/丢帧/Image Tap 计数，消费方只能看到 0 或自行猜测。

本切片为 additive 暴露：在既有元数据路径上附带真实缓存值，同时保持低开销、诚实（未知/过期报 0）与 v0.1 兼容。

## Changes

- **`internal/runtimecmd/rt_media_windows.go`**
  - 新增缓存 `rtMediaTelemetry`（`known`/`updatedAt` + `measuredFps`/`skippedFrames`/`imageTapEncoded`/`imageTapDropped`），TTL 为 `rtMediaTelemetryTTL = 5s`。
  - 从 streaming `media.state` 的 helper `MediaStatus` 结果及成功的 `media.start`/确认暂停后的采集恢复结果记录遥测；补充 `skippedFrames`/`droppedFrames` 解析（顶层或 `actual` 下）。
  - 在 `media.start`/`media.stop`/媒体丢失/降级/确认暂停/`media.configure` 等生命周期边界使缓存失效（`resetMediaTelemetryLocked`）。
  - `mediaTelemetryFieldsLocked` 将 5 个字段合并进 `notifications/frame.meta`（普通与中断元数据）以及 `images.pull` 帧/结果元数据：`measuredFps`、`skippedFrames`、`droppedFrames`、`imageTapEncoded`、`imageTapDropped`。
  - per-frame/`frame.meta` 路径**不新增 helper RPC**；未知、未刷新、已重置或超过 5s TTL 的缓存值如实报 0（`droppedFrames` 仍来自实时 sample header/status，保持生命周期重置语义）。
- **`internal/runtimecmd/rt_session_windows.go`**：`rtSession` 增加 `mediaTelemetry` 字段，并在媒体生命周期清理点重置。
- **`internal/runtimecmd/rt_v2_windows.go`**
  - `images.pull` 每个直接帧元数据及全部顶层结果变体（direct frames、空缓冲、chunked manifest、失败）通过 `mergeMediaTelemetry` 附带上述 5 个字段；既有字段与 chunked manifest 结构不变。
  - `media.configure` 失效遥测缓存并将 `droppedFrames` 重置为 0，直到新的 streaming `media.state` 刷新或实时 sample status 报告新值。
- **测试**
  - `internal/runtimecmd/rt_runtime_windows_test.go`：fake helper 支持 `MediaStatus`。
  - 新增 `internal/runtimecmd/rt_media_telemetry_windows_test.go`：覆盖未刷新时的诚实 0、刷新后 `measuredFps=7`/`skippedFrames=3`/`droppedFrames=11`/`imageTapEncoded=7`/`imageTapDropped=29` 同时出现在 `frame.meta` 与 `images.pull`、过期缓存回退 0、`media.configure` 重置、`media.stop` 清理，以及 helper 不可用时诚实报 0。

## Verification (static/unit only)

```text
gofmt touched files                     -> clean (CRLF warnings only)
go test ./internal/runtimecmd -count=1  -> ok 12.186s
go test ./internal/helperipc -count=1   -> ok
go test . -run TestLegacyMCP            -> ok
go vet ./...                            -> exit 0
go build ./...                          -> exit 0
git diff --check                        -> exit 0 (CRLF warnings only)
```

本轮未重跑真实桌面/Electron E2E；以上仅为静态与单元测试，不宣称真实设备端到端验证。

## Remaining limits

- 遥测值来自缓存的 helper `media.feedback` 快照（TTL 5s），per-frame/`images.pull` 路径不主动查询 helper；未刷新或过期即报 0，消费方不能把 0 当作“确定无丢帧”。
- 真实桌面 E2E 未在本轮重跑；真实 WGC 链路下的 `frame.meta`/`images.pull` 新字段仅由单测覆盖。
- `droppedFrames` 仍由实时 sample header/status 维护，与 `media.feedback` 缓存可能短暂不同步；configure 后到首次刷新前为 0。
- 既有其他限制（硬件 MFT degraded、完整 M-7 开窗流程、H-11 历史帧未实现等）不变。

## Files affected

- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_media_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_session_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_v2_windows.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_runtime_windows_test.go`
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_media_telemetry_windows_test.go`
- Docs: `docs/design-docs/skydive-realtime/14-requirements-priorities.md`、`15-next-phase-requirements-baseline.md`、`README.md`、`18-display-capture-requirements.md`、`02-media-pipeline.md`、`01-session-core-and-protocol.md`、`scripts/tests/skydive/README.md`、`docs/exec-plans/active/20261220-medium-plus-implementation.md`、`docs/ARCHITECTURE.md`、本 history
