// Real WGC image-tap pixel exclusion check for own Electron overlays.
// Starts runtime + Electron UI-only + full-screen WPF white fixture, starts
// primaryMonitor capture, configures the image tap, captures a baseline JPEG,
// then shows the real H-9 status overlay, H-10 message overlay + reply panel,
// the status card and the capture indicator, capturing fresh image-tap frames.
// The image regions under each own surface must remain identical to the bright
// fixture baseline (i.e. the surface never enters helper WGC frames).
//
// Usage: node scripts/tests/skydive/overlay-exclusion.mjs [--out <dir>] [--cdp-port 9333]

import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');
const COMPARE_SCRIPT = path.join(SCRIPT_DIR, 'windows', 'compare-jpeg-region.ps1');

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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `overlay-exclusion-${stamp}`),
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

// Window DIPs chosen so the fixture covers every own overlay position on the
// primary display (top-center overlays, top-right status card, bottom-center
// reply panel and bottom-right indicator) at common Windows scale factors
// (tested on 150% scaling).
const FIXTURE = { x: 0, y: 0, width: 1700, height: 1100 };

const harness = new RealtimeHarness({
  name: 'overlay-exclusion',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle: 'OCU Exclusion Probe',
  fixtureX: FIXTURE.x,
  fixtureY: FIXTURE.y,
  fixtureWidth: FIXTURE.width,
  fixtureHeight: FIXTURE.height,
  fixtureArgs: ['-StateFile', path.join(outDir, 'fixture-state.json')],
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});
const summary = { outDir, checks: {}, error: null, passed: false };
let socket = null;

try {
  await harness.init();
  await harness.startRuntime();
  await harness.startElectron();
  await sleep(2000);

  const dialogDriver = harness.spawnDialogDriver({
    stateFile: path.join(outDir, 'consent.json'),
    keys: '+{TAB}{ENTER}',
    holdMs: 400,
    timeoutMs: 25000,
  });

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
      }
    }
  });
  await new Promise((resolve, reject) => {
    socket.once('connect', resolve);
    socket.once('error', reject);
  });
  const call = (method, params, timeoutMs = 30000) =>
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
    clientName: 'overlay-exclusion-test',
    protocolVersion: '0.1',
  });
  await call('initialize', {
    protocolVersion: '2025-03-26',
    capabilities: {
      experimental: { 'io.opencomputeruse/realtime/v1': { specVersion: '0.2' } },
    },
    clientInfo: { name: 'overlay-exclusion-test', version: '1' },
  });
  await call('session.start', { commandId: 'overlay-exclusion-session' });
  const start = await call('media.start', {
    commandId: 'overlay-exclusion-media',
    scope: { kind: 'primaryMonitor' },
  }, 45000);
  if (start.error) throw new Error(`media.start failed: ${JSON.stringify(start.error)}`);
  const dialog = await dialogDriver.done;
  summary.checks.consentDriverExitZero = dialog.code === 0;

  const fixture = await harness.startFixture();
  await sleep(800);
  const configure = await call('media.configure', {
    scalePercent: 50,
    maxFps: 5,
    buffer: { bufferMinFps: 2 },
  });
  if (configure.error) throw new Error(`media.configure failed: ${JSON.stringify(configure.error)}`);
  summary.configure = {
    appliedToCapture: Boolean(configure.result && configure.result.appliedToCapture),
    limitations: (configure.result && configure.result.limitations) || [],
  };
  summary.checks.configureApplied = summary.configure.appliedToCapture === true;

  const pullFresh = async (previousFrameId) => {
    for (let attempt = 0; attempt < 30; attempt++) {
      const response = await call('images.pull', { kind: 'latest' });
      if (response.error) throw new Error(`images.pull failed: ${JSON.stringify(response.error)}`);
      const frame = ((response.result && response.result.frames) || [])[0];
      if (frame && frame.frameId !== previousFrameId) return frame;
      await sleep(150);
    }
    throw new Error('no fresh image frame');
  };
  const saveFrame = (name, frame) => {
    const file = path.join(outDir, name);
    const bytes = Buffer.from(frame.data, 'base64');
    fs.writeFileSync(file, bytes);
    const meta = { ...frame };
    delete meta.data;
    return { file, meta, bytes: bytes.length };
  };
  const compare = (before, during, rect) => {
    const result = spawnSync(
      'powershell.exe',
      [
        '-NoProfile',
        '-ExecutionPolicy',
        'Bypass',
        '-File',
        COMPARE_SCRIPT,
        before,
        during,
        ...rect.map(String),
      ],
      { encoding: 'utf8', windowsHide: true, timeout: 20000 },
    );
    if (result.status !== 0) {
      throw new Error(`compare region failed: ${String(result.stderr || '').slice(0, 400)}`);
    }
    return JSON.parse(String(result.stdout || '').trim());
  };

  const beforeFrame = await pullFresh(-1);
  const before = saveFrame('before.jpg', beforeFrame);
  const baseMeta = before.meta;
  const scaleX = Number(baseMeta.imageWidth) / Math.max(1, Number(baseMeta.sourceWidth));
  const scaleY = Number(baseMeta.imageHeight) / Math.max(1, Number(baseMeta.sourceHeight));
  const monitorLeft = Number(baseMeta.monitorLeft) || 0;
  const monitorTop = Number(baseMeta.monitorTop) || 0;
  const mapRect = (screenRect) => [
    Math.round((screenRect[0] - monitorLeft) * scaleX),
    Math.round((screenRect[1] - monitorTop) * scaleY),
    Math.round((screenRect[2] - monitorLeft) * scaleX),
    Math.round((screenRect[3] - monitorTop) * scaleY),
  ];
  const containsRect = (outer, inner) =>
    inner[0] >= outer[0] && inner[1] >= outer[1] && inner[2] <= outer[2] && inner[3] <= outer[3];
  const visibleWindowWithTitle = (title) => {
    const info = harness.getWindows([harness.electronInfo.pid]);
    return (info.windows || []).some((window) => window.visible && window.title === title);
  };
  const windowClientMetrics = async (match) => {
    const client = await CdpClient.connect({
      baseUrl: `http://127.0.0.1:${args.cdpPort}`,
      match,
      type: 'page',
    });
    try {
      return JSON.parse(
        await client.evaluate(
          'JSON.stringify({sx:window.screenX,sy:window.screenY,iw:window.innerWidth,ih:window.innerHeight,dpr:devicePixelRatio})',
        ),
      );
    } finally {
      client.close();
    }
  };
  const clientRectToScreen = (metrics) => [
    Math.round(metrics.sx * metrics.dpr) + 4,
    Math.round(metrics.sy * metrics.dpr) + 4,
    Math.round((metrics.sx + metrics.iw) * metrics.dpr) - 4,
    Math.round((metrics.sy + metrics.ih) * metrics.dpr) - 4,
  ];

  const fixtureRect = fixture.window.rect;
  const fixtureRectScreen = [
    fixtureRect.x + 4,
    fixtureRect.y + 4,
    fixtureRect.x + fixtureRect.width - 4,
    fixtureRect.y + fixtureRect.height - 4,
  ];
  // Bounded bright sample inside the fixture (never the whole full-screen
  // window) so the per-pixel JPEG comparison stays fast.
  const fixtureSampleScreen = [
    fixtureRect.x + 20,
    fixtureRect.y + 20,
    Math.round(fixtureRect.x + fixtureRect.width * 0.35),
    fixtureRect.y + 240,
  ];
  const fixtureSampleImage = mapRect(fixtureSampleScreen);
  const beforeFixture = compare(before.file, before.file, fixtureSampleImage);
  summary.baseline = {
    frame: before.meta,
    bytes: before.bytes,
    fixtureRectScreen,
    fixtureSampleScreen,
    fixtureSampleImage,
    beforeFixture,
  };
  summary.checks.beforeFixtureBright = beforeFixture.avgLumaBefore > 190;

  // H-9 status overlay.
  const statusShow = await call('overlay.status', {
    version: 1,
    phase: 'thinking',
    thinkingSummary: 'pixel exclusion probe',
    updatedAt: new Date().toISOString(),
  });
  if (statusShow.error) throw new Error(`overlay.status failed: ${JSON.stringify(statusShow.error)}`);
  await waitFor(
    async () => {
      const targets = await getTargets(`http://127.0.0.1:${args.cdpPort}`);
      if (!findTarget(targets, 'llm-status-overlay.html', 'page')) return false;
      const client = await CdpClient.connect({
        baseUrl: `http://127.0.0.1:${args.cdpPort}`,
        match: 'llm-status-overlay.html',
        type: 'page',
      });
      try {
        return await client.evaluate(
          "document.documentElement.dataset.surface === 'llm-status-overlay' && document.visibilityState === 'visible' && document.body.innerText.includes('\\u601d\\u8003\\u4e2d')",
        );
      } finally {
        client.close();
      }
    },
    { timeoutMs: 10000, intervalMs: 150, label: 'status overlay visible' },
  );
  const statusMetricsClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'llm-status-overlay.html',
    type: 'page',
  });
  let statusWindow;
  try {
    statusWindow = JSON.parse(
      await statusMetricsClient.evaluate(
        'JSON.stringify({sx:window.screenX,sy:window.screenY,iw:window.innerWidth,ih:window.innerHeight,dpr:devicePixelRatio})',
      ),
    );
  } finally {
    statusMetricsClient.close();
  }
  await sleep(700);
  const statusFrame = await pullFresh(beforeFrame.frameId);
  const statusJpg = saveFrame('status.jpg', statusFrame);
  const statusRectScreen = [
    Math.round(statusWindow.sx * statusWindow.dpr) + 4,
    Math.round(statusWindow.sy * statusWindow.dpr) + 4,
    Math.round((statusWindow.sx + statusWindow.iw) * statusWindow.dpr) - 4,
    Math.round((statusWindow.sy + statusWindow.ih) * statusWindow.dpr) - 4,
  ];
  const statusRectImage = mapRect(statusRectScreen);
  const statusRegion = compare(before.file, statusJpg.file, statusRectImage);
  const statusFixture = compare(before.file, statusJpg.file, fixtureSampleImage);
  summary.checks.statusOverlayInsideFixture = containsRect(fixtureRectScreen, statusRectScreen);
  summary.checks.statusOverlayRegionUnchanged =
    statusRegion.avgChannelDiff < 2.5 &&
    statusRegion.changedPct < 1.0 &&
    Math.abs(statusRegion.avgLumaDuring - statusRegion.avgLumaBefore) < 2.5 &&
    statusRegion.avgLumaDuring > 170;
  summary.checks.fixtureStillBrightDuringStatus =
    statusFixture.avgLumaDuring > 190 && statusFixture.avgChannelDiff < 2.5;
  summary.status = {
    frame: statusJpg.meta,
    bytes: statusJpg.bytes,
    window: statusWindow,
    rectScreen: statusRectScreen,
    rectImage: statusRectImage,
    region: statusRegion,
    fixture: statusFixture,
  };

  await call('overlay.status', {
    version: 1,
    phase: 'closed',
    updatedAt: new Date().toISOString(),
  });
  await sleep(500);

  // H-10 message overlay.
  const messageShow = await call('overlay.show', {
    version: 1,
    message: {
      text: 'pixel exclusion message overlay visible',
      severity: 'info',
      ttlMs: 20000,
    },
  });
  if (messageShow.error) throw new Error(`overlay.show failed: ${JSON.stringify(messageShow.error)}`);
  await waitFor(
    async () => {
      const targets = await getTargets(`http://127.0.0.1:${args.cdpPort}`);
      if (!findTarget(targets, 'llm-message-overlay.html', 'page')) return false;
      const client = await CdpClient.connect({
        baseUrl: `http://127.0.0.1:${args.cdpPort}`,
        match: 'llm-message-overlay.html',
        type: 'page',
      });
      try {
        return await client.evaluate(
          "document.documentElement.dataset.surface === 'llm-message-overlay' && document.visibilityState === 'visible' && document.querySelector('#llm-message-root').dataset.visible === 'true'",
        );
      } finally {
        client.close();
      }
    },
    { timeoutMs: 10000, intervalMs: 150, label: 'message overlay visible' },
  );
  const messageClient = await CdpClient.connect({
    baseUrl: `http://127.0.0.1:${args.cdpPort}`,
    match: 'llm-message-overlay.html',
    type: 'page',
  });
  let messageWindow;
  try {
    messageWindow = JSON.parse(
      await messageClient.evaluate(
        "JSON.stringify((()=>{const r=document.querySelector('#llm-message-bubble').getBoundingClientRect();return {sx:window.screenX,sy:window.screenY,dpr:devicePixelRatio,left:r.left,top:r.top,right:r.right,bottom:r.bottom};})())",
      ),
    );
  } finally {
    messageClient.close();
  }
  // The explicit reply panel is shown together with the message overlay.
  // Renderer visibilityState can report hidden under the transparent overlay,
  // so use the OS window list as visibility ground truth.
  await waitFor(() => visibleWindowWithTitle('回复模型'), {
    timeoutMs: 10000,
    intervalMs: 250,
    label: 'visible reply window',
  });
  const replyWindow = await windowClientMetrics('llm-message-reply.html');
  await sleep(700);
  const messageFrame = await pullFresh(statusFrame.frameId);
  const messageJpg = saveFrame('message.jpg', messageFrame);
  const messageRectScreen = [
    Math.round((messageWindow.sx + messageWindow.left) * messageWindow.dpr) + 4,
    Math.round((messageWindow.sy + messageWindow.top) * messageWindow.dpr) + 4,
    Math.round((messageWindow.sx + messageWindow.right) * messageWindow.dpr) - 4,
    Math.round((messageWindow.sy + messageWindow.bottom) * messageWindow.dpr) - 4,
  ];
  const messageRectImage = mapRect(messageRectScreen);
  const messageRegion = compare(before.file, messageJpg.file, messageRectImage);
  const messageFixture = compare(before.file, messageJpg.file, fixtureSampleImage);
  summary.checks.messageOverlayInsideFixture = containsRect(fixtureRectScreen, messageRectScreen);
  summary.checks.messageOverlayRegionUnchanged =
    messageRegion.avgChannelDiff < 2.5 &&
    messageRegion.changedPct < 1.0 &&
    Math.abs(messageRegion.avgLumaDuring - messageRegion.avgLumaBefore) < 2.5 &&
    messageRegion.avgLumaDuring > 150;
  summary.checks.fixtureStillBrightDuringMessage =
    messageFixture.avgLumaDuring > 190 && messageFixture.avgChannelDiff < 2.5;
  summary.message = {
    frame: messageJpg.meta,
    bytes: messageJpg.bytes,
    window: messageWindow,
    rectScreen: messageRectScreen,
    rectImage: messageRectImage,
    region: messageRegion,
    fixture: messageFixture,
  };

  // Reply panel sampled from the same frame (both windows are visible then).
  const replyRectScreen = clientRectToScreen(replyWindow);
  const replyRectImage = mapRect(replyRectScreen);
  const replyRegion = compare(before.file, messageJpg.file, replyRectImage);
  summary.checks.replyOverlayInsideFixture = containsRect(fixtureRectScreen, replyRectScreen);
  summary.checks.replyOverlayRegionUnchanged =
    replyRegion.avgChannelDiff < 2.5 &&
    replyRegion.changedPct < 1.0 &&
    Math.abs(replyRegion.avgLumaDuring - replyRegion.avgLumaBefore) < 2.5 &&
    replyRegion.avgLumaDuring > 170;
  summary.reply = {
    window: replyWindow,
    rectScreen: replyRectScreen,
    rectImage: replyRectImage,
    region: replyRegion,
  };

  await call('overlay.show', { version: 1, clear: true }).catch(() => {});
  await sleep(500);

  // Status card (top-right): shown through the renderer's real toggle button
  // (the same IPC path as a user click) and sampled while visible.
  const waitStatusCardToggle = (pressed) =>
    waitFor(
      () =>
        harness.client.evaluate(
          `(() => { const b = document.querySelector('#status-card-toggle'); return Boolean(b) && !b.disabled && b.getAttribute('aria-pressed') === '${pressed}'; })()`,
        ),
      { timeoutMs: 5000, intervalMs: 150, label: `status card toggle pressed=${pressed}` },
    );
  await waitStatusCardToggle('false');
  await harness.client.evaluate(
    "(() => { const b = document.querySelector('#status-card-toggle'); if (!b) throw new Error('missing status card toggle'); b.click(); return 'clicked'; })()",
  );
  await waitFor(() => visibleWindowWithTitle('Skydive 状态卡片'), {
    timeoutMs: 8000,
    intervalMs: 200,
    label: 'visible status card',
  });
  const cardStatus = JSON.parse(
    await harness.client.evaluate(
      '(async () => JSON.stringify(await globalThis.skydiveHost.getStatusCard()))()',
    ),
  );
  summary.checks.statusCardExclusionReady =
    cardStatus.visible === true && cardStatus.exclusionStatus === 'ready';
  const cardWindow = await windowClientMetrics('card/status-card.html');
  await sleep(700);
  const cardFrame = await pullFresh(messageFrame.frameId);
  const cardJpg = saveFrame('status-card.jpg', cardFrame);
  const cardRectScreen = clientRectToScreen(cardWindow);
  const cardRectImage = mapRect(cardRectScreen);
  const cardRegion = compare(before.file, cardJpg.file, cardRectImage);
  const cardFixture = compare(before.file, cardJpg.file, fixtureSampleImage);
  summary.checks.statusCardInsideFixture = containsRect(fixtureRectScreen, cardRectScreen);
  summary.checks.statusCardRegionUnchanged =
    cardRegion.avgChannelDiff < 2.5 &&
    cardRegion.changedPct < 1.0 &&
    Math.abs(cardRegion.avgLumaDuring - cardRegion.avgLumaBefore) < 2.5 &&
    cardRegion.avgLumaDuring > 170;
  summary.checks.fixtureStillBrightDuringStatusCard =
    cardFixture.avgLumaDuring > 190 && cardFixture.avgChannelDiff < 2.5;
  summary.statusCard = {
    status: cardStatus,
    frame: cardJpg.meta,
    bytes: cardJpg.bytes,
    window: cardWindow,
    rectScreen: cardRectScreen,
    rectImage: cardRectImage,
    region: cardRegion,
    fixture: cardFixture,
  };
  await waitStatusCardToggle('true');
  await harness.client.evaluate(
    "(() => { const b = document.querySelector('#status-card-toggle'); if (!b) throw new Error('missing status card toggle'); b.click(); return 'clicked'; })()",
  );
  await waitFor(() => !visibleWindowWithTitle('Skydive 状态卡片'), {
    timeoutMs: 5000,
    intervalMs: 150,
    label: 'status card hidden',
  });

  // The capture indicator is visible for the whole capture, so it is already
  // in the baseline: its region must show the bright fixture, never the dark
  // indicator itself.
  const indicatorWindow = (harness.getWindows([harness.electronInfo.pid]).windows || []).find(
    (window) => window.visible && window.title === '正在采集主显示器',
  );
  summary.checks.indicatorWindowVisible = Boolean(indicatorWindow);
  if (indicatorWindow) {
    const indicatorRectScreen = [
      indicatorWindow.rect.x + 4,
      indicatorWindow.rect.y + 4,
      indicatorWindow.rect.x + indicatorWindow.rect.width - 4,
      indicatorWindow.rect.y + indicatorWindow.rect.height - 4,
    ];
    const indicatorRectImage = mapRect(indicatorRectScreen);
    const indicatorRegion = compare(before.file, before.file, indicatorRectImage);
    summary.checks.indicatorInsideFixture = containsRect(fixtureRectScreen, indicatorRectScreen);
    summary.checks.indicatorExcludedFromImageTap =
      indicatorRegion.avgLumaBefore > 190 && indicatorRegion.darkPctDuring < 5;
    summary.indicator = {
      window: indicatorWindow,
      rectScreen: indicatorRectScreen,
      rectImage: indicatorRectImage,
      region: indicatorRegion,
    };
  } else {
    summary.checks.indicatorInsideFixture = false;
    summary.checks.indicatorExcludedFromImageTap = false;
  }

  await call('media.stop', { commandId: 'overlay-exclusion-media-stop' }).catch(() => {});
  await call('session.stop', { commandId: 'overlay-exclusion-session-stop' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  try {
    socket && socket.end();
  } catch {}
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  summary.cleanup = {
    electronExited: Boolean(cleanup.electronExited),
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
  summary.cleanup.electronExited &&
  summary.cleanup.runtimeExited &&
  summary.cleanup.endpointAbsent &&
  (summary.cleanup.remainingHelperPids || []).length === 0 &&
  (summary.cleanup.remainingNewProcesses || []).length === 0;
const failedChecks = Object.entries(summary.checks)
  .filter(([, ok]) => !ok)
  .map(([key]) => key);
summary.failedChecks = failedChecks;
summary.passed = !summary.error && failedChecks.length === 0;
fs.writeFileSync(path.join(outDir, 'overlay-exclusion-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
