// Real-model H-10 overlay reply-routing E2E: DeepSeek V4.1 Flash via
// OpenCode Go drives the runtime/Electron/WPF fixture, shows a message overlay,
// asks the user to reply, and waits. The test clicks the visible explicit reply
// panel (CDP) with text ACK_RECEIVED; the runtime forwards
// notifications/user_reply, the controller host interrupts the active turn,
// and the new user-input turn finishes with ACK_RECEIVED.
//
// API key is read from OCU_MODEL_API_KEY or ~/.local/share/opencode/auth.json
// (opencode-go.key), passed via child env only, and never printed or written.
//
// Usage: node scripts/tests/skydive/real-model-overlay-reply.mjs [--out <dir>]
//   [--cdp-port 9333] [--model deepseek-v4.1-flash] [--provider opencode-go]
//   [--auth-file <path>] [--host-exe <path>] [--max-steps 8]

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
    model: 'deepseek-v4.1-flash',
    provider: 'opencode-go',
    apiEndpoint: 'https://opencode.ai/inference/go/openai/v1',
    authFile: '',
    hostExe: '',
    maxSteps: 8,
    hostTimeoutMs: 150000,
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
    else if (key === '--model') out.model = value;
    else if (key === '--provider') out.provider = value;
    else if (key === '--api-endpoint') out.apiEndpoint = value;
    else if (key === '--auth-file') out.authFile = value;
    else if (key === '--host-exe') out.hostExe = value;
    else if (key === '--max-steps') out.maxSteps = Number(value);
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  return out;
}

function loadApiKey(authFile) {
  if (typeof process.env.OCU_MODEL_API_KEY === 'string' && process.env.OCU_MODEL_API_KEY.trim() !== '') {
    return { key: process.env.OCU_MODEL_API_KEY.trim(), source: 'env' };
  }
  const resolved = authFile || path.join(os.homedir(), '.local', 'share', 'opencode', 'auth.json');
  let auth;
  try {
    auth = JSON.parse(fs.readFileSync(resolved, 'utf8'));
  } catch {
    throw new Error('unable to read model credential source; set OCU_MODEL_API_KEY');
  }
  const key = auth && auth['opencode-go'] && auth['opencode-go'].key;
  if (typeof key !== 'string' || key.trim() === '') {
    throw new Error('opencode-go API key not found; set OCU_MODEL_API_KEY');
  }
  return { key: key.trim(), source: 'opencode-go auth entry' };
}

function killOwnedProcess(child) {
  try {
    if (child && child.exitCode === null) {
      spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], {
        windowsHide: true,
        timeout: 8000,
      });
    }
  } catch {
    // Cleanup is verified below.
  }
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `real-overlay-reply-${stamp}`),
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
const { sleep, CdpClient, getTargets, findTarget } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);

const hostExe = args.hostExe
  ? path.resolve(args.hostExe)
  : path.join(REPO, 'dist', 'windows', 'amd64', 'skydive-agent-host.exe');
if (!fs.existsSync(hostExe)) {
  throw new Error(`host executable not found: ${hostExe}`);
}
const credential = loadApiKey(args.authFile);
const hostResultFile = path.join(outDir, 'host-result.json');
const consentStateFile = path.join(outDir, 'consent.json');
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const fixtureTitle = 'OCU Real Reply Fixture';
const task =
  'Show the user a message overlay asking them to reply, then wait for the user reply before finishing. ' +
  'If the user input is ACK_RECEIVED, finish with the exact token ACK_RECEIVED.';
const instructions =
  'If the user input is exactly ACK_RECEIVED: immediately call finish with finalAnswer "ACK_RECEIVED"; ' +
  'do not call show_overlay or any other tool. Otherwise: Step 1 call show_overlay once with message.text ' +
  '"Reply ACK_RECEIVED to continue", severity "info", ttlMs 60000. Step 2 after overlay_result confirms ' +
  'it rendered, call perform_action with type "wait" and params {"durationMs":12000}. Do not call finish ' +
  'until the wait action result arrives. A human will submit the reply via the overlay reply panel while you wait.';

const harness = new RealtimeHarness({
  name: 'real-overlay-reply',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle,
  fixtureArgs: ['-StateFile', fixtureStateFile],
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});
const summary = {
  startedAt: new Date().toISOString(),
  outDir,
  model: args.model,
  provider: args.provider,
  checks: {},
  eventLog: [],
  finalAnswer: '',
  error: null,
  passed: false,
};
let host = null;
let hostExit = null;
let consentDriver = null;

try {
  await harness.init();
  const runtime = await harness.startRuntime();
  const fixture = await harness.startFixture();
  const electron = await harness.startElectron();
  summary.runtimePid = runtime.pid;
  summary.fixtureHwnd = fixture.window.hwnd;
  summary.electronPid = electron.pid;
  log(`credential source=${credential.source} (value hidden)`);
  await sleep(1800);

  consentDriver = harness.spawnDialogDriver({
    stateFile: consentStateFile,
    keys: '+{TAB}{ENTER}',
    holdMs: 400,
    timeoutMs: 25000,
  });

  const hostOut = fs.createWriteStream(path.join(outDir, 'host.stdout.log'));
  const hostErr = fs.createWriteStream(path.join(outDir, 'host.stderr.log'));
  const hostArgs = [
    '--window-id', String(fixture.window.hwnd),
    '--provider', args.provider,
    '--model', args.model,
    '--api-endpoint', args.apiEndpoint,
    '--credential-env', 'OCU_MODEL_API_KEY',
    '--reasoning-effort', 'none',
    '--task', task,
    '--instructions', instructions,
    '--max-elements', '1000',
    '--max-steps', String(args.maxSteps),
    '--timeout', `${Math.max(30, Math.ceil(args.hostTimeoutMs / 1000))}s`,
    '--result-file', hostResultFile,
  ];
  log('starting controller agent host');
  host = spawn(hostExe, hostArgs, {
    cwd: REPO,
    env: { ...process.env, OCU_MODEL_API_KEY: credential.key },
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  });
  let stdoutBuffer = '';
  const hostDone = new Promise((resolve) => {
    host.on('error', (error) => {
      log(`host spawn error: ${String((error && error.message) || error)}`);
    });
    host.on('exit', (code, signal) => {
      hostExit = { code, signal };
      resolve(hostExit);
    });
  });
  host.stdout.on('data', (chunk) => {
    const text = chunk.toString('utf8');
    hostOut.write(text);
    stdoutBuffer += text;
    let index;
    while ((index = stdoutBuffer.indexOf('\n')) >= 0) {
      const line = stdoutBuffer.slice(0, index).replace(/\r$/, '');
      stdoutBuffer = stdoutBuffer.slice(index + 1);
      if (line.trim() === '') continue;
      log(`host: ${line.slice(0, 240)}`);
      if (line.startsWith('EVENT ')) {
        summary.eventLog.push({ at: new Date().toISOString(), line: line.slice(0, 320) });
      }
    }
  });
  host.stderr.on('data', (chunk) => {
    hostErr.write(chunk);
  });

  let replyClicked = false;
  let replyState = null;
  const replyMonitor = (async () => {
    const deadline = Date.now() + 100000;
    while (Date.now() < deadline && hostExit === null) {
      try {
        const targets = await getTargets(`http://127.0.0.1:${args.cdpPort}`);
        if (findTarget(targets, 'llm-message-reply.html', 'page')) {
          const client = await CdpClient.connect({
            baseUrl: `http://127.0.0.1:${args.cdpPort}`,
            match: 'llm-message-reply.html',
            type: 'page',
          });
          try {
            const ready = await client.evaluate(
              "document.documentElement.dataset.surface === 'llm-message-reply' && document.querySelector('#llm-reply-input') && !document.querySelector('#llm-reply-send').disabled",
            );
            if (ready) {
              await client.evaluate(
                "document.querySelector('#llm-reply-input').value = 'ACK_RECEIVED'; document.querySelector('#llm-reply-send').click(); 'clicked'",
              );
              await sleep(350);
              replyState = JSON.parse(
                await client.evaluate(
                  "JSON.stringify({surface:document.documentElement.dataset.surface,status:document.querySelector('#llm-reply-status').textContent})",
                ),
              );
              replyClicked = true;
              log(`reply clicked via panel: ${JSON.stringify(replyState)}`);
              break;
            }
          } finally {
            client.close();
          }
        }
      } catch (error) {
        replyState = { error: String((error && error.message) || error).slice(0, 120) };
      }
      await sleep(150);
    }
  })();

  const timedOut = await Promise.race([
    hostDone.then(() => false),
    sleep(args.hostTimeoutMs + 20000).then(() => true),
  ]);
  if (timedOut && hostExit === null) {
    log('host timeout; stopping owned host');
    killOwnedProcess(host);
    await Promise.race([hostDone, sleep(5000)]);
  }
  await Promise.race([replyMonitor, sleep(2000)]);
  hostOut.end();
  hostErr.end();

  const consent = await Promise.race([
    consentDriver.done,
    sleep(30000).then(() => ({ code: null, timeout: true })),
  ]);
  summary.consent = { code: consent.code, timeout: Boolean(consent.timeout) };
  summary.hostExit = hostExit;
  summary.replyClicked = replyClicked;
  summary.replyState = replyState;
  const hostResult = fs.existsSync(hostResultFile)
    ? JSON.parse(fs.readFileSync(hostResultFile, 'utf8'))
    : null;
  summary.hostResult = hostResult;
  summary.finalAnswer = (hostResult && hostResult.finalAnswer) || '';
  const providerSteps = hostResult && hostResult.usage ? Number(hostResult.usage.providerSteps || 0) : 0;
  summary.providerSteps = providerSteps;

  summary.checks.replyPanelClicked = replyClicked;
  summary.checks.hostExitZero = Boolean(hostExit && hostExit.code === 0);
  summary.checks.hostResultOk = Boolean(hostResult && hostResult.ok === true);
  summary.checks.stateDone = Boolean(hostResult && hostResult.state === 'done');
  summary.checks.finalAnswerAck = summary.finalAnswer.includes('ACK_RECEIVED');
  summary.checks.eventUserReply = summary.eventLog.some((entry) =>
    entry.line.includes('EVENT user_reply kind=text'),
  );
  summary.checks.eventSuperseded = summary.eventLog.some((entry) =>
    entry.line.includes('EVENT turn_superseded'),
  );
  summary.checks.turnsSuperseded = Boolean(
    hostResult && hostResult.usage && Number(hostResult.usage.turnsSuperseded) >= 1,
  );
  summary.checks.providerStepsRecorded = providerSteps >= 2;
  summary.checks.consentDriverZero = consent.code === 0;
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
  if (host && hostExit === null) killOwnedProcess(host);
} finally {
  if (host && hostExit === null) killOwnedProcess(host);
  try {
    consentDriver && (await Promise.race([consentDriver.done, sleep(1500)]));
  } catch {
    // Cleanup continues below.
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
fs.writeFileSync(path.join(outDir, 'real-overlay-reply-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
