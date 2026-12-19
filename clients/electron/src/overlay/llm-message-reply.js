import {
  LLM_MESSAGE_SCHEMA_VERSION,
  validateOverlayReply,
} from './llm-message-model.mjs';

const bridge = globalThis.skydiveLlmMessageReply;

const elements = {
  panel: document.querySelector('#llm-reply-panel'),
  quickRow: document.querySelector('#llm-reply-quick-row'),
  form: document.querySelector('#llm-reply-form'),
  input: document.querySelector('#llm-reply-input'),
  send: document.querySelector('#llm-reply-send'),
  status: document.querySelector('#llm-reply-status'),
};

let sending = false;

function setBusy(busy) {
  sending = busy;
  if (elements.quickRow) {
    for (const button of elements.quickRow.querySelectorAll('button[data-quick]')) {
      button.disabled = busy;
    }
  }
  if (elements.input) {
    elements.input.disabled = busy;
  }
  if (elements.send) {
    elements.send.disabled = busy;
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

async function submitReply(raw) {
  if (sending) {
    return;
  }
  const reply = validateOverlayReply(raw);
  if (!reply) {
    setStatus('回复内容无效', 'error');
    return;
  }
  if (!bridge || typeof bridge.sendReply !== 'function') {
    setStatus('回复通道不可用', 'error');
    return;
  }
  setBusy(true);
  setStatus('发送中…');
  try {
    const result = await bridge.sendReply(reply);
    if (result && result.ok === true) {
      setStatus('已提交给模型');
      if (elements.input) {
        elements.input.value = '';
      }
      if (reply.kind === 'quick' && reply.quickReply === 'ignore') {
        setStatus('已关闭显示');
      }
    } else {
      const reason =
        result && typeof result.error === 'string' && result.error.length > 0
          ? result.error
          : 'unavailable';
      setStatus(`未送达：${reason}`, 'error');
    }
  } catch {
    setStatus('未送达：unavailable', 'error');
  } finally {
    setBusy(false);
  }
}

document.documentElement.dataset.surface = 'llm-message-reply';

if (elements.quickRow) {
  elements.quickRow.addEventListener('click', (event) => {
    const target = event.target instanceof Element ? event.target.closest('button[data-quick]') : null;
    if (!target) {
      return;
    }
    const quick = target.getAttribute('data-quick');
    if (!quick) {
      return;
    }
    void submitReply({
      version: LLM_MESSAGE_SCHEMA_VERSION,
      kind: 'quick',
      quickReply: quick,
    });
  });
}

if (elements.form) {
  elements.form.addEventListener('submit', (event) => {
    event.preventDefault();
    const text = elements.input ? elements.input.value : '';
    void submitReply({
      version: LLM_MESSAGE_SCHEMA_VERSION,
      kind: 'text',
      text,
    });
  });
}
