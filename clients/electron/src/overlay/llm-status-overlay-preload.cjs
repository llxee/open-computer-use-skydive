'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const LLM_STATUS_GET_CHANNEL = 'skydive:llm-status:get';
const LLM_STATUS_CHANGED_CHANNEL = 'skydive:llm-status:changed';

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

// Read-only status overlay bridge: no Node APIs, no controls, no click or
// approval IPC, and no way for the renderer to report or alter model phase.
contextBridge.exposeInMainWorld(
  'skydiveLlmOverlay',
  Object.freeze({
    getStatus() {
      return ipcRenderer.invoke(LLM_STATUS_GET_CHANNEL);
    },
    onStatus(callback) {
      return subscribe(LLM_STATUS_CHANGED_CHANNEL, callback);
    },
  }),
);
