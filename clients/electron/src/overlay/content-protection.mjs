// Fail-closed content protection for Skydive's own overlay windows.
//
// Electron's setContentProtection(true) maps to Windows display affinity
// (WDA_EXCLUDEFROMCAPTURE), which keeps overlay pixels out of WGC capture
// frames. When protection is unavailable or throws, callers must destroy or
// hide the window instead of ever showing unprotected content; this helper
// centralizes that decision so it can be unit-tested without Electron.
//
// The returned object is always { ok, reason }:
//   ok:true                     -> protection applied, the window may be shown
//   ok:false, unavailable       -> no setContentProtection function on the window
//   ok:false, failed            -> setContentProtection threw
export function applyContentProtection(
  win,
  protect = (target) => target.setContentProtection(true),
) {
  if (!win || typeof win.setContentProtection !== 'function') {
    return { ok: false, reason: 'content_protection_unavailable' };
  }
  try {
    protect(win);
    return { ok: true, reason: null };
  } catch {
    return { ok: false, reason: 'content_protection_failed' };
  }
}

export const OVERLAY_SURFACES = Object.freeze([
  'indicator',
  'status_card',
  'llm_status_overlay',
  'llm_message_overlay',
  'llm_message_reply',
  'agent_overlay',
  'stop_pill',
]);

export const PROTECTION_FAILURE_REASONS = Object.freeze([
  'content_protection_unavailable',
  'content_protection_failed',
]);

// Tracks the protection status of every overlay surface and emits a payload
// only when the aggregate state transitions. Pure module: no Electron imports.
export function createOverlayProtectionTracker({ onChange } = {}) {
  const failures = new Map();
  let seq = 0;

  function aggregate() {
    for (const surface of OVERLAY_SURFACES) {
      if (failures.has(surface)) {
        return { ok: false, surface, reason: failures.get(surface) };
      }
    }
    return { ok: true, surface: 'all', reason: null };
  }

  let current = aggregate();

  function sameAggregate(a, b) {
    return (
      a.ok === b.ok &&
      a.surface === b.surface &&
      a.reason === b.reason
    );
  }

  function nextPayload(next) {
    seq += 1;
    return {
      version: 1,
      seq,
      ok: next.ok,
      surface: next.surface,
      reason: next.ok ? null : next.reason,
    };
  }

  function report(surface, result) {
    if (!OVERLAY_SURFACES.includes(surface)) {
      throw new TypeError(`unknown overlay surface: ${String(surface)}`);
    }
    if (!result || typeof result !== 'object' || Array.isArray(result)) {
      throw new TypeError('protection result must be an object');
    }

    if (result.ok === true) {
      failures.delete(surface);
    } else if (result.ok === false) {
      if (!PROTECTION_FAILURE_REASONS.includes(result.reason)) {
        throw new TypeError(
          `invalid protection failure reason: ${String(result.reason)}`,
        );
      }
      failures.set(surface, result.reason);
    } else {
      throw new TypeError('protection result.ok must be a boolean');
    }

    const next = aggregate();
    if (sameAggregate(current, next)) {
      return null;
    }
    current = next;
    const payload = nextPayload(next);
    if (typeof onChange === 'function') {
      onChange(payload);
    }
    return payload;
  }

  function snapshot() {
    return nextPayload(current);
  }

  function state() {
    return { ...current };
  }

  function isDegraded() {
    return failures.size > 0;
  }

  return { report, snapshot, state, current: state, isDegraded };
}
