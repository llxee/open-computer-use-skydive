// Real-model Skydive E2E: DeepSeek V4.1 Flash via OpenCode Go drives the
// existing runtime/Electron/WPF fixture without CDP input or renderer control.
//
// Flow:
//   runtime serve -> WPF fixture -> Electron UI-only host (native consent and
//   protected-target confirm dialogs) -> Go controller agent host (protocol
//   v0.2, real model provider, backend loop, runtime adapters).
// The Electron renderer is never clicked; it only exists as part of the app.
// API key is read from OCU_MODEL_API_KEY or ~/.local/share/opencode/auth.json
// (opencode-go.key), passed to the host child process via environment only,
// and never printed or written to evidence files.

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { RealtimeHarness, addCleanupChecks, splitUnrelatedNpmMcpProcesses } from './lib/harness.mjs';
import { sleep, CdpClient, getTargets, findTarget } from './lib/cdp.mjs';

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
    authFile: '',
    hostExe: '',
    maxSteps: 10,
    hostTimeoutMs: 180000,
    fixtureTitle: 'OCU Skydive Real Model Fixture',
    task: '',
    instructions: '',
    goExe: 'go',
    thinkingSummary: 'auto',
    expectThinkingSummary: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    if (key === '--expect-thinking-summary') {
      out.expectThinkingSummary = true;
      continue;
    }
    const value = argv[i + 1];
    if (!key.startsWith('--') || value === undefined) {
      throw new Error(`invalid argument: ${key}`);
    }
    i++;
    switch (key) {
      case '--out': out.out = value; break;
      case '--cdp-port': out.cdpPort = Number(value); break;
      case '--model': out.model = value; break;
      case '--provider': out.provider = value; break;
      case '--api-endpoint': out.apiEndpoint = value; break;
      case '--auth-file': out.authFile = value; break;
      case '--host-exe': out.hostExe = value; break;
      case '--max-steps': out.maxSteps = Number(value); break;
      case '--host-timeout-ms': out.hostTimeoutMs = Number(value); break;
      case '--fixture-title': out.fixtureTitle = value; break;
      case '--task': out.task = value; break;
      case '--instructions': out.instructions = value; break;
      case '--go-exe': out.goExe = value; break;
      case '--thinking-summary': out.thinkingSummary = value; break;
      default: throw new Error(`unknown argument: ${key}`);
    }
  }
  if (out.thinkingSummary !== 'auto' && out.thinkingSummary !== 'off') {
    throw new Error(`--thinking-summary must be auto or off, got ${out.thinkingSummary}`);
  }
  if (out.expectThinkingSummary && out.thinkingSummary !== 'auto') {
    throw new Error('--expect-thinking-summary requires --thinking-summary auto');
  }
  return out;
}

function readIfJson(file) {
  try {
    if (!fs.existsSync(file)) return null;
    return JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
  } catch {
    return null;
  }
}

function loadApiKey(authFile) {
  if (typeof process.env.OCU_MODEL_API_KEY === 'string' && process.env.OCU_MODEL_API_KEY.trim() !== '') {
    return { key: process.env.OCU_MODEL_API_KEY.trim(), source: 'env' };
  }
  const resolved =
    authFile ||
    path.join(os.homedir(), '.local', 'share', 'opencode', 'auth.json');
  let auth;
  try {
    auth = JSON.parse(fs.readFileSync(resolved, 'utf8'));
  } catch {
    throw new Error(`unable to read model credential source (${resolved}); set OCU_MODEL_API_KEY`);
  }
  const key = auth && auth['opencode-go'] && auth['opencode-go'].key;
  if (typeof key !== 'string' || key.trim() === '') {
    throw new Error('opencode-go API key not found in credential source; set OCU_MODEL_API_KEY');
  }
  return { key: key.trim(), source: 'opencode-go auth entry' };
}

function defaultTask(title) {
  return (
    `The test fixture window titled "${title}" is visible on the captured desktop. ` +
    'Click the "Verify Click" button once (it has automationId "verifyButton" in the latest observation), ' +
    'then finish with a short confirmation. Do not click any other element.'
  );
}

function defaultInstructions(title) {
  return (
    `You are testing a Windows desktop fixture titled "${title}". ` +
    'Use the latest observation snapshotId and the element with automationId "verifyButton". ' +
    'Submit exactly one click action with target kind "element" and params {"method":"auto","button":"left","clickCount":1}. ' +
    'The click may be protected and wait for human confirmation; wait for the next context, ' +
    'and only finish after the latest action_result shows status delivered (or ok). ' +
    'Do not claim success while an action is awaiting consent or failed.'
  );
}

function killOwnedProcess(child) {
  try {
    if (child && child.exitCode === null) {
      spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], {
        windowsHide: true,
        encoding: 'utf8',
        timeout: 8000,
      });
    }
  } catch {
    // handled by cleanup / caller exit status
  }
}

function summarizeStatusOverlay(snapshots) {
  const all = Array.isArray(snapshots) ? snapshots : [];
  const visible = all.filter((entry) => entry && entry.visible);
  const visiblePhases = [
    ...new Set(visible.map((entry) => entry.phase).filter((phase) => typeof phase === 'string' && phase !== '')),
  ];
  const summaries = [];
  const seen = new Set();
  for (const entry of visible) {
    if (entry.summaryHidden === true) continue;
    const text = typeof entry.summary === 'string' ? entry.summary.trim() : '';
    if (!text || seen.has(text)) continue;
    seen.add(text);
    summaries.push(text);
  }
  return {
    snapshotCount: all.length,
    visibleSnapshotCount: visible.length,
    visiblePhases,
    visibleSummaryCount: summaries.length,
    summarySamples: summaries.slice(0, 3).map((text) => text.slice(0, 64)),
  };
}

// Polls the Electron status-overlay window over CDP while the host runs so
// H-9's real provider -> backend -> runtime -> Electron status path can be
// verified (visible phases and, when the provider emits plaintext
// reasoning_content, the rendered thinking summary). Never drives the UI.
function startStatusOverlayObserver(cdpUrl) {
  const snapshots = [];
  let client = null;
  let stopped = false;
  let lastKey = '';
  const poll = (async () => {
    while (!stopped) {
      try {
        if (!client) {
          const targets = await getTargets(cdpUrl);
          if (findTarget(targets, 'llm-status-overlay.html', 'page')) {
            client = await CdpClient.connect({
              baseUrl: cdpUrl,
              match: 'llm-status-overlay.html',
              type: 'page',
            });
          }
        }
        if (client) {
          const raw = await client.evaluate(
            `(() => {
              const root = document.querySelector('#llm-status-overlay');
              if (!root) return JSON.stringify({ present: false });
              return JSON.stringify({
                present: true,
                visible: root.dataset.visible === 'true',
                phase: root.dataset.phase || '',
                label: (document.querySelector('#llm-phase-label') || {}).textContent || '',
                summary: (document.querySelector('#llm-summary') || {}).textContent || '',
                summaryHidden: Boolean(
                  document.querySelector('#llm-summary-row') &&
                  document.querySelector('#llm-summary-row').hidden
                ),
              });
            })()`,
          );
          const view = JSON.parse(raw);
          if (view && view.present) {
            const { present, ...snapshot } = view;
            const key = JSON.stringify(snapshot);
            if (key !== lastKey) {
              lastKey = key;
              snapshots.push({ at: new Date().toISOString(), ...snapshot });
            }
          }
        }
      } catch {
        // Electron may still be starting or already shutting down.
      }
      if (!stopped) await sleep(120);
    }
  })();
  return {
    snapshots,
    async stop() {
      if (stopped) return;
      stopped = true;
      await Promise.race([poll, sleep(1500)]);
      if (client) {
        try {
          client.close();
        } catch {
          // ignore close errors
        }
      }
    },
  };
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const stamp = new Date().toISOString().replace(/[:.]/g, '-');
  const outDir = path.resolve(
    args.out || path.join(os.tmpdir(), `skydive-real-model-${stamp}`),
  );
  if (!Number.isInteger(args.cdpPort) || args.cdpPort <= 0 || args.cdpPort > 65535) {
    throw new Error('--cdp-port must be a valid port');
  }
  if (!Number.isInteger(args.maxSteps) || args.maxSteps < 0) {
    throw new Error('--max-steps must be non-negative (0 = unlimited)');
  }
  if (!Number.isFinite(args.hostTimeoutMs) || args.hostTimeoutMs < 30000) {
    throw new Error('--host-timeout-ms must be >= 30000');
  }
  fs.mkdirSync(outDir, { recursive: true });
  const logFile = path.join(outDir, 'run.log');
  const log = (message) => {
    const line = `[${new Date().toISOString()}] ${message}`;
    fs.appendFileSync(logFile, line + '\n');
    console.log(line);
  };

  const credential = loadApiKey(args.authFile);
  log(`Credential loaded from ${credential.source} (not logged).`);

  const hostExe = args.hostExe
    ? path.resolve(args.hostExe)
    : path.join(outDir, 'skydive-agent-host.exe');
  if (!args.hostExe) {
    log('Building skydive-agent-host.exe...');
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
    log('Host executable built.');
  } else if (!fs.existsSync(hostExe)) {
    throw new Error(`host executable not found: ${hostExe}`);
  }

  const fixtureTitle = args.fixtureTitle;
  const fixtureClickedTitle = `${fixtureTitle} Clicked`;
  const fixtureStateFile = path.join(outDir, 'fixture-state.json');
  const consentStateFile = path.join(outDir, 'consent-dialog-state.json');
  const confirmStateFile = path.join(outDir, 'confirm-dialog-state.json');
  const hostResultFile = path.join(outDir, 'host-result.json');
  const task = args.task || defaultTask(fixtureTitle);
  const instructions = args.instructions || defaultInstructions(fixtureTitle);

  for (const file of [fixtureStateFile, consentStateFile, confirmStateFile, hostResultFile]) {
    fs.rmSync(file, { force: true });
  }

  const harness = new RealtimeHarness({
    name: 'real-model',
    repo: REPO,
    outDir,
    cdpPort: args.cdpPort,
    fixtureKind: 'wpf',
    fixtureTitle,
    fixtureClickedTitle,
    fixtureArgs: ['-StateFile', fixtureStateFile],
    createProtectedConfig: true,
    protectedProcessName: 'powershell',
    electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
    // The WPF editTarget is a XAML TextBox (not a native Edit HWND); enable the
    // documented UIA ValuePattern type_text fallback for real-model text tests.
    runtimeEnv: { OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1' },
  });

  const checks = {};
  let host = null;
  let hostExit = null;
  let consentDriver = null;
  let confirmDriver = null;
  let cleanup = null;
  let fatalError = null;
  let hostResult = null;
  let fixtureState = null;
  let consentState = null;
  let confirmState = null;
  let clickText = '';
  let usage = {};
  let metrics = null;
  let statusObserver = null;
  let statusOverlaySnapshots = [];

  try {
    await harness.init();
    const runtime = await harness.startRuntime();
    const fixture = await harness.startFixture();
    const electron = await harness.startElectron();
    checks.runtimePid = runtime.pid;
    checks.fixturePid = fixture.pid;
    checks.fixtureHwnd = fixture.window.hwnd;
    checks.electronPid = electron.pid;
    checks.fixtureWindowTitle = fixtureTitle;
    statusObserver = startStatusOverlayObserver(`http://127.0.0.1:${args.cdpPort}`);

    // Give the UI-only Electron main process time to authenticate on the ui pipe
    // before the controller host triggers media.start consent.
    await sleep(1500);

    log('Starting consent dialog driver...');
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 25000,
    });
    consentDriver.done.then((res) => {
      if (res && res.code !== 0) {
        log(`Consent driver exited code=${res.code}; stopping host if still running.`);
        if (host && hostExit === null) killOwnedProcess(host);
      }
    });

    const hostStdoutPath = path.join(outDir, 'host.stdout.log');
    const hostStderrPath = path.join(outDir, 'host.stderr.log');
    const hostOut = fs.createWriteStream(hostStdoutPath);
    const hostErr = fs.createWriteStream(hostStderrPath);
    const hostArgs = [
      '--window-id', String(fixture.window.hwnd),
      '--provider', args.provider,
      '--model', args.model,
      '--api-endpoint', args.apiEndpoint,
      '--credential-env', 'OCU_MODEL_API_KEY',
      '--task', task,
      '--instructions', instructions,
      '--max-steps', String(args.maxSteps),
      '--thinking-summary', args.thinkingSummary,
      '--timeout', `${Math.max(30, Math.floor(args.hostTimeoutMs / 1000))}s`,
      '--result-file', hostResultFile,
    ];
    log('Starting controller agent host...');
    host = spawn(hostExe, hostArgs, {
      cwd: REPO,
      env: { ...process.env, OCU_MODEL_API_KEY: credential.key },
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
    });
    let stdoutBuffer = '';
    let confirmStarted = false;
    const hostDone = new Promise((resolve) => {
      host.on('error', (error) => {
        log(`Host spawn error: ${String(error && error.message ? error.message : error)}`);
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
      let idx;
      while ((idx = stdoutBuffer.indexOf('\n')) >= 0) {
        const line = stdoutBuffer.slice(0, idx).replace(/\r$/, '');
        stdoutBuffer = stdoutBuffer.slice(idx + 1);
        if (line.trim() === '') continue;
        log(`host: ${line.slice(0, 200)}`);
        if (!confirmStarted && /\bstate=awaiting_consent\b/.test(line)) {
          confirmStarted = true;
          log('Starting protected-target confirm dialog driver...');
          fs.rmSync(confirmStateFile, { force: true });
          confirmDriver = harness.spawnDialogDriver({
            stateFile: confirmStateFile,
            keys: '+{TAB}{ENTER}',
            holdMs: 400,
            timeoutMs: 25000,
          });
          confirmDriver.done.then((res) => {
            if (res && res.code !== 0) {
              log(`Confirm driver exited code=${res.code}; stopping host if still running.`);
              if (host && hostExit === null) killOwnedProcess(host);
            }
          });
        }
      }
    });
    host.stderr.on('data', (chunk) => {
      hostErr.write(chunk);
    });

    const timeoutMs = args.hostTimeoutMs + 20000;
    const timedOut = await Promise.race([
      hostDone.then(() => false),
      sleep(timeoutMs).then(() => true),
    ]);
    if (timedOut && hostExit === null) {
      log(`Host did not exit within ${timeoutMs}ms; stopping owned host.`);
      killOwnedProcess(host);
      await Promise.race([hostDone, sleep(5000)]);
    }
    hostOut.end();
    hostErr.end();

    log('Waiting for dialog drivers...');
    const consentResult = await Promise.race([consentDriver.done, sleep(30000).then(() => ({ code: null, signal: null, timeout: true }))]);
    const confirmResult = confirmDriver
      ? await Promise.race([confirmDriver.done, sleep(30000).then(() => ({ code: null, signal: null, timeout: true }))])
      : { code: null, signal: null, skipped: true };

    statusOverlaySnapshots = statusObserver ? statusObserver.snapshots.slice() : [];
    if (statusObserver) {
      await statusObserver.stop();
      statusObserver = null;
    }

    hostResult = readIfJson(hostResultFile);
    fixtureState = readIfJson(fixtureStateFile);
    consentState = readIfJson(consentStateFile);
    confirmState = readIfJson(confirmStateFile);
    clickText = fs.existsSync(harness.clickFile)
      ? fs.readFileSync(harness.clickFile, 'utf8').trim()
      : '';
    usage = (hostResult && hostResult.usage) || {};
    metrics = (hostResult && hostResult.metrics) || null;
    const providerMetrics =
      metrics && Array.isArray(metrics.providerSteps) ? metrics.providerSteps : [];
    const actionMetrics =
      metrics && Array.isArray(metrics.actions) ? metrics.actions : [];

    checks.hostExitZero = Boolean(hostExit && hostExit.code === 0);
    checks.hostResultPresent = Boolean(hostResult);
    checks.hostResultOk = Boolean(hostResult && hostResult.ok === true);
    checks.model = Boolean(hostResult && hostResult.model === args.model);
    checks.provider = Boolean(hostResult && hostResult.provider === args.provider);
    checks.specVersionV02 = Boolean(hostResult && hostResult.specVersion === '0.2');
    checks.providerSteps = Number(usage.providerSteps || 0) >= 2;
    checks.actionsSubmitted = Number(usage.actionsSubmitted || 0) >= 1;
    checks.consentsRequested = Number(usage.consentsRequested || 0) >= 1;
    checks.turnsCompleted = Number(usage.turnsCompleted || 0) >= 1;
    checks.inputTokens = Number(usage.inputTokens || 0) > 0;
    checks.outputTokens = Number(usage.outputTokens || 0) > 0;
    checks.metricsPresent = Boolean(metrics && typeof metrics.turnDurationMs === 'number');
    checks.turnDurationRecorded =
      Boolean(metrics) && typeof metrics.turnDurationMs === 'number' && metrics.turnDurationMs > 0;
    checks.providerStepMetricsPresent =
      providerMetrics.length >= 2 &&
      providerMetrics.every(
        (step) =>
          typeof step.step === 'number' &&
          typeof step.totalMs === 'number' &&
          step.totalMs > 0,
      );
    checks.ttftRecorded =
      providerMetrics.some((step) => typeof step.ttftMs === 'number' && step.ttftMs > 0) &&
      providerMetrics.some((step) => step.streamed === true);
    checks.actionLatencyRecorded =
      actionMetrics.length >= 1 &&
      actionMetrics.every(
        (action) =>
          typeof action.totalMs === 'number' &&
          action.totalMs > 0 &&
          typeof action.submitMs === 'number' &&
          action.submitMs >= 0 &&
          typeof action.consentWaitMs === 'number' &&
          action.consentWaitMs >= 0,
      );
    checks.consentLatencyRecorded =
      actionMetrics.some(
        (action) =>
          action.consentRequired === true &&
          typeof action.consentWaitMs === 'number' &&
          action.consentWaitMs > 0,
      );
    checks.finalAnswerPresent =
      Boolean(hostResult && typeof hostResult.finalAnswer === 'string' && hostResult.finalAnswer.trim() !== '');
    checks.hostErrorEmpty = Boolean(
      hostResult && !hostResult.errorCode && !hostResult.errorMessage,
    );
    checks.consentDialogExitZero = Boolean(consentResult && consentResult.code === 0);
    checks.consentDialogSent = Boolean(consentState && consentState.phase === 'sent');
    checks.confirmDialogTriggered = Boolean(confirmDriver);
    checks.confirmDialogExitZero = Boolean(confirmResult && confirmResult.code === 0);
    checks.confirmDialogSent = Boolean(confirmState && confirmState.phase === 'sent');
    checks.fixtureClicked = clickText.startsWith('clicked ');
    checks.fixtureClickedOnce = Boolean(fixtureState && fixtureState.verifyClicks === 1);
    checks.fixtureLastEvent = Boolean(fixtureState && fixtureState.lastEvent === 'verify_click');
    checks.fixtureTitleChanged = Boolean(fixtureState && fixtureState.title === fixtureClickedTitle);
    checks.runtimeStatePresent = Boolean(
      hostResult &&
        hostResult.runtimeState &&
        Number(hostResult.runtimeState.runtimePid) > 0 &&
        typeof hostResult.runtimeState.version === 'string' &&
        hostResult.runtimeState.version !== '' &&
        hostResult.runtimeState.session &&
        typeof hostResult.runtimeState.session.sessionId === 'string' &&
        hostResult.runtimeState.session.sessionId !== '',
    );
    checks.runtimeSessionPhase = Boolean(
      hostResult &&
        hostResult.runtimeState &&
        hostResult.runtimeState.session &&
        hostResult.runtimeState.session.phase === 'streaming',
    );
    const hostLimitations = Array.isArray(hostResult && hostResult.limitations)
      ? hostResult.limitations
      : [];
    checks.thinkingSummaryPolicy = Boolean(
      hostResult && hostResult.thinkingSummaryPolicy === args.thinkingSummary,
    );
    if (args.thinkingSummary === 'off') {
      checks.thinkingSummaryLimitationAdvertised = hostLimitations.includes('thinking_summary_unavailable');
    } else {
      checks.thinkingSummaryLimitationAbsent = !hostLimitations.includes('thinking_summary_unavailable');
    }
    const statusOverlay = summarizeStatusOverlay(statusOverlaySnapshots);
    checks.statusOverlayObserved =
      statusOverlay.visibleSnapshotCount > 0 && statusOverlay.visiblePhases.length > 0;
    if (args.thinkingSummary === 'off') {
      checks.statusOverlaySummarySuppressed = statusOverlay.visibleSummaryCount === 0;
    } else if (args.expectThinkingSummary) {
      checks.statusOverlaySummaryShown = statusOverlay.visibleSummaryCount > 0;
    }

    log(`Host exit: ${JSON.stringify(hostExit)}`);
    log(`Dialog drivers: consent=${JSON.stringify(consentResult && { code: consentResult.code, signal: consentResult.signal })} confirm=${JSON.stringify(confirmResult && { code: confirmResult.code, signal: confirmResult.signal, skipped: confirmResult.skipped })}`);
    log(`Model result: ok=${hostResult && hostResult.ok} finalAnswer=${JSON.stringify((hostResult && hostResult.finalAnswer) || '')}`);
    log(`Usage: ${JSON.stringify(usage)}`);
    log(`Status overlay: ${JSON.stringify(statusOverlay)}`);
    if (metrics) {
      log(
        `Latency metrics: turn=${metrics.turnDurationMs}ms ` +
          `ttft=${JSON.stringify(providerMetrics.map((s) => s.ttftMs))}ms ` +
          `providerTotal=${JSON.stringify(providerMetrics.map((s) => s.totalMs))}ms ` +
          `actionTotal=${JSON.stringify(actionMetrics.map((a) => a.totalMs))}ms ` +
          `consentWait=${JSON.stringify(actionMetrics.map((a) => a.consentWaitMs))}ms`,
      );
    }
  } catch (error) {
    fatalError = String((error && error.stack) || error);
    checks.fatalError = fatalError.slice(0, 600);
    log(`Fatal: ${String((error && error.message) || error)}`);
    if (host && hostExit === null) {
      killOwnedProcess(host);
      await sleep(1500);
    }
  } finally {
    if (statusObserver) {
      if (statusOverlaySnapshots.length === 0) {
        statusOverlaySnapshots = statusObserver.snapshots.slice();
      }
      try {
        await statusObserver.stop();
      } catch {
        // best effort
      }
      statusObserver = null;
    }
    try {
      cleanup = await harness.cleanup();
      const { owned, unrelated } = splitUnrelatedNpmMcpProcesses(cleanup.remainingNewProcesses);
      cleanup.remainingNewProcesses = owned;
      cleanup.unrelatedNpmMcpLeftUntouched = unrelated.map((item) => item.pid);
      addCleanupChecks(checks, cleanup);
      checks.cleanupProcessesExited = Boolean(
        cleanup &&
          cleanup.electronExited &&
          cleanup.fixtureExited &&
          cleanup.runtimeExited &&
          cleanup.endpointAbsent &&
          cleanup.protectedConfigAbsent &&
          (cleanup.remainingHelperPids || []).length === 0 &&
          (cleanup.remainingNewProcesses || []).length === 0 &&
          !cleanup.cdpStillResponds,
      );
    } catch (error) {
      checks.cleanupError = String((error && error.message) || error).slice(0, 400);
    }
  }

  const checkNames = Object.keys(checks).filter(
    (key) => typeof checks[key] === 'boolean' && !key.startsWith('cleanup'),
  );
  const failedChecks = [
    ...checkNames.filter((key) => checks[key] === false),
    ...(checks.cleanupProcessesExited === false ? ['cleanupProcessesExited'] : []),
  ];
  const passed = !fatalError && failedChecks.length === 0 && checks.hostResultOk === true;
  const latency = metrics
    ? {
        turnDurationMs: metrics.turnDurationMs,
        ttftMs: (metrics.providerSteps || []).map((step) => step.ttftMs),
        firstContentMs: (metrics.providerSteps || []).map((step) => step.firstContentMs),
        providerTotalMs: (metrics.providerSteps || []).map((step) => step.totalMs),
        providerSteps: metrics.providerSteps || [],
        actions: metrics.actions || [],
        actionTotalMs: metrics.actionTotalMs || 0,
        consentWaitTotalMs: metrics.consentWaitTotalMs || 0,
        observationTotalMs: metrics.observationTotalMs || 0,
        imageTotalMs: metrics.imageTotalMs || 0,
        observationCount: metrics.observations || 0,
        imageRequests: metrics.imageRequests || 0,
      }
    : null;
  const summary = {
    passed,
    outDir,
    checks,
    failedChecks,
    latency,
    evidence: {
      outDir,
      fixtureState,
      consentDialogState: readIfJson(consentStateFile),
      confirmDialogState: readIfJson(confirmStateFile),
      clickText: clickText ? clickText.slice(0, 160) : null,
      metrics,
      statusOverlay: summarizeStatusOverlay(statusOverlaySnapshots),
      hostResult,
      cleanup: cleanup
        ? {
            electronExited: cleanup.electronExited,
            fixtureExited: cleanup.fixtureExited,
            runtimeExited: cleanup.runtimeExited,
            endpointAbsent: cleanup.endpointAbsent,
            protectedConfigAbsent: cleanup.protectedConfigAbsent,
            remainingHelperPids: cleanup.remainingHelperPids,
            remainingNewProcesses: cleanup.remainingNewProcesses,
            unrelatedNpmMcpLeftUntouched: cleanup.unrelatedNpmMcpLeftUntouched || [],
            cdpStillResponds: cleanup.cdpStillResponds,
          }
        : null,
    },
  };
  fs.writeFileSync(path.join(outDir, 'real-model-summary.json'), JSON.stringify(summary, null, 2));
  if (metrics) {
    fs.writeFileSync(path.join(outDir, 'latency-metrics.json'), JSON.stringify(metrics, null, 2));
  }
  log(`Real-model result: ${passed ? 'PASS' : 'FAIL'} failedChecks=${JSON.stringify(failedChecks)}`);
  return passed ? 0 : 1;
}

main()
  .then((code) => {
    process.exitCode = code;
  })
  .catch((error) => {
    console.error(`real-model failed: ${String((error && error.stack) || error)}`);
    process.exitCode = 1;
  });
