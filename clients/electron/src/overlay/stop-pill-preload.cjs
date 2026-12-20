'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const STOP_PILL_STATE_CHANNEL = 'skydive:stop-pill:state';
const STOP_PILL_STOP_CHANNEL = 'skydive:stop-pill:stop';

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

// Narrow stop-pill bridge: one read-only visibility subscription and one
// fixed ui.stop invoke. No Node APIs, no arbitrary runtime methods.
contextBridge.exposeInMainWorld(
  'skydiveStopPill',
  Object.freeze({
    onState(callback) {
      return subscribe(STOP_PILL_STATE_CHANNEL, callback);
    },
    stop() {
      return ipcRenderer.invoke(STOP_PILL_STOP_CHANNEL, { version: 1 });
    },
  }),
);
