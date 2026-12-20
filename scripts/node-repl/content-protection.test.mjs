import test from 'node:test';
import assert from 'node:assert/strict';

import { applyContentProtection } from '../../clients/electron/src/overlay/content-protection.mjs';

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
