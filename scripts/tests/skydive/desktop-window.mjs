// Real M-7 desktop-window discovery/rebind E2E (no model provider required):
// runtime serve -> WPF fixture -> desktop observe -> desktopPoint double-click
// -> desktopPoint click on observed fixture button -> new child window
// discovery -> auto observe rebinds to the new window.
//
// Also verifies multi-click sequence produces one WPF double-click event while
// the runtime validates the desktopPoint hit window before dispatch.
//
// Usage: node scripts/tests/skydive/desktop-window.mjs [--out <dir>] [--cdp-port 9333]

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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `desktop-window-${stamp}`),
);
fs.mkdirSync(outDir, { recursive: true });
const stateFile = path.join(outDir, 'fixture-state.json');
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

const fixtureTitle = 'OCU M7 Fixture';
const childTitle = 'OCU M7 Child Window';
const harness = new RealtimeHarness({
  name: 'desktop-window',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle,
  fixtureX: 200,
  fixtureY: 200,
  fixtureWidth: 520,
  fixtureHeight: 360,
  fixtureArgs: ['-StateFile', stateFile, '-ChildTitle', childTitle],
  createProtectedConfig: false,
});
const summary = { outDir, checks: {}, error: null, passed: false };
let socket = null;

try {
  await harness.init();
  await harness.startRuntime();
  const fixture = await harness.startFixture();
  const fixtureHwnd = Number(fixture.window.hwnd);
  summary.fixture = { hwnd: fixtureHwnd, rect: fixture.window.rect };
  await sleep(500);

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
    clientName: 'desktop-window-test',
    protocolVersion: '0.1',
  });
  await call('initialize', {
    protocolVersion: '2025-03-26',
    capabilities: {
      experimental: { 'io.opencomputeruse/realtime/v1': { specVersion: '0.2' } },
    },
    clientInfo: { name: 'desktop-window-test', version: '1' },
  });
  await call('session.start', { commandId: 'desktop-window-session' });

  // Window observation supplies element frames relative to the fixture window.
  const windowObs = await call('observe', {
    windowId: fixtureHwnd,
    maxElements: 200,
    textLimit: 500,
  });
  if (windowObs.error) throw new Error(`window observe: ${JSON.stringify(windowObs.error)}`);
  const openButton = (windowObs.result.elements || []).find(
    (element) => element.automationId === 'openWindowButton',
  );
  if (!openButton) throw new Error('openWindowButton missing from fixture observation');
  summary.openButton = openButton;

  // A fresh desktop observation must be the latest snapshot for desktopPoint.
  const desktopObs = await call('observe', {
    scope: 'desktop',
    maxElements: 256,
    textLimit: 500,
  });
  if (desktopObs.error) throw new Error(`desktop observe: ${JSON.stringify(desktopObs.error)}`);
  const desktopSnapshot = desktopObs.result;
  const fixtureWindow = (desktopSnapshot.windows || []).find(
    (window) => Number(window.windowId) === fixtureHwnd,
  );
  if (!fixtureWindow) throw new Error('fixture window missing from desktop observation');
  summary.desktop = {
    snapshotId: desktopSnapshot.snapshotId,
    foregroundWindowId: desktopSnapshot.foregroundWindow
      ? desktopSnapshot.foregroundWindow.windowId
      : null,
    fixture: fixtureWindow,
    elements: (desktopSnapshot.elements || []).length,
    limitations: desktopSnapshot.limitations || [],
  };

  // Double-click an empty client area of the observed fixture window.
  const doubleX = Math.round(fixtureWindow.bounds.x + 40);
  const doubleY = Math.round(fixtureWindow.bounds.y + fixtureWindow.bounds.height - 35);
  const doubleResult = await runAction('desktop-dblclick', {
    type: 'click',
    target: {
      kind: 'desktopPoint',
      snapshotId: desktopSnapshot.snapshotId,
      x: doubleX,
      y: doubleY,
    },
    params: { method: 'auto', button: 'left', clickCount: 2, waitForWindowMs: 0 },
  });
  summary.doubleClick = { x: doubleX, y: doubleY, result: doubleResult };
  summary.checks.doubleClickDelivered =
    doubleResult.status === 'ok' && doubleResult.delivery === 'delivered';
  await sleep(500);
  const stateAfterDouble = JSON.parse(fs.readFileSync(stateFile, 'utf8').replace(/^\uFEFF/, ''));
  summary.stateAfterDouble = stateAfterDouble;
  summary.checks.doubleClickObserved =
    Number(stateAfterDouble.doubleClicks) >= 1 && Number(stateAfterDouble.verifyClicks) === 0;

  // Additive M-7 hover: move the pointer onto the observed hover target and
  // dwell; WPF records the MouseEnter without any button press.
  const hoverTarget = (windowObs.result.elements || []).find(
    (element) => element.automationId === 'hoverTarget',
  );
  const dragTarget = (windowObs.result.elements || []).find(
    (element) => element.automationId === 'dragTarget',
  );
  if (!hoverTarget) throw new Error('hoverTarget missing from fixture observation');
  if (!dragTarget) throw new Error('dragTarget missing from fixture observation');
  summary.hoverTarget = hoverTarget;
  summary.dragTarget = dragTarget;
  const hoverX = Math.round(
    fixtureWindow.bounds.x + hoverTarget.frame.x + hoverTarget.frame.width / 2,
  );
  const hoverY = Math.round(
    fixtureWindow.bounds.y + hoverTarget.frame.y + hoverTarget.frame.height / 2,
  );
  // Additive desktop move: glide to the drag target at a bounded speed
  // without pressing a button, then approach the hover target at a different
  // speed so both moves cover real distance.
  const approachX = Math.round(
    fixtureWindow.bounds.x + dragTarget.frame.x + dragTarget.frame.width / 2,
  );
  const approachY = Math.round(
    fixtureWindow.bounds.y + dragTarget.frame.y + dragTarget.frame.height / 2,
  );
  const moveResult = await runAction('desktop-move', {
    type: 'move',
    target: {
      kind: 'desktopPoint',
      snapshotId: desktopSnapshot.snapshotId,
      x: approachX,
      y: approachY,
    },
    params: { method: 'auto', speedPxPerSec: 900 },
  });
  summary.move = { x: approachX, y: approachY, result: moveResult };
  summary.checks.moveDelivered =
    moveResult.status === 'ok' && moveResult.delivery === 'delivered';
  const hoverResult = await runAction('desktop-hover', {
    type: 'hover',
    target: {
      kind: 'desktopPoint',
      snapshotId: desktopSnapshot.snapshotId,
      x: hoverX,
      y: hoverY,
    },
    params: { method: 'auto', durationMs: 350, speedPxPerSec: 1200 },
  });
  summary.hover = { x: hoverX, y: hoverY, result: hoverResult };
  await sleep(500);
  const stateAfterHover = JSON.parse(fs.readFileSync(stateFile, 'utf8').replace(/^\uFEFF/, ''));
  summary.stateAfterHover = stateAfterHover;
  summary.checks.hoverDelivered =
    hoverResult.status === 'ok' && hoverResult.delivery === 'delivered';
  summary.checks.hoverObserved =
    Number(stateAfterHover.hoverEnters) >= 1 && stateAfterHover.lastEvent === 'hover_enter';

  // Additive M-7 drag: press on the observed drag target, move to a second
  // observed point in the same fixture window, then release.
  const dragStartX = Math.round(
    fixtureWindow.bounds.x + dragTarget.frame.x + dragTarget.frame.width / 2,
  );
  const dragStartY = Math.round(
    fixtureWindow.bounds.y + dragTarget.frame.y + dragTarget.frame.height / 2,
  );
  const dragEndX = dragStartX + 150;
  const dragEndY = dragStartY;
  const dragResult = await runAction('desktop-drag', {
    type: 'drag',
    target: {
      kind: 'desktopPoint',
      snapshotId: desktopSnapshot.snapshotId,
      x: dragStartX,
      y: dragStartY,
    },
    params: {
      method: 'auto',
      button: 'left',
      toX: dragEndX,
      toY: dragEndY,
      durationMs: 300,
    },
  });
  summary.drag = { startX: dragStartX, startY: dragStartY, endX: dragEndX, endY: dragEndY, result: dragResult };
  await sleep(800);
  const stateAfterDrag = JSON.parse(fs.readFileSync(stateFile, 'utf8').replace(/^\uFEFF/, ''));
  summary.stateAfterDrag = stateAfterDrag;
  const dragDx =
    stateAfterDrag.lastDragEnd && stateAfterDrag.lastDragStart
      ? Number(stateAfterDrag.lastDragEnd.x) - Number(stateAfterDrag.lastDragStart.x)
      : 0;
  summary.checks.dragDelivered =
    dragResult.status === 'ok' && dragResult.delivery === 'delivered';
  summary.checks.dragObserved =
    Number(stateAfterDrag.dragStarts) >= 1 &&
    Number(stateAfterDrag.dragCompletes) >= 1 &&
    Number(stateAfterDrag.dragMoves) >= 2 &&
    dragDx >= 90 &&
    stateAfterDrag.lastEvent === 'drag_completed';

  // Click the observed fixture button to open a new child window and wait for
  // bounded window discovery. Element frames are window-local; add observed
  // window bounds to map to absolute desktop coordinates.
  const openX = Math.round(
    fixtureWindow.bounds.x + openButton.frame.x + openButton.frame.width / 2,
  );
  const openY = Math.round(
    fixtureWindow.bounds.y + openButton.frame.y + openButton.frame.height / 2,
  );
  const openResult = await runAction('desktop-open-window', {
    type: 'click',
    target: {
      kind: 'desktopPoint',
      snapshotId: desktopSnapshot.snapshotId,
      x: openX,
      y: openY,
    },
    params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 12000 },
  });
  summary.openWindow = { x: openX, y: openY, result: openResult };
  const discovery = openResult.windowDiscovery || {};
  summary.checks.openClickDelivered =
    openResult.status === 'ok' && openResult.delivery === 'delivered';
  summary.checks.windowDiscovered =
    discovery.status === 'window_found' &&
    discovery.windowFound === true &&
    discovery.newWindow === true &&
    Number(discovery.windowId) > 0;
  summary.checks.windowTitle = String(discovery.windowTitle || '').includes(childTitle);

  await sleep(500);
  const autoObs = await call('observe', { scope: 'auto', maxElements: 200, textLimit: 500 });
  if (autoObs.error) throw new Error(`auto observe: ${JSON.stringify(autoObs.error)}`);
  const autoSnapshot = autoObs.result;
  summary.autoObserve = {
    snapshotId: autoSnapshot.snapshotId,
    scope: autoSnapshot.scope,
    windowId: autoSnapshot.windowId,
    binding: autoSnapshot.binding,
    elements: (autoSnapshot.elements || []).length,
    text: (autoSnapshot.text || '').slice(0, 500),
  };
  summary.checks.rebound =
    autoSnapshot.scope === 'window' &&
    Number(autoSnapshot.windowId) === Number(discovery.windowId) &&
    autoSnapshot.binding &&
    autoSnapshot.binding.source === 'desktop_discovery';
  summary.checks.boundWindowHasElements = (autoSnapshot.elements || []).length > 0;
  const stateAfterOpen = JSON.parse(fs.readFileSync(stateFile, 'utf8').replace(/^\uFEFF/, ''));
  summary.stateAfterOpen = stateAfterOpen;
  summary.checks.openClickRecorded =
    Number(stateAfterOpen.openClicks) >= 1 && stateAfterOpen.lastEvent === 'open_window_click';

  await call('session.stop', { commandId: 'desktop-window-stop' }).catch(() => {});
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
fs.writeFileSync(path.join(outDir, 'desktop-window-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
