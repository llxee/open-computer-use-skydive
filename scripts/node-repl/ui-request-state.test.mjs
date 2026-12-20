import test from 'node:test';
import assert from 'node:assert/strict';

import {
  UI_CLOSED_REQUEST_MEMORY,
  UI_REQUEST_CLOSED_REASONS,
  UI_REQUEST_ID_MAX_CHARS,
  createBoundedRequestIdSet,
  createUiDialogRegistry,
  isSafeUiRequestId,
  isUiRequestClosed,
  validateUiRequestClosedParams,
} from '../../clients/electron/src/ui-request-state.mjs';

function validClosed(overrides = {}) {
  return { requestId: 'req-1', reason: 'cancelled', ...overrides };
}

test('accepts ui.requestClosed params with every allowlisted reason', () => {
  for (const reason of UI_REQUEST_CLOSED_REASONS) {
    const params = validClosed({ reason });
    assert.deepEqual(validateUiRequestClosedParams(params), {
      requestId: 'req-1',
      reason,
    });
  }
  assert.deepEqual(UI_REQUEST_CLOSED_REASONS, [
    'cancelled',
    'invalidated',
    'expired',
    'turn_ended',
    'session_ended',
  ]);
  assert.deepEqual(validateUiRequestClosedParams(Object.assign(Object.create(null), validClosed())), {
    requestId: 'req-1',
    reason: 'cancelled',
  });
  const maxId = 'a'.repeat(UI_REQUEST_ID_MAX_CHARS);
  assert.deepEqual(validateUiRequestClosedParams(validClosed({ requestId: maxId })), {
    requestId: maxId,
    reason: 'cancelled',
  });
});

test('rejects malformed ui.requestClosed params strictly', () => {
  const missingRequestId = { reason: 'cancelled' };
  const missingReason = { requestId: 'req-1' };
  const nullProtoExtra = Object.assign(Object.create(null), validClosed(), { version: 2 });
  const inheritedExtra = Object.assign(Object.create({ extra: true }), validClosed());
  const cases = [
    null,
    undefined,
    'closed',
    1,
    true,
    [],
    ['req-1', 'cancelled'],
    new Date(),
    {},
    missingRequestId,
    missingReason,
    validClosed({ extra: true }),
    validClosed({ version: 2 }),
    nullProtoExtra,
    inheritedExtra,
    validClosed({ reason: 'done' }),
    validClosed({ reason: 'CANCELLED' }),
    validClosed({ reason: '' }),
    validClosed({ reason: null }),
    validClosed({ reason: 1 }),
    validClosed({ requestId: '' }),
    validClosed({ requestId: null }),
    validClosed({ requestId: 1 }),
    validClosed({ requestId: 'a'.repeat(UI_REQUEST_ID_MAX_CHARS + 1) }),
    validClosed({ requestId: 'req\n1' }),
    validClosed({ requestId: 'req\u00001' }),
    validClosed({ requestId: 'req\u007f1' }),
  ];
  for (const params of cases) {
    assert.equal(validateUiRequestClosedParams(params), null);
  }
});

test('validates safe request ids', () => {
  assert.equal(isSafeUiRequestId('abc-123'), true);
  assert.equal(isSafeUiRequestId('a'.repeat(UI_REQUEST_ID_MAX_CHARS)), true);
  assert.equal(isSafeUiRequestId('a'.repeat(UI_REQUEST_ID_MAX_CHARS + 1)), false);
  assert.equal(isSafeUiRequestId(''), false);
  assert.equal(isSafeUiRequestId(null), false);
  assert.equal(isSafeUiRequestId(42), false);
  assert.equal(isSafeUiRequestId('bad\tid'), false);
  assert.equal(isSafeUiRequestId('bad\u001bid'), false);
});

test('bounded closed-id set remembers ids with FIFO eviction', () => {
  assert.equal(UI_CLOSED_REQUEST_MEMORY, 512);
  const closed = createBoundedRequestIdSet(3);
  assert.equal(closed.maxSize, 3);
  assert.equal(closed.add('a'), true);
  assert.equal(closed.add('b'), true);
  assert.equal(closed.add('c'), true);
  assert.equal(closed.size, 3);
  assert.equal(closed.has('a'), true);
  assert.equal(closed.has('b'), true);
  assert.equal(closed.has('c'), true);

  // Re-adding an existing id is a no-op and does not evict or reorder.
  assert.equal(closed.add('a'), false);
  assert.equal(closed.size, 3);
  assert.equal(closed.has('a'), true);

  assert.equal(closed.add('d'), true);
  assert.equal(closed.size, 3);
  assert.equal(closed.has('a'), false);
  assert.equal(closed.has('b'), true);
  assert.equal(closed.has('c'), true);
  assert.equal(closed.has('d'), true);

  assert.equal(closed.add('e'), true);
  assert.equal(closed.has('b'), false);
  assert.equal(closed.has('c'), true);
  assert.equal(closed.has('d'), true);
  assert.equal(closed.has('e'), true);

  // Invalid ids are never remembered.
  assert.equal(closed.add(''), false);
  assert.equal(closed.add('bad\nid'), false);
  assert.equal(closed.add('x'.repeat(UI_REQUEST_ID_MAX_CHARS + 1)), false);
  assert.equal(closed.size, 3);

  assert.equal(closed.delete('c'), true);
  assert.equal(closed.delete('c'), false);
  assert.equal(closed.has('c'), false);
  closed.clear();
  assert.equal(closed.size, 0);
  assert.equal(closed.has('d'), false);
});

test('bounded closed-id set rejects invalid capacity and defaults to the shared bound', () => {
  const closed = createBoundedRequestIdSet();
  assert.equal(closed.maxSize, UI_CLOSED_REQUEST_MEMORY);
  for (const maxSize of [0, -1, 1.5, Number.NaN, Number.MAX_SAFE_INTEGER + 1]) {
    assert.throws(() => createBoundedRequestIdSet(maxSize), RangeError);
  }
});

test('closed decision short-circuit helper only matches safe remembered ids', () => {
  const closed = createBoundedRequestIdSet(2);
  assert.equal(isUiRequestClosed(closed, 'req-1'), false);
  closed.add('req-1');
  assert.equal(isUiRequestClosed(closed, 'req-1'), true);
  assert.equal(isUiRequestClosed(closed, 'req-2'), false);
  assert.equal(isUiRequestClosed(closed, ''), false);
  assert.equal(isUiRequestClosed(closed, null), false);
  assert.equal(isUiRequestClosed(null, 'req-1'), false);
  assert.equal(isUiRequestClosed(new Set(['req-1']), 'req-1'), true);
  assert.equal(isUiRequestClosed({ has: () => false }, 'req-1'), false);
});

test('dialog registry registers, aborts, deletes and aborts all controllers', () => {
  const registry = createUiDialogRegistry();
  assert.equal(registry.size, 0);
  assert.equal(registry.register(''), null);
  assert.equal(registry.register('bad\nid'), null);

  const controller = registry.register('req-1');
  assert.ok(controller instanceof AbortController);
  assert.equal(controller.signal.aborted, false);
  assert.equal(registry.has('req-1'), true);
  assert.equal(registry.size, 1);

  let abortEvents = 0;
  controller.signal.addEventListener('abort', () => {
    abortEvents += 1;
  });

  // Aborting an unknown or unsafe id is a safe no-op.
  assert.equal(registry.abort('unknown'), false);
  assert.equal(registry.abort(''), false);
  assert.equal(registry.abort(null), false);
  assert.equal(abortEvents, 0);

  assert.equal(registry.abort('req-1'), true);
  assert.equal(controller.signal.aborted, true);
  assert.equal(abortEvents, 1);
  assert.equal(registry.abort('req-1'), true);
  assert.equal(abortEvents, 1);

  assert.equal(registry.delete('req-1'), true);
  assert.equal(registry.has('req-1'), false);
  assert.equal(registry.delete('req-1'), false);
  assert.equal(registry.size, 0);

  const first = registry.register('req-2');
  const second = registry.register('req-3');
  const third = registry.register('req-4');
  assert.equal(registry.size, 3);
  let abortAllEvents = 0;
  for (const item of [first, second, third]) {
    item.signal.addEventListener('abort', () => {
      abortAllEvents += 1;
    });
  }
  assert.equal(registry.abortAll(), 3);
  assert.equal(registry.size, 0);
  assert.equal(first.signal.aborted, true);
  assert.equal(second.signal.aborted, true);
  assert.equal(third.signal.aborted, true);
  assert.equal(abortAllEvents, 3);
  assert.equal(registry.abortAll(), 0);
  assert.equal(registry.has('req-2'), false);
});

test('registering the same dialog id aborts the previous controller', () => {
  const registry = createUiDialogRegistry();
  const first = registry.register('req-1');
  const second = registry.register('req-1');
  assert.notEqual(first, second);
  assert.equal(first.signal.aborted, true);
  assert.equal(second.signal.aborted, false);
  assert.equal(registry.size, 1);
  assert.equal(registry.abort('req-1'), true);
  assert.equal(second.signal.aborted, true);
  assert.equal(registry.delete('req-1'), true);
  assert.equal(registry.size, 0);
});
