'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const AGENT_OVERLAY_GET_CHANNEL = 'skydive:agent-overlay:get';
const AGENT_OVERLAY_STATE_CHANNEL = 'skydive:agent-overlay:state';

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

// Read-only passive overlay bridge: no controls, no input IPC, no Node APIs.
contextBridge.exposeInMainWorld(
  'skydiveAgentOverlay',
  Object.freeze({
    getState() {
      return ipcRenderer.invoke(AGENT_OVERLAY_GET_CHANNEL);
    },
    onState(callback) {
      return subscribe(AGENT_OVERLAY_STATE_CHANNEL, callback);
    },
  }),
);
