// Pure, DOM-free, Electron-free model for the H-9 LLM status overlay.
// It validates/bounds payloads relayed from the trusted main process and maps
// safe phase enums to the exact required Chinese labels. It never carries API
// keys, prompts, observations, action text or full hidden reasoning.

export const LLM_OVERLAY_SCHEMA_VERSION = 1;
export const LLM_THINKING_SUMMARY_MAX_CHARS = 120;
export const LLM_THINKING_SUMMARY_LABEL = '思维缩略';
export const LLM_REDACTED_TEXT = '[redacted]';
export const LLM_THINKING_SUMMARY_POLICIES = Object.freeze(['auto', 'off']);

export const LLM_WAIT_NOTICE_THRESHOLD_MS = 5000;
export const LLM_WAIT_NOTICE_SLOW_THRESHOLD_MS = 30000;
export const LLM_WAIT_NOTICE_WAITING_TEXT =
  'Provider 尚未返回首个 token，仍在等待';
export const LLM_WAIT_NOTICE_SLOW_TEXT =
  '响应异常缓慢，可继续等待或手动停止';

export const LLM_PHASE_LABELS = Object.freeze({
  waiting_ft: '等待FT',
  thinking: '思考中',
  designing_action: '设计动作中',
  acting: '执行动作中',
  awaiting_consent: '等待确认',
  requesting_images: '获取画面',
  done: '已完成',
  error: '出错',
  paused: '已暂停',
  idle: '空闲',
  unavailable: '不可用',
});

export const LLM_ALL_PHASES = Object.freeze([
  'waiting_ft',
  'thinking',
  'designing_action',
  'acting',
  'awaiting_consent',
  'requesting_images',
  'done',
  'error',
  'paused',
  'idle',
  'unavailable',
  'closed',
]);

export const LLM_ACTIVE_PHASES = Object.freeze([
  'waiting_ft',
  'thinking',
  'designing_action',
  'acting',
  'awaiting_consent',
  'requesting_images',
]);

export const LLM_TERMINAL_PHASES = Object.freeze(['done', 'error', 'paused']);
export const LLM_HIDDEN_PHASES = Object.freeze(['idle', 'unavailable', 'closed']);

// High-entropy credential shapes that must never reach the overlay UI.
const SECRET_PATTERNS = Object.freeze([
  /\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{6,}/i,
  /\b(?:sk|pk|rk|ghp|gho|ghs|github_pat|xoxb|xoxp|xoxa|AKIA|ASIA)[-_][A-Za-z0-9_-]{6,}/,
  /\b(?:token|secret|password|passwd|credential|api[_-]?key|authorization)\s*[:=]\s*\S+/i,
  /\b[A-Fa-f0-9]{32,}\b/,
  /[A-Za-z0-9_-]{40,}/,
]);

const ALLOWED_KEYS = Object.freeze([
  'version',
  'phase',
  'thinkingSummary',
  'turnId',
  'step',
  'seq',
  'updatedAt',
]);

const ISO_TIMESTAMP_PATTERN =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/;

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function hasOwn(source, key) {
  return Object.prototype.hasOwnProperty.call(source, key);
}

function containsSecretLike(text) {
  return SECRET_PATTERNS.some((pattern) => pattern.test(text));
}

function cleanSummary(value) {
  if (typeof value !== 'string') {
    return null;
  }
  if (value.length > 512) {
    return null;
  }
  if (/[\u0000-\u001f\u007f]/.test(value)) {
    return null;
  }
  const trimmed = value.trim();
  if (trimmed.length === 0) {
    return null;
  }
  if (containsSecretLike(trimmed)) {
    return LLM_REDACTED_TEXT;
  }
  const chars = Array.from(trimmed);
  if (chars.length > LLM_THINKING_SUMMARY_MAX_CHARS) {
    return `${chars.slice(0, LLM_THINKING_SUMMARY_MAX_CHARS - 3).join('')}...`;
  }
  return trimmed;
}

function normalizeOptionalCount(value) {
  if (value === undefined || value === null) {
    return { ok: true, value: null };
  }
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) {
    return { ok: false, value: null };
  }
  return { ok: true, value };
}

function normalizeOptionalTimestamp(value) {
  if (value === undefined || value === null) {
    return { ok: true, value: null };
  }
  if (
    typeof value !== 'string' ||
    value.length === 0 ||
    value.length > 40 ||
    !ISO_TIMESTAMP_PATTERN.test(value)
  ) {
    return { ok: false, value: null };
  }
  const parsed = Date.parse(value);
  if (!Number.isFinite(parsed)) {
    return { ok: false, value: null };
  }
  return { ok: true, value: new Date(parsed).toISOString() };
}

// Strict validation/normalization of an LLM overlay status payload. Unknown
// keys, missing/wrong version, unknown phases, invalid counts/timestamps or
// wrong types reject the entire payload (returns null). Summaries are bounded,
// redacted and dropped outside the "thinking" phase.
export function validateLlmOverlayStatus(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  for (const key of Object.keys(value)) {
    if (!ALLOWED_KEYS.includes(key)) {
      return null;
    }
  }
  if (
    !hasOwn(value, 'version') ||
    value.version !== LLM_OVERLAY_SCHEMA_VERSION ||
    !hasOwn(value, 'phase') ||
    typeof value.phase !== 'string' ||
    !LLM_ALL_PHASES.includes(value.phase)
  ) {
    return null;
  }

  let thinkingSummary = null;
  if (hasOwn(value, 'thinkingSummary') && value.thinkingSummary !== null) {
    if (typeof value.thinkingSummary !== 'string') {
      return null;
    }
    if (value.thinkingSummary !== '') {
      thinkingSummary = cleanSummary(value.thinkingSummary);
      if (thinkingSummary === null) {
        return null;
      }
    }
  }
  if (value.phase !== 'thinking') {
    thinkingSummary = null;
  }

  const turnId = normalizeOptionalCount(value.turnId);
  const step = normalizeOptionalCount(value.step);
  const seq = normalizeOptionalCount(value.seq);
  const updatedAt = normalizeOptionalTimestamp(value.updatedAt);
  if (!turnId.ok || !step.ok || !seq.ok || !updatedAt.ok) {
    return null;
  }

  return {
    version: LLM_OVERLAY_SCHEMA_VERSION,
    phase: value.phase,
    thinkingSummary,
    turnId: turnId.value,
    step: step.value,
    seq: seq.value,
    updatedAt: updatedAt.value,
  };
}

// Strict UI/runtime toggle policy enum for the H-9 thinking-summary setting.
// Anything other than the exact strings "auto" or "off" is rejected (null).
export function validateThinkingSummaryPolicy(value) {
  if (typeof value !== 'string') {
    return null;
  }
  return LLM_THINKING_SUMMARY_POLICIES.includes(value) ? value : null;
}

// Pure local policy filter for a validated LLM overlay status. When the user
// has turned thinking summaries off, a copy with `thinkingSummary: null` is
// returned; "auto" returns the validated status unchanged. It never invents or
// restores a summary (a null summary stays null until a genuine new status).
export function applyLlmThinkingSummaryPolicy(status, policy) {
  const normalizedPolicy = validateThinkingSummaryPolicy(policy);
  if (!normalizedPolicy || !isPlainObject(status)) {
    return null;
  }
  if (normalizedPolicy === 'auto') {
    return status;
  }
  return { ...status, thinkingSummary: null };
}

export function isLlmOverlayActivePhase(phase) {
  return LLM_ACTIVE_PHASES.includes(phase);
}

export function isLlmOverlayTerminalPhase(phase) {
  return LLM_TERMINAL_PHASES.includes(phase);
}

// Pure wait-notice mapping derived from a waiting_ft phase's updatedAt. It is
// informational only: no threshold hides/cancels anything and it never adds a
// protocol field or user action. Invalid timestamps or other phases yield no
// notice; thresholds are inclusive at 5s and 30s.
export function describeWaitingFtNotice(value, nowMs = Date.now()) {
  if (!isPlainObject(value) || value.phase !== 'waiting_ft') {
    return '';
  }
  if (typeof value.updatedAt !== 'string' || value.updatedAt.length === 0) {
    return '';
  }
  const updatedMs = Date.parse(value.updatedAt);
  if (
    !Number.isFinite(updatedMs) ||
    typeof nowMs !== 'number' ||
    !Number.isFinite(nowMs)
  ) {
    return '';
  }
  const elapsedMs = nowMs - updatedMs;
  if (elapsedMs < LLM_WAIT_NOTICE_THRESHOLD_MS) {
    return '';
  }
  if (elapsedMs >= LLM_WAIT_NOTICE_SLOW_THRESHOLD_MS) {
    return LLM_WAIT_NOTICE_SLOW_TEXT;
  }
  return LLM_WAIT_NOTICE_WAITING_TEXT;
}

// Pure renderer mapping: returns the exact Chinese label, optional
// "思维缩略" excerpt and optional waiting_ft wait notice. Idle/unavailable/
// closed hide the overlay; invalid payloads fail closed (hidden, no label).
export function describeLlmOverlayStatus(value, nowMs = Date.now()) {
  const status = validateLlmOverlayStatus(value);
  if (!status) {
    return {
      visible: false,
      phase: null,
      label: '',
      summary: '',
      summaryLabel: '',
      notice: '',
    };
  }
  if (LLM_HIDDEN_PHASES.includes(status.phase)) {
    return {
      visible: false,
      phase: status.phase,
      label: '',
      summary: '',
      summaryLabel: '',
      notice: '',
    };
  }
  const label = LLM_PHASE_LABELS[status.phase] ?? '';
  if (!label) {
    return {
      visible: false,
      phase: status.phase,
      label: '',
      summary: '',
      summaryLabel: '',
      notice: '',
    };
  }
  const summary =
    status.phase === 'thinking' && typeof status.thinkingSummary === 'string'
      ? status.thinkingSummary
      : '';
  return {
    visible: true,
    phase: status.phase,
    label,
    summary,
    summaryLabel: summary ? LLM_THINKING_SUMMARY_LABEL : '',
    notice: describeWaitingFtNotice(status, nowMs),
  };
}
