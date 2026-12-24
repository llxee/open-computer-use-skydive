import {
  MAX_DAILY_APP_NAME_CHARS,
  MAX_DAILY_APP_SHORTCUTS,
  MAX_DAILY_APP_SHORTCUT_NOTE_CHARS,
  MAX_DAILY_SHORTCUT_CHORD_CHARS,
  decodePcm16Base64ToFloat32,
  float32ToPcm16Base64,
  truncateText,
  validateDailyShortcutChord,
  validateDailyTaskText,
} from '../daily/daily-model.mjs';

const FALLBACK_STATUS = Object.freeze({
  runtime: 'unavailable',
  connection: 'unavailable',
  media: 'unavailable',
  bridge: 'not_implemented',
  detail: 'The local shell status is unavailable. No runtime connection or media support is active.',
  runtimeState: null,
});

const LABELS = Object.freeze({
  runtime: {
    connected: 'Connected',
    unavailable: 'Unavailable',
  },
  connection: {
    connected: 'Authenticated pipes',
    unavailable: 'Unavailable',
  },
  media: {
    unavailable: 'Unavailable',
    stopped: 'Stopped',
    starting: 'Starting',
    streaming: 'Streaming',
    degraded: 'Degraded',
  },
  bridge: {
    signaling_ready: 'Signaling ready',
    not_implemented: 'Not implemented',
  },
});

const REALTIME_PROFILE = 'io.opencomputeruse/realtime/v1';
const SPEC_VERSION = '0.1';
const MAX_CONTROL_MESSAGE_BYTES = 64 * 1024;
const ICE_GATHERING_TIMEOUT_MS = 10000;
const DEFAULT_CONTROL_TIMEOUT_MS = 10000;
const PING_TIMEOUT_MS = 5000;
const SESSION_TIMEOUT_MS = 15000;
const MEDIA_START_TIMEOUT_MS = 75000;
const MEDIA_TIMEOUT_MS = 15000;
const OBSERVE_TIMEOUT_MS = 15000;
const ACTION_APPEND_TIMEOUT_MS = 20000;
const ACTION_FINISH_TIMEOUT_MS = 15000;
const MAX_BACKPRESSURE_RETRIES = 8;
const BACKPRESSURE_RETRY_DELAY_MS = 300;
const MAX_BUFFERED_ICE = 64;
const MAX_ACTION_QUEUE_DISPLAY_LINE_CHARS = 180;

const ERROR_TEXT = Object.freeze({
  signaling_unavailable: 'Controller pipe is unavailable; offer was not sent.',
  signaling_timeout: 'Runtime signaling request timed out after 10s.',
  signaling_rejected: 'Runtime rejected the WebRTC offer.',
  invalid_offer: 'Offer SDP was rejected before signaling.',
  local_webrtc: 'Local WebRTC operation failed.',
  local_offer_missing: 'Local offer SDP was not available after ICE gathering.',
  local_answer_invalid: 'Runtime answer SDP was incomplete.',
  control_timeout: 'Control request timed out; any late response will be ignored.',
  datachannel_closed: 'DataChannel closed before the request completed.',
  datachannel_error: 'DataChannel reported an error before the request completed.',
  datachannel_not_open: 'DataChannel is not open.',
  control_too_large: 'Control frame exceeds the 64 KiB bound and was not sent.',
  control_send_failed: 'Sending the control frame failed.',
  control_request_failed: 'Building the control frame failed.',
  control_protocol_error: 'DataChannel returned an invalid JSON-RPC frame.',
  control_frame_too_large: 'DataChannel frame exceeded the 64 KiB bound.',
  control_invalid_utf8: 'DataChannel returned invalid UTF-8.',
  control_unsupported_frame: 'DataChannel returned an unsupported frame type.',
  control_rpc_error: 'Runtime returned a JSON-RPC error.',
  session_start_result_invalid: 'session.start result did not include a valid sessionId.',
  action_finish_invalid: 'actions.finish result was not an object.',
});

const elements = {
  refresh: document.querySelector('#refresh-status'),
  statusCardToggle: document.querySelector('#status-card-toggle'),
  thinkingSummaryToggle: document.querySelector('#thinking-summary-toggle'),
  thinkingSummaryDetail: document.querySelector('#thinking-summary-detail'),
  runtime: document.querySelector('#runtime-status'),
  connection: document.querySelector('#connection-status'),
  media: document.querySelector('#media-status'),
  bridge: document.querySelector('#bridge-status'),
  detail: document.querySelector('#status-detail'),
  runtimeStateSummary: document.querySelector('#runtime-state-summary'),

  startNegotiation: document.querySelector('#start-negotiation'),
  closeNegotiation: document.querySelector('#close-negotiation'),
  pipesState: document.querySelector('#webrtc-pipes-state'),
  signalingState: document.querySelector('#signaling-state'),
  dataChannelState: document.querySelector('#datachannel-state'),
  videoTrackState: document.querySelector('#video-track-state'),
  signalingDetail: document.querySelector('#signaling-detail'),
  controlResult: document.querySelector('#control-result'),
  video: document.querySelector('#remote-video'),
  videoNote: document.querySelector('#video-note'),
  videoMetrics: document.querySelector('#video-metrics'),

  sessionStart: document.querySelector('#session-start'),
  sessionState: document.querySelector('#session-state'),
  sessionStop: document.querySelector('#session-stop'),
  sessionDetail: document.querySelector('#session-detail'),
  sessionId: document.querySelector('#session-id'),
  sessionEpoch: document.querySelector('#session-epoch'),
  sessionRevision: document.querySelector('#session-revision'),
  sessionPhase: document.querySelector('#session-phase'),
  sessionMedia: document.querySelector('#session-media'),
  sessionExecution: document.querySelector('#session-execution'),
  sessionControl: document.querySelector('#session-control'),
  sessionPauseReason: document.querySelector('#session-pause-reason'),
  capabilitiesSummary: document.querySelector('#capabilities-summary'),
  capabilitiesList: document.querySelector('#capabilities-list'),
  limitationsList: document.querySelector('#limitations-list'),
  controlReason: document.querySelector('#control-reason'),
  controlPause: document.querySelector('#control-pause'),
  controlStop: document.querySelector('#control-stop'),
  controlDetail: document.querySelector('#control-detail'),

  mediaStart: document.querySelector('#media-start'),
  mediaStop: document.querySelector('#media-stop'),
  mediaStateRefresh: document.querySelector('#media-state-refresh'),
  mediaWaiting: document.querySelector('#media-waiting'),
  mediaError: document.querySelector('#media-error'),
  mediaState: document.querySelector('#media-state'),
  mediaScope: document.querySelector('#media-scope'),
  mediaCaptureBackend: document.querySelector('#media-capture-backend'),
  mediaEncoder: document.querySelector('#media-encoder'),
  mediaRequested: document.querySelector('#media-requested'),
  mediaActual: document.querySelector('#media-actual'),
  mediaDroppedFrames: document.querySelector('#media-dropped-frames'),
  mediaLastError: document.querySelector('#media-last-error'),
  frameMetaId: document.querySelector('#frame-meta-id'),
  frameMetaPts: document.querySelector('#frame-meta-pts'),
  frameMetaKeyframe: document.querySelector('#frame-meta-keyframe'),
  frameMetaGeometry: document.querySelector('#frame-meta-geometry'),
  frameMetaInterruption: document.querySelector('#frame-meta-interruption'),

  observeWindowId: document.querySelector('#observe-window-id'),
  observeMaxElements: document.querySelector('#observe-max-elements'),
  observeTextLimit: document.querySelector('#observe-text-limit'),
  observeSubmit: document.querySelector('#observe-submit'),
  observeError: document.querySelector('#observe-error'),
  observeSummary: document.querySelector('#observe-summary'),
  observeSnapshotId: document.querySelector('#observe-snapshot-id'),
  observeObservationRevision: document.querySelector('#observe-observation-revision'),
  observeGeometryRevision: document.querySelector('#observe-geometry-revision'),
  observeWindowIdResult: document.querySelector('#observe-window-id-result'),
  observePid: document.querySelector('#observe-pid'),
  observeWindowBounds: document.querySelector('#observe-window-bounds'),
  observeFocusedSummary: document.querySelector('#observe-focused-summary'),
  observeSelectedText: document.querySelector('#observe-selected-text'),
  observeTreeTruncated: document.querySelector('#observe-tree-truncated'),
  observeElementsBody: document.querySelector('#observe-elements-body'),

  actionType: document.querySelector('#action-type'),
  actionTargetFields: document.querySelector('#action-target-fields'),
  actionTargetKind: document.querySelector('#action-target-kind'),
  actionSnapshotId: document.querySelector('#action-snapshot-id'),
  targetElementFields: document.querySelector('#target-element-fields'),
  actionElementIndex: document.querySelector('#action-element-index'),
  targetPointFields: document.querySelector('#target-point-fields'),
  actionPointX: document.querySelector('#action-point-x'),
  actionPointY: document.querySelector('#action-point-y'),
  clickMethod: document.querySelector('#click-method'),
  clickButton: document.querySelector('#click-button'),
  clickCount: document.querySelector('#click-count'),
  typeTextValue: document.querySelector('#type-text-value'),
  pressKeyValue: document.querySelector('#press-key-value'),
  setValueValue: document.querySelector('#set-value-value'),
  scrollDirection: document.querySelector('#scroll-direction'),
  scrollPages: document.querySelector('#scroll-pages'),
  waitDurationMs: document.querySelector('#wait-duration-ms'),
  actionFormError: document.querySelector('#action-form-error'),
  actionAddQueue: document.querySelector('#action-add-queue'),
  actionClearQueue: document.querySelector('#action-clear-queue'),
  actionQueueList: document.querySelector('#action-queue-list'),
  actionQueueCount: document.querySelector('#action-queue-count'),
  actionSubmitMode: document.querySelector('#action-submit-mode'),
  actionSubmit: document.querySelector('#action-submit'),
  actionStreamStatus: document.querySelector('#action-stream-status'),
  actionStreamNote: document.querySelector('#action-stream-note'),
  actionError: document.querySelector('#action-error'),
  actionCancel: document.querySelector('#action-cancel'),
  actionCancelDetail: document.querySelector('#action-cancel-detail'),
  actionResultsBody: document.querySelector('#action-results-body'),
  consentHintList: document.querySelector('#consent-hint-list'),
  consentHintEmpty: document.querySelector('#consent-hint-empty'),

  dailyPanel: document.querySelector('#daily-panel'),
  dailyCapability: document.querySelector('#daily-capability'),
  dailyVoiceToggle: document.querySelector('#daily-voice-toggle'),
  dailyVoiceStatus: document.querySelector('#daily-voice-status'),
  dailyTaskInput: document.querySelector('#daily-task-input'),
  dailySubmit: document.querySelector('#daily-submit'),
  dailyStop: document.querySelector('#daily-stop'),
  dailyStatus: document.querySelector('#daily-status'),
  dailyTranscript: document.querySelector('#daily-transcript'),
  dailyResult: document.querySelector('#daily-result'),
  dailySettingsToggle: document.querySelector('#daily-settings-toggle'),
  dailySettingsPanel: document.querySelector('#daily-settings-panel'),
  dailySettingsClose: document.querySelector('#daily-settings-close'),
  dailyModelSelect: document.querySelector('#daily-model-select'),
  dailyModelCustomRow: document.querySelector('#daily-model-custom-row'),
  dailyModelCustom: document.querySelector('#daily-model-custom'),
  dailyModelEffective: document.querySelector('#daily-model-effective'),
  dailyModelSave: document.querySelector('#daily-model-save'),
  dailyReasoningToggle: document.querySelector('#daily-reasoning-toggle'),
  dailyReasoningEffective: document.querySelector('#daily-reasoning-effective'),
  dailyReasoningLogToggle: document.querySelector('#daily-reasoning-log-toggle'),
  dailyReasoningLogEffective: document.querySelector('#daily-reasoning-log-effective'),
  dailyObserveAccelerationToggle: document.querySelector('#daily-observe-acceleration-toggle'),
  dailyObserveAccelerationEffective: document.querySelector('#daily-observe-acceleration-effective'),
  dailySafetyGuardsToggle: document.querySelector('#daily-safety-guards-toggle'),
  dailySafetyGuardsEffective: document.querySelector('#daily-safety-guards-effective'),
  dailyAppShortcutsList: document.querySelector('#daily-app-shortcuts-list'),
  dailyAppShortcutsEffective: document.querySelector('#daily-app-shortcuts-effective'),
  dailyAppShortcutsSaved: document.querySelector('#daily-app-shortcuts-saved'),
  dailyAppShortcutsAdd: document.querySelector('#daily-app-shortcuts-add'),
  dailyAppShortcutsReset: document.querySelector('#daily-app-shortcuts-reset'),
  dailyAppShortcutsSave: document.querySelector('#daily-app-shortcuts-save'),
  dailySettingsStatus: document.querySelector('#daily-settings-status'),
};

const textEncoder = new TextEncoder();
const pendingControl = new Map();
let nextControlRequestId = 1;
let controlIncoming = '';

let pipesReady = false;
let peerConnection = null;
let controlChannel = null;
let negotiationRun = 0;
let cancelIceWait = null;
let controlReady = false;
let latestCapabilities = null;
let capabilitiesSource = '';

let session = createEmptySession();
let lastSessionRevision = -1;
let connectionEnded = false;
let latestObservation = null;

let sessionStartPending = false;
let sessionStatePending = false;
let sessionStopPending = false;
let controlCommandPending = false;
let mediaStartPending = false;
let mediaStopPending = false;
let mediaStateRefreshPending = false;
let observePending = false;
let actionSubmitting = false;
let actionCancelPending = false;

let commandCounter = 0;
let streamCounter = 0;
let actionQueue = [];
let actionStreamState = null;
let actionResults = new Map();
let actionResultOrder = [];
let pendingIceCandidates = [];
let lastReportedMediaStateForMain = null;
let lastConnectionId = null;

let statusCardVisible = false;
let statusCardUpdateTimer = null;
let latestMediaState = null;

let thinkingSummaryPolicy = 'auto';
let thinkingSummaryLimitations = [];
let thinkingSummaryRuntimeSynced = false;
let thinkingSummaryPending = false;
let thinkingSummaryStatusNote = '';

let dailyEnabled = false;
let dailyCapabilities = null;
let dailyState = 'idle';
let dailyInterruptionNotice = '';
let dailySubmitPending = false;
let dailyCancelPending = false;
let dailyEventsSubscribed = false;
let dailyVoiceActive = false;
let dailyVoiceStartPending = false;
let dailyVoiceError = '';
let dailyVoiceEpoch = 0;
let dailyVoiceStream = null;
let dailyVoiceContext = null;
let dailyVoiceSource = null;
let dailyVoiceProcessor = null;
let dailyVoiceSink = null;
let dailyPlaybackContext = null;
let dailyPlaybackNextTime = 0;
let dailyPlaybackStartedAt = null;
let dailyPlaybackTurnKey = '';
const dailyPlaybackSources = new Map();
let dailySettingsSnapshot = null;
let dailySettingsPending = false;
let dailySettingsLoaded = false;
let dailySettingsLoadError = '';
let dailyAppShortcutsDraft = [];
let dailyAppShortcutsDraftLoaded = false;
let dailyAppShortcutErrors = [];
const DAILY_MODEL_CUSTOM_VALUE = '__custom__';
const DAILY_TRANSCRIPT_MAX_ENTRIES = 100;
const DAILY_TRANSCRIPT_ENTRY_CHARS = 1200;
const DAILY_VOICE_BUFFER_SIZE = 2048;
const DAILY_MAX_PLAYED_AUDIO_MS = 24 * 60 * 60 * 1000;
const DAILY_INTERRUPTION_TEXT = Object.freeze({
  'stop-pill': '停止浮窗被触发',
  'panel-stop': '面板上的“停止”按钮被触发',
  'host-exit': '代理意外退出',
  teardown: '代理已关闭',
});

let videoTrackToken = 0;
let videoPollTimer = null;
let videoFrameStats = createEmptyFrameStats(0);

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function makeError(code) {
  const error = new Error(code);
  error.code = code;
  return error;
}

function safeDisplay(value, maxLength = 120) {
  const text = String(value).replace(/[\u0000-\u001f\u007f]/g, ' ');
  return text.length > maxLength ? `${text.slice(0, maxLength - 3)}...` : text;
}

function formatGenericValue(value, maxLength = 300) {
  if (value === null || value === undefined) {
    return '—';
  }
  if (typeof value === 'string') {
    return safeDisplay(value, maxLength);
  }
  if (typeof value === 'number' || typeof value === 'boolean') {
    return String(value);
  }
  if (isPlainObject(value) || Array.isArray(value)) {
    try {
      return safeDisplay(JSON.stringify(value), maxLength);
    } catch {
      return '（无法序列化）';
    }
  }
  return '（不支持的值）';
}

function setStateItem(element, text, status) {
  if (!element) {
    return;
  }
  element.textContent = text;
  element.dataset.status = status;
}

function setField(element, value, status = 'unavailable') {
  if (!element) {
    return;
  }
  if (value === null || value === undefined || value === '') {
    element.textContent = '—';
    element.dataset.status = 'unavailable';
    return;
  }
  element.textContent = String(value);
  element.dataset.status = status;
}

function setSignalingState(text, status) {
  setStateItem(elements.signalingState, text, status);
}

function setDataChannelState(text, status) {
  setStateItem(elements.dataChannelState, text, status);
}

function setVideoTrackState(text, status) {
  setStateItem(elements.videoTrackState, text, status);
}

function setSignalingDetail(text) {
  elements.signalingDetail.textContent = text;
}

function setControlResult(text) {
  elements.controlResult.textContent = text;
}

function setSessionDetail(text) {
  elements.sessionDetail.textContent = text;
}

function setPipesState(connected) {
  if (elements.pipesState) {
    setStateItem(
      elements.pipesState,
      connected ? 'Authenticated (controller + ui)' : 'Unavailable',
      connected ? 'available' : 'unavailable',
    );
  }
}

function displayControlErrorCode(code) {
  if (typeof code === 'string' && /^[a-z][a-z0-9_]*(\/[a-z0-9_]+)?$/.test(code)) {
    return code;
  }
  return 'control_failure';
}

function parseRpcError(error) {
  const parsed = makeError('control_rpc_error');
  parsed.isControlRpc = true;
  if (isPlainObject(error)) {
    const data = isPlainObject(error.data) ? error.data : null;
    if (data && typeof data.ocuCode === 'string' && data.ocuCode.length > 0) {
      parsed.code = displayControlErrorCode(data.ocuCode);
    } else {
      parsed.code = 'control_rpc_error';
    }
    if (typeof error.code === 'number' && Number.isSafeInteger(error.code)) {
      parsed.rpcCode = error.code;
    }
    if (typeof error.message === 'string' && error.message.length > 0) {
      parsed.rpcMessage = safeDisplay(error.message, 300);
    }
    if (data) {
      parsed.retryable = data.retryable === true;
      if (isPlainObject(data.details)) {
        parsed.details = data.details;
      }
    }
  }
  return parsed;
}

function formatRpcError(error) {
  let text = displayControlErrorCode(error && error.code ? error.code : 'control_rpc_error');
  if (error && error.retryable === true) {
    text += ' (retryable)';
  }
  if (error && isPlainObject(error.details) && Object.keys(error.details).length > 0) {
    let detailsText = '';
    try {
      detailsText = JSON.stringify(error.details);
    } catch {
      detailsText = '';
    }
    if (detailsText.length > 0) {
      text += ` details=${safeDisplay(detailsText, 240)}`;
    }
  } else if (error && typeof error.rpcMessage === 'string' && error.rpcMessage.length > 0) {
    text += ` (${error.rpcMessage})`;
  }
  return text;
}

function describeFailure(error) {
  if (!error) {
    return 'unknown_failure';
  }
  if (error.isControlRpc) {
    return formatRpcError(error);
  }
  const code = typeof error.code === 'string' ? error.code : '';
  const text = ERROR_TEXT[code];
  if (typeof text === 'string') {
    return `${text} (${displayControlErrorCode(code)})`;
  }
  return displayControlErrorCode(code || 'control_failure');
}

function describeResult(result) {
  if (result === null) {
    return 'null';
  }
  if (typeof result === 'string' || typeof result === 'number' || typeof result === 'boolean') {
    return safeDisplay(result, 160);
  }
  if (isPlainObject(result)) {
    try {
      const text = JSON.stringify(result);
      if (typeof text === 'string') {
        return safeDisplay(text, 160);
      }
    } catch {
      return 'object';
    }
  }
  return 'object';
}

function describeInitializeResult(result) {
  if (!isPlainObject(result)) {
    return 'initialize result was not an object';
  }

  const parts = [];
  if (typeof result.protocolVersion === 'string' && result.protocolVersion.length > 0) {
    parts.push(`protocolVersion=${safeDisplay(result.protocolVersion, 48)}`);
  } else {
    parts.push('protocolVersion=missing');
  }

  if (isPlainObject(result.serverInfo)) {
    const name = typeof result.serverInfo.name === 'string' ? safeDisplay(result.serverInfo.name, 48) : '';
    const version =
      typeof result.serverInfo.version === 'string' ? safeDisplay(result.serverInfo.version, 32) : '';
    if (name.length > 0) {
      parts.push(`server=${name}${version.length > 0 ? `@${version}` : ''}`);
    }
  }

  if (isPlainObject(result.capabilities)) {
    parts.push('capabilities=present');
    const experimental = isPlainObject(result.capabilities.experimental)
      ? result.capabilities.experimental[REALTIME_PROFILE]
      : undefined;
    parts.push(
      isPlainObject(experimental)
        ? `${REALTIME_PROFILE}=present`
        : `${REALTIME_PROFILE}=not reported`,
    );
  } else {
    parts.push('capabilities=missing');
  }

  return parts.join(', ');
}

function createEmptySession() {
  return {
    active: false,
    sessionId: null,
    epoch: null,
    sessionRevision: null,
    phase: null,
    media: null,
    execution: null,
    control: null,
    reason: null,
    capabilities: null,
  };
}

function createEmptyFrameStats(token) {
  return {
    token,
    rvfcSupported: typeof elements.video.requestVideoFrameCallback === 'function',
    count: 0,
    hasFrames: false,
    startedAt: null,
    lastCountAt: null,
    lastCount: 0,
    fps: 0,
    lastUiUpdate: 0,
    mediaTime: null,
  };
}

function makeCommandId() {
  commandCounter += 1;
  let random = '';
  try {
    const bytes = new Uint8Array(6);
    globalThis.crypto.getRandomValues(bytes);
    random = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
  } catch {
    random = Math.random().toString(36).slice(2, 10);
  }
  return `ui-${commandCounter}-${random}`;
}

function makeStreamId() {
  streamCounter += 1;
  let random = '';
  try {
    const bytes = new Uint8Array(5);
    globalThis.crypto.getRandomValues(bytes);
    random = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
  } catch {
    random = Math.random().toString(36).slice(2, 10);
  }
  return `st_${streamCounter}_${random}`;
}

function delay(ms) {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

function canUseControlChannel() {
  return Boolean(
    controlReady && controlChannel && controlChannel.readyState === 'open' && peerConnection !== null,
  );
}

function canUseSession() {
  return Boolean(
    canUseControlChannel() &&
      session.active &&
      session.phase !== 'ended' &&
      !connectionEnded,
  );
}

function ensureActiveSession() {
  if (!canUseSession()) {
    setSessionDetail('没有活动会话；请先完成协商、initialize/ping 并调用 session.start。');
    return false;
  }
  return true;
}

function updateControls() {
  const pcExists = peerConnection !== null;
  elements.startNegotiation.disabled = !pipesReady || pcExists;
  elements.closeNegotiation.disabled = !pcExists;

  const channelReady = canUseControlChannel();
  const active = canUseSession();

  elements.sessionStart.disabled =
    !channelReady || session.active || connectionEnded || sessionStartPending;
  elements.sessionState.disabled = !channelReady || !session.active || sessionStatePending;
  elements.sessionStop.disabled = !channelReady || !session.active || sessionStopPending;

  elements.controlPause.disabled = !active || controlCommandPending;
  elements.controlStop.disabled = !active || controlCommandPending;

  elements.mediaStart.disabled = !active || mediaStartPending || mediaStopPending;
  elements.mediaStop.disabled = !active || mediaStopPending;
  elements.mediaStateRefresh.disabled = !active || mediaStateRefreshPending;

  elements.observeSubmit.disabled = !active || observePending;

  elements.actionAddQueue.disabled =
    !active || actionSubmitting || !latestObservation || !latestObservation.snapshotId;
  elements.actionClearQueue.disabled = !active || actionSubmitting || actionQueue.length === 0;
  elements.actionSubmit.disabled = !active || actionSubmitting || actionQueue.length === 0;
  elements.actionCancel.disabled = !active || actionCancelPending;
}

function renderStatus(status) {
  const safeStatus = isPlainObject(status) ? status : FALLBACK_STATUS;

  for (const [key, labels] of Object.entries(LABELS)) {
    const value = typeof safeStatus[key] === 'string' ? safeStatus[key] : 'unavailable';
    const element = elements[key];
    const available =
      value === 'connected' || value === 'signaling_ready' || value === 'streaming';
    const pending = value === 'starting';
    element.dataset.status = available ? 'available' : pending ? 'pending' : 'unavailable';
    element.textContent = labels[value] ?? 'Unavailable';
  }

  elements.detail.textContent =
    typeof safeStatus.detail === 'string' && safeStatus.detail.length > 0
      ? safeStatus.detail
      : FALLBACK_STATUS.detail;

  if (isPlainObject(safeStatus.runtimeState)) {
    elements.runtimeStateSummary.textContent = `Runtime state summary: ${safeDisplay(
      formatGenericValue(safeStatus.runtimeState, 600),
      600,
    )}`;
  } else {
    elements.runtimeStateSummary.textContent = 'Runtime state summary: not available.';
  }

  pipesReady = safeStatus.connection === 'connected';
  setPipesState(pipesReady);
  updateControls();
  scheduleStatusCardUpdate();
}

async function refreshStatus() {
  elements.refresh.disabled = true;

  try {
    const host = globalThis.skydiveHost;
    if (!host || typeof host.getStatus !== 'function') {
      renderStatus(FALLBACK_STATUS);
      return;
    }

    const status = await host.getStatus();
    renderStatus(status);
  } catch {
    renderStatus(FALLBACK_STATUS);
  } finally {
    elements.refresh.disabled = false;
  }
}

function buildInitializeParams() {
  return {
    capabilities: {
      experimental: {
        [REALTIME_PROFILE]: {
          specVersion: SPEC_VERSION,
        },
      },
    },
  };
}

function preferH264(transceiver) {
  try {
    if (
      typeof transceiver.setCodecPreferences !== 'function' ||
      typeof RTCRtpReceiver === 'undefined' ||
      typeof RTCRtpReceiver.getCapabilities !== 'function'
    ) {
      return;
    }
    const capabilities = RTCRtpReceiver.getCapabilities('video');
    if (!capabilities || !Array.isArray(capabilities.codecs)) {
      return;
    }
    const h264Codecs = capabilities.codecs.filter(
      (codec) =>
        codec &&
        typeof codec.mimeType === 'string' &&
        codec.mimeType.toLowerCase() === 'video/h264',
    );
    if (h264Codecs.length > 0) {
      transceiver.setCodecPreferences(h264Codecs);
    }
  } catch {
    // Codec preference is best-effort only; negotiation still proceeds.
  }
}

function waitForIceGatheringComplete(pc) {
  return new Promise((resolve) => {
    let done = false;
    let timer = null;
    const finish = (completed) => {
      if (done) {
        return;
      }
      done = true;
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      pc.removeEventListener('icegatheringstatechange', onChange);
      if (cancelIceWait === cancel) {
        cancelIceWait = null;
      }
      resolve(completed);
    };
    const onChange = () => {
      if (pc.iceGatheringState === 'complete') {
        finish(true);
      }
    };
    const cancel = () => finish(false);
    cancelIceWait = cancel;

    if (pc.iceGatheringState === 'complete') {
      finish(true);
      return;
    }
    pc.addEventListener('icegatheringstatechange', onChange);
    timer = setTimeout(() => finish(false), ICE_GATHERING_TIMEOUT_MS);
  });
}

function failPendingControl(code) {
  const entries = Array.from(pendingControl.values());
  pendingControl.clear();
  for (const pending of entries) {
    if (pending.timer !== null) {
      clearTimeout(pending.timer);
      pending.timer = null;
    }
    pending.reject(makeError(code));
  }
}

function sendControlRequest(channel, method, params, options = {}) {
  return new Promise((resolve, reject) => {
    if (!channel || channel.readyState !== 'open') {
      reject(makeError('datachannel_not_open'));
      return;
    }

    const id = nextControlRequestId;
    nextControlRequestId += 1;
    if (!Number.isSafeInteger(nextControlRequestId)) {
      nextControlRequestId = 1;
    }

    let frame;
    try {
      frame = JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n';
    } catch {
      reject(makeError('control_request_failed'));
      return;
    }

    if (frame.indexOf('\n') !== frame.length - 1 || frame.includes('\n\n') || frame.includes('\r')) {
      reject(makeError('control_request_failed'));
      return;
    }
    if (textEncoder.encode(frame).byteLength > MAX_CONTROL_MESSAGE_BYTES) {
      reject(makeError('control_too_large'));
      return;
    }

    let settled = false;
    const pending = {
      timer: null,
      method,
      resolve(result) {
        if (settled) {
          return;
        }
        settled = true;
        if (pending.timer !== null) {
          clearTimeout(pending.timer);
          pending.timer = null;
        }
        pendingControl.delete(id);
        resolve(result);
      },
      reject(error) {
        if (settled) {
          return;
        }
        settled = true;
        if (pending.timer !== null) {
          clearTimeout(pending.timer);
          pending.timer = null;
        }
        pendingControl.delete(id);
        reject(error);
      },
    };

    const timeoutMs =
      Number.isSafeInteger(options.timeoutMs) && options.timeoutMs > 0
        ? options.timeoutMs
        : DEFAULT_CONTROL_TIMEOUT_MS;
    pending.timer = setTimeout(() => {
      pending.reject(makeError('control_timeout'));
    }, timeoutMs);
    pendingControl.set(id, pending);

    try {
      channel.send(frame);
    } catch {
      pending.reject(makeError('control_send_failed'));
    }
  });
}

function protocolFailure(message) {
  failPendingControl('control_protocol_error');
  setDataChannelState('protocol error', 'unavailable');
  setControlResult(message);
}

function handleControlData(data, channel) {
  let text;
  if (typeof data === 'string') {
    text = data;
  } else if (data instanceof ArrayBuffer) {
    try {
      text = new TextDecoder('utf-8', { fatal: true }).decode(new Uint8Array(data));
    } catch {
      failPendingControl('control_invalid_utf8');
      setDataChannelState('protocol error', 'unavailable');
      setControlResult('DataChannel returned invalid UTF-8.');
      return;
    }
  } else {
    failPendingControl('control_unsupported_frame');
    setDataChannelState('protocol error', 'unavailable');
    setControlResult('DataChannel returned an unsupported frame type.');
    return;
  }

  controlIncoming += text;
  if (textEncoder.encode(controlIncoming).byteLength > MAX_CONTROL_MESSAGE_BYTES) {
    controlIncoming = '';
    failPendingControl('control_frame_too_large');
    setDataChannelState('protocol error', 'unavailable');
    setControlResult('DataChannel frame exceeded the 64 KiB bound.');
    return;
  }

  let newlineIndex = controlIncoming.indexOf('\n');
  while (newlineIndex !== -1) {
    let line = controlIncoming.slice(0, newlineIndex);
    controlIncoming = controlIncoming.slice(newlineIndex + 1);
    newlineIndex = controlIncoming.indexOf('\n');

    if (line.endsWith('\r')) {
      line = line.slice(0, -1);
    }
    if (line.length === 0 || line.trim().length === 0) {
      continue;
    }
    if (textEncoder.encode(line).byteLength > MAX_CONTROL_MESSAGE_BYTES) {
      protocolFailure('DataChannel line exceeded the 64 KiB bound.');
      return;
    }

    let message;
    try {
      message = JSON.parse(line);
    } catch {
      protocolFailure('DataChannel returned invalid JSON-RPC data.');
      return;
    }

    if (!isPlainObject(message) || message.jsonrpc !== '2.0') {
      protocolFailure('DataChannel returned a non-JSON-RPC 2.0 frame.');
      return;
    }

    const hasId = Object.prototype.hasOwnProperty.call(message, 'id');
    const hasMethod = typeof message.method === 'string';

    if (!hasId) {
      if (!hasMethod) {
        protocolFailure('DataChannel returned a JSON-RPC frame without id or method.');
        return;
      }
      dispatchNotification(message.method, message.params);
      continue;
    }

    if (!Number.isSafeInteger(message.id)) {
      continue;
    }
    const pending = pendingControl.get(message.id);
    if (!pending) {
      // Late response after a request timeout or an unknown id is ignored.
      continue;
    }

    if (Object.prototype.hasOwnProperty.call(message, 'error')) {
      pending.reject(parseRpcError(message.error));
    } else if (Object.prototype.hasOwnProperty.call(message, 'result')) {
      pending.resolve(message.result);
    } else {
      pending.reject(parseRpcError(null));
    }
  }
}

function dispatchNotification(method, params) {
  switch (method) {
    case 'notifications/session.state':
      handleSessionStateNotification(params);
      break;
    case 'notifications/frame.meta':
      handleFrameMetaNotification(params);
      break;
    case 'notifications/action.accepted':
      handleActionAcceptedNotification(params);
      break;
    case 'notifications/action.result':
      handleActionResultNotification(params);
      break;
    case 'notifications/consent.required':
      handleConsentRequiredNotification(params);
      break;
    default:
      // Unknown notifications/* are ignored silently; no response is sent.
      break;
  }
}

async function runControlHandshake(channel, isCurrent) {
  try {
    const initResult = await sendControlRequest(channel, 'initialize', buildInitializeParams(), {
      timeoutMs: DEFAULT_CONTROL_TIMEOUT_MS,
    });
    if (!isCurrent() || controlChannel !== channel) {
      return;
    }
    const capabilities = extractRealtimeCapabilities(initResult);
    applyCapabilities(capabilities, 'initialize');
    const initSummary = `initialize OK (${describeInitializeResult(initResult)})`;
    setDataChannelState('open; initialize ok', 'pending');
    setControlResult(initSummary);

    const pingResult = await sendControlRequest(channel, 'ping', {}, { timeoutMs: PING_TIMEOUT_MS });
    if (!isCurrent() || controlChannel !== channel) {
      return;
    }
    controlReady = true;
    setDataChannelState('open; initialize + ping ok', 'available');
    setControlResult(`${initSummary}; ping OK (${describeResult(pingResult)})`);
    if (!session.active) {
      setSessionDetail(
        '控制通道 initialize + ping 成功；可点击 session.start 建立会话（每次点击生成新的 commandId）。',
      );
    }
    updateControls();
  } catch (error) {
    if (!isCurrent() || controlChannel !== channel) {
      return;
    }
    controlReady = false;
    setDataChannelState('control failure', 'unavailable');
    setControlResult(`DataChannel initialize/ping failed — ${describeFailure(error)}`);
    updateControls();
  }
}

function setupDataChannel(channel, isCurrent) {
  controlIncoming = '';

  channel.onopen = () => {
    if (!isCurrent() || controlChannel !== channel) {
      return;
    }
    setDataChannelState('open; initializing', 'pending');
    void runControlHandshake(channel, isCurrent);
  };

  channel.onclose = () => {
    if (controlChannel !== channel) {
      return;
    }
    failPendingControl('datachannel_closed');
    controlReady = false;
    controlIncoming = '';
    setDataChannelState('closed', 'unavailable');
    handleConnectionLostUI('DataChannel closed');
    updateControls();
  };

  channel.onerror = () => {
    if (controlChannel !== channel) {
      return;
    }
    failPendingControl('datachannel_error');
    controlReady = false;
    setDataChannelState('error', 'unavailable');
    updateControls();
  };

  channel.onmessage = (event) => {
    if (controlChannel !== channel) {
      return;
    }
    handleControlData(event.data, channel);
  };
}

function extractRealtimeCapabilities(initializeResult) {
  if (!isPlainObject(initializeResult) || !isPlainObject(initializeResult.capabilities)) {
    return null;
  }
  const experimental = initializeResult.capabilities.experimental;
  if (!isPlainObject(experimental)) {
    return null;
  }
  const realtime = experimental[REALTIME_PROFILE];
  return isPlainObject(realtime) ? realtime : null;
}

function capabilityAt(root, path) {
  let node = root;
  for (const key of path) {
    if (!isPlainObject(node)) {
      return undefined;
    }
    node = node[key];
  }
  return node;
}

function capabilityStatusLabel(node) {
  if (!isPlainObject(node)) {
    return { status: 'unavailable', text: '未声明（按不可用处理）' };
  }
  const status = typeof node.status === 'string' && node.status.length > 0 ? node.status : 'unavailable';
  if (typeof node.status !== 'string' || node.status.length === 0) {
    return { status: 'unavailable', text: '未声明 status（按不可用处理）' };
  }
  const reason = typeof node.reason === 'string' && node.reason.length > 0 ? node.reason : '';
  const extras = [];
  if (Array.isArray(node.captureBackends)) {
    extras.push(`captureBackends=${safeDisplay(node.captureBackends.join(','), 80)}`);
  }
  if (Array.isArray(node.encoders)) {
    extras.push(`encoders=${safeDisplay(node.encoders.join(','), 80)}`);
  }
  if (isPlainObject(node.params)) {
    extras.push(`params=${formatGenericValue(node.params, 160)}`);
  }
  if (typeof node.label === 'string' && node.label.length > 0) {
    extras.push(`label=${safeDisplay(node.label, 48)}`);
  }
  const suffix = extras.length > 0 ? ` — ${extras.join('; ')}` : '';
  return {
    status,
    text: `${status}${reason.length > 0 ? ` (reason: ${safeDisplay(reason, 160)})` : ''}${suffix}`,
  };
}

function renderCapabilities(capabilities, source) {
  elements.capabilitiesList.textContent = '';
  elements.limitationsList.textContent = '';

  if (!isPlainObject(capabilities)) {
    elements.capabilitiesSummary.textContent =
      source && source.length > 0
        ? `Capabilities not reported by ${source}; treat all realtime features as unavailable until reported.`
        : 'Capabilities not reported yet.';
    const li = document.createElement('li');
    li.textContent = '能力对象缺失：未声明任何能力，按不可用处理。';
    elements.capabilitiesList.appendChild(li);
    return;
  }

  const specVersion =
    typeof capabilities.specVersion === 'string' ? safeDisplay(capabilities.specVersion, 32) : 'missing';
  const maxBytes = Number.isSafeInteger(capabilities.maxControlMessageBytes)
    ? String(capabilities.maxControlMessageBytes)
    : 'missing';
  elements.capabilitiesSummary.textContent = `source=${source || 'unknown'}, specVersion=${specVersion}, maxControlMessageBytes=${maxBytes}`;

  const paths = [
    ['media.video.primaryMonitor', ['media', 'video', 'primaryMonitor']],
    ['media.video.window', ['media', 'video', 'window']],
    ['media.video.desktop', ['media', 'video', 'desktop']],
    ['media.video.audio', ['media', 'video', 'audio']],
    ['observe', ['observe']],
    ['actions.stream', ['actions', 'stream']],
    ['actions.globalInput', ['actions', 'globalInput']],
    ['safety.confirmation.hostDialog', ['safety', 'confirmation', 'hostDialog']],
    ['safety.captureConsent.hostDialog', ['safety', 'captureConsent', 'hostDialog']],
    ['safety.protectedTargets', ['safety', 'protectedTargets']],
    ['safety.windowsHello', ['safety', 'windowsHello']],
    ['safety.policyHook', ['safety', 'policyHook']],
    ['transport.control', ['transport', 'control']],
    ['transport.events', ['transport', 'events']],
    ['transport.blob', ['transport', 'blob']],
    ['transport.reconnect', ['transport', 'reconnect']],
    ['overlay', ['overlay']],
    ['takeover', ['takeover']],
    ['toolsOverRealtime', ['toolsOverRealtime']],
  ];

  for (const [label, path] of paths) {
    const node = capabilityAt(capabilities, path);
    const info = capabilityStatusLabel(node);
    const li = document.createElement('li');
    li.textContent = `${label}: ${info.text}`;
    li.dataset.status =
      info.status === 'available' ? 'available' : info.status === 'degraded' ? 'pending' : 'unavailable';
    elements.capabilitiesList.appendChild(li);
  }

  const actions = capabilities.actions;
  if (isPlainObject(actions)) {
    const supportedTypes = Array.isArray(actions.supportedTypes)
      ? actions.supportedTypes.map((item) => safeDisplay(item, 32)).join(', ')
      : 'not reported';
    const waitInfo = capabilityStatusLabel(actions.wait);
    const li = document.createElement('li');
    li.textContent = `actions.supportedTypes: ${supportedTypes}; actions.wait: ${waitInfo.text}`;
    li.dataset.status = 'unavailable';
    elements.capabilitiesList.appendChild(li);
  }

  if (Array.isArray(capabilities.limitations) && capabilities.limitations.length > 0) {
    for (const limitation of capabilities.limitations) {
      const li = document.createElement('li');
      if (isPlainObject(limitation)) {
        const code = typeof limitation.code === 'string' ? safeDisplay(limitation.code, 64) : 'unknown';
        const severity =
          typeof limitation.severity === 'string' ? safeDisplay(limitation.severity, 32) : 'unknown';
        const message =
          typeof limitation.message === 'string' ? safeDisplay(limitation.message, 240) : '';
        li.textContent = `${code} [${severity}]${message.length > 0 ? ` ${message}` : ''}`;
      } else {
        li.textContent = safeDisplay(formatGenericValue(limitation), 240);
      }
      elements.limitationsList.appendChild(li);
    }
  } else {
    const li = document.createElement('li');
    li.textContent = 'No limitations reported in the capability object.';
    elements.limitationsList.appendChild(li);
  }
}

function applyCapabilities(capabilities, source) {
  latestCapabilities = isPlainObject(capabilities) ? capabilities : null;
  capabilitiesSource = source || '';
  renderCapabilities(latestCapabilities, capabilitiesSource);
}

function sessionValueStatus(value) {
  if (value === null || value === undefined || value === '') {
    return 'unavailable';
  }
  const text = String(value);
  if (text === 'ended' || text === 'stopped' || text === 'paused' || text === 'unavailable') {
    return 'unavailable';
  }
  if (text === 'starting' || text === 'awaiting_consent' || text === 'degraded') {
    return 'pending';
  }
  return 'available';
}

function renderSession() {
  setField(elements.sessionId, session.sessionId, session.active ? 'available' : 'unavailable');
  setField(elements.sessionEpoch, session.epoch, session.active ? 'available' : 'unavailable');
  setField(
    elements.sessionRevision,
    session.sessionRevision,
    session.active ? 'available' : 'unavailable',
  );
  setField(elements.sessionPhase, session.phase, sessionValueStatus(session.phase));
  setField(elements.sessionMedia, session.media, sessionValueStatus(session.media));
  setField(elements.sessionExecution, session.execution, sessionValueStatus(session.execution));
  setField(elements.sessionControl, session.control, sessionValueStatus(session.control));
  setField(elements.sessionPauseReason, session.reason, session.reason ? 'pending' : 'unavailable');
  scheduleStatusCardUpdate();
}

function applySessionStartResult(result) {
  session = createEmptySession();
  session.active = true;
  session.sessionId = safeDisplay(result.sessionId, 256);
  session.epoch = Number.isSafeInteger(result.epoch) ? result.epoch : null;
  session.sessionRevision = Number.isSafeInteger(result.sessionRevision) ? result.sessionRevision : 0;
  session.phase = typeof result.phase === 'string' && result.phase.length > 0 ? result.phase : 'attached';
  session.media = 'stopped';
  session.execution = 'idle';
  session.control = 'agent';
  session.reason = null;
  lastSessionRevision = session.sessionRevision;
  connectionEnded = false;
  if (isPlainObject(result.capabilities)) {
    session.capabilities = result.capabilities;
    applyCapabilities(result.capabilities, 'session.start');
  }
  renderSession();
}

function applySessionStateData(data, source) {
  if (!isPlainObject(data)) {
    return false;
  }
  if (typeof data.sessionId !== 'string' || data.sessionId.length === 0) {
    return false;
  }
  if (!session.sessionId) {
    return false;
  }
  const dataSessionId = safeDisplay(data.sessionId, 256);
  if (dataSessionId !== session.sessionId) {
    return false;
  }

  const revision = Number.isSafeInteger(data.sessionRevision) ? data.sessionRevision : null;
  if (revision !== null) {
    if (source === 'notification') {
      if (revision <= lastSessionRevision) {
        return false;
      }
    } else if (revision < lastSessionRevision) {
      return false;
    }
  } else if (source === 'notification') {
    return false;
  }

  if (Number.isSafeInteger(data.epoch)) {
    session.epoch = data.epoch;
  }
  if (revision !== null) {
    session.sessionRevision = revision;
    lastSessionRevision = revision;
  }
  if (typeof data.phase === 'string') {
    session.phase = data.phase;
  }
  if (typeof data.media === 'string') {
    session.media = data.media;
  }
  if (typeof data.execution === 'string') {
    session.execution = data.execution;
  }
  if (typeof data.control === 'string') {
    session.control = data.control;
  }
  if (Object.prototype.hasOwnProperty.call(data, 'reason')) {
    session.reason = typeof data.reason === 'string' ? data.reason : null;
  }
  if (isPlainObject(data.capabilities)) {
    session.capabilities = data.capabilities;
    applyCapabilities(data.capabilities, source || 'session.state');
  }

  if (session.phase === 'ended') {
    handleSessionEnded(`session.state (${source || 'state'})`);
    return true;
  }

  session.active = true;
  renderSession();
  if (typeof data.media === 'string') {
    updateMediaStateFromSessionEnum(data.media, session.phase);
  }
  updateControls();
  return true;
}

function handleSessionStateNotification(params) {
  applySessionStateData(params, 'notification');
}

function updateMediaStateFromSessionEnum(mediaEnum, phase) {
  const value = typeof mediaEnum === 'string' ? mediaEnum : '';
  if (value.length > 0) {
    elements.mediaState.textContent = safeDisplay(value, 32);
    elements.mediaState.dataset.status = mediaStateStatus(value);
  }
  if (phase === 'ended') {
    reportMediaStateToMain('stopped');
  } else if (['stopped', 'starting', 'streaming', 'degraded'].includes(value)) {
    reportMediaStateToMain(value);
  } else {
    reportMediaStateToMain('stopped');
  }
  refreshVideoWaitingNote();
}

function reportMediaStateToMain(state) {
  const desired = ['stopped', 'starting', 'streaming', 'degraded'].includes(state)
    ? state
    : 'stopped';
  if (lastReportedMediaStateForMain === desired) {
    return;
  }
  lastReportedMediaStateForMain = desired;
  scheduleStatusCardUpdate();
  const host = globalThis.skydiveHost;
  if (!host || typeof host.reportMediaState !== 'function') {
    return;
  }
  try {
    const result = host.reportMediaState({ state: desired });
    if (result && typeof result.catch === 'function') {
      result.catch(() => {});
    }
  } catch {
    // Indicator reporting is best-effort and never grants capture.
  }
}

function numericOrNull(value) {
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

function captureMediaStateForCard(mediaStateObj) {
  if (!isPlainObject(mediaStateObj)) {
    return;
  }
  const requested = isPlainObject(mediaStateObj.requested) ? mediaStateObj.requested : {};
  const actual = isPlainObject(mediaStateObj.actual) ? mediaStateObj.actual : {};
  latestMediaState = {
    state: typeof mediaStateObj.state === 'string' ? mediaStateObj.state : null,
    encoder: typeof mediaStateObj.encoder === 'string' ? mediaStateObj.encoder : null,
    requested: {
      scalePercent: numericOrNull(requested.scalePercent),
      maxFps: numericOrNull(requested.maxFps !== undefined ? requested.maxFps : requested.fps),
    },
    actual: {
      scalePercent: numericOrNull(actual.scalePercent),
      maxFps: numericOrNull(actual.maxFps !== undefined ? actual.maxFps : actual.fps),
      fps: numericOrNull(actual.fps),
    },
    lastErrorCode:
      isPlainObject(mediaStateObj.lastError) && typeof mediaStateObj.lastError.ocuCode === 'string'
        ? mediaStateObj.lastError.ocuCode
        : null,
  };
}

// Status card telemetry contains only narrow numeric media cost telemetry
// (requested/actual scale/fps). Runtime/agent/connection/exclusion status is
// derived and owned by the trusted main process and cannot be set here.
function buildStatusCardPayload() {
  const media = latestMediaState || {
    requested: {},
    actual: {},
  };
  return {
    telemetry: {
      requested: isPlainObject(media.requested) ? media.requested : {},
      actual: isPlainObject(media.actual) ? media.actual : {},
    },
  };
}

function pushStatusCardUpdate() {
  const host = globalThis.skydiveHost;
  if (!host || typeof host.updateStatusCard !== 'function') {
    return Promise.resolve();
  }
  try {
    const result = host.updateStatusCard(buildStatusCardPayload());
    if (result && typeof result.then === 'function') {
      return result.catch(() => {});
    }
  } catch {
    // Status card updates are best-effort status reporting only.
  }
  return Promise.resolve();
}

function scheduleStatusCardUpdate() {
  if (statusCardUpdateTimer !== null) {
    return;
  }
  statusCardUpdateTimer = setTimeout(() => {
    statusCardUpdateTimer = null;
    void pushStatusCardUpdate();
  }, 250);
}

function updateStatusCardToggle() {
  if (!elements.statusCardToggle) {
    return;
  }
  elements.statusCardToggle.textContent = statusCardVisible
    ? 'Hide status card'
    : 'Show status card';
  elements.statusCardToggle.setAttribute('aria-pressed', statusCardVisible ? 'true' : 'false');
  const host = globalThis.skydiveHost;
  elements.statusCardToggle.disabled =
    !host || typeof host.showStatusCard !== 'function' || typeof host.hideStatusCard !== 'function';
}

async function toggleStatusCard() {
  const host = globalThis.skydiveHost;
  if (!host || typeof host.showStatusCard !== 'function' || typeof host.hideStatusCard !== 'function') {
    return;
  }
  if (elements.statusCardToggle) {
    elements.statusCardToggle.disabled = true;
  }
  try {
    if (statusCardVisible) {
      const result = await host.hideStatusCard();
      statusCardVisible = Boolean(result && result.visible === true);
    } else {
      await pushStatusCardUpdate();
      const result = await host.showStatusCard();
      statusCardVisible = Boolean(result && result.ok === true && result.visible === true);
    }
  } catch {
    statusCardVisible = false;
  } finally {
    updateStatusCardToggle();
  }
}

async function refreshStatusCardVisibility() {
  const host = globalThis.skydiveHost;
  if (!host || typeof host.getStatusCard !== 'function') {
    updateStatusCardToggle();
    return;
  }
  try {
    const result = await host.getStatusCard();
    statusCardVisible = Boolean(result && result.ok === true && result.visible === true);
  } catch {
    statusCardVisible = false;
  }
  updateStatusCardToggle();
}

function normalizeThinkingSummaryState(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  const policy = value.policy === 'auto' || value.policy === 'off' ? value.policy : null;
  if (!policy) {
    return null;
  }
  const limitations = Array.isArray(value.limitations)
    ? value.limitations.filter((item) => item === 'thinking_summary_unavailable')
    : [];
  return {
    policy,
    limitations,
    runtimeSynced: value.runtimeSynced === true,
  };
}

function updateThinkingSummaryControl() {
  const host = globalThis.skydiveHost;
  const available = Boolean(
    host &&
      typeof host.getThinkingSummary === 'function' &&
      typeof host.setThinkingSummary === 'function',
  );
  if (elements.thinkingSummaryToggle) {
    elements.thinkingSummaryToggle.checked = thinkingSummaryPolicy === 'auto';
    elements.thinkingSummaryToggle.disabled = !available || thinkingSummaryPending;
  }
  if (!elements.thinkingSummaryDetail) {
    return;
  }
  if (!available) {
    elements.thinkingSummaryDetail.textContent =
      'Thinking summary policy: unavailable (host bridge missing).';
    return;
  }
  const limitation = thinkingSummaryLimitations.includes('thinking_summary_unavailable')
    ? ' Limitation: thinking_summary_unavailable (runtime reports thinking summary unavailable).'
    : '';
  const sync = thinkingSummaryRuntimeSynced
    ? 'Runtime sync: synced.'
    : 'Runtime sync: not synced (policy applied locally only).';
  const note = thinkingSummaryStatusNote ? ` ${thinkingSummaryStatusNote}` : '';
  elements.thinkingSummaryDetail.textContent =
    `Policy: ${thinkingSummaryPolicy}. ${sync}${limitation}${note}`;
}

function applyThinkingSummaryState(state) {
  const normalized = normalizeThinkingSummaryState(state);
  if (!normalized) {
    return false;
  }
  thinkingSummaryPolicy = normalized.policy;
  thinkingSummaryLimitations = normalized.limitations;
  thinkingSummaryRuntimeSynced = normalized.runtimeSynced;
  updateThinkingSummaryControl();
  return true;
}

async function refreshThinkingSummary() {
  const host = globalThis.skydiveHost;
  if (!host || typeof host.getThinkingSummary !== 'function') {
    updateThinkingSummaryControl();
    return;
  }
  try {
    const state = await host.getThinkingSummary();
    if (!applyThinkingSummaryState(state)) {
      updateThinkingSummaryControl();
    }
  } catch {
    thinkingSummaryRuntimeSynced = false;
    updateThinkingSummaryControl();
  }
}

async function setThinkingSummaryPolicy(policy) {
  if (policy !== 'auto' && policy !== 'off') {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setThinkingSummary !== 'function') {
    updateThinkingSummaryControl();
    return;
  }
  thinkingSummaryPending = true;
  thinkingSummaryStatusNote = '';
  updateThinkingSummaryControl();
  try {
    const result = await host.setThinkingSummary(policy);
    if (isPlainObject(result) && result.ok === true) {
      if (!applyThinkingSummaryState(result)) {
        thinkingSummaryStatusNote = 'Host returned an invalid thinking summary state.';
      }
    } else {
      thinkingSummaryStatusNote = 'Thinking summary update was rejected.';
    }
  } catch {
    thinkingSummaryStatusNote = 'Thinking summary update failed.';
  } finally {
    thinkingSummaryPending = false;
    updateThinkingSummaryControl();
  }
}

function mediaStateStatus(state) {
  if (state === 'streaming') {
    return 'available';
  }
  if (state === 'starting') {
    return 'pending';
  }
  return 'unavailable';
}

function formatMediaProfile(profile) {
  if (!isPlainObject(profile)) {
    return 'null';
  }
  const parts = [];
  for (const key of ['width', 'height', 'fps', 'bitrateKbps']) {
    const value = profile[key];
    parts.push(
      `${key}=${typeof value === 'number' && Number.isFinite(value) ? String(value) : 'null'}`,
    );
  }
  return parts.join(', ');
}

function applyMediaState(mediaStateObj, source) {
  if (!isPlainObject(mediaStateObj)) {
    elements.mediaError.textContent = `${source} 返回的 mediaState 不是对象。`;
    return false;
  }
  captureMediaStateForCard(mediaStateObj);
  scheduleStatusCardUpdate();

  const state = typeof mediaStateObj.state === 'string' ? mediaStateObj.state : null;
  if (state) {
    elements.mediaState.textContent = safeDisplay(state, 32);
    elements.mediaState.dataset.status = mediaStateStatus(state);
    reportMediaStateToMain(
      session.phase === 'ended' ? 'stopped' : state,
    );
  } else {
    setField(elements.mediaState, null);
    elements.mediaError.textContent = `${source} 返回的 mediaState 缺少 state。`;
  }

  const scope = mediaStateObj.scope;
  if (isPlainObject(scope) && typeof scope.kind === 'string') {
    setField(elements.mediaScope, safeDisplay(scope.kind, 64), 'available');
  } else if (scope === null || scope === undefined) {
    setField(elements.mediaScope, 'null');
  } else {
    setField(elements.mediaScope, formatGenericValue(scope, 80));
  }

  if (typeof mediaStateObj.captureBackend === 'string' && mediaStateObj.captureBackend.length > 0) {
    setField(elements.mediaCaptureBackend, safeDisplay(mediaStateObj.captureBackend, 64), 'available');
  } else if (mediaStateObj.captureBackend === null || mediaStateObj.captureBackend === undefined) {
    setField(elements.mediaCaptureBackend, 'null');
  } else {
    setField(elements.mediaCaptureBackend, formatGenericValue(mediaStateObj.captureBackend, 64));
  }

  if (typeof mediaStateObj.encoder === 'string' && mediaStateObj.encoder.length > 0) {
    setField(elements.mediaEncoder, safeDisplay(mediaStateObj.encoder, 64), 'available');
  } else if (mediaStateObj.encoder === null || mediaStateObj.encoder === undefined) {
    setField(elements.mediaEncoder, 'null');
  } else {
    setField(elements.mediaEncoder, formatGenericValue(mediaStateObj.encoder, 64));
  }

  if (mediaStateObj.requested === null || mediaStateObj.requested === undefined) {
    setField(elements.mediaRequested, 'null');
  } else if (isPlainObject(mediaStateObj.requested)) {
    setField(elements.mediaRequested, formatMediaProfile(mediaStateObj.requested), 'available');
  } else {
    setField(elements.mediaRequested, formatGenericValue(mediaStateObj.requested, 120));
  }

  if (mediaStateObj.actual === null || mediaStateObj.actual === undefined) {
    setField(elements.mediaActual, 'null');
  } else if (isPlainObject(mediaStateObj.actual)) {
    setField(elements.mediaActual, formatMediaProfile(mediaStateObj.actual), 'available');
  } else {
    setField(elements.mediaActual, formatGenericValue(mediaStateObj.actual, 120));
  }

  if (
    Number.isSafeInteger(mediaStateObj.droppedFrames) &&
    mediaStateObj.droppedFrames >= 0
  ) {
    setField(elements.mediaDroppedFrames, String(mediaStateObj.droppedFrames), 'available');
  } else if (mediaStateObj.droppedFrames === null || mediaStateObj.droppedFrames === undefined) {
    setField(elements.mediaDroppedFrames, 'null');
  } else {
    setField(elements.mediaDroppedFrames, formatGenericValue(mediaStateObj.droppedFrames, 32));
  }

  if (isPlainObject(mediaStateObj.lastError)) {
    const code =
      typeof mediaStateObj.lastError.ocuCode === 'string'
        ? safeDisplay(mediaStateObj.lastError.ocuCode, 96)
        : 'error';
    const message =
      typeof mediaStateObj.lastError.message === 'string'
        ? safeDisplay(mediaStateObj.lastError.message, 180)
        : '';
    setField(
      elements.mediaLastError,
      `${code}${message.length > 0 ? `: ${message}` : ''}`,
      'unavailable',
    );
  } else {
    setField(elements.mediaLastError, null);
  }

  refreshVideoWaitingNote();
  return true;
}

function resetMediaStateDisplay() {
  latestMediaState = null;
  scheduleStatusCardUpdate();
  setField(elements.mediaState, null);
  setField(elements.mediaScope, null);
  setField(elements.mediaCaptureBackend, null);
  setField(elements.mediaEncoder, null);
  setField(elements.mediaRequested, null);
  setField(elements.mediaActual, null);
  setField(elements.mediaDroppedFrames, null);
  setField(elements.mediaLastError, null);
  elements.mediaWaiting.textContent = '';
  elements.mediaError.textContent = '';
}

function setFrameMetaField(element, value, status = 'unavailable') {
  setField(element, value, status);
}

function resetFrameMetaDisplay() {
  setFrameMetaField(elements.frameMetaId, null);
  setFrameMetaField(elements.frameMetaPts, null);
  setFrameMetaField(elements.frameMetaKeyframe, null);
  setFrameMetaField(elements.frameMetaGeometry, null);
  setFrameMetaField(elements.frameMetaInterruption, null);
}

function handleFrameMetaNotification(params) {
  if (!isPlainObject(params)) {
    return;
  }

  const frameId = params.frameId;
  if (typeof frameId === 'string' || typeof frameId === 'number') {
    setFrameMetaField(elements.frameMetaId, safeDisplay(frameId, 80), 'available');
  } else {
    setFrameMetaField(elements.frameMetaId, null);
  }

  if (Number.isSafeInteger(params.ptsUs) && params.ptsUs >= 0) {
    setFrameMetaField(elements.frameMetaPts, String(params.ptsUs), 'available');
  } else {
    setFrameMetaField(elements.frameMetaPts, null);
  }

  if (typeof params.keyframe === 'boolean') {
    setFrameMetaField(
      elements.frameMetaKeyframe,
      params.keyframe ? 'true (keyframe)' : 'false',
      params.keyframe ? 'available' : 'pending',
    );
  } else {
    setFrameMetaField(elements.frameMetaKeyframe, null);
  }

  if (
    isPlainObject(params.geometry) &&
    Number.isFinite(params.geometry.width) &&
    Number.isFinite(params.geometry.height)
  ) {
    setFrameMetaField(
      elements.frameMetaGeometry,
      `${params.geometry.width}x${params.geometry.height}`,
      'available',
    );
  } else {
    setFrameMetaField(elements.frameMetaGeometry, null);
  }

  if (typeof params.interruption === 'string' && params.interruption.length > 0) {
    setFrameMetaField(
      elements.frameMetaInterruption,
      safeDisplay(params.interruption, 120),
      'unavailable',
    );
  } else {
    setFrameMetaField(elements.frameMetaInterruption, null);
  }
}

function handleSessionEnded(reasonText) {
  session.active = false;
  session.phase = 'ended';
  session.media = 'stopped';
  connectionEnded = true;
  lastReportedMediaStateForMain = null;
  reportMediaStateToMain('stopped');
  elements.mediaWaiting.textContent = '';
  elements.mediaState.textContent = 'stopped';
  elements.mediaState.dataset.status = 'unavailable';
  if (actionStreamState) {
    actionStreamState.open = false;
  }
  clearVideoStreamForEnded(reasonText || '会话已结束。');
  setSessionDetail(
    `会话已结束：${reasonText || 'session ended'}。请关闭协商并重新开始本地协商以建立新会话。`,
  );
  renderSession();
  renderActionStreamStatus();
  updateControls();
  scheduleStatusCardUpdate();
}

function handleConnectionLostUI(reasonText) {
  if (session.sessionId && session.phase !== 'ended') {
    handleSessionEnded(reasonText);
    return;
  }
  elements.mediaWaiting.textContent = '';
  lastReportedMediaStateForMain = null;
  reportMediaStateToMain('stopped');
  clearVideoStreamForEnded(reasonText || 'DataChannel closed.');
  if (session.sessionId) {
    renderSession();
  }
  updateControls();
}

function resetVideoFrameTracking() {
  videoTrackToken += 1;
  if (videoPollTimer !== null) {
    clearTimeout(videoPollTimer);
    videoPollTimer = null;
  }
  videoFrameStats = createEmptyFrameStats(videoTrackToken);
}

function resetVideoDisplay() {
  resetVideoFrameTracking();
  try {
    elements.video.srcObject = null;
  } catch {
    // Ignore local media reset failures.
  }
  elements.video.dataset.track = 'none';
  elements.videoMetrics.textContent = '未收到视频轨，等待协商后的视频轨。';
  elements.videoNote.textContent =
    '未收到视频轨。协商成功后等待视频轨与真实视频帧；不会把未收到帧误报为已解码。';
  setVideoTrackState('Not negotiated', 'unavailable');
}

function clearVideoStreamForEnded(noteText) {
  resetVideoFrameTracking();
  try {
    elements.video.pause();
  } catch {
    // Ignore pause failures.
  }
  try {
    elements.video.srcObject = null;
  } catch {
    // Ignore media reset failures.
  }
  elements.video.dataset.track = 'none';
  elements.videoMetrics.textContent = '视频流已停止。';
  elements.videoNote.textContent =
    typeof noteText === 'string' && noteText.length > 0
      ? noteText
      : '会话已结束，视频流已停止。';
  setVideoTrackState('Stopped', 'unavailable');
}

function renderVideoFrameStats() {
  const stats = videoFrameStats;
  const video = elements.video;
  const width = Number(video.videoWidth) || 0;
  const height = Number(video.videoHeight) || 0;

  if (stats.rvfcSupported) {
    if (stats.hasFrames) {
      const dims = `${width}x${height}`;
      elements.videoMetrics.textContent = `真实视频帧：videoWidth=${width}, videoHeight=${height}, 帧计数=${stats.count}, FPS=${stats.fps.toFixed(1)} (requestVideoFrameCallback)`;
      elements.videoNote.textContent = `已收到真实视频帧（${dims}）。帧计数/FPS 来自 requestVideoFrameCallback；该观察不构成 S1/S2 验证结论。`;
      setVideoTrackState(`track ok; frames=${stats.count}; ${dims}`, 'available');
    } else {
      elements.videoMetrics.textContent =
        '视频轨已绑定，等待首帧（requestVideoFrameCallback 尚无回调）。';
      elements.videoNote.textContent = '视频轨已绑定，等待真实视频帧…';
      setVideoTrackState('track negotiated; waiting for frames', 'pending');
    }
    return;
  }

  if (width > 0 && height > 0) {
    elements.videoMetrics.textContent = `videoWidth=${width}, videoHeight=${height}（requestVideoFrameCallback 不可用，仅报告视频尺寸状态）`;
    elements.videoNote.textContent = `检测到视频尺寸 ${width}x${height}；浏览器不支持 requestVideoFrameCallback，无法统计逐帧计数/FPS。`;
    setVideoTrackState(`track ok; video ${width}x${height} (no rvfc)`, 'available');
  } else {
    elements.videoMetrics.textContent =
      '视频轨已绑定，等待视频尺寸/帧数据（requestVideoFrameCallback 不可用）。';
    elements.videoNote.textContent = '视频轨已绑定，等待真实视频帧/尺寸…';
    setVideoTrackState('track negotiated; waiting for frames', 'pending');
  }
}

function refreshVideoWaitingNote() {
  if (elements.video.dataset.track === 'negotiated') {
    if (!videoFrameStats.rvfcSupported) {
      renderVideoFrameStats();
      return;
    }
    if (videoFrameStats.hasFrames) {
      return;
    }
    elements.videoMetrics.textContent =
      '视频轨已绑定，等待首帧（requestVideoFrameCallback 尚无回调）。';
    elements.videoNote.textContent = '视频轨已绑定，等待真实视频帧…';
    setVideoTrackState('track negotiated; waiting for frames', 'pending');
    return;
  }

  const mediaText =
    elements.mediaState.textContent && elements.mediaState.textContent !== '—'
      ? elements.mediaState.textContent
      : 'unknown';
  elements.videoMetrics.textContent = `未收到视频轨（媒体状态：${mediaText}）。`;
  elements.videoNote.textContent = `未收到视频轨，等待协商后的视频轨（当前媒体状态：${mediaText}）。不会把未收到帧误报为已解码。`;
}

function startVideoFrameTracking() {
  const stats = videoFrameStats;
  const video = elements.video;

  if (!stats.rvfcSupported) {
    const poll = () => {
      if (stats.token !== videoFrameStats.token) {
        return;
      }
      renderVideoFrameStats();
      videoPollTimer = setTimeout(poll, 500);
    };
    videoPollTimer = setTimeout(poll, 250);
    return;
  }

  const onFrame = (now, metadata) => {
    if (stats.token !== videoFrameStats.token) {
      return;
    }
    stats.count += 1;
    stats.hasFrames = true;
    if (stats.startedAt === null) {
      stats.startedAt = now;
    }
    if (metadata && typeof metadata.mediaTime === 'number') {
      stats.mediaTime = metadata.mediaTime;
    }
    if (stats.lastCountAt === null) {
      stats.lastCountAt = now;
      stats.lastCount = stats.count;
    } else {
      const elapsed = now - stats.lastCountAt;
      if (elapsed >= 500) {
        stats.fps = ((stats.count - stats.lastCount) * 1000) / elapsed;
        stats.lastCount = stats.count;
        stats.lastCountAt = now;
      }
    }
    if (stats.count === 1 || now - stats.lastUiUpdate >= 250) {
      stats.lastUiUpdate = now;
      renderVideoFrameStats();
    }
    try {
      video.requestVideoFrameCallback(onFrame);
    } catch {
      // Stop scheduling if the callback API becomes unavailable.
    }
  };

  try {
    video.requestVideoFrameCallback(onFrame);
  } catch {
    stats.rvfcSupported = false;
    videoFrameStats = { ...stats, rvfcSupported: false };
    const poll = () => {
      if (stats.token !== videoFrameStats.token) {
        return;
      }
      renderVideoFrameStats();
      videoPollTimer = setTimeout(poll, 500);
    };
    videoPollTimer = setTimeout(poll, 250);
  }
}

function resetObservationDisplay() {
  latestObservation = null;
  for (const element of [
    elements.observeSnapshotId,
    elements.observeObservationRevision,
    elements.observeGeometryRevision,
    elements.observeWindowIdResult,
    elements.observePid,
    elements.observeWindowBounds,
    elements.observeFocusedSummary,
    elements.observeSelectedText,
    elements.observeTreeTruncated,
  ]) {
    setField(element, null);
  }
  elements.observeError.textContent = '';
  elements.observeSummary.textContent =
    'No observation yet. A successful observe populates snapshotId and elements for actions.';
  elements.observeElementsBody.textContent = '';
  elements.actionSnapshotId.textContent = '（需先 observe）';
}

function formatWindowBounds(bounds) {
  if (!isPlainObject(bounds)) {
    return '—';
  }
  const fields = ['x', 'y', 'width', 'height'];
  const parts = [];
  for (const field of fields) {
    const value = bounds[field];
    parts.push(`${field}=${typeof value === 'number' && Number.isFinite(value) ? value : 'null'}`);
  }
  return parts.join(', ');
}

function formatElementFrame(frame) {
  if (!isPlainObject(frame)) {
    return '—';
  }
  const x = typeof frame.x === 'number' && Number.isFinite(frame.x) ? frame.x : 'null';
  const y = typeof frame.y === 'number' && Number.isFinite(frame.y) ? frame.y : 'null';
  const width = typeof frame.width === 'number' && Number.isFinite(frame.width) ? frame.width : 'null';
  const height =
    typeof frame.height === 'number' && Number.isFinite(frame.height) ? frame.height : 'null';
  return `x=${x}, y=${y}, ${width}x${height}`;
}

function renderObservation(result) {
  if (!isPlainObject(result)) {
    elements.observeError.textContent = 'observe 返回结果不是对象。';
    return false;
  }
  if (typeof result.snapshotId !== 'string' || result.snapshotId.length === 0) {
    elements.observeError.textContent = 'observe 返回结果缺少 snapshotId。';
    return false;
  }

  const elementsList = Array.isArray(result.elements) ? result.elements : [];
  latestObservation = {
    snapshotId: result.snapshotId,
    observationRevision: Number.isSafeInteger(result.observationRevision)
      ? result.observationRevision
      : null,
    geometryRevision: Number.isSafeInteger(result.geometryRevision) ? result.geometryRevision : null,
    windowId: Number.isSafeInteger(result.windowId) ? result.windowId : null,
    pid: Number.isSafeInteger(result.pid) ? result.pid : null,
    windowBounds: isPlainObject(result.windowBounds) ? result.windowBounds : null,
    elements: elementsList.slice(),
  };

  setField(elements.observeSnapshotId, safeDisplay(result.snapshotId, 96), 'available');
  if (Number.isSafeInteger(result.observationRevision)) {
    setField(elements.observeObservationRevision, String(result.observationRevision), 'available');
  } else {
    setField(elements.observeObservationRevision, null);
  }
  if (Number.isSafeInteger(result.geometryRevision)) {
    setField(elements.observeGeometryRevision, String(result.geometryRevision), 'available');
  } else {
    setField(elements.observeGeometryRevision, null);
  }
  if (Number.isSafeInteger(result.windowId)) {
    setField(elements.observeWindowIdResult, String(result.windowId), 'available');
  } else {
    setField(elements.observeWindowIdResult, null);
  }
  if (Number.isSafeInteger(result.pid)) {
    setField(elements.observePid, String(result.pid), 'available');
  } else {
    setField(elements.observePid, null);
  }
  if (isPlainObject(result.windowBounds)) {
    setField(elements.observeWindowBounds, formatWindowBounds(result.windowBounds), 'available');
  } else {
    setField(elements.observeWindowBounds, null);
  }

  if (typeof result.focusedSummary === 'string') {
    setField(
      elements.observeFocusedSummary,
      result.focusedSummary.length > 0 ? safeDisplay(result.focusedSummary, 240) : '（空）',
      'available',
    );
  } else {
    setField(elements.observeFocusedSummary, '（未提供）');
  }

  if (typeof result.selectedText === 'string') {
    setField(
      elements.observeSelectedText,
      result.selectedText.length > 0 ? safeDisplay(result.selectedText, 240) : '（空）',
      'available',
    );
  } else {
    setField(elements.observeSelectedText, '（未提供）');
  }

  setField(
    elements.observeTreeTruncated,
    result.treeTruncated === true ? 'true' : 'false',
    result.treeTruncated === true ? 'pending' : 'available',
  );

  elements.observeElementsBody.textContent = '';
  for (const item of elementsList) {
    const row = document.createElement('tr');
    const data = isPlainObject(item) ? item : {};
    const runtimeIdText = Array.isArray(data.runtimeId)
      ? data.runtimeId.map((part) => safeDisplay(part, 32)).join(', ')
      : formatGenericValue(data.runtimeId, 80);
    const windowHandleText =
      data.windowHandle === null || data.windowHandle === undefined
        ? '—'
        : String(data.windowHandle);
    const cells = [
      Number.isSafeInteger(data.index) ? String(data.index) : '—',
      runtimeIdText,
      typeof data.controlType === 'string' ? safeDisplay(data.controlType, 120) : '—',
      typeof data.automationId === 'string'
        ? data.automationId.length > 0
          ? safeDisplay(data.automationId, 120)
          : '（空）'
        : '—',
      typeof data.nameDigest === 'string' ? safeDisplay(data.nameDigest, 140) : '—',
      formatElementFrame(data.frame),
      windowHandleText,
    ];
    for (const cellText of cells) {
      const cell = document.createElement('td');
      cell.textContent = cellText;
      row.appendChild(cell);
    }
    elements.observeElementsBody.appendChild(row);
  }

  elements.observeSummary.textContent = `observe OK: snapshotId=${safeDisplay(result.snapshotId, 64)}, observationRevision=${latestObservation.observationRevision ?? '—'}, geometryRevision=${latestObservation.geometryRevision ?? '—'}, windowId=${latestObservation.windowId ?? '—'}, elements=${elementsList.length}`;
  elements.actionSnapshotId.textContent = safeDisplay(result.snapshotId, 96);
  elements.observeError.textContent = '';
  updateControls();
  return true;
}

function parseOptionalIntegerInput(input, label, min, max) {
  const raw = typeof input.value === 'string' ? input.value.trim() : '';
  if (raw.length === 0) {
    return { ok: true, omitted: true };
  }
  if (!/^\d+$/.test(raw)) {
    return { ok: false, error: `${label} 必须是非负整数` };
  }
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < min || value > max) {
    return { ok: false, error: `${label} 范围 ${min}..${max}` };
  }
  return { ok: true, omitted: false, value };
}

function parseRequiredIntegerInput(input, label, min, max) {
  const raw = typeof input.value === 'string' ? input.value.trim() : '';
  if (raw.length === 0) {
    return { ok: false, error: `${label} 不能为空` };
  }
  if (!/^\d+$/.test(raw)) {
    return { ok: false, error: `${label} 必须是非负整数` };
  }
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < min || value > max) {
    return { ok: false, error: `${label} 范围 ${min}..${max}` };
  }
  return { ok: true, value };
}

function hasLoneSurrogate(text) {
  for (let index = 0; index < text.length; index += 1) {
    const code = text.charCodeAt(index);
    if (code >= 0xd800 && code <= 0xdbff) {
      const next = text.charCodeAt(index + 1);
      if (!(next >= 0xdc00 && next <= 0xdfff)) {
        return true;
      }
      index += 1;
    } else if (code >= 0xdc00 && code <= 0xdfff) {
      return true;
    }
  }
  return false;
}

function utf8ByteLength(text) {
  return textEncoder.encode(text).byteLength;
}

async function runObserve() {
  if (observePending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }

  const windowIdResult = parseOptionalIntegerInput(
    elements.observeWindowId,
    'windowId',
    0,
    Number.MAX_SAFE_INTEGER,
  );
  if (!windowIdResult.ok) {
    elements.observeError.textContent = `observe 参数错误：${windowIdResult.error}`;
    return;
  }
  const maxElementsResult = parseOptionalIntegerInput(
    elements.observeMaxElements,
    'maxElements',
    1,
    1000,
  );
  if (!maxElementsResult.ok) {
    elements.observeError.textContent = `observe 参数错误：${maxElementsResult.error}`;
    return;
  }
  const textLimitResult = parseOptionalIntegerInput(
    elements.observeTextLimit,
    'textLimit',
    1,
    10000,
  );
  if (!textLimitResult.ok) {
    elements.observeError.textContent = `observe 参数错误：${textLimitResult.error}`;
    return;
  }

  const params = {};
  if (!windowIdResult.omitted) {
    params.windowId = windowIdResult.value;
  }
  if (!maxElementsResult.omitted) {
    params.maxElements = maxElementsResult.value;
  }
  if (!textLimitResult.omitted) {
    params.textLimit = textLimitResult.value;
  }

  observePending = true;
  elements.observeError.textContent = '';
  elements.observeSummary.textContent = 'observe 发送中…';
  updateControls();

  try {
    const result = await sendControlRequest(controlChannel, 'observe', params, {
      timeoutMs: OBSERVE_TIMEOUT_MS,
    });
    if (!renderObservation(result)) {
      elements.observeSummary.textContent = 'observe 返回了无效结果。';
    }
  } catch (error) {
    elements.observeError.textContent = `observe 失败：${describeFailure(error)}`;
    elements.observeSummary.textContent = 'observe 失败；保留上一次成功的 snapshotId（如存在）。';
  } finally {
    observePending = false;
    updateControls();
  }
}

function syncActionFormFields() {
  const type = elements.actionType.value;
  for (const fieldset of document.querySelectorAll('fieldset[data-params]')) {
    fieldset.hidden = fieldset.dataset.params !== type;
  }

  const isWait = type === 'wait';
  elements.actionTargetFields.hidden = isWait;
  if (isWait) {
    return;
  }

  const pointOption = elements.actionTargetKind.querySelector('option[value="windowPoint"]');
  const elementOption = elements.actionTargetKind.querySelector('option[value="element"]');
  if (pointOption) {
    pointOption.disabled = type !== 'click';
  }
  if (elementOption) {
    elementOption.disabled = false;
  }
  if (type !== 'click' && elements.actionTargetKind.value !== 'element') {
    elements.actionTargetKind.value = 'element';
  }

  const usePoint = elements.actionTargetKind.value === 'windowPoint' && type === 'click';
  elements.targetElementFields.hidden = usePoint;
  elements.targetPointFields.hidden = !usePoint;
}

function buildActionFromForm() {
  const type = elements.actionType.value;
  if (!['click', 'type_text', 'press_key', 'set_value', 'scroll', 'wait'].includes(type)) {
    return { ok: false, error: '未知动作类型' };
  }

  let actionObject;
  let summary = type;

  if (type === 'wait') {
    const duration = parseRequiredIntegerInput(elements.waitDurationMs, 'durationMs', 0, 60000);
    if (!duration.ok) {
      return { ok: false, error: duration.error };
    }
    actionObject = { type: 'wait', params: { durationMs: duration.value } };
    summary = `wait ${duration.value}ms`;
    return finalizeActionObject(actionObject, type, summary);
  }

  if (!latestObservation || typeof latestObservation.snapshotId !== 'string') {
    return { ok: false, error: '尚无最新 snapshotId，请先成功执行 observe。' };
  }
  const snapshotId = latestObservation.snapshotId;

  let targetKind = elements.actionTargetKind.value;
  if (type !== 'click' && targetKind !== 'element') {
    targetKind = 'element';
    elements.actionTargetKind.value = 'element';
  }
  if (type === 'click' && targetKind !== 'element' && targetKind !== 'windowPoint') {
    return { ok: false, error: '无效的目标方式' };
  }

  let target;
  if (targetKind === 'element') {
    const index = parseRequiredIntegerInput(
      elements.actionElementIndex,
      'elementIndex',
      0,
      Number.MAX_SAFE_INTEGER,
    );
    if (!index.ok) {
      return { ok: false, error: index.error };
    }
    target = { kind: 'element', snapshotId, elementIndex: index.value };
  } else {
    const x = parseRequiredIntegerInput(elements.actionPointX, 'x', 0, Number.MAX_SAFE_INTEGER);
    if (!x.ok) {
      return { ok: false, error: x.error };
    }
    const y = parseRequiredIntegerInput(elements.actionPointY, 'y', 0, Number.MAX_SAFE_INTEGER);
    if (!y.ok) {
      return { ok: false, error: y.error };
    }
    target = { kind: 'windowPoint', snapshotId, x: x.value, y: y.value };
  }

  switch (type) {
    case 'click': {
      const method = elements.clickMethod.value;
      if (!['auto', 'accessibility', 'app_post'].includes(method)) {
        return { ok: false, error: 'click method 非法' };
      }
      if (method === 'accessibility' && targetKind !== 'element') {
        return { ok: false, error: 'method=accessibility 仅支持 element 目标' };
      }
      const button = elements.clickButton.value;
      if (!['left', 'right', 'middle'].includes(button)) {
        return { ok: false, error: 'click button 非法' };
      }
      const clickCount = parseRequiredIntegerInput(elements.clickCount, 'clickCount', 1, 3);
      if (!clickCount.ok) {
        return { ok: false, error: clickCount.error };
      }
      actionObject = {
        type: 'click',
        target,
        params: { method, button, clickCount: clickCount.value },
      };
      summary =
        targetKind === 'element'
          ? `click element[${target.elementIndex}] (${method}/${button}/${clickCount.value})`
          : `click windowPoint(${target.x},${target.y}) (${method}/${button}/${clickCount.value})`;
      break;
    }
    case 'type_text': {
      const text = elements.typeTextValue.value;
      if (hasLoneSurrogate(text)) {
        return { ok: false, error: 'text 含孤立 surrogate，不是合法 Unicode 字符串' };
      }
      const bytes = utf8ByteLength(text);
      if (bytes < 1 || bytes > 102400) {
        return { ok: false, error: 'text 必须为 1..102400 UTF-8 字节' };
      }
      actionObject = { type: 'type_text', target, params: { method: 'auto', text } };
      summary = `type_text element[${target.elementIndex}] (${bytes} bytes)`;
      break;
    }
    case 'press_key': {
      const key = elements.pressKeyValue.value.trim();
      if (key.length === 0) {
        return { ok: false, error: 'key 不能为空' };
      }
      if (hasLoneSurrogate(key)) {
        return { ok: false, error: 'key 含孤立 surrogate' };
      }
      const bytes = utf8ByteLength(key);
      if (bytes < 1 || bytes > 128) {
        return { ok: false, error: 'key 必须为 1..128 UTF-8 字节' };
      }
      actionObject = { type: 'press_key', target, params: { method: 'auto', key } };
      summary = `press_key element[${target.elementIndex}]`;
      break;
    }
    case 'set_value': {
      const value = elements.setValueValue.value;
      if (hasLoneSurrogate(value)) {
        return { ok: false, error: 'value 含孤立 surrogate' };
      }
      const bytes = utf8ByteLength(value);
      if (bytes > 102400) {
        return { ok: false, error: 'value 必须为 0..102400 UTF-8 字节' };
      }
      actionObject = { type: 'set_value', target, params: { value } };
      summary = `set_value element[${target.elementIndex}] (${bytes} bytes)`;
      break;
    }
    case 'scroll': {
      const direction = elements.scrollDirection.value;
      if (!['up', 'down', 'left', 'right'].includes(direction)) {
        return { ok: false, error: 'scroll direction 非法' };
      }
      const pages = parseRequiredIntegerInput(elements.scrollPages, 'pages', 1, 100);
      if (!pages.ok) {
        return { ok: false, error: pages.error };
      }
      actionObject = {
        type: 'scroll',
        target,
        params: { direction, pages: pages.value },
      };
      summary = `scroll element[${target.elementIndex}] ${direction} ${pages.value} page(s)`;
      break;
    }
    default:
      return { ok: false, error: '未知动作类型' };
  }

  return finalizeActionObject(actionObject, type, summary);
}

function finalizeActionObject(actionObject, type, summary) {
  const topKeys = Object.keys(actionObject);
  if (topKeys.some((key) => !['type', 'target', 'params'].includes(key))) {
    return { ok: false, error: '动作对象包含非法顶层字段' };
  }
  if (type === 'wait' && Object.prototype.hasOwnProperty.call(actionObject, 'target')) {
    return { ok: false, error: 'wait 动作不得包含 target' };
  }
  if (type !== 'wait' && !isPlainObject(actionObject.target)) {
    return { ok: false, error: '动作缺少 target' };
  }

  let line;
  try {
    line = JSON.stringify(actionObject);
  } catch {
    return { ok: false, error: '动作序列化失败' };
  }
  if (typeof line !== 'string' || line.length === 0) {
    return { ok: false, error: '动作序列化失败' };
  }
  if (line.includes('\n') || line.includes('\r')) {
    return { ok: false, error: '动作行必须是单行 JSON' };
  }
  if (utf8ByteLength(line) + 1 > MAX_CONTROL_MESSAGE_BYTES) {
    return { ok: false, error: '单行动作超过 64 KiB 控制消息上限' };
  }
  return {
    ok: true,
    line,
    type,
    summary,
    snapshotId:
      isPlainObject(actionObject.target) && typeof actionObject.target.snapshotId === 'string'
        ? actionObject.target.snapshotId
        : null,
  };
}

function renderActionQueue() {
  elements.actionQueueList.textContent = '';
  elements.actionQueueCount.textContent = String(actionQueue.length);
  actionQueue.forEach((item, index) => {
    const li = document.createElement('li');
    const row = document.createElement('div');
    row.className = 'queue-item-row';
    const label = document.createElement('span');
    label.textContent = `${item.summary} — ${safeDisplay(item.line, MAX_ACTION_QUEUE_DISPLAY_LINE_CHARS)}`;
    const removeButton = document.createElement('button');
    removeButton.type = 'button';
    removeButton.textContent = 'Remove';
    removeButton.disabled = actionSubmitting;
    removeButton.addEventListener('click', () => {
      if (actionSubmitting) {
        return;
      }
      actionQueue = actionQueue.filter((_entry, entryIndex) => entryIndex !== index);
      renderActionQueue();
      updateControls();
    });
    row.appendChild(label);
    row.appendChild(removeButton);
    li.appendChild(row);
    elements.actionQueueList.appendChild(li);
  });
  updateControls();
}

function renderActionStreamStatusText(status, fresh) {
  if (fresh !== undefined) {
    elements.actionStreamStatus.textContent = fresh;
    elements.actionStreamStatus.dataset.status = status;
  }
}

function renderActionStreamStatus() {
  if (!actionStreamState) {
    renderActionStreamStatusText('unavailable', 'No active action stream.');
    return;
  }
  const stream = actionStreamState;
  let stateLabel = 'open';
  if (stream.open && stream.finished) {
    stateLabel = 'finished (open)';
  } else if (stream.open) {
    stateLabel = 'open';
  } else if (stream.error) {
    stateLabel = 'reset/closed after error';
  } else if (stream.finishedByCancel) {
    stateLabel = 'cancelled/closed';
  } else if (stream.finished) {
    stateLabel = 'finished';
  } else {
    stateLabel = 'closed';
  }
  const text = `streamId=${stream.streamId ?? '—'} state=${stateLabel} mode=${stream.mode ?? '—'} acceptedAppendSeq=${stream.acceptedAppendSeq ?? '—'} parsedCount=${stream.parsedCount ?? '—'} queueDepth=${stream.queueDepth ?? '—'}${stream.lastError ? ` lastError=${stream.lastError}` : ''}`;
  const status = stream.open ? 'pending' : stream.error ? 'unavailable' : 'available';
  renderActionStreamStatusText(status, text);
}

function applyAppendResponse(response) {
  if (!isPlainObject(response) || !actionStreamState) {
    return;
  }
  if (Number.isSafeInteger(response.acceptedAppendSeq)) {
    actionStreamState.acceptedAppendSeq = response.acceptedAppendSeq;
  }
  if (Number.isSafeInteger(response.parsedCount)) {
    actionStreamState.parsedCount = response.parsedCount;
  }
  if (Number.isSafeInteger(response.queueDepth)) {
    actionStreamState.queueDepth = response.queueDepth;
  }
  renderActionStreamStatus();
}

function applyFinishResponse(response) {
  if (!isPlainObject(response) || !actionStreamState) {
    return;
  }
  if (typeof response.state === 'string') {
    actionStreamState.finishState = safeDisplay(response.state, 32);
  }
  if (Number.isSafeInteger(response.acceptedAppendSeq)) {
    actionStreamState.acceptedAppendSeq = response.acceptedAppendSeq;
  }
  if (Number.isSafeInteger(response.finalAppendSeq)) {
    actionStreamState.finalAppendSeq = response.finalAppendSeq;
  }
  if (Number.isSafeInteger(response.parsedCount)) {
    actionStreamState.parsedCount = response.parsedCount;
  }
  if (Number.isSafeInteger(response.queueDepth)) {
    actionStreamState.queueDepth = response.queueDepth;
  }
  renderActionStreamStatus();
}

async function appendActionDelta(streamId, appendSeq, delta) {
  let retries = 0;
  for (;;) {
    try {
      return await sendControlRequest(
        controlChannel,
        'actions.append',
        { streamId, appendSeq, delta },
        { timeoutMs: ACTION_APPEND_TIMEOUT_MS },
      );
    } catch (error) {
      if (
        error &&
        error.isControlRpc &&
        error.code === 'session/backpressure' &&
        retries < MAX_BACKPRESSURE_RETRIES
      ) {
        retries += 1;
        elements.actionStreamNote.textContent = `session/backpressure：appendSeq=${appendSeq} 使用相同 delta 同号重试（${retries}/${MAX_BACKPRESSURE_RETRIES}）`;
        await delay(BACKPRESSURE_RETRY_DELAY_MS);
        continue;
      }
      throw error;
    }
  }
}

async function finishActionStream(streamId, finalAppendSeq) {
  const result = await sendControlRequest(
    controlChannel,
    'actions.finish',
    { streamId, finalAppendSeq },
    { timeoutMs: ACTION_FINISH_TIMEOUT_MS },
  );
  if (!isPlainObject(result)) {
    throw makeError('action_finish_invalid');
  }
  return result;
}

async function submitActionStream() {
  if (actionSubmitting) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  if (actionQueue.length === 0) {
    elements.actionError.textContent = '动作队列为空。';
    return;
  }

  const items = actionQueue.slice();
  const mode = elements.actionSubmitMode.value === 'multiline' ? 'multiline' : 'per-action';
  const streamId = makeStreamId();

  actionSubmitting = true;
  elements.actionError.textContent = '';
  elements.actionStreamNote.textContent = '';
  actionStreamState = {
    streamId,
    open: true,
    finished: false,
    finishedByCancel: false,
    error: false,
    mode,
    acceptedAppendSeq: -1,
    finalAppendSeq: null,
    parsedCount: 0,
    queueDepth: 0,
    lastError: '',
  };
  renderActionStreamStatus();
  renderActionQueue();
  updateControls();

  let acceptedCount = 0;

  try {
    if (mode === 'multiline') {
      const delta = `${items.map((item) => item.line).join('\n')}\n`;
      const response = await appendActionDelta(streamId, 0, delta);
      acceptedCount = items.length;
      applyAppendResponse(response);
      if (actionStreamState) {
        actionStreamState.acceptedAppendSeq = 0;
      }
      const finishResponse = await finishActionStream(streamId, 0);
      if (actionStreamState) {
        actionStreamState.finished = true;
        actionStreamState.open = false;
      }
      applyFinishResponse(finishResponse);
      actionQueue = actionQueue.slice(Math.min(acceptedCount, actionQueue.length));
      renderActionQueue();
    } else {
      for (let index = 0; index < items.length; index += 1) {
        const delta = `${items[index].line}\n`;
        const response = await appendActionDelta(streamId, index, delta);
        acceptedCount = index + 1;
        applyAppendResponse(response);
        if (actionStreamState) {
          actionStreamState.acceptedAppendSeq = index;
        }
        renderActionStreamStatus();
      }
      const finalAppendSeq = items.length - 1;
      const finishResponse = await finishActionStream(streamId, finalAppendSeq);
      if (actionStreamState) {
        actionStreamState.finished = true;
        actionStreamState.open = false;
      }
      applyFinishResponse(finishResponse);
      actionQueue = actionQueue.slice(Math.min(acceptedCount, actionQueue.length));
      renderActionQueue();
    }

    elements.actionStreamNote.textContent =
      '动作流已提交并 finish；动作结果仅在收到 notifications/action.result 后更新，不会自动重试或重放。';
  } catch (error) {
    const streamError =
      error &&
      error.isControlRpc &&
      ['action/invalid_stream', 'action/stream_gap', 'action/stream_conflict', 'action/invalid_utf8'].includes(
        error.code,
      );
    if (actionStreamState) {
      actionStreamState.open = false;
      actionStreamState.error = true;
      actionStreamState.lastError =
        error && typeof error.code === 'string' ? displayControlErrorCode(error.code) : 'failure';
    }
    if (acceptedCount > 0) {
      actionQueue = actionQueue.slice(Math.min(acceptedCount, actionQueue.length));
    }
    const prefix = streamError
      ? '动作流错误，已重置本地流状态'
      : '动作流失败';
    elements.actionError.textContent = `${prefix}：${describeFailure(error)}（已受理 ${acceptedCount} 条；剩余队列 ${actionQueue.length} 条；不会自动重试）`;
    elements.actionStreamNote.textContent =
      acceptedCount > 0
        ? '已受理的动作不会自动重试/重放；未发送的队列项保留供人工检查。'
        : '';
    renderActionQueue();
  } finally {
    actionSubmitting = false;
    renderActionStreamStatus();
    renderActionQueue();
    updateControls();
  }
}

function ensureActionResultRecord(actionId, streamId, actionSeq, type) {
  if (!actionResults.has(actionId)) {
    actionResults.set(actionId, {
      actionId,
      streamId: null,
      actionSeq: null,
      type: null,
      status: null,
      delivery: null,
      error: null,
      releasedHeldInputs: null,
      observationRevision: null,
    });
    actionResultOrder.push(actionId);
  }
  const record = actionResults.get(actionId);
  if (typeof streamId === 'string' && streamId.length > 0) {
    record.streamId = safeDisplay(streamId, 96);
  }
  if (Number.isSafeInteger(actionSeq)) {
    record.actionSeq = actionSeq;
  }
  if (typeof type === 'string' && type.length > 0) {
    record.type = safeDisplay(type, 32);
  }
  return record;
}

function renderActionResults() {
  elements.actionResultsBody.textContent = '';
  for (const actionId of actionResultOrder) {
    const record = actionResults.get(actionId);
    if (!record) {
      continue;
    }
    const row = document.createElement('tr');
    const cells = [
      record.actionId,
      record.streamId ?? '—',
      record.actionSeq === null || record.actionSeq === undefined ? '—' : String(record.actionSeq),
      record.type ?? '—',
      record.status ?? '—',
      record.delivery ?? '—',
      record.error ?? '—',
      record.releasedHeldInputs ?? '—',
      record.observationRevision === null || record.observationRevision === undefined
        ? '—'
        : String(record.observationRevision),
    ];
    for (const cellText of cells) {
      const cell = document.createElement('td');
      cell.textContent = cellText;
      row.appendChild(cell);
    }
    elements.actionResultsBody.appendChild(row);
  }
}

function handleActionAcceptedNotification(params) {
  if (!isPlainObject(params)) {
    return;
  }
  if (typeof params.actionId !== 'string' || params.actionId.length === 0) {
    return;
  }
  const actionId = safeDisplay(params.actionId, 160);
  const record = ensureActionResultRecord(
    actionId,
    params.streamId,
    params.actionSeq,
    params.type,
  );
  if (record.status === null) {
    record.status = 'accepted';
  }
  renderActionResults();
}

function handleActionResultNotification(params) {
  if (!isPlainObject(params)) {
    return;
  }
  if (typeof params.actionId !== 'string' || params.actionId.length === 0) {
    return;
  }
  const actionId = safeDisplay(params.actionId, 160);
  const record = ensureActionResultRecord(
    actionId,
    params.streamId,
    params.actionSeq,
    params.type,
  );
  record.status = typeof params.status === 'string' ? safeDisplay(params.status, 32) : 'unknown';
  record.delivery = typeof params.delivery === 'string' ? safeDisplay(params.delivery, 32) : 'unknown';

  if (isPlainObject(params.error)) {
    const code =
      typeof params.error.ocuCode === 'string' ? safeDisplay(params.error.ocuCode, 96) : 'error';
    const retryable = params.error.retryable === true ? ' retryable' : '';
    const message =
      typeof params.error.message === 'string' && params.error.message.length > 0
        ? ` (${safeDisplay(params.error.message, 160)})`
        : '';
    record.error = `${code}${retryable}${message}`;
  } else if (params.error === null || params.error === undefined) {
    record.error = '—';
  } else {
    record.error = formatGenericValue(params.error, 180);
  }

  if (Array.isArray(params.releasedHeldInputs)) {
    record.releasedHeldInputs =
      params.releasedHeldInputs.length === 0
        ? '[]'
        : formatGenericValue(params.releasedHeldInputs, 180);
  } else if (params.releasedHeldInputs === undefined) {
    record.releasedHeldInputs = '—';
  } else {
    record.releasedHeldInputs = formatGenericValue(params.releasedHeldInputs, 180);
  }

  if (Number.isSafeInteger(params.observationRevision)) {
    record.observationRevision = params.observationRevision;
  }

  renderActionResults();
  // Action results are never auto-retried or replayed by this renderer.
}

function handleConsentRequiredNotification(params) {
  if (!isPlainObject(params)) {
    return;
  }
  if (elements.consentHintEmpty && elements.consentHintEmpty.parentNode) {
    elements.consentHintEmpty.parentNode.removeChild(elements.consentHintEmpty);
    elements.consentHintEmpty = null;
  }

  const actionId =
    typeof params.actionId === 'string' && params.actionId.length > 0
      ? safeDisplay(params.actionId, 160)
      : '—';
  const summary =
    typeof params.summary === 'string' && params.summary.length > 0
      ? safeDisplay(params.summary, 600)
      : '—';
  const target =
    params.target === undefined || params.target === null
      ? '—'
      : formatGenericValue(params.target, 600);
  const impactPreview =
    params.impactPreview === undefined || params.impactPreview === null
      ? '—'
      : formatGenericValue(params.impactPreview, 600);
  const expiresAt =
    typeof params.expiresAt === 'string' && params.expiresAt.length > 0
      ? safeDisplay(params.expiresAt, 100)
      : '—';

  const container = document.createElement('div');
  container.className = 'consent-hint';
  const lines = [
    '仅提示：等待主进程原生对话框确认（renderer 不能批准或拒绝）。',
    `actionId: ${actionId}`,
    `summary: ${summary}`,
    `target: ${target}`,
    `impactPreview: ${impactPreview}`,
    `expiresAt: ${expiresAt}`,
  ];
  for (const line of lines) {
    const paragraph = document.createElement('p');
    paragraph.textContent = line;
    container.appendChild(paragraph);
  }
  elements.consentHintList.appendChild(container);
  while (elements.consentHintList.children.length > 10) {
    elements.consentHintList.removeChild(elements.consentHintList.firstElementChild);
  }
}

function clearConsentHints() {
  elements.consentHintList.textContent = '';
  const placeholder = document.createElement('p');
  placeholder.id = 'consent-hint-empty';
  placeholder.className = 'detail';
  placeholder.textContent = 'No consent hints received.';
  elements.consentHintList.appendChild(placeholder);
  elements.consentHintEmpty = placeholder;
}

function resetClientSessionState() {
  session = createEmptySession();
  lastSessionRevision = -1;
  connectionEnded = false;
  latestCapabilities = null;
  capabilitiesSource = '';

  sessionStartPending = false;
  sessionStatePending = false;
  sessionStopPending = false;
  controlCommandPending = false;
  mediaStartPending = false;
  mediaStopPending = false;
  mediaStateRefreshPending = false;
  observePending = false;
  actionSubmitting = false;
  actionCancelPending = false;

  actionQueue = [];
  actionStreamState = null;
  actionResults = new Map();
  actionResultOrder = [];
  pendingIceCandidates = [];
  lastConnectionId = null;

  elements.actionFormError.textContent = '';
  elements.actionStreamNote.textContent = '';
  elements.actionError.textContent = '';
  elements.actionCancelDetail.textContent = '';
  elements.controlDetail.textContent =
    'control.pause/control.stop keep media running and do not end the session.';
  setSessionDetail(
    'No session started. Negotiate the DataChannel, complete initialize/ping, then call session.start with a fresh commandId.',
  );

  resetMediaStateDisplay();
  resetFrameMetaDisplay();
  resetObservationDisplay();
  resetVideoDisplay();
  clearConsentHints();
  renderSession();
  renderCapabilities(null, '');
  renderActionQueue();
  renderActionResults();
  renderActionStreamStatus();

  lastReportedMediaStateForMain = null;
  reportMediaStateToMain('stopped');
  syncActionFormFields();
  updateControls();
}

function resetSessionStateForTeardown() {
  resetClientSessionState();
}

function notifyRuntimeWebRtcClose() {
  const connectionId = lastConnectionId;
  lastConnectionId = null;
  if (typeof connectionId !== 'string' || connectionId.length === 0) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.closeWebRTCConnection !== 'function') {
    return;
  }
  try {
    const result = host.closeWebRTCConnection(connectionId);
    if (result && typeof result.catch === 'function') {
      result.catch(() => {});
    }
  } catch {
    // Best-effort signaling close; runtime also cleans up on disconnect.
  }
}

function teardownPeerConnection() {
  if (cancelIceWait) {
    cancelIceWait();
    cancelIceWait = null;
  }
  notifyRuntimeWebRtcClose();
  failPendingControl('datachannel_closed');
  controlIncoming = '';
  controlReady = false;
  pendingIceCandidates = [];

  if (controlChannel) {
    const channel = controlChannel;
    controlChannel = null;
    channel.onopen = null;
    channel.onclose = null;
    channel.onerror = null;
    channel.onmessage = null;
    try {
      channel.close();
    } catch {
      // Ignore local close failures.
    }
  }

  if (peerConnection) {
    const pc = peerConnection;
    peerConnection = null;
    pc.onconnectionstatechange = null;
    pc.ontrack = null;
    try {
      pc.close();
    } catch {
      // Ignore local close failures.
    }
  }

  resetSessionStateForTeardown();
}

function abortNegotiationWithMessage(message) {
  negotiationRun += 1;
  teardownPeerConnection();
  setSignalingState('Closed', 'unavailable');
  setDataChannelState('Not created', 'unavailable');
  setVideoTrackState('Not negotiated', 'unavailable');
  setControlResult('No DataChannel control exchange completed.');
  setSignalingDetail(message);
  updateControls();
}

function closeNegotiation() {
  abortNegotiationWithMessage(
    'Negotiation closed locally. Any active session ends when the runtime observes the disconnect; the renderer stopped reporting capture.',
  );
}

function addCandidateToPeerConnection(pc, candidateInit) {
  if (!pc || pc.signalingState === 'closed') {
    return;
  }
  try {
    const result = pc.addIceCandidate(candidateInit);
    if (result && typeof result.catch === 'function') {
      result.catch(() => {});
    }
  } catch {
    // ICE notification handling is best-effort; non-trickle offer/answer still applies.
  }
}

function handleRemoteIceCandidate(payload) {
  if (!isPlainObject(payload) || !isPlainObject(payload.candidate)) {
    return;
  }
  const candidate = payload.candidate;
  if (typeof candidate.candidate !== 'string') {
    return;
  }

  const candidateInit = {
    candidate: candidate.candidate,
    sdpMid: typeof candidate.sdpMid === 'string' ? candidate.sdpMid : null,
    sdpMLineIndex: Number.isSafeInteger(candidate.sdpMLineIndex) ? candidate.sdpMLineIndex : null,
  };
  if (typeof candidate.usernameFragment === 'string') {
    candidateInit.usernameFragment = candidate.usernameFragment;
  }

  const pc = peerConnection;
  if (!pc || pc.signalingState === 'closed') {
    return;
  }
  if (pc.remoteDescription && typeof pc.remoteDescription.type === 'string') {
    addCandidateToPeerConnection(pc, candidateInit);
  } else if (pendingIceCandidates.length < MAX_BUFFERED_ICE) {
    pendingIceCandidates.push(candidateInit);
  }
}

async function startNegotiation() {
  if (peerConnection) {
    return;
  }
  if (!pipesReady) {
    setSignalingState('Blocked', 'unavailable');
    setSignalingDetail('Controller/UI pipes are not authenticated; local negotiation was not started.');
    return;
  }

  const host = globalThis.skydiveHost;
  if (!host || typeof host.createWebRTCOffer !== 'function') {
    setSignalingState('Unavailable', 'unavailable');
    setSignalingDetail('Preload createWebRTCOffer method is unavailable.');
    return;
  }

  let pc;
  try {
    pc = new RTCPeerConnection({ iceServers: [] });
  } catch {
    setSignalingState('Failed', 'unavailable');
    setSignalingDetail(ERROR_TEXT.local_webrtc);
    return;
  }

  resetClientSessionState();
  pendingIceCandidates = [];

  const run = ++negotiationRun;
  peerConnection = pc;
  const isCurrent = () => run === negotiationRun && peerConnection === pc;

  controlReady = false;
  setSignalingState('Creating local offer', 'pending');
  setDataChannelState('Creating ocu.control', 'pending');
  setVideoTrackState('Not negotiated', 'unavailable');
  setControlResult('No DataChannel control exchange yet.');
  setSignalingDetail(
    'Local RTCPeerConnection created with no ICE servers; waiting for runtime answer and DataChannel negotiation.',
  );
  resetVideoDisplay();
  updateControls();

  pc.onconnectionstatechange = () => {
    if (!isCurrent()) {
      return;
    }
    if (pc.connectionState === 'failed') {
      setSignalingState('Peer connection failed', 'unavailable');
      setSignalingDetail('Peer connection reported failed. No media or frame delivery is claimed.');
    } else if (pc.connectionState === 'connected') {
      setSignalingState('Answer applied; peer connected', 'available');
    }
  };

  pc.ontrack = (event) => {
    if (!isCurrent() || !event.track || event.track.kind !== 'video') {
      return;
    }
    const stream =
      event.streams && event.streams[0] ? event.streams[0] : new MediaStream([event.track]);
    resetVideoFrameTracking();
    const statsToken = videoFrameStats.token;
    elements.video.srcObject = stream;
    elements.video.dataset.track = 'negotiated';
    setVideoTrackState('track negotiated; waiting for frames', 'pending');
    elements.videoMetrics.textContent = videoFrameStats.rvfcSupported
      ? '视频轨已绑定，等待首帧（requestVideoFrameCallback 尚无回调）。'
      : '视频轨已绑定，等待视频尺寸/帧数据（requestVideoFrameCallback 不可用）。';
    elements.videoNote.textContent =
      '已收到视频轨并绑定到 <video>，等待真实视频帧；未收到帧前不会报告已解码。';
    const playResult = elements.video.play();
    if (playResult && typeof playResult.catch === 'function') {
      playResult.catch(() => {});
    }
    if (statsToken === videoFrameStats.token) {
      startVideoFrameTracking();
    }
  };

  try {
    controlChannel = pc.createDataChannel('ocu.control', { ordered: true });
    setupDataChannel(controlChannel, isCurrent);

    const transceiver = pc.addTransceiver('video', { direction: 'recvonly' });
    preferH264(transceiver);

    const offer = await pc.createOffer();
    if (!isCurrent()) {
      return;
    }
    await pc.setLocalDescription(offer);
    if (!isCurrent()) {
      return;
    }

    setSignalingState('Waiting for ICE gathering', 'pending');
    const gathered = await waitForIceGatheringComplete(pc);
    if (!isCurrent()) {
      return;
    }
    if (!gathered) {
      setSignalingDetail(
        'ICE gathering timed out after 10s; continuing with the current local description.',
      );
    }

    const localSdp =
      pc.localDescription && typeof pc.localDescription.sdp === 'string'
        ? pc.localDescription.sdp
        : '';
    if (localSdp.length === 0 || !localSdp.includes('v=0')) {
      throw makeError('local_offer_missing');
    }

    setSignalingState('Sending offer to controller pipe', 'pending');
    const result = await host.createWebRTCOffer(localSdp);
    if (!isCurrent()) {
      return;
    }
    if (!result || result.ok !== true) {
      throw makeError(
        result && typeof result.error === 'string' ? result.error : 'signaling_rejected',
      );
    }
    if (
      typeof result.answerSdp !== 'string' ||
      !result.answerSdp.includes('v=0') ||
      typeof result.connectionId !== 'string' ||
      result.connectionId.length === 0
    ) {
      throw makeError('local_answer_invalid');
    }
    lastConnectionId = result.connectionId;

    setSignalingState('Applying runtime answer', 'pending');
    await pc.setRemoteDescription({ type: 'answer', sdp: result.answerSdp });
    if (!isCurrent()) {
      return;
    }

    if (pendingIceCandidates.length > 0) {
      const queued = pendingIceCandidates.splice(0, pendingIceCandidates.length);
      for (const candidateInit of queued) {
        addCandidateToPeerConnection(pc, candidateInit);
      }
    }

    setSignalingState('Answer applied; awaiting DataChannel', 'pending');
    setSignalingDetail(
      'Runtime answer applied. Waiting for ocu.control initialize/ping and video track; media frames are not assumed.',
    );
  } catch (error) {
    if (run !== negotiationRun) {
      return;
    }
    teardownPeerConnection();
    const code = error && typeof error.code === 'string' ? error.code : '';
    const message = ERROR_TEXT[code] ?? ERROR_TEXT.local_webrtc;
    setSignalingState('Failed', 'unavailable');
    setDataChannelState('Not connected', 'unavailable');
    setVideoTrackState('Not negotiated', 'unavailable');
    setControlResult('DataChannel control exchange did not complete.');
    setSignalingDetail(message);
  } finally {
    if (run === negotiationRun) {
      updateControls();
    }
  }
}

async function startSession() {
  if (sessionStartPending) {
    return;
  }
  if (!canUseControlChannel()) {
    setSessionDetail('控制通道尚未完成 initialize/ping；无法调用 session.start。');
    return;
  }
  if (session.active) {
    setSessionDetail('已有活动 session；MVP 单 session 不支持重复 session.start。');
    return;
  }
  if (connectionEnded) {
    setSessionDetail('当前连接上的会话已结束；请关闭协商并重新建立连接。');
    return;
  }

  sessionStartPending = true;
  updateControls();
  setSessionDetail('session.start 发送中（新 commandId）…');

  try {
    const result = await sendControlRequest(
      controlChannel,
      'session.start',
      { commandId: makeCommandId() },
      { timeoutMs: SESSION_TIMEOUT_MS },
    );
    if (
      !isPlainObject(result) ||
      typeof result.sessionId !== 'string' ||
      result.sessionId.length === 0
    ) {
      throw makeError('session_start_result_invalid');
    }
    applySessionStartResult(result);
    elements.mediaState.textContent = 'stopped';
    elements.mediaState.dataset.status = 'unavailable';
    lastReportedMediaStateForMain = null;
    reportMediaStateToMain('stopped');
    setSessionDetail(
      `session.start OK: sessionId=${safeDisplay(session.sessionId, 96)}, epoch=${session.epoch ?? '—'}, sessionRevision=${session.sessionRevision ?? '—'}, phase=${session.phase}`,
    );
  } catch (error) {
    setSessionDetail(`session.start 失败：${describeFailure(error)}`);
  } finally {
    sessionStartPending = false;
    updateControls();
  }
}

async function refreshSessionState() {
  if (sessionStatePending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  sessionStatePending = true;
  updateControls();
  try {
    const result = await sendControlRequest(
      controlChannel,
      'session.state',
      {},
      { timeoutMs: SESSION_TIMEOUT_MS },
    );
    const previousRevision = session.sessionRevision;
    const applied = applySessionStateData(result, 'session.state');
    if (applied) {
      setSessionDetail(
        `session.state 已更新：phase=${session.phase}, media=${session.media ?? '—'}, execution=${session.execution ?? '—'}, sessionRevision=${session.sessionRevision ?? '—'}, control=${session.control ?? '—'}`,
      );
    } else {
      setSessionDetail(
        `session.state 未更新 UI（${isPlainObject(result) ? `revision=${safeDisplay(result.sessionRevision ?? '—', 32)}` : '无效结果'}；本地 revision=${safeDisplay(previousRevision ?? '—', 32)}，可能为去重或非当前会话）。`,
      );
    }
  } catch (error) {
    setSessionDetail(`session.state 失败：${describeFailure(error)}`);
  } finally {
    sessionStatePending = false;
    updateControls();
  }
}

async function stopSession() {
  if (sessionStopPending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  sessionStopPending = true;
  updateControls();
  setSessionDetail('session.stop 发送中（新 commandId）…');
  try {
    const result = await sendControlRequest(
      controlChannel,
      'session.stop',
      { commandId: makeCommandId() },
      { timeoutMs: SESSION_TIMEOUT_MS },
    );
    if (isPlainObject(result) && Number.isSafeInteger(result.sessionRevision)) {
      session.sessionRevision = result.sessionRevision;
      lastSessionRevision = Math.max(lastSessionRevision, result.sessionRevision);
    }
    const reason =
      isPlainObject(result) && typeof result.reason === 'string'
        ? ` (reason=${safeDisplay(result.reason, 80)})`
        : '';
    handleSessionEnded(`session.stop OK${reason}`);
  } catch (error) {
    if (error && error.isControlRpc && error.code === 'session/ended') {
      handleSessionEnded('session/ended');
    } else {
      setSessionDetail(`session.stop 失败：${describeFailure(error)}`);
    }
  } finally {
    sessionStopPending = false;
    updateControls();
  }
}

async function sendControlCommand(method) {
  if (controlCommandPending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  const rawReason = elements.controlReason.value.trim();
  if (rawReason.length > 128) {
    elements.controlDetail.textContent = 'reason 必须是 1..128 字符。';
    return;
  }
  const reason =
    rawReason.length > 0
      ? rawReason
      : method === 'control.pause'
        ? 'ui_requested'
        : 'ui_stop';

  controlCommandPending = true;
  updateControls();
  elements.controlDetail.textContent = `${method} 发送中（新 commandId）…`;
  try {
    const result = await sendControlRequest(
      controlChannel,
      method,
      { commandId: makeCommandId(), reason },
      { timeoutMs: SESSION_TIMEOUT_MS },
    );
    const applied = applySessionStateData(result, method);
    if (applied) {
      elements.controlDetail.textContent = `${method} OK: phase=${session.phase}, execution=${session.execution ?? '—'}, pauseReason=${session.reason ?? '—'}, sessionRevision=${session.sessionRevision ?? '—'}`;
    } else {
      elements.controlDetail.textContent = `${method} 返回状态未应用（revision 去重或非当前会话）。`;
    }
  } catch (error) {
    elements.controlDetail.textContent = `${method} 失败：${describeFailure(error)}`;
  } finally {
    controlCommandPending = false;
    updateControls();
  }
}

async function startMedia() {
  if (mediaStartPending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  mediaStartPending = true;
  elements.mediaError.textContent = '';
  updateControls();

  const host = globalThis.skydiveHost;
  if (host && typeof host.prepareCaptureIndicator === 'function') {
    try {
      await host.prepareCaptureIndicator({ sessionId: session.sessionId, epoch: session.epoch });
    } catch {
      // Indicator preparation is best-effort; native consent still gates capture.
    }
  }
  elements.mediaWaiting.textContent = '等待主进程采集授权…';

  try {
    const result = await sendControlRequest(
      controlChannel,
      'media.start',
      { commandId: makeCommandId(), scope: { kind: 'primaryMonitor' } },
      { timeoutMs: MEDIA_START_TIMEOUT_MS },
    );
    elements.mediaWaiting.textContent = 'media.start OK';
    applyMediaState(result, 'media.start');
  } catch (error) {
    elements.mediaWaiting.textContent = '';
    elements.mediaError.textContent = `media.start 失败：${describeFailure(error)}`;
    lastReportedMediaStateForMain = null;
    reportMediaStateToMain('stopped');
  } finally {
    mediaStartPending = false;
    updateControls();
  }
}

async function stopMedia() {
  if (mediaStopPending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  mediaStopPending = true;
  elements.mediaError.textContent = '';
  updateControls();
  try {
    const result = await sendControlRequest(
      controlChannel,
      'media.stop',
      { commandId: makeCommandId() },
      { timeoutMs: MEDIA_TIMEOUT_MS },
    );
    applyMediaState(result, 'media.stop');
    elements.mediaWaiting.textContent = '';
  } catch (error) {
    elements.mediaError.textContent = `media.stop 失败：${describeFailure(error)}`;
  } finally {
    mediaStopPending = false;
    updateControls();
  }
}

async function refreshMediaState() {
  if (mediaStateRefreshPending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  mediaStateRefreshPending = true;
  elements.mediaError.textContent = '';
  updateControls();
  try {
    const result = await sendControlRequest(
      controlChannel,
      'media.state',
      {},
      { timeoutMs: MEDIA_TIMEOUT_MS },
    );
    applyMediaState(result, 'media.state');
    elements.mediaWaiting.textContent = '';
  } catch (error) {
    elements.mediaError.textContent = `media.state 失败：${describeFailure(error)}`;
  } finally {
    mediaStateRefreshPending = false;
    updateControls();
  }
}

async function cancelActionStream() {
  if (actionCancelPending) {
    return;
  }
  if (!ensureActiveSession()) {
    return;
  }
  actionCancelPending = true;
  updateControls();
  elements.actionCancelDetail.textContent = 'actions.cancel 发送中（新 commandId）…';
  try {
    const result = await sendControlRequest(
      controlChannel,
      'actions.cancel',
      { commandId: makeCommandId(), reason: 'ui_cancel' },
      { timeoutMs: SESSION_TIMEOUT_MS },
    );
    if (isPlainObject(result)) {
      const cancelled = Array.isArray(result.cancelledActionIds)
        ? result.cancelledActionIds.map((id) => safeDisplay(id, 80)).join(', ') || '[]'
        : '—';
      const inFlight =
        typeof result.inFlightActionId === 'string'
          ? safeDisplay(result.inFlightActionId, 96)
          : '—';
      const released = Array.isArray(result.releasedHeldInputs)
        ? formatGenericValue(result.releasedHeldInputs, 120)
        : '—';
      elements.actionCancelDetail.textContent = `actions.cancel OK: cancelledActionIds=${cancelled}, inFlightActionId=${inFlight}, releasedHeldInputs=${released}`;
    } else {
      elements.actionCancelDetail.textContent = 'actions.cancel OK';
    }
    if (actionStreamState && actionStreamState.open) {
      actionStreamState.open = false;
      actionStreamState.finishedByCancel = true;
      renderActionStreamStatus();
    }
  } catch (error) {
    elements.actionCancelDetail.textContent = `actions.cancel 失败：${describeFailure(error)}`;
  } finally {
    actionCancelPending = false;
    updateControls();
  }
}

elements.refresh.addEventListener('click', () => {
  void refreshStatus();
});

if (elements.statusCardToggle) {
  elements.statusCardToggle.addEventListener('click', () => {
    void toggleStatusCard();
  });
}

if (elements.thinkingSummaryToggle) {
  elements.thinkingSummaryToggle.addEventListener('change', () => {
    const policy = elements.thinkingSummaryToggle.checked ? 'auto' : 'off';
    void setThinkingSummaryPolicy(policy);
  });
}

elements.startNegotiation.addEventListener('click', () => {
  void startNegotiation();
});

elements.closeNegotiation.addEventListener('click', () => {
  closeNegotiation();
});

elements.sessionStart.addEventListener('click', () => {
  void startSession();
});

elements.sessionState.addEventListener('click', () => {
  void refreshSessionState();
});

elements.sessionStop.addEventListener('click', () => {
  void stopSession();
});

elements.controlPause.addEventListener('click', () => {
  void sendControlCommand('control.pause');
});

elements.controlStop.addEventListener('click', () => {
  void sendControlCommand('control.stop');
});

elements.mediaStart.addEventListener('click', () => {
  void startMedia();
});

elements.mediaStop.addEventListener('click', () => {
  void stopMedia();
});

elements.mediaStateRefresh.addEventListener('click', () => {
  void refreshMediaState();
});

elements.observeSubmit.addEventListener('click', () => {
  void runObserve();
});

elements.actionType.addEventListener('change', syncActionFormFields);
elements.actionTargetKind.addEventListener('change', syncActionFormFields);

elements.actionAddQueue.addEventListener('click', () => {
  if (actionSubmitting) {
    return;
  }
  const built = buildActionFromForm();
  if (!built.ok) {
    elements.actionFormError.textContent = built.error;
    return;
  }
  elements.actionFormError.textContent = '';
  actionQueue.push({
    line: built.line,
    type: built.type,
    summary: built.summary,
    snapshotId: built.snapshotId,
  });
  renderActionQueue();
  updateControls();
});

elements.actionClearQueue.addEventListener('click', () => {
  if (actionSubmitting) {
    return;
  }
  actionQueue = [];
  elements.actionFormError.textContent = '';
  renderActionQueue();
  updateControls();
});

elements.actionSubmit.addEventListener('click', () => {
  void submitActionStream();
});

elements.actionCancel.addEventListener('click', () => {
  void cancelActionStream();
});

elements.video.addEventListener('loadedmetadata', () => {
  if (peerConnection && elements.video.dataset.track === 'negotiated') {
    renderVideoFrameStats();
  }
});

elements.video.addEventListener('resize', () => {
  if (peerConnection && elements.video.dataset.track === 'negotiated') {
    renderVideoFrameStats();
  }
});

function dailyVoiceSupported() {
  return Boolean(dailyEnabled && dailyCapabilities && dailyCapabilities.audioInput === true);
}

function dailyRealtimeActive() {
  return Boolean(dailyCapabilities && dailyCapabilities.realtime === true);
}

function updateDailyVoiceControls() {
  const host = globalThis.skydiveHost;
  const hostMethodsReady = Boolean(
    host &&
      typeof host.startDailyVoice === 'function' &&
      typeof host.stopDailyVoice === 'function',
  );
  const supported = dailyVoiceSupported();
  if (elements.dailyVoiceToggle) {
    if (dailyVoiceActive) {
      elements.dailyVoiceToggle.textContent = '停止语音输入';
      elements.dailyVoiceToggle.disabled = !dailyEnabled;
      elements.dailyVoiceToggle.setAttribute('aria-pressed', 'true');
    } else {
      elements.dailyVoiceToggle.textContent = '开始语音输入';
      elements.dailyVoiceToggle.disabled =
        !dailyEnabled || !supported || !hostMethodsReady || dailyVoiceStartPending;
      elements.dailyVoiceToggle.setAttribute('aria-pressed', 'false');
    }
  }
  if (elements.dailyVoiceStatus) {
    let text = '';
    let status = '';
    if (dailyVoiceActive) {
      text = '正在直接发送麦克风音频（16 kHz PCM16）…';
      status = 'active';
    } else if (dailyVoiceStartPending) {
      text = '正在启动语音输入…';
      status = 'pending';
    } else if (dailyVoiceError.length > 0) {
      text = dailyVoiceError;
      status = 'fallback';
    } else if (!dailyCapabilities) {
      text = '等待连接每日助手代理后检测音轨输入能力。';
    } else if (supported) {
      text = '当前模型支持音轨输入：直接发送麦克风音频';
      status = 'active';
    } else {
      text = '当前模型不支持音轨输入，已回退到输入框打字输入';
      status = 'fallback';
    }
    elements.dailyVoiceStatus.textContent = text;
    if (status.length > 0) {
      elements.dailyVoiceStatus.dataset.status = status;
    } else {
      delete elements.dailyVoiceStatus.dataset.status;
    }
  }
}

function renderDailyCapabilities() {
  if (!elements.dailyCapability) {
    updateDailyVoiceControls();
    return;
  }
  if (!dailyCapabilities) {
    elements.dailyCapability.textContent = '首次任务会启动代理并请求采集授权。';
    updateDailyVoiceControls();
    return;
  }
  const provider =
    typeof dailyCapabilities.provider === 'string' ? dailyCapabilities.provider : '';
  const model = typeof dailyCapabilities.model === 'string' ? dailyCapabilities.model : '';
  const label = [provider, model].filter((part) => part.length > 0).join(' / ');
  const modeText =
    dailyCapabilities.audioInput === true ? '当前为全双工音轨模式。' : '当前为文本输入模式。';
  if (dailyCapabilities.audioInput !== true) {
    dailyVoiceError = '';
  }
  elements.dailyCapability.textContent = label
    ? `代理已就绪（${label}）。${modeText}`
    : `代理已就绪。${modeText}`;
  updateDailyVoiceControls();
}

function updateDailyControls() {
  const busy = dailyState === 'busy';
  if (elements.dailySubmit) {
    elements.dailySubmit.disabled = !dailyEnabled || busy || dailySubmitPending;
  }
  if (elements.dailyStop) {
    const canStop = busy || dailyRealtimeActive() || dailyVoiceActive;
    elements.dailyStop.disabled = !dailyEnabled || !canStop || dailyCancelPending;
  }
  if (elements.dailyModelSave) {
    elements.dailyModelSave.disabled = !dailyEnabled || dailySettingsPending || busy;
  }
  if (elements.dailyReasoningToggle) {
    elements.dailyReasoningToggle.disabled = !dailyEnabled || dailySettingsPending || busy;
  }
  if (elements.dailyReasoningLogToggle) {
    elements.dailyReasoningLogToggle.disabled = !dailyEnabled || dailySettingsPending || busy;
  }
  if (elements.dailyObserveAccelerationToggle) {
    elements.dailyObserveAccelerationToggle.disabled = !dailyEnabled || dailySettingsPending || busy;
  }
  if (elements.dailySafetyGuardsToggle) {
    elements.dailySafetyGuardsToggle.disabled = !dailyEnabled || dailySettingsPending || busy;
  }
  if (typeof syncDailyAppShortcutControlStates === 'function') {
    syncDailyAppShortcutControlStates();
  }
  if (elements.dailyStatus) {
    if (busy) {
      elements.dailyStatus.textContent = '运行中…';
    } else if (dailySubmitPending) {
      elements.dailyStatus.textContent = '正在提交…';
    } else if (dailyRealtimeActive()) {
      elements.dailyStatus.textContent = '实时会话进行中，可直接说话或继续输入文字。';
    } else if (dailyInterruptionNotice.length > 0) {
      elements.dailyStatus.textContent = dailyInterruptionNotice;
    } else {
      elements.dailyStatus.textContent = '空闲';
    }
  }
  updateDailyVoiceControls();
}

function describeDailyInterruption(source) {
  const key = typeof source === 'string' ? source : '';
  const reason = Object.hasOwn(DAILY_INTERRUPTION_TEXT, key) ? DAILY_INTERRUPTION_TEXT[key] : '原因未知';
  return `任务中断：${reason}，未收到最终结果。无法确认最后一次输入是否已送达，请先核对目标窗口再继续。`;
}

function appendDailyTranscript(text) {
  if (!elements.dailyTranscript) {
    return;
  }
  const cleaned = truncateText(text, DAILY_TRANSCRIPT_ENTRY_CHARS).trim();
  if (cleaned.length === 0) {
    return;
  }
  const entry = document.createElement('p');
  entry.className = 'daily-transcript-entry';
  entry.textContent = cleaned;
  elements.dailyTranscript.appendChild(entry);
  while (elements.dailyTranscript.children.length > DAILY_TRANSCRIPT_MAX_ENTRIES) {
    elements.dailyTranscript.removeChild(elements.dailyTranscript.firstChild);
  }
}

function setDailyResult(text, status) {
  if (!elements.dailyResult) {
    return;
  }
  elements.dailyResult.textContent = truncateText(text, 8000);
  if (status) {
    elements.dailyResult.dataset.status = status;
  } else {
    delete elements.dailyResult.dataset.status;
  }
}

function reportDailyPlayback(payload) {
  if (!dailyEnabled) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.reportDailyPlayback !== 'function') {
    return;
  }
  try {
    const pending = host.reportDailyPlayback(payload);
    if (pending && typeof pending.catch === 'function') {
      pending.catch(() => {});
    }
  } catch {
    // Playback reporting is best-effort and must never block the UI.
  }
}

function getDailyPlaybackContext() {
  if (dailyPlaybackContext) {
    return dailyPlaybackContext;
  }
  const Ctor = window.AudioContext || window.webkitAudioContext;
  if (typeof Ctor !== 'function') {
    return null;
  }
  try {
    dailyPlaybackContext = new Ctor();
  } catch {
    dailyPlaybackContext = null;
  }
  return dailyPlaybackContext;
}

function currentDailyPlayedAudioMs() {
  const context = dailyPlaybackContext;
  if (!context || dailyPlaybackStartedAt === null) {
    return 0;
  }
  const elapsed = Math.max(0, Math.round((context.currentTime - dailyPlaybackStartedAt) * 1000));
  return Math.min(elapsed, DAILY_MAX_PLAYED_AUDIO_MS);
}

function stopAllDailyPlayback() {
  const context = dailyPlaybackContext;
  for (const [source, meta] of Array.from(dailyPlaybackSources.entries())) {
    meta.stopped = true;
    dailyPlaybackSources.delete(source);
    try {
      source.stop();
    } catch {
      // Source may already have ended.
    }
    try {
      source.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
  }
  dailyPlaybackNextTime = context ? context.currentTime : 0;
  dailyPlaybackStartedAt = null;
  dailyPlaybackTurnKey = '';
}

function handleDailyAudioChunk(chunk) {
  if (!dailyEnabled || !chunk || typeof chunk !== 'object') {
    return;
  }
  const sampleRateHz =
    Number.isSafeInteger(chunk.sampleRateHz) ? chunk.sampleRateHz : 0;
  if (sampleRateHz < 8000 || sampleRateHz > 96000) {
    return;
  }
  if (chunk.channels !== undefined && chunk.channels !== 1) {
    return;
  }
  if (chunk.format !== undefined && chunk.format !== null && chunk.format !== 'pcm16') {
    return;
  }
  const decoded = decodePcm16Base64ToFloat32(chunk.dataBase64);
  if (!decoded.ok || decoded.samples.length === 0) {
    return;
  }
  const context = getDailyPlaybackContext();
  if (!context) {
    return;
  }
  try {
    if (context.state === 'suspended') {
      const resumed = context.resume();
      if (resumed && typeof resumed.catch === 'function') {
        resumed.catch(() => {});
      }
    }
  } catch {
    // Playback remains best-effort when autoplay is restricted.
  }
  const runId = typeof chunk.runId === 'string' ? chunk.runId : '';
  const turnId = typeof chunk.turnId === 'string' ? chunk.turnId : '';
  const chunkId = typeof chunk.chunkId === 'string' ? chunk.chunkId : '';
  const turnKey = `${runId}\u0000${turnId}`;
  if (dailyPlaybackTurnKey !== turnKey) {
    dailyPlaybackTurnKey = turnKey;
    dailyPlaybackStartedAt = null;
    dailyPlaybackNextTime = context.currentTime;
  }
  let buffer;
  try {
    buffer = context.createBuffer(1, decoded.samples.length, sampleRateHz);
    if (typeof buffer.copyToChannel === 'function') {
      buffer.copyToChannel(decoded.samples, 0);
    } else {
      buffer.getChannelData(0).set(decoded.samples);
    }
  } catch {
    return;
  }
  const source = context.createBufferSource();
  source.buffer = buffer;
  source.connect(context.destination);
  const playAt = Math.max(context.currentTime + 0.02, dailyPlaybackNextTime);
  dailyPlaybackNextTime = playAt + buffer.duration;
  if (dailyPlaybackStartedAt === null) {
    dailyPlaybackStartedAt = playAt;
  }
  const meta = {
    runId,
    turnId,
    chunkId,
    durationMs:
      Number.isSafeInteger(chunk.durationMs) && chunk.durationMs > 0
        ? chunk.durationMs
        : Math.round(buffer.duration * 1000),
    stopped: false,
  };
  dailyPlaybackSources.set(source, meta);
  source.onended = () => {
    if (!dailyPlaybackSources.has(source)) {
      return;
    }
    dailyPlaybackSources.delete(source);
    try {
      source.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
    if (meta.stopped) {
      return;
    }
    if (meta.runId && meta.turnId && meta.chunkId) {
      reportDailyPlayback({
        kind: 'chunk',
        runId: meta.runId,
        turnId: meta.turnId,
        chunkId: meta.chunkId,
        playedAudioMs: meta.durationMs,
      });
    }
  };
  try {
    source.start(playAt);
  } catch {
    dailyPlaybackSources.delete(source);
    try {
      source.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
  }
}

function handleDailyAudioStop(stop) {
  if (!dailyEnabled) {
    return;
  }
  const stopRunId = stop && typeof stop.runId === 'string' ? stop.runId : '';
  const stopTurnId = stop && typeof stop.turnId === 'string' ? stop.turnId : '';
  const playedAudioMs = currentDailyPlayedAudioMs();
  const context = dailyPlaybackContext;
  for (const [source, meta] of Array.from(dailyPlaybackSources.entries())) {
    const matches =
      (stopRunId.length === 0 || meta.runId === stopRunId) &&
      (stopTurnId.length === 0 || meta.turnId === stopTurnId);
    if (!matches) {
      continue;
    }
    meta.stopped = true;
    dailyPlaybackSources.delete(source);
    try {
      source.stop();
    } catch {
      // Source may already have ended.
    }
    try {
      source.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
  }
  if (dailyPlaybackSources.size === 0) {
    dailyPlaybackNextTime = context ? context.currentTime : 0;
    dailyPlaybackStartedAt = null;
    dailyPlaybackTurnKey = '';
  }
  if (stopRunId.length > 0 && stopTurnId.length > 0) {
    reportDailyPlayback({
      kind: 'stopped',
      runId: stopRunId,
      turnId: stopTurnId,
      chunkId: '',
      playedAudioMs,
    });
  }
}

function handleDailyRealtimeEvent(event) {
  if (!event || typeof event !== 'object') {
    return;
  }
  const kind = typeof event.kind === 'string' ? event.kind : '';
  const lowerKind = kind.toLowerCase();
  const text = typeof event.text === 'string' ? event.text : '';
  const errorCode = typeof event.errorCode === 'string' ? event.errorCode : '';
  const isError =
    errorCode.length > 0 || lowerKind.includes('error') || lowerKind.includes('failed');
  if (isError) {
    const trimmed = text.trim();
    const code = errorCode || kind || 'error';
    appendDailyTranscript(`错误：${code}${trimmed.length > 0 ? ` - ${trimmed}` : ''}`);
    updateDailyControls();
    return;
  }
  const isAssistantText =
    lowerKind === 'assistant.text' ||
    lowerKind === 'assistant.transcript' ||
    lowerKind === 'assistant.audio_transcript' ||
    lowerKind === 'response.text' ||
    lowerKind === 'response.audio_transcript' ||
    (lowerKind.includes('assistant') && lowerKind.includes('text'));
  const isUserTranscript =
    lowerKind === 'user.transcript' ||
    lowerKind === 'user.text' ||
    lowerKind === 'input.transcript' ||
    (lowerKind.includes('user') && lowerKind.includes('transcript'));
  if ((isAssistantText || isUserTranscript) && text.trim().length > 0) {
    appendDailyTranscript(text);
  }
  if (
    lowerKind.includes('completed') ||
    lowerKind.includes('finished') ||
    lowerKind.includes('done') ||
    lowerKind === 'idle'
  ) {
    if (dailyState === 'busy') {
      dailyState = 'idle';
    }
    updateDailyControls();
  }
}

function stopMediaStream(stream) {
  try {
    if (!stream || typeof stream.getTracks !== 'function') {
      return;
    }
    for (const track of stream.getTracks()) {
      try {
        track.stop();
      } catch {
        // Ignore individual track stop failures.
      }
    }
  } catch {
    // Ignore stream cleanup failures.
  }
}

function detachDailyVoiceCapture() {
  const processor = dailyVoiceProcessor;
  const source = dailyVoiceSource;
  const sink = dailyVoiceSink;
  const context = dailyVoiceContext;
  const stream = dailyVoiceStream;
  dailyVoiceProcessor = null;
  dailyVoiceSource = null;
  dailyVoiceSink = null;
  dailyVoiceContext = null;
  dailyVoiceStream = null;
  if (processor) {
    try {
      processor.onaudioprocess = null;
    } catch {
      // Ignore handler reset failures.
    }
    try {
      processor.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
  }
  if (source) {
    try {
      source.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
  }
  if (sink) {
    try {
      sink.disconnect();
    } catch {
      // Ignore disconnect failures.
    }
  }
  stopMediaStream(stream);
  if (context) {
    try {
      const closed = context.close();
      if (closed && typeof closed.catch === 'function') {
        closed.catch(() => {});
      }
    } catch {
      // Ignore context close failures.
    }
  }
}

async function startDailyVoice() {
  if (!dailyEnabled || dailyVoiceActive || dailyVoiceStartPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (
    !host ||
    typeof host.startDailyVoice !== 'function' ||
    typeof host.stopDailyVoice !== 'function' ||
    typeof host.sendDailyVoicePcm !== 'function'
  ) {
    return;
  }
  if (!dailyVoiceSupported()) {
    updateDailyVoiceControls();
    return;
  }
  const epoch = dailyVoiceEpoch + 1;
  dailyVoiceEpoch = epoch;
  dailyVoiceStartPending = true;
  dailyVoiceError = '';
  updateDailyControls();
  let hostVoiceGranted = false;
  try {
    const response = await host.startDailyVoice();
    if (epoch !== dailyVoiceEpoch) {
      if (response && response.ok === true && response.audioInput === true) {
        try {
          await host.stopDailyVoice();
        } catch {
          // Ignore cleanup failures after cancellation.
        }
      }
      return;
    }
    if (!response || response.ok !== true || response.audioInput !== true) {
      dailyVoiceError = '当前模型不支持音轨输入，已回退到输入框打字输入';
      dailyVoiceStartPending = false;
      updateDailyControls();
      return;
    }
    hostVoiceGranted = true;
    if (!navigator.mediaDevices || typeof navigator.mediaDevices.getUserMedia !== 'function') {
      throw new Error('media_devices_unavailable');
    }
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    if (epoch !== dailyVoiceEpoch) {
      stopMediaStream(stream);
      try {
        await host.stopDailyVoice();
      } catch {
        // Ignore cleanup failures after cancellation.
      }
      return;
    }
    const AudioContextCtor = window.AudioContext || window.webkitAudioContext;
    if (typeof AudioContextCtor !== 'function') {
      stopMediaStream(stream);
      throw new Error('audio_context_unavailable');
    }
    let audioContext;
    try {
      audioContext = new AudioContextCtor({ sampleRate: 16000 });
    } catch {
      stopMediaStream(stream);
      throw new Error('audio_context_unavailable');
    }
    let source;
    let processor;
    let sink;
    try {
      source = audioContext.createMediaStreamSource(stream);
      processor = audioContext.createScriptProcessor(2048, 1, 1);
      sink = audioContext.createGain();
      sink.gain.value = 0;
      source.connect(processor);
      processor.connect(sink);
      sink.connect(audioContext.destination);
    } catch {
      try {
        const closed = audioContext.close();
        if (closed && typeof closed.catch === 'function') {
          closed.catch(() => {});
        }
      } catch {
        // Ignore close failures.
      }
      stopMediaStream(stream);
      throw new Error('audio_graph_failed');
    }
    dailyVoiceStream = stream;
    dailyVoiceContext = audioContext;
    dailyVoiceSource = source;
    dailyVoiceProcessor = processor;
    dailyVoiceSink = sink;
    dailyVoiceActive = true;
    dailyVoiceStartPending = false;
    processor.onaudioprocess = (event) => {
      if (!dailyVoiceActive || epoch !== dailyVoiceEpoch) {
        return;
      }
      const inputBuffer = event && event.inputBuffer;
      if (!inputBuffer || typeof inputBuffer.getChannelData !== 'function') {
        return;
      }
      let channelData;
      try {
        channelData = inputBuffer.getChannelData(0);
      } catch {
        return;
      }
      if (!channelData || channelData.length === 0) {
        return;
      }
      const pcmBase64 = float32ToPcm16Base64(channelData);
      if (!pcmBase64) {
        return;
      }
      try {
        const pending = host.sendDailyVoicePcm(pcmBase64);
        if (pending && typeof pending.catch === 'function') {
          pending.catch(() => {});
        }
      } catch {
        // Per-frame voice send failures must not break the audio graph.
      }
    };
    try {
      const resumed = audioContext.resume();
      if (resumed && typeof resumed.catch === 'function') {
        resumed.catch(() => {});
      }
    } catch {
      // Capture still runs if resume is deferred until a later gesture.
    }
    updateDailyControls();
  } catch {
    if (epoch !== dailyVoiceEpoch) {
      return;
    }
    dailyVoiceStartPending = false;
    dailyVoiceActive = false;
    detachDailyVoiceCapture();
    dailyVoiceError = '无法启动语音输入：请检查麦克风权限或设备，可继续在输入框打字。';
    if (hostVoiceGranted) {
      try {
        await host.stopDailyVoice();
      } catch {
        // Ignore cleanup failures after a failed start.
      }
    }
    updateDailyControls();
  }
}

async function stopDailyVoice() {
  dailyVoiceEpoch += 1;
  const hadVoice = dailyVoiceActive || dailyVoiceStartPending || Boolean(dailyVoiceStream);
  dailyVoiceStartPending = false;
  dailyVoiceActive = false;
  dailyVoiceError = '';
  detachDailyVoiceCapture();
  updateDailyControls();
  if (!dailyEnabled) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (hadVoice && host && typeof host.stopDailyVoice === 'function') {
    try {
      await host.stopDailyVoice();
    } catch {
      // Voice stop permission cleanup is best-effort.
    }
  }
}

function applyDailyState(snapshot) {
  if (!snapshot || typeof snapshot !== 'object' || snapshot.enabled !== true) {
    return;
  }
  if (Object.prototype.hasOwnProperty.call(snapshot, 'capabilities')) {
    dailyCapabilities =
      snapshot.capabilities && typeof snapshot.capabilities === 'object'
        ? snapshot.capabilities
        : null;
    renderDailyCapabilities();
  }
  if (snapshot.state === 'busy' || snapshot.state === 'idle') {
    dailyState = snapshot.state;
  }
  updateDailyControls();
}

function handleDailyEvent(payload) {
  if (!dailyEnabled || !payload || typeof payload !== 'object') {
    return;
  }
  switch (payload.kind) {
    case 'capabilities':
      dailyCapabilities =
        payload.capabilities && typeof payload.capabilities === 'object'
          ? payload.capabilities
          : null;
      dailyVoiceError = '';
      renderDailyCapabilities();
      break;
    case 'state':
      applyDailyState({ enabled: true, ...payload });
      break;
    case 'result': {
      const result =
        payload.result && typeof payload.result === 'object' ? payload.result : null;
      if (!result) {
        break;
      }
      dailyInterruptionNotice = '';
      if (result.ok === true) {
        const answer =
          typeof result.finalAnswer === 'string' && result.finalAnswer.trim().length > 0
            ? result.finalAnswer
            : '任务已完成（无最终文本）。';
        setDailyResult(answer, 'ok');
      } else {
        const code = typeof result.errorCode === 'string' ? result.errorCode : '';
        const message = typeof result.errorMessage === 'string' ? result.errorMessage : '';
        setDailyResult(
          `任务失败：${code || 'error'}${message.length > 0 ? ` - ${message}` : ''}`,
          'error',
        );
      }
      dailyState = 'idle';
      updateDailyControls();
      break;
    }
    case 'event':
      if (typeof payload.text === 'string') {
        appendDailyTranscript(payload.text);
      }
      break;
    case 'realtime-event':
      handleDailyRealtimeEvent(payload.event);
      break;
    case 'audio':
      handleDailyAudioChunk(payload.chunk);
      break;
    case 'audio-stop':
      handleDailyAudioStop(payload.stop);
      break;
    case 'error':
      if (typeof payload.message === 'string' && payload.message.length > 0) {
        appendDailyTranscript(payload.message);
      }
      break;
    case 'task-closed-without-result': {
      const notice = describeDailyInterruption(payload.source);
      dailyInterruptionNotice = notice;
      dailyState = 'idle';
      setDailyResult(notice, 'error');
      updateDailyControls();
      break;
    }
    case 'host-exit': {
      dailyVoiceEpoch += 1;
      dailyVoiceStartPending = false;
      dailyVoiceActive = false;
      dailyVoiceError = '';
      detachDailyVoiceCapture();
      stopAllDailyPlayback();
      const host = globalThis.skydiveHost;
      if (host && typeof host.stopDailyVoice === 'function') {
        try {
          const pending = host.stopDailyVoice();
          if (pending && typeof pending.catch === 'function') {
            pending.catch(() => {});
          }
        } catch {
          // Permission cleanup is best-effort after host exit.
        }
      }
      dailyCapabilities = null;
      dailyState = 'idle';
      renderDailyCapabilities();
      updateDailyControls();
      if (elements.dailyStatus && dailyInterruptionNotice.length === 0) {
        elements.dailyStatus.textContent = '代理已退出，下次任务会自动重启。';
      }
      appendDailyTranscript(
        typeof payload.message === 'string' && payload.message.length > 0
          ? `代理已退出：${payload.message}`
          : '代理已退出。',
      );
      break;
    }
    default:
      break;
  }
}

async function submitDailyTask() {
  if (!dailyEnabled || dailySubmitPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.submitDailyTask !== 'function') {
    return;
  }
  if (dailyState === 'busy') {
    setDailyResult('已有任务正在运行，请先停止或等待完成。', 'error');
    return;
  }
  const validated = validateDailyTaskText(elements.dailyTaskInput ? elements.dailyTaskInput.value : '');
  if (!validated.ok) {
    if (validated.error === 'daily/task-too-long') {
      setDailyResult('任务过长（最多 8000 字符）。', 'error');
    } else {
      setDailyResult('请输入任务内容。', 'error');
    }
    return;
  }
  dailyInterruptionNotice = '';
  dailySubmitPending = true;
  updateDailyControls();
  try {
    const response = await host.submitDailyTask(validated.text);
    if (response && response.ok === true) {
      if (elements.dailyTaskInput) {
        elements.dailyTaskInput.value = '';
      }
      setDailyResult('', null);
      dailyState = dailyRealtimeActive() ? 'idle' : 'busy';
      dailySubmitPending = false;
      updateDailyControls();
      return;
    }
    const error =
      response && typeof response.error === 'string' ? response.error : 'daily/submit-failed';
    setDailyResult(`提交失败：${error}`, 'error');
  } catch {
    setDailyResult('提交失败：无法连接主进程。', 'error');
  }
  dailySubmitPending = false;
  updateDailyControls();
}

async function cancelDailyTask() {
  if (!dailyEnabled || dailyCancelPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.cancelDailyTask !== 'function') {
    return;
  }
  dailyCancelPending = true;
  updateDailyControls();
  try {
    const response = await host.cancelDailyTask();
    if (!response || response.ok !== true) {
      const error =
        response && typeof response.error === 'string' ? response.error : 'daily/cancel-failed';
      appendDailyTranscript(`取消失败：${error}`);
    }
  } catch {
    appendDailyTranscript('取消失败。');
  }
  dailyCancelPending = false;
  updateDailyControls();
}

function setDailySettingsStatus(text, status = '') {
  if (!elements.dailySettingsStatus) {
    return;
  }
  elements.dailySettingsStatus.textContent = text;
  if (status) {
    elements.dailySettingsStatus.dataset.status = status;
  } else {
    delete elements.dailySettingsStatus.dataset.status;
  }
}

function renderDailyObserveAcceleration() {
  const snapshot = dailySettingsSnapshot;
  if (!snapshot || typeof snapshot !== 'object') {
    return;
  }
  const nativeInput = snapshot.nativeInput !== false;
  if (elements.dailyObserveAccelerationToggle) {
    // Checked = native input (Observe disabled).
    elements.dailyObserveAccelerationToggle.checked = nativeInput;
  }
  if (elements.dailyObserveAccelerationEffective) {
    const effectiveNativeInput = snapshot.effectiveNativeInput !== false;
    const incompatible = snapshot.nativeInputIncompatible === true;
    const skipReason =
      typeof snapshot.nativeInputSkipReason === 'string' ? snapshot.nativeInputSkipReason : '';
    let text;
    if (effectiveNativeInput) {
      text = '当前生效：禁用 Observe（原生鼠标键盘，--native-input）';
    } else if (incompatible) {
      text =
        skipReason === 'realtime'
          ? '当前生效：Observe（实时模式不兼容原生输入，已跳过 --native-input）'
          : '当前生效：Observe（固定窗口不兼容原生输入，已跳过 --native-input）';
    } else {
      text = '当前生效：Observe（控件/快照定位，不传 --native-input）';
    }
    if (snapshot.nativeInputFramePushUpgraded === true) {
      text += '；--frame-push 已调整为 latest 以支持原生输入';
    }
    if (snapshot.nativeInputEnvOverride === true) {
      text += '；当前由 OCU_DAILY_NATIVE_INPUT 环境变量指定，保存后使用所选设置';
    }
    const savedNativeInput = snapshot.savedNativeInput !== false;
    if (savedNativeInput !== nativeInput) {
      text += `；已保存设置：${savedNativeInput ? '禁用 Observe' : '启用 Observe'}`;
    }
    elements.dailyObserveAccelerationEffective.textContent = text;
  }
}

function renderDailySafetyGuards() {
  const snapshot = dailySettingsSnapshot;
  if (!snapshot || typeof snapshot !== 'object') {
    return;
  }
  const enabled = snapshot.safetyGuards !== false;
  if (elements.dailySafetyGuardsToggle) {
    elements.dailySafetyGuardsToggle.checked = enabled;
  }
  if (elements.dailySafetyGuardsEffective) {
    let text;
    if (enabled) {
      text = '当前生效：安全守卫已开启（默认）';
    } else {
      text =
        '警告：当前生效：安全守卫已关闭——采集授权、受保护目标确认、密码字段拒绝、UIPI/管理员完整性拦截、提权拒绝、过期前台焦点/快照/目标校验、动作循环守卫与新鲜度校验全部被绕过。';
    }
    const savedSafetyGuards = snapshot.savedSafetyGuards !== false;
    if (savedSafetyGuards !== enabled) {
      text += `；已保存设置：${savedSafetyGuards ? '已开启' : '已关闭'}`;
    }
    elements.dailySafetyGuardsEffective.textContent = text;
  }
}

function renderDailyReasoning() {
  const snapshot = dailySettingsSnapshot;
  if (!snapshot || typeof snapshot !== 'object') {
    return;
  }
  const reasoningEnabled = snapshot.reasoning !== false;
  if (elements.dailyReasoningToggle) {
    elements.dailyReasoningToggle.checked = reasoningEnabled;
  }
  if (elements.dailyReasoningEffective) {
    const effort = typeof snapshot.reasoningEffort === 'string' ? snapshot.reasoningEffort : '';
    let text;
    if (!reasoningEnabled) {
      text = '当前请求：关闭 Reasoning（--reasoning-effort none；实际支持与效果取决于模型/提供方）';
    } else if (effort.length > 0) {
      text = `当前请求：--reasoning-effort ${effort}（实际支持与效果取决于模型/提供方）`;
    } else {
      text = '当前请求：启用 Reasoning（不传推理参数，使用模型/提供方默认；实际支持与效果取决于提供方）';
    }
    const savedReasoning = snapshot.savedReasoning !== false;
    if (savedReasoning !== reasoningEnabled) {
      text += `；已保存设置：${savedReasoning ? '已开启' : '已关闭'}`;
    }
    elements.dailyReasoningEffective.textContent = text;
  }
}

function renderDailyReasoningLog() {
  const snapshot = dailySettingsSnapshot;
  if (!snapshot || typeof snapshot !== 'object') {
    return;
  }
  const enabled = snapshot.reasoningLog === true;
  if (elements.dailyReasoningLogToggle) {
    elements.dailyReasoningLogToggle.checked = enabled;
  }
  if (elements.dailyReasoningLogEffective) {
    const effective = snapshot.reasoningLog === true;
    const saved = snapshot.savedReasoningLog === true;
    let text;
    if (effective) {
      text = '当前生效：开启本地敏感调试日志 daily-reasoning.log（仅记录实际返回的 reasoning_content；可能含个人/任务/界面信息）';
    } else {
      text = '当前生效：关闭完整推理文本日志（默认）';
    }
    if (saved !== effective) {
      text += `；已保存设置：${saved ? '已开启' : '已关闭'}`;
    }
    if (snapshot.reasoning === false) {
      text += '；Reasoning 已关闭，开启日志也不会写入任何内容';
    }
    elements.dailyReasoningLogEffective.textContent = text;
  }
}

function renderDailySettings() {
  const snapshot = dailySettingsSnapshot;
  if (!snapshot || typeof snapshot !== 'object') {
    return;
  }
  const select = elements.dailyModelSelect;
  if (select) {
    const models = Array.isArray(snapshot.models) ? snapshot.models : [];
    const current = typeof snapshot.model === 'string' ? snapshot.model : '';
    select.textContent = '';
    for (const item of models) {
      if (!item || typeof item.id !== 'string' || item.id.length === 0) {
        continue;
      }
      const option = document.createElement('option');
      option.value = item.id;
      option.textContent = typeof item.label === 'string' && item.label.length > 0 ? item.label : item.id;
      select.appendChild(option);
    }
    const customOption = document.createElement('option');
    customOption.value = DAILY_MODEL_CUSTOM_VALUE;
    customOption.textContent = '自定义模型 ID…';
    select.appendChild(customOption);
    const inList = models.some((item) => item && item.id === current);
    if (inList) {
      select.value = current;
      if (elements.dailyModelCustomRow) {
        elements.dailyModelCustomRow.hidden = true;
      }
    } else {
      select.value = DAILY_MODEL_CUSTOM_VALUE;
      if (elements.dailyModelCustomRow) {
        elements.dailyModelCustomRow.hidden = false;
      }
      if (elements.dailyModelCustom) {
        elements.dailyModelCustom.value = current;
      }
    }
  }
  if (elements.dailyModelEffective) {
    const current = typeof snapshot.model === 'string' ? snapshot.model : '';
    let text = `当前生效模型：${current}`;
    if (snapshot.envOverride === true) {
      text += '（当前由环境变量/启动参数指定；保存后将使用所选模型）';
    }
    elements.dailyModelEffective.textContent = text;
  }
  renderDailyReasoning();
  renderDailyReasoningLog();
  renderDailyObserveAcceleration();
  renderDailySafetyGuards();
  renderDailyAppShortcuts();
  updateDailyControls();
}

function dailyAppShortcutLimits() {
  const limits = dailySettingsSnapshot && dailySettingsSnapshot.appShortcutLimits;
  const safeLimit = (value, fallback) =>
    Number.isSafeInteger(value) && value > 0 ? value : fallback;
  return {
    maxRules: safeLimit(limits && limits.maxRules, MAX_DAILY_APP_SHORTCUTS),
    maxAppChars: safeLimit(limits && limits.maxAppChars, MAX_DAILY_APP_NAME_CHARS),
    maxChordChars: safeLimit(limits && limits.maxChordChars, MAX_DAILY_SHORTCUT_CHORD_CHARS),
    maxNoteChars: safeLimit(limits && limits.maxNoteChars, MAX_DAILY_APP_SHORTCUT_NOTE_CHARS),
    maxInstructionsChars: safeLimit(
      limits && limits.maxInstructionsChars,
      4096,
    ),
  };
}

function dailyShortcutHasControlChars(value) {
  return /[\u0000-\u001f\u007f]/.test(value);
}

function blankDailyAppShortcutErrors() {
  return { app: '', chord: '', note: '' };
}

function readSavedDailyAppShortcuts() {
  const snapshot = dailySettingsSnapshot;
  const list = snapshot && Array.isArray(snapshot.appShortcuts) ? snapshot.appShortcuts : [];
  return list
    .filter((rule) => rule !== null && typeof rule === 'object' && !Array.isArray(rule))
    .slice(0, MAX_DAILY_APP_SHORTCUTS)
    .map((rule) => ({
      app: typeof rule.app === 'string' ? rule.app.trim() : '',
      chord: typeof rule.chord === 'string' ? rule.chord.trim() : '',
      note: typeof rule.note === 'string' ? rule.note.trim() : '',
    }))
    .filter((rule) => rule.app.length > 0 || rule.chord.length > 0 || rule.note.length > 0);
}

function syncDailyAppShortcutsDraft(rules) {
  const list = Array.isArray(rules) ? rules : [];
  dailyAppShortcutsDraft = list
    .filter((rule) => rule !== null && typeof rule === 'object' && !Array.isArray(rule))
    .slice(0, MAX_DAILY_APP_SHORTCUTS)
    .map((rule) => ({
      app: typeof rule.app === 'string' ? rule.app : '',
      chord: typeof rule.chord === 'string' ? rule.chord : '',
      note: typeof rule.note === 'string' ? rule.note : '',
    }));
  if (dailyAppShortcutsDraft.length === 0) {
    dailyAppShortcutsDraft.push({ app: '', chord: '', note: '' });
  }
  dailyAppShortcutErrors = dailyAppShortcutsDraft.map(blankDailyAppShortcutErrors);
  dailyAppShortcutsDraftLoaded = true;
}

function ensureDailyAppShortcutErrorsLength() {
  if (!Array.isArray(dailyAppShortcutErrors)) {
    dailyAppShortcutErrors = [];
  }
  while (dailyAppShortcutErrors.length < dailyAppShortcutsDraft.length) {
    dailyAppShortcutErrors.push(blankDailyAppShortcutErrors());
  }
  if (dailyAppShortcutErrors.length > dailyAppShortcutsDraft.length) {
    dailyAppShortcutErrors.length = dailyAppShortcutsDraft.length;
  }
  for (let index = 0; index < dailyAppShortcutErrors.length; index += 1) {
    const entry = dailyAppShortcutErrors[index];
    dailyAppShortcutErrors[index] =
      entry && typeof entry === 'object'
        ? {
            app: typeof entry.app === 'string' ? entry.app : '',
            chord: typeof entry.chord === 'string' ? entry.chord : '',
            note: typeof entry.note === 'string' ? entry.note : '',
          }
        : blankDailyAppShortcutErrors();
  }
}

function isDailyAppShortcutRowBlank(rule) {
  return (
    (!rule || typeof rule !== 'object') ||
    ((typeof rule.app !== 'string' || rule.app.trim().length === 0) &&
      (typeof rule.chord !== 'string' || rule.chord.trim().length === 0) &&
      (typeof rule.note !== 'string' || rule.note.trim().length === 0))
  );
}

function readDailyAppShortcutsFromDraft() {
  return dailyAppShortcutsDraft
    .map((rule) => ({
      app: typeof rule.app === 'string' ? rule.app.trim() : '',
      chord: typeof rule.chord === 'string' ? rule.chord.trim() : '',
      note: typeof rule.note === 'string' ? rule.note.trim() : '',
    }))
    .filter((rule) => rule.app.length > 0 || rule.chord.length > 0 || rule.note.length > 0);
}

function isDailyAppShortcutsDraftDirty() {
  if (!dailySettingsLoaded || !dailyAppShortcutsDraftLoaded || !dailySettingsSnapshot) {
    return false;
  }
  return (
    JSON.stringify(readDailyAppShortcutsFromDraft()) !==
    JSON.stringify(readSavedDailyAppShortcuts())
  );
}

function dailyShortcutControlsDisabled() {
  return (
    !dailyEnabled || !dailySettingsLoaded || dailySettingsPending || dailyState === 'busy'
  );
}

function syncDailyAppShortcutControlStates() {
  const shortcutsDisabled = dailyShortcutControlsDisabled();
  if (elements.dailyAppShortcutsAdd) {
    elements.dailyAppShortcutsAdd.disabled = shortcutsDisabled;
  }
  if (elements.dailyAppShortcutsSave) {
    elements.dailyAppShortcutsSave.disabled = shortcutsDisabled;
  }
  if (elements.dailyAppShortcutsReset) {
    elements.dailyAppShortcutsReset.disabled =
      shortcutsDisabled || !isDailyAppShortcutsDraftDirty();
  }
  if (elements.dailyAppShortcutsList) {
    for (const control of elements.dailyAppShortcutsList.querySelectorAll('input, button')) {
      control.disabled = shortcutsDisabled;
    }
  }
}

function setElementTextIfChanged(element, text) {
  if (element && element.textContent !== text) {
    element.textContent = text;
  }
}

function renderDailyAppShortcutSummaries() {
  const limits = dailyAppShortcutLimits();
  const saved = readSavedDailyAppShortcuts();
  if (elements.dailyAppShortcutsSaved) {
    let text;
    if (!dailySettingsLoaded) {
      text = dailySettingsLoadError
        ? '已保存规则：未知（设置读取失败）'
        : '已保存规则：尚未加载。';
    } else if (saved.length === 0) {
      text = '已保存规则：无（0 条）。';
    } else {
      const summary = saved
        .map((rule) =>
          rule.note.length > 0
            ? `${rule.app} = ${rule.chord}（${rule.note}）`
            : `${rule.app} = ${rule.chord}`,
        )
        .join('；');
      text = `已保存规则（${saved.length} 条）：${summary}。`;
    }
    text += ` 规则文本与现有自定义提示词合计上限 ${limits.maxInstructionsChars} 字符。`;
    setElementTextIfChanged(elements.dailyAppShortcutsSaved, text);
  }
  if (elements.dailyAppShortcutsEffective) {
    let statusText;
    if (!dailyEnabled) {
      statusText = '';
    } else if (!dailySettingsLoaded) {
      statusText = dailySettingsLoadError
        ? '设置读取失败，快捷规则暂不可编辑。'
        : '正在加载设置…';
    } else if (isDailyAppShortcutsDraftDirty()) {
      statusText = '有未保存修改（可点击“放弃未保存修改”恢复为已保存规则）。';
    } else {
      statusText = '草稿已与已保存规则一致。';
    }
    setElementTextIfChanged(elements.dailyAppShortcutsEffective, statusText);
  }
}

function createDailyAppShortcutField(
  labelText,
  fieldName,
  rowIndex,
  value,
  maxLength,
  placeholder,
  onInput,
  errorText,
) {
  const label = document.createElement('label');
  label.textContent = labelText;
  const input = document.createElement('input');
  input.type = 'text';
  input.value = value;
  input.maxLength = maxLength;
  input.autocomplete = 'off';
  input.spellcheck = false;
  input.placeholder = placeholder;
  input.dataset.field = fieldName;
  input.id = `daily-app-shortcut-${rowIndex}-${fieldName}`;
  const error = document.createElement('span');
  error.className = 'daily-app-shortcut-error';
  error.id = `daily-app-shortcut-error-${rowIndex}-${fieldName}`;
  error.dataset.errorField = fieldName;
  error.textContent = errorText;
  input.setAttribute('aria-describedby', error.id);
  if (errorText.length > 0) {
    input.setAttribute('aria-invalid', 'true');
  }
  input.addEventListener('input', () => {
    onInput(input.value);
    if (dailyAppShortcutErrors[rowIndex]) {
      dailyAppShortcutErrors[rowIndex][fieldName] = '';
    }
    error.textContent = '';
    input.removeAttribute('aria-invalid');
    renderDailyAppShortcutSummaries();
    syncDailyAppShortcutControlStates();
  });
  label.appendChild(input);
  label.appendChild(error);
  return label;
}

function focusDailyAppShortcutRowControl(rowIndex) {
  const rows = elements.dailyAppShortcutsList
    ? elements.dailyAppShortcutsList.querySelectorAll('.daily-app-shortcut-row')
    : [];
  const row = rows[rowIndex];
  if (!row) {
    return;
  }
  const remove = row.querySelector('.daily-app-shortcut-remove');
  if (remove && !remove.disabled) {
    remove.focus();
    return;
  }
  const input = row.querySelector('input');
  if (input) {
    input.focus();
  }
}

function removeDailyAppShortcutRow(index) {
  if (dailyShortcutControlsDisabled()) {
    return;
  }
  if (
    dailyAppShortcutsDraft.length === 1 &&
    isDailyAppShortcutRowBlank(dailyAppShortcutsDraft[0])
  ) {
    return;
  }
  ensureDailyAppShortcutErrorsLength();
  dailyAppShortcutsDraft.splice(index, 1);
  dailyAppShortcutErrors.splice(index, 1);
  if (dailyAppShortcutsDraft.length === 0) {
    dailyAppShortcutsDraft.push({ app: '', chord: '', note: '' });
    dailyAppShortcutErrors.push(blankDailyAppShortcutErrors());
  }
  renderDailyAppShortcuts();
  focusDailyAppShortcutRowControl(
    Math.min(index, dailyAppShortcutsDraft.length - 1),
  );
}

function createDailyAppShortcutRow(rule, index) {
  const row = document.createElement('div');
  row.className = 'daily-app-shortcut-row';
  row.dataset.index = String(index);
  row.setAttribute('role', 'group');
  row.setAttribute('aria-label', `快捷启动规则 ${index + 1}`);
  const limits = dailyAppShortcutLimits();
  ensureDailyAppShortcutErrorsLength();
  const errors = dailyAppShortcutErrors[index] || blankDailyAppShortcutErrors();
  const appValue = typeof rule.app === 'string' ? rule.app : '';
  const chordValue = typeof rule.chord === 'string' ? rule.chord : '';
  const noteValue = typeof rule.note === 'string' ? rule.note : '';

  row.appendChild(
    createDailyAppShortcutField(
      '应用名称',
      'app',
      index,
      appValue,
      limits.maxAppChars,
      '例如 Everything',
      (value) => {
        dailyAppShortcutsDraft[index].app = value;
      },
      errors.app,
    ),
  );
  row.appendChild(
    createDailyAppShortcutField(
      '启动组合键',
      'chord',
      index,
      chordValue,
      limits.maxChordChars,
      '例如 ctrl+alt+e',
      (value) => {
        dailyAppShortcutsDraft[index].chord = value;
      },
      errors.chord,
    ),
  );
  row.appendChild(
    createDailyAppShortcutField(
      '备注（可选）',
      'note',
      index,
      noteValue,
      limits.maxNoteChars,
      '可选说明',
      (value) => {
        dailyAppShortcutsDraft[index].note = value;
      },
      errors.note,
    ),
  );

  const onlyBlankRow =
    dailyAppShortcutsDraft.length === 1 &&
    isDailyAppShortcutRowBlank(dailyAppShortcutsDraft[0]);
  if (!onlyBlankRow) {
    const remove = document.createElement('button');
    remove.type = 'button';
    remove.className = 'daily-app-shortcut-remove';
    remove.textContent = '删除';
    const appLabel = appValue.trim();
    remove.setAttribute(
      'aria-label',
      appLabel.length > 0
        ? `删除规则 ${index + 1}（${appLabel}）`
        : `删除规则 ${index + 1}`,
    );
    remove.addEventListener('click', () => {
      removeDailyAppShortcutRow(index);
    });
    row.appendChild(remove);
  }
  return row;
}

function renderDailyAppShortcuts() {
  const list = elements.dailyAppShortcutsList;
  if (!Array.isArray(dailyAppShortcutsDraft)) {
    dailyAppShortcutsDraft = [];
  }
  if (dailyAppShortcutsDraft.length === 0) {
    dailyAppShortcutsDraft.push({ app: '', chord: '', note: '' });
  }
  ensureDailyAppShortcutErrorsLength();
  if (!list) {
    renderDailyAppShortcutSummaries();
    return;
  }
  list.textContent = '';
  for (let index = 0; index < dailyAppShortcutsDraft.length; index += 1) {
    list.appendChild(createDailyAppShortcutRow(dailyAppShortcutsDraft[index], index));
  }
  renderDailyAppShortcutSummaries();
  syncDailyAppShortcutControlStates();
}

function validateDailyAppShortcutsDraftForUi() {
  const limits = dailyAppShortcutLimits();
  const errors = dailyAppShortcutsDraft.map(blankDailyAppShortcutErrors);
  const rules = [];
  let hasFieldError = false;
  for (let index = 0; index < dailyAppShortcutsDraft.length; index += 1) {
    const raw = dailyAppShortcutsDraft[index] || {};
    const app = typeof raw.app === 'string' ? raw.app.trim() : '';
    const chord = typeof raw.chord === 'string' ? raw.chord.trim() : '';
    const note = typeof raw.note === 'string' ? raw.note.trim() : '';
    if (app.length === 0 && chord.length === 0 && note.length === 0) {
      continue;
    }
    let rowInvalid = false;
    if (app.length === 0) {
      errors[index].app = '请填写应用名称（应用名称与启动组合键必须成对填写）';
      rowInvalid = true;
    } else if (app.length > limits.maxAppChars || dailyShortcutHasControlChars(app)) {
      errors[index].app = `应用名称须为 1–${limits.maxAppChars} 字符且不含控制字符`;
      rowInvalid = true;
    }
    let normalizedChord = '';
    if (chord.length === 0) {
      errors[index].chord = '请填写启动组合键（不能只填备注）';
      rowInvalid = true;
    } else {
      const validatedChord = validateDailyShortcutChord(chord);
      if (!validatedChord.ok) {
        errors[index].chord =
          '组合键无效：自定义应用快捷启动请勿使用 Win 修饰键（仅精确 win+r 可作为 Windows Run 回退）；请使用 ctrl/alt/shift 修饰键加一个受支持按键（如 ctrl+alt+e），不支持 ctrl+alt+delete';
        rowInvalid = true;
      } else {
        normalizedChord = validatedChord.chord;
      }
    }
    if (note.length > limits.maxNoteChars || dailyShortcutHasControlChars(note)) {
      errors[index].note = `备注最多 ${limits.maxNoteChars} 字符且不含控制字符`;
      rowInvalid = true;
    }
    if (rowInvalid) {
      hasFieldError = true;
    } else {
      rules.push({ app, chord: normalizedChord, note });
    }
  }
  if (hasFieldError) {
    return {
      ok: false,
      errors,
      summary: '请修正标红的快捷启动规则字段：应用名称和启动组合键必须成对填写，备注不能单独成行。',
    };
  }
  if (rules.length > limits.maxRules) {
    return {
      ok: false,
      errors,
      summary: `最多只能配置 ${limits.maxRules} 条应用快捷启动规则。`,
    };
  }
  return { ok: true, rules, errors };
}

function applyDailyAppShortcutErrors(errors) {
  dailyAppShortcutErrors = errors.map((entry) =>
    entry && typeof entry === 'object' ? entry : blankDailyAppShortcutErrors(),
  );
  ensureDailyAppShortcutErrorsLength();
  let firstInvalid = null;
  const rows = elements.dailyAppShortcutsList
    ? elements.dailyAppShortcutsList.querySelectorAll('.daily-app-shortcut-row')
    : [];
  for (let index = 0; index < rows.length; index += 1) {
    const row = rows[index];
    for (const field of ['app', 'chord', 'note']) {
      const input = row.querySelector(`input[data-field="${field}"]`);
      const error = row.querySelector(`.daily-app-shortcut-error[data-error-field="${field}"]`);
      const message =
        dailyAppShortcutErrors[index] && typeof dailyAppShortcutErrors[index][field] === 'string'
          ? dailyAppShortcutErrors[index][field]
          : '';
      if (error) {
        error.textContent = message;
      }
      if (input) {
        if (message.length > 0) {
          input.setAttribute('aria-invalid', 'true');
          if (!firstInvalid) {
            firstInvalid = input;
          }
        } else {
          input.removeAttribute('aria-invalid');
        }
      }
    }
  }
  return firstInvalid;
}

function resetDailyAppShortcutsDraft() {
  if (dailyShortcutControlsDisabled() || !dailySettingsSnapshot) {
    return;
  }
  syncDailyAppShortcutsDraft(dailySettingsSnapshot.appShortcuts);
  renderDailyAppShortcuts();
  setDailySettingsStatus('已放弃未保存修改，恢复为已保存规则。', 'ok');
}

async function refreshDailySettingsView() {
  const host = globalThis.skydiveHost;
  if (!host || typeof host.getDailySettings !== 'function') {
    dailySettingsLoaded = false;
    dailySettingsLoadError = 'daily/settings-unavailable';
    renderDailyAppShortcuts();
    setDailySettingsStatus('无法读取已保存设置：主进程接口不可用；快捷规则暂不可编辑。', 'error');
    return;
  }
  try {
    const snapshot = await host.getDailySettings();
    if (snapshot && snapshot.enabled === true) {
      dailySettingsSnapshot = snapshot;
      dailySettingsLoaded = true;
      dailySettingsLoadError = '';
      if (!dailyAppShortcutsDraftLoaded) {
        syncDailyAppShortcutsDraft(snapshot.appShortcuts);
      }
      renderDailySettings();
      return;
    }
    dailySettingsLoaded = false;
    dailySettingsLoadError = 'daily/settings-invalid';
    renderDailyAppShortcuts();
    setDailySettingsStatus('无法读取已保存设置；快捷规则暂不可编辑。', 'error');
  } catch {
    // Settings read failure is surfaced explicitly; unknown saved rules are
    // never rendered as a saved empty list and edits stay disabled until loaded.
    dailySettingsLoaded = false;
    dailySettingsLoadError = 'daily/settings-read-failed';
    renderDailyAppShortcuts();
    setDailySettingsStatus(
      '读取设置失败；快捷规则暂不可编辑，请关闭设置后重试或重启每日助手。',
      'error',
    );
  }
}

async function openDailySettings() {
  if (!dailyEnabled) {
    return;
  }
  if (elements.dailyPanel) {
    elements.dailyPanel.hidden = true;
  }
  if (elements.dailySettingsPanel) {
    elements.dailySettingsPanel.hidden = false;
  }
  if (elements.dailySettingsToggle) {
    elements.dailySettingsToggle.setAttribute('aria-expanded', 'true');
  }
  setDailySettingsStatus('');
  await refreshDailySettingsView();
  if (dailyState === 'busy' && dailySettingsLoaded) {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。');
  }
  if (elements.dailyModelSelect) {
    elements.dailyModelSelect.focus();
  }
}

function closeDailySettings() {
  if (elements.dailySettingsPanel) {
    elements.dailySettingsPanel.hidden = true;
  }
  if (elements.dailyPanel && dailyEnabled) {
    elements.dailyPanel.hidden = false;
  }
  if (elements.dailySettingsToggle) {
    elements.dailySettingsToggle.setAttribute('aria-expanded', 'false');
    elements.dailySettingsToggle.focus();
  }
  setDailySettingsStatus('');
}

function addDailyAppShortcutRow() {
  if (!dailyEnabled || !dailySettingsLoaded || dailySettingsPending) {
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    return;
  }
  if (readDailyAppShortcutsFromDraft().length >= MAX_DAILY_APP_SHORTCUTS) {
    setDailySettingsStatus(`最多只能配置 ${MAX_DAILY_APP_SHORTCUTS} 条应用快捷启动规则。`, 'error');
    return;
  }
  let targetIndex = -1;
  if (dailyAppShortcutsDraft.length >= MAX_DAILY_APP_SHORTCUTS) {
    targetIndex = dailyAppShortcutsDraft.findIndex((rule) => isDailyAppShortcutRowBlank(rule));
    if (targetIndex === -1) {
      setDailySettingsStatus('请先填写或删除现有空白/多余行。', 'error');
      return;
    }
  } else {
    dailyAppShortcutsDraft.push({ app: '', chord: '', note: '' });
    ensureDailyAppShortcutErrorsLength();
    targetIndex = dailyAppShortcutsDraft.length - 1;
    renderDailyAppShortcuts();
  }
  const rows = elements.dailyAppShortcutsList
    ? elements.dailyAppShortcutsList.querySelectorAll('.daily-app-shortcut-row')
    : [];
  const row = rows[targetIndex];
  const input = row ? row.querySelector('input') : null;
  if (input) {
    input.focus();
  }
}

async function saveDailyAppShortcutsSelection() {
  if (!dailyEnabled || !dailySettingsLoaded || dailySettingsPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setDailyAppShortcuts !== 'function') {
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    return;
  }
  const validation = validateDailyAppShortcutsDraftForUi();
  if (!validation.ok) {
    const firstInvalid = applyDailyAppShortcutErrors(validation.errors);
    setDailySettingsStatus(validation.summary, 'error');
    if (firstInvalid) {
      firstInvalid.focus();
    }
    syncDailyAppShortcutControlStates();
    return;
  }
  const rules = validation.rules;
  const limits = dailyAppShortcutLimits();
  if (rules.length > limits.maxRules) {
    setDailySettingsStatus(`最多只能配置 ${limits.maxRules} 条应用快捷启动规则。`, 'error');
    return;
  }
  dailySettingsPending = true;
  updateDailyControls();
  setDailySettingsStatus('正在保存…');
  try {
    const response = await host.setDailyAppShortcuts(rules);
    if (response && response.ok === true) {
      dailySettingsSnapshot = response;
      syncDailyAppShortcutsDraft(response.appShortcuts);
      // Only refresh the shortcut list so unsaved model/custom drafts stay intact.
      renderDailyAppShortcuts();
      setDailySettingsStatus(
        response.changed
          ? '已保存；下一次任务将使用新的应用快捷启动规则（会重新启动代理并请求采集授权）。'
          : '已保存当前应用快捷启动规则。',
        'ok',
      );
    } else {
      const code =
        response && typeof response.error === 'string' ? response.error : 'daily/settings-failed';
      if (code === 'daily/busy') {
        setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
      } else if (code === 'daily/disabled') {
        setDailySettingsStatus('每日助手未启用。', 'error');
      } else if (code === 'daily/invalid-app-shortcuts') {
        setDailySettingsStatus(
          `规则格式无效：请检查应用名称（1–${MAX_DAILY_APP_NAME_CHARS} 字符）、组合键（自定义应用快捷启动请勿使用 Win 修饰键；仅精确 win+r 可作为 Windows Run 回退；其他请使用 ctrl/alt/shift 修饰键加一个受支持按键如 ctrl+alt+e，不支持 ctrl+alt+delete）及备注（最多 ${MAX_DAILY_APP_SHORTCUT_NOTE_CHARS} 字符），且最多 ${MAX_DAILY_APP_SHORTCUTS} 条。`,
          'error',
        );
      } else if (code === 'daily/instructions-too-long') {
        setDailySettingsStatus(
          '规则与现有自定义提示词合计超过 4096 字符上限，请减少规则或缩短内容。',
          'error',
        );
      } else if (code === 'daily/settings-write-failed') {
        setDailySettingsStatus('保存设置失败，请检查本地配置目录权限。', 'error');
      } else {
        setDailySettingsStatus(`保存失败：${code}`, 'error');
      }
    }
  } catch {
    setDailySettingsStatus('保存失败：无法连接主进程。', 'error');
  }
  dailySettingsPending = false;
  updateDailyControls();
}

async function saveDailyModelSelection() {
  if (!dailyEnabled || dailySettingsPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setDailyModel !== 'function') {
    return;
  }
  const select = elements.dailyModelSelect;
  const selected = select ? select.value : '';
  const model =
    selected === DAILY_MODEL_CUSTOM_VALUE
      ? (elements.dailyModelCustom ? elements.dailyModelCustom.value.trim() : '')
      : selected;
  if (model.length === 0) {
    setDailySettingsStatus('请输入模型 ID。', 'error');
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    return;
  }
  dailySettingsPending = true;
  updateDailyControls();
  setDailySettingsStatus('正在保存…');
  try {
    const response = await host.setDailyModel(model);
    if (response && response.ok === true) {
      dailySettingsSnapshot = response;
      renderDailySettings();
      setDailySettingsStatus(
        response.changed
          ? '已保存；下一次任务将使用新模型（会重新启动代理并请求采集授权）。'
          : '已保存当前模型。',
        'ok',
      );
    } else {
      const code =
        response && typeof response.error === 'string' ? response.error : 'daily/settings-failed';
      if (code === 'daily/busy') {
        setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
      } else if (code === 'daily/invalid-model') {
        setDailySettingsStatus('模型 ID 格式无效（仅允许字母、数字、. _ : / -）。', 'error');
      } else if (code === 'daily/settings-write-failed') {
        setDailySettingsStatus('保存设置失败，请检查本地配置目录权限。', 'error');
      } else {
        setDailySettingsStatus(`保存失败：${code}`, 'error');
      }
    }
  } catch {
    setDailySettingsStatus('保存失败：无法连接主进程。', 'error');
  }
  dailySettingsPending = false;
  updateDailyControls();
}

async function saveDailyReasoningSelection(enabled) {
  if (!dailyEnabled || dailySettingsPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setDailyReasoning !== 'function') {
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    renderDailyReasoning();
    return;
  }
  dailySettingsPending = true;
  updateDailyControls();
  setDailySettingsStatus('正在保存…');
  try {
    const response = await host.setDailyReasoning(enabled === true);
    if (response && response.ok === true) {
      dailySettingsSnapshot = response;
      renderDailyReasoning();
      setDailySettingsStatus(
        response.changed
          ? '已保存；下一次任务将使用新的 Reasoning 设置（会重新启动代理并请求采集授权）。'
          : '已保存当前 Reasoning 设置。',
        'ok',
      );
    } else {
      const code =
        response && typeof response.error === 'string' ? response.error : 'daily/settings-failed';
      if (code === 'daily/busy') {
        setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
      } else if (code === 'daily/disabled') {
        setDailySettingsStatus('每日助手未启用。', 'error');
      } else if (code === 'daily/invalid-reasoning') {
        setDailySettingsStatus('Reasoning 设置值无效。', 'error');
      } else if (code === 'daily/settings-write-failed') {
        setDailySettingsStatus('保存设置失败，请检查本地配置目录权限。', 'error');
      } else {
        setDailySettingsStatus(`保存失败：${code}`, 'error');
      }
      renderDailyReasoning();
    }
  } catch {
    setDailySettingsStatus('保存失败：无法连接主进程。', 'error');
    renderDailyReasoning();
  }
  dailySettingsPending = false;
  updateDailyControls();
}

async function saveDailyReasoningLogSelection(enabled) {
  if (!dailyEnabled || dailySettingsPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setDailyReasoningLog !== 'function') {
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    renderDailyReasoningLog();
    return;
  }
  dailySettingsPending = true;
  updateDailyControls();
  setDailySettingsStatus('正在保存…');
  try {
    const response = await host.setDailyReasoningLog(enabled === true);
    if (response && response.ok === true) {
      dailySettingsSnapshot = response;
      renderDailyReasoningLog();
      setDailySettingsStatus(
        response.changed
          ? '已保存；下一次任务将使用新的完整推理文本日志设置（会重新启动代理并请求采集授权）。'
          : '已保存当前完整推理文本日志设置。',
        'ok',
      );
    } else {
      const code =
        response && typeof response.error === 'string' ? response.error : 'daily/settings-failed';
      if (code === 'daily/busy') {
        setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
      } else if (code === 'daily/disabled') {
        setDailySettingsStatus('每日助手未启用。', 'error');
      } else if (code === 'daily/invalid-reasoning-log') {
        setDailySettingsStatus('完整推理文本日志设置值无效。', 'error');
      } else if (code === 'daily/settings-write-failed') {
        setDailySettingsStatus('保存设置失败，请检查本地配置目录权限。', 'error');
      } else {
        setDailySettingsStatus(`保存失败：${code}`, 'error');
      }
      renderDailyReasoningLog();
    }
  } catch {
    setDailySettingsStatus('保存失败：无法连接主进程。', 'error');
    renderDailyReasoningLog();
  }
  dailySettingsPending = false;
  updateDailyControls();
}

async function saveDailyObserveAccelerationSelection(nativeInput) {
  if (!dailyEnabled || dailySettingsPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setDailyNativeInput !== 'function') {
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    renderDailyObserveAcceleration();
    return;
  }
  dailySettingsPending = true;
  updateDailyControls();
  setDailySettingsStatus('正在保存…');
  try {
    const response = await host.setDailyNativeInput(nativeInput === true);
    if (response && response.ok === true) {
      dailySettingsSnapshot = response;
      // Only refresh this setting so an unsaved custom model draft stays intact.
      renderDailyObserveAcceleration();
      setDailySettingsStatus(
        response.changed
          ? '已保存；下一次任务将使用新的输入模式（会重新启动代理并请求采集授权）。'
          : '已保存当前输入模式。',
        'ok',
      );
    } else {
      const code =
        response && typeof response.error === 'string' ? response.error : 'daily/settings-failed';
      if (code === 'daily/busy') {
        setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
      } else if (code === 'daily/disabled') {
        setDailySettingsStatus('每日助手未启用。', 'error');
      } else if (code === 'daily/invalid-native-input') {
        setDailySettingsStatus('输入模式设置值无效。', 'error');
      } else if (code === 'daily/settings-write-failed') {
        setDailySettingsStatus('保存设置失败，请检查本地配置目录权限。', 'error');
      } else {
        setDailySettingsStatus(`保存失败：${code}`, 'error');
      }
      renderDailyObserveAcceleration();
    }
  } catch {
    setDailySettingsStatus('保存失败：无法连接主进程。', 'error');
    renderDailyObserveAcceleration();
  }
  dailySettingsPending = false;
  updateDailyControls();
}

async function saveDailySafetyGuardsSelection(enabled) {
  if (!dailyEnabled || dailySettingsPending) {
    return;
  }
  const host = globalThis.skydiveHost;
  if (!host || typeof host.setDailySafetyGuards !== 'function') {
    return;
  }
  if (dailyState === 'busy') {
    setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
    renderDailySafetyGuards();
    return;
  }
  dailySettingsPending = true;
  updateDailyControls();
  setDailySettingsStatus('正在保存…');
  try {
    const response = await host.setDailySafetyGuards(enabled === true);
    if (response && response.ok === true) {
      dailySettingsSnapshot = response;
      renderDailySafetyGuards();
      setDailySettingsStatus(
        response.changed
          ? '已保存；下一次任务将使用新的安全守卫设置（会重新启动代理并请求采集授权）。'
          : '已保存当前安全守卫设置。',
        'ok',
      );
    } else {
      const code =
        response && typeof response.error === 'string' ? response.error : 'daily/settings-failed';
      if (code === 'daily/busy') {
        setDailySettingsStatus('任务运行中，请先停止当前任务再修改设置。', 'error');
      } else if (code === 'daily/disabled') {
        setDailySettingsStatus('每日助手未启用。', 'error');
      } else if (code === 'daily/invalid-safety-guards') {
        setDailySettingsStatus('安全守卫设置值无效。', 'error');
      } else if (code === 'daily/settings-write-failed') {
        setDailySettingsStatus('保存设置失败，请检查本地配置目录权限。', 'error');
      } else {
        setDailySettingsStatus(`保存失败：${code}`, 'error');
      }
      renderDailySafetyGuards();
    }
  } catch {
    setDailySettingsStatus('保存失败：无法连接主进程。', 'error');
    renderDailySafetyGuards();
  }
  dailySettingsPending = false;
  updateDailyControls();
}

async function initDaily() {
  const host = globalThis.skydiveHost;
  if (!host || typeof host.getDailyState !== 'function') {
    return;
  }
  let snapshot = null;
  try {
    snapshot = await host.getDailyState();
  } catch {
    snapshot = null;
  }
  if (!snapshot || snapshot.enabled !== true) {
    dailyEnabled = false;
    if (elements.dailyPanel) {
      elements.dailyPanel.hidden = true;
    }
    if (elements.dailySettingsPanel) {
      elements.dailySettingsPanel.hidden = true;
    }
    return;
  }
  dailyEnabled = true;
  if (elements.dailyPanel) {
    elements.dailyPanel.hidden = false;
  }
  dailyCapabilities =
    snapshot.capabilities && typeof snapshot.capabilities === 'object'
      ? snapshot.capabilities
      : null;
  dailyState = snapshot.state === 'busy' ? 'busy' : 'idle';
  renderDailyCapabilities();
  updateDailyControls();
  if (!dailyEventsSubscribed && typeof host.onDailyEvent === 'function') {
    dailyEventsSubscribed = true;
    try {
      host.onDailyEvent(handleDailyEvent);
    } catch {
      // Daily event subscription is best-effort.
    }
  }
  await refreshDailySettingsView();
}

if (elements.dailySubmit) {
  elements.dailySubmit.addEventListener('click', () => {
    void submitDailyTask();
  });
}
if (elements.dailyStop) {
  elements.dailyStop.addEventListener('click', () => {
    void cancelDailyTask();
  });
}
if (elements.dailySettingsToggle) {
  elements.dailySettingsToggle.addEventListener('click', () => {
    void openDailySettings();
  });
}
if (elements.dailySettingsClose) {
  elements.dailySettingsClose.addEventListener('click', () => {
    closeDailySettings();
  });
}
if (elements.dailyModelSelect) {
  elements.dailyModelSelect.addEventListener('change', () => {
    const custom = elements.dailyModelSelect.value === DAILY_MODEL_CUSTOM_VALUE;
    if (elements.dailyModelCustomRow) {
      elements.dailyModelCustomRow.hidden = !custom;
    }
    if (custom && elements.dailyModelCustom) {
      elements.dailyModelCustom.focus();
    }
  });
}
if (elements.dailyModelSave) {
  elements.dailyModelSave.addEventListener('click', () => {
    void saveDailyModelSelection();
  });
}
if (elements.dailyReasoningToggle) {
  elements.dailyReasoningToggle.addEventListener('change', () => {
    void saveDailyReasoningSelection(elements.dailyReasoningToggle.checked === true);
  });
}
if (elements.dailyReasoningLogToggle) {
  elements.dailyReasoningLogToggle.addEventListener('change', () => {
    void saveDailyReasoningLogSelection(elements.dailyReasoningLogToggle.checked === true);
  });
}
if (elements.dailyObserveAccelerationToggle) {
  elements.dailyObserveAccelerationToggle.addEventListener('change', () => {
    void saveDailyObserveAccelerationSelection(
      elements.dailyObserveAccelerationToggle.checked === true,
    );
  });
}
if (elements.dailySafetyGuardsToggle) {
  elements.dailySafetyGuardsToggle.addEventListener('change', () => {
    void saveDailySafetyGuardsSelection(elements.dailySafetyGuardsToggle.checked === true);
  });
}
if (elements.dailyAppShortcutsAdd) {
  elements.dailyAppShortcutsAdd.addEventListener('click', () => {
    addDailyAppShortcutRow();
  });
}
if (elements.dailyAppShortcutsReset) {
  elements.dailyAppShortcutsReset.addEventListener('click', () => {
    resetDailyAppShortcutsDraft();
  });
}
if (elements.dailyAppShortcutsSave) {
  elements.dailyAppShortcutsSave.addEventListener('click', () => {
    void saveDailyAppShortcutsSelection();
  });
}
if (elements.dailyVoiceToggle) {
  elements.dailyVoiceToggle.addEventListener('click', () => {
    if (dailyVoiceActive) {
      void stopDailyVoice();
    } else {
      void startDailyVoice();
    }
  });
}
if (elements.dailyTaskInput) {
  elements.dailyTaskInput.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      void submitDailyTask();
    }
  });
}

function subscribeHostEvents() {
  const host = globalThis.skydiveHost;
  if (!host) {
    return;
  }
  if (typeof host.onStatus === 'function') {
    try {
      host.onStatus((status) => {
        renderStatus(status);
      });
    } catch {
      // Status subscription is best-effort.
    }
  }
  if (typeof host.onIceCandidate === 'function') {
    try {
      host.onIceCandidate((payload) => {
        handleRemoteIceCandidate(payload);
      });
    } catch {
      // ICE subscription is best-effort; non-trickle offer/answer still applies.
    }
  }
  if (typeof host.onThinkingSummaryChanged === 'function') {
    try {
      host.onThinkingSummaryChanged((state) => {
        applyThinkingSummaryState(state);
      });
    } catch {
      // Thinking-summary subscription is best-effort; get/set still work.
    }
  }
}

if (elements.startNegotiation) {
  elements.startNegotiation.disabled = true;
}
if (elements.closeNegotiation) {
  elements.closeNegotiation.disabled = true;
}

subscribeHostEvents();
resetClientSessionState();
updateStatusCardToggle();
updateThinkingSummaryControl();
void refreshStatus();
void refreshStatusCardVisibility();
void refreshThinkingSummary();
void initDaily();
