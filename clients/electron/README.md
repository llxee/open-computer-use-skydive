# Skydive Electron reference host (v0.1 control plane)

Thin vanilla ESM Electron host for the Skydive realtime MVP. The main process owns runtime
endpoint discovery, authenticated named-pipe `hello` connections for both `controller` and `ui`
roles, fixed whitelisted signaling IPC, native main-process dialogs for capture consent and
protected-target confirmation, and the visible capture indicator. The renderer uses native
`RTCPeerConnection`/DataChannel/`<video>` only and drives the v0.1 control-plane methods over
`ocu.control`.

This slice implements the control-plane surface; it does **not** verify real capture/helper media,
real H.264 decode/playback, S1 candidate policy, or S2 helper media. Do not treat the UI as
evidence that real media works.

## Current status

The main process reads `%LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json`, validates its JSON
fields and `protocolVersion: "0.1"`, and opens one named-pipe connection per role (`controller` and
`ui`) using Node's built-in `net` module. Each pipe sends a bounded JSON-RPC 2.0 line with a first
`hello` request:

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "hello",
  "params": {
    "token": "<endpoint token>",
    "role": "controller|ui",
    "clientName": "Electron app",
    "protocolVersion": "0.1"
  }
}
```

The token is forwarded verbatim from the validated endpoint file (minimum 32 UTF-8 bytes, bounded
length, no control characters), and is never exposed to the renderer or logged. Endpoint validation
requires `pipeName`, `protocolVersion: "0.1"`, `token`, and a positive integer `runtimePid`; pipe
names are restricted to the `\\.\pipe\` namespace. Incoming pipe data is parsed as strict UTF-8
JSON-RPC lines with a 64 KiB per-frame bound and a 16 KiB endpoint file bound. A named-pipe
handshake succeeds only when the response is a matching JSON-RPC result with
`protocolVersion: "0.1"`, the requested `role`, and a positive integer `runtimePid`.

Failed or missing endpoints and dropped connections are retried with one bounded, stoppable timer
(2 second interval, at most 15 attempts per role, reset after a successful `hello`). Timers and
sockets are cleared/destroyed on `before-quit`, and closing the main window also closes both pipes
and destroys the capture indicator.

### Controller pipe (`controller` role)

After `hello`, the controller pipe has a bounded request/response layer with incrementing JSON-RPC
ids starting at `2`, serialized writes per pipe, per-request timeouts, and cleared pending requests
on pipe loss or shutdown. Only whitelisted fixed methods can be sent by main:

- `webrtc.createOffer {offerSdp}` → validated `{connectionId, answerSdp, expiresAt}`, exposed to the
  renderer only through the fixed `skydive:webrtc:create-offer` IPC.
- `webrtc.close {connectionId}` → validated `{}`, exposed only through the fixed
  `skydive:webrtc:close` IPC (used best-effort when the renderer closes negotiation).
- `runtime.state {}` → sanitized summary attached to `getStatus()` output as `runtimeState`
  (token/pipe values and raw errors are never returned).

Unknown or invalid results resolve as sanitized errors; no generic pipe-call IPC exists.
Runtime→controller notifications are validated; `webrtc.ice {connectionId, candidate}` is sanitized
and forwarded to the renderer over the fixed `skydive:webrtc:ice` event channel. Non-trickle
offer/answer remains the primary path; forwarded candidates are applied best-effort when possible.

### UI pipe (`ui` role) and native dialogs

The independent `ui` connection receives runtime→ui notifications only for dialogs; it is never
reachable from the renderer.

- `ui.captureConsent {requestId, sessionId, epoch, scope, message}` opens a native modal
  `dialog.showMessageBox` parented to the main window. Buttons are exactly **允许采集 / 拒绝**
  (closing the dialog maps to deny). The main process replies with `ui.decision {requestId,
  decision: "allow"|"deny"|"cancel"}` on the same authenticated `ui` pipe; response/error handling
  is tolerant and never crashes the host.
- `ui.confirm {requestId, consentId, actionId, summary, target, impactPreview, expiresAt}` opens a
  native modal dialog with buttons exactly **允许一次 / 拒绝** (closing maps to deny). Expired
  challenges are answered with `cancel` without showing a dialog. `consentId` is never sent to or
  displayed by the renderer and is not logged. `ui.decision` replies carry only `requestId` and
  `decision`.
- Duplicate `requestId` notifications are ignored; prompts are serialized through one modal queue.
  If the `ui` pipe disconnects, fails, or the app shuts down, pending prompts are abandoned without
  retry and late dialog results never send an approval. Malformed requests are denied safely.
- **UI-only mode for an external controller host:** setting `OCU_ELECTRON_UI_ONLY=1` before launch
  makes main connect only the `ui` role (controller pipe and renderer negotiation are skipped). The
  default remains controller + `ui`. This lets a trusted external controller host (for example
  `apps/OpenComputerUseWindows/cmd/skydive-agent-host` in the real-model E2E) own the session while
  this app still presents the native capture-consent and protected-target confirm dialogs and
  prepares the content-protected status card/indicator before capture. On 2026-12-20 this mode
  also handled the capture-consent dialog for a real-model read-only Windows Settings WiFi lookup
  (no clicks/input; clean teardown; the Settings window was left open).

### Renderer-readable IPC and preload whitelist

The preload stays `.cjs` (sandboxed preloads do not support ESM) and exposes only fixed methods on
`window.skydiveHost`:

- `getStatus()` → host status including `connection`, fixed `reason`/`detail`, reported `media`
  state, and sanitized `runtimeState` when available.
- `createWebRTCOffer(offerSdp)` → fixed offer/answer bridge.
- `closeWebRTCConnection(connectionId)` → fixed `webrtc.close` bridge.
- `reportMediaState({state})` → validated state in `stopped|starting|streaming|degraded`; controls
  only the visible capture indicator and main-window title hint. It does not participate in capture
  authorization or `CaptureGrant`.
- `onStatus(callback)` and `onIceCandidate(callback)` → subscriptions to fixed main-process events
  (returning an unsubscribe function).

There is no generic `invoke`, `ipcRenderer`, token, pipe path, endpoint file, or Node API exposed.

### Capture indicator

When the renderer reports media state `streaming`, main opens a local frameless, `alwaysOnTop`,
`skipTaskbar`, non-focusable window from `src/indicator/indicator.html` (+ `indicator.js`/`.css`)
showing a red dot and “正在采集主显示器”, and updates the main-window title. Any non-streaming state,
session end, negotiation close, DataChannel close, or main-window close hides and destroys the
indicator and restores the title. The indicator uses `contextIsolation: true`,
`nodeIntegration: false`, `sandbox: true`, no preload, and a strict CSP.

### Status card (MR-4 reference surface)

A compact, optional, always-on-top status card can be toggled from the Host status panel
(`#status-card-toggle`, English label “Show/Hide status card”). It is created lazily by main only
after the renderer explicitly requests it (`skydive:status-card:show`); existing negotiation/session
flows never auto-open it. Preload whitelist additions:

- `showStatusCard()` / `hideStatusCard()` → lazily create/load + `showInactive()` or destroy the card
  window (`{ok, visible, exclusionStatus}` result; failures fail closed).
- `getStatusCard()` → `{ok, visible, snapshot, exclusionStatus}`.
- `updateStatusCard(payload)` → narrow renderer telemetry only: `{telemetry: {requested?, actual?}}`
  with bounded scale/fps numbers. Unknown or unauthorized fields (runtime status/encoder/media,
  agent status/model, connection, exclusion, secrets) reject the whole update; main derives and owns
  those domains and always overlays `reportedMediaState` including `unavailable`.

The card window (`src/card/status-card.html`, `.js`, `.css`, preload `status-card-preload.cjs`) is
frameless, `alwaysOnTop`, `skipTaskbar`, `focusable: false`, `show: false` until requested, and uses
`setFocusable(false)`, `setIgnoreMouseEvents(true)`, `setContentProtection(true)`, and
`showInactive()`. Its sandboxed preload exposes only `skydiveStatusCard.getSnapshot()` and
`onSnapshot(callback)` (read-only; no controls, no Node API, no approve/deny/update bridge). Its
strict CSP allows only local scripts/styles and no network access.

`src/card/status-model.mjs` is a pure ESM (DOM/Electron-free) module that builds/normalizes/redacts a
versioned `StatusSnapshot` (`schemaVersion: 2`, `generatedAt`, `runtime`, `agent`, `connection`,
`exclusion`) using an allowlist only: forbidden/sensitive fields (tokens, secrets, prompts, page
text, action text) are never copied, secret-like display strings are redacted, and all
strings/numbers are bounded. Main owns runtime/agent/connection/exclusion status (derived from
trusted main state, backend events, and validated `runtime.state`), overlays media including
`unavailable`, and pushes updates to the card through a ≤5Hz coalescer; the card validates each
snapshot before rendering status labels. Without an agent backend the agent domain reports
`unconfigured` rather than fake LLM activity.

**Pre-capture coordination and fail-closed exclusion:** main pre-creates the hidden, content-protected
status card before capture authorization/start (capture consent, indicator preparation, and
`starting`/`streaming` media reports). If show is requested while capture is active and the card was
not already created/protected before capture, show is rejected/deferred with explicit
`exclusion.status: "pending"` instead of lazily painting a new window into WGC frames. If
`setContentProtection(true)` throws at create or show time, the card is destroyed and never shown;
the result and snapshot report `exclusion.status: "failed"`. `exclusion.status` values are
`unavailable`, `pending`, `ready`, and `failed`, and are labelled in the card UI. Real-device pixel sampling on 2026-12-20 verified that native dialogs and the capture indicator are
excluded from the primary-monitor video (`dialogInVideo=false`, `indicatorExcludedFromVideo=true`)
and that capture pauses while the dialog is held. The status card was pre-created hidden/protected
during capture, but showing the status card while streaming and sampling its own pixels has **not**
been run; its WGC pixel exclusion remains unverified.

### LLM overlays (H-9 status, H-10 communication)

On 2026-12-20 the reference host added two main-process-owned, additive LLM overlay surfaces
driven only from the trusted `ui` pipe (renderer cannot create or forge them):

- **Status overlay (`llm-status-overlay`, H-9):** created lazily on validated
  `ui.overlayStatus` notifications (`phase` plus optional `thinkingSummary`); the model shows
  the exact labels **等待FT** (`waiting_ft`), **思考中** (`thinking`) and **设计动作中**
  (`designing_action`), with an optional bounded (≤120 chars), redacted “思维缩略” summary only in
  the `thinking` phase. `src/overlay/llm-status-model.mjs` validates/normalizes payloads, drops
  summaries outside `thinking`, and rejects/strips unknown or unsafe content; empty/terminal
  states hide the overlay. Window: frameless, `alwaysOnTop`, `skipTaskbar`, non-focusable,
  `setIgnoreMouseEvents(true)`, local-only HTML/CSS/JS under strict CSP, content protection
  (`setContentProtection(true)`) with hide/fail-closed if protection fails; destroyed on session
  end/quit.
- **Message overlay + reply panel (`llm-message-overlay`, `llm-message-reply`, H-10):** validated
  `ui.overlayMessage` payloads render bounded plain text (≤500 chars, ≤8 simple graphics,
  TTL 500–60000 ms default 8000 ms, labels ≤120 chars, anchored `snapshotId`/`elementIndex` or
  bounded window/screen coordinates) as safe text/vector shapes only (no HTML/script/URL/image
  execution; coordinates/element indices bounded by `llm-message-model.mjs`). The passive message
  overlay is non-focusable, click-through and content-protected; the separate explicit reply
  panel contains fixed quick-reply buttons (**确认/知道了** `ack`, **忽略/关闭** `ignore`, **停止**
  `stop`, **需要澄清** `clarify`) plus a bounded text reply field. Submitting sends a validated
  `ui.overlayReply {requestId, ...}` request on the trusted `ui` pipe only; replies never flow to
  native consent/confirm dialogs or auto-approve protected actions. Message overlay/reply panel
  are hidden on TTL/turn/session end or quit; own overlays fail closed if content protection is
  unavailable. **Follow-up (2026-12-20, static/unit only):** validated `ui.overlayMessage` clear
  payloads continue to clear/hide the displayed model message overlay and reply panel (covered by
  `scripts/node-repl/llm-message-overlay.test.mjs`). The model-side path is now wired too:
  `show_overlay` accepts optional boolean `clear` (clear-only; mixing with message/graphics or
  `clear:false` without a body is rejected), the adapter sends the exact runtime params
  `{"version":1,"clear":true}` and maps the result to `status=cleared` with a note that clearing
  does not confirm the user read, understood, agreed or replied (zero delivery maps to
  `overlay/ui_unavailable`; clear result must carry no id). Limits: no id/revision
  replacement/update and no idempotency-key/digest dedupe (each show replaces the single latest
  message; clear carries no id); Electron sources were not changed and no Electron/WGC/real-model
  E2E was rerun after this follow-up (earlier overlay evidence predates it). H-9's
  `--thinking-summary off` toggle is host CLI-only (no runtime capability/UI setting); the existing
  overlay E2E evidence also predates that toggle.
- **Revision/update/idempotency follow-up (2026-12-20, static/unit only):** `show_overlay` /
  `overlay.show` now accept optional `id` (1..64 chars `[A-Za-z0-9._-]`, reserved `ovl-` prefix
  rejected), `revision` (1..1,000,000, requires `id`) and `idempotencyKey` (1..64 chars
  `[A-Za-z0-9._:-]`); clear still rejects those fields and keeps its exact result/notification.
  The runtime keeps turn/session-scoped in-memory state (bounded 32-id FIFO revision table and
  64-key FIFO idempotency cache with a 10-minute TTL; only digests and safe result metadata, no
  message/graphics text), resets it at turn/session end, updates the single displayed message in
  place, returns `duplicate:true` on idempotent replay without a new notification/seq, and returns
  `overlay/revision_conflict`/`overlay/idempotency_conflict` with bounded `currentRevision` on
  conflicts. Capabilities add `messageId`/`messageRevision`/`messageIdempotency`/
  `maxMessageIdChars:64`/`maxMessageRevision:1000000`/`maxIdempotencyKeyChars:64`/
  `maxTrackedMessages:32`. In Electron, `llm-message-model.mjs` accepts an optional integer
  `revision` (1..1,000,000) only with a valid non-empty `id`, rejects revision on clear and still
  rejects unknown fields/`idempotencyKey`, normalizes an omitted revision to `null`, and `main.js`
  includes revision in the hide-timer identity; seq monotonicity and single-message replacement are
  unchanged; `scripts/node-repl/llm-message-overlay.test.mjs` has 10 tests. Limits: no Electron/WGC/
  real-model E2E was run after this change; state resets at turn end and is lost on runtime restart
  or cache eviction/expiry; clear remains untargeted by id/revision (result has no id), multi-message
  stacking, automatic turn-end display clear, and reply-panel/message-id correlation are deferred;
  the previous Electron closed validator would reject revision until updated. See
  `docs/histories/2026-12/20261220-2359-skydive-h10-overlay-revision-idempotency.md`.

Window presentation load-ready fix (2026-12-20, hardened): `trackWebContentsLoad(win)` is attached
before `loadFile()` and sets `win.__ocuLoadFinished = false`, flipping it to `true` on
`did-finish-load`; `waitForWebContentsLoad(win, onLoaded, onFailed)` checks that flag and waits on
`did-finish-load`/`did-fail-load` while pending. It is applied to the status overlay, message overlay
and reply panel. Electron can report `isLoading() === false` (and even a non-empty URL) during the
navigation-start gap after `loadFile()`; the earlier `isLoading() || !getURL()` heuristic still left
an intermittent hidden reply window, so the pre-attached flag removes that race. After the hardened
fix `overlay-reply.mjs` passed four consecutive runs.

Real-device evidence (`real-overlay-20261220-054924`, 2026-12-20): CDP observed the status overlay
text transitions `思考中→请求图片→等待FT→设计动作中`, the message overlay showed
`H-10 overlay OK` plus target/box labels and reply-panel controls; host `ok`/`done`, 2 provider
steps, `imagesReceived=1`, turn 15.66s.

Durable overlay tests (2026-12-20): `scripts/tests/skydive/overlay-reply.mjs` clicks the real
visible reply panel via CDP (quick ack, text `reply text OK`, quick stop, quick ignore) and
verifies `notifications/user_reply` forwarding (`version=1`/`source=overlay`/`seq>0`, no
consent/decision notifications, ignore hides both overlays and cleans up). Readiness waits for
`document.documentElement.dataset.surface === 'llm-message-reply'` plus enabled controls, and OS
window visibility is checked via `harness.getWindows` (visible title `回复模型`) rather than CDP
`document.visibilityState`, because a transparent always-on-top message overlay can make Chromium
report `hidden` while the Windows reply window is actually `visible=true`; final ignore checks no
visible `回复模型`/`模型消息` windows remain. After the load-tracking hardening it passed 4
consecutive runs (`overlay-reply-2026-12-19T23-24-06-469Z`, `...23-24-18-343Z`, `...23-24-30-369Z`,
`...23-24-42-116Z`).
`scripts/tests/skydive/overlay-exclusion.mjs` with `windows/compare-jpeg-region.ps1` waits for the
renderer `dataset.surface` and verifies real WGC image-tap 1280x800 frames while the status overlay
(`思考中`) and message overlay bubble are visible: changed pixels in the corresponding regions are
identical to the bright WPF fixture baseline (`avgChannelDiff=0`, `changedPct=0`; evidence
`overlay-exclusion-2026-12-19T23-26-00-498Z`, earlier `...22-54-29-570Z`), closing the status/message
overlay pixel-exclusion gap.
`scripts/tests/skydive/real-model-overlay-reply.mjs` drives the real model (DeepSeek V4.1 Flash via
OpenCode Go) with `show_overlay`, clicks the visible reply panel to send `ACK_RECEIVED`, and verifies
runtime `notifications/user_reply` → host `EVENT user_reply kind=text`/`EVENT turn_superseded` → new
turn finishing with `ACK_RECEIVED` (`passed=true failedChecks=[]`,
`turnsStarted=2`/`turnsCompleted=1`/`turnsSuperseded=1`/`providerSteps=6`/`consentsRequested=0`,
evidence `real-overlay-reply-2026-12-19T23-25-19-589Z`), closing the default host reply-interrupt
routing gap from the UI through the controller host to the backend.

Limitations: the host standard queue/non-interrupt reply policy is not separately tested (the
default interrupt path is); the model repeated `show_overlay` several times after the interruption
before finishing (behavior observation; optional prompt tightening); element anchors currently use
the element center fallback; one unrelated chord run had model-generated malformed `show_overlay`
arguments surface as `provider_error` (robustness test gap); own-overlay pixel exclusion is now
verified for every implemented surface (capture indicator, status card, LLM status/message/reply
overlays, agent cursor, annotation, stop pill) in real WGC image-tap sampling
(`overlay-exclusion-2026-12-20T09-37-42-966Z`, 36/36 checks, zero region diff), so
`media.images.tap.overlayExclusion` is `partial` rather than `unverified`; the runtime limitation
code `overlay_exclusion_unverified` is kept for compatibility with an updated message describing
the verified matrix and residual gaps (cursor motion is sampled at renderer geometry level but WGC
pixel exclusion is still verified only at the final resting position, not mid-animation; the stop
pill's real mouse hit-testing/non-activation is verified on this desktop with an unchanged
foreground window; fail-closed protection failure paths now have injection unit tests;
multi-monitor/mixed-DPI is out of scope, native consent/confirm dialogs are shown while capture is
paused); `internal/overlay` remains a static domain package (Win32 helper
rendering/IPC not wired; these reference-host windows are the current implementation).

### Agent cursor, annotation overlay and stop pill (H-8)

The host also owns the H-8 agent overlay surfaces, driven only by validated `ui` pipe
notifications (validated in `src/overlay/agent-overlay-model.mjs`):

- **Agent overlay (`agent-overlay`):** one lazily created full-screen transparent window over the
  primary display renders the bounded agent cursor arrow (`ui.agentCursor` with `moving` /
  `visible` / `hidden` states and a local CSS transition of at most 60 s) and the safe vector
  annotation layer (`ui.overlayAnnotation`: up to 8 graphics of
  rect/line/arrow/circle/ellipse/text/label/polyline/brush anchored absolutely by `windowPoint` or
  `screen`, bounded text/point counts). Physical screen pixels map to overlay-local CSS pixels
  through `window.screenX`/`screenY` + `devicePixelRatio` (same approach as the message overlay
  element-frame mapping); positions are clamped into the viewport and fully offscreen geometry is
  ignored (primary display only in v0). The window is `alwaysOnTop` floating, `skipTaskbar`,
  non-focusable, click-through (`setIgnoreMouseEvents(true)`) and content-protected fail-closed.
- **Stop pill (`stop-pill`):** a small always-on-top window above the capture indicator, shown only
  while `ui.chrome.stop.visible` is true. It is the only mouse-enabled own overlay: non-focusable
  (`showInactive()`, no `focus()` call), content-protected fail-closed, and its single button sends
  exactly one `ui.stop {version:1}` request over the trusted `ui` pipe (disabled while pending). The
  pill hides only after `{ok:true, version:1}`; failures keep it visible with a bounded status.

Both windows use sandboxed preloads that expose read-only subscriptions only (the pill additionally
exposes the fixed `stop()` invoke), strict-CSP local pages and no remote assets. Cursor and
annotation sequence numbers are strictly increasing per stream; stale/duplicate payloads are
dropped. Real WGC pixel-exclusion sampling for these surfaces passed in the final rerun
`overlay-exclusion-2026-12-20T09-37-42-966Z` (`PASSED=true`, 36/36 checks; zero region diff for
the agent cursor, annotation and stop pill regions; earlier `...08-16-34-467Z`, 31/31). The stop
pill was clicked with a real desktop mouse click through the runtime (`observe(desktop)` →
`actions.append` desktopPoint click → `actions.finish`, not a CDP click), and the foreground
window was unchanged before/after (`OCU Exclusion Probe`, same hwnd); media went
streaming→stopped. Cursor motion (`cursor.move`, `durationMs=800`) is sampled via CDP: 19 samples,
7 distinct intermediate positions, monotonic x/y progression, final position exactly the expected
overlay CSS `(1020,385)`; WGC pixel exclusion is still proven only at the final resting position,
not mid-animation. Content protection is centralized in `src/overlay/content-protection.mjs`
(`applyContentProtection`, used by main for agent-overlay and stop-pill creation/presentation);
`scripts/node-repl/content-protection.test.mjs` injects success, missing `setContentProtection`,
throwing `setContentProtection` and an injected protect failure, and asserts a failure never
reports ok (Node 24/24 pass).

## Renderer protocol coverage (`ocu.control` DataChannel)

- Native `RTCPeerConnection({iceServers: []})`, ordered/reliable `ocu.control` DataChannel
  (`ordered: true`, no `maxRetransmits`/`maxPacketLifeTime`), one `recvonly` video transceiver
  preferring H.264 when available, non-trickle offer/answer via `createWebRTCOffer`.
- Strict single-line LF-terminated JSON-RPC framing, UTF-8, 64 KiB outbound/inbound bound,
  monotonic IDs, per-request timeouts (including a long timeout for `media.start` while waiting on
  the native consent dialog), and ignored late responses after timeout.
- `initialize` with
  `capabilities.experimental["io.opencomputeruse/realtime/v1"] = {specVersion: "0.1"}` followed by
  `ping {}`; negotiated capabilities/limitations are rendered with explicit `available`/`degraded`/
  `unavailable` statuses and reasons (missing fields are shown as not reported/unavailable).
- Session: `session.start {commandId}` (fresh commandId per click), `session.state {}`,
  `session.stop {commandId}`; displays `sessionId`, `epoch`, `sessionRevision`, `phase`, `media`,
  `execution`, `control`, `reason`; dedupes `notifications/session.state` by `sessionRevision`.
- Execution control: `control.pause {commandId, reason}` and `control.stop {commandId, reason}`.
- Media: `media.start {commandId, scope: {kind: "primaryMonitor"}}` (no authorization fields;
  waiting text “等待主进程采集授权…” and clear `ocuCode`/`details` errors such as `media/denied`,
  `media/unavailable`, `helper/*`), `media.stop {commandId}`, `media.state {}`; renders
  `state`/`scope`/`captureBackend`/`encoder`/`requested`/`actual`/`droppedFrames`/`lastError`.
- Video: binds `event.streams[0]` from `ontrack` to `<video>`; reports `videoWidth`/`videoHeight`
  and `requestVideoFrameCallback` frame count/FPS (or dimensions-only fallback) only after actual
  frames/dimensions arrive; before a track arrives it shows an explicit waiting state rather than a
  fake “no frames” claim. `notifications/frame.meta` updates keyframe/PTS/geometry/interruption
  fields.
- Observation: `observe` with optional `windowId`/`maxElements`/`textLimit` (no `commandId`);
  renders snapshotId/revisions/window/pid/bounds/focusedSummary/selectedText/treeTruncated and the
  elements table (index/runtimeId/controlType/automationId/nameDigest/frame/windowHandle); stores
  the latest successful snapshotId/elements for action targets; errors display `ocuCode`/details.
- Actions: form for `click`, `type_text`, `press_key`, `set_value`, `scroll`, `wait` with target
  element index or window-local point bound to the current snapshotId (`wait` has no target) and
  materialized protocol defaults; queue UI with remove/clear and two submit modes (per-action
  single-line appends or one multiline NDJSON delta) using one open `streamId`; append sequence
  starts at `0`, `actions.finish {streamId, finalAppendSeq}` closes the stream,
  `session/backpressure` retries the exact same `appendSeq`/`delta` with bounded attempts, stream
  errors (`action/invalid_stream`, `action/stream_gap`, `action/stream_conflict`,
  `action/invalid_utf8`) show an error and reset local stream state. Action lines contain only
  `{type, target?, params}` — never `approved`/`consentId`/`token`/`commandId` — and are checked for
  lone surrogates, UTF-8 bounds, and 64 KiB line size.
  `notifications/action.accepted` and `notifications/action.result` populate a results table
  (`status`, `delivery`, `error`, `releasedHeldInputs`, `observationRevision`); results are never
  auto-retried or replayed. `actions.cancel {commandId, reason}` is also wired.
- Consent hint: `notifications/consent.required` only displays `actionId`, `summary`, `target`,
  `impactPreview`, `expiresAt` with the explicit note that the native main-process dialog is
  pending; there is no approve/reject control in the renderer and `consentId` is neither displayed
  nor sent.
- `notifications/cancelled`/`notifications/turn-ended` client notifications are not emitted by this
  UI; `session.stop`/`media.stop`/`actions.cancel`/`control.*` are the exposed controls.

## Provisional local Chromium settings

Before `app.whenReady()`, the main process sets these two Chromium switches in one commented block:

- `allow-loopback-in-peer-connection`
- `disable-features=WebRtcHideLocalIpsWithMdns`

They are provisional M0 same-machine loopback experiment settings pending S1 validation, not a
frozen ICE policy, and are not evidence of external-network isolation. The runtime's loopback-only
ICE filter is provisional as well. No STUN/TURN is configured. S1 must verify the allowed candidate
set, Chromium behavior, and absence of external traffic before any stronger claim.

## Layout

- `package.json` and `package-lock.json`: private ESM manifest and pinned Electron `45.7.0`
  dependency lock (no new dependencies were added).
- `src/main.js`: Electron main process, hardened windows, navigation/new-window blocking, permission
  denial, fixed status/offer/close/report-media IPC, controller+ui pipe handshakes, whitelisted pipe
  request layer, `webrtc.ice` forwarding, native dialogs, capture indicator, lifecycle cleanup.
- `src/preload.cjs`: sandbox-compatible CommonJS preload exposing only the fixed whitelist above.
- `src/indicator/indicator.html`, `indicator.js`, `indicator.css`: local-only capture indicator UI.
- `src/card/status-model.mjs`, `status-card.html`, `status-card.js`, `status-card.css`,
  `status-card-preload.cjs`: pure status snapshot model/coalescer and optional read-only status card.
- `src/overlay/llm-status-model.mjs`, `llm-message-model.mjs`, and the `llm-status-overlay.*`,
  `llm-message-overlay.*`, `llm-message-reply.*` HTML/CSS/JS/preload files: validated H-9 status
  overlay and H-10 message overlay + explicit reply panel (local-only, strict CSP, safe text/vector
  rendering, content-protected fail-closed windows).
- `src/overlay/agent-overlay-model.mjs`, `content-protection.mjs`, `agent-overlay.html/.css/.js`,
  `agent-overlay-preload.cjs`, `stop-pill.html/.css/.js`, `stop-pill-preload.cjs`: H-8 agent
  cursor + annotation overlay and the clickable stop pill (strict payload validation, safe SVG
  rendering, content-protected fail-closed windows).
- `src/renderer/index.html`: control-plane UI with a strict CSP meta tag and local module script.
- `src/renderer/renderer.js`: WebRTC/DataChannel protocol client, session/media/observe/action UI,
  notification rendering, and honest unverified-media state reporting.
- `src/renderer/styles.css`: local stylesheet (no inline styles or remote assets).

## Security baseline in this shell

- `contextIsolation: true`, `nodeIntegration: false`, `sandbox: true` for main and indicator windows
- `nodeIntegrationInWorker: false`, `nodeIntegrationInSubFrames: false`
- `webviewTag: false`, `webSecurity: true`, `allowRunningInsecureContent: false`
- Navigation, redirects, webview attachment, and new windows are denied in the main process for all
  web contents; all renderer permission requests/checks are denied
- Strict CSP: `default-src 'none'`, self-only scripts/styles/images, `media-src 'self' blob:` only
  for local MediaStream/video display, and `connect-src 'none'` with no remote origins
- Renderer and preload contain no token, endpoint file, pipe name/path, or raw pipe bridge
- Preload exposes only fixed whitelisted methods/events; there is no arbitrary runtime method
  channel and no renderer path to `ui.decision` or `ui.captureConsent`/`ui.confirm`
- Main validates offer/close/status inputs and returns only fixed sanitized error categories; native
  dialogs are parented to main and cannot be triggered by the renderer
- `reportMediaState` only drives the visible indicator/title hint; capture authorization is decided
  exclusively by the main-process `ui` pipe dialog and `ui.decision`

## Run command

Electron `45.7.0` is pinned in the manifest. The dependency is installed in this workspace. If a
fresh install cannot download the Electron binary, use a mirror before the first launch:

```powershell
$env:ELECTRON_MIRROR='https://npmmirror.com/mirrors/electron/'
node node_modules/electron/install.js
```

Then launch the host:

```powershell
npm --prefix clients/electron start
```

To run the reference host as a `ui`-only dialog/indicator shell for an external controller host
(used by `scripts/tests/skydive/real-model.mjs`):

```powershell
$env:OCU_ELECTRON_UI_ONLY='1'
npm --prefix clients/electron start
```

## Historical M0 loop verification (2026-12-16)

Earlier M0 verification, before this control-plane UI slice, launched Electron 45.7.0 with a local
`runtime serve` and observed via CDP:

- pipes: `Authenticated (controller + ui)`
- signaling: `Answer applied; peer connected`
- DataChannel: `open; initialize + ping ok`
- video track: `track negotiated, no frames (fake)`

That run proved only the M0 control loop against a fake track. The current expanded UI (native
dialogs, indicator, session/media/observe/actions flows, real frame counters) has **not** been
re-verified against a live runtime in this change; no real media or helper test was run.

## Not implemented / unverified

- Hardware H.264 MFT remains `degraded` (`hw_encoder_async_not_supported`); software H.264
  (`h264_sw`), WGC capture, real `<video>` playback, and no-media-on-disk checks are covered by
  real-device E2E runs (`e2e.mjs`, `actions-text.mjs`, `protected-negative.mjs`,
  `job-object-kill.mjs`, `grant-reuse.mjs`, `slow-uia.mjs`) on 2026-12-20.
- S1 candidate policy: RTC is loopback-only by user decision; strict proof of no external traffic
  is still not established (Chromium exposes local interface host candidates and binds wildcard
  UDP sockets; socket enumeration is evidence, not packet capture).
- Status card WGC pixel exclusion while shown during active capture has not been tested; native
  dialogs and the capture indicator were pixel-verified excluded.
- Real-model E2E (DeepSeek V4.1 Flash) on 2026-12-20 ran the Go agent backend/OpenAI-compatible
  provider through `cmd/skydive-agent-host` with this Electron app in `OCU_ELECTRON_UI_ONLY=1` mode:
  both native dialogs were answered, the protected fixture click delivered, and cleanup was clean.
  This host UI still has no model/provider configuration panel and does not render live agent
  status itself; those flows use the Go host/status model today.
- Windows overlay/input helper hooks, native helper Image Tap/chunked resource transport, and
  interactive CI are not wired in this reference host yet.
- **2026-12-20 addendum (H-9 thinking-summary runtime/UI toggle, static/unit only)**: The H-9
  thinking-summary display control is no longer host-CLI-only. `overlay/llm-status-model.mjs`
  exports frozen `LLM_THINKING_SUMMARY_POLICIES` (`auto`/`off`), strict
  `validateThinkingSummaryPolicy`, and pure `applyLlmThinkingSummaryPolicy` (returns a copy with
  `thinkingSummary: null` when `off`, leaves `auto` unchanged, returns `null` for invalid input;
  never invents or restores a summary); `describeLlmOverlayStatus` is unchanged and still shows the
  exact `思考中` label with an empty summary. `main.js` adds `ui.setThinkingSummary` to
  `UI_REQUEST_METHODS`, keeps the policy in memory (default `auto`, `runtimeSynced=false`),
  validates closed result/notification schemas with only the `thinking_summary_unavailable`
  allowlist, performs single-flight latest-wins sync on UI connect/policy change (5s timeout,
  failures mark `runtimeSynced=false` with no retry loop), handles `ui.overlayThinkingSummary`,
  filters `llmOverlayStatus` before dedupe/store/send, re-filters stored `llmOverlayPayload` and
  pushes the filtered payload immediately when switched `off`, and does not restore the old summary
  when switched back `auto` (only a next genuine runtime event can populate one). Trusted
  main-window IPC `skydive:thinking-summary:get/set/changed` accepts a boolean or exact
  `auto`/`off`; `preload.cjs` exposes only the narrow validated get/set/on-change API. The control
  renderer adds the "Thinking summary overlay" subpanel checkbox `thinking-summary-toggle`
  ("Show thinking summary (思维缩略)") and `thinking-summary-detail` with honest policy/runtime
  sync/not-synced/limitation text (disabled when the bridge is missing or a request is pending).
  `llm-status-overlay.html` remains read-only with no controls or inline scripts. Validation
  (implementation lane + orchestrator final settled-tree regression, static/unit only): the
  implementation lane ran `gofmt` clean, `go vet ./...`/`go build ./...` exit 0, targeted
  `go test ./internal/rtproto ./internal/runtimecmd ./cmd/skydive-agent-host` passed, and
  `node --check`/Node 121/121 passed. Final settled-tree regression (run by the orchestrator after
  the host limitation fix): 27 added/changed Go files `gofmt -l` clean; `go vet ./...` exit 0;
  `go build ./...` exit 0; `go test ./internal/... ./cmd/skydive-agent-host -count=1 -timeout 240s`
  all packages passed (`runtimecmd` 1.844s, host 0.074s); legacy `go test . -run TestLegacyMCP
  -count=1 -timeout 240s` passed (0.515s); `node --check src/main.js`, `src/preload.cjs`,
  `src/renderer/renderer.js` exit 0; `node --test scripts/node-repl/*.test.mjs` 121/121 passed;
  `git diff --check` exit 0. **No real desktop/Electron/WGC/real-model E2E was run**; no PC control;
  `runtime.ps1` unchanged and no dist rebuild.
  Limits: in-memory only (restart resets to `auto`; a reconnect re-syncs the local preference while
  the same Electron app lives; no disk user setting), last-write-wins with no multi-UI ownership or
  sequence, display-only gating that never changes provider/consent/input, runtime only emits the
  limitation on positive `off`, and the host only learns the runtime policy from successful
  `overlay.status` responses. See
  `docs/histories/2026-12/20261221-0010-skydive-h9-runtime-ui-thinking-summary-toggle.md`.

### 2026-12-21 addendum (real E2E; H-9 runtime sync fix)

Under explicit user authorization for real PC/E2E testing this phase, the H-9 runtime/UI thinking-summary sync was exercised against the real runtime, Electron, and WGC. **Real product bug fixed:** `sendUiThinkingSummaryRequest` in `src/main.js` returned the raw `sendPipeRequest` wrapper `{ok:true, value:validatedResult}`; `drainThinkingSummarySync` then read `response.policy` as `undefined`, corrupting runtime policy and rejecting every `applyLlmOverlayStatus`, so the H-9 runtime status overlay never displayed and sync appeared failed. It now returns `response.value || {ok:false, error:'invalid_result'}` on success while preserving failure responses; `scripts/node-repl/thinking-summary.test.mjs` adds a `response.value` regression assertion. No Go or `runtime.ps1` changes; the ignored dist executable was rebuilt from HEAD Go code earlier and used for host E2E.

New real E2E scripts (untracked, outside this host's source): `scripts/tests/skydive/overlay-contract.mjs` proves H-9 real Electron toggle/status overlay/off filtering/no restore/auto resume/off capability persisted across session restart, H-10 message overlay DOM/revision/idempotency/update/stale conflict/duplicate cache/clear, and H-8 runtime gate via real UI pipe fail-closed (`images/unavailable`) with recovery (`overlay-contract-run14`, `PASSED=true`, `failedChecks=[]`, `cleanupOk`); `stub-overlay-history.mjs` drives the real host/runtime/Electron overlays with a scripted stub LLM and verifies revision 1/duplicate/update revision 2/stale conflict/clear `status=cleared` (`stub-overlay-history-run3`, all 7 scripted steps). `request-close.mjs` proves real pending consent dialogs close on `ui.requestClosed` (cancel/session end), late decisions return `safety/consent_stale`, and pending `media.start` after session end is suppressed (`request-close-run2`). Evidence lives outside the repo under the OS temp test directory (relative names only). Validation: `node --check` main/preload/renderer exit 0, Node 121/121, Go vet/build exit 0 and full internal + host tests pass, legacy `TestLegacyMCP` pass, `git diff --check` exit 0; `OCU_MODEL_API_KEY` absent so no real-model network E2E. Remaining gaps: H-9 real-model thinking summary text not E2E; H-10 no real-model provider E2E; Electron actual `setContentProtection` throw path remains unit-injected only; settings remain in-memory (no persistence/multi-UI ownership), display-only gating. See `docs/histories/2026-12/20261221-0100-skydive-real-e2e-contract-history-close.md`.
