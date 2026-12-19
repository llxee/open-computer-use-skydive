'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const STATUS_CARD_READ_CHANNEL = 'skydive:status-card:read';
const STATUS_CARD_SNAPSHOT_CHANNEL = 'skydive:status-card:snapshot';

function subscribe(channel, callback) {
  if (typeof callback !== 'function') {
    return function unsubscribeNoop() {};
  }

  const listener = (_event, payload) => {
    try {
      callback(payload);
    } catch {
      // A card callback failure must not break the preload listener.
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

// Read-only status surface: no Node APIs, no controls, and no IPC that can
// authorize, alter, or control runtime/agent state.
contextBridge.exposeInMainWorld(
  'skydiveStatusCard',
  Object.freeze({
    getSnapshot() {
      return ipcRenderer.invoke(STATUS_CARD_READ_CHANNEL);
    },
    onSnapshot(callback) {
      return subscribe(STATUS_CARD_SNAPSHOT_CHANNEL, callback);
    },
  }),
);
