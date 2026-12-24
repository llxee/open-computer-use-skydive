import { app, BrowserWindow, dialog, ipcMain, Menu, screen, session } from 'electron';
import fs from 'node:fs/promises';
import net from 'node:net';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  buildTrustedStatusSnapshot,
  createStatusCoalescer,
  decideStatusCardShow,
  sanitizeRendererStatusTelemetry,
} from './card/status-model.mjs';
import {
  applyLlmThinkingSummaryPolicy,
  describeLlmOverlayStatus,
  isLlmOverlayActivePhase,
  validateLlmOverlayStatus,
  validateThinkingSummaryPolicy,
} from './overlay/llm-status-model.mjs';
import {
  LLM_MESSAGE_DEFAULT_TTL_MS,
  shouldAcceptOverlaySeq,
  validateOverlayMessagePayload,
  validateOverlayReply,
} from './overlay/llm-message-model.mjs';
import {
  shouldAcceptAgentSeq,
  validateAgentCursorPayload,
  validateOverlayAnnotationPayload,
  validateUiChromePayload,
  validateUiStopParams,
  validateUiStopResult,
} from './overlay/agent-overlay-model.mjs';
import {
  applyContentProtection,
  createOverlayProtectionTracker,
} from './overlay/content-protection.mjs';
import {
  createBoundedRequestIdSet,
  createUiDialogRegistry,
  isUiRequestClosed,
  validateUiRequestClosedParams,
} from './ui-request-state.mjs';
import {
  DAILY_MODEL_OPTIONS,
  DAILY_REASONING_EFFORT_DISABLED,
  DEFAULT_DAILY_CAPABILITIES_TIMEOUT_MS,
  DEFAULT_DAILY_MODEL,
  DEFAULT_DAILY_NATIVE_INPUT,
  DEFAULT_DAILY_REASONING,
  DEFAULT_DAILY_REASONING_LOG,
  DEFAULT_DAILY_SAFETY_GUARDS,
  MAX_DAILY_APP_NAME_CHARS,
  MAX_DAILY_APP_SHORTCUT_NOTE_CHARS,
  MAX_DAILY_APP_SHORTCUTS,
  MAX_DAILY_INSTRUCTIONS_CHARS,
  MAX_DAILY_SHORTCUT_CHORD_CHARS,
  composeDailyInstructions,
  isDailyModeEnabled,
  normalizeDailyAppShortcuts,
  normalizeDailyNativeInput,
  normalizeDailyReasoning,
  normalizeDailyReasoningLog,
  normalizeDailySafetyGuards,
  resolveDailyInputMode,
  resolveDailyNativeInputMode,
  sanitizeBoundedText,
  validateDailyAppShortcuts,
  validateDailyModelId,
  validateDailyNativeInput,
  validateDailyPlaybackPayload,
  validateDailyReasoning,
  validateDailyReasoningLog,
  validateDailySafetyGuards,
  validateDailyTaskText,
  validateDailyVoicePcmBase64,
} from './daily/daily-model.mjs';
import { createDailyHostController, normalizeTaskClosedSource } from './daily/host-controller.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const RENDERER_ENTRY = path.join(__dirname, 'renderer', 'index.html');
const INDICATOR_ENTRY = path.join(__dirname, 'indicator', 'indicator.html');
const STATUS_CARD_ENTRY = path.join(__dirname, 'card', 'status-card.html');
const STATUS_CARD_PRELOAD = path.join(__dirname, 'card', 'status-card-preload.cjs');
const LLM_OVERLAY_ENTRY = path.join(__dirname, 'overlay', 'llm-status-overlay.html');
const LLM_OVERLAY_PRELOAD = path.join(__dirname, 'overlay', 'llm-status-overlay-preload.cjs');
const LLM_MESSAGE_OVERLAY_ENTRY = path.join(__dirname, 'overlay', 'llm-message-overlay.html');
const LLM_MESSAGE_OVERLAY_PRELOAD = path.join(__dirname, 'overlay', 'llm-message-overlay-preload.cjs');
const LLM_MESSAGE_REPLY_ENTRY = path.join(__dirname, 'overlay', 'llm-message-reply.html');
const LLM_MESSAGE_REPLY_PRELOAD = path.join(__dirname, 'overlay', 'llm-message-reply-preload.cjs');
const AGENT_OVERLAY_ENTRY = path.join(__dirname, 'overlay', 'agent-overlay.html');
const AGENT_OVERLAY_PRELOAD = path.join(__dirname, 'overlay', 'agent-overlay-preload.cjs');
const STOP_PILL_ENTRY = path.join(__dirname, 'overlay', 'stop-pill.html');
const STOP_PILL_PRELOAD = path.join(__dirname, 'overlay', 'stop-pill-preload.cjs');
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
const STATUS_CARD_READ_CHANNEL = 'skydive:status-card:read';
const STATUS_CARD_SNAPSHOT_CHANNEL = 'skydive:status-card:snapshot';
const LLM_STATUS_GET_CHANNEL = 'skydive:llm-status:get';
const LLM_STATUS_CHANGED_CHANNEL = 'skydive:llm-status:changed';
const THINKING_SUMMARY_GET_CHANNEL = 'skydive:thinking-summary:get';
const THINKING_SUMMARY_SET_CHANNEL = 'skydive:thinking-summary:set';
const THINKING_SUMMARY_CHANGED_CHANNEL = 'skydive:thinking-summary:changed';
const LLM_OVERLAY_TERMINAL_TTL_MS = 4000;
const LLM_MESSAGE_GET_CHANNEL = 'skydive:llm-message:get';
const LLM_MESSAGE_CHANGED_CHANNEL = 'skydive:llm-message:changed';
const LLM_MESSAGE_REPLY_CHANNEL = 'skydive:llm-message:reply';
const AGENT_OVERLAY_GET_CHANNEL = 'skydive:agent-overlay:get';
const AGENT_OVERLAY_STATE_CHANNEL = 'skydive:agent-overlay:state';
const STOP_PILL_STATE_CHANNEL = 'skydive:stop-pill:state';
const STOP_PILL_STOP_CHANNEL = 'skydive:stop-pill:stop';
const DAILY_GET_STATE_CHANNEL = 'skydive:daily:get-state';
const DAILY_SUBMIT_CHANNEL = 'skydive:daily:submit';
const DAILY_CANCEL_CHANNEL = 'skydive:daily:cancel';
const DAILY_EVENT_CHANNEL = 'skydive:daily:event';
const DAILY_VOICE_START_CHANNEL = 'skydive:daily:voice-start';
const DAILY_VOICE_STOP_CHANNEL = 'skydive:daily:voice-stop';
const DAILY_VOICE_PCM_CHANNEL = 'skydive:daily:voice-pcm';
const DAILY_PLAYBACK_CHANNEL = 'skydive:daily:playback';
const DAILY_GET_SETTINGS_CHANNEL = 'skydive:daily:get-settings';
const DAILY_SET_MODEL_CHANNEL = 'skydive:daily:set-model';
const DAILY_SET_REASONING_CHANNEL = 'skydive:daily:set-reasoning';
const DAILY_SET_REASONING_LOG_CHANNEL = 'skydive:daily:set-reasoning-log';
const DAILY_SET_NATIVE_INPUT_CHANNEL = 'skydive:daily:set-native-input';
const DAILY_SET_APP_SHORTCUTS_CHANNEL = 'skydive:daily:set-app-shortcuts';
const DAILY_SET_SAFETY_GUARDS_CHANNEL = 'skydive:daily:set-safety-guards';
const UI_OVERLAY_REPLY_TIMEOUT_MS = 5000;
const UI_OVERLAY_PROTECTION_TIMEOUT_MS = 5000;
const UI_THINKING_SUMMARY_TIMEOUT_MS = 5000;
const UI_SAFETY_GUARDS_TIMEOUT_MS = 5000;
const UI_STOP_TIMEOUT_MS = 5000;
const THINKING_SUMMARY_LIMITATION_ALLOWLIST = Object.freeze([
  'thinking_summary_unavailable',
]);

const PROTOCOL_VERSION = '0.1';
const CLIENT_NAME = 'Electron app';
const RUNTIME_ROLES = Object.freeze(['controller', 'ui']);
// UI-only host mode supports running the trusted consent/confirm dialogs while
// an external controller host owns the runtime session (no controller pipe
// connection is attempted from Electron).
const UI_ONLY_RUNTIME = process.env.OCU_ELECTRON_UI_ONLY === '1';
const ACTIVE_RUNTIME_ROLES = Object.freeze(UI_ONLY_RUNTIME ? ['ui'] : RUNTIME_ROLES);
const DAILY_ENABLED = isDailyModeEnabled(process.env);
const PIPE_PATH_PREFIX = '\\\\.\\pipe\\';
const HELLO_REQUEST_ID = 1;

const MAX_ENDPOINT_BYTES = 16 * 1024;
const MAX_PIPE_FRAME_BYTES = 64 * 1024;
const MIN_TOKEN_BYTES = 32;
const MAX_TOKEN_BYTES = 1024;
const CONNECT_HANDSHAKE_TIMEOUT_MS = 5000;
const RETRY_INTERVAL_MS = 2000;
const MAX_RETRY_ATTEMPTS = 15;
const MAX_OFFER_SDP_BYTES = 256 * 1024;
const SIGNALING_REQUEST_TIMEOUT_MS = 10000;
const RUNTIME_STATE_TIMEOUT_MS = 2000;
const UI_DECISION_TIMEOUT_MS = 5000;
const MAX_CONNECTION_ID_CHARS = 128;
const MAX_EXPIRES_AT_CHARS = 64;
const MAX_REQUEST_ID_CHARS = 512;
const MAX_UI_REQUEST_MEMORY = 512;
const BASE_WINDOW_TITLE = 'Skydive Reference Host (v0.1 Control Plane)';

const MEDIA_REPORT_STATES = new Set(['stopped', 'starting', 'streaming', 'degraded']);
const CONTROLLER_REQUEST_METHODS = new Set(['webrtc.createOffer', 'webrtc.close', 'runtime.state']);
const UI_REQUEST_METHODS = new Set([
  'ui.decision',
  'ui.overlayReply',
  'ui.overlayProtection',
  'ui.setThinkingSummary',
  'ui.setSafetyGuards',
  'ui.stop',
]);
const UI_DECISIONS = new Set(['allow', 'deny', 'cancel']);

const SIGNALING_ERROR = Object.freeze({
  unavailable: 'signaling_unavailable',
  timeout: 'signaling_timeout',
  rejected: 'signaling_rejected',
  invalidOffer: 'invalid_offer',
});

const REASON = Object.freeze({
  connected: 'connected',
  connecting: 'connecting',
  platformUnsupported: 'platform_unsupported',
  endpointUnavailable: 'endpoint_unavailable',
  endpointInvalid: 'endpoint_invalid',
  endpointIoError: 'endpoint_io_error',
  connectFailed: 'connect_failed',
  handshakeRejected: 'handshake_rejected',
  handshakeFailed: 'handshake_failed',
  handshakeTimeout: 'handshake_timeout',
  protocolError: 'protocol_error',
  connectionLost: 'connection_lost',
  retryExhausted: 'retry_exhausted',
  shuttingDown: 'shutting_down',
});

const REASON_DETAIL = Object.freeze({
  [REASON.connected]:
    'Controller and UI named pipes are authenticated with the local runtime. Fixed signaling IPC, renderer control-plane negotiation, native main-process dialogs, and the capture indicator are available; real media and helper frames are not claimed by this host alone.',
  [REASON.connecting]: 'Connecting to the local runtime named pipes.',
  [REASON.platformUnsupported]: 'The runtime named-pipe bridge is only available on Windows.',
  [REASON.endpointUnavailable]: 'The runtime endpoint file is not available.',
  [REASON.endpointInvalid]: 'The runtime endpoint file failed validation.',
  [REASON.endpointIoError]: 'The runtime endpoint file could not be read.',
  [REASON.connectFailed]: 'The local runtime named pipe is not reachable.',
  [REASON.handshakeRejected]: 'The runtime rejected the named-pipe hello request.',
  [REASON.handshakeFailed]: 'The named-pipe hello request did not complete.',
  [REASON.handshakeTimeout]: 'The runtime named-pipe handshake timed out.',
  [REASON.protocolError]: 'The runtime named-pipe response was invalid.',
  [REASON.connectionLost]: 'The runtime named-pipe connection was lost.',
  [REASON.retryExhausted]: 'Runtime named-pipe connection attempts are exhausted.',
  [REASON.shuttingDown]: 'The host is shutting down.',
});

const roleStates = Object.create(null);
for (const role of RUNTIME_ROLES) {
  roleStates[role] = {
    authenticated: false,
    attempt: null,
    retryCount: 0,
  };
}

let bridgeStarted = false;
let shuttingDown = false;
let passInProgress = false;
let passEpoch = 0;
let retryTimer = null;
let connectionReason = REASON.endpointUnavailable;
let mainWindow = null;
let indicatorWindow = null;
let statusCardWindow = null;
let statusCardVisible = false;
let statusCardBaseSnapshot = null;
let statusCardSnapshot = null;
let statusCardCoalescer = null;
let statusCardHandlersRegistered = false;
let statusCardRendererTelemetry = null;
let statusCardExclusionStatus = 'unavailable';
let statusCardContentProtected = false;
let statusCardContentProtectionFailed = false;
let statusCardPreparedBeforeCapture = false;
let llmOverlayWindow = null;
let llmOverlayVisible = false;
let llmOverlayShouldShow = false;
let llmOverlayPayload = null;
let llmOverlayCoalescer = null;
let llmOverlayHandlersRegistered = false;
let llmOverlayContentProtected = false;
let llmOverlayContentProtectionFailed = false;
let llmOverlayExclusionStatus = 'unavailable';
let llmOverlayLastSeq = 0;
let llmOverlayHideTimer = null;
let llmMessageOverlayWindow = null;
let llmMessageOverlayVisible = false;
let llmMessageOverlayShouldShow = false;
let llmMessagePayload = null;
let llmMessageCoalescer = null;
let llmMessageContentProtected = false;
let llmMessageContentProtectionFailed = false;
let llmMessageExclusionStatus = 'unavailable';
let llmMessageLastSeq = 0;
let llmMessageHideTimer = null;
let llmMessageReplyWindow = null;
let llmMessageReplyVisible = false;
let llmMessageReplyContentProtected = false;
let llmMessageReplyContentProtectionFailed = false;
let llmMessageHandlersRegistered = false;
let agentOverlayWindow = null;
let agentOverlayVisible = false;
let agentOverlayShouldShow = false;
let agentOverlayHandlersRegistered = false;
let agentOverlayCoalescer = null;
let agentOverlayCursorPayload = null;
let agentOverlayAnnotationPayload = null;
let agentOverlayLastCursorSeq = 0;
let agentOverlayLastAnnotationSeq = 0;
let stopPillWindow = null;
let stopPillShouldShow = false;
let stopPillHandlersRegistered = false;
let stopPillRequestPending = false;
let trustedRuntimeState = null;
let trustedRuntimeSnapshot = null;
let trustedAgentSnapshot = null;
let reportedMediaState = 'unavailable';
let statusHandlerRegistered = false;
let signalingHandlerRegistered = false;
let mediaReportHandlerRegistered = false;
let captureGrantApproved = false;
let captureGrantSessionId = '';
let captureGrantEpoch = 0;
let uiPromptChain = Promise.resolve();
const seenUiRequestIds = new Set();
const closedUiRequestIds = createBoundedRequestIdSet(MAX_UI_REQUEST_MEMORY);
const uiDialogs = createUiDialogRegistry();
let overlayProtectionSendInFlight = false;
let overlayProtectionPendingPayload = null;
let thinkingSummaryPolicy = 'auto';
let thinkingSummaryLimitations = Object.freeze([]);
let thinkingSummaryRuntimeSynced = false;
let thinkingSummarySyncInFlight = false;
let thinkingSummarySyncPending = false;
let thinkingSummaryHandlersRegistered = false;
let safetyGuardsRuntimeSynced = false;
let dailyController = null;
let dailyHandlersRegistered = false;
let dailyVoicePermissionGranted = false;
let dailySettings = {
  model: '',
  reasoning: DEFAULT_DAILY_REASONING,
  reasoningLog: DEFAULT_DAILY_REASONING_LOG,
  nativeInput: DEFAULT_DAILY_NATIVE_INPUT,
  safetyGuards: DEFAULT_DAILY_SAFETY_GUARDS,
  appShortcuts: [],
};
let dailySettingsLoaded = false;
let dailyModelOverride = '';
let dailyReasoningOverride = null;
let dailyNativeInputOverride = null;

const overlayProtectionTracker = createOverlayProtectionTracker({
  onChange: (payload) => {
    try {
      sendUiOverlayProtection(payload);
    } catch {
      // Reporting protection state must never break fail-closed cleanup.
    }
  },
});

function protectOwnOverlay(win, surface) {
  const result = applyContentProtection(win);
  overlayProtectionTracker.report(surface, result);
  return result;
}

function abortAllUiDialogs() {
  uiDialogs.abortAll();
}

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isBoundedString(value, minLength, maxLength) {
  return typeof value === 'string' && value.length >= minLength && value.length <= maxLength;
}

function isSafeIdString(value) {
  return (
    isBoundedString(value, 1, MAX_REQUEST_ID_CHARS) &&
    !/[\u0000-\u001f\u007f]/.test(value)
  );
}

function hasNoControlChars(value) {
  return typeof value === 'string' && !/[\u0000-\u001f\u007f]/.test(value);
}

function toDisplayText(value, fallback = '', maxLength = 1200) {
  if (typeof value !== 'string') {
    return fallback;
  }
  const cleaned = value.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, ' ');
  return cleaned.length > maxLength ? `${cleaned.slice(0, maxLength - 3)}...` : cleaned;
}

function formatDisplayObject(value, maxLength = 1200) {
  if (typeof value === 'string') {
    return toDisplayText(value, '', maxLength);
  }
  if (value === null || value === undefined) {
    return '';
  }
  if (isPlainObject(value)) {
    try {
      return toDisplayText(JSON.stringify(value), '', maxLength);
    } catch {
      return '';
    }
  }
  return toDisplayText(String(value), '', maxLength);
}

function normalizePipeName(rawPipeName) {
  if (typeof rawPipeName !== 'string' || rawPipeName.length === 0) {
    return null;
  }

  const suffix = rawPipeName.startsWith(PIPE_PATH_PREFIX)
    ? rawPipeName.slice(PIPE_PATH_PREFIX.length)
    : rawPipeName;

  if (suffix.length === 0 || suffix.length > 200 || !/^[A-Za-z0-9._-]+$/.test(suffix)) {
    return null;
  }

  return `${PIPE_PATH_PREFIX}${suffix}`;
}

function isValidToken(token) {
  if (typeof token !== 'string') {
    return false;
  }

  const byteLength = Buffer.byteLength(token, 'utf8');
  if (byteLength < MIN_TOKEN_BYTES || byteLength > MAX_TOKEN_BYTES) {
    return false;
  }

  return !/[\u0000-\u001f\u007f]/.test(token);
}

function validateEndpoint(value) {
  if (!isPlainObject(value)) {
    return null;
  }

  const { pipeName, protocolVersion, token, runtimePid } = value;
  if (protocolVersion !== PROTOCOL_VERSION) {
    return null;
  }
  if (!Number.isSafeInteger(runtimePid) || runtimePid <= 0) {
    return null;
  }
  if (!isValidToken(token)) {
    return null;
  }

  const pipePath = normalizePipeName(pipeName);
  if (!pipePath) {
    return null;
  }

  return Object.freeze({
    pipePath,
    protocolVersion,
    token,
    runtimePid,
  });
}

function resolveEndpointPath() {
  if (process.platform !== 'win32') {
    return { ok: false, reason: REASON.platformUnsupported };
  }

  const localAppData = process.env.LOCALAPPDATA;
  if (
    typeof localAppData !== 'string' ||
    localAppData.length === 0 ||
    !path.isAbsolute(localAppData)
  ) {
    return { ok: false, reason: REASON.endpointUnavailable };
  }

  return {
    ok: true,
    path: path.join(localAppData, 'OpenComputerUse', 'runtime', 'endpoint.json'),
  };
}

function parseEndpointBuffer(buffer) {
  if (buffer.length >= 3 && buffer[0] === 0xef && buffer[1] === 0xbb && buffer[2] === 0xbf) {
    return { ok: false, reason: REASON.endpointInvalid };
  }

  let text;
  try {
    text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(buffer);
  } catch {
    return { ok: false, reason: REASON.endpointInvalid };
  }

  let value;
  try {
    value = JSON.parse(text);
  } catch {
    return { ok: false, reason: REASON.endpointInvalid };
  }

  const endpoint = validateEndpoint(value);
  if (!endpoint) {
    return { ok: false, reason: REASON.endpointInvalid };
  }

  return { ok: true, endpoint };
}

async function loadEndpoint() {
  const resolvedPath = resolveEndpointPath();
  if (!resolvedPath.ok) {
    return resolvedPath;
  }

  let handle = null;
  try {
    handle = await fs.open(resolvedPath.path, 'r');
    const stat = await handle.stat();
    if (!stat.isFile() || stat.size <= 0 || stat.size > MAX_ENDPOINT_BYTES) {
      return { ok: false, reason: REASON.endpointInvalid };
    }

    const buffer = Buffer.alloc(stat.size);
    let offset = 0;
    while (offset < stat.size) {
      const { bytesRead } = await handle.read(buffer, offset, stat.size - offset, offset);
      if (bytesRead === 0) {
        break;
      }
      offset += bytesRead;
    }

    if (offset !== stat.size) {
      return { ok: false, reason: REASON.endpointInvalid };
    }

    return parseEndpointBuffer(buffer);
  } catch (error) {
    if (error && (error.code === 'ENOENT' || error.code === 'ENOTDIR')) {
      return { ok: false, reason: REASON.endpointUnavailable };
    }
    return { ok: false, reason: REASON.endpointIoError };
  } finally {
    if (handle) {
      await handle.close().catch(() => {});
    }
  }
}

function createLineParser(onFrame, onError) {
  let pending = Buffer.alloc(0);
  let stopped = false;
  const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });

  function stop() {
    stopped = true;
    pending = Buffer.alloc(0);
  }

  function isWhitespaceByte(byte) {
    return byte === 0x20 || byte === 0x09 || byte === 0x0d;
  }

  return {
    push(chunk) {
      if (stopped || !Buffer.isBuffer(chunk) || chunk.length === 0) {
        return;
      }

      pending = pending.length === 0 ? chunk : Buffer.concat([pending, chunk]);

      while (!stopped) {
        const newlineIndex = pending.indexOf(0x0a);
        if (newlineIndex === -1) {
          if (pending.length > MAX_PIPE_FRAME_BYTES) {
            stop();
            onError();
          }
          return;
        }

        if (newlineIndex + 1 > MAX_PIPE_FRAME_BYTES) {
          stop();
          onError();
          return;
        }

        let frame = pending.subarray(0, newlineIndex);
        pending = pending.subarray(newlineIndex + 1);

        if (frame.length > 0 && frame[frame.length - 1] === 0x0d) {
          frame = frame.subarray(0, frame.length - 1);
        }

        if (frame.length === 0) {
          continue;
        }
        if (frame.every(isWhitespaceByte)) {
          continue;
        }
        if (frame.length >= 3 && frame[0] === 0xef && frame[1] === 0xbb && frame[2] === 0xbf) {
          stop();
          onError();
          return;
        }

        let text;
        try {
          text = decoder.decode(frame);
        } catch {
          stop();
          onError();
          return;
        }

        onFrame(text);
      }
    },
    stop,
  };
}

function validateHelloResult(result, role) {
  if (!isPlainObject(result)) {
    return false;
  }
  if (result.protocolVersion !== PROTOCOL_VERSION) {
    return false;
  }
  if (result.role !== role) {
    return false;
  }
  if (!Number.isSafeInteger(result.runtimePid) || result.runtimePid <= 0) {
    return false;
  }
  return true;
}

function allRolesConnected() {
  return ACTIVE_RUNTIME_ROLES.every((role) => roleStates[role].authenticated);
}

function clearRetryTimer() {
  if (retryTimer !== null) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
}

function failPendingRequests(attempt, errorCode) {
  if (!attempt || !attempt.pendingRequests) {
    return;
  }

  const pendingEntries = Array.from(attempt.pendingRequests.values());
  attempt.pendingRequests.clear();
  for (const pending of pendingEntries) {
    if (pending.timer !== null) {
      clearTimeout(pending.timer);
      pending.timer = null;
    }
    pending.resolve({ ok: false, error: errorCode });
  }
}

function disposeAttempt(attempt) {
  if (!attempt || attempt.closed) {
    return false;
  }

  attempt.closed = true;
  if (attempt.role === 'ui') {
    abortAllUiDialogs();
  }
  if (attempt.timer !== null) {
    clearTimeout(attempt.timer);
    attempt.timer = null;
  }
  if (attempt.parser) {
    attempt.parser.stop();
  }
  failPendingRequests(attempt, 'unavailable');
  if (attempt.socket) {
    attempt.socket.removeAllListeners();
    attempt.socket.on('error', () => {});
    attempt.socket.destroy();
  }

  return true;
}

function validateCreateOfferResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }

  const { connectionId, answerSdp, expiresAt } = value;
  if (
    typeof connectionId !== 'string' ||
    connectionId.length === 0 ||
    connectionId.length > MAX_CONNECTION_ID_CHARS ||
    /[\u0000-\u001f\u007f]/.test(connectionId)
  ) {
    return null;
  }
  if (
    typeof answerSdp !== 'string' ||
    answerSdp.length === 0 ||
    Buffer.byteLength(answerSdp, 'utf8') > MAX_PIPE_FRAME_BYTES ||
    !answerSdp.includes('v=0')
  ) {
    return null;
  }
  if (
    typeof expiresAt !== 'string' ||
    expiresAt.length === 0 ||
    expiresAt.length > MAX_EXPIRES_AT_CHARS ||
    /[\u0000-\u001f\u007f]/.test(expiresAt)
  ) {
    return null;
  }

  return {
    answerSdp,
    connectionId,
    expiresAt,
  };
}

function validateWebrtcCloseResult(value) {
  return isPlainObject(value) ? {} : null;
}

function validateLatencySecondsMs(value) {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= 600000;
}

function validateLatencyStatsResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (!Number.isSafeInteger(value.count) || value.count < 0) {
    return null;
  }
  const fields = ['minMs', 'avgMs', 'p50Ms', 'p90Ms', 'p95Ms', 'p99Ms', 'maxMs'];
  for (const field of fields) {
    if (!validateLatencySecondsMs(value[field])) {
      return null;
    }
  }
  return {
    count: value.count,
    minMs: value.minMs,
    avgMs: value.avgMs,
    p50Ms: value.p50Ms,
    p90Ms: value.p90Ms,
    p95Ms: value.p95Ms,
    p99Ms: value.p99Ms,
    maxMs: value.maxMs,
    approximate: value.approximate === true,
  };
}

function validateRuntimeMetricsResult(value) {
  if (!isPlainObject(value) || value.clock !== 'qpc') {
    return null;
  }
  if (!isPlainObject(value.media) || !isPlainObject(value.actions)) {
    return null;
  }
  const media = value.media;
  if (
    !Number.isSafeInteger(media.framesReceived) ||
    media.framesReceived < 0 ||
    !Number.isSafeInteger(media.framesSuppressed) ||
    media.framesSuppressed < 0
  ) {
    return null;
  }
  const result = {
    clock: 'qpc',
    media: {
      framesReceived: media.framesReceived,
      framesSuppressed: media.framesSuppressed,
      captureToEncode: validateLatencyStatsResult(media.captureToEncode),
      encodeToGoReceive: validateLatencyStatsResult(media.encodeToGoReceive),
      captureToGoReceive: validateLatencyStatsResult(media.captureToGoReceive),
    },
    actions: {
      parseToDispatch: validateLatencyStatsResult(value.actions.parseToDispatch),
    },
  };
  if (
    !result.media.captureToEncode ||
    !result.media.encodeToGoReceive ||
    !result.media.captureToGoReceive ||
    !result.actions.parseToDispatch
  ) {
    return null;
  }
  return result;
}

function validateRuntimeStateResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (!Number.isSafeInteger(value.runtimePid) || value.runtimePid <= 0) {
    return null;
  }
  if (value.protocolVersion !== PROTOCOL_VERSION) {
    return null;
  }
  if (!isBoundedString(value.version, 0, 128)) {
    return null;
  }
  if (!isBoundedString(value.profile, 0, 128)) {
    return null;
  }
  let activeConnectionId = null;
  if (value.activeConnectionId !== null && value.activeConnectionId !== undefined) {
    if (
      !isBoundedString(value.activeConnectionId, 1, MAX_CONNECTION_ID_CHARS) ||
      !hasNoControlChars(value.activeConnectionId)
    ) {
      return null;
    }
    activeConnectionId = value.activeConnectionId;
  }

  let session = null;
  if (value.session !== null && value.session !== undefined) {
    if (!isPlainObject(value.session)) {
      return null;
    }
    const s = value.session;
    if (
      !isSafeIdString(s.sessionId) ||
      !Number.isSafeInteger(s.epoch) ||
      s.epoch <= 0 ||
      !Number.isSafeInteger(s.sessionRevision) ||
      s.sessionRevision < 0 ||
      !isBoundedString(s.phase, 1, 64) ||
      !isBoundedString(s.media, 1, 64) ||
      !isBoundedString(s.execution, 1, 64)
    ) {
      return null;
    }
    session = {
      sessionId: s.sessionId,
      epoch: s.epoch,
      sessionRevision: s.sessionRevision,
      phase: s.phase,
      media: s.media,
      execution: s.execution,
    };
    if (s.metrics !== undefined && s.metrics !== null) {
      const metrics = validateRuntimeMetricsResult(s.metrics);
      if (!metrics) {
        return null;
      }
      session.metrics = metrics;
    }
  }

  return {
    runtimePid: value.runtimePid,
    version: value.version,
    protocolVersion: value.protocolVersion,
    profile: value.profile,
    activeConnectionId,
    session,
  };
}

function validateUiDecisionResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (value.accepted !== true) {
    return null;
  }
  if (!isSafeIdString(value.requestId)) {
    return null;
  }
  if (typeof value.outcome !== 'string' || !UI_DECISIONS.has(value.outcome)) {
    return null;
  }
  return {
    requestId: value.requestId,
    accepted: true,
    outcome: value.outcome,
  };
}

function isUiAttemptCurrent(attempt) {
  return (
    !shuttingDown &&
    attempt !== null &&
    !attempt.closed &&
    attempt.phase === 'connected' &&
    roleStates.ui.authenticated &&
    roleStates.ui.attempt === attempt
  );
}

function enqueueUiPrompt(task) {
  const run = () =>
    Promise.resolve()
      .then(task)
      .catch(() => {
        // UI prompt failures are tolerated; no approval is fabricated.
      });
  uiPromptChain = uiPromptChain.then(run, run);
  return uiPromptChain;
}

function rememberUiRequestId(requestId) {
  if (seenUiRequestIds.has(requestId)) {
    return false;
  }
  seenUiRequestIds.add(requestId);
  if (seenUiRequestIds.size > MAX_UI_REQUEST_MEMORY) {
    const oldest = seenUiRequestIds.values().next().value;
    if (oldest !== undefined) {
      seenUiRequestIds.delete(oldest);
    }
  }
  return true;
}

function isExpiredTimestamp(value) {
  if (typeof value !== 'string' || value.length === 0) {
    return false;
  }
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && parsed <= Date.now();
}

async function showNativeModalDialog(options, signal = null) {
  if (shuttingDown) {
    return null;
  }
  const parent = mainWindow && !mainWindow.isDestroyed() ? mainWindow : null;
  if (!parent) {
    return null;
  }
  try {
    const dialogOptions = signal ? { ...options, signal } : options;
    return await dialog.showMessageBox(parent, dialogOptions);
  } catch {
    return null;
  }
}

async function sendUiDecision(attempt, requestId, decision) {
  if (!isUiAttemptCurrent(attempt) || !UI_DECISIONS.has(decision)) {
    return { ok: false, error: 'unavailable' };
  }
  if (isUiRequestClosed(closedUiRequestIds, requestId)) {
    return { ok: false, error: 'closed' };
  }
  return sendPipeRequest(attempt, {
    allowedMethods: UI_REQUEST_METHODS,
    method: 'ui.decision',
    params: { requestId, decision },
    validate: validateUiDecisionResult,
    timeoutMs: UI_DECISION_TIMEOUT_MS,
  });
}

function handleUiCaptureConsent(attempt, params) {
  if (!isPlainObject(params)) {
    return;
  }
  const requestId = isSafeIdString(params.requestId) ? params.requestId : null;
  if (!requestId) {
    return;
  }
  if (isUiRequestClosed(closedUiRequestIds, requestId)) {
    return;
  }
  if (!rememberUiRequestId(requestId)) {
    return;
  }

  const sessionId = isSafeIdString(params.sessionId) ? params.sessionId : null;
  const epochValid = Number.isSafeInteger(params.epoch) && params.epoch > 0;
  const scopeValid = isPlainObject(params.scope) && params.scope.kind === 'primaryMonitor';
  if (!sessionId || !epochValid || !scopeValid) {
    enqueueUiPrompt(async () => {
      if (!isUiAttemptCurrent(attempt) || isUiRequestClosed(closedUiRequestIds, requestId)) {
        return;
      }
      await sendUiDecision(attempt, requestId, 'deny');
    });
    return;
  }

  captureGrantApproved = false;
  captureGrantSessionId = '';
  captureGrantEpoch = 0;

  const messageText = toDisplayText(
    params.message,
    '将采集主显示器，并在屏幕上显示采集指示；可随时停止采集。',
    1200,
  );

  // Pre-create the hidden, content-protected status card before capture
  // authorization/start so a later show during active capture never lazily
  // paints a new window into WGC frames.
  prepareStatusCardBeforeCapture();

  const safetyGuardsOff = DAILY_ENABLED && !effectiveDailySafetyGuards();

  enqueueUiPrompt(async () => {
    if (!isUiAttemptCurrent(attempt) || isUiRequestClosed(closedUiRequestIds, requestId)) {
      return;
    }
    if (safetyGuardsOff) {
      // All safety guards disabled: auto-allow capture without a native dialog.
      // Keep preparing/showing the visible capture indicator best-effort, but a
      // missing indicator must not block capture when guards are explicitly off.
      prepareStatusCardBeforeCapture();
      try {
        await ensureCaptureIndicatorVisible();
      } catch {
        // Best-effort only while safety guards are disabled.
      }
      if (!isUiAttemptCurrent(attempt) || isUiRequestClosed(closedUiRequestIds, requestId)) {
        destroyIndicatorWindow();
        return;
      }
      const sent = await sendUiDecision(attempt, requestId, 'allow');
      if (sent && sent.ok && !isUiRequestClosed(closedUiRequestIds, requestId)) {
        captureGrantApproved = true;
        captureGrantSessionId = sessionId;
        captureGrantEpoch = params.epoch;
      } else {
        destroyIndicatorWindow();
      }
      return;
    }
    const controller = uiDialogs.register(requestId);
    if (!controller) {
      return;
    }
    try {
      const response = await showNativeModalDialog(
        {
          type: 'question',
          title: '采集授权',
          message: '允许采集主显示器？',
          detail: [
            messageText,
            '',
            `会话：${sessionId}`,
            '范围：primaryMonitor',
            '批准后主进程会显示“正在采集主显示器”的可见指示；可停止媒体或结束会话。',
          ].join('\n'),
          buttons: ['允许采集', '拒绝'],
          defaultId: 1,
          cancelId: 1,
          noLink: true,
        },
        controller.signal,
      );
      if (
        !isUiAttemptCurrent(attempt) ||
        isUiRequestClosed(closedUiRequestIds, requestId) ||
        controller.signal.aborted
      ) {
        return;
      }
      let decision = response && response.response === 0 ? 'allow' : 'deny';
      if (decision === 'allow') {
        prepareStatusCardBeforeCapture();
        const shown = await ensureCaptureIndicatorVisible();
        if (
          !isUiAttemptCurrent(attempt) ||
          isUiRequestClosed(closedUiRequestIds, requestId) ||
          controller.signal.aborted
        ) {
          destroyIndicatorWindow();
          return;
        }
        if (!shown) {
          decision = 'deny';
          destroyIndicatorWindow();
        }
      }
      if (decision !== 'allow') {
        destroyIndicatorWindow();
        if (isUiRequestClosed(closedUiRequestIds, requestId)) {
          return;
        }
        await sendUiDecision(attempt, requestId, decision);
        return;
      }
      if (isUiRequestClosed(closedUiRequestIds, requestId)) {
        destroyIndicatorWindow();
        return;
      }
      const sent = await sendUiDecision(attempt, requestId, decision);
      if (sent && sent.ok && !isUiRequestClosed(closedUiRequestIds, requestId)) {
        captureGrantApproved = true;
        captureGrantSessionId = sessionId;
        captureGrantEpoch = params.epoch;
      } else {
        destroyIndicatorWindow();
      }
    } finally {
      uiDialogs.delete(requestId);
    }
  });
}

function handleUiConfirm(attempt, params) {
  if (!isPlainObject(params)) {
    return;
  }
  const requestId = isSafeIdString(params.requestId) ? params.requestId : null;
  if (!requestId) {
    return;
  }
  if (isUiRequestClosed(closedUiRequestIds, requestId)) {
    return;
  }
  if (!rememberUiRequestId(requestId)) {
    return;
  }

  const consentIdValid = isSafeIdString(params.consentId);
  const actionId = isSafeIdString(params.actionId) ? params.actionId : null;
  const summaryText = toDisplayText(params.summary, '受保护目标动作等待确认', 1000);
  const targetText = formatDisplayObject(params.target, 1000);
  const impactText = formatDisplayObject(params.impactPreview, 1000);
  const expiresAt =
    isBoundedString(params.expiresAt, 1, MAX_EXPIRES_AT_CHARS) && hasNoControlChars(params.expiresAt)
      ? params.expiresAt
      : '';

  if (!consentIdValid || !actionId) {
    enqueueUiPrompt(async () => {
      if (!isUiAttemptCurrent(attempt) || isUiRequestClosed(closedUiRequestIds, requestId)) {
        return;
      }
      await sendUiDecision(attempt, requestId, 'deny');
    });
    return;
  }

  const safetyGuardsOff = DAILY_ENABLED && !effectiveDailySafetyGuards();
  if (!safetyGuardsOff && isExpiredTimestamp(expiresAt)) {
    enqueueUiPrompt(async () => {
      if (!isUiAttemptCurrent(attempt) || isUiRequestClosed(closedUiRequestIds, requestId)) {
        return;
      }
      await sendUiDecision(attempt, requestId, 'cancel');
    });
    return;
  }

  enqueueUiPrompt(async () => {
    if (!isUiAttemptCurrent(attempt) || isUiRequestClosed(closedUiRequestIds, requestId)) {
      return;
    }
    if (safetyGuardsOff) {
      // All safety guards disabled: skip native protected-target confirmation.
      await sendUiDecision(attempt, requestId, 'allow');
      return;
    }
    const controller = uiDialogs.register(requestId);
    if (!controller) {
      return;
    }
    try {
      const response = await showNativeModalDialog(
        {
          type: 'warning',
          title: '受保护目标确认',
          message: '允许一次该动作？',
          detail: [
            `动作：${actionId}`,
            `摘要：${summaryText}`,
            `目标：${targetText || '（未提供）'}`,
            `影响预览：${impactText || '（未提供）'}`,
            `过期时间：${expiresAt || '（未提供）'}`,
            '',
            '仅可允许一次；目标、焦点或几何变化会导致确认失效。renderer 无法批准或拒绝此请求。',
          ].join('\n'),
          buttons: ['允许一次', '拒绝'],
          defaultId: 1,
          cancelId: 1,
          noLink: true,
        },
        controller.signal,
      );
      if (
        !isUiAttemptCurrent(attempt) ||
        isUiRequestClosed(closedUiRequestIds, requestId) ||
        controller.signal.aborted
      ) {
        return;
      }
      let decision = response && response.response === 0 ? 'allow' : 'deny';
      if (decision === 'allow' && isExpiredTimestamp(expiresAt)) {
        decision = 'cancel';
      }
      await sendUiDecision(attempt, requestId, decision);
    } finally {
      uiDialogs.delete(requestId);
    }
  });
}

function handleUiRequestClosed(attempt, params) {
  if (!isUiAttemptCurrent(attempt)) {
    return;
  }
  const closed = validateUiRequestClosedParams(params);
  if (!closed) {
    return;
  }
  closedUiRequestIds.add(closed.requestId);
  uiDialogs.abort(closed.requestId);
}

function handleUiNotification(attempt, method, params) {
  if (method === 'ui.captureConsent') {
    handleUiCaptureConsent(attempt, params);
  } else if (method === 'ui.confirm') {
    handleUiConfirm(attempt, params);
  } else if (method === 'ui.requestClosed') {
    handleUiRequestClosed(attempt, params);
  } else if (method === 'ui.overlayStatus') {
    applyLlmOverlayStatus(params);
  } else if (method === 'ui.overlayThinkingSummary') {
    applyUiThinkingSummaryNotification(params);
  } else if (method === 'ui.overlayMessage') {
    applyLlmOverlayMessage(params);
  } else if (method === 'ui.agentCursor') {
    applyAgentCursor(params);
  } else if (method === 'ui.overlayAnnotation') {
    applyOverlayAnnotation(params);
  } else if (method === 'ui.chrome') {
    applyUiChrome(params);
  }
}

function sanitizeIceNotification(params) {
  if (!isPlainObject(params)) {
    return null;
  }
  const connectionId = params.connectionId;
  if (
    typeof connectionId !== 'string' ||
    connectionId.length === 0 ||
    connectionId.length > MAX_CONNECTION_ID_CHARS ||
    /[\u0000-\u001f\u007f]/.test(connectionId)
  ) {
    return null;
  }
  const candidate = params.candidate;
  if (!isPlainObject(candidate)) {
    return null;
  }
  if (typeof candidate.candidate !== 'string' || candidate.candidate.length > 4096) {
    return null;
  }
  const candidateText = candidate.candidate;
  if (/[\u0000-\u001f\u007f]/.test(candidateText)) {
    return null;
  }

  let sdpMid = null;
  if (candidate.sdpMid !== null && candidate.sdpMid !== undefined) {
    if (typeof candidate.sdpMid !== 'string' || candidate.sdpMid.length > 256) {
      return null;
    }
    sdpMid = candidate.sdpMid;
  }

  let sdpMLineIndex = null;
  if (candidate.sdpMLineIndex !== null && candidate.sdpMLineIndex !== undefined) {
    if (!Number.isSafeInteger(candidate.sdpMLineIndex) || candidate.sdpMLineIndex < 0) {
      return null;
    }
    sdpMLineIndex = candidate.sdpMLineIndex;
  }

  let usernameFragment = null;
  if (candidate.usernameFragment !== null && candidate.usernameFragment !== undefined) {
    if (typeof candidate.usernameFragment !== 'string' || candidate.usernameFragment.length > 256) {
      return null;
    }
    usernameFragment = candidate.usernameFragment;
  }

  const sanitizedCandidate = {
    candidate: candidateText,
    sdpMid,
    sdpMLineIndex,
  };
  if (usernameFragment !== null) {
    sanitizedCandidate.usernameFragment = usernameFragment;
  }

  return {
    connectionId,
    candidate: sanitizedCandidate,
  };
}

function handleControllerNotification(method, params) {
  if (method === 'webrtc.ice') {
    const sanitized = sanitizeIceNotification(params);
    if (sanitized && mainWindow && !mainWindow.isDestroyed()) {
      try {
        mainWindow.webContents.send(WEBRTC_ICE_CHANNEL, sanitized);
      } catch {
        // Renderer may be gone.
      }
    }
  }
}

function handlePostHelloFrame(attempt, text, abort, role) {
  if (attempt.closed || !attempt.pendingRequests) {
    return;
  }

  let message;
  try {
    message = JSON.parse(text);
  } catch {
    abort(REASON.protocolError);
    return;
  }

  if (!isPlainObject(message) || message.jsonrpc !== '2.0') {
    abort(REASON.protocolError);
    return;
  }

  if (!Object.prototype.hasOwnProperty.call(message, 'id')) {
    if (typeof message.method === 'string') {
      if (role === 'controller') {
        handleControllerNotification(message.method, message.params);
      } else if (role === 'ui') {
        handleUiNotification(attempt, message.method, message.params);
      }
    }
    return;
  }

  if (!Number.isSafeInteger(message.id)) {
    return;
  }

  const pending = attempt.pendingRequests.get(message.id);
  if (!pending) {
    return;
  }

  if (Object.prototype.hasOwnProperty.call(message, 'error')) {
    pending.resolve({ ok: false, error: 'rpc_error' });
    return;
  }

  let result = null;
  try {
    result = typeof pending.validate === 'function' ? pending.validate(message.result) : null;
  } catch {
    result = null;
  }
  if (result === null || result === undefined) {
    pending.resolve({ ok: false, error: 'invalid_result' });
    return;
  }

  pending.resolve({ ok: true, value: result });
}

function queueAttemptWrite(attempt, frame) {
  const writePromise = attempt.writeQueue.then(
    () =>
      new Promise((resolve, reject) => {
        if (attempt.closed || !attempt.socket || attempt.socket.destroyed) {
          reject(new Error('pipe closed'));
          return;
        }
        try {
          attempt.socket.write(frame, 'utf8', (error) => {
            if (error) {
              reject(error);
            } else {
              resolve();
            }
          });
        } catch (error) {
          reject(error);
        }
      }),
  );
  attempt.writeQueue = writePromise.catch(() => {});
  return writePromise;
}

function getAuthenticatedControllerAttempt() {
  if (UI_ONLY_RUNTIME) {
    return null;
  }
  const state = roleStates.controller;
  if (
    !state.authenticated ||
    !state.attempt ||
    state.attempt.phase !== 'connected' ||
    state.attempt.closed
  ) {
    return null;
  }
  return state.attempt;
}

function validateOfferSdp(offerSdp) {
  if (typeof offerSdp !== 'string' || offerSdp.length === 0) {
    return false;
  }
  if (Buffer.byteLength(offerSdp, 'utf8') > MAX_OFFER_SDP_BYTES) {
    return false;
  }
  if (!offerSdp.includes('v=0')) {
    return false;
  }
  return true;
}

function sendPipeRequest(attempt, options) {
  const { allowedMethods, method, params, validate, timeoutMs } = options;
  if (!(allowedMethods instanceof Set) || !allowedMethods.has(method)) {
    return Promise.resolve({ ok: false, error: 'method_not_allowed' });
  }
  if (
    !attempt ||
    attempt.closed ||
    attempt.phase !== 'connected' ||
    !attempt.pendingRequests
  ) {
    return Promise.resolve({ ok: false, error: 'unavailable' });
  }

  const id = attempt.nextRequestId;
  if (!Number.isSafeInteger(id) || id >= Number.MAX_SAFE_INTEGER) {
    return Promise.resolve({ ok: false, error: 'rejected' });
  }
  attempt.nextRequestId = id + 1;

  let frame;
  try {
    frame = JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n';
  } catch {
    return Promise.resolve({ ok: false, error: 'rejected' });
  }

  if (Buffer.byteLength(frame, 'utf8') > MAX_PIPE_FRAME_BYTES) {
    return Promise.resolve({ ok: false, error: 'rejected' });
  }

  return new Promise((resolve) => {
    let settled = false;
    const finish = (result) => {
      if (settled) {
        return;
      }
      settled = true;
      const pending = attempt.pendingRequests.get(id);
      if (pending) {
        if (pending.timer !== null) {
          clearTimeout(pending.timer);
          pending.timer = null;
        }
        attempt.pendingRequests.delete(id);
      }
      resolve(result);
    };

    const timer = setTimeout(
      () => {
        finish({ ok: false, error: 'timeout' });
      },
      Number.isSafeInteger(timeoutMs) && timeoutMs > 0 ? timeoutMs : SIGNALING_REQUEST_TIMEOUT_MS,
    );
    attempt.pendingRequests.set(id, { timer, resolve: finish, validate });
    queueAttemptWrite(attempt, frame).catch(() => {
      finish({ ok: false, error: 'send_failed' });
    });
  });
}

async function sendCreateOfferRequest(attempt, offerSdp) {
  const response = await sendPipeRequest(attempt, {
    allowedMethods: CONTROLLER_REQUEST_METHODS,
    method: 'webrtc.createOffer',
    params: { offerSdp },
    validate: validateCreateOfferResult,
    timeoutMs: SIGNALING_REQUEST_TIMEOUT_MS,
  });
  if (response.ok) {
    return { ok: true, ...response.value };
  }
  if (response.error === 'timeout') {
    return { ok: false, error: SIGNALING_ERROR.timeout };
  }
  if (response.error === 'unavailable') {
    return { ok: false, error: SIGNALING_ERROR.unavailable };
  }
  return { ok: false, error: SIGNALING_ERROR.rejected };
}

function scheduleRetryIfNeeded() {
  if (shuttingDown) {
    return;
  }

  if (allRolesConnected()) {
    clearRetryTimer();
    return;
  }

  const retryable = ACTIVE_RUNTIME_ROLES.some((role) => {
    const state = roleStates[role];
    return (
      !state.authenticated &&
      state.attempt === null &&
      state.retryCount < MAX_RETRY_ATTEMPTS
    );
  });

  if (!retryable) {
    connectionReason = REASON.retryExhausted;
    clearRetryTimer();
    return;
  }

  if (retryTimer !== null) {
    return;
  }

  retryTimer = setTimeout(() => {
    retryTimer = null;
    void runConnectionPass();
  }, RETRY_INTERVAL_MS);
}

function handleRoleFailure(role, reason) {
  if (shuttingDown) {
    return;
  }

  const state = roleStates[role];
  if (state.attempt === null) {
    state.authenticated = false;
  }
  if (role === 'ui') {
    resetLlmStatusOverlayState();
    resetLlmMessageOverlayState();
    thinkingSummarySyncPending = false;
    if (thinkingSummaryRuntimeSynced) {
      thinkingSummaryRuntimeSynced = false;
      notifyThinkingSummaryChanged();
    }
    safetyGuardsRuntimeSynced = false;
  }
  connectionReason = reason;
  notifyStatusChanged();
  scheduleRetryIfNeeded();
}

function handleRoleConnected(role) {
  if (shuttingDown) {
    return;
  }

  const state = roleStates[role];
  if (!state.authenticated) {
    return;
  }

  if (allRolesConnected()) {
    connectionReason = REASON.connected;
    clearRetryTimer();
  }
  if (role === 'ui') {
    // The UI pipe is authenticated and connected: resynchronize any
    // protection degradation that happened (or was retained) before connect.
    sendUiOverlayProtection(overlayProtectionTracker.snapshot());
    // Reconnect resynchronizes the in-memory thinking-summary policy.
    requestThinkingSummarySync();
    // Reconnect best-effort resynchronizes the safety-guards switch.
    void syncSafetyGuardsToRuntime().catch(() => {
      safetyGuardsRuntimeSynced = false;
    });
  }
  notifyStatusChanged();
}

function startRoleConnection(role, endpoint) {
  if (shuttingDown) {
    return;
  }

  const state = roleStates[role];
  if (state.attempt || state.authenticated) {
    return;
  }

  const attempt = {
    role,
    socket: null,
    parser: null,
    timer: null,
    phase: 'connecting',
    closed: false,
    nextRequestId: 2,
    pendingRequests: new Map(),
    writeQueue: Promise.resolve(),
  };
  state.attempt = attempt;

  let socket;
  try {
    socket = net.createConnection({ path: endpoint.pipePath });
  } catch {
    state.attempt = null;
    state.authenticated = false;
    handleRoleFailure(role, REASON.connectFailed);
    return;
  }
  attempt.socket = socket;

  const abort = (reason) => {
    if (!disposeAttempt(attempt)) {
      return;
    }
    if (state.attempt === attempt) {
      state.attempt = null;
    }
    state.authenticated = false;
    handleRoleFailure(role, reason);
  };

  const handleFrame = (text) => {
    if (attempt.closed) {
      return;
    }
    if (attempt.phase === 'connected') {
      handlePostHelloFrame(attempt, text, abort, role);
      return;
    }
    if (shuttingDown) {
      abort(REASON.shuttingDown);
      return;
    }

    let message;
    try {
      message = JSON.parse(text);
    } catch {
      abort(REASON.protocolError);
      return;
    }

    if (
      !isPlainObject(message) ||
      message.jsonrpc !== '2.0' ||
      message.id !== HELLO_REQUEST_ID
    ) {
      abort(REASON.protocolError);
      return;
    }

    if (Object.prototype.hasOwnProperty.call(message, 'error')) {
      abort(REASON.handshakeRejected);
      return;
    }

    if (!validateHelloResult(message.result, role)) {
      abort(REASON.protocolError);
      return;
    }

    attempt.phase = 'connected';
    if (attempt.timer !== null) {
      clearTimeout(attempt.timer);
      attempt.timer = null;
    }
    state.authenticated = true;
    state.retryCount = 0;
    handleRoleConnected(role);
  };

  attempt.timer = setTimeout(() => {
    abort(REASON.handshakeTimeout);
  }, CONNECT_HANDSHAKE_TIMEOUT_MS);

  socket.on('connect', () => {
    if (attempt.closed) {
      return;
    }
    if (shuttingDown) {
      abort(REASON.shuttingDown);
      return;
    }

    attempt.phase = 'hello';
    attempt.parser = createLineParser(handleFrame, () => {
      abort(REASON.protocolError);
    });

    let helloFrame;
    try {
      helloFrame =
        JSON.stringify({
          jsonrpc: '2.0',
          id: HELLO_REQUEST_ID,
          method: 'hello',
          params: {
            token: endpoint.token,
            role,
            clientName: CLIENT_NAME,
            protocolVersion: PROTOCOL_VERSION,
          },
        }) + '\n';
    } catch {
      abort(REASON.protocolError);
      return;
    }

    if (Buffer.byteLength(helloFrame, 'utf8') > MAX_PIPE_FRAME_BYTES) {
      abort(REASON.protocolError);
      return;
    }

    try {
      socket.write(helloFrame, 'utf8', (error) => {
        if (error) {
          abort(REASON.handshakeFailed);
        }
      });
    } catch {
      abort(REASON.handshakeFailed);
    }
  });

  socket.on('data', (chunk) => {
    if (attempt.closed) {
      return;
    }
    if (attempt.phase === 'connecting') {
      abort(REASON.protocolError);
      return;
    }
    if (attempt.parser) {
      attempt.parser.push(chunk);
    }
  });

  socket.on('error', () => {
    if (attempt.closed) {
      return;
    }
    if (attempt.phase === 'connected') {
      abort(REASON.connectionLost);
    } else if (attempt.phase === 'connecting') {
      abort(REASON.connectFailed);
    } else {
      abort(REASON.handshakeFailed);
    }
  });

  const handleClosed = () => {
    if (attempt.closed) {
      return;
    }
    if (attempt.phase === 'connected') {
      abort(REASON.connectionLost);
    } else if (attempt.phase === 'connecting') {
      abort(REASON.connectFailed);
    } else {
      abort(REASON.handshakeFailed);
    }
  };

  socket.on('close', handleClosed);
  socket.on('end', handleClosed);
}

async function runConnectionPass() {
  if (shuttingDown || passInProgress) {
    return;
  }

  const pendingRoles = ACTIVE_RUNTIME_ROLES.filter((role) => {
    const state = roleStates[role];
    return (
      !state.authenticated &&
      state.attempt === null &&
      state.retryCount < MAX_RETRY_ATTEMPTS
    );
  });

  if (pendingRoles.length === 0) {
    if (!allRolesConnected()) {
      connectionReason = REASON.retryExhausted;
    }
    return;
  }

  passInProgress = true;
  const epoch = ++passEpoch;

  try {
    const endpointResult = await loadEndpoint();
    if (shuttingDown || epoch !== passEpoch) {
      return;
    }

    if (!endpointResult.ok) {
      for (const role of pendingRoles) {
        const state = roleStates[role];
        if (!state.authenticated && state.attempt === null) {
          state.retryCount += 1;
        }
      }
      connectionReason = endpointResult.reason;
      notifyStatusChanged();
      scheduleRetryIfNeeded();
      return;
    }

    connectionReason = REASON.connecting;
    notifyStatusChanged();
    for (const role of pendingRoles) {
      const state = roleStates[role];
      if (state.authenticated || state.attempt) {
        continue;
      }
      if (state.retryCount >= MAX_RETRY_ATTEMPTS) {
        continue;
      }
      state.retryCount += 1;
      startRoleConnection(role, endpointResult.endpoint);
    }
  } finally {
    passInProgress = false;
  }
}

function startRuntimeBridge() {
  if (bridgeStarted && !shuttingDown) {
    return;
  }
  bridgeStarted = true;
  shuttingDown = false;
  passInProgress = false;
  void runConnectionPass();
}

function stopRuntimeBridge() {
  if (shuttingDown) {
    return;
  }

  shuttingDown = true;
  passEpoch += 1;
  clearRetryTimer();

  for (const role of RUNTIME_ROLES) {
    const state = roleStates[role];
    const attempt = state.attempt;
    state.attempt = null;
    state.authenticated = false;
    if (attempt) {
      disposeAttempt(attempt);
    }
  }
  abortAllUiDialogs();

  connectionReason = REASON.shuttingDown;
  destroyIndicatorWindow();
  destroyStatusCardWindow();
  destroyLlmStatusOverlayWindow();
  resetLlmStatusOverlayState();
  destroyLlmMessageReplyWindow();
  destroyLlmMessageOverlayWindow();
  resetLlmMessageOverlayState();
  destroyAgentOverlayWindow();
  destroyStopPillWindow();
  notifyStatusChanged();
}

function buildStatusSnapshot(runtimeStateValue = null) {
  const connected = allRolesConnected();
  const connection = connected ? 'connected' : 'unavailable';
  const reason = connected ? REASON.connected : connectionReason;
  const detail = REASON_DETAIL[reason] ?? REASON_DETAIL[REASON.endpointUnavailable];

  return {
    runtime: connection,
    connection,
    reason,
    media: reportedMediaState,
    bridge: connected ? 'signaling_ready' : 'not_implemented',
    detail,
    runtimeState: runtimeStateValue,
  };
}

function notifyStatusChanged() {
  publishStatusCardSnapshot();
  if (!mainWindow || mainWindow.isDestroyed()) {
    return;
  }
  try {
    mainWindow.webContents.send(STATUS_CHANGED_CHANNEL, buildStatusSnapshot());
  } catch {
    // Renderer may be loading or gone.
  }
}

function destroyIndicatorWindow() {
  if (!indicatorWindow) {
    return;
  }
  const win = indicatorWindow;
  indicatorWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function createCaptureIndicatorWindow() {
  if (indicatorWindow && !indicatorWindow.isDestroyed()) {
    return indicatorWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }

  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.workArea) {
      bounds = primary.workArea;
    }
  } catch {
    // Fall back to default bounds.
  }
  const width = 260;
  const height = 52;
  const x = Math.max(bounds.x, bounds.x + bounds.width - width - 16);
  const y = Math.max(bounds.y, bounds.y + bounds.height - height - 16);

  const win = new BrowserWindow({
    width,
    height,
    x,
    y,
    frame: false,
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: false,
    show: false,
    hasShadow: false,
    backgroundColor: '#1f2937',
    title: '正在采集主显示器',
    webPreferences: {
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });

  indicatorWindow = win;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
    win.setIgnoreMouseEvents(true);
  } catch {
    // Best-effort window flags.
  }
  // Keep the always-on-top indicator out of WGC/desktop capture frames.
  // Fail closed: destroy it and refuse to show it when protection fails.
  if (!protectOwnOverlay(win, 'indicator').ok) {
    if (indicatorWindow === win) {
      indicatorWindow = null;
    }
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  win.on('closed', () => {
    if (indicatorWindow === win) {
      indicatorWindow = null;
    }
  });
  win.loadFile(INDICATOR_ENTRY).catch(() => {
    if (indicatorWindow === win) {
      destroyIndicatorWindow();
    }
  });
  return win;
}

// Creates, loads and shows the content-protected capture indicator, resolving
// only after the window has been presented so WGC starts with it already
// excluded from the capture session.
function ensureCaptureIndicatorVisible(timeoutMs = 2000) {
  return new Promise((resolve) => {
    if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
      resolve(false);
      return;
    }
    prepareStatusCardBeforeCapture();
    const win = createCaptureIndicatorWindow();
    if (!win) {
      resolve(false);
      return;
    }
    let settled = false;
    let timer = null;
    const finish = (ok) => {
      if (settled) {
        return;
      }
      settled = true;
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      resolve(ok);
    };
    const show = () => {
      if (!indicatorWindow || indicatorWindow !== win || win.isDestroyed()) {
        finish(false);
        return;
      }
      try {
        win.showInactive();
      } catch {
        finish(false);
        return;
      }
      if (timer) {
        clearTimeout(timer);
      }
      // Let the compositor apply display affinity before helper capture starts.
      timer = setTimeout(() => finish(true), 80);
    };
    timer = setTimeout(() => finish(false), timeoutMs);
    if (win.webContents.isLoading()) {
      win.webContents.once('did-finish-load', show);
      win.webContents.once('did-fail-load', () => finish(false));
    } else {
      show();
    }
  });
}

function updateCaptureIndicator(visible) {
  if (!visible) {
    destroyIndicatorWindow();
    return;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    destroyIndicatorWindow();
    return;
  }
  const win = createCaptureIndicatorWindow();
  if (!win) {
    return;
  }
  const showIndicator = () => {
    if (!indicatorWindow || indicatorWindow !== win || win.isDestroyed()) {
      return;
    }
    try {
      win.showInactive();
    } catch {
      // Ignore show failures.
    }
  };

  if (win.webContents.isLoading()) {
    win.webContents.once('did-finish-load', showIndicator);
  } else {
    showIndicator();
  }
}

function destroyStatusCardWindow() {
  if (statusCardCoalescer) {
    statusCardCoalescer.reset();
  }
  statusCardVisible = false;
  statusCardContentProtected = false;
  statusCardPreparedBeforeCapture = false;
  if (!statusCardContentProtectionFailed) {
    statusCardExclusionStatus = 'unavailable';
  }
  if (!statusCardWindow) {
    return;
  }
  const win = statusCardWindow;
  statusCardWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function isCaptureActive() {
  return (
    captureGrantApproved ||
    reportedMediaState === 'starting' ||
    reportedMediaState === 'streaming' ||
    indicatorWindow !== null
  );
}

// Main-side pre-capture coordination: create and content-protect the hidden
// status card before capture authorization/start. If protection fails the card
// is destroyed and excluded fail-closed (never shown).
function prepareStatusCardBeforeCapture() {
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return false;
  }
  if (isCaptureActive()) {
    return false;
  }
  const existing =
    statusCardWindow && !statusCardWindow.isDestroyed() ? statusCardWindow : null;
  const win = existing || createStatusCardWindow();
  if (!win) {
    return false;
  }
  if (!statusCardContentProtected) {
    if (!protectOwnOverlay(win, 'status_card').ok) {
      statusCardContentProtectionFailed = true;
      statusCardContentProtected = false;
      statusCardExclusionStatus = 'failed';
      destroyStatusCardWindow();
      statusCardExclusionStatus = 'failed';
      publishStatusCardSnapshot();
      return false;
    }
    statusCardContentProtected = true;
    statusCardContentProtectionFailed = false;
    statusCardExclusionStatus = 'ready';
  }
  statusCardPreparedBeforeCapture = true;
  statusCardExclusionStatus = 'ready';
  publishStatusCardSnapshot();
  return true;
}

async function refreshTrustedRuntimeState() {
  const attempt = getAuthenticatedControllerAttempt();
  if (!attempt) {
    return;
  }
  const response = await sendPipeRequest(attempt, {
    allowedMethods: CONTROLLER_REQUEST_METHODS,
    method: 'runtime.state',
    params: {},
    validate: validateRuntimeStateResult,
    timeoutMs: RUNTIME_STATE_TIMEOUT_MS,
  });
  if (response.ok && !shuttingDown) {
    trustedRuntimeState = response.value;
    publishStatusCardSnapshot();
  }
}

function getStatusCardConnectionState() {
  const connected = allRolesConnected();
  if (connected) {
    return { state: 'connected', reason: REASON.connected };
  }
  if (connectionReason === REASON.connecting) {
    return { state: 'connecting', reason: REASON.connecting };
  }
  if (connectionReason === REASON.connectionLost) {
    return { state: 'disconnected', reason: REASON.connectionLost };
  }
  if (connectionReason === REASON.shuttingDown) {
    return { state: 'disconnected', reason: REASON.shuttingDown };
  }
  const errorReasons = new Set([
    REASON.platformUnsupported,
    REASON.endpointInvalid,
    REASON.endpointIoError,
    REASON.connectFailed,
    REASON.handshakeRejected,
    REASON.handshakeFailed,
    REASON.handshakeTimeout,
    REASON.protocolError,
    REASON.retryExhausted,
  ]);
  if (errorReasons.has(connectionReason)) {
    return { state: 'error', reason: connectionReason };
  }
  return { state: 'unavailable', reason: connectionReason };
}

// Main is the trusted snapshot owner: renderer updates only contribute narrow
// sanitized media telemetry; runtime/agent/connection/exclusion status is
// derived from trusted main/runtimeState/backend state and media is always
// overlaid (including the explicit "unavailable" state).
function deriveStatusCardSnapshot() {
  const now = Date.now();
  const snapshot = buildTrustedStatusSnapshot(
    {
      connection: getStatusCardConnectionState(),
      reportedMediaState,
      runtimeState: trustedRuntimeState,
      telemetry: statusCardRendererTelemetry,
      trustedRuntime: trustedRuntimeSnapshot,
      trustedAgent: trustedAgentSnapshot,
      exclusionStatus: statusCardExclusionStatus,
    },
    { now },
  );
  statusCardBaseSnapshot = snapshot;
  statusCardSnapshot = snapshot;
  return snapshot;
}

function publishStatusCardSnapshot() {
  const snapshot = deriveStatusCardSnapshot();
  if (!statusCardWindow || statusCardWindow.isDestroyed()) {
    return snapshot;
  }
  if (!statusCardCoalescer) {
    statusCardCoalescer = createStatusCoalescer({
      emit: (value) => {
        if (!statusCardWindow || statusCardWindow.isDestroyed()) {
          return;
        }
        try {
          statusCardWindow.webContents.send(STATUS_CARD_SNAPSHOT_CHANNEL, value);
        } catch {
          // Card renderer may be loading or gone.
        }
      },
    });
  }
  statusCardCoalescer.push(snapshot);
  return snapshot;
}

function createStatusCardWindow() {
  if (statusCardWindow && !statusCardWindow.isDestroyed()) {
    return statusCardWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }

  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.workArea) {
      bounds = primary.workArea;
    }
  } catch {
    // Fall back to default bounds.
  }
  const width = 320;
  const height = 272;
  const x = Math.max(bounds.x, bounds.x + bounds.width - width - 16);
  const y = Math.max(bounds.y, bounds.y + 16);

  const win = new BrowserWindow({
    width,
    height,
    x,
    y,
    frame: false,
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: false,
    show: false,
    hasShadow: false,
    backgroundColor: '#0f172a',
    title: 'Skydive 状态卡片',
    webPreferences: {
      preload: STATUS_CARD_PRELOAD,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });

  statusCardWindow = win;
  statusCardVisible = false;
  statusCardContentProtected = false;
  statusCardContentProtectionFailed = false;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
    win.setFocusable(false);
    win.setIgnoreMouseEvents(true);
  } catch {
    // Best-effort non-protection window flags.
  }
  // Keep the always-on-top status card out of WGC/desktop capture frames.
  // protectOwnOverlay() applies setContentProtection(true) fail-closed and
  // reports its result; fail closed: if content protection cannot be applied,
  // destroy the window instead of ever showing it (or returning a usable window).
  if (!protectOwnOverlay(win, 'status_card').ok) {
    statusCardContentProtectionFailed = true;
    statusCardContentProtected = false;
    statusCardExclusionStatus = 'failed';
    statusCardWindow = null;
    statusCardVisible = false;
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  statusCardContentProtected = true;
  statusCardExclusionStatus = 'ready';
  win.on('closed', () => {
    if (statusCardWindow === win) {
      statusCardWindow = null;
      statusCardVisible = false;
      statusCardContentProtected = false;
      statusCardPreparedBeforeCapture = false;
      if (!statusCardContentProtectionFailed) {
        statusCardExclusionStatus = 'unavailable';
      }
    }
  });
  win.loadFile(STATUS_CARD_ENTRY).catch(() => {
    if (statusCardWindow === win) {
      destroyStatusCardWindow();
    }
  });
  return win;
}

function showStatusCardWindow(timeoutMs = 2000) {
  return new Promise((resolve) => {
    if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
      resolve({ ok: false, error: 'unavailable', visible: false, exclusionStatus: statusCardExclusionStatus });
      return;
    }
    const exists = Boolean(statusCardWindow && !statusCardWindow.isDestroyed());
    const decision = decideStatusCardShow({
      captureActive: isCaptureActive(),
      cardExists: exists,
      contentProtected: statusCardContentProtected,
      preparedBeforeCapture: statusCardPreparedBeforeCapture,
      contentProtectionFailed: exists ? statusCardContentProtectionFailed : false,
    });
    if (!decision.allowed) {
      if (decision.exclusionStatus) {
        statusCardExclusionStatus = decision.exclusionStatus;
      }
      publishStatusCardSnapshot();
      resolve({
        ok: false,
        error: decision.error || 'unavailable',
        visible: false,
        exclusionStatus: statusCardExclusionStatus,
      });
      return;
    }
    const win = createStatusCardWindow();
    if (!win) {
      const error = statusCardContentProtectionFailed ? 'content_protection_failed' : 'unavailable';
      publishStatusCardSnapshot();
      resolve({ ok: false, error, visible: false, exclusionStatus: statusCardExclusionStatus });
      return;
    }
    void refreshTrustedRuntimeState();
    let settled = false;
    let timer = null;
    const finish = (result) => {
      if (settled) {
        return;
      }
      settled = true;
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      resolve(result);
    };
    const present = () => {
      if (!statusCardWindow || statusCardWindow !== win || win.isDestroyed()) {
        finish({ ok: false, error: 'unavailable', visible: false, exclusionStatus: statusCardExclusionStatus });
        return;
      }
      try {
        win.setAlwaysOnTop(true, 'floating');
        win.setSkipTaskbar(true);
        win.setFocusable(false);
        win.setIgnoreMouseEvents(true);
        // protectOwnOverlay() applies setContentProtection(true) fail-closed.
        const protection = protectOwnOverlay(win, 'status_card');
        if (!protection.ok) {
          throw new Error(protection.reason || 'content_protection_failed');
        }
        statusCardContentProtected = true;
        statusCardContentProtectionFailed = false;
        win.showInactive();
      } catch {
        // Fail closed: never leave a partially shown/unprotected card alive.
        statusCardContentProtectionFailed = true;
        statusCardContentProtected = false;
        statusCardExclusionStatus = 'failed';
        destroyStatusCardWindow();
        statusCardExclusionStatus = 'failed';
        publishStatusCardSnapshot();
        finish({
          ok: false,
          error: 'content_protection_failed',
          visible: false,
          exclusionStatus: 'failed',
        });
        return;
      }
      statusCardVisible = true;
      statusCardExclusionStatus = 'ready';
      if (statusCardCoalescer) {
        statusCardCoalescer.reset();
      }
      publishStatusCardSnapshot();
      finish({ ok: true, visible: true, exclusionStatus: 'ready' });
    };
    timer = setTimeout(
      () => finish({ ok: false, error: 'timeout', visible: false, exclusionStatus: statusCardExclusionStatus }),
      timeoutMs,
    );
    if (win.webContents.isLoading()) {
      win.webContents.once('did-finish-load', present);
      win.webContents.once('did-fail-load', () => {
        destroyStatusCardWindow();
        finish({ ok: false, error: 'failed', visible: false, exclusionStatus: statusCardExclusionStatus });
      });
    } else {
      present();
    }
  });
}

function registerStatusCardHandlers() {
  if (statusCardHandlersRegistered) {
    return;
  }
  statusCardHandlersRegistered = true;

  ipcMain.handle(STATUS_CARD_SHOW_CHANNEL, async (event) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Status card show request did not come from the reference-host renderer.');
    }
    return showStatusCardWindow();
  });

  ipcMain.handle(STATUS_CARD_HIDE_CHANNEL, (event) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Status card hide request did not come from the reference-host renderer.');
    }
    statusCardContentProtectionFailed = false;
    statusCardExclusionStatus = 'unavailable';
    destroyStatusCardWindow();
    publishStatusCardSnapshot();
    return { ok: true, visible: false, exclusionStatus: 'unavailable' };
  });

  ipcMain.handle(STATUS_CARD_GET_CHANNEL, (event) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Status card get request did not come from the reference-host renderer.');
    }
    const snapshot = deriveStatusCardSnapshot();
    const visible = Boolean(
      statusCardVisible && statusCardWindow && !statusCardWindow.isDestroyed(),
    );
    return { ok: true, visible, snapshot, exclusionStatus: snapshot.exclusion.status };
  });

  ipcMain.handle(STATUS_CARD_UPDATE_CHANNEL, (event, payload) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Status card update did not come from the reference-host renderer.');
    }
    const sanitized = sanitizeRendererStatusTelemetry(payload);
    if (!sanitized.ok) {
      return { ok: false, error: sanitized.error || 'invalid_payload' };
    }
    statusCardRendererTelemetry = sanitized.telemetry;
    void refreshTrustedRuntimeState();
    const snapshot = publishStatusCardSnapshot();
    return { ok: true, snapshot, exclusionStatus: snapshot.exclusion.status };
  });

  // Card renderer read channel: only the dedicated status card window may call it.
  ipcMain.handle(STATUS_CARD_READ_CHANNEL, (event) => {
    if (
      !statusCardWindow ||
      statusCardWindow.isDestroyed() ||
      event.senderFrame !== statusCardWindow.webContents.mainFrame
    ) {
      throw new Error('Status card read did not come from the status card window.');
    }
    return deriveStatusCardSnapshot();
  });
}

function clearLlmOverlayHideTimer() {
  if (llmOverlayHideTimer !== null) {
    clearTimeout(llmOverlayHideTimer);
    llmOverlayHideTimer = null;
  }
}

function hideLlmStatusOverlay() {
  clearLlmOverlayHideTimer();
  llmOverlayShouldShow = false;
  llmOverlayVisible = false;
  if (llmOverlayWindow && !llmOverlayWindow.isDestroyed()) {
    try {
      llmOverlayWindow.hide();
    } catch {
      // Ignore hide failures; the window remains hidden on creation.
    }
  }
}

function resetLlmStatusOverlayState() {
  hideLlmStatusOverlay();
  llmOverlayPayload = null;
  llmOverlayLastSeq = 0;
}

function destroyLlmStatusOverlayWindow() {
  clearLlmOverlayHideTimer();
  if (llmOverlayCoalescer) {
    llmOverlayCoalescer.reset();
  }
  llmOverlayVisible = false;
  llmOverlayShouldShow = false;
  llmOverlayPayload = null;
  llmOverlayLastSeq = 0;
  if (!llmOverlayContentProtectionFailed) {
    llmOverlayExclusionStatus = 'unavailable';
  }
  if (!llmOverlayWindow) {
    return;
  }
  const win = llmOverlayWindow;
  llmOverlayWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function sendLlmOverlayPayload(payload) {
  if (!payload || !llmOverlayWindow || llmOverlayWindow.isDestroyed()) {
    return;
  }
  if (!llmOverlayCoalescer) {
    llmOverlayCoalescer = createStatusCoalescer({
      emit: (value) => {
        if (!llmOverlayWindow || llmOverlayWindow.isDestroyed()) {
          return;
        }
        try {
          llmOverlayWindow.webContents.send(LLM_STATUS_CHANGED_CHANNEL, value);
        } catch {
          // Overlay renderer may be loading or gone.
        }
      },
    });
  }
  llmOverlayCoalescer.push(payload);
}

function createLlmStatusOverlayWindow() {
  if (llmOverlayWindow && !llmOverlayWindow.isDestroyed()) {
    return llmOverlayWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }

  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.workArea) {
      bounds = primary.workArea;
    }
  } catch {
    // Fall back to default bounds.
  }
  const width = 360;
  const height = 84;
  const x = Math.max(bounds.x, bounds.x + Math.floor((bounds.width - width) / 2));
  const y = Math.max(bounds.y, bounds.y + 24);

  const win = new BrowserWindow({
    width,
    height,
    x,
    y,
    frame: false,
    transparent: true,
    backgroundColor: '#00000000',
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: false,
    show: false,
    hasShadow: false,
    title: 'LLM 状态',
    webPreferences: {
      preload: LLM_OVERLAY_PRELOAD,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });

  llmOverlayWindow = win;
  llmOverlayVisible = false;
  llmOverlayContentProtected = false;
  llmOverlayContentProtectionFailed = false;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
    win.setFocusable(false);
    win.setIgnoreMouseEvents(true);
  } catch {
    // Best-effort non-protection window flags.
  }
  // Keep the always-on-top LLM status overlay out of WGC/desktop capture
  // frames. protectOwnOverlay() applies setContentProtection(true) fail-closed;
  // missing support yields content_protection_unavailable. Fail closed: if
  // content protection cannot be applied, destroy the window instead of ever
  // showing it.
  if (!protectOwnOverlay(win, 'llm_status_overlay').ok) {
    llmOverlayContentProtectionFailed = true;
    llmOverlayContentProtected = false;
    llmOverlayExclusionStatus = 'failed';
    llmOverlayWindow = null;
    llmOverlayVisible = false;
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  llmOverlayContentProtected = true;
  llmOverlayExclusionStatus = 'ready';
  win.on('closed', () => {
    if (llmOverlayWindow === win) {
      llmOverlayWindow = null;
      llmOverlayVisible = false;
      llmOverlayShouldShow = false;
      llmOverlayContentProtected = false;
      if (llmOverlayCoalescer) {
        llmOverlayCoalescer.reset();
      }
      if (!llmOverlayContentProtectionFailed) {
        llmOverlayExclusionStatus = 'unavailable';
      }
    }
  });
  trackWebContentsLoad(win);
  win.loadFile(LLM_OVERLAY_ENTRY).catch(() => {
    if (llmOverlayWindow === win) {
      destroyLlmStatusOverlayWindow();
    }
  });
  return win;
}

function ensureLlmStatusOverlayVisible(payload) {
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    hideLlmStatusOverlay();
    return;
  }
  const win = createLlmStatusOverlayWindow();
  if (!win) {
    return;
  }
  const present = () => {
    if (
      shuttingDown ||
      !llmOverlayShouldShow ||
      !llmOverlayWindow ||
      llmOverlayWindow !== win ||
      win.isDestroyed()
    ) {
      return;
    }
    try {
      win.setAlwaysOnTop(true, 'floating');
      win.setSkipTaskbar(true);
      win.setFocusable(false);
      win.setIgnoreMouseEvents(true);
      // protectOwnOverlay() applies setContentProtection(true) fail-closed.
      const protection = protectOwnOverlay(win, 'llm_status_overlay');
      if (!protection.ok) {
        throw new Error(protection.reason || 'content_protection_failed');
      }
      llmOverlayContentProtected = true;
      llmOverlayContentProtectionFailed = false;
      llmOverlayExclusionStatus = 'ready';
      win.showInactive();
      llmOverlayVisible = true;
      if (llmOverlayCoalescer) {
        llmOverlayCoalescer.reset();
      }
      sendLlmOverlayPayload(payload);
    } catch {
      // Fail closed: never leave a partially shown/unprotected overlay alive.
      llmOverlayContentProtectionFailed = true;
      llmOverlayContentProtected = false;
      llmOverlayExclusionStatus = 'failed';
      llmOverlayShouldShow = false;
      llmOverlayVisible = false;
      if (llmOverlayWindow === win) {
        llmOverlayWindow = null;
      }
      if (llmOverlayCoalescer) {
        llmOverlayCoalescer.reset();
      }
      try {
        win.removeAllListeners('closed');
        if (!win.isDestroyed()) {
          win.destroy();
        }
      } catch {
        // Ignore destroy failures after content-protection failure.
      }
    }
  };
  waitForWebContentsLoad(win, present, () => {
    if (llmOverlayWindow === win) {
      destroyLlmStatusOverlayWindow();
    }
  });
}

// Track did-finish-load from window creation so a scheduled loadFile() can
// never be mistaken for a completed one. Electron may report isLoading() ===
// false (and a non-empty URL) during the navigation-start gap; calling
// showInactive() too early can leave LLM overlay/reply windows hidden.
function trackWebContentsLoad(win) {
  win.__ocuLoadFinished = false;
  win.webContents.once('did-finish-load', () => {
    win.__ocuLoadFinished = true;
  });
}

function waitForWebContentsLoad(win, onLoaded, onFailed) {
  if (!win || win.isDestroyed()) {
    return;
  }
  if (win.__ocuLoadFinished === true) {
    onLoaded();
    return;
  }
  win.webContents.once('did-finish-load', onLoaded);
  if (onFailed) {
    win.webContents.once('did-fail-load', onFailed);
  }
}

function applyLlmOverlayStatus(input) {
  let normalized = validateLlmOverlayStatus(input);
  if (!normalized) {
    return false;
  }
  normalized = applyLlmThinkingSummaryPolicy(normalized, thinkingSummaryPolicy);
  if (!normalized) {
    return false;
  }
  if (
    normalized.phase === 'closed' ||
    normalized.phase === 'idle' ||
    normalized.phase === 'unavailable'
  ) {
    resetLlmStatusOverlayState();
    return true;
  }
  if (normalized.seq !== null && normalized.seq > 0) {
    if (llmOverlayLastSeq > 0 && normalized.seq < llmOverlayLastSeq) {
      return false;
    }
    if (
      llmOverlayLastSeq > 0 &&
      normalized.seq === llmOverlayLastSeq &&
      llmOverlayPayload &&
      llmOverlayPayload.phase === normalized.phase &&
      llmOverlayPayload.thinkingSummary === normalized.thinkingSummary
    ) {
      return true;
    }
    llmOverlayLastSeq = normalized.seq;
  } else if (
    llmOverlayPayload &&
    llmOverlayPayload.phase === normalized.phase &&
    llmOverlayPayload.thinkingSummary === normalized.thinkingSummary
  ) {
    return true;
  }
  llmOverlayPayload = normalized;
  const view = describeLlmOverlayStatus(normalized);
  if (!view.visible) {
    hideLlmStatusOverlay();
    return true;
  }
  clearLlmOverlayHideTimer();
  llmOverlayShouldShow = true;
  ensureLlmStatusOverlayVisible(normalized);
  if (!isLlmOverlayActivePhase(normalized.phase)) {
    llmOverlayHideTimer = setTimeout(() => {
      llmOverlayHideTimer = null;
      if (
        llmOverlayPayload &&
        llmOverlayPayload.phase === normalized.phase &&
        llmOverlayPayload.seq === normalized.seq
      ) {
        hideLlmStatusOverlay();
      }
    }, LLM_OVERLAY_TERMINAL_TTL_MS);
  }
  return true;
}

function registerLlmStatusOverlayHandlers() {
  if (llmOverlayHandlersRegistered) {
    return;
  }
  llmOverlayHandlersRegistered = true;

  // Read-only overlay channel: only the dedicated LLM status overlay window
  // may read the trusted main-process status payload.
  ipcMain.handle(LLM_STATUS_GET_CHANNEL, (event) => {
    if (
      !llmOverlayWindow ||
      llmOverlayWindow.isDestroyed() ||
      event.senderFrame !== llmOverlayWindow.webContents.mainFrame
    ) {
      throw new Error('LLM status read did not come from the LLM status overlay window.');
    }
    return llmOverlayPayload ? validateLlmOverlayStatus(llmOverlayPayload) : null;
  });
}

// H-9 user-facing thinking-summary toggle: closed-schema runtime sync over the
// authenticated UI pipe plus main-window local policy state. No disk
// persistence: restart resets to "auto" and reconnect resynchronizes.
function hasExactKeys(source, keys) {
  const ownKeys = Object.keys(source);
  if (ownKeys.length !== keys.length) {
    return false;
  }
  return keys.every((key) => Object.prototype.hasOwnProperty.call(source, key));
}

function normalizeThinkingSummaryLimitations(value) {
  if (!Array.isArray(value)) {
    return null;
  }
  if (value.length === 0) {
    return Object.freeze([]);
  }
  if (value.length !== 1) {
    return null;
  }
  if (!THINKING_SUMMARY_LIMITATION_ALLOWLIST.includes(value[0])) {
    return null;
  }
  return Object.freeze([value[0]]);
}

function validateUiSetThinkingSummaryResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (
    !hasExactKeys(value, ['ok', 'version', 'policy', 'applied', 'limitations']) ||
    value.ok !== true ||
    value.version !== 1
  ) {
    return null;
  }
  const policy = validateThinkingSummaryPolicy(value.policy);
  const limitations = normalizeThinkingSummaryLimitations(value.limitations);
  if (!policy || limitations === null || typeof value.applied !== 'boolean') {
    return null;
  }
  return {
    ok: true,
    version: 1,
    policy,
    applied: value.applied,
    limitations,
  };
}

function validateUiSetSafetyGuardsResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (
    !hasExactKeys(value, ['ok', 'version', 'enabled', 'applied']) ||
    value.ok !== true ||
    value.version !== 1
  ) {
    return null;
  }
  if (typeof value.enabled !== 'boolean' || typeof value.applied !== 'boolean') {
    return null;
  }
  return {
    ok: true,
    version: 1,
    enabled: value.enabled,
    applied: value.applied,
  };
}

async function sendUiSafetyGuardsRequest(attempt, enabled) {
  if (!isUiAttemptCurrent(attempt)) {
    return { ok: false, error: 'unavailable' };
  }
  const response = await sendPipeRequest(attempt, {
    allowedMethods: UI_REQUEST_METHODS,
    method: 'ui.setSafetyGuards',
    params: { version: 1, enabled },
    validate: validateUiSetSafetyGuardsResult,
    timeoutMs: UI_SAFETY_GUARDS_TIMEOUT_MS,
  });
  if (!response || response.ok !== true) {
    return response || { ok: false, error: 'unavailable' };
  }
  return response.value || { ok: false, error: 'invalid_result' };
}

// Best-effort runtime sync of the master safety-guards switch. Failure never
// blocks the renderer or local settings state.
async function syncSafetyGuardsToRuntime() {
  if (shuttingDown || !DAILY_ENABLED) {
    return false;
  }
  if (!dailySettingsLoaded) {
    await loadDailySettings();
  }
  const attempt = roleStates.ui.attempt;
  if (!isUiAttemptCurrent(attempt)) {
    safetyGuardsRuntimeSynced = false;
    return false;
  }
  try {
    const response = await sendUiSafetyGuardsRequest(attempt, effectiveDailySafetyGuards());
    if (response && response.ok === true) {
      safetyGuardsRuntimeSynced = response.enabled === effectiveDailySafetyGuards();
      return safetyGuardsRuntimeSynced;
    }
  } catch {
    // Best-effort only.
  }
  safetyGuardsRuntimeSynced = false;
  return false;
}

function validateUiOverlayThinkingSummaryNotification(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (
    !hasExactKeys(value, ['version', 'policy', 'limitations']) ||
    value.version !== 1
  ) {
    return null;
  }
  const policy = validateThinkingSummaryPolicy(value.policy);
  const limitations = normalizeThinkingSummaryLimitations(value.limitations);
  if (!policy || limitations === null) {
    return null;
  }
  return {
    version: 1,
    policy,
    limitations,
  };
}

function buildThinkingSummaryState() {
  return {
    policy: thinkingSummaryPolicy,
    limitations: [...thinkingSummaryLimitations],
    runtimeSynced: thinkingSummaryRuntimeSynced,
  };
}

function notifyThinkingSummaryChanged() {
  if (!mainWindow || mainWindow.isDestroyed()) {
    return;
  }
  try {
    mainWindow.webContents.send(THINKING_SUMMARY_CHANGED_CHANNEL, buildThinkingSummaryState());
  } catch {
    // Renderer may be loading or gone.
  }
}

// Applies the local policy to the stored validated LLM overlay payload. The
// "off" policy strips any summary immediately and pushes it to the overlay;
// "auto" never restores/fabricates a summary that was previously stripped.
function applyThinkingSummaryPolicyToOverlay() {
  if (!llmOverlayPayload) {
    return false;
  }
  const filtered = applyLlmThinkingSummaryPolicy(llmOverlayPayload, thinkingSummaryPolicy);
  if (!filtered) {
    return false;
  }
  const changed = filtered.thinkingSummary !== llmOverlayPayload.thinkingSummary;
  llmOverlayPayload = filtered;
  if (changed && llmOverlayWindow && !llmOverlayWindow.isDestroyed()) {
    sendLlmOverlayPayload(filtered);
  }
  return changed;
}

function applyUiThinkingSummaryNotification(params) {
  const notification = validateUiOverlayThinkingSummaryNotification(params);
  if (!notification) {
    return false;
  }
  thinkingSummaryPolicy = notification.policy;
  thinkingSummaryLimitations = notification.limitations;
  thinkingSummaryRuntimeSynced = true;
  applyThinkingSummaryPolicyToOverlay();
  notifyThinkingSummaryChanged();
  return true;
}

async function sendUiThinkingSummaryRequest(attempt, policy) {
  if (!isUiAttemptCurrent(attempt)) {
    return { ok: false, error: 'unavailable' };
  }
  const response = await sendPipeRequest(attempt, {
    allowedMethods: UI_REQUEST_METHODS,
    method: 'ui.setThinkingSummary',
    params: { version: 1, policy },
    validate: validateUiSetThinkingSummaryResult,
    timeoutMs: UI_THINKING_SUMMARY_TIMEOUT_MS,
  });
  if (!response || response.ok !== true) {
    return response || { ok: false, error: 'unavailable' };
  }
  // sendPipeRequest wraps the validated result in `value`; callers of this
  // helper consume the validated policy/limitations result directly.
  return response.value || { ok: false, error: 'invalid_result' };
}

async function drainThinkingSummarySync() {
  try {
    while (thinkingSummarySyncPending) {
      thinkingSummarySyncPending = false;
      const attempt = roleStates.ui.attempt;
      if (!isUiAttemptCurrent(attempt)) {
        break;
      }
      const requestedPolicy = thinkingSummaryPolicy;
      const response = await sendUiThinkingSummaryRequest(attempt, requestedPolicy);
      if (!response || response.ok !== true) {
        if (thinkingSummarySyncPending && isUiAttemptCurrent(roleStates.ui.attempt)) {
          // A newer local policy was queued while the failed request was in
          // flight; try only that latest policy once (no automatic retry loop).
          continue;
        }
        thinkingSummarySyncPending = false;
        thinkingSummaryRuntimeSynced = false;
        notifyThinkingSummaryChanged();
        break;
      }
      if (thinkingSummarySyncPending || thinkingSummaryPolicy !== requestedPolicy) {
        // A newer local policy is queued (or a runtime notification superseded
        // this request); never apply a stale response over it.
        continue;
      }
      thinkingSummaryPolicy = response.policy;
      thinkingSummaryLimitations =
        normalizeThinkingSummaryLimitations(response.limitations) ?? Object.freeze([]);
      thinkingSummaryRuntimeSynced = true;
      applyThinkingSummaryPolicyToOverlay();
      notifyThinkingSummaryChanged();
    }
  } finally {
    thinkingSummarySyncInFlight = false;
  }
}

function requestThinkingSummarySync() {
  if (shuttingDown || !isUiAttemptCurrent(roleStates.ui.attempt)) {
    return;
  }
  thinkingSummarySyncPending = true;
  if (thinkingSummarySyncInFlight) {
    return;
  }
  thinkingSummarySyncInFlight = true;
  void drainThinkingSummarySync().catch(() => {
    thinkingSummarySyncInFlight = false;
    thinkingSummarySyncPending = false;
    thinkingSummaryRuntimeSynced = false;
    notifyThinkingSummaryChanged();
  });
}

function normalizeThinkingSummaryPolicyInput(value) {
  if (value === true) {
    return 'auto';
  }
  if (value === false) {
    return 'off';
  }
  return validateThinkingSummaryPolicy(value);
}

function applyLocalThinkingSummaryPolicy(policy) {
  const normalized = validateThinkingSummaryPolicy(policy);
  if (!normalized) {
    return null;
  }
  const changed = normalized !== thinkingSummaryPolicy;
  thinkingSummaryPolicy = normalized;
  if (changed) {
    // Local policy applies immediately, but runtime remains unsynced until the
    // RPC result or a runtime notification confirms it.
    thinkingSummaryRuntimeSynced = false;
    applyThinkingSummaryPolicyToOverlay();
  }
  if (isUiAttemptCurrent(roleStates.ui.attempt)) {
    requestThinkingSummarySync();
  } else {
    thinkingSummaryRuntimeSynced = false;
  }
  notifyThinkingSummaryChanged();
  return normalized;
}

function registerThinkingSummaryHandlers() {
  if (thinkingSummaryHandlersRegistered) {
    return;
  }
  thinkingSummaryHandlersRegistered = true;

  ipcMain.handle(THINKING_SUMMARY_GET_CHANNEL, (event) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Thinking summary read did not come from the reference-host renderer.');
    }
    return buildThinkingSummaryState();
  });

  ipcMain.handle(THINKING_SUMMARY_SET_CHANNEL, (event, value) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Thinking summary update did not come from the reference-host renderer.');
    }
    const policy = normalizeThinkingSummaryPolicyInput(value);
    if (!policy) {
      return { ok: false, error: 'invalid' };
    }
    applyLocalThinkingSummaryPolicy(policy);
    const state = buildThinkingSummaryState();
    return {
      ok: true,
      policy: state.policy,
      limitations: state.limitations,
      runtimeSynced: state.runtimeSynced,
    };
  });
}

function clearLlmMessageHideTimer() {
  if (llmMessageHideTimer !== null) {
    clearTimeout(llmMessageHideTimer);
    llmMessageHideTimer = null;
  }
}

function hideLlmMessageOverlay() {
  clearLlmMessageHideTimer();
  llmMessageOverlayShouldShow = false;
  llmMessageOverlayVisible = false;
  if (llmMessageOverlayWindow && !llmMessageOverlayWindow.isDestroyed()) {
    try {
      llmMessageOverlayWindow.hide();
    } catch {
      // Ignore hide failures; the window remains hidden on creation.
    }
  }
}

function hideLlmMessageReply() {
  llmMessageReplyVisible = false;
  if (llmMessageReplyWindow && !llmMessageReplyWindow.isDestroyed()) {
    try {
      llmMessageReplyWindow.hide();
    } catch {
      // Ignore hide failures.
    }
  }
}

function resetLlmMessageOverlayState() {
  clearLlmMessageHideTimer();
  hideLlmMessageOverlay();
  hideLlmMessageReply();
  llmMessagePayload = null;
  llmMessageLastSeq = 0;
  if (llmMessageCoalescer) {
    llmMessageCoalescer.reset();
  }
}

function destroyLlmMessageOverlayWindow() {
  clearLlmMessageHideTimer();
  if (llmMessageCoalescer) {
    llmMessageCoalescer.reset();
  }
  llmMessageOverlayVisible = false;
  llmMessageOverlayShouldShow = false;
  llmMessagePayload = null;
  llmMessageLastSeq = 0;
  if (!llmMessageContentProtectionFailed) {
    llmMessageExclusionStatus = 'unavailable';
  }
  if (!llmMessageOverlayWindow) {
    return;
  }
  const win = llmMessageOverlayWindow;
  llmMessageOverlayWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function destroyLlmMessageReplyWindow() {
  llmMessageReplyVisible = false;
  if (!llmMessageReplyWindow) {
    return;
  }
  const win = llmMessageReplyWindow;
  llmMessageReplyWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function sendLlmMessagePayload(payload) {
  if (!payload || !llmMessageOverlayWindow || llmMessageOverlayWindow.isDestroyed()) {
    return;
  }
  if (!llmMessageCoalescer) {
    llmMessageCoalescer = createStatusCoalescer({
      emit: (value) => {
        if (!llmMessageOverlayWindow || llmMessageOverlayWindow.isDestroyed()) {
          return;
        }
        try {
          llmMessageOverlayWindow.webContents.send(LLM_MESSAGE_CHANGED_CHANNEL, value);
        } catch {
          // Overlay renderer may be loading or gone.
        }
      },
    });
  }
  llmMessageCoalescer.push(payload);
}

function createLlmMessageOverlayWindow() {
  if (llmMessageOverlayWindow && !llmMessageOverlayWindow.isDestroyed()) {
    return llmMessageOverlayWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }
  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.workArea) {
      bounds = primary.workArea;
    }
  } catch {
    // Fall back to default bounds.
  }
  const win = new BrowserWindow({
    x: bounds.x,
    y: bounds.y,
    width: Math.max(320, bounds.width),
    height: Math.max(240, bounds.height),
    frame: false,
    transparent: true,
    backgroundColor: '#00000000',
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: false,
    show: false,
    hasShadow: false,
    title: '模型消息',
    webPreferences: {
      preload: LLM_MESSAGE_OVERLAY_PRELOAD,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });
  llmMessageOverlayWindow = win;
  llmMessageOverlayVisible = false;
  llmMessageContentProtected = false;
  llmMessageContentProtectionFailed = false;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
    win.setFocusable(false);
    win.setIgnoreMouseEvents(true, { forward: false });
  } catch {
    // Best-effort non-protection window flags.
  }
  if (!protectOwnOverlay(win, 'llm_message_overlay').ok) {
    llmMessageContentProtectionFailed = true;
    llmMessageContentProtected = false;
    llmMessageExclusionStatus = 'failed';
    llmMessageOverlayWindow = null;
    llmMessageOverlayVisible = false;
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  llmMessageContentProtected = true;
  llmMessageExclusionStatus = 'ready';
  win.on('closed', () => {
    if (llmMessageOverlayWindow === win) {
      llmMessageOverlayWindow = null;
      llmMessageOverlayVisible = false;
      llmMessageOverlayShouldShow = false;
      llmMessageContentProtected = false;
      if (llmMessageCoalescer) {
        llmMessageCoalescer.reset();
      }
      if (!llmMessageContentProtectionFailed) {
        llmMessageExclusionStatus = 'unavailable';
      }
    }
  });
  trackWebContentsLoad(win);
  win.loadFile(LLM_MESSAGE_OVERLAY_ENTRY).catch(() => {
    if (llmMessageOverlayWindow === win) {
      destroyLlmMessageOverlayWindow();
    }
  });
  return win;
}

function createLlmMessageReplyWindow() {
  if (llmMessageReplyWindow && !llmMessageReplyWindow.isDestroyed()) {
    return llmMessageReplyWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }
  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.workArea) {
      bounds = primary.workArea;
    }
  } catch {
    // Fall back to default bounds.
  }
  const width = 400;
  const height = 172;
  const x = Math.max(bounds.x, bounds.x + Math.floor((bounds.width - width) / 2));
  const y = Math.max(bounds.y, bounds.y + bounds.height - height - 24);
  const win = new BrowserWindow({
    width,
    height,
    x,
    y,
    frame: false,
    transparent: false,
    backgroundColor: '#0f172a',
    resizable: false,
    movable: true,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: true,
    show: false,
    hasShadow: true,
    title: '回复模型',
    webPreferences: {
      preload: LLM_MESSAGE_REPLY_PRELOAD,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });
  llmMessageReplyWindow = win;
  llmMessageReplyVisible = false;
  llmMessageReplyContentProtected = false;
  llmMessageReplyContentProtectionFailed = false;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
  } catch {
    // Best-effort non-protection window flags.
  }
  if (!protectOwnOverlay(win, 'llm_message_reply').ok) {
    llmMessageReplyContentProtectionFailed = true;
    llmMessageReplyContentProtected = false;
    llmMessageReplyWindow = null;
    llmMessageReplyVisible = false;
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  llmMessageReplyContentProtected = true;
  win.on('closed', () => {
    if (llmMessageReplyWindow === win) {
      llmMessageReplyWindow = null;
      llmMessageReplyVisible = false;
      llmMessageReplyContentProtected = false;
    }
  });
  trackWebContentsLoad(win);
  win.loadFile(LLM_MESSAGE_REPLY_ENTRY).catch(() => {
    if (llmMessageReplyWindow === win) {
      destroyLlmMessageReplyWindow();
    }
  });
  return win;
}

function ensureLlmMessageVisible(payload) {
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    hideLlmMessageOverlay();
    hideLlmMessageReply();
    return;
  }
  const overlayWin = createLlmMessageOverlayWindow();
  if (!overlayWin) {
    hideLlmMessageOverlay();
    hideLlmMessageReply();
    return;
  }
  // The explicit reply panel is created/shown inactive so model output never
  // steals keyboard focus; the user must click it to interact.
  createLlmMessageReplyWindow();
  const presentOverlay = () => {
    if (
      shuttingDown ||
      !llmMessageOverlayShouldShow ||
      !llmMessageOverlayWindow ||
      llmMessageOverlayWindow !== overlayWin ||
      overlayWin.isDestroyed()
    ) {
      return;
    }
    try {
      overlayWin.setAlwaysOnTop(true, 'floating');
      overlayWin.setSkipTaskbar(true);
      overlayWin.setFocusable(false);
      overlayWin.setIgnoreMouseEvents(true, { forward: false });
      const protection = protectOwnOverlay(overlayWin, 'llm_message_overlay');
      if (!protection.ok) {
        throw new Error(protection.reason || 'content_protection_failed');
      }
      llmMessageContentProtected = true;
      llmMessageContentProtectionFailed = false;
      llmMessageExclusionStatus = 'ready';
      overlayWin.showInactive();
      llmMessageOverlayVisible = true;
      if (llmMessageCoalescer) {
        llmMessageCoalescer.reset();
      }
      sendLlmMessagePayload(payload);
    } catch {
      // Fail closed: never leave a partially shown/unprotected overlay alive.
      llmMessageContentProtectionFailed = true;
      llmMessageContentProtected = false;
      llmMessageExclusionStatus = 'failed';
      llmMessageOverlayShouldShow = false;
      llmMessageOverlayVisible = false;
      llmMessagePayload = null;
      if (llmMessageOverlayWindow === overlayWin) {
        llmMessageOverlayWindow = null;
      }
      if (llmMessageCoalescer) {
        llmMessageCoalescer.reset();
      }
      try {
        overlayWin.removeAllListeners('closed');
        if (!overlayWin.isDestroyed()) {
          overlayWin.destroy();
        }
      } catch {
        // Ignore destroy failures after content-protection failure.
      }
      destroyLlmMessageReplyWindow();
    }
  };
  const presentReply = () => {
    if (shuttingDown || !llmMessageShouldReplyVisible()) {
      return;
    }
    const replyWin = llmMessageReplyWindow;
    if (!replyWin || replyWin.isDestroyed()) {
      return;
    }
    try {
      replyWin.setAlwaysOnTop(true, 'floating');
      replyWin.setSkipTaskbar(true);
      const protection = protectOwnOverlay(replyWin, 'llm_message_reply');
      if (!protection.ok) {
        throw new Error(protection.reason || 'content_protection_failed');
      }
      llmMessageReplyContentProtected = true;
      llmMessageReplyContentProtectionFailed = false;
      replyWin.showInactive();
      llmMessageReplyVisible = true;
    } catch {
      llmMessageReplyContentProtectionFailed = true;
      llmMessageReplyContentProtected = false;
      destroyLlmMessageReplyWindow();
    }
  };
  waitForWebContentsLoad(overlayWin, presentOverlay, () => {
    if (llmMessageOverlayWindow === overlayWin) {
      destroyLlmMessageOverlayWindow();
    }
  });
  const replyWin = llmMessageReplyWindow;
  if (replyWin && !replyWin.isDestroyed()) {
    waitForWebContentsLoad(replyWin, presentReply, () => {
      if (llmMessageReplyWindow === replyWin) {
        destroyLlmMessageReplyWindow();
      }
    });
  }
}

function llmMessageShouldReplyVisible() {
  return Boolean(
    llmMessagePayload &&
      !llmMessagePayload.clear &&
      (llmMessagePayload.message || llmMessagePayload.graphics.length > 0),
  );
}

function applyLlmOverlayMessage(input) {
  const normalized = validateOverlayMessagePayload(input);
  if (!normalized) {
    return false;
  }
  if (normalized.seq !== null) {
    if (!shouldAcceptOverlaySeq(llmMessageLastSeq, normalized.seq)) {
      return false;
    }
    if (normalized.seq > 0) {
      llmMessageLastSeq = normalized.seq;
    }
  }
  clearLlmMessageHideTimer();
  if (normalized.clear) {
    llmMessagePayload = null;
    hideLlmMessageOverlay();
    hideLlmMessageReply();
    return true;
  }
  llmMessagePayload = normalized;
  llmMessageOverlayShouldShow = true;
  ensureLlmMessageVisible(normalized);
  const ttl = normalized.message ? normalized.message.ttlMs : LLM_MESSAGE_DEFAULT_TTL_MS;
  const seq = normalized.seq;
  const id = normalized.id;
  const revision = normalized.revision;
  llmMessageHideTimer = setTimeout(() => {
    llmMessageHideTimer = null;
    if (
      llmMessagePayload &&
      llmMessagePayload.seq === seq &&
      llmMessagePayload.id === id &&
      llmMessagePayload.revision === revision
    ) {
      llmMessagePayload = null;
      hideLlmMessageOverlay();
      hideLlmMessageReply();
    }
  }, ttl);
  return true;
}

function validateUiOverlayReplyResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (value.ok !== true || value.forwarded !== true || value.version !== 1) {
    return null;
  }
  if (
    value.seq !== undefined &&
    (!Number.isSafeInteger(value.seq) || value.seq < 0)
  ) {
    return null;
  }
  return {
    ok: true,
    forwarded: true,
    version: 1,
    seq: value.seq ?? null,
  };
}

function validateUiOverlayProtectionResult(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  if (value.ok !== true || value.version !== 1) {
    return null;
  }
  if (typeof value.applied !== 'boolean') {
    return null;
  }
  let ignored = null;
  if (value.ignored !== undefined) {
    if (!isBoundedString(value.ignored, 1, 64) || !hasNoControlChars(value.ignored)) {
      return null;
    }
    ignored = value.ignored;
  }
  return {
    ok: true,
    version: 1,
    applied: value.applied,
    ignored,
  };
}

async function sendUiOverlayProtectionRequest(attempt, payload) {
  if (!isUiAttemptCurrent(attempt)) {
    return { ok: false, error: 'unavailable' };
  }
  return sendPipeRequest(attempt, {
    allowedMethods: UI_REQUEST_METHODS,
    method: 'ui.overlayProtection',
    params: payload,
    validate: validateUiOverlayProtectionResult,
    timeoutMs: UI_OVERLAY_PROTECTION_TIMEOUT_MS,
  });
}

async function drainUiOverlayProtection() {
  try {
    while (overlayProtectionPendingPayload) {
      const payload = overlayProtectionPendingPayload;
      overlayProtectionPendingPayload = null;
      const attempt = roleStates.ui.attempt;
      const response = await sendUiOverlayProtectionRequest(attempt, payload);
      if (!response || response.ok !== true) {
        const nextAttempt = roleStates.ui.attempt;
        if (
          overlayProtectionPendingPayload &&
          nextAttempt !== attempt &&
          isUiAttemptCurrent(nextAttempt)
        ) {
          // A reconnect snapshot arrived while the old attempt's request was
          // in flight; deliver the queued snapshot on the new pipe.
          continue;
        }
        // UI unavailable/closed/rejected: drop queued state rather than retry
        // in a loop; the next connect sends a snapshot.
        overlayProtectionPendingPayload = null;
        break;
      }
    }
  } finally {
    overlayProtectionSendInFlight = false;
  }
}

function sendUiOverlayProtection(payload) {
  if (!payload || typeof payload !== 'object' || Array.isArray(payload)) {
    return;
  }
  if (!overlayProtectionSendInFlight && !isUiAttemptCurrent(roleStates.ui.attempt)) {
    return;
  }
  overlayProtectionPendingPayload = payload;
  if (overlayProtectionSendInFlight) {
    return;
  }
  overlayProtectionSendInFlight = true;
  void drainUiOverlayProtection().catch(() => {
    overlayProtectionSendInFlight = false;
  });
}

async function sendUiOverlayReply(attempt, reply) {
  if (!isUiAttemptCurrent(attempt)) {
    return { ok: false, error: 'unavailable' };
  }
  return sendPipeRequest(attempt, {
    allowedMethods: UI_REQUEST_METHODS,
    method: 'ui.overlayReply',
    params: reply,
    validate: validateUiOverlayReplyResult,
    timeoutMs: UI_OVERLAY_REPLY_TIMEOUT_MS,
  });
}

function registerLlmMessageOverlayHandlers() {
  if (llmMessageHandlersRegistered) {
    return;
  }
  llmMessageHandlersRegistered = true;

  ipcMain.handle(LLM_MESSAGE_GET_CHANNEL, (event) => {
    if (
      !llmMessageOverlayWindow ||
      llmMessageOverlayWindow.isDestroyed() ||
      event.senderFrame !== llmMessageOverlayWindow.webContents.mainFrame
    ) {
      throw new Error('LLM message read did not come from the LLM message overlay window.');
    }
    return llmMessagePayload ? validateOverlayMessagePayload(llmMessagePayload) : null;
  });

  ipcMain.handle(LLM_MESSAGE_REPLY_CHANNEL, async (event, payload) => {
    if (
      !llmMessageReplyWindow ||
      llmMessageReplyWindow.isDestroyed() ||
      event.senderFrame !== llmMessageReplyWindow.webContents.mainFrame
    ) {
      return { ok: false, error: 'forbidden' };
    }
    const reply = validateOverlayReply(payload);
    if (!reply) {
      return { ok: false, error: 'invalid_reply' };
    }
    const attempt = roleStates.ui.attempt;
    const response = await sendUiOverlayReply(attempt, reply);
    if (!response || response.ok !== true) {
      return {
        ok: false,
        error: response && typeof response.error === 'string' ? response.error : 'unavailable',
      };
    }
    if (reply.kind === 'quick' && reply.quickReply === 'ignore') {
      clearLlmMessageHideTimer();
      llmMessagePayload = null;
      hideLlmMessageOverlay();
    }
    hideLlmMessageReply();
    return { ok: true };
  });
}

// Agent cursor + annotation overlay (H-8). One full-screen transparent,
// non-focusable, click-through, content-protected window renders both the
// bounded cursor glyph and the safe vector annotation graphics. Both streams
// arrive only from the trusted `ui` pipe.

function agentOverlayShouldBeVisible() {
  const cursorVisible = Boolean(
    agentOverlayCursorPayload && agentOverlayCursorPayload.hidden !== true,
  );
  const annotationVisible = Boolean(
    agentOverlayAnnotationPayload && agentOverlayAnnotationPayload.graphics.length > 0,
  );
  return cursorVisible || annotationVisible;
}

function agentOverlayStateSnapshot() {
  return {
    cursor: agentOverlayCursorPayload,
    annotation: agentOverlayAnnotationPayload,
  };
}

function hideAgentOverlay() {
  agentOverlayVisible = false;
  if (agentOverlayCoalescer) {
    agentOverlayCoalescer.reset();
  }
  if (agentOverlayWindow && !agentOverlayWindow.isDestroyed()) {
    try {
      agentOverlayWindow.hide();
    } catch {
      // Ignore hide failures; the window remains hidden on creation.
    }
  }
}

function destroyAgentOverlayWindow() {
  if (agentOverlayCoalescer) {
    agentOverlayCoalescer.reset();
  }
  agentOverlayVisible = false;
  agentOverlayShouldShow = false;
  agentOverlayCursorPayload = null;
  agentOverlayAnnotationPayload = null;
  agentOverlayLastCursorSeq = 0;
  agentOverlayLastAnnotationSeq = 0;
  if (!agentOverlayWindow) {
    return;
  }
  const win = agentOverlayWindow;
  agentOverlayWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function pushAgentOverlayState() {
  if (!agentOverlayWindow || agentOverlayWindow.isDestroyed()) {
    return;
  }
  if (!agentOverlayCoalescer) {
    agentOverlayCoalescer = createStatusCoalescer({
      emit: (state) => {
        if (!agentOverlayWindow || agentOverlayWindow.isDestroyed()) {
          return;
        }
        try {
          agentOverlayWindow.webContents.send(AGENT_OVERLAY_STATE_CHANNEL, state);
        } catch {
          // Overlay renderer may be loading or gone.
        }
      },
    });
  }
  agentOverlayCoalescer.push(agentOverlayStateSnapshot());
}

function createAgentOverlayWindow() {
  if (agentOverlayWindow && !agentOverlayWindow.isDestroyed()) {
    return agentOverlayWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }

  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.bounds) {
      bounds = primary.bounds;
    }
  } catch {
    // Fall back to default bounds.
  }

  const win = new BrowserWindow({
    x: bounds.x,
    y: bounds.y,
    width: Math.max(320, bounds.width),
    height: Math.max(240, bounds.height),
    frame: false,
    transparent: true,
    backgroundColor: '#00000000',
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: false,
    show: false,
    hasShadow: false,
    title: 'Agent 覆盖层',
    webPreferences: {
      preload: AGENT_OVERLAY_PRELOAD,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });

  agentOverlayWindow = win;
  agentOverlayVisible = false;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
    win.setFocusable(false);
    win.setIgnoreMouseEvents(true, { forward: false });
  } catch {
    // Best-effort non-protection window flags.
  }
  // Own overlay must never enter WGC/desktop capture frames. Fail closed: if
  // content protection cannot be applied, destroy the window instead of ever
  // showing it.
  if (!protectOwnOverlay(win, 'agent_overlay').ok) {
    agentOverlayWindow = null;
    agentOverlayVisible = false;
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  win.on('closed', () => {
    if (agentOverlayWindow === win) {
      agentOverlayWindow = null;
      agentOverlayVisible = false;
      agentOverlayShouldShow = false;
      if (agentOverlayCoalescer) {
        agentOverlayCoalescer.reset();
      }
    }
  });
  trackWebContentsLoad(win);
  win.loadFile(AGENT_OVERLAY_ENTRY).catch(() => {
    if (agentOverlayWindow === win) {
      destroyAgentOverlayWindow();
    }
  });
  return win;
}

function ensureAgentOverlayVisible() {
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    hideAgentOverlay();
    return;
  }
  const win = createAgentOverlayWindow();
  if (!win) {
    return;
  }
  const present = () => {
    if (
      shuttingDown ||
      !agentOverlayShouldShow ||
      !agentOverlayWindow ||
      agentOverlayWindow !== win ||
      win.isDestroyed()
    ) {
      return;
    }
    try {
      win.setAlwaysOnTop(true, 'floating');
      win.setSkipTaskbar(true);
      win.setFocusable(false);
      win.setIgnoreMouseEvents(true, { forward: false });
      const protection = protectOwnOverlay(win, 'agent_overlay');
      if (!protection.ok) {
        throw new Error(protection.reason || 'content_protection_failed');
      }
      win.showInactive();
      agentOverlayVisible = true;
      if (agentOverlayCoalescer) {
        agentOverlayCoalescer.reset();
      }
      pushAgentOverlayState();
    } catch {
      // Fail closed: never leave a partially shown/unprotected overlay alive.
      agentOverlayShouldShow = false;
      agentOverlayVisible = false;
      if (agentOverlayCoalescer) {
        agentOverlayCoalescer.reset();
      }
      try {
        win.removeAllListeners('closed');
        if (!win.isDestroyed()) {
          win.destroy();
        }
      } catch {
        // Ignore destroy failures after content-protection failure.
      }
      if (agentOverlayWindow === win) {
        agentOverlayWindow = null;
      }
    }
  };
  waitForWebContentsLoad(win, present, () => {
    if (agentOverlayWindow === win) {
      destroyAgentOverlayWindow();
    }
  });
}

function syncAgentOverlayVisibility() {
  agentOverlayShouldShow = agentOverlayShouldBeVisible();
  if (!agentOverlayShouldShow) {
    hideAgentOverlay();
    return;
  }
  if (agentOverlayVisible && agentOverlayWindow && !agentOverlayWindow.isDestroyed()) {
    pushAgentOverlayState();
    return;
  }
  ensureAgentOverlayVisible();
}

function applyAgentCursor(input) {
  const normalized = validateAgentCursorPayload(input);
  if (!normalized) {
    return false;
  }
  if (!shouldAcceptAgentSeq(agentOverlayLastCursorSeq, normalized.seq)) {
    return false;
  }
  agentOverlayLastCursorSeq = normalized.seq;
  agentOverlayCursorPayload = normalized;
  syncAgentOverlayVisibility();
  return true;
}

function applyOverlayAnnotation(input) {
  const normalized = validateOverlayAnnotationPayload(input);
  if (!normalized) {
    return false;
  }
  if (!shouldAcceptAgentSeq(agentOverlayLastAnnotationSeq, normalized.seq)) {
    return false;
  }
  agentOverlayLastAnnotationSeq = normalized.seq;
  agentOverlayAnnotationPayload = normalized;
  syncAgentOverlayVisibility();
  return true;
}

// Stop pill (ui.chrome stop.visible). It is the only mouse-enabled own overlay:
// always-on-top, non-focusable, shown inactive, content-protected fail-closed.
function hideStopPill() {
  if (stopPillWindow && !stopPillWindow.isDestroyed()) {
    try {
      stopPillWindow.webContents.send(STOP_PILL_STATE_CHANNEL, { visible: false });
    } catch {
      // Pill renderer may be loading or gone.
    }
    try {
      stopPillWindow.hide();
    } catch {
      // Ignore hide failures.
    }
  }
}

function destroyStopPillWindow() {
  stopPillRequestPending = false;
  stopPillShouldShow = false;
  if (!stopPillWindow) {
    return;
  }
  const win = stopPillWindow;
  stopPillWindow = null;
  try {
    win.removeAllListeners('closed');
    if (!win.isDestroyed()) {
      win.destroy();
    }
  } catch {
    // Ignore destroy failures during shutdown.
  }
}

function createStopPillWindow() {
  if (stopPillWindow && !stopPillWindow.isDestroyed()) {
    return stopPillWindow;
  }
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    return null;
  }

  let bounds = { x: 0, y: 0, width: 1280, height: 720 };
  try {
    const primary = screen.getPrimaryDisplay();
    if (primary && primary.workArea) {
      bounds = primary.workArea;
    }
  } catch {
    // Fall back to default bounds.
  }
  const width = 168;
  const height = 48;
  const x = Math.max(bounds.x, bounds.x + bounds.width - width - 16);
  // Sits above the capture indicator (260x52 at the bottom-right corner).
  const y = Math.max(bounds.y, bounds.y + bounds.height - height - 16 - 52 - 8);

  const win = new BrowserWindow({
    width,
    height,
    x,
    y,
    frame: false,
    transparent: true,
    backgroundColor: '#00000000',
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    closable: false,
    fullscreenable: false,
    alwaysOnTop: true,
    skipTaskbar: true,
    focusable: false,
    show: false,
    hasShadow: false,
    title: '停止',
    webPreferences: {
      preload: STOP_PILL_PRELOAD,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });

  stopPillWindow = win;
  try {
    win.setAlwaysOnTop(true, 'floating');
    win.setSkipTaskbar(true);
    win.setMenuBarVisibility(false);
    win.setFocusable(false);
    // Deliberately mouse-enabled: this is the one clickable chrome surface.
  } catch {
    // Best-effort non-protection window flags.
  }
  if (!protectOwnOverlay(win, 'stop_pill').ok) {
    stopPillWindow = null;
    try {
      win.destroy();
    } catch {
      // Ignore destroy failures after content-protection failure.
    }
    return null;
  }
  win.on('closed', () => {
    if (stopPillWindow === win) {
      stopPillWindow = null;
      stopPillShouldShow = false;
      stopPillRequestPending = false;
    }
  });
  trackWebContentsLoad(win);
  win.loadFile(STOP_PILL_ENTRY).catch(() => {
    if (stopPillWindow === win) {
      destroyStopPillWindow();
    }
  });
  return win;
}

function ensureStopPillVisible() {
  if (shuttingDown || !mainWindow || mainWindow.isDestroyed()) {
    hideStopPill();
    return;
  }
  const win = createStopPillWindow();
  if (!win) {
    return;
  }
  const present = () => {
    if (
      shuttingDown ||
      !stopPillShouldShow ||
      !stopPillWindow ||
      stopPillWindow !== win ||
      win.isDestroyed()
    ) {
      return;
    }
    try {
      win.setAlwaysOnTop(true, 'floating');
      win.setSkipTaskbar(true);
      win.setFocusable(false);
      const protection = protectOwnOverlay(win, 'stop_pill');
      if (!protection.ok) {
        throw new Error(protection.reason || 'content_protection_failed');
      }
      win.showInactive();
      // Keep the clickable pill above the agent overlay without focusing it.
      try {
        win.moveTop();
      } catch {
        // moveTop is best-effort.
      }
      try {
        win.webContents.send(STOP_PILL_STATE_CHANNEL, { visible: true });
      } catch {
        // Pill renderer may be loading; the UI still works.
      }
    } catch {
      // Fail closed: never show an unprotected pill.
      stopPillShouldShow = false;
      destroyStopPillWindow();
    }
  };
  waitForWebContentsLoad(win, present, () => {
    if (stopPillWindow === win) {
      destroyStopPillWindow();
    }
  });
}

function applyUiChrome(input) {
  const normalized = validateUiChromePayload(input);
  if (!normalized) {
    return false;
  }
  stopPillShouldShow = normalized.stop.visible;
  if (stopPillShouldShow) {
    ensureStopPillVisible();
  } else {
    hideStopPill();
    // ui.chrome stop=false means runtime capture is no longer active (media
    // stopped, interrupted or session ended); the safety indicator must not
    // linger after capture stops.
    updateCaptureIndicator(false);
  }
  return true;
}

function boundedStopError(value) {
  return typeof value === 'string' && /^[a-z_]{1,32}$/.test(value) ? value : 'unavailable';
}

async function sendUiStopRequest(attempt) {
  if (!isUiAttemptCurrent(attempt)) {
    return { ok: false, error: 'unavailable' };
  }
  return sendPipeRequest(attempt, {
    allowedMethods: UI_REQUEST_METHODS,
    method: 'ui.stop',
    params: { version: 1 },
    validate: validateUiStopResult,
    timeoutMs: UI_STOP_TIMEOUT_MS,
  });
}

function registerAgentOverlayHandlers() {
  if (agentOverlayHandlersRegistered) {
    return;
  }
  agentOverlayHandlersRegistered = true;

  ipcMain.handle(AGENT_OVERLAY_GET_CHANNEL, (event) => {
    if (
      !agentOverlayWindow ||
      agentOverlayWindow.isDestroyed() ||
      event.senderFrame !== agentOverlayWindow.webContents.mainFrame
    ) {
      throw new Error('Agent overlay read did not come from the agent overlay window.');
    }
    return agentOverlayStateSnapshot();
  });
}

function registerStopPillHandlers() {
  if (stopPillHandlersRegistered) {
    return;
  }
  stopPillHandlersRegistered = true;

  ipcMain.handle(STOP_PILL_STOP_CHANNEL, async (event, payload) => {
    if (
      !stopPillWindow ||
      stopPillWindow.isDestroyed() ||
      event.senderFrame !== stopPillWindow.webContents.mainFrame
    ) {
      return { ok: false, error: 'forbidden' };
    }
    const params = validateUiStopParams(payload);
    if (!params) {
      return { ok: false, error: 'invalid_payload' };
    }
    if (stopPillRequestPending) {
      return { ok: false, error: 'pending' };
    }
    stopPillRequestPending = true;
    let response;
    try {
      response = await sendUiStopRequest(roleStates.ui.attempt);
    } finally {
      stopPillRequestPending = false;
    }
    if (!response || response.ok !== true) {
      return {
        ok: false,
        error: boundedStopError(response && response.error),
      };
    }
    // Hide only after the runtime accepted the stop request.
    stopPillShouldShow = false;
    hideStopPill();
    // In daily mode the stop pill must also stop the active agent turn so the
    // model status overlay clears; tearing down the host also resets capture
    // state so the next task starts with a fresh session/media startup.
    if (DAILY_ENABLED && dailyController) {
      await stopDailyHostForUser('stop-pill');
    }
    return { ok: true };
  });
}

function updateMainWindowTitle(streaming) {
  if (!mainWindow || mainWindow.isDestroyed()) {
    return;
  }
  try {
    if (streaming) {
      mainWindow.setTitle(`${BASE_WINDOW_TITLE} — 正在采集主显示器`);
    } else {
      mainWindow.setTitle(BASE_WINDOW_TITLE);
    }
  } catch {
    // Ignore title update failures.
  }
}

function hardenWebContents(contents) {
  contents.on('will-navigate', (event) => {
    event.preventDefault();
  });

  contents.on('will-redirect', (event) => {
    event.preventDefault();
  });

  contents.on('will-attach-webview', (event) => {
    event.preventDefault();
  });

  contents.setWindowOpenHandler(() => ({ action: 'deny' }));
}

function registerStatusHandler() {
  if (statusHandlerRegistered) {
    return;
  }

  statusHandlerRegistered = true;
  ipcMain.handle(STATUS_CHANNEL, async (event) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Status request did not come from the reference-host renderer.');
    }

    let runtimeStateValue = null;
    const attempt = getAuthenticatedControllerAttempt();
    if (attempt) {
      const response = await sendPipeRequest(attempt, {
        allowedMethods: CONTROLLER_REQUEST_METHODS,
        method: 'runtime.state',
        params: {},
        validate: validateRuntimeStateResult,
        timeoutMs: RUNTIME_STATE_TIMEOUT_MS,
      });
      if (response.ok) {
        runtimeStateValue = response.value;
        trustedRuntimeState = response.value;
        publishStatusCardSnapshot();
      }
    }

    return buildStatusSnapshot(runtimeStateValue);
  });
}

function registerSignalingHandler() {
  if (signalingHandlerRegistered) {
    return;
  }

  signalingHandlerRegistered = true;
  ipcMain.handle(WEBRTC_CREATE_OFFER_CHANNEL, async (event, offerSdp) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('WebRTC offer request did not come from the reference-host renderer.');
    }

    if (!validateOfferSdp(offerSdp)) {
      return { ok: false, error: SIGNALING_ERROR.invalidOffer };
    }

    const attempt = getAuthenticatedControllerAttempt();
    if (!attempt) {
      return { ok: false, error: SIGNALING_ERROR.unavailable };
    }

    return sendCreateOfferRequest(attempt, offerSdp);
  });

  ipcMain.handle(WEBRTC_CLOSE_CHANNEL, async (event, connectionId) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('WebRTC close request did not come from the reference-host renderer.');
    }
    if (
      typeof connectionId !== 'string' ||
      connectionId.length === 0 ||
      connectionId.length > MAX_CONNECTION_ID_CHARS ||
      /[\u0000-\u001f\u007f]/.test(connectionId)
    ) {
      return { ok: false, error: 'invalid_connection' };
    }

    const attempt = getAuthenticatedControllerAttempt();
    if (!attempt) {
      return { ok: false, error: SIGNALING_ERROR.unavailable };
    }

    const response = await sendPipeRequest(attempt, {
      allowedMethods: CONTROLLER_REQUEST_METHODS,
      method: 'webrtc.close',
      params: { connectionId },
      validate: validateWebrtcCloseResult,
      timeoutMs: SIGNALING_REQUEST_TIMEOUT_MS,
    });
    if (response.ok) {
      return { ok: true };
    }
    if (response.error === 'timeout') {
      return { ok: false, error: SIGNALING_ERROR.timeout };
    }
    if (response.error === 'unavailable') {
      return { ok: false, error: SIGNALING_ERROR.unavailable };
    }
    return { ok: false, error: SIGNALING_ERROR.rejected };
  });
}

function registerMediaStateHandler() {
  if (mediaReportHandlerRegistered) {
    return;
  }
  mediaReportHandlerRegistered = true;
  ipcMain.handle(MEDIA_STATE_REPORT_CHANNEL, (event, payload) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Media state report did not come from the reference-host renderer.');
    }
    const state = isPlainObject(payload) && typeof payload.state === 'string' ? payload.state : null;
    if (!state || !MEDIA_REPORT_STATES.has(state)) {
      return { ok: false, error: 'invalid_media_state' };
    }

    // Pre-create/protect the hidden status card before capture starting is
    // reflected as active state, so a card shown during capture is already
    // excluded rather than lazily painted into WGC frames.
    if ((state === 'starting' || state === 'streaming') && !isCaptureActive()) {
      prepareStatusCardBeforeCapture();
    }
    reportedMediaState = state;
    const streaming = state === 'streaming';
    if (state === 'starting') {
      // A session that already granted capture may restart capture without
      // another consent dialog; keep or show the indicator before WGC starts.
      if (captureGrantApproved) {
        updateCaptureIndicator(true);
      }
    } else if (state === 'streaming') {
      updateCaptureIndicator(true);
    } else if (state === 'stopped' || state === 'degraded') {
      updateCaptureIndicator(false);
    }
    updateMainWindowTitle(streaming);
    notifyStatusChanged();
    return { ok: true, state };
  });
  ipcMain.handle(PREPARE_CAPTURE_INDICATOR_CHANNEL, async (event, payload) => {
    if (!mainWindow || event.senderFrame !== mainWindow.webContents.mainFrame) {
      throw new Error('Capture indicator preparation did not come from the reference-host renderer.');
    }
    const sessionId = isPlainObject(payload) && isSafeIdString(payload.sessionId) ? payload.sessionId : null;
    const epoch = isPlainObject(payload) && Number.isSafeInteger(payload.epoch) && payload.epoch > 0 ? payload.epoch : null;
    if (!sessionId || !epoch) {
      destroyIndicatorWindow();
      return { ok: false, error: 'invalid_session' };
    }
    if (captureGrantApproved && (captureGrantSessionId !== sessionId || captureGrantEpoch !== epoch)) {
      captureGrantApproved = false;
      captureGrantSessionId = '';
      captureGrantEpoch = 0;
    }
    if (captureGrantApproved) {
      const shown = await ensureCaptureIndicatorVisible();
      return {
        ok: true,
        shown: Boolean(shown),
        grantApproved: true,
        exclusionStatus: statusCardExclusionStatus,
      };
    }
    prepareStatusCardBeforeCapture();
    if (!createCaptureIndicatorWindow()) {
      return { ok: false, error: 'indicator_unavailable' };
    }
    return { ok: true, shown: false, grantApproved: false };
  });
}

function handleDailyControllerEvent(payload) {
  if (!payload || typeof payload !== 'object') {
    return;
  }
  appendDailyHostLog(payload);
  if (!mainWindow || mainWindow.isDestroyed()) {
    return;
  }
  if (payload.kind === 'host-exit') {
    dailyVoicePermissionGranted = false;
    // A dead/stopped host cannot keep driving overlays or capture; clear
    // model status, stop pill and capture indicator so nothing lingers.
    resetLlmStatusOverlayState();
    resetLlmMessageOverlayState();
    hideStopPill();
    updateCaptureIndicator(false);
  }
  try {
    mainWindow.webContents.send(DAILY_EVENT_CHANNEL, payload);
  } catch {
    // Renderer may be loading or gone.
  }
}

let dailyHostLogWriteChain = Promise.resolve();

function appendDailyHostLog(payload) {
  const logDir =
    typeof process.env.OCU_DAILY_LOG_DIR === 'string' ? process.env.OCU_DAILY_LOG_DIR.trim() : '';
  if (!logDir || !DAILY_ENABLED) {
    return;
  }
  let line = '';
  if (payload.kind === 'event') {
    line = `event ${typeof payload.text === 'string' ? payload.text : ''}`;
  } else if (payload.kind === 'result') {
    const result = payload.result && typeof payload.result === 'object' ? payload.result : {};
    let usage = '';
    let metrics = '';
    try {
      usage = JSON.stringify(result.usage ?? null);
      metrics = JSON.stringify(result.metrics ?? null);
    } catch {
      usage = '';
      metrics = '';
    }
    line = `result ok=${result.ok === true} code=${typeof result.errorCode === 'string' ? result.errorCode : ''} message=${typeof result.errorMessage === 'string' ? result.errorMessage : ''} state=${typeof result.state === 'string' ? result.state : ''} turnStatus=${typeof result.turnStatus === 'string' ? result.turnStatus : ''} usage=${usage} metrics=${metrics}`;
  } else if (payload.kind === 'error') {
    line = `error code=${typeof payload.errorCode === 'string' ? payload.errorCode : ''} message=${typeof payload.message === 'string' ? payload.message : ''}`;
  } else if (payload.kind === 'task-closed-without-result') {
    line = `task-closed-without-result source=${normalizeTaskClosedSource(payload.source)}`;
  } else if (payload.kind === 'host-exit') {
    line = `host-exit code=${payload.code ?? ''} signal=${payload.signal ?? ''} message=${typeof payload.message === 'string' ? payload.message : ''}`;
  } else if (payload.kind === 'capabilities') {
    line = `capabilities ${JSON.stringify(payload.capabilities ?? null)}`;
  } else if (payload.kind === 'realtime-event') {
    const event = payload.event && typeof payload.event === 'object' ? payload.event : {};
    line = `realtime-event kind=${typeof event.kind === 'string' ? event.kind : ''} errorCode=${typeof event.errorCode === 'string' ? event.errorCode : ''}`;
  } else {
    return;
  }
  const bounded = sanitizeBoundedText(line, 4000);
  if (!bounded) {
    return;
  }
  const entry = `${new Date().toISOString()} ${bounded}\n`;
  // Serialize appends so rapid host events (provider/action/result lines) keep
  // their emission order in daily-host.log instead of racing.
  dailyHostLogWriteChain = dailyHostLogWriteChain
    .then(() => fs.appendFile(path.join(logDir, 'daily-host.log'), entry, 'utf8'))
    .catch(() => {
      // Diagnostic logging is best-effort and must never affect the daily UI.
    });
}

function isMainWindowRenderer(webContents) {
  return Boolean(
    mainWindow &&
      !mainWindow.isDestroyed() &&
      webContents &&
      webContents === mainWindow.webContents,
  );
}

function isMicrophoneOnlyMediaDetails(details, allowMissingMediaType) {
  if (!details || typeof details !== 'object') {
    return allowMissingMediaType === true;
  }
  if (Array.isArray(details.mediaTypes)) {
    return (
      details.mediaTypes.length > 0 &&
      details.mediaTypes.every((mediaType) => mediaType === 'audio')
    );
  }
  if (typeof details.mediaType === 'string') {
    return details.mediaType === 'audio';
  }
  return allowMissingMediaType === true;
}

// Microphone permission is granted only while daily mode is active, the
// explicit voice-start handler granted it, and the requester is the main
// reference-host renderer asking for audio capture only (never video).
function isDailyMicrophonePermissionAllowed(webContents, permission, details, allowMissingMediaType) {
  return Boolean(
    DAILY_ENABLED &&
      dailyVoicePermissionGranted &&
      permission === 'media' &&
      isMainWindowRenderer(webContents) &&
      isMicrophoneOnlyMediaDetails(details, allowMissingMediaType),
  );
}

function dailySettingsFilePath() {
  return path.join(app.getPath('userData'), 'daily-settings.json');
}

async function loadDailySettings() {
  if (dailySettingsLoaded) {
    return;
  }
  dailySettingsLoaded = true;
  const envSafetyGuards = envDailySafetyGuards();
  if (envSafetyGuards !== null) {
    dailySettings = { ...dailySettings, safetyGuards: envSafetyGuards };
  }
  try {
    const raw = await fs.readFile(dailySettingsFilePath(), 'utf8');
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const validated = validateDailyModelId(parsed.model);
      dailySettings = {
        model: validated.ok ? validated.model : '',
        reasoning: normalizeDailyReasoning(parsed.reasoning),
        reasoningLog: normalizeDailyReasoningLog(parsed.reasoningLog),
        nativeInput: normalizeDailyNativeInput(parsed.nativeInput),
        safetyGuards: normalizeDailySafetyGuards(parsed.safetyGuards),
        appShortcuts: normalizeDailyAppShortcuts(parsed.appShortcuts),
      };
    }
  } catch {
    // Missing/invalid settings file falls back to env/default settings.
  }
}

// Single validated writer for daily-settings.json. The saved model stays
// optional and independent of any env override; saving reasoning alone must
// never persist an env-derived model into the user's settings file.
async function saveDailySettings(nextSettings = {}) {
  const input =
    nextSettings && typeof nextSettings === 'object' && !Array.isArray(nextSettings)
      ? nextSettings
      : {};
  let nextModel = dailySettings.model;
  let nextReasoning = normalizeDailyReasoning(dailySettings.reasoning);
  let nextReasoningLog = normalizeDailyReasoningLog(dailySettings.reasoningLog);
  let nextNativeInput = normalizeDailyNativeInput(dailySettings.nativeInput);
  let nextAppShortcuts = normalizeDailyAppShortcuts(dailySettings.appShortcuts);
  if (input.model !== undefined) {
    const validatedModel = validateDailyModelId(input.model);
    if (!validatedModel.ok) {
      return validatedModel;
    }
    nextModel = validatedModel.model;
  }
  if (input.reasoning !== undefined) {
    const validatedReasoning = validateDailyReasoning(input.reasoning);
    if (!validatedReasoning.ok) {
      return validatedReasoning;
    }
    nextReasoning = validatedReasoning.reasoning;
  }
  if (input.reasoningLog !== undefined) {
    const validatedReasoningLog = validateDailyReasoningLog(input.reasoningLog);
    if (!validatedReasoningLog.ok) {
      return validatedReasoningLog;
    }
    nextReasoningLog = validatedReasoningLog.reasoningLog;
  }
  const payload = { version: 1 };
  if (nextModel) {
    payload.model = nextModel;
  }
  payload.reasoning = nextReasoning;
  payload.reasoningLog = nextReasoningLog;
  if (input.nativeInput !== undefined) {
    const validatedNativeInput = validateDailyNativeInput(input.nativeInput);
    if (!validatedNativeInput.ok) {
      return validatedNativeInput;
    }
    nextNativeInput = validatedNativeInput.nativeInput;
  }
  if (input.appShortcuts !== undefined) {
    const validatedAppShortcuts = validateDailyAppShortcuts(input.appShortcuts);
    if (!validatedAppShortcuts.ok) {
      return validatedAppShortcuts;
    }
    nextAppShortcuts = validatedAppShortcuts.appShortcuts;
  }
  payload.nativeInput = nextNativeInput;
  payload.appShortcuts = nextAppShortcuts;
  let nextSafetyGuards = normalizeDailySafetyGuards(dailySettings.safetyGuards);
  if (input.safetyGuards !== undefined) {
    const validatedSafetyGuards = validateDailySafetyGuards(input.safetyGuards);
    if (!validatedSafetyGuards.ok) {
      return validatedSafetyGuards;
    }
    nextSafetyGuards = validatedSafetyGuards.safetyGuards;
  }
  payload.safetyGuards = nextSafetyGuards;
  const target = dailySettingsFilePath();
  await fs.mkdir(path.dirname(target), { recursive: true });
  await fs.writeFile(target, `${JSON.stringify(payload, null, 2)}\n`, {
    encoding: 'utf8',
    mode: 0o600,
  });
  dailySettings = {
    model: nextModel,
    reasoning: nextReasoning,
    reasoningLog: nextReasoningLog,
    nativeInput: nextNativeInput,
    appShortcuts: nextAppShortcuts,
    safetyGuards: nextSafetyGuards,
  };
  return {
    ok: true,
    model: nextModel,
    reasoning: nextReasoning,
    reasoningLog: nextReasoningLog,
    nativeInput: nextNativeInput,
    appShortcuts: nextAppShortcuts,
    safetyGuards: nextSafetyGuards,
  };
}

function effectiveDailyModel() {
  if (dailyModelOverride) {
    return dailyModelOverride;
  }
  const envModel =
    typeof process.env.OCU_DAILY_MODEL === 'string' ? process.env.OCU_DAILY_MODEL.trim() : '';
  if (envModel) {
    const validated = validateDailyModelId(envModel);
    if (validated.ok) {
      return validated.model;
    }
  }
  if (dailySettings.model) {
    return dailySettings.model;
  }
  return DEFAULT_DAILY_MODEL;
}

function envDailyReasoningEffort() {
  const raw =
    typeof process.env.OCU_DAILY_REASONING_EFFORT === 'string'
      ? process.env.OCU_DAILY_REASONING_EFFORT.trim().toLowerCase()
      : '';
  if (raw === 'none' || raw === 'low' || raw === 'high' || raw === 'max') {
    return raw;
  }
  return '';
}

// Effective reasoning effort requested for the host: explicit env efforts
// (none/low/high/max) are preserved until the user overrides the toggle in
// this session; enabled with no explicit effort passes no flag.
function effectiveDailyReasoningEffort() {
  if (typeof dailyReasoningOverride === 'boolean') {
    return dailyReasoningOverride ? '' : DAILY_REASONING_EFFORT_DISABLED;
  }
  const envEffort = envDailyReasoningEffort();
  if (envEffort) {
    return envEffort;
  }
  const savedReasoning =
    typeof dailySettings.reasoning === 'boolean'
      ? dailySettings.reasoning
      : DEFAULT_DAILY_REASONING;
  return savedReasoning ? '' : DAILY_REASONING_EFFORT_DISABLED;
}

function effectiveDailyReasoning() {
  return effectiveDailyReasoningEffort() !== DAILY_REASONING_EFFORT_DISABLED;
}

// Local-only opt-in sidecar logging; defaults off and requires a fresh idle
// host restart to take effect.
function effectiveDailyReasoningLog() {
  return normalizeDailyReasoningLog(dailySettings.reasoningLog);
}

function envDailySafetyGuards() {
  const raw =
    typeof process.env.OCU_DAILY_SAFETY_GUARDS === 'string'
      ? process.env.OCU_DAILY_SAFETY_GUARDS.trim()
      : '';
  if (raw === '1') {
    return true;
  }
  if (raw === '0') {
    return false;
  }
  return null;
}

// Master safety-guards switch: defaults ON. Before settings load, fall back to
// the launcher-provided env value so UI dialogs never rely on a stale default.
function effectiveDailySafetyGuards() {
  if (!dailySettingsLoaded) {
    const envValue = envDailySafetyGuards();
    return envValue === null ? DEFAULT_DAILY_SAFETY_GUARDS : envValue;
  }
  return normalizeDailySafetyGuards(dailySettings.safetyGuards);
}

function envDailyNativeInput() {
  const raw =
    typeof process.env.OCU_DAILY_NATIVE_INPUT === 'string'
      ? process.env.OCU_DAILY_NATIVE_INPUT.trim()
      : '';
  if (raw === '1') {
    return true;
  }
  if (raw === '0') {
    return false;
  }
  return null;
}

function effectiveDailyNativeInput() {
  if (typeof dailyNativeInputOverride === 'boolean') {
    return dailyNativeInputOverride;
  }
  const envValue = envDailyNativeInput();
  if (envValue !== null) {
    return envValue;
  }
  return normalizeDailyNativeInput(dailySettings.nativeInput);
}

function buildDailyControllerEnv() {
  const env = {
    ...process.env,
    OCU_DAILY_MODEL: effectiveDailyModel(),
    OCU_DAILY_REASONING_EFFORT: effectiveDailyReasoningEffort(),
    OCU_DAILY_REASONING_LOG: effectiveDailyReasoningLog() ? '1' : '0',
    OCU_DAILY_SAFETY_GUARDS: effectiveDailySafetyGuards() ? '1' : '0',
  };
  const nativeInput = effectiveDailyNativeInput();
  const envNativeInput = envDailyNativeInput();
  if (
    typeof dailyNativeInputOverride === 'boolean' ||
    nativeInput === false ||
    envNativeInput !== null
  ) {
    env.OCU_DAILY_NATIVE_INPUT = nativeInput ? '1' : '0';
  } else {
    // Leave unset so the host keeps native default for interactive text but
    // still skips --native-input for pinned automated/realtime modes.
    delete env.OCU_DAILY_NATIVE_INPUT;
  }
  const savedAppShortcuts = normalizeDailyAppShortcuts(dailySettings.appShortcuts);
  if (savedAppShortcuts.length > 0) {
    const baseInstructions =
      typeof process.env.OCU_DAILY_INSTRUCTIONS === 'string'
        ? process.env.OCU_DAILY_INSTRUCTIONS
        : '';
    const composed = composeDailyInstructions(baseInstructions, savedAppShortcuts);
    if (composed.ok && composed.instructions.length > 0) {
      // Keep existing OCU_DAILY_INSTRUCTIONS and append the delimited launch
      // rules block only when it fits the host argument budget.
      env.OCU_DAILY_INSTRUCTIONS = composed.instructions;
    }
  }
  return env;
}

function buildDailySettingsSnapshot() {
  const envModel =
    typeof process.env.OCU_DAILY_MODEL === 'string' ? process.env.OCU_DAILY_MODEL.trim() : '';
  const envOverride = Boolean(envModel && !dailyModelOverride);
  const nativeInputEnvOverride = Boolean(
    envDailyNativeInput() !== null && typeof dailyNativeInputOverride !== 'boolean',
  );
  const controllerEnv = buildDailyControllerEnv();
  const hostNativeMode = resolveDailyNativeInputMode(controllerEnv);
  const rawFramePush =
    typeof controllerEnv.OCU_DAILY_FRAME_PUSH === 'string'
      ? controllerEnv.OCU_DAILY_FRAME_PUSH.trim().toLowerCase()
      : '';
  const savedAppShortcuts = normalizeDailyAppShortcuts(dailySettings.appShortcuts);
  return {
    enabled: DAILY_ENABLED,
    model: effectiveDailyModel(),
    savedModel: dailySettings.model,
    defaultModel: DEFAULT_DAILY_MODEL,
    models: DAILY_MODEL_OPTIONS.map((item) => ({ id: item.id, label: item.label })),
    envOverride,
    reasoning: effectiveDailyReasoning(),
    reasoningEffort: effectiveDailyReasoningEffort(),
    savedReasoning: normalizeDailyReasoning(dailySettings.reasoning),
    defaultReasoning: DEFAULT_DAILY_REASONING,
    reasoningLog: effectiveDailyReasoningLog(),
    savedReasoningLog: normalizeDailyReasoningLog(dailySettings.reasoningLog),
    defaultReasoningLog: DEFAULT_DAILY_REASONING_LOG,
    reasoningLogNote: 'sensitive-local-debug-log',
    safetyGuards: effectiveDailySafetyGuards(),
    savedSafetyGuards: normalizeDailySafetyGuards(dailySettings.safetyGuards),
    defaultSafetyGuards: DEFAULT_DAILY_SAFETY_GUARDS,
    nativeInput: effectiveDailyNativeInput(),
    savedNativeInput: normalizeDailyNativeInput(dailySettings.nativeInput),
    defaultNativeInput: DEFAULT_DAILY_NATIVE_INPUT,
    observeAcceleration: !effectiveDailyNativeInput(),
    savedObserveAcceleration: !normalizeDailyNativeInput(dailySettings.nativeInput),
    nativeInputEnvOverride,
    effectiveNativeInput: hostNativeMode.nativeInput,
    nativeInputIncompatible:
      hostNativeMode.reason === 'pinned-window' || hostNativeMode.reason === 'realtime',
    nativeInputSkipReason: hostNativeMode.nativeInput ? '' : hostNativeMode.reason,
    nativeInputFramePushUpgraded: Boolean(
      hostNativeMode.nativeInput && rawFramePush === 'off',
    ),
    appShortcuts: savedAppShortcuts,
    appShortcutLimits: {
      maxRules: MAX_DAILY_APP_SHORTCUTS,
      maxAppChars: MAX_DAILY_APP_NAME_CHARS,
      maxChordChars: MAX_DAILY_SHORTCUT_CHORD_CHARS,
      maxNoteChars: MAX_DAILY_APP_SHORTCUT_NOTE_CHARS,
      maxInstructionsChars: MAX_DAILY_INSTRUCTIONS_CHARS,
    },
  };
}

function getDailyController() {
  if (!DAILY_ENABLED) {
    return null;
  }
  if (!dailyController) {
    dailyController = createDailyHostController({
      env: buildDailyControllerEnv(),
      onEvent: handleDailyControllerEvent,
    });
  }
  return dailyController;
}

function buildDailyStateSnapshot() {
  if (!DAILY_ENABLED) {
    return {
      enabled: false,
      hostStarted: false,
      state: 'idle',
      capabilities: null,
      lastError: null,
    };
  }
  if (!dailyController) {
    return {
      enabled: true,
      hostStarted: false,
      state: 'idle',
      capabilities: null,
      lastError: null,
    };
  }
  const snapshot = dailyController.getState();
  return {
    enabled: true,
    hostStarted: snapshot.hostStarted,
    state: snapshot.state,
    capabilities: snapshot.capabilities,
    lastError: snapshot.lastError,
  };
}

function shutdownDailyHost() {
  dailyVoicePermissionGranted = false;
  if (!dailyController) {
    return;
  }
  const controller = dailyController;
  dailyController = null;
  try {
    controller.shutdown();
  } catch {
    // Ignore shutdown failures; never kill unrelated processes.
  }
}

// Explicit user stop in daily text mode: tear down the host, wait (bounded)
// for the process to exit so runtime session cleanup finishes before the next
// task can start, then synthesize the same host-exit event a crashed/exited
// child would emit so renderer state, model status overlay, stop pill and
// capture indicator all reset.
async function stopDailyHostForUser(source = 'teardown') {
  const controller = dailyController;
  if (!controller) {
    return false;
  }
  const closureSource = normalizeTaskClosedSource(source);
  dailyController = null;
  dailyVoicePermissionGranted = false;
  let exited = true;
  try {
    if (typeof controller.shutdownAndWait === 'function') {
      exited = await controller.shutdownAndWait(undefined, closureSource);
    } else {
      controller.shutdown(closureSource);
    }
  } catch {
    try {
      controller.shutdown(closureSource);
    } catch {
      // Ignore shutdown failures; never kill unrelated processes.
    }
  }
  handleDailyControllerEvent({
    kind: 'host-exit',
    code: exited ? 0 : null,
    signal: null,
    message: exited ? '' : 'daily/host-stop-timeout',
  });
  return true;
}

function registerDailyHandlers() {
  if (dailyHandlersRegistered) {
    return;
  }
  dailyHandlersRegistered = true;

  ipcMain.handle(DAILY_GET_STATE_CHANNEL, (event) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily state request did not come from the reference-host renderer.');
    }
    return buildDailyStateSnapshot();
  });

  ipcMain.handle(DAILY_GET_SETTINGS_CHANNEL, async (event) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily settings request did not come from the reference-host renderer.');
    }
    await loadDailySettings();
    return buildDailySettingsSnapshot();
  });

  ipcMain.handle(DAILY_SET_MODEL_CHANNEL, async (event, rawModel) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily model setting did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    await loadDailySettings();
    const validated = validateDailyModelId(rawModel);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    const controller = dailyController;
    if (controller && controller.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const previousModel = effectiveDailyModel();
    try {
      const saved = await saveDailySettings({ model: validated.model });
      if (!saved.ok) {
        return { ok: false, error: saved.error };
      }
    } catch {
      return { ok: false, error: 'daily/settings-write-failed' };
    }
    dailyModelOverride = validated.model;
    const changed = previousModel !== validated.model;
    if (changed && controller) {
      // Tear down the idle host so the next task lazily starts a fresh host
      // with the newly selected model (and its own session/media startup).
      await stopDailyHostForUser();
    }
    return { ok: true, changed, ...buildDailySettingsSnapshot() };
  });

  ipcMain.handle(DAILY_SET_REASONING_CHANNEL, async (event, rawReasoning) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily reasoning setting did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    await loadDailySettings();
    const validated = validateDailyReasoning(rawReasoning);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    const controller = dailyController;
    if (controller && controller.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const previousReasoning = effectiveDailyReasoning();
    try {
      const saved = await saveDailySettings({ reasoning: validated.reasoning });
      if (!saved.ok) {
        return { ok: false, error: saved.error };
      }
    } catch {
      return { ok: false, error: 'daily/settings-write-failed' };
    }
    dailyReasoningOverride = validated.reasoning;
    const changed = previousReasoning !== validated.reasoning;
    if (changed && controller) {
      // Tear down the idle host so the next task lazily starts a fresh host
      // with the updated --reasoning-effort flag.
      await stopDailyHostForUser();
    }
    return { ok: true, changed, ...buildDailySettingsSnapshot() };
  });

  ipcMain.handle(DAILY_SET_REASONING_LOG_CHANNEL, async (event, rawReasoningLog) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily reasoning log setting did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    await loadDailySettings();
    const validated = validateDailyReasoningLog(rawReasoningLog);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    const controller = dailyController;
    if (controller && controller.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const previousReasoningLog = effectiveDailyReasoningLog();
    try {
      const saved = await saveDailySettings({ reasoningLog: validated.reasoningLog });
      if (!saved.ok) {
        return { ok: false, error: saved.error };
      }
    } catch {
      return { ok: false, error: 'daily/settings-write-failed' };
    }
    const changed = previousReasoningLog !== validated.reasoningLog;
    if (changed && controller) {
      // Tear down the idle host so the next task lazily starts a fresh host
      // with or without --reasoning-log.
      await stopDailyHostForUser();
    }
    return { ok: true, changed, ...buildDailySettingsSnapshot() };
  });

  ipcMain.handle(DAILY_SET_NATIVE_INPUT_CHANNEL, async (event, rawNativeInput) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily native input setting did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    await loadDailySettings();
    const validated = validateDailyNativeInput(rawNativeInput);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    const controller = dailyController;
    if (controller && controller.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const previousNativeInput = effectiveDailyNativeInput();
    try {
      const saved = await saveDailySettings({ nativeInput: validated.nativeInput });
      if (!saved.ok) {
        return { ok: false, error: saved.error };
      }
    } catch {
      return { ok: false, error: 'daily/settings-write-failed' };
    }
    dailyNativeInputOverride = validated.nativeInput;
    const changed = previousNativeInput !== validated.nativeInput;
    if (changed && controller) {
      // Tear down the idle host so the next task lazily starts a fresh host
      // with or without --native-input.
      await stopDailyHostForUser();
    }
    return { ok: true, changed, ...buildDailySettingsSnapshot() };
  });

  ipcMain.handle(DAILY_SET_APP_SHORTCUTS_CHANNEL, async (event, rawAppShortcuts) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily app shortcuts setting did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    await loadDailySettings();
    const validated = validateDailyAppShortcuts(rawAppShortcuts);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    const controller = dailyController;
    if (controller && controller.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const baseInstructions =
      typeof process.env.OCU_DAILY_INSTRUCTIONS === 'string'
        ? process.env.OCU_DAILY_INSTRUCTIONS
        : '';
    const composed = composeDailyInstructions(baseInstructions, validated.appShortcuts);
    if (!composed.ok) {
      return { ok: false, error: composed.error };
    }
    const previous = JSON.stringify(normalizeDailyAppShortcuts(dailySettings.appShortcuts));
    const next = JSON.stringify(validated.appShortcuts);
    try {
      const saved = await saveDailySettings({ appShortcuts: validated.appShortcuts });
      if (!saved.ok) {
        return { ok: false, error: saved.error };
      }
    } catch {
      return { ok: false, error: 'daily/settings-write-failed' };
    }
    const changed = previous !== next;
    if (changed && controller) {
      // Tear down the idle host so the next task lazily starts a fresh host
      // with the updated --instructions launch rules block.
      await stopDailyHostForUser();
    }
    return { ok: true, changed, ...buildDailySettingsSnapshot() };
  });

  ipcMain.handle(DAILY_SET_SAFETY_GUARDS_CHANNEL, async (event, rawSafetyGuards) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily safety guards setting did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    await loadDailySettings();
    const validated = validateDailySafetyGuards(rawSafetyGuards);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    const controller = dailyController;
    if (controller && controller.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const previousSafetyGuards = effectiveDailySafetyGuards();
    try {
      const saved = await saveDailySettings({ safetyGuards: validated.safetyGuards });
      if (!saved.ok) {
        return { ok: false, error: saved.error };
      }
    } catch {
      return { ok: false, error: 'daily/settings-write-failed' };
    }
    const changed = previousSafetyGuards !== effectiveDailySafetyGuards();
    if (changed && controller) {
      // Tear down the idle host so the next task lazily starts a fresh host
      // with or without --safety-guards=false.
      await stopDailyHostForUser();
    }
    void syncSafetyGuardsToRuntime().catch(() => {
      safetyGuardsRuntimeSynced = false;
    });
    return { ok: true, changed, ...buildDailySettingsSnapshot() };
  });

  ipcMain.handle(DAILY_SUBMIT_CHANNEL, async (event, taskText) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily task submission did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    const validated = validateDailyTaskText(taskText);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    return getDailyController().submit(validated.text);
  });

  ipcMain.handle(DAILY_CANCEL_CHANNEL, async (event) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily cancel request did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    const controller = dailyController;
    if (!controller) {
      return { ok: false, error: 'daily/host-not-started' };
    }
    const capabilities = controller.capabilities;
    const realtime = Boolean(capabilities && capabilities.realtime === true);
    if (realtime) {
      // Realtime sessions keep media/audio alive; cancel only the active
      // response/task.
      return controller.cancel();
    }
    // Text mode stop must also stop screen capture so the "capturing primary
    // display" indicator clears. Ask the UI role to stop runtime media first
    // (safety: indicator hides only once capture has actually stopped), then
    // tear down the host so the next task lazily starts a fresh host/session.
    try {
      await sendUiStopRequest(roleStates.ui.attempt);
    } catch {
      // Host shutdown cleanup still stops media/session best-effort.
    }
    await stopDailyHostForUser('panel-stop');
    return { ok: true };
  });

  ipcMain.handle(DAILY_VOICE_START_CHANNEL, async (event) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily voice start request did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      dailyVoicePermissionGranted = false;
      return { ok: false, error: 'daily/disabled' };
    }
    const controller = getDailyController();
    if (!controller) {
      dailyVoicePermissionGranted = false;
      return { ok: false, error: 'daily/disabled' };
    }
    const started = await controller.ensureStarted();
    if (!started.ok) {
      dailyVoicePermissionGranted = false;
      return started;
    }
    const capabilities = await controller.waitForCapabilities(
      DEFAULT_DAILY_CAPABILITIES_TIMEOUT_MS,
    );
    if (!capabilities) {
      dailyVoicePermissionGranted = false;
      return {
        ok: true,
        audioInput: false,
        audioOutput: false,
        reason: 'daily/capabilities-unavailable',
      };
    }
    const route = resolveDailyInputMode(capabilities);
    if (route.directAudio !== true) {
      dailyVoicePermissionGranted = false;
      return {
        ok: true,
        audioInput: false,
        audioOutput: capabilities.audioOutput === true,
        reason: route.reason,
      };
    }
    dailyVoicePermissionGranted = true;
    return {
      ok: true,
      audioInput: true,
      audioOutput: capabilities.audioOutput === true,
      reason: '',
    };
  });

  ipcMain.handle(DAILY_VOICE_STOP_CHANNEL, (event) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily voice stop request did not come from the reference-host renderer.');
    }
    dailyVoicePermissionGranted = false;
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    return { ok: true };
  });

  ipcMain.handle(DAILY_VOICE_PCM_CHANNEL, (event, pcmBase64) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily voice PCM did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    if (!dailyVoicePermissionGranted) {
      return { ok: false, error: 'daily/voice-not-granted' };
    }
    if (!dailyController) {
      return { ok: false, error: 'daily/host-not-started' };
    }
    const capabilities = dailyController.getState().capabilities;
    if (!capabilities || capabilities.audioInput !== true) {
      return { ok: false, error: 'daily/audio-unavailable' };
    }
    const validated = validateDailyVoicePcmBase64(pcmBase64);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    return dailyController.sendVoicePcm(validated.pcmBase64);
  });

  ipcMain.handle(DAILY_PLAYBACK_CHANNEL, (event, payload) => {
    if (
      !mainWindow ||
      mainWindow.isDestroyed() ||
      event.senderFrame !== mainWindow.webContents.mainFrame
    ) {
      throw new Error('Daily playback report did not come from the reference-host renderer.');
    }
    if (!DAILY_ENABLED) {
      return { ok: false, error: 'daily/disabled' };
    }
    if (!dailyController) {
      return { ok: false, error: 'daily/host-not-started' };
    }
    const validated = validateDailyPlaybackPayload(payload);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    return dailyController.reportPlayback(validated.payload);
  });
}

function createMainWindow() {
  const window = new BrowserWindow({
    width: 1040,
    height: 820,
    minWidth: 760,
    minHeight: 560,
    show: false,
    autoHideMenuBar: true,
    backgroundColor: '#0b1220',
    title: BASE_WINDOW_TITLE,
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInWorker: false,
      nodeIntegrationInSubFrames: false,
      sandbox: true,
      webviewTag: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      spellcheck: false,
    },
  });

  mainWindow = window;

  window.once('ready-to-show', () => {
    window.show();
  });

  window.on('closed', () => {
    if (mainWindow === window) {
      mainWindow = null;
    }
    dailyVoicePermissionGranted = false;
    shutdownDailyHost();
    destroyIndicatorWindow();
    destroyStatusCardWindow();
    destroyLlmStatusOverlayWindow();
    destroyLlmMessageOverlayWindow();
    destroyLlmMessageReplyWindow();
    destroyAgentOverlayWindow();
    destroyStopPillWindow();
    stopRuntimeBridge();
  });

  window.loadFile(RENDERER_ENTRY).catch((error) => {
    console.error('Failed to load the reference-host renderer:', error);
    app.quit();
  });
}

app.on('web-contents-created', (_event, contents) => {
  hardenWebContents(contents);
});

// Provisional M0 same-machine loopback experiment settings, pending S1 validation.
// These are not a frozen ICE policy: they allow Chromium loopback/host candidates
// to be exposed for the local loopback-only Go filter and must not be treated as
// proof of external-network isolation.
app.commandLine.appendSwitch('allow-loopback-in-peer-connection');
app.commandLine.appendSwitch('disable-features', 'WebRtcHideLocalIpsWithMdns');

app.whenReady().then(async () => {
  Menu.setApplicationMenu(null);
  await loadDailySettings();

  session.defaultSession.setPermissionRequestHandler(
    (webContents, permission, callback, details) => {
      let allowed = false;
      try {
        allowed = isDailyMicrophonePermissionAllowed(webContents, permission, details, false);
      } catch {
        allowed = false;
      }
      callback(allowed);
    },
  );
  session.defaultSession.setPermissionCheckHandler(
    (webContents, permission, _requestingOrigin, details) => {
      try {
        return isDailyMicrophonePermissionAllowed(webContents, permission, details, true);
      } catch {
        return false;
      }
    },
  );

  registerStatusHandler();
  registerSignalingHandler();
  registerMediaStateHandler();
  registerStatusCardHandlers();
  registerLlmStatusOverlayHandlers();
  registerThinkingSummaryHandlers();
  registerLlmMessageOverlayHandlers();
  registerAgentOverlayHandlers();
  registerStopPillHandlers();
  registerDailyHandlers();
  startRuntimeBridge();
  createMainWindow();

  app.on('activate', () => {
    if (BrowserWindow.getAllWindows().length === 0) {
      startRuntimeBridge();
      createMainWindow();
    }
  });
});

app.on('before-quit', () => {
  dailyVoicePermissionGranted = false;
  shutdownDailyHost();
  destroyIndicatorWindow();
  destroyStatusCardWindow();
  destroyLlmStatusOverlayWindow();
  destroyLlmMessageOverlayWindow();
  destroyLlmMessageReplyWindow();
  destroyAgentOverlayWindow();
  destroyStopPillWindow();
  stopRuntimeBridge();
});

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') {
    app.quit();
  }
});
