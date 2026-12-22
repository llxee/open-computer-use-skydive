'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const STATUS_CHANNEL = 'skydive:status:get';
const STATUS_CHANGED_CHANNEL = 'skydive:status:changed';
const WEBRTC_CREATE_OFFER_CHANNEL = 'skydive:webrtc:create-offer';
const WEBRTC_CLOSE_CHANNEL = 'skydive:webrtc:close';
const WEBRTC_ICE_CHANNEL = 'skydive:webrtc:ice';
const MEDIA_STATE_REPORT_CHANNEL = 'skydive:media:report-state';
const PREPARE_CAPTURE_INDICATOR_CHANNEL = 'skydive:capture:prepare-indicator';
const STATUS_CARD_SHOW_CHANNEL = 'skydive:status-card:show';
const STATUS_CARD_HIDE_CHANNEL = 'skydive:status-card:hide';
const STATUS_CARD_GET_CHANNEL = 'skydive:status-card:get';
const STATUS_CARD_UPDATE_CHANNEL = 'skydive:status-card:update';
const THINKING_SUMMARY_GET_CHANNEL = 'skydive:thinking-summary:get';
const THINKING_SUMMARY_SET_CHANNEL = 'skydive:thinking-summary:set';
const THINKING_SUMMARY_CHANGED_CHANNEL = 'skydive:thinking-summary:changed';
const DAILY_GET_STATE_CHANNEL = 'skydive:daily:get-state';
const DAILY_SUBMIT_CHANNEL = 'skydive:daily:submit';
const DAILY_CANCEL_CHANNEL = 'skydive:daily:cancel';
const DAILY_EVENT_CHANNEL = 'skydive:daily:event';
const DAILY_MAX_TASK_RUNES = 8000;

function validateDailyTaskInput(value) {
  if (typeof value !== 'string') {
    return { ok: false, error: 'daily/invalid-task' };
  }
  const text = value.trim();
  if (text.length === 0) {
    return { ok: false, error: 'daily/empty-task' };
  }
  if (text.includes('\u0000')) {
    return { ok: false, error: 'daily/invalid-task' };
  }
  if ([...text].length > DAILY_MAX_TASK_RUNES) {
    return { ok: false, error: 'daily/task-too-long' };
  }
  return { ok: true, text };
}

// Only narrow numeric media telemetry may cross the preload boundary for
// status-card updates; main additionally validates and rejects any unknown or
// unauthorized fields (runtime/agent/connection/exclusion status never pass).
function sanitizeTelemetryNumbers(source, allowedKeys) {
  if (source === null || typeof source !== 'object' || Array.isArray(source)) {
    return null;
  }
  const out = {};
  for (const key of Object.keys(source)) {
    if (!allowedKeys.includes(key)) {
      return null;
    }
    const value = source[key];
    if (value === null) {
      out[key] = null;
    } else if (typeof value === 'number' && Number.isFinite(value)) {
      out[key] = value;
    } else {
      return null;
    }
  }
  return out;
}

function sanitizeStatusTelemetryPayload(payload) {
  if (payload === null || typeof payload !== 'object' || Array.isArray(payload)) {
    return null;
  }
  const keys = Object.keys(payload);
  if (keys.length !== 1 || keys[0] !== 'telemetry') {
    return null;
  }
  const telemetry = payload.telemetry;
  if (telemetry === null || typeof telemetry !== 'object' || Array.isArray(telemetry)) {
    return null;
  }
  const telemetryKeys = Object.keys(telemetry);
  if (telemetryKeys.length === 0) {
    return null;
  }
  const out = {};
  for (const key of telemetryKeys) {
    if (key === 'requested') {
      const value = sanitizeTelemetryNumbers(telemetry.requested, ['scalePercent', 'maxFps']);
      if (value === null) {
        return null;
      }
      out.requested = value;
    } else if (key === 'actual') {
      const value = sanitizeTelemetryNumbers(telemetry.actual, ['scalePercent', 'maxFps', 'fps']);
      if (value === null) {
        return null;
      }
      out.actual = value;
    } else {
      return null;
    }
  }
  return { telemetry: out };
}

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
    showStatusCard() {
      return ipcRenderer.invoke(STATUS_CARD_SHOW_CHANNEL);
    },
    hideStatusCard() {
      return ipcRenderer.invoke(STATUS_CARD_HIDE_CHANNEL);
    },
    getStatusCard() {
      return ipcRenderer.invoke(STATUS_CARD_GET_CHANNEL);
    },
    updateStatusCard(payload) {
      return ipcRenderer.invoke(STATUS_CARD_UPDATE_CHANNEL, sanitizeStatusTelemetryPayload(payload));
    },
    getThinkingSummary() {
      return ipcRenderer.invoke(THINKING_SUMMARY_GET_CHANNEL);
    },
    setThinkingSummary(value) {
      const valid =
        typeof value === 'boolean' || value === 'auto' || value === 'off';
      if (!valid) {
        return Promise.resolve({ ok: false, error: 'invalid' });
      }
      return ipcRenderer.invoke(THINKING_SUMMARY_SET_CHANNEL, value);
    },
    onThinkingSummaryChanged(callback) {
      return subscribe(THINKING_SUMMARY_CHANGED_CHANNEL, callback);
    },
    getDailyState() {
      return ipcRenderer.invoke(DAILY_GET_STATE_CHANNEL);
    },
    submitDailyTask(text) {
      const validated = validateDailyTaskInput(text);
      if (!validated.ok) {
        return Promise.resolve({ ok: false, error: validated.error });
      }
      return ipcRenderer.invoke(DAILY_SUBMIT_CHANNEL, validated.text);
    },
    cancelDailyTask() {
      return ipcRenderer.invoke(DAILY_CANCEL_CHANNEL);
    },
    onDailyEvent(callback) {
      return subscribe(DAILY_EVENT_CHANNEL, callback);
    },
    onStatus(callback) {
      return subscribe(STATUS_CHANGED_CHANNEL, callback);
    },
    onIceCandidate(callback) {
      return subscribe(WEBRTC_ICE_CHANNEL, callback);
    },
  }),
);
