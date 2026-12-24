#!/usr/bin/env node
// Skydive daily-use launcher for Windows.
//
// Starts the local Skydive runtime when needed, launches the Electron app in
// UI-only daily mode, and cleans up only the processes this launcher started.
// This is the internal daily-use entry point: it does not create test fixtures,
// protected-targets configuration, or an automated dialog driver.

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..');
const ELECTRON_APP_DIR = path.join(REPO, 'clients', 'electron');
const DEFAULT_RUNTIME_EXE = path.join(REPO, 'dist', 'windows', 'amd64', 'open-computer-use.exe');
const DEFAULT_HOST_EXE = path.join(REPO, 'dist', 'windows', 'amd64', 'skydive-agent-host.exe');
const DEFAULT_ELECTRON_EXE = path.join(
  ELECTRON_APP_DIR,
  'node_modules',
  'electron',
  'dist',
  'electron.exe',
);
const DEFAULT_AUTH_FILE = path.join(os.homedir(), '.local', 'share', 'opencode', 'auth.json');
const DAILY_SETTINGS_DIR_NAME = 'skydive-electron-reference-host';
const DAILY_SETTINGS_FILE_NAME = 'daily-settings.json';

const RUNTIME_ENDPOINT_TIMEOUT_MS = 15000;
const RUNTIME_STOP_TIMEOUT_MS = 7000;
const CHILD_EXIT_WAIT_MS = 3000;
const TASKKILL_TIMEOUT_MS = 8000;

const USAGE = `Skydive daily launcher (Windows)

Usage:
  node scripts/skydive-daily.mjs [options]
  npm run skydive:daily -- [options]

Starts the local Skydive runtime if it is not already running, then launches the
Electron app in UI-only daily mode. No test fixtures, protected-targets config,
or automated dialog driver are used.

Options:
  --runtime-exe <path>         Runtime executable
                               (default: ${DEFAULT_RUNTIME_EXE})
                               Its sibling ocu-native-helper.exe must exist.
  --host-exe <path>            Daily agent host executable
                               (default: ${DEFAULT_HOST_EXE})
  --electron-exe <path>        Electron executable
                               (default: ${DEFAULT_ELECTRON_EXE})
  --out <dir>                  Log directory outside the repository
                               (default: <temp>/opencode/skydive-daily/<timestamp>)
  --model <value>              Sets OCU_DAILY_MODEL
  --provider <value>           Sets OCU_DAILY_PROVIDER
  --api-endpoint <url>         Sets OCU_DAILY_API_ENDPOINT
  --auth-file <path>           OpenCode auth.json path for the opencode-go key
                               (default: ${DEFAULT_AUTH_FILE})
  --window-id <id>             Sets OCU_DAILY_WINDOW_ID
  --max-elements <n>           Sets OCU_DAILY_MAX_ELEMENTS (1..1000)
  --max-steps <n>              Sets OCU_DAILY_MAX_STEPS (0 = unlimited; default 0)
  --max-tokens <n>             Sets OCU_DAILY_MAX_TOKENS (1..1000000; default 32768)
  --frame-push <mode>          Sets OCU_DAILY_FRAME_PUSH (off|latest|window)
  -h, --help                   Show this help

Credential handling:
  OCU_MODEL_API_KEY is taken from the environment when set; otherwise the
  opencode-go key is read from --auth-file (or ~/.local/share/opencode/auth.json).
  The key is passed to Electron only through the child environment and is never
  logged or placed in command-line arguments. If no key is found, the launcher
  still starts and warns that the daily host may show an authentication error.

Lifecycle:
  If %LOCALAPPDATA%/OpenComputerUse/runtime/endpoint.json already exists, the
  launcher reuses that runtime and leaves it running on exit. Otherwise it runs
  "runtime serve", waits up to 15s for the endpoint, and stops only the runtime
  it started when Electron exits or the launcher is interrupted.

Daily use:
  Type the first task in the Electron window. The first task starts the agent
  and shows native capture consent. Close the Electron window to stop.
`;

const state = {
  config: null,
  ownedRuntime: null,
  electron: null,
  cleanupPromise: null,
  cleanupStarted: false,
  cleanupFinished: false,
  logFd: null,
  logFilePath: null,
  childLogFds: new Set(),
  interruptedSignal: null,
  interruptPromise: null,
  interruptResolve: null,
  signalHandlersInstalled: false,
};

function logLine(level, message) {
  const prefix = `[skydive-daily] ${new Date().toISOString()}`;
  const line = level ? `${prefix} ${level}: ${message}` : `${prefix} ${message}`;
  if (level === 'ERROR') console.error(line);
  else if (level === 'WARNING') console.warn(line);
  else console.log(line);
  if (state.logFd !== null) {
    try {
      fs.writeSync(state.logFd, `${line}\n`);
    } catch {
      // Console logging still works if the log file becomes unavailable.
    }
  }
}

const log = (message) => logLine('', message);
const warn = (message) => logLine('WARNING', message);
const logError = (message) => logLine('ERROR', message);

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function parseArgs(argv) {
  const opts = {
    help: false,
    runtimeExe: null,
    hostExe: null,
    electronExe: null,
    out: null,
    model: null,
    provider: null,
    apiEndpoint: null,
    authFile: null,
    windowId: null,
    maxElements: null,
    maxSteps: null,
    maxTokens: null,
    framePush: null,
  };

  const valueOptions = new Map([
    ['--runtime-exe', 'runtimeExe'],
    ['--host-exe', 'hostExe'],
    ['--electron-exe', 'electronExe'],
    ['--out', 'out'],
    ['--model', 'model'],
    ['--provider', 'provider'],
    ['--api-endpoint', 'apiEndpoint'],
    ['--auth-file', 'authFile'],
    ['--window-id', 'windowId'],
    ['--max-elements', 'maxElements'],
    ['--max-steps', 'maxSteps'],
    ['--max-tokens', 'maxTokens'],
    ['--frame-push', 'framePush'],
  ]);

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '-h' || arg === '--help') {
      opts.help = true;
      continue;
    }
    if (!arg.startsWith('--')) {
      throw new Error(`unexpected argument: ${arg}`);
    }

    let key = arg;
    let inlineValue;
    const eq = arg.indexOf('=');
    if (eq >= 0) {
      key = arg.slice(0, eq);
      inlineValue = arg.slice(eq + 1);
    }

    const property = valueOptions.get(key);
    if (!property) {
      throw new Error(`unknown option: ${key}`);
    }

    let value = inlineValue;
    if (value === undefined) {
      value = argv[++i];
      if (value === undefined || value.startsWith('--')) {
        throw new Error(`missing value for ${key}`);
      }
    }
    if (value === '') {
      throw new Error(`empty value for ${key}`);
    }
    opts[property] = value;
  }

  return opts;
}

function isWithin(parent, child) {
  const rel = path.relative(parent, child);
  return rel === '' || (!rel.startsWith(`..${path.sep}`) && rel !== '..' && !path.isAbsolute(rel));
}

function defaultLocalAppDataDir() {
  const env = process.env.LOCALAPPDATA;
  if (typeof env === 'string' && env.trim() !== '') return env;
  if (process.platform === 'win32') return path.join(os.homedir(), 'AppData', 'Local');
  return process.env.XDG_CACHE_HOME || path.join(os.homedir(), '.cache');
}

function defaultAppDataDir() {
  const env = process.env.APPDATA;
  if (typeof env === 'string' && env.trim() !== '') return env;
  if (process.platform === 'win32') return path.join(os.homedir(), 'AppData', 'Roaming');
  return process.env.XDG_CONFIG_HOME || path.join(os.homedir(), '.config');
}

function dailySettingsPath() {
  return path.join(defaultAppDataDir(), DAILY_SETTINGS_DIR_NAME, DAILY_SETTINGS_FILE_NAME);
}

// Read the saved master safety-guards switch. Missing/invalid settings default
// ON; only an explicit boolean false opts out of all safety gates.
function resolveSafetyGuardsEnabled() {
  try {
    const raw = fs.readFileSync(dailySettingsPath(), 'utf8').replace(/^\uFEFF/, '');
    const parsed = JSON.parse(raw);
    if (
      parsed &&
      typeof parsed === 'object' &&
      !Array.isArray(parsed) &&
      parsed.safetyGuards === false
    ) {
      return false;
    }
  } catch {
    // Missing or unreadable settings keep the safe default (guards enabled).
  }
  return true;
}

function buildConfig(opts) {
  const runtimeExe = opts.runtimeExe
    ? path.resolve(process.cwd(), opts.runtimeExe)
    : DEFAULT_RUNTIME_EXE;
  const hostExe = opts.hostExe ? path.resolve(process.cwd(), opts.hostExe) : DEFAULT_HOST_EXE;
  const electronExe = opts.electronExe
    ? path.resolve(process.cwd(), opts.electronExe)
    : DEFAULT_ELECTRON_EXE;
  const authFile = opts.authFile ? path.resolve(process.cwd(), opts.authFile) : DEFAULT_AUTH_FILE;
  const outDir = opts.out
    ? path.resolve(process.cwd(), opts.out)
    : path.join(
        os.tmpdir(),
        'opencode',
        'skydive-daily',
        new Date().toISOString().replace(/[:.]/g, '-'),
      );

  if (isWithin(REPO, outDir)) {
    throw new Error(`--out must be a directory outside the repository: ${outDir}`);
  }

  if (opts.windowId !== null && !/^\d+$/.test(opts.windowId)) {
    throw new Error(`--window-id must be a non-negative integer, got: ${opts.windowId}`);
  }

  let maxElements = null;
  if (opts.maxElements !== null) {
    const value = Number(opts.maxElements);
    if (
      !/^\d+$/.test(opts.maxElements) ||
      !Number.isInteger(value) ||
      value < 1 ||
      value > 1000
    ) {
      throw new Error(`--max-elements must be an integer between 1 and 1000, got: ${opts.maxElements}`);
    }
    maxElements = String(value);
  }

  let maxSteps = null;
  if (opts.maxSteps !== null) {
    const value = Number(opts.maxSteps);
    if (
      !/^\d+$/.test(opts.maxSteps) ||
      !Number.isInteger(value) ||
      value < 0 ||
      value > 100000
    ) {
      throw new Error(`--max-steps must be an integer between 0 and 100000 (0 = unlimited), got: ${opts.maxSteps}`);
    }
    maxSteps = String(value);
  }

  let maxTokens = null;
  if (opts.maxTokens !== null) {
    const value = Number(opts.maxTokens);
    if (
      !/^\d+$/.test(opts.maxTokens) ||
      !Number.isInteger(value) ||
      value < 1 ||
      value > 1000000
    ) {
      throw new Error(`--max-tokens must be an integer between 1 and 1000000, got: ${opts.maxTokens}`);
    }
    maxTokens = String(value);
  }

  let framePush = null;
  if (opts.framePush !== null) {
    const value = opts.framePush.toLowerCase();
    if (!['off', 'latest', 'window'].includes(value)) {
      throw new Error(`--frame-push must be off, latest, or window, got: ${opts.framePush}`);
    }
    framePush = value;
  }

  const endpointPath = path.join(
    defaultLocalAppDataDir(),
    'OpenComputerUse',
    'runtime',
    'endpoint.json',
  );

  return {
    runtimeExe,
    helperExe: path.join(path.dirname(runtimeExe), 'ocu-native-helper.exe'),
    hostExe,
    electronExe,
    electronAppDir: ELECTRON_APP_DIR,
    authFile,
    outDir,
    endpointPath,
    model: opts.model,
    provider: opts.provider,
    apiEndpoint: opts.apiEndpoint,
    windowId: opts.windowId,
    maxElements,
    maxSteps,
    maxTokens,
    framePush,
    safetyGuards: resolveSafetyGuardsEnabled(),
  };
}

function initLogging(outDir) {
  fs.mkdirSync(outDir, { recursive: true });
  state.logFilePath = path.join(outDir, 'launcher.log');
  state.logFd = fs.openSync(state.logFilePath, 'a');
}

function closeLogFd() {
  if (state.logFd !== null) {
    try {
      fs.closeSync(state.logFd);
    } catch {
      // Ignore close failures during shutdown.
    }
    state.logFd = null;
  }
}

function closeChildLogFds() {
  for (const fd of state.childLogFds) {
    try {
      fs.closeSync(fd);
    } catch {
      // Ignore close failures during shutdown.
    }
  }
  state.childLogFds.clear();
}

function requireFile(filePath, description) {
  let stat;
  try {
    stat = fs.statSync(filePath);
  } catch {
    throw new Error(`${description} not found: ${filePath}`);
  }
  if (!stat.isFile()) {
    throw new Error(`${description} is not a file: ${filePath}`);
  }
}

function requireDirectory(dirPath, description) {
  let stat;
  try {
    stat = fs.statSync(dirPath);
  } catch {
    throw new Error(`${description} not found: ${dirPath}`);
  }
  if (!stat.isDirectory()) {
    throw new Error(`${description} is not a directory: ${dirPath}`);
  }
}

function validateFiles(config) {
  requireFile(config.runtimeExe, 'Runtime executable');
  requireFile(
    config.helperExe,
    'Runtime native helper (ocu-native-helper.exe must be next to the runtime executable)',
  );
  requireFile(config.hostExe, 'Daily agent host executable');
  requireFile(config.electronExe, 'Electron executable');
  requireDirectory(config.electronAppDir, 'Electron app directory');
}

function resolveCredential(authFile) {
  const envKey = process.env.OCU_MODEL_API_KEY;
  if (typeof envKey === 'string' && envKey.trim() !== '') {
    log('Model API key resolved from environment variable OCU_MODEL_API_KEY.');
    return { key: envKey.trim(), source: 'env' };
  }

  let raw;
  try {
    raw = fs.readFileSync(authFile, 'utf8');
  } catch (error) {
    const detail = error && error.code ? error.code : String((error && error.message) || error);
    warn(
      `No model API key loaded: OCU_MODEL_API_KEY is unset and auth file could not be read ` +
        `(${authFile}: ${detail}). Launching anyway; the daily host may show an authentication error.`,
    );
    return null;
  }

  let auth;
  try {
    auth = JSON.parse(raw.replace(/^\uFEFF/, ''));
  } catch {
    warn(
      `No model API key loaded: auth file is not valid JSON (${authFile}). ` +
        'Launching anyway; the daily host may show an authentication error.',
    );
    return null;
  }

  const key = auth && auth['opencode-go'] && auth['opencode-go'].key;
  if (typeof key !== 'string' || key.trim() === '') {
    warn(
      `No model API key loaded: opencode-go.key is missing in ${authFile}. ` +
        'Launching anyway; the daily host may show an authentication error.',
    );
    return null;
  }

  log(`Model API key resolved from ${authFile} (opencode-go).`);
  return { key: key.trim(), source: 'auth-file' };
}

function installSignalHandlers() {
  if (state.signalHandlersInstalled) return;
  state.signalHandlersInstalled = true;
  state.interruptPromise = new Promise((resolve) => {
    state.interruptResolve = resolve;
  });

  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.on(signal, () => {
      if (state.interruptedSignal) return;
      state.interruptedSignal = signal;
      warn(`Received ${signal}; stopping...`);
      if (state.interruptResolve) state.interruptResolve(signal);
    });
  }
}

function signalExitCode(signal) {
  if (signal === 'SIGINT') return 130;
  if (signal === 'SIGTERM') return 143;
  return 1;
}

function openChildLogs(name) {
  const stdoutPath = path.join(state.config.outDir, `${name}.stdout.log`);
  const stderrPath = path.join(state.config.outDir, `${name}.stderr.log`);
  const stdoutFd = fs.openSync(stdoutPath, 'a');
  const stderrFd = fs.openSync(stderrPath, 'a');
  state.childLogFds.add(stdoutFd);
  state.childLogFds.add(stderrFd);
  return { stdoutPath, stderrPath, stdoutFd, stderrFd };
}

function pipeChildLogs(child, name) {
  const logs = openChildLogs(name);
  let stderrTail = '';
  if (child.stdout) {
    child.stdout.on('data', (chunk) => {
      try {
        fs.writeSync(logs.stdoutFd, chunk);
      } catch {
        // Logging failure must not affect the launcher.
      }
    });
  }
  if (child.stderr) {
    child.stderr.on('data', (chunk) => {
      try {
        fs.writeSync(logs.stderrFd, chunk);
      } catch {
        // Logging failure must not affect the launcher.
      }
      stderrTail = `${stderrTail}${chunk.toString('utf8')}`.slice(-4096);
    });
  }
  return {
    ...logs,
    getStderrTail: () => stderrTail,
  };
}

async function waitForEndpoint(runtime, endpointPath) {
  const startedAt = Date.now();
  let lastNotice = 0;

  while (Date.now() - startedAt < RUNTIME_ENDPOINT_TIMEOUT_MS) {
    if (state.interruptedSignal) {
      throw new Error(`interrupted by ${state.interruptedSignal}`);
    }
    if (runtime.spawnError) {
      throw new Error(`failed to start runtime: ${runtime.spawnError.message || runtime.spawnError}`);
    }
    if (runtime.exit || runtime.child.exitCode !== null || runtime.child.signalCode !== null) {
      const exit = runtime.exit || { code: runtime.child.exitCode, signal: runtime.child.signalCode };
      const tail = runtime.logs && runtime.logs.getStderrTail ? runtime.logs.getStderrTail().trim() : '';
      throw new Error(
        `runtime exited before publishing endpoint (code=${exit.code}, signal=${exit.signal})` +
          (tail ? `; stderr tail: ${tail.slice(-1000)}` : ''),
      );
    }
    if (fs.existsSync(endpointPath)) return;

    const elapsed = Date.now() - startedAt;
    if (elapsed - lastNotice >= 5000) {
      lastNotice = elapsed;
      log(`Still waiting for runtime endpoint... (${Math.round(elapsed / 1000)}s)`);
    }
    await sleep(150);
  }

  if (state.interruptedSignal) {
    throw new Error(`interrupted by ${state.interruptedSignal}`);
  }
  if (fs.existsSync(endpointPath)) return;
  throw new Error(
    `timed out after ${RUNTIME_ENDPOINT_TIMEOUT_MS / 1000}s waiting for runtime endpoint: ${endpointPath}`,
  );
}

async function ensureRuntime(config) {
  if (fs.existsSync(config.endpointPath)) {
    log(
      `Reusing existing runtime (endpoint exists: ${config.endpointPath}); ` +
        'it will not be started or stopped by this launcher.',
    );
    return;
  }

  log(`Starting runtime: "${config.runtimeExe}" runtime serve (cwd: ${REPO})`);
  const runtimeEnv = {
    ...process.env,
    OCU_DAILY_ACTION_TIMING: '1',
    OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1',
    OCU_SAFETY_GUARDS: config.safetyGuards ? '1' : '0',
  };
  const child = spawn(config.runtimeExe, ['runtime', 'serve'], {
    cwd: REPO,
    env: runtimeEnv,
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
    detached: process.platform !== 'win32',
  });

  const runtime = {
    child,
    pid: child.pid,
    spawnError: null,
    exit: null,
    logs: null,
  };
  state.ownedRuntime = runtime;

  child.on('error', (error) => {
    runtime.spawnError = error;
  });
  child.on('exit', (code, signal) => {
    runtime.exit = { code, signal };
  });
  runtime.logs = pipeChildLogs(child, 'runtime');

  log(
    `Runtime child started (pid=${runtime.pid ?? 'unknown'}); ` +
      `waiting up to ${RUNTIME_ENDPOINT_TIMEOUT_MS / 1000}s for endpoint...`,
  );
  await waitForEndpoint(runtime, config.endpointPath);
  log(`Runtime ready (pid=${runtime.pid}); endpoint: ${config.endpointPath}`);
}

function buildElectronEnv(config, credential) {
  const env = {
    ...process.env,
    OCU_ELECTRON_UI_ONLY: '1',
    OCU_DAILY_ENABLED: '1',
    OCU_DAILY_HOST_EXE: config.hostExe,
    OCU_DAILY_LOG_DIR: config.outDir,
    OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1',
    OCU_DAILY_SAFETY_GUARDS: config.safetyGuards ? '1' : '0',
  };

  if (config.model !== null) env.OCU_DAILY_MODEL = config.model;
  if (config.provider !== null) env.OCU_DAILY_PROVIDER = config.provider;
  if (config.apiEndpoint !== null) env.OCU_DAILY_API_ENDPOINT = config.apiEndpoint;
  if (config.windowId !== null) env.OCU_DAILY_WINDOW_ID = config.windowId;
  if (config.maxElements !== null) env.OCU_DAILY_MAX_ELEMENTS = config.maxElements;
  if (config.maxSteps !== null) env.OCU_DAILY_MAX_STEPS = config.maxSteps;
  if (config.maxTokens !== null) env.OCU_DAILY_MAX_TOKENS = config.maxTokens;
  if (config.framePush !== null) env.OCU_DAILY_FRAME_PUSH = config.framePush;

  if (credential && credential.key) {
    env.OCU_MODEL_API_KEY = credential.key;
  } else {
    delete env.OCU_MODEL_API_KEY;
  }

  return env;
}

function launchElectron(config, credential) {
  const env = buildElectronEnv(config, credential);
  log(`Launching Electron: "${config.electronExe}" "${config.electronAppDir}" (cwd: ${REPO})`);

  const child = spawn(config.electronExe, [config.electronAppDir], {
    cwd: REPO,
    env,
    stdio: ['ignore', 'pipe', 'pipe'],
    // Do not pass windowsHide here: on Windows it sets STARTUPINFO SW_HIDE, which
    // Electron inherits and applies to the first BrowserWindow, leaving the main
    // window hidden even after ready-to-show calls show().
    windowsHide: false,
    detached: process.platform !== 'win32',
  });

  const electron = {
    child,
    pid: child.pid,
    spawnError: null,
    exit: null,
    logs: null,
  };
  state.electron = electron;

  child.on('error', (error) => {
    electron.spawnError = error;
  });
  child.on('exit', (code, signal) => {
    electron.exit = { code, signal };
  });
  electron.logs = pipeChildLogs(child, 'electron');

  log(`Electron launched (pid=${electron.pid ?? 'unknown'}).`);
  log('Daily task input is in the Electron window.');
  log('Type your first task to start the agent; Windows will show native capture consent.');
  log('Close the Electron window to stop; the launcher will clean up the runtime it started.');
  return electron;
}

function waitForElectronOrInterrupt(electron) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (result) => {
      if (settled) return;
      settled = true;
      resolve(result);
    };

    electron.child.once('error', (error) => finish({ error }));
    electron.child.once('exit', (code, signal) => finish({ code, signal }));
    if (state.interruptPromise) {
      state.interruptPromise.then((signal) => finish({ interrupted: signal }));
    }

    if (electron.spawnError) finish({ error: electron.spawnError });
    else if (electron.exit) finish(electron.exit);
    else if (state.interruptedSignal) finish({ interrupted: state.interruptedSignal });
  });
}

function processExists(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    return Boolean(error && error.code === 'EPERM');
  }
}

function childStillRunning(info) {
  if (!info || !info.pid) return false;
  if (info.exit) return false;
  if (info.child.exitCode !== null || info.child.signalCode !== null) return false;
  return processExists(info.pid);
}

function killProcessTreeSync(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  if (process.platform === 'win32') {
    const result = spawnSync('taskkill', ['/PID', String(pid), '/T', '/F'], {
      windowsHide: true,
      encoding: 'utf8',
      timeout: TASKKILL_TIMEOUT_MS,
    });
    return result.status === 0;
  }
  try {
    process.kill(-pid, 'SIGKILL');
    return true;
  } catch {
    try {
      process.kill(pid, 'SIGKILL');
      return true;
    } catch {
      return false;
    }
  }
}

function waitForChildExit(child, timeoutMs) {
  if (!child) return Promise.resolve(true);
  if (child.exitCode !== null || child.signalCode !== null) return Promise.resolve(true);
  return new Promise((resolve) => {
    let settled = false;
    const finish = (value) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      child.removeListener('exit', onExit);
      resolve(value);
    };
    const onExit = () => finish(true);
    const timer = setTimeout(() => finish(false), timeoutMs);
    child.once('exit', onExit);
  });
}

function removeOwnedEndpoint(endpointPath, ownedPid) {
  if (!fs.existsSync(endpointPath)) return;

  let endpointPid = null;
  try {
    const raw = fs.readFileSync(endpointPath, 'utf8').replace(/^\uFEFF/, '');
    const endpoint = JSON.parse(raw);
    if (endpoint && typeof endpoint.runtimePid === 'number') {
      endpointPid = endpoint.runtimePid;
    }
  } catch {
    // An unreadable endpoint left behind by the owned runtime is stale.
  }

  if (endpointPid !== null && endpointPid !== ownedPid) {
    log(
      `Endpoint belongs to runtime pid=${endpointPid}, not owned runtime pid=${ownedPid}; leaving it in place.`,
    );
    return;
  }

  try {
    fs.rmSync(endpointPath, { force: true });
    log(`Removed owned runtime endpoint: ${endpointPath}`);
  } catch (error) {
    warn(
      `Failed to remove owned runtime endpoint (${endpointPath}): ${(error && error.message) || error}`,
    );
  }
}

function cleanupAsync() {
  if (state.cleanupPromise) return state.cleanupPromise;
  state.cleanupStarted = true;

  state.cleanupPromise = (async () => {
    log('Cleaning up...');

    const electron = state.electron;
    if (electron && childStillRunning(electron)) {
      log(`Stopping Electron process tree (pid=${electron.pid})...`);
      killProcessTreeSync(electron.pid);
      let exited = await waitForChildExit(electron.child, CHILD_EXIT_WAIT_MS);
      if (!exited && childStillRunning(electron)) {
        warn(`Electron pid=${electron.pid} still appears alive; retrying termination...`);
        killProcessTreeSync(electron.pid);
        exited = await waitForChildExit(electron.child, 1000);
      }
      if (!exited) warn(`Electron pid=${electron.pid} did not report exit after termination.`);
    }

    const runtime = state.ownedRuntime;
    if (runtime) {
      log(`Stopping owned runtime (pid=${runtime.pid}) with: "${state.config.runtimeExe}" runtime stop`);
      const stopResult = spawnSync(state.config.runtimeExe, ['runtime', 'stop'], {
        cwd: REPO,
        env: process.env,
        windowsHide: true,
        encoding: 'utf8',
        timeout: RUNTIME_STOP_TIMEOUT_MS,
      });

      if (stopResult.error) {
        warn(
          `runtime stop failed: ${stopResult.error.code || stopResult.error.message || String(stopResult.error)}`,
        );
      } else if (stopResult.status !== 0) {
        warn(
          `runtime stop exited with code ${stopResult.status}` +
            (stopResult.signal ? ` (signal=${stopResult.signal})` : '') +
            '.',
        );
      } else {
        log('runtime stop completed.');
      }

      let exited = await waitForChildExit(runtime.child, CHILD_EXIT_WAIT_MS);
      if (!exited && childStillRunning(runtime)) {
        warn(`Owned runtime pid=${runtime.pid} still alive after stop; terminating process tree.`);
        killProcessTreeSync(runtime.pid);
        exited = await waitForChildExit(runtime.child, 1000);
      }
      if (!exited) warn(`Owned runtime pid=${runtime.pid} did not report exit after termination.`);

      removeOwnedEndpoint(state.config.endpointPath, runtime.pid);
    } else {
      log('Runtime was reused; leaving the existing runtime running and endpoint untouched.');
    }

    closeChildLogFds();
    state.cleanupFinished = true;
  })();

  return state.cleanupPromise;
}

function cleanupSync() {
  if (state.cleanupFinished) return;
  try {
    if (state.electron && childStillRunning(state.electron)) {
      killProcessTreeSync(state.electron.pid);
    }
    if (state.ownedRuntime && state.config) {
      if (childStillRunning(state.ownedRuntime)) {
        spawnSync(state.config.runtimeExe, ['runtime', 'stop'], {
          cwd: REPO,
          env: process.env,
          windowsHide: true,
          encoding: 'utf8',
          timeout: 4000,
        });
        if (childStillRunning(state.ownedRuntime)) {
          killProcessTreeSync(state.ownedRuntime.pid);
        }
      }
      removeOwnedEndpoint(state.config.endpointPath, state.ownedRuntime.pid);
    }
  } catch {
    // Best effort during process exit.
  }
  closeChildLogFds();
  state.cleanupFinished = true;
}

process.on('exit', () => {
  if (!state.cleanupFinished) cleanupSync();
  closeChildLogFds();
  closeLogFd();
});

async function run() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(`Error: ${error.message}\n`);
    console.error(USAGE);
    process.exitCode = 1;
    return;
  }

  if (opts.help) {
    console.log(USAGE);
    return;
  }

  let config;
  try {
    config = buildConfig(opts);
    state.config = config;
    initLogging(config.outDir);
  } catch (error) {
    console.error(`Error: ${error.message}`);
    process.exitCode = 1;
    return;
  }

  log('Starting Skydive daily launcher.');
  log(`Repository: ${REPO}`);
  log(`Log directory: ${config.outDir}`);
  log(`Runtime endpoint: ${config.endpointPath}`);
  if (!config.safetyGuards) {
    warn(
      'Safety guards are DISABLED in daily-settings.json (safetyGuards=false): ALL safety gates ' +
        '(capture consent, protected-target confirmation, password-field refusal, UIPI/elevated ' +
        'integrity refusal, stale freshness/target checks, action loop guard) will be bypassed.',
    );
  }

  try {
    validateFiles(config);
    const credential = resolveCredential(config.authFile);
    installSignalHandlers();

    await ensureRuntime(config);
    if (state.interruptedSignal) {
      throw new Error(`interrupted by ${state.interruptedSignal}`);
    }

    const electron = launchElectron(config, credential);
    const result = await waitForElectronOrInterrupt(electron);

    if (result.interrupted) {
      log(`Launcher received ${result.interrupted}; stopping Electron...`);
    } else if (result.error) {
      throw new Error(`failed to start Electron: ${result.error.message || result.error}`);
    } else {
      log(`Electron exited (code=${result.code}, signal=${result.signal}).`);
    }

    await cleanupAsync();
    const exitCode = result.interrupted
      ? signalExitCode(result.interrupted)
      : typeof result.code === 'number'
        ? result.code
        : 1;
    log(`Exiting with code ${exitCode}. Logs: ${config.outDir}`);
    closeLogFd();
    process.exit(exitCode);
  } catch (error) {
    if (state.interruptedSignal) {
      log(`Startup interrupted by ${state.interruptedSignal}.`);
    } else {
      logError(`Startup failed: ${(error && error.message) || String(error)}`);
    }
    await cleanupAsync();
    const exitCode = state.interruptedSignal ? signalExitCode(state.interruptedSignal) : 1;
    log(`Exiting with code ${exitCode}. Logs: ${config.outDir}`);
    closeLogFd();
    process.exit(exitCode);
  }
}

run();
