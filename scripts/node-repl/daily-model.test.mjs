import test from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  MAX_DAILY_TASK_RUNES,
  MAX_FINAL_ANSWER_CHARS,
  MAX_HOST_ERROR_CHARS,
  MAX_HOST_LINE_CHARS,
  buildHostArgs,
  countRunes,
  isDailyModeEnabled,
  parseHostLine,
  sanitizeBoundedText,
  truncateText,
  validateCapabilities,
  validateDailyTaskText,
} from '../../clients/electron/src/daily/daily-model.mjs';
import {
  DailyHostController,
  resolveDailyCredentialKey,
  resolveDailyHostExePath,
} from '../../clients/electron/src/daily/host-controller.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const electronSrc = path.resolve(here, '../../clients/electron/src');

function readSource(...parts) {
  return fs.readFileSync(path.join(electronSrc, ...parts), 'utf8');
}

function createFakeChild() {
  const child = new EventEmitter();
  const writes = [];
  child.stdout = new EventEmitter();
  child.stdout.setEncoding = () => {};
  child.stderr = new EventEmitter();
  child.stderr.setEncoding = () => {};
  child.stdin = new EventEmitter();
  child.stdin.destroyed = false;
  child.stdin.writableEnded = false;
  child.stdin.write = (data) => {
    writes.push(String(data));
    return true;
  };
  child.stdin.end = () => {
    child.stdin.writableEnded = true;
    child.stdin.emit('end');
  };
  child.writes = writes;
  child.killed = false;
  child.exitCode = null;
  child.kill = () => {
    child.killed = true;
    child.exitCode = 1;
    child.emit('exit', null, 'SIGTERM');
  };
  return child;
}

function createController(overrides = {}) {
  const spawnCalls = [];
  const children = [];
  const events = [];
  const env = {
    OCU_DAILY_ENABLED: '1',
    OCU_MODEL_API_KEY: 'env-secret-key',
    ...(overrides.env || {}),
  };
  const controller = new DailyHostController({
    env,
    electronSrcDir: 'C:/repo/clients/electron/src',
    homeDir: 'C:/fake-home',
    readFile: async () => {
      throw new Error('ENOENT');
    },
    spawn: (exe, args, options) => {
      const child = createFakeChild();
      children.push(child);
      spawnCalls.push({ exe, args, options });
      return child;
    },
    onEvent: (payload) => events.push(payload),
    killTimeoutMs: 25,
    ...overrides,
  });
  return { controller, spawnCalls, children, events };
}

function emitLine(child, line) {
  child.stdout.emit('data', `${line}\n`);
}

test('daily mode activation requires OCU_DAILY_ENABLED=1 or a non-empty OCU_DAILY_HOST_EXE', () => {
  assert.equal(isDailyModeEnabled({}), false);
  assert.equal(isDailyModeEnabled({ OCU_DAILY_ENABLED: '0' }), false);
  assert.equal(isDailyModeEnabled({ OCU_DAILY_HOST_EXE: '   ' }), false);
  assert.equal(isDailyModeEnabled({ OCU_DAILY_ENABLED: '1' }), true);
  assert.equal(isDailyModeEnabled({ OCU_DAILY_HOST_EXE: 'C:/host.exe' }), true);
});

test('buildHostArgs maps env flags in fixed order and skips blanks', () => {
  assert.deepEqual(buildHostArgs({}), ['--interactive']);
  assert.deepEqual(
    buildHostArgs({
      OCU_DAILY_MODEL: ' model-a ',
      OCU_DAILY_PROVIDER: 'provider-a',
      OCU_DAILY_API_ENDPOINT: 'http://127.0.0.1:1234',
      OCU_DAILY_WINDOW_ID: '42',
      OCU_DAILY_MAX_ELEMENTS: '150',
      OCU_DAILY_INSTRUCTIONS: 'be brief',
      OCU_DAILY_MAX_STEPS: '8',
      OCU_DAILY_FRAME_PUSH: 'latest',
      OCU_DAILY_REALTIME_PROVIDER: 'gemini',
      OCU_DAILY_REALTIME_MODEL: 'live-a',
      OCU_DAILY_REALTIME_ENDPOINT: 'wss://example.invalid',
      OCU_DAILY_REALTIME_CREDENTIAL_ENV: 'GEMINI_KEY',
      OCU_DAILY_REALTIME_AUDIO: '1',
      OCU_DAILY_EMPTY: '',
    }),
    [
      '--interactive',
      '--model',
      'model-a',
      '--provider',
      'provider-a',
      '--api-endpoint',
      'http://127.0.0.1:1234',
      '--window-id',
      '42',
      '--max-elements',
      '150',
      '--instructions',
      'be brief',
      '--max-steps',
      '8',
      '--frame-push',
      'latest',
      '--realtime-provider',
      'gemini',
      '--realtime-model',
      'live-a',
      '--realtime-endpoint',
      'wss://example.invalid',
      '--realtime-credential-env',
      'GEMINI_KEY',
      '--realtime-audio',
    ],
  );
  assert.deepEqual(buildHostArgs({ OCU_DAILY_MODEL: '   ', OCU_DAILY_PROVIDER: 'p' }), [
    '--interactive',
    '--provider',
    'p',
  ]);
});

test('validateDailyTaskText trims, enforces non-empty and 8000 rune bound', () => {
  assert.deepEqual(validateDailyTaskText('  hello  '), { ok: true, text: 'hello' });
  assert.deepEqual(validateDailyTaskText('line1\nline2'), { ok: true, text: 'line1\nline2' });
  assert.deepEqual(validateDailyTaskText(''), { ok: false, error: 'daily/empty-task' });
  assert.deepEqual(validateDailyTaskText('   \n '), { ok: false, error: 'daily/empty-task' });
  assert.deepEqual(validateDailyTaskText(null), { ok: false, error: 'daily/invalid-task' });
  assert.deepEqual(validateDailyTaskText(42), { ok: false, error: 'daily/invalid-task' });
  assert.deepEqual(validateDailyTaskText('a\u0000b'), { ok: false, error: 'daily/invalid-task' });
  const maxEmoji = '😀'.repeat(MAX_DAILY_TASK_RUNES);
  assert.equal(countRunes(maxEmoji), MAX_DAILY_TASK_RUNES);
  assert.equal(validateDailyTaskText(maxEmoji).ok, true);
  const tooMany = 'a'.repeat(MAX_DAILY_TASK_RUNES + 1);
  assert.deepEqual(validateDailyTaskText(tooMany), { ok: false, error: 'daily/task-too-long' });
  assert.deepEqual(validateDailyTaskText('😀'.repeat(MAX_DAILY_TASK_RUNES + 1)), {
    ok: false,
    error: 'daily/task-too-long',
  });
});

test('validateCapabilities normalizes bounded fields and rejects malformed caps', () => {
  assert.deepEqual(
    validateCapabilities({
      textInput: true,
      audioInput: false,
      audioOutput: false,
      transport: 'stdio',
      provider: 'opencode-go',
      model: 'model-a',
      realtime: false,
      status: 'ready',
    }),
    {
      textInput: true,
      audioInput: false,
      audioOutput: false,
      transport: 'stdio',
      provider: 'opencode-go',
      model: 'model-a',
      realtime: false,
      status: 'ready',
    },
  );
  assert.deepEqual(validateCapabilities({}), {
    textInput: false,
    audioInput: false,
    audioOutput: false,
    transport: '',
    provider: '',
    model: '',
    realtime: null,
  });
  assert.equal(validateCapabilities({ audioInput: 'yes' }), null);
  assert.equal(validateCapabilities({ provider: 1 }), null);
  assert.equal(validateCapabilities({ model: 'm'.repeat(300) }), null);
  assert.equal(validateCapabilities({ reason: 'bad\nreason' }), null);
  assert.equal(validateCapabilities({ realtime: { nested: true } }), null);
  assert.equal(validateCapabilities(null), null);
  assert.equal(validateCapabilities([]), null);
  assert.equal(validateCapabilities({ transport: 'std\nio' }), null);
});

test('parseHostLine handles CAPABILITIES, RESULT, EVENT and ignores unknown lines', () => {
  const caps = parseHostLine(
    'CAPABILITIES {"textInput":true,"audioInput":false,"audioOutput":false,"transport":"stdio","provider":"p","model":"m","realtime":false}\r',
  );
  assert.equal(caps.kind, 'capabilities');
  assert.equal(caps.capabilities.textInput, true);
  assert.equal(caps.capabilities.model, 'm');

  const result = parseHostLine(
    'RESULT {"ok":true,"finalAnswer":"done\\nnow","errorCode":"","errorMessage":"","state":"idle","turnStatus":"completed","usage":{"inputTokens":3},"metrics":{"steps":1}}',
  );
  assert.equal(result.kind, 'result');
  assert.equal(result.result.ok, true);
  assert.equal(result.result.finalAnswer, 'done\nnow');
  assert.deepEqual(result.result.usage, { inputTokens: 3 });

  const failed = parseHostLine(
    'RESULT {"ok":false,"errorCode":"provider_error","errorMessage":"bad\\u0000thing"}',
  );
  assert.equal(failed.kind, 'result');
  assert.equal(failed.result.ok, false);
  assert.equal(failed.result.errorCode, 'provider_error');
  assert.equal(failed.result.errorMessage, 'bad thing');

  const longAnswer = parseHostLine(
    `RESULT ${JSON.stringify({ ok: true, finalAnswer: 'x'.repeat(MAX_FINAL_ANSWER_CHARS + 50) })}`,
  );
  assert.equal(longAnswer.result.finalAnswer.length, MAX_FINAL_ANSWER_CHARS);

  const event = parseHostLine('EVENT  step\t1   working  ');
  assert.deepEqual(event, { kind: 'event', text: 'step 1 working' });

  assert.equal(parseHostLine(''), null);
  assert.equal(parseHostLine('   \r\n'), null);
  assert.equal(parseHostLine('SOME UNKNOWN LINE'), null);
  assert.equal(parseHostLine('STATUS {"ok":true}'), null);
  assert.equal(parseHostLine('EVENT    '), null);
  assert.deepEqual(parseHostLine('CAPABILITIES {bad'), {
    kind: 'malformed',
    prefix: 'CAPABILITIES',
  });
  assert.deepEqual(parseHostLine('RESULT {"ok":"yes"}'), {
    kind: 'malformed',
    prefix: 'RESULT',
  });
  assert.deepEqual(parseHostLine('RESULT {bad'), { kind: 'malformed', prefix: 'RESULT' });
  assert.deepEqual(parseHostLine(`EVENT ${'x'.repeat(MAX_HOST_LINE_CHARS + 1)}`), {
    kind: 'malformed',
    prefix: '',
  });
});

test('sanitizeBoundedText and truncateText bound and strip controls', () => {
  const long = sanitizeBoundedText(`a\n\tb   ${'c'.repeat(600)}`, 50);
  assert.equal(long.length, 50);
  assert.equal(long.endsWith('...'), true);
  assert.equal(/[\n\t]/.test(long), false);
  const multi = truncateText(`a\r\nb\u0000c${'z'.repeat(100)}`, 20);
  assert.equal(multi.startsWith('a\nb c'), true);
  assert.equal(multi.endsWith('...'), true);
  assert.equal(truncateText(123, 10), '');
  assert.equal(sanitizeBoundedText('ok', 0), '');
});

test('host exe path defaults to repo dist and env override wins', () => {
  assert.equal(
    resolveDailyHostExePath({}, 'C:/repo/clients/electron/src'),
    path.resolve('C:/repo/clients/electron/src', '..', '..', '..', 'dist', 'windows', 'amd64', 'skydive-agent-host.exe'),
  );
  assert.equal(
    resolveDailyHostExePath({ OCU_DAILY_HOST_EXE: ' D:/custom/host.exe ' }, 'C:/repo'),
    'D:/custom/host.exe',
  );
});

test('credential resolution prefers OCU_MODEL_API_KEY then auth.json opencode-go key', async () => {
  assert.equal(
    await resolveDailyCredentialKey({
      env: { OCU_MODEL_API_KEY: ' env-key ' },
      homeDir: 'C:/home',
      readFile: async () => {
        throw new Error('should not read');
      },
    }),
    'env-key',
  );
  assert.equal(
    await resolveDailyCredentialKey({
      env: {},
      homeDir: 'C:/home',
      readFile: async (filePath) => {
        assert.equal(filePath, path.join('C:/home', '.local', 'share', 'opencode', 'auth.json'));
        return JSON.stringify({ 'opencode-go': { key: 'file-key' } });
      },
    }),
    'file-key',
  );
  assert.equal(
    await resolveDailyCredentialKey({
      env: { OCU_MODEL_API_KEY: '   ' },
      homeDir: 'C:/home',
      readFile: async () => JSON.stringify({ other: { key: 'nope' } }),
    }),
    null,
  );
  assert.equal(
    await resolveDailyCredentialKey({
      env: {},
      homeDir: 'C:/home',
      readFile: async () => 'not-json',
    }),
    null,
  );
  assert.equal(
    await resolveDailyCredentialKey({
      env: {},
      homeDir: 'C:/home',
      readFile: async () => {
        throw new Error('ENOENT');
      },
    }),
    null,
  );
});

test('controller spawns lazily on first submit, passes key only via child env, and rejects busy', async () => {
  const { controller, spawnCalls, children, events } = createController();
  assert.equal(spawnCalls.length, 0);
  assert.deepEqual(controller.getState(), {
    enabled: true,
    hostStarted: false,
    state: 'idle',
    capabilities: null,
    lastError: null,
  });

  const submitted = await controller.submit('  do the thing  ');
  assert.deepEqual(submitted, { ok: true });
  assert.equal(spawnCalls.length, 1);
  assert.equal(spawnCalls[0].exe, resolveDailyHostExePath({}, 'C:/repo/clients/electron/src'));
  assert.deepEqual(spawnCalls[0].args, ['--interactive']);
  assert.equal(spawnCalls[0].options.env.OCU_MODEL_API_KEY, 'env-secret-key');
  assert.equal(
    JSON.stringify(spawnCalls[0].args).includes('env-secret-key'),
    false,
    'credential must never be passed via argv',
  );
  const stdinWrites = children[0].writes;
  assert.deepEqual(JSON.parse(stdinWrites[0]), { type: 'task', task: 'do the thing' });
  assert.equal(controller.getState().state, 'busy');
  assert.ok(events.some((event) => event.kind === 'state' && event.state === 'busy'));

  const busy = await controller.submit('second task');
  assert.deepEqual(busy, { ok: false, error: 'daily/busy' });
  assert.equal(spawnCalls.length, 1);
  assert.equal(children[0].writes.length, 1);

  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller uses auth.json fallback when env key is missing', async () => {
  const { controller, spawnCalls } = createController({
    env: { OCU_DAILY_ENABLED: '1', OCU_MODEL_API_KEY: '' },
    readFile: async () => JSON.stringify({ 'opencode-go': { key: 'auth-file-key' } }),
  });
  const result = await controller.submit('task');
  assert.deepEqual(result, { ok: true });
  assert.equal(spawnCalls.length, 1);
  assert.equal(spawnCalls[0].options.env.OCU_MODEL_API_KEY, 'auth-file-key');
  assert.equal(JSON.stringify(spawnCalls[0].args).includes('auth-file-key'), false);
  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller buffers stdout lines, updates capabilities/events/results and ignores unknown lines', async () => {
  const { controller, children, events } = createController();
  assert.deepEqual(await controller.submit('hello'), { ok: true });
  const child = children[0];

  const capsJson = JSON.stringify({
    textInput: true,
    audioInput: false,
    audioOutput: false,
    transport: 'stdio',
    provider: 'opencode-go',
    model: 'model-a',
    realtime: false,
  });
  const waiterPromise = controller.waitForCapabilities(1000);
  child.stdout.emit('data', 'CAPABIL');
  child.stdout.emit('data', `ITIES ${capsJson}\nUNKNOWN noise\n`);
  const caps = await waiterPromise;
  assert.equal(caps.model, 'model-a');
  assert.equal(controller.getState().capabilities.model, 'model-a');
  assert.ok(events.some((event) => event.kind === 'capabilities'));

  emitLine(child, 'EVENT working step');
  emitLine(child, 'RESULT {"ok":true,"finalAnswer":"all done","errorCode":"","errorMessage":"","state":"idle","turnStatus":"completed"}');
  assert.equal(controller.getState().state, 'idle');
  assert.ok(events.some((event) => event.kind === 'event' && event.text === 'working step'));
  const resultEvent = events.find((event) => event.kind === 'result');
  assert.equal(resultEvent.result.ok, true);
  assert.equal(resultEvent.result.finalAnswer, 'all done');
  assert.ok(events.some((event) => event.kind === 'state' && event.state === 'idle'));

  emitLine(child, 'CAPABILITIES {bad json');
  assert.equal(controller.getState().lastError, 'daily/host-protocol-error');
  assert.ok(events.some((event) => event.kind === 'error' && event.errorCode === 'daily/host-protocol-error'));

  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller cancel writes cancel command and rejects before host start', async () => {
  const { controller, children } = createController();
  assert.deepEqual(controller.cancel(), { ok: false, error: 'daily/host-not-started' });
  assert.deepEqual(await controller.submit('hello'), { ok: true });
  assert.deepEqual(controller.cancel(), { ok: true });
  assert.deepEqual(JSON.parse(children[0].writes[1]), { type: 'cancel' });
  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller rejects invalid task before spawning', async () => {
  const { controller, spawnCalls } = createController();
  assert.deepEqual(await controller.submit('   '), { ok: false, error: 'daily/empty-task' });
  assert.deepEqual(await controller.submit(null), { ok: false, error: 'daily/invalid-task' });
  assert.equal(spawnCalls.length, 0);
});

test('controller sanitizes stderr and emits bounded host-exit, clearing busy/caps/waiters', async () => {
  const { controller, children, events } = createController();
  await controller.submit('hello');
  const child = children[0];
  emitLine(child, 'CAPABILITIES {"textInput":true,"audioInput":false,"audioOutput":false}');
  assert.equal(controller.getState().capabilities.textInput, true);
  const waiterPromise = controller.waitForCapabilities(1000);
  const loggedCaps = await waiterPromise;
  assert.equal(loggedCaps.textInput, true);

  child.stderr.emit('data', `secret prompt ${'x'.repeat(1000)}\nline2`);
  child.exitCode = 1;
  child.emit('exit', 1, null);
  assert.equal(controller.getState().state, 'idle');
  assert.equal(controller.getState().hostStarted, false);
  assert.equal(controller.getState().capabilities, null);
  const exitEvent = events.find((event) => event.kind === 'host-exit');
  assert.equal(exitEvent.code, 1);
  assert.equal(exitEvent.message.length <= MAX_HOST_ERROR_CHARS, true);
  assert.equal(/[\n\t]/.test(exitEvent.message), false);
  assert.equal(controller.getState().lastError.length <= MAX_HOST_ERROR_CHARS, true);
});

test('controller resolves a pending capability waiter with null when host exits early', async () => {
  const { controller, children, events } = createController();
  await controller.submit('hello');
  const child = children[0];
  const waiterPromise = controller.waitForCapabilities(1000);
  child.exitCode = 1;
  child.emit('exit', 1, null);
  assert.equal(await waiterPromise, null);
  assert.equal(controller.getState().hostStarted, false);
  assert.ok(events.some((event) => event.kind === 'host-exit'));
});

test('controller shutdown sends quit, ends stdin, and kills owned child after timeout', async () => {
  const { controller, children } = createController();
  await controller.submit('hello');
  const child = children[0];
  controller.shutdown();
  assert.equal(child.writes.at(-1), '{"type":"quit"}\n');
  assert.equal(child.stdin.writableEnded, true);
  assert.equal(controller.getState().hostStarted, false);
  await new Promise((resolve) => setTimeout(resolve, 45));
  assert.equal(child.killed, true);
});

test('main wires daily IPC lazily, validates submit, and cleans up host on close/quit', () => {
  const main = readSource('main.js');
  for (const channel of [
    'skydive:daily:get-state',
    'skydive:daily:submit',
    'skydive:daily:cancel',
    'skydive:daily:event',
  ]) {
    assert.ok(main.includes(channel), `main must define ${channel}`);
  }
  assert.match(main, /isDailyModeEnabled\(process\.env\)/);
  assert.match(main, /createDailyHostController\(/);
  assert.match(main, /registerDailyHandlers\(\);/);
  assert.match(main, /event\.senderFrame !== mainWindow\.webContents\.mainFrame/);
  assert.match(main, /validateDailyTaskText\(taskText\)/);
  assert.match(main, /daily\/disabled/);
  assert.match(main, /daily\/host-not-started/);
  assert.match(main, /shutdownDailyHost\(\);/);
  assert.doesNotMatch(main, /getUserMedia|mediaDevices|voice-start|skydive:daily:voice/);
  assert.doesNotMatch(main, /setPermissionRequestHandler\([^)]*daily/i);
});

test('preload exposes fixed daily API methods with preload-side validation', () => {
  const preload = readSource('preload.cjs');
  for (const snippet of [
    'getDailyState()',
    'submitDailyTask(text)',
    'cancelDailyTask()',
    'onDailyEvent(callback)',
    "'skydive:daily:get-state'",
    "'skydive:daily:submit'",
    "'skydive:daily:cancel'",
    "'skydive:daily:event'",
    'DAILY_MAX_TASK_RUNES = 8000',
    'validateDailyTaskInput(text)',
    "return Promise.resolve({ ok: false, error: validated.error });",
  ]) {
    assert.ok(preload.includes(snippet), `preload must include ${snippet}`);
  }
  assert.doesNotMatch(preload, /exposeInMainWorld\(\s*['"][^'"]+['"]\s*,\s*ipcRenderer/);
  assert.doesNotMatch(preload, /voice|playback|audio/i);
});

test('renderer daily panel hidden by default, uses required IDs, and only calls fixed host API', () => {
  const html = readSource('renderer/index.html');
  const js = readSource('renderer/renderer.js');
  const css = readSource('renderer/styles.css');
  for (const id of [
    'daily-panel',
    'daily-task-input',
    'daily-submit',
    'daily-stop',
    'daily-status',
    'daily-result',
    'daily-transcript',
  ]) {
    assert.match(html, new RegExp(`id="${id}"`));
  }
  assert.match(html, /<section id="daily-panel"[\s\S]*?hidden>/);
  assert.match(html, /connect-src 'none'/);
  assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)/i);
  assert.match(js, /querySelector\('#daily-panel'\)/);
  assert.match(js, /querySelector\('#daily-task-input'\)/);
  assert.match(js, /querySelector\('#daily-submit'\)/);
  assert.match(js, /querySelector\('#daily-stop'\)/);
  assert.match(js, /querySelector\('#daily-status'\)/);
  assert.match(js, /querySelector\('#daily-result'\)/);
  assert.match(js, /getDailyState\(\)/);
  assert.match(js, /submitDailyTask\(validated\.text\)/);
  assert.match(js, /cancelDailyTask\(\)/);
  assert.match(js, /onDailyEvent\(handleDailyEvent\)/);
  assert.match(js, /validateDailyTaskText\(/);
  assert.match(js, /elements\.dailyPanel\.hidden = false/);
  assert.match(js, /event\.key === 'Enter' && !event\.shiftKey/);
  assert.doesNotMatch(js, /innerHTML|insertAdjacentHTML|document\.write/);
  assert.doesNotMatch(js, /getUserMedia|AudioContext|ScriptProcessorNode|sendDailyVoicePcm|reportDailyPlayback/);
  assert.match(css, /\.daily-panel/);
});
