// Real runtime + Electron E2E for H-3 UI request close notices:
// pending capture-consent dialog canceled by media.stop and session.stop
// emits v0.2 ui.requestClosed, closes the native dialog, keeps late UI
// decisions stale, and refuses the pending media.start honestly.
//
// Usage: node scripts/tests/skydive/request-close.mjs [--out <dir>] [--cdp-port 9333]

import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');

function parseArgs(argv) {
  const out = { out: '', cdpPort: 9333 };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    const value = argv[i + 1];
    if (!key.startsWith('--') || value === undefined) throw new Error(`invalid argument: ${key}`);
    i++;
    if (key === '--out') out.out = value;
    else if (key === '--cdp-port') out.cdpPort = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  return out;
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `request-close-${stamp}`),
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
const { sleep, waitFor } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);

const harness = new RealtimeHarness({
  name: 'request-close',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});
const summary = { outDir, checks: {}, error: null, passed: false };
const sockets = [];
let uiObserver = null;
let controller = null;
let endpoint = null;

function createPipeClient(endpointInfo, clientName, role, specVersion = '') {
  return new Promise((resolve, reject) => {
    const socket = net.createConnection(endpointInfo.pipeName);
    sockets.push(socket);
    socket.setEncoding('utf8');
    let buffer = '';
    let nextId = 1;
    const waiters = new Map();
    const notifications = [];
    socket.on('data', (chunk) => {
      buffer += chunk;
      let index;
      while ((index = buffer.indexOf('\n')) >= 0) {
        const line = buffer.slice(0, index);
        buffer = buffer.slice(index + 1);
        if (!line.trim()) continue;
        let message;
        try {
          message = JSON.parse(line);
        } catch {
          continue;
        }
        if (message.id !== undefined) {
          const waiter = waiters.get(message.id);
          if (waiter) {
            waiters.delete(message.id);
            waiter(message);
          }
        } else if (notifications.length < 1000) {
          notifications.push(message);
        }
      }
    });
    const call = (method, params, timeoutMs = 25000) =>
      new Promise((resolveCall, rejectCall) => {
        const id = nextId++;
        waiters.set(id, resolveCall);
        socket.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
        setTimeout(() => {
          if (waiters.delete(id)) rejectCall(new Error(`timeout ${method}`));
        }, timeoutMs).unref();
      });
    const waitNotification = (predicate, timeoutMs = 12000, label = 'notification') =>
      waitFor(() => notifications.find((entry) => predicate(entry)), {
        timeoutMs,
        intervalMs: 80,
        label,
      });
    socket.on('error', reject);
    socket.once('connect', async () => {
      try {
        const hello = await call('hello', {
          token: endpointInfo.token,
          role,
          clientName,
          protocolVersion: '0.1',
        });
        if (hello.error) throw new Error(`hello ${role} failed: ${JSON.stringify(hello.error)}`);
        if (role === 'controller' && specVersion) {
          const init = await call('initialize', {
            protocolVersion: '2025-03-26',
            capabilities: {
              experimental: { 'io.opencomputeruse/realtime/v1': { specVersion } },
            },
            clientInfo: { name: clientName, version: '1' },
          });
          if (init.error) throw new Error(`initialize failed: ${JSON.stringify(init.error)}`);
        }
        resolve({ socket, call, notifications, waitNotification });
      } catch (error) {
        reject(error);
      }
    });
  });
}

const visibleWindows = (pid) =>
  (harness.getWindows([pid]).windows || []).filter((window) => window.visible);

try {
  await harness.init();
  await harness.startRuntime();
  const electron = await harness.startElectron();
  summary.electronPid = electron.pid;
  await sleep(2200);
  endpoint = JSON.parse(
    fs.readFileSync(
      path.join(process.env.LOCALAPPDATA, 'OpenComputerUse', 'runtime', 'endpoint.json'),
      'utf8',
    ),
  );
  controller = await createPipeClient(endpoint, 'request-close-controller', 'controller', '0.2');
  uiObserver = await createPipeClient(endpoint, 'request-close-ui', 'ui');

  const startSession = await controller.call('session.start', { commandId: 'rc-session-1' });
  if (startSession.error) throw new Error(`session.start failed: ${JSON.stringify(startSession.error)}`);
  summary.checks.v2SessionStarted =
    Boolean(
      startSession.result &&
        typeof startSession.result.sessionId === 'string' &&
        startSession.result.capabilities,
    );

  const baseline = visibleWindows(electron.pid);
  summary.baselineWindows = baseline.map((window) => ({ hwnd: window.hwnd, title: window.title }));

  // 1) media.stop cancels a pending capture-consent request.
  const startMedia1 = controller.call(
    'media.start',
    { commandId: 'rc-media-1', scope: { kind: 'primaryMonitor' } },
    30000,
  );
  const consent1 = await uiObserver.waitNotification(
    (entry) =>
      entry.method === 'ui.captureConsent' &&
      entry.params &&
      typeof entry.params.requestId === 'string' &&
      entry.params.requestId.length > 0,
    12000,
    'ui.captureConsent first',
  );
  const requestId1 = consent1.params.requestId;
  summary.requestId1 = requestId1;
  summary.checks.uiCaptureConsentObserved = true;
  const baselineHwnds = new Set(baseline.map((window) => window.hwnd));
  const pendingDialog = await waitFor(
    () => {
      const current = visibleWindows(electron.pid);
      const fresh = current.filter((window) => !baselineHwnds.has(window.hwnd));
      return fresh.length ? fresh[0] : null;
    },
    { timeoutMs: 6000, intervalMs: 120, label: 'native consent dialog window' },
  );
  summary.consentDialog = { hwnd: pendingDialog.hwnd, title: pendingDialog.title };
  summary.checks.nativeConsentDialogVisible =
    Boolean(pendingDialog && pendingDialog.hwnd) &&
    /采集|授权|consent|capture/i.test(String(pendingDialog.title || ''));

  const stopMedia = await controller.call('media.stop', { commandId: 'rc-stop-1' });
  summary.checks.mediaStopStopped =
    !stopMedia.error && stopMedia.result && stopMedia.result.state === 'stopped';
  const mediaStart1 = await startMedia1;
  summary.mediaStart1Error = mediaStart1.error || null;
  summary.checks.mediaStartDeniedCancelled =
    mediaStart1.error &&
    mediaStart1.error.data &&
    mediaStart1.error.data.ocuCode === 'media/denied' &&
    mediaStart1.error.data.details &&
    mediaStart1.error.data.details.reason === 'cancelled';

  const closed1 = await uiObserver.waitNotification(
    (entry) =>
      entry.method === 'ui.requestClosed' &&
      entry.params &&
      entry.params.requestId === requestId1,
    10000,
    'ui.requestClosed cancelled',
  );
  summary.checks.closedCancelledReason = closed1.params.reason === 'cancelled';
  await waitFor(
    () => !visibleWindows(electron.pid).some((window) => window.hwnd === pendingDialog.hwnd),
    { timeoutMs: 8000, intervalMs: 120, label: 'native dialog closes after requestClosed' },
  );
  summary.checks.nativeDialogClosedOnCancel = true;

  const lateDecision = await uiObserver.call('ui.decision', {
    requestId: requestId1,
    decision: 'allow',
  });
  summary.checks.lateUiDecisionRejected =
    lateDecision.error &&
    lateDecision.error.data &&
    lateDecision.error.data.ocuCode === 'safety/consent_stale';

  // 2) session.stop closes a second pending capture-consent request with session_ended.
  const startMedia2 = controller.call(
    'media.start',
    { commandId: 'rc-media-2', scope: { kind: 'primaryMonitor' } },
    2500,
  );
  let mediaStart2Outcome = 'pending';
  startMedia2.then(
    (response) => {
      mediaStart2Outcome = response.error ? 'error' : 'result';
    },
    (error) => {
      mediaStart2Outcome = String(error.message).startsWith('timeout')
        ? 'suppressed_timeout'
        : 'rejected';
    },
  );
  const consent2 = await uiObserver.waitNotification(
    (entry) =>
      entry.method === 'ui.captureConsent' &&
      entry.params &&
      typeof entry.params.requestId === 'string' &&
      entry.params.requestId !== requestId1,
    12000,
    'ui.captureConsent second',
  );
  const requestId2 = consent2.params.requestId;
  summary.requestId2 = requestId2;
  const pendingDialog2 = await waitFor(
    () => {
      const current = visibleWindows(electron.pid);
      const fresh = current.filter((window) => !baselineHwnds.has(window.hwnd));
      return fresh.length ? fresh[0] : null;
    },
    { timeoutMs: 6000, intervalMs: 120, label: 'second native consent dialog window' },
  );
  summary.checks.secondNativeDialogVisible = Boolean(pendingDialog2 && pendingDialog2.hwnd);
  const stopSession = await controller.call('session.stop', {
    commandId: 'rc-session-stop',
    reason: 'done',
  });
  summary.checks.sessionStopEnded =
    !stopSession.error && stopSession.result && stopSession.result.phase === 'ended';
  const closed2 = await uiObserver.waitNotification(
    (entry) =>
      entry.method === 'ui.requestClosed' &&
      entry.params &&
      entry.params.requestId === requestId2,
    10000,
    'ui.requestClosed session_ended',
  );
  summary.checks.closedSessionEndedReason = closed2.params.reason === 'session_ended';
  await waitFor(
    () => !visibleWindows(electron.pid).some((window) => window.hwnd === pendingDialog2.hwnd),
    { timeoutMs: 8000, intervalMs: 120, label: 'second native dialog closes on session end' },
  );
  summary.checks.secondNativeDialogClosed = true;
  await waitFor(() => mediaStart2Outcome !== 'pending', {
    timeoutMs: 5000,
    intervalMs: 100,
    label: 'pending media.start outcome after session end',
  });
  summary.mediaStart2Outcome = mediaStart2Outcome;
  summary.checks.mediaStart2DeniedAfterSessionEnd =
    mediaStart2Outcome === 'suppressed_timeout' || mediaStart2Outcome === 'error';
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  for (const socket of sockets) {
    try {
      socket.end();
    } catch {}
  }
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  const isUnrelatedNpmMcp = (process) =>
    /\\npm\\node_modules\\open-computer-use\\/i.test(String(process.path || '')) &&
    /\bmcp\b/i.test(String(process.commandLine || ''));
  const remaining = cleanup.remainingNewProcesses || [];
  summary.cleanup = {
    runtimeExited: Boolean(cleanup.runtimeExited),
    fixtureExited: Boolean(cleanup.fixtureExited),
    electronExited: Boolean(cleanup.electronExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
    remainingHelperPids: cleanup.remainingHelperPids || [],
    remainingNewProcesses: remaining.filter((process) => !isUnrelatedNpmMcp(process)),
    unrelatedNpmMcpLeftUntouched: remaining.filter(isUnrelatedNpmMcp).map((process) => process.pid),
  };
  if (cleanup.error) summary.cleanup.error = cleanup.error;
}
summary.checks.cleanupOk =
  summary.cleanup &&
  summary.cleanup.runtimeExited &&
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
fs.writeFileSync(path.join(outDir, 'request-close-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
