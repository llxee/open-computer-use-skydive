import {
  resolveAnnotationGraphics,
  mapScreenPointToOverlay,
  validateAgentCursorPayload,
  validateOverlayAnnotationPayload,
} from './agent-overlay-model.mjs';

const SVG_NS = 'http://www.w3.org/2000/svg';
const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)';

const elements = {
  cursor: document.querySelector('#agent-cursor'),
  annotation: document.querySelector('#agent-annotation-layer'),
};

let lastCursorSeq = 0;
let lastAnnotationSeq = 0;
let lastCursorPosition = null;

function currentViewport() {
  return {
    width: window.innerWidth || 1280,
    height: window.innerHeight || 720,
    screenX: window.screenX,
    screenY: window.screenY,
    devicePixelRatio: window.devicePixelRatio,
  };
}

function prefersReducedMotion() {
  try {
    return window.matchMedia(REDUCED_MOTION_QUERY).matches;
  } catch {
    return false;
  }
}

function hideCursor() {
  if (!elements.cursor) {
    return;
  }
  elements.cursor.dataset.visible = 'false';
  lastCursorPosition = null;
}

function placeCursor(target, animate, durationMs) {
  if (!elements.cursor) {
    return;
  }
  elements.cursor.dataset.visible = 'true';
  const sameSpot =
    lastCursorPosition && lastCursorPosition.x === target.x && lastCursorPosition.y === target.y;
  if (!animate || durationMs <= 0 || prefersReducedMotion() || !lastCursorPosition) {
    elements.cursor.style.transition = 'none';
  } else if (!sameSpot) {
    elements.cursor.style.transition = `transform ${durationMs}ms ease-in-out`;
  } else {
    return;
  }
  elements.cursor.style.transform = `translate(${target.x}px, ${target.y}px)`;
  lastCursorPosition = target;
}

function renderCursor(input) {
  const payload = validateAgentCursorPayload(input);
  if (!payload || payload.seq <= lastCursorSeq) {
    return;
  }
  lastCursorSeq = payload.seq;
  if (payload.hidden) {
    hideCursor();
    return;
  }
  const target = mapScreenPointToOverlay({ x: payload.x, y: payload.y }, currentViewport());
  if (!target) {
    // Fully offscreen (primary display only in v0): never draw at a guessed spot.
    hideCursor();
    return;
  }
  placeCursor(target, payload.state === 'moving', payload.durationMs);
}

function svgElement(name, attributes = {}) {
  const node = document.createElementNS(SVG_NS, name);
  for (const [key, value] of Object.entries(attributes)) {
    node.setAttribute(key, String(value));
  }
  return node;
}

function clearAnnotations() {
  if (elements.annotation) {
    elements.annotation.replaceChildren();
  }
}

const STROKE = Object.freeze({
  stroke: '#f97316',
  'stroke-width': 3,
  fill: 'none',
  'stroke-linecap': 'round',
  'stroke-linejoin': 'round',
});

function appendArrowHead(x1, y1, x2, y2) {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const length = Math.hypot(dx, dy);
  if (length <= 4 || !elements.annotation) {
    return;
  }
  const ux = dx / length;
  const uy = dy / length;
  const size = 14;
  const baseX = x2 - ux * size;
  const baseY = y2 - uy * size;
  const normalX = -uy * (size / 2);
  const normalY = ux * (size / 2);
  elements.annotation.append(
    svgElement('polygon', {
      points: `${x2},${y2} ${baseX + normalX},${baseY + normalY} ${baseX - normalX},${baseY - normalY}`,
      fill: '#f97316',
    }),
  );
}

function drawGraphic(graphic, width, height) {
  if (!elements.annotation) {
    return;
  }
  if (graphic.kind === 'rect') {
    let x;
    let y;
    let w;
    let h;
    if (graphic.x2 !== null && graphic.y2 !== null) {
      x = Math.min(graphic.x, graphic.x2);
      y = Math.min(graphic.y, graphic.y2);
      w = Math.max(1, Math.abs(graphic.x2 - graphic.x));
      h = Math.max(1, Math.abs(graphic.y2 - graphic.y));
    } else {
      w = 160;
      h = 100;
      x = Math.max(0, Math.min(width - w, graphic.x - w / 2));
      y = Math.max(0, Math.min(height - h, graphic.y - h / 2));
    }
    elements.annotation.append(svgElement('rect', { x, y, width: w, height: h, rx: 6, ...STROKE }));
  } else if (graphic.kind === 'line' || graphic.kind === 'arrow') {
    const x2 = graphic.x2 ?? (graphic.kind === 'line' ? Math.min(width - 1, graphic.x + 120) : graphic.x);
    const y2 = graphic.y2 ?? graphic.y;
    elements.annotation.append(
      svgElement('line', { x1: graphic.x, y1: graphic.y, x2, y2, ...STROKE }),
    );
    if (graphic.kind === 'arrow') {
      appendArrowHead(graphic.x, graphic.y, x2, y2);
    }
  } else if (graphic.kind === 'highlight') {
    const w = 180;
    const h = 64;
    const x = Math.max(0, Math.min(width - w, graphic.x - w / 2));
    const y = Math.max(0, Math.min(height - h, graphic.y - h / 2));
    elements.annotation.append(
      svgElement('rect', {
        x,
        y,
        width: w,
        height: h,
        rx: 8,
        fill: 'rgba(250, 204, 21, 0.28)',
        stroke: '#facc15',
        'stroke-width': 3,
      }),
    );
  } else if (graphic.kind === 'pointer') {
    elements.annotation.append(
      svgElement('circle', {
        cx: graphic.x,
        cy: graphic.y,
        r: 18,
        fill: 'rgba(249, 115, 22, 0.35)',
        stroke: '#f97316',
        'stroke-width': 3,
      }),
    );
  } else if (graphic.kind === 'circle') {
    elements.annotation.append(
      svgElement('circle', { cx: graphic.x, cy: graphic.y, r: 32, ...STROKE }),
    );
  } else if (graphic.kind === 'ellipse') {
    elements.annotation.append(
      svgElement('ellipse', { cx: graphic.x, cy: graphic.y, rx: 48, ry: 28, ...STROKE }),
    );
  } else if (graphic.kind === 'text' && graphic.text) {
    const node = svgElement('text', {
      x: graphic.x,
      y: graphic.y,
      class: 'annotation-text',
    });
    node.textContent = graphic.text;
    elements.annotation.append(node);
  } else if (graphic.kind === 'label' && graphic.label) {
    const node = svgElement('text', {
      x: graphic.x,
      y: graphic.y,
      class: 'annotation-label',
    });
    node.textContent = graphic.label;
    elements.annotation.append(node);
  } else if (graphic.kind === 'polyline' || graphic.kind === 'brush') {
    if (graphic.points.length === 0) {
      return;
    }
    elements.annotation.append(
      svgElement('polyline', {
        points: graphic.points.map((point) => `${point.x},${point.y}`).join(' '),
        fill: 'none',
        stroke: '#f97316',
        'stroke-width': graphic.kind === 'brush' ? 6 : 3,
        'stroke-linecap': 'round',
        'stroke-linejoin': 'round',
        opacity: graphic.kind === 'brush' ? 0.75 : 1,
      }),
    );
  }
  if (graphic.label && graphic.kind !== 'label') {
    const node = svgElement('text', {
      x: graphic.x + 10,
      y: Math.max(16, graphic.y - 10),
      class: 'annotation-label',
    });
    node.textContent = graphic.label;
    elements.annotation.append(node);
  }
}

function renderAnnotation(input) {
  const payload = validateOverlayAnnotationPayload(input);
  if (!payload || payload.seq <= lastAnnotationSeq) {
    return;
  }
  lastAnnotationSeq = payload.seq;
  clearAnnotations();
  if (payload.clear) {
    return;
  }
  const view = currentViewport();
  const width = Math.max(1, Math.floor(view.width));
  const height = Math.max(1, Math.floor(view.height));
  if (elements.annotation) {
    elements.annotation.setAttribute('viewBox', `0 0 ${width} ${height}`);
  }
  for (const graphic of resolveAnnotationGraphics(payload.graphics, view)) {
    if (graphic.resolved) {
      drawGraphic(graphic, width, height);
    }
  }
}

function renderState(state) {
  if (!state || typeof state !== 'object') {
    return;
  }
  if (state.cursor !== undefined && state.cursor !== null) {
    renderCursor(state.cursor);
  }
  if (state.annotation !== undefined && state.annotation !== null) {
    renderAnnotation(state.annotation);
  }
}

const bridge = globalThis.skydiveAgentOverlay;

async function refresh() {
  if (!bridge || typeof bridge.getState !== 'function') {
    return;
  }
  try {
    renderState(await bridge.getState());
  } catch {
    // Keep the last rendered state; the subscription remains the primary path.
  }
}

document.documentElement.dataset.surface = 'agent-overlay';

if (bridge && typeof bridge.onState === 'function') {
  try {
    bridge.onState((state) => renderState(state));
  } catch {
    // Subscription is best-effort; the one-shot refresh below still runs.
  }
}

void refresh();
