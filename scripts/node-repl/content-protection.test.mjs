import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';

import {
  applyContentProtection,
  createOverlayProtectionTracker,
  OVERLAY_SURFACES,
  PROTECTION_FAILURE_REASONS,
} from '../../clients/electron/src/overlay/content-protection.mjs';

function fakeWindow(behaviour = 'ok') {
  const calls = { protect: 0 };
  const win = {
    setContentProtection(value) {
      calls.protect += 1;
      if (behaviour === 'throw') {
        throw new Error('display affinity rejected');
      }
      return value === true;
    },
  };
  return { win, calls };
}

test('applies content protection when the window supports it', () => {
  const { win, calls } = fakeWindow();
  assert.deepEqual(applyContentProtection(win), { ok: true, reason: null });
  assert.equal(calls.protect, 1);
});

test('fails closed when the window has no content protection', () => {
  assert.deepEqual(applyContentProtection(null), {
    ok: false,
    reason: 'content_protection_unavailable',
  });
  assert.deepEqual(applyContentProtection({}), {
    ok: false,
    reason: 'content_protection_unavailable',
  });
  assert.deepEqual(applyContentProtection({ setContentProtection: 'nope' }), {
    ok: false,
    reason: 'content_protection_unavailable',
  });
});

test('fails closed when content protection throws', () => {
  const { win } = fakeWindow('throw');
  assert.deepEqual(applyContentProtection(win), {
    ok: false,
    reason: 'content_protection_failed',
  });
});

test('uses the injected protect function and never reports ok on failure', () => {
  const { win } = fakeWindow();
  const seen = [];
  const ok = applyContentProtection(win, (target) => {
    seen.push(target);
    target.setContentProtection(true);
  });
  assert.deepEqual(ok, { ok: true, reason: null });
  assert.deepEqual(seen, [win]);

  const failed = applyContentProtection(win, () => {
    throw new Error('injected failure');
  });
  assert.deepEqual(failed, { ok: false, reason: 'content_protection_failed' });
});

const OK = Object.freeze({ ok: true, reason: null });
const unavailable = { ok: false, reason: 'content_protection_unavailable' };
const failed = { ok: false, reason: 'content_protection_failed' };

test('exports frozen surface and failure reason tables', () => {
  assert.deepEqual(OVERLAY_SURFACES, [
    'indicator',
    'status_card',
    'llm_status_overlay',
    'llm_message_overlay',
    'llm_message_reply',
    'agent_overlay',
    'stop_pill',
  ]);
  assert.deepEqual(PROTECTION_FAILURE_REASONS, [
    'content_protection_unavailable',
    'content_protection_failed',
  ]);
  assert.equal(Object.isFrozen(OVERLAY_SURFACES), true);
  assert.equal(Object.isFrozen(PROTECTION_FAILURE_REASONS), true);
});

test('starts healthy and does not emit for healthy reports', () => {
  const emitted = [];
  const tracker = createOverlayProtectionTracker({
    onChange: (payload) => emitted.push(payload),
  });
  assert.deepEqual(tracker.state(), { ok: true, surface: 'all', reason: null });
  assert.equal(tracker.isDegraded(), false);
  assert.equal(tracker.report('indicator', OK), null);
  assert.deepEqual(emitted, []);
  assert.equal(tracker.isDegraded(), false);
});

test('first failure emits payload with version and seq, duplicates do not emit', () => {
  const emitted = [];
  const tracker = createOverlayProtectionTracker({
    onChange: (payload) => emitted.push(payload),
  });

  const first = tracker.report('llm_message_overlay', failed);
  assert.deepEqual(first, {
    version: 1,
    seq: 1,
    ok: false,
    surface: 'llm_message_overlay',
    reason: 'content_protection_failed',
  });
  assert.deepEqual(emitted, [first]);
  assert.equal(tracker.isDegraded(), true);

  assert.equal(tracker.report('llm_message_overlay', failed), null);
  assert.equal(emitted.length, 1);

  // Same failure payload from applyContentProtection, via a different reason
  // on the same surface, still changes the aggregate reason and emits.
  const changedReason = tracker.report('llm_message_overlay', unavailable);
  assert.deepEqual(changedReason, {
    version: 1,
    seq: 2,
    ok: false,
    surface: 'llm_message_overlay',
    reason: 'content_protection_unavailable',
  });
  assert.equal(emitted.length, 2);
});

test('recovering the first failed surface while another remains emits the second surface', () => {
  const emitted = [];
  const tracker = createOverlayProtectionTracker({
    onChange: (payload) => emitted.push(payload),
  });

  // Two failures: indicator comes first in OVERLAY_SURFACES order even though
  // agent_overlay was reported first.
  const a = tracker.report('agent_overlay', failed);
  assert.deepEqual(a, {
    version: 1,
    seq: 1,
    ok: false,
    surface: 'agent_overlay',
    reason: 'content_protection_failed',
  });

  const b = tracker.report('indicator', unavailable);
  assert.deepEqual(b, {
    version: 1,
    seq: 2,
    ok: false,
    surface: 'indicator',
    reason: 'content_protection_unavailable',
  });

  // Duplicate aggregate does not emit.
  assert.equal(tracker.report('agent_overlay', failed), null);
  assert.equal(tracker.report('indicator', unavailable), null);

  // Recover the first failed surface: aggregate now points at agent_overlay.
  const c = tracker.report('indicator', OK);
  assert.deepEqual(c, {
    version: 1,
    seq: 3,
    ok: false,
    surface: 'agent_overlay',
    reason: 'content_protection_failed',
  });

  // Clear the last failure: emits healthy aggregate.
  const d = tracker.report('agent_overlay', OK);
  assert.deepEqual(d, {
    version: 1,
    seq: 4,
    ok: true,
    surface: 'all',
    reason: null,
  });
  assert.equal(tracker.isDegraded(), false);

  // Already healthy reports do not emit.
  assert.equal(tracker.report('agent_overlay', OK), null);
  assert.equal(emitted.length, 4);
  assert.deepEqual(emitted, [a, b, c, d]);
});

test('snapshot returns a fresh increasing seq without invoking onChange', () => {
  const emitted = [];
  const tracker = createOverlayProtectionTracker({
    onChange: (payload) => emitted.push(payload),
  });

  tracker.report('status_card', failed);
  assert.equal(emitted.length, 1);

  const snap1 = tracker.snapshot();
  const snap2 = tracker.snapshot();
  assert.deepEqual(snap1, {
    version: 1,
    seq: 2,
    ok: false,
    surface: 'status_card',
    reason: 'content_protection_failed',
  });
  assert.deepEqual(snap2, {
    version: 1,
    seq: 3,
    ok: false,
    surface: 'status_card',
    reason: 'content_protection_failed',
  });
  assert.notEqual(snap1, snap2);
  assert.equal(emitted.length, 1);

  // State copy does not advance seq or leak mutable internals.
  const state = tracker.state();
  assert.deepEqual(state, {
    ok: false,
    surface: 'status_card',
    reason: 'content_protection_failed',
  });
  state.ok = true;
  assert.deepEqual(tracker.current(), {
    ok: false,
    surface: 'status_card',
    reason: 'content_protection_failed',
  });

  // Next transition continues strictly increasing seq.
  const cleared = tracker.report('status_card', OK);
  assert.deepEqual(cleared, {
    version: 1,
    seq: 4,
    ok: true,
    surface: 'all',
    reason: null,
  });
});

test('invalid reports throw TypeError and leave state and seq unchanged', () => {
  const tracker = createOverlayProtectionTracker();

  const healthySnap = tracker.snapshot();
  assert.deepEqual(healthySnap, {
    version: 1,
    seq: 1,
    ok: true,
    surface: 'all',
    reason: null,
  });

  assert.throws(() => tracker.report('unknown_surface', failed), TypeError);
  assert.throws(() => tracker.report('indicator', null), TypeError);
  assert.throws(() => tracker.report('indicator', 'nope'), TypeError);
  assert.throws(() => tracker.report('indicator', []), TypeError);
  assert.throws(() => tracker.report('indicator', { ok: false }), TypeError);
  assert.throws(
    () => tracker.report('indicator', { ok: false, reason: 'other' }),
    TypeError,
  );
  assert.throws(
    () => tracker.report('indicator', { ok: 'yes', reason: null }),
    TypeError,
  );

  assert.deepEqual(tracker.state(), {
    ok: true,
    surface: 'all',
    reason: null,
  });
  assert.equal(tracker.isDegraded(), false);
  assert.deepEqual(tracker.snapshot(), {
    version: 1,
    seq: 2,
    ok: true,
    surface: 'all',
    reason: null,
  });

  // Invalid report while degraded does not clear the existing failure.
  const failure = tracker.report('indicator', failed);
  assert.equal(failure.seq, 3);
  assert.throws(
    () => tracker.report('indicator', { ok: false, reason: null }),
    TypeError,
  );
  assert.throws(
    () => tracker.report('nope', OK),
    TypeError,
  );
  assert.equal(tracker.isDegraded(), true);
  assert.deepEqual(tracker.state(), {
    ok: false,
    surface: 'indicator',
    reason: 'content_protection_failed',
  });
  assert.deepEqual(tracker.snapshot(), {
    version: 1,
    seq: 4,
    ok: false,
    surface: 'indicator',
    reason: 'content_protection_failed',
  });
});

test('onChange exceptions do not corrupt state or seq', () => {
  let calls = 0;
  const tracker = createOverlayProtectionTracker({
    onChange: () => {
      calls += 1;
      throw new Error('listener failed');
    },
  });

  assert.throws(() => tracker.report('stop_pill', failed), /listener failed/);
  assert.equal(calls, 1);
  assert.equal(tracker.isDegraded(), true);
  assert.deepEqual(tracker.state(), {
    ok: false,
    surface: 'stop_pill',
    reason: 'content_protection_failed',
  });
  assert.deepEqual(tracker.snapshot(), {
    version: 1,
    seq: 2,
    ok: false,
    surface: 'stop_pill',
    reason: 'content_protection_failed',
  });

  // Aggregate unchanged, so a duplicate report does not call onChange.
  assert.equal(tracker.report('stop_pill', failed), null);
  assert.equal(calls, 1);
});

function readMainSource() {
  return fs.readFileSync(
    new URL('../../clients/electron/src/main.js', import.meta.url),
    'utf8',
  );
}

function extractMainFunction(source, name) {
  const start = source.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `main.js must define ${name}`);
  const next = source.indexOf('\nfunction ', start + 1);
  return next === -1 ? source.slice(start) : source.slice(start, next);
}

test('main wires the overlay protection tracker and ui.overlayProtection RPC', () => {
  const mainSource = readMainSource();

  assert.match(mainSource, /createOverlayProtectionTracker\(\{/);
  assert.match(mainSource, /overlayProtectionTracker\.report\(surface, result\)/);
  assert.match(
    mainSource,
    /UI_REQUEST_METHODS = new Set\(\[[\s\S]*?'ui\.overlayProtection'[\s\S]*?\]\)/,
  );

  const helper = extractMainFunction(mainSource, 'protectOwnOverlay');
  assert.match(helper, /applyContentProtection\(win\)/);
  assert.match(helper, /return result/);

  const connect = extractMainFunction(mainSource, 'handleRoleConnected');
  assert.match(connect, /role === 'ui'/);
  assert.match(
    connect,
    /sendUiOverlayProtection\(overlayProtectionTracker\.snapshot\(\)\)/,
  );

  const send = extractMainFunction(mainSource, 'sendUiOverlayProtection');
  assert.match(send, /overlayProtectionPendingPayload = payload/);
  assert.match(send, /overlayProtectionSendInFlight/);

  const drain = extractMainFunction(mainSource, 'drainUiOverlayProtection');
  assert.match(drain, /await sendUiOverlayProtectionRequest/);
  assert.match(drain, /overlayProtectionPendingPayload = null/);

  const request = extractMainFunction(mainSource, 'sendUiOverlayProtectionRequest');
  assert.match(request, /allowedMethods: UI_REQUEST_METHODS/);
  assert.match(request, /method: 'ui\.overlayProtection'/);
  assert.match(request, /validate: validateUiOverlayProtectionResult/);

  const validator = extractMainFunction(mainSource, 'validateUiOverlayProtectionResult');
  assert.match(validator, /value\.version !== 1/);
  assert.match(validator, /typeof value\.applied !== 'boolean'/);
  assert.match(validator, /isBoundedString\(value\.ignored/);
});

test('every own overlay surface routes through protectOwnOverlay fail-closed', () => {
  const mainSource = readMainSource();

  for (const surface of OVERLAY_SURFACES) {
    assert.match(
      mainSource,
      new RegExp(`protectOwnOverlay\\([^)]*['"]${surface}['"]\\)`),
      `main.js must report overlay surface ${surface} through protectOwnOverlay`,
    );
  }

  const expectedSites = [
    ['createCaptureIndicatorWindow', 'indicator'],
    ['prepareStatusCardBeforeCapture', 'status_card'],
    ['createStatusCardWindow', 'status_card'],
    ['showStatusCardWindow', 'status_card'],
    ['createLlmStatusOverlayWindow', 'llm_status_overlay'],
    ['ensureLlmStatusOverlayVisible', 'llm_status_overlay'],
    ['createLlmMessageOverlayWindow', 'llm_message_overlay'],
    ['ensureLlmMessageVisible', 'llm_message_overlay'],
    ['createLlmMessageReplyWindow', 'llm_message_reply'],
    ['ensureLlmMessageVisible', 'llm_message_reply'],
    ['createAgentOverlayWindow', 'agent_overlay'],
    ['ensureAgentOverlayVisible', 'agent_overlay'],
    ['createStopPillWindow', 'stop_pill'],
    ['ensureStopPillVisible', 'stop_pill'],
  ];
  for (const [fnName, surface] of expectedSites) {
    const fnSource = extractMainFunction(mainSource, fnName);
    assert.match(
      fnSource,
      new RegExp(`protectOwnOverlay\\([^)]*['"]${surface}['"]\\)`),
      `${fnName} must protect ${surface} via protectOwnOverlay`,
    );
  }

  // No direct native call remains in main.js; applyContentProtection is only
  // invoked from protectOwnOverlay.
  assert.doesNotMatch(mainSource, /\.setContentProtection\s*\(/);
  assert.equal((mainSource.match(/applyContentProtection\(/g) || []).length, 1);
});

test('capture indicator protection failure destroys the window outside the best-effort flags catch', () => {
  const mainSource = readMainSource();
  const indicator = extractMainFunction(mainSource, 'createCaptureIndicatorWindow');

  const flagsTry = indicator.indexOf('try {');
  const flagsCatch = indicator.indexOf('} catch {', flagsTry);
  const protectionCall = indicator.indexOf("protectOwnOverlay(win, 'indicator')");
  assert.notEqual(flagsTry, -1);
  assert.notEqual(flagsCatch, -1);
  assert.notEqual(protectionCall, -1);
  assert.ok(
    protectionCall > flagsCatch,
    'protection must be checked after the best-effort window-flag try/catch',
  );

  assert.match(
    indicator,
    /if \(!protectOwnOverlay\(win, 'indicator'\)\.ok\) \{/,
  );
  const failureBlock = indicator.slice(protectionCall);
  assert.match(failureBlock, /indicatorWindow = null/);
  assert.match(failureBlock, /win\.destroy\(\)/);
  assert.match(failureBlock, /return null/);

  const ensure = extractMainFunction(mainSource, 'ensureCaptureIndicatorVisible');
  assert.match(ensure, /if \(!win\) \{\s*resolve\(false\)/);
});
