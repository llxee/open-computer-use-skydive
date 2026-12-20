import {
  resolveOverlayGraphics,
  validateOverlayMessagePayload,
} from './llm-message-model.mjs';

const SVG_NS = 'http://www.w3.org/2000/svg';
const SEVERITY_LABELS = {
  info: '提示',
  notice: '通知',
  warn: '注意',
  error: '错误',
};

const elements = {
  root: document.querySelector('#llm-message-root'),
  svg: document.querySelector('#llm-message-graphics'),
  bubble: document.querySelector('#llm-message-bubble'),
  source: document.querySelector('#llm-message-source'),
  severity: document.querySelector('#llm-message-severity'),
  text: document.querySelector('#llm-message-text'),
};

function setText(element, text) {
  if (element) {
    element.textContent = text;
  }
}

function svgElement(name, attributes = {}) {
  const node = document.createElementNS(SVG_NS, name);
  for (const [key, value] of Object.entries(attributes)) {
    node.setAttribute(key, String(value));
  }
  return node;
}

function clearGraphics() {
  if (elements.svg) {
    elements.svg.replaceChildren();
  }
}

function drawGraphic(g, width, height) {
  if (!elements.svg) {
    return;
  }
  const stroke = { stroke: '#38bdf8', 'stroke-width': 4, fill: 'none' };
  if (g.kind === 'arrow') {
    const x2 = g.x2 ?? g.x;
    const y2 = g.y2 ?? g.y;
    elements.svg.append(svgElement('line', { x1: g.x, y1: g.y, x2, y2, ...stroke }));
    elements.svg.append(
      svgElement('circle', { cx: g.x, cy: g.y, r: 6, fill: '#38bdf8' }),
    );
    const dx = x2 - g.x;
    const dy = y2 - g.y;
    const len = Math.hypot(dx, dy);
    if (len > 4) {
      const ux = dx / len;
      const uy = dy / len;
      const size = 14;
      const ax = x2 - ux * size;
      const ay = y2 - uy * size;
      const nx = -uy * (size / 2);
      const ny = ux * (size / 2);
      elements.svg.append(
        svgElement('polygon', {
          points: `${x2},${y2} ${ax + nx},${ay + ny} ${ax - nx},${ay - ny}`,
          fill: '#38bdf8',
        }),
      );
    }
  } else if (g.kind === 'rect' || g.kind === 'highlight') {
    const w = g.kind === 'highlight' ? 180 : 140;
    const h = g.kind === 'highlight' ? 64 : 96;
    const x = Math.max(0, Math.min(width - w, g.x - w / 2));
    const y = Math.max(0, Math.min(height - h, g.y - h / 2));
    elements.svg.append(
      svgElement('rect', {
        x,
        y,
        width: w,
        height: h,
        rx: g.kind === 'highlight' ? 8 : 4,
        fill: g.kind === 'highlight' ? 'rgba(250, 204, 21, 0.28)' : 'none',
        stroke: g.kind === 'highlight' ? '#facc15' : '#38bdf8',
        'stroke-width': g.kind === 'highlight' ? 3 : 4,
      }),
    );
  } else if (g.kind === 'circle' || g.kind === 'pointer') {
    elements.svg.append(
      svgElement('circle', {
        cx: g.x,
        cy: g.y,
        r: g.kind === 'pointer' ? 18 : 32,
        fill: g.kind === 'pointer' ? 'rgba(56, 189, 248, 0.35)' : 'none',
        stroke: '#38bdf8',
        'stroke-width': 4,
      }),
    );
  } else if (g.kind === 'line') {
    const x2 = g.x2 ?? Math.min(width - 1, g.x + 120);
    const y2 = g.y2 ?? g.y;
    elements.svg.append(svgElement('line', { x1: g.x, y1: g.y, x2, y2, ...stroke }));
  }
  if (g.label) {
    const text = svgElement('text', { x: g.x + 10, y: Math.max(16, g.y - 10), class: 'graphic-label' });
    text.textContent = g.label;
    elements.svg.append(text);
  }
}

function renderPayload(input) {
  const payload = validateOverlayMessagePayload(input);
  const visible = Boolean(
    payload && !payload.clear && (payload.message || payload.graphics.length > 0),
  );
  if (!elements.root) {
    return;
  }
  elements.root.dataset.visible = visible ? 'true' : 'false';
  if (!visible) {
    elements.root.dataset.severity = 'info';
    setText(elements.text, '');
    clearGraphics();
    if (elements.bubble) {
      elements.bubble.hidden = true;
    }
    return;
  }
  const severity = payload.message?.severity ?? 'info';
  elements.root.dataset.severity = severity;
  setText(elements.source, '模型消息');
  setText(elements.severity, SEVERITY_LABELS[severity] ?? '提示');
  if (payload.message) {
    setText(elements.text, payload.message.text);
    if (elements.bubble) {
      elements.bubble.hidden = false;
    }
  } else if (elements.bubble) {
    elements.bubble.hidden = true;
    setText(elements.text, '');
  }
  clearGraphics();
  const width = window.innerWidth || 1280;
  const height = window.innerHeight || 720;
  if (elements.svg) {
    elements.svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
  }
  for (const graphic of resolveOverlayGraphics(payload, {
    width,
    height,
    screenX: window.screenX,
    screenY: window.screenY,
    devicePixelRatio: window.devicePixelRatio,
  })) {
    drawGraphic(graphic, width, height);
  }
}

const bridge = globalThis.skydiveLlmMessageOverlay;

async function refresh() {
  if (!bridge || typeof bridge.getMessage !== 'function') {
    renderPayload(null);
    return;
  }
  try {
    renderPayload(await bridge.getMessage());
  } catch {
    renderPayload(null);
  }
}

document.documentElement.dataset.surface = 'llm-message-overlay';
renderPayload(null);

if (bridge && typeof bridge.onMessage === 'function') {
  try {
    bridge.onMessage((payload) => renderPayload(payload));
  } catch {
    // Subscription is best-effort; polling below still refreshes.
  }
}

void refresh();
setInterval(() => {
  void refresh();
}, 1000);
