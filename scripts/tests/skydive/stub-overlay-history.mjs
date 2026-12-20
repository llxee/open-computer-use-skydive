// Deterministic host + runtime + Electron E2E with a scripted stub LLM backend
// (no real model, no real credential). Exercises the model-facing paths added
// for H-11 zero-frame historical window metadata and H-10 overlay message
// revisions/idempotency/clear through the real skydive-agent-host,
// runtimeadapters, runtime pipe and Electron overlays.
//
// Scripted provider steps:
//  1. request_images kind=window windowMs=100 endMs=99 maxFrames=1 (no frame
//     can fall in the 1ms selection gap -> zero frames + no_frames_in_window)
//  2. verify image metadata line reached the model; show_overlay id/revision 1
//  3. verify delivered revision 1; replay identical idempotent call
//  4. verify duplicate=true revision 1; update same id with revision omitted
//  5. verify delivered revision 2; send stale revision 1 with different text
//  6. verify revision conflict currentRevision=2; show_overlay clear:true
//  7. verify status=cleared no-ack note; finish
//
// Usage: node scripts/tests/skydive/stub-overlay-history.mjs [--out <dir>]
//   [--cdp-port 9333] [--host-exe <path>] [--host-timeout-ms 120000]

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');

function parseArgs(argv) {
  const out = { out: '', cdpPort: 9333, hostExe: '', hostTimeoutMs: 120000 };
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
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  return out;
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `stub-overlay-history-${stamp}`),
);
fs.mkdirSync(outDir, { recursive: true });
const log = (message) => {
  const line = `[${new Date().toISOString()}] ${message}`;
  console.log(line);
  fs.appendFileSync(path.join(outDir, 'run.log'), `${line}\n`);
};

const { RealtimeHarness } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'harness.mjs')).href
);
const { sleep } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);
const { createStubLlmBackend } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'stub-llm-backend.mjs')).href
);

const EXPECTED_FINAL = 'MODEL_OVERLAY_HISTORY_DONE';
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const consentStateFile = path.join(outDir, 'consent.json');
const hostResultFile = path.join(outDir, 'host-result.json');

const harness = new RealtimeHarness({
  name: 'stub-overlay-history',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle: 'OCU Stub Overlay History Fixture',
  fixtureX: 100,
  fixtureY: 100,
  fixtureWidth: 520,
  fixtureHeight: 360,
  fixtureArgs: ['-StateFile', fixtureStateFile, '-HoldForeground'],
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});

const summary = { outDir, scenario: 'stub-overlay-history', checks: {}, scriptLog: [], error: null, passed: false };
const scriptLog = [];
let stub = null;

const imagePartCount = (messages) => {
  let count = 0;
  for (const message of messages || []) {
    if (!message || !Array.isArray(message.content)) continue;
    for (const part of message.content) {
      if (part && part.type === 'image_url') count++;
    }
  }
  return count;
};
const field = (text, name) => {
  const match = new RegExp(`(?:^|\\s)${name}=(\\S+)`).exec(String(text || ''));
  return match ? match[1] : '';
};
const lastOverlayLine = (userText) => {
  const lines = String(userText || '').split('\n');
  let heading = -1;
  for (let i = lines.length - 1; i >= 0; i--) {
    if (lines[i].includes('overlay_result')) {
      heading = i;
      break;
    }
  }
  if (heading < 0) return '';
  for (let i = heading + 1; i < lines.length; i++) {
    if (lines[i].trim()) return lines[i].trim();
  }
  return '';
};
const lastImageLine = (userText) => {
  const lines = String(userText || '')
    .split('\n')
    .filter((line) => line.includes('images: [] window'));
  return lines.length ? lines[lines.length - 1] : '';
};

const SHOW_INITIAL = {
  id: 'model-msg-1',
  revision: 1,
  idempotencyKey: 'model-key-1',
  message: { text: 'MODEL REVISION ONE', severity: 'info', ttlMs: 30000 },
};
const SHOW_DUPLICATE = {
  id: 'model-msg-1',
  revision: 1,
  idempotencyKey: 'model-key-1',
  message: { text: 'MODEL REVISION ONE', severity: 'info', ttlMs: 30000 },
};
const SHOW_UPDATE = {
  id: 'model-msg-1',
  message: { text: 'MODEL REVISION TWO', severity: 'info', ttlMs: 30000 },
};
const SHOW_STALE = {
  id: 'model-msg-1',
  revision: 1,
  message: { text: 'STALE MODEL TEXT', severity: 'info', ttlMs: 30000 },
};

try {
  const hostExe = args.hostExe ? path.resolve(args.hostExe) : '';
  if (!hostExe || !fs.existsSync(hostExe)) {
    throw new Error(`host executable not found: ${hostExe || '(unspecified)'}`);
  }

  stub = await createStubLlmBackend({
    recordFile: path.join(outDir, 'stub-requests.json'),
    script: (request, index) => {
      const entry = { call: index + 1, tool: '', detail: {} };
      const userText = request.userText || '';
      if (index === 0) {
        entry.tool = 'request_images';
        entry.detail = {
          toolNames: request.toolNames || [],
          initialMessageCount: request.messageCount || 0,
          imagePartCount: imagePartCount(request.messages),
        };
        scriptLog.push(entry);
        return {
          tool: 'request_images',
          arguments: { kind: 'window', windowMs: 100, endMs: 99, maxFrames: 1 },
        };
      }
      if (index === 1) {
        const imageLine = lastImageLine(userText);
        entry.tool = 'show_overlay';
        entry.detail = {
          imageLine,
          imagePartCount: imagePartCount(request.messages),
          zeroFrames: imageLine.startsWith('images: [] window'),
          requestedWindowMs: field(imageLine, 'requestedWindowMs'),
          endMs: field(imageLine, 'endMs'),
          availableWindowMs: field(imageLine, 'availableWindowMs'),
          degraded: field(imageLine, 'degraded'),
          degradedReasons: field(imageLine, 'degradedReasons'),
          staleGeometry: field(imageLine, 'staleGeometry'),
        };
        scriptLog.push(entry);
        return { tool: 'show_overlay', arguments: SHOW_INITIAL };
      }
      if (index === 2) {
        const overlayLine = lastOverlayLine(userText);
        entry.tool = 'show_overlay_duplicate';
        entry.detail = {
          overlayLine,
          overlayId: field(overlayLine, 'overlayId'),
          status: field(overlayLine, 'status'),
          revision: field(overlayLine, 'revision'),
          duplicate: field(overlayLine, 'duplicate'),
        };
        scriptLog.push(entry);
        return { tool: 'show_overlay', arguments: SHOW_DUPLICATE };
      }
      if (index === 3) {
        const overlayLine = lastOverlayLine(userText);
        entry.tool = 'show_overlay_update';
        entry.detail = {
          overlayLine,
          overlayId: field(overlayLine, 'overlayId'),
          status: field(overlayLine, 'status'),
          revision: field(overlayLine, 'revision'),
          duplicate: field(overlayLine, 'duplicate'),
        };
        scriptLog.push(entry);
        return { tool: 'show_overlay', arguments: SHOW_UPDATE };
      }
      if (index === 4) {
        const overlayLine = lastOverlayLine(userText);
        entry.tool = 'show_overlay_stale';
        entry.detail = {
          overlayLine,
          overlayId: field(overlayLine, 'overlayId'),
          status: field(overlayLine, 'status'),
          revision: field(overlayLine, 'revision'),
          duplicate: field(overlayLine, 'duplicate'),
        };
        scriptLog.push(entry);
        return { tool: 'show_overlay', arguments: SHOW_STALE };
      }
      if (index === 5) {
        const overlayLine = lastOverlayLine(userText);
        entry.tool = 'show_overlay_clear';
        entry.detail = {
          overlayLine,
          status: field(overlayLine, 'status'),
          delivery: field(overlayLine, 'delivery'),
          errorCode: field(overlayLine, 'errorCode'),
          currentRevision: field(overlayLine, 'currentRevision'),
        };
        scriptLog.push(entry);
        return { tool: 'show_overlay', arguments: { clear: true } };
      }
      if (index === 6) {
        const overlayLine = lastOverlayLine(userText);
        const ok =
          field(overlayLine, 'status') === 'cleared' &&
          field(overlayLine, 'delivery') === 'delivered' &&
          /does not confirm/i.test(overlayLine);
        entry.tool = 'finish';
        entry.detail = {
          overlayLine,
          status: field(overlayLine, 'status'),
          delivery: field(overlayLine, 'delivery'),
          noteNoAck: /does not confirm/i.test(overlayLine),
        };
        scriptLog.push(entry);
        return {
          tool: 'finish',
          arguments: { finalAnswer: ok ? EXPECTED_FINAL : 'UNEXPECTED_CLEAR_RESULT' },
        };
      }
      entry.tool = 'unexpected_extra';
      scriptLog.push(entry);
      return { tool: 'finish', arguments: { finalAnswer: 'UNEXPECTED_EXTRA_PROVIDER_CALL' } };
    },
  });
  summary.stubUrl = stub.url;
  log(`stub LLM backend listening at ${stub.url}/v1 (fixed script, dummy key only)`);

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
    '--task', 'Inspect a zero-frame historical window and verify model overlay revisions, idempotency and clear.',
    '--instructions', 'Use request_images window, show_overlay with revisions/idempotency, then clear and finish with the exact completion token.',
    '--max-elements', '100',
    '--max-steps', '10',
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
      if (line.trim()) log(`host: ${line.slice(0, 260)}`);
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
    spawnSync('taskkill', ['/PID', String(host.pid), '/T', '/F'], { windowsHide: true, timeout: 8000 });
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

  const hostResult = fs.existsSync(hostResultFile)
    ? JSON.parse(fs.readFileSync(hostResultFile, 'utf8'))
    : null;
  summary.hostResult = hostResult;
  summary.finalAnswer = (hostResult && hostResult.finalAnswer) || '';
  summary.checks.hostExitZero = Boolean(hostExit && hostExit.code === 0);
  summary.checks.hostResultOk = Boolean(hostResult && hostResult.ok === true);
  summary.checks.stateDone = Boolean(hostResult && hostResult.state === 'done');
  summary.checks.finalAnswerExpected = summary.finalAnswer.includes(EXPECTED_FINAL);
  summary.checks.consentDriverZero = consent.code === 0;
  summary.checks.stubRequestCountSeven = summary.stub.requestCount === 7;
  summary.checks.stubExposesRequiredTools =
    (summary.stub.requests[0]?.toolNames || []).includes('request_images') &&
    (summary.stub.requests[0]?.toolNames || []).includes('show_overlay') &&
    (summary.stub.requests[0]?.toolNames || []).includes('finish');

  summary.checks.zeroFrameMetadataReachedModel =
    scriptLog[1]?.detail?.imageLine?.includes('images: [] window requestedWindowMs=100 endMs=99 availableWindowMs=100 degraded=true') &&
    scriptLog[1]?.detail?.zeroFrames === true &&
    scriptLog[1]?.detail?.degradedReasons?.split(',').includes('no_frames_in_window') &&
    scriptLog[1]?.detail?.degraded === 'true' &&
    scriptLog[1]?.detail?.imagePartCount === scriptLog[0]?.detail?.imagePartCount;
  summary.checks.overlayInitialDelivered =
    scriptLog[2]?.detail?.overlayId === 'model-msg-1' &&
    scriptLog[2]?.detail?.status === 'delivered' &&
    scriptLog[2]?.detail?.revision === '1' &&
    !/duplicate=true/.test(scriptLog[2]?.detail?.overlayLine || '');
  summary.checks.overlayDuplicateContext =
    scriptLog[3]?.detail?.overlayId === 'model-msg-1' &&
    scriptLog[3]?.detail?.status === 'delivered' &&
    scriptLog[3]?.detail?.revision === '1' &&
    scriptLog[3]?.detail?.duplicate === 'true';
  summary.checks.overlayUpdateRevisionTwo =
    scriptLog[4]?.detail?.overlayId === 'model-msg-1' &&
    scriptLog[4]?.detail?.status === 'delivered' &&
    scriptLog[4]?.detail?.revision === '2' &&
    !/duplicate=true/.test(scriptLog[4]?.detail?.overlayLine || '');
  summary.checks.overlayStaleConflictContext =
    scriptLog[5]?.detail?.status === 'rejected' &&
    scriptLog[5]?.detail?.errorCode === 'overlay/revision_conflict' &&
    scriptLog[5]?.detail?.currentRevision === '2';
  summary.checks.overlayClearContext =
    scriptLog[6]?.detail?.status === 'cleared' &&
    scriptLog[6]?.detail?.delivery === 'delivered' &&
    scriptLog[6]?.detail?.noteNoAck === true;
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
  summary.cleanup = {
    runtimeExited: Boolean(cleanup.runtimeExited),
    fixtureExited: Boolean(cleanup.fixtureExited),
    electronExited: Boolean(cleanup.electronExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
    remainingHelperPids: cleanup.remainingHelperPids || [],
    remainingNewProcesses: cleanup.remainingNewProcesses || [],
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
fs.writeFileSync(path.join(outDir, 'stub-overlay-history-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
