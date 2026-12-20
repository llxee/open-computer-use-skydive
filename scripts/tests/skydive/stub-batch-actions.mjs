// Deterministic batch-actions E2E with a scripted stub LLM backend (no real
// model, no API key): runtime serve -> WPF fixture -> UI-only Electron
// (capture consent dialog) -> skydive-agent-host -> local OpenAI-compatible
// stub backend. The stub returns one fixed `perform_actions` tool call:
//
//   click editTarget -> type_text editTarget -> click recordEditButton
//
// followed by `finish` after it sees the observed batch_result. It verifies
// the whole sequence runs in one provider step, the fixture edit text and
// record click are applied, and the verify button was never clicked.
//
// Usage: node scripts/tests/skydive/stub-batch-actions.mjs [--out <dir>]
//   [--cdp-port 9333] [--go-exe go] [--host-exe <path>] [--max-steps 8]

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
    goExe: 'go',
    hostExe: '',
    maxSteps: 8,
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
    else if (key === '--go-exe') out.goExe = value;
    else if (key === '--host-exe') out.hostExe = value;
    else if (key === '--max-steps') out.maxSteps = Number(value);
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  return out;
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

function parseLatestObservation(userText) {
  const snapshotMatches = [...String(userText || '').matchAll(/snapshotId=([^\s]+)/g)];
  const snapshotId = snapshotMatches.length > 0 ? snapshotMatches[snapshotMatches.length - 1][1] : '';
  const elements = [];
  for (const line of String(userText || '').split('\n')) {
    const trimmed = line.trim();
    if (!trimmed.startsWith('{') || !trimmed.endsWith('}')) continue;
    try {
      const parsed = JSON.parse(trimmed);
      if (parsed && Number.isInteger(parsed.index) && typeof parsed.automationId === 'string') {
        elements.push(parsed);
      }
    } catch {
      // Ignore non-element JSON lines.
    }
  }
  const findLast = (automationId) =>
    [...elements].reverse().find((el) => el.automationId === automationId) || null;
  return {
    snapshotId,
    edit: findLast('editTarget'),
    record: findLast('recordEditButton'),
    elementCount: elements.length,
  };
}

function parseBatchResultLine(userText) {
  const matches = [...String(userText || '').matchAll(/batch_result ([^\n]+)/g)];
  const line = matches.length > 0 ? matches[matches.length - 1][1] : '';
  const field = (name) => {
    const match = new RegExp(`(?:^|\\s)${name}=(\\S+)`).exec(line);
    return match ? match[1] : '';
  };
  return {
    line,
    status: field('status'),
    total: Number(field('total') || 0),
    delivered: Number(field('delivered') || 0),
  };
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `stub-batch-actions-${stamp}`),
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

const BATCH_TEXT = 'OCU batch stub OK';
const EXPECTED_FINAL = 'BATCH_STUB_DONE';
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const editFile = path.join(outDir, 'fixture-edit.txt');
const consentStateFile = path.join(outDir, 'consent.json');
const hostResultFile = path.join(outDir, 'host-result.json');

const harness = new RealtimeHarness({
  name: 'stub-batch-actions',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle: 'OCU Stub Batch Fixture',
  fixtureX: 100,
  fixtureY: 100,
  fixtureWidth: 520,
  fixtureHeight: 360,
  fixtureArgs: ['-StateFile', fixtureStateFile, '-EditOutFile', editFile, '-HoldForeground'],
  runtimeEnv: { OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1' },
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});

const summary = {
  outDir,
  scenario: 'stub-batch-actions',
  checks: {},
  scriptLog: [],
  error: null,
  passed: false,
};

const scriptLog = [];
let stub = null;
try {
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

  stub = await createStubLlmBackend({
    recordFile: path.join(outDir, 'stub-requests.json'),
    script: (request, index) => {
      const entry = { call: index + 1, tool: '', detail: {} };
      if (index === 0) {
        const obs = parseLatestObservation(request.userText);
        entry.detail = {
          snapshotId: obs.snapshotId,
          editIndex: obs.edit ? obs.edit.index : null,
          recordIndex: obs.record ? obs.record.index : null,
          elementCount: obs.elementCount,
        };
        if (!obs.snapshotId || !obs.edit || !obs.record) {
          throw new Error(`stub could not parse fixture observation: ${JSON.stringify(entry.detail)}`);
        }
        entry.tool = 'perform_actions';
        scriptLog.push(entry);
        return {
          tool: 'perform_actions',
          arguments: {
            actions: [
              {
                type: 'click',
                target: { kind: 'element', snapshotId: obs.snapshotId, elementIndex: obs.edit.index },
                params: { method: 'auto', button: 'left', clickCount: 1 },
              },
              {
                type: 'type_text',
                target: { kind: 'element', snapshotId: obs.snapshotId, elementIndex: obs.edit.index },
                params: { method: 'auto', text: BATCH_TEXT },
              },
              {
                type: 'click',
                target: { kind: 'element', snapshotId: obs.snapshotId, elementIndex: obs.record.index },
                params: { method: 'auto', button: 'left', clickCount: 1 },
              },
            ],
          },
        };
      }
      if (index === 1) {
        const result = parseBatchResultLine(request.userText);
        entry.tool = 'finish';
        entry.detail = { batchStatus: result.status, batchTotal: result.total, batchDelivered: result.delivered };
        scriptLog.push(entry);
        const ok = result.status === 'completed' && result.total === 3 && result.delivered === 3;
        return {
          tool: 'finish',
          arguments: { finalAnswer: ok ? EXPECTED_FINAL : `UNEXPECTED_BATCH_${result.status}_${result.delivered}` },
        };
      }
      entry.tool = 'finish_extra';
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
    '--task', `Click the edit box, type "${BATCH_TEXT}", then click Record Edit in one batch.`,
    '--instructions', 'Use perform_actions with the observed editTarget and recordEditButton, then finish with the exact token returned by the batch.',
    '--max-elements', '1000',
    '--max-steps', String(args.maxSteps),
    '--timeout', `${Math.max(30, Math.ceil(args.hostTimeoutMs / 1000))}s`,
    '--result-file', hostResultFile,
  ];
  let host = spawn(hostExe, hostArgs, {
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
    killOwnedProcess(host);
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
  const usage = (hostResult && hostResult.usage) || {};
  summary.usage = {
    turnsStarted: Number(usage.turnsStarted || 0),
    turnsCompleted: Number(usage.turnsCompleted || 0),
    providerSteps: Number(usage.providerSteps || 0),
  };
  await sleep(700);
  const fixtureState = fs.existsSync(fixtureStateFile)
    ? JSON.parse(fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''))
    : null;
  summary.fixtureState = fixtureState;
  summary.editFile = fs.existsSync(editFile) ? fs.readFileSync(editFile, 'utf8') : null;
  summary.verifyClickFileExists = fs.existsSync(harness.clickFile);

  summary.checks.hostExitZero = Boolean(hostExit && hostExit.code === 0);
  summary.checks.hostResultOk = Boolean(hostResult && hostResult.ok === true);
  summary.checks.stateDone = Boolean(hostResult && hostResult.state === 'done');
  summary.checks.finalAnswerExpected = summary.finalAnswer.includes(EXPECTED_FINAL);
  summary.checks.providerStepsTwo = summary.usage.providerSteps === 2;
  summary.checks.turnsCompletedOne = summary.usage.turnsCompleted === 1;
  summary.checks.turnsStartedOne = summary.usage.turnsStarted === 1;
  summary.checks.stubRequestCountTwo = summary.stub.requestCount === 2;
  summary.checks.stubExposesBatchTool = (summary.stub.requests[0]?.toolNames || []).includes('perform_actions');
  summary.checks.stubFirstRequestRequestedBatch =
    summary.stub.requests[0]?.tool === 'perform_actions';
  summary.checks.stubSecondRequestFinished = summary.stub.requests[1]?.tool === 'finish';
  summary.checks.batchResultCompleted =
    scriptLog[1]?.detail?.batchStatus === 'completed' &&
    scriptLog[1]?.detail?.batchTotal === 3 &&
    scriptLog[1]?.detail?.batchDelivered === 3;
  summary.checks.fixtureRecordClicked = Number(fixtureState?.recordClicks || 0) === 1;
  summary.checks.fixtureEditTextMatches = fixtureState?.editText === BATCH_TEXT && summary.editFile === BATCH_TEXT;
  summary.checks.fixtureVerifyNotClicked = Number(fixtureState?.verifyClicks || 0) === 0 && !summary.verifyClickFileExists;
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
fs.writeFileSync(path.join(outDir, 'stub-batch-actions-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
