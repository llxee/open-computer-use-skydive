// Real runtime + Electron contract E2E for H-9 thinking-summary policy,
// H-10 overlay revision/idempotency/clear, and H-8 overlay-protection gate.
// No model provider or credentials are used. The runtime is driven through its
// real named pipe (controller + observer UI roles) while Electron runs its
// real main/preload/renderer/overlay windows over CDP.
//
// Usage: node scripts/tests/skydive/overlay-contract.mjs [--out <dir>] [--cdp-port 9333]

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
    if (!key.startsWith('--') || value === undefined) {
      throw new Error(`invalid argument: ${key}`);
    }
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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `overlay-contract-${stamp}`),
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
const { sleep, CdpClient, getTargets, findTarget, waitFor } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);

const harness = new RealtimeHarness({
  name: 'overlay-contract',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});
const summary = { outDir, checks: {}, error: null, passed: false };
const sockets = [];
const clients = [];

function createPipeClient(endpoint, clientName, role, specVersion = '') {
  return new Promise((resolve, reject) => {
    const socket = net.createConnection(endpoint.pipeName);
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
    const call = (method, params, timeoutMs = 20000) =>
      new Promise((resolveCall, rejectCall) => {
        const id = nextId++;
        waiters.set(id, resolveCall);
        socket.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
        setTimeout(() => {
          if (waiters.delete(id)) rejectCall(new Error(`timeout ${method}`));
        }, timeoutMs).unref();
      });
    const notify = (method, params) => {
      socket.write(`${JSON.stringify({ jsonrpc: '2.0', method, params })}\n`);
    };
    const waitNotification = (predicate, timeoutMs = 12000, label = 'notification') =>
      waitFor(
        () => notifications.find((entry) => predicate(entry)),
        { timeoutMs, intervalMs: 80, label },
      );
    socket.on('error', reject);
    socket.once('connect', async () => {
      try {
        const hello = await call('hello', {
          token: endpoint.token,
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
          if (init.error) {
            throw new Error(`initialize failed: ${JSON.stringify(init.error)}`);
          }
        }
        resolve({ socket, call, notify, notifications, waitNotification });
      } catch (error) {
        reject(error);
      }
    });
  });
}

let electronClient = null;
let uiObserver = null;
let statusClient = null;
let messageClient = null;

try {
  await harness.init();
  await harness.startRuntime();
  await harness.startElectron();
  await sleep(2200);

  const endpoint = JSON.parse(
    fs.readFileSync(
      path.join(process.env.LOCALAPPDATA, 'OpenComputerUse', 'runtime', 'endpoint.json'),
      'utf8',
    ),
  );
  const controller = await createPipeClient(endpoint, 'overlay-contract-controller', 'controller', '0.2');
  uiObserver = await createPipeClient(endpoint, 'overlay-contract-ui', 'ui');
  const start = await controller.call('session.start', { commandId: 'overlay-contract-session' });
  if (start.error) throw new Error(`session.start failed: ${JSON.stringify(start.error)}`);
  summary.sessionId = start.result && start.result.sessionId;
  const startCaps = start.result && start.result.capabilities;

  electronClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'renderer/index.html',
    type: 'page',
  });
  clients.push(electronClient);
  await waitFor(
    async () => {
      const ready = await electronClient.evaluate(
        "Boolean(document.querySelector('#thinking-summary-toggle') && !document.querySelector('#thinking-summary-toggle').disabled)",
      );
      return ready === true;
    },
    { timeoutMs: 12000, intervalMs: 150, label: 'thinking summary control ready' },
  );

  const sessionCapabilities = async () => {
    const res = await controller.call('session.state', {});
    if (res.error) throw new Error(`session.state failed: ${JSON.stringify(res.error)}`);
    return res.result.capabilities;
  };
  const extensionLimitations = (caps) =>
    (caps && caps.extensions && Array.isArray(caps.extensions.limitations)
      ? caps.extensions.limitations
      : []);
  const hasLimitation = (caps, code) => {
    const lists = [];
    if (caps && Array.isArray(caps.limitations)) lists.push(caps.limitations);
    if (caps && caps.extensions && Array.isArray(caps.extensions.limitations)) {
      lists.push(caps.extensions.limitations);
    }
    return lists.some((list) => list.some((entry) => entry && entry.code === code));
  };
  const overlayMessageNotifications = () =>
    uiObserver.notifications.filter((entry) => entry.method === 'ui.overlayMessage');
  const statusNotifications = () =>
    uiObserver.notifications.filter((entry) => entry.method === 'ui.overlayStatus');

  // ---- H-9: runtime/UI thinking-summary toggle through real Electron UI ----
  const initialCaps = startCaps;
  summary.checks.h9CapabilityAuto =
    initialCaps &&
    initialCaps.extensions &&
    initialCaps.extensions.overlay &&
    initialCaps.extensions.overlay.thinkingSummaryPolicy === 'auto' &&
    !hasLimitation(initialCaps, 'thinking_summary_unavailable');

  const statusShowAutoParams = {
    version: 1,
    phase: 'thinking',
    thinkingSummary: 'AUTO_SUMMARY_FIRST',
    turnId: 11,
    step: 1,
    seq: 1,
    updatedAt: '2026-12-20T16:00:00.0000000Z',
  };
  let statusShowAuto = null;
  try {
    await waitFor(
      async () => {
        statusShowAuto = await controller.call('overlay.status', statusShowAutoParams);
        const targets = await getTargets(`http://127.0.0.1:${args.cdpPort}`);
        return Boolean(findTarget(targets, 'llm-status-overlay.html', 'page'));
      },
      { timeoutMs: 12000, intervalMs: 500, label: 'status overlay target' },
    );
  } catch (error) {
    summary.lastStatus = await controller.call('overlay.status', statusShowAutoParams).catch((e) => ({ error: String(e) }));
    summary.diag = {
      bodyText: await electronClient.evaluate("document.body.innerText.slice(0, 1200)"),
      stateLimitations: ((await sessionCapabilities()).limitations || []).map((e) => e && e.code),
      electronWindows: (harness.getWindows([harness.electronInfo.pid]).windows || []).map((w) => ({
        title: w.title,
        visible: w.visible,
      })),
      detail: await electronClient.evaluate(
        "document.querySelector('#thinking-summary-detail') ? document.querySelector('#thinking-summary-detail').textContent : null",
      ),
      targets: (await getTargets(`http://127.0.0.1:${args.cdpPort}`)).map((t) => ({
        url: t.url,
        type: t.type,
        title: t.title,
      })),
    };
    throw error;
  }
  summary.h9FirstStatusDelivered = statusShowAuto.result && statusShowAuto.result.delivered;
  summary.checks.h9StatusAutoResult =
    statusShowAuto.result &&
    statusShowAuto.result.ok === true &&
    statusShowAuto.result.thinkingSummaryPolicy === 'auto' &&
    statusShowAuto.result.delivered >= 1;
  statusClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'llm-status-overlay.html',
    type: 'page',
  });
  clients.push(statusClient);
  await waitFor(
    async () => {
      const view = JSON.parse(
        await statusClient.evaluate(
          `JSON.stringify({
            visible: document.querySelector('#llm-status-overlay').dataset.visible,
            phase: document.querySelector('#llm-status-overlay').dataset.phase,
            label: document.querySelector('#llm-phase-label').textContent,
            summary: document.querySelector('#llm-summary').textContent,
            summaryHidden: document.querySelector('#llm-summary-row').hidden
          })`,
        ),
      );
      return view.visible === 'true' && view.summary === 'AUTO_SUMMARY_FIRST' && view.summaryHidden === false;
    },
    { timeoutMs: 8000, intervalMs: 120, label: 'status overlay shows auto summary' },
  );
  summary.checks.h9AutoSummaryDisplayed = true;

  // Toggle OFF through the real main-window checkbox.
  await electronClient.evaluate(
    "(() => { const el = document.querySelector('#thinking-summary-toggle'); el.click(); return el.checked; })()",
  );
  const offNotification = await uiObserver.waitNotification(
    (entry) =>
      entry.method === 'ui.overlayThinkingSummary' &&
      entry.params &&
      entry.params.policy === 'off' &&
      Array.isArray(entry.params.limitations) &&
      entry.params.limitations.length === 1 &&
      entry.params.limitations[0] === 'thinking_summary_unavailable',
    10000,
    'ui.overlayThinkingSummary off',
  );
  summary.checks.h9OffNotification = Boolean(offNotification);
  summary.checks.h9OffLimitationsAdvertised =
    Boolean(offNotification) &&
    offNotification.params.limitations.length === 1 &&
    offNotification.params.limitations[0] === 'thinking_summary_unavailable';
  await waitFor(
    async () => {
      const view = JSON.parse(
        await statusClient.evaluate(
          `JSON.stringify({
            label: document.querySelector('#llm-phase-label').textContent,
            summary: document.querySelector('#llm-summary').textContent,
            summaryHidden: document.querySelector('#llm-summary-row').hidden,
            visible: document.querySelector('#llm-status-overlay').dataset.visible
          })`,
        ),
      );
      return view.visible === 'true' && view.summary === '' && view.summaryHidden === true;
    },
    { timeoutMs: 6000, intervalMs: 100, label: 'status overlay filtered immediately on off' },
  );
  summary.checks.h9OffFiltersStoredSummary = true;

  // Off status event strips summary but preserves phase/metadata.
  const statusBeforeOff = statusNotifications().length;
  const statusShowOff = await controller.call('overlay.status', {
    version: 1,
    phase: 'thinking',
    thinkingSummary: 'MUST_NOT_APPEAR_WHEN_OFF',
    turnId: 12,
    step: 2,
    seq: 2,
    updatedAt: '2026-12-20T16:00:01.0000000Z',
  });
  summary.checks.h9OffStatusResult =
    statusShowOff.result &&
    statusShowOff.result.ok === true &&
    statusShowOff.result.thinkingSummaryPolicy === 'off' &&
    Array.isArray(statusShowOff.result.limitations) &&
    statusShowOff.result.limitations.includes('thinking_summary_unavailable');
  const offStatusNote = await waitFor(
    () =>
      statusNotifications()
        .slice(statusBeforeOff)
        .find((entry) => entry.params && entry.params.turnId === 12),
    { timeoutMs: 6000, intervalMs: 100, label: 'off overlay.status notification' },
  );
  const offStatusParams = offStatusNote.params;
  summary.checks.h9OffStatusOmitsSummary =
    offStatusParams.phase === 'thinking' &&
    !Object.prototype.hasOwnProperty.call(offStatusParams, 'thinkingSummary') &&
    offStatusParams.turnId === 12 &&
    offStatusParams.step === 2 &&
    offStatusParams.seq === 2 &&
    offStatusParams.updatedAt === '2026-12-20T16:00:01Z';
  await sleep(300);
  const offView = JSON.parse(
    await statusClient.evaluate(
      `JSON.stringify({
        phase: document.querySelector('#llm-status-overlay').dataset.phase,
        label: document.querySelector('#llm-phase-label').textContent,
        summary: document.querySelector('#llm-summary').textContent,
        summaryHidden: document.querySelector('#llm-summary-row').hidden,
        visible: document.querySelector('#llm-status-overlay').dataset.visible
      })`,
    ),
  );
  summary.checks.h9OffOverlayShowsPhaseNoSummary =
    offView.visible === 'true' &&
    offView.phase === 'thinking' &&
    offView.label === '\u601d\u8003\u4e2d' &&
    offView.summary === '' &&
    offView.summaryHidden === true;
  const uiDetailOff = await electronClient.evaluate(
    "document.querySelector('#thinking-summary-detail').textContent",
  );
  summary.checks.h9UiControlReflectsOff =
    (await electronClient.evaluate("document.querySelector('#thinking-summary-toggle').checked")) === false &&
    typeof uiDetailOff === 'string' &&
    uiDetailOff.length > 0;

  // Re-enabling AUTO must not restore the old summary until a new real event.
  await electronClient.evaluate(
    "(() => { document.querySelector('#thinking-summary-toggle').click(); return true; })()",
  );
  await uiObserver.waitNotification(
    (entry) => entry.method === 'ui.overlayThinkingSummary' && entry.params && entry.params.policy === 'auto',
    8000,
    'ui.overlayThinkingSummary auto',
  );
  await sleep(350);
  const autoNoRestore = JSON.parse(
    await statusClient.evaluate(
      `JSON.stringify({
        summary: document.querySelector('#llm-summary').textContent,
        summaryHidden: document.querySelector('#llm-summary-row').hidden
      })`,
    ),
  );
  summary.checks.h9AutoDoesNotRestoreOldSummary = autoNoRestore.summary === '' && autoNoRestore.summaryHidden === true;

  const statusShowAuto2 = await controller.call('overlay.status', {
    version: 1,
    phase: 'thinking',
    thinkingSummary: 'AUTO_SUMMARY_SECOND',
    turnId: 13,
    seq: 3,
  });
  summary.checks.h9AutoResultRestored = statusShowAuto2.result && statusShowAuto2.result.thinkingSummaryPolicy === 'auto';
  await waitFor(
    async () =>
      (await statusClient.evaluate("document.querySelector('#llm-summary').textContent")) === 'AUTO_SUMMARY_SECOND',
    { timeoutMs: 6000, intervalMs: 100, label: 'auto summary resumes on fresh event' },
  );
  summary.checks.h9AutoSummaryResumes = true;

  // Turn summary off again for subsequent live status checks (no stale auto summary).
  const offCountBeforeSecond = uiObserver.notifications.filter(
    (n) => n.method === 'ui.overlayThinkingSummary' && n.params && n.params.policy === 'off',
  ).length;
  await electronClient.evaluate(
    "(() => { document.querySelector('#thinking-summary-toggle').click(); return true; })()",
  );
  await waitFor(
    () =>
      uiObserver.notifications.filter(
        (n) => n.method === 'ui.overlayThinkingSummary' && n.params && n.params.policy === 'off',
      ).length > offCountBeforeSecond,
    { timeoutMs: 8000, intervalMs: 100, label: 'ui.overlayThinkingSummary off second time' },
  );
  await controller.call('overlay.status', { version: 1, phase: 'closed' });

  // ---- H-10: revision/idempotency/clear through real runtime + Electron ----
  const msgInitial = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-msg-1',
    revision: 1,
    message: { text: 'H10 INITIAL TEXT', severity: 'info', ttlMs: 30000 },
    graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 12000, y: 6000 }, label: 'h10-box' }],
  });
  summary.checks.h10InitialRevision =
    msgInitial.result &&
    msgInitial.result.ok === true &&
    msgInitial.result.delivered >= 1 &&
    msgInitial.result.id === 'contract-msg-1' &&
    msgInitial.result.revision === 1 &&
    !Object.prototype.hasOwnProperty.call(msgInitial.result, 'duplicate');
  await waitFor(
    async () => {
      const targets = await getTargets(`http://127.0.0.1:${args.cdpPort}`);
      return Boolean(findTarget(targets, 'llm-message-overlay.html', 'page'));
    },
    { timeoutMs: 12000, intervalMs: 150, label: 'message overlay target' },
  );
  messageClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'llm-message-overlay.html',
    type: 'page',
  });
  clients.push(messageClient);
  const messageView = async () =>
    JSON.parse(
      await messageClient.evaluate(
        `JSON.stringify({
          visible: document.querySelector('#llm-message-root').dataset.visible,
          text: document.querySelector('#llm-message-text').textContent,
          bubbles: document.querySelectorAll('#llm-message-bubble').length,
          revision: document.querySelector('#llm-message-root').dataset.revision || ''
        })`,
      ),
    );
  await waitFor(
    async () => {
      const view = await messageView();
      return view.visible === 'true' && view.text === 'H10 INITIAL TEXT';
    },
    { timeoutMs: 8000, intervalMs: 120, label: 'message overlay initial text' },
  );
  summary.checks.h10InitialDisplayed = true;
  const notifyAfterInitial = overlayMessageNotifications().length;
  summary.checks.h10InitialNotification =
    notifyAfterInitial >= 1 &&
    overlayMessageNotifications().some(
      (entry) =>
        entry.params &&
        entry.params.id === 'contract-msg-1' &&
        entry.params.revision === 1 &&
        entry.params.message &&
        entry.params.message.text === 'H10 INITIAL TEXT',
    );

  // Duplicate replay with same explicit revision + identical normalized body.
  const msgDuplicate = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-msg-1',
    revision: 1,
    message: { text: 'H10 INITIAL TEXT', severity: 'info', ttlMs: 30000 },
    graphics: [{ kind: 'rect', anchor: { kind: 'windowPoint', x: 12000, y: 6000 }, label: 'h10-box' }],
  });
  summary.checks.h10RevisionDuplicate =
    msgDuplicate.result &&
    msgDuplicate.result.delivered >= 1 &&
    msgDuplicate.result.id === 'contract-msg-1' &&
    msgDuplicate.result.revision === 1 &&
    msgDuplicate.result.duplicate === true;
  await sleep(250);
  summary.checks.h10DuplicateNoNewNotification = overlayMessageNotifications().length === notifyAfterInitial;

  // Update same id with omitted revision -> allocates revision 2 and replaces text.
  const notifyBeforeUpdate = overlayMessageNotifications().length;
  const msgUpdate = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-msg-1',
    message: { text: 'H10 UPDATED TEXT', severity: 'info', ttlMs: 30000 },
  });
  summary.checks.h10AllocatedRevision =
    msgUpdate.result &&
    msgUpdate.result.ok === true &&
    msgUpdate.result.delivered >= 1 &&
    msgUpdate.result.id === 'contract-msg-1' &&
    msgUpdate.result.revision === 2 &&
    !msgUpdate.result.duplicate;
  await waitFor(
    async () => (await messageView()).text === 'H10 UPDATED TEXT',
    { timeoutMs: 6000, intervalMs: 100, label: 'message overlay updated text' },
  );
  const updatedView = await messageView();
  summary.checks.h10UpdateSingleBubble = updatedView.bubbles === 1;
  summary.checks.h10UpdateNotification =
    overlayMessageNotifications().length === notifyBeforeUpdate + 1 &&
    overlayMessageNotifications().some(
      (entry) => entry.params && entry.params.id === 'contract-msg-1' && entry.params.revision === 2,
    );

  // Stale revision with different content -> conflict with currentRevision=2, no notification.
  const notifyBeforeConflict = overlayMessageNotifications().length;
  const msgConflict = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-msg-1',
    revision: 1,
    message: { text: 'H10 STALE CONFLICT', severity: 'info', ttlMs: 30000 },
  });
  summary.checks.h10RevisionConflict =
    msgConflict.error &&
    msgConflict.error.data &&
    msgConflict.error.data.ocuCode === 'overlay/revision_conflict' &&
    msgConflict.error.data.details &&
    msgConflict.error.data.details.currentRevision === 2;
  await sleep(250);
  summary.checks.h10ConflictNoNotification = overlayMessageNotifications().length === notifyBeforeConflict;
  summary.checks.h10ConflictKeepsText = (await messageView()).text === 'H10 UPDATED TEXT';

  // Idempotency replay after the same id advanced to revision 2 returns cached revision 1.
  const idemInitial = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-idem-1',
    revision: 1,
    idempotencyKey: 'contract-idem-key',
    message: { text: 'IDEM FIRST', severity: 'info', ttlMs: 30000 },
  });
  summary.checks.h10IdemInitial =
    idemInitial.result &&
    idemInitial.result.delivered >= 1 &&
    idemInitial.result.id === 'contract-idem-1' &&
    idemInitial.result.revision === 1;
  await waitFor(
    async () => (await messageView()).text === 'IDEM FIRST',
    { timeoutMs: 6000, intervalMs: 100, label: 'idempotency initial message' },
  );
  const idemUpdate = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-idem-1',
    revision: 2,
    message: { text: 'IDEM SECOND', severity: 'info', ttlMs: 30000 },
  });
  summary.checks.h10IdemUpdate =
    idemUpdate.result && idemUpdate.result.delivered >= 1 && idemUpdate.result.revision === 2;
  await waitFor(
    async () => (await messageView()).text === 'IDEM SECOND',
    { timeoutMs: 6000, intervalMs: 100, label: 'idempotency updated message' },
  );
  const notifyBeforeIdemReplay = overlayMessageNotifications().length;
  const idemReplay = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-idem-1',
    revision: 1,
    idempotencyKey: 'contract-idem-key',
    message: { text: 'IDEM FIRST', severity: 'info', ttlMs: 30000 },
  });
  summary.checks.h10IdemReplayCached =
    idemReplay.result &&
    idemReplay.result.delivered >= 1 &&
    idemReplay.result.id === 'contract-idem-1' &&
    idemReplay.result.revision === 1 &&
    idemReplay.result.duplicate === true;
  await sleep(250);
  summary.checks.h10IdemReplayNoNotification =
    overlayMessageNotifications().length === notifyBeforeIdemReplay &&
    (await messageView()).text === 'IDEM SECOND';
  const idemConflict = await controller.call('overlay.show', {
    version: 1,
    id: 'contract-idem-1',
    revision: 1,
    idempotencyKey: 'contract-idem-key',
    message: { text: 'IDEM DIFFERENT PAYLOAD', severity: 'info', ttlMs: 30000 },
  });
  summary.checks.h10IdemConflict =
    idemConflict.error &&
    idemConflict.error.data &&
    idemConflict.error.data.ocuCode === 'overlay/idempotency_conflict';

  // Clear hides model message + reply windows and returns cleared status.
  const clearNotifyBefore = overlayMessageNotifications().length;
  const clearResult = await controller.call('overlay.show', { version: 1, clear: true });
  summary.checks.h10ClearResult =
    clearResult.result &&
    clearResult.result.ok === true &&
    clearResult.result.delivered >= 1 &&
    clearResult.result.version === 1 &&
    !Object.prototype.hasOwnProperty.call(clearResult.result, 'id') &&
    !Object.prototype.hasOwnProperty.call(clearResult.result, 'revision') &&
    !Object.prototype.hasOwnProperty.call(clearResult.result, 'duplicate');
  await waitFor(
    () => overlayMessageNotifications().length > clearNotifyBefore,
    { timeoutMs: 3000, intervalMs: 80, label: 'clear overlay notification' },
  );
  const clearNotify = overlayMessageNotifications().slice(-1)[0];
  summary.checks.h10ClearNotification =
    clearNotify &&
    clearNotify.params &&
    clearNotify.params.clear === true &&
    clearNotify.params.sender === 'model' &&
    clearNotify.params.version === 1 &&
    typeof clearNotify.params.seq === 'number' &&
    clearNotify.params.seq > 0 &&
    !Object.prototype.hasOwnProperty.call(clearNotify.params, 'id') &&
    !Object.prototype.hasOwnProperty.call(clearNotify.params, 'revision');
  const windowVisible = (title) => {
    const info = harness.getWindows([harness.electronInfo.pid]);
    return (info.windows || []).some((window) => window.visible && window.title === title);
  };
  await waitFor(
    async () => {
      const view = await messageView();
      return view.visible === 'false' && !windowVisible('\u6a21\u578b\u6d88\u606f') && !windowVisible('\u56de\u590d\u6a21\u578b');
    },
    { timeoutMs: 8000, intervalMs: 150, label: 'overlay clear hides windows' },
  );
  summary.checks.h10ClearHidesUi = true;

  // ---- H-8: real runtime protection gate via real UI pipe + Electron ----
  const baseCaps = await sessionCapabilities();
  summary.checks.h8CapabilityDeclared =
    startCaps &&
    startCaps.extensions &&
    startCaps.extensions.media &&
    startCaps.extensions.media.images &&
    startCaps.extensions.media.images.tap &&
    startCaps.extensions.media.images.tap.overlayProtectionGate === true &&
    !hasLimitation(baseCaps, 'overlay_exclusion_degraded');

  const failReport = await uiObserver.call('ui.overlayProtection', {
    version: 1,
    seq: 1,
    ok: false,
    surface: 'status_card',
    reason: 'content_protection_failed',
  });
  summary.checks.h8FailureAccepted =
    failReport.result && failReport.result.ok === true && failReport.result.applied === true;
  const degradedCaps = await sessionCapabilities();
  const degradedLim = (degradedCaps.limitations || []).find(
    (entry) => entry && entry.code === 'overlay_exclusion_degraded',
  );
  summary.checks.h8DegradedCapability =
    Boolean(degradedLim) && degradedLim.severity === 'unavailable';
  const gatedPull = await controller.call('images.pull', { kind: 'latest' });
  summary.checks.h8GateBlocksPull =
    gatedPull.error &&
    gatedPull.error.data &&
    gatedPull.error.data.ocuCode === 'images/unavailable' &&
    gatedPull.error.data.details &&
    gatedPull.error.data.details.reason === 'overlay_exclusion_degraded' &&
    gatedPull.error.data.details.surface === 'status_card' &&
    gatedPull.error.data.details.failureReason === 'content_protection_failed';
  // Repeated failure on same connection with same state is ignored as duplicate.
  const duplicateFail = await uiObserver.call('ui.overlayProtection', {
    version: 1,
    seq: 2,
    ok: false,
    surface: 'status_card',
    reason: 'content_protection_failed',
  });
  summary.checks.h8DuplicateReportIgnored =
    duplicateFail.result &&
    duplicateFail.result.ok === true &&
    duplicateFail.result.applied === false &&
    duplicateFail.result.ignored === 'duplicate';

  const recover = await uiObserver.call('ui.overlayProtection', {
    version: 1,
    seq: 3,
    ok: true,
    surface: 'all',
    reason: null,
  });
  summary.checks.h8RecoveryAccepted =
    recover.result && recover.result.ok === true && recover.result.applied === true;
  const recoveredCaps = await sessionCapabilities();
  summary.checks.h8RecoveredCapability =
    !hasLimitation(recoveredCaps, 'overlay_exclusion_degraded');
  const afterRecoverPull = await controller.call('images.pull', { kind: 'latest' });
  summary.checks.h8RecoveryRestoresPull =
    !afterRecoverPull.error &&
    afterRecoverPull.result &&
    afterRecoverPull.result.state === 'ok';

  // Policy persists across session stop/start and appears in a fresh v0.2
  // session.start capability extension while remaining in-memory only.
  const stop1 = await controller.call('session.stop', { commandId: 'overlay-contract-stop-1' });
  if (stop1.error) throw new Error(`session.stop failed: ${JSON.stringify(stop1.error)}`);
  // A controller pipe is bound to its ended session; reconnect a fresh
  // controller to start another session on the same runtime process.
  try {
    controller.socket.end();
    controller.socket.destroy();
  } catch {}
  await sleep(600);
  const controller2 = await createPipeClient(
    endpoint,
    'overlay-contract-controller-2',
    'controller',
    '0.2',
  );
  const start2 = await controller2.call('session.start', { commandId: 'overlay-contract-session-2' });
  if (start2.error) throw new Error(`second session.start failed: ${JSON.stringify(start2.error)}`);
  const caps2 = start2.result && start2.result.capabilities;
  const lim2 =
    caps2 &&
    caps2.extensions &&
    Array.isArray(caps2.extensions.limitations) &&
    caps2.extensions.limitations.find(
      (entry) => entry && entry.code === 'thinking_summary_unavailable',
    );
  summary.checks.h9OffCapabilityOnNewSession =
    Boolean(caps2) &&
    caps2.extensions.overlay.thinkingSummaryPolicy === 'off' &&
    Boolean(lim2) &&
    lim2.severity === 'info';
  await controller2.call('session.stop', { commandId: 'overlay-contract-stop-2' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  for (const client of clients) {
    try {
      client.close();
    } catch {}
  }
  for (const socket of sockets) {
    try {
      socket.end();
    } catch {}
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
fs.writeFileSync(path.join(outDir, 'overlay-contract-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
