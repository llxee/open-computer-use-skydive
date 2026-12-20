import test from 'node:test';
import assert from 'node:assert/strict';

import {
  LLM_MESSAGE_DEFAULT_TTL_MS,
  LLM_MESSAGE_MAX_GRAPHICS,
  LLM_MESSAGE_MAX_REVISION,
  LLM_MESSAGE_MAX_TEXT_CHARS,
  LLM_MESSAGE_QUICK_REPLIES,
  LLM_MESSAGE_REDACTED_TEXT,
  describeQuickReplies,
  resolveOverlayGraphics,
  shouldAcceptOverlaySeq,
  validateOverlayMessagePayload,
  validateOverlayReply,
} from '../../clients/electron/src/overlay/llm-message-model.mjs';

function validPayload(overrides = {}) {
  return {
    version: 1,
    id: 'ovl-1',
    seq: 1,
    sender: 'model',
    sentAt: '2026-12-20T12:00:00Z',
    message: { text: '点击搜索按钮', severity: 'notice', ttlMs: 3000 },
    graphics: [
      {
        kind: 'arrow',
        anchor: { kind: 'windowPoint', x: 100, y: 200, x2: 300, y2: 400 },
        label: '这里',
        ttlMs: 2000,
      },
      {
        kind: 'highlight',
        anchor: { kind: 'element', snapshotId: 'snap_1', elementIndex: 2 },
      },
    ],
    ...overrides,
  };
}

test('validates a model overlay message payload and applies defaults', () => {
  const payload = validateOverlayMessagePayload(validPayload());
  assert.ok(payload);
  assert.equal(payload.sender, 'model');
  assert.equal(payload.message.text, '点击搜索按钮');
  assert.equal(payload.message.severity, 'notice');
  assert.equal(payload.message.ttlMs, 3000);
  assert.equal(payload.graphics.length, 2);
  assert.equal(payload.graphics[0].ttlMs, 2000);
  assert.equal(payload.graphics[1].ttlMs, LLM_MESSAGE_DEFAULT_TTL_MS);
  assert.deepEqual(payload.graphics[1].anchor, {
    kind: 'element',
    snapshotId: 'snap_1',
    elementIndex: 2,
  });

  const defaults = validateOverlayMessagePayload({
    version: 1,
    sender: 'model',
    message: { text: 'hi' },
  });
  assert.ok(defaults);
  assert.equal(defaults.message.severity, 'info');
  assert.equal(defaults.message.ttlMs, LLM_MESSAGE_DEFAULT_TTL_MS);
  assert.equal(defaults.seq, null);
});

test('sanitizes plain text and redacts secrets without HTML parsing', () => {
  const payload = validateOverlayMessagePayload(
    validPayload({
      message: {
        text: '<script>alert(1)</script> \u202e\nnext',
        severity: 'warn',
      },
    }),
  );
  assert.ok(payload);
  const text = payload.message.text;
  assert.ok(text.includes('<script>alert(1)</script>'));
  assert.ok(!text.includes('\u202e'));
  assert.ok(text.includes('\n'));

  const redacted = validateOverlayMessagePayload(
    validPayload({
      message: { text: 'use key sk-super-secret-token-123456' },
    }),
  );
  assert.ok(redacted);
  assert.equal(redacted.message.text.includes('sk-super-secret-token-123456'), false);
  assert.ok(redacted.message.text.includes(LLM_MESSAGE_REDACTED_TEXT));
  assert.equal(redacted.message.text.includes('hunter2'), false);

  const passwordPayload = validateOverlayMessagePayload(
    validPayload({ message: { text: 'password=hunter2' } }),
  );
  assert.ok(passwordPayload);
  assert.equal(passwordPayload.message.text.includes('hunter2'), false);
  assert.ok(passwordPayload.message.text.includes(LLM_MESSAGE_REDACTED_TEXT));
});

test('rejects malformed/excess overlay payloads strictly', () => {
  const tooMany = Array.from({ length: LLM_MESSAGE_MAX_GRAPHICS + 1 }, () => ({
    kind: 'rect',
    anchor: { kind: 'windowPoint', x: 1, y: 1 },
  }));
  const cases = [
    null,
    [],
    validPayload({ version: 2 }),
    validPayload({ sender: 'system' }),
    validPayload({ extra: true }),
    validPayload({ seq: -1 }),
    validPayload({ message: { text: '   ' }, graphics: [] }),
    validPayload({ message: { text: 'x'.repeat(LLM_MESSAGE_MAX_TEXT_CHARS + 1) } }),
    validPayload({ message: { text: 'hi', severity: 'critical' } }),
    validPayload({ message: { text: 'hi', ttlMs: 10 } }),
    validPayload({ message: { text: 'hi', html: '<b>x</b>' } }),
    validPayload({ message: null, graphics: [] }),
    validPayload({ message: { text: 'hi' }, graphics: tooMany }),
    validPayload({ message: { text: 'hi' }, graphics: [{ kind: 'html' }] }),
    validPayload({ message: { text: 'hi' }, graphics: [{ kind: 'label' }] }),
    validPayload({
      message: { text: 'hi' },
      graphics: [{ kind: 'rect', anchor: { kind: 'screen', x: 1, y: 1 } }],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 32768, y: 1 } }],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: -1, y: 1 } }],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [{ kind: 'line', anchor: { kind: 'windowPoint', x: 1, y: 1, x2: 2 } }],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: { kind: 'element', snapshotId: 'snap_1', elementIndex: 1, x: 2, y: 2 },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [{ kind: 'rect', anchor: { kind: 'element', snapshotId: 'snap_1' } }],
    }),
    // Additive runtime-resolved frame: strictly validated for element anchors only.
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 1,
            frame: { x: 1, y: 2, width: 3 },
          },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 1,
            frame: { x: 1, y: 2, width: 3, height: 4, extra: 5 },
          },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 1,
            frame: { x: 1.5, y: 2, width: 3, height: 4 },
          },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 1,
            frame: { x: 1000001, y: 2, width: 3, height: 4 },
          },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 1,
            frame: { x: 1, y: 2, width: 0, height: 4 },
          },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 1,
            frame: { x: 1, y: 2, width: 3, height: -4 },
          },
        },
      ],
    }),
    validPayload({
      message: { text: 'hi' },
      graphics: [
        {
          kind: 'rect',
          anchor: {
            kind: 'windowPoint',
            x: 1,
            y: 2,
            frame: { x: 1, y: 2, width: 3, height: 4 },
          },
        },
      ],
    }),
    validPayload({ clear: true }),
  ];
  for (const payload of cases) {
    assert.equal(validateOverlayMessagePayload(payload), null);
  }
});

test('accepts explicit clear payload and rejects clear with content', () => {
  const clear = validateOverlayMessagePayload({
    version: 1,
    seq: 5,
    sender: 'model',
    clear: true,
  });
  assert.ok(clear);
  assert.equal(clear.clear, true);
  assert.equal(clear.message, null);
  assert.deepEqual(clear.graphics, []);
  assert.equal(
    validateOverlayMessagePayload({
      version: 1,
      seq: 6,
      sender: 'model',
      clear: true,
      message: { text: 'late' },
    }),
    null,
  );
});

test('validates additive overlay message revisions strictly', () => {
  const normalized = validateOverlayMessagePayload(validPayload({ id: 'msg-1', revision: 1 }));
  assert.ok(normalized);
  assert.equal(normalized.id, 'msg-1');
  assert.equal(normalized.revision, 1);
  assert.equal(Object.prototype.hasOwnProperty.call(normalized, 'idempotencyKey'), false);

  const advanced = validateOverlayMessagePayload(validPayload({ id: 'msg-1', revision: LLM_MESSAGE_MAX_REVISION }));
  assert.ok(advanced);
  assert.equal(advanced.revision, LLM_MESSAGE_MAX_REVISION);

  // Omitted/null revision normalizes to null (consistent with other optional fields).
  assert.equal(validateOverlayMessagePayload(validPayload()).revision, null);
  assert.equal(validateOverlayMessagePayload(validPayload({ revision: null })).revision, null);

  const { id: _omittedId, ...withoutId } = validPayload();
  const invalid = [
    { ...withoutId, revision: 1 },
    validPayload({ id: '', revision: 1 }),
    validPayload({ id: null, revision: 1 }),
    validPayload({ revision: 0 }),
    validPayload({ revision: -1 }),
    validPayload({ revision: LLM_MESSAGE_MAX_REVISION + 1 }),
    validPayload({ revision: 1.5 }),
    validPayload({ revision: '1' }),
    validPayload({ revision: true }),
    validPayload({ revision: Number.NaN }),
    validPayload({ revision: 1, idempotencyKey: 'k1' }),
    validPayload({ idempotencyKey: 'k1' }),
    {
      version: 1,
      seq: 1,
      sender: 'model',
      clear: true,
      id: 'msg-1',
      revision: 1,
    },
    {
      version: 1,
      seq: 1,
      sender: 'model',
      clear: true,
      revision: null,
    },
  ];
  for (const payload of invalid) {
    assert.equal(validateOverlayMessagePayload(payload), null);
  }
});

test('sequence ordering drops stale and duplicate messages', () => {
  assert.equal(shouldAcceptOverlaySeq(0, 1), true);
  assert.equal(shouldAcceptOverlaySeq(0, null), true);
  assert.equal(shouldAcceptOverlaySeq(3, 4), true);
  assert.equal(shouldAcceptOverlaySeq(3, 3), false);
  assert.equal(shouldAcceptOverlaySeq(3, 2), false);
  assert.equal(shouldAcceptOverlaySeq(3, -1), false);
});

test('resolves and clamps windowPoint graphics inside the viewport', () => {
  const message = validateOverlayMessagePayload(
    validPayload({
      graphics: [
        {
          kind: 'arrow',
          anchor: { kind: 'windowPoint', x: 32767, y: 0, x2: 0, y2: 32767 },
          label: 'edge',
        },
        {
          kind: 'rect',
          anchor: { kind: 'windowPoint', x: 16384, y: 16384 },
        },
        {
          kind: 'highlight',
          anchor: { kind: 'element', snapshotId: 'snap_1', elementIndex: 1 },
        },
      ],
    }),
  );
  assert.ok(message);
  const resolved = resolveOverlayGraphics(message, { width: 801, height: 601 });
  assert.equal(resolved.length, 3);
  assert.equal(resolved[0].resolved, true);
  assert.equal(resolved[0].x, 800);
  assert.equal(resolved[0].y, 0);
  assert.equal(resolved[0].x2, 0);
  assert.equal(resolved[0].y2, 600);
  assert.equal(resolved[0].label, 'edge');
  assert.equal(resolved[1].x, 400);
  assert.equal(resolved[1].y, 300);
  assert.equal(resolved[2].resolved, false);
  assert.equal(resolved[2].fallback, true);
  assert.equal(resolved[2].anchorKind, 'element');
  assert.ok(resolved[2].x >= 0 && resolved[2].x <= 800);
  assert.ok(resolved[2].y >= 0 && resolved[2].y <= 600);

  // Invalid viewports clamp to safe zero bounds rather than throwing.
  const tiny = resolveOverlayGraphics(message, { width: 1, height: 1 });
  for (const g of tiny) {
    assert.equal(g.x, 0);
    assert.equal(g.y, 0);
  }
});

test('resolves runtime-provided element anchor frames to overlay-local CSS pixels', () => {
  const message = validateOverlayMessagePayload(
    validPayload({
      graphics: [
        {
          kind: 'highlight',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 2,
            frame: { x: 200, y: 100, width: 120, height: 60 },
          },
        },
        {
          kind: 'rect',
          anchor: { kind: 'element', snapshotId: 'snap_1', elementIndex: 3 },
        },
        {
          kind: 'circle',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 4,
            frame: { x: 4000, y: 4000, width: 100, height: 100 },
          },
        },
      ],
    }),
  );
  assert.ok(message);
  assert.deepEqual(message.graphics[0].anchor.frame, {
    x: 200,
    y: 100,
    width: 120,
    height: 60,
  });

  const viewport = {
    width: 800,
    height: 600,
    screenX: 0,
    screenY: 0,
    devicePixelRatio: 2,
  };
  const resolved = resolveOverlayGraphics(message, viewport);
  assert.equal(resolved[0].resolved, true);
  assert.equal(resolved[0].fallback, false);
  assert.equal(resolved[0].anchorKind, 'element');
  assert.equal(resolved[0].x, 130);
  assert.equal(resolved[0].y, 65);

  // Absent frame keeps the safe fallback.
  assert.equal(resolved[1].resolved, false);
  assert.equal(resolved[1].fallback, true);
  assert.equal(resolved[1].x, 400);
  assert.equal(resolved[1].y, 240);

  // A frame outside the overlay viewport is ignored instead of clamped.
  assert.equal(resolved[2].resolved, false);
  assert.equal(resolved[2].fallback, true);

  // The overlay window's screen origin shifts the local mapping.
  const shifted = resolveOverlayGraphics(message, { ...viewport, screenX: -100, screenY: 50 });
  assert.equal(shifted[0].resolved, true);
  assert.equal(shifted[0].x, 230);
  assert.equal(shifted[0].y, 15);

  // Partially visible frames clamp to the viewport edge.
  const partial = validateOverlayMessagePayload(
    validPayload({
      graphics: [
        {
          kind: 'pointer',
          anchor: {
            kind: 'element',
            snapshotId: 'snap_1',
            elementIndex: 5,
            frame: { x: -50, y: -50, width: 100, height: 100 },
          },
        },
      ],
    }),
  );
  const partialResolved = resolveOverlayGraphics(partial, { ...viewport, devicePixelRatio: 1 });
  assert.equal(partialResolved[0].resolved, true);
  assert.equal(partialResolved[0].x, 0);
  assert.equal(partialResolved[0].y, 0);
});

test('validates explicit reply panel submissions', () => {
  for (const quick of LLM_MESSAGE_QUICK_REPLIES) {
    const reply = validateOverlayReply({
      version: 1,
      kind: 'quick',
      quickReply: quick.id,
    });
    assert.deepEqual(reply, {
      version: 1,
      kind: 'quick',
      quickReply: quick.id,
    });
  }
  assert.deepEqual(
    validateOverlayReply({ version: 1, kind: 'text', text: '  用搜索框  ' }),
    { version: 1, kind: 'text', text: '用搜索框' },
  );
  const invalid = [
    null,
    { version: 2, kind: 'quick', quickReply: 'ack' },
    { version: 1, kind: 'quick' },
    { version: 1, kind: 'quick', quickReply: 'approve' },
    { version: 1, kind: 'quick', quickReply: 'ack', text: 'x' },
    { version: 1, kind: 'quick', quickReply: 'ack', extra: true },
    { version: 1, kind: 'text' },
    { version: 1, kind: 'text', text: '   ' },
    { version: 1, kind: 'text', text: 'x'.repeat(501) },
    { version: 1, kind: 'text', text: 'bad\u202etext' },
    { version: 1, kind: 'text', text: 'bad\u0007bell' },
    { version: 1, kind: 'text', text: 'hi', quickReply: 'ack' },
    { version: 1, kind: 'other', text: 'hi' },
  ];
  for (const reply of invalid) {
    assert.equal(validateOverlayReply(reply), null);
  }
});

test('exposes fixed quick reply labels and never model-supplied ones', () => {
  const quick = describeQuickReplies();
  assert.deepEqual(
    quick.map((item) => item.id),
    ['ack', 'ignore', 'stop', 'clarify'],
  );
  assert.deepEqual(
    quick.map((item) => item.label),
    ['确认/知道了', '忽略/关闭', '停止', '需要澄清'],
  );
});
