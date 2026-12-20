import test from 'node:test';
import assert from 'node:assert/strict';

import {
  AGENT_ANNOTATION_DEFAULT_TTL_MS,
  AGENT_ANNOTATION_MAX_GRAPHICS,
  AGENT_ANNOTATION_MAX_LABEL_CHARS,
  AGENT_ANNOTATION_MAX_POINTS,
  AGENT_ANNOTATION_MAX_TEXT_CHARS,
  AGENT_CURSOR_COORD_ABS_MAX,
  AGENT_CURSOR_MAX_DURATION_MS,
  AGENT_WINDOW_POINT_MAX,
  mapScreenPointToOverlay,
  mapWindowPointToOverlay,
  resolveAnnotationGraphics,
  shouldAcceptAgentSeq,
  validateAgentCursorPayload,
  validateOverlayAnnotationPayload,
  validateUiChromePayload,
  validateUiStopParams,
  validateUiStopResult,
} from '../../clients/electron/src/overlay/agent-overlay-model.mjs';

const VIEWPORT = Object.freeze({
  width: 800,
  height: 600,
  screenX: 0,
  screenY: 0,
  devicePixelRatio: 2,
});

function validCursor(overrides = {}) {
  return {
    version: 1,
    seq: 1,
    visible: true,
    state: 'moving',
    x: 200,
    y: 100,
    durationMs: 300,
    moveId: 7,
    ...overrides,
  };
}

function validAnnotation(overrides = {}) {
  return {
    version: 1,
    seq: 1,
    clear: false,
    graphics: [
      { kind: 'rect', anchor: { kind: 'windowPoint', x: 100, y: 120 }, label: '按钮' },
      { kind: 'arrow', anchor: { kind: 'screen', x: 200, y: 100, x2: 300, y2: 200 } },
    ],
    ...overrides,
  };
}

test('validates a ui.agentCursor payload and normalizes hidden semantics', () => {
  const moving = validateAgentCursorPayload(validCursor());
  assert.ok(moving);
  assert.equal(moving.version, 1);
  assert.equal(moving.seq, 1);
  assert.equal(moving.visible, true);
  assert.equal(moving.state, 'moving');
  assert.equal(moving.hidden, false);
  assert.equal(moving.x, 200);
  assert.equal(moving.y, 100);
  assert.equal(moving.durationMs, 300);
  assert.equal(moving.moveId, 7);

  assert.equal(validateAgentCursorPayload(validCursor({ state: 'visible' })).hidden, false);
  assert.equal(
    validateAgentCursorPayload(validCursor({ visible: false, state: 'moving' })).hidden,
    true,
  );
  assert.equal(
    validateAgentCursorPayload(validCursor({ visible: true, state: 'hidden' })).hidden,
    true,
  );
  assert.equal(
    validateAgentCursorPayload(validCursor({ visible: false, state: 'hidden' })).hidden,
    true,
  );
  assert.ok(
    validateAgentCursorPayload(
      validCursor({
        x: -AGENT_CURSOR_COORD_ABS_MAX,
        y: AGENT_CURSOR_COORD_ABS_MAX,
        durationMs: AGENT_CURSOR_MAX_DURATION_MS,
        moveId: 0,
      }),
    ),
  );
});

test('rejects malformed ui.agentCursor payloads strictly', () => {
  const missingKey = validCursor();
  delete missingKey.durationMs;
  const cases = [
    null,
    [],
    'cursor',
    validCursor({ version: 2 }),
    validCursor({ seq: 0 }),
    validCursor({ seq: -1 }),
    validCursor({ seq: 1.5 }),
    validCursor({ seq: '1' }),
    validCursor({ visible: 'true' }),
    validCursor({ state: 'idle' }),
    validCursor({ state: null }),
    validCursor({ x: AGENT_CURSOR_COORD_ABS_MAX + 1 }),
    validCursor({ x: -AGENT_CURSOR_COORD_ABS_MAX - 1 }),
    validCursor({ x: 1.5 }),
    validCursor({ y: '100' }),
    validCursor({ durationMs: -1 }),
    validCursor({ durationMs: AGENT_CURSOR_MAX_DURATION_MS + 1 }),
    validCursor({ durationMs: 1.5 }),
    validCursor({ moveId: -1 }),
    validCursor({ moveId: 1000000001 }),
    validCursor({ moveId: 1.5 }),
    validCursor({ extra: true }),
    missingKey,
  ];
  for (const payload of cases) {
    assert.equal(validateAgentCursorPayload(payload), null);
  }
});

test('accepts only strictly newer agent cursor/annotation sequences', () => {
  assert.equal(shouldAcceptAgentSeq(0, 1), true);
  assert.equal(shouldAcceptAgentSeq(3, 4), true);
  assert.equal(shouldAcceptAgentSeq(3, 3), false);
  assert.equal(shouldAcceptAgentSeq(3, 2), false);
  assert.equal(shouldAcceptAgentSeq(0, 0), false);
  assert.equal(shouldAcceptAgentSeq(0, -1), false);
  assert.equal(shouldAcceptAgentSeq(0, null), false);
  assert.equal(shouldAcceptAgentSeq(0, '1'), false);
  assert.equal(shouldAcceptAgentSeq(0, 1.5), false);
});

test('maps absolute screen points to overlay-local CSS pixels with clamping', () => {
  assert.deepEqual(mapScreenPointToOverlay({ x: 200, y: 100 }, VIEWPORT), { x: 100, y: 50 });
  assert.deepEqual(mapScreenPointToOverlay({ x: 0, y: 0 }, VIEWPORT), { x: 0, y: 0 });
  // Just outside the viewport stays reachable through the edge margin.
  assert.deepEqual(mapScreenPointToOverlay({ x: -1, y: -1 }, VIEWPORT), { x: 0, y: 0 });
  assert.deepEqual(mapScreenPointToOverlay({ x: 1610, y: 1210 }, VIEWPORT), { x: 799, y: 599 });
  // Fully offscreen positions are ignored instead of clamped.
  assert.equal(mapScreenPointToOverlay({ x: -1000, y: -1000 }, VIEWPORT), null);
  assert.equal(mapScreenPointToOverlay({ x: 2000, y: 2000 }, VIEWPORT), null);
  // The overlay window's screen origin shifts the local mapping.
  assert.deepEqual(
    mapScreenPointToOverlay({ x: 200, y: 100 }, { ...VIEWPORT, screenX: 100, screenY: 50 }),
    { x: 0, y: 0 },
  );
  // Invalid dpr falls back to 1; invalid viewports/points map to null.
  assert.deepEqual(
    mapScreenPointToOverlay({ x: 100, y: 100 }, { ...VIEWPORT, devicePixelRatio: 0 }),
    { x: 100, y: 100 },
  );
  assert.equal(mapScreenPointToOverlay({ x: 1.5, y: 1 }, VIEWPORT), null);
  assert.equal(mapScreenPointToOverlay({ x: 1, y: 1 }, { width: 0, height: 0 }), null);
  assert.equal(mapScreenPointToOverlay({ x: 1, y: 1 }, null), null);
});

test('maps normalized windowPoints into the viewport like the message overlay', () => {
  assert.deepEqual(mapWindowPointToOverlay({ x: 0, y: 0 }, VIEWPORT), { x: 0, y: 0 });
  assert.deepEqual(
    mapWindowPointToOverlay({ x: AGENT_WINDOW_POINT_MAX, y: AGENT_WINDOW_POINT_MAX }, VIEWPORT),
    { x: 799, y: 599 },
  );
  assert.deepEqual(mapWindowPointToOverlay({ x: 16384, y: 16384 }, VIEWPORT), { x: 400, y: 300 });
  assert.equal(mapWindowPointToOverlay({ x: -1, y: 0 }, VIEWPORT), null);
  assert.equal(mapWindowPointToOverlay({ x: AGENT_WINDOW_POINT_MAX + 1, y: 0 }, VIEWPORT), null);
  assert.equal(mapWindowPointToOverlay({ x: 0, y: 0 }, { width: -1, height: 10 }), null);
});

test('validates ui.overlayAnnotation clear and graphics payloads', () => {
  const cleared = validateOverlayAnnotationPayload({ version: 1, seq: 2, clear: true });
  assert.ok(cleared);
  assert.equal(cleared.clear, true);
  assert.deepEqual(cleared.graphics, []);
  assert.equal(
    validateOverlayAnnotationPayload({ version: 1, seq: 2, clear: true, graphics: [] }).clear,
    true,
  );

  const payload = validateOverlayAnnotationPayload(validAnnotation());
  assert.ok(payload);
  assert.equal(payload.clear, false);
  assert.equal(payload.graphics.length, 2);
  assert.equal(payload.graphics[0].label, '按钮');
  assert.equal(payload.graphics[0].ttlMs, AGENT_ANNOTATION_DEFAULT_TTL_MS);
  assert.deepEqual(payload.graphics[1].anchor, {
    kind: 'screen',
    x: 200,
    y: 100,
    x2: 300,
    y2: 200,
  });

  // Runtime-compatible shape: anchorless graphics and the shared message kinds.
  const runtimeShape = validateOverlayAnnotationPayload({
    version: 1,
    seq: 3,
    graphics: [
      { kind: 'rect' },
      {
        kind: 'highlight',
        anchor: { kind: 'windowPoint', x: 10, y: 20 },
        label: 'here',
        ttlMs: 2000,
      },
      { kind: 'pointer', anchor: { kind: 'windowPoint', x: 1, y: 2 } },
    ],
  });
  assert.ok(runtimeShape);
  assert.equal(runtimeShape.graphics[0].anchor, null);
  assert.equal(runtimeShape.graphics[1].label, 'here');
  assert.equal(runtimeShape.graphics[1].ttlMs, 2000);

  const allKinds = [
    { kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 2 } },
    { kind: 'line', anchor: { kind: 'windowPoint', x: 1, y: 2, x2: 3, y2: 4 } },
    { kind: 'arrow', anchor: { kind: 'screen', x: 1, y: 2, x2: 3, y2: 4 } },
    { kind: 'circle', anchor: { kind: 'screen', x: 1, y: 2 } },
    { kind: 'ellipse', anchor: { kind: 'windowPoint', x: 1, y: 2 } },
    { kind: 'text', anchor: { kind: 'windowPoint', x: 1, y: 2 }, text: '说明' },
    { kind: 'label', anchor: { kind: 'windowPoint', x: 1, y: 2 }, label: '标签' },
    {
      kind: 'polyline',
      anchor: { kind: 'screen', x: 1, y: 2 },
      points: [
        { x: 1, y: 2 },
        { x: 3, y: 4 },
      ],
    },
  ];
  const mixed = validateOverlayAnnotationPayload({
    version: 1,
    seq: 3,
    graphics: allKinds,
  });
  assert.ok(mixed);
  assert.equal(mixed.graphics.length, AGENT_ANNOTATION_MAX_GRAPHICS);
  assert.equal(mixed.graphics[7].points.length, 2);
});

test('rejects malformed ui.overlayAnnotation payloads strictly', () => {
  const manyGraphics = Array.from({ length: AGENT_ANNOTATION_MAX_GRAPHICS + 1 }, () => ({
    kind: 'rect',
    anchor: { kind: 'windowPoint', x: 1, y: 1 },
  }));
  const manyPoints = Array.from({ length: AGENT_ANNOTATION_MAX_POINTS + 1 }, (_, index) => ({
    x: index,
    y: index,
  }));
  const cases = [
    null,
    [],
    validAnnotation({ version: 2 }),
    validAnnotation({ seq: 0 }),
    validAnnotation({ seq: 1.5 }),
    validAnnotation({ clear: 'yes' }),
    validAnnotation({ graphics: undefined }),
    validAnnotation({ graphics: manyGraphics }),
    validAnnotation({ graphics: [{ kind: 'html', anchor: { kind: 'windowPoint', x: 1, y: 1 } }] }),
    validAnnotation({ graphics: [{ kind: 'rect', anchor: { kind: 'element', x: 1, y: 1 } }] }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: -1, y: 1 } }],
    }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 32768, y: 1 } }],
    }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'screen', x: 1000001, y: 1 } }],
    }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1, x2: 2 } }],
    }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1, x2: -1, y2: 2 } }],
    }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1 }, points: [{ x: 1, y: 1 }] }],
    }),
    validAnnotation({
      graphics: [{ kind: 'text', anchor: { kind: 'windowPoint', x: 1, y: 1 } }],
    }),
    validAnnotation({
      graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1 }, text: 'x' }],
    }),
    validAnnotation({
      graphics: [{ kind: 'label', anchor: { kind: 'windowPoint', x: 1, y: 1 } }],
    }),
    validAnnotation({
      graphics: [
        {
          kind: 'polyline',
          anchor: { kind: 'windowPoint', x: 1, y: 1 },
          points: [{ x: 1, y: 1 }],
        },
      ],
    }),
    validAnnotation({
      graphics: [
        { kind: 'brush', anchor: { kind: 'windowPoint', x: 1, y: 1 }, points: [] },
      ],
    }),
    validAnnotation({
      graphics: [
        {
          kind: 'brush',
          anchor: { kind: 'windowPoint', x: 1, y: 1 },
          points: manyPoints,
        },
      ],
    }),
    validAnnotation({
      graphics: [
        {
          kind: 'rect',
          anchor: { kind: 'windowPoint', x: 1, y: 1 },
          label: 'x'.repeat(AGENT_ANNOTATION_MAX_LABEL_CHARS + 1),
        },
      ],
    }),
    validAnnotation({
      graphics: [
        {
          kind: 'text',
          anchor: { kind: 'windowPoint', x: 1, y: 1 },
          text: 'x'.repeat(AGENT_ANNOTATION_MAX_TEXT_CHARS + 1),
        },
      ],
    }),
    validAnnotation({
      graphics: [
        { kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1 }, ttlMs: 10 },
      ],
    }),
    validAnnotation({
      graphics: [
        { kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1 }, ttlMs: 60001 },
      ],
    }),
    validAnnotation({
      graphics: [
        { kind: 'rect', anchor: { kind: 'windowPoint', x: 1, y: 1 }, extra: true },
      ],
    }),
    { version: 1, seq: 1 },
    {
      version: 1,
      seq: 1,
      clear: true,
      graphics: [{ kind: 'rect', anchor: { kind: 'screen', x: 1, y: 1 } }],
    },
  ];
  for (const payload of cases) {
    assert.equal(validateOverlayAnnotationPayload(payload), null);
  }
});

test('sanitizes annotation text without HTML parsing and redacts secrets', () => {
  const payload = validateOverlayAnnotationPayload({
    version: 1,
    seq: 1,
    graphics: [
      {
        kind: 'text',
        anchor: { kind: 'windowPoint', x: 1, y: 1 },
        text: '<script>alert(1)</script>\u202e',
      },
    ],
  });
  assert.ok(payload);
  assert.equal(payload.graphics[0].text, '<script>alert(1)</script>');

  const redacted = validateOverlayAnnotationPayload({
    version: 1,
    seq: 2,
    graphics: [
      {
        kind: 'label',
        anchor: { kind: 'windowPoint', x: 1, y: 1 },
        label: 'password=hunter2',
      },
    ],
  });
  assert.ok(redacted);
  assert.equal(redacted.graphics[0].label.includes('hunter2'), false);
  assert.ok(redacted.graphics[0].label.includes('[redacted]'));
});

test('resolves annotation graphics to overlay-local pixels and drops offscreen ones', () => {
  const payload = validateOverlayAnnotationPayload({
    version: 1,
    seq: 1,
    graphics: [
      // Normalized windowPoint: the top-right and bottom-left corners.
      { kind: 'rect', anchor: { kind: 'windowPoint', x: 32767, y: 0 } },
      // Screen physical pixels map through dpr + window origin.
      { kind: 'circle', anchor: { kind: 'screen', x: 200, y: 100 } },
      // Fully offscreen screen anchor.
      { kind: 'ellipse', anchor: { kind: 'screen', x: 4000, y: 4000 } },
      // A line whose second corner is offscreen keeps its mapped first point.
      { kind: 'line', anchor: { kind: 'screen', x: 200, y: 100, x2: -1000, y2: -1000 } },
      // Anchorless graphics never draw at a guessed position.
      { kind: 'rect' },
      // Offscreen polyline points are filtered; the remaining ones still draw.
      {
        kind: 'polyline',
        anchor: { kind: 'screen', x: 200, y: 100 },
        points: [
          { x: 200, y: 100 },
          { x: 4000, y: 4000 },
          { x: 300, y: 200 },
        ],
      },
    ],
  });
  assert.ok(payload);
  const resolved = resolveAnnotationGraphics(payload.graphics, VIEWPORT);
  assert.equal(resolved.length, 6);

  assert.equal(resolved[0].resolved, true);
  assert.equal(resolved[0].anchorKind, 'windowPoint');
  assert.equal(resolved[0].x, 799);
  assert.equal(resolved[0].y, 0);

  assert.equal(resolved[1].resolved, true);
  assert.equal(resolved[1].anchorKind, 'screen');
  assert.equal(resolved[1].x, 100);
  assert.equal(resolved[1].y, 50);

  assert.equal(resolved[2].resolved, false);
  assert.equal(resolved[2].anchorKind, 'screen');

  assert.equal(resolved[3].resolved, true);
  assert.equal(resolved[3].x, 100);
  assert.equal(resolved[3].y, 50);
  assert.equal(resolved[3].x2, null);
  assert.equal(resolved[3].y2, null);

  assert.equal(resolved[4].resolved, false);
  assert.equal(resolved[4].anchorKind, null);

  assert.equal(resolved[5].resolved, true);
  assert.deepEqual(resolved[5].points, [
    { x: 100, y: 50 },
    { x: 150, y: 100 },
  ]);

  assert.deepEqual(resolveAnnotationGraphics(payload.graphics, { width: 0 }), []);
  assert.deepEqual(resolveAnnotationGraphics(null, VIEWPORT), []);
});

test('validates ui.chrome and ui.stop payloads strictly', () => {
  assert.deepEqual(validateUiChromePayload({ version: 1, stop: { visible: true } }), {
    version: 1,
    stop: { visible: true },
  });
  assert.deepEqual(validateUiChromePayload({ version: 1, stop: { visible: false } }), {
    version: 1,
    stop: { visible: false },
  });
  for (const payload of [
    null,
    { version: 2, stop: { visible: true } },
    { version: 1 },
    { version: 1, stop: null },
    { version: 1, stop: {} },
    { version: 1, stop: { visible: 'yes' } },
    { version: 1, stop: { visible: true, extra: 1 } },
    { version: 1, stop: { visible: true }, extra: 1 },
  ]) {
    assert.equal(validateUiChromePayload(payload), null);
  }

  assert.deepEqual(validateUiStopParams({ version: 1 }), { version: 1 });
  for (const params of [null, {}, { version: 2 }, { version: 1, extra: true }]) {
    assert.equal(validateUiStopParams(params), null);
  }

  assert.deepEqual(validateUiStopResult({ ok: true, version: 1 }), { ok: true, version: 1 });
  for (const result of [
    null,
    {},
    { ok: true },
    { ok: false, version: 1 },
    { ok: 'true', version: 1 },
    { ok: true, version: 2 },
    { ok: true, version: 1, extra: true },
  ]) {
    assert.equal(validateUiStopResult(result), null);
  }
});

// main forwards the normalized payload to the renderer, which re-validates it;
// normalization must therefore be idempotent under strict validation.
test('normalized cursor and annotation payloads re-validate', () => {
  const cursor = validateAgentCursorPayload(validCursor());
  assert.notEqual(cursor, null);
  assert.deepEqual(validateAgentCursorPayload(cursor), cursor);

  const annotation = validateOverlayAnnotationPayload(validAnnotation());
  assert.notEqual(annotation, null);
  assert.deepEqual(validateOverlayAnnotationPayload(annotation), annotation);
});
