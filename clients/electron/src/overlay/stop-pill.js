const bridge = globalThis.skydiveStopPill;

const elements = {
  button: document.querySelector('#stop-pill-button'),
  status: document.querySelector('#stop-pill-status'),
};

let pending = false;

function setPending(value) {
  pending = value;
  if (elements.button) {
    elements.button.disabled = value;
  }
}

function setStatus(text, state = '') {
  if (!elements.status) {
    return;
  }
  elements.status.textContent = text;
  if (state) {
    elements.status.dataset.state = state;
  } else {
    delete elements.status.dataset.state;
  }
}

// Errors cross the IPC boundary as bounded opaque tokens; never render
// arbitrary text from the response.
function boundedReason(value) {
  return typeof value === 'string' && /^[a-z_]{1,32}$/.test(value) ? value : 'unavailable';
}

async function requestStop() {
  if (pending) {
    return;
  }
  if (!bridge || typeof bridge.stop !== 'function') {
    setStatus('停止通道不可用', 'error');
    return;
  }
  setPending(true);
  setStatus('停止中…');
  try {
    const result = await bridge.stop();
    if (result && result.ok === true) {
      // Main hides the pill only after the runtime accepted the stop.
      setStatus('已停止');
    } else {
      setStatus(`未停止：${boundedReason(result && result.error)}`, 'error');
    }
  } catch {
    setStatus('未停止：unavailable', 'error');
  } finally {
    setPending(false);
  }
}

document.documentElement.dataset.surface = 'stop-pill';

if (elements.button) {
  elements.button.addEventListener('click', () => {
    void requestStop();
  });
}

if (bridge && typeof bridge.onState === 'function') {
  try {
    bridge.onState((state) => {
      if (state && state.visible === true) {
        setPending(false);
        setStatus('');
      }
    });
  } catch {
    // Visibility reset is best-effort; the pill still works without it.
  }
}
