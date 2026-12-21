// Shared process/UI harness for focused Skydive real-device scenarios
// (grant-reuse.mjs, slow-uia.mjs). Mirrors the lifecycle used by e2e.mjs:
// preflight -> temp config -> runtime serve -> fixture -> Electron+CDP ->
// negotiate/session/media -> scenario -> cleanup. Never reads/logs the
// runtime endpoint token.

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  CdpClient,
  INDICATOR_MATCH,
  clickMediaStartWithFirstFrameTiming,
  clickNegotiationStartWithTiming,
  fetchJson,
  findTarget,
  getIndicatorRendererInfo,
  getTargets,
  installPeerConnectionCapture,
  readRendererTiming,
  readUiSnapshot,
  sampleVideoRects,
  sleep,
  waitFor,
} from './cdp.mjs';

const LIB_DIR = path.dirname(fileURLToPath(import.meta.url));
const KIT_DIR = path.resolve(LIB_DIR, '..');
const DEFAULT_REPO = path.resolve(KIT_DIR, '..', '..', '..');
const WIN_SCRIPTS = path.join(KIT_DIR, 'windows');
const FIXTURES_DIR = path.join(KIT_DIR, 'fixtures');

export const MEDIA_EXT_RE = /\.(mp4|m4v|webm|mkv|mov|avi|wmv|flv|h264|264|hevc|h265|mpeg|mpg|ts|m3u8|ogg|ogv|wav|aac)$/i;

export function walkFiles(root, { skipDirs = new Set(), filter = null } = {}) {
  const files = [];
  const stack = [root];
  while (stack.length > 0) {
    const dir = stack.pop();
    let entries;
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      continue;
    }
    for (const entry of entries) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        if (!skipDirs.has(entry.name)) {
          stack.push(full);
        }
      } else if (entry.isFile()) {
        const relative = path.relative(root, full).split(path.sep).join('/');
        if (!filter || filter(relative)) {
          files.push(relative);
        }
      }
    }
  }
  files.sort();
  return files;
}

export function snapshotMediaFiles(repo, outDir) {
  return {
    repoMediaFiles: walkFiles(repo, {
      skipDirs: new Set(['.git', 'node_modules']),
      filter: (relative) => MEDIA_EXT_RE.test(relative),
    }),
    outDirFiles: walkFiles(outDir, { skipDirs: new Set() }),
  };
}

export function diffArrays(before, after) {
  const beforeSet = new Set(before);
  return after.filter((item) => !beforeSet.has(item));
}

export function indicatorExclusion(stats) {
  if (!stats) return null;
  return {
    avgRGB: stats.avgRGB,
    avgLuma: stats.avgLuma,
    brightPct: stats.brightPct,
    redPixels: stats.redPixels,
    redPct: stats.redPct,
    slatePct: stats.slatePct,
    excluded: stats.redPixels === 0 && stats.slatePct < 1 && stats.avgLuma < 200,
  };
}

export function pickSample(result, label) {
  if (!result || !Array.isArray(result.samples)) return null;
  const found = result.samples.find((item) => item.label === label);
  return found ? found.stats : null;
}

export function controlRectFor(rect, gap = 16) {
  return {
    label: 'indicator_control',
    x: Math.max(0, rect.x - rect.width - gap),
    y: rect.y,
    w: rect.width,
    h: rect.height,
  };
}

function createLogger(outDir) {
  return (message) => {
    const line = `[${new Date().toISOString()}] ${message}`;
    console.log(message);
    try {
      fs.appendFileSync(path.join(outDir, 'run.log'), `${line}\n`);
    } catch {
      // outDir may not exist during very early preflight.
    }
  };
}

function waitExit(info, timeoutMs) {
  return new Promise((resolve) => {
    if (!info || info.exited) {
      resolve(true);
      return;
    }
    const started = Date.now();
    const timer = setInterval(() => {
      if (info.exited) {
        clearInterval(timer);
        resolve(true);
      } else if (Date.now() - started >= timeoutMs) {
        clearInterval(timer);
        resolve(false);
      }
    }, 100);
  });
}

async function closeBrowserViaCdp(baseUrl) {
  const version = await fetchJson(`${baseUrl}/json/version`, 2000);
  if (!version || !version.webSocketDebuggerUrl) {
    throw new Error('No browser WebSocket debugger URL');
  }
  const ws = new WebSocket(version.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('browser CDP open timeout')), 3000);
    ws.onopen = () => {
      clearTimeout(timer);
      resolve();
    };
    ws.onerror = () => {
      clearTimeout(timer);
      reject(new Error('browser CDP open error'));
    };
  });
  ws.send(JSON.stringify({ id: 1, method: 'Browser.close' }));
  await sleep(400);
  try {
    ws.close();
  } catch {
    // ignore
  }
}

export class RealtimeHarness {
  constructor(options = {}) {
    this.name = String(options.name || 'scenario');
    this.repo = path.resolve(String(options.repo || DEFAULT_REPO));
    const stamp = new Date().toISOString().replace(/[:.]/g, '-');
    this.outDir = path.resolve(
      String(options.outDir || path.join(os.tmpdir(), `skydive-${this.name}-${stamp}`)),
    );
    this.cdpPort = Number.isFinite(Number(options.cdpPort)) ? Number(options.cdpPort) : 9222;
    this.cdpUrl = String(options.cdpUrl || `http://127.0.0.1:${this.cdpPort}`);
    this.runtimeExe = path.resolve(
      String(options.runtimeExe || path.join(this.repo, 'dist', 'windows', 'amd64', 'open-computer-use.exe')),
    );
    this.electronExe = path.resolve(
      String(
        options.electronExe ||
          path.join(this.repo, 'clients', 'electron', 'node_modules', 'electron', 'dist', 'electron.exe'),
      ),
    );
    this.electronDir = path.resolve(String(options.electronDir || path.join(this.repo, 'clients', 'electron')));
    this.fixtureKind = String(options.fixtureKind || 'wpf').toLowerCase();
    this.fixtureTitle = String(options.fixtureTitle || 'OCU Skydive Test Fixture');
    this.fixtureClickedTitle = String(options.fixtureClickedTitle || `${this.fixtureTitle} Clicked`);
    this.fixtureArgs = Array.isArray(options.fixtureArgs) ? options.fixtureArgs.map(String) : [];
    this.runtimeEnv =
      options.runtimeEnv && typeof options.runtimeEnv === 'object' && !Array.isArray(options.runtimeEnv)
        ? { ...options.runtimeEnv }
        : null;
    this.electronEnv =
      options.electronEnv && typeof options.electronEnv === 'object' && !Array.isArray(options.electronEnv)
        ? { ...options.electronEnv }
        : null;
    this.fixtureX = Number.isFinite(Number(options.fixtureX)) ? Number(options.fixtureX) : 40;
    this.fixtureY = Number.isFinite(Number(options.fixtureY)) ? Number(options.fixtureY) : 820;
    this.fixtureWidth = Number.isFinite(Number(options.fixtureWidth)) ? Number(options.fixtureWidth) : 420;
    this.fixtureHeight = Number.isFinite(Number(options.fixtureHeight)) ? Number(options.fixtureHeight) : 220;
    this.createProtectedConfig = Boolean(options.createProtectedConfig);
    this.protectedProcessName = String(options.protectedProcessName || 'powershell');
    this.localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), 'AppData', 'Local');
    this.ocuLocalDir = path.join(this.localAppData, 'OpenComputerUse');
    this.endpointPath = path.join(this.ocuLocalDir, 'runtime', 'endpoint.json');
    this.protectedConfigPath = path.join(this.ocuLocalDir, 'protected-targets.json');
    this.clickFile = path.join(this.outDir, 'fixture-clicked.txt');

    this.runtimeInfo = null;
    this.fixtureInfo = null;
    this.electronInfo = null;
    this.client = null;
    this.createdProtectedConfig = false;
    this.preflightPids = [];
    this.log = createLogger(this.outDir);
  }

  saveJson(name, data) {
    const target = path.join(this.outDir, name);
    fs.writeFileSync(target, JSON.stringify(data, null, 2));
    return target;
  }

  readJsonFile(file) {
    return JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
  }

  runPowerShell(scriptName, scriptArgs, timeoutMs = 30000) {
    const fullArgs = [
      '-NoProfile',
      '-ExecutionPolicy',
      'Bypass',
      '-File',
      path.join(WIN_SCRIPTS, scriptName),
      ...scriptArgs,
    ];
    const result = spawnSync('powershell.exe', fullArgs, {
      cwd: this.repo,
      encoding: 'utf8',
      windowsHide: true,
      timeout: timeoutMs,
    });
    return {
      status: result.status,
      signal: result.signal,
      stdout: (result.stdout || '').replace(/^\uFEFF/, ''),
      stderr: (result.stderr || '').replace(/^\uFEFF/, ''),
      error: result.error ? String(result.error.message || result.error) : null,
    };
  }

  runPowerShellJson(scriptName, scriptArgs, timeoutMs = 30000) {
    const result = this.runPowerShell(scriptName, scriptArgs, timeoutMs);
    if (result.error || result.status !== 0) {
      throw new Error(
        `${scriptName} failed (status=${result.status}): ${(result.stderr || result.error || '').trim().slice(0, 600)}`,
      );
    }
    const text = (result.stdout || '').trim();
    try {
      return JSON.parse(text);
    } catch (error) {
      throw new Error(
        `${scriptName} returned invalid JSON: ${String((error && error.message) || error)}; stdout=${text.slice(0, 300)}`,
      );
    }
  }

  getWindows(pids = []) {
    const scriptArgs = [];
    if (pids.length > 0) {
      scriptArgs.push('-PidList', pids.join(','));
    }
    return this.runPowerShellJson('window-info.ps1', scriptArgs);
  }

  helperPids() {
    const result = spawnSync(
      'powershell.exe',
      [
        '-NoProfile',
        '-Command',
        "@(Get-Process -Name 'ocu-native-helper' -ErrorAction SilentlyContinue | ForEach-Object { $_.Id }) -join ','",
      ],
      { encoding: 'utf8', windowsHide: true, timeout: 10000 },
    );
    return (result.stdout || '')
      .trim()
      .split(',')
      .map((part) => Number(part.trim()))
      .filter((value) => Number.isInteger(value) && value > 0);
  }

  processList() {
    const command =
      "Get-CimInstance Win32_Process -Filter \"Name='open-computer-use.exe' OR Name='ocu-native-helper.exe' OR Name='electron.exe'\" -ErrorAction SilentlyContinue | Select-Object ProcessId,Name,ExecutablePath,CommandLine | ConvertTo-Json -Compress";
    const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', command], {
      encoding: 'utf8',
      windowsHide: true,
      timeout: 15000,
    });
    const text = (result.stdout || '').trim();
    if (!text) return [];
    try {
      const parsed = JSON.parse(text);
      const list = Array.isArray(parsed) ? parsed : [parsed];
      return list.map((item) => ({
        pid: item.ProcessId,
        name: item.Name,
        path: item.ExecutablePath || null,
        commandLine: item.CommandLine || null,
      }));
    } catch {
      return [{ parseError: text.slice(0, 200) }];
    }
  }

  spawnLogged(name, exe, exeArgs, { cwd = this.repo, env = null } = {}) {
    const stdoutPath = path.join(this.outDir, `${name}.stdout.log`);
    const stderrPath = path.join(this.outDir, `${name}.stderr.log`);
    const outStream = fs.createWriteStream(stdoutPath);
    const errStream = fs.createWriteStream(stderrPath);
    const child = spawn(exe, exeArgs, {
      cwd,
      env: env ? { ...process.env, ...env } : process.env,
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
    });
    child.stdout.pipe(outStream);
    child.stderr.pipe(errStream);
    const info = {
      name,
      pid: child.pid,
      exe,
      args: exeArgs,
      stdoutPath,
      stderrPath,
      exited: false,
      exitCode: null,
      signal: null,
      spawnError: null,
    };
    child.on('error', (error) => {
      info.spawnError = String((error && error.message) || error);
    });
    child.on('exit', (code, signal) => {
      info.exited = true;
      info.exitCode = code;
      info.signal = signal;
      info.exitedAt = new Date().toISOString();
    });
    return info;
  }

  async init() {
    if (!fs.existsSync(this.runtimeExe)) throw new Error(`Runtime executable not found: ${this.runtimeExe}`);
    if (!fs.existsSync(this.electronExe)) throw new Error(`Electron executable not found: ${this.electronExe}`);
    if (!fs.existsSync(this.electronDir)) throw new Error(`Electron app directory not found: ${this.electronDir}`);
    if (fs.existsSync(this.endpointPath)) {
      throw new Error(`Refusing to run: runtime endpoint already exists at ${this.endpointPath}`);
    }
    if (fs.existsSync(this.protectedConfigPath)) {
      throw new Error(`Refusing to run: protected-targets config already exists at ${this.protectedConfigPath}`);
    }
    let cdpResponding = false;
    try {
      await fetchJson(`${this.cdpUrl}/json`, 800);
      cdpResponding = true;
    } catch {
      cdpResponding = false;
    }
    if (cdpResponding) throw new Error(`Refusing to run: CDP endpoint ${this.cdpUrl} is already responding`);

    const preexisting = this.processList();
    this.preflightPids = preexisting.map((item) => item && item.pid).filter((pid) => Number.isInteger(pid));
    const conflicts = preexisting.filter((item) => {
      if (!item) return false;
      if (item.name === 'ocu-native-helper.exe') return true;
      if (item.name === 'open-computer-use.exe') {
        const cmd = String(item.commandLine || '');
        return (
          String(item.path || '').toLowerCase() === this.runtimeExe.toLowerCase() ||
          /\bruntime\s+(serve|start)\b/i.test(cmd)
        );
      }
      return false;
    });
    if (conflicts.length > 0) {
      throw new Error(`Refusing to run: runtime/helper already running: ${JSON.stringify(conflicts)}`);
    }
    fs.mkdirSync(this.outDir, { recursive: true });
    this.log(`Evidence directory: ${this.outDir}`);
    if (preexisting.length > 0) {
      this.log(
        `Preexisting unrelated matching-name processes (left untouched): ${JSON.stringify(
          preexisting.map((item) => ({ pid: item.pid, name: item.name, path: item.path, commandLine: item.commandLine })),
        )}`,
      );
    }
    if (this.createProtectedConfig) {
      fs.mkdirSync(path.dirname(this.protectedConfigPath), { recursive: true });
      fs.writeFileSync(
        this.protectedConfigPath,
        JSON.stringify(
          { targets: [{ processName: this.protectedProcessName, windowTitle: this.fixtureTitle }] },
          null,
          2,
        ),
      );
      this.createdProtectedConfig = true;
    }
  }

  async startRuntime() {
    this.log('Starting runtime serve...');
    this.runtimeInfo = this.spawnLogged('runtime', this.runtimeExe, ['runtime', 'serve'], {
      cwd: this.repo,
      env: this.runtimeEnv,
    });
    await waitFor(() => fs.existsSync(this.endpointPath), {
      timeoutMs: 12000,
      intervalMs: 150,
      label: 'runtime endpoint.json',
    });
    const version = (spawnSync(this.runtimeExe, ['--version'], { encoding: 'utf8', windowsHide: true }).stdout || '').trim();
    this.log(`Runtime ready (pid=${this.runtimeInfo.pid}).`);
    return { pid: this.runtimeInfo.pid, version };
  }

  async startFixture() {
    const fixtureFile = this.fixtureKind === 'winforms' ? 'winforms-fixture.ps1' : 'wpf-fixture.ps1';
    const fixtureScript = path.join(FIXTURES_DIR, fixtureFile);
    fs.rmSync(this.clickFile, { force: true });
    this.fixtureInfo = this.spawnLogged(
      'fixture',
      'powershell.exe',
      [
        '-NoProfile',
        '-STA',
        '-ExecutionPolicy',
        'Bypass',
        '-WindowStyle',
        'Hidden',
        '-File',
        fixtureScript,
        '-OutFile',
        this.clickFile,
        '-Title',
        this.fixtureTitle,
        '-ClickedTitle',
        this.fixtureClickedTitle,
        '-X',
        String(this.fixtureX),
        '-Y',
        String(this.fixtureY),
        '-Width',
        String(this.fixtureWidth),
        '-Height',
        String(this.fixtureHeight),
        ...this.fixtureArgs,
      ],
      { cwd: this.repo },
    );
    const window = await waitFor(
      async () => {
        const info = this.getWindows([this.fixtureInfo.pid]);
        const match = (info.windows || []).find((w) => w.visible && w.title === this.fixtureTitle);
        return match || null;
      },
      { timeoutMs: 15000, intervalMs: 300, label: 'fixture window' },
    );
    this.log(`Fixture window ready: hwnd=${window.hwnd} rect=${JSON.stringify(window.rect)}`);
    return { pid: this.fixtureInfo.pid, window, clickFile: this.clickFile, script: fixtureScript, extraArgs: this.fixtureArgs };
  }

  async startElectron() {
    this.log('Starting Electron reference host with CDP...');
    this.electronInfo = this.spawnLogged(
      'electron',
      this.electronExe,
      [this.electronDir, `--remote-debugging-port=${this.cdpPort}`],
      { cwd: this.repo, env: this.electronEnv },
    );
    await waitFor(
      async () => {
        try {
          const targets = await getTargets(this.cdpUrl);
          return Boolean(findTarget(targets, 'renderer/index.html', 'page'));
        } catch {
          return false;
        }
      },
      { timeoutMs: 30000, intervalMs: 400, label: 'Electron renderer CDP target' },
    );
    this.client = await CdpClient.connect({ baseUrl: this.cdpUrl });
    this.log(`Electron renderer connected (pid=${this.electronInfo.pid}).`);
    return { pid: this.electronInfo.pid, cdpUrl: this.cdpUrl };
  }

  async clickSelector(selector) {
    return this.client.evaluate(`(() => {
      const node = document.querySelector(${JSON.stringify(selector)});
      if (!node) throw new Error('missing selector');
      if (node.disabled) throw new Error('control is disabled');
      node.click();
      return 'clicked';
    })()`);
  }

  async waitSnapshot(predicate, options) {
    return waitFor(async () => {
      const snapshot = await readUiSnapshot(this.client);
      return predicate(snapshot) ? snapshot : null;
    }, options);
  }

  async negotiate() {
    const hookInstalled = await installPeerConnectionCapture(this.client);
    if (!hookInstalled) throw new Error('Failed to install RTCPeerConnection capture hook');
    await this.waitSnapshot((snapshot) => snapshot.negotiation.startDisabled === false, {
      timeoutMs: 20000,
      label: 'runtime pipes ready (#start-negotiation enabled)',
    });
    await clickNegotiationStartWithTiming(this.client);
    const negotiated = await this.waitSnapshot(
      (snapshot) => {
        const dc = snapshot.datachannel.state || '';
        const signaling = snapshot.signaling.state || '';
        if (dc.includes('initialize + ping ok')) return true;
        if (signaling.includes('Failed') || dc.includes('protocol error')) {
          throw new Error(`negotiation failed: signaling=${signaling} datachannel=${dc}`);
        }
        return false;
      },
      { timeoutMs: 30000, intervalMs: 400, label: 'DataChannel initialize + ping ok' },
    );
    const timing = await readRendererTiming(this.client);
    negotiated.timing = timing;
    this.log(`Negotiation ok: ${negotiated.datachannel.state}; ${negotiated.signaling.state}; signalToDatachannelMs=${timing ? timing.signalToDatachannelMs : null}`);
    return negotiated;
  }

  async startSession() {
    await this.waitSnapshot((snapshot) => snapshot.session.startDisabled === false, {
      timeoutMs: 10000,
      intervalMs: 200,
      label: 'session-start enabled',
    });
    await this.clickSelector('#session-start');
    const started = await this.waitSnapshot(
      (snapshot) => {
        const phase = (snapshot.session.phase || '').trim();
        const id = (snapshot.session.id || '').trim();
        return (phase === 'attached' || phase === 'active') && id && id !== '—' && snapshot.media.startDisabled === false;
      },
      { timeoutMs: 15000, intervalMs: 250, label: 'session attached' },
    );
    this.log(`Session started: id=${started.session.id} phase=${started.session.phase}`);
    return started;
  }

  spawnDialogDriver({
    stateFile,
    releaseFile = '',
    keys = '',
    holdMs = 500,
    timeoutMs = 15000,
    mode = 'keys',
    timeoutWaitMs = 70000,
  }) {
    const scriptArgs = [
      '-NoProfile',
      '-ExecutionPolicy',
      'Bypass',
      '-File',
      path.join(WIN_SCRIPTS, 'dialog-driver.ps1'),
      '-TargetPid',
      String(this.electronInfo.pid),
      '-StateFile',
      stateFile,
      '-Mode',
      mode,
      '-TimeoutMs',
      String(timeoutMs),
      '-HoldMs',
      String(holdMs),
    ];
    if (keys) {
      scriptArgs.push('-Keys', keys);
    }
    if (mode === 'timeout') {
      scriptArgs.push('-TimeoutWaitMs', String(timeoutWaitMs));
    }
    if (releaseFile) {
      scriptArgs.push('-ReleaseFile', releaseFile);
    }
    const child = spawn('powershell.exe', scriptArgs, {
      cwd: this.repo,
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
    });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (chunk) => {
      stdout += chunk.toString('utf8');
    });
    child.stderr.on('data', (chunk) => {
      stderr += chunk.toString('utf8');
    });
    const done = new Promise((resolve) => {
      child.on('exit', (code, signal) => resolve({ code, signal, stdout, stderr }));
      child.on('error', (error) => resolve({ code: null, signal: null, stdout, stderr: `${stderr}\n${String(error)}` }));
    });
    return { child, done };
  }

  async startMedia({ consentStateFile, releaseFile = '', keys = '+{TAB}{ENTER}', holdMs = 400, timeoutMs = 30000 }) {
    fs.rmSync(consentStateFile, { force: true });
    if (releaseFile) fs.rmSync(releaseFile, { force: true });
    const driver = this.spawnDialogDriver({
      stateFile: consentStateFile,
      releaseFile,
      keys,
      holdMs,
      timeoutMs: 15000,
    });
    await this.waitSnapshot((snapshot) => snapshot.media.startDisabled === false, {
      timeoutMs: 8000,
      intervalMs: 200,
      label: 'media-start enabled',
    });
    await clickMediaStartWithFirstFrameTiming(this.client);
    let snapshot;
    try {
      snapshot = await this.waitSnapshot(
        (snapshotValue) => {
          const state = (snapshotValue.media.state || '').trim();
          const video = snapshotValue.videoTrack.video;
          if (state === 'streaming' && video && video.width > 0 && video.height > 0) return true;
          if (snapshotValue.media.error) throw new Error(`media.start error: ${snapshotValue.media.error}`);
          return false;
        },
        { timeoutMs, intervalMs: 300, label: 'media streaming with video' },
      );
    } finally {
      const exit = await driver.done;
      let state = null;
      try {
        if (fs.existsSync(consentStateFile)) state = this.readJsonFile(consentStateFile);
      } catch {
        // ignore
      }
      this.lastConsent = { exitCode: exit.code, signal: exit.signal, state, stdout: exit.stdout.trim().slice(0, 800), stderr: exit.stderr.trim().slice(0, 800) };
    }
    let timing = null;
    try {
      await waitFor(
        async () => {
          const value = await readRendererTiming(this.client);
          return value && value.firstVideoFrameAt != null;
        },
        { timeoutMs: 10000, intervalMs: 100, label: 'first rVFC after media.start' },
      );
    } catch {
      // Timing remains null if rVFC did not fire.
    }
    timing = await readRendererTiming(this.client);
    this.log(
      `Media streaming: backend=${snapshot.media.captureBackend} encoder=${snapshot.media.encoder} actual=${snapshot.media.actual} firstFrameLatencyMs=${timing ? timing.firstFrameLatencyMs : null}`,
    );
    return { snapshot, consent: this.lastConsent, timing };
  }

  async waitVideoReady(timeoutMs = 15000) {
    return this.waitSnapshot(
      (snapshot) => {
        const video = snapshot.videoTrack.video;
        return Boolean(video && video.width > 0 && video.height > 0 && video.readyState >= 2);
      },
      { timeoutMs, intervalMs: 250, label: 'video ready' },
    );
  }

  async stopMedia() {
    const before = await readUiSnapshot(this.client);
    if (before.media.stopDisabled === false) {
      await this.clickSelector('#media-stop');
    }
    const stopped = await this.waitSnapshot(
      (snapshot) => (snapshot.media.state || '').trim() === 'stopped',
      { timeoutMs: 15000, intervalMs: 250, label: 'media stopped' },
    );
    this.log(`media.stop -> ${stopped.media.state}`);
    return stopped;
  }

  async stopSession() {
    const before = await readUiSnapshot(this.client);
    if (before.session.stopDisabled === false) {
      await this.clickSelector('#session-stop');
    }
    const ended = await this.waitSnapshot(
      (snapshot) => (snapshot.session.phase || '').trim() === 'ended',
      { timeoutMs: 15000, intervalMs: 250, label: 'session ended' },
    );
    this.log(`session.stop -> ${ended.session.phase}`);
    return ended;
  }

  async getIndicatorInfo() {
    const winInfo = this.getWindows([this.electronInfo.pid]);
    const electronWindows = winInfo.windows || [];
    const win = electronWindows.find(
      (w) =>
        w.visible &&
        !(w.title || '').startsWith('Skydive Reference Host') &&
        w.rect.width >= 100 &&
        w.rect.width < 500 &&
        w.rect.height >= 24 &&
        w.rect.height < 200,
    ) || null;
    let cdpTarget = null;
    try {
      cdpTarget = await getIndicatorRendererInfo(this.cdpUrl);
    } catch {
      cdpTarget = null;
    }
    let physicalRect = null;
    if (win) {
      physicalRect = { x: win.rect.x, y: win.rect.y, width: win.rect.width, height: win.rect.height };
    } else if (cdpTarget) {
      physicalRect = {
        x: Math.round(cdpTarget.screenX * cdpTarget.devicePixelRatio),
        y: Math.round(cdpTarget.screenY * cdpTarget.devicePixelRatio),
        width: Math.round(cdpTarget.outerWidth * cdpTarget.devicePixelRatio),
        height: Math.round(cdpTarget.outerHeight * cdpTarget.devicePixelRatio),
      };
    }
    return { physicalScreen: winInfo.physicalScreen, win, cdpTarget, physicalRect, windows: electronWindows };
  }

  async waitIndicatorDestroyed(timeoutMs = 6000) {
    const started = Date.now();
    try {
      await waitFor(
        async () => {
          const targets = await getTargets(this.cdpUrl);
          if (findTarget(targets, INDICATOR_MATCH, 'page')) return false;
          const info = this.getWindows([this.electronInfo.pid]);
          const stillThere = (info.windows || []).some(
            (w) =>
              w.visible &&
              !(w.title || '').startsWith('Skydive Reference Host') &&
              w.rect.width >= 100 &&
              w.rect.width < 500 &&
              w.rect.height >= 24 &&
              w.rect.height < 200,
          );
          return !stillThere;
        },
        { timeoutMs, intervalMs: 200, label: 'indicator destroyed' },
      );
      return { destroyed: true, elapsedMs: Date.now() - started };
    } catch {
      return { destroyed: false, elapsedMs: Date.now() - started };
    }
  }

  async waitHelperExit(timeoutMs = 10000) {
    const started = Date.now();
    let remaining = [];
    for (;;) {
      remaining = this.helperPids();
      if (remaining.length === 0) {
        return { exited: true, elapsedMs: Date.now() - started, remaining };
      }
      if (Date.now() - started >= timeoutMs) {
        return { exited: false, elapsedMs: Date.now() - started, remaining };
      }
      await sleep(200);
    }
  }

  async sampleRects(rects, screen) {
    return sampleVideoRects(this.client, rects, {
      screenWidth: screen.width,
      screenHeight: screen.height,
    });
  }

  async cleanup() {
    const result = {};
    try {
      if (this.client) {
        this.client.close();
        this.client = null;
      }
    } catch {
      // ignore
    }

    if (this.electronInfo && !this.electronInfo.exited) {
      try {
        await closeBrowserViaCdp(this.cdpUrl);
      } catch (error) {
        result.browserCloseError = String((error && error.message) || error);
      }
      let exited = await waitExit(this.electronInfo, 5000);
      result.electronGracefulExit = exited;
      if (!exited) {
        spawnSync('taskkill', ['/PID', String(this.electronInfo.pid), '/T', '/F'], { windowsHide: true, encoding: 'utf8' });
        exited = await waitExit(this.electronInfo, 5000);
      }
      result.electronExited = exited;
      result.electronExit = { code: this.electronInfo.exitCode, signal: this.electronInfo.signal, pid: this.electronInfo.pid };
    } else if (this.electronInfo) {
      result.electronExited = true;
      result.electronExit = { code: this.electronInfo.exitCode, signal: this.electronInfo.signal, pid: this.electronInfo.pid };
    }

    if (this.fixtureInfo && !this.fixtureInfo.exited) {
      spawnSync(
        'powershell.exe',
        ['-NoProfile', '-Command', `Stop-Process -Id ${this.fixtureInfo.pid} -Force -ErrorAction SilentlyContinue`],
        { windowsHide: true, timeout: 10000 },
      );
      if (!(await waitExit(this.fixtureInfo, 3000))) {
        spawnSync('taskkill', ['/PID', String(this.fixtureInfo.pid), '/T', '/F'], { windowsHide: true, encoding: 'utf8' });
      }
      result.fixtureExited = await waitExit(this.fixtureInfo, 4000);
    } else if (this.fixtureInfo) {
      result.fixtureExited = true;
    }

    if (this.runtimeInfo && !this.runtimeInfo.exited) {
      const stopResult = spawnSync(this.runtimeExe, ['runtime', 'stop'], {
        cwd: this.repo,
        encoding: 'utf8',
        windowsHide: true,
        timeout: 15000,
      });
      result.runtimeStop = {
        status: stopResult.status,
        stdout: (stopResult.stdout || '').trim().slice(0, 400),
        stderr: (stopResult.stderr || '').trim().slice(0, 400),
      };
      let exited = await waitExit(this.runtimeInfo, 8000);
      result.runtimeGracefulExit = exited;
      if (!exited) {
        spawnSync('taskkill', ['/PID', String(this.runtimeInfo.pid), '/T', '/F'], { windowsHide: true, encoding: 'utf8' });
        exited = await waitExit(this.runtimeInfo, 5000);
      }
      result.runtimeExited = exited;
      result.runtimeExit = { code: this.runtimeInfo.exitCode, signal: this.runtimeInfo.signal, pid: this.runtimeInfo.pid };
    } else if (this.runtimeInfo) {
      result.runtimeExited = true;
      result.runtimeExit = { code: this.runtimeInfo.exitCode, signal: this.runtimeInfo.signal, pid: this.runtimeInfo.pid };
    }

    const helperDeadline = Date.now() + 4000;
    while (this.helperPids().length > 0 && Date.now() < helperDeadline) {
      await sleep(200);
    }

    result.endpointPresentBeforeCleanup = fs.existsSync(this.endpointPath);
    if (result.endpointPresentBeforeCleanup) {
      try {
        fs.rmSync(this.endpointPath, { force: true });
      } catch {
        // ignore
      }
    }
    result.endpointAbsent = !fs.existsSync(this.endpointPath);

    if (this.createdProtectedConfig) {
      try {
        fs.rmSync(this.protectedConfigPath, { force: true });
      } catch {
        // ignore
      }
    }
    result.protectedConfigAbsent = !fs.existsSync(this.protectedConfigPath);

    result.remainingHelperPids = this.helperPids();
    const remaining = this.processList();
    const preexistingPids = new Set(this.preflightPids);
    result.remainingProcesses = remaining;
    result.remainingNewProcesses = remaining.filter((item) => !item || !preexistingPids.has(item.pid));
    let cdpStillResponds = false;
    try {
      await fetchJson(`${this.cdpUrl}/json`, 800);
      cdpStillResponds = true;
    } catch {
      cdpStillResponds = false;
    }
    result.cdpStillResponds = cdpStillResponds;
    result.finishedAt = new Date().toISOString();
    return result;
  }
}

export function addCleanupChecks(checks, cleanup) {
  checks.cleanupEndpointAbsent = Boolean(cleanup && cleanup.endpointAbsent);
  checks.cleanupProtectedConfigAbsent = Boolean(cleanup && cleanup.protectedConfigAbsent);
  checks.cleanupRemainingHelperPids = (cleanup && cleanup.remainingHelperPids) || [];
  checks.cleanupRemainingNewProcesses = (cleanup && cleanup.remainingNewProcesses) || [];
  checks.cleanupCdpStillResponds = Boolean(cleanup && cleanup.cdpStillResponds);
  checks.cleanupProcessesExited =
    Boolean(cleanup && cleanup.electronExited && cleanup.fixtureExited && cleanup.runtimeExited);
  return checks;
}

// The surrounding OpenCode environment may (re)spawn the globally installed
// npm `open-computer-use.exe mcp` processes at any time while an E2E runs.
// Those processes are not owned by the harness and must never be killed or
// counted as leaks. Match only the npm-installed executable in `mcp` mode.
export function isUnrelatedNpmMcpProcess(item) {
  return Boolean(
    item &&
      /\\npm\\node_modules\\open-computer-use\\/i.test(String(item.path || '')) &&
      /\bmcp\b/i.test(String(item.commandLine || '')),
  );
}

export function splitUnrelatedNpmMcpProcesses(items) {
  const owned = [];
  const unrelated = [];
  for (const item of Array.isArray(items) ? items : []) {
    if (isUnrelatedNpmMcpProcess(item)) unrelated.push(item);
    else owned.push(item);
  }
  return { owned, unrelated };
}
