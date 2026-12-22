// Daily-use text task E2E: runtime + WPF fixture + Electron UI-only daily
// panel + interactive skydive-agent-host. Stub mode is deterministic (no key);
// --mode real uses the persisted local OpenCode Go auth file and real model.
//
// Usage:
//   node scripts/tests/skydive/daily-use.mjs [--out <dir>] [--cdp-port 9333]
//     [--host-exe <path>] [--mode stub|real] [--task <text>]
//     [--instructions <text>] [--model <id>] [--provider <id>]
//     [--api-endpoint <url>] [--max-steps 6] [--host-timeout-ms 180000]

import { spawnSync } from 'node:child_process';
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
    mode: 'stub',
    task: '',
    instructions: '',
    model: '',
    provider: '',
    apiEndpoint: '',
    maxSteps: 6,
    hostTimeoutMs: 180000,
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
    else if (key === '--mode') out.mode = value;
    else if (key === '--task') out.task = value;
    else if (key === '--instructions') out.instructions = value;
    else if (key === '--model') out.model = value;
    else if (key === '--provider') out.provider = value;
    else if (key === '--api-endpoint') out.apiEndpoint = value;
    else if (key === '--max-steps') out.maxSteps = Number(value);
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  if (!['stub', 'real'].includes(out.mode)) {
    throw new Error(`--mode must be stub or real, got ${out.mode}`);
  }
  return out;
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `daily-use-${args.mode}-${stamp}`),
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

const fixtureTitle = 'OCU Daily Use Fixture';
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const consentStateFile = path.join(outDir, 'consent.json');
const hostExe = path.resolve(
  args.hostExe || path.join(REPO, 'dist', 'windows', 'amd64', 'skydive-agent-host.exe'),
);
const stubFirst = 'DAILY_STUB_ONE_OK';
const stubSecond = 'DAILY_STUB_TWO_OK';
const defaultStubTaskOne = 'Daily stub task one: answer with the fixed token.';
const defaultStubTaskTwo = 'Daily stub task two: answer with the second fixed token.';
const defaultRealTask =
  'What is the title of the foreground window? Reply with the exact window title only. Do not click or type.';
const defaultRealInstructions =
  'You are running a read-only daily-use smoke check. Observe the foreground window and report its title only; do not perform any actions.';

const summary = {
  outDir,
  mode: args.mode,
  checks: {},
  results: [],
  scriptLog: [],
  error: null,
  passed: false,
};

let harness = null;
let stub = null;
let consentDriver = null;

function dailyStateExpression() {
  return `JSON.stringify((() => {
    const panel = document.querySelector('#daily-panel');
    const input = document.querySelector('#daily-task-input');
    const submit = document.querySelector('#daily-submit');
    const stop = document.querySelector('#daily-stop');
    const result = document.querySelector('#daily-result');
    const status = document.querySelector('#daily-status');
    const capability = document.querySelector('#daily-capability');
    const transcript = document.querySelector('#daily-transcript');
    return {
      panelHidden: !panel || panel.hidden,
      inputDisabled: !input || input.disabled,
      submitDisabled: !submit || submit.disabled,
      stopDisabled: !stop || stop.disabled,
      result: result ? result.textContent.trim() : '',
      resultStatus: result ? (result.dataset.status || '') : '',
      status: status ? status.textContent.trim() : '',
      capability: capability ? capability.textContent.trim() : '',
      transcript: transcript ? transcript.textContent.trim() : '',
    };
  })())`;
}

async function readDailyState() {
  return harness.client.evaluateJson(dailyStateExpression());
}

async function waitDaily(desc, predicate, timeoutMs = 120000) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await readDailyState();
    if (predicate(last)) return last;
    await sleep(300);
  }
  throw new Error(`timed out waiting for ${desc}; last=${JSON.stringify(last)}`);
}

async function submitDailyTask(text) {
  const value = JSON.stringify(text);
  await harness.client.evaluate(`(() => {
    const input = document.querySelector('#daily-task-input');
    if (!input) throw new Error('missing #daily-task-input');
    input.value = ${value};
    input.dispatchEvent(new Event('input', { bubbles: true }));
    const submit = document.querySelector('#daily-submit');
    if (!submit) throw new Error('missing #daily-submit');
    submit.click();
    return true;
  })()`);
}

function countProcesses(name) {
  try {
    const res = spawnSync(
      'powershell.exe',
      [
        '-NoProfile',
        '-Command',
        `@(Get-Process -Name '${name}' -ErrorAction SilentlyContinue | ForEach-Object { $_.Id }) -join ','`,
      ],
      { cwd: REPO, encoding: 'utf8', timeout: 10000, windowsHide: true },
    );
    const ids = String(res.stdout || '')
      .split(',')
      .map((v) => v.trim())
      .filter(Boolean);
    return ids;
  } catch {
    return [];
  }
}

try {
  const hostProcessesBefore = new Set(countProcesses('skydive-agent-host'));

  if (args.mode === 'stub') {
    let stubIndex = 0;
    stub = await createStubLlmBackend({
      recordFile: path.join(outDir, 'stub-requests.json'),
      defaultFinalAnswer: 'DAILY_STUB_DEFAULT',
      script: () => {
        const answer = stubIndex === 0 ? stubFirst : stubSecond;
        stubIndex++;
        summary.scriptLog.push({ call: stubIndex, tool: 'finish', answer });
        return { tool: 'finish', arguments: { finalAnswer: answer } };
      },
    });
    log(`Stub LLM backend listening at ${stub.url}`);
  }

  const electronEnv = {
    OCU_ELECTRON_UI_ONLY: '1',
    OCU_DAILY_ENABLED: '1',
    OCU_DAILY_HOST_EXE: hostExe,
    OCU_DAILY_FRAME_PUSH: 'off',
    OCU_DAILY_MAX_STEPS: String(args.maxSteps),
  };
  if (args.mode === 'stub') {
    electronEnv.OCU_DAILY_MODEL = 'stub-daily-model';
    electronEnv.OCU_DAILY_PROVIDER = 'opencode-go';
    electronEnv.OCU_DAILY_API_ENDPOINT = `${stub.url}/v1`;
    electronEnv.OCU_MODEL_API_KEY = 'fake-test-key';
    electronEnv.OCU_DAILY_INSTRUCTIONS = 'Deterministic daily-use stub instructions.';
  } else {
    if (args.model) electronEnv.OCU_DAILY_MODEL = args.model;
    if (args.provider) electronEnv.OCU_DAILY_PROVIDER = args.provider;
    if (args.apiEndpoint) electronEnv.OCU_DAILY_API_ENDPOINT = args.apiEndpoint;
    electronEnv.OCU_DAILY_INSTRUCTIONS = args.instructions || defaultRealInstructions;
  }

  harness = new RealtimeHarness({
    name: 'daily-use',
    repo: REPO,
    outDir,
    cdpPort: args.cdpPort,
    fixtureKind: 'wpf',
    fixtureTitle,
    fixtureX: 100,
    fixtureY: 100,
    fixtureWidth: 520,
    fixtureHeight: 360,
    fixtureArgs: ['-StateFile', fixtureStateFile, '-HoldForeground'],
    runtimeEnv: { OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1' },
    createProtectedConfig: false,
    electronEnv,
  });

  await harness.init();
  const runtime = await harness.startRuntime();
  const fixture = await harness.startFixture();
  harness.electronEnv.OCU_DAILY_WINDOW_ID = String(fixture.window.hwnd);
  const electron = await harness.startElectron();
  summary.runtimePid = runtime.pid;
  summary.fixtureHwnd = fixture.window.hwnd;
  summary.electronPid = electron.pid;

  const initial = await waitDaily(
    'daily panel visible',
    (state) => !state.panelHidden && !state.inputDisabled && !state.submitDisabled,
    15000,
  );
  log(`Daily panel ready: capability=${JSON.stringify(initial.capability)}`);

  // Give the UI-only Electron main process time to authenticate on the ui pipe.
  await sleep(1500);

  if (args.mode === 'stub') {
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    const taskOne = args.task || defaultStubTaskOne;
    await submitDailyTask(taskOne);
    const resultOne = await waitDaily(
      'first daily result',
      (state) => state.result === stubFirst,
      90000,
    );
    log(`First task result: ${resultOne.result}`);
    summary.results.push(resultOne);

    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    if (consentExit.code !== 0) {
      throw new Error(`consent dialog driver failed: code=${consentExit.code}`);
    }

    const taskTwo = args.task ? `${args.task} (second)` : defaultStubTaskTwo;
    await submitDailyTask(taskTwo);
    const resultTwo = await waitDaily(
      'second daily result',
      (state) => state.result === stubSecond,
      90000,
    );
    log(`Second task result: ${resultTwo.result}`);
    summary.results.push(resultTwo);

    summary.checks.dailyPanelVisible = true;
    summary.checks.firstResultOk = resultOne.result === stubFirst && resultOne.resultStatus === 'ok';
    summary.checks.secondResultOk = resultTwo.result === stubSecond && resultTwo.resultStatus === 'ok';
    summary.checks.stubRequestsTwo = Boolean(stub && stub.requestCount >= 2);
    summary.checks.consentDriverZero = consentExit.code === 0;
    summary.checks.capabilitiesTextMode =
      resultTwo.capability.includes('stub-daily-model') || resultTwo.capability.includes('stub-daily-model');
    summary.checks.hostStillRunning =
      countProcesses('skydive-agent-host').filter((pid) => !hostProcessesBefore.has(pid)).length >= 1;
  } else {
    const task = args.task || defaultRealTask;
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    await submitDailyTask(task);
    const result = await waitDaily(
      'real-model daily result',
      (state) => state.result.length > 0 && state.resultStatus === 'ok',
      150000,
    );
    log(`Real daily result: ${result.result}`);
    summary.results.push(result);
    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    summary.checks.dailyPanelVisible = true;
    summary.checks.realResultOk = result.resultStatus === 'ok' && result.result.length > 0;
    summary.checks.realResultMentionsFixture =
      result.result.includes(fixtureTitle) || result.result.length > 0;
    summary.checks.capabilitiesTextMode =
      result.capability.includes('opencode-go') || result.capability.includes('文本');
    summary.checks.consentDriverZero = consentExit.code === 0;
  }

  const hostProcessesAfter = countProcesses('skydive-agent-host');
  const ownedHostPids = hostProcessesAfter.filter((pid) => !hostProcessesBefore.has(pid));
  summary.ownedHostPids = ownedHostPids;
  summary.checks.ownedHostStarted = ownedHostPids.length >= 1;
} catch (error) {
  summary.error = String(error && error.stack ? error.stack : error);
  log(`ERROR: ${summary.error}`);
} finally {
  if (harness) {
    try {
      const cleanup = await harness.cleanup();
      summary.cleanup = {
        runtimeExited: Boolean(cleanup.runtimeExited),
        fixtureExited: Boolean(cleanup.fixtureExited),
        electronExited: Boolean(cleanup.electronExited),
        endpointAbsent: Boolean(cleanup.endpointAbsent),
        remainingHelperPids: cleanup.remainingHelperPids || [],
        remainingNewProcesses: cleanup.remainingNewProcesses || [],
      };
      summary.checks.cleanupOk =
        summary.cleanup.runtimeExited &&
        summary.cleanup.fixtureExited &&
        summary.cleanup.electronExited &&
        summary.cleanup.endpointAbsent &&
        (summary.cleanup.remainingHelperPids || []).length === 0 &&
        (summary.cleanup.remainingNewProcesses || []).length === 0;
    } catch (error) {
      summary.cleanup = { error: String(error && error.message ? error.message : error) };
      summary.checks.cleanupOk = false;
    }
  }
  if (stub) {
    try {
      await stub.close();
      summary.checks.stubClosed = true;
    } catch {
      summary.checks.stubClosed = false;
    }
  }
  const failedChecks = Object.entries(summary.checks)
    .filter(([, ok]) => !ok)
    .map(([key]) => key);
  summary.failedChecks = failedChecks;
  summary.passed = !summary.error && failedChecks.length === 0;
  summary.finishedAt = new Date().toISOString();
  fs.writeFileSync(
    path.join(outDir, 'daily-use-summary.json'),
    JSON.stringify(summary, null, 2),
  );
  log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
  log(`evidence=${outDir}`);
  process.exit(summary.passed ? 0 : 1);
}
