// Shared helpers for driving the Skydive Electron reference host over CDP.
// No external dependencies; requires Node.js >= 22 (global fetch + WebSocket).

import process from 'node:process';

export const DEFAULT_CDP_URL = process.env.SKYDIVE_CDP_URL || 'http://127.0.0.1:9222';
export const RENDERER_MATCH = 'renderer/index.html';
export const INDICATOR_MATCH = 'indicator.html';

export function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export async function waitFor(predicate, { timeoutMs = 15000, intervalMs = 250, label = 'condition' } = {}) {
  const started = Date.now();
  let lastError = null;
  for (;;) {
    try {
      const value = await predicate();
      lastError = null;
      if (value) {
        return value;
      }
    } catch (error) {
      lastError = error;
    }
    if (Date.now() - started >= timeoutMs) {
      const detail = lastError ? `; lastError=${lastError.message}` : '';
      throw new Error(`Timed out after ${timeoutMs}ms waiting for ${label}${detail}`);
    }
    await sleep(intervalMs);
  }
}

export async function fetchJson(url, timeoutMs = 2000) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const response = await fetch(url, { signal: controller.signal });
    if (!response.ok) {
      throw new Error(`HTTP ${response.status} for ${url}`);
    }
    return await response.json();
  } finally {
    clearTimeout(timer);
  }
}

export async function getTargets(baseUrl = DEFAULT_CDP_URL) {
  return fetchJson(`${String(baseUrl).replace(/\/+$/, '')}/json`);
}

export function findTarget(targets, match = RENDERER_MATCH, type = 'page') {
  return (
    targets.find(
      (target) =>
        target &&
        target.type === type &&
        typeof target.url === 'string' &&
        target.url.includes(match) &&
        typeof target.webSocketDebuggerUrl === 'string',
    ) || null
  );
}

export class CdpClient {
  constructor(ws, target) {
    this.ws = ws;
    this.target = target;
    this.nextId = 1;
    this.pending = new Map();
    this.ws.onmessage = (event) => {
      let message;
      try {
        message = JSON.parse(typeof event.data === 'string' ? event.data : String(event.data));
      } catch {
        return;
      }
      if (!message || !message.id || !this.pending.has(message.id)) {
        return;
      }
      const { resolve, reject, timer } = this.pending.get(message.id);
      this.pending.delete(message.id);
      clearTimeout(timer);
      if (message.error) {
        reject(new Error(`CDP error ${message.error.code ?? ''}: ${message.error.message ?? 'unknown'}`));
      } else {
        resolve(message.result);
      }
    };
    this.ws.onclose = () => {
      for (const { reject, timer } of this.pending.values()) {
        clearTimeout(timer);
        reject(new Error('CDP WebSocket closed'));
      }
      this.pending.clear();
    };
  }

  static async connect({ baseUrl = DEFAULT_CDP_URL, match = RENDERER_MATCH, type = 'page', timeoutMs = 15000 } = {}) {
    const target = await waitFor(
      async () => {
        const targets = await getTargets(baseUrl);
        return findTarget(targets, match, type);
      },
      { timeoutMs, intervalMs: 300, label: `CDP target "${match}" on ${baseUrl}` },
    );

    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('CDP WebSocket open timed out')), 5000);
      ws.onopen = () => {
        clearTimeout(timer);
        resolve();
      };
      ws.onerror = () => {
        clearTimeout(timer);
        reject(new Error('CDP WebSocket failed to open'));
      };
    });

    const client = new CdpClient(ws, target);
    await client.send('Runtime.enable');
    return client;
  }

  send(method, params = {}, timeoutMs = 30000) {
    return new Promise((resolve, reject) => {
      if (this.ws.readyState !== 1) {
        reject(new Error('CDP WebSocket is not open'));
        return;
      }
      const id = this.nextId;
      this.nextId += 1;
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`CDP timeout for ${method} (${timeoutMs}ms)`));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  async evaluate(expression, timeoutMs = 30000) {
    const result = await this.send(
      'Runtime.evaluate',
      { expression, returnByValue: true, awaitPromise: true },
      timeoutMs,
    );
    if (result && result.exceptionDetails) {
      const description =
        (result.exceptionDetails.exception && result.exceptionDetails.exception.description) ||
        result.exceptionDetails.text ||
        'evaluation exception';
      throw new Error(`CDP evaluate failed: ${description}`);
    }
    return result && result.result ? result.result.value : undefined;
  }

  async evaluateJson(expression, timeoutMs = 30000) {
    const raw = await this.evaluate(expression, timeoutMs);
    if (raw === undefined || raw === null) {
      return raw;
    }
    return JSON.parse(raw);
  }

  close() {
    try {
      this.ws.close();
    } catch {
      // Ignore close failures.
    }
  }
}

export const SNAPSHOT_EXPRESSION = `(() => {
  const el = (selector) => document.querySelector(selector);
  const text = (selector) => { const node = el(selector); return node ? node.textContent.trim() : null; };
  const disabled = (selector) => { const node = el(selector); return node ? Boolean(node.disabled) : null; };
  const rows = (selector) => Array.from(document.querySelectorAll(selector + ' tr')).map((tr) =>
    Array.from(tr.cells).map((cell) => cell.textContent.trim())
  );
  const video = el('#remote-video');
  return JSON.stringify({
    title: document.title,
    url: location.href,
    status: {
      runtime: text('#runtime-status'),
      connection: text('#connection-status'),
      bridge: text('#bridge-status'),
      detail: text('#status-detail'),
      pipes: text('#webrtc-pipes-state'),
    },
    negotiation: {
      startDisabled: disabled('#start-negotiation'),
      closeDisabled: disabled('#close-negotiation'),
    },
    signaling: { state: text('#signaling-state'), detail: text('#signaling-detail') },
    datachannel: { state: text('#datachannel-state'), controlResult: text('#control-result') },
    videoTrack: {
      state: text('#video-track-state'),
      metrics: text('#video-metrics'),
      note: text('#video-note'),
      video: video ? {
        width: video.videoWidth,
        height: video.videoHeight,
        currentTime: video.currentTime,
        readyState: video.readyState,
        paused: video.paused,
        hasSrcObject: Boolean(video.srcObject),
      } : null,
    },
    frameMeta: {
      id: text('#frame-meta-id'),
      pts: text('#frame-meta-pts'),
      keyframe: text('#frame-meta-keyframe'),
      geometry: text('#frame-meta-geometry'),
      interruption: text('#frame-meta-interruption'),
    },
    session: {
      id: text('#session-id'),
      epoch: text('#session-epoch'),
      revision: text('#session-revision'),
      phase: text('#session-phase'),
      media: text('#session-media'),
      execution: text('#session-execution'),
      control: text('#session-control'),
      pauseReason: text('#session-pause-reason'),
      detail: text('#session-detail'),
      startDisabled: disabled('#session-start'),
      stopDisabled: disabled('#session-stop'),
    },
    media: {
      state: text('#media-state'),
      scope: text('#media-scope'),
      captureBackend: text('#media-capture-backend'),
      encoder: text('#media-encoder'),
      requested: text('#media-requested'),
      actual: text('#media-actual'),
      droppedFrames: text('#media-dropped-frames'),
      lastError: text('#media-last-error'),
      waiting: text('#media-waiting'),
      error: text('#media-error'),
      startDisabled: disabled('#media-start'),
      stopDisabled: disabled('#media-stop'),
    },
    observe: {
      summary: text('#observe-summary'),
      error: text('#observe-error'),
      snapshotId: text('#observe-snapshot-id'),
      observationRevision: text('#observe-observation-revision'),
      geometryRevision: text('#observe-geometry-revision'),
      windowId: text('#observe-window-id-result'),
      pid: text('#observe-pid'),
      bounds: text('#observe-window-bounds'),
      focusedSummary: text('#observe-focused-summary'),
      selectedText: text('#observe-selected-text'),
      treeTruncated: text('#observe-tree-truncated'),
      elements: rows('#observe-elements-body'),
    },
    action: {
      queueCount: text('#action-queue-count'),
      streamStatus: text('#action-stream-status'),
      streamNote: text('#action-stream-note'),
      error: text('#action-error'),
      formError: text('#action-form-error'),
      snapshotId: text('#action-snapshot-id'),
      submitDisabled: disabled('#action-submit'),
      results: rows('#action-results-body'),
    },
  });
})()`;

export async function readUiSnapshot(client) {
  return client.evaluateJson(SNAPSHOT_EXPRESSION);
}

export async function installPeerConnectionCapture(client) {
  const installed = await client.evaluate(`(() => {
    if (!window.__skydiveTestTiming) {
      window.__skydiveTestTiming = {
        negotiationClickAt: null,
        datachannelOpenAt: null,
        mediaClickAt: null,
        firstVideoFrameAt: null,
      };
    }
    if (window.__skydiveTestHookInstalled) {
      return true;
    }
    const Orig = window.RTCPeerConnection;
    if (typeof Orig !== 'function') {
      return false;
    }
    window.__skydiveTestPcs = [];
    window.__skydiveTestPcConfigs = [];
    window.RTCPeerConnection = new Proxy(Orig, {
      construct(target, args) {
        try {
          window.__skydiveTestPcConfigs.push(
            args && args[0] !== undefined ? JSON.parse(JSON.stringify(args[0])) : null,
          );
        } catch {
          window.__skydiveTestPcConfigs.push('unserializable-config');
        }
        const pc = Reflect.construct(target, args, target);
        window.__skydiveTestPcs.push(pc);
        return pc;
      },
    });
    if (!window.__skydiveTestDataChannelTimingPatched && Orig.prototype && typeof Orig.prototype.createDataChannel === 'function') {
      const origCreateDataChannel = Orig.prototype.createDataChannel;
      Orig.prototype.createDataChannel = function(...args) {
        const channel = origCreateDataChannel.apply(this, args);
        try {
          if (channel && typeof channel.addEventListener === 'function') {
            channel.addEventListener('open', () => {
              if (window.__skydiveTestTiming && window.__skydiveTestTiming.datachannelOpenAt == null) {
                window.__skydiveTestTiming.datachannelOpenAt = performance.now();
              }
            });
          }
        } catch {
          // keep channel usable even if timing hook fails
        }
        return channel;
      };
      window.__skydiveTestDataChannelTimingPatched = true;
    }
    window.__skydiveTestHookInstalled = true;
    return true;
  })()`);
  return Boolean(installed);
}

export async function clickNegotiationStartWithTiming(client) {
  return client.evaluate(`(() => {
    if (!window.__skydiveTestTiming) {
      window.__skydiveTestTiming = {
        negotiationClickAt: null,
        datachannelOpenAt: null,
        mediaClickAt: null,
        firstVideoFrameAt: null,
      };
    }
    const node = document.querySelector('#start-negotiation');
    if (!node) throw new Error('missing #start-negotiation');
    if (node.disabled) throw new Error('#start-negotiation is disabled');
    window.__skydiveTestTiming.negotiationClickAt = performance.now();
    node.click();
    return true;
  })()`);
}

export async function clickMediaStartWithFirstFrameTiming(client) {
  return client.evaluate(`(() => {
    if (!window.__skydiveTestTiming) {
      window.__skydiveTestTiming = {
        negotiationClickAt: null,
        datachannelOpenAt: null,
        mediaClickAt: null,
        firstVideoFrameAt: null,
      };
    }
    const timing = window.__skydiveTestTiming;
    const video = document.querySelector('#remote-video');
    const button = document.querySelector('#media-start');
    if (!button) throw new Error('missing #media-start');
    if (button.disabled) throw new Error('#media-start is disabled');
    timing.mediaClickAt = performance.now();
    timing.firstVideoFrameAt = null;
    if (video && typeof video.requestVideoFrameCallback === 'function') {
      const onFrame = (now) => {
        if (timing.firstVideoFrameAt != null) return;
        if (timing.mediaClickAt != null && now >= timing.mediaClickAt) {
          timing.firstVideoFrameAt = now;
          return;
        }
        video.requestVideoFrameCallback(onFrame);
      };
      video.requestVideoFrameCallback(onFrame);
    }
    button.click();
    return true;
  })()`);
}

export async function readRendererTiming(client) {
  const timing = await client.evaluateJson(
    `JSON.stringify(window.__skydiveTestTiming || null)`,
  );
  if (!timing) return null;
  const diff = (end, start) =>
    Number.isFinite(end) && Number.isFinite(start) && end >= start
      ? Math.round((end - start) * 1000) / 1000
      : null;
  return {
    ...timing,
    signalToDatachannelMs: diff(timing.datachannelOpenAt, timing.negotiationClickAt),
    firstFrameLatencyMs: diff(timing.firstVideoFrameAt, timing.mediaClickAt),
  };
}

export async function getStatusSnapshot(client) {
  return client.evaluateJson(
    `(async () => JSON.stringify(await globalThis.skydiveHost.getStatus()))()`,
  );
}

const SDP_EVIDENCE_EXPRESSION = `(async () => {
  const configs = window.__skydiveTestPcConfigs || [];
  const pcs = window.__skydiveTestPcs || [];
  const results = [];
  for (let index = 0; index < pcs.length; index += 1) {
    const pc = pcs[index];
    const stats = {
      candidatePairs: [],
      localCandidates: [],
      remoteCandidates: [],
      transports: [],
      codecs: [],
    };
    try {
      const report = await pc.getStats();
      report.forEach((entry) => {
        if (entry.type === 'candidate-pair') {
          stats.candidatePairs.push({
            id: entry.id,
            state: entry.state,
            nominated: entry.nominated,
            selected: false,
            localCandidateId: entry.localCandidateId,
            remoteCandidateId: entry.remoteCandidateId,
            priority: entry.priority,
            bytesSent: entry.bytesSent,
            bytesReceived: entry.bytesReceived,
            requestsSent: entry.requestsSent,
            responsesReceived: entry.responsesReceived,
          });
        } else if (entry.type === 'local-candidate' || entry.type === 'remote-candidate') {
          const target = entry.type === 'local-candidate' ? stats.localCandidates : stats.remoteCandidates;
          target.push({
            id: entry.id,
            candidateType: entry.candidateType,
            protocol: entry.protocol,
            address: entry.address,
            ip: entry.ip,
            port: entry.port,
            networkType: entry.networkType,
            url: entry.url,
            relatedAddress: entry.relatedAddress,
            relatedPort: entry.relatedPort,
          });
        } else if (entry.type === 'transport') {
          stats.transports.push({
            id: entry.id,
            dtlsState: entry.dtlsState,
            iceState: entry.iceState,
            selectedCandidatePairId: entry.selectedCandidatePairId,
            bytesSent: entry.bytesSent,
            bytesReceived: entry.bytesReceived,
          });
        } else if (entry.type === 'codec') {
          stats.codecs.push({
            id: entry.id,
            mimeType: entry.mimeType,
            payloadType: entry.payloadType,
            clockRate: entry.clockRate,
            sdpFmtpLine: entry.sdpFmtpLine,
          });
        }
      });
      const selectedIds = new Set(
        stats.transports.map((transport) => transport.selectedCandidatePairId).filter(Boolean),
      );
      stats.candidatePairs.forEach((pair) => {
        if (selectedIds.has(pair.id)) {
          pair.selected = true;
        }
      });
    } catch (error) {
      stats.error = String((error && error.message) || error);
    }
    results.push({
      index,
      connectionState: pc.connectionState,
      iceConnectionState: pc.iceConnectionState,
      iceGatheringState: pc.iceGatheringState,
      signalingState: pc.signalingState,
      localDescriptionType: pc.localDescription ? pc.localDescription.type : null,
      remoteDescriptionType: pc.remoteDescription ? pc.remoteDescription.type : null,
      localSdp: pc.localDescription ? pc.localDescription.sdp : null,
      remoteSdp: pc.remoteDescription ? pc.remoteDescription.sdp : null,
      stats,
    });
  }
  return JSON.stringify({ configs, pcs: results });
})()`;

export async function collectSdpEvidence(client) {
  return client.evaluateJson(SDP_EVIDENCE_EXPRESSION, 20000);
}

export function extractSdpCandidateLines(sdp) {
  if (typeof sdp !== 'string') {
    return [];
  }
  return sdp
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0)
    .filter(
      (line) =>
        /^a=candidate:/i.test(line) ||
        /^a=end-of-candidates/i.test(line) ||
        /^c=/i.test(line) ||
        /^m=/i.test(line) ||
        /^a=group:/i.test(line) ||
        /^a=mid:/i.test(line) ||
        /^a=setup:/i.test(line) ||
        /^a=ice-options:/i.test(line) ||
        /^a=rtpmap:\d+\s+H264\//i.test(line),
    );
}

export function parseCandidateLine(line) {
  const match = /^a=candidate:(\S+)\s+(\d+)\s+(\S+)\s+(\d+)\s+(\S+)\s+(\d+)\s+typ\s+(\S+)(.*)$/i.exec(line);
  if (!match) {
    return null;
  }
  const parsed = {
    foundation: match[1],
    component: match[2],
    transport: match[3],
    priority: match[4],
    address: match[5],
    port: Number(match[6]),
    type: match[7],
    raw: line,
  };
  const rest = match[8] || '';
  const raddr = /\braddr\s+(\S+)/i.exec(rest);
  const rport = /\brport\s+(\d+)/i.exec(rest);
  if (raddr) parsed.relatedAddress = raddr[1];
  if (rport) parsed.relatedPort = Number(rport[1]);
  return parsed;
}

export function buildSdpSummary(rawEvidence) {
  const pcs = (rawEvidence && rawEvidence.pcs) || [];
  return {
    configs: (rawEvidence && rawEvidence.configs) || [],
    pcs: pcs.map((pc) => {
      const localLines = extractSdpCandidateLines(pc.localSdp);
      const remoteLines = extractSdpCandidateLines(pc.remoteSdp);
      return {
        index: pc.index,
        connectionState: pc.connectionState,
        iceConnectionState: pc.iceConnectionState,
        iceGatheringState: pc.iceGatheringState,
        signalingState: pc.signalingState,
        localDescriptionType: pc.localDescriptionType,
        remoteDescriptionType: pc.remoteDescriptionType,
        localCandidateLines: localLines.filter((line) => /^a=candidate:/i.test(line)),
        remoteCandidateLines: remoteLines.filter((line) => /^a=candidate:/i.test(line)),
        localCandidateAddresses: localLines
          .filter((line) => /^a=candidate:/i.test(line))
          .map(parseCandidateLine)
          .filter(Boolean),
        remoteCandidateAddresses: remoteLines
          .filter((line) => /^a=candidate:/i.test(line))
          .map(parseCandidateLine)
          .filter(Boolean),
        localSdpLines: localLines,
        remoteSdpLines: remoteLines,
        stats: pc.stats,
      };
    }),
  };
}

export async function getVideoInfo(client) {
  return client.evaluateJson(`(() => {
    const video = document.querySelector('#remote-video');
    if (!video) return JSON.stringify({ error: 'video element not found' });
    return JSON.stringify({
      width: video.videoWidth,
      height: video.videoHeight,
      currentTime: video.currentTime,
      readyState: video.readyState,
      paused: video.paused,
      hasSrcObject: Boolean(video.srcObject),
    });
  })()`);
}

// rects: [{ label, x, y, w, h }] in physical primary-display pixels when
// screenWidth/screenHeight are supplied; otherwise interpreted as video pixels.
export async function sampleVideoRects(client, rects, { screenWidth, screenHeight } = {}) {
  const video = await getVideoInfo(client);
  if (!video || !video.width || !video.height) {
    return { error: 'no_video_dimensions', video };
  }
  const srcWidth = Number.isFinite(screenWidth) && screenWidth > 0 ? screenWidth : video.width;
  const srcHeight = Number.isFinite(screenHeight) && screenHeight > 0 ? screenHeight : video.height;
  const scaleX = video.width / srcWidth;
  const scaleY = video.height / srcHeight;

  const mapped = [];
  for (const rect of rects) {
    const x = Math.max(0, Math.min(video.width - 1, Math.round(rect.x * scaleX)));
    const y = Math.max(0, Math.min(video.height - 1, Math.round(rect.y * scaleY)));
    const w = Math.max(1, Math.min(video.width - x, Math.round(rect.w * scaleX)));
    const h = Math.max(1, Math.min(video.height - y, Math.round(rect.h * scaleY)));
    mapped.push({
      label: rect.label,
      sourceRect: { x: rect.x, y: rect.y, w: rect.w, h: rect.h },
      videoRect: { x, y, w, h },
    });
  }

  const expression = `(() => {
    const video = document.querySelector('#remote-video');
    const W = video.videoWidth;
    const H = video.videoHeight;
    const canvas = document.createElement('canvas');
    canvas.width = W;
    canvas.height = H;
    const context = canvas.getContext('2d', { willReadFrequently: true });
    context.drawImage(video, 0, 0, W, H);
    const currentTimeAtDraw = video.currentTime;
    const data = context.getImageData(0, 0, W, H).data;
    const round = (value, digits = 2) => {
      const factor = 10 ** digits;
      return Math.round(value * factor) / factor;
    };
    const statsFor = (x, y, w, h) => {
      let sumR = 0, sumG = 0, sumB = 0, sumL = 0;
      let minL = 255, maxL = 0, bright = 0, white = 0, dark = 0, red = 0, slate = 0;
      const n = w * h;
      for (let yy = y; yy < y + h; yy += 1) {
        let offset = (yy * W + x) * 4;
        for (let xx = 0; xx < w; xx += 1, offset += 4) {
          const r = data[offset], g = data[offset + 1], b = data[offset + 2];
          const luma = 0.299 * r + 0.587 * g + 0.114 * b;
          sumR += r;
          sumG += g;
          sumB += b;
          sumL += luma;
          if (luma < minL) minL = luma;
          if (luma > maxL) maxL = luma;
          if (luma >= 180) bright += 1;
          if (luma <= 40) dark += 1;
          if (r >= 220 && g >= 220 && b >= 220) white += 1;
          if (r >= 150 && g <= 110 && b <= 110) red += 1;
          if (Math.abs(r - 31) <= 12 && Math.abs(g - 41) <= 12 && Math.abs(b - 55) <= 12) slate += 1;
        }
      }
      return {
        pixels: n,
        avgRGB: [round(sumR / n), round(sumG / n), round(sumB / n)],
        avgLuma: round(sumL / n),
        minLuma: round(minL),
        maxLuma: round(maxL),
        brightPixels: bright,
        brightPct: round((100 * bright) / n),
        whitePixels: white,
        whitePct: round((100 * white) / n),
        darkPixels: dark,
        darkPct: round((100 * dark) / n),
        redPixels: red,
        redPct: round((100 * red) / n),
        slatePixels: slate,
        slatePct: round((100 * slate) / n),
      };
    };
    const mapped = ${JSON.stringify(mapped)};
    const samples = mapped.map((item) => {
      const r = item.videoRect;
      return {
        label: item.label,
        sourceRect: item.sourceRect,
        videoRect: r,
        stats: statsFor(r.x, r.y, r.w, r.h),
      };
    });
    return JSON.stringify({
      videoAtSample: {
        width: W,
        height: H,
        currentTime: currentTimeAtDraw,
        readyState: video.readyState,
      },
      samples,
      fullFrame: { videoRect: { x: 0, y: 0, w: W, h: H }, stats: statsFor(0, 0, W, H) },
    });
  })()`;

  const result = await client.evaluateJson(expression, 20000);
  return {
    screen: { width: srcWidth, height: srcHeight },
    video,
    scaleX,
    scaleY,
    ...result,
  };
}

export async function collectFrameStats(client, durationMs = 12000) {
  const expression = `(async () => {
    const durationMs = ${Number(durationMs)};
    const video = document.querySelector('#remote-video');
    if (!video || typeof video.requestVideoFrameCallback !== 'function') {
      return JSON.stringify({ supported: false });
    }
    const startPerf = performance.now();
    const startTime = video.currentTime;
    let frames = 0;
    let first = null;
    let last = null;
    let mediaFirst = null;
    let mediaLast = null;
    const gaps = [];
    let done = false;
    const onFrame = (now, metadata) => {
      frames += 1;
      if (first === null) {
        first = now;
        mediaFirst = metadata && typeof metadata.mediaTime === 'number' ? metadata.mediaTime : null;
      }
      if (last !== null) {
        gaps.push(now - last);
      }
      last = now;
      if (metadata && typeof metadata.mediaTime === 'number') {
        mediaLast = metadata.mediaTime;
      }
      if (!done) {
        video.requestVideoFrameCallback(onFrame);
      }
    };
    video.requestVideoFrameCallback(onFrame);
    await new Promise((resolve) => setTimeout(resolve, durationMs));
    done = true;
    const elapsed = performance.now() - startPerf;
    const sorted = gaps.slice().sort((a, b) => a - b);
    const pick = (q) => (sorted.length ? sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))] : null);
    const sumGap = gaps.reduce((acc, value) => acc + value, 0);
    const round = (value, digits = 2) => (value === null ? null : Math.round(value * 10 ** digits) / 10 ** digits);
    return JSON.stringify({
      supported: true,
      requestedDurationMs: durationMs,
      elapsedMs: round(elapsed),
      frames,
      fps: round(frames > 0 ? (frames * 1000) / elapsed : 0),
      frameGapCount: gaps.length,
      maxGapMs: round(sorted.length ? sorted[sorted.length - 1] : 0),
      meanGapMs: round(gaps.length ? sumGap / gaps.length : null),
      p50GapMs: round(pick(0.5)),
      p95GapMs: round(pick(0.95)),
      p99GapMs: round(pick(0.99)),
      gapsOver100ms: gaps.filter((gap) => gap > 100).length,
      gapsOver250ms: gaps.filter((gap) => gap > 250).length,
      mediaTimeAdvance: mediaFirst !== null && mediaLast !== null ? round(mediaLast - mediaFirst, 3) : null,
      currentTimeAdvance: round(video.currentTime - startTime, 3),
      videoWidth: video.videoWidth,
      videoHeight: video.videoHeight,
      readyState: video.readyState,
      paused: video.paused,
    });
  })()`;
  return client.evaluateJson(expression, Number(durationMs) + 20000);
}

export async function getIndicatorRendererInfo(baseUrl = DEFAULT_CDP_URL) {
  const targets = await getTargets(baseUrl);
  const target = findTarget(targets, INDICATOR_MATCH, 'page');
  if (!target) {
    return null;
  }
  const client = await CdpClient.connect({ baseUrl, match: INDICATOR_MATCH, type: 'page' });
  try {
    return await client.evaluateJson(`JSON.stringify({
      title: document.title,
      screenX: window.screenX,
      screenY: window.screenY,
      outerWidth: window.outerWidth,
      outerHeight: window.outerHeight,
      innerWidth: window.innerWidth,
      innerHeight: window.innerHeight,
      devicePixelRatio: window.devicePixelRatio,
    })`);
  } finally {
    client.close();
  }
}

export function listIndicatorTargets(targets) {
  return targets
    .filter((target) => target && typeof target.url === 'string' && target.url.includes(INDICATOR_MATCH))
    .map((target) => ({ type: target.type, url: target.url, title: target.title }));
}
