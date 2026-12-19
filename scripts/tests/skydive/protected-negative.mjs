#!/usr/bin/env node
// Protected-target negative-path E2E scenario (static-authored; run on a real
// interactive Windows desktop in a future session).
//
// Runs one negative confirmation path per invocation:
//   --mode deny          native dialog default deny ({ENTER}); expects
//                        denied/not_started + safety/consent_denied.
//   --mode close         closes the native dialog via WM_CLOSE (cancelId=1 in
//                        Electron main currently maps to ui.decision deny);
//                        expects denied/not_started + safety/consent_denied or
//                        documented cancel -> cancelled/not_started +
//                        safety/consent_cancelled.
//   --mode timeout       leaves the dialog unanswered until the runtime 60s
//                        challenge TTL expires; expects error/not_started +
//                        safety/consent_stale (expired/timeout). The dialog is
//                        then dismissed via WM_CLOSE without clicking allow.
//   --mode stale-target  holds the dialog, moves the fixture window before
//                        allow, then sends allow (+{TAB}{ENTER}); expects
//                        error/not_started + safety/consent_stale.
//
// Every mode verifies: awaiting_consent + media streaming, capture paused while
// the dialog is held (no new video frames), no click file/title side effect,
// no verifyButton clicks, session paused(consent_denied) with media still
// streaming, capture frames resume after the dialog closes, no media files,
// and full media/session/process cleanup. Existing allow flows are untouched.
//
// Usage:
//   node scripts/tests/skydive/protected-negative.mjs --mode deny --out <dir>
//     [--repo <dir>] [--cdp-port 9222] [--fixture wpf] [--fixture-title ...]
//     [--consent-hold-ms 400] [--dialog-hold-ms 45000]
//     [--pause-sample-ms 1200] [--resume-sample-ms 1800]
//     [--timeout-wait-ms 70000] [--stale-dx 60] [--stale-dy 0]
//     [--runtime-exe <path>] [--electron-exe <path>]

import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { collectFrameStats, readUiSnapshot, sleep, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';
import {
  MEDIA_EXT_RE,
  RealtimeHarness,
  addCleanupChecks,
  diffArrays,
  snapshotMediaFiles,
} from './lib/harness.mjs';

const MODES = ['deny', 'timeout', 'close', 'stale-target'];
const args = parseArgs();
const mode = String(args.mode || '').toLowerCase();
if (!MODES.includes(mode)) {
  console.error(`Usage: protected-negative.mjs --mode <${MODES.join('|')}> [--out <dir>] ...`);
  process.exit(2);
}

const consentHoldMs = numberArg(args.consentHoldMs, 400);
const dialogHoldMs = numberArg(args.dialogHoldMs, 45000);
const pauseSampleMs = numberArg(args.pauseSampleMs, 1200);
const resumeSampleMs = numberArg(args.resumeSampleMs, 1800);
const timeoutWaitMs = numberArg(args.timeoutWaitMs, 70000);
const staleDx = numberArg(args.staleDx, 60);
const staleDy = numberArg(args.staleDy, 0);
if (mode === 'stale-target' && staleDx === 0 && staleDy === 0) {
  console.error('--stale-dx and --stale-dy must not both be 0 for stale-target mode');
  process.exit(2);
}
if (mode === 'timeout' && timeoutWaitMs < 62000) {
  console.error('--timeout-wait-ms must be >= 62000 for timeout mode (runtime confirmation TTL is 60s)');
  process.exit(2);
}

const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  String(args.out || path.join(os.tmpdir(), `skydive-protected-negative-${mode}-${stamp}`)),
);
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const dialogStateFile = path.join(outDir, 'confirm-dialog-state.json');
const releaseFile = path.join(outDir, 'confirm-release.flag');
const consentStateFile = path.join(outDir, 'consent-state.json');

const harness = new RealtimeHarness({
  name: `protected-negative-${mode}`,
  outDir,
  repo: args.repo,
  cdpPort: args.cdpPort,
  cdpUrl: args.cdp,
  runtimeExe: args.runtimeExe,
  electronExe: args.electronExe,
  electronDir: args.electronDir,
  fixtureKind: args.fixture || 'wpf',
  fixtureTitle: args.fixtureTitle || 'OCU Protected Negative Fixture',
  fixtureArgs: ['-StateFile', fixtureStateFile],
  createProtectedConfig: true,
  protectedProcessName: 'powershell',
});

const evidence = {
  scenario: 'protected-negative',
  mode,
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
    dialogHoldMs,
    pauseSampleMs,
    resumeSampleMs,
    timeoutWaitMs,
    staleDx,
    staleDy,
  },
  steps: {},
  checks: {},
  error: null,
  cleanup: null,
};

const booleanChecks = {};
let stage = 'init';
let driver = null;
let driverDone = false;
let driverExit = null;
let helperPidsWhilePaused = null;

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

function parseErrorCode(errorText) {
  const match = /^([A-Za-z0-9_-]+\/[A-Za-z0-9_.-]+)/.exec(String(errorText || '').trim());
  return match ? match[1] : null;
}

function startDriver(options) {
  if (driver) throw new Error('dialog driver already started');
  driver = harness.spawnDialogDriver(options);
  driver.done.then((exit) => {
    driverDone = true;
    driverExit = exit;
  });
  return driver;
}

async function waitDriverDone(timeoutMs) {
  if (!driver) return { timedOut: false, missing: true };
  const outcome = await Promise.race([
    driver.done.then((exit) => ({ exit })),
    sleep(timeoutMs).then(() => ({ timeout: true })),
  ]);
  if (outcome.timeout) {
    try {
      spawnSync('taskkill', ['/PID', String(driver.child.pid), '/T', '/F'], {
        windowsHide: true,
        encoding: 'utf8',
      });
    } catch {
      // best effort
    }
    driverDone = true;
    return { timedOut: true };
  }
  return { timedOut: false, ...outcome.exit };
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

async function queueClickAction(elementIndex) {
  const formError = await harness.client.evaluate(`(() => {
    const typeEl = document.querySelector('#action-type');
    typeEl.value = 'click';
    typeEl.dispatchEvent(new Event('change', { bubbles: true }));
    const kindEl = document.querySelector('#action-target-kind');
    kindEl.value = 'element';
    kindEl.dispatchEvent(new Event('change', { bubbles: true }));
    const idxEl = document.querySelector('#action-element-index');
    idxEl.value = ${JSON.stringify(String(elementIndex))};
    idxEl.dispatchEvent(new Event('input', { bubbles: true }));
    idxEl.dispatchEvent(new Event('change', { bubbles: true }));
    document.querySelector('#action-add-queue').click();
    return document.querySelector('#action-form-error').textContent.trim();
  })()`);
  const queued = await harness.waitSnapshot(
    (snapshot) => Number(snapshot.action.queueCount) > 0 && snapshot.action.submitDisabled === false,
    { timeoutMs: 5000, intervalMs: 100, label: 'click action queued' },
  );
  return {
    formError,
    queued: {
      queueCount: queued.action.queueCount,
      streamStatus: queued.action.streamStatus,
    },
  };
}

async function waitActionResult(timeoutMs) {
  return waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      if (snapshot.action.error) {
        return { snapshot, row: null, actionError: snapshot.action.error };
      }
      const rows = snapshot.action.results || [];
      const finished = rows.find((row) => row[4] && row[4] !== 'accepted');
      if (finished) return { snapshot, row: finished, rows };
      return null;
    },
    { timeoutMs, intervalMs: 250, label: 'protected action result' },
  );
}

try {
  await harness.init();
  fs.rmSync(fixtureStateFile, { force: true });
  fs.rmSync(dialogStateFile, { force: true });
  fs.rmSync(releaseFile, { force: true });
  fs.rmSync(consentStateFile, { force: true });

  stage = 'runtime';
  evidence.steps.runtime = await harness.startRuntime();

  stage = 'fixture';
  evidence.steps.fixture = await harness.startFixture();
  const fixtureWindow = evidence.steps.fixture.window;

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

  // Wait for the fixture's loaded state and confirm no click occurred yet.
  const initialState = await waitFor(
    () => {
      const state = readJsonIfExists(fixtureStateFile);
      return state && Number(state.verifyClicks) === 0 ? state : null;
    },
    { timeoutMs: 10000, intervalMs: 150, label: 'fixture initial state' },
  );
  evidence.steps.fixtureInitialState = initialState;

  stage = 'observe';
  const observe = await observeFixtureWindow(fixtureWindow.hwnd);
  const buttonRow = pickRow(observe, { automationId: 'verifyButton', controlTypeRe: /button/i });
  if (!buttonRow) {
    throw new Error(`No verifyButton element found in observation rows: ${JSON.stringify(observe.elements)}`);
  }
  const elementIndex = Number(buttonRow[0]);
  evidence.steps.observe = { observe, selectedRow: buttonRow, elementIndex };
  harness.log(`Observed snapshot=${observe.snapshotId} elementIndex=${elementIndex} row=${JSON.stringify(buttonRow)}`);

  stage = 'queue-action';
  const queuedClick = await queueClickAction(elementIndex);
  evidence.steps.queued = queuedClick;

  const driverMode = mode === 'close' ? 'close' : mode === 'timeout' ? 'timeout' : 'keys';
  const driverKeys = mode === 'deny' ? '{ENTER}' : mode === 'stale-target' ? '+{TAB}{ENTER}' : '';
  // stale-target sends allow keys after the release file; keep a long hold
  // deadline so the keys are never auto-sent if the scenario stalls (the
  // scenario kills its driver on error instead of releasing).
  const effectiveDriverHoldMs = mode === 'stale-target' ? Math.max(dialogHoldMs, 120000) : dialogHoldMs;
  startDriver({
    stateFile: dialogStateFile,
    releaseFile,
    keys: driverKeys,
    mode: driverMode,
    holdMs: effectiveDriverHoldMs,
    timeoutMs: 20000,
    timeoutWaitMs,
  });
  evidence.steps.driver = {
    mode: driverMode,
    keys: driverKeys,
    holdMs: effectiveDriverHoldMs,
    timeoutWaitMs,
  };

  stage = 'submit-action';
  const submitAt = new Date().toISOString();
  await harness.client.evaluate(`(() => {
    const button = document.querySelector('#action-submit');
    if (!button || button.disabled) throw new Error('action-submit disabled');
    button.click();
    return 'submitted';
  })()`);
  evidence.steps.submit = { submitAt };

  // Wait for the native protected-target dialog to be found and held.
  stage = 'wait-dialog';
  const dialogFound = await waitFor(
    () => {
      const state = readJsonIfExists(dialogStateFile);
      if (!state) return null;
      if (state.phase === 'not_found') {
        throw new Error(`protected-target dialog not found: ${JSON.stringify(state)}`);
      }
      if (state.phase === 'error') {
        throw new Error(`dialog-driver error: ${JSON.stringify(state)}`);
      }
      if (state.phase === 'found') return state;
      return null;
    },
    { timeoutMs: 20000, intervalMs: 80, label: 'protected-target dialog found' },
  );
  evidence.steps.dialogFound = dialogFound;
  harness.log(`Dialog found: hwnd=${dialogFound.hwnd} title=${dialogFound.title} rect=${JSON.stringify(dialogFound.rect)}`);

  // Confirm awaiting_consent while media still reports streaming.
  stage = 'awaiting-consent';
  const awaitingSnapshot = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      if (
        snapshot.session.phase === 'awaiting_consent' &&
        snapshot.session.execution === 'awaiting_consent'
      ) {
        return snapshot;
      }
      return null;
    },
    { timeoutMs: 6000, intervalMs: 150, label: 'session awaiting_consent' },
  );
  evidence.steps.awaitingConsent = {
    session: {
      id: awaitingSnapshot.session.id,
      phase: awaitingSnapshot.session.phase,
      execution: awaitingSnapshot.session.execution,
      media: awaitingSnapshot.session.media,
      control: awaitingSnapshot.session.control,
      pauseReason: awaitingSnapshot.session.pauseReason,
    },
    media: {
      state: awaitingSnapshot.media.state,
      error: awaitingSnapshot.media.error,
      captureBackend: awaitingSnapshot.media.captureBackend,
      encoder: awaitingSnapshot.media.encoder,
      video: awaitingSnapshot.videoTrack.video,
    },
  };

  // Sample decoded video while the dialog is held: native capture is paused
  // before ui.confirm, so no new frames should arrive.
  stage = 'pause-sample';
  const pauseStats = await collectFrameStats(harness.client, pauseSampleMs);
  const duringSnapshot = await readUiSnapshot(harness.client);
  // The runtime pauses helper capture with capture.stop before showing the
  // native confirm dialog; the helper process itself stays alive until
  // media.stop/session stop. Sample helper PIDs while the dialog is still held
  // (mid-pause), not after the dialog closes/resume begins.
  helperPidsWhilePaused = harness.helperPids();
  evidence.steps.capturePaused = {
    durationMs: pauseSampleMs,
    stats: pauseStats,
    helperPidsWhilePaused,
    dialogStateWhileHeld: readJsonIfExists(dialogStateFile),
    mediaState: duringSnapshot.media.state,
    session: {
      phase: duringSnapshot.session.phase,
      execution: duringSnapshot.session.execution,
      media: duringSnapshot.session.media,
    },
  };
  harness.log(
    `Capture pause sample: frames=${pauseStats.frames} currentTimeAdvance=${pauseStats.currentTimeAdvance} media=${duringSnapshot.media.state} session=${duringSnapshot.session.phase}`,
  );

  if (mode === 'stale-target') {
    stage = 'stale-move';
    const move = harness.runPowerShellJson(
      'window-move.ps1',
      ['-Hwnd', String(fixtureWindow.hwnd), '-Dx', String(staleDx), '-Dy', String(staleDy)],
      15000,
    );
    await sleep(150);
    const windowsAfterMove = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
    const windowAfterMove =
      windowsAfterMove.find((w) => w.hwnd === fixtureWindow.hwnd && w.visible) || null;
    const beforeRect = fixtureWindow.rect;
    const afterRect = windowAfterMove ? windowAfterMove.rect : null;
    const rectChanged = Boolean(
      afterRect &&
        (afterRect.x !== beforeRect.x ||
          afterRect.y !== beforeRect.y ||
          afterRect.width !== beforeRect.width ||
          afterRect.height !== beforeRect.height),
    );
    evidence.steps.staleMove = {
      move,
      beforeRect,
      afterRect,
      rectChanged,
      windowAfterMove,
    };
    if (!move.moved || !rectChanged) {
      throw new Error(`stale-target window move did not change geometry: ${JSON.stringify(evidence.steps.staleMove)}`);
    }
    harness.log(`Moved fixture window before allow: before=${JSON.stringify(beforeRect)} after=${JSON.stringify(afterRect)}`);
  }

  // Release the held dialog for deny/close/stale-target; timeout waits for the
  // runtime 60s challenge expiry before dismissing the dialog.
  if (mode !== 'timeout') {
    stage = 'release-dialog';
    const releaseAt = new Date().toISOString();
    fs.writeFileSync(releaseFile, `release ${releaseAt}\n`);
    evidence.steps.release = { releaseAt, reason: 'decision' };
  }

  stage = 'wait-result';
  const resultTimeoutMs = mode === 'timeout' ? timeoutWaitMs + 15000 : 25000;
  const actionOutcome = await waitActionResult(resultTimeoutMs);
  evidence.steps.actionOutcome = {
    actionRow: actionOutcome.row,
    actionRows: actionOutcome.rows || [],
    actionError: actionOutcome.actionError || null,
    session: {
      phase: actionOutcome.snapshot.session.phase,
      execution: actionOutcome.snapshot.session.execution,
      media: actionOutcome.snapshot.session.media,
      pauseReason: actionOutcome.snapshot.session.pauseReason,
    },
    media: {
      state: actionOutcome.snapshot.media.state,
      error: actionOutcome.snapshot.media.error,
    },
  };
  harness.log(`Action result after ${mode}: ${JSON.stringify(actionOutcome.row)}`);

  if (mode === 'timeout') {
    stage = 'release-timeout-dialog';
    const releaseAt = new Date().toISOString();
    fs.writeFileSync(releaseFile, `release ${releaseAt}\n`);
    evidence.steps.release = { releaseAt, reason: 'dismiss-after-timeout' };
  }

  stage = 'wait-driver';
  const driverWait = await waitDriverDone(20000);
  const driverFinalState = readJsonIfExists(dialogStateFile);
  evidence.steps.driverResult = {
    wait: driverWait,
    exit: driverExit,
    finalState: driverFinalState,
    releaseFileWritten: fs.existsSync(releaseFile),
  };
  harness.log(
    `Dialog driver: exit=${driverExit ? driverExit.code : 'pending'} timedOut=${Boolean(driverWait.timedOut)} finalPhase=${driverFinalState && driverFinalState.phase} dialogClosed=${driverFinalState && driverFinalState.dialogClosed}`,
  );

  // Session should be paused(consent_denied) with media still streaming.
  stage = 'paused-state';
  const pausedSnapshot = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      if (snapshot.session.phase === 'paused' && snapshot.session.execution === 'paused') {
        return snapshot;
      }
      return null;
    },
    { timeoutMs: 8000, intervalMs: 200, label: 'session paused after negative decision' },
  );
  evidence.steps.paused = {
    session: {
      id: pausedSnapshot.session.id,
      phase: pausedSnapshot.session.phase,
      execution: pausedSnapshot.session.execution,
      media: pausedSnapshot.session.media,
      control: pausedSnapshot.session.control,
      pauseReason: pausedSnapshot.session.pauseReason,
    },
    media: {
      state: pausedSnapshot.media.state,
      error: pausedSnapshot.media.error,
      video: pausedSnapshot.videoTrack.video,
    },
  };
  harness.log(
    `Paused state: phase=${pausedSnapshot.session.phase} execution=${pausedSnapshot.session.execution} pauseReason=${pausedSnapshot.session.pauseReason} media=${pausedSnapshot.media.state}`,
  );

  // Settle, then verify no action delivery / click side effect.
  await sleep(600);
  const clickedFileExists = fs.existsSync(harness.clickFile);
  const fixtureAfterWindows = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
  const fixtureAfter =
    fixtureAfterWindows.find((w) => w.pid === harness.fixtureInfo.pid && w.visible) || null;
  const fixtureStateAfter = readJsonIfExists(fixtureStateFile);
  const sideEffects = {
    clickedFile: { path: harness.clickFile, exists: clickedFileExists },
    fixtureWindowAfter: fixtureAfter,
    fixtureTitleChanged: Boolean(fixtureAfter && fixtureAfter.title !== harness.fixtureTitle),
    fixtureState: fixtureStateAfter,
  };
  evidence.steps.sideEffects = sideEffects;

  // Capture should resume after the confirmation resolves/closes; sample frames.
  stage = 'resume-sample';
  const beforeResumeSnapshot = await readUiSnapshot(harness.client);
  const startVideoTime = Number(beforeResumeSnapshot.videoTrack.video ? beforeResumeSnapshot.videoTrack.video.currentTime : 0);
  let videoAdvancedAfterResolve = false;
  try {
    await waitFor(
      async () => {
        const snapshot = await readUiSnapshot(harness.client);
        const current = snapshot.videoTrack.video ? Number(snapshot.videoTrack.video.currentTime) : 0;
        return Number.isFinite(current) && current > startVideoTime + 0.05;
      },
      { timeoutMs: 10000, intervalMs: 150, label: 'video frames resume after dialog' },
    );
    videoAdvancedAfterResolve = true;
  } catch {
    videoAdvancedAfterResolve = false;
  }
  const resumeStats = await collectFrameStats(harness.client, resumeSampleMs);
  const afterResumeSnapshot = await readUiSnapshot(harness.client);
  const helperPidsDuringResume = harness.helperPids();
  evidence.steps.captureResumed = {
    durationMs: resumeSampleMs,
    videoAdvancedAfterResolve,
    stats: resumeStats,
    mediaState: afterResumeSnapshot.media.state,
    mediaError: afterResumeSnapshot.media.error,
    sessionPhase: afterResumeSnapshot.session.phase,
    sessionExecution: afterResumeSnapshot.session.execution,
    helperPidsDuringResume,
  };
  harness.log(
    `Capture resume sample: advanced=${videoAdvancedAfterResolve} frames=${resumeStats.frames} currentTimeAdvance=${resumeStats.currentTimeAdvance} media=${afterResumeSnapshot.media.state}`,
  );

  // Parse result row facts.
  const lastRow = actionOutcome.row;
  const resultStatus = lastRow ? lastRow[4] : null;
  const resultDelivery = lastRow ? lastRow[5] : null;
  const resultErrorText = lastRow ? lastRow[6] : null;
  const resultErrorCode = parseErrorCode(resultErrorText);
  const expectedCodes =
    mode === 'deny'
      ? ['safety/consent_denied']
      : mode === 'timeout'
        ? ['safety/consent_stale']
        : mode === 'close'
          ? ['safety/consent_denied', 'safety/consent_cancelled']
          : ['safety/consent_stale'];
  const expectedStatuses =
    mode === 'deny'
      ? ['denied']
      : mode === 'timeout'
        ? ['error']
        : mode === 'close'
          ? ['denied', 'cancelled']
          : ['error'];
  evidence.steps.resultFacts = {
    actionId: lastRow ? lastRow[0] : null,
    type: lastRow ? lastRow[3] : null,
    status: resultStatus,
    delivery: resultDelivery,
    errorText: resultErrorText,
    errorCode: resultErrorCode,
    expectedCodes,
    expectedStatuses,
    closeBehaviorNote:
      mode === 'close'
        ? 'Electron main showMessageBox cancelId=1 resolves window close to response=1 (deny); runtime cancel ui.decision would map to safety/consent_cancelled. Both are accepted and the actual code is recorded.'
        : null,
  };

  // ---------- Teardown ----------
  stage = 'teardown';
  const stopped = await harness.stopMedia();
  const indicatorGone = await harness.waitIndicatorDestroyed(6000);
  const helperGone = await harness.waitHelperExit(10000);
  const ended = await harness.stopSession();
  const mediaFilesAfter = snapshotMediaFiles(harness.repo, harness.outDir);
  const newOutDirFiles = diffArrays(mediaFilesBefore.outDirFiles, mediaFilesAfter.outDirFiles);
  const mediaFileCheck = {
    mediaExtensions: String(MEDIA_EXT_RE),
    newRepoMediaFiles: diffArrays(mediaFilesBefore.repoMediaFiles, mediaFilesAfter.repoMediaFiles),
    newOutDirFiles,
    newOutDirMediaFiles: newOutDirFiles.filter((name) => MEDIA_EXT_RE.test(name)),
    repoMediaFileCountBefore: mediaFilesBefore.repoMediaFiles.length,
    repoMediaFileCountAfter: mediaFilesAfter.repoMediaFiles.length,
    outDirFileCountBefore: mediaFilesBefore.outDirFiles.length,
    outDirFileCountAfter: mediaFilesAfter.outDirFiles.length,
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
    'mediaStreamingBeforeConfirm',
    mediaStart.snapshot.media.state === 'streaming' &&
      mediaStart.snapshot.media.captureBackend === 'wgc' &&
      mediaStart.snapshot.media.encoder === 'h264_sw',
  );
  setCheck('observeVerifyButtonFound', Boolean(buttonRow) && Number.isInteger(elementIndex));
  setCheck(
    'awaitingConsentWithMediaStreaming',
    awaitingSnapshot.session.phase === 'awaiting_consent' &&
      awaitingSnapshot.session.execution === 'awaiting_consent' &&
      awaitingSnapshot.media.state === 'streaming' &&
      awaitingSnapshot.session.media === 'streaming',
  );
  setCheck(
    'capturePausedWhileDialogHeld',
    Number(pauseStats.frames) <= 5 &&
      (pauseStats.mediaTimeAdvance === null ||
        Math.abs(Number(pauseStats.mediaTimeAdvance)) <= 0.5),
  );
  setCheck(
    'dialogClosedWithoutAllow',
    Boolean(driverExit) &&
      driverExit.code === 0 &&
      Boolean(driverFinalState) &&
      driverFinalState.phase === 'sent' &&
      driverFinalState.dialogClosed === true,
  );
  setCheck('staleTargetWindowMoved', mode !== 'stale-target' || Boolean(evidence.steps.staleMove && evidence.steps.staleMove.rectChanged));
  setCheck(
    'resultStatusDeliveryMatch',
    expectedStatuses.includes(resultStatus) && resultDelivery === 'not_started',
  );
  setCheck('resultErrorCodeMatch', expectedCodes.includes(resultErrorCode));
  setCheck(
    'timeoutExpiredMessage',
    mode !== 'timeout' || /expir/i.test(String(resultErrorText || '')),
  );
  setCheck(
    'noClickSideEffect',
    clickedFileExists === false &&
      Boolean(fixtureAfter && fixtureAfter.title === harness.fixtureTitle) &&
      Boolean(fixtureStateAfter && Number(fixtureStateAfter.verifyClicks) === 0),
  );
  setCheck(
    'sessionPausedConsentDeniedWithMediaStreaming',
    pausedSnapshot.session.phase === 'paused' &&
      pausedSnapshot.session.execution === 'paused' &&
      pausedSnapshot.session.pauseReason === 'consent_denied' &&
      pausedSnapshot.media.state === 'streaming' &&
      pausedSnapshot.session.media === 'streaming',
  );
  setCheck(
    'captureResumedAfterDecision',
    videoAdvancedAfterResolve === true &&
      Boolean(resumeStats.supported) &&
      Number(resumeStats.frames) > 0 &&
      afterResumeSnapshot.media.state === 'streaming' &&
      afterResumeSnapshot.media.error === '',
  );
  setCheck(
    'helperAliveWhilePaused',
    Array.isArray(helperPidsWhilePaused) &&
      helperPidsWhilePaused.length > 0 &&
      Array.isArray(helperPidsDuringResume) &&
      helperPidsDuringResume.length > 0,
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
  console.error(`protected-negative failed at stage=${stage}: ${evidence.error.message}`);
} finally {
  // On an error path, stop the dialog driver without writing the release file
  // (so a pending allow/deny decision is never sent); Electron cleanup closes
  // any still-open native dialog.
  if (driver && !driverDone) {
    try {
      spawnSync('taskkill', ['/PID', String(driver.child.pid), '/T', '/F'], {
        windowsHide: true,
        encoding: 'utf8',
      });
    } catch {
      // ignore
    }
  }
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
  harness.saveJson('protected-negative-evidence.json', evidence);
  harness.log(
    `Summary: mode=${mode} passed=${evidence.passed} error=${evidence.error ? evidence.error.message : 'none'} cleanupEndpointAbsent=${evidence.cleanup.endpointAbsent} protectedConfigAbsent=${evidence.cleanup.protectedConfigAbsent} remainingNewProcesses=${JSON.stringify(evidence.cleanup.remainingNewProcesses)}`,
  );
  console.log(`[protected-negative] evidence: ${path.join(harness.outDir, 'protected-negative-evidence.json')}`);
  console.log(`[protected-negative] checks: ${JSON.stringify(evidence.checks)}`);
  if (!evidence.passed) {
    process.exitCode = 1;
  }
}
