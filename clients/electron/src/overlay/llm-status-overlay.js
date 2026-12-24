import { describeLlmOverlayStatus } from './llm-status-model.mjs';

const elements = {
  root: document.querySelector('#llm-status-overlay'),
  phase: document.querySelector('#llm-phase-label'),
  summaryRow: document.querySelector('#llm-summary-row'),
  summaryLabel: document.querySelector('#llm-summary-label'),
  summary: document.querySelector('#llm-summary'),
  noticeRow: document.querySelector('#llm-wait-notice-row'),
  notice: document.querySelector('#llm-wait-notice'),
};

function setText(element, text) {
  if (element) {
    element.textContent = text;
  }
}

function renderStatus(payload) {
  const view = describeLlmOverlayStatus(payload, Date.now());
  if (elements.root) {
    elements.root.dataset.visible = view.visible ? 'true' : 'false';
    elements.root.dataset.phase = view.phase ?? '';
  }
  if (!view.visible) {
    setText(elements.phase, '—');
    setText(elements.summaryLabel, '');
    setText(elements.summary, '');
    setText(elements.notice, '');
    if (elements.summaryRow) {
      elements.summaryRow.hidden = true;
    }
    if (elements.noticeRow) {
      elements.noticeRow.hidden = true;
    }
    return;
  }
  setText(elements.phase, view.label);
  setText(elements.summaryLabel, view.summaryLabel);
  setText(elements.summary, view.summary);
  setText(elements.notice, view.notice);
  if (elements.summaryRow) {
    elements.summaryRow.hidden = !view.summary;
  }
  if (elements.noticeRow) {
    elements.noticeRow.hidden = !view.notice;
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
