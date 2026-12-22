// H-10 overlay reply-routing E2E. Two modes:
//
// Real-model mode (default): DeepSeek V4.1 Flash via OpenCode Go drives the
// runtime/Electron/WPF fixture, shows a message overlay, asks the user to
// reply, and waits. The test clicks the visible explicit reply panel (CDP)
// with text ACK_RECEIVED; the runtime forwards notifications/user_reply to the
// controller host, which routes it by turn policy:
//   --turn-policy interrupt (default): the reply supersedes the active turn and
//     the new user-input turn finishes with ACK_RECEIVED.
//   --turn-policy queue: the reply waits for the active turn to reach a safe
//     boundary, then a second turn finishes with ACK_RECEIVED.
//
// Deterministic fake-provider mode (--fake-provider): no credential and no real
// model. A local fake OpenAI-compatible SSE server (lib/fake-openai-provider.mjs)
// is started by the test and passed to the host via --api-endpoint; the host
// runs with a clearly fake OCU_MODEL_API_KEY. The fake server answers request 1
// with a show_overlay tool call, holds request 2 until the host accepted the
// reply QUEUE_ME, then finishes TURN_ONE_DONE, and answers the reply turn with
// QUEUED_REPLY_HANDLED. Queue mode must end with turnsStarted=2,
// turnsCompleted=2, turnsSuperseded=0 and no turn_superseded event; interrupt
// mode must end with a turn_superseded event and turnsSuperseded=1.
//
// API key is read from OCU_MODEL_API_KEY or ~/.local/share/opencode/auth.json
// (opencode-go.key), passed via child env only, and never printed or written.
//
// Usage: node scripts/tests/skydive/real-model-overlay-reply.mjs [--out <dir>]
//   [--cdp-port 9333] [--model subq-savant-1.4-free] [--provider opencode-go]
//   [--turn-policy interrupt|queue] [--fake-provider] [--auth-file <path>]
//   [--host-exe <path>] [--max-steps 8] [--go-exe go]

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');
const GO_WORKDIR = path.join(REPO, 'apps', 'OpenComputerUseWindows');

function parseArgs(argv) {
  const out = {
    out: '',
    cdpPort: 9333,
    model: 'subq-savant-1.4-free',
    provider: 'opencode-go',
    apiEndpoint: 'https://opencode.ai/inference/go/openai/v1',
    turnPolicy: 'interrupt',
    fakeProvider: false,
    authFile: '',
    hostExe: '',
    maxSteps: 8,
    hostTimeoutMs: 150000,
    goExe: 'go',
    explicit: new Set(),
  };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    if (key === '--fake-provider') {
      out.fakeProvider = true;
      continue;
    }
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
    else if (key === '--turn-policy') out.turnPolicy = value;
    else if (key === '--auth-file') out.authFile = value;
    else if (key === '--host-exe') out.hostExe = value;
    else if (key === '--max-steps') out.maxSteps = Number(value);
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else if (key === '--go-exe') out.goExe = value;
    else throw new Error(`unknown argument: ${key}`);
    out.explicit.add(key.slice(2));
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

const { RealtimeHarness, splitUnrelatedNpmMcpProcesses } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'harness.mjs')).href
);
const { sleep, CdpClient, getTargets, findTarget } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);
const { createFakeOpenAIProvider } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'fake-openai-provider.mjs')).href
);

if (args.turnPolicy !== 'interrupt' && args.turnPolicy !== 'queue') {
  throw new Error(`--turn-policy must be interrupt or queue, got ${args.turnPolicy}`);
}
if (args.fakeProvider) {
  if (!args.explicit.has('model')) args.model = 'fake-test-model';
  if (!args.explicit.has('provider')) args.provider = 'fake-openai-compatible';
}
const hostExe = args.hostExe
  ? path.resolve(args.hostExe)
  : path.join(outDir, 'skydive-agent-host.exe');
if (!args.hostExe) {
  log('building skydive-agent-host.exe...');
  const build = spawnSync(
    args.goExe,
    ['build', '-trimpath', '-ldflags', '-s -w', '-o', hostExe, './cmd/skydive-agent-host'],
    { cwd: GO_WORKDIR, encoding: 'utf8', timeout: 180000, windowsHide: true },
  );
  fs.writeFileSync(
    path.join(outDir, 'host-build.log'),
    `status=${build.status}\n${build.stdout || ''}\n${build.stderr || ''}\n`,
  );
  if (build.status !== 0 || !fs.existsSync(hostExe)) {
    throw new Error(`host build failed (status=${build.status}): ${(build.stderr || '').slice(0, 500)}`);
  }
  log('host executable built');
} else if (!fs.existsSync(hostExe)) {
  throw new Error(`host executable not found: ${hostExe}`);
}

const FAKE_REPLY_TEXT = 'QUEUE_ME';
const fakeProvider = args.fakeProvider
  ? await createFakeOpenAIProvider({
      recordFile: path.join(outDir, 'fake-provider-requests.json'),
      replyText: FAKE_REPLY_TEXT,
    })
  : null;
if (fakeProvider) {
  args.apiEndpoint = `${fakeProvider.url}/v1`;
  log(`fake OpenAI-compatible provider listening at ${fakeProvider.url} (no credential)`);
}
const credential = args.fakeProvider
  ? { key: 'fake-test-key', source: 'fake-provider dummy key' }
  : loadApiKey(args.authFile);
const expectedFinalToken = args.fakeProvider ? 'QUEUED_REPLY_HANDLED' : 'ACK_RECEIVED';
const hostResultFile = path.join(outDir, 'host-result.json');
const consentStateFile = path.join(outDir, 'consent.json');
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const fixtureTitle = 'OCU Real Reply Fixture';
const task = args.fakeProvider
  ? 'Show the user a message overlay asking them to reply, then wait for the user reply before finishing. ' +
    'If the user input is QUEUE_ME, finish with the exact token QUEUED_REPLY_HANDLED.'
  : 'Show the user a message overlay asking them to reply, then wait for the user reply before finishing. ' +
    'If the user input is ACK_RECEIVED, finish with the exact token ACK_RECEIVED.';
const instructions = args.fakeProvider
  ? 'Step 1: call show_overlay once with message.text "Reply QUEUE_ME to continue", severity "info", ttlMs 60000. ' +
    'Step 2: after overlay_result confirms it rendered, wait for the user reply. If the user input is exactly ' +
    'QUEUE_ME, immediately call finish with finalAnswer "QUEUED_REPLY_HANDLED"; do not call any other tool.'
  : 'If the latest user input is exactly ACK_RECEIVED: immediately call finish with finalAnswer "ACK_RECEIVED"; ' +
    'do not call show_overlay or any other tool. Otherwise: Step 1 call show_overlay once with message.text ' +
    '"Reply ACK_RECEIVED to continue", severity "info", ttlMs 60000. Step 2 after overlay_result confirms ' +
    'it rendered, call perform_action once with type "wait" and params {"durationMs":12000}. Step 3 after ' +
    'that wait action result arrives, immediately call finish with finalAnswer "WAITING_FOR_REPLY"; do not ' +
    'call wait again or any other tool. A human will submit the reply via the overlay reply panel while you wait.';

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
  turnPolicy: args.turnPolicy,
  fakeProviderMode: args.fakeProvider,
  expectedFinalToken,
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
    '--turn-policy', args.turnPolicy,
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
        if (fakeProvider && line.startsWith('EVENT user_reply kind=text')) {
          summary.hostUserReplyEventAt = new Date().toISOString();
          fakeProvider.release('host_user_reply_event');
        }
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
              const replyText = args.fakeProvider ? FAKE_REPLY_TEXT : 'ACK_RECEIVED';
              await client.evaluate(
                `document.querySelector('#llm-reply-input').value = ${JSON.stringify(replyText)}; document.querySelector('#llm-reply-send').click(); 'clicked'`,
              );
              await sleep(350);
              replyState = JSON.parse(
                await client.evaluate(
                  "JSON.stringify({surface:document.documentElement.dataset.surface,status:document.querySelector('#llm-reply-status').textContent})",
                ),
              );
              replyClicked = true;
              summary.replyClickedAt = new Date().toISOString();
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
  if (args.fakeProvider) {
    // Let the held request record its final state (aborted in interrupt mode).
    await sleep(700);
    summary.fakeProvider = fakeProvider.summary();
  }
  const hostResult = fs.existsSync(hostResultFile)
    ? JSON.parse(fs.readFileSync(hostResultFile, 'utf8'))
    : null;
  summary.hostResult = hostResult;
  summary.finalAnswer = (hostResult && hostResult.finalAnswer) || '';
  const usage = (hostResult && hostResult.usage) || {};
  const providerSteps = Number(usage.providerSteps || 0);
  const turnsCompleted = Number(usage.turnsCompleted || 0);
  const turnsSuperseded = Number(usage.turnsSuperseded || 0);
  summary.usage = {
    turnsStarted: Number(usage.turnsStarted || 0),
    turnsCompleted,
    turnsSuperseded,
    providerSteps,
  };
  summary.providerSteps = providerSteps;

  const eventSuperseded = summary.eventLog.some((entry) =>
    entry.line.includes('EVENT turn_superseded'),
  );
  // Direct evidence: the host emits allowlisted backend notice lines
  // (`EVENT notice=new_input_queued` when a reply is queued and
  // `EVENT notice=queued_input_started` when the queued turn starts). Older
  // host builds did not emit these; timing inference remains the fallback.
  const queuedNoticeObserved = summary.eventLog.some((entry) =>
    entry.line.includes('EVENT notice=new_input_queued'),
  );
  const queuedInputStartedObserved = summary.eventLog.some((entry) =>
    entry.line.includes('EVENT notice=queued_input_started'),
  );
  // Order by event-log position: the host does not always print state=done,
  // but a user_reply that precedes the first turn_completed proves the reply
  // arrived while the first turn was still active.
  const firstTurnCompletedIndex = summary.eventLog.findIndex((entry) =>
    entry.line.includes('EVENT turn_completed'),
  );
  const userReplyIndex = summary.eventLog.findIndex((entry) =>
    entry.line.includes('EVENT user_reply'),
  );
  const replyBeforeFirstTurnDone =
    userReplyIndex >= 0 && (firstTurnCompletedIndex < 0 || userReplyIndex < firstTurnCompletedIndex);
  summary.queuedNoticeObserved = queuedNoticeObserved;
  summary.queuedInputStartedObserved = queuedInputStartedObserved;
  summary.queueDirectEvidence = queuedNoticeObserved && queuedInputStartedObserved;
  summary.replyBeforeFirstTurnDone = replyBeforeFirstTurnDone;

  summary.checks.replyPanelClicked = replyClicked;
  summary.checks.hostExitZero = Boolean(hostExit && hostExit.code === 0);
  summary.checks.hostResultOk = Boolean(hostResult && hostResult.ok === true);
  summary.checks.stateDone = Boolean(hostResult && hostResult.state === 'done');
  summary.checks.finalAnswerExpectedToken = summary.finalAnswer.includes(expectedFinalToken);
  summary.checks.eventUserReply = summary.eventLog.some((entry) =>
    entry.line.includes('EVENT user_reply kind=text'),
  );
  if (args.turnPolicy === 'queue') {
    // Queue policy: the reply must not preempt the active turn, and it must
    // have been processed as a second completed turn.
    summary.checks.noTurnSupersededEvent = !eventSuperseded;
    summary.checks.turnsSupersededZero = turnsSuperseded === 0;
    summary.checks.turnsCompletedAtLeast2 = turnsCompleted >= 2;
    if (queuedNoticeObserved || queuedInputStartedObserved) {
      summary.checks.queuedNoticeObserved = queuedNoticeObserved;
      summary.checks.queuedInputStartedObserved = queuedInputStartedObserved;
    }
    summary.checks.replyProcessed =
      (queuedNoticeObserved && queuedInputStartedObserved && turnsCompleted >= 2) ||
      (turnsCompleted >= 2 && summary.checks.finalAnswerExpectedToken);
    summary.queueCase = !summary.checks.replyProcessed
      ? 'reply_not_processed'
      : queuedNoticeObserved && queuedInputStartedObserved
        ? 'queued_direct_evidence'
        : queuedNoticeObserved || queuedInputStartedObserved
          ? 'queued_partial_notice_evidence'
          : replyBeforeFirstTurnDone
            ? 'queued_inferred_from_timing'
            : 'reply_after_turn_end';
  } else {
    summary.checks.eventSuperseded = eventSuperseded;
    summary.checks.turnsSuperseded = turnsSuperseded >= 1;
  }
  if (args.fakeProvider) {
    const fake = summary.fakeProvider || {};
    const fakeRequests = fake.requests || [];
    const requestAt = (index) => fakeRequests[index - 1] || null;
    summary.checks.fakeProviderRequestCountThree = fake.requestCount === 3;
    summary.checks.fakeProviderOverlayRequest =
      Boolean(requestAt(1)) && requestAt(1).responded === 'overlay';
    summary.checks.fakeProviderHeldRequest =
      Boolean(requestAt(2)) && requestAt(2).held === true;
    summary.checks.fakeProviderHoldReleased = fake.holdReleased === 'host_user_reply_event';
    summary.checks.fakeProviderReplyRequest = Number(fake.replyRequestIndex || 0) > 0;
    summary.checks.fakeProviderNoUnexpectedRequests = fake.unexpectedRequests === 0;
    summary.checks.fakeProviderNoServerErrors = (fake.serverErrors || []).length === 0;
    if (args.turnPolicy === 'queue') {
      summary.checks.fakeProviderRequest3IsReply =
        Boolean(requestAt(3)) && requestAt(3).userTask === FAKE_REPLY_TEXT;
      summary.checks.fakeProviderHeldRequestNotAborted =
        Boolean(requestAt(2)) && requestAt(2).abortedBeforeResponse === false;
      summary.checks.turnsStartedExactlyTwo = summary.usage.turnsStarted === 2;
      summary.checks.turnsCompletedExactlyTwo = turnsCompleted === 2;
      summary.checks.finalAnswerQueuedReplyHandled =
        summary.finalAnswer.includes('QUEUED_REPLY_HANDLED');
    } else {
      summary.checks.turnsSupersededExactlyOne = turnsSuperseded === 1;
      summary.checks.interruptedRequestCancelled =
        Boolean(requestAt(2)) && requestAt(2).abortedBeforeResponse === true;
      summary.checks.fakeProviderReplyRequestAfterHeld =
        Number(fake.replyRequestIndex || 0) > Number(fake.heldRequestIndex || 0) &&
        Number(fake.heldRequestIndex || 0) > 0;
    }
  }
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
  if (fakeProvider) {
    try {
      await fakeProvider.close();
      summary.fakeProviderClosed = true;
    } catch (error) {
      summary.fakeProviderClosed = false;
      summary.fakeProviderCloseError = String((error && error.message) || error).slice(0, 300);
    }
  }
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  const { owned: ownedRemaining, unrelated: unrelatedMcp } = splitUnrelatedNpmMcpProcesses(
    cleanup.remainingNewProcesses,
  );
  summary.cleanup = {
    runtimeExited: Boolean(cleanup.runtimeExited),
    fixtureExited: Boolean(cleanup.fixtureExited),
    electronExited: Boolean(cleanup.electronExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
    remainingHelperPids: cleanup.remainingHelperPids || [],
    remainingNewProcesses: ownedRemaining,
    unrelatedNpmMcpLeftUntouched: unrelatedMcp.map((item) => item.pid),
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
  (summary.cleanup.remainingNewProcesses || []).length === 0 &&
  (!args.fakeProvider || summary.fakeProviderClosed === true);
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
