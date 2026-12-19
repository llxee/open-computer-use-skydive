#!/usr/bin/env node
// Controlled real-device E2E run for the Skydive Windows realtime stack.
// Orchestrates: runtime serve -> WPF fixture -> Electron reference host (CDP)
// -> negotiation/session/media (native consent) -> observe/click with native
// protected-target confirm dialog pixel sampling -> SDP/socket evidence ->
// rVFC endurance -> media/session stop -> helper/indicator teardown -> cleanup.
//
// Safety:
//  - Refuses to run if the runtime endpoint, protected-targets.json, or the CDP
//    port already exists/responds; never overwrites a user config.
//  - Writes only under --out (temp evidence) plus the temporary protected-targets
//    config that it removes on exit. Never modifies repository production files.
//  - Never reads/prints the runtime endpoint token.
//
// Usage:
//   node scripts/tests/skydive/e2e.mjs [--out <dir>] [--repo <dir>]
//     [--endurance-ms 12000] [--hold-ms 8000] [--cdp-port 9222]

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  CdpClient,
  INDICATOR_MATCH,
  buildSdpSummary,
  collectFrameStats,
  collectSdpEvidence,
  clickMediaStartWithFirstFrameTiming,
  clickNegotiationStartWithTiming,
  getStatusSnapshot,
  getIndicatorRendererInfo,
  getTargets,
  fetchJson,
  findTarget,
  installPeerConnectionCapture,
  readRendererTiming,
  readUiSnapshot,
  sampleVideoRects,
  sleep,
  waitFor,
} from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const DEFAULT_REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');
const WIN_SCRIPTS = path.join(SCRIPT_DIR, 'windows');
const FIXTURES_DIR = path.join(SCRIPT_DIR, 'fixtures');

const args = parseArgs();
const repo = path.resolve(String(args.repo || DEFAULT_REPO));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(String(args.out || path.join(os.tmpdir(), `skydive-test-${stamp}`)));
const cdpPort = numberArg(args.cdpPort, 9222);
const cdpUrl = String(args.cdp || `http://127.0.0.1:${cdpPort}`);
const runtimeExe = path.resolve(String(args.runtimeExe || path.join(repo, 'dist', 'windows', 'amd64', 'open-computer-use.exe')));
const electronExe = path.resolve(String(args.electronExe || path.join(repo, 'clients', 'electron', 'node_modules', 'electron', 'dist', 'electron.exe')));
const electronDir = path.resolve(String(args.electronDir || path.join(repo, 'clients', 'electron')));
const fixtureKind = String(args.fixture || 'wpf').toLowerCase();
const fixtureTitle = String(args.fixtureTitle || 'OCU Real Verify Fixture');
const fixtureClickedTitle = `${fixtureTitle} Clicked`;
const holdMs = numberArg(args.holdMs, 8000);
const consentHoldMs = numberArg(args.consentHoldMs, 400);
const enduranceMs = numberArg(args.enduranceMs, 12000);
const skipEndurance = Boolean(args.skipEndurance);
const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), 'AppData', 'Local');
const ocuLocalDir = path.join(localAppData, 'OpenComputerUse');
const endpointPath = path.join(ocuLocalDir, 'runtime', 'endpoint.json');
const protectedConfigPath = path.join(ocuLocalDir, 'protected-targets.json');
const clickFile = path.join(outDir, 'fixture-clicked.txt');

const finalSummary = {
  startedAt: new Date().toISOString(),
  options: { repo, outDir, cdpUrl, runtimeExe, electronExe, electronDir, fixtureKind, fixtureTitle, holdMs, consentHoldMs, enduranceMs, skipEndurance },
  evidence: {},
  checks: {},
  error: null,
  cleanup: null,
};

let runtimeInfo = null;
let electronInfo = null;
let fixtureInfo = null;
let cdpClient = null;
let createdProtectedConfig = false;
let stage = 'preflight';
let preflightPids = [];
const spawnedProcesses = new Map();

function log(message) {
  const line = `[${new Date().toISOString()}] ${message}`;
  console.log(message);
  try {
    fs.appendFileSync(path.join(outDir, 'run.log'), `${line}\n`);
  } catch {
    // outDir may not exist yet during very early preflight.
  }
}

function saveJson(name, data) {
  const target = path.join(outDir, name);
  fs.writeFileSync(target, JSON.stringify(data, null, 2));
  return target;
}

function readJsonFile(file) {
  return JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
}

function spawnLogged(name, exe, exeArgs, { cwd = repo } = {}) {
  const stdoutPath = path.join(outDir, `${name}.stdout.log`);
  const stderrPath = path.join(outDir, `${name}.stderr.log`);
  const outStream = fs.createWriteStream(stdoutPath);
  const errStream = fs.createWriteStream(stderrPath);
  const child = spawn(exe, exeArgs, {
    cwd,
    env: process.env,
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
  spawnedProcesses.set(name, info);
  return info;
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

function runPowerShell(scriptName, scriptArgs, timeoutMs = 30000) {
  const fullArgs = ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', path.join(WIN_SCRIPTS, scriptName), ...scriptArgs];
  const result = spawnSync('powershell.exe', fullArgs, {
    cwd: repo,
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

function runPowerShellJson(scriptName, scriptArgs, timeoutMs = 30000) {
  const result = runPowerShell(scriptName, scriptArgs, timeoutMs);
  if (result.error || result.status !== 0) {
    throw new Error(`${scriptName} failed (status=${result.status}): ${(result.stderr || result.error || '').trim().slice(0, 600)}`);
  }
  const text = (result.stdout || '').trim();
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error(`${scriptName} returned invalid JSON: ${String((error && error.message) || error)}; stdout=${text.slice(0, 300)}`);
  }
}

function getWindows(pids = []) {
  const scriptArgs = [];
  if (pids.length > 0) {
    scriptArgs.push('-PidList', pids.join(','));
  }
  return runPowerShellJson('window-info.ps1', scriptArgs);
}

function helperPids() {
  const result = spawnSync(
    'powershell.exe',
    ['-NoProfile', '-Command', "@(Get-Process -Name 'ocu-native-helper' -ErrorAction SilentlyContinue | ForEach-Object { $_.Id }) -join ','"],
    { encoding: 'utf8', windowsHide: true, timeout: 10000 },
  );
  return (result.stdout || '')
    .trim()
    .split(',')
    .map((part) => Number(part.trim()))
    .filter((value) => Number.isInteger(value) && value > 0);
}

function processList() {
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

const MEDIA_EXT_RE = /\.(mp4|m4v|webm|mkv|mov|avi|wmv|flv|h264|264|hevc|h265|mpeg|mpg|ts|m3u8|ogg|ogv|wav|aac)$/i;

function walkFiles(root, { skipDirs = new Set(), filter = null } = {}) {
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

function snapshotMediaFiles() {
  return {
    repoMediaFiles: walkFiles(repo, {
      skipDirs: new Set(['.git', 'node_modules']),
      filter: (relative) => MEDIA_EXT_RE.test(relative),
    }),
    outDirFiles: walkFiles(outDir, { skipDirs: new Set() }),
  };
}

function diffArrays(before, after) {
  const beforeSet = new Set(before);
  return after.filter((item) => !beforeSet.has(item));
}

function isLoopbackAddress(address) {
  const value = String(address || '').trim().replace(/^\[|\]$/g, '').toLowerCase();
  return (
    value === '::1' ||
    value === '0:0:0:0:0:0:0:1' ||
    value.startsWith('127.') ||
    value.startsWith('::ffff:127.')
  );
}

function isUnspecifiedAddress(address) {
  const value = String(address || '').trim().replace(/^\[|\]$/g, '').toLowerCase();
  return value === '0.0.0.0' || value === '::' || value === '0:0:0:0:0:0:0:0';
}

function classifyAddress(address) {
  const value = String(address || '').trim().replace(/^\[|\]$/g, '').toLowerCase();
  if (!value) return 'empty';
  if (isLoopbackAddress(value)) return 'loopback';
  if (isUnspecifiedAddress(value)) return 'unspecified';
  const mapped = value.startsWith('::ffff:') ? value.slice(7) : value;
  if (/^10\./.test(mapped) || /^192\.168\./.test(mapped) || /^172\.(1[6-9]|2\d|3[01])\./.test(mapped)) return 'private_lan';
  if (/^169\.254\./.test(mapped) || /^fe80:/.test(value)) return 'link_local';
  if (/^(fc|fd)[0-9a-f]{2}:/.test(value)) return 'unique_local_ipv6';
  if (mapped.includes(':')) return 'other_ipv6';
  return 'public_or_other';
}

function spawnDialogDriver({ stateFile, releaseFile, keys, holdMs: driverHoldMs, timeoutMs }) {
  const scriptArgs = [
    '-NoProfile',
    '-ExecutionPolicy',
    'Bypass',
    '-File',
    path.join(WIN_SCRIPTS, 'dialog-driver.ps1'),
    '-TargetPid',
    String(electronInfo.pid),
    '-StateFile',
    stateFile,
    '-Keys',
    keys,
    '-TimeoutMs',
    String(timeoutMs),
    '-HoldMs',
    String(driverHoldMs),
  ];
  if (releaseFile) {
    scriptArgs.push('-ReleaseFile', releaseFile);
  }
  const child = spawn('powershell.exe', scriptArgs, {
    cwd: repo,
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
  return { child, done, getStdout: () => stdout, getStderr: () => stderr };
}

async function waitExitWithTimeout(info, timeoutMs) {
  const started = Date.now();
  while (!info.exited && Date.now() - started < timeoutMs) {
    await sleep(100);
  }
  return info.exited;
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

async function clickSelector(client, selector) {
  return client.evaluate(`(() => {
    const node = document.querySelector(${JSON.stringify(selector)});
    if (!node) throw new Error('missing selector');
    if (node.disabled) throw new Error('control is disabled');
    node.click();
    return 'clicked';
  })()`);
}

async function waitSnapshot(client, predicate, options) {
  return waitFor(async () => {
    const snapshot = await readUiSnapshot(client);
    return predicate(snapshot) ? snapshot : null;
  }, options);
}

async function cleanup() {
  const result = {};
  try {
    if (cdpClient) {
      cdpClient.close();
      cdpClient = null;
    }
  } catch {
    // ignore
  }

  if (electronInfo && !electronInfo.exited) {
    try {
      await closeBrowserViaCdp(cdpUrl);
    } catch (error) {
      result.browserCloseError = String((error && error.message) || error);
    }
    let exited = await waitExitWithTimeout(electronInfo, 5000);
    result.electronGracefulExit = exited;
    if (!exited) {
      spawnSync('taskkill', ['/PID', String(electronInfo.pid), '/T', '/F'], { windowsHide: true, encoding: 'utf8' });
      exited = await waitExitWithTimeout(electronInfo, 5000);
    }
    result.electronExited = exited;
    result.electronExit = { code: electronInfo.exitCode, signal: electronInfo.signal, pid: electronInfo.pid };
  } else if (electronInfo) {
    result.electronExited = true;
    result.electronExit = { code: electronInfo.exitCode, signal: electronInfo.signal, pid: electronInfo.pid };
  }

  if (fixtureInfo && !fixtureInfo.exited) {
    spawnSync('powershell.exe', ['-NoProfile', '-Command', `Stop-Process -Id ${fixtureInfo.pid} -Force -ErrorAction SilentlyContinue`], { windowsHide: true, timeout: 10000 });
    if (!(await waitExitWithTimeout(fixtureInfo, 3000))) {
      spawnSync('taskkill', ['/PID', String(fixtureInfo.pid), '/T', '/F'], { windowsHide: true, encoding: 'utf8' });
    }
    result.fixtureExited = await waitExitWithTimeout(fixtureInfo, 4000);
  } else if (fixtureInfo) {
    result.fixtureExited = true;
  }

  if (runtimeInfo && !runtimeInfo.exited) {
    const stopResult = spawnSync(runtimeExe, ['runtime', 'stop'], {
      cwd: repo,
      encoding: 'utf8',
      windowsHide: true,
      timeout: 15000,
    });
    result.runtimeStop = {
      status: stopResult.status,
      stdout: (stopResult.stdout || '').trim().slice(0, 400),
      stderr: (stopResult.stderr || '').trim().slice(0, 400),
    };
    let exited = await waitExitWithTimeout(runtimeInfo, 8000);
    result.runtimeGracefulExit = exited;
    if (!exited) {
      spawnSync('taskkill', ['/PID', String(runtimeInfo.pid), '/T', '/F'], { windowsHide: true, encoding: 'utf8' });
      exited = await waitExitWithTimeout(runtimeInfo, 5000);
    }
    result.runtimeExited = exited;
    result.runtimeExit = { code: runtimeInfo.exitCode, signal: runtimeInfo.signal, pid: runtimeInfo.pid };
  } else if (runtimeInfo) {
    result.runtimeExited = true;
    result.runtimeExit = { code: runtimeInfo.exitCode, signal: runtimeInfo.signal, pid: runtimeInfo.pid };
  }

  // Wait briefly for the helper to disappear after media/runtime stop.
  const helperDeadline = Date.now() + 4000;
  while (helperPids().length > 0 && Date.now() < helperDeadline) {
    await sleep(200);
  }

  result.endpointPresentBeforeCleanup = fs.existsSync(endpointPath);
  if (result.endpointPresentBeforeCleanup) {
    try {
      fs.rmSync(endpointPath, { force: true });
    } catch {
      // ignore
    }
  }
  result.endpointAbsent = !fs.existsSync(endpointPath);

  if (createdProtectedConfig) {
    try {
      fs.rmSync(protectedConfigPath, { force: true });
    } catch {
      // ignore
    }
  }
  result.protectedConfigAbsent = !fs.existsSync(protectedConfigPath);

  result.remainingHelperPids = helperPids();
  const remaining = processList();
  const preexistingPids = new Set(preflightPids);
  result.remainingProcesses = remaining;
  result.remainingNewProcesses = remaining.filter((item) => !item || !preexistingPids.has(item.pid));
  let cdpStillResponds = false;
  try {
    await fetchJson(`${cdpUrl}/json`, 800);
    cdpStillResponds = true;
  } catch {
    cdpStillResponds = false;
  }
  result.cdpStillResponds = cdpStillResponds;
  result.finishedAt = new Date().toISOString();
  return result;
}

async function main() {
  // ---------- Preflight (no side effects yet) ----------
  if (!fs.existsSync(runtimeExe)) throw new Error(`Runtime executable not found: ${runtimeExe}`);
  if (!fs.existsSync(electronExe)) throw new Error(`Electron executable not found: ${electronExe}`);
  if (!fs.existsSync(electronDir)) throw new Error(`Electron app directory not found: ${electronDir}`);
  if (fs.existsSync(endpointPath)) throw new Error(`Refusing to run: runtime endpoint already exists at ${endpointPath}`);
  if (fs.existsSync(protectedConfigPath)) throw new Error(`Refusing to run: protected-targets config already exists at ${protectedConfigPath}`);
  let cdpResponding = false;
  try {
    await fetchJson(`${cdpUrl}/json`, 800);
    cdpResponding = true;
  } catch {
    cdpResponding = false;
  }
  if (cdpResponding) throw new Error(`Refusing to run: CDP endpoint ${cdpUrl} is already responding`);
  const preexisting = processList();
  preflightPids = preexisting.map((item) => item.pid).filter((pid) => Number.isInteger(pid));
  const conflicts = preexisting.filter((item) => {
    if (!item) return false;
    if (item.name === 'ocu-native-helper.exe') return true;
    if (item.name === 'open-computer-use.exe') {
      const cmd = String(item.commandLine || '');
      return (
        String(item.path || '').toLowerCase() === runtimeExe.toLowerCase() ||
        /\bruntime\s+(serve|start)\b/i.test(cmd)
      );
    }
    return false;
  });
  if (conflicts.length > 0) {
    throw new Error(`Refusing to run: runtime/helper already running: ${JSON.stringify(conflicts)}`);
  }
  fs.mkdirSync(outDir, { recursive: true });
  log(`Evidence directory: ${outDir}`);
  if (preexisting.length > 0) {
    log(`Preexisting unrelated matching-name processes (left untouched): ${JSON.stringify(preexisting.map((item) => ({ pid: item.pid, name: item.name, path: item.path, commandLine: item.commandLine })))}`);
  }

  // ---------- Temporary protected-targets config ----------
  stage = 'protected-config';
  fs.mkdirSync(path.dirname(protectedConfigPath), { recursive: true });
  fs.writeFileSync(
    protectedConfigPath,
    JSON.stringify({ targets: [{ processName: 'powershell', windowTitle: fixtureTitle }] }, null, 2),
  );
  createdProtectedConfig = true;
  finalSummary.evidence.protectedConfig = { path: protectedConfigPath, created: true, target: { processName: 'powershell', windowTitle: fixtureTitle } };

  // ---------- Runtime ----------
  stage = 'runtime-start';
  log('Starting runtime serve...');
  runtimeInfo = spawnLogged('runtime', runtimeExe, ['runtime', 'serve'], { cwd: repo });
  await waitFor(() => fs.existsSync(endpointPath), { timeoutMs: 12000, intervalMs: 150, label: 'runtime endpoint.json' });
  finalSummary.evidence.runtime = { pid: runtimeInfo.pid, version: (spawnSync(runtimeExe, ['--version'], { encoding: 'utf8', windowsHide: true }).stdout || '').trim() };
  log(`Runtime ready (pid=${runtimeInfo.pid}).`);

  // ---------- WPF / WinForms fixture ----------
  stage = 'fixture-start';
  const fixtureScript = path.join(FIXTURES_DIR, fixtureKind === 'winforms' ? 'winforms-fixture.ps1' : 'wpf-fixture.ps1');
  fixtureInfo = spawnLogged(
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
      clickFile,
      '-Title',
      fixtureTitle,
      '-ClickedTitle',
      fixtureClickedTitle,
      '-X',
      '40',
      '-Y',
      '820',
      '-Width',
      '420',
      '-Height',
      '220',
    ],
    { cwd: repo },
  );
  const fixtureWindow = await waitFor(
    async () => {
      const info = getWindows([fixtureInfo.pid]);
      const match = (info.windows || []).find((w) => w.visible && w.title === fixtureTitle);
      return match || null;
    },
    { timeoutMs: 15000, intervalMs: 300, label: 'fixture window' },
  );
  finalSummary.evidence.fixture = { kind: fixtureKind, pid: fixtureInfo.pid, window: fixtureWindow, clickFile };
  log(`Fixture window ready: hwnd=${fixtureWindow.hwnd} rect=${JSON.stringify(fixtureWindow.rect)}`);

  // ---------- Electron reference host ----------
  stage = 'electron-start';
  log('Starting Electron reference host with CDP...');
  electronInfo = spawnLogged(
    'electron',
    electronExe,
    [electronDir, `--remote-debugging-port=${cdpPort}`],
    { cwd: repo },
  );
  await waitFor(
    async () => {
      try {
        const targets = await getTargets(cdpUrl);
        return Boolean(findTarget(targets, 'renderer/index.html', 'page'));
      } catch {
        return false;
      }
    },
    { timeoutMs: 30000, intervalMs: 400, label: 'Electron renderer CDP target' },
  );
  cdpClient = await CdpClient.connect({ baseUrl: cdpUrl });
  finalSummary.evidence.electron = { pid: electronInfo.pid, cdpUrl };
  log(`Electron renderer connected (pid=${electronInfo.pid}).`);

  // ---------- Negotiation ----------
  stage = 'negotiate';
  const hookInstalled = await installPeerConnectionCapture(cdpClient);
  if (!hookInstalled) throw new Error('Failed to install RTCPeerConnection capture hook');
  await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(cdpClient);
      return snapshot.negotiation.startDisabled === false;
    },
    { timeoutMs: 20000, label: 'runtime pipes ready (#start-negotiation enabled)' },
  );
  await clickNegotiationStartWithTiming(cdpClient);
  const negotiated = await waitSnapshot(
    cdpClient,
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
  const negotiationTiming = await readRendererTiming(cdpClient);
  finalSummary.evidence.negotiate = {
    signaling: negotiated.signaling,
    datachannel: negotiated.datachannel,
    videoTrack: negotiated.videoTrack,
    signalToDatachannelMs: negotiationTiming ? negotiationTiming.signalToDatachannelMs : null,
  };
  log(`Negotiation timing: signalToDatachannelMs=${negotiationTiming ? negotiationTiming.signalToDatachannelMs : null}`);
  log(`Negotiation ok: ${negotiated.datachannel.state}; ${negotiated.signaling.state}`);

  // ---------- Session start ----------
  stage = 'session-start';
  await snapshotsStart();
  await clickSelector(cdpClient, '#session-start');
  const sessionStarted = await waitSnapshot(
    cdpClient,
    (snapshot) => {
      const phase = (snapshot.session.phase || '').trim();
      const id = (snapshot.session.id || '').trim();
      return (phase === 'attached' || phase === 'active') && id && id !== '—' && snapshot.media.startDisabled === false;
    },
    { timeoutMs: 15000, intervalMs: 250, label: 'session attached' },
  );
  finalSummary.evidence.sessionStart = sessionStarted.session;
  log(`Session started: id=${sessionStarted.session.id} phase=${sessionStarted.session.phase}`);

  // Baseline media-file snapshot immediately before capture starts.
  const mediaFilesBefore = snapshotMediaFiles();

  // Central zone baseline + wait until video frames are flowing before sampling.
  await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(cdpClient);
      const video = snapshot.videoTrack.video;
      return Boolean(video && video.width > 0 && video.height > 0 && video.readyState >= 2);
    },
    { timeoutMs: 15000, intervalMs: 300, label: 'video ready before capture' },
  ).catch(() => {});

  // ---------- Media start with native capture consent ----------
  stage = 'media-start';
  const consentState = path.join(outDir, 'consent-state.json');
  const consentDriver = spawnDialogDriver({
    stateFile: consentState,
    releaseFile: '',
    keys: '+{TAB}{ENTER}',
    holdMs: consentHoldMs,
    timeoutMs: 15000,
  });
  await clickMediaStartWithFirstFrameTiming(cdpClient);
  let mediaSnapshot;
  try {
    mediaSnapshot = await waitSnapshot(
      cdpClient,
      (snapshot) => {
        const state = (snapshot.media.state || '').trim();
        const video = snapshot.videoTrack.video;
        if (state === 'streaming' && video && video.width > 0 && video.height > 0) return true;
        if (snapshot.media.error) throw new Error(`media.start error: ${snapshot.media.error}`);
        return false;
      },
      { timeoutMs: 30000, intervalMs: 400, label: 'media streaming with video' },
    );
  } finally {
    const consentExit = await consentDriver.done;
    let consentStateData = null;
    try {
      if (fs.existsSync(consentState)) consentStateData = readJsonFile(consentState);
    } catch {
      // ignore
    }
    finalSummary.evidence.captureConsent = {
      exitCode: consentExit.code,
      signal: consentExit.signal,
      state: consentStateData,
      stdout: consentExit.stdout.trim().slice(0, 800),
      stderr: consentExit.stderr.trim().slice(0, 800),
    };
  }
  let mediaTiming = null;
  try {
    await waitFor(
      async () => {
        const timing = await readRendererTiming(cdpClient);
        return timing && timing.firstVideoFrameAt != null;
      },
      { timeoutMs: 10000, intervalMs: 100, label: 'first rVFC after media.start' },
    );
  } catch {
    // Leave timing null if rVFC did not fire; evidence remains explicit.
  }
  mediaTiming = await readRendererTiming(cdpClient);
  finalSummary.evidence.mediaStart = {
    media: mediaSnapshot.media,
    videoTrack: mediaSnapshot.videoTrack,
    session: mediaSnapshot.session,
    firstFrameLatencyMs: mediaTiming ? mediaTiming.firstFrameLatencyMs : null,
  };
  log(`Media timing: firstFrameLatencyMs=${mediaTiming ? mediaTiming.firstFrameLatencyMs : null}`);
  log(`Media streaming: backend=${mediaSnapshot.media.captureBackend} encoder=${mediaSnapshot.media.encoder} actual=${mediaSnapshot.media.actual}`);

  // Physical display info.
  const electronWindowsAtStream = getWindows([electronInfo.pid]);
  const physicalScreen = electronWindowsAtStream.physicalScreen;
  finalSummary.evidence.display = { physicalScreen };

  // Indicator windows: small visible window owned by electron main pid, title not the main window.
  const electronWindows = electronWindowsAtStream.windows || [];
  const indicatorWin = electronWindows.find(
    (w) =>
      w.visible &&
      !(w.title || '').startsWith('Skydive Reference Host') &&
      w.rect.width >= 100 &&
      w.rect.width < 500 &&
      w.rect.height >= 24 &&
      w.rect.height < 200,
  ) || null;
  const mainWindow =
    electronWindows.find(
      (w) =>
        w !== indicatorWin &&
        ((w.title || '').startsWith('Skydive Reference Host') ||
          (w.className === 'Chrome_WidgetWin_1' && w.rect.width >= 600)),
    ) || null;
  let indicatorTargetInfo = null;
  try {
    indicatorTargetInfo = await getIndicatorRendererInfo(cdpUrl);
  } catch {
    indicatorTargetInfo = null;
  }
  const indicatorRect = indicatorWin
    ? { x: indicatorWin.rect.x, y: indicatorWin.rect.y, width: indicatorWin.rect.width, height: indicatorWin.rect.height }
    : indicatorTargetInfo
      ? {
          x: Math.round(indicatorTargetInfo.screenX * indicatorTargetInfo.devicePixelRatio),
          y: Math.round(indicatorTargetInfo.screenY * indicatorTargetInfo.devicePixelRatio),
          width: Math.round(indicatorTargetInfo.outerWidth * indicatorTargetInfo.devicePixelRatio),
          height: Math.round(indicatorTargetInfo.outerHeight * indicatorTargetInfo.devicePixelRatio),
        }
      : null;
  finalSummary.evidence.indicator = {
    allElectronWindows: electronWindows,
    mainWindow: mainWindow || null,
    win32Window: indicatorWin || null,
    cdpTarget: indicatorTargetInfo,
    physicalRect: indicatorRect,
  };

  // Baseline pixel samples (indicator region, adjacent control, central zone).
  const screenWidth = physicalScreen.width;
  const screenHeight = physicalScreen.height;
  const indicatorControlRect = indicatorRect
    ? {
        x: Math.max(0, indicatorRect.x - indicatorRect.width - 16),
        y: indicatorRect.y,
        w: indicatorRect.width,
        h: indicatorRect.height,
      }
    : null;
  const centralRect = {
    label: 'central_zone_before',
    x: Math.round(screenWidth * 0.25),
    y: Math.round(screenHeight * 0.25),
    w: Math.round(screenWidth * 0.5),
    h: Math.round(screenHeight * 0.5),
  };
  const baselineRects = [centralRect];
  if (indicatorRect) {
    baselineRects.push({ label: 'indicator', x: indicatorRect.x, y: indicatorRect.y, w: indicatorRect.width, h: indicatorRect.height });
  }
  if (indicatorControlRect) {
    baselineRects.push({ label: 'indicator_control', ...indicatorControlRect });
  }
  const baselineSample = await sampleVideoRects(cdpClient, baselineRects, { screenWidth, screenHeight });
  saveJson('video-baseline.json', baselineSample);
  finalSummary.evidence.videoBaseline = baselineSample;

  // ---------- Observe fixture ----------
  stage = 'observe';
  log('Running observe on fixture window...');
  await cdpClient.evaluate(`(() => {
    const input = document.querySelector('#observe-window-id');
    input.value = ${JSON.stringify(String(fixtureWindow.hwnd))};
    input.dispatchEvent(new Event('input', { bubbles: true }));
    const button = document.querySelector('#observe-submit');
    if (!button || button.disabled) throw new Error('observe-submit disabled');
    button.click();
    return 'submitted';
  })()`);
  const observedOutcome = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(cdpClient);
      if (snapshot.observe.error) return { failed: true, snapshot };
      if ((snapshot.observe.summary || '').includes('observe OK')) return { failed: false, snapshot };
      return null;
    },
    { timeoutMs: 20000, intervalMs: 300, label: 'observe result' },
  );
  if (observedOutcome.failed) {
    throw new Error(`observe failed: ${observedOutcome.snapshot.observe.error}`);
  }
  const observe = observedOutcome.snapshot.observe;
  const elementRow =
    observe.elements.find((row) => (row[3] || '') === 'verifyButton') ||
    observe.elements.find((row) => /button/i.test(row[2] || ''));
  if (!elementRow) {
    throw new Error(`No button element found in observation rows: ${JSON.stringify(observe.elements)}`);
  }
  const elementIndex = Number(elementRow[0]);
  finalSummary.evidence.observe = { observe, selectedRow: elementRow, elementIndex };
  log(`Observed snapshot=${observe.snapshotId} elementIndex=${elementIndex} row=${JSON.stringify(elementRow)}`);

  // ---------- S2: protected-target confirm dialog pixel sampling ----------
  stage = 'protected-target-dialog';
  log('Queueing click action to trigger native protected-target confirmation...');
  const confirmStateFile = path.join(outDir, 'confirm-dialog-state.json');
  const confirmReleaseFile = path.join(outDir, 'confirm-dialog-release.flag');
  fs.rmSync(confirmStateFile, { force: true });
  fs.rmSync(confirmReleaseFile, { force: true });
  const confirmDriver = spawnDialogDriver({
    stateFile: confirmStateFile,
    releaseFile: confirmReleaseFile,
    keys: '+{TAB}{ENTER}',
    holdMs,
    timeoutMs: 20000,
  });

  const formError = await cdpClient.evaluate(`(() => {
    const typeEl = document.querySelector('#action-type');
    if (typeEl.value !== 'click') {
      typeEl.value = 'click';
      typeEl.dispatchEvent(new Event('change', { bubbles: true }));
    }
    const kindEl = document.querySelector('#action-target-kind');
    kindEl.value = 'element';
    kindEl.dispatchEvent(new Event('change', { bubbles: true }));
    const idxEl = document.querySelector('#action-element-index');
    idxEl.value = ${JSON.stringify(String(elementIndex))};
    idxEl.dispatchEvent(new Event('input', { bubbles: true }));
    idxEl.dispatchEvent(new Event('change', { bubbles: true }));
    document.querySelector('#action-add-queue').click();
    return document.querySelector('#action-form-error').textContent.trim();
  })()`);
  const queued = await waitSnapshot(
    cdpClient,
    (snapshot) => Number(snapshot.action.queueCount) > 0 && snapshot.action.submitDisabled === false,
    { timeoutMs: 5000, intervalMs: 100, label: 'action queued' },
  );
  await clickSelector(cdpClient, '#action-submit');

  let confirmDialogState = null;
  const stateDeadline = Date.now() + 15000;
  while (Date.now() < stateDeadline) {
    if (fs.existsSync(confirmStateFile)) {
      try {
        const state = readJsonFile(confirmStateFile);
        if (state.phase === 'found') {
          confirmDialogState = state;
          break;
        }
        if (state.phase === 'not_found') {
          throw new Error(`protected-target dialog not found within helper timeout: ${JSON.stringify(state)}`);
        }
      } catch (error) {
        if (String((error && error.message) || error).includes('dialog not found')) throw error;
      }
    }
    await sleep(80);
  }
  if (!confirmDialogState) {
    throw new Error('Timed out waiting for protected-target confirm dialog state (phase=found)');
  }
  const dialogRectPhysical = confirmDialogState.rect;
  const dialogWindowInfo = getWindows([electronInfo.pid]);
  const dialogWindow = (dialogWindowInfo.windows || []).find((w) => w.hwnd === confirmDialogState.hwnd) || null;
  log(`Confirm dialog found: hwnd=${confirmDialogState.hwnd} title=${confirmDialogState.title} rect=${JSON.stringify(dialogRectPhysical)}`);

  // Background control region that does not overlap the dialog.
  function pickBackgroundRect(dialog, screen) {
    const gap = 16;
    const rightX = dialog.x + dialog.width + gap;
    const minBand = Math.min(dialog.width, 200);
    if (screen.width - rightX >= minBand) {
      return { x: rightX, y: dialog.y, w: screen.width - rightX, h: Math.min(dialog.height, screen.height - dialog.y) };
    }
    const leftW = dialog.x - gap;
    if (leftW >= minBand) {
      return { x: 0, y: dialog.y, w: leftW, h: Math.min(dialog.height, screen.height - dialog.y) };
    }
    const belowY = dialog.y + dialog.height + gap;
    if (screen.height - belowY >= 100) {
      return { x: dialog.x, y: belowY, w: dialog.width, h: screen.height - belowY };
    }
    const aboveH = dialog.y - gap;
    if (aboveH >= 100) {
      return { x: dialog.x, y: 0, w: dialog.width, h: aboveH };
    }
    return { x: 0, y: 0, w: Math.max(1, Math.min(screen.width, dialog.x - gap)), h: screen.height };
  }
  const dialogBackgroundRect = pickBackgroundRect(dialogRectPhysical, physicalScreen);
  const sampleRects = [
    { label: 'dialog', x: dialogRectPhysical.x, y: dialogRectPhysical.y, w: dialogRectPhysical.width, h: dialogRectPhysical.height },
    { label: 'dialog_background', ...dialogBackgroundRect },
  ];
  if (indicatorRect) {
    sampleRects.push({ label: 'indicator', x: indicatorRect.x, y: indicatorRect.y, w: indicatorRect.width, h: indicatorRect.height });
  }
  if (indicatorControlRect) {
    sampleRects.push({ label: 'indicator_control', ...indicatorControlRect });
  }

  const duringSample1 = await sampleVideoRects(cdpClient, sampleRects, { screenWidth, screenHeight });
  const stateDuring1 = readJsonFile(confirmStateFile);
  await sleep(800);
  const dialogStillOpenInfo = getWindows([electronInfo.pid]);
  const dialogStillOpen = (dialogStillOpenInfo.windows || []).some((w) => w.hwnd === confirmDialogState.hwnd && w.visible);
  const duringSample2 = await sampleVideoRects(cdpClient, sampleRects, { screenWidth, screenHeight });
  const stateDuring2 = readJsonFile(confirmStateFile);

  // Release the held dialog so the helper presses allow (+{TAB}{ENTER}).
  const releaseWrittenAt = new Date().toISOString();
  fs.writeFileSync(confirmReleaseFile, `release ${releaseWrittenAt}\n`);
  const confirmExit = await confirmDriver.done;
  let confirmFinalState = null;
  try {
    if (fs.existsSync(confirmStateFile)) confirmFinalState = readJsonFile(confirmStateFile);
  } catch {
    // ignore
  }
  fs.writeFileSync(
    path.join(outDir, 'confirm-dialog.json'),
    JSON.stringify(
      {
        foundState: confirmDialogState,
        stateDuringSample1: stateDuring1,
        stateDuringSample2: stateDuring2,
        dialogStillOpenBetweenSamples: dialogStillOpen,
        windowInfoWhileOpen: dialogWindowInfo,
        dialogWindowWhileOpen: dialogWindow,
        releaseWrittenAt,
        driverExit: { code: confirmExit.code, signal: confirmExit.signal, stdout: confirmExit.stdout.trim().slice(0, 800), stderr: confirmExit.stderr.trim().slice(0, 800) },
        finalState: confirmFinalState,
      },
      null,
      2,
    ),
  );
  log(`Confirm dialog allow sent (driver exit=${confirmExit.code}, dialogClosed=${confirmFinalState && confirmFinalState.dialogClosed}).`);

  // Wait for action result + clicked file + title change.
  const actionFinal = await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(cdpClient);
      const rows = snapshot.action.results || [];
      const finished = rows.find((row) => row[4] && row[4] !== 'accepted');
      if (finished) return snapshot;
      if (snapshot.action.error) return snapshot;
      return null;
    },
    { timeoutMs: 15000, intervalMs: 250, label: 'action result after confirm' },
  );
  let clickedContent = null;
  try {
    clickedContent = await waitFor(
      () => (fs.existsSync(clickFile) ? fs.readFileSync(clickFile, 'utf8').trim() : null),
      { timeoutMs: 4000, intervalMs: 150, label: 'fixture clicked file' },
    );
  } catch {
    clickedContent = null;
  }
  await sleep(500);
  const fixtureAfter = getWindows([fixtureInfo.pid]).windows.find((w) => w.pid === fixtureInfo.pid && w.visible) || null;
  const afterDialogSample = await sampleVideoRects(cdpClient, sampleRects, { screenWidth, screenHeight });
  saveJson('video-dialog-samples.json', {
    dialogRectPhysical,
    videoSize: duringSample1.videoAtSample,
    duringSample1,
    duringSample2,
    afterDialogSample,
    stateDuringSample1: stateDuring1.phase,
    stateDuringSample2: stateDuring2.phase,
  });

  // Evidence-based classification (no pass claim without measured delta).
  function sampleStats(result, label) {
    const found = (result.samples || []).find((item) => item.label === label);
    return found ? found.stats : null;
  }
  const dialogDuring = sampleStats(duringSample1, 'dialog');
  const dialogDuring2 = sampleStats(duringSample2, 'dialog');
  const dialogAfter = sampleStats(afterDialogSample, 'dialog');
  const dialogBgDuring = sampleStats(duringSample1, 'dialog_background');
  const dialogBgAfter = sampleStats(afterDialogSample, 'dialog_background');
  const indicatorDuring = sampleStats(duringSample1, 'indicator');
  const indicatorControlDuring = sampleStats(duringSample1, 'indicator_control');
  const indicatorAfter = sampleStats(afterDialogSample, 'indicator');
  const indicatorControlAfter = sampleStats(afterDialogSample, 'indicator_control');
  const dialogDelta = dialogDuring && dialogAfter
    ? {
        avgLuma: Math.round((dialogDuring.avgLuma - dialogAfter.avgLuma) * 100) / 100,
        brightPct: Math.round((dialogDuring.brightPct - dialogAfter.brightPct) * 100) / 100,
        whitePct: Math.round((dialogDuring.whitePct - dialogAfter.whitePct) * 100) / 100,
        avgRGB: dialogDuring.avgRGB.map((value, index) => Math.round((value - dialogAfter.avgRGB[index]) * 100) / 100),
      }
    : null;
  const dialogInVideo = Boolean(
    dialogDuring &&
      dialogAfter &&
      (Math.abs(dialogDelta.avgLuma) >= 30 || Math.abs(dialogDelta.brightPct) >= 15),
  );
  const indicatorExcludedIndicators = indicatorDuring
    ? { redPixels: indicatorDuring.redPixels, slatePct: indicatorDuring.slatePct, controlRedPixels: indicatorControlDuring ? indicatorControlDuring.redPixels : null }
    : null;
  const indicatorExcluded = Boolean(
    indicatorDuring &&
      indicatorDuring.redPixels === 0 &&
      indicatorDuring.slatePct < 1 &&
      indicatorDuring.avgLuma < 200,
  );
  finalSummary.evidence.protectedTargetDialog = {
    foundState: confirmDialogState,
    windowWhileOpen: dialogWindow,
    dialogStillOpenBetweenSamples: dialogStillOpen,
    stateDuringSample1: stateDuring1.phase,
    stateDuringSample2: stateDuring2.phase,
    finalDriverState: confirmFinalState,
    actionFormError: formError,
    queued: { queueCount: queued.action.queueCount },
    actionAfter: actionFinal.action,
    sessionAfter: actionFinal.session,
    clickedFile: { path: clickFile, content: clickedContent },
    fixtureWindowAfter: fixtureAfter,
    sampling: {
      dialogRectPhysical,
      dialogBackgroundRect,
      during1: { dialog: dialogDuring, background: dialogBgDuring, indicator: indicatorDuring, indicatorControl: indicatorControlDuring },
      during2: { dialog: dialogDuring2 },
      after: { dialog: dialogAfter, background: dialogBgAfter, indicator: indicatorAfter, indicatorControl: indicatorControlAfter },
      dialogDelta,
      dialogInVideo,
      indicatorExcluded,
      indicatorExcludedIndicators,
    },
  };
  log(
    `S2 dialog stats: during avgLuma=${dialogDuring && dialogDuring.avgLuma} brightPct=${dialogDuring && dialogDuring.brightPct} whitePct=${dialogDuring && dialogDuring.whitePct}; after avgLuma=${dialogAfter && dialogAfter.avgLuma} brightPct=${dialogAfter && dialogAfter.brightPct}; delta=${JSON.stringify(dialogDelta)}; dialogInVideo=${dialogInVideo}`,
  );
  log(
    `S2 indicator stats: redPixels=${indicatorDuring && indicatorDuring.redPixels} slatePct=${indicatorDuring && indicatorDuring.slatePct} avgRGB=${JSON.stringify(indicatorDuring && indicatorDuring.avgRGB)} controlRedPixels=${indicatorControlDuring && indicatorControlDuring.redPixels}; indicatorExcluded=${indicatorExcluded}`,
  );
  const actionRows = actionFinal.action.results || [];
  const lastActionRow = actionRows.length ? actionRows[actionRows.length - 1] : null;
  finalSummary.evidence.action = {
    results: actionRows,
    lastRow: lastActionRow,
    okDelivered: Boolean(lastActionRow && lastActionRow[4] === 'ok' && lastActionRow[5] === 'delivered'),
    clickedFileWritten: Boolean(clickedContent),
    fixtureTitleAfter: fixtureAfter ? fixtureAfter.title : null,
  };

  // ---------- S1: SDP + socket evidence during streaming ----------
  stage = 's1-evidence';
  const rawSdp = await collectSdpEvidence(cdpClient);
  const sdpSummary = buildSdpSummary(rawSdp);
  for (const pc of rawSdp.pcs || []) {
    if (pc.localSdp) fs.writeFileSync(path.join(outDir, `sdp-${pc.index}.local.txt`), pc.localSdp);
    if (pc.remoteSdp) fs.writeFileSync(path.join(outDir, `sdp-${pc.index}.remote.txt`), pc.remoteSdp);
  }
  saveJson('s1-sdp-evidence.json', sdpSummary);

  const candidateAddressRecords = [];
  for (const pc of sdpSummary.pcs) {
    for (const item of pc.localCandidateAddresses) {
      candidateAddressRecords.push({ side: 'local', pc: pc.index, address: item.address, port: item.port, type: item.type, transport: item.transport, relatedAddress: item.relatedAddress || null, classification: classifyAddress(item.address), raw: item.raw });
    }
    for (const item of pc.remoteCandidateAddresses) {
      candidateAddressRecords.push({ side: 'remote', pc: pc.index, address: item.address, port: item.port, type: item.type, transport: item.transport, relatedAddress: item.relatedAddress || null, classification: classifyAddress(item.address), raw: item.raw });
    }
  }
  const selectedPairs = [];
  for (const pc of sdpSummary.pcs) {
    const stats = pc.stats || {};
    const localById = new Map((stats.localCandidates || []).map((item) => [item.id, item]));
    const remoteById = new Map((stats.remoteCandidates || []).map((item) => [item.id, item]));
    for (const pair of stats.candidatePairs || []) {
      if (pair.selected || pair.nominated) {
        const local = localById.get(pair.localCandidateId) || null;
        const remote = remoteById.get(pair.remoteCandidateId) || null;
        selectedPairs.push({
          pc: pc.index,
          selected: Boolean(pair.selected),
          nominated: Boolean(pair.nominated),
          state: pair.state,
          local: local ? { address: local.address || local.ip, port: local.port, candidateType: local.candidateType, protocol: local.protocol, classification: classifyAddress(local.address || local.ip) } : null,
          remote: remote ? { address: remote.address || remote.ip, port: remote.port, candidateType: remote.candidateType, protocol: remote.protocol, classification: classifyAddress(remote.address || remote.ip) } : null,
          bytesSent: pair.bytesSent,
          bytesReceived: pair.bytesReceived,
        });
      }
    }
  }
  const candidateTypes = [...new Set(candidateAddressRecords.map((item) => item.type))];
  const nonLoopbackCandidates = candidateAddressRecords.filter((item) => !['loopback', 'unspecified'].includes(item.classification));
  const externalCandidateTypes = candidateTypes.filter((type) => ['srflx', 'relay', 'prflx'].includes(String(type).toLowerCase()));
  const sdpConfigIceServers = (sdpSummary.configs || []).map((cfg) => (cfg && cfg.iceServers) || null);
  const sdpNoConfiguredIceServers = sdpConfigIceServers.length > 0 && sdpConfigIceServers.every((servers) => Array.isArray(servers) && servers.length === 0);

  const helpersDuringStream = helperPids();
  const socketPids = [runtimeInfo.pid, electronInfo.pid, ...helpersDuringStream];
  const socketResult = runPowerShellJson('sockets.ps1', ['-PidList', socketPids.join(','), '-IncludeElectronChildren', '-IncludeHelper'], 40000);
  saveJson('s1-sockets.json', socketResult);
  const pktmonPath = spawnSync('where', ['pktmon'], { encoding: 'utf8', windowsHide: true });
  const packetCapture = {
    isAdministrator: Boolean(socketResult.isAdministrator),
    pktmonOnPath: pktmonPath.status === 0,
    attempted: false,
    note: socketResult.isAdministrator
      ? 'Packet capture tooling was available but not invoked by this kit run; SDP and socket enumeration are the recorded evidence.'
      : 'Administrator-only packet capture (pktmon/netsh trace) is unavailable to this non-elevated run; evidence relies on SDP plus socket enumeration.',
  };
  const udp = socketResult.udpEndpoints || [];
  const tcp = socketResult.tcpConnections || [];
  const udpClassifications = udp.map((item) => ({ ...item, addressClass: classifyAddress(item.localAddress) }));
  const tcpClassifications = tcp.map((item) => ({ ...item, localClass: classifyAddress(item.localAddress), remoteClass: classifyAddress(item.remoteAddress), isListen: String(item.state).toLowerCase() === 'listen' }));
  const nonLoopbackTcpRemotes = tcpClassifications.filter((item) => !item.isListen && !['loopback', 'unspecified', 'empty'].includes(item.remoteClass));
  const udpWildcardBinds = udpClassifications.filter((item) => item.addressClass === 'unspecified');
  const udpNonLoopbackSpecificBinds = udpClassifications.filter((item) => !['loopback', 'unspecified'].includes(item.addressClass));
  const tcpNonLoopbackListen = tcpClassifications.filter((item) => item.isListen && !['loopback', 'unspecified'].includes(item.localClass));
  const s1Evidence = {
    sdp: {
      pcs: sdpSummary.pcs.map((pc) => ({
        index: pc.index,
        connectionState: pc.connectionState,
        iceConnectionState: pc.iceConnectionState,
        iceGatheringState: pc.iceGatheringState,
        localCandidateLines: pc.localCandidateLines,
        remoteCandidateLines: pc.remoteCandidateLines,
        localCandidateAddresses: pc.localCandidateAddresses,
        remoteCandidateAddresses: pc.remoteCandidateAddresses,
        localSdpLines: pc.localSdpLines,
        remoteSdpLines: pc.remoteSdpLines,
        stats: pc.stats,
      })),
      configs: sdpSummary.configs,
      noConfiguredIceServers: sdpNoConfiguredIceServers,
      candidateAddressRecords,
      candidateTypes,
      externalCandidateTypes,
      nonLoopbackCandidates,
      selectedPairs,
    },
    sockets: {
      queriedPids: socketPids,
      helperPidsDuringStream: helpersDuringStream,
      result: socketResult,
      classifications: {
        udp: udpClassifications,
        tcp: tcpClassifications,
        udpWildcardBinds,
        udpNonLoopbackSpecificBinds,
        tcpNonLoopbackListen,
        nonLoopbackTcpRemotes,
        loopbackOnlyUdp: udpNonLoopbackSpecificBinds.length === 0,
        noNonLoopbackTcpRemote: nonLoopbackTcpRemotes.length === 0,
      },
    },
    packetCapture,
  };
  saveJson('s1-evidence.json', s1Evidence);
  finalSummary.evidence.s1 = {
    sdp: {
      noConfiguredIceServers: sdpNoConfiguredIceServers,
      candidateTypes,
      externalCandidateTypes,
      candidateAddressRecords,
      nonLoopbackCandidates,
      selectedPairs,
    },
    sockets: {
      queriedPids: socketPids,
      helperPidsDuringStream: helpersDuringStream,
      udpCount: udp.length,
      tcpCount: tcp.length,
      udpBinds: udpClassifications.map((item) => `${item.pid}:${item.localAddress}:${item.localPort}`),
      tcpSummary: tcpClassifications.map((item) => `${item.pid}:${item.localAddress}:${item.localPort}->${item.remoteAddress}:${item.remotePort}:${item.state}`),
      udpWildcardBinds,
      udpNonLoopbackSpecificBinds,
      tcpNonLoopbackListen,
      nonLoopbackTcpRemotes,
    },
    packetCapture,
  };
  log(
    `S1 SDP: configs=${JSON.stringify(sdpConfigIceServers)} candidateTypes=${JSON.stringify(candidateTypes)} nonLoopback=${JSON.stringify(nonLoopbackCandidates.map((item) => `${item.side}:${item.address}:${item.type}`))} selectedPairs=${JSON.stringify(selectedPairs.map((pair) => `${pair.local && pair.local.address}:${pair.local && pair.local.port}->${pair.remote && pair.remote.address}:${pair.remote && pair.remote.port}`))}`,
  );
  log(`S1 sockets: udp=${udpClassifications.map((item) => `${item.localAddress}:${item.localPort}`).join(',')} tcp=${tcpClassifications.map((item) => `${item.localAddress}:${item.localPort}->${item.remoteAddress}:${item.remotePort}:${item.state}`).join(',')} helperPids=${helpersDuringStream.join(',')}`);

  // ---------- Endurance (requestVideoFrameCallback stats) ----------
  stage = 'endurance';
  let endurance = null;
  if (!skipEndurance) {
    log(`Collecting requestVideoFrameCallback stats for ${enduranceMs}ms...`);
    endurance = await collectFrameStats(cdpClient, enduranceMs);
    saveJson('endurance-rvfc.json', endurance);
    const enduranceSnapshot = await readUiSnapshot(cdpClient);
    endurance.mediaStateAfter = enduranceSnapshot.media.state;
    endurance.sessionPhaseAfter = enduranceSnapshot.session.phase;
    endurance.videoTrackStateAfter = enduranceSnapshot.videoTrack.state;
    endurance.videoMetricsAfter = enduranceSnapshot.videoTrack.metrics;
    endurance.helperPidsAfter = helperPids();
    finalSummary.evidence.endurance = endurance;
    log(`Endurance: frames=${endurance.frames} fps=${endurance.fps} maxGapMs=${endurance.maxGapMs} media=${endurance.mediaStateAfter}`);
  }

  // ---------- Runtime latency metrics snapshot (before stopping media) ----------
  stage = 'runtime-metrics';
  let runtimeMetrics = null;
  try {
    const statusSnapshot = await getStatusSnapshot(cdpClient);
    runtimeMetrics = statusSnapshot && statusSnapshot.runtimeState && statusSnapshot.runtimeState.session
      ? statusSnapshot.runtimeState.session.metrics || null
      : null;
  } catch (error) {
    log(`Runtime metrics snapshot failed: ${String((error && error.message) || error)}`);
  }
  if (runtimeMetrics) saveJson('runtime-metrics.json', runtimeMetrics);
  finalSummary.evidence.runtimeMetrics = runtimeMetrics;
  finalSummary.evidence.timing = {
    signalToDatachannelMs: negotiationTiming ? negotiationTiming.signalToDatachannelMs : null,
    firstFrameLatencyMs: mediaTiming ? mediaTiming.firstFrameLatencyMs : null,
  };
  log(`Runtime metrics: mediaFrames=${runtimeMetrics && runtimeMetrics.media ? runtimeMetrics.media.framesReceived : null} actionSamples=${runtimeMetrics && runtimeMetrics.actions && runtimeMetrics.actions.parseToDispatch ? runtimeMetrics.actions.parseToDispatch.count : null}`);

  // ---------- Stop media, verify indicator/helper teardown, media-file check ----------
  stage = 'media-stop';
  log('Stopping media capture...');
  const mediaStopStart = Date.now();
  const stopDisabledBefore = (await readUiSnapshot(cdpClient)).media.stopDisabled;
  if (stopDisabledBefore === false) {
    await clickSelector(cdpClient, '#media-stop');
  }
  const mediaStopped = await waitSnapshot(
    cdpClient,
    (snapshot) => (snapshot.media.state || '').trim() === 'stopped',
    { timeoutMs: 15000, intervalMs: 300, label: 'media stopped' },
  );
  const mediaStopEvidence = {
    state: mediaStopped.media.state,
    error: mediaStopped.media.error,
    sessionMedia: mediaStopped.session.media,
    sessionPhase: mediaStopped.session.phase,
    video: mediaStopped.videoTrack.video,
    elapsedMs: Date.now() - mediaStopStart,
  };

  let indicatorDestroyed = false;
  let indicatorDestroyedMs = null;
  try {
    const indicatorGoneStart = Date.now();
    await waitFor(
      async () => {
        const targets = await getTargets(cdpUrl);
        if (findTarget(targets, INDICATOR_MATCH, 'page')) return false;
        const info = getWindows([electronInfo.pid]);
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
      { timeoutMs: 6000, intervalMs: 200, label: 'indicator destroyed' },
    );
    indicatorDestroyed = true;
    indicatorDestroyedMs = Date.now() - indicatorGoneStart;
  } catch {
    indicatorDestroyed = false;
  }

  let helperExited = false;
  let helperExitedMs = null;
  let helperRemaining = [];
  {
    const helperStart = Date.now();
    for (;;) {
      helperRemaining = helperPids();
      if (helperRemaining.length === 0) {
        helperExited = true;
        helperExitedMs = Date.now() - helperStart;
        break;
      }
      if (Date.now() - helperStart > 10000) break;
      await sleep(250);
    }
  }

  // Media-file snapshot after capture stopped (no media files expected anywhere).
  const mediaFilesAfter = snapshotMediaFiles();
  const mediaFileCheck = {
    mediaExtensions: String(MEDIA_EXT_RE),
    newRepoMediaFiles: diffArrays(mediaFilesBefore.repoMediaFiles, mediaFilesAfter.repoMediaFiles),
    newOutDirFiles: diffArrays(mediaFilesBefore.outDirFiles, mediaFilesAfter.outDirFiles),
    newOutDirMediaFiles: diffArrays(mediaFilesBefore.outDirFiles, mediaFilesAfter.outDirFiles).filter((name) => MEDIA_EXT_RE.test(name)),
    repoMediaFileCountBefore: mediaFilesBefore.repoMediaFiles.length,
    repoMediaFileCountAfter: mediaFilesAfter.repoMediaFiles.length,
    outDirFileCountBefore: mediaFilesBefore.outDirFiles.length,
    outDirFileCountAfter: mediaFilesAfter.outDirFiles.length,
  };
  saveJson('media-files-check.json', mediaFileCheck);

  finalSummary.evidence.teardown = {
    mediaStop: mediaStopEvidence,
    indicatorDestroyed,
    indicatorDestroyedMs,
    helperExited,
    helperExitedMs,
    helperRemaining,
    mediaFileCheck,
  };
  log(`media.stop -> ${mediaStopped.media.state}; indicatorDestroyed=${indicatorDestroyed} helperExited=${helperExited} newRepoMedia=${JSON.stringify(mediaFileCheck.newRepoMediaFiles)} newOutDirMedia=${JSON.stringify(mediaFileCheck.newOutDirMediaFiles)}`);

  // ---------- Session stop ----------
  stage = 'session-stop';
  const sessionStopDisabled = (await readUiSnapshot(cdpClient)).session.stopDisabled;
  if (sessionStopDisabled === false) {
    await clickSelector(cdpClient, '#session-stop');
  }
  const sessionEnded = await waitSnapshot(
    cdpClient,
    (snapshot) => (snapshot.session.phase || '').trim() === 'ended',
    { timeoutMs: 15000, intervalMs: 300, label: 'session ended' },
  );
  finalSummary.evidence.sessionStop = {
    phase: sessionEnded.session.phase,
    media: sessionEnded.session.media,
    execution: sessionEnded.session.execution,
    revision: sessionEnded.session.revision,
    detail: sessionEnded.session.detail,
    id: sessionEnded.session.id,
  };
  log(`session.stop -> ${sessionEnded.session.phase}`);

  // ---------- Checks summary (facts derived from measured evidence) ----------
  const s2 = finalSummary.evidence.protectedTargetDialog.sampling;
  finalSummary.checks = {
    mediaStreaming: mediaSnapshot.media.state === 'streaming',
    captureBackendWgc: mediaSnapshot.media.captureBackend === 'wgc',
    encoderH264Sw: mediaSnapshot.media.encoder === 'h264_sw',
    videoDimensions: mediaSnapshot.videoTrack.video
      ? `${mediaSnapshot.videoTrack.video.width}x${mediaSnapshot.videoTrack.video.height}`
      : null,
    actionOkDelivered: finalSummary.evidence.action.okDelivered,
    clickedFileWritten: finalSummary.evidence.action.clickedFileWritten,
    fixtureTitleChanged: finalSummary.evidence.action.fixtureTitleAfter === fixtureClickedTitle,
    dialogAppearedInVideo: s2.dialogInVideo,
    dialogDelta: s2.dialogDelta,
    indicatorExcludedFromVideo: s2.indicatorExcluded,
    sdpNoConfiguredIceServers: sdpNoConfiguredIceServers,
    sdpCandidateTypes: candidateTypes,
    sdpExternalCandidateTypes: externalCandidateTypes,
    sdpNonLoopbackCandidateCount: nonLoopbackCandidates.length,
    socketsUdpNonLoopbackSpecificBinds: udpNonLoopbackSpecificBinds.length,
    socketsUdpWildcardBinds: udpWildcardBinds.length,
    socketsNonLoopbackTcpRemotes: nonLoopbackTcpRemotes.length,
    mediaStopReachedStopped: mediaStopEvidence.state === 'stopped',
    indicatorDestroyed,
    helperExited,
    sessionEnded: sessionEnded.session.phase === 'ended',
    newRepoMediaFiles: mediaFileCheck.newRepoMediaFiles,
    newOutDirMediaFiles: mediaFileCheck.newOutDirMediaFiles,
    endurance: endurance ? { frames: endurance.frames, fps: endurance.fps, maxGapMs: endurance.maxGapMs } : null,
    signalToDatachannelMs: negotiationTiming ? negotiationTiming.signalToDatachannelMs : null,
    firstFrameLatencyMs: mediaTiming ? mediaTiming.firstFrameLatencyMs : null,
    runtimeMetricsCaptured: Boolean(runtimeMetrics),
    runtimeMediaLatencySamples: runtimeMetrics && runtimeMetrics.media && runtimeMetrics.media.captureToGoReceive ? runtimeMetrics.media.captureToGoReceive.count : 0,
    actionParseToDispatchSamples: runtimeMetrics && runtimeMetrics.actions && runtimeMetrics.actions.parseToDispatch ? runtimeMetrics.actions.parseToDispatch.count : 0,
  };
}

async function snapshotsStart() {
  // If the renderer reports disabled session-start briefly after negotiation, wait for it.
  await waitSnapshot(
    cdpClient,
    (snapshot) => snapshot.session.startDisabled === false,
    { timeoutMs: 10000, intervalMs: 200, label: 'session-start enabled' },
  );
}

try {
  await main();
} catch (error) {
  finalSummary.error = { stage, message: String((error && error.message) || error) };
  console.error(`E2E failed at stage=${stage}: ${finalSummary.error.message}`);
} finally {
  try {
    log('Cleaning up processes and temporary config...');
    finalSummary.cleanup = await cleanup();
    log(`Cleanup: endpointAbsent=${finalSummary.cleanup.endpointAbsent} protectedConfigAbsent=${finalSummary.cleanup.protectedConfigAbsent} remainingHelperPids=${JSON.stringify(finalSummary.cleanup.remainingHelperPids)} remainingNewProcesses=${JSON.stringify(finalSummary.cleanup.remainingNewProcesses)} preexistingUnrelated=${JSON.stringify(finalSummary.cleanup.remainingProcesses.filter((item) => (finalSummary.cleanup.remainingNewProcesses || []).every((n) => !item || !n || n.pid !== item.pid)))}`);
  } catch (error) {
    finalSummary.cleanup = { error: String((error && error.message) || error) };
    console.error(`Cleanup error: ${finalSummary.cleanup.error}`);
  }
  finalSummary.finishedAt = new Date().toISOString();
  finalSummary.checks = {
    ...finalSummary.checks,
    cleanupEndpointAbsent: Boolean(finalSummary.cleanup && finalSummary.cleanup.endpointAbsent),
    cleanupProtectedConfigAbsent: Boolean(finalSummary.cleanup && finalSummary.cleanup.protectedConfigAbsent),
    cleanupRemainingNewProcesses: (finalSummary.cleanup && finalSummary.cleanup.remainingNewProcesses) || [],
    cleanupCdpStillResponds: Boolean(finalSummary.cleanup && finalSummary.cleanup.cdpStillResponds),
  };
  try {
    saveJson('summary.json', finalSummary);
  } catch {
    // ignore
  }
  console.log(`[e2e] summary: ${path.join(outDir, 'summary.json')}`);
  if (finalSummary.error) {
    process.exitCode = 1;
  }
}
