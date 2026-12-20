// Real M-6 modifier-chord E2E (no model provider required):
// runtime serve -> WPF fixture holding foreground -> press_key ctrl+a,
// ctrl+shift+e and ctrl+alt+k -> fixture records the delivered chord and the
// matching safe chord.
//
// ctrl+alt+e is intentionally not used here: on this environment the
// preinstalled Everything global hotkey steals foreground focus after the
// chord is delivered, so the runtime reports ok/delivered with
// foregroundChanged=true and a foreground_changed_after_chord_delivery
// limitation instead of claiming the target kept focus. That environmental
// limitation is recorded in the design docs.
//
// Usage: node scripts/tests/skydive/chord-action.mjs [--out <dir>] [--cdp-port 9334]

import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');

function parseArgs(argv) {
  const out = { out: '', cdpPort: 9334 };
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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `chord-action-${stamp}`),
);
fs.mkdirSync(outDir, { recursive: true });
const stateFile = path.join(outDir, 'fixture-state.json');
const chordFile = path.join(outDir, 'fixture-chord.txt');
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

const fixtureTitle = 'OCU M6 Chord Fixture';
const harness = new RealtimeHarness({
  name: 'chord-action',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle,
  fixtureX: 220,
  fixtureY: 220,
  fixtureWidth: 520,
  fixtureHeight: 420,
  fixtureArgs: [
    '-StateFile',
    stateFile,
    '-ChordOutFile',
    chordFile,
    '-ChordSpec',
    'ctrl+alt+k',
    '-HoldForeground',
  ],
  createProtectedConfig: false,
});
const summary = { outDir, checks: {}, chords: {}, error: null, passed: false };
let socket = null;

const readState = () =>
  JSON.parse(fs.readFileSync(stateFile, 'utf8').replace(/^\uFEFF/, ''));

try {
  await harness.init();
  await harness.startRuntime();
  const fixture = await harness.startFixture();
  const fixtureHwnd = Number(fixture.window.hwnd);
  summary.fixture = { hwnd: fixtureHwnd, rect: fixture.window.rect };
  await sleep(700);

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
  const call = (method, params, timeoutMs = 20000) =>
    new Promise((resolve, reject) => {
      const id = nextId++;
      waiters.set(id, resolve);
      socket.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
      setTimeout(() => {
        if (waiters.delete(id)) reject(new Error(`timeout ${method}`));
      }, timeoutMs).unref();
    });
  const waitAction = async (streamId) => {
    for (let attempt = 0; attempt < 180; attempt++) {
      const found = notifications.find(
        (entry) =>
          entry.method === 'notifications/action.result' &&
          entry.params &&
          entry.params.streamId === streamId,
      );
      if (found) return found.params;
      await sleep(150);
    }
    throw new Error(`timeout waiting for action ${streamId}`);
  };
  const runAction = async (streamId, action) => {
    const line = `${JSON.stringify(action)}\n`;
    const append = await call('actions.append', {
      streamId,
      appendSeq: 0,
      delta: line,
    });
    if (append.error) throw new Error(`actions.append ${streamId}: ${JSON.stringify(append.error)}`);
    const finish = await call('actions.finish', { streamId, finalAppendSeq: 0 });
    if (finish.error) throw new Error(`actions.finish ${streamId}: ${JSON.stringify(finish.error)}`);
    return waitAction(streamId);
  };

  await call('hello', {
    token: endpoint.token,
    role: 'controller',
    clientName: 'chord-action-test',
    protocolVersion: '0.1',
  });
  await call('initialize', {
    protocolVersion: '2025-03-26',
    capabilities: {
      experimental: { 'io.opencomputeruse/realtime/v1': { specVersion: '0.2' } },
    },
    clientInfo: { name: 'chord-action-test', version: '1' },
  });
  await call('session.start', { commandId: 'chord-action-session' });

  const windowObs = await call('observe', {
    windowId: fixtureHwnd,
    maxElements: 200,
    textLimit: 500,
  });
  if (windowObs.error) throw new Error(`window observe: ${JSON.stringify(windowObs.error)}`);
  const snapshotId = windowObs.result.snapshotId;
  const editTarget = (windowObs.result.elements || []).find(
    (element) => element.automationId === 'editTarget',
  );
  if (!editTarget) throw new Error('editTarget missing from fixture observation');
  summary.editTarget = editTarget;

  const chords = ['ctrl+a', 'ctrl+shift+e', 'ctrl+alt+k'];
  for (const [index, chord] of chords.entries()) {
    const streamId = `chord-${index}`;
    const result = await runAction(streamId, {
      type: 'press_key',
      target: {
        kind: 'element',
        snapshotId,
        elementIndex: editTarget.index,
      },
      params: { method: 'auto', key: chord },
    });
    await sleep(400);
    const state = readState();
    summary.chords[chord] = {
      result,
      delivered: result.status === 'ok' && result.delivery === 'delivered',
      lastChord: state.lastChord,
      chordCount: Number(state.chordCount),
      lastEvent: state.lastEvent,
    };
    summary.checks[`delivered_${chord.replace(/\+/g, '_')}`] =
      result.status === 'ok' && result.delivery === 'delivered';
    summary.checks[`observed_${chord.replace(/\+/g, '_')}`] = state.lastChord === chord;
  }
  const finalState = readState();
  summary.finalState = finalState;
  summary.chordFile = fs.existsSync(chordFile)
    ? fs.readFileSync(chordFile, 'utf8').replace(/^\uFEFF/, '')
    : null;
  summary.checks.safeChordMatched =
    Number(finalState.chordCount) === 1 &&
    finalState.lastChord === 'ctrl+alt+k' &&
    finalState.lastEvent === 'chord_match' &&
    summary.chordFile === 'ctrl+alt+k';
  summary.checks.foregroundHeld = finalState.title === fixtureTitle;

  await call('session.stop', { commandId: 'chord-action-stop' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  try {
    socket && socket.end();
  } catch {}
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  summary.cleanup = {
    runtimeExited: Boolean(cleanup.runtimeExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
    fixtureExited: Boolean(cleanup.fixtureExited),
    remainingHelperPids: cleanup.remainingHelperPids || [],
    remainingNewProcesses: cleanup.remainingNewProcesses || [],
  };
  if (cleanup.error) summary.cleanup.error = cleanup.error;
}

summary.checks.cleanupOk =
  summary.cleanup &&
  summary.cleanup.runtimeExited &&
  summary.cleanup.endpointAbsent &&
  summary.cleanup.fixtureExited &&
  (summary.cleanup.remainingHelperPids || []).length === 0 &&
  (summary.cleanup.remainingNewProcesses || []).length === 0;
const failedChecks = Object.entries(summary.checks)
  .filter(([, ok]) => !ok)
  .map(([key]) => key);
summary.failedChecks = failedChecks;
summary.passed = !summary.error && failedChecks.length === 0;
fs.writeFileSync(path.join(outDir, 'chord-action-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
