# Skydive M-7 real probe: taskbar/Start blocked by occlusion, `Ctrl+Alt+E` delivers to Everything

Date: 2026-12-20

## Background

The M-7 "open a program with the mouse" flow still lacked a real probe of the taskbar/Start path and of the `Ctrl+Alt+E` hotkey path. Earlier notes recorded the taskbar as auto-hidden and covered by fullscreen Edge. This probe re-measured the current desktop arrangement and recorded every point, window id, class, process and rect in its summary JSON instead of assuming the earlier picture.

## Changes

- New `scripts/tests/skydive/desktop-open.mjs`: runtime-only probe (desktop observe, hover, `desktopPoint`/`desktopElement`, `press_key`); no model provider, no media start and no capture grant. It observes the desktop, hovers the bottom edge, sends `Ctrl+Alt+E` from a throwaway WPF fixture with a ~20 ms foreground sampler, records Everything window/process evidence, attempts a taskbar clock click only when its own hit-test says the point belongs to the observed taskbar, attempts a Start `desktopElement` click, moves the pointer away, and cleans up.
- New `scripts/tests/skydive/windows/close-window.ps1`: posts `WM_CLOSE` (no focus change, no forced terminate) and is used only for windows the probe itself opened.

## Findings (`desktop-open-run7`)

- `virtualScreen` 5120x1600. `Shell_TrayWnd` {0,1492,2560,108} was already visible at baseline, i.e. the taskbar is **not** auto-hidden; `Shell_SecondaryTrayWnd` {2560,1368,2560,72}. Hover-to-reveal and hide-after-leave are therefore honestly `not-applicable`, not passes.
- Taskbar/Start clicks were blocked by **occlusion, not security**: the primary taskbar point hit-tests to the OpenCode `RuneWindow` (hwnd 24708162 / pid 40576), the secondary taskbar to Edge. The clock click was not sent because of the probe's own hit-test guard, and the Start `desktopElement` click was refused by the runtime with `action/stale_target` (`The window under the desktop element point changed`). No covering window was clicked, moved or closed; no user setting was changed.
- `Ctrl+Alt+E`: Everything was already running (visible `EVERYTHING` window hwnd 7026446 / pid 27052; pids 5948/27052). A `RegisterHotKey` probe returns win32Error 1409 / alreadyRegistered. After the chord fix the `press_key` result is `ok`/`delivered`; the ~20 ms sampler caught fixture -> Everything -> fixture; `hotkeyActivatedProgram=true`, `hotkeyOpenedNewWindow="not-applicable"` (no new window or process), fixture `chordCount=0`. Everything was left untouched.
- `cleanupOk`; no Notepad was started.

## Conclusion

The full "open a program" flow is blocked by the current window arrangement (the taskbar is occluded by app windows), not by a runtime or security block. With the covering windows moved or minimized by the user, the same probe should be able to exercise the clock flyout and the Start menu.

## Limits

- Only the occlusion path was exercised; the clock flyout, Start menu and app-launch checks stayed `not-applicable`/blocked.
- The WPF fixture is only a foreground chord target; the chord's effect on Everything comes from its global hotkey and is environmental, not a controlled delivery proof.
- The probe is runtime-only and does not verify capture, media or a full LLM turn.

## Files affected

- `scripts/tests/skydive/desktop-open.mjs` (new)
- `scripts/tests/skydive/windows/close-window.ps1` (new)
- Docs: `docs/design-docs/skydive-realtime/{14-requirements-priorities,17-desktop-mouse-window-opening-requirements}.md`, `scripts/tests/skydive/README.md`, `docs/exec-plans/active/20261220-medium-plus-implementation.md`
