// Deterministic overlay reply-click E2E: runtime serve -> Electron UI-only ->
// v0.2 controller -> overlay.show -> CDP click in the real reply panel ->
// runtime notifications/user_reply. No model provider or credentials needed.
//
// Verifies quick ack/text/stop/ignore clicks while each panel is visible, that
// reply forwarding never emits consent/decision notifications, and that
// ignore hides both the message overlay and reply panel. CDP is used only to
// click the explicit reply UI; no model/renderer internals are bypassed.
//
// Usage: node scripts/tests/skydive/overlay-reply.mjs [--out <dir>] [--cdp-port 9333]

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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `overlay-reply-${stamp}`),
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
  name: 'overlay-reply',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});
const summary = { outDir, checks: {}, notifications: [], error: null, passed: false };
let socket = null;
let replyClient = null;
let overlayClient = null;

try {
  await harness.init();
  await harness.startRuntime();
  await harness.startElectron();
  await sleep(2000);

  const endpoint = JSON.parse(
    fs.readFileSync(
      path.join(process.env.LOCALAPPDATA, 'OpenComputerUse', 'runtime', 'endpoint.json'),
      'utf8',
    ),
  );
  socket = net.createConnection(endpoint.pipeName);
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
      } else {
        notifications.push(message);
      }
    }
  });
  await new Promise((resolve, reject) => {
    socket.once('connect', resolve);
    socket.once('error', reject);
  });
  const call = (method, params, timeoutMs = 15000) =>
    new Promise((resolve, reject) => {
      const id = nextId++;
      waiters.set(id, resolve);
      socket.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
      setTimeout(() => {
        if (waiters.delete(id)) reject(new Error(`timeout ${method}`));
      }, timeoutMs).unref();
    });

  await call('hello', {
    token: endpoint.token,
    role: 'controller',
    clientName: 'overlay-reply-test',
    protocolVersion: '0.1',
  });
  await call('initialize', {
    protocolVersion: '2025-03-26',
    capabilities: {
      experimental: { 'io.opencomputeruse/realtime/v1': { specVersion: '0.2' } },
    },
    clientInfo: { name: 'overlay-reply-test', version: '1' },
  });
  await call('session.start', { commandId: 'overlay-reply-session' });

  const showOverlay = async (text) => {
    for (let attempt = 0; attempt < 20; attempt++) {
      const response = await call('overlay.show', {
        version: 1,
        message: { text, severity: 'info', ttlMs: 20000 },
        graphics: [
          {
            kind: 'rect',
            anchor: { kind: 'windowPoint', x: 12000, y: 7000 },
            label: 'reply-box',
          },
        ],
      });
      if (response.error) {
        throw new Error(`overlay.show failed: ${JSON.stringify(response.error)}`);
      }
      if ((response.result.delivered || 0) > 0) {
        return response.result;
      }
      await sleep(250);
    }
    throw new Error('no UI accepted overlay.show');
  };

  const visibleWindowWithTitle = (title) => {
    const info = harness.getWindows([harness.electronInfo.pid]);
    return (info.windows || []).some((window) => window.visible && window.title === title);
  };
  const replyVisibleAndEnabled = async (quick) => {
    await waitFor(
      () =>
        replyClient.evaluate(
          `document.documentElement.dataset.surface === 'llm-message-reply' && Boolean(document.querySelector('#llm-reply-panel')) && !document.querySelector('button[data-quick="${quick}"]').disabled`,
        ),
      { timeoutMs: 10000, intervalMs: 120, label: `ready reply panel (${quick})` },
    );
    // Renderer visibilityState can report hidden when the transparent
    // always-on-top message overlay occludes the reply window. Use the OS
    // window list as the visible-window ground truth.
    await waitFor(() => visibleWindowWithTitle('回复模型'), {
      timeoutMs: 5000,
      intervalMs: 150,
      label: 'visible reply window',
    });
  };
  const waitReplyHidden = async () => {
    await waitFor(
      async () =>
        (await replyClient.evaluate("document.visibilityState === 'hidden'")) &&
        !visibleWindowWithTitle('回复模型'),
      { timeoutMs: 5000, intervalMs: 120, label: 'reply panel hidden' },
    );
  };
  const waitUserReply = (predicate, label) =>
    waitFor(
      () =>
        notifications.find(
          (entry) =>
            entry.method === 'notifications/user_reply' &&
            entry.params &&
            predicate(entry.params),
        ),
      { timeoutMs: 10000, intervalMs: 80, label },
    );
  const validEnvelope = (params, kind) =>
    params.version === 1 &&
    params.kind === kind &&
    params.source === 'overlay' &&
    Number.isInteger(params.seq) &&
    params.seq > 0;

  const firstOverlay = await showOverlay('OCU reply ack E2E');
  summary.checks.overlayDelivered = firstOverlay.delivered >= 1;
  await waitFor(
    async () => {
      const targets = await getTargets(`http://127.0.0.1:${args.cdpPort}`);
      return Boolean(findTarget(targets, 'llm-message-reply.html', 'page'));
    },
    { timeoutMs: 10000, intervalMs: 120, label: 'reply window target' },
  );
  replyClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'llm-message-reply.html',
    type: 'page',
  });
  overlayClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'llm-message-overlay.html',
    type: 'page',
  });
  await replyVisibleAndEnabled('ack');
  summary.checks.replyControlsVisible = await replyClient.evaluate(
    "['ack','ignore','stop','clarify'].every((q) => Boolean(document.querySelector(`button[data-quick=\"${q}\"]`)))",
  );
  await replyClient.evaluate("document.querySelector('button[data-quick=\"ack\"]').click(); 'clicked'");
  const ack = await waitUserReply((p) => p.kind === 'quick' && p.quickReply === 'ack', 'ack reply');
  summary.checks.ackForwarded = validEnvelope(ack.params, 'quick');
  await waitReplyHidden();

  await showOverlay('OCU reply text E2E');
  await replyVisibleAndEnabled('ack');
  await replyClient.evaluate(
    "document.querySelector('#llm-reply-input').value = 'reply text OK'; document.querySelector('#llm-reply-send').click(); 'clicked'",
  );
  const text = await waitUserReply((p) => p.kind === 'text', 'text reply');
  summary.checks.textForwarded = validEnvelope(text.params, 'text') && text.params.text === 'reply text OK';
  await waitReplyHidden();

  await showOverlay('OCU reply stop E2E');
  await replyVisibleAndEnabled('stop');
  await replyClient.evaluate("document.querySelector('button[data-quick=\"stop\"]').click(); 'clicked'");
  const stop = await waitUserReply((p) => p.kind === 'quick' && p.quickReply === 'stop', 'stop reply');
  summary.checks.stopForwarded = validEnvelope(stop.params, 'quick');
  await waitReplyHidden();

  await showOverlay('OCU reply ignore E2E');
  await replyVisibleAndEnabled('ignore');
  await replyClient.evaluate("document.querySelector('button[data-quick=\"ignore\"]').click(); 'clicked'");
  const ignore = await waitUserReply((p) => p.kind === 'quick' && p.quickReply === 'ignore', 'ignore reply');
  summary.checks.ignoreForwarded = validEnvelope(ignore.params, 'quick');
  await waitFor(
    async () =>
      (await replyClient.evaluate("document.visibilityState === 'hidden'")) &&
      (await overlayClient.evaluate("document.visibilityState === 'hidden'")) &&
      !visibleWindowWithTitle('回复模型') &&
      !visibleWindowWithTitle('模型消息'),
    { timeoutMs: 5000, intervalMs: 120, label: 'ignore hides overlay and reply panel' },
  );
  summary.checks.ignoreHidesOverlayAndReply = true;
  summary.checks.noConsentOrDecisionNotifications = !notifications.some((entry) =>
    /consent|decision/i.test(String(entry.method || '')),
  );

  summary.notifications = notifications
    .filter((entry) => String(entry.method || '').includes('user_reply'))
    .map((entry) => ({
      method: entry.method,
      kind: entry.params.kind,
      quickReply: entry.params.quickReply || '',
      text: entry.params.text || '',
      seq: entry.params.seq,
      source: entry.params.source,
    }));

  await call('session.stop', { commandId: 'overlay-reply-stop' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  try {
    replyClient && replyClient.close();
  } catch {}
  try {
    overlayClient && overlayClient.close();
  } catch {}
  try {
    socket && socket.end();
  } catch {}
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  summary.cleanup = {
    electronExited: Boolean(cleanup.electronExited),
    runtimeExited: Boolean(cleanup.runtimeExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
  };
  if (cleanup.error) summary.cleanup.error = cleanup.error;
}

summary.checks.cleanupOk =
  summary.cleanup &&
  summary.cleanup.electronExited &&
  summary.cleanup.runtimeExited &&
  summary.cleanup.endpointAbsent;
const failedChecks = Object.entries(summary.checks)
  .filter(([, ok]) => !ok)
  .map(([key]) => key);
summary.failedChecks = failedChecks;
summary.passed = !summary.error && failedChecks.length === 0;
fs.writeFileSync(path.join(outDir, 'overlay-reply-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
