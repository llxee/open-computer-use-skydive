// Pure, DOM-free, Electron-free model for the H-8 agent cursor overlay,
// annotation overlay and stop pill. It strictly validates the ui.agentCursor,
// ui.overlayAnnotation and ui.chrome notifications (and the ui.stop request /
// result) relayed from the trusted main process, maps absolute physical screen
// pixels to overlay-local CSS pixels, and resolves annotation graphics to safe
// numeric geometry. Model output is plain data only: no HTML/script/URL
// execution is ever represented here.
//
// Annotation graphics follow the shared overlay-message graphics schema:
// {kind, anchor?, label?, ttlMs} (+ points/text for the extended vector kinds).
// `windowPoint` anchors are normalized window coordinates (0..32767, mapped to
// the overlay viewport exactly like the LLM message overlay); `screen` anchors
// are absolute physical screen pixels on the primary display and are mapped
// through the overlay window origin + device pixel ratio.

import { cleanDisplayText } from './llm-message-model.mjs';

export const AGENT_OVERLAY_SCHEMA_VERSION = 1;

export const AGENT_CURSOR_STATES = Object.freeze(['moving', 'visible', 'hidden']);
// Matches the runtime cursor.move bounds (physical screen pixels, 0..5000 ms).
export const AGENT_CURSOR_COORD_ABS_MAX = 100000;
export const AGENT_CURSOR_MAX_DURATION_MS = 5000;
export const AGENT_CURSOR_MAX_MOVE_ID = 1000000000;

export const AGENT_ANNOTATION_MAX_GRAPHICS = 8;
export const AGENT_ANNOTATION_MAX_TEXT_CHARS = 500;
export const AGENT_ANNOTATION_MAX_LABEL_CHARS = 120;
export const AGENT_ANNOTATION_MAX_POINTS = 256;
export const AGENT_ANNOTATION_MIN_TTL_MS = 500;
export const AGENT_ANNOTATION_MAX_TTL_MS = 60000;
export const AGENT_ANNOTATION_DEFAULT_TTL_MS = 8000;
// Shared overlay message anchor bound (normalized window coordinates).
export const AGENT_WINDOW_POINT_MAX = 32767;
// Screen anchors are physical pixels; they may be negative/large on a
// multi-monitor virtual desktop.
export const AGENT_SCREEN_COORD_ABS_MAX = 1000000;

export const AGENT_ANNOTATION_GRAPHIC_KINDS = Object.freeze([
  'arrow',
  'rect',
  'circle',
  'line',
  'ellipse',
  'text',
  'label',
  'polyline',
  'brush',
  'highlight',
  'pointer',
]);

export const AGENT_ANNOTATION_ANCHOR_KINDS = Object.freeze(['windowPoint', 'screen']);

// A point this far outside the overlay viewport is considered fully offscreen
// and ignored; anything within the margin is clamped to the viewport edge so a
// cursor glyph or annotation stroke that is still partially visible stays
// reachable.
export const AGENT_OVERLAY_EDGE_MARGIN = 32;

const CURSOR_KEYS = Object.freeze([
  'version',
  'seq',
  'visible',
  'state',
  'x',
  'y',
  'durationMs',
  'moveId',
  // Derived by validateAgentCursorPayload and re-validated by the renderer;
  // accepted on input but always recomputed below.
  'hidden',
]);

const ANNOTATION_KEYS = Object.freeze(['version', 'seq', 'clear', 'graphics']);

const GRAPHIC_KEYS = Object.freeze([
  'kind',
  'anchor',
  'points',
  'text',
  'label',
  'ttlMs',
]);

const ANCHOR_KEYS = Object.freeze(['kind', 'x', 'y', 'x2', 'y2']);
const POINT_KEYS = Object.freeze(['x', 'y']);
const CHROME_KEYS = Object.freeze(['version', 'stop']);
const CHROME_STOP_KEYS = Object.freeze(['visible']);
const STOP_REQUEST_KEYS = Object.freeze(['version']);
const STOP_RESULT_KEYS = Object.freeze(['ok', 'version']);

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

function isPositiveSeq(value) {
  return isInt(value) && value > 0;
}

function isCursorCoord(value) {
  return isInt(value) && Math.abs(value) <= AGENT_CURSOR_COORD_ABS_MAX;
}

function normalizePoint(value, min, max) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, POINT_KEYS)) {
    return null;
  }
  if (!isInt(value.x) || !isInt(value.y)) {
    return null;
  }
  if (value.x < min || value.x > max || value.y < min || value.y > max) {
    return null;
  }
  return { x: value.x, y: value.y };
}

// Sequence ordering for the cursor and annotation streams (both require
// seq:int>0): only strictly newer payloads are accepted; duplicates and stale
// out-of-order payloads are dropped.
export function shouldAcceptAgentSeq(lastSeq, nextSeq) {
  if (!isPositiveSeq(nextSeq)) {
    return false;
  }
  return !isInt(lastSeq) || nextSeq > lastSeq;
}

// Strict validation/normalization of a ui.agentCursor notification. Unknown
// keys, wrong version, non-integer/out-of-range coordinates, an unknown state
// or an over-limit duration/moveId reject the entire payload (returns null).
export function validateAgentCursorPayload(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, CURSOR_KEYS)) {
    return null;
  }
  if (value.version !== AGENT_OVERLAY_SCHEMA_VERSION) {
    return null;
  }
  if (!isPositiveSeq(value.seq)) {
    return null;
  }
  if (typeof value.visible !== 'boolean') {
    return null;
  }
  if (typeof value.state !== 'string' || !AGENT_CURSOR_STATES.includes(value.state)) {
    return null;
  }
  if (!isCursorCoord(value.x) || !isCursorCoord(value.y)) {
    return null;
  }
  if (
    !isInt(value.durationMs) ||
    value.durationMs < 0 ||
    value.durationMs > AGENT_CURSOR_MAX_DURATION_MS
  ) {
    return null;
  }
  if (value.hidden !== undefined && typeof value.hidden !== 'boolean') {
    return null;
  }
  if (!isInt(value.moveId) || value.moveId < 0 || value.moveId > AGENT_CURSOR_MAX_MOVE_ID) {
    return null;
  }
  return {
    version: AGENT_OVERLAY_SCHEMA_VERSION,
    seq: value.seq,
    visible: value.visible,
    state: value.state,
    hidden: !value.visible || value.state === 'hidden',
    x: value.x,
    y: value.y,
    durationMs: value.durationMs,
    moveId: value.moveId,
  };
}

function normalizeTtl(value) {
  if (value === undefined || value === null) {
    return { ok: true, value: AGENT_ANNOTATION_DEFAULT_TTL_MS };
  }
  if (
    !isInt(value) ||
    value < AGENT_ANNOTATION_MIN_TTL_MS ||
    value > AGENT_ANNOTATION_MAX_TTL_MS
  ) {
    return { ok: false, value: null };
  }
  return { ok: true, value };
}

// windowPoint anchors are normalized window coordinates (0..32767, the shared
// overlay message bound); screen anchors are physical screen pixels.
function normalizeAnchor(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, ANCHOR_KEYS)) {
    return null;
  }
  if (typeof value.kind !== 'string' || !AGENT_ANNOTATION_ANCHOR_KINDS.includes(value.kind)) {
    return null;
  }
  if (!isInt(value.x) || !isInt(value.y)) {
    return null;
  }
  const min = value.kind === 'windowPoint' ? 0 : -AGENT_SCREEN_COORD_ABS_MAX;
  const max = value.kind === 'windowPoint' ? AGENT_WINDOW_POINT_MAX : AGENT_SCREEN_COORD_ABS_MAX;
  if (value.x < min || value.x > max || value.y < min || value.y > max) {
    return null;
  }
  const hasX2 = hasOwn(value, 'x2');
  const hasY2 = hasOwn(value, 'y2');
  if (hasX2 !== hasY2) {
    return null;
  }
  const out = { kind: value.kind, x: value.x, y: value.y };
  if (hasX2) {
    if (
      !isInt(value.x2) ||
      !isInt(value.y2) ||
      value.x2 < min ||
      value.x2 > max ||
      value.y2 < min ||
      value.y2 > max
    ) {
      return null;
    }
    out.x2 = value.x2;
    out.y2 = value.y2;
  }
  return out;
}

function normalizeGraphic(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, GRAPHIC_KEYS)) {
    return null;
  }
  if (
    typeof value.kind !== 'string' ||
    !AGENT_ANNOTATION_GRAPHIC_KINDS.includes(value.kind)
  ) {
    return null;
  }

  let anchor = null;
  if (value.anchor !== undefined && value.anchor !== null) {
    anchor = normalizeAnchor(value.anchor);
    if (!anchor) {
      return null;
    }
  }

  let points = [];
  if (value.kind === 'polyline' || value.kind === 'brush') {
    if (!Array.isArray(value.points)) {
      return null;
    }
    const minPoints = value.kind === 'polyline' ? 2 : 1;
    if (value.points.length < minPoints || value.points.length > AGENT_ANNOTATION_MAX_POINTS) {
      return null;
    }
    const min = anchor && anchor.kind === 'screen' ? -AGENT_SCREEN_COORD_ABS_MAX : 0;
    const max =
      anchor && anchor.kind === 'screen' ? AGENT_SCREEN_COORD_ABS_MAX : AGENT_WINDOW_POINT_MAX;
    for (const item of value.points) {
      const point = normalizePoint(item, min, max);
      if (!point) {
        return null;
      }
      points.push(point);
    }
  } else if (hasOwn(value, 'points')) {
    return null;
  }

  let text = '';
  if (value.kind === 'text') {
    text = cleanDisplayText(value.text, AGENT_ANNOTATION_MAX_TEXT_CHARS, false);
    if (!text) {
      return null;
    }
  } else if (hasOwn(value, 'text')) {
    return null;
  }

  let label = '';
  if (value.kind === 'label') {
    label = cleanDisplayText(value.label, AGENT_ANNOTATION_MAX_LABEL_CHARS, false);
    if (!label) {
      return null;
    }
  } else if (value.label !== undefined && value.label !== null) {
    label = cleanDisplayText(value.label, AGENT_ANNOTATION_MAX_LABEL_CHARS, false);
    if (!label) {
      return null;
    }
  }

  const ttl = normalizeTtl(value.ttlMs);
  if (!ttl.ok) {
    return null;
  }
  // Emit only the fields valid for this kind so the normalized payload passes
  // strict re-validation (the renderer validates what main forwards).
  const out = { kind: value.kind, anchor, ttlMs: ttl.value };
  if (value.kind === 'polyline' || value.kind === 'brush') {
    out.points = points;
  }
  if (value.kind === 'text') {
    out.text = text;
  }
  if (label) {
    out.label = label;
  }
  return out;
}

function normalizeGraphics(value) {
  if (!Array.isArray(value) || value.length > AGENT_ANNOTATION_MAX_GRAPHICS) {
    return null;
  }
  const out = [];
  for (const item of value) {
    const graphic = normalizeGraphic(item);
    if (!graphic) {
      return null;
    }
    out.push(graphic);
  }
  return out;
}

// Strict validation/normalization of a ui.overlayAnnotation notification.
// `clear:true` removes everything and may not carry graphics; otherwise the
// bounded graphics list is validated (shape kinds, anchors, bounded text/point
// counts). Any invalid entry rejects the whole payload.
export function validateOverlayAnnotationPayload(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, ANNOTATION_KEYS)) {
    return null;
  }
  if (value.version !== AGENT_OVERLAY_SCHEMA_VERSION) {
    return null;
  }
  if (!isPositiveSeq(value.seq)) {
    return null;
  }
  if (value.clear !== undefined && typeof value.clear !== 'boolean') {
    return null;
  }
  if (value.clear === true) {
    if (hasOwn(value, 'graphics') && (!Array.isArray(value.graphics) || value.graphics.length > 0)) {
      return null;
    }
    return {
      version: AGENT_OVERLAY_SCHEMA_VERSION,
      seq: value.seq,
      clear: true,
      graphics: [],
    };
  }
  if (!hasOwn(value, 'graphics')) {
    return null;
  }
  const graphics = normalizeGraphics(value.graphics);
  if (!graphics) {
    return null;
  }
  return {
    version: AGENT_OVERLAY_SCHEMA_VERSION,
    seq: value.seq,
    clear: false,
    graphics,
  };
}

// Strict validation/normalization of a ui.chrome notification. Only the stop
// pill visibility is modeled in v0.
export function validateUiChromePayload(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, CHROME_KEYS)) {
    return null;
  }
  if (value.version !== AGENT_OVERLAY_SCHEMA_VERSION || !hasOwn(value, 'stop')) {
    return null;
  }
  const stop = value.stop;
  if (
    !isPlainObject(stop) ||
    !onlyAllowedKeys(stop, CHROME_STOP_KEYS) ||
    typeof stop.visible !== 'boolean'
  ) {
    return null;
  }
  return {
    version: AGENT_OVERLAY_SCHEMA_VERSION,
    stop: { visible: stop.visible },
  };
}

// Strict validation of the ui.stop request params sent by the stop pill.
export function validateUiStopParams(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, STOP_REQUEST_KEYS)) {
    return null;
  }
  if (value.version !== AGENT_OVERLAY_SCHEMA_VERSION) {
    return null;
  }
  return { version: AGENT_OVERLAY_SCHEMA_VERSION };
}

// Strict validation of the ui.stop result: exactly {ok:true, version:1}.
export function validateUiStopResult(value) {
  if (!isPlainObject(value) || !onlyAllowedKeys(value, STOP_RESULT_KEYS)) {
    return null;
  }
  if (value.ok !== true || value.version !== AGENT_OVERLAY_SCHEMA_VERSION) {
    return null;
  }
  return { ok: true, version: AGENT_OVERLAY_SCHEMA_VERSION };
}

function clamp(value, min, max) {
  if (max < min) {
    return min;
  }
  return Math.min(max, Math.max(min, value));
}

function finiteNumber(value, fallback) {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

function normalizeViewport(viewport) {
  if (!isPlainObject(viewport)) {
    return null;
  }
  const width =
    typeof viewport.width === 'number' && Number.isFinite(viewport.width) && viewport.width > 0
      ? Math.floor(viewport.width)
      : 0;
  const height =
    typeof viewport.height === 'number' && Number.isFinite(viewport.height) && viewport.height > 0
      ? Math.floor(viewport.height)
      : 0;
  if (width <= 0 || height <= 0) {
    return null;
  }
  const rawDpr = finiteNumber(viewport.devicePixelRatio, 1);
  return {
    width,
    height,
    screenX: finiteNumber(viewport.screenX, 0),
    screenY: finiteNumber(viewport.screenY, 0),
    devicePixelRatio: rawDpr > 0 ? rawDpr : 1,
  };
}

// Maps an absolute physical screen pixel point (primary display) to
// overlay-local CSS pixels using the overlay window's screen origin and the
// device pixel ratio (same approach as the LLM message element-frame mapping).
// Points fully offscreen (beyond the edge margin) are ignored (null); points
// near/over the edge are clamped into the viewport.
export function mapScreenPointToOverlay(point, viewport) {
  const normalizedPoint = normalizePoint(
    point,
    -AGENT_SCREEN_COORD_ABS_MAX,
    AGENT_SCREEN_COORD_ABS_MAX,
  );
  const view = normalizeViewport(viewport);
  if (!normalizedPoint || !view) {
    return null;
  }
  const localX = normalizedPoint.x / view.devicePixelRatio - view.screenX;
  const localY = normalizedPoint.y / view.devicePixelRatio - view.screenY;
  if (!Number.isFinite(localX) || !Number.isFinite(localY)) {
    return null;
  }
  const margin = AGENT_OVERLAY_EDGE_MARGIN;
  if (
    localX < -margin ||
    localY < -margin ||
    localX > view.width + margin ||
    localY > view.height + margin
  ) {
    return null;
  }
  return {
    x: clamp(Math.round(localX), 0, view.width - 1),
    y: clamp(Math.round(localY), 0, view.height - 1),
  };
}

// Maps a normalized overlay window point (0..32767) into the viewport,
// matching the LLM message overlay windowPoint mapping.
export function mapWindowPointToOverlay(point, viewport) {
  const normalizedPoint = normalizePoint(point, 0, AGENT_WINDOW_POINT_MAX);
  const view = normalizeViewport(viewport);
  if (!normalizedPoint || !view) {
    return null;
  }
  const maxX = view.width - 1;
  const maxY = view.height - 1;
  return {
    x: clamp(Math.round((normalizedPoint.x / AGENT_WINDOW_POINT_MAX) * maxX), 0, maxX),
    y: clamp(Math.round((normalizedPoint.y / AGENT_WINDOW_POINT_MAX) * maxY), 0, maxY),
  };
}

function resolvePoint(point, space, view) {
  return space === 'screen'
    ? mapScreenPointToOverlay(point, view)
    : mapWindowPointToOverlay(point, view);
}

// Pure render mapping for annotation graphics: resolves each anchor (and
// optional second corner / point list) to overlay-local CSS pixels.
// Graphics without an anchor, or whose screen geometry is fully offscreen, are
// returned with `resolved:false` so the renderer can skip them instead of
// drawing at a made-up position. Expects graphics already normalized by
// validateOverlayAnnotationPayload; invalid input resolves to an empty list.
export function resolveAnnotationGraphics(graphics, viewport) {
  if (!Array.isArray(graphics)) {
    return [];
  }
  const view = normalizeViewport(viewport);
  if (!view) {
    return [];
  }
  const out = [];
  for (const graphic of graphics) {
    const unresolved = {
      kind: graphic && graphic.kind ? graphic.kind : 'unknown',
      resolved: false,
      anchorKind: graphic && graphic.anchor ? graphic.anchor.kind : null,
      x: 0,
      y: 0,
      x2: null,
      y2: null,
      points: [],
      text: '',
      label: '',
      ttlMs: AGENT_ANNOTATION_DEFAULT_TTL_MS,
    };
    if (!graphic || !graphic.anchor) {
      out.push(unresolved);
      continue;
    }
    const anchor = resolvePoint(
      { x: graphic.anchor.x, y: graphic.anchor.y },
      graphic.anchor.kind,
      view,
    );
    if (!anchor) {
      out.push(unresolved);
      continue;
    }
    let x2 = null;
    let y2 = null;
    if (graphic.anchor.x2 !== undefined && graphic.anchor.y2 !== undefined) {
      const second = resolvePoint(
        { x: graphic.anchor.x2, y: graphic.anchor.y2 },
        graphic.anchor.kind,
        view,
      );
      if (second) {
        x2 = second.x;
        y2 = second.y;
      }
    }
    const points = [];
    if (Array.isArray(graphic.points) && graphic.points.length > 0) {
      for (const point of graphic.points) {
        const mapped = resolvePoint(point, graphic.anchor.kind, view);
        if (mapped) {
          points.push(mapped);
        }
      }
      const minPoints = graphic.kind === 'polyline' ? 2 : 1;
      if (points.length < minPoints) {
        out.push(unresolved);
        continue;
      }
    }
    out.push({
      kind: graphic.kind,
      resolved: true,
      anchorKind: graphic.anchor.kind,
      x: anchor.x,
      y: anchor.y,
      x2,
      y2,
      points,
      text: graphic.text,
      label: graphic.label,
      ttlMs: graphic.ttlMs,
    });
  }
  return out;
}
