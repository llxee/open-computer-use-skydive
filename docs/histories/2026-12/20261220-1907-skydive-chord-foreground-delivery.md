# Skydive chord delivery: post-delivery foreground change reported instead of a backend failure

Date: 2026-12-20

## Background

A fully injected chord (`Ctrl+Alt+E`, Everything's global hotkey) was reported as `protocol/internal_error` with the message `Action backend failed`. `Send-KeyChord` had already injected and released the whole chord, then its post-delivery foreground assert threw because Everything took the foreground. The Go mapping turned the non-OK PowerShell response into an internal error, discarding both the PowerShell error text and the fact that the keys had been delivered. The real desktop probe `desktop-open-run7` showed the chord had actually activated Everything while the runtime reported a failure.

## Changes

- `apps/OpenComputerUseWindows/runtime.ps1` `Send-KeyChord`: only the post-delivery `Assert-KeyChordEventTarget` is wrapped; a failure there no longer aborts the action. The function returns `delivered` + `foregroundChanged`, and every pressed key is still released in reverse order in `finally`. The asserts before each modifier/base key still abort mid-sequence.
- `Invoke-RealtimeAction` `press_key`: returns `ok`/`delivered`/`foregroundChanged` from the dispatch result.
- `apps/OpenComputerUseWindows/internal/runtimecmd/rt_actions_windows.go`: `psActionResponse` gains `ForegroundChanged`. On the OK path a foreground change produces `ok`/`delivered` with the result extra `foregroundChanged:true` and the limitation `foreground_changed_after_chord_delivery`. Non-OK responses keep the existing mapping, so mid-sequence aborts still error.
- `scripts/tests/skydive/chord-action.mjs`: header comment updated to the new semantics (the Everything hotkey steals focus after delivery, so `ctrl+alt+e` reports `ok`/`delivered` with `foregroundChanged=true` rather than an abort).

## Tests

- New `scripts/tests/windows-key-chord.test.ps1`: AST-extracts the production chord functions from `runtime.ps1` and runs them against a Win32 fault-injection double. Cases: no foreground change -> `delivered`/`foregroundChanged=false` with the exact `ctrl`/`alt`/`e` down then `e`/`alt`/`ctrl` up order; focus lost after `e` down -> `delivered`/`foregroundChanged=true` with all keys released; focus lost after `ctrl` down -> throws `not the foreground` with only `ctrl` down/up recorded. Passing under Windows PowerShell 5.1 and pwsh 7.
- `TestRealtimePressKeyChordDispatch` (`rt_chords_windows_test.go`) extended: a second chord whose fake action response reports `foregroundChanged` must yield `ok`/`delivered`, `foregroundChanged:true` and the limitation (dispatch count 2). `rt_runtime_windows_test.go`'s fake observation state gained the `actionForegroundChanged` knob.
- `gofmt` clean; `go vet ./...` and `go build ./...` exit 0; `go test ./internal/runtimecmd ./internal/rtcore` ok.

## Real verification (evidence outside the repo, not committed)

- `desktop-open-run7`: `press_key` `ctrl+alt+e` result `status=ok`/`delivery=delivered`. The ~20 ms foreground sampler recorded fixture -> Everything (hwnd 7026446 / pid 27052) -> fixture. The fixture was foreground again when the post-delivery assert ran, so `foregroundChanged` was not triggered in this run.

## Limits

- No real-desktop case with `foregroundChanged=true` has been observed; that branch is covered by unit tests only.
- Action-result details are still not serialized beyond the existing result payload; no new detail channel was added.
- A foreground change after a chord is an observation, not proof that the chord reached the intended app: Everything's global hotkey legitimately consumed it.

## Files affected

- `apps/OpenComputerUseWindows/runtime.ps1`
- `apps/OpenComputerUseWindows/internal/runtimecmd/{rt_actions_windows.go,rt_chords_windows_test.go,rt_runtime_windows_test.go}`
- `scripts/tests/windows-key-chord.test.ps1` (new)
- `scripts/tests/skydive/chord-action.mjs`
- Docs: `docs/design-docs/skydive-realtime/{14-requirements-priorities,16-batched-input-requirements,17-desktop-mouse-window-opening-requirements}.md`, `scripts/tests/skydive/README.md`, `docs/exec-plans/active/20261220-medium-plus-implementation.md`
