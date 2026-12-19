#!/usr/bin/env node
// Grant-reuse real E2E scenario:
//   media.start (consent allow) -> streaming/indicator excluded -> media.stop
//   (indicator destroyed, helper exited, session kept) -> media.start again in
//   the same session via renderer startMedia()/prepareCaptureIndicator:
//   no second consent dialog, indicator reappears, streaming resumes, and the
//   decoded video excludes the indicator rect shortly after start and after a
//   short settle. Cleans up everything and writes grant-reuse-evidence.json.
//
// Usage:
//   node scripts/tests/skydive/grant-reuse.mjs [--out <dir>] [--repo <dir>]
//     [--cdp-port 9222] [--consent-hold-ms 400] [--dialog-watch-ms 5000]
//     [--settle-ms 1200] [--fixture-timeout-ms ...]

import fs from 'node:fs';
import path from 'node:path';
import {
  INDICATOR_MATCH,
  findTarget,
  getTargets,
  readUiSnapshot,
  sleep,
} from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';
import {
  RealtimeHarness,
  addCleanupChecks,
  controlRectFor,
  indicatorExclusion,
  pickSample,
} from './lib/harness.mjs';

const args = parseArgs();
const consentHoldMs = numberArg(args.consentHoldMs, 400);
const dialogWatchMs = numberArg(args.dialogWatchMs, 5000);
const settleMs = numberArg(args.settleMs, 1200);

const harness = new RealtimeHarness({
  name: 'grant-reuse',
  outDir: args.out,
  repo: args.repo,
  cdpPort: args.cdpPort,
  cdpUrl: args.cdp,
  runtimeExe: args.runtimeExe,
  electronExe: args.electronExe,
  electronDir: args.electronDir,
  fixtureKind: args.fixture || 'wpf',
  fixtureTitle: args.fixtureTitle || 'OCU Grant Reuse Fixture',
  createProtectedConfig: false,
});

const evidence = {
  scenario: 'grant-reuse',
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
    dialogWatchMs,
    settleMs,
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
  const sessionId = sessionStarted.session.id;
  const sessionEpoch = sessionStarted.session.epoch;
  evidence.steps.sessionStart = sessionStarted.session;

  // ---------- First media.start with native capture consent ----------
  stage = 'first-media-start';
  const consentStateFile = path.join(harness.outDir, 'consent-1-state.json');
  const first = await harness.startMedia({
    consentStateFile,
    keys: '+{TAB}{ENTER}',
    holdMs: consentHoldMs,
    timeoutMs: 30000,
  });
  evidence.steps.firstStart = {
    media: first.snapshot.media,
    videoTrack: first.snapshot.videoTrack,
    session: first.snapshot.session,
    consent: first.consent,
  };
  await harness.waitVideoReady(15000);
  const helperPidsDuringFirst = harness.helperPids();
  const indicatorFirst = await harness.getIndicatorInfo();
  if (!indicatorFirst.physicalRect) {
    throw new Error('Indicator window not found during first streaming');
  }
  const screen = indicatorFirst.physicalScreen;
  const firstIndicatorRect = {
    x: indicatorFirst.physicalRect.x,
    y: indicatorFirst.physicalRect.y,
    width: indicatorFirst.physicalRect.width,
    height: indicatorFirst.physicalRect.height,
  };
  const firstSampleRects = [
    { label: 'indicator', x: firstIndicatorRect.x, y: firstIndicatorRect.y, w: firstIndicatorRect.width, h: firstIndicatorRect.height },
    controlRectFor(firstIndicatorRect),
  ];
  const baselineSample = await harness.sampleRects(firstSampleRects, screen);
  harness.saveJson('grant-baseline.json', baselineSample);
  const baselineIndicator = indicatorExclusion(pickSample(baselineSample, 'indicator'));
  const baselineControl = pickSample(baselineSample, 'indicator_control');
  evidence.steps.baseline = {
    indicatorWindow: indicatorFirst.win,
    indicatorCdpTarget: indicatorFirst.cdpTarget,
    indicatorRectPhysical: firstIndicatorRect,
    controlRectPhysical: controlRectFor(firstIndicatorRect),
    videoRect: (baselineSample.samples || []).find((item) => item.label === 'indicator')?.videoRect || null,
    stats: { indicator: baselineIndicator, control: baselineControl },
    videoAtSample: baselineSample.videoAtSample,
  };
  harness.log(
    `First streaming baseline: indicator avgLuma=${baselineIndicator && baselineIndicator.avgLuma} red=${baselineIndicator && baselineIndicator.redPixels} slatePct=${baselineIndicator && baselineIndicator.slatePct} excluded=${baselineIndicator && baselineIndicator.excluded}`,
  );

  // ---------- Stop media, verify indicator/helper teardown, session kept ----------
  stage = 'media-stop';
  const stopped = await harness.stopMedia();
  const afterStop = {
    media: stopped.media,
    session: stopped.session,
    video: stopped.videoTrack.video,
    helperPidsDuringFirst,
  };
  const indicatorGone = await harness.waitIndicatorDestroyed(6000);
  const helperGone = await harness.waitHelperExit(10000);
  const snapshotAfterStop = await readUiSnapshot(harness.client);
  afterStop.indicatorDestroyed = indicatorGone;
  afterStop.helperExit = helperGone;
  afterStop.snapshotAfterStop = {
    session: {
      id: snapshotAfterStop.session.id,
      phase: snapshotAfterStop.session.phase,
      media: snapshotAfterStop.session.media,
      execution: snapshotAfterStop.session.execution,
    },
    media: {
      state: snapshotAfterStop.media.state,
      error: snapshotAfterStop.media.error,
    },
  };
  evidence.steps.afterStop = afterStop;
  harness.log(
    `After media.stop: state=${stopped.media.state} indicatorDestroyed=${indicatorGone.destroyed} (${indicatorGone.elapsedMs}ms) helperExited=${helperGone.exited} (${helperGone.elapsedMs}ms) sessionId=${snapshotAfterStop.session.id}`,
  );

  // ---------- Second media.start in same session (grant reuse) ----------
  stage = 'restart-media';
  const watchStateFile = path.join(harness.outDir, 'restart-dialog-watch.json');
  fs.rmSync(watchStateFile, { force: true });
  // Watcher detects any native Electron dialog during restart. If one appears
  // (bug), it presses Enter (default deny) so media.start fails fast instead of
  // hanging, and the evidence records the dialog.
  const watcher = harness.spawnDialogDriver({
    stateFile: watchStateFile,
    releaseFile: '',
    keys: '{ENTER}',
    holdMs: 250,
    timeoutMs: dialogWatchMs,
  });

  await harness.waitSnapshot((snapshot) => snapshot.media.startDisabled === false, {
    timeoutMs: 6000,
    intervalMs: 150,
    label: 'media-start enabled for restart',
  });

  const restartClickAt = Date.now();
  await harness.clickSelector('#media-start');

  // Track when the indicator CDP target reappears (main prepares it from
  // renderer startMedia() before media.start runs).
  const indicatorTargetFirstSeen = (async () => {
    const started = Date.now();
    while (Date.now() - started < dialogWatchMs) {
      try {
        const targets = await getTargets(harness.cdpUrl);
        if (findTarget(targets, INDICATOR_MATCH, 'page')) {
          return Date.now() - restartClickAt;
        }
      } catch {
        // ignore transient CDP target fetch failures
      }
      await sleep(80);
    }
    return null;
  })();

  const restartStream = await harness.waitSnapshot(
    (snapshot) => {
      const state = (snapshot.media.state || '').trim();
      const video = snapshot.videoTrack.video;
      if (state === 'streaming' && video && video.width > 0 && video.height > 0) return true;
      if (snapshot.media.error) throw new Error(`restart media.start error: ${snapshot.media.error}`);
      return false;
    },
    { timeoutMs: 15000, intervalMs: 100, label: 'restart media streaming (grant reuse)' },
  );
  const streamDetectedMs = Date.now() - restartClickAt;
  const indicatorTargetSeenMs = await indicatorTargetFirstSeen;

  const indicatorSecond = await harness.getIndicatorInfo();
  if (!indicatorSecond.physicalRect) {
    throw new Error('Indicator window not found after media restart');
  }
  const secondScreen = indicatorSecond.physicalScreen;
  const secondIndicatorRect = {
    x: indicatorSecond.physicalRect.x,
    y: indicatorSecond.physicalRect.y,
    width: indicatorSecond.physicalRect.width,
    height: indicatorSecond.physicalRect.height,
  };
  const secondSampleRects = [
    { label: 'indicator', x: secondIndicatorRect.x, y: secondIndicatorRect.y, w: secondIndicatorRect.width, h: secondIndicatorRect.height },
    controlRectFor(secondIndicatorRect),
  ];
  const shortlySample = await harness.sampleRects(secondSampleRects, secondScreen);
  const shortlySampledAtMs = Date.now() - restartClickAt;
  harness.saveJson('grant-restart-shortly.json', shortlySample);
  const shortlyIndicator = indicatorExclusion(pickSample(shortlySample, 'indicator'));
  const shortlyControl = pickSample(shortlySample, 'indicator_control');

  await sleep(settleMs);
  const indicatorSecondSettled = await harness.getIndicatorInfo();
  const settledSample = await harness.sampleRects(secondSampleRects, secondScreen);
  const settledSampledAtMs = Date.now() - restartClickAt;
  harness.saveJson('grant-restart-settled.json', settledSample);
  const settledIndicator = indicatorExclusion(pickSample(settledSample, 'indicator'));
  const settledControl = pickSample(settledSample, 'indicator_control');
  const snapshotAfterRestart = await readUiSnapshot(harness.client);
  const helperPidsDuringSecond = harness.helperPids();

  const watchExit = await watcher.done;
  let watchState = null;
  try {
    if (fs.existsSync(watchStateFile)) watchState = harness.readJsonFile(watchStateFile);
  } catch {
    watchState = null;
  }
  const dialogSeen = Boolean(watchState && watchState.phase === 'sent');

  const windowsAfter = harness.getWindows([harness.electronInfo.pid]);
  const dialogWindowsNow = (windowsAfter.windows || []).filter(
    (w) =>
      w.visible &&
      !(w.title || '').startsWith('Skydive Reference Host') &&
      w.rect.width >= 500 &&
      w.rect.height >= 200,
  );

  evidence.steps.restart = {
    clickAt: new Date(restartClickAt).toISOString(),
    streamDetectedMs,
    indicatorTargetFirstSeenMs: indicatorTargetSeenMs,
    shortlySampledAtMs,
    settledSampledAtMs,
    media: restartStream.media,
    session: restartStream.session,
    videoTrack: restartStream.videoTrack,
    indicatorWindow: indicatorSecond.win,
    indicatorCdpTarget: indicatorSecond.cdpTarget,
    indicatorWindowAfterSettle: indicatorSecondSettled.win,
    indicatorRectPhysical: secondIndicatorRect,
    helperPidsDuringSecond,
    shortly: {
      indicator: shortlyIndicator,
      control: shortlyControl,
      videoRect: (shortlySample.samples || []).find((item) => item.label === 'indicator')?.videoRect || null,
      videoAtSample: shortlySample.videoAtSample,
    },
    settled: {
      indicator: settledIndicator,
      control: settledControl,
      videoRect: (settledSample.samples || []).find((item) => item.label === 'indicator')?.videoRect || null,
      videoAtSample: settledSample.videoAtSample,
    },
    snapshotAfterRestart: {
      session: {
        id: snapshotAfterRestart.session.id,
        epoch: snapshotAfterRestart.session.epoch,
        phase: snapshotAfterRestart.session.phase,
        media: snapshotAfterRestart.session.media,
        execution: snapshotAfterRestart.session.execution,
      },
      media: {
        state: snapshotAfterRestart.media.state,
        captureBackend: snapshotAfterRestart.media.captureBackend,
        encoder: snapshotAfterRestart.media.encoder,
        actual: snapshotAfterRestart.media.actual,
        error: snapshotAfterRestart.media.error,
      },
    },
    dialogWatcher: {
      exitCode: watchExit.code,
      signal: watchExit.signal,
      state: watchState,
      stdout: watchExit.stdout.trim().slice(0, 600),
      stderr: watchExit.stderr.trim().slice(0, 600),
      dialogSeen,
    },
    dialogWindowsAfterSettle: dialogWindowsNow,
  };
  harness.log(
    `Restart streaming detected in ${streamDetectedMs}ms (indicator target first seen at ${indicatorTargetSeenMs}ms); dialogWatcher=${watchState && watchState.phase} exit=${watchExit.code}; indicator shortly red=${shortlyIndicator && shortlyIndicator.redPixels} slatePct=${shortlyIndicator && shortlyIndicator.slatePct} luma=${shortlyIndicator && shortlyIndicator.avgLuma}; settled red=${settledIndicator && settledIndicator.redPixels} slatePct=${settledIndicator && settledIndicator.slatePct} luma=${settledIndicator && settledIndicator.avgLuma}`,
  );

  // ---------- Scenario checks ----------
  setCheck(
    'firstStreaming',
    first.snapshot.media.state === 'streaming' &&
      first.snapshot.media.captureBackend === 'wgc' &&
      first.snapshot.media.encoder === 'h264_sw',
  );
  setCheck(
    'firstConsentDialogAllowed',
    Boolean(first.consent && first.consent.exitCode === 0 && first.consent.state && first.consent.state.phase === 'sent'),
  );
  setCheck('baselineIndicatorExcluded', Boolean(baselineIndicator && baselineIndicator.excluded));
  setCheck('mediaStopStopped', stopped.media.state === 'stopped');
  setCheck('indicatorDestroyedAfterStop', indicatorGone.destroyed);
  setCheck('helperExitedAfterStop', helperGone.exited);
  setCheck(
    'sessionPreservedAfterStop',
    snapshotAfterStop.session.id === sessionId &&
      snapshotAfterStop.session.media === 'stopped' &&
      snapshotAfterStop.session.phase !== 'ended',
  );
  setCheck(
    'restartStreamingSameSession',
    restartStream.media.state === 'streaming' &&
      restartStream.session.id === sessionId &&
      restartStream.session.epoch === sessionEpoch,
  );
  setCheck(
    'restartUsesWgcH264Sw',
    restartStream.media.captureBackend === 'wgc' && restartStream.media.encoder === 'h264_sw',
  );
  setCheck(
    'noSecondConsentDialog',
    dialogSeen === false && Boolean(watchState && watchState.phase === 'not_found') && dialogWindowsNow.length === 0,
  );
  setCheck(
    'indicatorReappeared',
    Boolean(indicatorSecond.win && indicatorSecond.physicalRect && indicatorSecond.cdpTarget) &&
      Boolean(indicatorSecondSettled.win) &&
      indicatorTargetSeenMs !== null,
  );
  setCheck('indicatorExcludedRestartShortly', Boolean(shortlyIndicator && shortlyIndicator.excluded));
  setCheck('indicatorExcludedRestartSettled', Boolean(settledIndicator && settledIndicator.excluded));
  setCheck('helperRestarted', helperPidsDuringSecond.length > 0);
  setCheck(
    'sessionStillStreamingAfterRestart',
    snapshotAfterRestart.session.id === sessionId &&
      snapshotAfterRestart.media.state === 'streaming' &&
      snapshotAfterRestart.media.error === '',
  );

  // ---------- Final teardown ----------
  stage = 'final-media-stop';
  const finalStopped = await harness.stopMedia();
  const finalIndicatorGone = await harness.waitIndicatorDestroyed(6000);
  const finalHelperGone = await harness.waitHelperExit(10000);
  stage = 'session-stop';
  const finalSession = await harness.stopSession();
  evidence.steps.teardown = {
    mediaStop: {
      media: finalStopped.media,
      sessionMedia: finalStopped.session.media,
      sessionPhase: finalStopped.session.phase,
    },
    indicatorDestroyed: finalIndicatorGone,
    helperExit: finalHelperGone,
    sessionStop: {
      id: finalSession.session.id,
      phase: finalSession.session.phase,
      media: finalSession.session.media,
      execution: finalSession.session.execution,
    },
  };
  setCheck('finalMediaStopStopped', finalStopped.media.state === 'stopped');
  setCheck('finalIndicatorDestroyed', finalIndicatorGone.destroyed);
  setCheck('finalHelperExited', finalHelperGone.exited);
  setCheck('sessionEnded', finalSession.session.phase === 'ended');
} catch (error) {
  evidence.error = { stage, message: String((error && error.message) || error) };
  console.error(`grant-reuse failed at stage=${stage}: ${evidence.error.message}`);
} finally {
  try {
    evidence.cleanup = await harness.cleanup();
  } catch (error) {
    evidence.cleanup = { error: String((error && error.message) || error) };
  }
  addCleanupChecks(evidence.checks, evidence.cleanup);
  // Keep booleanChecks for pass/fail evaluation; cleanup booleans are in evidence.checks.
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
  harness.saveJson('grant-reuse-evidence.json', evidence);
  harness.log(
    `Summary: passed=${evidence.passed} error=${evidence.error ? evidence.error.message : 'none'} cleanupEndpointAbsent=${evidence.cleanup.endpointAbsent} protectedConfigAbsent=${evidence.cleanup.protectedConfigAbsent} remainingNewProcesses=${JSON.stringify(evidence.cleanup.remainingNewProcesses)}`,
  );
  console.log(`[grant-reuse] evidence: ${path.join(harness.outDir, 'grant-reuse-evidence.json')}`);
  console.log(`[grant-reuse] checks: ${JSON.stringify(evidence.checks)}`);
  if (!evidence.passed) {
    process.exitCode = 1;
  }
}
