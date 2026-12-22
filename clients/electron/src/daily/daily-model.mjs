// Pure, dependency-free helpers for the daily-use text task UI and the
// interactive `skydive-agent-host --interactive` stdio bridge.
//
// This module is imported by the Electron main process, the renderer (as an ES
// module over file://), and Node tests. It must never import Node built-ins or
// touch `process` directly so it stays usable in a browser renderer context.

export const MAX_DAILY_TASK_RUNES = 8000;
export const MAX_HOST_LINE_CHARS = 1024 * 1024;
export const MAX_FINAL_ANSWER_CHARS = 16000;
export const MAX_HOST_TEXT_CHARS = 2000;
export const MAX_HOST_ERROR_CHARS = 400;
export const MAX_DAILY_ID_CHARS = 128;
export const DEFAULT_DAILY_CAPABILITIES_TIMEOUT_MS = 70000;
export const DAILY_HOST_ARGV_MAX_CHARS = 4096;

function isPlainObject(value) {
  return (
    value !== null &&
    typeof value === 'object' &&
    !Array.isArray(value) &&
    !(value instanceof Date)
  );
}

function isBoundedControlFreeString(value, minLength, maxLength) {
  return (
    typeof value === 'string' &&
    value.length >= minLength &&
    value.length <= maxLength &&
    !/[\u0000-\u001f\u007f]/.test(value)
  );
}

export function countRunes(value) {
  if (typeof value !== 'string') {
    return 0;
  }
  return [...value].length;
}

function stripDisallowedControls(value) {
  return value.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, ' ');
}

// Single-line bounded text (errors, event lines, reasons).
export function sanitizeBoundedText(value, maxLength = 512) {
  if (typeof value !== 'string' || !Number.isSafeInteger(maxLength) || maxLength <= 0) {
    return '';
  }
  const cleaned = stripDisallowedControls(value).replace(/\s+/g, ' ').trim();
  if (cleaned.length <= maxLength) {
    return cleaned;
  }
  return `${cleaned.slice(0, Math.max(0, maxLength - 3))}...`;
}

// Multi-line bounded text (final answers, transcript text).
export function truncateText(value, maxLength = MAX_FINAL_ANSWER_CHARS) {
  if (typeof value !== 'string' || !Number.isSafeInteger(maxLength) || maxLength <= 0) {
    return '';
  }
  const cleaned = stripDisallowedControls(value).replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  if (cleaned.length <= maxLength) {
    return cleaned;
  }
  return `${cleaned.slice(0, Math.max(0, maxLength - 3))}...`;
}

export function isDailyModeEnabled(env) {
  if (!env || typeof env !== 'object') {
    return false;
  }
  if (env.OCU_DAILY_ENABLED === '1') {
    return true;
  }
  return typeof env.OCU_DAILY_HOST_EXE === 'string' && env.OCU_DAILY_HOST_EXE.trim().length > 0;
}

const DAILY_ENV_FLAGS = Object.freeze([
  ['OCU_DAILY_MODEL', '--model'],
  ['OCU_DAILY_PROVIDER', '--provider'],
  ['OCU_DAILY_API_ENDPOINT', '--api-endpoint'],
  ['OCU_DAILY_WINDOW_ID', '--window-id'],
  ['OCU_DAILY_MAX_ELEMENTS', '--max-elements'],
  ['OCU_DAILY_INSTRUCTIONS', '--instructions'],
  ['OCU_DAILY_MAX_STEPS', '--max-steps'],
  ['OCU_DAILY_FRAME_PUSH', '--frame-push'],
  ['OCU_DAILY_REALTIME_PROVIDER', '--realtime-provider'],
  ['OCU_DAILY_REALTIME_MODEL', '--realtime-model'],
  ['OCU_DAILY_REALTIME_ENDPOINT', '--realtime-endpoint'],
  ['OCU_DAILY_REALTIME_CREDENTIAL_ENV', '--realtime-credential-env'],
]);

export function buildHostArgs(env) {
  const args = ['--interactive'];
  const source = env && typeof env === 'object' ? env : {};
  for (const [envKey, flag] of DAILY_ENV_FLAGS) {
    const raw = source[envKey];
    if (typeof raw !== 'string') {
      continue;
    }
    const value = raw.trim();
    if (
      value.length === 0 ||
      value.length > DAILY_HOST_ARGV_MAX_CHARS ||
      value.includes('\u0000')
    ) {
      continue;
    }
    args.push(flag, value);
  }
  if (source.OCU_DAILY_REALTIME_AUDIO === '1') {
    args.push('--realtime-audio');
  }
  return args;
}

export function validateDailyTaskText(value) {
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
  if (countRunes(text) > MAX_DAILY_TASK_RUNES) {
    return { ok: false, error: 'daily/task-too-long' };
  }
  return { ok: true, text };
}

function readOptionalBoundedString(object, key, maxLength) {
  if (!Object.prototype.hasOwnProperty.call(object, key) || object[key] === undefined) {
    return { ok: true, value: '' };
  }
  const value = object[key];
  if (value === null) {
    return { ok: true, value: '' };
  }
  if (typeof value !== 'string' || value.length > maxLength) {
    return { ok: false };
  }
  if (/[\u0000-\u001f\u007f]/.test(value)) {
    return { ok: false };
  }
  return { ok: true, value };
}

export function validateCapabilities(value) {
  if (!isPlainObject(value)) {
    return null;
  }
  for (const key of ['textInput', 'audioInput', 'audioOutput']) {
    if (value[key] !== undefined && typeof value[key] !== 'boolean') {
      return null;
    }
  }

  const transport = readOptionalBoundedString(value, 'transport', 128);
  const provider = readOptionalBoundedString(value, 'provider', 128);
  const model = readOptionalBoundedString(value, 'model', 256);
  const status = readOptionalBoundedString(value, 'status', 256);
  const reason = readOptionalBoundedString(value, 'reason', 512);
  if (!transport.ok || !provider.ok || !model.ok || !status.ok || !reason.ok) {
    return null;
  }

  let realtime = null;
  if (value.realtime !== undefined && value.realtime !== null) {
    if (typeof value.realtime === 'boolean') {
      realtime = value.realtime;
    } else if (typeof value.realtime === 'string') {
      if (value.realtime.length > 128 || /[\u0000-\u001f\u007f]/.test(value.realtime)) {
        return null;
      }
      realtime = value.realtime;
    } else {
      return null;
    }
  }

  const capabilities = {
    textInput: value.textInput === true,
    audioInput: value.audioInput === true,
    audioOutput: value.audioOutput === true,
    transport: transport.value,
    provider: provider.value,
    model: model.value,
    realtime,
  };
  if (status.value.length > 0) {
    capabilities.status = status.value;
  }
  if (reason.value.length > 0) {
    capabilities.reason = reason.value;
  }
  return capabilities;
}

function sanitizeJsonObject(value, maxChars = 4096) {
  if (!isPlainObject(value)) {
    return null;
  }
  try {
    const serialized = JSON.stringify(value);
    if (typeof serialized !== 'string' || serialized.length > maxChars) {
      return null;
    }
    return JSON.parse(serialized);
  } catch {
    return null;
  }
}

function validateHostResult(value) {
  if (!isPlainObject(value) || typeof value.ok !== 'boolean') {
    return null;
  }
  const fields = {};
  for (const [key, maxLength] of [
    ['finalAnswer', MAX_FINAL_ANSWER_CHARS],
    ['errorCode', 128],
    ['errorMessage', 1000],
    ['state', 64],
    ['turnStatus', 64],
  ]) {
    const raw = value[key];
    if (raw === undefined || raw === null) {
      fields[key] = '';
    } else if (typeof raw === 'string') {
      fields[key] =
        key === 'finalAnswer'
          ? truncateText(raw, maxLength)
          : sanitizeBoundedText(raw, maxLength);
    } else {
      return null;
    }
  }

  const result = {
    ok: value.ok,
    finalAnswer: fields.finalAnswer,
    errorCode: fields.errorCode,
    errorMessage: fields.errorMessage,
    state: fields.state,
    turnStatus: fields.turnStatus,
    usage: sanitizeJsonObject(value.usage),
    metrics: sanitizeJsonObject(value.metrics),
  };
  for (const [key, maxLength] of [
    ['thinkingSummaryPolicy', 32],
    ['framePushMode', 32],
    ['runId', MAX_DAILY_ID_CHARS],
    ['turnId', MAX_DAILY_ID_CHARS],
  ]) {
    const raw = value[key];
    if (typeof raw === 'string' && isBoundedControlFreeString(raw, 0, maxLength)) {
      result[key] = raw;
    }
  }
  return result;
}

// Parse one stdout line from the interactive host. Unknown prefixes and blank
// lines return null so callers can ignore them. Malformed lines for a known
// prefix return `{ kind: 'malformed', prefix }` without raw content.
export function parseHostLine(line) {
  if (typeof line !== 'string') {
    return null;
  }
  if (line.length > MAX_HOST_LINE_CHARS) {
    return { kind: 'malformed', prefix: '' };
  }
  const trimmed = line.replace(/[\r\n]+$/g, '');
  if (trimmed.trim().length === 0) {
    return null;
  }
  const spaceIndex = trimmed.indexOf(' ');
  const prefix = spaceIndex === -1 ? trimmed : trimmed.slice(0, spaceIndex);
  const rest = spaceIndex === -1 ? '' : trimmed.slice(spaceIndex + 1);

  switch (prefix) {
    case 'CAPABILITIES': {
      let parsed;
      try {
        parsed = JSON.parse(rest);
      } catch {
        return { kind: 'malformed', prefix };
      }
      const capabilities = validateCapabilities(parsed);
      if (!capabilities) {
        return { kind: 'malformed', prefix };
      }
      return { kind: 'capabilities', capabilities };
    }
    case 'RESULT': {
      let parsed;
      try {
        parsed = JSON.parse(rest);
      } catch {
        return { kind: 'malformed', prefix };
      }
      const result = validateHostResult(parsed);
      if (!result) {
        return { kind: 'malformed', prefix };
      }
      return { kind: 'result', result };
    }
    case 'EVENT': {
      const text = sanitizeBoundedText(rest, MAX_HOST_TEXT_CHARS);
      if (text.length === 0) {
        return null;
      }
      return { kind: 'event', text };
    }
    default:
      return null;
  }
}
