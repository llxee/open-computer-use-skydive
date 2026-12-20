// Real WGC/runtime/Electron E2E for H-1 media telemetry and H-11 bounded
// historical display frames. Starts a real primaryMonitor capture (real
// native helper + WGC), configures the image tap/history, verifies telemetry
// cache/reset behavior, waits until the full 30s history window is retained,
// validates window/direct/chunked metadata and frame byte integrity, checks
// endMs/truncation/shorter-than-requested reasons, and verifies control.pause
// clears buffered history and the chunked resource.
//
// No model provider or API key is used.
// Usage: node scripts/tests/skydive/history-telemetry.mjs [--out <dir>] [--cdp-port 9333]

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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `history-telemetry-${stamp}`),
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
  name: 'history-telemetry',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle: 'OCU History Telemetry Fixture',
  fixtureX: 0,
  fixtureY: 0,
  fixtureWidth: 1700,
  fixtureHeight: 1100,
  fixtureArgs: ['-StateFile', path.join(outDir, 'fixture-state.json')],
  createProtectedConfig: false,
  electronEnv: { OCU_ELECTRON_UI_ONLY: '1' },
});
const summary = {
  outDir,
  checks: {},
  telemetry: {},
  windows: {},
  timing: {},
  error: null,
  passed: false,
};
let socket = null;

const TELEMETRY_KEYS = ['measuredFps', 'skippedFrames', 'droppedFrames', 'imageTapEncoded', 'imageTapDropped'];
const telemetryOf = (obj) => {
  const out = {};
  for (const key of TELEMETRY_KEYS) out[key] = obj ? obj[key] : undefined;
  return out;
};
const telemetryNumeric = (obj) =>
  TELEMETRY_KEYS.every((key) => obj && typeof obj[key] === 'number' && Number.isFinite(obj[key]));
const telemetryReset = (obj) =>
  telemetryNumeric(obj) &&
  obj.measuredFps === 0 &&
  obj.skippedFrames === 0 &&
  obj.imageTapEncoded === 0 &&
  obj.imageTapDropped === 0;
const hasReason = (wire, reason) =>
  Array.isArray(wire && wire.degradedReasons) && wire.degradedReasons.includes(reason);
const hasLimitation = (wire, reason) =>
  Array.isArray(wire && wire.limitations) && wire.limitations.includes(reason);

try {
  await harness.init();
  await harness.startRuntime();
  await harness.startElectron();
  await sleep(1800);

  const endpoint = JSON.parse(
    fs.readFileSync(
      path.join(process.env.LOCALAPPDATA, 'OpenComputerUse', 'runtime', 'endpoint.json'),
      'utf8',
    ),
  );
  socket = net.createConnection(endpoint.pipeName);
  socket.setEncoding('utf8');
  const notifications = [];
  const waiters = new Map();
  let nextId = 1;
  let buffer = '';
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
      } else if (notifications.length < 2000) {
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
  const callOk = async (method, params, timeoutMs = 30000) => {
    const response = await call(method, params, timeoutMs);
    if (response.error) {
      throw new Error(`${method} failed: ${JSON.stringify(response.error)}`);
    }
    return response.result;
  };

  await callOk('hello', {
    token: endpoint.token,
    role: 'controller',
    clientName: 'history-telemetry-test',
    protocolVersion: '0.1',
  });
  await callOk('initialize', {
    protocolVersion: '2025-03-26',
    capabilities: {
      experimental: { 'io.opencomputeruse/realtime/v1': { specVersion: '0.2' } },
    },
    clientInfo: { name: 'history-telemetry-test', version: '1' },
  });
  await callOk('session.start', { commandId: 'history-telemetry-session' });

  const dialogDriver = harness.spawnDialogDriver({
    stateFile: path.join(outDir, 'consent.json'),
    keys: '+{TAB}{ENTER}',
    holdMs: 400,
    timeoutMs: 25000,
  });
  const start = await call('media.start', {
    commandId: 'history-telemetry-media',
    scope: { kind: 'primaryMonitor' },
  }, 45000);
  if (start.error) throw new Error(`media.start failed: ${JSON.stringify(start.error)}`);
  const consent = await dialogDriver.done;
  summary.checks.consentDriverExitZero = consent.code === 0;
  const fixture = await harness.startFixture();
  summary.fixture = { hwnd: Number(fixture.window.hwnd), rect: fixture.window.rect };
  await sleep(900);

  const configure = async (name, params) => {
    const result = await callOk('media.configure', params);
    summary.windows[name] = {
      appliedToCapture: result.appliedToCapture,
      requested: result.requested,
      effective: result.effective,
      defaults: result.defaults,
      limitations: result.limitations,
    };
    return result;
  };

  // ---- Disabled history mode + telemetry reset check ----
  const cfgDisabled = await configure('disabled', {
    scalePercent: 25,
    maxFps: 5,
    buffer: { bufferMinFps: 2, historyWindowMs: 0 },
  });
  summary.checks.configureDisabledSaved =
    cfgDisabled.appliedToCapture === true &&
    cfgDisabled.effective &&
    cfgDisabled.effective.buffer &&
    cfgDisabled.effective.buffer.historyWindowMs === 0 &&
    cfgDisabled.requested &&
    cfgDisabled.requested.buffer &&
    cfgDisabled.requested.buffer.historyWindowMs === 0;

  const pullUntil = async (params, predicate, timeoutMs = 9000) => {
    const deadline = Date.now() + timeoutMs;
    let last = null;
    while (Date.now() < deadline) {
      last = await callOk('images.pull', params);
      if (predicate(last)) return last;
      await sleep(180);
    }
    throw new Error(`images.pull timeout ${JSON.stringify(params)} last=${JSON.stringify(last).slice(0, 500)}`);
  };
  const disabledLatest = await pullUntil({ kind: 'latest' }, (wire) => Number(wire.count) >= 1);
  summary.windows.disabledLatest = {
    count: disabledLatest.count,
    telemetry: telemetryOf(disabledLatest),
    framesTelemetry: (disabledLatest.frames || []).map(telemetryOf),
  };
  summary.checks.postConfigureTelemetryReset = telemetryReset(telemetryOf(disabledLatest));

  const disabledWindow = await callOk('images.pull', {
    kind: 'window',
    windowMs: 10000,
    maxFrames: 4,
  });
  summary.windows.disabledWindow = {
    count: disabledWindow.count,
    degraded: disabledWindow.degraded,
    degradedReasons: disabledWindow.degradedReasons,
    limitations: disabledWindow.limitations,
    requestedWindowMs: disabledWindow.requestedWindowMs,
    availableWindowMs: disabledWindow.availableWindowMs,
    stats: disabledWindow.stats,
  };
  summary.checks.windowDisabledHonest =
    Number(disabledWindow.count) === 0 &&
    disabledWindow.degraded === true &&
    hasReason(disabledWindow, 'history_disabled') &&
    hasLimitation(disabledWindow, 'history_disabled') &&
    disabledWindow.requestedWindowMs === 10000 &&
    disabledWindow.availableWindowMs === 0 &&
    disabledWindow.stats &&
    disabledWindow.stats.historyWindowMs === 0;

  // Refresh via streaming media.state, then verify telemetry appears in pulls
  // and low-frequency frame.meta notifications.
  await sleep(700);
  const state = await callOk('media.state', {});
  summary.telemetry.mediaStateActual = state.actual || null;
  const actualTelemetry = telemetryOf(state.actual || {});
  summary.checks.mediaStateTelemetryKnown =
    telemetryNumeric(actualTelemetry) &&
    actualTelemetry.imageTapEncoded > 0 &&
    actualTelemetry.skippedFrames > 0 &&
    actualTelemetry.measuredFps >= 0;
  summary.checks.mediaStateHistoryConfig = state.historyWindowMs === 0;

  const refreshedLatest = await callOk('images.pull', { kind: 'latest' });
  const refreshedFrame = (refreshedLatest.frames || [])[0] || null;
  summary.windows.refreshedLatest = {
    count: refreshedLatest.count,
    telemetry: telemetryOf(refreshedLatest),
    frameTelemetry: refreshedFrame ? telemetryOf(refreshedFrame) : null,
  };
  summary.checks.refreshedPullTelemetry =
    telemetryNumeric(telemetryOf(refreshedLatest)) &&
    refreshedLatest.imageTapEncoded > 0 &&
    refreshedLatest.measuredFps >= 0 &&
    refreshedFrame &&
    telemetryNumeric(telemetryOf(refreshedFrame)) &&
    refreshedFrame.imageTapEncoded === refreshedLatest.imageTapEncoded;
  summary.checks.refreshedFrameTelemetryMatchesTopLevel =
    refreshedFrame &&
    TELEMETRY_KEYS.every((key) => refreshedFrame[key] === refreshedLatest[key]);
  summary.checks.refreshedTelemetryMatchesMediaState =
    refreshedLatest.imageTapEncoded === actualTelemetry.imageTapEncoded &&
    refreshedLatest.measuredFps === actualTelemetry.measuredFps;

  // frame.meta notifications carry the cached telemetry. Wait up to 5s for a
  // post-refresh keyframe/geometry metadata notification.
  const metaBefore = notifications.length;
  try {
    await waitFor(
      () =>
        notifications
          .slice(metaBefore)
          .find((entry) => entry.method === 'notifications/frame.meta'),
      { timeoutMs: 5000, intervalMs: 120, label: 'post-refresh frame.meta' },
    );
  } catch {}
  const metas = notifications.filter((entry) => entry.method === 'notifications/frame.meta');
  summary.telemetry.frameMetaCount = metas.length;
  summary.telemetry.latestFrameMetaTelemetry = metas.length
    ? telemetryOf(metas[metas.length - 1].params)
    : null;
  summary.checks.frameMetaTelemetryKnown =
    metas.length > 0 && telemetryNumeric(telemetryOf(metas[metas.length - 1].params));

  // ---- Enable 30s history (scale 50% => guaranteed chunked multi-frame) ----
  const cfgHistory = await configure('history', {
    scalePercent: 50,
    maxFps: 5,
    buffer: { bufferMinFps: 2, historyWindowMs: 30000 },
  });
  summary.checks.configureHistorySaved =
    cfgHistory.appliedToCapture === true &&
    cfgHistory.effective &&
    cfgHistory.effective.buffer &&
    cfgHistory.effective.buffer.historyWindowMs === 30000 &&
    cfgHistory.defaults &&
    cfgHistory.defaults.buffer &&
    cfgHistory.defaults.buffer.historyWindowMs === 30000;

  const resetLatest = await pullUntil({ kind: 'latest' }, (wire) => Number(wire.count) >= 1, 9000);
  summary.windows.resetLatest = {
    count: resetLatest.count,
    telemetry: telemetryOf(resetLatest),
    framesTelemetry: (resetLatest.frames || []).map(telemetryOf),
  };
  summary.checks.reconfigureTelemetryReset = telemetryReset(telemetryOf(resetLatest));

  const startedAt = Date.now();
  summary.timing.historyStart = new Date(startedAt).toISOString();

  const pullWindow = (params) => callOk('images.pull', { kind: 'window', ...params });
  const collectFrames = async (wire, label) => {
    const meta = {
      count: wire.count,
      mode: Array.isArray(wire.frames) ? 'direct' : 'chunked',
      frames: [],
      resource: wire.resource || null,
      manifestEntries: Array.isArray(wire.manifest) ? wire.manifest.length : 0,
    };
    let frames = [];
    if (Array.isArray(wire.frames)) {
      frames = wire.frames.map((frame) => {
        const data = Buffer.from(String(frame.data || ''), 'base64');
        const copy = { ...frame };
        delete copy.data;
        return { meta: copy, bytes: data.length, isJpeg: data.length >= 4 && data[0] === 0xff && data[1] === 0xd8 && data[data.length - 2] === 0xff && data[data.length - 1] === 0xd9 };
      });
      meta.frames = frames.map((entry) => ({ ...entry.meta, bytes: entry.bytes, isJpeg: entry.isJpeg }));
    } else if (wire.resource && Array.isArray(wire.manifest)) {
      const resourceId = wire.resource.resourceId;
      let sumChunks = 0;
      let sumBytes = 0;
      let allChunksBounded = true;
      let chunkShapeOk = true;
      let allBytesOk = true;
      let allJpeg = true;
      for (const entry of wire.manifest) {
        const transferId = entry.transferId;
        const chunkCount = Number(entry.chunkCount);
        const totalBytes = Number(entry.totalBytes);
        sumChunks += chunkCount;
        sumBytes += totalBytes;
        const parts = [];
        for (let i = 0; i < chunkCount; i++) {
          const chunkResult = await call('images.chunk', { resourceId, transferId, chunkIndex: i });
          if (chunkResult.error || !chunkResult.result || chunkResult.result.state !== 'ok') {
            chunkShapeOk = false;
            throw new Error(`images.chunk ${label} ${transferId}/${i} failed: ${JSON.stringify(chunkResult)}`);
          }
          const chunk = chunkResult.result.chunk || {};
          const data = Buffer.from(String(chunk.data || ''), 'base64');
          if (data.length > 16384) allChunksBounded = false;
          if (
            chunk.transferId !== transferId ||
            Number(chunk.chunkIndex) !== i ||
            Number(chunk.frameId) !== Number(entry.frameId) ||
            Number(chunk.totalBytes) !== totalBytes ||
            Number(chunk.offset) !== parts.reduce((sum, part) => sum + part.length, 0)
          ) {
            chunkShapeOk = false;
          }
          parts.push(data);
        }
        const data = Buffer.concat(parts);
        if (data.length !== totalBytes || data.length !== Number(entry.byteSize)) allBytesOk = false;
        const isJpeg = data.length >= 4 && data[0] === 0xff && data[1] === 0xd8 && data[data.length - 2] === 0xff && data[data.length - 1] === 0xd9;
        if (!isJpeg) allJpeg = false;
        const copy = { ...entry };
        frames.push({ meta: copy, bytes: data.length, isJpeg });
      }
      meta.frames = frames.map((entry) => ({ ...entry.meta, bytes: entry.bytes, isJpeg: entry.isJpeg }));
      meta.chunkedIntegrity = {
        resourceId,
        transport: wire.resource.transport,
        chunkSizeBytes: wire.resource.chunkSizeBytes,
        manifestCount: wire.manifest.length,
        sumChunks,
        resourceChunkCount: wire.resource.chunkCount,
        sumBytes,
        resourceTotalBytes: wire.resource.totalBytes,
        allChunksBounded,
        chunkShapeOk,
        allBytesOk,
        allJpeg,
      };
    }
    summary.windows[label] = {
      meta,
      requestedWindowMs: wire.requestedWindowMs,
      endMs: wire.endMs,
      availableWindowMs: wire.availableWindowMs,
      oldestCapturedAtUs: wire.oldestCapturedAtUs,
      newestCapturedAtUs: wire.newestCapturedAtUs,
      degraded: wire.degraded,
      degradedReasons: wire.degradedReasons,
      staleGeometry: wire.staleGeometry,
      truncated: wire.truncated,
      count: wire.count,
      stats: wire.stats,
      limitations: wire.limitations,
      telemetry: telemetryOf(wire),
    };
    return { wire, frames, meta };
  };
  const baseWindowFieldsOk = (wire, requested, endMs) =>
    wire.requestedWindowMs === requested &&
    wire.endMs === endMs &&
    typeof wire.availableWindowMs === 'number' &&
    typeof wire.oldestCapturedAtUs === 'number' &&
    typeof wire.newestCapturedAtUs === 'number' &&
    typeof wire.degraded === 'boolean' &&
    Array.isArray(wire.degradedReasons) &&
    typeof wire.staleGeometry === 'boolean' &&
    wire.staleGeometry === false &&
    wire.stats &&
    wire.stats.historyWindowMs === 30000 &&
    Number(wire.count) === 0 || true; // count-specific checks follow
  const framesAscending = (frames) => {
    for (let i = 1; i < frames.length; i++) {
      if (!(Number(frames[i].meta.capturedAtUs) >= Number(frames[i - 1].meta.capturedAtUs))) return false;
      if (!(Number(frames[i].meta.frameId) > Number(frames[i - 1].meta.frameId))) return false;
    }
    return true;
  };

  // At ~6s the requested 30s window is honestly shorter than requested.
  await sleep(Math.max(0, 6000 - (Date.now() - startedAt)));
  const earlyWindow = await pullWindow({ windowMs: 30000, maxFrames: 8 });
  const early = await collectFrames(earlyWindow, 'earlyShortWindow');
  summary.checks.earlyBaseFields =
    earlyWindow.requestedWindowMs === 30000 &&
    earlyWindow.endMs === 0 &&
    typeof earlyWindow.availableWindowMs === 'number' &&
    earlyWindow.availableWindowMs > 0 &&
    earlyWindow.availableWindowMs < 30000 &&
    earlyWindow.degraded === true &&
    hasReason(earlyWindow, 'history_shorter_than_requested') &&
    hasLimitation(earlyWindow, 'history_shorter_than_requested') &&
    earlyWindow.stats &&
    earlyWindow.stats.historyWindowMs === 30000;
  summary.checks.earlyFramesValid =
    early.frames.length >= 2 &&
    early.frames.length === Number(earlyWindow.count) &&
    framesAscending(early.frames) &&
    early.frames.every((entry) => entry.isJpeg && entry.bytes > 0) &&
    earlyWindow.oldestCapturedAtUs === Number(early.frames[0].meta.capturedAtUs) &&
    earlyWindow.newestCapturedAtUs === Number(early.frames[early.frames.length - 1].meta.capturedAtUs);

  // Wait until >35s of wall time so full 30s history is retained.
  await sleep(Math.max(0, 36000 - (Date.now() - startedAt)));
  summary.timing.historyElapsedMs = Date.now() - startedAt;
  const statsBefore = await callOk('media.state', {});
  summary.telemetry.historyMediaStateActual = statsBefore.actual || null;

  // Full 16-frame window: should return newest 16 frames and report the
  // maxFrames truncation; with 50% JPEGs this exercises multi-frame chunked
  // resource transport end-to-end (or direct if all fit the 64KiB budget).
  const fullWindow = await pullWindow({ windowMs: 30000, maxFrames: 16 });
  const full = await collectFrames(fullWindow, 'fullWindow');
  summary.checks.fullWindowFields =
    fullWindow.requestedWindowMs === 30000 &&
    fullWindow.endMs === 0 &&
    fullWindow.availableWindowMs >= 29500 &&
    fullWindow.availableWindowMs <= 30000 &&
    fullWindow.degraded === true &&
    hasReason(fullWindow, 'frames_omitted_for_max_frames') &&
    hasLimitation(fullWindow, 'frames_omitted_for_max_frames') &&
    fullWindow.staleGeometry === false &&
    fullWindow.stats &&
    fullWindow.stats.historyWindowMs === 30000 &&
    fullWindow.stats.historyFramesReturned >= 16;
  summary.checks.fullWindowFrames =
    full.frames.length === 16 &&
    Number(fullWindow.count) === 16 &&
    framesAscending(full.frames) &&
    full.frames.every((entry) => entry.isJpeg && entry.bytes > 0) &&
    fullWindow.oldestCapturedAtUs === Number(full.frames[0].meta.capturedAtUs) &&
    fullWindow.newestCapturedAtUs === Number(full.frames[15].meta.capturedAtUs);
  summary.checks.fullWindowTransportIntegrity =
    full.meta.mode === 'direct'
      ? true
      : Boolean(
          full.meta.chunkedIntegrity &&
            full.meta.chunkedIntegrity.transport === 'chunked' &&
            full.meta.chunkedIntegrity.chunkSizeBytes === 16384 &&
            full.meta.chunkedIntegrity.manifestCount === 16 &&
            full.meta.chunkedIntegrity.sumChunks === full.meta.chunkedIntegrity.resourceChunkCount &&
            full.meta.chunkedIntegrity.sumBytes === full.meta.chunkedIntegrity.resourceTotalBytes &&
            full.meta.chunkedIntegrity.allChunksBounded &&
            full.meta.chunkedIntegrity.chunkShapeOk &&
            full.meta.chunkedIntegrity.allBytesOk &&
            full.meta.chunkedIntegrity.allJpeg,
        );
  summary.checks.fullWindowUsedChunkedTransport =
    full.meta.mode === 'chunked' && full.meta.chunkedIntegrity && full.meta.chunkedIntegrity.sumChunks > 16;

  // endMs offset: newer frames excluded, still bounded within 30s lookback.
  const latestForEnd = await callOk('images.pull', { kind: 'latest' });
  const latestCaptured = latestForEnd.frames && latestForEnd.frames[0]
    ? Number(latestForEnd.frames[0].capturedAtUs)
    : Number(latestForEnd.oldestCapturedAtUs || latestForEnd.newestCapturedAtUs || 0);
  const endWindow = await pullWindow({ windowMs: 30000, endMs: 5000, maxFrames: 16 });
  const end = await collectFrames(endWindow, 'endOffsetWindow');
  summary.checks.endOffsetWindow =
    endWindow.requestedWindowMs === 30000 &&
    endWindow.endMs === 5000 &&
    typeof endWindow.availableWindowMs === 'number' &&
    endWindow.availableWindowMs <= 30000 &&
    end.frames.length >= 4 &&
    end.frames.length === Number(endWindow.count) &&
    framesAscending(end.frames) &&
    end.frames.every((entry) => entry.isJpeg) &&
    latestCaptured > 0 &&
    Number(end.frames[end.frames.length - 1].meta.capturedAtUs) <= latestCaptured - 4_500_000 &&
    endWindow.newestCapturedAtUs === Number(end.frames[end.frames.length - 1].meta.capturedAtUs);

  // Short 2s non-degraded window.
  const shortWindow = await pullWindow({ windowMs: 2000, maxFrames: 16 });
  const short = await collectFrames(shortWindow, 'shortWindow');
  summary.checks.shortWindowNotDegraded =
    shortWindow.requestedWindowMs === 2000 &&
    shortWindow.endMs === 0 &&
    shortWindow.availableWindowMs === 2000 &&
    shortWindow.degraded === false &&
    shortWindow.degradedReasons.length === 0 &&
    shortWindow.staleGeometry === false &&
    short.frames.length >= 2 &&
    short.frames.length <= 16 &&
    framesAscending(short.frames) &&
    Number(short.frames[short.frames.length - 1].meta.capturedAtUs) -
      Number(short.frames[0].meta.capturedAtUs) <= 2_000_000;

  // ---- control.pause clears buffered history and chunked resource ----
  const pause = await callOk('control.pause', {
    commandId: 'history-telemetry-pause',
    reason: 'history e2e pause cleanup check',
  });
  summary.checks.pauseApplied = pause.execution === 'paused' && pause.phase === 'paused';
  const pausedWindowRaw = await pullWindow({ windowMs: 30000, maxFrames: 8 });
  summary.windows.pausedWindow = {
    count: pausedWindowRaw.count,
    degraded: pausedWindowRaw.degraded,
    degradedReasons: pausedWindowRaw.degradedReasons,
    limitations: pausedWindowRaw.limitations,
    availableWindowMs: pausedWindowRaw.availableWindowMs,
    oldestCapturedAtUs: pausedWindowRaw.oldestCapturedAtUs,
    newestCapturedAtUs: pausedWindowRaw.newestCapturedAtUs,
  };
  summary.checks.pauseClearedWindow =
    Number(pausedWindowRaw.count) === 0 &&
    pausedWindowRaw.degraded === true &&
    hasReason(pausedWindowRaw, 'history_empty') &&
    hasLimitation(pausedWindowRaw, 'history_empty') &&
    pausedWindowRaw.availableWindowMs === 0 &&
    pausedWindowRaw.oldestCapturedAtUs === 0 &&
    pausedWindowRaw.newestCapturedAtUs === 0;
  const pausedLatest = await callOk('images.pull', { kind: 'latest' });
  summary.checks.pauseClearedLatest = Number(pausedLatest.count) === 0;
  if (full.meta.mode === 'chunked' && full.meta.chunkedIntegrity) {
    const firstEntry = full.meta.frames && full.meta.frames[0];
    const chunkAfterPause = await call('images.chunk', {
      resourceId: full.meta.chunkedIntegrity.resourceId,
      transferId: firstEntry.transferId,
      chunkIndex: 0,
    });
    summary.windows.chunkAfterPause = chunkAfterPause.error || chunkAfterPause.result;
    summary.checks.pauseInvalidatedChunkResource =
      Boolean(chunkAfterPause.error) &&
      chunkAfterPause.error.data &&
      chunkAfterPause.error.data.ocuCode === 'images/unavailable';
  } else {
    summary.checks.pauseInvalidatedChunkResource = true;
  }

  await call('session.stop', { commandId: 'history-telemetry-stop' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  try {
    if (socket) socket.end();
  } catch {}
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
fs.writeFileSync(path.join(outDir, 'history-telemetry-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
