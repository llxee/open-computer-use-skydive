// Pure, Electron-free state helpers for the additive v0.2 runtime -> UI
// cancellation contract (`ui.requestClosed`). The runtime sends this
// notification when a pending `ui.captureConsent` or `ui.confirm` request is
// resolved by anything other than a UI-originated allow/deny/cancel. v0.1
// runtimes never send it, so every helper here is additive and bounded.

export const UI_REQUEST_ID_MAX_CHARS = 512;
// Matches the main-process `seenUiRequestIds` FIFO memory bound.
export const UI_CLOSED_REQUEST_MEMORY = 512;

export const UI_REQUEST_CLOSED_REASONS = Object.freeze([
  'cancelled',
  'invalidated',
  'expired',
  'turn_ended',
  'session_ended',
]);

const REQUEST_CLOSED_KEYS = Object.freeze(['requestId', 'reason']);

function isPlainObject(value) {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return false;
  }
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

function hasOwn(source, key) {
  return Object.prototype.hasOwnProperty.call(source, key);
}

export function isSafeUiRequestId(value) {
  return (
    typeof value === 'string' &&
    value.length >= 1 &&
    value.length <= UI_REQUEST_ID_MAX_CHARS &&
    !/[\u0000-\u001f\u007f]/.test(value)
  );
}

// Strict validation for the `ui.requestClosed` notification params. The
// contract params are exactly `{requestId, reason}`: reject anything else
// (including a `version` field or unknown keys) rather than guessing.
export function validateUiRequestClosedParams(params) {
  if (!isPlainObject(params)) {
    return null;
  }
  const keys = Object.keys(params);
  if (keys.length !== REQUEST_CLOSED_KEYS.length) {
    return null;
  }
  for (const key of keys) {
    if (!REQUEST_CLOSED_KEYS.includes(key)) {
      return null;
    }
    if (!hasOwn(params, key)) {
      return null;
    }
  }
  if (!hasOwn(params, 'requestId') || !hasOwn(params, 'reason')) {
    return null;
  }
  if (!isSafeUiRequestId(params.requestId)) {
    return null;
  }
  if (
    typeof params.reason !== 'string' ||
    !UI_REQUEST_CLOSED_REASONS.includes(params.reason)
  ) {
    return null;
  }
  return { requestId: params.requestId, reason: params.reason };
}

// Bounded FIFO id set mirroring `seenUiRequestIds`: once `maxSize` is exceeded
// the oldest remembered id is evicted. Only safe request ids are remembered.
export function createBoundedRequestIdSet(maxSize = UI_CLOSED_REQUEST_MEMORY) {
  if (!Number.isSafeInteger(maxSize) || maxSize <= 0) {
    throw new RangeError('maxSize must be a positive safe integer');
  }
  const ids = new Set();
  return {
    get size() {
      return ids.size;
    },
    get maxSize() {
      return maxSize;
    },
    has(requestId) {
      return isSafeUiRequestId(requestId) && ids.has(requestId);
    },
    add(requestId) {
      if (!isSafeUiRequestId(requestId)) {
        return false;
      }
      if (ids.has(requestId)) {
        return false;
      }
      ids.add(requestId);
      while (ids.size > maxSize) {
        const oldest = ids.values().next().value;
        if (oldest === undefined) {
          break;
        }
        ids.delete(oldest);
      }
      return true;
    },
    delete(requestId) {
      return ids.delete(requestId);
    },
    clear() {
      ids.clear();
    },
  };
}

// Pure closed-decision short-circuit check used by `sendUiDecision`.
export function isUiRequestClosed(closedIds, requestId) {
  if (!isSafeUiRequestId(requestId)) {
    return false;
  }
  if (closedIds === null || typeof closedIds !== 'object') {
    return false;
  }
  if (typeof closedIds.has !== 'function') {
    return false;
  }
  return closedIds.has(requestId) === true;
}

// Registry abstraction for active native dialog AbortControllers. Testable
// without Electron; main owns a single instance and aborts/clears it on close
// notifications, UI attempt teardown/reconnect and shutdown.
export function createUiDialogRegistry() {
  const dialogs = new Map();
  return {
    get size() {
      return dialogs.size;
    },
    register(requestId) {
      if (!isSafeUiRequestId(requestId)) {
        return null;
      }
      const previous = dialogs.get(requestId);
      if (previous && !previous.signal.aborted) {
        previous.abort();
      }
      const controller = new AbortController();
      dialogs.set(requestId, controller);
      return controller;
    },
    abort(requestId) {
      if (!isSafeUiRequestId(requestId)) {
        return false;
      }
      const controller = dialogs.get(requestId);
      if (!controller) {
        return false;
      }
      if (!controller.signal.aborted) {
        controller.abort();
      }
      return true;
    },
    delete(requestId) {
      return dialogs.delete(requestId);
    },
    abortAll() {
      const controllers = Array.from(dialogs.values());
      dialogs.clear();
      for (const controller of controllers) {
        if (!controller.signal.aborted) {
          controller.abort();
        }
      }
      return controllers.length;
    },
    has(requestId) {
      return isSafeUiRequestId(requestId) && dialogs.has(requestId);
    },
  };
}
