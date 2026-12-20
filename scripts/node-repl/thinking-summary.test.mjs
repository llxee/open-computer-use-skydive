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

function readSource(...parts) {
  return fs.readFileSync(path.join(electronSrc, ...parts), 'utf8');
}

function extractFunction(source, name) {
  const start = source.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `function ${name} must exist`);
  const next = source.indexOf('\nfunction ', start + 1);
  return next === -1 ? source.slice(start) : source.slice(start, next);
}

test('thinking summary policy model helpers are exported with strict enum and filtering', () => {
  const {
    LLM_THINKING_SUMMARY_POLICIES,
    applyLlmThinkingSummaryPolicy,
    describeLlmOverlayStatus,
    validateLlmOverlayStatus,
    validateThinkingSummaryPolicy,
  } = model;
  assert.ok(Object.isFrozen(LLM_THINKING_SUMMARY_POLICIES));
  assert.deepEqual([...LLM_THINKING_SUMMARY_POLICIES], ['auto', 'off']);
  assert.equal(validateThinkingSummaryPolicy('auto'), 'auto');
  assert.equal(validateThinkingSummaryPolicy('off'), 'off');
  assert.equal(validateThinkingSummaryPolicy('on'), null);
  assert.equal(validateThinkingSummaryPolicy(true), null);
  assert.equal(typeof applyLlmThinkingSummaryPolicy, 'function');

  const status = validateLlmOverlayStatus({
    version: 1,
    phase: 'thinking',
    thinkingSummary: 'summary text',
  });
  const off = applyLlmThinkingSummaryPolicy(status, 'off');
  assert.equal(off.thinkingSummary, null);
  assert.equal(status.thinkingSummary, 'summary text');
  assert.equal(describeLlmOverlayStatus(off).summary, '');
  assert.equal(applyLlmThinkingSummaryPolicy(status, 'auto'), status);
});

test('main UI allowlist, closed result/notification validators and limitation allowlist', () => {
  const mainSource = readSource('main.js');
  const setMatch = mainSource.match(/const UI_REQUEST_METHODS = new Set\(\[([\s\S]*?)\]\);/);
  assert.ok(setMatch, 'UI_REQUEST_METHODS set must exist');
  assert.match(setMatch[1], /'ui\.setThinkingSummary'/);

  const allowlistMatch = mainSource.match(
    /const THINKING_SUMMARY_LIMITATION_ALLOWLIST = Object\.freeze\(\[([\s\S]*?)\]\);/,
  );
  assert.ok(allowlistMatch, 'limitation allowlist must be frozen');
  assert.match(allowlistMatch[1], /'thinking_summary_unavailable'/);
  const quotedLimitations = mainSource.match(/'thinking_summary_[a-z_]+'/g) ?? [];
  assert.ok(quotedLimitations.length > 0);
  for (const literal of quotedLimitations) {
    assert.equal(
      literal,
      "'thinking_summary_unavailable'",
      `only the allowlisted limitation literal may appear: ${literal}`,
    );
  }

  const limitations = extractFunction(mainSource, 'normalizeThinkingSummaryLimitations');
  assert.match(limitations, /Array\.isArray\(value\)/);
  assert.match(limitations, /value\.length === 0/);
  assert.match(limitations, /value\.length !== 1/);
  assert.match(limitations, /THINKING_SUMMARY_LIMITATION_ALLOWLIST\.includes\(value\[0\]\)/);

  const receipt = extractFunction(mainSource, 'validateUiSetThinkingSummaryResult');
  for (const key of ['ok', 'version', 'policy', 'applied', 'limitations']) {
    assert.ok(receipt.includes(`'${key}'`), `result validator must require ${key}`);
  }
  assert.match(receipt, /hasExactKeys\(value, \[/);
  assert.match(receipt, /value\.ok !== true/);
  assert.match(receipt, /value\.version !== 1/);
  assert.match(receipt, /typeof value\.applied !== 'boolean'/);
  assert.match(receipt, /validateThinkingSummaryPolicy\(value\.policy\)/);
  assert.match(receipt, /normalizeThinkingSummaryLimitations\(value\.limitations\)/);

  const notification = extractFunction(mainSource, 'validateUiOverlayThinkingSummaryNotification');
  for (const key of ['version', 'policy', 'limitations']) {
    assert.ok(notification.includes(`'${key}'`), `notification validator must require ${key}`);
  }
  assert.match(notification, /hasExactKeys\(value, \[/);
  assert.match(notification, /value\.version !== 1/);
  assert.match(notification, /validateThinkingSummaryPolicy\(value\.policy\)/);
  assert.match(notification, /normalizeThinkingSummaryLimitations\(value\.limitations\)/);
  assert.equal(notification.includes('applied'), false);

  const exactKeys = extractFunction(mainSource, 'hasExactKeys');
  assert.match(exactKeys, /Object\.keys\(source\)/);
  assert.match(exactKeys, /ownKeys\.length !== keys\.length/);
  assert.match(exactKeys, /hasOwnProperty\.call\(source, key\)/);
});

test('main UI role notification handling and runtime sync wiring', () => {
  const mainSource = readSource('main.js');

  const notificationHandler = extractFunction(mainSource, 'handleUiNotification');
  assert.ok(notificationHandler.includes("'ui.overlayThinkingSummary'"));
  assert.ok(notificationHandler.includes('applyUiThinkingSummaryNotification'));

  const applyNotification = extractFunction(
    mainSource,
    'applyUiThinkingSummaryNotification',
  );
  assert.match(applyNotification, /validateUiOverlayThinkingSummaryNotification/);
  assert.match(applyNotification, /thinkingSummaryPolicy = notification\.policy/);
  assert.match(applyNotification, /thinkingSummaryLimitations = notification\.limitations/);
  assert.match(applyNotification, /thinkingSummaryRuntimeSynced = true/);
  assert.match(applyNotification, /applyThinkingSummaryPolicyToOverlay\(\)/);
  assert.match(applyNotification, /notifyThinkingSummaryChanged\(\)/);

  const sendRequest = extractFunction(mainSource, 'sendUiThinkingSummaryRequest');
  assert.match(sendRequest, /allowedMethods: UI_REQUEST_METHODS/);
  assert.match(sendRequest, /method: 'ui\.setThinkingSummary'/);
  assert.match(sendRequest, /params: \{ version: 1, policy \}/);
  assert.match(sendRequest, /validate: validateUiSetThinkingSummaryResult/);
  assert.match(sendRequest, /timeoutMs: UI_THINKING_SUMMARY_TIMEOUT_MS/);
  // Regression: sendPipeRequest returns { ok, value: validatedResult }; this
  // helper must unwrap .value before callers read response.policy.
  assert.match(sendRequest, /response\.value/);

  const drain = extractFunction(mainSource, 'drainThinkingSummarySync');
  assert.match(drain, /while \(thinkingSummarySyncPending\)/);
  assert.match(drain, /thinkingSummaryPolicy = response\.policy/);
  assert.match(drain, /thinkingSummaryLimitations =/);
  assert.match(drain, /thinkingSummaryRuntimeSynced = true/);
  assert.match(drain, /thinkingSummaryRuntimeSynced = false/);
  assert.match(drain, /applyThinkingSummaryPolicyToOverlay\(\)/);
  assert.match(drain, /notifyThinkingSummaryChanged\(\)/);
  assert.doesNotMatch(drain, /setTimeout|setInterval/);

  const requestSync = extractFunction(mainSource, 'requestThinkingSummarySync');
  assert.match(requestSync, /isUiAttemptCurrent\(roleStates\.ui\.attempt\)/);
  assert.match(requestSync, /thinkingSummarySyncInFlight/);
  assert.match(requestSync, /thinkingSummarySyncPending = true/);

  const connected = extractFunction(mainSource, 'handleRoleConnected');
  assert.match(connected, /requestThinkingSummarySync\(\)/);
  assert.match(connected, /sendUiOverlayProtection/);

  const failure = extractFunction(mainSource, 'handleRoleFailure');
  assert.match(failure, /thinkingSummaryRuntimeSynced = false/);
  assert.match(failure, /notifyThinkingSummaryChanged\(\)/);

  const localSet = extractFunction(mainSource, 'applyLocalThinkingSummaryPolicy');
  assert.match(localSet, /thinkingSummaryPolicy = normalized/);
  assert.match(localSet, /thinkingSummaryRuntimeSynced = false/);
  assert.match(localSet, /applyThinkingSummaryPolicyToOverlay\(\)/);
  assert.match(localSet, /requestThinkingSummarySync\(\)/);
  assert.match(localSet, /notifyThinkingSummaryChanged\(\)/);
});

test('main applies the local policy filter before storing/delivering overlay status', () => {
  const mainSource = readSource('main.js');
  const apply = extractFunction(mainSource, 'applyLlmOverlayStatus');
  const validateIdx = apply.indexOf('validateLlmOverlayStatus(input)');
  const filterIdx = apply.indexOf(
    'applyLlmThinkingSummaryPolicy(normalized, thinkingSummaryPolicy)',
  );
  const storeIdx = apply.indexOf('llmOverlayPayload = normalized');
  assert.ok(validateIdx !== -1, 'must validate incoming status');
  assert.ok(filterIdx !== -1, 'must apply the thinking-summary policy filter');
  assert.ok(storeIdx !== -1, 'must store the filtered status');
  assert.ok(validateIdx < filterIdx, 'validate before policy filter');
  assert.ok(filterIdx < storeIdx, 'policy filter must run before store/dedupe/send');
  assert.doesNotMatch(
    apply,
    /(?:^|[^=!<>])thinkingSummary\s*=(?!=)/m,
    'must never fabricate a summary',
  );
  assert.match(apply, /describeLlmOverlayStatus/);
  assert.match(apply, /ensureLlmStatusOverlayVisible/);

  const overlayPolicy = extractFunction(mainSource, 'applyThinkingSummaryPolicyToOverlay');
  assert.match(overlayPolicy, /applyLlmThinkingSummaryPolicy\(llmOverlayPayload, thinkingSummaryPolicy\)/);
  assert.match(overlayPolicy, /llmOverlayPayload = filtered/);
  assert.match(overlayPolicy, /sendLlmOverlayPayload\(filtered\)/);
  assert.doesNotMatch(overlayPolicy, /thinkingSummary\s*=\s*['"]/);

  const notify = extractFunction(mainSource, 'notifyThinkingSummaryChanged');
  assert.match(notify, /THINKING_SUMMARY_CHANGED_CHANNEL/);
  assert.match(notify, /buildThinkingSummaryState\(\)/);
  assert.match(notify, /mainWindow\.webContents\.send/);
});

test('main IPC handlers are host-renderer trusted and return bounded thinking-summary responses', () => {
  const mainSource = readSource('main.js');
  const handlers = extractFunction(mainSource, 'registerThinkingSummaryHandlers');
  assert.ok(handlers.includes('THINKING_SUMMARY_GET_CHANNEL'));
  assert.ok(handlers.includes('THINKING_SUMMARY_SET_CHANNEL'));
  assert.match(handlers, /event\.senderFrame !== mainWindow\.webContents\.mainFrame/);
  assert.match(handlers, /normalizeThinkingSummaryPolicyInput\(value\)/);
  assert.match(handlers, /return \{ ok: false, error: 'invalid' \};/);
  assert.match(handlers, /applyLocalThinkingSummaryPolicy\(policy\)/);
  assert.match(handlers, /buildThinkingSummaryState\(\)/);
  assert.match(handlers, /ok: true/);
  for (const key of ['policy', 'limitations', 'runtimeSynced']) {
    assert.ok(handlers.includes(`${key}:`), `set response must include ${key}`);
  }
  assert.match(mainSource, /registerThinkingSummaryHandlers\(\);/);

  const normalizeInput = extractFunction(mainSource, 'normalizeThinkingSummaryPolicyInput');
  assert.match(normalizeInput, /value === true[\s\S]*return 'auto'/);
  assert.match(normalizeInput, /value === false[\s\S]*return 'off'/);
  assert.match(normalizeInput, /validateThinkingSummaryPolicy\(value\)/);
});

test('preload exposes only narrow thinking-summary API with validation before invoke', () => {
  const preload = readSource('preload.cjs');
  assert.ok(preload.includes("'skydive:thinking-summary:get'"));
  assert.ok(preload.includes("'skydive:thinking-summary:set'"));
  assert.ok(preload.includes("'skydive:thinking-summary:changed'"));
  assert.match(preload, /getThinkingSummary\(\)/);
  assert.match(preload, /setThinkingSummary\(value\)/);
  assert.match(preload, /onThinkingSummaryChanged\(callback\)/);
  assert.match(
    preload,
    /onThinkingSummaryChanged\(callback\) \{\s*return subscribe\(THINKING_SUMMARY_CHANGED_CHANNEL, callback\);/,
  );

  const start = preload.indexOf('setThinkingSummary(value)');
  const end = preload.indexOf('onThinkingSummaryChanged(callback)', start);
  const setSource = preload.slice(start, end);
  assert.match(setSource, /typeof value === 'boolean'/);
  assert.match(setSource, /value === 'auto'/);
  assert.match(setSource, /value === 'off'/);
  assert.match(setSource, /return Promise\.resolve\(\{ ok: false, error: 'invalid' \}\);/);
  const validationIdx = setSource.indexOf("typeof value === 'boolean'");
  const invalidIdx = setSource.indexOf("ok: false, error: 'invalid'");
  const invokeIdx = setSource.indexOf(
    'ipcRenderer.invoke(THINKING_SUMMARY_SET_CHANNEL, value)',
  );
  assert.ok(validationIdx !== -1 && invalidIdx > validationIdx);
  assert.ok(invokeIdx > invalidIdx, 'invalid input must not reach invoke');

  assert.doesNotMatch(preload, /exposeInMainWorld\(\s*['"][^'"]+['"]\s*,\s*ipcRenderer/);
});

test('host renderer has a wired thinking-summary toggle with honest status detail', () => {
  const html = readSource('renderer/index.html');
  const js = readSource('renderer/renderer.js');
  assert.match(html, /id="thinking-summary-toggle"/);
  assert.match(html, /type="checkbox"/);
  assert.match(html, /Show thinking summary \(思维缩略\)/);
  assert.match(html, /id="thinking-summary-detail"/);
  assert.match(html, /connect-src 'none'/);
  assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)/i);

  assert.match(js, /querySelector\('#thinking-summary-toggle'\)/);
  assert.match(js, /querySelector\('#thinking-summary-detail'\)/);
  assert.match(js, /getThinkingSummary/);
  assert.match(js, /setThinkingSummary/);
  assert.match(js, /onThinkingSummaryChanged/);
  assert.match(js, /checked \? 'auto' : 'off'/);
  assert.match(js, /thinking_summary_unavailable/);
  assert.match(js, /Runtime sync: not synced/);
  assert.match(js, /disabled = !available \|\| thinkingSummaryPending/);
  assert.match(js, /updateThinkingSummaryControl\(\)/);
  assert.match(js, /refreshThinkingSummary\(\)/);
});

test('LLM status overlay remains read-only with no controls or inline scripts', () => {
  const html = readSource('overlay/llm-status-overlay.html');
  assert.match(html, /Content-Security-Policy/i);
  assert.match(html, /default-src 'none'/);
  assert.match(html, /script-src 'self'/);
  assert.match(html, /connect-src 'none'/);
  assert.match(html, /id="llm-status-overlay"/);
  assert.doesNotMatch(html, /<\s*(?:button|input|select|textarea|form)\b/i);
  assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)/i);
  assert.match(html, /<script type="module" src="\.\/llm-status-overlay\.js"><\/script>/);
  assert.equal(html.includes('thinking-summary-toggle'), false);
  assert.equal(html.includes('thinking-summary-detail'), false);
});
