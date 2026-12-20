// Pure, DOM-free, Electron-free model for the H-10 LLM-user overlay
// communication channel. It strictly validates/sanitizes ui.overlayMessage
// payloads relayed from the trusted main process, clamps normalized anchors to
// a viewport, and validates user quick/text replies. Model output is plain data
// only: no HTML/script/URL execution is ever represented here.

export const LLM_MESSAGE_SCHEMA_VERSION = 1;
export const LLM_MESSAGE_MAX_TEXT_CHARS = 500;
export const LLM_MESSAGE_MAX_LABEL_CHARS = 120;
export const LLM_MESSAGE_MAX_GRAPHICS = 8;
export const LLM_MESSAGE_MIN_TTL_MS = 500;
export const LLM_MESSAGE_MAX_TTL_MS = 60000;
export const LLM_MESSAGE_DEFAULT_TTL_MS = 8000;
export const LLM_MESSAGE_COORD_MIN = 0;
export const LLM_MESSAGE_COORD_MAX = 32767;
export const LLM_MESSAGE_MAX_ELEMENT_INDEX = 1000000;
export const LLM_MESSAGE_MAX_SNAPSHOT_ID_CHARS = 128;
export const LLM_MESSAGE_MAX_ID_CHARS = 128;
export const LLM_MESSAGE_MIN_REVISION = 1;
export const LLM_MESSAGE_MAX_REVISION = 1000000;
// Additive runtime-resolved element frame (screen physical pixels). The runtime
// only forwards frames inside these bounds; x/y may be negative on a
// multi-monitor virtual desktop.
export const LLM_MESSAGE_FRAME_COORD_MIN = -1000000;
export const LLM_MESSAGE_FRAME_COORD_MAX = 1000000;
export const LLM_MESSAGE_FRAME_SIZE_MIN = 1;
export const LLM_MESSAGE_FRAME_SIZE_MAX = 1000000;

export const LLM_MESSAGE_SEVERITIES = Object.freeze(['info', 'notice', 'warn', 'error']);
export const LLM_MESSAGE_GRAPHIC_KINDS = Object.freeze([
  'arrow',
  'rect',
  'circle',
  'line',
  'highlight',
  'label',
  'pointer',
]);

export const LLM_MESSAGE_QUICK_REPLIES = Object.freeze([
  Object.freeze({ id: 'ack', label: '确认/知道了' }),
  Object.freeze({ id: 'ignore', label: '忽略/关闭' }),
  Object.freeze({ id: 'stop', label: '停止' }),
  Object.freeze({ id: 'clarify', label: '需要澄清' }),
]);

export const LLM_MESSAGE_REDACTED_TEXT = '[redacted]';

const SECRET_PATTERNS = Object.freeze([
  /\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{6,}/i,
  /\b(?:sk|pk|rk|ghp|gho|ghs|github_pat|xoxb|xoxp|xoxa|AKIA|ASIA)[-_][A-Za-z0-9_-]{6,}/,
  /\b(?:token|secret|password|passwd|credential|api[_-]?key|authorization)\s*[:=]\s*\S+/i,
  /\b[A-Fa-f0-9]{32,}\b/,
  /[A-Za-z0-9_-]{40,}/,
]);

const MESSAGE_PAYLOAD_KEYS = Object.freeze([
  'version',
  'id',
  'revision',
  'seq',
  'sender',
  'sentAt',
  'clear',
  'message',
  'graphics',
]);
const MESSAGE_KEYS = Object.freeze(['text', 'severity', 'ttlMs']);
const GRAPHIC_KEYS = Object.freeze(['kind', 'anchor', 'label', 'ttlMs']);
const ANCHOR_KEYS = Object.freeze([
  'kind',
  'snapshotId',
  'elementIndex',
  'frame',
  'x',
  'y',
  'x2',
  'y2',
]);
const FRAME_KEYS = Object.freeze(['x', 'y', 'width', 'height']);

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function hasOwn(source, key) {
  return Object.prototype.hasOwnProperty.call(source, key);
}

function onlyAllowedKeys(object, allowed) {
  for (const key of Object.keys(object)) {
    if (!allowed.includes(key)) {
      return false;
    }
  }
  return true;
}

function isInt(value) {
  return typeof value === 'number' && Number.isSafeInteger(value);
}

function containsSecretLike(text) {
  return SECRET_PATTERNS.some((pattern) => pattern.test(text));
}

function stripUnsafeChars(text, allowNewlines) {
  const out = [];
  for (const ch of text) {
    const code = ch.codePointAt(0);
    if (code === 0x0a && allowNewlines) {
      out.push('\n');
      continue;
    }
    if (code === 0x0d) {
      continue;
    }
    if (
      code < 0x20 ||
      code === 0x7f ||
      (code >= 0x200e && code <= 0x200f) ||
      (code >= 0x202a && code <= 0x202e) ||
      (code >= 0x2066 && code <= 0x2069)
    ) {
      out.push(' ');
      continue;
    }
    out.push(ch);
  }
  return out.join('').trim();
}

// Shared bounded display-text sanitizer (also consumed by the agent overlay
// model): strips control/bidi characters, bounds length and redacts secrets.
export function cleanDisplayText(value, maxChars, allowNewlines) {
  if (typeof value !== 'string') {
    return null;
  }
  if (value.length > maxChars * 4) {
    return null;
  }
  const stripped = stripUnsafeChars(value, allowNewlines);
  if (stripped.length === 0) {
    return null;
  }
  // Reject over-limit content before redaction (a long token must not bypass
  // the bound by collapsing to a redaction marker) and never truncate.
  if (Array.from(stripped).length > maxChars) {
    return null;
  }
  const redacted = containsSecretLike(stripped) ? LLM_MESSAGE_REDACTED_TEXT : stripped;
  if (Array.from(redacted).length > maxChars) {
    return null;
  }
  return redacted;
}

function normalizeTTL(value) {
  if (value === undefined || value === null) {
    return { ok: true, value: LLM_MESSAGE_DEFAULT_TTL_MS };
  }
  if (
    !isInt(value) ||
    value < LLM_MESSAGE_MIN_TTL_MS ||
    value > LLM_MESSAGE_MAX_TTL_MS
  ) {
    return { ok: false, value: null };
  }
  return { ok: true, value };
}

function normalizeAnchorFrame(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, FRAME_KEYS)) {
    return null;
  }
  if (
    !isInt(value.x) ||
    !isInt(value.y) ||
    !isInt(value.width) ||
    !isInt(value.height) ||
    value.x < LLM_MESSAGE_FRAME_COORD_MIN ||
    value.x > LLM_MESSAGE_FRAME_COORD_MAX ||
    value.y < LLM_MESSAGE_FRAME_COORD_MIN ||
    value.y > LLM_MESSAGE_FRAME_COORD_MAX ||
    value.width < LLM_MESSAGE_FRAME_SIZE_MIN ||
    value.width > LLM_MESSAGE_FRAME_SIZE_MAX ||
    value.height < LLM_MESSAGE_FRAME_SIZE_MIN ||
    value.height > LLM_MESSAGE_FRAME_SIZE_MAX
  ) {
    return null;
  }
  return { x: value.x, y: value.y, width: value.width, height: value.height };
}

function normalizeAnchor(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, ANCHOR_KEYS)) {
    return null;
  }
  if (value.kind === 'element') {
    if (
      hasOwn(value, 'x') ||
      hasOwn(value, 'y') ||
      hasOwn(value, 'x2') ||
      hasOwn(value, 'y2')
    ) {
      return null;
    }
    if (
      typeof value.snapshotId !== 'string' ||
      value.snapshotId.length === 0 ||
      value.snapshotId.length > LLM_MESSAGE_MAX_SNAPSHOT_ID_CHARS ||
      /[\u0000-\u0020\u007f]/.test(value.snapshotId)
    ) {
      return null;
    }
    if (
      !isInt(value.elementIndex) ||
      value.elementIndex < 0 ||
      value.elementIndex > LLM_MESSAGE_MAX_ELEMENT_INDEX
    ) {
      return null;
    }
    const out = {
      kind: 'element',
      snapshotId: value.snapshotId,
      elementIndex: value.elementIndex,
    };
    if (hasOwn(value, 'frame')) {
      const frame = normalizeAnchorFrame(value.frame);
      if (!frame) {
        return null;
      }
      out.frame = frame;
    }
    return out;
  }
  if (value.kind === 'windowPoint') {
    if (
      hasOwn(value, 'snapshotId') ||
      hasOwn(value, 'elementIndex') ||
      hasOwn(value, 'frame')
    ) {
      return null;
    }
    if (
      !isInt(value.x) ||
      !isInt(value.y) ||
      value.x < LLM_MESSAGE_COORD_MIN ||
      value.x > LLM_MESSAGE_COORD_MAX ||
      value.y < LLM_MESSAGE_COORD_MIN ||
      value.y > LLM_MESSAGE_COORD_MAX
    ) {
      return null;
    }
    const out = { kind: 'windowPoint', x: value.x, y: value.y };
    const hasX2 = hasOwn(value, 'x2');
    const hasY2 = hasOwn(value, 'y2');
    if (hasX2 !== hasY2) {
      return null;
    }
    if (hasX2 && hasY2) {
      if (
        !isInt(value.x2) ||
        !isInt(value.y2) ||
        value.x2 < LLM_MESSAGE_COORD_MIN ||
        value.x2 > LLM_MESSAGE_COORD_MAX ||
        value.y2 < LLM_MESSAGE_COORD_MIN ||
        value.y2 > LLM_MESSAGE_COORD_MAX
      ) {
        return null;
      }
      out.x2 = value.x2;
      out.y2 = value.y2;
    }
    return out;
  }
  return null;
}

function normalizeMessage(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, MESSAGE_KEYS)) {
    return null;
  }
  const text = cleanDisplayText(value.text, LLM_MESSAGE_MAX_TEXT_CHARS, true);
  if (!text) {
    return null;
  }
  let severity = 'info';
  if (value.severity !== undefined && value.severity !== null) {
    if (
      typeof value.severity !== 'string' ||
      !LLM_MESSAGE_SEVERITIES.includes(value.severity)
    ) {
      return null;
    }
    severity = value.severity;
  }
  const ttl = normalizeTTL(value.ttlMs);
  if (!ttl.ok) {
    return null;
  }
  return { text, severity, ttlMs: ttl.value };
}

function normalizeGraphics(value) {
  if (value === undefined || value === null) {
    return { ok: true, value: [] };
  }
  if (!Array.isArray(value) || value.length > LLM_MESSAGE_MAX_GRAPHICS) {
    return { ok: false, value: null };
  }
  const out = [];
  for (const item of value) {
    if (!isPlainObject(item) || !onlyAllowedKeys(item, GRAPHIC_KEYS)) {
      return { ok: false, value: null };
    }
    if (typeof item.kind !== 'string' || !LLM_MESSAGE_GRAPHIC_KINDS.includes(item.kind)) {
      return { ok: false, value: null };
    }
    const ttl = normalizeTTL(item.ttlMs);
    if (!ttl.ok) {
      return { ok: false, value: null };
    }
    let label = '';
    if (item.label !== undefined && item.label !== null) {
      const cleaned = cleanDisplayText(item.label, LLM_MESSAGE_MAX_LABEL_CHARS, false);
      if (!cleaned) {
        return { ok: false, value: null };
      }
      label = cleaned;
    }
    if (item.kind === 'label' && !label) {
      return { ok: false, value: null };
    }
    let anchor = null;
    if (item.anchor !== undefined && item.anchor !== null) {
      anchor = normalizeAnchor(item.anchor);
      if (!anchor) {
        return { ok: false, value: null };
      }
    }
    out.push({ kind: item.kind, anchor, label, ttlMs: ttl.value });
  }
  return { ok: true, value: out };
}

// Strict validation/normalization of a ui.overlayMessage payload or clear
// command. Unknown keys, wrong version, spoofed sender, unknown enum values,
// malformed/out-of-bounds anchors, excess graphics and over-limit text reject
// the entire payload (returns null).
export function validateOverlayMessagePayload(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, MESSAGE_PAYLOAD_KEYS)) {
    return null;
  }
  if (value.version !== LLM_MESSAGE_SCHEMA_VERSION) {
    return null;
  }
  if (value.sender !== 'model') {
    return null;
  }
  if (value.seq !== undefined && (!isInt(value.seq) || value.seq < 0)) {
    return null;
  }
  let id = '';
  if (value.id !== undefined && value.id !== null) {
    if (
      typeof value.id !== 'string' ||
      value.id.length === 0 ||
      value.id.length > LLM_MESSAGE_MAX_ID_CHARS ||
      /[\u0000-\u001f\u007f]/.test(value.id)
    ) {
      return null;
    }
    id = value.id;
  }
  let revision = null;
  if (value.revision !== undefined && value.revision !== null) {
    if (
      id === '' ||
      !isInt(value.revision) ||
      value.revision < LLM_MESSAGE_MIN_REVISION ||
      value.revision > LLM_MESSAGE_MAX_REVISION
    ) {
      return null;
    }
    revision = value.revision;
  }
  let sentAt = null;
  if (value.sentAt !== undefined && value.sentAt !== null) {
    if (
      typeof value.sentAt !== 'string' ||
      value.sentAt.length === 0 ||
      value.sentAt.length > 64 ||
      /[\u0000-\u001f\u007f]/.test(value.sentAt)
    ) {
      return null;
    }
    sentAt = value.sentAt;
  }
  if (value.clear === true) {
    if (
      hasOwn(value, 'message') ||
      hasOwn(value, 'graphics') ||
      hasOwn(value, 'revision')
    ) {
      return null;
    }
    return {
      version: LLM_MESSAGE_SCHEMA_VERSION,
      id,
      revision: null,
      seq: value.seq ?? null,
      sender: 'model',
      sentAt,
      clear: true,
      message: null,
      graphics: [],
    };
  }
  if (value.clear !== undefined && value.clear !== false) {
    return null;
  }
  let message = null;
  if (value.message !== undefined && value.message !== null) {
    message = normalizeMessage(value.message);
    if (!message) {
      return null;
    }
  }
  const graphics = normalizeGraphics(value.graphics);
  if (!graphics.ok) {
    return null;
  }
  if (!message && graphics.value.length === 0) {
    return null;
  }
  return {
    version: LLM_MESSAGE_SCHEMA_VERSION,
    id,
    revision,
    seq: value.seq ?? null,
    sender: 'model',
    sentAt,
    clear: false,
    message,
    graphics: graphics.value,
  };
}

// Sequence ordering: accepts monotonically increasing seq (or payloads with no
// seq). Out-of-order/duplicate sequenced payloads are dropped.
export function shouldAcceptOverlaySeq(lastSeq, nextSeq) {
  if (nextSeq === null || nextSeq === undefined) {
    return true;
  }
  if (!isInt(nextSeq) || nextSeq < 0) {
    return false;
  }
  if (isInt(lastSeq) && lastSeq > 0 && nextSeq <= lastSeq) {
    return false;
  }
  return true;
}

function clamp(value, min, max) {
  if (max < min) {
    return min;
  }
  return Math.min(max, Math.max(min, value));
}

export function clampNormalizedPoint(point) {
  if (
    !isPlainObject(point) ||
    !isInt(point.x) ||
    !isInt(point.y)
  ) {
    return null;
  }
  const nx = clamp(point.x / LLM_MESSAGE_COORD_MAX, 0, 1);
  const ny = clamp(point.y / LLM_MESSAGE_COORD_MAX, 0, 1);
  return { nx, ny };
}

function finiteNumber(value, fallback) {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

// Maps a runtime-resolved element frame (screen physical pixels) to
// overlay-local CSS pixels using the overlay window's screen origin and the
// device pixel ratio. Frames fully outside the viewport are ignored; a
// partially visible frame is clamped to the viewport edge.
function resolveElementFramePoint(frame, width, height, origin) {
  if (!isPlainObject(frame) || width <= 0 || height <= 0) {
    return null;
  }
  if (
    !isInt(frame.x) ||
    !isInt(frame.y) ||
    !isInt(frame.width) ||
    !isInt(frame.height) ||
    frame.width <= 0 ||
    frame.height <= 0
  ) {
    return null;
  }
  const dpr = origin.devicePixelRatio;
  const left = frame.x / dpr - origin.screenX;
  const top = frame.y / dpr - origin.screenY;
  const right = (frame.x + frame.width) / dpr - origin.screenX;
  const bottom = (frame.y + frame.height) / dpr - origin.screenY;
  if (!(right > 0 && bottom > 0 && left < width && top < height)) {
    return null;
  }
  return {
    x: clamp(Math.round((left + right) / 2), 0, width - 1),
    y: clamp(Math.round((top + bottom) / 2), 0, height - 1),
  };
}

// Pure render mapping: resolves graphics to viewport pixel positions, clamping
// normalized windowPoint anchors inside the viewport. Element anchors resolve
// through the additive runtime-provided frame; anchors without a usable frame
// are returned with resolved=false and a safe viewport-center fallback (never
// drawn at an unobserved position).
export function resolveOverlayGraphics(message, viewport) {
  if (!message || !Array.isArray(message.graphics)) {
    return [];
  }
  const width =
    isPlainObject(viewport) && typeof viewport.width === 'number' && Number.isFinite(viewport.width) && viewport.width > 0
      ? Math.floor(viewport.width)
      : 0;
  const height =
    isPlainObject(viewport) && typeof viewport.height === 'number' && Number.isFinite(viewport.height) && viewport.height > 0
      ? Math.floor(viewport.height)
      : 0;
  const maxX = width > 0 ? width - 1 : 0;
  const maxY = height > 0 ? height - 1 : 0;
  const fallbackX = width > 0 ? Math.floor(width / 2) : 0;
  const fallbackY = height > 0 ? Math.floor(height * 0.4) : 0;
  const rawDpr = isPlainObject(viewport) ? finiteNumber(viewport.devicePixelRatio, 1) : 1;
  const origin = {
    screenX: isPlainObject(viewport) ? finiteNumber(viewport.screenX, 0) : 0,
    screenY: isPlainObject(viewport) ? finiteNumber(viewport.screenY, 0) : 0,
    devicePixelRatio: rawDpr > 0 ? rawDpr : 1,
  };
  return message.graphics.map((graphic) => {
    const anchor = graphic.anchor;
    if (anchor && anchor.kind === 'windowPoint') {
      const p = clampNormalizedPoint(anchor);
      const x = clamp(Math.round(p.nx * maxX), 0, maxX);
      const y = clamp(Math.round(p.ny * maxY), 0, maxY);
      const out = {
        kind: graphic.kind,
        label: graphic.label,
        ttlMs: graphic.ttlMs,
        resolved: true,
        fallback: false,
        anchorKind: 'windowPoint',
        x,
        y,
        x2: null,
        y2: null,
      };
      if (anchor.x2 !== undefined && anchor.y2 !== undefined) {
        const p2 = clampNormalizedPoint({ x: anchor.x2, y: anchor.y2 });
        out.x2 = clamp(Math.round(p2.nx * maxX), 0, maxX);
        out.y2 = clamp(Math.round(p2.ny * maxY), 0, maxY);
      }
      return out;
    }
    if (anchor && anchor.kind === 'element' && isPlainObject(anchor.frame)) {
      const point = resolveElementFramePoint(anchor.frame, width, height, origin);
      if (point) {
        return {
          kind: graphic.kind,
          label: graphic.label,
          ttlMs: graphic.ttlMs,
          resolved: true,
          fallback: false,
          anchorKind: 'element',
          x: point.x,
          y: point.y,
          x2: null,
          y2: null,
        };
      }
    }
    return {
      kind: graphic.kind,
      label: graphic.label,
      ttlMs: graphic.ttlMs,
      resolved: false,
      fallback: true,
      anchorKind: anchor ? anchor.kind : null,
      x: clamp(fallbackX, 0, maxX),
      y: clamp(fallbackY, 0, maxY),
      x2: null,
      y2: null,
    };
  });
}

const REPLY_KEYS = Object.freeze(['version', 'kind', 'quickReply', 'text']);
const QUICK_REPLY_IDS = Object.freeze(LLM_MESSAGE_QUICK_REPLIES.map((item) => item.id));

// Validates a user reply submitted from the explicit reply panel. Returns
// strict ui.overlayReply params or null.
export function validateOverlayReply(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, REPLY_KEYS)) {
    return null;
  }
  if (value.version !== LLM_MESSAGE_SCHEMA_VERSION) {
    return null;
  }
  if (value.kind === 'quick') {
    if (hasOwn(value, 'text')) {
      return null;
    }
    if (typeof value.quickReply !== 'string' || !QUICK_REPLY_IDS.includes(value.quickReply)) {
      return null;
    }
    return {
      version: LLM_MESSAGE_SCHEMA_VERSION,
      kind: 'quick',
      quickReply: value.quickReply,
    };
  }
  if (value.kind === 'text') {
    if (hasOwn(value, 'quickReply')) {
      return null;
    }
    if (typeof value.text !== 'string') {
      return null;
    }
    const trimmed = value.text.trim();
    if (trimmed.length === 0) {
      return null;
    }
    if (trimmed.length > LLM_MESSAGE_MAX_TEXT_CHARS * 4) {
      return null;
    }
    if (/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f\u200e\u200f\u202a-\u202e\u2066-\u2069]/.test(trimmed)) {
      return null;
    }
    if (Array.from(trimmed).length > LLM_MESSAGE_MAX_TEXT_CHARS) {
      return null;
    }
    return {
      version: LLM_MESSAGE_SCHEMA_VERSION,
      kind: 'text',
      text: trimmed,
    };
  }
  return null;
}

export function describeQuickReplies() {
  return LLM_MESSAGE_QUICK_REPLIES.map((item) => ({ ...item }));
}
