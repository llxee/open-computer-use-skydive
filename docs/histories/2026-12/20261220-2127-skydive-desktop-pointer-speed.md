# Skydive desktop pointer movement speed and desktop-only `move` action

Date: 2026-12-20

## Background

M-7 desktop mouse actions (`click`/`hover`/`drag` on `desktopPoint`/`desktopElement`) moved the system pointer by teleporting to the target: a desktop click jumped straight to the point, hover jumped and then dwelled for `durationMs`, and drag interpolated only from an explicit `durationMs`. The user asked for configurable desktop pointer movement speed and a desktop-only pointer move action so the pointer can travel like a real user's, without pressing any button.

This work adds an additive v0.2 desktop-only `move` action and an optional `speedPxPerSec` parameter on desktop-target click/hover/drag. Existing behavior without `speedPxPerSec` (teleport click, `durationMs` hover/drag) is unchanged. The real desktop/Electron E2E was intentionally not run this turn (user asked not to take PC control); verification is static only.

## Contract

- New action type `move`:
  - Target: `desktopPoint` or `desktopElement` only (other target kinds rejected).
  - Params: `{"method":"auto","speedPxPerSec":N}`; `method` only `auto`; `speedPxPerSec` optional, default `1200`, range `50..20000` (physical pixels per second).
  - Moves the pointer with real `SendInput` absolute interpolation and never presses a mouse button.
  - Same desktop preflight/hit/integrity/UIPI/protected-target consent flow as hover; returns `delivered` after the pointer arrives and a fresh hit validation; performs no window discovery.
- Optional `speedPxPerSec` (`50..20000`) on desktop-target `click`/`hover` (approach travel from the current pointer position to the target instead of jumping) and on desktop `drag` (button-held travel from start to destination). On drag, `speedPxPerSec` cannot be combined with an explicit `durationMs` (rejected: `params.speedPxPerSec` `conflicts_with_durationMs`); drag duration is derived from distance / speed.
- Travel time is `distance / speed` (ceiling milliseconds, minimum 1 ms when distance is non-zero). If the computed travel needs more than 5000 ms (`MaxDesktopMoveDurationMs` / `DesktopMaxMoveDurationMs`), the action is refused before any input is sent.
- `speedPxPerSec` is rejected on non-desktop targets (`requires_desktop_point`).
- Without `speedPxPerSec`, existing teleport click and `durationMs` hover/drag behavior is unchanged.
- Capabilities `extensions.desktop.mouse`: `move: true`, `minMoveSpeedPxPerSec: 50`, `maxMoveSpeedPxPerSec: 20000`, `defaultMoveSpeedPxPerSec: 1200`.
- Go constants: `rtproto` `MinDesktopPointerSpeedPxPerSec=50` / `MaxDesktopPointerSpeedPxPerSec=20000` / `DefaultDesktopPointerSpeedPxPerSec=1200`; `rtcore` `MinDesktopSpeedPxPerSec=50` / `MaxDesktopSpeedPxPerSec=20000` / `DefaultDesktopMoveSpeedPxPerSec=1200`.
- Provider `perform_action` action enum adds `move`; params schema adds optional integer `speedPxPerSec` 50..20000; system prompt rule 12 and tool/param descriptions updated. `perform_actions` reuses the same single-action schema.

## Changes

### Go (`internal/rtcore`)

- `action.go`: new speed constants; `ParseActionObject` accepts `move` and restricts it (like hover/drag) to `desktopPoint`/`desktopElement`; `parseActionParams`:
  - `click`: accepts `speedPxPerSec` only for desktop target kinds, validated 50..20000.
  - `hover`: accepts `speedPxPerSec` 50..20000 alongside `durationMs`.
  - `move`: only `method` (`auto`) and `speedPxPerSec`; defaults `method:"auto"` and speed `1200`.
  - `drag`: accepts `speedPxPerSec`; rejects combining it with `durationMs`; otherwise keeps `durationMs` default/normalization as before.
- `action_test.go`: validation cases for move target/speed/method bounds, speed on non-desktop targets, drag speed/duration conflict, click/hover speed.

### Go (`internal/rtproto`)

- `version.go`: pointer speed constants and `extensions.desktop.mouse` capability fields (`move`, min/max/default move speed).
- `rtproto_test.go`: asserts the new capability values/constants.

### Go (`internal/runtimecmd`)

- `rt_actions_windows.go`: `buildConsentDisplay` includes `speedPxPerSec` in consent target/summary text for click/hover/drag and adds a `move` case (`Moves the system pointer via SendInput at a bounded speed; no mouse button is pressed and no window is opened.`).
- `rt_desktop_windows.go`: `dispatchRealtimeDesktopAction` sends `speed_px_per_sec` for click/hover/drag when present; adds `move` (defaults speed to `DefaultDesktopMoveSpeedPxPerSec`, sends `speed_px_per_sec`, no `duration_ms`); drag omits `duration_ms` when speed is given.
- Tests in `rt_desktop_windows_test.go` cover move/speed dispatch (`TestDispatchDesktopMoveAndSpeedRequests` and `TestV2Desktop` cases).

### Runtime PowerShell (`apps/OpenComputerUseWindows/runtime.ps1`)

- Constants `DesktopMinPointerSpeedPxPerSec=50`, `DesktopMaxPointerSpeedPxPerSec=20000`, `DesktopDefaultMoveSpeedPxPerSec=1200`.
- New helpers:
  - `Get-DesktopPointerTravelDurationMs`: distance-derived travel duration in ms (ceiling, minimum 1 ms for non-zero distance; 0 for zero distance or non-positive speed).
  - `Move-DesktopPointerSmooth`: 16 ms-stepped absolute `SendInput` interpolation (at least 2 steps); also reused by drag.
- `Invoke-RealtimeDesktopAction` supports `click`/`hover`/`drag`/`move`:
  - accepts `move`; validates `speed_px_per_sec` range 50..20000; `move` defaults to 1200 px/s.
  - rejects drag with both `duration_ms` and `speed_px_per_sec`.
  - computes travel duration (move/click/hover: current pointer position to target; drag: start to destination) and refuses travel >5000 ms before any input.
  - `move` does not trigger the "mouse button already held" refusal; smooth travel happens before pointer-at verification and fresh hit validation; `move` returns `delivered` without pressing buttons or window discovery.
  - drag travel uses `Move-DesktopPointerSmooth` with either explicit `durationMs` or speed-derived duration.

### Provider (`internal/agentopenai`)

- `provider.go`: `actionTypeEnum` adds `move`; `actionTargetSchema`/`actionParamsSchema`/`perform_action` description document `move` and optional `speedPxPerSec` (50..20000; drag overrides `durationMs` and cannot be combined with it; travel must complete within 5000 ms); system prompt rule 12 updated. `perform_actions` shares the single-action schema.
- `desktop_test.go` / `batch_test.go`: schema/parsing expectations updated for `move` and `speedPxPerSec`.

### Electron / tests

- No Electron main/renderer changes were needed; the desktop pointer path is runtime PowerShell + Go dispatch/provider schema.
- New `scripts/tests/windows-desktop-pointer-speed.test.ps1`: AST-extracts the production `Get-DesktopPointerTravelDurationMs` / `Move-DesktopPointerSmooth` helpers and runs them against Win32/Sleep doubles (3-4-5 triangle at 1000 px/s = 500 ms, at 50 px/s = 10000 ms, zero distance = 0, non-positive speed = 0, sub-millisecond rounds up to 1 ms, negative-origin distance 112 ms; smooth 160 ms move emits 11 stepped points with 16 ms sleeps; minimum 2 steps; negative-origin interpolation).
- `scripts/tests/skydive/desktop-window.mjs`: adds a `desktop-move` step (`move` with `speedPxPerSec: 900` to the drag target, checking `ok`/`delivered`) and gives the hover action an approach `speedPxPerSec: 1200`. The script was only `node --check`ed this turn; the real E2E was NOT run.

## Static verification (this turn; no real desktop/Electron E2E)

- `gofmt` clean.
- `go vet ./...` exit 0.
- `go build ./...` exit 0.
- `go test ./internal/runtimecmd -run 'TestDispatchDesktopMoveAndSpeedRequests|TestV2Desktop'` passed.
- The implementation lane also ran the full `go test ./internal/... -count=1 -timeout 240s` and legacy `TestLegacyMCP`; this documentation lane did not re-run them.
- `scripts/tests/windows-desktop-pointer-speed.test.ps1` passed under both `powershell.exe` 5.1 and `pwsh`.
- `runtime.ps1` PowerShell parser: 0 errors.
- `node --check scripts/tests/skydive/desktop-window.mjs` exit 0.
- `git diff --check` run by the docs lane (see final report).

## Remaining limits

- Real desktop/Electron E2E (`scripts/tests/skydive/desktop-window.mjs` with the `desktop-move` step and hover approach speed) was intentionally NOT re-run this turn (user asked not to take PC control). It awaits real desktop verification; do not claim it passed.
- Slow speeds that would need more than 5000 ms of travel are rejected before input (for example 50 px/s beyond 250 px distance, or 1200 px/s beyond 6000 px distance).
- `speedPxPerSec` applies only to desktop pointer actions (`desktopPoint`/`desktopElement`); the window-element UIA path is unchanged.
- Hover dwell time (`durationMs`) remains separate from approach travel speed: the pointer travels to the target at the given speed, then dwells for `durationMs`.
- `move`/`hover`/`drag` still perform no window discovery (click-only).
- No new real-device or real-model verification was performed; the move/speed steps in the E2E script are untested on a live desktop as of this change.

## Files affected

- `apps/OpenComputerUseWindows/internal/agentopenai/{provider.go,desktop_test.go,batch_test.go}`
- `apps/OpenComputerUseWindows/internal/rtcore/{action.go,action_test.go}`
- `apps/OpenComputerUseWindows/internal/rtproto/{version.go,rtproto_test.go}`
- `apps/OpenComputerUseWindows/internal/runtimecmd/{rt_actions_windows.go,rt_desktop_windows.go,rt_desktop_windows_test.go}`
- `apps/OpenComputerUseWindows/runtime.ps1`
- `scripts/tests/skydive/desktop-window.mjs`
- `scripts/tests/windows-desktop-pointer-speed.test.ps1` (new)
- Docs: `docs/design-docs/skydive-realtime/{17-desktop-mouse-window-opening-requirements,14-requirements-priorities,16-batched-input-requirements}.md`, `scripts/tests/skydive/README.md`, `docs/exec-plans/active/20261220-medium-plus-implementation.md`, this history
