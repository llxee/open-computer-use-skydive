# Skydive M-7 real probe: taskbar hover reveal, clock flyout, Start click and UWP observation boundary

Date: 2026-12-20

## Background

The earlier `desktop-open.mjs` probe (evidence `desktop-open-run7`) reported the primary taskbar as "already visible" and taskbar/Start clicks as blocked by occlusion. Re-measurement with corrected probe logic showed that claim was wrong: the primary taskbar is auto-hidden, but `IsWindowVisible` stays true with the full rect `{0,1492,2560,108}` even while hidden. This probe updates `desktop-open.mjs` to reveal the taskbar with a single absolute mouse move to the last screen row at the primary taskbar centre and re-runs the M-7 taskbar/clock/Start/hotkey path.

## Changes

- `scripts/tests/skydive/desktop-open.mjs` (uncommitted test change from the prior lane; this documentation-only lane did not modify source/test files): taskbar reveal via `SendInput` `ABSOLUTE|VIRTUALDESK` to the last screen row at the primary taskbar centre `(1280,1599)` (derived from the primary taskbar rect, not virtual-screen centre x `2560`, which is a monitor boundary); hide check by moving away to `(1280,800)`; clock click at `(2500,1546)` from `TrayNotifyWnd` -> `Shell_TrayWnd` root; Start click at `(41,1546)` from observed `StartButton`; foreground release via authorized `Ctrl+Alt+E` (activates already-running Everything) so Escape after Start restores the app foreground; cleanup closes only probe-opened windows and checks taskbar hidden again.
- No runtime/source changes beyond the probe test script; no user settings changed.

## Verification (`desktop-open-run17`)

Evidence id `desktop-open-run17`; evidence files live under the OS temp dir (`<TEMP>/opencode/skydive-test/`) and are not committed.

- `passed=true`, `failedChecks=[]`; summary `checks` has 10 entries: 7 boolean checks are true (`taskbarRevealedOnHover=true`, `hotkeyActivatedProgram=true`, `clockFlyoutOpened=true`, `flyoutClosed=true`, `startMenuOpened=true`, `taskbarHiddenAfterLeave=true`, `cleanupOk=true`); `appClosed` and `hotkeyOpenedNewWindow` are `not-applicable`; `appOpenedFromStart="blocked"`.
- Taskbar reveal/hide: primary taskbar is auto-hidden. `IsWindowVisible` stays true with full rect `{0,1492,2560,108}` even while hidden (so earlier "already visible" detection was wrong). A single absolute move to `(1280,1599)` reveals `Shell_TrayWnd`; moving away to `(1280,800)` hides it. The reveal point must use the primary taskbar rect; virtual-screen centre x (`2560`) is the monitor boundary.
- Clock: `(2500,1546)` (`TrayNotifyWnd` -> `Shell_TrayWnd` root), `desktopPoint` click `ok`/`delivered`; foreground `Everything` -> `通知中心`; close click `delivered`; foreground after close `Shell_TrayWnd`. Foreground then released via authorized `Ctrl+Alt+E` (activates the already-running Everything window) so the Escape after Start restores the app foreground.
- Start: `(41,1546)` observed `StartButton`; `desktopPoint` click `ok`/`delivered` from the same snapshot as hover (no long observe between). Foreground after click was `Windows.UI.Core.CoreWindow` title `搜索`, pid 20120, `SearchHost`, hwnd 132026. Runtime observation after the click nevertheless reported `startMenu.visible=false` and `foregroundWindow=null`; `observe(windowId=132026)` returned `action/target_not_found` — the UWP/compositor Start/search CoreWindow is not enumerated/observable as a visible top-level window (UWP/shell observation boundary). Selecting Notepad/app from Start therefore could not be done safely (`appOpenedFromStart="blocked"`; no blind clicking or typing). Start was closed with a guarded raw `SendInput` Escape; `closedCleanly=true`; after-close foreground `Everything`. No Notepad was started.
- Hotkey: `Ctrl+Alt+E` result `{status:"ok", delivery:"delivered", foregroundChanged:true, limitations:["foreground_changed_after_chord_delivery"]}`. ~20ms foreground sampler: fixture -> Everything -> fixture. `hotkeyActivatedProgram=true`, `hotkeyOpenedNewWindow="not-applicable"` (Everything already running, pids 5948/27052 unchanged).
- Cleanup: `cleanupOk=true`; no settings changed; taskbar hidden after cleanup.

## Remaining limits

- The full M-7 "open an unstarted program via Start menu" LLM flow is still NOT verified. The boundary is observation of the Start/search UWP `CoreWindow` (and hit-testing of the cloaked window), not taskbar reveal or Start click delivery; runtime cannot observe the open Start surface as a visible top-level window, so no safe selection was attempted.
- Opening a program via Everything's own search UI or `Win+R` was not tested this round. Do not claim program opening passed.
- The probe is runtime-only (no model provider, no media/capture grant); it does not verify a full LLM turn.

## Files affected

- Docs: `docs/histories/2026-12/20261220-2115-skydive-m7-taskbar-start-clock-probe.md` (new)
- `docs/design-docs/skydive-realtime/17-desktop-mouse-window-opening-requirements.md`
- `docs/design-docs/skydive-realtime/14-requirements-priorities.md`
- `docs/design-docs/skydive-realtime/README.md`
- `scripts/tests/skydive/README.md`
- `docs/exec-plans/active/20261220-medium-plus-implementation.md`
- Evidence: `desktop-open-run17` under the OS temp dir, not committed.
- Uncommitted test change from the prior lane: `scripts/tests/skydive/desktop-open.mjs` (documented here, not committed by this lane).
