import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const electronSrc = path.resolve(here, '../../clients/electron/src');
const modelUrl = pathToFileURL(
  path.join(electronSrc, 'overlay/llm-status-model.mjs'),
).href;
const model = await import(modelUrl);

const {
  LLM_ACTIVE_PHASES,
  LLM_OVERLAY_SCHEMA_VERSION,
  LLM_PHASE_LABELS,
  LLM_REDACTED_TEXT,
  LLM_THINKING_SUMMARY_LABEL,
  LLM_THINKING_SUMMARY_MAX_CHARS,
  LLM_THINKING_SUMMARY_POLICIES,
  LLM_WAIT_NOTICE_SLOW_TEXT,
  LLM_WAIT_NOTICE_SLOW_THRESHOLD_MS,
  LLM_WAIT_NOTICE_THRESHOLD_MS,
  LLM_WAIT_NOTICE_WAITING_TEXT,
  applyLlmThinkingSummaryPolicy,
  describeLlmOverlayStatus,
  describeWaitingFtNotice,
  isLlmOverlayActivePhase,
  validateLlmOverlayStatus,
  validateThinkingSummaryPolicy,
} = model;

function readSource(...parts) {
  return fs.readFileSync(path.join(electronSrc, ...parts), 'utf8');
}

function extractFunction(source, name) {
  const start = source.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `function ${name} must exist`);
  const next = source.indexOf('\nfunction ', start + 1);
  return next === -1 ? source.slice(start) : source.slice(start, next);
}

test('LLM overlay model exposes the exact required Chinese labels', () => {
  assert.equal(LLM_OVERLAY_SCHEMA_VERSION, 1);
  assert.equal(LLM_PHASE_LABELS.waiting_ft, '等待FT');
  assert.equal(LLM_PHASE_LABELS.thinking, '思考中');
  assert.equal(LLM_PHASE_LABELS.designing_action, '设计动作中');
  assert.equal(LLM_PHASE_LABELS.requesting_images, '获取画面');
  assert.equal(LLM_THINKING_SUMMARY_LABEL, '思维缩略');
  assert.equal(LLM_THINKING_SUMMARY_MAX_CHARS, 120);
  assert.ok(LLM_ACTIVE_PHASES.includes('waiting_ft'));
  assert.ok(LLM_ACTIVE_PHASES.includes('thinking'));
  assert.ok(LLM_ACTIVE_PHASES.includes('designing_action'));
  assert.ok(isLlmOverlayActivePhase('thinking'));
  assert.equal(isLlmOverlayActivePhase('done'), false);

  assert.equal(
    describeLlmOverlayStatus({ version: 1, phase: 'waiting_ft' }).label,
    '等待FT',
  );
  assert.equal(
    describeLlmOverlayStatus({ version: 1, phase: 'thinking' }).label,
    '思考中',
  );
  assert.equal(
    describeLlmOverlayStatus({ version: 1, phase: 'designing_action' }).label,
    '设计动作中',
  );
});

test('waiting_ft wait notice only appears at 5s and 30s thresholds', () => {
  assert.equal(LLM_WAIT_NOTICE_THRESHOLD_MS, 5000);
  assert.equal(LLM_WAIT_NOTICE_SLOW_THRESHOLD_MS, 30000);
  assert.equal(LLM_WAIT_NOTICE_WAITING_TEXT, 'Provider 尚未返回首个 token，仍在等待');
  assert.equal(LLM_WAIT_NOTICE_SLOW_TEXT, '响应异常缓慢，可继续等待或手动停止');

  const base = '2026-12-20T12:00:00.000Z';
  const baseMs = Date.parse(base);
  const status = {
    version: 1,
    phase: 'waiting_ft',
    updatedAt: base,
  };

  const before = describeLlmOverlayStatus(status, baseMs + 4999);
  assert.equal(before.visible, true);
  assert.equal(before.label, '等待FT');
  assert.equal(before.notice, '');

  const atFive = describeLlmOverlayStatus(
    status,
    baseMs + LLM_WAIT_NOTICE_THRESHOLD_MS,
  );
  assert.equal(atFive.label, '等待FT');
  assert.equal(atFive.notice, LLM_WAIT_NOTICE_WAITING_TEXT);

  const beforeSlow = describeLlmOverlayStatus(
    status,
    baseMs + LLM_WAIT_NOTICE_SLOW_THRESHOLD_MS - 1,
  );
  assert.equal(beforeSlow.notice, LLM_WAIT_NOTICE_WAITING_TEXT);

  const atSlow = describeLlmOverlayStatus(
    status,
    baseMs + LLM_WAIT_NOTICE_SLOW_THRESHOLD_MS,
  );
  assert.equal(atSlow.label, '等待FT');
  assert.equal(atSlow.notice, LLM_WAIT_NOTICE_SLOW_TEXT);

  const muchLater = describeLlmOverlayStatus(status, baseMs + 120000);
  assert.equal(muchLater.notice, LLM_WAIT_NOTICE_SLOW_TEXT);

  // Pure helper agrees and handles missing/invalid input, other phases and
  // clock skew by returning no notice.
  assert.equal(describeWaitingFtNotice(status, baseMs + 5000), LLM_WAIT_NOTICE_WAITING_TEXT);
  assert.equal(describeWaitingFtNotice({ phase: 'thinking', updatedAt: base }, baseMs + 60000), '');
  assert.equal(describeWaitingFtNotice({ phase: 'waiting_ft' }, baseMs + 60000), '');
  assert.equal(describeWaitingFtNotice({ phase: 'waiting_ft', updatedAt: 'bad' }, baseMs), '');
  assert.equal(describeWaitingFtNotice(status, Number.NaN), '');
  assert.equal(describeWaitingFtNotice(status, baseMs - 1000), '');
  assert.equal(
    describeLlmOverlayStatus({ version: 1, phase: 'thinking', updatedAt: base }, baseMs + 60000).notice,
    '',
  );
  assert.equal(
    describeLlmOverlayStatus({ version: 1, phase: 'thinking' }).notice,
    '',
  );
});

test('LLM thinking summary policy helpers fail closed and never fabricate summaries', () => {
  assert.ok(Object.isFrozen(LLM_THINKING_SUMMARY_POLICIES));
  assert.deepEqual([...LLM_THINKING_SUMMARY_POLICIES], ['auto', 'off']);
  for (const valid of ['auto', 'off']) {
    assert.equal(validateThinkingSummaryPolicy(valid), valid);
  }
  for (const invalid of [
    null,
    undefined,
    true,
    false,
    0,
    1,
    '',
    'on',
    'OFF',
    ' off',
    [],
    {},
  ]) {
    assert.equal(
      validateThinkingSummaryPolicy(invalid),
      null,
      `invalid policy must be rejected: ${String(invalid)}`,
    );
  }

  const thinking = validateLlmOverlayStatus({
    version: 1,
    phase: 'thinking',
    thinkingSummary: 'drafting plan',
  });
  assert.ok(thinking);
  assert.equal(thinking.thinkingSummary, 'drafting plan');

  const auto = applyLlmThinkingSummaryPolicy(thinking, 'auto');
  assert.strictEqual(auto, thinking);
  const autoView = describeLlmOverlayStatus(auto);
  assert.equal(autoView.visible, true);
  assert.equal(autoView.label, '思考中');
  assert.equal(autoView.summary, 'drafting plan');
  assert.equal(autoView.summaryLabel, '思维缩略');

  const off = applyLlmThinkingSummaryPolicy(thinking, 'off');
  assert.notEqual(off, thinking);
  assert.equal(thinking.thinkingSummary, 'drafting plan');
  assert.equal(off.thinkingSummary, null);
  const offView = describeLlmOverlayStatus(off);
  assert.equal(offView.visible, true);
  assert.equal(offView.label, '思考中');
  assert.equal(offView.summary, '');
  assert.equal(offView.summaryLabel, '');

  // Empty summary keeps the exact 思考中 label with no summary line, and no
  // policy ever fabricates a summary from null.
  const emptyView = describeLlmOverlayStatus({ version: 1, phase: 'thinking' });
  assert.equal(emptyView.visible, true);
  assert.equal(emptyView.label, '思考中');
  assert.equal(emptyView.summary, '');
  assert.equal(emptyView.summaryLabel, '');
  const noSummary = applyLlmThinkingSummaryPolicy(
    validateLlmOverlayStatus({ version: 1, phase: 'thinking' }),
    'auto',
  );
  assert.equal(noSummary.thinkingSummary, null);
  assert.equal(describeLlmOverlayStatus(noSummary).summary, '');

  assert.equal(applyLlmThinkingSummaryPolicy(thinking, 'bogus'), null);
  assert.equal(applyLlmThinkingSummaryPolicy(null, 'off'), null);
});

test('LLM overlay validation bounds and redacts thinking summary and fails closed', () => {
  const minimal = validateLlmOverlayStatus({ version: 1, phase: 'waiting_ft' });
  assert.deepEqual(minimal, {
    version: 1,
    phase: 'waiting_ft',
    thinkingSummary: null,
    turnId: null,
    step: null,
    seq: null,
    updatedAt: null,
  });

  // Summary only retained during thinking, redacted and capped.
  const secretSummary =
    'thinking sk-secret-overlay-123 password=hunter2 ' + '思'.repeat(180);
  const thinking = validateLlmOverlayStatus({
    version: 1,
    phase: 'thinking',
    thinkingSummary: secretSummary,
    turnId: 3,
    step: 2,
    seq: 9,
    updatedAt: '2026-12-20T12:00:00.1234567Z',
  });
  assert.ok(thinking);
  assert.equal(thinking.phase, 'thinking');
  assert.ok(Array.from(thinking.thinkingSummary).length <= LLM_THINKING_SUMMARY_MAX_CHARS);
  assert.equal(thinking.thinkingSummary.includes('sk-secret-overlay-123'), false);
  assert.equal(thinking.thinkingSummary.includes('hunter2'), false);
  assert.ok(thinking.thinkingSummary.includes(LLM_REDACTED_TEXT));
  assert.equal(thinking.turnId, 3);
  assert.equal(thinking.step, 2);
  assert.equal(thinking.seq, 9);
  assert.equal(thinking.updatedAt, '2026-12-20T12:00:00.123Z');

  const designing = validateLlmOverlayStatus({
    version: 1,
    phase: 'designing_action',
    thinkingSummary: 'must not leak into action phase',
  });
  assert.ok(designing);
  assert.equal(designing.thinkingSummary, null);
  const designView = describeLlmOverlayStatus(designing);
  assert.equal(designView.visible, true);
  assert.equal(designView.label, '设计动作中');
  assert.equal(designView.summary, '');
  assert.equal(designView.summaryLabel, '');

  const thinkingView = describeLlmOverlayStatus(thinking);
  assert.equal(thinkingView.visible, true);
  assert.equal(thinkingView.label, '思考中');
  assert.ok(thinkingView.summary.length > 0);
  assert.equal(thinkingView.summaryLabel, '思维缩略');

  // Hidden phases and invalid payloads fail closed.
  for (const phase of ['idle', 'unavailable', 'closed']) {
    const view = describeLlmOverlayStatus({ version: 1, phase });
    assert.equal(view.visible, false, `phase ${phase} must be hidden`);
    assert.equal(view.label, '');
  }
  assert.equal(describeLlmOverlayStatus(null).visible, false);
  assert.equal(describeLlmOverlayStatus({ version: 2, phase: 'thinking' }).visible, false);
  assert.equal(describeLlmOverlayStatus({ version: 1, phase: 'invented' }).visible, false);

  const rejected = [
    null,
    [],
    { phase: 'waiting_ft' },
    { version: 2, phase: 'waiting_ft' },
    { version: 1, phase: 'bogus' },
    { version: 1, phase: 'thinking', extra: 'nope' },
    { version: 1, phase: 'thinking', prompt: 'PROMPT_SENTINEL' },
    { version: 1, phase: 'thinking', thinkingSummary: 42 },
    { version: 1, phase: 'thinking', thinkingSummary: 'line\nbreak' },
    { version: 1, phase: 'thinking', thinkingSummary: 'x'.repeat(513) },
    { version: 1, phase: 'thinking', turnId: -1 },
    { version: 1, phase: 'thinking', step: 1.5 },
    { version: 1, phase: 'thinking', seq: '1' },
    { version: 1, phase: 'thinking', updatedAt: 'not-a-time' },
    { version: 1, phase: 'waiting_ft', cancel: true },
  ];
  for (const payload of rejected) {
    assert.equal(
      validateLlmOverlayStatus(payload),
      null,
      `payload must be rejected: ${JSON.stringify(payload)}`,
    );
  }
});

test('LLM overlay assets are read-only, strict CSP, and never render HTML', () => {
  const html = readSource('overlay/llm-status-overlay.html');
  const js = readSource('overlay/llm-status-overlay.js');
  const css = readSource('overlay/llm-status-overlay.css');
  const preload = readSource('overlay/llm-status-overlay-preload.cjs');

  assert.match(html, /Content-Security-Policy/i);
  assert.match(html, /default-src 'none'/);
  assert.match(html, /script-src 'self'/);
  assert.match(html, /style-src 'self'/);
  assert.match(html, /connect-src 'none'/);
  assert.match(html, /id="llm-status-overlay"/);
  assert.match(html, /id="llm-phase-label"/);
  assert.match(html, /id="llm-summary-row"/);
  assert.match(html, /id="llm-wait-notice-row"/);
  assert.match(html, /id="llm-wait-notice"/);
  assert.match(html, /src="\.\/llm-status-overlay\.js"/);
  assert.match(html, /href="\.\/llm-status-overlay\.css"/);
  assert.doesNotMatch(html, /<\s*(?:button|input|select|textarea|form)\b/i);
  assert.doesNotMatch(js, /innerHTML|outerHTML|insertAdjacentHTML|document\.write/);
  assert.doesNotMatch(js, /addEventListener\(\s*['"]click['"]/);
  assert.doesNotMatch(js, /approve|deny|拒绝|允许/i);
  assert.doesNotMatch(js, /cancel|取消/i);
  assert.match(js, /describeLlmOverlayStatus/);
  assert.match(js, /llm-wait-notice-row/);
  assert.match(js, /view\.notice/);
  assert.match(css, /background:\s*transparent/);
  assert.match(css, /font-size:\s*16px/);
  assert.match(css, /\.notice-row\b/);

  assert.match(preload, /contextBridge\.exposeInMainWorld/);
  assert.match(preload, /['"]skydiveLlmOverlay['"]/);
  assert.match(preload, /getStatus\(\)/);
  assert.match(preload, /onStatus\(callback\)/);
  assert.match(preload, /skydive:llm-status:get/);
  assert.match(preload, /skydive:llm-status:changed/);
  assert.doesNotMatch(preload, /updateStatus|showStatus|hideStatus|reportStatus/);
  assert.doesNotMatch(preload, /skydive:llm-status:(?:update|show|hide)/);
});

test('Electron main owns trusted LLM overlay state, fail-closed protection and non-focus bridge', () => {
  const mainSource = readSource('main.js');
  const preloadSource = readSource('preload.cjs');

  // Priority target UI-only bridge receives runtime ui.overlayStatus notifications.
  const uiNotification = extractFunction(mainSource, 'handleUiNotification');
  assert.ok(uiNotification.includes("'ui.overlayStatus'"));
  assert.ok(uiNotification.includes('applyLlmOverlayStatus'));

  const apply = extractFunction(mainSource, 'applyLlmOverlayStatus');
  assert.match(apply, /validateLlmOverlayStatus/);
  assert.match(apply, /describeLlmOverlayStatus/);
  assert.match(apply, /llmOverlayLastSeq/);
  assert.match(apply, /ensureLlmStatusOverlayVisible/);
  assert.match(apply, /LLM_OVERLAY_TERMINAL_TTL_MS/);

  assert.match(mainSource, /createStatusCoalescer\(/);
  assert.match(mainSource, /skydive:llm-status:get/);
  assert.match(mainSource, /skydive:llm-status:changed/);
  assert.match(mainSource, /LLM_OVERLAY_PRELOAD/);
  assert.match(mainSource, /LLM_OVERLAY_ENTRY/);
  assert.match(mainSource, /registerLlmStatusOverlayHandlers\(\);/);

  const createOverlay = extractFunction(mainSource, 'createLlmStatusOverlayWindow');
  for (const snippet of [
    'transparent: true',
    'backgroundColor: \'#00000000\'',
    'contextIsolation: true',
    'nodeIntegration: false',
    'sandbox: true',
    'focusable: false',
    'show: false',
    'alwaysOnTop: true',
    'skipTaskbar: true',
    'setIgnoreMouseEvents(true)',
    'setContentProtection(true)',
    'content_protection_unavailable',
    'llmOverlayContentProtectionFailed = true',
  ]) {
    assert.ok(
      createOverlay.includes(snippet),
      `createLlmStatusOverlayWindow must include ${snippet}`,
    );
  }
  const ensureVisible = extractFunction(mainSource, 'ensureLlmStatusOverlayVisible');
  for (const snippet of [
    'showInactive()',
    'setContentProtection(true)',
    'setFocusable(false)',
    'setIgnoreMouseEvents(true)',
    'llmOverlayContentProtectionFailed = true',
    'win.destroy()',
  ]) {
    assert.ok(ensureVisible.includes(snippet), `overlay show must include ${snippet}`);
  }
  const getHandler = extractFunction(mainSource, 'registerLlmStatusOverlayHandlers');
  assert.match(getHandler, /event\.senderFrame !== llmOverlayWindow\.webContents\.mainFrame/);
  assert.match(getHandler, /validateLlmOverlayStatus/);

  // Main renderer preload is unchanged in trust boundary: no overlay update path.
  assert.equal(preloadSource.includes('overlayStatus'), false);
  assert.equal(preloadSource.includes('llm-status'), false);

  // Overlay is not opened from main window creation; hidden/cleaned on quit.
  const createMain = extractFunction(mainSource, 'createMainWindow');
  assert.equal(createMain.includes('createLlmStatusOverlayWindow'), false);
  assert.equal(createMain.includes('ensureLlmStatusOverlayVisible'), false);
  assert.match(mainSource, /app\.on\('before-quit'[\s\S]*?destroyLlmStatusOverlayWindow/);
});
