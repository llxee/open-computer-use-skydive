#!/usr/bin/env node
// Realtime set_value/type_text E2E scenario (static-authored; run on a real
// interactive Windows desktop in a future session):
//   - starts runtime serve + extended WPF fixture (editTarget TextBox recording
//     -StateFile/-EditOutFile) + Electron reference host;
//   - negotiates, starts a session, grants capture consent (allow);
//   - observes the fixture window and submits set_value on editTarget, waits for
//     ok/delivered and verifies the fixture edit text file/state;
//   - re-observes and submits type_text on editTarget, waits for ok/delivered
//     and verifies the appended fixture text;
//   - stale snapshot: observe, queue set_value, re-observe, then submit; the
//     runtime rejects the queued action with error/not_started +
//     action/snapshot_expired and the edit text is unchanged;
//   - stale geometry: observe, queue set_value, move the fixture window, then
//     submit; the runtime rejects it with error/not_started +
//     action/stale_target and the edit text is unchanged;
//   - asserts no verifyButton click side effect (no click file/title change),
//     media stays streaming, no media files are written, and tears down
//     media/session/processes with the shared harness cleanup.
//
// The WPF TextBox is not a native Edit HWND, so the runtime is started with
// OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK=1 by default for
// type_text's documented ValuePattern fallback; pass --no-uia-text-fallback
// to disable it.
//
// Usage:
//   node scripts/tests/skydive/actions-text.mjs --out <dir> [--repo <dir>]
//     [--cdp-port 9222] [--fixture wpf]
//     [--fixture-title "OCU Actions Text Fixture"] [--consent-hold-ms 400]
//     [--set-value "OCU set value OK"] [--type-text " typed"]
//     [--no-uia-text-fallback] [--runtime-exe <path>] [--electron-exe <path>]
//
// WPF-only: the WinForms fixture lacks editTarget/recordEditButton and edit
// output recording, so non-wpf --fixture values are rejected with exit code 2.

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { readUiSnapshot, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';
import {
  MEDIA_EXT_RE,
  RealtimeHarness,
  addCleanupChecks,
  diffArrays,
  snapshotMediaFiles,
} from './lib/harness.mjs';

const args = parseArgs();
const rawFixture = args.fixture === undefined ? 'wpf' : String(args.fixture);
const fixtureKind = rawFixture.trim().toLowerCase();
if (fixtureKind !== 'wpf') {
  console.error(
    `actions-text.mjs --fixture accepts only "wpf": the winforms fixture lacks editTarget/recordEditButton and edit output recording required for set_value/type_text (got ${JSON.stringify(rawFixture)}).`,
  );
  process.exit(2);
}
const consentHoldMs = numberArg(args.consentHoldMs, 400);
const setValueInput = args.setValue === undefined ? 'OCU set value OK' : String(args.setValue);
const typeTextInput = args.typeText === undefined ? ' typed' : String(args.typeText);
const allowUiaTextFallback = !args.noUiaTextFallback;
const expectedSetValue = setValueInput.normalize('NFC');
const expectedTypeText = typeTextInput.normalize('NFC');
const expectedFinalText = expectedSetValue + expectedTypeText;

if (expectedSetValue.length === 0) {
  console.error('--set-value must be a non-empty string');
  process.exit(2);
}
if (expectedTypeText.length === 0) {
  console.error('--type-text must be a non-empty string');
  process.exit(2);
}

const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(String(args.out || path.join(os.tmpdir(), `skydive-actions-text-${stamp}`)));
const stateFile = path.join(outDir, 'fixture-state.json');
const editFile = path.join(outDir, 'fixture-edit.txt');
const consentStateFile = path.join(outDir, 'consent-state.json');

const harness = new RealtimeHarness({
  name: 'actions-text',
  outDir,
  repo: args.repo,
  cdpPort: args.cdpPort,
  cdpUrl: args.cdp,
  runtimeExe: args.runtimeExe,
  electronExe: args.electronExe,
  electronDir: args.electronDir,
  fixtureKind,
  fixtureTitle: args.fixtureTitle || 'OCU Actions Text Fixture',
  fixtureArgs: ['-StateFile', stateFile, '-EditOutFile', editFile],
  runtimeEnv: allowUiaTextFallback
    ? { OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1' }
    : null,
  createProtectedConfig: false,
});

const evidence = {
  scenario: 'actions-text',
  startedAt: new Date().toISOString(),
  options: {
    repo: harness.repo,
    outDir: harness.outDir,
    cdpUrl: harness.cdpUrl,
    runtimeExe: harness.runtimeExe,
    electronExe: harness.electronExe,
    fixtureKind: harness.fixtureKind,
    fixtureTitle: harness.fixtureTitle,
    consentHoldMs,
    setValueInput,
    typeTextInput,
    expectedSetValue,
    expectedFinalText,
    allowUiaTextFallback,
    runtimeEnvKeys: Object.keys(harness.runtimeEnv || {}),
  },
  steps: {},
  checks: {},
  error: null,
  cleanup: null,
};

const booleanChecks = {};
let stage = 'init';

function setCheck(name, value) {
  booleanChecks[name] = Boolean(value);
  evidence.checks[name] = Boolean(value);
  return Boolean(value);
}

function readJsonIfExists(file) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
  } catch {
    return null;
  }
}

function readTextIfExists(file) {
  try {
    return fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, '');
  } catch {
    return null;
  }
}

function parseErrorCode(errorText) {
  const match = /^([A-Za-z0-9_-]+\/[A-Za-z0-9_.-]+)/.exec(String(errorText || '').trim());
  return match ? match[1] : null;
}

async function observeFixtureWindow(hwnd) {
  await harness.client.evaluate(`(() => {
    const input = document.querySelector('#observe-window-id');
    input.value = ${JSON.stringify(String(hwnd))};
    input.dispatchEvent(new Event('input', { bubbles: true }));
    const button = document.querySelector('#observe-submit');
    if (!button || button.disabled) throw new Error('observe-submit disabled');
    button.click();
    return 'submitted';
  })()`);
  const outcome = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      if (snapshot.observe.error) return { failed: true, snapshot };
      if ((snapshot.observe.summary || '').includes('observe OK')) return { failed: false, snapshot };
      return null;
    },
    { timeoutMs: 20000, intervalMs: 300, label: 'observe result' },
  );
  if (outcome.failed) {
    throw new Error(`observe failed: ${outcome.snapshot.observe.error}`);
  }
  return outcome.snapshot.observe;
}

function pickRow(observe, { automationId, controlTypeRe }) {
  if (automationId) {
    const exact = observe.elements.find((row) => (row[3] || '') === automationId);
    if (exact) return exact;
  }
  if (controlTypeRe) {
    return observe.elements.find((row) => controlTypeRe.test(row[2] || '')) || null;
  }
  return null;
}

async function queueElementAction({ type, elementIndex, paramSelector, paramValue }) {
  const formError = await harness.client.evaluate(`(() => {
    const typeEl = document.querySelector('#action-type');
    typeEl.value = ${JSON.stringify(type)};
    typeEl.dispatchEvent(new Event('change', { bubbles: true }));
    const kindEl = document.querySelector('#action-target-kind');
    kindEl.value = 'element';
    kindEl.dispatchEvent(new Event('change', { bubbles: true }));
    const idxEl = document.querySelector('#action-element-index');
    idxEl.value = ${JSON.stringify(String(elementIndex))};
    idxEl.dispatchEvent(new Event('input', { bubbles: true }));
    idxEl.dispatchEvent(new Event('change', { bubbles: true }));
    const valueEl = document.querySelector(${JSON.stringify(paramSelector)});
    if (!valueEl) throw new Error('missing action parameter field');
    valueEl.value = ${JSON.stringify(paramValue)};
    valueEl.dispatchEvent(new Event('input', { bubbles: true }));
    valueEl.dispatchEvent(new Event('change', { bubbles: true }));
    document.querySelector('#action-add-queue').click();
    return document.querySelector('#action-form-error').textContent.trim();
  })()`);
  const queued = await harness.waitSnapshot(
    (snapshot) => Number(snapshot.action.queueCount) > 0 && snapshot.action.submitDisabled === false,
    { timeoutMs: 5000, intervalMs: 100, label: `${type} action queued` },
  );
  return {
    formError,
    queued: {
      queueCount: queued.action.queueCount,
      streamStatus: queued.action.streamStatus,
    },
  };
}

async function submitAndWaitForNewResult({ finishedBefore, timeoutMs = 45000 }) {
  const rowsAtSubmit = (await readUiSnapshot(harness.client)).action.results || [];
  const finishedRowsBefore = rowsAtSubmit.filter((row) => row[4] && row[4] !== 'accepted').length;
  const threshold = Math.max(finishedBefore, finishedRowsBefore);
  const submitAt = new Date().toISOString();
  await harness.clickSelector('#action-submit');
  const outcome = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      if (snapshot.action.error) {
        return { snapshot, row: null, actionError: snapshot.action.error, submittedAt: submitAt };
      }
      const rows = snapshot.action.results || [];
      const finished = rows.filter((row) => row[4] && row[4] !== 'accepted');
      if (finished.length > threshold) {
        return {
          snapshot,
          row: finished[finished.length - 1],
          finishedRows: finished,
          submittedAt: submitAt,
        };
      }
      return null;
    },
    { timeoutMs, intervalMs: 200, label: 'action result notification' },
  );
  return outcome;
}

// For actions expected to be rejected: the runtime may fail the action while
// the renderer is still finishing the stream, so the renderer can surface an
// action/invalid_stream error first. Wait for the terminal action.result row
// instead of bailing on that renderer-level stream error.
async function submitAndWaitForRejectedResult({ finishedBefore, timeoutMs = 30000 }) {
  const rowsAtSubmit = (await readUiSnapshot(harness.client)).action.results || [];
  const finishedRowsBefore = rowsAtSubmit.filter((row) => row[4] && row[4] !== 'accepted').length;
  const threshold = Math.max(finishedBefore, finishedRowsBefore);
  const submitAt = new Date().toISOString();
  await harness.clickSelector('#action-submit');
  const outcome = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      const rows = snapshot.action.results || [];
      const finished = rows.filter((row) => row[4] && row[4] !== 'accepted');
      if (finished.length > threshold) {
        return {
          snapshot,
          row: finished[finished.length - 1],
          finishedRows: finished,
          actionError: snapshot.action.error || null,
          submittedAt: submitAt,
        };
      }
      return null;
    },
    { timeoutMs, intervalMs: 200, label: 'rejected action result notification' },
  );
  return outcome;
}

try {
  await harness.init();
  fs.rmSync(stateFile, { force: true });
  fs.rmSync(editFile, { force: true });

  stage = 'runtime';
  evidence.steps.runtime = await harness.startRuntime();

  stage = 'fixture';
  evidence.steps.fixture = await harness.startFixture();

  stage = 'electron';
  evidence.steps.electron = await harness.startElectron();

  stage = 'negotiate';
  const negotiated = await harness.negotiate();
  evidence.steps.negotiate = {
    signaling: negotiated.signaling,
    datachannel: negotiated.datachannel,
    videoTrack: negotiated.videoTrack,
  };

  stage = 'session-start';
  const sessionStarted = await harness.startSession();
  evidence.steps.sessionStart = sessionStarted.session;

  const mediaFilesBefore = snapshotMediaFiles(harness.repo, harness.outDir);

  stage = 'media-start';
  const mediaStart = await harness.startMedia({
    consentStateFile,
    keys: '+{TAB}{ENTER}',
    holdMs: consentHoldMs,
    timeoutMs: 30000,
  });
  evidence.steps.mediaStart = {
    media: mediaStart.snapshot.media,
    videoTrack: mediaStart.snapshot.videoTrack,
    session: mediaStart.snapshot.session,
    consent: mediaStart.consent,
  };
  await harness.waitVideoReady(15000);

  // Wait for the fixture's loaded state (if recorded) so the edit control exists.
  await waitFor(
    () => {
      const state = readJsonIfExists(stateFile);
      return state && typeof state.editText === 'string' ? state : null;
    },
    { timeoutMs: 10000, intervalMs: 150, label: 'fixture initial state file' },
  );

  // ---------- Observe fixture and locate editTarget ----------
  stage = 'observe-set-value';
  const fixtureWindow = evidence.steps.fixture.window;
  const observe1 = await observeFixtureWindow(fixtureWindow.hwnd);
  const editRow1 = pickRow(observe1, { automationId: 'editTarget', controlTypeRe: /edit/i });
  const buttonRow = pickRow(observe1, { automationId: 'verifyButton', controlTypeRe: /button/i });
  if (!editRow1) {
    throw new Error(`No editTarget element found in observation rows: ${JSON.stringify(observe1.elements)}`);
  }
  const editIndex1 = Number(editRow1[0]);
  evidence.steps.observeSetValue = {
    observe: observe1,
    selectedEditRow: editRow1,
    editIndex: editIndex1,
    selectedButtonRow: buttonRow,
  };
  harness.log(`Observed snapshot=${observe1.snapshotId} editIndex=${editIndex1} row=${JSON.stringify(editRow1)}`);

  // ---------- set_value ----------
  stage = 'set-value';
  const queuedSetValue = await queueElementAction({
    type: 'set_value',
    elementIndex: editIndex1,
    paramSelector: '#set-value-value',
    paramValue: setValueInput,
  });
  const setValueOutcome = await submitAndWaitForNewResult({ finishedBefore: 0, timeoutMs: 45000 });
  const setValueRow = setValueOutcome.row;
  const setValueOkDelivered = Boolean(
    setValueRow && setValueRow[3] === 'set_value' && setValueRow[4] === 'ok' && setValueRow[5] === 'delivered',
  );
  if (setValueOkDelivered) {
    await waitFor(
      () => {
        const text = readTextIfExists(editFile);
        return text === expectedSetValue ? text : null;
      },
      { timeoutMs: 8000, intervalMs: 120, label: 'fixture edit file after set_value' },
    );
    await waitFor(
      () => {
        const state = readJsonIfExists(stateFile);
        return state && state.editText === expectedSetValue ? state : null;
      },
      { timeoutMs: 8000, intervalMs: 120, label: 'fixture state after set_value' },
    );
  }
  const setValueEditText = readTextIfExists(editFile);
  const setValueState = readJsonIfExists(stateFile);
  evidence.steps.setValue = {
    queued: queuedSetValue,
    submittedAt: setValueOutcome.submittedAt,
    actionRow: setValueRow,
    actionRows: setValueOutcome.finishedRows || [],
    actionError: setValueOutcome.actionError || null,
    okDelivered: setValueOkDelivered,
    fixtureEditFile: { path: editFile, content: setValueEditText },
    fixtureState: setValueState,
  };
  harness.log(
    `set_value row=${JSON.stringify(setValueRow)} editFile=${JSON.stringify(setValueEditText)} expected=${JSON.stringify(expectedSetValue)}`,
  );

  // ---------- Re-observe, then type_text ----------
  stage = 'observe-type-text';
  const observe2 = await observeFixtureWindow(fixtureWindow.hwnd);
  const editRow2 = pickRow(observe2, { automationId: 'editTarget', controlTypeRe: /edit/i });
  if (!editRow2) {
    throw new Error(`No editTarget element found after set_value: ${JSON.stringify(observe2.elements)}`);
  }
  const editIndex2 = Number(editRow2[0]);
  evidence.steps.observeTypeText = {
    observe: observe2,
    selectedEditRow: editRow2,
    editIndex: editIndex2,
  };
  harness.log(`Re-observed snapshot=${observe2.snapshotId} editIndex=${editIndex2} row=${JSON.stringify(editRow2)}`);

  stage = 'type-text';
  const queuedTypeText = await queueElementAction({
    type: 'type_text',
    elementIndex: editIndex2,
    paramSelector: '#type-text-value',
    paramValue: typeTextInput,
  });
  const typeTextOutcome = await submitAndWaitForNewResult({ finishedBefore: 1, timeoutMs: 45000 });
  const typeTextRow = typeTextOutcome.row;
  const typeTextOkDelivered = Boolean(
    typeTextRow && typeTextRow[3] === 'type_text' && typeTextRow[4] === 'ok' && typeTextRow[5] === 'delivered',
  );
  if (typeTextOkDelivered) {
    await waitFor(
      () => {
        const text = readTextIfExists(editFile);
        return text === expectedFinalText ? text : null;
      },
      { timeoutMs: 8000, intervalMs: 120, label: 'fixture edit file after type_text' },
    );
    await waitFor(
      () => {
        const state = readJsonIfExists(stateFile);
        return state && state.editText === expectedFinalText ? state : null;
      },
      { timeoutMs: 8000, intervalMs: 120, label: 'fixture state after type_text' },
    );
  }
  const finalEditText = readTextIfExists(editFile);
  const finalState = readJsonIfExists(stateFile);
  evidence.steps.typeText = {
    queued: queuedTypeText,
    submittedAt: typeTextOutcome.submittedAt,
    actionRow: typeTextRow,
    actionRows: typeTextOutcome.finishedRows || [],
    actionError: typeTextOutcome.actionError || null,
    okDelivered: typeTextOkDelivered,
    fixtureEditFile: { path: editFile, content: finalEditText },
    fixtureState: finalState,
  };
  harness.log(
    `type_text row=${JSON.stringify(typeTextRow)} finalEditFile=${JSON.stringify(finalEditText)} expected=${JSON.stringify(expectedFinalText)}`,
  );

  // ---------- Stale snapshot: observe S3 -> queue set_value -> observe S4 -> submit ----------
  stage = 'observe-stale-snapshot';
  const observe3 = await observeFixtureWindow(fixtureWindow.hwnd);
  const editRow3 = pickRow(observe3, { automationId: 'editTarget', controlTypeRe: /edit/i });
  if (!editRow3) {
    throw new Error(`No editTarget element found before stale-snapshot action: ${JSON.stringify(observe3.elements)}`);
  }
  const staleSnapshotValue = `${expectedFinalText} [stale-snapshot]`;
  const queuedStaleSnapshot = await queueElementAction({
    type: 'set_value',
    elementIndex: Number(editRow3[0]),
    paramSelector: '#set-value-value',
    paramValue: staleSnapshotValue,
  });
  stage = 'observe-after-stale-snapshot-queue';
  const observe4 = await observeFixtureWindow(fixtureWindow.hwnd);
  if (observe4.snapshotId === observe3.snapshotId) {
    throw new Error(
      `re-observe did not produce a new snapshotId for the stale-snapshot case (${observe4.snapshotId})`,
    );
  }
  stage = 'stale-snapshot-submit';
  const staleSnapshotOutcome = await submitAndWaitForRejectedResult({ finishedBefore: 2, timeoutMs: 30000 });
  const staleSnapshotRow = staleSnapshotOutcome.row;
  const staleSnapshotErrorCode = staleSnapshotRow ? parseErrorCode(staleSnapshotRow[6]) : null;
  const staleSnapshotEditText = readTextIfExists(editFile);
  const staleSnapshotState = readJsonIfExists(stateFile);
  evidence.steps.staleSnapshot = {
    observeBefore: { snapshotId: observe3.snapshotId, selectedEditRow: editRow3 },
    queued: queuedStaleSnapshot,
    queuedValue: staleSnapshotValue,
    observeAfter: { snapshotId: observe4.snapshotId },
    submittedAt: staleSnapshotOutcome.submittedAt,
    actionRow: staleSnapshotRow,
    actionRows: staleSnapshotOutcome.finishedRows || [],
    actionError: staleSnapshotOutcome.actionError || null,
    errorCode: staleSnapshotErrorCode,
    fixtureEditFile: { path: editFile, content: staleSnapshotEditText },
    fixtureState: staleSnapshotState,
  };
  harness.log(
    `stale-snapshot row=${JSON.stringify(staleSnapshotRow)} errorCode=${staleSnapshotErrorCode} editFile=${JSON.stringify(staleSnapshotEditText)}`,
  );

  // ---------- Stale geometry: observe S5 -> queue set_value -> move window -> submit ----------
  stage = 'observe-stale-geometry';
  const observe5 = await observeFixtureWindow(fixtureWindow.hwnd);
  const editRow5 = pickRow(observe5, { automationId: 'editTarget', controlTypeRe: /edit/i });
  if (!editRow5) {
    throw new Error(`No editTarget element found before stale-geometry action: ${JSON.stringify(observe5.elements)}`);
  }
  const staleGeometryValue = `${expectedFinalText} [stale-geometry]`;
  const queuedStaleGeometry = await queueElementAction({
    type: 'set_value',
    elementIndex: Number(editRow5[0]),
    paramSelector: '#set-value-value',
    paramValue: staleGeometryValue,
  });
  stage = 'stale-geometry-move';
  const staleDx = 60;
  const beforeMoveWindows = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
  const beforeMoveWindow =
    beforeMoveWindows.find((w) => w.hwnd === fixtureWindow.hwnd && w.visible) || null;
  const move = harness.runPowerShellJson(
    'window-move.ps1',
    ['-Hwnd', String(fixtureWindow.hwnd), '-Dx', String(staleDx)],
    15000,
  );
  await new Promise((resolve) => setTimeout(resolve, 150));
  const afterMoveWindows = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
  const afterMoveWindow =
    afterMoveWindows.find((w) => w.hwnd === fixtureWindow.hwnd && w.visible) || null;
  const beforeRect = beforeMoveWindow ? beforeMoveWindow.rect : null;
  const afterRect = afterMoveWindow ? afterMoveWindow.rect : null;
  const rectChanged = Boolean(
    beforeRect &&
      afterRect &&
      (afterRect.x !== beforeRect.x ||
        afterRect.y !== beforeRect.y ||
        afterRect.width !== beforeRect.width ||
        afterRect.height !== beforeRect.height),
  );
  if (!move.moved || !rectChanged) {
    throw new Error(
      `stale-geometry window move did not change geometry: ${JSON.stringify({ move, beforeRect, afterRect })}`,
    );
  }
  stage = 'stale-geometry-submit';
  const staleGeometryOutcome = await submitAndWaitForRejectedResult({ finishedBefore: 3, timeoutMs: 30000 });
  const staleGeometryRow = staleGeometryOutcome.row;
  const staleGeometryErrorCode = staleGeometryRow ? parseErrorCode(staleGeometryRow[6]) : null;
  const staleGeometryEditText = readTextIfExists(editFile);
  const staleGeometryState = readJsonIfExists(stateFile);
  evidence.steps.staleGeometry = {
    observe: { snapshotId: observe5.snapshotId, selectedEditRow: editRow5 },
    queued: queuedStaleGeometry,
    queuedValue: staleGeometryValue,
    move,
    staleDx,
    beforeRect,
    afterRect,
    rectChanged,
    submittedAt: staleGeometryOutcome.submittedAt,
    actionRow: staleGeometryRow,
    actionRows: staleGeometryOutcome.finishedRows || [],
    actionError: staleGeometryOutcome.actionError || null,
    errorCode: staleGeometryErrorCode,
    fixtureEditFile: { path: editFile, content: staleGeometryEditText },
    fixtureState: staleGeometryState,
  };
  harness.log(
    `stale-geometry row=${JSON.stringify(staleGeometryRow)} errorCode=${staleGeometryErrorCode} editFile=${JSON.stringify(staleGeometryEditText)} rect=${JSON.stringify({ beforeRect, afterRect })}`,
  );

  // ---------- No click side effect + streaming still active ----------
  await new Promise((resolve) => setTimeout(resolve, 500));
  const clickedFileExists = fs.existsSync(harness.clickFile);
  const fixtureAfterWindows = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
  const fixtureAfter =
    fixtureAfterWindows.find((w) => w.pid === harness.fixtureInfo.pid && w.visible) || null;
  const afterActionsSnapshot = await readUiSnapshot(harness.client);
  evidence.steps.afterActions = {
    clickedFile: { path: harness.clickFile, exists: clickedFileExists },
    fixtureWindowAfter: fixtureAfter,
    fixtureState: finalState,
    media: {
      state: afterActionsSnapshot.media.state,
      error: afterActionsSnapshot.media.error,
      captureBackend: afterActionsSnapshot.media.captureBackend,
      encoder: afterActionsSnapshot.media.encoder,
      video: afterActionsSnapshot.videoTrack.video,
    },
    session: {
      id: afterActionsSnapshot.session.id,
      phase: afterActionsSnapshot.session.phase,
      media: afterActionsSnapshot.session.media,
      execution: afterActionsSnapshot.session.execution,
    },
  };

  // ---------- Teardown ----------
  stage = 'teardown';
  const stopped = await harness.stopMedia();
  const indicatorGone = await harness.waitIndicatorDestroyed(6000);
  const helperGone = await harness.waitHelperExit(10000);
  const ended = await harness.stopSession();
  const mediaFilesAfter = snapshotMediaFiles(harness.repo, harness.outDir);
  const mediaFileCheck = {
    mediaExtensions: String(MEDIA_EXT_RE),
    newRepoMediaFiles: diffArrays(mediaFilesBefore.repoMediaFiles, mediaFilesAfter.repoMediaFiles),
    newOutDirFiles: diffArrays(mediaFilesBefore.outDirFiles, mediaFilesAfter.outDirFiles),
    newOutDirMediaFiles: diffArrays(mediaFilesBefore.outDirFiles, mediaFilesAfter.outDirFiles).filter((name) =>
      MEDIA_EXT_RE.test(name),
    ),
  };
  harness.saveJson('media-files-check.json', mediaFileCheck);
  evidence.steps.teardown = {
    mediaStop: {
      media: stopped.media,
      sessionMedia: stopped.session.media,
      sessionPhase: stopped.session.phase,
    },
    indicatorDestroyed: indicatorGone,
    helperExit: helperGone,
    sessionStop: {
      id: ended.session.id,
      phase: ended.session.phase,
      media: ended.session.media,
      execution: ended.session.execution,
    },
    mediaFileCheck,
  };

  // ---------- Checks ----------
  setCheck(
    'mediaStreamingBeforeActions',
    mediaStart.snapshot.media.state === 'streaming' &&
      mediaStart.snapshot.media.captureBackend === 'wgc' &&
      mediaStart.snapshot.media.encoder === 'h264_sw',
  );
  setCheck('observeEditRowFound', Boolean(editRow1) && Number.isInteger(editIndex1));
  setCheck('setValueActionOkDelivered', setValueOkDelivered);
  setCheck('setValueFixtureFileMatches', setValueEditText === expectedSetValue);
  setCheck(
    'setValueFixtureStateMatches',
    Boolean(setValueState) &&
      setValueState.editText === expectedSetValue &&
      setValueState.editLength === expectedSetValue.length,
  );
  setCheck('observeEditRowFoundAfterSetValue', Boolean(editRow2) && Number.isInteger(editIndex2));
  setCheck('typeTextActionOkDelivered', typeTextOkDelivered);
  setCheck('typeTextFixtureFileMatches', finalEditText === expectedFinalText);
  setCheck(
    'typeTextFixtureStateMatches',
    Boolean(finalState) &&
      finalState.editText === expectedFinalText &&
      finalState.editLength === expectedFinalText.length,
  );
  setCheck(
    'staleSnapshotActionRejected',
    Boolean(staleSnapshotRow && staleSnapshotRow[4] === 'error' && staleSnapshotRow[5] === 'not_started'),
  );
  setCheck('staleSnapshotErrorCode', staleSnapshotErrorCode === 'action/snapshot_expired');
  setCheck(
    'staleSnapshotEditUnchanged',
    staleSnapshotEditText === expectedFinalText &&
      Boolean(staleSnapshotState && staleSnapshotState.editText === expectedFinalText),
  );
  setCheck(
    'staleGeometryActionRejected',
    Boolean(staleGeometryRow && staleGeometryRow[4] === 'error' && staleGeometryRow[5] === 'not_started'),
  );
  setCheck('staleGeometryErrorCode', staleGeometryErrorCode === 'action/stale_target');
  setCheck(
    'staleGeometryEditUnchanged',
    staleGeometryEditText === expectedFinalText &&
      Boolean(staleGeometryState && staleGeometryState.editText === expectedFinalText),
  );
  setCheck('staleGeometryWindowMoved', rectChanged);
  setCheck(
    'noVerifyButtonClickSideEffect',
    clickedFileExists === false &&
      Boolean(fixtureAfter && fixtureAfter.title === harness.fixtureTitle) &&
      Boolean(finalState && Number(finalState.verifyClicks) === 0),
  );
  setCheck(
    'mediaStillStreamingAfterActions',
    afterActionsSnapshot.media.state === 'streaming' &&
      afterActionsSnapshot.media.error === '' &&
      afterActionsSnapshot.session.id === sessionStarted.session.id,
  );
  setCheck('finalMediaStopStopped', stopped.media.state === 'stopped');
  setCheck('finalIndicatorDestroyed', indicatorGone.destroyed);
  setCheck('finalHelperExited', helperGone.exited);
  setCheck('sessionEnded', ended.session.phase === 'ended');
  setCheck(
    'noNewMediaFiles',
    mediaFileCheck.newRepoMediaFiles.length === 0 && mediaFileCheck.newOutDirMediaFiles.length === 0,
  );
} catch (error) {
  evidence.error = { stage, message: String((error && error.message) || error) };
  console.error(`actions-text failed at stage=${stage}: ${evidence.error.message}`);
} finally {
  try {
    evidence.cleanup = await harness.cleanup();
  } catch (error) {
    evidence.cleanup = { error: String((error && error.message) || error) };
  }
  addCleanupChecks(evidence.checks, evidence.cleanup);
  const cleanupChecks = [
    evidence.checks.cleanupEndpointAbsent,
    evidence.checks.cleanupProtectedConfigAbsent,
    evidence.checks.cleanupProcessesExited,
    evidence.checks.cleanupCdpStillResponds === false,
    (evidence.checks.cleanupRemainingHelperPids || []).length === 0,
    (evidence.checks.cleanupRemainingNewProcesses || []).length === 0,
  ];
  const scenarioOk = Object.values(booleanChecks).every(Boolean) && Object.keys(booleanChecks).length > 0;
  const cleanupOk = cleanupChecks.every(Boolean);
  evidence.passed = !evidence.error && scenarioOk && cleanupOk;
  evidence.finishedAt = new Date().toISOString();
  harness.saveJson('actions-text-evidence.json', evidence);
  harness.log(
    `Summary: passed=${evidence.passed} error=${evidence.error ? evidence.error.message : 'none'} checks=${JSON.stringify(evidence.checks)}`,
  );
  console.log(`[actions-text] evidence: ${path.join(harness.outDir, 'actions-text-evidence.json')}`);
  console.log(`[actions-text] checks: ${JSON.stringify(evidence.checks)}`);
  if (!evidence.passed) {
    process.exitCode = 1;
  }
}
