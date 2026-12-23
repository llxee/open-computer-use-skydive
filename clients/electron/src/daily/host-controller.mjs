// Interactive daily-use text task host controller.
//
// Spawns `skydive-agent-host --interactive` lazily, parses its stdout line
// protocol (CAPABILITIES / RESULT / EVENT), tracks one active task at a time,
// and exposes narrow command methods for the Electron main process. No
// Electron imports: tests inject a fake child process / fs reader directly.

import { spawn as nodeSpawn } from 'node:child_process';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  DEFAULT_DAILY_CAPABILITIES_TIMEOUT_MS,
  MAX_HOST_ERROR_CHARS,
  MAX_HOST_LINE_CHARS,
  buildHostArgs,
  isDailyModeEnabled,
  parseHostLine,
  sanitizeBoundedText,
  validateDailyPlaybackPayload,
  validateDailyTaskText,
  validateDailyVoicePcmBase64,
} from './daily-model.mjs';

const DAILY_DIR = path.dirname(fileURLToPath(import.meta.url));
const DEFAULT_ELECTRON_SRC_DIR = path.resolve(DAILY_DIR, '..');
const TASK_CLOSED_SOURCES = Object.freeze([
  'stop-pill',
  'panel-stop',
  'host-exit',
  'teardown',
]);

export function normalizeTaskClosedSource(source) {
  return typeof source === 'string' && TASK_CLOSED_SOURCES.includes(source)
    ? source
    : 'teardown';
}

export function resolveDailyHostExePath(env, electronSrcDir = DEFAULT_ELECTRON_SRC_DIR) {
  const source = env && typeof env === 'object' ? env : {};
  const configured =
    typeof source.OCU_DAILY_HOST_EXE === 'string' ? source.OCU_DAILY_HOST_EXE.trim() : '';
  if (configured.length > 0) {
    return configured;
  }
  const baseDir =
    typeof electronSrcDir === 'string' && electronSrcDir.length > 0
      ? electronSrcDir
      : DEFAULT_ELECTRON_SRC_DIR;
  return path.resolve(baseDir, '..', '..', '..', 'dist', 'windows', 'amd64', 'skydive-agent-host.exe');
}

export async function resolveDailyCredentialKey(options = {}) {
  const env = options.env && typeof options.env === 'object' ? options.env : process.env;
  const homeDir =
    typeof options.homeDir === 'string' && options.homeDir.length > 0
      ? options.homeDir
      : os.homedir();
  const readFile = typeof options.readFile === 'function' ? options.readFile : fs.readFile;

  const envKey = typeof env.OCU_MODEL_API_KEY === 'string' ? env.OCU_MODEL_API_KEY.trim() : '';
  if (envKey.length > 0) {
    return envKey;
  }
  const authPath = path.join(homeDir, '.local', 'share', 'opencode', 'auth.json');
  try {
    const raw = await readFile(authPath, 'utf8');
    const text = typeof raw === 'string' ? raw : Buffer.isBuffer(raw) ? raw.toString('utf8') : '';
    if (text.length === 0) {
      return null;
    }
    const parsed = JSON.parse(text);
    const entry = parsed && typeof parsed === 'object' ? parsed['opencode-go'] : null;
    const key =
      entry && typeof entry === 'object' && typeof entry.key === 'string' ? entry.key.trim() : '';
    return key.length > 0 ? key : null;
  } catch {
    return null;
  }
}

export class DailyHostController {
  constructor(options = {}) {
    this.env = options.env && typeof options.env === 'object' ? options.env : process.env;
    this.spawn = typeof options.spawn === 'function' ? options.spawn : nodeSpawn;
    this.readFile = typeof options.readFile === 'function' ? options.readFile : fs.readFile;
    this.homeDir =
      typeof options.homeDir === 'string' && options.homeDir.length > 0
        ? options.homeDir
        : os.homedir();
    this.electronSrcDir =
      typeof options.electronSrcDir === 'string' && options.electronSrcDir.length > 0
        ? options.electronSrcDir
        : DEFAULT_ELECTRON_SRC_DIR;
    this.onEvent = typeof options.onEvent === 'function' ? options.onEvent : () => {};
    this.killTimeoutMs =
      Number.isSafeInteger(options.killTimeoutMs) && options.killTimeoutMs > 0
        ? options.killTimeoutMs
        : 3000;
    this.capabilitiesTimeoutMs =
      Number.isSafeInteger(options.capabilitiesTimeoutMs) && options.capabilitiesTimeoutMs > 0
        ? options.capabilitiesTimeoutMs
        : DEFAULT_DAILY_CAPABILITIES_TIMEOUT_MS;

    this.child = null;
    this.state = 'idle';
    this.capabilities = null;
    this.lastError = null;
    this.lineBuffer = '';
    this.stderrBuffer = '';
    this.startPromise = null;
    this.capabilityWaiters = new Set();
  }

  isEnabled() {
    return isDailyModeEnabled(this.env);
  }

  isHostStarted() {
    return Boolean(this.child);
  }

  getState() {
    return {
      enabled: this.isEnabled(),
      hostStarted: this.isHostStarted(),
      state: this.state,
      capabilities: this.capabilities,
      lastError: this.lastError,
    };
  }

  emit(payload) {
    try {
      this.onEvent(payload);
    } catch {
      // Event delivery to the renderer is best-effort.
    }
  }

  emitState() {
    this.emit({
      kind: 'state',
      state: this.state,
      hostStarted: this.isHostStarted(),
      capabilities: this.capabilities,
      lastError: this.lastError,
    });
  }

  emitProtocolError() {
    this.lastError = 'daily/host-protocol-error';
    this.emit({
      kind: 'error',
      errorCode: 'daily/host-protocol-error',
      message: '每日助手代理输出格式无效。',
    });
  }

  async resolveCredentialKey() {
    return resolveDailyCredentialKey({
      env: this.env,
      homeDir: this.homeDir,
      readFile: this.readFile,
    });
  }

  buildChildEnv(key) {
    const childEnv = { ...this.env };
    if (typeof key === 'string' && key.length > 0) {
      childEnv.OCU_MODEL_API_KEY = key;
    } else {
      delete childEnv.OCU_MODEL_API_KEY;
    }
    return childEnv;
  }

  ensureStarted() {
    if (this.isHostStarted()) {
      return Promise.resolve({ ok: true });
    }
    if (this.startPromise) {
      return this.startPromise;
    }
    this.startPromise = this.startHost().finally(() => {
      this.startPromise = null;
    });
    return this.startPromise;
  }

  async startHost() {
    const hostExe = resolveDailyHostExePath(this.env, this.electronSrcDir);
    const args = buildHostArgs(this.env);
    const key = await this.resolveCredentialKey();

    let child;
    try {
      child = this.spawn(hostExe, args, {
        cwd: this.electronSrcDir,
        stdio: ['pipe', 'pipe', 'pipe'],
        windowsHide: true,
        env: this.buildChildEnv(key),
      });
    } catch {
      this.lastError = 'daily/host-unavailable';
      this.emit({
        kind: 'error',
        errorCode: 'daily/host-unavailable',
        message: '无法启动每日助手代理。',
      });
      return { ok: false, error: 'daily/host-unavailable' };
    }
    if (!child || typeof child.on !== 'function') {
      this.lastError = 'daily/host-unavailable';
      this.emit({
        kind: 'error',
        errorCode: 'daily/host-unavailable',
        message: '无法启动每日助手代理。',
      });
      return { ok: false, error: 'daily/host-unavailable' };
    }

    this.child = child;
    this.state = 'idle';
    this.capabilities = null;
    this.lastError = null;
    this.lineBuffer = '';
    this.stderrBuffer = '';
    this.wireChild(child);
    this.emitState();
    return { ok: true };
  }

  wireChild(child) {
    child.on('error', () => {
      if (this.child !== child) {
        return;
      }
      this.lastError = 'daily/host-unavailable';
      this.emit({
        kind: 'error',
        errorCode: 'daily/host-unavailable',
        message: '无法启动每日助手代理。',
      });
      this.handleChildGone(child, null, null);
    });
    child.on('exit', (code, signal) => {
      this.handleChildGone(child, code, signal);
    });

    if (child.stdout && typeof child.stdout.on === 'function') {
      if (typeof child.stdout.setEncoding === 'function') {
        child.stdout.setEncoding('utf8');
      }
      child.stdout.on('data', (chunk) => {
        this.handleStdout(child, chunk);
      });
    }
    if (child.stderr && typeof child.stderr.on === 'function') {
      if (typeof child.stderr.setEncoding === 'function') {
        child.stderr.setEncoding('utf8');
      }
      child.stderr.on('data', (chunk) => {
        if (this.child !== child) {
          return;
        }
        const text =
          typeof chunk === 'string' ? chunk : Buffer.isBuffer(chunk) ? chunk.toString('utf8') : '';
        if (text.length === 0) {
          return;
        }
        this.stderrBuffer = sanitizeBoundedText(
          `${this.stderrBuffer} ${text}`,
          MAX_HOST_ERROR_CHARS,
        );
      });
    }
    if (child.stdin && typeof child.stdin.on === 'function') {
      child.stdin.on('error', () => {
        // Broken pipe after host exit; handled through the exit event.
      });
    }
  }

  handleStdout(child, chunk) {
    if (this.child !== child) {
      return;
    }
    const text =
      typeof chunk === 'string' ? chunk : Buffer.isBuffer(chunk) ? chunk.toString('utf8') : '';
    if (text.length === 0) {
      return;
    }
    this.lineBuffer += text;

    let newlineIndex = this.lineBuffer.indexOf('\n');
    while (newlineIndex !== -1) {
      let line = this.lineBuffer.slice(0, newlineIndex);
      this.lineBuffer = this.lineBuffer.slice(newlineIndex + 1);
      if (line.endsWith('\r')) {
        line = line.slice(0, -1);
      }
      if (line.length > MAX_HOST_LINE_CHARS) {
        this.emitProtocolError();
      } else if (line.length > 0) {
        this.handleLine(line);
      }
      newlineIndex = this.lineBuffer.indexOf('\n');
    }
    if (this.lineBuffer.length > MAX_HOST_LINE_CHARS) {
      this.lineBuffer = '';
      this.emitProtocolError();
    }
  }

  handleLine(line) {
    const parsed = parseHostLine(line);
    if (!parsed) {
      return;
    }
    if (parsed.kind === 'malformed') {
      this.emitProtocolError();
      return;
    }
    switch (parsed.kind) {
      case 'capabilities':
        this.capabilities = parsed.capabilities;
        this.lastError = null;
        if (parsed.capabilities.realtime === true && this.state === 'busy') {
          this.state = 'idle';
        }
        this.resolveCapabilityWaiters(parsed.capabilities);
        this.emit({ kind: 'capabilities', capabilities: parsed.capabilities });
        if (parsed.capabilities.realtime === true) {
          this.emitState();
        }
        break;
      case 'result':
        this.state = 'idle';
        this.emit({ kind: 'result', result: parsed.result });
        this.emitState();
        break;
      case 'event':
        this.emit({ kind: 'event', text: parsed.text });
        break;
      case 'realtime-event':
        this.emit({ kind: 'realtime-event', event: parsed.event });
        break;
      case 'audio':
        this.emit({ kind: 'audio', chunk: parsed.chunk });
        break;
      case 'audio-stop':
        this.emit({ kind: 'audio-stop', stop: parsed.stop });
        break;
      default:
        break;
    }
  }

  resolveCapabilityWaiters(capabilities) {
    if (this.capabilityWaiters.size === 0) {
      return;
    }
    const waiters = Array.from(this.capabilityWaiters);
    this.capabilityWaiters.clear();
    for (const waiter of waiters) {
      if (waiter.timer !== null) {
        clearTimeout(waiter.timer);
        waiter.timer = null;
      }
      waiter.resolve(capabilities);
    }
  }

  waitForCapabilities(timeoutMs = this.capabilitiesTimeoutMs) {
    if (this.capabilities) {
      return Promise.resolve(this.capabilities);
    }
    if (!this.isHostStarted()) {
      return Promise.resolve(null);
    }
    const effectiveTimeout =
      Number.isSafeInteger(timeoutMs) && timeoutMs > 0 && timeoutMs <= 600000
        ? timeoutMs
        : this.capabilitiesTimeoutMs;
    return new Promise((resolve) => {
      const waiter = { timer: null, resolve: () => {} };
      let settled = false;
      waiter.resolve = (capabilities) => {
        if (settled) {
          return;
        }
        settled = true;
        if (waiter.timer !== null) {
          clearTimeout(waiter.timer);
          waiter.timer = null;
        }
        this.capabilityWaiters.delete(waiter);
        resolve(capabilities);
      };
      this.capabilityWaiters.add(waiter);
      waiter.timer = setTimeout(() => {
        waiter.resolve(null);
      }, effectiveTimeout);
    });
  }

  handleChildGone(child, code, signal) {
    if (this.child !== child) {
      return;
    }
    const closedWithoutResult = this.state === 'busy';
    this.child = null;
    this.state = 'idle';
    this.capabilities = null;
    this.lineBuffer = '';
    const stderrText = this.stderrBuffer;
    this.stderrBuffer = '';
    this.resolveCapabilityWaiters(null);

    if (stderrText.length > 0) {
      this.lastError = stderrText;
    } else if (typeof code === 'number' && code !== 0) {
      this.lastError = 'daily/host-exited';
    } else if (!this.lastError) {
      this.lastError = null;
    }
    if (closedWithoutResult) {
      // Fixed interruption event with an allowlisted source; never a RESULT or
      // UI success state, and never task/input content.
      this.emit({ kind: 'task-closed-without-result', source: 'host-exit' });
    }
    this.emit({
      kind: 'host-exit',
      code: typeof code === 'number' ? code : null,
      signal: typeof signal === 'string' ? signal : null,
      message: this.lastError || '',
    });
    this.emitState();
  }

  writeCommand(command) {
    const child = this.child;
    if (!child || !child.stdin || typeof child.stdin.write !== 'function') {
      return false;
    }
    if (child.stdin.destroyed || child.stdin.writableEnded) {
      return false;
    }
    let line;
    try {
      line = `${JSON.stringify(command)}\n`;
    } catch {
      return false;
    }
    if (line.length > MAX_HOST_LINE_CHARS) {
      return false;
    }
    try {
      child.stdin.write(line, 'utf8');
      return true;
    } catch {
      return false;
    }
  }

  async submit(rawTask) {
    const validated = validateDailyTaskText(rawTask);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    if (this.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const started = await this.ensureStarted();
    if (!started.ok) {
      return started;
    }
    if (!this.isHostStarted()) {
      return { ok: false, error: 'daily/host-unavailable' };
    }
    if (this.state === 'busy') {
      return { ok: false, error: 'daily/busy' };
    }
    const realtime = Boolean(this.capabilities && this.capabilities.realtime === true);
    const command = realtime
      ? { type: 'text', text: validated.text }
      : { type: 'task', task: validated.text };
    if (!this.writeCommand(command)) {
      this.lastError = 'daily/host-write-failed';
      this.emit({
        kind: 'error',
        errorCode: 'daily/host-write-failed',
        message: '无法向每日助手代理发送任务。',
      });
      return { ok: false, error: 'daily/host-write-failed' };
    }
    if (realtime) {
      // Realtime hosts may not emit RESULT; stay interactive so the user can
      // keep typing or talking while provider events stream in.
      if (this.state !== 'idle') {
        this.state = 'idle';
      }
      return { ok: true };
    }
    this.state = 'busy';
    this.emitState();
    return { ok: true };
  }

  sendVoicePcm(rawPcmBase64) {
    if (!this.isHostStarted()) {
      return { ok: false, error: 'daily/host-not-started' };
    }
    const validated = validateDailyVoicePcmBase64(rawPcmBase64);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    if (!this.writeCommand({ type: 'audio', pcmBase64: validated.pcmBase64 })) {
      this.lastError = 'daily/host-write-failed';
      this.emit({
        kind: 'error',
        errorCode: 'daily/host-write-failed',
        message: '无法向每日助手代理发送音频。',
      });
      return { ok: false, error: 'daily/host-write-failed' };
    }
    return { ok: true };
  }

  reportPlayback(rawPayload) {
    if (!this.isHostStarted()) {
      return { ok: false, error: 'daily/host-not-started' };
    }
    const validated = validateDailyPlaybackPayload(rawPayload);
    if (!validated.ok) {
      return { ok: false, error: validated.error };
    }
    if (
      !this.writeCommand({
        type: 'playback',
        ...validated.payload,
      })
    ) {
      return { ok: false, error: 'daily/host-write-failed' };
    }
    return { ok: true };
  }

  cancel() {
    if (!this.isHostStarted()) {
      return { ok: false, error: 'daily/host-not-started' };
    }
    if (!this.writeCommand({ type: 'cancel' })) {
      return { ok: false, error: 'daily/host-write-failed' };
    }
    return { ok: true };
  }

  // Graceful shutdown that resolves once the child process exits (or after a
  // bounded timeout). Callers that immediately spawn a replacement host can
  // await this to avoid racing the runtime session cleanup.
  shutdownAndWait(timeoutMs = this.killTimeoutMs + 1000, source = 'teardown') {
    const child = this.child;
    if (!child) {
      return Promise.resolve(true);
    }
    if (typeof child.exitCode === 'number' && child.exitCode !== null) {
      this.shutdown(source);
      return Promise.resolve(true);
    }
    const bounded =
      Number.isSafeInteger(timeoutMs) && timeoutMs > 0 && timeoutMs <= 15000
        ? timeoutMs
        : this.killTimeoutMs + 1000;
    const exited = new Promise((resolve) => {
      let settled = false;
      let timer = null;
      const finish = (ok) => {
        if (settled) {
          return;
        }
        settled = true;
        if (timer !== null) {
          clearTimeout(timer);
          timer = null;
        }
        resolve(ok);
      };
      if (typeof child.once === 'function') {
        child.once('exit', () => finish(true));
        child.once('close', () => finish(true));
      }
      timer = setTimeout(() => finish(false), bounded);
      if (timer && typeof timer.unref === 'function') {
        timer.unref();
      }
    });
    this.shutdown(source);
    return exited;
  }

  shutdown(source = 'teardown') {
    const child = this.child;
    if (!child) {
      this.resolveCapabilityWaiters(null);
      return;
    }
    const closureSource = normalizeTaskClosedSource(source);
    const closedWithoutResult = this.state === 'busy';
    this.child = null;
    this.state = 'idle';
    this.capabilities = null;
    this.lineBuffer = '';
    this.stderrBuffer = '';
    this.resolveCapabilityWaiters(null);
    if (closedWithoutResult) {
      // Fixed interruption event for an active task torn down without RESULT.
      this.emit({ kind: 'task-closed-without-result', source: closureSource });
    }

    let timer = null;
    const clearKillTimer = () => {
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
    };
    if (typeof child.once === 'function') {
      child.once('exit', clearKillTimer);
      child.once('close', clearKillTimer);
    }
    try {
      child.stdin.write('{"type":"quit"}\n', 'utf8');
      child.stdin.end();
    } catch {
      // Fall through to timed kill.
    }
    timer = setTimeout(() => {
      timer = null;
      try {
        if (child.exitCode === null && !child.killed) {
          child.kill();
        }
      } catch {
        // Ignore kill failures during shutdown.
      }
    }, this.killTimeoutMs);
  }
}

export function createDailyHostController(options = {}) {
  return new DailyHostController(options);
}
