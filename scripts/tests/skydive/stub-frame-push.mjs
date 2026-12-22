// Deterministic half-duplex frame-push E2E (no real model, no API key):
// runtime serve -> WPF fixture -> UI-only Electron (capture consent) ->
// skydive-agent-host -> local OpenAI-compatible stub backend. Verifies the
// automatic per-step push policy (off / latest / window) at the real host +
// runtime + WGC image-tap boundary: stub step 1 waits briefly, step 2 checks
// auto_frames metadata and image parts in the model request, then finishes.
//
// Usage: node scripts/tests/skydive/stub-frame-push.mjs [--out <dir>]
//   [--cdp-port 9333] [--host-exe <path>] [--frame-push off|latest|window]
//   [--frame-push-window-ms 3000] [--frame-push-max-frames 3]
//   [--max-steps 4] [--host-timeout-ms 120000]

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');

function parseArgs(argv) {
  const out = {
    out: '',
    cdpPort: 9333,
    hostExe: '',
    framePush: 'window',
    framePushWindowMs: 3000,
    framePushMaxFrames: 3,
    maxSteps: 4,
    hostTimeoutMs: 120000,
  };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    const value = argv[i + 1];
    if (!key.startsWith('--') || value === undefined) {
      throw new Error(`invalid argument: ${key}`);
    }
    i++;
    if (key === '--out') out.out = value;
    else if (key === '--cdp-port') out.cdpPort = Number(value);
    else if (key === '--host-exe') out.hostExe = value;
    else if (key === '--frame-push') out.framePush = value;
    else if (key === '--frame-push-window-ms') out.framePushWindowMs = Number(value);
    else if (key === '--frame-push-max-frames') out.framePushMaxFrames = Number(value);
    else if (key === '--max-steps') out.maxSteps = Number(value);
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  if (!['off', 'latest', 'window'].includes(out.framePush)) {
    throw new Error(`--frame-push must be off, latest, or window, got ${out.framePush}`);
  }
  return out;
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `stub-frame-push-${stamp}`),
);
fs.mkdirSync(outDir, { recursive: true });
const log = (message) => {
  const line = `[${new Date().toISOString()}] ${message}`;
  console.log(line);
  fs.appendFileSync(path.join(outDir, 'run.log'), `${line}\n`);
};

const { RealtimeHarness, splitUnrelatedNpmMcpProcesses } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'harness.mjs')).href
);
const { sleep } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);
const { createStubLlmBackend } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'stub-llm-backend.mjs')).href
);

const EXPECTED_BY_MODE = {
  off: 'FRAME_PUSH_OFF_OK',
  latest: 'FRAME_PUSH_LATEST_OK',
  window: 'FRAME_PUSH_WINDOW_OK',
};
const EXPECTED_FINAL = EXPECTED_BY_MODE[args.framePush];
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const consentStateFile = path.join(outDir, 'consent.json');
const hostResultFile = path.join(outDir, 'host-result.json');

const harness = new RealtimeHarness({
  name: 'stub-frame-push',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle: 'OCU Stub Frame Push Fixture',
  fixtureX: 100,
  fixtureY: 100,
  fixtureWidth: 520,
  fixtureHeight: 360,
  fixtureArgs: ['-StateFile', fixtureStateFile, '-HoldForeground'],
  runtimeEnv: { OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1' },
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});

const summary = {
  outDir,
  scenario: 'stub-frame-push',
  framePush: args.framePush,
  framePushWindowMs: args.framePushWindowMs,
  framePushMaxFrames: args.framePushMaxFrames,
  checks: {},
  scriptLog: [],
  error: null,
  passed: false,
};

function inspectRequest(request) {
  let imageParts = 0;
  for (const message of request.messages || []) {
    if (!message || !Array.isArray(message.content)) continue;
    for (const part of message.content) {
      if (part && part.type === 'image_url') imageParts++;
    }
  }
  const text = String(request.userText || '');
  const match = /auto_frames: mode=(\w+) returned=(\d+) delivered=(\d+)/.exec(text);
  const meta = match
    ? { mode: match[1], returned: Number(match[2]), delivered: Number(match[3]) }
    : null;
  return { imageParts, meta, hasAutoFrames: text.includes('auto_frames:') };
}

const scriptLog = [];
let stub = null;
try {
  const hostExe = path.resolve(args.hostExe || path.join(REPO, 'dist', 'windows', 'amd64', 'skydive-agent-host.exe'));
  if (!fs.existsSync(hostExe)) throw new Error(`host executable not found: ${hostExe}`);

  stub = await createStubLlmBackend({
    recordFile: path.join(outDir, 'stub-requests.json'),
    script: (request, index) => {
      const info = inspectRequest(request);
      const entry = { call: index + 1, ...info };
      if (index === 0) {
        if (args.framePush === 'off' && (info.hasAutoFrames || info.imageParts > 0)) {
          entry.unexpected = 'off mode received automatic images';
        }
        if (args.framePush === 'window' && info.meta && info.meta.mode !== 'window') {
          entry.unexpected = 'window mode meta mismatch';
        }
        if (args.framePush === 'latest' && (!info.meta || info.meta.mode !== 'latest' || info.imageParts < 1)) {
          entry.unexpected = 'latest mode missing pushed image';
        }
        entry.tool = 'perform_action';
        scriptLog.push(entry);
        return { tool: 'perform_action', arguments: { type: 'wait', params: { durationMs: 800 } } };
      }
      if (index === 1) {
        entry.tool = 'finish';
        let ok = true;
        if (args.framePush === 'off') {
          ok = !info.hasAutoFrames && info.imageParts === 0;
        } else if (args.framePush === 'latest') {
          ok = Boolean(info.meta && info.meta.mode === 'latest' && info.meta.delivered >= 1 && info.imageParts >= 1);
        } else {
          ok = Boolean(
            info.meta &&
              info.meta.mode === 'window' &&
              info.meta.delivered >= 1 &&
              info.imageParts >= 1 &&
              info.imageParts <= args.framePushMaxFrames,
          );
        }
        scriptLog.push(entry);
        return {
          tool: 'finish',
          arguments: { finalAnswer: ok ? EXPECTED_FINAL : `${EXPECTED_FINAL}_MISMATCH` },
        };
      }
      entry.tool = 'finish_extra';
      scriptLog.push(entry);
      return { tool: 'finish', arguments: { finalAnswer: 'UNEXPECTED_EXTRA_PROVIDER_CALL' } };
    },
  });
  summary.stubUrl = stub.url;
  log(`stub LLM backend listening at ${stub.url}/v1 (frame-push=${args.framePush}, dummy key only)`);

  await harness.init();
  await harness.startRuntime();
  const fixture = await harness.startFixture();
  const fixtureHwnd = Number(fixture.window.hwnd);
  summary.fixture = { hwnd: fixtureHwnd, rect: fixture.window.rect };
  const electron = await harness.startElectron();
  summary.electronPid = electron.pid;
  await sleep(1800);

  const consentDriver = harness.spawnDialogDriver({
    stateFile: consentStateFile,
    keys: '+{TAB}{ENTER}',
    holdMs: 400,
    timeoutMs: 25000,
  });

  const hostOut = fs.createWriteStream(path.join(outDir, 'host.stdout.log'));
  const hostErr = fs.createWriteStream(path.join(outDir, 'host.stderr.log'));
  const hostArgs = [
    '--window-id', String(fixtureHwnd),
    '--provider', 'stub-openai-compatible',
    '--model', 'stub-fixed-model',
    '--api-endpoint', `${stub.url}/v1`,
    '--credential-env', 'OCU_MODEL_API_KEY',
    '--reasoning-effort', 'none',
    '--task', 'Wait briefly, then confirm the automatic frame-push context.',
    '--instructions', 'Call perform_action wait once, then finish with the exact expected token.',
    '--max-elements', '1000',
    '--max-steps', String(args.maxSteps),
    '--frame-push', args.framePush,
    '--frame-push-window-ms', String(args.framePushWindowMs),
    '--frame-push-max-frames', String(args.framePushMaxFrames),
    '--timeout', `${Math.max(30, Math.ceil(args.hostTimeoutMs / 1000))}s`,
    '--result-file', hostResultFile,
  ];
  const host = spawn(hostExe, hostArgs, {
    cwd: REPO,
    env: { ...process.env, OCU_MODEL_API_KEY: 'stub-test-key' },
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  });
  let hostExit = null;
  const hostDone = new Promise((resolve) => {
    host.on('exit', (code, signal) => {
      hostExit = { code, signal };
      resolve(hostExit);
    });
  });
  host.stdout.on('data', (chunk) => {
    const text = chunk.toString('utf8');
    hostOut.write(text);
    for (const line of text.split(/\r?\n/)) {
      if (line.trim()) log(`host: ${line.slice(0, 240)}`);
    }
  });
  host.stderr.on('data', (chunk) => hostErr.write(chunk));

  let timedOut = false;
  await Promise.race([
    hostDone,
    sleep(args.hostTimeoutMs).then(() => {
      timedOut = true;
    }),
  ]);
  if (timedOut && hostExit === null) {
    log('host timeout; stopping owned host');
    try {
      spawnSync('taskkill', ['/PID', String(host.pid), '/T', '/F'], { windowsHide: true, timeout: 8000 });
    } catch {}
    await Promise.race([hostDone, sleep(5000)]);
  }
  hostOut.end();
  hostErr.end();
  const consent = await Promise.race([
    consentDriver.done,
    sleep(30000).then(() => ({ code: null, timeout: true })),
  ]);
  await sleep(700);
  summary.hostExit = hostExit;
  summary.consent = { code: consent.code, timeout: Boolean(consent.timeout) };
  summary.stub = stub.summary();
  summary.scriptLog = scriptLog;

  const hostResult = fs.existsSync(hostResultFile) ? JSON.parse(fs.readFileSync(hostResultFile, 'utf8')) : null;
  summary.hostResult = hostResult;
  summary.finalAnswer = (hostResult && hostResult.finalAnswer) || '';
  const usage = (hostResult && hostResult.usage) || {};
  summary.usage = {
    turnsStarted: Number(usage.turnsStarted || 0),
    turnsCompleted: Number(usage.turnsCompleted || 0),
    providerSteps: Number(usage.providerSteps || 0),
    imagesRequested: Number(usage.imagesRequested || 0),
    imagesReceived: Number(usage.imagesReceived || 0),
  };
  await sleep(300);
  summary.fixtureState = fs.existsSync(fixtureStateFile)
    ? JSON.parse(fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''))
    : null;

  const metrics = (hostResult && hostResult.metrics) || {};
  const stepMetrics = metrics.providerSteps || [];
  summary.checks.hostExitZero = Boolean(hostExit && hostExit.code === 0);
  summary.checks.hostResultOk = Boolean(hostResult && hostResult.ok === true);
  summary.checks.stateDone = Boolean(hostResult && hostResult.state === 'done');
  summary.checks.finalAnswerExpected = summary.finalAnswer.includes(EXPECTED_FINAL) && !summary.finalAnswer.includes('_MISMATCH');
  summary.checks.providerStepsTwo = summary.usage.providerSteps === 2;
  summary.checks.turnsCompletedOne = summary.usage.turnsCompleted === 1;
  summary.checks.turnsStartedOne = summary.usage.turnsStarted === 1;
  summary.checks.stubRequestCountTwo = summary.stub.requestCount === 2;
  summary.checks.stubSecondRequestFinished = summary.stub.requests[1]?.tool === 'finish';
  summary.checks.hostFramePushMode = hostResult?.framePushMode === args.framePush;
  summary.checks.hostFramePushBounds =
    args.framePush === 'window'
      ? hostResult?.framePushWindowMs === args.framePushWindowMs && hostResult?.framePushMaxFrames === args.framePushMaxFrames
      : true;
  summary.checks.metricsFramePushMode = metrics.framePushMode === args.framePush;
  summary.checks.metricsFramePushes =
    args.framePush === 'off'
      ? !metrics.framePushes
      : metrics.framePushes === 2 && metrics.framePushFrames >= 1;
  summary.checks.stepMetricsPushedFrames =
    args.framePush === 'off'
      ? stepMetrics.every((step) => !step.pushedFrames)
      : stepMetrics.length === 2 && stepMetrics[0].pushedFrames >= 0 && stepMetrics[1].pushedFrames >= 1;
  if (args.framePush === 'window') {
    summary.checks.windowSecondRequestHasFrames =
      scriptLog[1]?.meta?.mode === 'window' && scriptLog[1]?.meta?.delivered >= 1 && scriptLog[1]?.imageParts >= 1;
    summary.checks.windowSecondRequestBounded =
      scriptLog[1]?.imageParts <= args.framePushMaxFrames &&
      scriptLog[1]?.meta?.delivered <= args.framePushMaxFrames &&
      scriptLog[1]?.imageParts === scriptLog[1]?.meta?.delivered;
  } else if (args.framePush === 'latest') {
    summary.checks.latestRequestsHaveFrames =
      scriptLog[0]?.meta?.mode === 'latest' && scriptLog[0]?.imageParts >= 1 && scriptLog[1]?.meta?.mode === 'latest' && scriptLog[1]?.imageParts >= 1;
  } else {
    summary.checks.offRequestsHaveNoAutoFrames =
      scriptLog.every((entry) => !entry.hasAutoFrames && entry.imageParts === 0);
  }
  summary.checks.consentDriverZero = consent.code === 0;
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  if (stub) {
    try {
      if (!summary.stub) summary.stub = stub.summary();
      await stub.close();
      summary.stubClosed = true;
    } catch (error) {
      summary.stubClosed = false;
      summary.stubCloseError = String((error && error.message) || error).slice(0, 300);
    }
  }
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  const { owned: remainingNewProcesses, unrelated: remainingUnrelatedNpmMcpProcesses } =
    splitUnrelatedNpmMcpProcesses(cleanup.remainingNewProcesses || []);
  summary.cleanup = {
    runtimeExited: Boolean(cleanup.runtimeExited),
    fixtureExited: Boolean(cleanup.fixtureExited),
    electronExited: Boolean(cleanup.electronExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
    remainingHelperPids: cleanup.remainingHelperPids || [],
    remainingNewProcesses,
    remainingUnrelatedNpmMcpProcesses,
  };
  if (cleanup.error) summary.cleanup.error = cleanup.error;
}

summary.checks.stubClosed = summary.stubClosed === true;
summary.checks.cleanupOk =
  summary.cleanup &&
  summary.cleanup.runtimeExited &&
  summary.cleanup.fixtureExited &&
  summary.cleanup.electronExited &&
  summary.cleanup.endpointAbsent &&
  (summary.cleanup.remainingHelperPids || []).length === 0 &&
  (summary.cleanup.remainingNewProcesses || []).length === 0;
const failedChecks = Object.entries(summary.checks)
  .filter(([, ok]) => !ok)
  .map(([key]) => key);
summary.failedChecks = failedChecks;
summary.passed = !summary.error && failedChecks.length === 0;
summary.finishedAt = new Date().toISOString();
fs.writeFileSync(path.join(outDir, 'stub-frame-push-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
