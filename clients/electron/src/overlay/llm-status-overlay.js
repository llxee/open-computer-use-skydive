import { describeLlmOverlayStatus } from './llm-status-model.mjs';

const elements = {
  root: document.querySelector('#llm-status-overlay'),
  phase: document.querySelector('#llm-phase-label'),
  summaryRow: document.querySelector('#llm-summary-row'),
  summaryLabel: document.querySelector('#llm-summary-label'),
  summary: document.querySelector('#llm-summary'),
};

function setText(element, text) {
  if (element) {
    element.textContent = text;
  }
}

function renderStatus(payload) {
  const view = describeLlmOverlayStatus(payload);
  if (elements.root) {
    elements.root.dataset.visible = view.visible ? 'true' : 'false';
    elements.root.dataset.phase = view.phase ?? '';
  }
  if (!view.visible) {
    setText(elements.phase, '—');
    setText(elements.summaryLabel, '');
    setText(elements.summary, '');
    if (elements.summaryRow) {
      elements.summaryRow.hidden = true;
    }
    return;
  }
  setText(elements.phase, view.label);
  setText(elements.summaryLabel, view.summaryLabel);
  setText(elements.summary, view.summary);
  if (elements.summaryRow) {
    elements.summaryRow.hidden = !view.summary;
  }
}

function renderHidden() {
  renderStatus(null);
}

const bridge = globalThis.skydiveLlmOverlay;

async function refreshStatus() {
  if (!bridge || typeof bridge.getStatus !== 'function') {
    renderHidden();
    return;
  }
  try {
    renderStatus(await bridge.getStatus());
  } catch {
    renderHidden();
  }
}

document.documentElement.dataset.surface = 'llm-status-overlay';
renderHidden();

if (bridge && typeof bridge.onStatus === 'function') {
  try {
    bridge.onStatus((payload) => {
      renderStatus(payload);
    });
  } catch {
    // Subscription is best-effort; polling below still refreshes status.
  }
}

void refreshStatus();
setInterval(() => {
  void refreshStatus();
}, 1000);
