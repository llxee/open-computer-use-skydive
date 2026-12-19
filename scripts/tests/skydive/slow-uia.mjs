#!/usr/bin/env node
// Slow UIA (>=3s) video-continuity scenario:
//   WPF fixture is started with -ClickDelayMs (default 3500): its click handler
//   sleeps on the UI thread before writing the clicked file/title. While the
//   click action is outstanding, requestVideoFrameCallback stats are collected
//   for >=3s from the real Electron <video> stream; frames must continue.
//   Afterwards the action result must be ok/delivered and the fixture side
//   effect (file/title) must appear only after the delay.
//
// Usage:
//   node scripts/tests/skydive/slow-uia.mjs [--out <dir>] [--repo <dir>]
//     [--cdp-port 9222] [--click-delay-ms 3500] [--rvfc-ms 4000]
//     [--mid-sample-ms 1200] [--consent-hold-ms 400]

import fs from 'node:fs';
import path from 'node:path';
import { collectFrameStats, readUiSnapshot, sleep, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';
import { RealtimeHarness, addCleanupChecks } from './lib/harness.mjs';

const args = parseArgs();
const clickDelayMs = numberArg(args.clickDelayMs, 3500);
const rvfcMs = Math.max(3000, numberArg(args.rvfcMs, 4000));
const midSampleMs = numberArg(args.midSampleMs, 1200);
const consentHoldMs = numberArg(args.consentHoldMs, 400);

if (clickDelayMs < 3000) {
  console.error('--click-delay-ms must be >= 3000 for the slow-UIA scenario');
  process.exit(2);
}
if (midSampleMs <= 200 || midSampleMs >= clickDelayMs - 200) {
  console.error('--mid-sample-ms must be > 200 and at least 200ms before --click-delay-ms');
  process.exit(2);
}

const harness = new RealtimeHarness({
  name: 'slow-uia',
  outDir: args.out,
  repo: args.repo,
  cdpPort: args.cdpPort,
  cdpUrl: args.cdp,
  runtimeExe: args.runtimeExe,
  electronExe: args.electronExe,
  electronDir: args.electronDir,
  fixtureKind: args.fixture || 'wpf',
  fixtureTitle: args.fixtureTitle || 'OCU Slow UIA Fixture',
  fixtureArgs: ['-ClickDelayMs', String(clickDelayMs)],
  createProtectedConfig: false,
});

const evidence = {
  scenario: 'slow-uia',
  startedAt: new Date().toISOString(),
  options: {
    repo: harness.repo,
    outDir: harness.outDir,
    cdpUrl: harness.cdpUrl,
    runtimeExe: harness.runtimeExe,
    electronExe: harness.electronExe,
    fixtureKind: harness.fixtureKind,
    fixtureTitle: harness.fixtureTitle,
    clickDelayMs,
    rvfcMs,
    midSampleMs,
    consentHoldMs,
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

try {
  await harness.init();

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

  stage = 'media-start';
  const consentStateFile = path.join(harness.outDir, 'consent-state.json');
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

  // ---------- Observe fixture and pick verifyButton ----------
  stage = 'observe';
  const fixtureWindow = evidence.steps.fixture.window;
  await harness.client.evaluate(`(() => {
    const input = document.querySelector('#observe-window-id');
    input.value = ${JSON.stringify(String(fixtureWindow.hwnd))};
    input.dispatchEvent(new Event('input', { bubbles: true }));
    const button = document.querySelector('#observe-submit');
    if (!button || button.disabled) throw new Error('observe-submit disabled');
    button.click();
    return 'submitted';
  })()`);
  const observedOutcome = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(harness.client);
      if (snapshot.observe.error) return { failed: true, snapshot };
      if ((snapshot.observe.summary || '').includes('observe OK')) return { failed: false, snapshot };
      return null;
    },
    { timeoutMs: 20000, intervalMs: 300, label: 'observe result' },
  );
  if (observedOutcome.failed) {
    throw new Error(`observe failed: ${observedOutcome.snapshot.observe.error}`);
  }
  const observe = observedOutcome.snapshot.observe;
  const elementRow =
    observe.elements.find((row) => (row[3] || '') === 'verifyButton') ||
    observe.elements.find((row) => /button/i.test(row[2] || ''));
  if (!elementRow) {
    throw new Error(`No button element found in observation rows: ${JSON.stringify(observe.elements)}`);
  }
  const elementIndex = Number(elementRow[0]);
  evidence.steps.observe = { observe, selectedRow: elementRow, elementIndex };
  harness.log(`Observed snapshot=${observe.snapshotId} elementIndex=${elementIndex}`);

  // ---------- Queue the slow click action ----------
  stage = 'queue-action';
  const formError = await harness.client.evaluate(`(() => {
    const typeEl = document.querySelector('#action-type');
    if (typeEl.value !== 'click') {
      typeEl.value = 'click';
      typeEl.dispatchEvent(new Event('change', { bubbles: true }));
    }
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
    { timeoutMs: 5000, intervalMs: 100, label: 'action queued' },
  );
  evidence.steps.queued = {
    formError,
    queueCount: queued.action.queueCount,
    streamStatus: queued.action.streamStatus,
  };

  // ---------- Submit action + collect rVFC stats + poll action result concurrently ----------
  stage = 'slow-action';
  const submitAt = Date.now();
  await harness.clickSelector('#action-submit');

  const actionPoll = (async () => {
    const pollStart = Date.now();
    while (Date.now() - pollStart < 25000) {
      try {
        const snapshot = await readUiSnapshot(harness.client);
        const rows = snapshot.action.results || [];
        const finished = rows.find((row) => row[4] && row[4] !== 'accepted');
        if (finished || snapshot.action.error) {
          return { snapshot, elapsedMs: Date.now() - submitAt };
        }
      } catch {
        // ignore transient evaluate failures during concurrent CDP use
      }
      await sleep(100);
    }
    return null;
  })();

  const rvfcPromise = collectFrameStats(harness.client, rvfcMs);
  await sleep(midSampleMs);
  const midElapsedMs = Date.now() - submitAt;
  const midSnapshot = await readUiSnapshot(harness.client);
  const clickedFileExistsAtMid = fs.existsSync(harness.clickFile);

  const rvfc = await rvfcPromise;
  const rvfcFinishedElapsedMs = Date.now() - submitAt;
  harness.saveJson('slow-uia-rvfc.json', {
    submitAt: new Date(submitAt).toISOString(),
    midSampleAtMs: midElapsedMs,
    rvfcFinishedAtMs: rvfcFinishedElapsedMs,
    rvfc,
  });

  let actionOutcome = await actionPoll;
  if (!actionOutcome) {
    const snapshot = await harness.waitSnapshot(
      (snapshotValue) => {
        const rows = snapshotValue.action.results || [];
        return Boolean(rows.find((row) => row[4] && row[4] !== 'accepted') || snapshotValue.action.error);
      },
      { timeoutMs: 15000, intervalMs: 150, label: 'slow action result' },
    );
    actionOutcome = { snapshot, elapsedMs: Date.now() - submitAt };
  }

  const clickedContent = await waitFor(
    () => (fs.existsSync(harness.clickFile) ? fs.readFileSync(harness.clickFile, 'utf8').trim() : null),
    { timeoutMs: Math.max(10000, clickDelayMs + 6000), intervalMs: 80, label: 'clicked file after delay' },
  );
  const clickedFileElapsedMs = Date.now() - submitAt;

  await sleep(200);
  const fixtureAfterWindows = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
  const fixtureAfter = fixtureAfterWindows.find((w) => w.pid === harness.fixtureInfo.pid && w.visible) || null;
  const finalSnapshot = await readUiSnapshot(harness.client);

  const actionRows = actionOutcome.snapshot.action.results || [];
  const lastActionRow = actionRows.length ? actionRows[actionRows.length - 1] : null;
  const actionOkDelivered = Boolean(lastActionRow && lastActionRow[4] === 'ok' && lastActionRow[5] === 'delivered');

  evidence.steps.slowAction = {
    submitAt: new Date(submitAt).toISOString(),
    clickDelayMs,
    rvfcMs,
    midSample: {
      elapsedMs: midElapsedMs,
      clickedFileExists: clickedFileExistsAtMid,
      mediaState: midSnapshot.media.state,
      mediaError: midSnapshot.media.error,
      video: midSnapshot.videoTrack.video,
      sessionPhase: midSnapshot.session.phase,
      sessionExecution: midSnapshot.session.execution,
      actionQueueCount: midSnapshot.action.queueCount,
      actionResults: midSnapshot.action.results,
      actionError: midSnapshot.action.error,
    },
    rvfc: {
      ...rvfc,
      finishedElapsedMs: rvfcFinishedElapsedMs,
    },
    actionResultElapsedMs: actionOutcome.elapsedMs,
    actionResults: actionRows,
    lastActionRow,
    actionOkDelivered,
    actionError: actionOutcome.snapshot.action.error,
    clickedFile: {
      path: harness.clickFile,
      content: clickedContent,
      elapsedMs: clickedFileElapsedMs,
    },
    fixtureWindowAfter: fixtureAfter,
    mediaAfter: {
      state: finalSnapshot.media.state,
      error: finalSnapshot.media.error,
      captureBackend: finalSnapshot.media.captureBackend,
      encoder: finalSnapshot.media.encoder,
      video: finalSnapshot.videoTrack.video,
    },
    sessionAfter: {
      id: finalSnapshot.session.id,
      phase: finalSnapshot.session.phase,
      media: finalSnapshot.session.media,
      execution: finalSnapshot.session.execution,
    },
  };
  harness.log(
    `Slow action: rvfc frames=${rvfc.frames} fps=${rvfc.fps} maxGapMs=${rvfc.maxGapMs} elapsed=${rvfc.elapsedMs}ms; actionResultElapsedMs=${actionOutcome.elapsedMs}; clickedFileElapsedMs=${clickedFileElapsedMs}; mid clickedFileExists=${clickedFileExistsAtMid}; actionOkDelivered=${actionOkDelivered}`,
  );

  // ---------- Checks ----------
  setCheck(
    'mediaStreamingBeforeAction',
    mediaStart.snapshot.media.state === 'streaming' &&
      mediaStart.snapshot.media.captureBackend === 'wgc' &&
      mediaStart.snapshot.media.encoder === 'h264_sw',
  );
  setCheck('observeButtonFound', Boolean(elementRow) && Number.isInteger(elementIndex));
  setCheck('rvfcSupported', rvfc.supported === true);
  setCheck('rvfcDurationAtLeast3s', Number(rvfc.elapsedMs) >= 3000);
  setCheck('framesContinued', Number(rvfc.frames) > 0);
  setCheck('fpsReasonableAtLeast10', Number(rvfc.fps) >= 10);
  setCheck('maxFrameGapAtMost500ms', Number(rvfc.maxGapMs) <= 500);
  setCheck('videoTimeAdvanced', Number(rvfc.currentTimeAdvance) > 1.5);
  setCheck(
    'midBlockedSampleStillStreamingWithoutSideEffect',
    clickedFileExistsAtMid === false && midSnapshot.media.state === 'streaming',
  );
  setCheck(
    'fixtureSideEffectAfterUnblockAtLeast3s',
    clickedFileElapsedMs >= 3000 && Boolean(clickedContent),
  );
  setCheck(
    'slowBlockObservedAtLeast3s',
    Math.max(Number(actionOutcome.elapsedMs) || 0, clickedFileElapsedMs) >= 3000,
  );
  setCheck('actionResultOkDelivered', actionOkDelivered);
  setCheck('clickedFileWritten', Boolean(clickedContent));
  setCheck('fixtureTitleChanged', Boolean(fixtureAfter && fixtureAfter.title === harness.fixtureClickedTitle));
  setCheck(
    'mediaStillStreamingAfterUnblock',
    finalSnapshot.media.state === 'streaming' &&
      finalSnapshot.media.error === '' &&
      finalSnapshot.session.id === sessionStarted.session.id,
  );

  // ---------- Teardown ----------
  stage = 'teardown';
  const stopped = await harness.stopMedia();
  const indicatorGone = await harness.waitIndicatorDestroyed(6000);
  const helperGone = await harness.waitHelperExit(10000);
  const ended = await harness.stopSession();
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
  };
  setCheck('finalMediaStopStopped', stopped.media.state === 'stopped');
  setCheck('finalIndicatorDestroyed', indicatorGone.destroyed);
  setCheck('finalHelperExited', helperGone.exited);
  setCheck('sessionEnded', ended.session.phase === 'ended');
} catch (error) {
  evidence.error = { stage, message: String((error && error.message) || error) };
  console.error(`slow-uia failed at stage=${stage}: ${evidence.error.message}`);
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
  harness.saveJson('slow-uia-evidence.json', evidence);
  harness.log(
    `Summary: passed=${evidence.passed} error=${evidence.error ? evidence.error.message : 'none'} cleanupEndpointAbsent=${evidence.cleanup.endpointAbsent} protectedConfigAbsent=${evidence.cleanup.protectedConfigAbsent} remainingNewProcesses=${JSON.stringify(evidence.cleanup.remainingNewProcesses)}`,
  );
  console.log(`[slow-uia] evidence: ${path.join(harness.outDir, 'slow-uia-evidence.json')}`);
  console.log(`[slow-uia] checks: ${JSON.stringify(evidence.checks)}`);
  if (!evidence.passed) {
    process.exitCode = 1;
  }
}
