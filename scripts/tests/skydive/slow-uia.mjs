#!/usr/bin/env node
// Slow UIA (>=3s) video-continuity scenario:
//   WPF fixture is started with -ClickDelayMs (default 3500): its click handler
//   sleeps on the UI thread before writing the clicked file/title. While the
//   click action is outstanding, requestVideoFrameCallback stats are collected
//   for >=3s from the real Electron <video> stream; frames must continue.
//   Afterwards the action result must be ok/delivered and the fixture side
//   effect (file/title) must appear only after the delay.
//
// With --cancel-after-ms <ms> the cancel variant runs instead:
//   the fixture is started with -ClickDelayMs (default 4000 in this mode) and
//   -StateFile, two clicks are queued and submitted, and once the fixture
//   records lastEvent=click_started (written BEFORE its sleep, i.e. the UIA
//   invoke reached the button) plus two accepted action rows, #action-cancel
//   sends actions.cancel. It asserts the in-flight action ends
//   interrupted/unknown (never ok/delivered), the queued action ends
//   cancelled/not_started, exactly one terminal row per action id with no
//   late duplicate/overwrite, the fixture click side effect happens exactly
//   once (verifyClicks==1, one clicked line, clicked title) and media keeps
//   streaming. Without the flag the slow-UIA scenario is unchanged.
//
// Usage:
//   node scripts/tests/skydive/slow-uia.mjs [--out <dir>] [--repo <dir>]
//     [--cdp-port 9222] [--click-delay-ms 3500] [--rvfc-ms 4000]
//     [--mid-sample-ms 1200] [--consent-hold-ms 400]
//     [--cancel-after-ms <ms>]

import fs from 'node:fs';
import path from 'node:path';
import { collectFrameStats, readUiSnapshot, sleep, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';
import { RealtimeHarness, addCleanupChecks } from './lib/harness.mjs';

const args = parseArgs();
const cancelAfterMs = args.cancelAfterMs === undefined ? null : numberArg(args.cancelAfterMs, 0);
const cancelMode = cancelAfterMs !== null;
const clickDelayMs = numberArg(args.clickDelayMs, cancelMode ? 4000 : 3500);
const rvfcMs = Math.max(3000, numberArg(args.rvfcMs, 4000));
const midSampleMs = numberArg(args.midSampleMs, 1200);
const consentHoldMs = numberArg(args.consentHoldMs, 400);

if (clickDelayMs < 3000) {
  console.error('--click-delay-ms must be >= 3000 for the slow-UIA scenario');
  process.exit(2);
}
if (cancelMode && (cancelAfterMs < 0 || cancelAfterMs > clickDelayMs - 1000)) {
  console.error(
    `--cancel-after-ms must be >= 0 and at least 1000ms before --click-delay-ms (${clickDelayMs}); got ${cancelAfterMs}`,
  );
  process.exit(2);
}
if (!cancelMode && (midSampleMs <= 200 || midSampleMs >= clickDelayMs - 200)) {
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

// Cancel mode needs the fixture state file (click_started marker), so extend
// the fixture args before the fixture starts; default mode keeps the exact
// previous args.
const fixtureStateFile = path.join(harness.outDir, 'fixture-state.json');
if (cancelMode) {
  harness.fixtureArgs = ['-ClickDelayMs', String(clickDelayMs), '-StateFile', fixtureStateFile];
}

const evidence = {
  scenario: 'slow-uia',
  mode: cancelMode ? 'cancel' : 'slow',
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
    cancelMode,
    cancelAfterMs,
    fixtureStateFile: cancelMode ? fixtureStateFile : null,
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

function rowsForId(rows, actionId) {
  return (rows || []).filter((row) => row[0] === actionId);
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

  // ---------- Queue the slow click action(s) ----------
  stage = 'queue-action';
  const clickCount = cancelMode ? 2 : 1;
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
    for (let i = 0; i < ${clickCount}; i += 1) {
      document.querySelector('#action-add-queue').click();
    }
    return document.querySelector('#action-form-error').textContent.trim();
  })()`);
  const queued = await harness.waitSnapshot(
    (snapshot) =>
      Number(snapshot.action.queueCount) >= clickCount && snapshot.action.submitDisabled === false,
    { timeoutMs: 5000, intervalMs: 100, label: 'action queued' },
  );
  evidence.steps.queued = {
    formError,
    clickCount,
    queueCount: queued.action.queueCount,
    streamStatus: queued.action.streamStatus,
  };

  // ---------- Submit ----------
  stage = cancelMode ? 'cancel-action' : 'slow-action';
  const submitAt = Date.now();
  await harness.clickSelector('#action-submit');

  if (cancelMode) {
    // ---------- Wait for dispatch marker + accepted rows, then cancel ----------
    stage = 'cancel-wait-marker';
    const markerOutcome = await waitFor(
      () => {
        const state = readJsonIfExists(fixtureStateFile);
        if (!state) return null;
        if (state.lastEvent === 'click_started') return { state, at: Date.now(), missed: false };
        if (state.lastEvent === 'verify_click' || Number(state.verifyClicks) > 0) {
          return { state, at: Date.now(), missed: true };
        }
        return null;
      },
      { timeoutMs: 15000, intervalMs: 10, label: 'fixture click_started marker' },
    );
    if (markerOutcome.missed) {
      throw new Error('click_started marker was missed: the click already completed before cancel');
    }
    const markerAt = markerOutcome.at;
    const markerState = markerOutcome.state;
    // updatedAt is the fixture's own timestamp for the marker write; the delta
    // shows how much of the in-flight window the cancel request had left.
    const markerWrittenAtMs = Date.parse(markerState.updatedAt) || null;

    const acceptedSnapshot = await harness.waitSnapshot(
      (snapshot) => (snapshot.action.results || []).filter((row) => row[4] === 'accepted').length >= 2,
      { timeoutMs: 10000, intervalMs: 100, label: 'two accepted action rows' },
    );
    const acceptedIds = (acceptedSnapshot.action.results || [])
      .filter((row) => row[4] === 'accepted')
      .map((row) => row[0]);
    const [id1, id2] = acceptedIds;

    stage = 'cancel-request';
    if (cancelAfterMs > 0) {
      await sleep(cancelAfterMs);
    }
    const cancelClickedAt = Date.now();
    await harness.clickSelector('#action-cancel');
    const cancelDetail = await waitFor(
      async () => {
        const text = await harness.client.evaluate(
          `(() => { const node = document.querySelector('#action-cancel-detail'); return node ? node.textContent.trim() : ''; })()`,
        );
        if (text.includes('actions.cancel 失败')) throw new Error(`cancel failed: ${text}`);
        return text.startsWith('actions.cancel OK') ? text : null;
      },
      { timeoutMs: 15000, intervalMs: 100, label: 'actions.cancel response' },
    );
    const inFlightId = (/inFlightActionId=([^,\s]+)/.exec(cancelDetail) || [])[1] || null;
    const cancelledIds = ((/cancelledActionIds=([^,]*)/.exec(cancelDetail) || [])[1] || '')
      .split(',')
      .map((value) => value.trim())
      .filter((value) => value.length > 0 && value !== '[]');

    stage = 'cancel-terminal';
    const terminalSnapshot = await harness.waitSnapshot(
      (snapshot) => {
        const rows = snapshot.action.results || [];
        return (
          rowsForId(rows, id1).filter((row) => row[4] && row[4] !== 'accepted').length === 1 &&
          rowsForId(rows, id2).filter((row) => row[4] && row[4] !== 'accepted').length === 1
        );
      },
      { timeoutMs: 15000, intervalMs: 100, label: 'terminal rows for id1/id2' },
    );
    const terminalRows = terminalSnapshot.action.results || [];
    const id1Row = rowsForId(terminalRows, id1).find((row) => row[4] && row[4] !== 'accepted') || null;
    const id2Row = rowsForId(terminalRows, id2).find((row) => row[4] && row[4] !== 'accepted') || null;

    // The fixture click handler keeps sleeping after the cancel; wait past the
    // full delay (+2s) and require the terminal rows to be stable (no late
    // duplicate or overwritten result).
    stage = 'cancel-late-check';
    const lateAt = markerAt + clickDelayMs + 2000;
    if (lateAt > Date.now()) {
      await sleep(lateAt - Date.now());
    }
    const lateAtMsAfterMarker = Date.now() - markerAt;
    const lateSnapshot = await readUiSnapshot(harness.client);
    const lateRows = lateSnapshot.action.results || [];
    // A wrongly dispatched id2 could only finish one full delay after id1's
    // handler; sample once more so verifyClicks==1 really proves id2 never ran.
    await sleep(clickDelayMs + 500);
    const veryLateAtMsAfterMarker = Date.now() - markerAt;
    const veryLateSnapshot = await readUiSnapshot(harness.client);
    const veryLateRows = veryLateSnapshot.action.results || [];

    const fixtureStateFinal =
      (await waitFor(
        () => {
          const state = readJsonIfExists(fixtureStateFile);
          return state && Number(state.verifyClicks) === 1 && state.lastEvent === 'verify_click'
            ? state
            : null;
        },
        { timeoutMs: 10000, intervalMs: 100, label: 'fixture verify_click state' },
      ).catch(() => null)) || readJsonIfExists(fixtureStateFile);
    const clickedContent = (readTextIfExists(harness.clickFile) || '').trim();
    const clickedLines = clickedContent.split(/\r?\n/).filter((line) => line.trim().length > 0);
    const fixtureAfterWindows = harness.getWindows([harness.fixtureInfo.pid]).windows || [];
    const fixtureAfter =
      fixtureAfterWindows.find((w) => w.pid === harness.fixtureInfo.pid && w.visible) || null;
    const finalSnapshot = await readUiSnapshot(harness.client);

    const sameTerminalRows = (rows) =>
      [id1, id2].every((id) => {
        const expected = id === id1 ? id1Row : id2Row;
        const current = rowsForId(rows, id).filter((row) => row[4] && row[4] !== 'accepted');
        return (
          current.length === 1 &&
          Boolean(expected) &&
          current[0][4] === expected[4] &&
          current[0][5] === expected[5]
        );
      });

    const id1InterruptedUnknown = Boolean(id1Row && id1Row[4] === 'interrupted' && id1Row[5] === 'unknown');
    const id1NeverOkDelivered = ![id1Row, ...rowsForId(lateRows, id1), ...rowsForId(veryLateRows, id1)].some(
      (row) => row && row[4] === 'ok' && row[5] === 'delivered',
    );
    const id2CancelledNotStarted = Boolean(id2Row && id2Row[4] === 'cancelled' && id2Row[5] === 'not_started');

    evidence.steps.cancel = {
      submitAt: new Date(submitAt).toISOString(),
      markerAt: new Date(markerAt).toISOString(),
      markerState,
      markerWrittenAt: markerWrittenAtMs ? new Date(markerWrittenAtMs).toISOString() : null,
      cancelAfterMs,
      cancelClickedAt: new Date(cancelClickedAt).toISOString(),
      cancelClickedMsAfterMarker: cancelClickedAt - markerAt,
      cancelClickedMsAfterMarkerWritten: markerWrittenAtMs ? cancelClickedAt - markerWrittenAtMs : null,
      cancelDetail,
      acceptedIds,
      id1,
      id2,
      inFlightId,
      cancelledIds,
      terminalRows,
      id1Row,
      id2Row,
      lateAtMsAfterMarker,
      lateRows,
      veryLateAtMsAfterMarker,
      veryLateRows,
      fixtureStateFinal,
      clickedFile: { path: harness.clickFile, content: clickedContent, lines: clickedLines },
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
      `Cancel: id1=${id1} id2=${id2} inFlight=${inFlightId} cancelled=${JSON.stringify(cancelledIds)} id1Row=${JSON.stringify(id1Row)} id2Row=${JSON.stringify(id2Row)} verifyClicks=${fixtureStateFinal && fixtureStateFinal.verifyClicks} clickedLines=${clickedLines.length}`,
    );

    // ---------- Cancel checks ----------
    setCheck(
      'mediaStreamingBeforeAction',
      mediaStart.snapshot.media.state === 'streaming' &&
        mediaStart.snapshot.media.captureBackend === 'wgc' &&
        mediaStart.snapshot.media.encoder === 'h264_sw',
    );
    setCheck('observeButtonFound', Boolean(elementRow) && Number.isInteger(elementIndex));
    setCheck('clickStartedMarkerObserved', markerState.lastEvent === 'click_started');
    setCheck('twoActionsAccepted', acceptedIds.length >= 2);
    setCheck('cancelDetailOk', cancelDetail.startsWith('actions.cancel OK'));
    setCheck('cancelInFlightIsId1', inFlightId === id1);
    setCheck('cancelCancelledId2', cancelledIds.includes(id2));
    setCheck('id1TerminalInterruptedUnknown', id1InterruptedUnknown);
    setCheck('id1NeverOkDelivered', id1NeverOkDelivered);
    setCheck('id2TerminalCancelledNotStarted', id2CancelledNotStarted);
    setCheck('exactlyOneTerminalRowPerId', sameTerminalRows(terminalRows));
    setCheck('noLateTerminalChange', sameTerminalRows(lateRows) && sameTerminalRows(veryLateRows));
    setCheck('fixtureVerifyClicksOnce', Number(fixtureStateFinal && fixtureStateFinal.verifyClicks) === 1);
    setCheck('clickedFileWrittenOnce', clickedLines.length === 1 && /^clicked /i.test(clickedLines[0]));
    setCheck('fixtureTitleClicked', Boolean(fixtureAfter && fixtureAfter.title === harness.fixtureClickedTitle));
    setCheck(
      'mediaStillStreamingAfterCancel',
      finalSnapshot.media.state === 'streaming' &&
        finalSnapshot.media.error === '' &&
        finalSnapshot.session.id === sessionStarted.session.id,
    );
  } else {
    // ---------- Collect rVFC stats + poll action result concurrently ----------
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
    const fixtureAfter =
      fixtureAfterWindows.find((w) => w.pid === harness.fixtureInfo.pid && w.visible) || null;
    const finalSnapshot = await readUiSnapshot(harness.client);

    const actionRows = actionOutcome.snapshot.action.results || [];
    const lastActionRow = actionRows.length ? actionRows[actionRows.length - 1] : null;
    const actionOkDelivered = Boolean(
      lastActionRow && lastActionRow[4] === 'ok' && lastActionRow[5] === 'delivered',
    );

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
  }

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
