'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const STATUS_CHANNEL = 'skydive:status:get';
const STATUS_CHANGED_CHANNEL = 'skydive:status:changed';
const WEBRTC_CREATE_OFFER_CHANNEL = 'skydive:webrtc:create-offer';
const WEBRTC_CLOSE_CHANNEL = 'skydive:webrtc:close';
const WEBRTC_ICE_CHANNEL = 'skydive:webrtc:ice';
const MEDIA_STATE_REPORT_CHANNEL = 'skydive:media:report-state';
const PREPARE_CAPTURE_INDICATOR_CHANNEL = 'skydive:capture:prepare-indicator';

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

contextBridge.exposeInMainWorld(
  'skydiveHost',
  Object.freeze({
    getStatus() {
      return ipcRenderer.invoke(STATUS_CHANNEL);
    },
    createWebRTCOffer(offerSdp) {
      return ipcRenderer.invoke(
        WEBRTC_CREATE_OFFER_CHANNEL,
        typeof offerSdp === 'string' ? offerSdp : null,
      );
    },
    closeWebRTCConnection(connectionId) {
      return ipcRenderer.invoke(
        WEBRTC_CLOSE_CHANNEL,
        typeof connectionId === 'string' ? connectionId : null,
      );
    },
    prepareCaptureIndicator(sessionInfo) {
      const payload =
        sessionInfo !== null &&
        typeof sessionInfo === 'object' &&
        typeof sessionInfo.sessionId === 'string' &&
        Number.isSafeInteger(sessionInfo.epoch) &&
        sessionInfo.epoch > 0
          ? { sessionId: sessionInfo.sessionId, epoch: sessionInfo.epoch }
          : null;
      return ipcRenderer.invoke(PREPARE_CAPTURE_INDICATOR_CHANNEL, payload);
    },
    reportMediaState(mediaState) {
      const payload =
        mediaState !== null && typeof mediaState === 'object' && typeof mediaState.state === 'string'
          ? { state: mediaState.state }
          : null;
      return ipcRenderer.invoke(MEDIA_STATE_REPORT_CHANNEL, payload);
    },
    onStatus(callback) {
      return subscribe(STATUS_CHANGED_CHANNEL, callback);
    },
    onIceCandidate(callback) {
      return subscribe(WEBRTC_ICE_CHANNEL, callback);
    },
  }),
);
