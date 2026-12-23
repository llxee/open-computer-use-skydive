import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const electronSrc = path.resolve(here, "../../clients/electron/src");
const modelUrl = pathToFileURL(path.join(electronSrc, "card/status-model.mjs")).href;
const model = await import(modelUrl);

const {
  AGENT_STATUSES,
  CONNECTION_STATES,
  EXCLUSION_STATUSES,
  REDACTED_TEXT,
  RUNTIME_STATUSES,
  STATUS_CARD_MIN_INTERVAL_MS,
  STATUS_SNAPSHOT_LIMITS,
  STATUS_SNAPSHOT_SCHEMA_VERSION,
  buildStatusSnapshot,
  buildTrustedStatusSnapshot,
  createStatusCoalescer,
  decideStatusCardShow,
  mergeStatusSnapshot,
  normalizeStatusSnapshot,
  sanitizeRendererStatusTelemetry,
  validateStatusSnapshot,
} = model;

const FIXED_NOW = Date.UTC(2026, 11, 20, 12, 0, 0);
const FIXED_ISO = "2026-12-20T12:00:00.000Z";

function readSource(...parts) {
  return fs.readFileSync(path.join(electronSrc, ...parts), "utf8");
}

function extractFunction(source, name) {
  const start = source.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `function ${name} must exist`);
  const next = source.indexOf("\nfunction ", start + 1);
  return next === -1 ? source.slice(start) : source.slice(start, next);
}

test("normalizes versioned snapshot, redacts sentinels, drops unknown fields, and bounds values", () => {
  const sentinelToken = "sk-sentinel-token-9f8e7d6c5b4a3210";
  const sentinelPrompt = "PROMPT_SENTINEL_DO_NOT_LEAK";
  const sentinelPageText = "PAGE_TEXT_SENTINEL_SECRET";
  const sentinelActionText = "ACTION_TEXT_SENTINEL_SECRET";

  const raw = {
    schemaVersion: 999,
    generatedAt: "not-a-date",
    token: sentinelToken,
    apiKey: sentinelToken,
    prompt: sentinelPrompt,
    pageText: sentinelPageText,
    actionText: sentinelActionText,
    runtime: {
      status: "streaming",
      sessionPhase: "streaming",
      media: "streaming",
      execution: "acting",
      encoder: "h264_sw",
      token: sentinelToken,
      pageText: sentinelPageText,
      requested: { scalePercent: 50, maxFps: 30, prompt: sentinelPrompt },
      actual: { scalePercent: 500, maxFps: -5, fps: 999 },
      imageBuffer: {
        count: -3,
        maxImages: 8,
        bytes: 12345,
        maxBytes: 1e18,
        actionText: sentinelActionText,
      },
      lastErrorCode: sentinelToken,
    },
    agent: {
      status: "thinking",
      modelDisplayName: `Bearer ${sentinelToken}`,
      prompt: sentinelPrompt,
      turn: {
        status: "running",
        preemptionMode: "queue",
        pendingUserInputs: -2,
        lastPreemption: "queued",
        prompt: sentinelPrompt,
      },
      usage: {
        turns: 3,
        modelCalls: 4,
        imagesRequested: 5,
        actions: 6,
        inputTokens: 700,
        outputTokens: 800,
        pageText: sentinelPageText,
      },
    },
    connection: { state: "connected", reason: sentinelToken, token: sentinelToken },
    exclusion: { status: "bogus", token: sentinelToken },
  };

  const snapshot = normalizeStatusSnapshot(raw, { now: FIXED_NOW });
  assert.equal(snapshot.schemaVersion, STATUS_SNAPSHOT_SCHEMA_VERSION);
  assert.equal(snapshot.generatedAt, FIXED_ISO);
  assert.deepEqual(Object.keys(snapshot), [
    "schemaVersion",
    "generatedAt",
    "runtime",
    "agent",
    "connection",
    "exclusion",
  ]);
  assert.equal(snapshot.exclusion.status, "unavailable");

  // State domains use strict enums.
  assert.ok(RUNTIME_STATUSES.includes(snapshot.runtime.status));
  assert.ok(AGENT_STATUSES.includes(snapshot.agent.status));
  assert.ok(CONNECTION_STATES.includes(snapshot.connection.state));
  assert.equal(snapshot.runtime.status, "streaming");
  assert.equal(snapshot.runtime.media, "streaming");
  assert.equal(snapshot.runtime.execution, "acting");
  assert.equal(snapshot.agent.status, "thinking");

  // Numeric bounds/clamping.
  assert.deepEqual(snapshot.runtime.requested, { scalePercent: 50, maxFps: 30 });
  assert.deepEqual(snapshot.runtime.actual, { scalePercent: 100, maxFps: 1, fps: 240 });
  assert.equal(snapshot.runtime.imageBuffer.count, 0);
  assert.equal(snapshot.runtime.imageBuffer.maxImages, 8);
  assert.equal(snapshot.runtime.imageBuffer.bytes, 12345);
  assert.equal(snapshot.runtime.imageBuffer.maxBytes, 1_000_000_000_000);
  assert.equal(snapshot.agent.turn.pendingUserInputs, 0);
  assert.deepEqual(snapshot.agent.usage, {
    turns: 3,
    modelCalls: 4,
    imagesRequested: 5,
    actions: 6,
    inputTokens: 700,
    outputTokens: 800,
  });

  // Secret-like display/code strings are redacted/dropped.
  assert.equal(snapshot.agent.modelDisplayName, REDACTED_TEXT);
  assert.equal(snapshot.runtime.lastErrorCode, "redacted");
  assert.equal(snapshot.connection.reason, null);

  // Unknown/sensitive fields never survive allowlist normalization.
  const serialized = JSON.stringify(snapshot);
  for (const sentinel of [
    sentinelToken,
    sentinelPrompt,
    sentinelPageText,
    sentinelActionText,
  ]) {
    assert.equal(serialized.includes(sentinel), false, `leaked sentinel: ${sentinel}`);
  }
  for (const forbidden of ["token", "prompt", "pageText", "actionText", "apiKey"]) {
    assert.equal(Object.prototype.hasOwnProperty.call(snapshot, forbidden), false);
    assert.equal(Object.prototype.hasOwnProperty.call(snapshot.runtime, forbidden), false);
    assert.equal(Object.prototype.hasOwnProperty.call(snapshot.agent, forbidden), false);
  }

  // Strict card-side validation accepts the normalized snapshot.
  const validated = validateStatusSnapshot(snapshot);
  assert.deepEqual(validated, snapshot);

  // Defaults are honest: stopped runtime, unconfigured agent, unavailable connection.
  const defaults = buildStatusSnapshot({}, { now: FIXED_NOW });
  assert.equal(defaults.runtime.status, "stopped");
  assert.equal(defaults.runtime.media, null);
  assert.equal(defaults.agent.status, "unconfigured");
  assert.equal(defaults.agent.turn.preemptionMode, "interrupt");
  assert.equal(defaults.agent.turn.lastPreemption, "none");
  assert.equal(defaults.connection.state, "unavailable");
  assert.equal(defaults.exclusion.status, "unavailable");
  assert.deepEqual(validateStatusSnapshot(defaults), defaults);
});

test("bounded strings are truncated or redacted and invalid enums fall back safely", () => {
  const longDisplayName = "Model Display Name ".repeat(10); // > 64 chars, not secret-like
  const longEncoder = "software_encoder_name ".repeat(6);
  const snapshot = normalizeStatusSnapshot(
    {
      runtime: {
        status: "not_a_status",
        sessionPhase: "phase with\ncontrol\tchars ".repeat(8),
        media: "bogus",
        execution: "Not A Code",
        encoder: longEncoder,
        lastErrorCode: "media/" + "a".repeat(200),
      },
      agent: {
        status: "hallucinating",
        modelDisplayName: longDisplayName,
        turn: {
          status: "nope",
          preemptionMode: "nope",
          pendingUserInputs: 999999,
          lastPreemption: "nope",
        },
        usage: { turns: 1e15, modelCalls: -10 },
      },
      connection: { state: "maybe", reason: "Not A Code" },
    },
    { now: FIXED_NOW },
  );

  assert.equal(snapshot.runtime.status, "stopped");
  assert.equal(snapshot.runtime.media, null);
  assert.equal(snapshot.runtime.execution, null);
  assert.ok(snapshot.runtime.sessionPhase.length <= STATUS_SNAPSHOT_LIMITS.sessionPhase);
  assert.equal(/[\u0000-\u001f\u007f]/.test(snapshot.runtime.sessionPhase), false);
  assert.ok(snapshot.runtime.encoder.length <= STATUS_SNAPSHOT_LIMITS.encoder);
  assert.ok(snapshot.runtime.encoder.endsWith("..."));
  assert.ok(snapshot.runtime.lastErrorCode.length <= STATUS_SNAPSHOT_LIMITS.lastErrorCode);

  assert.equal(snapshot.agent.status, "unconfigured");
  assert.ok(snapshot.agent.modelDisplayName.length <= STATUS_SNAPSHOT_LIMITS.modelDisplayName);
  assert.ok(snapshot.agent.modelDisplayName.endsWith("..."));
  assert.equal(snapshot.agent.turn.status, "idle");
  assert.equal(snapshot.agent.turn.preemptionMode, "interrupt");
  assert.equal(snapshot.agent.turn.lastPreemption, "none");
  assert.equal(snapshot.agent.turn.pendingUserInputs, 1000);
  assert.equal(snapshot.agent.usage.turns, 1_000_000_000_000);
  assert.equal(snapshot.agent.usage.modelCalls, 0);

  assert.equal(snapshot.connection.state, "unavailable");
  assert.equal(snapshot.connection.reason, null);
  assert.deepEqual(validateStatusSnapshot(snapshot), snapshot);
});

test("strict validation rejects invalid, tampered, extended, and secret-bearing snapshots", () => {
  const snapshot = normalizeStatusSnapshot(
    {
      runtime: { status: "attached", sessionPhase: "attached", media: "stopped" },
      agent: { status: "idle", modelDisplayName: "model-a" },
      connection: { state: "connected", reason: "connected" },
    },
    { now: FIXED_NOW },
  );

  assert.equal(validateStatusSnapshot(null), null);
  assert.equal(validateStatusSnapshot({}), null);
  assert.equal(validateStatusSnapshot({ ...snapshot, schemaVersion: 1 }), null);
  assert.equal(validateStatusSnapshot({ ...snapshot, extra: "nope" }), null);
  assert.equal(
    validateStatusSnapshot({ ...snapshot, exclusion: { status: "bogus" } }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({ ...snapshot, generatedAt: "2026-12-20T12:00:00Z" }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({
      ...snapshot,
      runtime: { ...snapshot.runtime, status: "bogus" },
    }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({
      ...snapshot,
      runtime: { ...snapshot.runtime, media: "bogus" },
    }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({
      ...snapshot,
      runtime: { ...snapshot.runtime, requested: { scalePercent: 101, maxFps: 30 } },
    }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({
      ...snapshot,
      agent: { ...snapshot.agent, status: "bogus" },
    }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({
      ...snapshot,
      agent: { ...snapshot.agent, modelDisplayName: "Bearer sk-sentinel-token-9f8e7d6c5b4a3210" },
    }),
    null,
  );
  assert.equal(
    validateStatusSnapshot({
      ...snapshot,
      connection: { state: "connected", reason: "Not A Code" },
    }),
    null,
  );

  const merged = mergeStatusSnapshot(
    snapshot,
    {
      runtime: { media: "streaming", token: "sk-sentinel-token-9f8e7d6c5b4a3210" },
      agent: { turn: { status: "awaiting_consent" }, prompt: "PROMPT_SENTINEL" },
      connection: { state: "disconnected" },
    },
    { now: FIXED_NOW + 1000 },
  );
  assert.equal(merged.runtime.status, "attached");
  assert.equal(merged.runtime.media, "streaming");
  assert.equal(merged.agent.status, "idle");
  assert.equal(merged.agent.modelDisplayName, "model-a");
  assert.equal(merged.agent.turn.status, "awaiting_consent");
  assert.equal(merged.agent.turn.preemptionMode, "interrupt");
  assert.equal(merged.connection.state, "disconnected");
  assert.equal(merged.exclusion.status, "unavailable");
  assert.equal(JSON.stringify(merged).includes("sk-sentinel"), false);
  assert.equal(JSON.stringify(merged).includes("PROMPT_SENTINEL"), false);
  assert.deepEqual(validateStatusSnapshot(merged), merged);
});

test("coalescer enforces <=5Hz, clamps interval, and delivers only the latest pending value", () => {
  let now = 0;
  let nextId = 1;
  const timers = new Map();
  const emitted = [];
  const coalescer = createStatusCoalescer({
    minIntervalMs: 10, // must clamp up to >= 200ms (<=5Hz)
    emit: (value) => emitted.push({ at: now, value }),
    now: () => now,
    schedule: (fn, ms) => {
      const id = nextId++;
      timers.set(id, { fn, at: now + ms });
      return id;
    },
    cancelSchedule: (id) => {
      timers.delete(id);
    },
  });

  assert.equal(coalescer.minIntervalMs, STATUS_CARD_MIN_INTERVAL_MS);
  assert.equal(STATUS_CARD_MIN_INTERVAL_MS, 200);

  const runDueTimers = () => {
    let progressed = true;
    while (progressed) {
      progressed = false;
      const due = [...timers.entries()]
        .filter(([, timer]) => timer.at <= now)
        .sort((a, b) => a[1].at - b[1].at);
      if (due.length > 0) {
        const [id, timer] = due[0];
        timers.delete(id);
        timer.fn();
        progressed = true;
      }
    }
  };

  for (let i = 0; i <= 100; i += 1) {
    now = i * 10;
    runDueTimers();
    coalescer.push(`s${i}`);
  }
  now = 1500;
  runDueTimers();

  assert.ok(emitted.length >= 2);
  for (let i = 1; i < emitted.length; i += 1) {
    assert.ok(
      emitted[i].at - emitted[i - 1].at >= STATUS_CARD_MIN_INTERVAL_MS,
      `gap too small at ${i}: ${emitted[i - 1].at} -> ${emitted[i].at}`,
    );
  }
  // No half-open 1s window may contain more than 5 emissions (<=5Hz).
  for (let i = 0; i < emitted.length; i += 1) {
    const windowCount = emitted.filter(
      (entry) => entry.at >= emitted[i].at && entry.at < emitted[i].at + 1000,
    ).length;
    assert.ok(windowCount <= 5, `too many emissions in 1s window: ${windowCount}`);
  }
  assert.equal(emitted[emitted.length - 1].value, "s100");
  assert.equal(coalescer.pending, false);

  // Trailing coalescing keeps only the latest value within an interval.
  let now2 = 0;
  let nextId2 = 1;
  const timers2 = new Map();
  const emitted2 = [];
  const c2 = createStatusCoalescer({
    emit: (value) => emitted2.push({ at: now2, value }),
    now: () => now2,
    schedule: (fn, ms) => {
      const id = nextId2++;
      timers2.set(id, { fn, at: now2 + ms });
      return id;
    },
    cancelSchedule: (id) => {
      timers2.delete(id);
    },
  });
  const runDue2 = () => {
    let progressed = true;
    while (progressed) {
      progressed = false;
      for (const [id, timer] of [...timers2.entries()]) {
        if (timer.at <= now2) {
          timers2.delete(id);
          timer.fn();
          progressed = true;
          break;
        }
      }
    }
  };

  assert.equal(c2.push("first"), true);
  now2 = 50;
  assert.equal(c2.push("second"), false);
  now2 = 100;
  assert.equal(c2.push("third"), false);
  assert.equal(c2.pending, true);
  assert.deepEqual(
    emitted2.map((entry) => entry.value),
    ["first"],
  );
  now2 = 200;
  runDue2();
  assert.deepEqual(
    emitted2.map((entry) => ({ at: entry.at, value: entry.value })),
    [
      { at: 0, value: "first" },
      { at: 200, value: "third" },
    ],
  );
  now2 = 250;
  assert.equal(c2.push("fourth"), false);
  assert.equal(c2.flush(), true);
  assert.equal(c2.pending, false);
  assert.equal(emitted2[emitted2.length - 1].value, "fourth");
  c2.reset();
  assert.equal(c2.pending, false);
  assert.equal(c2.push("after-reset"), true);
});

test("card assets are read-only status surfaces with no approval controls and safe renderer wiring", () => {
  const cardHtml = readSource("card/status-card.html");
  const cardJs = readSource("card/status-card.js");
  const cardPreload = readSource("card/status-card-preload.cjs");
  const cardCss = readSource("card/status-card.css");

  // Strict CSP and local-only assets.
  assert.match(cardHtml, /Content-Security-Policy/i);
  assert.match(cardHtml, /default-src 'none'/);
  assert.match(cardHtml, /script-src 'self'/);
  assert.match(cardHtml, /style-src 'self'/);
  assert.match(cardHtml, /connect-src 'none'/);
  assert.match(cardHtml, /src="\.\/status-card\.js"/);
  assert.match(cardHtml, /href="\.\/status-card\.css"/);
  assert.ok(cardCss.length > 0);

  // No interactive/approval controls in the card surface.
  assert.doesNotMatch(cardHtml, /<\s*(?:button|input|select|textarea|form)\b/i);
  assert.doesNotMatch(cardHtml, /approve|deny|拒绝|允许/i);
  assert.doesNotMatch(cardJs, /approve|deny|拒绝|允许/i);
  assert.doesNotMatch(cardJs, /innerHTML/);
  assert.doesNotMatch(cardJs, /addEventListener\(\s*['"]click['"]/);
  assert.doesNotMatch(cardJs, /createElement\(\s*['"]button['"]\s*\)/i);

  // Card renderer validates trusted snapshots and covers every state enum.
  assert.match(cardJs, /validateStatusSnapshot/);
  for (const status of AGENT_STATUSES) {
    assert.ok(cardJs.includes(`${status}:`), `card JS must label agent status ${status}`);
  }
  for (const status of RUNTIME_STATUSES) {
    assert.ok(cardJs.includes(`${status}:`), `card JS must label runtime status ${status}`);
  }
  for (const status of EXCLUSION_STATUSES) {
    assert.ok(cardJs.includes(`${status}:`), `card JS must label exclusion status ${status}`);
  }
  assert.match(cardJs, /requesting_images:\s*'获取画面'/);
  assert.match(cardHtml, /id="exclusion-status"/);

  // Card preload is read-only: getSnapshot/onSnapshot only.
  assert.match(cardPreload, /contextBridge\.exposeInMainWorld/);
  assert.match(cardPreload, /['"]skydiveStatusCard['"]/);
  assert.match(cardPreload, /getSnapshot\(\)/);
  assert.match(cardPreload, /onSnapshot\(callback\)/);
  assert.match(cardPreload, /skydive:status-card:read/);
  assert.match(cardPreload, /skydive:status-card:snapshot/);
  assert.doesNotMatch(cardPreload, /showStatusCard|hideStatusCard|updateStatusCard/);
  assert.doesNotMatch(cardPreload, /skydive:status-card:(?:show|hide|update)/);
});

test("main/preload static configuration wires lazy, no-focus, content-protected card IPC without changing existing selectors", () => {
  const mainSource = readSource("main.js");
  const preloadSource = readSource("preload.cjs");
  const rendererHtml = readSource("renderer", "index.html");
  const rendererJs = readSource("renderer", "renderer.js");

  // Main IPC channels and handlers.
  for (const channel of [
    "skydive:status-card:show",
    "skydive:status-card:hide",
    "skydive:status-card:get",
    "skydive:status-card:update",
    "skydive:status-card:read",
    "skydive:status-card:snapshot",
  ]) {
    assert.ok(mainSource.includes(`'${channel}'`), `main must define ${channel}`);
  }
  for (const handler of [
    "STATUS_CARD_SHOW_CHANNEL",
    "STATUS_CARD_HIDE_CHANNEL",
    "STATUS_CARD_GET_CHANNEL",
    "STATUS_CARD_UPDATE_CHANNEL",
    "STATUS_CARD_READ_CHANNEL",
  ]) {
    assert.ok(mainSource.includes(`ipcMain.handle(${handler}`), `main must handle ${handler}`);
  }
  assert.match(mainSource, /registerStatusCardHandlers\(\);/);
  assert.match(mainSource, /createStatusCoalescer\(/);
  assert.match(mainSource, /buildTrustedStatusSnapshot/);
  assert.match(mainSource, /sanitizeRendererStatusTelemetry/);
  assert.match(mainSource, /decideStatusCardShow/);
  assert.equal(mainSource.includes("mergeStatusSnapshot"), false);
  // Main-side pre-capture/pause gating and fail-closed content protection.
  assert.match(mainSource, /prepareStatusCardBeforeCapture\(\);/);
  assert.match(mainSource, /content_protection_failed/);
  assert.match(mainSource, /statusCardPreparedBeforeCapture/);
  assert.match(mainSource, /decision\.error/);

  // Card window is lazy, non-focusing, always-on-top, and content-protected.
  const createCard = extractFunction(mainSource, "createStatusCardWindow");
  for (const snippet of [
    "STATUS_CARD_PRELOAD",
    "STATUS_CARD_ENTRY",
    "contextIsolation: true",
    "nodeIntegration: false",
    "sandbox: true",
    "focusable: false",
    "show: false",
    "alwaysOnTop: true",
    "skipTaskbar: true",
    "setIgnoreMouseEvents(true)",
    "setContentProtection(true)",
  ]) {
    assert.ok(createCard.includes(snippet), `createStatusCardWindow must include ${snippet}`);
  }
  const showCard = extractFunction(mainSource, "showStatusCardWindow");
  for (const snippet of ["showInactive()", "setContentProtection(true)", "setFocusable(false)", "setIgnoreMouseEvents(true)"]) {
    assert.ok(showCard.includes(snippet), `showStatusCardWindow must include ${snippet}`);
  }
  // Card is not opened from main-window creation / negotiation paths.
  const createMain = extractFunction(mainSource, "createMainWindow");
  assert.equal(createMain.includes("createStatusCardWindow"), false);
  assert.equal(createMain.includes("showStatusCardWindow"), false);

  // Existing preload API remains, with new safe card methods only.
  for (const existing of [
    "getStatus()",
    "createWebRTCOffer(offerSdp)",
    "closeWebRTCConnection(connectionId)",
    "prepareCaptureIndicator(sessionInfo)",
    "reportMediaState(mediaState)",
    "onStatus(callback)",
    "onIceCandidate(callback)",
  ]) {
    assert.ok(preloadSource.includes(existing), `preload must keep ${existing}`);
  }
  for (const method of [
    "showStatusCard()",
    "hideStatusCard()",
    "getStatusCard()",
    "updateStatusCard(payload)",
  ]) {
    assert.ok(preloadSource.includes(method), `preload must expose ${method}`);
  }
  for (const channel of [
    "skydive:status-card:show",
    "skydive:status-card:hide",
    "skydive:status-card:get",
    "skydive:status-card:update",
  ]) {
    assert.ok(preloadSource.includes(channel), `preload must use ${channel}`);
  }
  assert.equal(preloadSource.includes("skydive:status-card:read"), false);

  // Existing renderer IDs/selectors stay intact; only the new toggle ID is added.
  for (const id of [
    "refresh-status",
    "runtime-status",
    "connection-status",
    "media-status",
    "bridge-status",
    "status-detail",
    "runtime-state-summary",
    "start-negotiation",
    "close-negotiation",
    "session-start",
    "session-stop",
    "media-start",
    "media-stop",
    "media-state-refresh",
    "observe-submit",
    "action-submit",
    "action-cancel",
  ]) {
    assert.ok(rendererHtml.includes(`id="${id}"`), `renderer HTML must keep id=${id}`);
  }
  assert.match(rendererHtml, /id="status-card-toggle"/);
  assert.match(rendererJs, /showStatusCard/);
  assert.match(rendererJs, /hideStatusCard/);
  assert.match(rendererJs, /getStatusCard/);
  assert.match(rendererJs, /updateStatusCard/);
  const rendererPayload = extractFunction(rendererJs, "buildStatusCardPayload");
  assert.match(rendererPayload, /telemetry\s*:/);
  assert.equal(rendererPayload.includes("agent:"), false);
  assert.equal(rendererPayload.includes("runtime:"), false);
  assert.equal(rendererPayload.includes("encoder:"), false);
  assert.equal(rendererPayload.includes("connection:"), false);
  // Preload narrows the status-card update payload before IPC.
  assert.match(preloadSource, /sanitizeStatusTelemetryPayload/);
});

test("renderer status-card updates cannot alter trusted runtime/agent/connection/exclusion fields", () => {
  const valid = sanitizeRendererStatusTelemetry({
    telemetry: {
      requested: { scalePercent: 50, maxFps: 30 },
      actual: { scalePercent: 100, maxFps: 30, fps: 29.5 },
    },
  });
  assert.equal(valid.ok, true);
  assert.deepEqual(valid.telemetry, {
    requested: { scalePercent: 50, maxFps: 30 },
    actual: { scalePercent: 100, maxFps: 30, fps: 29.5 },
  });

  const rejectedPayloads = [
    { runtime: { status: "streaming", encoder: "h264_sw", media: "streaming" } },
    { runtime: { status: "error" } },
    { runtime: { encoder: "h264_hw" } },
    { agent: { status: "thinking", modelDisplayName: "attacker-model" } },
    { connection: { state: "connected", reason: "connected" } },
    { exclusion: { status: "ready" } },
    { telemetry: { requested: { scalePercent: 50 } }, extra: true },
    { telemetry: { requested: { scalePercent: 50 }, encoder: "h264_sw" } },
    { telemetry: { requested: { scalePercent: 50, status: "streaming" } } },
    { telemetry: { actual: { fps: 30, modelDisplayName: "attacker-model" } } },
    { telemetry: { status: "streaming" } },
    { telemetry: {} },
    { telemetry: null },
    { telemetry: { requested: { scalePercent: "50" } } },
    { telemetry: { actual: { fps: Number.NaN } } },
    null,
    [],
  ];
  for (const payload of rejectedPayloads) {
    const result = sanitizeRendererStatusTelemetry(payload);
    assert.equal(result.ok, false, `payload must be rejected: ${JSON.stringify(payload)}`);
    assert.equal(result.error, "invalid_payload");
  }

  // Trusted builder owns runtime/agent/connection/exclusion; renderer
  // telemetry only contributes requested/actual numbers.
  const trusted = buildTrustedStatusSnapshot(
    {
      connection: { state: "connected", reason: "connected" },
      reportedMediaState: "streaming",
      runtimeState: {
        runtimePid: 42,
        version: "0.1.0",
        protocolVersion: "0.1",
        profile: "test",
        activeConnectionId: null,
        session: {
          sessionId: "session-1",
          epoch: 1,
          sessionRevision: 2,
          phase: "active",
          media: "streaming",
          execution: "acting",
        },
      },
      telemetry: valid.telemetry,
      trustedRuntime: { encoder: null },
      trustedAgent: null,
      exclusionStatus: "ready",
    },
    { now: FIXED_NOW },
  );
  assert.equal(trusted.runtime.status, "streaming");
  assert.equal(trusted.runtime.media, "streaming");
  assert.equal(trusted.runtime.encoder, null);
  assert.equal(trusted.runtime.execution, "acting");
  assert.deepEqual(trusted.runtime.requested, { scalePercent: 50, maxFps: 30 });
  assert.deepEqual(trusted.runtime.actual, { scalePercent: 100, maxFps: 30, fps: 29.5 });
  assert.equal(trusted.agent.status, "unconfigured");
  assert.equal(trusted.agent.modelDisplayName, null);
  assert.equal(trusted.connection.state, "connected");
  assert.equal(trusted.exclusion.status, "ready");
  assert.deepEqual(validateStatusSnapshot(trusted), trusted);

  // Renderer-shaped malicious object passed where only telemetry is read is ignored.
  const withMaliciousTelemetry = buildTrustedStatusSnapshot(
    {
      connection: { state: "connected", reason: "connected" },
      reportedMediaState: "unavailable",
      telemetry: {
        requested: { scalePercent: 50, maxFps: 30 },
        actual: { scalePercent: 100, maxFps: 30, fps: 30 },
        status: "streaming",
        encoder: "h264_sw",
        agent: { status: "thinking", modelDisplayName: "attacker-model" },
      },
      exclusionStatus: "pending",
    },
    { now: FIXED_NOW },
  );
  assert.equal(withMaliciousTelemetry.runtime.status, "listening");
  assert.equal(withMaliciousTelemetry.runtime.media, "unavailable");
  assert.equal(withMaliciousTelemetry.runtime.encoder, null);
  assert.equal(withMaliciousTelemetry.agent.status, "unconfigured");
  assert.equal(withMaliciousTelemetry.agent.modelDisplayName, null);
  assert.equal(withMaliciousTelemetry.exclusion.status, "pending");

  // Media is always overlaid, including explicit unavailable.
  const unavailable = buildTrustedStatusSnapshot(
    {
      connection: { state: "connected", reason: "connected" },
      reportedMediaState: "unavailable",
      runtimeState: {
        session: {
          sessionId: "s",
          epoch: 1,
          sessionRevision: 1,
          phase: "active",
          media: "streaming",
          execution: "idle",
        },
      },
      exclusionStatus: "unavailable",
    },
    { now: FIXED_NOW },
  );
  assert.equal(unavailable.runtime.media, "unavailable");
  assert.equal(unavailable.connection.state, "connected");

  // Trusted backend/agent state can set agent fields; renderer cannot.
  const backend = buildTrustedStatusSnapshot(
    {
      connection: { state: "connected", reason: "connected" },
      reportedMediaState: "stopped",
      trustedRuntime: { status: "paused", encoder: "h264_sw" },
      trustedAgent: {
        status: "thinking",
        modelDisplayName: "model-a",
        turn: { status: "running", preemptionMode: "queue", pendingUserInputs: 1, lastPreemption: "queued" },
        usage: { turns: 1, modelCalls: 2, imagesRequested: 0, actions: 3, inputTokens: 4, outputTokens: 5 },
      },
      exclusionStatus: "failed",
    },
    { now: FIXED_NOW },
  );
  assert.equal(backend.runtime.status, "paused");
  assert.equal(backend.runtime.encoder, "h264_sw");
  assert.equal(backend.agent.status, "thinking");
  assert.equal(backend.agent.modelDisplayName, "model-a");
  assert.equal(backend.exclusion.status, "failed");
  assert.deepEqual(validateStatusSnapshot(backend), backend);
});

test("status card show gating fails closed during active capture and on content protection failure", () => {
  assert.deepEqual(
    decideStatusCardShow({ captureActive: false, cardExists: false }),
    { allowed: true, error: null, exclusionStatus: "unavailable" },
  );
  assert.deepEqual(
    decideStatusCardShow({
      captureActive: false,
      cardExists: true,
      contentProtected: true,
    }),
    { allowed: true, error: null, exclusionStatus: "ready" },
  );
  assert.deepEqual(
    decideStatusCardShow({ captureActive: true, cardExists: false }),
    { allowed: false, error: "capture_active", exclusionStatus: "pending" },
  );
  assert.deepEqual(
    decideStatusCardShow({
      captureActive: true,
      cardExists: true,
      contentProtected: true,
      preparedBeforeCapture: false,
    }),
    { allowed: false, error: "capture_active", exclusionStatus: "pending" },
  );
  assert.deepEqual(
    decideStatusCardShow({
      captureActive: true,
      cardExists: true,
      contentProtected: true,
      preparedBeforeCapture: true,
    }),
    { allowed: true, error: null, exclusionStatus: "ready" },
  );
  assert.deepEqual(
    decideStatusCardShow({
      captureActive: false,
      cardExists: true,
      contentProtected: false,
    }),
    { allowed: false, error: "content_protection_failed", exclusionStatus: "failed" },
  );
  assert.deepEqual(
    decideStatusCardShow({
      captureActive: false,
      cardExists: false,
      contentProtectionFailed: true,
    }),
    { allowed: false, error: "content_protection_failed", exclusionStatus: "failed" },
  );
});
