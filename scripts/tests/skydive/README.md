# Skydive Windows realtime test kit

Reusable, repo-contained, parameterized scripts for controlled real-device Skydive tests on an
interactive Windows desktop: Electron reference host (`clients/electron`) + `runtime serve` +
native helper + WPF/WinForms fixtures + native Electron dialogs.

No external dependencies beyond Node.js >= 22 (global `fetch`/`WebSocket`) and Windows PowerShell
(`powershell.exe`, used for the fixtures and Win32 helpers). All evidence is written as JSON/text
under the chosen `--out` directory.

## Safety / preconditions

- Run on an interactive desktop you own; do not run parallel GUI tests. Only the reference Electron
  host is driven (never the user's default browser). Only fixture windows and Electron's own native
  dialogs receive input.
- `e2e.mjs`, `grant-reuse.mjs`, `slow-uia.mjs`, and `real-model.mjs` refuse to start when
  `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json`,
  `%LOCALAPPDATA%\OpenComputerUse\protected-targets.json`, a runtime/helper process, or the CDP port
  already exists/responds. They never overwrite an existing `protected-targets.json`.
- `e2e.mjs`, `protected-negative.mjs`, and `real-model.mjs` (via the shared harness) create a
  temporary `protected-targets.json` for the fixture window title and remove it on exit (only if
  they created it). `grant-reuse.mjs`, `slow-uia.mjs`, `actions-text.mjs`, and
  `job-object-kill.mjs` do not need or create `protected-targets.json`; they still verify it is
  absent before and after the run. No script reads or logs the runtime endpoint token; each closes
  only its own Electron/fixture/runtime processes and leaves pre-existing unrelated processes (e.g.
  npm `open-computer-use.exe mcp`) untouched.
- Evidence files contain UI state, SDP, socket lists, and pixel statistics only; no screenshots or
  video files are written. Pixel sampling reads decoded frames from `<video>` into memory.
- The PowerShell helper scripts use ASCII-only source and emit JSON. On non-ASCII locales,
  `powershell.exe` may mangle non-ASCII window titles in JSON output; ASCII fields (hwnd, rect,
  className, state) are authoritative.
- Fixtures run under `powershell.exe` (not `pwsh.exe`) so the observed process name is
  `powershell`, matching the protected-target config template.
- An unrelated pre-existing `open-computer-use.exe ... mcp` process from an npm install is left
  untouched (it is not `runtime serve` and does not hold the endpoint).

## Layout

```
scripts/tests/skydive/
  e2e.mjs                     Full orchestrated E2E run with evidence + cleanup
  grant-reuse.mjs             Same-session media.stop/media.start grant-reuse E2E
  slow-uia.mjs                Slow UIA (>=3s fixture click) video-continuity E2E + actions.cancel variant
  actions-text.mjs            Realtime WPF set_value/type_text + stale snapshot/geometry E2E (WPF only; verified 2026-12-20)
  protected-negative.mjs      Protected-target deny/close/timeout/stale-target E2E (verified 2026-12-20)
  job-object-kill.mjs         Job Object hard-kill independent verification (verified 2026-12-20)
  desktop-open.mjs            M-7 desktop taskbar reveal/Start/clock/hotkey probe (runtime-only, no model provider)
  real-model.mjs              Real-model (DeepSeek V4.1 Flash/OpenCode Go) through Go host + UI-only Electron E2E
  stub-batch-actions.mjs      Deterministic batch-actions E2E via scriptable local stub LLM (no API key)
  stub-frame-push.mjs         Deterministic half-duplex per-step frame-push E2E (off/latest/window; no API key)
  daily-use.mjs               Daily text-mode E2E (Electron daily panel + Go interactive host; --mode stub|real|desktop|inspect|enter|native|taskbar)
  long-flow-real.mjs          Long-flow real-model native-input E2E (Wrong Path / Validation Recovery / Multi-Step Memory / Double-Click + Chord)
  status.mjs                  Print current renderer UI snapshot JSON
  connect-negotiate.mjs       Install RTCPeerConnection hook, click negotiation, wait DC ready
  session-start.mjs           Click session.start, wait attached
  media-start.mjs             Click media.start, wait streaming + video dimensions
  observe.mjs                 Observe a window handle via renderer UI
  click-action.mjs            Queue/submit element click, wait action result
  sample-video.mjs            Per-rect pixel stats from decoded <video>
  rvfc-stats.mjs              requestVideoFrameCallback frames/FPS/max-gap stats
  sdp-evidence.mjs            SDP candidate/stats evidence for captured PeerConnections
  stop-session.mjs            media.stop and/or session.stop
  lib/cdp.mjs                 CDP client, snapshot, SDP extraction, pixel/rVFC helpers
  lib/harness.mjs             Shared scenario harness (processes, dialogs, cleanup, sampling)
  lib/stub-llm-backend.mjs    Reusable scriptable OpenAI-compatible SSE /v1/chat/completions stub (no key)
  lib/args.mjs                Minimal CLI flag parser
  fixtures/wpf-fixture.ps1    WPF fixture: verifyButton + recordEditButton + editTarget TextBox
  fixtures/long-flow-fixture.ps1 Deterministic multi-panel WPF fixture for long-flow-real.mjs (in-window error/confirm overlays + state JSON)
                              (-ClickDelayMs, -EditDelayMs, -StateFile, -EditOutFile)
  fixtures/winforms-fixture.ps1 WinForms button fixture (UIA caveat below)
  windows/window-info.ps1     DPI-aware physical window rects + physical screen size (JSON)
  windows/window-move.ps1     Move a top-level window by dx/dy physical pixels (JSON; stale-target tests)
  windows/dialog-driver.ps1   Finds native dialog, records rect, holds, answers via keys / WM_CLOSE / timeout modes
  windows/sockets.ps1         UDP/TCP endpoints for given/related PIDs (JSON)
```

## Full E2E (one command)

From the repository root:

```powershell
$out = Join-Path $env:TEMP ("skydive-test-" + (Get-Date -Format 'yyyyMMdd-HHmmss'))
node scripts\tests\skydive\e2e.mjs --out $out --endurance-ms 12000
```

Exit code 0 means the orchestration completed; inspect `summary.json` (`error`, `checks`,
`cleanup`). Key options (all optional):

| Option | Default | Meaning |
| --- | --- | --- |
| `--repo <dir>` | repo root derived from script path | Repository root |
| `--out <dir>` | `%TEMP%\skydive-test-<stamp>` | Evidence output directory |
| `--runtime-exe <path>` | `<repo>\dist\windows\amd64\open-computer-use.exe` | Runtime executable |
| `--electron-exe <path>` | `<repo>\clients\electron\node_modules\electron\dist\electron.exe` | Electron binary |
| `--electron-dir <path>` | `<repo>\clients\electron` | Reference host app dir |
| `--cdp-port <n>` / `--cdp <url>` | `9222` / `http://127.0.0.1:<port>` | CDP endpoint (use a free port) |
| `--fixture wpf\|winforms` | `wpf` | Fixture kind |
| `--fixture-title <title>` | `OCU Real Verify Fixture` | Fixture window title (also temp protected-target match) |
| `--consent-hold-ms <ms>` | `400` | Delay before allow keys for capture consent |
| `--hold-ms <ms>` | `8000` | Max hold for protected-target confirm dialog (released by test) |
| `--endurance-ms <ms>` | `12000` | rVFC endurance window |
| `--skip-endurance` | off | Skip rVFC endurance step |

What `e2e.mjs` does:

1. Preflight, then writes the temporary protected-target config
   `{ "targets": [{ "processName": "powershell", "windowTitle": "<fixture-title>" }] }`.
2. Starts `runtime serve`, the WPF fixture (`powershell.exe`), and Electron with
   `--remote-debugging-port=<port>`; connects CDP to the renderer page.
3. Installs an `RTCPeerConnection` capture hook (also records constructor config such as
   `iceServers`), clicks negotiation, waits for `ocu.control` `initialize + ping ok`.
4. Starts a session, clicks `media.start`, answers the native capture-consent dialog with
   `+{TAB}{ENTER}` via `dialog-driver.ps1`, waits for streaming + video dimensions.
5. Observes the fixture window and picks the `verifyButton`/Button row.
6. Spawns `dialog-driver.ps1` holding until a release file appears, submits the click action,
   waits for the native protected-target confirm dialog, samples `<video>` pixels at the dialog
   physical rect, a non-overlapping background region, the indicator rect and a control rect
   (twice while held, once after close), releases the dialog with `+{TAB}{ENTER}`, waits for the
   action result, clicked file, and fixture title change.
7. Collects SDP candidate/stats evidence and UDP/TCP socket enumeration for runtime/Electron
   children/helper while streaming; records packet-capture availability (non-admin note).
8. Runs `requestVideoFrameCallback` stats for `--endurance-ms`.
9. Stops media, checks indicator target/window destruction and helper exit, snapshots media-extension
   files in repo and evidence dir, stops the session, then closes Electron/fixture, stops runtime,
   removes temp config/endpoint leftovers, and records leftover-process checks.

Evidence files include `summary.json`, `run.log`, `confirm-dialog.json`,
`video-dialog-samples.json`, `video-baseline.json`, `s1-evidence.json`, `s1-sdp-evidence.json`,
`sdp-0.local.txt`, `sdp-0.remote.txt`, `s1-sockets.json`, `endurance-rvfc.json`,
`media-files-check.json`, `fixture-clicked.txt`, `consent-state.json`, and process stdout/stderr logs.

## Manual step-by-step (using the same pieces)

```powershell
# 0) Preconditions: endpoint/protected-targets absent, port 9222 free.
# 1) Temporary protected-target config (remove in cleanup!):
$ocu = Join-Path $env:LOCALAPPDATA 'OpenComputerUse'
New-Item -ItemType Directory -Force $ocu | Out-Null
'{"targets":[{"processName":"powershell","windowTitle":"OCU Real Verify Fixture"}]}' |
  Set-Content -Encoding utf8 (Join-Path $ocu 'protected-targets.json')

# 2) Runtime, fixture, Electron (separate terminals or background jobs):
.\dist\windows\amd64\open-computer-use.exe runtime serve
powershell.exe -NoProfile -STA -ExecutionPolicy Bypass -WindowStyle Hidden -File `
  scripts\tests\skydive\fixtures\wpf-fixture.ps1 -OutFile "$env:TEMP\clicked.txt" `
  -Title 'OCU Real Verify Fixture' -ClickedTitle 'OCU Real Verify Fixture Clicked'
.\clients\electron\node_modules\electron\dist\electron.exe .\clients\electron --remote-debugging-port=9222

# 3) Negotiate / session / media (consent dialog answered by dialog-driver in another shell):
node scripts\tests\skydive\connect-negotiate.mjs
node scripts\tests\skydive\session-start.mjs
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts\tests\skydive\windows\dialog-driver.ps1 `
  -TargetPid <electron-main-pid> -StateFile "$env:TEMP\consent-state.json" -Keys '+{TAB}{ENTER}' -HoldMs 400
node scripts\tests\skydive\media-start.mjs

# 4) Fixture window rect/hwnd + observe:
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts\tests\skydive\windows\window-info.ps1 -PidList <fixture-pid>
node scripts\tests\skydive\observe.mjs --window-id <hwnd>

# 5) Protected-target dialog hold/sampling + click action:
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts\tests\skydive\windows\dialog-driver.ps1 `
  -TargetPid <electron-main-pid> -StateFile "$env:TEMP\confirm-state.json" `
  -ReleaseFile "$env:TEMP\confirm-release.flag" -Keys '+{TAB}{ENTER}' -HoldMs 8000
node scripts\tests\skydive\click-action.mjs --element-index <button-index>   # blocks until release/result
# While held: sample video (physical rects; screen size from window-info.ps1):
node scripts\tests\skydive\sample-video.mjs --rect "dialog:841,541,856,428" --screen-width 2560 --screen-height 1600
New-Item -ItemType File "$env:TEMP\confirm-release.flag" -Force

# 6) S1 evidence:
node scripts\tests\skydive\sdp-evidence.mjs --out-dir "$env:TEMP\sdp"
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts\tests\skydive\windows\sockets.ps1 `
  -PidList '<runtime-pid>,<electron-main-pid>,<helper-pid>' -IncludeElectronChildren -IncludeHelper

# 7) Endurance + stop:
node scripts\tests\skydive\rvfc-stats.mjs --duration-ms 12000
node scripts\tests\skydive\stop-session.mjs --media
node scripts\tests\skydive\stop-session.mjs --session
```

Cleanup checklist (do this even if a run failed):

```powershell
.\dist\windows\amd64\open-computer-use.exe runtime stop
Remove-Item "$env:LOCALAPPDATA\OpenComputerUse\protected-targets.json" -ErrorAction SilentlyContinue
# Close the Electron/fixture windows or stop only the PIDs you started.
Get-Process -Name 'ocu-native-helper' -ErrorAction SilentlyContinue   # should be empty
Test-Path "$env:LOCALAPPDATA\OpenComputerUse\runtime\endpoint.json"   # must be False
Test-Path "$env:LOCALAPPDATA\OpenComputerUse\protected-targets.json"  # must be False
```

## Observed results (2026-12-19, reference desktop 2560x1600, WGC video 1920x1200)

> Historical note: the `e2e-final2` run below predates the production S2 dialog-pause fix. After
> the fix, `e2e-s2fix4` and this kit's regression run `e2e-regression` (exit 0) report
> `dialogInVideo=false` (dialog rect delta avgLuma -0.01, brightPct 0.00; no visible dialog pixels),
> `indicatorExcludedFromVideo=true`, `actionOkDelivered=true`, and clean teardown. The new
> grant-reuse/slow-UIA results are recorded in their own sections above.

From `e2e-final2` evidence (exit 0; reference desktop 2560x1600, WGC video 1920x1200):

- Session/media: WGC + `h264_sw`, actual `1920x1200@30/5000kbps`, `<video>` `videoWidth=1920`,
  `videoHeight=1200`; observe snapshot `snap_1`, element index 1 `ControlType.Button`/`verifyButton`.
- S2 native confirm dialog (`受保护目标确认`, class `#32770`, hwnd `2035796`, physical rect
  `x=841,y=541,w=856,h=428`, video rect `642x321` at `631,406`): **the native dialog WAS visible
  in the decoded WGC video** — it is NOT pixel-excluded. Dialog rect stats while held: avgLuma
  206.89, brightPct 80.94, whitePct 79.56, darkPct 16.37; same rect after close: avgLuma 33.04,
  brightPct 8.38, whitePct 4.83, darkPct 85.45; delta avgLuma +173.85, brightPct +72.56.
  Background control region stayed ~26.3 luma during/after. Dialog was held across two live
  samples (`currentTime` 4.61s and 6.09s, state `found` both times) and closed within 0ms after
  `+{TAB}{ENTER}`; action result `status=ok`, `delivery=delivered`, fixture file written
  `clicked 2026-12-19T22:25:45.3585662+08:00`, fixture title became `OCU Real Verify Fixture Clicked`.
- Indicator region (`x=2136,y=1499,w=414,h=94` → video `1602,1124,311x71`): avgRGB
  `22.79,22.79,22.79`, redPixels 0, slatePct 0 during streaming (same before/after) — indicator
  remains excluded from WGC frames (`setContentProtection(true)`).
- S1: renderer constructor config captured `iceServers: []` (no STUN/TURN), candidate types all
  `host`, no `srflx`/`relay`/`prflx` candidates; selected pair and runtime listener are loopback
  (`127.0.0.1:62488 -> 127.0.0.1:62494`; runtime UDP bound `127.0.0.1:62494`). However Chromium's
  SDP `localDescription` still advertises non-loopback host candidates (`192.168.3.77` and a global
  IPv6 address on ports 62488-62491) and the Electron network-service child binds UDP wildcard
  `0.0.0.0:62488` and `[::]:62489`; no non-loopback TCP remote endpoints. Packet capture was not
  attempted (non-elevated; `pktmon` present on PATH). This is not yet strict "no external
  addresses" proof: no external candidates/remotes are used or configured, but local interface
  addresses are exposed in SDP and Chromium binds wildcard UDP sockets.
- Endurance (12s): 660 frames, 55.0 fps, max gap 41.7ms, p99 33.3ms, 0 gaps >100ms,
  `mediaTimeAdvance` 12.0s, media stayed `streaming`.
- Teardown: `media.stop` → `stopped` in ~25ms; indicator target/window destroyed ~0.7s; helper
  exited ~0.45s; `session.stop` → `ended`; new media files in repo/evidence dir: none; runtime/
  Electron/fixture exited; endpoint and protected-target config absent; no leftover spawned
  processes.

## Grant-reuse E2E (same-session media restart)

Dedicated script `grant-reuse.mjs` (does not modify `e2e.mjs` default behavior). It starts
runtime + WPF fixture + Electron (CDP), negotiates, starts a session, grants capture once through
the native consent dialog, confirms baseline indicator exclusion from decoded video, stops media
and verifies `stopped` / indicator destroyed / helper exited / session preserved, then clicks the
renderer's `#media-start` (`startMedia()` -> `prepareCaptureIndicator`) again in the same session:

- spawns `dialog-driver.ps1` as a watcher (keys `{ENTER}` so a bug fails fast by denying); expects
  `phase=not_found` — no second capture-consent/confirm dialog;
- verifies streaming resumes with `wgc`/`h264_sw`, the indicator target/window reappears, and the
  helper restarts, all under the same `sessionId`/`epoch`;
- samples decoded video at the new indicator physical rect mapped to video pixels shortly after
  streaming starts and again after `--settle-ms`, comparing with the baseline and control region
  (`redPixels=0`, `slatePct<1`, `avgLuma<200`);
- tears down with final `media.stop`, indicator/helper checks, `session.stop`, and full cleanup.

Command / options:

```powershell
node scripts\tests\skydive\grant-reuse.mjs --out "$env:TEMP\skydive-grant-reuse"
# options: --repo --cdp-port --runtime-exe --electron-exe --electron-dir --fixture
#          --fixture-title (default "OCU Grant Reuse Fixture")
#          --consent-hold-ms 400 --dialog-watch-ms 5000 --settle-ms 1200
```

Evidence (in `--out`): `grant-reuse-evidence.json` (steps, raw stats, `checks`, `passed`, `cleanup`),
`grant-baseline.json`, `grant-restart-shortly.json`, `grant-restart-settled.json`,
`restart-dialog-watch.json`, `consent-1-state.json`, `run.log`, process stdout/stderr logs. Exit
code 0 only when the scenario and cleanup checks pass.

### Observed grant-reuse result (2026-12-19, `grant-reuse-final`, exit 0)

- Session `ses_ea5b9eab0adfeb51` epoch 1; first start `streaming` `wgc`/`h264_sw`
  `1920x1200@30/5000kbps`. Baseline indicator video rect `1602,1124,311x71`: avgLuma 22.01,
  redPixels 0, slatePct 0.12, excluded=true (control avgLuma 16.89).
- After `media.stop`: state `stopped`, indicator destroyed in 1024ms, helper exited in 666ms,
  session remained `ses_ea5b9eab0adfeb51` (`attached`, media `stopped`). Helper pids: 29516 -> 4288
  after restart.
- Restart: indicator CDP target first seen at 56ms after click; streaming detected at 2007ms;
  dialog watcher state `not_found` (exit 2), `dialogSeen=false`, no dialog windows after settle.
  Indicator reappeared (`Chrome_WidgetWin_1`, same rect). Shortly sample at 3728ms: avgLuma 22.02,
  redPixels 0, slatePct 0.14, excluded=true (control 16.89). Settled sample at 6747ms: avgLuma
  22.02, redPixels 0, slatePct 0.16, excluded=true (control 16.88). All checks true; final
  teardown indicator destroyed 1340ms, helper exited 803ms, `session.stop` -> `ended`, endpoint and
  protected config absent, no leftover spawned processes.

## Slow UIA (>=3s) video continuity

Dedicated script `slow-uia.mjs` + `fixtures/wpf-fixture.ps1 -ClickDelayMs <ms>` (default delay
3500ms): the WPF click handler sleeps on the UI thread before writing the clicked file/title. The
test streams real capture, observes the fixture, submits the click action, and while the action is
outstanding collects `requestVideoFrameCallback` stats for `--rvfc-ms` (>=3000ms) plus a mid-block
snapshot (`--mid-sample-ms`) that checks the side-effect file is still absent and media is still
`streaming`. It then waits for `notifications/action.result` (`ok`/`delivered`) and the fixture
side effect after unblock (clicked file and title change), verifies `clickedFileElapsedMs >= 3000`,
and tears down/cleans up like the other scenarios.

With `--cancel-after-ms <ms>` the same script runs the `actions.cancel` variant: the fixture starts
with `-ClickDelayMs` (default 4000 in this mode) and `-StateFile`, two clicks are queued and
submitted, and once the fixture records `lastEvent=click_started` (written before its UI-thread
sleep, i.e. after the UIA invoke reached the button) plus two accepted action rows, the script
clicks `#action-cancel`. It asserts `#action-cancel-detail` reports `actions.cancel OK` with
`inFlightActionId=<id1>` and `cancelledActionIds` containing `<id2>`; exactly one terminal row per
id (id1 `interrupted`/`unknown`, never `ok`/`delivered`; id2 `cancelled`/`not_started`); no late
duplicate/overwritten terminal row after `clickDelayMs+2000` (plus a second full-delay sample);
fixture `verifyClicks==1`, one clicked line and the clicked title (id2 never dispatched); media
still `streaming`. Without the flag the slow-UIA scenario is unchanged.

Command / options:

```powershell
node scripts\tests\skydive\slow-uia.mjs --out "$env:TEMP\skydive-slow-uia"
node scripts\tests\skydive\slow-uia.mjs --out "$env:TEMP\skydive-slow-uia-cancel" --cancel-after-ms 0
# options: --repo --cdp-port --runtime-exe --electron-exe --electron-dir --fixture
#          --fixture-title (default "OCU Slow UIA Fixture")
#          --click-delay-ms 3500 (must be >=3000; 4000 default with --cancel-after-ms)
#          --rvfc-ms 4000 (min 3000) --mid-sample-ms 1200 --consent-hold-ms 400
#          --cancel-after-ms <ms> (>=0, at least 1000ms before --click-delay-ms)
```

Evidence: `slow-uia-evidence.json` (timings, mid sample, action rows, checks, cleanup),
`slow-uia-rvfc.json`, `consent-state.json`, `fixture-clicked.txt`, `run.log`, process logs. In
cancel mode the evidence also contains `steps.cancel` (marker timing, cancel detail, per-id rows,
late samples, fixture state) and `fixture-state.json`.

### Observed slow-UIA result (2026-12-19, `slow-uia-final`, exit 0)

- Session `ses_20da341cb9123303`; `clickDelayMs=3500`, `rvfcMs=4000`. Action
  `st_1_45da59c96a:0` result `ok`/`delivered`; result observed at 5601ms after submit; clicked file
  `clicked 2026-12-19T23:20:32.3696406+08:00` written at 8949ms; fixture title became
  `OCU Slow UIA Fixture Clicked`.
- Mid snapshot at 1208ms: media `streaming`, session execution `running`, action row `accepted`,
  clicked file absent, video `currentTime=8.29s`.
- rVFC during the blocked window (4000.3ms): 197 frames, 49.25 fps, max gap 33.4ms, p95 25.1ms,
  p99 33.3ms, 0 gaps >100ms, mediaTime advance 3.991s, each frame 1920x1200. Media stayed
  `streaming` after unblock. All checks true; teardown indicator destroyed 1372ms, helper exited
  827ms, `session.stop` -> `ended`, endpoint/protected config absent, no leftover spawned processes.

### Observed cancel result (2026-12-20, exit 0 in 3/3 runs)

- `--cancel-after-ms 0`, `clickDelayMs=4000`: `actions.cancel OK: cancelledActionIds=<id2>,
  inFlightActionId=<id1>, releasedHeldInputs=[]`; the cancel request reached the renderer 8-17ms
  after the fixture wrote the `click_started` marker. id1 ended `interrupted`/`unknown` (never
  `ok`/`delivered`), id2 `cancelled`/`not_started`; terminal rows were unchanged after the
  `clickDelayMs+2000` and second full-delay samples.
- Fixture: `verifyClicks=1`, one `clicked ...` line, title `OCU Slow UIA Fixture Clicked` (id2 was
  never dispatched); media stayed `streaming`; `media.stop`/`session.stop` and cleanup checks passed.

## Text-action E2E (`actions-text.mjs`, verified 2026-12-20)

Dedicated script for requirement H-3 `set_value`/`type_text` real-fixture coverage. It uses the
extended WPF fixture only (`editTarget` TextBox with automationId `editTarget`, plus the existing
`verifyButton` and a `recordEditButton`), starts runtime/Electron as in the other harness scenarios,
grants capture consent (allow), observes the fixture, and:

- queues/submits `set_value` on `editTarget`, waits for `notifications/action.result`
  (`ok`/`delivered`), and verifies the fixture's exact `-EditOutFile` text and `-StateFile`
  `editText`/`editLength` match the NFC-normalized input;
- re-observes the fixture, queues/submits `type_text` on `editTarget`, waits for `ok`/`delivered`,
  and verifies the edit text/state contain the appended text (`set_value` text + `type_text` text);
- stale snapshot: observes, queues `set_value`, re-observes (new `snapshotId`), then submits; the
  runtime returns `error`/`not_started` + `action/snapshot_expired` and the edit text/state stay at
  the expected final text. The runtime can fail the action while the renderer is still finishing
  the stream, so the script waits for the terminal `action.result` row instead of bailing on the
  renderer's `action/invalid_stream` stream error (recorded in evidence as `actionError`);
- stale geometry: observes, queues `set_value`, moves the fixture window
  (`windows/window-move.ps1 -Hwnd <hwnd> -Dx 60`), then submits; the runtime returns
  `error`/`not_started` + `action/stale_target` and the edit text/state stay unchanged;
- verifies no click side effect (no `fixture-clicked.txt`, fixture title unchanged,
  `verifyClicks=0` in the fixture state), media stays `streaming`, no media files are written,
  and tears down media/session/processes with full cleanup checks.

WPF only: `--fixture` accepts only `wpf` (the default); any other value such as `winforms` is
rejected before startup with a clear error and exit code 2, because the WinForms fixture has no
`editTarget`/`recordEditButton` or edit-output recording.

The WPF TextBox is not a native Edit HWND, so the scenario starts `runtime serve` with
`OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK=1` by default (the documented `type_text`
ValuePattern fallback); pass `--no-uia-text-fallback` to disable it and record that configuration.

```powershell
node scripts\tests\skydive\actions-text.mjs --out "$env:TEMP\skydive-actions-text"
# options: --repo --cdp-port --runtime-exe --electron-exe --electron-dir
#          --fixture wpf (default and only supported; winforms rejected with exit code 2)
#          --fixture-title (default "OCU Actions Text Fixture")
#          --consent-hold-ms 400 --set-value "OCU set value OK" --type-text " typed"
#          --no-uia-text-fallback
```

Evidence: `actions-text-evidence.json` (steps, action rows, fixture file/state, checks, cleanup),
`fixture-state.json`, `fixture-edit.txt`, `consent-state.json`, `media-files-check.json`, `run.log`,
and process stdout/stderr logs. Exit code 0 only when all scenario and cleanup checks pass.

Observed result (2026-12-20, exit 0): `set_value` -> `ok/delivered` with edit text
`OCU set value OK`; `type_text` -> `ok/delivered` with `OCU set value OK typed`; stale snapshot ->
`error/not_started` + `action/snapshot_expired` (snapshot `snap_3` queued, `snap_4` observed before
submit) with the edit text unchanged; stale geometry -> `error/not_started` +
`action/stale_target` after moving the fixture window from `x=60` to `x=120`, edit text unchanged;
no verify click side effect, media stayed `streaming`, no new media files, cleanup checks passed.

## Protected-target negative paths (`protected-negative.mjs`, verified 2026-12-20)

Dedicated script for requirement H-4 protected-target failure paths. It takes `--mode
deny|timeout|close|stale-target` (one mode per run; each run creates its own temporary
`protected-targets.json` for the fixture title and removes it in cleanup). It starts
runtime/fixture/Electron, grants capture consent, observes `verifyButton`, queues a click action,
and then answers the native protected-target confirmation dialog without ever clicking allow:

| `--mode` | Dialog action (no allow click) | Expected v0.1 action result | Notes |
| --- | --- | --- | --- |
| `deny` | `dialog-driver.ps1` sends `{ENTER}` (Electron default/cancel button = 拒绝/deny) | `denied` / `not_started`, `safety/consent_denied` | |
| `timeout` | driver holds without input until runtime 60s challenge TTL expires, then dismisses via WM_CLOSE | `error` / `not_started`, `safety/consent_stale` (`Confirmation expired`, timeout) | `--timeout-wait-ms` bounds the driver hold/dismiss; the scenario writes the release file after the result arrives to close the dialog promptly |
| `close` | driver posts WM_CLOSE (window close equivalent, no keys) | Electron main `showMessageBox` has `cancelId=1`, so window close currently resolves to `ui.decision(deny)` -> `denied` / `not_started`, `safety/consent_denied` | Accepts documented protocol cancel alternative `cancelled` / `not_started`, `safety/consent_cancelled`; the actual code is recorded in `resultFacts` |
| `stale-target` | while held, `windows/window-move.ps1` moves the fixture window (`--stale-dx`/`--stale-dy`), then driver sends allow `+{TAB}{ENTER}` | `error` / `not_started`, `safety/consent_stale` | Pre-dispatch revalidation sees changed window geometry; click is not executed |

Every mode also records/checks: session `awaiting_consent` while `media=streaming`; capture pause
during the held dialog (`collectFrameStats` while held: rVFC `frames<=5` and `mediaTimeAdvance<=0.5`,
or `mediaTimeAdvance=null` when zero frames arrive; the element `currentTime` advances with the
playback/media clock even while no new frames arrive, so it is recorded but not used as pause proof);
dialog closed without allow; action not delivered and no click side effect (no `fixture-clicked.txt`,
title unchanged, `verifyClicks=0`); session `paused` with reason `consent_denied` and media still
`streaming`; capture frames resume after the dialog closes (video `currentTime` advances, rVFC frames
> 0, media still `streaming`); helper process alive while capture is paused (helper PIDs are sampled
during the held-dialog pause after `capture.stop`, not after resume; the runtime pauses capture with
`capture.stop` and leaves the helper process running until `media.stop`/session stop, so a missing
paused sample fails the check); resumed helper PIDs are recorded separately; no new media files;
clean media/session/process teardown and cleanup. On an error path the scenario kills its own
dialog-driver child without writing the release file so a pending decision/allow key sequence is
never sent.

```powershell
node scripts\tests\skydive\protected-negative.mjs --mode deny --out "$env:TEMP\skydive-neg-deny"
# repeat with --mode timeout, --mode close, --mode stale-target (timeout takes ~60s)
# options: --repo --cdp-port --runtime-exe --electron-exe --electron-dir --fixture
#          --fixture-title (default "OCU Protected Negative Fixture")
#          --consent-hold-ms 400 --dialog-hold-ms 45000
#          --pause-sample-ms 1200 --resume-sample-ms 1800 --timeout-wait-ms 70000
#          --stale-dx 60 --stale-dy 0
# timeout mode requires --timeout-wait-ms >= 62000 (runtime consent TTL is 60s);
# stale-target mode requires --stale-dx/--stale-dy not both 0 and uses a hold
# deadline of at least 120s so allow keys are only sent after the release file.
```

Evidence: `protected-negative-evidence.json` (mode, dialog state, awaiting/paused/resumed states,
raw pause/resume rVFC stats, helper PIDs sampled during the held pause and after resume, result
facts, side effects, checks, cleanup), `media-files-check.json`,
`confirm-dialog-state.json`, `confirm-release.flag`, `consent-state.json`, `fixture-state.json`,
`run.log`, and process stdout/stderr logs. Exit code 0 only when the mode's scenario and cleanup
checks pass. Existing allow flows (`e2e.mjs`/`grant-reuse.mjs`) are unchanged.

## Job Object hard-kill verification (`job-object-kill.mjs`, verified 2026-12-20)

Dedicated independent verification for requirement H-2/§7.1 Job Object lifecycle. It starts
runtime/fixture/Electron, negotiates, starts a session, grants capture consent, waits until the
runtime has spawned `ocu-native-helper.exe` inside its `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` job, then
hard-kills **only** the runtime PID (`powershell Stop-Process -Id <runtimePid> -Force`; no `/T` tree
kill and no graceful `runtime stop`). It verifies the runtime exits, the helper exits by itself
within `--helper-exit-timeout-ms` with no orphan helper remaining, no new media files, no leftover
new processes, `endpoint.json` is removed by cleanup, and Electron/fixture exit cleanly.

```powershell
node scripts\tests\skydive\job-object-kill.mjs --out "$env:TEMP\skydive-job-object-kill"
# options: --repo --cdp-port --runtime-exe --electron-exe --electron-dir --fixture
#          --fixture-title (default "OCU Job Object Fixture")
#          --consent-hold-ms 400 --helper-exit-timeout-ms 6000
```

Evidence: `job-object-kill-evidence.json` (runtime/helper PIDs, kill command/result, runtime/helper
exit timeline, cleanup checks), `media-files-check.json`, `consent-state.json`, `run.log`, and
process logs.

## Real-model E2E (`real-model.mjs`)

Drives the real runtime with a real OpenAI-compatible model (default `deepseek-v4.1-flash` via
OpenCode Go, `https://opencode.ai/inference/go/openai/v1`). The flow is:
`runtime serve` -> WPF fixture (`verifyButton`/`editTarget`) -> Electron in UI-only pipe mode
(`OCU_ELECTRON_UI_ONLY=1`; main handles native capture-consent and protected-target confirm dialogs)
-> Go controller host (`apps/OpenComputerUseWindows/cmd/skydive-agent-host`, spec v0.2 negotiation,
session/media, observe elements, images.pull, action stream, finish) -> `agentopenai` provider.

The renderer is not clicked or driven over CDP in this scenario. The script builds the host if
`--host-exe` is omitted, obtains the credential from `OCU_MODEL_API_KEY` or the local OpenCode
`auth.json` `opencode-go` entry, and passes it to the child environment only (never argv/logs/
evidence). Temporary protected-targets config is created/removed by the shared harness; both native
dialogs are answered by `dialog-driver.ps1` (`+{TAB}{ENTER}`). The runtime child environment includes
`OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK=1` so WPF TextBox `type_text` can use the
documented UIA ValuePattern fallback. Anomalies and limitations are recorded in the evidence summary.

```powershell
node scripts\tests\skydive\real-model.mjs --out "$env:TEMP\skydive-real-model" `
  --host-exe dist\windows\amd64\skydive-agent-host.exe
# options: --repo --cdp-port --fixture-title --model --provider --api-endpoint --auth-file
#          --host-exe --max-steps --host-timeout-ms --task --instructions --go-exe
```

Host flags (`skydive-agent-host -h`): `--task` (required), `--max-steps` (default 10),
`--turn-policy` (`interrupt`|`queue`, default `interrupt`; how user replies are handled during an
active turn), `--thinking-summary` (`auto`|`off`, default `auto`; trim/case-insensitive, invalid
values exit 2; `off` keeps only the thinking phase and drops the thinking summary),
`--frame-push` (`off`|`latest`|`window`, default `latest`; automatic half-duplex per-step screen
frame push, invalid values exit 2), `--frame-push-window-ms` (default 3000, 100..30000; `window`
mode only), `--frame-push-max-frames` (default 3, 1..8; `window` mode only), `--result-file`
(local JSON result path), and `--timeout` (overall agent run timeout, default 180s). The host result
JSON includes `thinkingSummaryPolicy` (`auto`/`off`), `limitations`, `framePushMode`,
`framePushWindowMs` and `framePushMaxFrames`; `thinking_summary_unavailable`
is emitted (deduped) when the policy is `off` or normalized `--reasoning-effort` is `none`, and
omitted for `auto` + non-`none`. Only real provider `reasoning_content` is ever shown; the toggle is
host CLI-only (no runtime capability or UI setting), and the existing real-model/overlay E2E evidence
predates this flag (no E2E rerun after it was added).

Checks include host exit/result, model/provider/spec 0.2, provider steps and token usage, one
action submitted, one protected-target consent requested, both dialog states `sent` with exit 0,
fixture `verifyClicks=1`/`lastEvent=verify_click`/title changed/`fixture-clicked.txt` written, plus
full cleanup (endpoint/protected config absent, no leftover helper/processes, CDP closed). Evidence
under `--out`: `real-model-summary.json`, `host-result.json`, `host.stdout.log`/`host.stderr.log`,
dialog state JSON files and the fixture state/output files. API key never appears in evidence.

### Latency metrics, streaming provider, and v0.2 observation text

The agent backend now records structured, non-sensitive latency metrics (`metrics` in the host
result): turn duration, observation/image-pull counts and timings, per-provider-step
`headersMs`/`ttftMs`/`firstContentMs`/`totalMs`/`streamed`/tokens, and action
`submitMs`/`consentWaitMs`/`totalMs`. The OpenAI-compatible provider uses true SSE
(`stream: true`, `stream_options.include_usage: true`), parses reasoning/content/tool-call deltas
and usage, and redacts errors without logging request bodies or credentials. The host prints fixed
safe `EVENT provider_step`/`EVENT action_latency`/`EVENT turn_metrics` lines; `real-model.mjs`
writes `latency-metrics.json` and validates metrics/TTFT/action latency.

For v0.2 sessions, `observe` adds an additive compact `text` field rendered from UIA element
`name`/`value` (non-password values only; `passwordValuesWithheld: true`; cap 12288 bytes,
trimmed with `textTruncated` to fit the 64KiB wire frame). v0.1 observe output remains unchanged
(no `text`, no raw element name/value). This lets the model read visible text when helper Image
Tap is not wired and `images.pull` returns zero frames.

```text
<TEMP>\opencode\skydive-test\real-settings-1\
  real-settings-summary.json   passed=true, failedChecks=[]
  host-result.json             ok/state/turnStatus/usage/metrics (no prompts/actions/keys)
  latency-metrics.json         turn/observation/image/provider-step metrics
  consent-dialog-state.json    native capture-consent dialog driver state
```

Real read-only task (2026-12-20): with Windows Settings open on the WLAN page, the UI-only
Electron host handled the native capture-consent dialog while the Go controller host negotiated
spec 0.2 and drove `deepseek-v4.1-flash` (OpenCode Go). The model finished with the page's
Wi-Fi name, IPv4 address and IPv4 DNS servers without clicking/typing (`actionsSubmitted=0`,
`consentsRequested=0`; `images.pull` returned 0 frames and the model used the v0.2 observation
text). Recorded latency: `turnDurationMs=5623.899`, `observationTotalMs=1774.810` (1 observation),
`imageTotalMs=0.562` (1 pull), provider step (finish, streamed) `headersMs=2383.345`,
`ttftMs=2975.554`, `firstContentMs=2975.554`, `totalMs=3848.526`, tokens `20391/202`; no action,
so action/consent latency is 0. Media consent dialog startup (host connected to media_started)
was about 2.67 s. Cleanup left Settings open and untouched; endpoint/protected config removed, no
helper/new processes, CDP closed, unrelated npm mcp pid 44472 untouched. Actual SSID/IP/DNS
values are not stored in the repository. The ad-hoc read-only orchestrator lived outside the
repo and had a log-print scoping error after writing `passed=true`/cleanup; host exit code, result
and cleanup were unaffected. Test-kit real-device history:
`docs/histories/2026-12/20261220-0345-skydive-latency-v02-observe-read-settings.md`.

## Real-device E2E verification (2026-12-20)

After the initial static-only implementation, the user lifted the static-only constraint and
authorized real testing. All scenarios below were executed on an interactive Windows desktop
against the runtime rebuilt from the current tree (`1.1.7`, Electron `45.7.0`, Node `24.11.0`,
software H.264 `h264_sw`) with evidence under `%TEMP%\opencode\skydive-test\`:

- `e2e.mjs --endurance-ms 12000` -> exit 0: WGC + `h264_sw` `1920x1200@30/5000kbps`; native
  protected-target confirm allowed with click `ok/delivered`; `dialogInVideo=false`,
  `indicatorExcludedFromVideo=true`; 12s rVFC 602 frames / 50.17 fps / maxGap 33.5 ms; clean
  teardown and no new media files. The pre-existing unrelated npm `open-computer-use.exe mcp`
  process (pid 44472) was left untouched.
- `actions-text.mjs` -> exit 0: `set_value` wrote `OCU set value OK`, `type_text` appended
  ` typed`; both actions returned `ok/delivered`, fixture state/file matched exactly, no verify
  click side effect, media stayed streaming and no media files were written.
- `protected-negative.mjs` -> exit 0 for all four modes (`deny`, `close`, `stale-target`,
  `timeout`; 24 checks passed per mode): session `awaiting_consent` with media streaming;
  capture paused while held (rVFC `frames=0`, `mediaTimeAdvance=null`; `<video>.currentTime`
  still advances ~1.2s with the playback clock, so the check uses rVFC/mediaTime instead); session
  `paused` with `pauseReason=consent_denied`; capture resumed after release (rVFC frames > 0);
  no click side effect. Results: `deny`/`close` -> `denied/not_started` + `safety/consent_denied`;
  `stale-target` -> `error/not_started` + `safety/consent_stale`; `timeout` -> `error/not_started`
  + `safety/consent_stale (Confirmation expired)`.
- Anomaly retained: the first `--mode timeout` attempt had the native dialog close early (~21 s)
  and the click delivered `ok/delivered`. It did not reproduce in two immediate timeout reruns
  (including identical options), both of which returned `safety/consent_stale` with zero clicks;
  the single unreproduced run is recorded as an anomaly for follow-up, not counted as a pass.
- `job-object-kill.mjs` -> exit 0: after hard-killing only the runtime PID (`Stop-Process -Force`,
  no `/T`, no `runtime stop`), the helper exited via the Job Object in ~859 ms; no orphan helper
  or new processes remained and cleanup removed the endpoint.
- Regression: `grant-reuse.mjs` and `slow-uia.mjs` -> exit 0 with all checks passing.
- `runtime serve` + `runtime status` + `runtime capabilities` + `runtime stop` -> `running=true`,
  `state=running`, `namedPipe=available`, `version=1.1.7`; stop returned `stopped` and removed
  `endpoint.json`; capabilities listed available spec versions `0.1` and `0.2`.
- The pause check fix was validated by rerunning `protected-negative.mjs` after changing the
  threshold from `currentTimeAdvance` to rVFC `frames`/`mediaTimeAdvance`.
- Real model (`real-model.mjs`, DeepSeek V4.1 Flash via OpenCode Go): `real-model-7` -> PASS with
  host exit 0, `providerSteps=2`, `inputTokens=5690`, `outputTokens=173` (other PASS runs
  213-247), `actionsSubmitted=1`, `consentsRequested=1`, both consent/confirm dialogs `phase=sent`,
  action `ok/delivered`, fixture `verifyClicks=1`/`lastEvent=verify_click`/title
  `OCU Skydive Real Model Fixture Clicked`/`clicked` file written, and clean teardown.
  Latency instrumentation, SSE streaming and the v0.2 observation-text read-only Settings task
  were verified separately when the user lifted the static-only constraint (see the section above).
  `real-model-4/5/6/7` were four consecutive PASS runs; each model turn requested buffered images
  and received 0 (`image_tap_not_wired`), then used the UIA observation element `verifyButton`
  with `elementIndex=5`/`snapshotId=snap_1`. Anomaly retained: `real-model-3` failed before
  confirmation because the model's submitted action was rejected by runtime `actions.append`
  (`agent/action_delivery_unknown`); it did not reproduce in the subsequent four runs (debug
  captures showed the expected `click`/`element` action each time) and is recorded for follow-up.

Still unverified after these E2E runs: native helper Image Tap/chunked resource transport,
`media.configure` applied to helper capture, the status card's own WGC pixel exclusion while
shown during active capture, real overlay/input native hooks, and interactive CI.

## Dialog-driver foreground hardening and cleanup notes

- `windows/dialog-driver.ps1` supports `-Mode keys` (default/legacy behavior for allow and deny
  key sequences), `-Mode close` (posts WM_CLOSE to the dialog, no keyboard input), and `-Mode
  timeout` (holds without input until `ReleaseFile` or `TimeoutWaitMs`, then posts WM_CLOSE; never
  sends keys). `-Keys` is optional and required only for `keys` mode. All modes write `found` and
  `sent` state (or `not_found`/`closed_before_action`); existing allow flows keep using
  `+{TAB}{ENTER}` via `-Mode keys`. `windows/window-move.ps1` moves a fixture window without
  resizing/activating it for the stale-target path. State phases are `found`, `sent`,
  `not_found`, `closed_before_action`, and `error` (keys mode without `-Keys`).
- `windows/dialog-driver.ps1` now retries forced foreground activation (AttachThreadInput +
  BringWindowToTop + SetForegroundWindow) until the target dialog owns the foreground before
  sending any SendKeys token, and only sends tokens while the dialog is foreground. This prevents
  a partial chord (e.g. `+{TAB}` sent to the main window) followed by `{ENTER}` activating the
  default deny button on a focus-steal race. Tokens still split with 160ms delays.
- All new scenarios clean up in `finally`: close Electron via CDP `Browser.close` (then taskkill
  only their own PID tree), stop the fixture PID, `runtime stop` (when runtime is still alive;
  `job-object-kill.mjs` intentionally hard-kills it first), remove leftover endpoint/temp config
  they created, and record remaining helper PIDs / new matching processes / CDP port state in
  `cleanup`. If a run is interrupted, use the manual cleanup checklist above; never kill the
  pre-existing npm `open-computer-use.exe mcp` process.

## Sampling limitations

- Pixel stats are computed from the decoded `<video>` element via canvas (color management may
  slightly alter values); they are not a raw WGC/NV12 readback.
- Slow-UIA timing reflects both runtime action dispatch latency and the fixture `Start-Sleep`;
  `midSample.elapsedMs`, `actionResultElapsedMs`, `clickedFileElapsedMs`, and raw rVFC stats are
  always saved so the blocked interval can be assessed directly. `dialog-driver.ps1` keys are
  timing-based (SendKeys), not a cryptographic input proof.
- S2 sampling covers the frames decoded while the dialog was held (~1.5s, two samples); it does not
  prove absence/presence for frames outside the sampling window. The classification threshold in
  `e2e.mjs` is evidence-based (avgLuma/brightPct delta), raw stats are always saved.
- `protected-negative.mjs` capture pause/resume thresholds (`frames<=5`/`mediaTimeAdvance<=0.5` or
  `null` while the dialog is held; rVFC frames >0 after close) are evidence-based; raw rVFC stats,
  dialog states, and timing are always saved for review. `currentTime` advances with the playback
  clock even with zero new frames and is recorded for context only.
  `helperAliveWhilePaused` checks helper process PIDs sampled while the dialog is still held
  (during capture pause, before release) and requires that paused sample to be present; it does not
  assert helper capture activity, which is covered by the frame sample, and the helper process is
  expected to stay alive across the pause (only `capture.stop` is called).
- Indicator exclusion is inferred from color/pixel stats in the indicator rect (red dot/slate
  background absent) plus matching control-region stats; it is not a per-pixel mask proof.
- WinForms fixture buttons map to UIA Pane/InvokePattern and may not receive `click auto` when the
  fixture is not foreground; WPF is the default verified fixture.
- Socket enumeration uses `Get-NetUDPEndpoint`/`Get-NetTCPConnection` for the listed PIDs plus
  `electron` children and `open-computer-use`/`ocu-native-helper`; packets are not captured.

### 真实浏览器页面 v0.2 紧凑观察与搜索（2026-12-20）

- 后续实测在临时脚本 `%TEMP%\opencode\run-real-browser.mjs` 中复用 `RealtimeHarness`（UI-only Electron + `skydive-agent-host --max-elements 1000`），不创建 WPF fixture/protected-targets。
- v0.2 大页面观察：`runtime.ps1` 透传 UIA `actions`；`handleObserve` 在 64KiB 控制帧预算内返回紧凑元素（保留原始 index；仅无名可操作控件保留 frame），文本补充无名控件 `automationId/actions`，快照保留完整树供动作校验。模型按 actions 使用 `set_value`（网页输入）并点击 `Invoke` 搜索按钮；`images.pull` 仍 0 帧（Image Tap 未接入）。
- 结果：DeepSeek V4.1 Flash 在真实 Edge 网页搜索“堂吉诃德有声书”并进入详情页（标题“有声书：堂吉诃德 杨绛译本_哔哩哔哩_bilibili”），computer-use MCP 只读确认标题/地址 URL；5 个 provider steps，TTFT 2260–3903 ms，turn 63.5 s，observations 5 次总 20101.054 ms，images.pull 2.299 ms/0 帧，action total 15941.883 ms，清理通过，Edge 保持打开，pid 44472 未动。证据在 `<TEMP>\opencode\skydive-test\real-browser-20261220-040209`（不提交）。用户反馈本轮时延比预期大得多，下一条指令可尝试关闭 reasoning（未实现/未验证）。

### 关闭 reasoning 与“低 TTFT 模型推荐”搜索（2026-12-20）

- 宿主/适配器：`skydive-agent-host --reasoning-effort none`（允许 `none`/`low`/`high`/`max`，默认省略；`none` 未在模型目录公告但实测端点接受、推理长度 0），结果 JSON 带 `reasoningEffort`。`actions.append` 返回 runtime `protocol/invalid_params`/`Invalid Action line` 时适配器按确定性 schema 拒绝处理为 failed/not_started（脱敏 field/reason、不标 uncertain），其余传输/畸形错误仍按 uncertain 处理。
- 真机运行 `<TEMP>\opencode\skydive-test\real-browser-20261220-041905`（DeepSeek V4.1 Flash/OpenCode Go，v0.2，windowId 3869244）：`passed=true, failedChecks=[]`；5 provider steps，TTFT 1823–4793 ms，headersMs 与 TTFT 仅差 50–70 ms，firstContent 逐步等于 TTFT，输出 608 tokens，turn 47.7 s，observations 5 次 15.5 s，images.pull 2.767 ms/0 帧，actions（2 click + 2 wait）总 11508.616 ms；与 040209 默认 reasoning run 为不同任务，仅单次实验观察、不宣称提速。
- 搜索结果如实记录：Bing“低TTFT模型推荐”未给出具体低 TTFT 模型推荐（仅第三方未验证摘要与优化文章）；computer-use MCP 只读复核 Edge 标题“低TTFT模型推荐 - 搜索 - Microsoft Edge”与地址栏 `https://cn.bing.com/search?q=低TTFT模型推荐` 一致，Edge 保持打开，清理通过，pid 44472 未动。早期 `041354`/`041622` 的 `scroll` invalid action line 已由上述适配器处理；`041840` 的 `media/denied` 经用户确认为误按空格的环境干扰，非程序缺陷。证据不提交。详见 `docs/histories/2026-12/20261220-0425-skydive-reasoning-off-browser-recommendation-search.md`。

### High+/Major 实现与真实验证（2026-12-20）

- **WPF fixture 扩展**：`scripts/tests/skydive/fixtures/wpf-fixture.ps1` 新增 `-ChordOutFile`、`-ChordSpec`、`-HoldForeground` 参数；用 `PreviewKeyDown` 跟踪组合键（忽略修饰键、SystemKey 归一、焦点/激活定时器），写入 state 的 `lastChord`/`chordCount` 并在匹配 `ChordSpec` 时写 `ChordOutFile`。`real-model.mjs` 的 runtime 子进程 env 增加 `OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK=1`。
- **M-6 组合键**：runtime `press_key` chord action delivered；直接 PowerShell fixture 验证 `Ctrl+A`、`Ctrl+Shift+E` delivered（`MapVirtualKey` 扫描码修复后）。`Ctrl+Alt+E` 未被 WPF `PreviewKeyDown` fixture 观察到（可能 AltGr/系统键语义），API 支持但受全局热键限制；后台进程中前台自动化不稳定，记录为环境/自动化限制。测试：`rt_chords_windows_test.go` 等。
- **M-7 桌面观察/点击 probe**：desktop observe 返回 `scope=desktop`、virtualScreen 5120x1600、26 个窗口/79 个元素、fixture 前台；`desktopPoint` click 返回 delivered ok、windowDiscovery `no_window`（`waitForWindowMs=0`）。完整 LLM 开始菜单/任务栏/UWP 开窗与 hover/drag 未实现/未验证；kill switch `OPEN_COMPUTER_USE_DESKTOP_MOUSE=0`（默认 available，与需求草案 17 默认关闭不同，待评审）。
- **H-1 媒体配置 probe**：`media.configure {scalePercent:50,maxFps:5,bufferMinFps:2}` 返回 `appliedToCapture=true`、actual 1280x800、maxFps=5、limitations `[]`；`media.state` requested/actual 1280x800 fps5。已知跟进：`media.state.measuredFps` 仍为缓存启动值 0。native helper synthetic tests 142 checks passed。
- **H-5 诊断 CLI**：`runtime diagnostics --json`（runtime 未运行）输出合法脱敏 JSON（schema `ocu.runtime.diagnostics.v1`，`runtime.running=false`）；live helper handshake/recent-error ring 运行中路径未单独验证。
- **M-5/H-8 Image Tap 真实验证**：`real-model-image-20261220-054421` passed（`imagesRequested=2`、`imagesReceived=2`、受保护确认 allow 后点击 delivered、protected confirm 等待 4017ms、turn 18.97s）；media-probe latest JPEG 1280x800 quality10 45,550 字节（含 `pushedFrames` 等 stats）。专项测试 `rt_image_tap_windows_test.go`/`rt_media_config_windows_test.go`；限制 `chunked_resource_not_wired`、`overlay_exclusion_unverified`（自有 overlay 在真实 WGC image tap 帧中的像素排除未验证，依赖 Electron `setContentProtection`/显示亲和性）。
- **H-9/H-10 overlay 真实验证**：`real-overlay-20261220-054924` `PASSED=true`——CDP 捕获状态 overlay 文本切换 `思考中→请求图片→等待FT→设计动作中`，消息 overlay 显示 `H-10 overlay OK` 与 target/box 标签，回复面板控件存在；host ok/done、2 provider steps、`imagesReceived=1`、turn 15.66s。真实用户点击回复端到端未验证；元素锚点当前用中心点 fallback；一次无关 chord 测试中模型生成畸形 `show_overlay` 参数触发 `provider_error`（健壮性测试缺口）。Node 测试 `llm-status-overlay.test.mjs`/`llm-message-overlay.test.mjs` 纳入 85 pass/0 fail。
- **真实模型 `type_text` 检查**：真实 WPF `type_text` 功能通过（`editText=OCU TYPE_ACTION_OK` 精确匹配、verify click delivered、fixture `verifyClicks=1`、标题变化）；临时 runner 的通用检查因禁用 protected config 返回非零（`consentsRequested`/`actionLatencyRecorded` 未满足），属测试脚本配置差异而非动作失败。
- 证据位于仓库外 `<TEMP>\opencode\skydive-test\`（不提交）；API key 未打印/写入。详见 `docs/histories/2026-12/20261220-0730-skydive-high-major-implementation.md`。
- **H-1 实时媒体遥测追加**：`internal/helperipc` 新增只读 `Helper.MediaStatus(ctx)`（查询 `media.feedback`，不修改 bitrate/fps/keyframe），runtime `handleMediaState` streaming 时以 500ms 超时刷新缓存 `actual`/`droppedFrames`。probe `media-probe-1797720037962` streaming `media.state` 报告实时 `measuredFps=7`/`imageTapEncoded=7`/`imageTapDropped=29`（此前缓存 0）；随后 `media.configure(scale=50,maxFps=5,bufferMinFps=2)` appliedToCapture=true/actual 1280x800/maxFps=5、`images.pull` JPEG 1280x800 39,470 字节（quality15 重编码，limitations `chunked_resource_not_wired`/`overlay_exclusion_unverified`/`image_reencoded_for_control_budget`）。post-configure 快照 `measuredFps` 恰为 0，不宣称 configure 后 FPS 非零；`go test ./internal/helperipc ./internal/runtimecmd` 与 `go build` 通过。
- **H-1 帧/图片媒体遥测暴露（2026-12-20 追加，仅静态/单测）**：上述“`media.state.measuredFps` 仍为缓存启动值 0”的旧跟进已进一步收敛——runtime 缓存 5s TTL 的 `rtMediaTelemetry`（由 streaming `media.state` 的 helper `MediaStatus`/`media.feedback` 刷新，成功的 `media.start`/确认暂停恢复结果同步记录；start/stop/媒体丢失/降级/确认暂停/configure 失效），并 additive 合并 `measuredFps`/`skippedFrames`/`droppedFrames`/`imageTapEncoded`/`imageTapDropped` 到 `notifications/frame.meta`（普通与中断元数据）与 v0.2 `images.pull` 每帧元数据及全部顶层结果（direct/empty/chunked/failure）；per-frame/`images.pull` 不发新 helper RPC，未知/过期/重置如实报 0，`media.configure` 重置 `droppedFrames` 为 0。新增 `rt_media_telemetry_windows_test.go` 覆盖未刷新 0、刷新后 `measuredFps=7`/`skippedFrames=3`/`droppedFrames=11`/`imageTapEncoded=7`/`imageTapDropped=29`、过期回退 0、configure 重置、stop 清理与 helper 不可用报 0。验证：`gofmt` clean、`go test ./internal/runtimecmd -count=1` ok 12.186s、`./internal/helperipc` ok、legacy `TestLegacyMCP` ok、`go vet ./...`/`go build ./...` exit 0；**真实桌面 E2E 本轮未重跑**。详见 `docs/histories/2026-12/20261220-2145-skydive-h1-frame-media-telemetry.md`。
- **H-3 observe 取消/UI 请求关闭与 H-8 fail-closed 保护门控（2026-12-20 追加，仅静态/单测）**：新增 Go 单测 `internal/runtimecmd/rt_cancel_windows_test.go`（in-flight/排队/预派发 observe 取消、auto/desktop 取消、v0.2 action cancel 待确认 `ui.requestClosed reason:"cancelled"` 与迟到决定 `safety/consent_stale`、`media.stop`→`cancelled`、超时→`expired`、`session.stop`→`session_ended`、`turn_ended`、显式 allow 不发送关闭、v0.1 门控）与 `internal/runtimecmd/rt_overlay_protection_windows_test.go`（未上报正常取帧、`ok:false` 门控 `images.pull`/`images.chunk` 返回 `images/unavailable` 并清空缓冲/抑制 image-tap、恢复与失败连接归属、锁存影响后续 session、schema/角色校验、seq 去重与每连接限流、v0.1 不受影响）；Node 新增 `scripts/node-repl/ui-request-state.test.mjs` 8/8、`scripts/node-repl/content-protection.test.mjs` 扩展为 14 项（目标 42/42、全量 111/111）；`node --check clients/electron/src/main.js` 退出 0；`go test ./internal/runtimecmd -count=1` ok 1.957s、`./internal/rtproto` pass、`go vet ./internal/runtimecmd`/`go build ./...` 通过。**本轮未运行真实 Electron/WGC/真实模型 E2E**（用户要求不接管电脑）；既有 E2E 脚本未改，`scripts/tests/skydive` 无新增真实设备脚本，真实对话框 AbortSignal 中止与真实 `setContentProtection` 失败门控路径待真实桌面验证。详见 `docs/histories/2026-12/20261220-2300-skydive-h3-request-close-and-h8-protection-gate.md`。
- **H-6 交互式 E2E workflow 骨架**：`.github/workflows/windows-interactive-e2e.yml` 为手动 `workflow_dispatch`，自托管 runner labels `[self-hosted, windows, interactive-desktop]`；构建 native helper/runtime/host/Electron，依次运行 `e2e.mjs`（12s endurance）、`actions-text.mjs`、`protected-negative.mjs` 4 模式、`real-model.mjs`（`OCU_MODEL_API_KEY` secret 注入 env，空则失败），`if: always()` 上传证据 artifact（7 天）。仅静态检查 LF/无 tab，**尚未在 GitHub/自托管 runner 或本地实际运行**；实际交互式 CI 仍待专用解锁桌面 runner。M-7 probe 标识 `desktop-probe-1797719598160`（desktop observe 5120x1600/26 窗口/79 元素、desktopPoint click delivered ok、`no_window_observed` wait0）；M-6 直接 PS fixture `Ctrl+A`/`Ctrl+Shift+E` delivered，`Ctrl+Alt+E` 仍未被 WPF PreviewKeyDown 观察到。**2026-12-20 追加（15 steps，仅静态）**：workflow 在 protected-negative 与 real-model 之间新增 Desktop window discovery E2E（`desktop-window.mjs --out ...`）、Modifier chord E2E（`chord-action.mjs --out ...`）、Overlay reply E2E（`overlay-reply.mjs --out ...`）三步，各 `timeout-minutes: 10` + `$LASTEXITCODE` 失败守卫；YAML 复检 1 job/15 steps、runs-on `[self-hosted, windows, interactive-desktop]`、LF/无 tab。不含 `desktop-open.mjs`（真实桌面 probe）与 `overlay-exclusion.mjs`（WGC 帧采样）；`real-model-chunked.mjs` 不存在故无对应步骤。仍仅静态检查，**尚未在 GitHub/自托管 runner 或本地实际运行**。详见 `docs/histories/2026-12/20261220-2140-skydive-h6-interactive-ci-coverage.md`。

### Overlay 回复点击与 WGC 像素排除 E2E（2026-12-20）

- **`overlay-reply.mjs`**（无模型提供方/凭据）：`runtime serve` + Electron UI-only + v0.2 controller + `overlay.show`，CDP 仅在可见的显式回复面板内真实点击。验证快捷回复 ack、文本 `"reply text OK"`、快捷 stop、快捷 ignore 均转发 `notifications/user_reply`（每条 `version=1`、`source=overlay`、`seq>0`），不产生 consent/decision 通知；ignore 后消息 overlay 与回复面板均隐藏；清理确认 endpoint 不存在、runtime/Electron 退出。用法：`node scripts/tests/skydive/overlay-reply.mjs [--out <dir>] [--cdp-port 9333]`；证据目录 `overlay-reply-2026-12-19T22-54-23-322Z`、`overlay-reply-2026-12-19T22-55-00-065Z`、`overlay-reply-2026-12-19T22-55-06-540Z`（连续 3 次通过，位于 `<TEMP>\opencode\skydive-test\`，不提交）。此测试覆盖 runtime/Electron/UI 点击层；host `handleUserReply` → backend `SubmitInput`/`Cancel` 的真实模型回复打断路由仍未单独 E2E。
- **`overlay-exclusion.mjs` + `windows/compare-jpeg-region.ps1`**：启动 runtime + Electron UI-only + 顶部中央 overlay 下方的 WPF 白色 fixture，主屏 WGC 采集与 image-tap 1280x800（50%）；取基线 JPEG 后显示真实 H-9 状态 overlay（`思考中`）与 H-10 消息 overlay 并取新帧，由 `compare-jpeg-region.ps1` 输出对应 JPEG 区域的紧凑压缩 JSON 统计。实测：状态 overlay 区域屏幕 `[1014,40,1552,161]` → 图像 `[507,20,776,81]`，avg luma 244.59 前后一致、`avgChannelDiff=0`、`changedPct=0`；消息气泡区域屏幕 `[895,28,1667,114]` → 图像 `[448,14,834,57]`，avg luma 205 前后一致、`avgChannelDiff=0`、`changedPct=0`；底层 fixture 保持明亮（avg luma ~233）；清理后无 helper/新增进程。用法：`node scripts/tests/skydive/overlay-exclusion.mjs [--out <dir>] [--cdp-port 9333]`；证据 `overlay-exclusion-2026-12-19T22-54-29-570Z`（不提交）。**2026-12-20 扩展**：fixture 改为全屏，基线后依次显示并采样 H-9 状态 overlay、H-10 消息 overlay + 回复面板、状态卡片（经 renderer 真实 toggle）与采集指示器；证据 `overlay-exclusion-2026-12-20T05-42-54-699Z` 19 项 checks 全 true，所有采样区域 `avgChannelDiff=0`/`changedPct=0`（指示器区域 avg luma 250.73，属明亮 fixture 而非深色指示器）。**2026-12-20 矩阵完成**：agent 光标/标注/停止 pill 已实现并采样通过（最终复跑 `overlay-exclusion-2026-12-20T09-37-42-966Z`，PASSED=true、36/36 checks；agent cursor 图像区域 `[319,207,337,225]`、annotation `[383,124,638,207]`、stop pill `[1145,710,1269,744]` 均与基线零差异；停止 pill 经 runtime 真实桌面鼠标点击（`observe(desktop)` → desktopPoint 点击 → `actions.finish`，非 CDP 点击），点击前后前台窗口 `OCU Exclusion Probe` 为同一 hwnd 不变，media streaming→stopped；光标运动 `durationMs=800` 经 19 次 CDP 采样、7 个不同中间位置、x/y 单调推进、最终位置精确为期望 CSS `(1020,385)`，但 WGC 像素排除仍仅在最终静止位置验证、未采动画中间帧；失败关闭内容保护已有注入单测 `content-protection.test.mjs`）；原生授权/确认对话框仍在采集开始前或暂停时显示、未做像素采样（按设计不入镜）；`media.images.tap.overlayExclusion:"partial"`，limitation 代码 `overlay_exclusion_unverified` 兼容保留。
- 证据验证覆盖 H-9 状态与 H-10 消息 overlay 自身像素排除；完整自有 overlay 矩阵（agent 光标/标注/停止 overlay 等）与原生授权/确认对话框仍未全部采样，因此 runtime limitation `overlay_exclusion_unverified`/`overlayExclusion:"unverified"` 保守保留。**追加（2026-12-20）**：v0.2 有界 chunked 图片资源传输已接线（`images.chunk`，16KiB 块、单最新 session-local 资源 30s TTL、能力 `chunkedResourceSupported:true`/`chunkedResourceChunkBytes:16384`，移除 `chunked_resource_not_wired`）；`media-probe-1797723277443` 真实 WGC 1280x800@50% 返回 manifest+resource（`chunks:[]`，limitations 仅 `overlay_exclusion_unverified`）；`real-model-chunked-20261220-073505` `real-model-summary.json` `passed=true failedChecks=[]`（DeepSeek V4.1 Flash `imagesRequested=2/imagesReceived=2`、`actionsSubmitted=1` 受保护点击 consent wait 后 delivered、`consentsRequested=1`、`turnDurationMs=17440.758`、`image_requests=2`/`image_total_ms=35.535`、TTFT 3790.040/3298.731ms、fixture clicked），验证真实模型/runtime/adapter 分块获取端到端；证据在 `<TEMP>\opencode\skydive-test\` 不提交。限制：direct base64 仍用于可装入 64KiB 预算的帧、单 session 仅保留最新资源/≤4096 块；自有 overlay 矩阵已在全部已实现 Electron 表面完成像素验证（`overlayExclusion:"partial"`，残余限制见上一条）。
- **加载追踪加固（2026-12-20 后续）**：Electron 新增 `trackWebContentsLoad(win)` 在 `loadFile()` 前挂 `did-finish-load` 标志，`waitForWebContentsLoad` 检查该标志替代 `isLoading()/getURL` 启发式；修复后 `overlay-reply.mjs` 连续 4 次通过（证据 `overlay-reply-2026-12-19T23-24-06-469Z`、`...23-24-18-343Z`、`...23-24-30-369Z`、`...23-24-42-116Z`）。`overlay-reply.mjs` 就绪等待 renderer `dataset.surface==='llm-message-reply'` 且控件 enabled（避免模块监听器挂载前点击），可见性/隐藏检查改查 OS 窗口列表（可见标题 `回复模型`；透明置顶消息 overlay 可使 Chromium `visibilityState=hidden` 但 Windows 窗口 visible=true），最终 ignore 检查 OS 列表无可见 `回复模型`/`模型消息`；`overlay-exclusion.mjs` 等待 `dataset.surface`（`llm-status-overlay`/`llm-message-overlay`）后复验通过（`overlay-exclusion-2026-12-19T23-26-00-498Z`）。
- **`real-model-overlay-reply.mjs`**（真实模型 H-10 回复路由 E2E；DeepSeek V4.1 Flash/OpenCode Go，key 经既有 `OCU_MODEL_API_KEY`/auth 文件与子进程 env，不打印/写入）：runtime + WPF fixture + Electron UI-only + `skydive-agent-host`；consent driver；模型调用 `show_overlay` 并等待用户回复，测试等待 `dataset.surface==='llm-message-reply'` 后填入 `ACK_RECEIVED` 并点击发送；runtime 转发 `notifications/user_reply`；host 记录 `EVENT user_reply kind=text` 与 `EVENT turn_superseded`；新 turn 完成。用法：`node scripts/tests/skydive/real-model-overlay-reply.mjs [--out <dir>] [--cdp-port 9333] [--model deepseek-v4.1-flash] [--provider opencode-go] [--turn-policy interrupt|queue] [--fake-provider] [--auth-file <path>] [--host-exe <path>] [--max-steps 8] [--go-exe go]`。证据 `real-overlay-reply-2026-12-19T23-25-19-589Z`（`real-overlay-reply-summary.json`）：`passed=true failedChecks=[]`，`replyPanelClicked`/`hostExitZero`/`hostResultOk`/`stateDone`/`finalAnswerAck`/`eventUserReply`/`eventSuperseded`/`turnsSuperseded`/`providerStepsRecorded`/`consentDriverZero`/`cleanupOk` 全 true；`finalAnswer=ACK_RECEIVED`；usage `turnsStarted=2`/`turnsCompleted=1`/`turnsSuperseded=1`/`providerSteps=6`/`imagesRequested=2`/`imagesReceived=2`/`consentsRequested=0`；回复面板 surface `llm-message-reply`、status `已提交给模型`；事件 23:25:35 `user_reply`+`turn_superseded`、23:25:50 `turn_completed`；清理 runtime/fixture/Electron 退出、endpoint 不存在、无 helper/新增进程。限制：真实模型下 host 标准排队/非中断回复策略仍未单独测试；模型被打断后重复调用 `show_overlay` 数次才 `finish`（行为观察，可选 prompt 收紧）；真实模型默认中断路径通过不代表所有回复策略。**追加（2026-12-20）确定性 fake-provider 模式**：新增 `--fake-provider`（脚本内启动本地 OpenAI-compatible SSE 假服务 `lib/fake-openai-provider.mjs`，host 以明显假的 `OCU_MODEL_API_KEY=fake-test-key` 运行、不读取真实凭据）：请求 1 返回 `show_overlay`，请求 2 保持到 host 记录 `user_reply` 后返回 `finish TURN_ONE_DONE`（interrupt 模式下该请求被 host 取消），回复 turn 返回 `finish QUEUED_REPLY_HANDLED`；每请求的 messages 写入证据目录（仅记录 Authorization scheme、不含 key，图片 data URL 以占位符省略）。`--turn-policy queue` 证据 `fake-overlay-reply-queue`：`turnsStarted=2`/`turnsCompleted=2`/`turnsSuperseded=0`、无 `turn_superseded` 事件、请求 3 的 `User task: QUEUE_ME`、`finalAnswer=QUEUED_REPLY_HANDLED`；`--turn-policy interrupt` 证据 `fake-overlay-reply-interrupt`：存在 `turn_superseded` 事件、`turnsSuperseded=1`、请求 2 `abortedBeforeResponse=true`、回复后的请求携带 `QUEUE_ME`；两种模式清理均通过（runtime/fixture/Electron 退出、endpoint 不存在、无 helper/新增进程）。
- **host 直接通知事件（2026-12-20 追加，仅静态）**：`skydive-agent-host` 现输出白名单 `EVENT notice=<name>`（`new_input_interrupt`/`new_input_queued`/`queued_input_started`/`cancelled`/`closed`/`unknown`；去重、忽略空值、未知值归 `unknown`，不记录敏感/后端文本；`emit` 互斥保护且 `emitWriter` 可注入）。`real-model-overlay-reply.mjs` queue 模式记录 `queuedNoticeObserved`（`EVENT notice=new_input_queued`）、`queuedInputStartedObserved`（`EVENT notice=queued_input_started`）与 `queueDirectEvidence`；`queueCase` 两者均捕获时为 `queued_direct_evidence`、仅一项时为 `queued_partial_notice_evidence`，仍保留 `queued_inferred_from_timing` 时序回退（覆盖旧 host 无 notice 输出的限制；原记录保留）。本轮仅静态验证（`gofmt`、`go vet ./cmd/skydive-agent-host`、`go test ./cmd/skydive-agent-host -count=1` ok、`node --check`），未重跑真实模型；既有证据 `real-overlay-reply-2026-12-20T09-52-55-258Z` 早于 notice 输出（`queued_inferred_from_timing`/`queuedInputStartedObserved=false`），有效 key 重跑后应报告 `queueCase=queued_direct_evidence`（待验证）。详见 `docs/histories/2026-12/20261220-2138-skydive-h10-host-notice-events.md`。

### M-7 桌面窗口发现/重绑 E2E 与 fixture 扩展（2026-12-20）

- **fixture 扩展**：`scripts/tests/skydive/fixtures/wpf-fixture.ps1` 新增 `-ChildTitle`（默认 `OCU Fixture Child Window`）与 `openWindowButton`（追加在 `recordEditButton` 之后，既有元素 index 不变；点击打开/复用带 `ChildTitle` 的子 WPF Window）；state 增 `openClicks`/`doubleClicks`，并用 `PreviewMouseDoubleClick` 统计双击。既有 `actions-text.mjs` 在 fixture 变更后仍通过（证据 `actions-text-m7-20261220-071335`，exit 0，全部检查 true 含 `set_value`/`type_text` 与无 verify click 副作用）。
- **`desktop-window.mjs`**（无模型提供方）：`runtime serve` + WPF fixture → 窗口 observe 获取 `openWindowButton` 的 window-local frame → 新鲜桌面 observe → 以最新桌面 snapshot 对 fixture 空白区域 `desktopPoint` 双击（`clickCount:2`，`waitForWindowMs:0`）→ 验证 WPF `doubleClicks>=1`/`verifyClicks=0`；再以绝对 fixture 按钮坐标 `desktopPoint` 点击并 `waitForWindowMs:12000` → action `ok/delivered`、`windowDiscovery.status=window_found`、`newWindow=true`、`foregroundChanged=true`、`windowTitle` 含 `OCU M7 Child Window`、`boundWindowId`；随后 `observe scope:auto` 返回 `scope=window`、相同 `windowId`、`binding.source=desktop_discovery`、elements/text；fixture `openClicks=1`。用法：`node scripts/tests/skydive/desktop-window.mjs [--out <dir>] [--cdp-port 9333]`；通过证据 `desktop-window-2026-12-19T23-12-31-612Z`（位于 `<TEMP>\opencode\skydive-test\`，不提交）；清理确认 runtime/fixture 退出、endpoint 不存在、无 helper/新增进程。
- **runtime 相关修复**：`runtime.ps1` 桌面观察 `DesktopMaxElements` 120→256、`DesktopMaxIconElements=160`（desktop root 预算 `min(160,max(8,maxElements-64))`，实机 observe 返回 139 元素含 index 105 新建桌面快捷方式）；`Invoke-RealtimeDesktopAction` 多击在初始指针移动/命中校验后不再逐击调用 `Get-DesktopHitInfo`，点击间隔 50ms（25ms down/up）以保持双击间隔。
- **限制**：该工作站桌面图标隐藏（`HideIcons=1`，截图仅壁纸）、任务栏自动隐藏且被全屏 Edge 覆盖、Start 菜单观察/命中受 cloaked/Start11 表面影响，经桌面图标/开始菜单/任务栏/UWP 打开未运行程序的完整 LLM 开窗流程仍未验证（不宣称通过）；未永久修改用户设置、无残留快捷方式/临时文件。hover/drag 未实现（`desktop_mouse_drag_hover_unavailable`）；默认 available + kill switch 策略差异仍待评审。检查：`node --check desktop-window.mjs`、`runtime.ps1`/`wpf-fixture.ps1` parser 0 errors、`go build ./...`、`go test ./internal/runtimecmd ./internal/rtproto` 重跑通过（首次合并运行一次既有 `TestV2DesktopClickValidationAndRefusals` 3s wait 瞬态超时，重跑通过）、Node 85/0、`git diff --check` exit 0。
- **`desktop-open.mjs`（2026-12-20，runtime-only 桌面开窗 probe）**：无需模型提供方/采集授权，走 desktop observe → 底边 `desktopPoint` hover → WPF fixture 以与 `chord-action.mjs` 相同的 `press_key` 元素载荷发送真实 `Ctrl+Alt+E`（附约 20ms 前台采样器）→ Everything 窗口/进程证据 → 受命中守卫保护的时钟与开始菜单点击 → 指针移开 → 清理（`windows/close-window.ps1` 仅对 probe 自己打开的窗口发 `WM_CLOSE`，不改焦点不强杀）。用法：`node scripts/tests/skydive/desktop-open.mjs [--out <dir>] [--cdp-port 9335]`。实测 `desktop-open-run17`（2026-12-20，更正此前 `desktop-open-run7` 对任务栏/遮挡的判断；证据位于 OS 临时目录，不提交）：`passed=true`、`failedChecks=[]`，checks 共 10 项：7 项布尔为 true（`taskbarRevealedOnHover`/`hotkeyActivatedProgram`/`clockFlyoutOpened`/`flyoutClosed`/`startMenuOpened`/`taskbarHiddenAfterLeave`/`cleanupOk`；`appClosed`/`hotkeyOpenedNewWindow` 为 `not-applicable`，`appOpenedFromStart="blocked"`）。主任务栏确为自动隐藏（隐藏时 `IsWindowVisible` 仍为 true 且完整 rect `{0,1492,2560,108}`，不是“基线即完整可见”）；`SendInput` `ABSOLUTE|VIRTUALDESK` 单次绝对移动到主任务栏中心所在最后一行 `(1280,1599)`（须按主任务栏 rect 推导，虚拟屏中心 x=`2560` 是显示器边界）揭示 `Shell_TrayWnd`，移到 `(1280,800)` 离开后隐藏；时钟 `(2500,1546)`（`TrayNotifyWnd`→`Shell_TrayWnd` root）`desktopPoint` 点击 `ok`/`delivered`（前台 Everything→`通知中心`），关闭点击 delivered（关闭后前台 `Shell_TrayWnd`，再经授权 `Ctrl+Alt+E` 激活已运行 Everything 释放前台）；Start `(41,1546)`（已观察 `StartButton`）`desktopPoint` 点击 `ok`/`delivered`（与 hover 同一快照），点击后前台 `Windows.UI.Core.CoreWindow` 标题 `搜索`（pid 20120、SearchHost、hwnd 132026），但 runtime 观察 `startMenu.visible=false`/`foregroundWindow=null`、`observe(windowId=132026)` 返回 `action/target_not_found`——Start/搜索 UWP `CoreWindow` 不被枚举为可见顶层窗口，故无法安全选择 Notepad/应用（`appOpenedFromStart="blocked"`，无盲点/盲输入）；Start 以带守卫的原始 `SendInput` Escape 关闭，`closedCleanly=true`，关闭后前台 Everything，未启动 Notepad。`Ctrl+Alt+E` 结果 `{status:"ok", delivery:"delivered", foregroundChanged:true, limitations:["foreground_changed_after_chord_delivery"]}`，约 20ms 采样器 fixture→Everything→fixture，`hotkeyActivatedProgram=true`、`hotkeyOpenedNewWindow="not-applicable"`（Everything 已运行，pids 5948/27052 不变）。`cleanupOk=true`，未改用户设置，清理后任务栏保持隐藏。结论：任务栏揭示/时钟/Start 点击与热键投递已验证，但完整 M-7“经开始菜单打开未运行程序”的 LLM 流程仍未验证（受 Start/搜索 UWP 观察边界阻塞，非任务栏揭示或 Start 点击问题）；经 Everything 搜索 UI 或 `Win+R` 开程序未测试；不宣称程序打开通过。详见 `docs/histories/2026-12/20261220-2115-skydive-m7-taskbar-start-clock-probe.md`（`desktop-open-run7` 记录见 `docs/histories/2026-12/20261220-1910-skydive-m7-taskbar-hotkey-probe.md`，其中任务栏判断已更正）。
- **桌面指针速度与 `move` 步骤（2026-12-20，仅静态检查，真实 E2E 未重跑）**：`desktop-window.mjs` 新增 `desktop-move` 步骤（`move` 到 drag 目标坐标，`speedPxPerSec: 900`，检查 `ok`/`delivered`）并给 hover 增加接近速度 `speedPxPerSec: 1200`；`desktop-window.mjs` 本轮仅 `node --check`，因用户要求不接管电脑**未执行真实桌面 E2E**，等待真实桌面验证，不宣称通过。新增 PowerShell 单测 `scripts/tests/windows-desktop-pointer-speed.test.ps1`（位于 `scripts/tests/`，不在本目录；用法 `powershell -File scripts/tests/windows-desktop-pointer-speed.test.ps1 -RuntimePath apps/OpenComputerUseWindows/runtime.ps1`）：AST 提取 `runtime.ps1` 生产函数 `Get-DesktopPointerTravelDurationMs`/`Move-DesktopPointerSmooth`，以 Win32/Sleep double 验证距离/速度→ms（3-4-5 三角形 1000 px/s=500ms、50 px/s=10000ms、零距离 0、非正速度 0、亚毫秒向上取整 1ms、负起点按距离 112ms）与 16ms 步进绝对插值（160ms 共 11 个采样点、最少 2 步、负起点插值），Windows PowerShell 5.1 与 pwsh 7 均通过；真实桌面验收仍需单独 E2E，不由此单测推断。

### M-6 组合键真实 E2E（`chord-action.mjs`，2026-12-20）

- **`chord-action.mjs`**（无模型提供方/凭据）：`runtime serve` + 前台 WPF fixture（`-HoldForeground`、`-ChordSpec ctrl+alt+k`），依次发送 `ctrl+a`、`ctrl+shift+e`、`ctrl+alt+k`；fixture 的 `PreviewKeyDown` 记录实际送达的组合键，匹配安全样例时写 chord 文件。证据 `chord-action-2026-12-20T05-08-10-352Z`：`ctrl+a`/`ctrl+shift+e` delivered（`chordCount=0`），`ctrl+alt+k` 被 fixture 实际观察为 `chord_match`/`chordCount=1`，全部 checks true 且清理通过。用法：`node scripts/tests/skydive/chord-action.mjs [--out <dir>] [--cdp-port 9334]`。
- **`Ctrl+Alt+E` 说明**：此前记录的“`Ctrl+Alt+E` 未被 WPF `PreviewKeyDown` 观察到（可能 AltGr/系统键语义）”已定位为本机预装 Everything 的全局热键抢占前台；runtime 会安全拒绝注入并释放按键，属环境冲突而非 runtime 缺陷（不修改用户软件）。E2E 因此使用无冲突样例 `ctrl+alt+k`。
- **`scripts/tests/windows-key-chord.test.ps1`**（PowerShell 单测，位于 `scripts/tests/` 而非本目录；用法 `powershell -File scripts/tests/windows-key-chord.test.ps1 -RuntimePath apps/OpenComputerUseWindows/runtime.ps1`）：AST 提取 `runtime.ps1` 的生产 chord 函数（`Get-KeyChord`/`Assert-KeyChordEventTarget`/`Send-KeyChord` 等）并以 Win32 故障注入 double 执行——无前台变化返回 `delivered`/`foregroundChanged=false` 且按键顺序为 ctrl/alt/e down→e/alt/ctrl up；`e`↓ 后失焦返回 `delivered`/`foregroundChanged=true` 且全部按键释放；`ctrl`↓ 后失焦抛错且仅记录 ctrl↓/ctrl↑。Windows PowerShell 5.1 与 pwsh 7 均通过。该语义同时更正上一条：投递完成后的前台变化不再被当作注入拒绝（结果 `ok`/`delivered` + `foregroundChanged` + limitation `foreground_changed_after_chord_delivery`）。

### 批量动作（`perform_actions`）确定性 stub E2E（2026-12-20）

- **Stub LLM backend（`lib/stub-llm-backend.mjs`）**：可复用的本地 OpenAI-compatible SSE `/v1/chat/completions` stub，让 host/runtime/Electron 测试无需真实模型或凭据即可确定性运行。导出
  `createStubLlmBackend({script, recordFile, defaultFinalAnswer='STUB_DONE', model})`，返回 `{url, ...}`（示例中 host 以 `--api-endpoint <stub.url>/v1` 启动、`OCU_MODEL_API_KEY` 使用明显假的占位值，不读取不打印真实凭据）。`script` 为固定步骤数组，或函数/promise 形式（`(request, index) => step`，可同步/异步）：
  - `{tool:'perform_actions', arguments:{version:2, actions:[...]}}`、`{tool:'finish', arguments:{finalAnswer:'...'}}` 等工具调用，或字符串/`{finalAnswer}` 便捷 finish；
  - 未脚本化的请求以 `defaultFinalAnswer` 自动 finish，避免脚本写错时挂起；
  - 记录写入 `recordFile` 时脱敏：`Authorization` 仅记录 scheme（不含值），图片 data URL 替换为占位符，长文本截断；函数式脚本 responder 可拿到完整 `userText`（用于解析最新观察/`batch_result`）。
  - 单测：`scripts/node-repl/stub-llm-backend.test.mjs`（2 pass，`node --test scripts/node-repl/stub-llm-backend.test.mjs`）。
- **`stub-batch-actions.mjs`**（无 API key，确定性）：`runtime serve` + WPF fixture（`-HoldForeground`，几何 `fixtureX/Y 100`、`520x360`，避免默认 `420x220` 在加入 hover/drag 控件后裁剪 `editTarget`）+ UI-only Electron + 采集授权对话框 driver + 由当前 Go 源码构建的 `skydive-agent-host`（指向 stub `/v1`）。Stub responder 解析最新观察的 `snapshotId`/`automationIds` 后返回一次 `perform_actions` 批次：click `editTarget` → `type_text` `editTarget` `"OCU batch stub OK"` → click `recordEditButton`；第二次请求解析 `batch_result` 后 `finish` `BATCH_STUB_DONE`。

```powershell
node scripts\tests\skydive\stub-batch-actions.mjs --out "$env:TEMP\skydive-stub-batch"
# options: --out <dir> --cdp-port 9333 --go-exe go --host-exe <path>
#          --max-steps 8 --host-timeout-ms 120000
```

Evidence（`--out`）包含 `stub-batch-actions-summary.json`（checks、script log、host result/metrics、fixture state、cleanup）、`stub-requests.json`（脱敏请求记录）、`host-result.json`、`run.log`、`consent.json`、`fixture-state.json`、`fixture-edit.txt` 与进程日志。退出码 0 仅当场景与清理检查全部通过；证据位于仓库外（不提交）。

Observed result（`<TEMP>\opencode\skydive-test\stub-batch-actions-run3`，2026-12-20）：`passed=true`、`failedChecks=[]`，18 项 checks 全 true（`hostExitZero`/`hostResultOk`/`stateDone`/`finalAnswerExpected`/`providerStepsTwo`/`turnsCompletedOne`/`turnsStartedOne`/`stubRequestCountTwo`/`stubExposesBatchTool`/`stubFirstRequestRequestedBatch`/`stubSecondRequestFinished`/`batchResultCompleted`/`fixtureRecordClicked`/`fixtureEditTextMatches`/`fixtureVerifyNotClicked`/`consentDriverZero`/`stubClosed`/`cleanupOk`）；usage `providerSteps=2`/`turnsCompleted=1`/`actionsSubmitted=3`，turn 13.57 s、2 次观察、2 次图片请求、单批 3 个 delivered 动作（submit 约 3.2 s/2.6 s/3.5 s），fixture `editText="OCU batch stub OK"`/`recordClicks=1`/`verifyClicks=0`。前两次运行失败因 fixture 默认几何（420x220）在加入 hover/drag 控件后裁剪 `editTarget`，已在测试中改用新几何（测试几何问题，非产品缺陷）。

Limits (honest): 批量内不自动刷新观察，需要中间观察的步骤必须拆成独立 provider 调用；无回滚（后续步骤失败可能保留已执行步骤的副作用）；超时只在步骤边界检查；真实模型批量 E2E 尚未运行（当前只有确定性 stub E2E 与 Go/Node 单测）；`runtime.ps1` 未改动；TTFT/headers/firstContent 仍按每次 provider 请求度量。详见 `docs/histories/2026-12/20261220-2035-skydive-batch-actions-and-stub-llm.md`。

### H-11 历史显示器帧（2026-12-20，仅静态/单测；无 E2E 脚本）

- **本轮未新增或修改任何 E2E 脚本**：H-11 仅通过 Go 单元测试与静态检查验证，`runtime.ps1` 未改，未重建 dist，**未运行真实 WGC ≥30s 历史 E2E、真实模型 window E2E 或历史帧 overlay 像素采样**（未接管电脑）。
- **单元测试位置**：
  - `apps/OpenComputerUseWindows/internal/rtmedia/window_test.go`（时间窗端点/`endMs`、升序与 `FrameId` 去重、`maxFrames` 保留最新、空/禁用/非法窗口、保留跨度短于请求与配置上限、Reconfigure/Clear/Stop、统计计数）及既有 `buffer_test.go`/`config_test.go`/`turn_test.go`/`helpers_test.go` 扩展。
  - `apps/OpenComputerUseWindows/internal/rtproto/rtproto_test.go`（`images.pull` window closed schema/默认/拒绝混用字段、能力 `kinds`/`window` 描述与 `degradedReasons` 顺序、`media.configure` `historyWindowMs`、v0.1 不变）。
  - `apps/OpenComputerUseWindows/internal/agentbackend/image_window_test.go`（window 请求校验、`DefaultMaxImagesPerRequest=16`、转发与元数据保留）。
  - `apps/OpenComputerUseWindows/internal/agentopenai/image_window_test.go`（`request_images` window schema/解析默认、system prompt 规则 8、`ContextImages` 追加元数据渲染）。
  - `apps/OpenComputerUseWindows/internal/runtimeadapters/image_window_test.go`（window 参数映射/默认/拒绝、direct 响应元数据传播、多帧 chunked resource 拉取与组装）。
  - `apps/OpenComputerUseWindows/internal/runtimecmd/rt_history_windows_test.go`（window direct/空/多帧 chunked 资源、`maxFrames`/`maxBytes` 降级、`historyWindowMs=0`、非 window 响应省略 window 字段、`staleGeometry`、`control.pause` 清空缓冲/资源且不递增 `geometryRevision`）。
- **验证命令（本轮最终工作树）**：`gofmt -l`（触及 Go 文件）clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... -count=1 -timeout 240s` 全通过（`agentbackend` 2.427s、`agentopenai` 1.252s、`rtmedia` 0.289s、`rtproto` 0.059s、`runtimeadapters` 2.100s、`runtimecmd` 1.966s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` ok 0.192s、`node --check clients/electron/src/main.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 111/111 pass（Node 源码未改）、`git diff --check` exit 0；文档 diff 已扫描无绝对机器路径/API key/密钥。
- **后续真实 E2E 计划覆盖项（尚未执行）**：
  1. 真实 WGC 采集持续 ≥30 秒后请求 `kind:"window", windowMs:30000`，校验 `frameId` 升序、`capturedAtUs` 落在窗口内、最旧帧年龄接近 30 秒；若因 16 MiB/160 帧/35s 帧龄提前淘汰，必须返回 `degraded=true`/`availableWindowMs < 30000`/`history_shorter_than_requested` 而非伪称完整历史。
  2. 多帧 window 响应超过 64KiB 控制预算时，端到端经单 session-local chunked resource manifest + `images.chunk` 顺序拉取并组装，验证 `chunkCount`/`totalBytes`、TTL 60s、新 pull 替换旧资源；`maxFrames`/`maxBytes` 裁剪保留最新帧并带 `frames_omitted_for_max_frames`/`frames_omitted_for_max_bytes`。
  3. 历史帧自有 overlay 排除采样（复用 `overlay-exclusion.mjs` 思路，确认历史帧不含未排除的 Skydive overlay 像素）。
  4. `latest`/`last_n` 行为回归、`historyWindowMs=0` 时 window 返回 `history_disabled`/无帧而 `latest`/`last_n` 仍可用、`control.pause`/`media.stop`/session 结束后历史与资源清空。
  5. 内存-only/无媒体落盘断言（无录制/回放/DVR/导出，无残留临时文件/进程）。
  6. 真实模型 window 请求 E2E：模型正确理解元数据、历史帧仅作视觉上下文、不用于动作目标/坐标校验；空/降级/staleGeometry 如实报告且不无限重试。
- **历史记录更正说明**：本目录 README 前文较早出现的“单最新 session-local 资源 30s TTL”与 H-11“未实现/默认缓冲约 1.6 秒”等表述为当时的历史记录，已被本轮实现取代：现为 **60s TTL 单最新资源可承载多帧 window manifest**，默认历史窗口 30,000ms；早期“0 帧返回”描述仍适用于 adapter/backend 现有空结果语义（原始 v0.2 window 响应顶层携带 `degradedReasons`，但 adapter 返回空 refs、backend 不追加 `ContextImages`/空结果项，模型不单独看到原因码；空窗口验证仅 Go 单测层）。详见 `docs/histories/2026-12/20261220-2345-skydive-h11-historical-display-frames.md`。

#### H-11 补丁：零帧窗口降级元数据回传模型（2026-12-20，仅静态/单测；无 E2E 脚本）

- **本轮未新增或修改任何 E2E 脚本**：仅 Go 单元测试与静态检查；`runtime.ps1` 未改、未重建 dist，**未运行真实 WGC/真实模型/Electron E2E**（未接管电脑）。
- **收敛前文“0 帧模型看不到原因码”限制**：`agentbackend` 新增 optional additive `ImageResultRuntime{RequestImagesResult}`、有界 `ImageResult`/`ImagePullMeta` 与 `ContextItem.ImageMeta`（`json:"-"`，不进状态事件/日志）；`runtimeadapters` 为 direct/inline-chunked/resource 零帧 window 响应返回元数据（非 window `Meta=nil`，`RequestImages` 保持返回 `.Images` 不变），`degradedReasons` 清洗为小写 `[a-z0-9_]`、每条 ≤64 字节、最多 16 条、去重保序；backend 仅对零帧 `ImageWindow` 且降级或带原因时追加空 `Images` + 深拷贝 `ImageMeta` 的 `ContextImages`（不伪造帧、不递增 `ImagesReceived`、不改动作/授权，`latest`/`last_n`/`since`/legacy/非降级空窗口不追加）；`agentopenai` 渲染单行确定性有界文本 `images: [] window requestedWindowMs=... endMs=... availableWindowMs=... degraded=...`（按需附加时间戳/`truncated=true`/`staleGeometry=true`/`degradedReasons=...`，无 `image_url`/伪造图片），`ImageMeta=nil` 保持旧通用行，工具描述/规则 8 明确零帧原因仅视觉历史上下文、不得作动作目标/坐标校验或屏幕内容证据、不无限重试；能力 `media.images.pull.window.zeroFrameDegradedMetadata:true`（additive）。
- **单元测试位置**：`apps/OpenComputerUseWindows/internal/agentbackend/image_window_test.go`（零帧降级元数据上下文与 reasons 深拷贝、空结果不追加、非空结果不变）、`agentopenai/image_window_test.go`（零帧元数据行/原因限界、`ImageMeta=nil` 旧行、描述与规则 8）、`runtimeadapters/image_window_test.go`（direct/manifest/resource 零帧元数据、请求窗口回退、非 window `Meta=nil`、`sanitizeDegradedReasons`）、`rtproto/rtproto_test.go`（`zeroFrameDegradedMetadata` 能力键）。
- **验证命令（本轮泳道）**：`gofmt -l`（触及 Go 文件）clean、`go vet ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters ./internal/rtproto` exit 0、`go test ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters ./internal/rtproto -count=1 -timeout 240s` 全部 ok、`git diff --check` exit 0；文档 diff 已扫描无绝对机器路径/API key/密钥。H-11 全量/legacy/Node 回归待 H-10/H-9 泳道稳定后统一重跑。
- **限制**：仅文本元数据行、无逐原因计数器/遥测/状态卡展示；重复相同空窗口重试守卫仍推迟；包装 adapter 未转发 `RequestImagesResult` 回退旧无元数据行为；原因 token 受限/有界；无真实 E2E。详见 `docs/histories/2026-12/20261220-2355-skydive-h11-empty-window-degraded-metadata.md`。

### H-9 思维摘要开关与 H-10 模型侧 overlay clear（2026-12-20，仅静态/单测；无 E2E 脚本）

- **本轮未新增或修改任何 E2E 脚本**：仅通过 Go 单元测试与静态检查验证；`runtime.ps1` 未改、未重建 dist，**未运行真实桌面/Electron/WGC/真实模型 E2E**（既有 overlay E2E 证据早于本次后续变更，不宣称覆盖新路径）。
- **H-9 host 标志/结果**：`skydive-agent-host` 新增 `--thinking-summary auto|off`（默认 `auto`，trim/大小写不敏感，非法值 exit 2），映射既有 `agentbackend.Options.DisableThinkingSummary`；`off` 仅丢弃 `thinkingSummary`、保留 `thinking` 阶段，摘要只来自真实 provider `reasoning_content`、绝不伪造；结果 JSON 新增 `thinkingSummaryPolicy` 与 `limitations`（`thinking_summary_unavailable` 在 `off` 或归一化 `reasoning_effort=none` 时去重输出，`auto`+非 none 不输出）。仅 host CLI 策略，无 runtime capability/UI 设置。
- **H-10 模型侧 clear**：既有 runtime v0.2 `overlay.show {version:1,clear:true}` 与 Electron `ui.overlayMessage` clear 已能清除显示的模型消息 overlay 与回复面板（既有测试 `rt_overlay_show_windows_test.go`、`scripts/node-repl/llm-message-overlay.test.mjs`）；本次新增 `agentbackend.OverlayMessage.Clear`、`NormalizeOverlayMessage` 接受仅 clear 并拒绝 clear+message/graphics、`ValidateOverlayAnchors` clear no-op、`OverlayResultStatusCleared="cleared"`/`OverlayClearedResult(delivered)`（note `"local model overlay cleared; this does not confirm the user read, understood, agreed or replied"`）、`dispatchOverlay` 保留 cleared 状态；`agentopenai` `show_overlay` 新增可选 boolean `clear`（schema properties + `anyOf` required clear；`clear:true` 混用 body 或 `clear:false` 无 body 拒绝；描述/规则 10 更新；`overlay_result` 渲染 `status=cleared`）；`runtimeadapters.ShowOverlay` RPC 前归一化，clear 仅发送精确 `{"version":1,"clear":true}`，严格解码并拒绝 clear 结果中的非空 `id`，`delivered==0` 映射 `overlay/ui_unavailable` rejected/not_started，否则 cleared/delivered。clear 计入 `OverlayMaxMessagesPerTurn=8` 且绝不映射为 OS 输入/held input/consent。
- **单元测试位置**：`apps/OpenComputerUseWindows/cmd/skydive-agent-host/main_test.go`（`TestParseThinkingSummaryPolicy`、`TestThinkingSummaryLimitations`、`TestHostResultJSONIncludesThinkingSummaryPolicyAndLimitations`）；`apps/OpenComputerUseWindows/internal/agentbackend/overlay_test.go`（normalize clear、anchors no-op、`TestBackendOverlayClearFlowWithoutInputActionOrConsent`、`TestBackendOverlayClearCountsTowardTurnLimit`）；`apps/OpenComputerUseWindows/internal/agentopenai/overlay_test.go`（`show_overlay` schema/解析 clear、拒绝混用与 `clear:false` 空 body、`TestOverlayClearPromptAndContextRendering`）；`apps/OpenComputerUseWindows/internal/runtimeadapters/overlay_test.go`（`TestShowOverlayClearMapsExactParamsAndClearedResult`、`TestShowOverlayClearRejectsMixedBeforeRPCAndMalformedResults`）。
- **验证命令（最终工作树）**：`gofmt -l`（变更 Go 文件）clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全通过（`agentbackend` 1.305s、`agentopenai` 0.120s、`runtimeadapters` 0.966s、`runtimecmd` 1.914s、host 0.088s 等）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` ok 0.093s、`node --check clients/electron/src/main.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 111/111 pass、`git diff --check` exit 0；文档 diff 已扫描无绝对机器路径/API key/密钥。
- **残余限制/后续真实 E2E 计划（尚未执行）**：无真实模型在 Electron 中触发 `show_overlay {clear:true}` 的可见清除/像素采样 E2E；无 `--thinking-summary off` 真实模型 E2E；H-10 无 id/revision 替换/更新、无幂等键/摘要去重（每条 show 只替换单条最新消息、clear 结果无 id）。详见 `docs/histories/2026-12/20261220-2245-skydive-h9-summary-toggle-and-h10-overlay-clear.md`。

### H-10 overlay 消息 id/revision 更新与幂等去重（2026-12-20，仅静态/单测；无 E2E 脚本）

- **本轮未新增或修改任何 E2E 脚本**：仅 Go 单元测试、Node 单测与静态检查；`runtime.ps1` 未改、未重建 dist，**未运行真实 Electron/WGC/真实模型 E2E**（未接管电脑）。
- **模型契约/provider/adapter**：`agentbackend.OverlayMessage` 新增可选 `ID`（1..64 字符 `[A-Za-z0-9._-]`，拒绝保留前缀 `ovl-`）、`Revision *int`（1..1,000,000，须同时有 id）、`IdempotencyKey`（1..64 字符 `[A-Za-z0-9._:-]`），clear 拒绝任一字段 presence；`NormalizeOverlayMessage` 严格校验/脱敏不变。`OverlayResult` 新增 `revision`/`duplicate`/`currentRevision`；新增常量 `OverlayMaxRevision=1_000_000`、`OverlayErrorRevisionConflict="overlay/revision_conflict"`、`OverlayErrorIdempotencyConflict="overlay/idempotency_conflict"`、`OverlayDuplicateResultNote` 与辅助 `OverlayDeliveredResult`/`OverlayConflictResult`；`dispatchOverlay` 保留字段与 duplicate note，仍每 turn 8 条上限、无 OS 输入/consent。`agentopenai` `show_overlay` schema 新增可选 `id`/`revision`/`idempotencyKey`，严格解析拒绝 null/空/错类型/越界/跨字段及 clear 混用，工具描述与规则 10 更新，`overlay_result` 渲染 `revision`/`currentRevision`/`duplicate`。`runtimeadapters.ShowOverlay` 仅存在时传参，clear 仍精确 `{"version":1,"clear":true}`，严格闭合解码结果（拒绝重复 JSON 键/尾随/未知字段），冲突域错误映射为 rejected/not_started 并带匹配 ErrorCode/有界 `currentRevision`/固定安全消息（不回显原始文本/key/摘要）。
- **runtime 状态与语义**：新增 `apps/OpenComputerUseWindows/internal/runtimecmd/rt_overlay_message_state_windows.go`（per-session/turn 内存状态：有界 32-id FIFO revision 表仅存 revision/digest/delivered；有界 64-key FIFO 幂等缓存 10 分钟 TTL，仅存请求摘要与安全结果元数据，不存消息/图形文本；turn-ended/session shutdown/新 session 重置）。`overlay.show` 闭合参数新增三字段，客户端 id 用于通知/结果并 additive 带 revision，省略 id 保持 `ovl-<seq>` 无 revision；新 id 省略或 1→rev1、>1 冲突（currentRevision 0）；已有 id 省略→current+1、显式 current+1→更新、同 revision 同归一化摘要→duplicate 重放（无通知/不递增 seq）、过期/不同摘要/跳跃冲突附 currentRevision；幂等键先于 revision 判定，同摘要重放缓存安全结果（`duplicate:true`）、不同摘要 `overlay/idempotency_conflict`；仅 `delivered>0` 提交（delivered 0 可安全重试）；幂等/duplicate/冲突/非法不递增 `overlayRPCSeq`；锁序 `server.mu`→`state.mu` 经 UI 连接快照与 `sendUIToUIList` 无反转；clear 拒绝新字段且精确结果/通知保持原样；能力 `extensions.overlay` 新增 `messageId`/`messageRevision`/`messageIdempotency`/`maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/`maxTrackedMessages:32`。
- **Electron**：`clients/electron/src/overlay/llm-message-model.mjs` 接受可选整数 revision 1..1,000,000（要求非空合法 id），clear 拒绝 revision presence，未知字段/`idempotencyKey` 仍拒绝，缺省/null revision 归一为 null；`clients/electron/src/main.js` 隐藏 timer 身份含 revision，seq 单调/单条替换不变；`scripts/node-repl/llm-message-overlay.test.mjs` 10 项通过。
- **单元测试位置**：`agentbackend/overlay_test.go`（normalize id/revision/key、helpers、`TestBackendOverlayDispatchPreservesRevisionDuplicateAndConflict`）、`agentopenai/overlay_test.go`（schema/解析/拒绝、prompt/上下文渲染）、`runtimeadapters/overlay_test.go`（按需传参、revision/duplicate 解码、malformed、冲突安全映射）、`rtproto/rtproto_test.go`（新能力键）、`runtimecmd/rt_overlay_show_windows_test.go`（revision/duplicate/幂等/TTL/delivered 0/重置/clear 拒绝/frame 摘要/并发 turn-ended 防死锁）。
- **验证命令（实现泳道，仅静态/单测）**：`gofmt -l` 触及 Go 文件 clean、`go test ./internal/agentbackend ./internal/agentopenai ./internal/runtimeadapters -count=1` 与 `go test ./internal/runtimecmd ./internal/rtproto -count=1` pass、`go vet` 同包 pass、`node --check clients/electron/src/main.js` pass、`node --test scripts/node-repl/llm-message-overlay.test.mjs` 10 pass、`git diff --check` exit 0；文档 diff 已扫描无绝对机器路径/API key/密钥。完整回归待并行 H-9 泳道稳定后统一重跑。
- **限制**：仅静态/单测，无真实 Electron/WGC/真实模型 E2E；状态仅 turn/session 内存并在 turn 结束/重启丢失，缓存淘汰/过期后不再去重；clear 不支持按 id/revision 定向清除，结果无 id/revision；多消息堆叠/自动 turn-end 显示清除/回复面板 id 关联推迟；旧 Electron 校验器会拒绝 revision 直到更新。详见 `docs/histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md`。

### H-9 runtime/UI 思维摘要开关（2026-12-20，仅静态/单测；无 E2E 脚本）

- **本轮未新增或修改任何 E2E 脚本**：仅 Go/Node 单元测试与静态检查；`runtime.ps1` 未改、未重建 dist，**未运行真实桌面/Electron/WGC/真实模型 E2E**（未接管电脑）；共享工作树未暂存/提交。
- **协议/runtime**：`rtproto` 静态 `extensions.overlay.thinkingSummaryControl {default:"auto", values:["auto","off"], scope:"runtime", persisted:false}`（保留 H-10/H-11 键）；runtime `pipeServer.thinkingSummaryPolicy` 由 `s.mu` 保护、默认 `auto`、仅内存、跨 session stop/start 保留、进程重启重置、无磁盘配置。UI-role 闭合 `ui.setThinkingSummary {version:1, policy}` → 闭合结果 `{ok:true, version:1, policy, applied, limitations}`（数组 `[]`/`["thinking_summary_unavailable"]`，仅变化 `applied:true` 且广播闭合 `ui.overlayThinkingSummary`）；无会话 UI 也接受，其他角色/controller 与活动 v0.1 拒绝 `protocol/unsupported_method`；先 `s.mu` 快照再 `sendUIToUIList`。`overlay.status` 请求/通知 schema 不变，`off` 时省略 `thinkingSummary` 保留元数据、`auto` 校验/转发不变、从不伪造，结果新增 `thinkingSummaryPolicy`/`limitations`。v0.2 动态能力 `thinkingSummaryPolicy`，`off` 时 `extensions.limitations` 追加 `thinking_summary_unavailable`（info；克隆不污染静态模板；v0.1 不变）。
- **Host CLI**：保留 `--thinking-summary auto|off`；新增线程安全 runtime 策略/limitation 状态，只从成功 `overlay.status` 结果学习白名单字段（未知/畸形/旧缺失忽略）；有效策略为 host `off` 或 runtime `off`；`overlayStatusParams(snapshot, policy...)` 兼容默认 `auto` 且 `off` 省略摘要保留元数据；结果 `limitations` 去重合并 `thinkingSummaryLimitations(hostPolicy, reasoning)` 与 runtime 白名单且 `off` 必报。限制：退出前无状态调用则只报告 host/reasoning 策略。
- **Electron**：`overlay/llm-status-model.mjs` 导出冻结策略枚举/严格校验/纯过滤（`off` 置 `thinkingSummary:null`、不恢复/伪造，`describeLlmOverlayStatus` 不变仍显示精确“思考中”空摘要）；`main.js` 内存默认 `auto`/`runtimeSynced=false`，闭合 result/notification 校验与 allowlist，UI 连接/策略变化单飞 latest-wins 同步（5s 超时、失败不重试循环），处理 `ui.overlayThinkingSummary`，`applyLlmOverlayStatus` 过滤在去重/存储/发送前，切 `off` 立即重滤已存 `llmOverlayPayload` 并推送、切回 `auto` 不恢复旧摘要；受信任主窗口 frame IPC `skydive:thinking-summary:get/set/changed`（set 接受布尔或精确 `auto`/`off`）；`preload.cjs` 窄 API；`renderer/index.html`+`renderer.js`“Thinking summary overlay”子面板开关与诚实详情；`llm-status-overlay.html` 仍只读无控件/无内联脚本。
- **单元测试位置**：`apps/OpenComputerUseWindows/internal/runtimecmd/rt_thinking_summary_windows_test.go`（`TestUIThinkingSummaryDefaultToggleNotifications`/`TestUISetThinkingSummaryValidationRoleAndLegacy`/`TestOverlayStatusThinkingSummaryPolicy`/`TestThinkingSummaryRuntimeCapabilitiesDynamic`/`TestThinkingSummaryPolicyPersistsAcrossSessionsOnSameServer`）；`cmd/skydive-agent-host/main_test.go`（`TestRuntimeThinkingSummaryStateAllowlistAndEffectiveHelpers`/`TestThinkingSummaryResultLimitationsRuntimeOffAbsentOrEmptyLimitations`/`TestOverlayStatusParamsRespectsThinkingSummaryPolicy`）；`internal/rtproto/rtproto_test.go`（`thinkingSummaryControl`）；`scripts/node-repl/llm-status-overlay.test.mjs`（策略 helper 与只读 overlay）与新增 `scripts/node-repl/thinking-summary.test.mjs`（模型/main 校验同步过滤/IPC/preload/renderer/只读状态 overlay）。
- **验证命令（实现泳道 + Orchestrator 最终稳定树回归，仅静态/单测）**：实现泳道 `gofmt` 触及文件 clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed（`rtproto` 0.044s、`runtimecmd` 2.249s、host 0.065s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` passed、`node --test scripts/node-repl/*.test.mjs` 121/121 passed、`git diff --check` exit 0；最终稳定树回归（host limitation 修复后由 Orchestrator 运行）：27 个新增/改动 Go 文件 `gofmt -l` clean、`go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全包通过（`runtimecmd` 1.844s、host 0.074s）、legacy `go test . -run TestLegacyMCP -count=1 -timeout 240s` passed（0.515s）、`node --check clients/electron/src/main.js`/`preload.cjs`/`renderer.js` exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121 pass、`git diff --check` exit 0。仍无真实桌面/Electron/WGC/真实模型 E2E（未接管电脑）；`runtime.ps1` 未改、未重建 dist。
- **残余限制**：仅内存无持久化（runtime/Electron 重启重置 `auto`；同一 Electron 存活期间 UI 重连重同步本地偏好）；last-write-wins 无多 UI 所有权/序号；仅显示门控，不影响 provider/consent/输入；runtime 仅明确 `off` 时输出 limitation（不因缺失摘要自动产生）；host 仅从成功 `overlay.status` 学习 runtime 策略。详见 `docs/histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`。

### 真实 E2E 收敛：H-1/H-3/H-8/H-9/H-10/H-11（2026-12-21）

本阶段在人工授权下执行真实 PC/Electron/WGC E2E（证据位于仓库外 OS 临时目录 `skydive-test/`，不提交；仅记相对名）。新增 4 个脚本（随后已提交）：

- **`overlay-contract.mjs`**（`node scripts\tests\skydive\overlay-contract.mjs [--out <dir>] [--cdp-port 9333]`）：raw controller v0.2 + observer UI pipe + 真实 Electron UI-only + CDP；无模型/夹具。证据 `overlay-contract-run14`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`。覆盖 H-9 真实 Electron 开关/状态 overlay/关闭过滤/不恢复/自动恢复/关闭能力跨 session 重启持久；H-10 消息 overlay DOM、显式 revision/幂等/更新/陈旧冲突无通知/duplicate 缓存/幂等冲突/clear 隐藏消息与回复窗口；H-8 runtime 门控经真实 UI pipe fail-closed（`images/unavailable`）、重复上报忽略、恢复清除 limitation。
- **`history-telemetry.mjs`**（`[--out <dir>] [--cdp-port 9333]`）：真实 runtime + Electron + native helper/WGC + WPF fixture 1700x1100 + consent driver，约 50s。证据 `history-telemetry-run3`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`。覆盖 H-1 缓存媒体遥测进入 `media.state`/`frame.meta`/`images.pull`/帧元数据与 `media.configure` 重置；H-11 真实约 36s 历史分块多帧 manifest 16 帧（`img_0..img_15`、约 485,626 字节、16 KiB 块、JPEG SOI/EOI、采集时间升序、oldest/newest 边界）、`history_shorter_than_requested`、`frames_omitted_for_max_frames`、`endMs` 排除、短窗口、`historyWindowMs:0` 返回 `history_disabled`、`control.pause` 清空缓冲/资源（`history_empty`、旧 chunk `images/unavailable`）。
- **`stub-overlay-history.mjs`**（`[--out <dir>] [--host-exe <path>] [--host-timeout-ms 120000]`）：确定性 host（`dist/windows/amd64/skydive-agent-host.exe`）+ runtime + Electron + 脚本化 OpenAI SSE stub + WPF fixture 520x360 + consent driver；仅明显假的占位 key。证据 `stub-overlay-history-run3`：`PASSED=true`、`failedChecks=[]`，全部 7 个脚本化 provider step 通过：零帧窗口 `requestedWindowMs=100 endMs=99 degradedReasons=no_frames_in_window` 以模型上下文行 `images: [] window ...` 到达且无伪造 image parts；模型 `show_overlay` rev1/幂等投递、duplicate 结果、更新 rev2、陈旧 rev 冲突、clear `status=cleared`/delivered note 无确认；最终 `MODEL_OVERLAY_HISTORY_DONE`。run2 仅 consent driver 漏掉对话框（`media/denied`）失败，重跑通过；run1 为测试断言假设错误（非产品缺陷）。
- **`request-close.mjs`**（`[--out <dir>] [--cdp-port 9333]`）：raw controller v0.2 + observer UI pipe + 真实 Electron 挂起原生 consent 对话框。证据 `request-close-run2`：`PASSED=true`、`failedChecks=[]`、`cleanupOk`；挂起对话框可见，`media.stop` 后待批 `media.start` 被拒/取消、v0.2 `ui.requestClosed reason=cancelled`、原生对话框关闭、迟到 `ui.decision` 返回 `safety/consent_stale`；第二个挂起对话框 + `session.stop` 返回 `reason=session_ended`、对话框关闭、待批 `media.start` 被抑制/超时。run1 产品检查通过但脚本等待待批 `media.start` 且有清理检查 bug，run2 修复。

**真实产品缺陷修复（H-9）**：`clients/electron/src/main.js` `sendUiThinkingSummaryRequest` 原先返回 `sendPipeRequest` 原始包装 `{ok:true,value:validatedResult}`，`drainThinkingSummarySync` 读 `response.policy` 为 `undefined`，破坏运行时策略并拒绝所有 `applyLlmOverlayStatus`（状态 overlay 不显示、同步似失败）；现成功返回 `response.value || {ok:false,error:'invalid_result'}`、失败响应保留；`scripts/node-repl/thinking-summary.test.mjs` 增 `assert.match(sendRequest, /response\.value/)` 回归断言。Go/`runtime.ps1` 未改；ignored `dist` 可执行文件按 HEAD 重建后用于 host E2E。

**基线复跑与验证**：`real-baseline-stub-batch3`（`stub-batch-actions.mjs --host-exe` `PASSED=true` 18/18）、`real-overlay-reply-baseline2`（`overlay-reply.mjs` `PASSED=true`）；`node --check` main/preload/renderer exit 0；`node --test scripts/node-repl/*.test.mjs` 121/121；Go `go vet ./...`/`go build ./...` exit 0、`go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s` 全过、legacy `TestLegacyMCP` pass（0.096s）；`git diff --check` exit 0。`OCU_MODEL_API_KEY` 缺失，无真实模型网络 E2E。**残余限制**：H-3 observe 异步取消仍仅单测/静态；H-8 Electron 实际 `setContentProtection` 抛错路径仅单测注入；H-9 真实模型思维摘要文本未 E2E；H-10 无真实模型 provider E2E；H-11 不宣称未压缩/高 FPS 容量、多显示器/DPI 不变、单最新 chunked 资源；无持久化设置/UI 多所有者；H-2 延后、H-6 CI runner 未验证、M-7 Start/搜索延后。详见 `docs/histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md`。

### 真实模型 E2E 解锁：H-9 状态 overlay/思维摘要与 H-10 回复路由（2026-12-21）

用户本轮通过 `OCU_MODEL_API_KEY` 提供真实 OpenCode Go key 并指示“用这个密钥”运行此前凭据阻塞的 real-model E2E（key 从未写入仓库/证据/日志）。未提交测试脚本改动：`real-model.mjs` 新增真实 Electron 状态 overlay CDP 观察器（`llm-status-overlay.html`；`visible`/`phase`/标签/摘要行）与 `--thinking-summary auto|off`、`--expect-thinking-summary`，新增 checks `thinkingSummaryPolicy`、`thinkingSummaryLimitationAdvertised`/`thinkingSummaryLimitationAbsent`、`statusOverlayObserved`、`statusOverlaySummarySuppressed`、`statusOverlaySummaryShown` 与 `statusOverlay` 证据（有界阶段 + 最多 3 条 64 字符摘要样本）；`lib/harness.mjs` 新增 `isUnrelatedNpmMcpProcess`/`splitUnrelatedNpmMcpProcesses`；`real-model-overlay-reply.mjs` 过滤无关 npm MCP 清理误报、记录 `unrelatedNpmMcpLeftUntouched`，并收紧真实模型指令为一次 `wait` 后立即 `finish`（`WAITING_FOR_REPLY`；fake-provider 不变）。

提供方事实：端点流式请求必须携带 `x-opencode-session`；`subq-savant-1.4-free` 仅返回加密 `reasoning_details`（无明文 `reasoning_content`，不能驱动思维摘要）；`deepseek-v4.1-flash` 返回明文 `reasoning_content`（用于 H-9 摘要文本验证）。

证据位于仓库外 `skydive-test/`（相对名，不提交）：
- `real-model-subq-run1`：PASS；2 provider steps、images 2/2、原生 consent+confirm 后点击 delivered、fixture clicked 一次/标题更新、latency/TTFT 指标记录、清理 OK。
- `real-overlay-reply-queue-subq-run4`（queue）：PASS；`user_reply`、通知 `new_input_queued`+`queued_input_started`、turnsStarted=2/turnsCompleted=2/turnsSuperseded=0、`ACK_RECEIVED`、清理 OK（run1 清理因中途重生 npm MCP 误报已修复；runs2-3 模型 wait 循环 host 超时已收紧提示词）。
- `real-overlay-reply-interrupt-subq-run1`（interrupt）：PASS；`user_reply`、`new_input_interrupt`、`turn_superseded`、turnsStarted=2、`ACK_RECEIVED`、清理 OK。
- `real-model-subq-off-run2`：PASS；策略 off、limitation `thinking_summary_unavailable` 通告、状态阶段 `requesting_images,waiting_ft,designing_action,acting,awaiting_consent`、visibleSummaryCount=0、点击 delivered、清理 OK（run1 因一次性原生确认对话框竞争超时重跑通过，非产品缺陷）。
- `real-model-deepseek-auto-summary-run1`（auto + expect）：PASS；2 provider steps、状态阶段 `requesting_images,waiting_ft,thinking,designing_action,acting,awaiting_consent`、visibleSummaryCount=2 真实有界摘要样本、点击 delivered、清理 OK。
- `real-model-deepseek-off-run1`（off）：PASS；阶段含 `done`、visibleSummaryCount=0（虽有明文 reasoning）、limitation 通告、点击 delivered、清理 OK。

静态：`node --check` 三个改动脚本 exit 0、`node --test scripts/node-repl/*.test.mjs` 121/121、`git diff --check` exit 0、证据/仓库密钥扫描 clean；无 Go/`runtime.ps1` 改动（dist 按 HEAD Go 构建）、预装 npm MCP 未触碰、未 push。限制：H-9 摘要文本仅 deepseek 明文 reasoning 验证（subq 无摘要）；H-10 revision/幂等/冲突/clear 与 H-11 chunked 历史仍仅 stub/raw/WGC E2E；不宣称高 FPS/高分辨率容量；H-3 observe 异步取消、H-8 实际 `setContentProtection` 抛错仍单测；H-6 CI runner/H-2 硬件 H.264/M-7 Start/搜索延后；多显示器/DPI 限制不变；真实模型时序非确定（观察到一次原生对话框竞争）。详见 `docs/histories/2026-12/20261221-0130-skydive-real-model-e2e.md`。

### 半双工 L1 每步推送帧（`stub-frame-push.mjs`，2026-12-22）

- **`stub-frame-push.mjs`**（无 API key，确定性）：`runtime serve` + WPF fixture + UI-only Electron + 采集授权对话框 driver + 由当前 Go 源码构建的 `skydive-agent-host` + 脚本化本地 OpenAI-compatible SSE stub LLM。验证 host 编排的半双工每步自动推送帧（`--frame-push off|latest|window`）：`off` 不产生自动图片请求/图片部分而显式 `request_images` 仍可用；`latest` 每步附带最新 1 帧；`window` 经 `images.pull kind:"window"` 每步附带最多 `maxFrames` 帧，自动帧为**每步临时上下文**（不跨 step 累积），元数据行 `auto_frames:`/`auto frame metadata:` 到达 stub，图片部分不超过 `maxFrames`。无真实模型、无真实凭据；stub 请求记录脱敏（Authorization 仅记录 scheme、data URL 占位）。
- 用法与选项：

```powershell
node scripts\tests\skydive\stub-frame-push.mjs --out "$env:TEMP\skydive-stub-frame-push"
node scripts\tests\skydive\stub-frame-push.mjs --frame-push off --out "$env:TEMP\skydive-stub-frame-push-off"
node scripts\tests\skydive\stub-frame-push.mjs --frame-push latest --out "$env:TEMP\skydive-stub-frame-push-latest"
# options: --out <dir> --cdp-port 9333 --host-exe <path> --go-exe go
#          --frame-push off|latest|window (default window)
#          --frame-push-window-ms 3000 --frame-push-max-frames 3
```

- 证据（`--out`）：`stub-frame-push-summary.json`（checks、framePush 配置、host result/metrics、fixture state、cleanup）、`stub-requests.json`（脱敏请求记录）、`host-result.json`、`run.log`、`consent.json`、`fixture-state.json` 与进程日志。退出码 0 仅当场景与清理检查全部通过；证据位于仓库外（不提交）。
- 清理：`stub-frame-push.mjs` 从 `lib/harness.mjs` 导入 `splitUnrelatedNpmMcpProcesses`，把全局安装的无关 npm `open-computer-use.exe mcp` 进程从 `remainingNewProcesses` 中分离（**绝不杀死**），记录 `remainingUnrelatedNpmMcpProcesses`，`cleanupOk` 仅检查本测试自有进程。
- 实测（仓库外 OS 临时目录 `skydive-test/`，不提交；2026-12-22 23:40 追加）：`frame-push-window-final2-20261222-233751` `passed=true`、`failedChecks=[]`（window 3000ms/3 帧；usage `turnsStarted=1`/`turnsCompleted=1`/`providerSteps=2`/`imagesRequested=2`/`imagesReceived=6`；`remainingNewProcesses=[]`、清理 OK）；`frame-push-off-final2-20261222-232744` `passed=true`（0 图片请求/0 图片部分；清理 OK）；`frame-push-latest-final-20261222-232627` `passed=true`（2 次图片请求/2 帧；清理 OK）；回归 `stub-batch-actions-final2-20261222-232835` `passed=true`（`turnsStarted=1`/`turnsCompleted=1`/`providerSteps=2`；清理 OK）。首次 `frame-push-off-final-20261222-232627` 仅 `cleanupOk` 失败（无关 npm MCP 进程 pid 49920 中途出现，产品检查通过），修复 harness 过滤后重跑通过；首次 `stub-batch-actions-final-20261222-232809` 因原生采集授权对话框竞态报 `runtime/media_start_failed`（`media/denied`），重试通过（非产品缺陷）。无真实模型 E2E（`OCU_MODEL_API_KEY` 缺失；未用真实 API key、无真实 provider 网络调用）。此前 2026-12-22 早期证据 `frame-push-window-run4`/`frame-push-off-run1`/`frame-push-latest-run1` 保留为历史记录。
- 限制：仅 host 编排（runtime 不推送、无 runtime `VideoSampler`/动作窗口提速/`media.configure` 采样字段）；仅半双工（无 L2 原生全双工/流式输入）；去重仅单次响应内；`window` 默认 3 帧（最多 8），100% 缩放下 3 帧约 550KB 且字节可能较大；无真实模型网络 E2E。详见 `docs/histories/2026-12/20261222-1205-skydive-half-duplex-frame-push.md` 与 `docs/histories/2026-12/20261222-2340-skydive-half-duplex-real-e2e.md`。

- 2026-12-22 23:45 真实设备套件复跑（无代码改动；重建 ignored host 可执行文件）：`real-frame-push-window-20261222-234306`（本脚本 window 模式，`passed=true`、`failedChecks=[]`、window 3000ms/3 帧、`imagesRequested=2`/`imagesReceived=6`、清理 OK）、`real-batch-20261222-234306`（`stub-batch-actions.mjs`，`passed=true`）、`real-actions-text-20261222-234359`（`actions-text.mjs`，`passed=true`）、`real-overlay-reply-20261222-234359`（`overlay-reply.mjs`，`passed=true`）；证据在仓库外 `skydive-test/`、不提交；无真实模型 E2E（`OCU_MODEL_API_KEY` 缺失）、无真实 provider 网络调用。详见 `docs/histories/2026-12/20261222-2345-skydive-real-e2e-suite.md`。

- 2026-12-23 00:05：real-model 脚本与 host 默认模型改为 `subq-savant-1.4-free`（`real-model.mjs`/`real-model-overlay-reply.mjs` 默认 `model`、`agentopenai.DefaultModel` 与本节默认模型文案同步；OpenCode Go key 仅本地持久化于仓库外 auth 文件、不入 git，未写入证据/日志）。真实模型 E2E（本地 auth 文件 + 默认模型，证据仓库外 `skydive-test/`、不提交）：`real-model-subq-key-20261223-000045` `passed=true`、`failedChecks=[]`，host result `model=subq-savant-1.4-free`/`provider=opencode-go`/`ok=true`，`providerSteps=2`/`imagesRequested=2`/`imagesReceived=2`/`actionsSubmitted=1`/`consentsRequested=1`，点击 Verify Click 一次、确认对话框已应答、清理 OK、证据无密钥；`real-model-overlay-reply.mjs`（同本地 auth 文件与默认模型）`real-overlay-reply-subq-key-20261223-000439` `passed=true failedChecks=[]`，`user_reply` 中断路径（`turn_superseded`/`new_input_interrupt`）与清理 OK、证据无密钥。限制：本地 auth 文件未备份；`subq-savant-1.4-free` 返回加密 reasoning（思维摘要文本仍不可用）；无全双工真实 provider 测试。详见 `docs/histories/2026-12/20261223-0005-skydive-local-key-default-model.md`。

### 日常试用（文本模式）与 `daily-use.mjs`（2026-12-23）

`--mode native` 使用本地模拟模型，验证主屏截图、未固定窗口、真实指针点击、输入框文本和一次 Enter；坐标来自测试窗口，不能据此证明模型视觉定位准确。`--mode taskbar` 需要主屏 Windows 底部任务栏已开启自动隐藏；只最小化测试窗口，检查悬停后新帧与唯一图标、点击后前台身份。不修改系统设置。两者都需要独占桌面，不要同时操作键鼠，输出目录使用 `--out` 指向仓库外新的临时目录。

`node scripts/tests/skydive/daily-use.mjs --mode enter` 在独占桌面的 WPF 测试输入框发送省略快照 ID 的 `set_value` + `press_key` 批次。写入时在前方插入控件，验证焦点框收到且仅收到一次 Enter。可设置 `OCU_DAILY_ACTION_TIMING=1` 查看 `runtime.stderr.log` 中 `enter_reindexed` 和耗时。

`node scripts/tests/skydive/daily-use.mjs --mode inspect` 用本地 stub、`latest` 自动帧和关闭推理的请求，验证未绑定桌面 → `observe_window` → 读取控件 → 只点击一次测试按钮。使用独占桌面，不操作其他窗口。区别于 `desktop`，首次窗口选择不注入任何输入，也不创建 runtime 自动绑定。

`node scripts/tests/skydive/daily-use.mjs --mode desktop` 在独占 Windows 桌面启动本地 stub、未绑定的交互 host 和 WPF 测试窗口。**会真实移动指针并点击**，运行时请勿操作桌面。只在前台 HWND 和边界与测试窗口一致时发出首次点击；要求同前台复用、随后窗口观察与 `verifyButton` 对应，再检查标题变化、点击标记及恰好一次按钮事件。与固定窗口的 `stub` / `real` 不同，此模式检验桌面到窗口的切换，不向外部模型发送桌面内容。

- **启动器（非测试）**：`node scripts/skydive-daily.mjs` 或 `npm run skydive:daily -- [options]` 是本机内部日常入口（不是本测试套件的一部分）：复用已有 runtime 或启动自有 `runtime serve`，以 UI-only（`OCU_ELECTRON_UI_ONLY=1`）+ `OCU_DAILY_ENABLED=1` 启动 Electron 日常面板，不创建 fixture/`protected-targets`/dialog driver，仅清理自有 runtime/Electron。使用与限制见 `docs/design-docs/skydive-realtime/24-daily-use.md`。
- **`daily-use.mjs`**（`runtime serve` + WPF fixture + UI-only Electron 日常面板 + `skydive-agent-host --interactive`）：`--mode stub`（默认；无真实 key，两个顺序任务 `DAILY_STUB_ONE_OK`/`DAILY_STUB_TWO_OK`，验证日常面板、host 行协议、跨任务复用 host/session/media 与单次采集授权）；`--mode real`（使用本地持久化 OpenCode Go auth key 与默认模型 `deepseek-v4.1-flash`，执行只读前台窗口标题任务；凭据仅经子进程 env、不写日志/证据）。

```powershell
node scripts\tests\skydive\daily-use.mjs --mode stub --out "$env:TEMP\skydive-daily-stub"
node scripts\tests\skydive\daily-use.mjs --mode real --out "$env:TEMP\skydive-daily-real"
# options: --out <dir> --cdp-port 9333 --host-exe <path> --mode stub|real
#          --task <text> --instructions <text> --model <id> --provider <id>
#          --api-endpoint <url> --max-steps <n> --host-timeout-ms <n>
```

- 证据（仓库外 `skydive-test/`，不提交；仅相对名）：`daily-use-stub-20261223-003032`（`passed=true`、`failedChecks=[]`；`dailyPanelVisible`/`firstResultOk`/`secondResultOk`/`stubRequestsTwo`/`consentDriverZero`/`capabilitiesTextMode`/`hostStillRunning`/`ownedHostStarted`/`cleanupOk`/`stubClosed` 全 true；清理无残留）、`daily-use-real-20261223-003058`（`passed=true`；结果 `OCU Daily Use Fixture`；能力 `opencode-go / subq-savant-1.4-free` 文本模式；consent driver 0；清理 OK；证据无密钥）、`real-model-regression-20261223-003147`（既有一次性 `real-model.mjs` 回归 `passed=true`）、`daily-launcher-20261223-003136`（启动器启动 runtime+Electron、强杀 Electron 后停自有 runtime、endpoint 不存在、无残留；smoke 退出码 1 为强制 taskkill 预期）。
- 限制：仅文本模式，无全双工/语音/直接音轨输入；无打包/签名/设置 UI（env/CLI 覆盖）；首次任务弹原生采集授权（每 host 一次，host 退出重启后再授权）；真实日常测试为只读标题任务（未覆盖受保护目标确认）；`subq-savant-1.4-free` 返回加密 reasoning，思维摘要文本不可用；交互式 CI 未建立。详见 `docs/histories/2026-12/20261223-0035-skydive-daily-use-text-mode.md`。

### 长流程真实模型 E2E（`long-flow-real.mjs`，2026-12-24）

- **fixture**：`fixtures/long-flow-fixture.ps1` 是确定性多面板 WPF fixture（窗口内错误/确认覆盖层与状态 JSON），三个场景均要求“先走错误/错误提交路径 → 关闭提示 → 依据历史截图/动作结果与一次性验证码改走正确流程 → SUCCESS”：
  - `wrong-path-recovery`：点击 Start Fast Flow 触发错误 → Close Notice → Prepare Recovery → 读取并输入 4 位码 `4827` → Finish Recovery；
  - `validation-recovery`：直接提交预填 `0000` → 错误提示显示正确码 `SAI-274` → Close Notice → 修改输入为 `SAI-274` → 重新提交；
  - `multi-step-memory`：点击 Wrong Next 触发错误 → Close Notice → 记住第 1 页一次性码 `K7Q2`（后续页不再显示）→ Next → 选择 Option B → 输入记住的码 → Submit → Confirm Submit。
  - `double-click-chord`：单击 Paint App 图标只会选中，必须一次 `double_click`/clickCount:2 真正双击打开；打开后窗口捕获 `Ctrl+Alt+K` 组合键；验证双击、组合键与 `screenSummary` 历史摘要。
- **runner**：`node scripts/tests/skydive/long-flow-real.mjs [--scenario all|wrong-path-recovery|validation-recovery|multi-step-memory|double-click-chord] [--out <dir>] [--cdp-port 9510] [--model deepseek-v4.1-flash] [--provider opencode-go] [--max-steps 30] [--host-timeout-ms 600000] [--safety-guards on|off] [--keep-open]`。默认 `safetyGuards=off`（用于验证无守卫快速路径与长流程错误恢复）；凭据只从 `OCU_MODEL_API_KEY` 或 `~/.local/share/opencode/auth.json` 读取并仅经子进程 env 传递，不打印、不写入证据；逐场景隔离 `APPDATA`，验证 fixture 最终状态与 `summary.json`（并检查 `screen_summary_chars` 至少记录一次摘要）。清理仅统计本测试自有进程，运行中由 OpenCode 环境新拉起的无关 npm `open-computer-use.exe mcp` 进程只记录为 `remainingUnrelatedNpmMcpProcessPids`、绝不杀死或计为泄漏。
- **最终真实模型证据**（仓库外 `%TEMP%\opencode\long-flow-real\final-all-new-002`，不提交）：`--scenario all` `passed=true`、`errors=[]`、总耗时 313109ms（`opencode-go / deepseek-v4.1-flash`，`safetyGuards=off`）：`wrong-path-recovery` 8 model steps / 6 summary steps（`fastPathClicks=1`、`codeInputMatches=true`、`stepCount=6`）；`validation-recovery` 9 / 6（`attempts=2`、`overlayClosedCount=1`、`stepCount=5`）；`multi-step-memory` 11 / 6（`wrongNextClicks=1`、`selectedOption=B`、`submittedCode=K7Q2`、`confirmClicks=1`、`stepCount=8`）；`double-click-chord` 3 / 2（`tileClicks=2`、`doubleClicks=1`、`launched=true`、`chordOk=true`，实际动作为 `clickCount:2` 单动作双击与 `press_key key:ctrl+alt+k`）；四场景 SUCCESS 且 `cleanupOk=true`。同时验证了 `screenSummary` 注入/历史（模型遗漏时元数据兜底）、`double_click` 归一化、组合键注入与 `win+s` 提示；此前 `final-all-005`/`final-all-new-001` 证据保留为历史记录。
