'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const LLM_MESSAGE_GET_CHANNEL = 'skydive:llm-message:get';
const LLM_MESSAGE_CHANGED_CHANNEL = 'skydive:llm-message:changed';

function subscribe(channel, callback) {
  if (typeof callback !== 'function') {
    return function unsubscribeNoop() {};
  }

  const listener = (_event, payload) => {
    try {
      callback(payload);
    } catch {
      // A renderer callback failure must not break the preload listener.
    }
  };

  ipcRenderer.on(channel, listener);
  return function unsubscribe() {
    try {
      ipcRenderer.removeListener(channel, listener);
    } catch {
      // Ignore unsubscribe failures.
    }
  };
}

// Read-only passive overlay bridge: no controls, no reply IPC, no Node APIs.
contextBridge.exposeInMainWorld(
  'skydiveLlmMessageOverlay',
  Object.freeze({
    getMessage() {
      return ipcRenderer.invoke(LLM_MESSAGE_GET_CHANNEL);
    },
    onMessage(callback) {
      return subscribe(LLM_MESSAGE_CHANGED_CHANNEL, callback);
    },
  }),
);
