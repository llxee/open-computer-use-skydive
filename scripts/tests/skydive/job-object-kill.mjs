#!/usr/bin/env node
// Job Object hard-kill independent verification (static-authored; run on a real
// interactive Windows desktop in a future session).
//
// Starts runtime serve + fixture + Electron, negotiates, starts a session and
// grants capture consent so the runtime spawns ocu-native-helper.exe inside its
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE job object. Then it hard-kills ONLY the
// runtime process (Stop-Process -Force, no /T tree kill and no graceful
// `runtime stop`) and verifies that the helper exits by itself through the Job
// Object close, leaving no orphan helper/process and clean teardown.
//
// Usage:
//   node scripts/tests/skydive/job-object-kill.mjs --out <dir> [--repo <dir>]
//     [--cdp-port 9222] [--fixture wpf] [--fixture-title "OCU Job Object Fixture"]
//     [--consent-hold-ms 400] [--helper-exit-timeout-ms 6000]
//     [--runtime-exe <path>] [--electron-exe <path>]

import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { readUiSnapshot, sleep, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';
import {
  MEDIA_EXT_RE,
  RealtimeHarness,
  addCleanupChecks,
  diffArrays,
  snapshotMediaFiles,
} from './lib/harness.mjs';

const args = parseArgs();
const consentHoldMs = numberArg(args.consentHoldMs, 400);
const helperExitTimeoutMs = numberArg(args.helperExitTimeoutMs, 6000);

const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(String(args.out || path.join(os.tmpdir(), `skydive-job-object-kill-${stamp}`)));
const consentStateFile = path.join(outDir, 'consent-state.json');

const harness = new RealtimeHarness({
  name: 'job-object-kill',
  outDir,
  repo: args.repo,
  cdpPort: args.cdpPort,
  cdpUrl: args.cdp,
  runtimeExe: args.runtimeExe,
  electronExe: args.electronExe,
  electronDir: args.electronDir,
  fixtureKind: args.fixture || 'wpf',
  fixtureTitle: args.fixtureTitle || 'OCU Job Object Fixture',
  fixtureArgs: [],
  createProtectedConfig: false,
});

const evidence = {
  scenario: 'job-object-kill',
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
    helperExitTimeoutMs,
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
  fs.rmSync(consentStateFile, { force: true });

  stage = 'runtime';
  evidence.steps.runtime = await harness.startRuntime();
  const runtimePid = harness.runtimeInfo.pid;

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

  // Confirm helper started and is streaming before the hard kill.
  stage = 'helper-running';
  const helperPidsBefore = await waitFor(
    () => {
      const pids = harness.helperPids();
      return pids.length > 0 ? pids : null;
    },
    { timeoutMs: 8000, intervalMs: 200, label: 'helper process running' },
  );
  const snapshotBeforeKill = await readUiSnapshot(harness.client);
  evidence.steps.beforeKill = {
    runtimePid,
    helperPids: helperPidsBefore,
    media: {
      state: snapshotBeforeKill.media.state,
      captureBackend: snapshotBeforeKill.media.captureBackend,
      encoder: snapshotBeforeKill.media.encoder,
      error: snapshotBeforeKill.media.error,
    },
    session: {
      id: snapshotBeforeKill.session.id,
      phase: snapshotBeforeKill.session.phase,
      media: snapshotBeforeKill.session.media,
      execution: snapshotBeforeKill.session.execution,
    },
  };
  harness.log(`Helper running before kill: runtimePid=${runtimePid} helperPids=${JSON.stringify(helperPidsBefore)}`);

  // Hard-kill ONLY the runtime process. Deliberately no /T (tree kill) and no
  // graceful `runtime stop` so any helper exit must come from the Job Object
  // KILL_ON_JOB_CLOSE handle closure.
  stage = 'hard-kill-runtime';
  const killAt = Date.now();
  const killCommand = `Stop-Process -Id ${Number(runtimePid)} -Force -ErrorAction Stop`;
  const killResult = spawnSync(
    'powershell.exe',
    ['-NoProfile', '-Command', killCommand],
    { encoding: 'utf8', windowsHide: true, timeout: 15000 },
  );
  evidence.steps.hardKill = {
    killAt: new Date(killAt).toISOString(),
    method: 'powershell Stop-Process -Force (single PID, no /T, no runtime stop)',
    command: killCommand,
    status: killResult.status,
    signal: killResult.signal,
    stdout: (killResult.stdout || '').trim().slice(0, 400),
    stderr: (killResult.stderr || '').trim().slice(0, 400),
    error: killResult.error ? String(killResult.error.message || killResult.error) : null,
    runtimeStopIssuedBeforeCheck: false,
  };
  harness.log(`Hard-kill runtime pid=${runtimePid} result status=${killResult.status}`);

  stage = 'wait-runtime-exit';
  const runtimeExitStart = Date.now();
  await waitFor(() => harness.runtimeInfo.exited === true, {
    timeoutMs: 5000,
    intervalMs: 50,
    label: 'runtime process exited after hard kill',
  });
  const runtimeExitElapsedMs = Date.now() - runtimeExitStart;

  // Verify kill-on-close / no orphan helper: poll helper PIDs while runtime is
  // already dead. The helper must disappear without any runtime cleanup call.
  stage = 'wait-helper-exit';
  const helperExitStart = Date.now();
  let helperExited = false;
  let helperRemaining = harness.helperPids();
  for (;;) {
    helperRemaining = harness.helperPids();
    if (helperRemaining.length === 0) {
      helperExited = true;
      break;
    }
    if (Date.now() - helperExitStart >= helperExitTimeoutMs) {
      break;
    }
    await sleep(100);
  }
  const helperExitElapsedMs = Date.now() - helperExitStart;
  evidence.steps.afterKill = {
    runtimeExited: harness.runtimeInfo.exited,
    runtimeExit: {
      exitCode: harness.runtimeInfo.exitCode,
      signal: harness.runtimeInfo.signal,
      exitedAt: harness.runtimeInfo.exitedAt,
    },
    runtimeExitElapsedMs,
    helperPidsRemaining: helperRemaining,
    helperExited,
    helperExitElapsedMs,
    helperExitTimeoutMs,
  };
  harness.log(
    `After hard kill: runtimeExited=${harness.runtimeInfo.exited} helperExited=${helperExited} helperExitElapsedMs=${helperExitElapsedMs} remaining=${JSON.stringify(helperRemaining)}`,
  );

  const mediaFilesAfterKill = snapshotMediaFiles(harness.repo, harness.outDir);
  const newOutDirFiles = diffArrays(mediaFilesBefore.outDirFiles, mediaFilesAfterKill.outDirFiles);
  const mediaFileCheck = {
    mediaExtensions: String(MEDIA_EXT_RE),
    newRepoMediaFiles: diffArrays(mediaFilesBefore.repoMediaFiles, mediaFilesAfterKill.repoMediaFiles),
    newOutDirMediaFiles: newOutDirFiles.filter((name) => MEDIA_EXT_RE.test(name)),
  };
  harness.saveJson('media-files-check.json', mediaFileCheck);
  evidence.steps.mediaFileCheck = mediaFileCheck;

  setCheck(
    'mediaStreamingWithHelperBeforeKill',
    mediaStart.snapshot.media.state === 'streaming' &&
      mediaStart.snapshot.media.captureBackend === 'wgc' &&
      snapshotBeforeKill.media.state === 'streaming' &&
      helperPidsBefore.length > 0,
  );
  setCheck('runtimeHardKillCommandOk', killResult.status === 0 && !killResult.error);
  setCheck('runtimeExitedAfterHardKill', harness.runtimeInfo.exited === true);
  setCheck('helperExitedAfterRuntimeKill', helperExited === true && helperExitElapsedMs <= helperExitTimeoutMs);
  setCheck('noOrphanHelperPids', helperRemaining.length === 0);
  setCheck(
    'noNewMediaFiles',
    mediaFileCheck.newRepoMediaFiles.length === 0 && mediaFileCheck.newOutDirMediaFiles.length === 0,
  );
} catch (error) {
  evidence.error = { stage, message: String((error && error.message) || error) };
  console.error(`job-object-kill failed at stage=${stage}: ${evidence.error.message}`);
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
  harness.saveJson('job-object-kill-evidence.json', evidence);
  harness.log(
    `Summary: passed=${evidence.passed} error=${evidence.error ? evidence.error.message : 'none'} cleanupEndpointAbsent=${evidence.cleanup.endpointAbsent} remainingHelperPids=${JSON.stringify(evidence.cleanup.remainingHelperPids)} remainingNewProcesses=${JSON.stringify(evidence.cleanup.remainingNewProcesses)}`,
  );
  console.log(`[job-object-kill] evidence: ${path.join(harness.outDir, 'job-object-kill-evidence.json')}`);
  console.log(`[job-object-kill] checks: ${JSON.stringify(evidence.checks)}`);
  if (!evidence.passed) {
    process.exitCode = 1;
  }
}
