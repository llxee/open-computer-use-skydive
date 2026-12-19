// Pure, DOM-free, Electron-free status snapshot model for the MR-4 status card.
// It builds/normalizes/redacts versioned StatusSnapshot values, validates card
// payloads, and provides a <=5Hz coalescing helper that is testable with fake
// clocks/timers in plain Node.

export const STATUS_SNAPSHOT_SCHEMA_VERSION = 2;
export const STATUS_CARD_MIN_INTERVAL_MS = 200; // 5Hz maximum update rate
export const REDACTED_TEXT = '[redacted]';

export const RUNTIME_STATUSES = Object.freeze([
  'stopped',
  'listening',
  'attached',
  'streaming',
  'capturing',
  'paused',
  'ended',
  'error',
]);

export const AGENT_STATUSES = Object.freeze([
  'unconfigured',
  'unavailable',
  'idle',
  'thinking',
  'requesting_images',
  'acting',
  'awaiting_consent',
  'paused',
  'error',
  'done',
]);

export const CONNECTION_STATES = Object.freeze([
  'connected',
  'connecting',
  'unavailable',
  'disconnected',
  'error',
]);

export const MEDIA_STATES = Object.freeze([
  'unavailable',
  'stopped',
  'starting',
  'streaming',
  'degraded',
  'paused',
  'ended',
  'error',
]);

export const TURN_STATUSES = Object.freeze([
  'idle',
  'running',
  'awaiting_consent',
  'paused',
  'done',
  'error',
]);

export const PREEMPTION_MODES = Object.freeze(['interrupt', 'queue']);
export const PREEMPTION_EVENTS = Object.freeze(['none', 'interrupted', 'queued']);

export const EXCLUSION_STATUSES = Object.freeze(['unavailable', 'pending', 'ready', 'failed']);

// Renderer status-card updates may only carry this narrow, non-authoritative
// media telemetry subset. Everything else (runtime status/encoder/media,
// agent status/model, connection, exclusion) is owned by the trusted main process.
export const RENDERER_STATUS_TELEMETRY_LIMIT = Object.freeze({
  maxScalePercent: 100,
  maxFps: 240,
  maxFpsMeasured: 240,
});

export const STATUS_SNAPSHOT_LIMITS = Object.freeze({
  modelDisplayName: 64,
  encoder: 48,
  sessionPhase: 64,
  execution: 32,
  lastErrorCode: 96,
  connectionReason: 64,
});

const CODE_PATTERN = /^[a-z][a-z0-9_]*(?:\/[a-z0-9_]+)*$/;
const ISO_TIMESTAMP_PATTERN = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/;

// High-entropy credential shapes that must never pass through a display string.
const SECRET_PATTERNS = Object.freeze([
  /\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{6,}/i,
  /\b(?:sk|pk|rk|ghp|gho|ghs|github_pat|xoxb|xoxp|xoxa|AKIA|ASIA)[-_][A-Za-z0-9_-]{6,}/,
  /\b(?:token|secret|password|passwd|credential|api[_-]?key|authorization)\s*[:=]\s*\S+/i,
  /\b[A-Fa-f0-9]{32,}\b/,
  /[A-Za-z0-9_-]{40,}/,
]);

const TOP_LEVEL_KEYS = Object.freeze([
  'schemaVersion',
  'generatedAt',
  'runtime',
  'agent',
  'connection',
  'exclusion',
]);
const EXCLUSION_KEYS = Object.freeze(['status']);
const RUNTIME_KEYS = Object.freeze([
  'status',
  'sessionPhase',
  'media',
  'execution',
  'encoder',
  'requested',
  'actual',
  'imageBuffer',
  'lastErrorCode',
]);
const AGENT_KEYS = Object.freeze(['status', 'modelDisplayName', 'turn', 'usage']);
const TURN_KEYS = Object.freeze(['status', 'preemptionMode', 'pendingUserInputs', 'lastPreemption']);
const USAGE_KEYS = Object.freeze([
  'turns',
  'modelCalls',
  'imagesRequested',
  'actions',
  'inputTokens',
  'outputTokens',
]);
const CONNECTION_KEYS = Object.freeze(['state', 'reason']);

const RUNTIME_NESTED_KEYS = Object.freeze(['requested', 'actual', 'imageBuffer']);
const AGENT_NESTED_KEYS = Object.freeze(['turn', 'usage']);

const MAX_COUNT = 1_000_000_000_000;
const MAX_BUFFER_IMAGES = 1_000_000;
const MAX_BUFFER_BYTES = 1_000_000_000_000;

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function hasOwn(source, key) {
  return Object.prototype.hasOwnProperty.call(source, key);
}

function hasExactKeys(value, keys) {
  if (!isPlainObject(value)) {
    return false;
  }
  const actualKeys = Object.keys(value);
  if (actualKeys.length !== keys.length) {
    return false;
  }
  for (const key of keys) {
    if (!hasOwn(value, key)) {
      return false;
    }
  }
  return true;
}

function containsSecretLike(text) {
  return SECRET_PATTERNS.some((pattern) => pattern.test(text));
}

function stripControlChars(text) {
  return text.replace(/[\u0000-\u001f\u007f]/g, ' ').trim();
}

function cleanBoundedText(value, maxLength) {
  if (typeof value !== 'string') {
    return null;
  }
  const cleaned = stripControlChars(value);
  if (cleaned.length === 0) {
    return null;
  }
  if (containsSecretLike(cleaned)) {
    return REDACTED_TEXT;
  }
  if (cleaned.length > maxLength) {
    return `${cleaned.slice(0, maxLength - 3)}...`;
  }
  return cleaned;
}

function normalizeDisplay(value, maxLength) {
  return cleanBoundedText(value, maxLength);
}

function normalizeCode(value, maxLength, fallback = null) {
  if (typeof value !== 'string') {
    return fallback;
  }
  const cleaned = stripControlChars(value);
  if (cleaned.length === 0 || containsSecretLike(cleaned)) {
    return fallback;
  }
  const bounded = cleaned.length > maxLength ? cleaned.slice(0, maxLength) : cleaned;
  return CODE_PATTERN.test(bounded) ? bounded : fallback;
}

function normalizeErrorCode(value, maxLength) {
  if (typeof value !== 'string') {
    return null;
  }
  const cleaned = stripControlChars(value);
  if (cleaned.length === 0) {
    return null;
  }
  if (containsSecretLike(cleaned)) {
    return 'redacted';
  }
  const bounded = cleaned.length > maxLength ? cleaned.slice(0, maxLength) : cleaned;
  return CODE_PATTERN.test(bounded) ? bounded : 'redacted';
}

function normalizeNullableInt(value, min, max) {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return null;
  }
  return Math.min(max, Math.max(min, Math.trunc(value)));
}

function normalizeNullableNumber(value, min, max) {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return null;
  }
  const clamped = Math.min(max, Math.max(min, value));
  return Math.round(clamped * 100) / 100;
}

function normalizeCount(value, max = MAX_COUNT) {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return 0;
  }
  return Math.min(max, Math.max(0, Math.trunc(value)));
}

function normalizeRequested(input) {
  const src = isPlainObject(input) ? input : {};
  return {
    scalePercent: normalizeNullableInt(src.scalePercent, 1, 100),
    maxFps: normalizeNullableInt(src.maxFps, 1, 240),
  };
}

function normalizeActual(input) {
  const src = isPlainObject(input) ? input : {};
  return {
    scalePercent: normalizeNullableInt(src.scalePercent, 1, 100),
    maxFps: normalizeNullableInt(src.maxFps, 1, 240),
    fps: normalizeNullableNumber(src.fps, 0, 240),
  };
}

function normalizeImageBuffer(input) {
  const src = isPlainObject(input) ? input : {};
  return {
    count: normalizeNullableInt(src.count, 0, MAX_BUFFER_IMAGES),
    maxImages: normalizeNullableInt(src.maxImages, 0, MAX_BUFFER_IMAGES),
    bytes: normalizeNullableInt(src.bytes, 0, MAX_BUFFER_BYTES),
    maxBytes: normalizeNullableInt(src.maxBytes, 0, MAX_BUFFER_BYTES),
  };
}

function normalizeRuntime(input) {
  const src = isPlainObject(input) ? input : {};
  return {
    status: RUNTIME_STATUSES.includes(src.status) ? src.status : 'stopped',
    sessionPhase: normalizeDisplay(src.sessionPhase, STATUS_SNAPSHOT_LIMITS.sessionPhase),
    media: MEDIA_STATES.includes(src.media) ? src.media : null,
    execution: normalizeCode(src.execution, STATUS_SNAPSHOT_LIMITS.execution, null),
    encoder: normalizeDisplay(src.encoder, STATUS_SNAPSHOT_LIMITS.encoder),
    requested: normalizeRequested(src.requested),
    actual: normalizeActual(src.actual),
    imageBuffer: normalizeImageBuffer(src.imageBuffer),
    lastErrorCode: normalizeErrorCode(src.lastErrorCode, STATUS_SNAPSHOT_LIMITS.lastErrorCode),
  };
}

function normalizeAgent(input) {
  const src = isPlainObject(input) ? input : {};
  const turnSrc = isPlainObject(src.turn) ? src.turn : {};
  const usageSrc = isPlainObject(src.usage) ? src.usage : {};
  return {
    status: AGENT_STATUSES.includes(src.status) ? src.status : 'unconfigured',
    modelDisplayName: normalizeDisplay(
      src.modelDisplayName,
      STATUS_SNAPSHOT_LIMITS.modelDisplayName,
    ),
    turn: {
      status: TURN_STATUSES.includes(turnSrc.status) ? turnSrc.status : 'idle',
      preemptionMode: PREEMPTION_MODES.includes(turnSrc.preemptionMode)
        ? turnSrc.preemptionMode
        : 'interrupt',
      pendingUserInputs: normalizeCount(turnSrc.pendingUserInputs, 1000),
      lastPreemption: PREEMPTION_EVENTS.includes(turnSrc.lastPreemption)
        ? turnSrc.lastPreemption
        : 'none',
    },
    usage: {
      turns: normalizeCount(usageSrc.turns),
      modelCalls: normalizeCount(usageSrc.modelCalls),
      imagesRequested: normalizeCount(usageSrc.imagesRequested),
      actions: normalizeCount(usageSrc.actions),
      inputTokens: normalizeCount(usageSrc.inputTokens),
      outputTokens: normalizeCount(usageSrc.outputTokens),
    },
  };
}

function normalizeConnection(input) {
  const src = isPlainObject(input) ? input : {};
  return {
    state: CONNECTION_STATES.includes(src.state) ? src.state : 'unavailable',
    reason: normalizeCode(src.reason, STATUS_SNAPSHOT_LIMITS.connectionReason, null),
  };
}

function normalizeExclusion(input) {
  const src = isPlainObject(input) ? input : {};
  return {
    status: EXCLUSION_STATUSES.includes(src.status) ? src.status : 'unavailable',
  };
}

function resolveGeneratedAt(input, options) {
  let timestampMs = null;
  if (
    isPlainObject(options) &&
    typeof options.now === 'number' &&
    Number.isFinite(options.now)
  ) {
    timestampMs = options.now;
  } else if (isPlainObject(input) && typeof input.generatedAt === 'string') {
    const parsed = Date.parse(input.generatedAt);
    if (Number.isFinite(parsed)) {
      timestampMs = parsed;
    }
  }
  if (timestampMs === null) {
    timestampMs = Date.now();
  }
  const date = new Date(timestampMs);
  return Number.isFinite(date.getTime()) ? date.toISOString() : new Date(0).toISOString();
}

// Allowlist-only snapshot builder/normalizer/redactor. Unknown fields (tokens,
// prompts, page/action text, credentials, etc.) are never copied.
export function normalizeStatusSnapshot(input, options = {}) {
  const src = isPlainObject(input) ? input : {};
  return {
    schemaVersion: STATUS_SNAPSHOT_SCHEMA_VERSION,
    generatedAt: resolveGeneratedAt(src, options),
    runtime: normalizeRuntime(src.runtime),
    agent: normalizeAgent(src.agent),
    connection: normalizeConnection(src.connection),
    exclusion: normalizeExclusion(src.exclusion),
  };
}

export function buildStatusSnapshot(input, options = {}) {
  return normalizeStatusSnapshot(input, options);
}

function mergeDomain(base, patch, allowedKeys, nestedKeys) {
  const out = isPlainObject(base) ? { ...base } : {};
  if (!isPlainObject(patch)) {
    return out;
  }
  for (const key of allowedKeys) {
    if (!hasOwn(patch, key)) {
      continue;
    }
    const patchValue = patch[key];
    if (nestedKeys.includes(key)) {
      if (isPlainObject(patchValue)) {
        out[key] = {
          ...(isPlainObject(out[key]) ? out[key] : {}),
          ...patchValue,
        };
      }
    } else {
      out[key] = patchValue;
    }
  }
  return out;
}

// Merges a partial runtime/agent/connection patch into an existing snapshot
// (or raw state) and returns a freshly normalized/redacted snapshot.
export function mergeStatusSnapshot(base, patch, options = {}) {
  const baseObj = isPlainObject(base) ? base : {};
  const patchObj = isPlainObject(patch) ? patch : {};
  const merged = {
    runtime: mergeDomain(baseObj.runtime, patchObj.runtime, RUNTIME_KEYS, RUNTIME_NESTED_KEYS),
    agent: mergeDomain(baseObj.agent, patchObj.agent, AGENT_KEYS, AGENT_NESTED_KEYS),
    connection: mergeDomain(baseObj.connection, patchObj.connection, CONNECTION_KEYS, []),
    exclusion: mergeDomain(baseObj.exclusion, patchObj.exclusion, EXCLUSION_KEYS, []),
  };
  return normalizeStatusSnapshot(merged, options);
}

// Strictly sanitizes an untrusted renderer status-card update payload.
// Only {telemetry: {requested?: {...}, actual?: {...}}} is accepted; any
// unknown/unauthorized field (runtime.status/encoder/media, agent.*,
// connection.*, exclusion.*, secrets, ...) rejects the entire payload.
export function sanitizeRendererStatusTelemetry(payload) {
  if (!hasExactKeys(payload, ['telemetry'])) {
    return { ok: false, error: 'invalid_payload' };
  }
  const telemetry = payload.telemetry;
  if (!isPlainObject(telemetry)) {
    return { ok: false, error: 'invalid_payload' };
  }
  const keys = Object.keys(telemetry);
  if (keys.length === 0) {
    return { ok: false, error: 'invalid_payload' };
  }
  for (const key of keys) {
    if (key !== 'requested' && key !== 'actual') {
      return { ok: false, error: 'invalid_payload' };
    }
  }
  const out = {};
  if (hasOwn(telemetry, 'requested')) {
    if (
      !isPlainObject(telemetry.requested) ||
      !hasOnlyKeys(telemetry.requested, ['scalePercent', 'maxFps'])
    ) {
      return { ok: false, error: 'invalid_payload' };
    }
    for (const value of Object.values(telemetry.requested)) {
      if (value !== null && (typeof value !== 'number' || !Number.isFinite(value))) {
        return { ok: false, error: 'invalid_payload' };
      }
    }
    out.requested = normalizeRequested(telemetry.requested);
  }
  if (hasOwn(telemetry, 'actual')) {
    if (
      !isPlainObject(telemetry.actual) ||
      !hasOnlyKeys(telemetry.actual, ['scalePercent', 'maxFps', 'fps'])
    ) {
      return { ok: false, error: 'invalid_payload' };
    }
    for (const value of Object.values(telemetry.actual)) {
      if (value !== null && (typeof value !== 'number' || !Number.isFinite(value))) {
        return { ok: false, error: 'invalid_payload' };
      }
    }
    out.actual = normalizeActual(telemetry.actual);
  }
  return { ok: true, telemetry: out };
}

function hasOnlyKeys(value, allowedKeys) {
  if (!isPlainObject(value)) {
    return false;
  }
  for (const key of Object.keys(value)) {
    if (!allowedKeys.includes(key)) {
      return false;
    }
  }
  return true;
}

function deriveTrustedRuntimeStatus({ connection, media, session, trustedStatus }) {
  if (typeof trustedStatus === 'string' && RUNTIME_STATUSES.includes(trustedStatus)) {
    return trustedStatus;
  }
  const connectionState =
    isPlainObject(connection) && CONNECTION_STATES.includes(connection.state)
      ? connection.state
      : 'unavailable';
  const mediaState = MEDIA_STATES.includes(media) ? media : 'unavailable';
  const phase = isPlainObject(session) && typeof session.phase === 'string' ? session.phase : '';
  const sessionMedia =
    isPlainObject(session) && typeof session.media === 'string' ? session.media : '';

  if (session) {
    if (phase === 'ended') return 'ended';
    if (phase === 'paused') return 'paused';
    if (mediaState === 'streaming' || sessionMedia === 'streaming') return 'streaming';
    if (mediaState === 'error' || sessionMedia === 'error') return 'error';
    if (phase === 'capturing' || mediaState === 'starting') return 'capturing';
    return 'attached';
  }
  if (mediaState === 'streaming') return 'streaming';
  if (mediaState === 'starting') return connectionState === 'connected' ? 'attached' : 'stopped';
  if (mediaState === 'error') return 'error';
  if (mediaState === 'paused') return 'paused';
  if (mediaState === 'ended') return 'ended';
  if (connectionState === 'connected') return 'listening';
  return 'stopped';
}

// Trusted main-process snapshot builder. Connection, runtime status/encoder/
// session/media, agent state, and exclusion status come from trusted main
// state; only a previously sanitized narrow telemetry object may contribute
// requested/actual media cost numbers.
export function buildTrustedStatusSnapshot(input = {}, options = {}) {
  const src = isPlainObject(input) ? input : {};
  const connection = isPlainObject(src.connection) ? src.connection : {};
  const media = MEDIA_STATES.includes(src.reportedMediaState)
    ? src.reportedMediaState
    : 'unavailable';
  const runtimeState = isPlainObject(src.runtimeState) ? src.runtimeState : null;
  const session =
    runtimeState && isPlainObject(runtimeState.session) ? runtimeState.session : null;
  const trustedRuntime = isPlainObject(src.trustedRuntime) ? src.trustedRuntime : {};
  const trustedAgent = isPlainObject(src.trustedAgent) ? src.trustedAgent : {};
  const telemetry =
    isPlainObject(src.telemetry) &&
    hasOnlyKeys(src.telemetry, ['requested', 'actual'])
      ? src.telemetry
      : {};

  const status = deriveTrustedRuntimeStatus({
    connection,
    media,
    session,
    trustedStatus: trustedRuntime.status,
  });

  const snapshotInput = {
    runtime: {
      status,
      sessionPhase: session ? session.phase : trustedRuntime.sessionPhase ?? null,
      media,
      execution: session ? session.execution : trustedRuntime.execution ?? null,
      encoder: trustedRuntime.encoder ?? null,
      requested: isPlainObject(telemetry.requested) ? telemetry.requested : {},
      actual: isPlainObject(telemetry.actual) ? telemetry.actual : {},
      imageBuffer: isPlainObject(trustedRuntime.imageBuffer) ? trustedRuntime.imageBuffer : {},
      lastErrorCode: trustedRuntime.lastErrorCode ?? null,
    },
    agent: trustedAgent,
    connection,
    exclusion: { status: src.exclusionStatus ?? 'unavailable' },
  };
  return normalizeStatusSnapshot(snapshotInput, options);
}

// Pure fail-closed gating decision for showing/creating the status card.
// During active capture/streaming the card must already exist, be content
// protected, and have been prepared before capture began; otherwise show is
// deferred/rejected and exclusion status reported explicitly.
export function decideStatusCardShow(state = {}) {
  const src = isPlainObject(state) ? state : {};
  const captureActive = src.captureActive === true;
  const cardExists = src.cardExists === true;
  const contentProtected = src.contentProtected === true;
  const preparedBeforeCapture = src.preparedBeforeCapture === true;
  const contentProtectionFailed = src.contentProtectionFailed === true;

  if (contentProtectionFailed || (cardExists && !contentProtected)) {
    return {
      allowed: false,
      error: 'content_protection_failed',
      exclusionStatus: 'failed',
    };
  }
  if (!cardExists) {
    if (captureActive) {
      return { allowed: false, error: 'capture_active', exclusionStatus: 'pending' };
    }
    return { allowed: true, error: null, exclusionStatus: 'unavailable' };
  }
  if (captureActive && !preparedBeforeCapture) {
    return { allowed: false, error: 'capture_active', exclusionStatus: 'pending' };
  }
  return { allowed: true, error: null, exclusionStatus: 'ready' };
}

function isValidDisplayValue(value, maxLength) {
  if (value === null) {
    return true;
  }
  if (typeof value !== 'string' || value.length === 0 || value.length > maxLength) {
    return false;
  }
  if (/[\u0000-\u001f\u007f]/.test(value)) {
    return false;
  }
  return !containsSecretLike(value);
}

function isValidNullableInt(value, min, max) {
  return value === null || (Number.isInteger(value) && value >= min && value <= max);
}

function isValidNullableNumber(value, min, max) {
  return (
    value === null ||
    (typeof value === 'number' && Number.isFinite(value) && value >= min && value <= max)
  );
}

function isValidCodeValue(value, maxLength) {
  if (value === null) {
    return true;
  }
  return (
    typeof value === 'string' &&
    value.length > 0 &&
    value.length <= maxLength &&
    CODE_PATTERN.test(value) &&
    !containsSecretLike(value)
  );
}

function isValidErrorCode(value) {
  return value === null || isValidCodeValue(value, STATUS_SNAPSHOT_LIMITS.lastErrorCode);
}

function isValidRuntime(runtime) {
  if (!hasExactKeys(runtime, RUNTIME_KEYS)) {
    return false;
  }
  if (!RUNTIME_STATUSES.includes(runtime.status)) {
    return false;
  }
  if (!isValidDisplayValue(runtime.sessionPhase, STATUS_SNAPSHOT_LIMITS.sessionPhase)) {
    return false;
  }
  if (runtime.media !== null && !MEDIA_STATES.includes(runtime.media)) {
    return false;
  }
  if (!isValidCodeValue(runtime.execution, STATUS_SNAPSHOT_LIMITS.execution)) {
    return false;
  }
  if (!isValidDisplayValue(runtime.encoder, STATUS_SNAPSHOT_LIMITS.encoder)) {
    return false;
  }
  if (
    !hasExactKeys(runtime.requested, ['scalePercent', 'maxFps']) ||
    !isValidNullableInt(runtime.requested.scalePercent, 1, 100) ||
    !isValidNullableInt(runtime.requested.maxFps, 1, 240)
  ) {
    return false;
  }
  if (
    !hasExactKeys(runtime.actual, ['scalePercent', 'maxFps', 'fps']) ||
    !isValidNullableInt(runtime.actual.scalePercent, 1, 100) ||
    !isValidNullableInt(runtime.actual.maxFps, 1, 240) ||
    !isValidNullableNumber(runtime.actual.fps, 0, 240)
  ) {
    return false;
  }
  if (
    !hasExactKeys(runtime.imageBuffer, ['count', 'maxImages', 'bytes', 'maxBytes']) ||
    !isValidNullableInt(runtime.imageBuffer.count, 0, MAX_BUFFER_IMAGES) ||
    !isValidNullableInt(runtime.imageBuffer.maxImages, 0, MAX_BUFFER_IMAGES) ||
    !isValidNullableInt(runtime.imageBuffer.bytes, 0, MAX_BUFFER_BYTES) ||
    !isValidNullableInt(runtime.imageBuffer.maxBytes, 0, MAX_BUFFER_BYTES)
  ) {
    return false;
  }
  return isValidErrorCode(runtime.lastErrorCode);
}

function isValidAgent(agent) {
  if (!hasExactKeys(agent, AGENT_KEYS)) {
    return false;
  }
  if (!AGENT_STATUSES.includes(agent.status)) {
    return false;
  }
  if (
    !isValidDisplayValue(agent.modelDisplayName, STATUS_SNAPSHOT_LIMITS.modelDisplayName)
  ) {
    return false;
  }
  if (!hasExactKeys(agent.turn, TURN_KEYS)) {
    return false;
  }
  if (
    !TURN_STATUSES.includes(agent.turn.status) ||
    !PREEMPTION_MODES.includes(agent.turn.preemptionMode) ||
    !PREEMPTION_EVENTS.includes(agent.turn.lastPreemption) ||
    !isValidNullableInt(agent.turn.pendingUserInputs, 0, 1000)
  ) {
    return false;
  }
  if (!hasExactKeys(agent.usage, USAGE_KEYS)) {
    return false;
  }
  for (const key of USAGE_KEYS) {
    if (!isValidNullableInt(agent.usage[key], 0, MAX_COUNT)) {
      return false;
    }
  }
  return true;
}

function isValidConnection(connection) {
  if (!hasExactKeys(connection, CONNECTION_KEYS)) {
    return false;
  }
  if (!CONNECTION_STATES.includes(connection.state)) {
    return false;
  }
  return isValidCodeValue(connection.reason, STATUS_SNAPSHOT_LIMITS.connectionReason);
}

function isValidExclusion(exclusion) {
  return (
    hasExactKeys(exclusion, EXCLUSION_KEYS) && EXCLUSION_STATUSES.includes(exclusion.status)
  );
}

// Strict card-side validation: rejects unknown keys, invalid enums, unbounded
// strings, and secret-like display text. Returns a fresh normalized snapshot or
// null when the payload must not be rendered.
export function validateStatusSnapshot(value) {
  if (!hasExactKeys(value, TOP_LEVEL_KEYS)) {
    return null;
  }
  if (value.schemaVersion !== STATUS_SNAPSHOT_SCHEMA_VERSION) {
    return null;
  }
  if (
    typeof value.generatedAt !== 'string' ||
    value.generatedAt.length > 40 ||
    !ISO_TIMESTAMP_PATTERN.test(value.generatedAt)
  ) {
    return null;
  }
  const parsedAt = Date.parse(value.generatedAt);
  if (!Number.isFinite(parsedAt) || new Date(parsedAt).toISOString() !== value.generatedAt) {
    return null;
  }
  if (
    !isValidRuntime(value.runtime) ||
    !isValidAgent(value.agent) ||
    !isValidConnection(value.connection) ||
    !isValidExclusion(value.exclusion)
  ) {
    return null;
  }
  return normalizeStatusSnapshot(value, { now: parsedAt });
}

// Low-frequency coalescer (default/maximum 5Hz). Leading update is delivered
// immediately; rapid updates within minIntervalMs keep only the latest pending
// value and deliver it on a trailing timer.
export function createStatusCoalescer(options = {}) {
  const emit = typeof options.emit === 'function' ? options.emit : () => {};
  const now = typeof options.now === 'function' ? options.now : () => Date.now();
  const schedule =
    typeof options.schedule === 'function'
      ? options.schedule
      : (fn, ms) => setTimeout(fn, ms);
  const cancelSchedule =
    typeof options.cancelSchedule === 'function'
      ? options.cancelSchedule
      : (handle) => clearTimeout(handle);

  const requestedInterval =
    typeof options.minIntervalMs === 'number' && Number.isFinite(options.minIntervalMs)
      ? options.minIntervalMs
      : STATUS_CARD_MIN_INTERVAL_MS;
  const minIntervalMs = Math.min(
    60000,
    Math.max(STATUS_CARD_MIN_INTERVAL_MS, requestedInterval),
  );

  let lastEmitAt = -Infinity;
  let hasPending = false;
  let pendingValue = null;
  let timer = null;

  function readNow() {
    const value = now();
    return typeof value === 'number' && Number.isFinite(value) ? value : Date.now();
  }

  function clearTimer() {
    if (timer !== null) {
      cancelSchedule(timer);
      timer = null;
    }
  }

  function push(value) {
    const at = readNow();
    if (lastEmitAt === -Infinity || at - lastEmitAt >= minIntervalMs) {
      clearTimer();
      hasPending = false;
      pendingValue = null;
      lastEmitAt = at;
      emit(value);
      return true;
    }

    pendingValue = value;
    hasPending = true;
    if (timer === null) {
      const waitMs = Math.max(0, minIntervalMs - (at - lastEmitAt));
      timer = schedule(() => {
        timer = null;
        if (!hasPending) {
          return;
        }
        const nextValue = pendingValue;
        pendingValue = null;
        hasPending = false;
        const current = readNow();
        const earliestAllowed = lastEmitAt + minIntervalMs;
        lastEmitAt = current >= earliestAllowed ? current : earliestAllowed;
        emit(nextValue);
      }, waitMs);
    }
    return false;
  }

  function flush() {
    clearTimer();
    if (!hasPending) {
      return false;
    }
    const value = pendingValue;
    pendingValue = null;
    hasPending = false;
    lastEmitAt = readNow();
    emit(value);
    return true;
  }

  function reset() {
    clearTimer();
    pendingValue = null;
    hasPending = false;
    lastEmitAt = -Infinity;
  }

  return {
    push,
    flush,
    reset,
    get pending() {
      return hasPending;
    },
    get lastEmitAt() {
      return lastEmitAt;
    },
    get minIntervalMs() {
      return minIntervalMs;
    },
  };
}
