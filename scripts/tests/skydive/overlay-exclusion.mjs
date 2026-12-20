// Real WGC image-tap pixel exclusion check for own Electron overlays.
// Starts runtime + Electron UI-only + full-screen WPF white fixture, starts
// primaryMonitor capture, configures the image tap, captures a baseline JPEG,
// then shows the real H-9 status overlay, H-10 message overlay + reply panel,
// the H-8 agent cursor + annotation overlay, the status card, the H-8 stop pill
// and the capture indicator, capturing fresh image-tap frames.
// The image regions under each own surface must remain identical to the bright
// fixture baseline (i.e. the surface never enters helper WGC frames).
// The stop pill is checked last because clicking it sends the real ui.stop
// request, which stops capture (no frames are pulled afterwards).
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
let agentOverlayCdp = null;
let stopPillCdp = null;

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
      } else if (notifications.length < 500) {
        notifications.push(message);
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
  // Action results arrive as notifications/action.result notifications, so
  // wait on the collected non-id messages (same pattern as desktop-window.mjs).
  const waitAction = async (streamId, timeoutMs = 27000) => {
    const started = Date.now();
    for (;;) {
      const found = notifications.find(
        (entry) =>
          entry.method === 'notifications/action.result' &&
          entry.params &&
          entry.params.streamId === streamId,
      );
      if (found) return found.params;
      if (Date.now() - started >= timeoutMs) {
        throw new Error(`timeout waiting for action ${streamId}`);
      }
      await sleep(150);
    }
  };
  const runAction = async (streamId, action) => {
    const append = await call('actions.append', {
      streamId,
      appendSeq: 0,
      delta: `${JSON.stringify(action)}\n`,
    });
    if (append.error) throw new Error(`actions.append ${streamId}: ${JSON.stringify(append.error)}`);
    const finish = await call('actions.finish', { streamId, finalAppendSeq: 0 });
    if (finish.error) throw new Error(`actions.finish ${streamId}: ${JSON.stringify(finish.error)}`);
    return waitAction(streamId);
  };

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
  const intersectRect = (a, b) => [
    Math.max(a[0], b[0]),
    Math.max(a[1], b[1]),
    Math.min(a[2], b[2]),
    Math.min(a[3], b[3]),
  ];
  const rectArea = (rect) => Math.max(0, rect[2] - rect[0]) * Math.max(0, rect[3] - rect[1]);
  const elementRectExpr = (selector) =>
    `JSON.stringify((()=>{const el=document.querySelector(${JSON.stringify(selector)});if(!el)return null;const r=el.getBoundingClientRect();return {left:r.left,top:r.top,right:r.right,bottom:r.bottom,width:r.width,height:r.height};})())`;
  const overlayMetrics = async (client) =>
    JSON.parse(
      await client.evaluate(
        'JSON.stringify({sx:window.screenX,sy:window.screenY,dpr:devicePixelRatio,iw:window.innerWidth,ih:window.innerHeight})',
      ),
    );
  // CSS-px element rect -> physical screen px via the overlay window origin.
  const elementRectToScreen = (metrics, rect) => [
    Math.round((metrics.sx + rect.left) * metrics.dpr),
    Math.round((metrics.sy + rect.top) * metrics.dpr),
    Math.round((metrics.sx + rect.right) * metrics.dpr),
    Math.round((metrics.sy + rect.bottom) * metrics.dpr),
  ];
  // Inverse of mapWindowPointToOverlay (normalized window coordinates).
  const toWindowPoint = (metrics, x, y) => ({
    x: Math.max(
      0,
      Math.min(
        32767,
        Math.round(((x / metrics.dpr - metrics.sx) / Math.max(1, metrics.iw - 1)) * 32767),
      ),
    ),
    y: Math.max(
      0,
      Math.min(
        32767,
        Math.round(((y / metrics.dpr - metrics.sy) / Math.max(1, metrics.ih - 1)) * 32767),
      ),
    ),
  });
  const agentOverlayState = async (client) =>
    JSON.parse(
      await client.evaluate(
        '(async () => JSON.stringify(await globalThis.skydiveAgentOverlay.getState()))()',
      ),
    );
  const connectAgentOverlay = async () => {
    await waitFor(
      async () =>
        Boolean(
          findTarget(
            await getTargets(`http://127.0.0.1:${args.cdpPort}`),
            'agent-overlay.html',
            'page',
          ),
        ),
      { timeoutMs: 10000, intervalMs: 150, label: 'agent overlay CDP target' },
    );
    return CdpClient.connect({
      baseUrl: `http://127.0.0.1:${args.cdpPort}`,
      match: 'agent-overlay.html',
      type: 'page',
    });
  };
  // The image region under a content-protected own overlay must stay identical
  // to the bright fixture baseline: unchanged, same luma, still bright.
  const regionExcludedAndBright = (region) =>
    Boolean(region) &&
    region.avgChannelDiff < 2.5 &&
    region.changedPct < 1.0 &&
    Math.abs(region.avgLumaDuring - region.avgLumaBefore) < 2.5 &&
    region.avgLumaDuring > 170;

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

  // H-8 agent cursor + annotation overlay. Both render in one full-screen,
  // click-through, content-protected Electron window; their screen regions must
  // show the bright fixture in helper WGC image-tap frames.
  let currentFrameId = messageFrame.frameId;
  // Pulls a fresh frame and compares a screen rect against the baseline. Only
  // the part inside the fixture is sampled; a rect missing the fixture is
  // recorded as not sampled instead of being faked.
  const sampleExclusionRegion = async (previousFrameId, rectScreen, jpgName) => {
    const sampleRectScreen = intersectRect(rectScreen, fixtureRectScreen);
    const fullyInsideFixture = containsRect(fixtureRectScreen, rectScreen);
    if (rectArea(sampleRectScreen) <= 0) {
      return {
        rectScreen,
        sampleRectScreen,
        fullyInsideFixture,
        sampled: false,
        reason: 'region outside fixture',
      };
    }
    await sleep(700);
    const frame = await pullFresh(previousFrameId);
    const jpg = saveFrame(jpgName, frame);
    const rectImage = mapRect(sampleRectScreen);
    const region = compare(before.file, jpg.file, rectImage);
    return {
      rectScreen,
      sampleRectScreen,
      fullyInsideFixture,
      sampled: true,
      frameId: frame.frameId,
      frame: jpg.meta,
      bytes: jpg.bytes,
      rectImage,
      region,
    };
  };

  // A surface that cannot be sampled honestly is recorded as a failed check
  // with its reason; it never aborts the remaining surfaces.
  summary.checks.agentCursorMoveAccepted = false;
  summary.checks.agentCursorRendered = false;
  summary.checks.agentCursorInsideFixture = false;
  summary.checks.agentCursorRegionUnchanged = false;
  summary.checks.agentCursorMotionAnimated = false;
  summary.checks.agentCursorMotionMonotonic = false;
  summary.checks.agentCursorMotionFinalPosition = false;
  summary.checks.annotationAnnotateAccepted = false;
  summary.checks.annotationRendered = false;
  summary.checks.annotationInsideFixture = false;
  summary.checks.annotationRegionUnchanged = false;
  summary.checks.agentOverlayHiddenAfterCleanup = false;

  let agentMetrics = null;
  let agentOverlayError = '';
  // Agent cursor: real cursor.move producer (durationMs 0 = no motion). The
  // overlay window is created lazily by the first payload, so move first and
  // only then connect to its CDP target.
  const cursorPointScreen = [
    fixtureRect.x + Math.round(fixtureRect.width * 0.25),
    fixtureRect.y + Math.round(fixtureRect.height * 0.25),
  ];
  summary.agentCursor = { pointScreen: cursorPointScreen };
  try {
    const cursorMove = await call('cursor.move', {
      version: 1,
      x: cursorPointScreen[0],
      y: cursorPointScreen[1],
      durationMs: 0,
    });
    if (cursorMove.error) {
      throw new Error(`cursor.move failed: ${JSON.stringify(cursorMove.error)}`);
    }
    summary.agentCursor.moveResult = cursorMove.result;
    summary.checks.agentCursorMoveAccepted =
      Boolean(cursorMove.result) &&
      cursorMove.result.ok === true &&
      Number(cursorMove.result.delivered) >= 1;
    agentOverlayCdp = await connectAgentOverlay();
    agentMetrics = await overlayMetrics(agentOverlayCdp);
  } catch (error) {
    agentOverlayError = String((error && error.message) || error);
    log(`agent overlay unavailable: ${agentOverlayError}`);
  }

  if (agentOverlayCdp && agentMetrics) {
    summary.agentCursor.metrics = agentMetrics;
    let cursorGlyphReady = false;
    try {
      await waitFor(
        async () => {
          const rect = JSON.parse(await agentOverlayCdp.evaluate(elementRectExpr('#agent-cursor')));
          return rect && rect.width > 0 && rect.height > 0 ? rect : null;
        },
        { timeoutMs: 10000, intervalMs: 120, label: 'agent cursor glyph visible' },
      );
      cursorGlyphReady = true;
    } catch (error) {
      // Keep the renderer diagnostics in the evidence before failing.
      summary.agentCursor.diagnostics = {
        state: await agentOverlayState(agentOverlayCdp).catch((failure) => String(failure)),
        modelValidation: await agentOverlayCdp
          .evaluate(
            "(async () => { const state = await globalThis.skydiveAgentOverlay.getState(); const model = await import('./agent-overlay-model.mjs'); return JSON.stringify({ cursorValidated: model.validateAgentCursorPayload(state.cursor) !== null, annotationValidated: model.validateOverlayAnnotationPayload(state.annotation) !== null }); })()",
          )
          .catch((failure) => String(failure)),
        surface: await agentOverlayCdp
          .evaluate('document.documentElement.dataset.surface || null')
          .catch((failure) => String(failure)),
        readyState: await agentOverlayCdp
          .evaluate('document.readyState')
          .catch((failure) => String(failure)),
        cursor: await agentOverlayCdp
          .evaluate(
            "JSON.stringify((()=>{const el=document.querySelector('#agent-cursor');if(!el)return null;const r=el.getBoundingClientRect();return {datasetVisible:el.dataset.visible,display:getComputedStyle(el).display,transform:el.style.transform,left:r.left,top:r.top,width:r.width,height:r.height};})())",
          )
          .catch((failure) => String(failure)),
        electronWindows: harness.getWindows([harness.electronInfo.pid]).windows || [],
      };
      summary.agentCursor.failure = String((error && error.message) || error);
      log(`agent cursor check failed: ${summary.agentCursor.failure}`);
    }
    if (cursorGlyphReady) {
      try {
        const cursorGlyph = JSON.parse(
          await agentOverlayCdp.evaluate(elementRectExpr('#agent-cursor')),
        );
        const cursorRectScreen = elementRectToScreen(agentMetrics, cursorGlyph);
        const cursorSample = await sampleExclusionRegion(
          currentFrameId,
          cursorRectScreen,
          'agent-cursor.jpg',
        );
        if (cursorSample.frameId) currentFrameId = cursorSample.frameId;
        summary.checks.agentCursorRendered = true;
        summary.checks.agentCursorInsideFixture = cursorSample.fullyInsideFixture;
        summary.checks.agentCursorRegionUnchanged =
          cursorSample.sampled === true && regionExcludedAndBright(cursorSample.region);
        summary.agentCursor = {
          ...summary.agentCursor,
          glyph: cursorGlyph,
          ...cursorSample,
        };
      } catch (error) {
        summary.agentCursor.failure = String((error && error.message) || error);
        log(`agent cursor sample failed: ${summary.agentCursor.failure}`);
      }

      // Motion trajectory: a second cursor.move with a real 800ms animation.
      // Poll the glyph rect while the CSS transition runs; the position must
      // progress monotonically to the requested point instead of jumping.
      try {
        const motionTargetScreen = [
          fixtureRect.x + Math.round(fixtureRect.width * 0.6),
          fixtureRect.y + Math.round(fixtureRect.height * 0.35),
        ];
        const motionFrom = {
          left: summary.agentCursor.glyph.left,
          top: summary.agentCursor.glyph.top,
        };
        const motionExpected = {
          left: Math.round(motionTargetScreen[0] / agentMetrics.dpr - agentMetrics.sx),
          top: Math.round(motionTargetScreen[1] / agentMetrics.dpr - agentMetrics.sy),
        };
        const motionMove = await call('cursor.move', {
          version: 1,
          x: motionTargetScreen[0],
          y: motionTargetScreen[1],
          durationMs: 800,
        });
        if (motionMove.error) {
          throw new Error(`cursor.move motion failed: ${JSON.stringify(motionMove.error)}`);
        }
        const samples = [];
        const pollStart = Date.now();
        while (Date.now() - pollStart <= 2000) {
          const rect = JSON.parse(
            await agentOverlayCdp.evaluate(elementRectExpr('#agent-cursor')),
          );
          samples.push({ tMs: Date.now() - pollStart, left: rect.left, top: rect.top });
          await sleep(100);
        }
        const tolerance = 2;
        const distinctIntermediate = new Set(
          samples
            .filter(
              (sample) =>
                sample.left > motionFrom.left + tolerance &&
                sample.left < motionExpected.left - tolerance,
            )
            .map((sample) => sample.left),
        ).size;
        const monotonicViolations = [];
        for (let index = 1; index < samples.length; index += 1) {
          if (samples[index].left < samples[index - 1].left - tolerance) {
            monotonicViolations.push({
              index,
              previous: samples[index - 1],
              current: samples[index],
            });
          }
        }
        const finalSample = samples[samples.length - 1];
        summary.checks.agentCursorMotionAnimated = distinctIntermediate >= 3;
        summary.checks.agentCursorMotionMonotonic = monotonicViolations.length === 0;
        summary.checks.agentCursorMotionFinalPosition =
          Math.abs(finalSample.left - motionExpected.left) <= 3 &&
          Math.abs(finalSample.top - motionExpected.top) <= 3;
        summary.agentCursorTrajectory = {
          moveResult: motionMove.result,
          from: motionFrom,
          targetScreen: motionTargetScreen,
          expected: motionExpected,
          samples,
          distinctIntermediate,
          monotonicViolations,
          final: finalSample,
        };
      } catch (error) {
        summary.agentCursorTrajectory = {
          failure: String((error && error.message) || error),
        };
        log(`agent cursor trajectory failed: ${summary.agentCursorTrajectory.failure}`);
      }
    }

    // Annotation overlay: a rect anchored with normalized window points (the
    // only non-element anchor kind the closed Go schema accepts for annotate).
    const annotationTargetScreen = [
      fixtureRect.x + Math.round(fixtureRect.width * 0.3),
      fixtureRect.y + Math.round(fixtureRect.height * 0.15),
      fixtureRect.x + Math.round(fixtureRect.width * 0.5),
      fixtureRect.y + Math.round(fixtureRect.height * 0.25),
    ];
    const anchorStart = toWindowPoint(
      agentMetrics,
      annotationTargetScreen[0],
      annotationTargetScreen[1],
    );
    const anchorEnd = toWindowPoint(
      agentMetrics,
      annotationTargetScreen[2],
      annotationTargetScreen[3],
    );
    summary.annotation = {
      targetScreen: annotationTargetScreen,
      anchorStart,
      anchorEnd,
      metrics: agentMetrics,
    };
    try {
      const annotate = await call('overlay.annotate', {
        version: 1,
        graphics: [
          {
            kind: 'rect',
            anchor: {
              kind: 'windowPoint',
              x: anchorStart.x,
              y: anchorStart.y,
              x2: anchorEnd.x,
              y2: anchorEnd.y,
            },
            ttlMs: 60000,
          },
        ],
      });
      if (annotate.error) {
        throw new Error(`overlay.annotate failed: ${JSON.stringify(annotate.error)}`);
      }
      summary.annotation.annotateResult = annotate.result;
      summary.checks.annotationAnnotateAccepted =
        Boolean(annotate.result) && annotate.result.ok === true;
      await waitFor(
        async () => {
          const rect = JSON.parse(
            await agentOverlayCdp.evaluate(elementRectExpr('#agent-annotation-layer > rect')),
          );
          return rect && rect.width > 0 && rect.height > 0 ? rect : null;
        },
        { timeoutMs: 10000, intervalMs: 120, label: 'annotation rect rendered' },
      );
      const annotationShape = JSON.parse(
        await agentOverlayCdp.evaluate(elementRectExpr('#agent-annotation-layer > rect')),
      );
      const annotationRectScreen = elementRectToScreen(agentMetrics, annotationShape);
      const annotationSample = await sampleExclusionRegion(
        currentFrameId,
        annotationRectScreen,
        'agent-annotation.jpg',
      );
      if (annotationSample.frameId) currentFrameId = annotationSample.frameId;
      summary.checks.annotationRendered = true;
      summary.checks.annotationInsideFixture = annotationSample.fullyInsideFixture;
      summary.checks.annotationRegionUnchanged =
        annotationSample.sampled === true && regionExcludedAndBright(annotationSample.region);
      summary.annotation = { ...summary.annotation, shape: annotationShape, ...annotationSample };
    } catch (error) {
      summary.annotation.failure = String((error && error.message) || error);
      // Keep the renderer diagnostics in the evidence: the main process may
      // have accepted the payload while the renderer re-validation rejects it.
      summary.annotation.diagnostics = {
        state: await agentOverlayState(agentOverlayCdp).catch((failure) => String(failure)),
        modelValidation: await agentOverlayCdp
          .evaluate(
            "(async () => { const state = await globalThis.skydiveAgentOverlay.getState(); const model = await import('./agent-overlay-model.mjs'); return JSON.stringify({ annotationValidated: model.validateOverlayAnnotationPayload(state.annotation) !== null, annotation: state.annotation }); })()",
          )
          .catch((failure) => String(failure)),
        layer: await agentOverlayCdp
          .evaluate(
            "JSON.stringify((()=>{const el=document.querySelector('#agent-annotation-layer');return {children:el?el.children.length:null,viewBox:el?el.getAttribute('viewBox'):null};})())",
          )
          .catch((failure) => String(failure)),
      };
      log(`annotation check failed: ${summary.annotation.failure}`);
    }

    // Cleanup: the runtime hides the cursor and clears annotations; the overlay
    // window must be hidden afterwards.
    try {
      const cursorStop = await call('cursor.stop', { version: 1 });
      const annotationClear = await call('overlay.annotate', { version: 1, clear: true });
      if (cursorStop.error) {
        throw new Error(`cursor.stop failed: ${JSON.stringify(cursorStop.error)}`);
      }
      if (annotationClear.error) {
        throw new Error(`overlay.annotate clear failed: ${JSON.stringify(annotationClear.error)}`);
      }
      await waitFor(
        async () => {
          const state = await agentOverlayState(agentOverlayCdp);
          const cursorHidden =
            !state.cursor || state.cursor.hidden === true || state.cursor.visible === false;
          const annotationEmpty =
            !state.annotation ||
            (Array.isArray(state.annotation.graphics) && state.annotation.graphics.length === 0);
          return cursorHidden && annotationEmpty;
        },
        { timeoutMs: 8000, intervalMs: 150, label: 'agent overlay state cleared' },
      );
      await waitFor(() => !visibleWindowWithTitle('Agent 覆盖层'), {
        timeoutMs: 8000,
        intervalMs: 300,
        label: 'agent overlay window hidden',
      });
      summary.checks.agentOverlayHiddenAfterCleanup = true;
      summary.agentOverlayCleanup = {
        cursorStop: cursorStop.result,
        annotationClear: annotationClear.result,
      };
    } catch (error) {
      summary.agentOverlayCleanup = { failure: String((error && error.message) || error) };
      log(`agent overlay cleanup failed: ${summary.agentOverlayCleanup.failure}`);
    }
  } else {
    summary.agentOverlayUnavailable = agentOverlayError || 'agent overlay CDP target unavailable';
  }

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

  // H-8 stop pill: shown by ui.chrome stop.visible while capture is active.
  // Its button is clicked with a REAL desktop click through the runtime
  // controller (CDP is used for geometry only), which sends the real ui.stop
  // request. This runs after all frame sampling: media is stopped afterwards
  // and no more frames are pulled.
  let pillWindow = null;
  try {
    pillWindow = await waitFor(
      () =>
        (harness.getWindows([harness.electronInfo.pid]).windows || []).find(
          (window) => window.visible && window.title === '停止',
        ) || null,
      { timeoutMs: 8000, intervalMs: 300, label: 'visible stop pill window' },
    );
  } catch {
    pillWindow = null;
  }
  summary.checks.stopPillWindowVisible = Boolean(pillWindow);
  summary.checks.stopPillRealClickDelivered = false;
  summary.checks.stopPillForegroundUnchanged = false;
  if (pillWindow) {
    const pillRectScreen = [
      pillWindow.rect.x + 4,
      pillWindow.rect.y + 4,
      pillWindow.rect.x + pillWindow.rect.width - 4,
      pillWindow.rect.y + pillWindow.rect.height - 4,
    ];
    const pillSample = await sampleExclusionRegion(
      cardFrame.frameId,
      pillRectScreen,
      'stop-pill.jpg',
    );
    summary.checks.stopPillRegionUnchanged =
      pillSample.sampled === true && regionExcludedAndBright(pillSample.region);
    summary.stopPill = {
      window: pillWindow,
      rectScreen: pillRectScreen,
      ...pillSample,
    };
    try {
      stopPillCdp = await CdpClient.connect({
        baseUrl: `http://127.0.0.1:${args.cdpPort}`,
        match: 'stop-pill.html',
        type: 'page',
      });
      const mediaBefore = await call('media.state', {});
      await waitFor(
        () =>
          stopPillCdp.evaluate(
            "(() => { const b = document.querySelector('#stop-pill-button'); return Boolean(b) && !b.disabled && b.getBoundingClientRect().width > 0; })()",
          ),
        { timeoutMs: 8000, intervalMs: 150, label: 'stop pill button enabled' },
      );
      // CDP supplies geometry only; the click below is a real desktop click.
      const buttonGeometry = JSON.parse(
        await stopPillCdp.evaluate(
          "JSON.stringify((()=>{const b=document.querySelector('#stop-pill-button');if(!b)return null;const r=b.getBoundingClientRect();return {left:r.left,top:r.top,right:r.right,bottom:r.bottom,width:r.width,height:r.height,sx:window.screenX,sy:window.screenY,dpr:devicePixelRatio};})())",
        ),
      );
      if (!buttonGeometry || buttonGeometry.width <= 0 || buttonGeometry.height <= 0) {
        throw new Error('stop pill button has no visible geometry');
      }
      const clickPoint = {
        x: Math.round(
          (buttonGeometry.sx + (buttonGeometry.left + buttonGeometry.right) / 2) *
            buttonGeometry.dpr,
        ),
        y: Math.round(
          (buttonGeometry.sy + (buttonGeometry.top + buttonGeometry.bottom) / 2) *
            buttonGeometry.dpr,
        ),
      };
      const foregroundBefore = harness.runPowerShellJson('foreground-window.ps1', []);
      // Fresh desktop observation: desktopPoint requires the latest desktop
      // snapshot, and the pill window must be part of it.
      const desktopObs = await call('observe', {
        scope: 'desktop',
        maxElements: 256,
        textLimit: 500,
      });
      if (desktopObs.error) {
        throw new Error(`desktop observe: ${JSON.stringify(desktopObs.error)}`);
      }
      const desktopSnapshot = desktopObs.result;
      const observedPillWindow =
        (desktopSnapshot.windows || []).find(
          (window) =>
            clickPoint.x >= window.bounds.x &&
            clickPoint.x < window.bounds.x + window.bounds.width &&
            clickPoint.y >= window.bounds.y &&
            clickPoint.y < window.bounds.y + window.bounds.height,
        ) || null;
      const actionResult = await runAction('stop-pill-click', {
        type: 'click',
        target: {
          kind: 'desktopPoint',
          snapshotId: desktopSnapshot.snapshotId,
          x: clickPoint.x,
          y: clickPoint.y,
        },
        params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 0 },
      });
      const foregroundAfter = harness.runPowerShellJson('foreground-window.ps1', []);
      summary.checks.stopPillRealClickDelivered =
        actionResult.status === 'ok' && actionResult.delivery === 'delivered';
      summary.checks.stopPillForegroundUnchanged =
        Number(foregroundBefore.hwnd) === Number(foregroundAfter.hwnd);
      let mediaAfter = null;
      let pillHidden = false;
      if (summary.checks.stopPillRealClickDelivered) {
        mediaAfter = await waitFor(
          async () => {
            const response = await call('media.state', {});
            if (response.error) {
              throw new Error(`media.state failed: ${JSON.stringify(response.error)}`);
            }
            return response.result && response.result.state === 'stopped'
              ? response.result
              : null;
          },
          { timeoutMs: 15000, intervalMs: 250, label: 'media stopped after stop pill click' },
        );
        pillHidden = await waitFor(() => !visibleWindowWithTitle('停止'), {
          timeoutMs: 8000,
          intervalMs: 300,
          label: 'stop pill hidden after click',
        });
      } else {
        log(`stop pill real click not delivered: ${JSON.stringify(actionResult)}`);
      }
      summary.checks.stopPillClickStoppedMedia = Boolean(mediaAfter) && pillHidden === true;
      summary.stopPill = {
        ...summary.stopPill,
        buttonGeometry,
        clickPoint,
        foregroundBefore,
        foregroundAfter,
        desktopSnapshotId: desktopSnapshot.snapshotId,
        observedPillWindow,
        actionResult,
        mediaBefore: mediaBefore.result,
        mediaAfter,
      };
    } catch (error) {
      summary.checks.stopPillClickStoppedMedia = false;
      summary.stopPill = {
        ...summary.stopPill,
        clickError: String((error && error.message) || error),
      };
      log(`stop pill click failed: ${String((error && error.message) || error)}`);
    }
  } else {
    summary.checks.stopPillRegionUnchanged = false;
    summary.checks.stopPillClickStoppedMedia = false;
    summary.stopPill = { window: null, reason: 'stop pill window not visible' };
  }

  summary.mediaStateNotifications = notifications
    .filter((entry) => entry.method === 'notifications/session.state' && entry.params)
    .map((entry) => ({
      media: entry.params.media,
      phase: entry.params.phase,
      sessionRevision: entry.params.sessionRevision,
    }))
    .slice(-20);

  await call('media.stop', { commandId: 'overlay-exclusion-media-stop' }).catch(() => {});
  await call('session.stop', { commandId: 'overlay-exclusion-session-stop' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  try {
    agentOverlayCdp && agentOverlayCdp.close();
  } catch {}
  try {
    stopPillCdp && stopPillCdp.close();
  } catch {}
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
