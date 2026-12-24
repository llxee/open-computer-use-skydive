import test from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  DAILY_MODEL_OPTIONS,
  DAILY_REASONING_EFFORT_DISABLED,
  DEFAULT_DAILY_MODEL,
  DEFAULT_DAILY_NATIVE_INPUT,
  DEFAULT_DAILY_REASONING,
  DEFAULT_DAILY_REASONING_LOG,
  DEFAULT_DAILY_SAFETY_GUARDS,
  MAX_DAILY_APP_NAME_CHARS,
  MAX_DAILY_APP_SHORTCUTS,
  MAX_DAILY_APP_SHORTCUT_NOTE_CHARS,
  MAX_DAILY_AUDIO_CHUNK_BYTES,
  MAX_DAILY_AUDIO_DURATION_MS,
  MAX_DAILY_AUDIO_INPUT_BYTES,
  MAX_DAILY_ID_CHARS,
  MAX_DAILY_INSTRUCTIONS_CHARS,
  MAX_DAILY_PLAYED_AUDIO_MS,
  MAX_DAILY_SHORTCUT_CHORD_CHARS,
  MAX_DAILY_TASK_RUNES,
  MAX_FINAL_ANSWER_CHARS,
  MAX_HOST_ERROR_CHARS,
  MAX_HOST_LINE_CHARS,
  MAX_REALTIME_EVENT_TEXT_CHARS,
  buildHostArgs,
  bytesToBase64,
  composeDailyInstructions,
  countRunes,
  decodeBase64Bytes,
  decodePcm16Base64ToFloat32,
  float32ToPcm16Base64,
  isDailyModeEnabled,
  normalizeDailyAppShortcuts,
  normalizeDailyNativeInput,
  normalizeDailyReasoning,
  normalizeDailyReasoningLog,
  normalizeDailySafetyGuards,
  parseHostLine,
  renderDailyAppShortcutsInstructions,
  resolveDailyInputMode,
  resolveDailyNativeInputMode,
  routeDailyInputMode,
  sanitizeBoundedText,
  truncateText,
  validateAudioChunkPayload,
  validateAudioStopPayload,
  validateCapabilities,
  validateDailyAppShortcuts,
  validateDailyModelId,
  validateDailyNativeInput,
  validateDailyPlaybackPayload,
  validateDailyReasoning,
  validateDailyReasoningLog,
  validateDailySafetyGuards,
  validateDailyShortcutChord,
  validateDailyTaskText,
  validateDailyVoicePcmBase64,
  validateRealtimeEventPayload,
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

test('validateDailyModelId accepts model ids and rejects malformed input', () => {
  assert.deepEqual(validateDailyModelId(' deepseek-v4.1-flash '), {
    ok: true,
    model: 'deepseek-v4.1-flash',
  });
  assert.deepEqual(validateDailyModelId('provider/model:tag_1'), {
    ok: true,
    model: 'provider/model:tag_1',
  });
  for (const bad of [
    null,
    42,
    '',
    '   ',
    'has space',
    '-leading',
    'a'.repeat(MAX_DAILY_ID_CHARS + 1),
    'x\u0000y',
    'bad!model',
  ]) {
    assert.deepEqual(validateDailyModelId(bad), { ok: false, error: 'daily/invalid-model' });
  }
  assert.ok(DAILY_MODEL_OPTIONS.some((item) => item.id === DEFAULT_DAILY_MODEL));
  assert.equal(new Set(DAILY_MODEL_OPTIONS.map((item) => item.id)).size, DAILY_MODEL_OPTIONS.length);
});

test('validateDailyReasoning accepts booleans and normalizeDailyReasoning falls back to enabled', () => {
  assert.deepEqual(validateDailyReasoning(true), { ok: true, reasoning: true });
  assert.deepEqual(validateDailyReasoning(false), { ok: true, reasoning: false });
  for (const bad of [null, undefined, 0, 1, 'true', 'false', {}, []]) {
    assert.deepEqual(validateDailyReasoning(bad), {
      ok: false,
      error: 'daily/invalid-reasoning',
    });
  }
  assert.equal(DEFAULT_DAILY_REASONING, true);
  assert.equal(normalizeDailyReasoning(true), true);
  assert.equal(normalizeDailyReasoning(false), false);
  assert.equal(normalizeDailyReasoning(undefined), true);
  assert.equal(normalizeDailyReasoning(null), true);
  assert.equal(normalizeDailyReasoning('false'), true);
  assert.equal(normalizeDailyReasoning(0), true);
});

test('validateDailyNativeInput accepts booleans and normalizeDailyNativeInput falls back to native', () => {
  assert.deepEqual(validateDailyNativeInput(true), { ok: true, nativeInput: true });
  assert.deepEqual(validateDailyNativeInput(false), { ok: true, nativeInput: false });
  for (const bad of [null, undefined, 0, 1, 'true', 'false', {}, []]) {
    assert.deepEqual(validateDailyNativeInput(bad), {
      ok: false,
      error: 'daily/invalid-native-input',
    });
  }
  assert.equal(DEFAULT_DAILY_NATIVE_INPUT, true);
  assert.equal(normalizeDailyNativeInput(true), true);
  assert.equal(normalizeDailyNativeInput(false), false);
  assert.equal(normalizeDailyNativeInput(undefined), true);
  assert.equal(normalizeDailyNativeInput(null), true);
  assert.equal(normalizeDailyNativeInput('false'), true);
  assert.equal(normalizeDailyNativeInput(0), true);
});

test('validateDailyShortcutChord accepts safe runtime chords, normalizes order, and rejects unsafe keys', () => {
  assert.deepEqual(validateDailyShortcutChord('ctrl+alt+e'), {
    ok: true,
    chord: 'ctrl+alt+e',
  });
  assert.deepEqual(validateDailyShortcutChord(' Alt + CTRL + E '), {
    ok: true,
    chord: 'ctrl+alt+e',
  });
  assert.deepEqual(validateDailyShortcutChord('win+r'), { ok: true, chord: 'win+r' });
  assert.deepEqual(validateDailyShortcutChord('CTRL+F12'), {
    ok: true,
    chord: 'ctrl+f12',
  });
  assert.deepEqual(validateDailyShortcutChord('alt+kp_5'), {
    ok: true,
    chord: 'alt+kp_5',
  });
  assert.deepEqual(validateDailyShortcutChord('ctrl+space'), {
    ok: true,
    chord: 'ctrl+space',
  });
  assert.deepEqual(validateDailyShortcutChord('ctrl+alt+shift+backspace'), {
    ok: true,
    chord: 'ctrl+alt+shift+backspace',
  });
  for (const bad of [
    null,
    undefined,
    42,
    '',
    '   ',
    'ctrl',
    'win',
    'win+e',
    'win+d',
    'win+tab',
    'win+space',
    'SHIFT+WIN+TAB',
    'ctrl+win+r',
    'ctrl+alt+win+r',
    'ctrl+alt+shift+win+backspace',
    'enter',
    'e',
    'ctrl+',
    '+e',
    'ctrl++e',
    'ctrl+ctrl+e',
    'ctrl+alt',
    'ctrl+alt+',
    'alt+enter+ctrl',
    'ctrl+alt+delete',
    'ctrl+alt+DEL',
    'command+r',
    'cmd+r',
    'control+alt+e',
    'super+r',
    'ctrl+alt+unknown',
    'ctrl+alt+f13',
    'ctrl+alt+kk',
    'ctrl+\u0007e',
    `ctrl+${'a'.repeat(MAX_DAILY_SHORTCUT_CHORD_CHARS)}`,
  ]) {
    assert.deepEqual(validateDailyShortcutChord(bad), {
      ok: false,
      error: 'daily/invalid-app-shortcuts',
    });
  }
});

test('validateDailyAppShortcuts bounds structured launch rules and normalizes fields', () => {
  assert.deepEqual(
    validateDailyAppShortcuts([
      { app: '  Everything  ', chord: 'CTRL+ALT+E', note: '  搜索工具  ' },
      { app: 'Calculator', chord: 'win+r' },
      { app: 'Up', chord: 'ctrl+Up', note: null },
    ]),
    {
      ok: true,
      appShortcuts: [
        { app: 'Everything', chord: 'ctrl+alt+e', note: '搜索工具' },
        { app: 'Calculator', chord: 'win+r', note: '' },
        { app: 'Up', chord: 'ctrl+up', note: '' },
      ],
    },
  );
  const maxApp = 'a'.repeat(MAX_DAILY_APP_NAME_CHARS);
  const maxNote = 'n'.repeat(MAX_DAILY_APP_SHORTCUT_NOTE_CHARS);
  assert.deepEqual(validateDailyAppShortcuts([{ app: maxApp, chord: 'ctrl+a', note: maxNote }]), {
    ok: true,
    appShortcuts: [{ app: maxApp, chord: 'ctrl+a', note: maxNote }],
  });
  const maxRules = Array.from({ length: MAX_DAILY_APP_SHORTCUTS }, (_, index) => ({
    app: `App${index}`,
    chord: 'ctrl+alt+e',
    note: '',
  }));
  const validatedMaxRules = validateDailyAppShortcuts(maxRules);
  assert.equal(validatedMaxRules.ok, true);
  assert.equal(validatedMaxRules.appShortcuts.length, MAX_DAILY_APP_SHORTCUTS);
  for (const bad of [
    null,
    undefined,
    'Everything',
    {},
    Array.from({ length: MAX_DAILY_APP_SHORTCUTS + 1 }, (_, index) => ({
      app: `App${index}`,
      chord: 'ctrl+alt+e',
    })),
    [{ app: '', chord: 'ctrl+alt+e' }],
    [{ app: '   ', chord: 'ctrl+alt+e' }],
    [{ app: `${maxApp}a`, chord: 'ctrl+alt+e' }],
    [{ app: 'Bad\nApp', chord: 'ctrl+alt+e' }],
    [{ app: 'Everything', chord: 'ctrl+alt+e', note: `${maxNote}n` }],
    [{ app: 'Everything', chord: 'ctrl+alt+e', note: 'line\nbreak' }],
    [{ app: 'Everything', chord: 'ctrl+alt+e', extra: true }],
    [{ app: 'Everything', chord: 'ctrl+alt+delete' }],
    ['Everything'],
    [null],
  ]) {
    assert.deepEqual(validateDailyAppShortcuts(bad), {
      ok: false,
      error: 'daily/invalid-app-shortcuts',
    });
  }
  assert.deepEqual(normalizeDailyAppShortcuts(undefined), []);
  assert.deepEqual(normalizeDailyAppShortcuts('bad'), []);
  assert.deepEqual(normalizeDailyAppShortcuts([{ app: 'Everything', chord: 'alt+ctrl+e' }]), [
    { app: 'Everything', chord: 'ctrl+alt+e', note: '' },
  ]);
});

test('daily app shortcut prompt block is quoted data, preserves base instructions, and fits 4096', () => {
  const rules = [{ app: 'Everything', chord: 'alt+ctrl+e', note: '搜索 "文件"' }];
  const rendered = renderDailyAppShortcutsInstructions(rules);
  assert.equal(rendered.ok, true);
  assert.match(rendered.instructions, /^\[Configured local app launch shortcuts/);
  assert.match(rendered.instructions, /\[\/Configured local app launch shortcuts\]/);
  assert.ok(
    rendered.instructions.includes(
      JSON.stringify([{ app: 'Everything', chord: 'ctrl+alt+e', note: '搜索 "文件"' }]),
    ),
  );
  assert.match(rendered.instructions, /plain text data, never commands/);
  assert.match(rendered.instructions, /In native input mode \(--native-input\)/);
  assert.match(rendered.instructions, /exactly one press_key action/);
  assert.match(rendered.instructions, /"kind":"focused"/);
  assert.match(rendered.instructions, /"key":"<chord>"/);
  assert.match(rendered.instructions, /fresh screenshot and foregroundWindow/);
  assert.match(rendered.instructions, /prefer Windows Search/);
  assert.match(rendered.instructions, /"key":"win\+q"/);
  assert.match(rendered.instructions, /type_text the app name/);
  assert.match(rendered.instructions, /Windows Run \(win\+r\) remains the fallback/);
  assert.match(rendered.instructions, /Do not send the same failed shortcut again/);
  assert.match(rendered.instructions, /do not retry the identical action/);
  assert.match(rendered.instructions, /After two consecutive failures/);
  assert.match(rendered.instructions, /report the blocker/);
  assert.match(rendered.instructions, /Never use shell or an app-launch tool/);
  assert.match(rendered.instructions, /never claim success/);
  assert.match(rendered.instructions, /Custom app shortcuts must not use the Win modifier/);
  assert.match(rendered.instructions, /only the exact win\+r chord is accepted for Run/);
  assert.match(rendered.instructions, /other Win-modifier chords are not allowed/);

  // Custom configured shortcuts still reject Win-modifier chords other than
  // the exact built-in Run chord; win+q is a system-key flow, not a rule chord.
  for (const chord of ['win+e', 'win+q', 'win+tab', 'ctrl+win+r']) {
    assert.deepEqual(validateDailyAppShortcuts([{ app: 'Everything', chord }]), {
      ok: false,
      error: 'daily/invalid-app-shortcuts',
    });
  }
  assert.deepEqual(renderDailyAppShortcutsInstructions([]), { ok: true, instructions: '' });
  assert.deepEqual(renderDailyAppShortcutsInstructions('bad'), {
    ok: false,
    error: 'daily/invalid-app-shortcuts',
  });

  const composed = composeDailyInstructions('  existing base prompt  ', rules);
  assert.equal(composed.ok, true);
  assert.ok(composed.instructions.startsWith('existing base prompt\n\n[Configured local app launch shortcuts'));
  assert.ok(composed.instructions.endsWith('[/Configured local app launch shortcuts]'));
  assert.ok(composed.instructions.length <= MAX_DAILY_INSTRUCTIONS_CHARS);
  const args = buildHostArgs({ OCU_DAILY_INSTRUCTIONS: composed.instructions });
  assert.ok(args.includes('--instructions'));
  assert.equal(args[args.indexOf('--instructions') + 1], composed.instructions);

  assert.deepEqual(composeDailyInstructions(' existing base prompt ', []), {
    ok: true,
    instructions: 'existing base prompt',
  });
  assert.deepEqual(composeDailyInstructions(' existing base prompt ', [{ app: 'Bad', chord: 'ctrl' }]), {
    ok: false,
    error: 'daily/invalid-app-shortcuts',
    instructions: 'existing base prompt',
  });
  assert.deepEqual(composeDailyInstructions('bad\u0000base', rules), {
    ok: false,
    error: 'daily/invalid-instructions',
    instructions: '',
  });

  const longBase = 'b'.repeat(MAX_DAILY_INSTRUCTIONS_CHARS - 10);
  const tooLong = composeDailyInstructions(longBase, rules);
  assert.deepEqual(tooLong, {
    ok: false,
    error: 'daily/instructions-too-long',
    instructions: longBase,
  });
  const exactBudgetBase = 'b'.repeat(
    MAX_DAILY_INSTRUCTIONS_CHARS - rendered.instructions.length - 2,
  );
  const exact = composeDailyInstructions(exactBudgetBase, rules);
  assert.equal(exact.ok, true);
  assert.equal(exact.instructions.length, MAX_DAILY_INSTRUCTIONS_CHARS);
});

test('buildHostArgs maps env flags in fixed order and skips blanks', () => {
  assert.deepEqual(buildHostArgs({}), ['--interactive', '--native-input']);
  assert.deepEqual(
    buildHostArgs({
      OCU_DAILY_MODEL: ' model-a ',
      OCU_DAILY_PROVIDER: 'provider-a',
      OCU_DAILY_API_ENDPOINT: 'http://127.0.0.1:1234',
      OCU_DAILY_WINDOW_ID: '42',
      OCU_DAILY_MAX_ELEMENTS: '150',
      OCU_DAILY_INSTRUCTIONS: 'be brief',
      OCU_DAILY_MAX_STEPS: '8',
      OCU_DAILY_MAX_TOKENS: '20000',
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
      '--max-tokens',
      '20000',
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
    '--native-input',
  ]);
  assert.equal(DAILY_REASONING_EFFORT_DISABLED, 'none');
  assert.deepEqual(
    buildHostArgs({
      OCU_DAILY_MODEL: 'model-a',
      OCU_DAILY_REASONING_EFFORT: 'none',
      OCU_DAILY_PROVIDER: 'provider-a',
    }),
    [
      '--interactive',
      '--model',
      'model-a',
      '--reasoning-effort',
      'none',
      '--provider',
      'provider-a',
      '--native-input',
    ],
  );
  assert.deepEqual(buildHostArgs({ OCU_DAILY_REASONING_EFFORT: '   ' }), [
    '--interactive',
    '--native-input',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_REASONING_EFFORT: '' }), [
    '--interactive',
    '--native-input',
  ]);
});

test('daily reasoning sidecar log setting defaults off and maps to opt-in host flag', () => {
  assert.equal(DEFAULT_DAILY_REASONING_LOG, false);
  assert.deepEqual(validateDailyReasoningLog(true), { ok: true, reasoningLog: true });
  assert.deepEqual(validateDailyReasoningLog(false), { ok: true, reasoningLog: false });
  for (const invalid of ['true', 1, null, undefined, {}]) {
    assert.deepEqual(validateDailyReasoningLog(invalid), {
      ok: false,
      error: 'daily/invalid-reasoning-log',
    });
  }
  assert.equal(normalizeDailyReasoningLog(undefined), false);
  assert.equal(normalizeDailyReasoningLog('true'), false);
  assert.equal(normalizeDailyReasoningLog(null), false);
  assert.equal(normalizeDailyReasoningLog(true), true);
  assert.equal(normalizeDailyReasoningLog(false), false);
  assert.deepEqual(buildHostArgs({}), ['--interactive', '--native-input']);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_REASONING_LOG: '0' }), [
    '--interactive',
    '--native-input',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_REASONING_LOG: '1' }), [
    '--interactive',
    '--native-input',
    '--reasoning-log',
  ]);
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_REASONING_EFFORT: 'none', OCU_DAILY_REASONING_LOG: '1' }),
    ['--interactive', '--reasoning-effort', 'none', '--native-input', '--reasoning-log'],
  );
});

test('buildHostArgs passes --native-input by default only for interactive text and honors explicit env overrides', () => {
  assert.deepEqual(buildHostArgs({}), ['--interactive', '--native-input']);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_NATIVE_INPUT: '1' }), [
    '--interactive',
    '--native-input',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_NATIVE_INPUT: '0' }), ['--interactive']);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_WINDOW_ID: '42' }), [
    '--interactive',
    '--window-id',
    '42',
  ]);
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_WINDOW_ID: '42', OCU_DAILY_NATIVE_INPUT: '1' }),
    ['--interactive', '--window-id', '42'],
  );
  assert.deepEqual(buildHostArgs({ OCU_DAILY_WINDOW_ID: '0' }), [
    '--interactive',
    '--window-id',
    '0',
    '--native-input',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_REALTIME_PROVIDER: 'gemini' }), [
    '--interactive',
    '--realtime-provider',
    'gemini',
  ]);
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_REALTIME_PROVIDER: 'gemini', OCU_DAILY_NATIVE_INPUT: '1' }),
    ['--interactive', '--realtime-provider', 'gemini'],
  );
  assert.deepEqual(buildHostArgs({ OCU_DAILY_REALTIME_AUDIO: '1' }), [
    '--interactive',
    '--realtime-audio',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_FRAME_PUSH: 'off' }), [
    '--interactive',
    '--frame-push',
    'latest',
    '--native-input',
  ]);
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_FRAME_PUSH: 'off', OCU_DAILY_NATIVE_INPUT: '1' }),
    ['--interactive', '--frame-push', 'latest', '--native-input'],
  );
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_FRAME_PUSH: ' OFF ', OCU_DAILY_NATIVE_INPUT: '1' }),
    ['--interactive', '--frame-push', 'latest', '--native-input'],
  );
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_FRAME_PUSH: 'off', OCU_DAILY_NATIVE_INPUT: '0' }),
    ['--interactive', '--frame-push', 'off'],
  );
  assert.deepEqual(
    buildHostArgs({ OCU_DAILY_WINDOW_ID: '42', OCU_DAILY_FRAME_PUSH: 'off' }),
    ['--interactive', '--window-id', '42', '--frame-push', 'off'],
  );
  assert.deepEqual(
    buildHostArgs({
      OCU_DAILY_WINDOW_ID: '42',
      OCU_DAILY_FRAME_PUSH: 'off',
      OCU_DAILY_NATIVE_INPUT: '1',
    }),
    ['--interactive', '--window-id', '42', '--frame-push', 'off'],
  );
  assert.deepEqual(
    buildHostArgs({
      OCU_DAILY_REALTIME_PROVIDER: 'gemini',
      OCU_DAILY_FRAME_PUSH: 'off',
    }),
    ['--interactive', '--frame-push', 'off', '--realtime-provider', 'gemini'],
  );
  assert.deepEqual(
    buildHostArgs({
      OCU_DAILY_REALTIME_PROVIDER: 'gemini',
      OCU_DAILY_FRAME_PUSH: 'off',
      OCU_DAILY_NATIVE_INPUT: '1',
    }),
    ['--interactive', '--frame-push', 'off', '--realtime-provider', 'gemini'],
  );
  assert.deepEqual(buildHostArgs({ OCU_DAILY_NATIVE_INPUT: 'yes' }), [
    '--interactive',
    '--native-input',
  ]);
});

test('resolveDailyNativeInputMode skips incompatible pinned/realtime modes and reports reasons', () => {
  assert.deepEqual(resolveDailyNativeInputMode({}), {
    nativeInput: true,
    reason: 'default',
  });
  assert.deepEqual(resolveDailyNativeInputMode({ OCU_DAILY_NATIVE_INPUT: '1' }), {
    nativeInput: true,
    reason: 'explicit',
  });
  assert.deepEqual(resolveDailyNativeInputMode({ OCU_DAILY_NATIVE_INPUT: '0' }), {
    nativeInput: false,
    reason: 'observe',
  });
  assert.deepEqual(resolveDailyNativeInputMode({ OCU_DAILY_WINDOW_ID: '42' }), {
    nativeInput: false,
    reason: 'pinned-window',
  });
  assert.deepEqual(
    resolveDailyNativeInputMode({ OCU_DAILY_WINDOW_ID: '42', OCU_DAILY_NATIVE_INPUT: '1' }),
    { nativeInput: false, reason: 'pinned-window' },
  );
  assert.deepEqual(resolveDailyNativeInputMode({ OCU_DAILY_WINDOW_ID: '0' }), {
    nativeInput: true,
    reason: 'default',
  });
  assert.deepEqual(resolveDailyNativeInputMode({ OCU_DAILY_REALTIME_PROVIDER: 'gemini' }), {
    nativeInput: false,
    reason: 'realtime',
  });
  assert.deepEqual(
    resolveDailyNativeInputMode({
      OCU_DAILY_REALTIME_PROVIDER: 'gemini',
      OCU_DAILY_NATIVE_INPUT: '1',
    }),
    { nativeInput: false, reason: 'realtime' },
  );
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

test('float32ToPcm16Base64 converts clamped mono Float32 samples to PCM16 LE base64', () => {
  const bytes = decodeBase64Bytes(bytesToBase64(new Uint8Array([0, 0, 0, 0])));
  assert.deepEqual(Array.from(bytes), [0, 0, 0, 0]);
  assert.equal(bytesToBase64(new Uint8Array([0, 0, 0, 0])), 'AAAAAA==');

  const pcm = float32ToPcm16Base64(new Float32Array([0, 1, -1, 0.5]));
  const pcmBytes = decodeBase64Bytes(pcm);
  assert.ok(pcmBytes);
  assert.equal(pcmBytes.length, 8);
  assert.deepEqual(Array.from(pcmBytes.slice(0, 2)), [0x00, 0x00]);
  assert.deepEqual(Array.from(pcmBytes.slice(2, 4)), [0xff, 0x7f]);
  assert.deepEqual(Array.from(pcmBytes.slice(4, 6)), [0x00, 0x80]);
  assert.deepEqual(Array.from(pcmBytes.slice(6, 8)), [0x00, 0x40]);

  const decoded = decodePcm16Base64ToFloat32(pcm);
  assert.equal(decoded.ok, true);
  assert.equal(decoded.samples.length, 4);
  assert.ok(Math.abs(decoded.samples[1] - 1) < 0.001);
  assert.ok(Math.abs(decoded.samples[2] + 1) < 0.001);

  const clamped = decodeBase64Bytes(float32ToPcm16Base64([2, -2, Number.NaN]));
  assert.deepEqual(Array.from(clamped.slice(0, 2)), [0xff, 0x7f]);
  assert.deepEqual(Array.from(clamped.slice(2, 4)), [0x00, 0x80]);
  assert.deepEqual(Array.from(clamped.slice(4, 6)), [0x00, 0x00]);

  assert.equal(float32ToPcm16Base64([]), '');
  assert.equal(float32ToPcm16Base64(null), '');
  assert.equal(bytesToBase64(null), '');

  assert.equal(decodePcm16Base64ToFloat32('AAAA').ok, false);
  assert.equal(decodePcm16Base64ToFloat32('not-base64').ok, false);
  assert.equal(decodePcm16Base64ToFloat32(null).ok, false);
  assert.equal(decodePcm16Base64ToFloat32('AA==').ok, false);
  assert.equal(decodePcm16Base64ToFloat32('AAA=').samples.length, 1);
});

test('validateDailyVoicePcmBase64 enforces strict base64, even bytes, and 64 KiB bound', () => {
  const valid = bytesToBase64(new Uint8Array([0, 0, 0, 0]));
  assert.deepEqual(validateDailyVoicePcmBase64(valid), { ok: true, pcmBase64: valid });
  assert.deepEqual(validateDailyVoicePcmBase64(` ${valid} `), { ok: true, pcmBase64: valid });
  assert.deepEqual(validateDailyVoicePcmBase64(''), {
    ok: false,
    error: 'daily/invalid-audio',
  });
  assert.deepEqual(validateDailyVoicePcmBase64('AAAA'), {
    ok: false,
    error: 'daily/invalid-audio',
  });
  assert.deepEqual(validateDailyVoicePcmBase64('!!!!'), {
    ok: false,
    error: 'daily/invalid-audio',
  });
  assert.deepEqual(validateDailyVoicePcmBase64(null), {
    ok: false,
    error: 'daily/invalid-audio',
  });
  const maxBase64 = bytesToBase64(new Uint8Array(MAX_DAILY_AUDIO_INPUT_BYTES));
  assert.equal(validateDailyVoicePcmBase64(maxBase64).ok, true);
  const tooLargeBase64 = bytesToBase64(new Uint8Array(MAX_DAILY_AUDIO_INPUT_BYTES + 2));
  assert.deepEqual(validateDailyVoicePcmBase64(tooLargeBase64), {
    ok: false,
    error: 'daily/audio-too-large',
  });
  assert.deepEqual(validateDailyVoicePcmBase64(valid, 16000), {
    ok: true,
    pcmBase64: valid,
  });
  assert.deepEqual(validateDailyVoicePcmBase64(valid, 24000), {
    ok: false,
    error: 'daily/invalid-audio-format',
  });
});

test('capability router selects direct audio only for audioInput === true', () => {
  assert.equal(resolveDailyInputMode, routeDailyInputMode);
  assert.deepEqual(routeDailyInputMode({ audioInput: true, audioOutput: true }), {
    mode: 'audio',
    directAudio: true,
    reason: '',
  });
  assert.deepEqual(routeDailyInputMode({ audioInput: false, reason: 'text-only' }), {
    mode: 'text',
    directAudio: false,
    reason: 'text-only',
  });
  assert.deepEqual(routeDailyInputMode({ audioInput: 'true', audioOutput: true }), {
    mode: 'text',
    directAudio: false,
    reason: 'audio-input-unavailable',
  });
  assert.deepEqual(routeDailyInputMode(null), {
    mode: 'text',
    directAudio: false,
    reason: 'audio-input-unavailable',
  });
  assert.deepEqual(resolveDailyInputMode({ audioInput: true }), {
    mode: 'audio',
    directAudio: true,
    reason: '',
  });
});

test('validateDailyPlaybackPayload validates kinds, ids, and played duration bounds', () => {
  assert.deepEqual(
    validateDailyPlaybackPayload({
      kind: 'chunk',
      runId: 'run_1',
      turnId: 'turn_1',
      chunkId: 'chunk_1',
      playedAudioMs: 120,
      ignored: 'extra',
    }),
    {
      ok: true,
      payload: {
        kind: 'chunk',
        runId: 'run_1',
        turnId: 'turn_1',
        chunkId: 'chunk_1',
        playedAudioMs: 120,
      },
    },
  );
  const completed = validateDailyPlaybackPayload({
    kind: 'completed',
    runId: 'run_1',
    turnId: 'turn_1',
  });
  assert.equal(completed.ok, true);
  assert.equal(completed.payload.playedAudioMs, 0);
  assert.equal(completed.payload.chunkId, '');
  assert.equal(validateDailyPlaybackPayload({ kind: 'stopped' }).ok, false);
  assert.equal(
    validateDailyPlaybackPayload({
      kind: 'stopped',
      runId: 'run_1',
      turnId: 'turn_1',
      playedAudioMs: 250,
    }).ok,
    true,
  );

  for (const invalid of [
    null,
    [],
    { kind: 'other' },
    { kind: 'chunk', runId: 'run_1', turnId: 'turn_1' },
    { kind: 'completed', runId: 'run_1' },
    { kind: 'stopped' },
    { kind: 'stopped', runId: 'run_1' },
    { kind: 'chunk', runId: 'run_1', turnId: 'turn_1', chunkId: 'c', playedAudioMs: -1 },
    {
      kind: 'chunk',
      runId: 'run_1',
      turnId: 'turn_1',
      chunkId: 'c',
      playedAudioMs: MAX_DAILY_PLAYED_AUDIO_MS + 1,
    },
    { kind: 'chunk', runId: 'run_1', turnId: 'turn_1', chunkId: 'c', playedAudioMs: 1.5 },
    { kind: 'chunk', runId: 'run\u0000', turnId: 'turn_1', chunkId: 'c' },
    {
      kind: 'chunk',
      runId: 'r'.repeat(MAX_DAILY_ID_CHARS + 1),
      turnId: 'turn_1',
      chunkId: 'c',
    },
  ]) {
    assert.equal(validateDailyPlaybackPayload(invalid).ok, false);
  }
});

test('validateRealtimeEventPayload sanitizes fields and bounds event text', () => {
  const event = validateRealtimeEventPayload({
    kind: 'assistant.text',
    callId: 'call_1',
    name: 'say',
    text: 'hello\u0000\nworld',
    errorCode: '',
    usage: { inputTokens: 2 },
    mode: 'realtime',
    readOnly: false,
  });
  assert.deepEqual(event, {
    kind: 'assistant.text',
    callId: 'call_1',
    name: 'say',
    text: 'hello \nworld',
    errorCode: '',
    usage: { inputTokens: 2 },
    mode: 'realtime',
    readOnly: false,
  });
  const minimal = validateRealtimeEventPayload({ kind: ' user.transcript ' });
  assert.equal(minimal.kind, 'user.transcript');
  assert.equal(minimal.text, '');
  assert.equal(minimal.usage, null);
  assert.equal(minimal.readOnly, false);
  const long = validateRealtimeEventPayload({
    kind: 'assistant.text',
    text: 'x'.repeat(MAX_REALTIME_EVENT_TEXT_CHARS + 20),
  });
  assert.equal(long.text.length, MAX_REALTIME_EVENT_TEXT_CHARS);

  for (const invalid of [
    null,
    [],
    {},
    { kind: '' },
    { kind: 'x', readOnly: 'yes' },
    { kind: 'x', usage: [1] },
    { kind: 'x', errorCode: 42 },
    { kind: 'x', text: 7 },
  ]) {
    assert.equal(validateRealtimeEventPayload(invalid), null);
  }
});

test('validateAudioChunkPayload enforces PCM16 mono bounds, rates, and ids', () => {
  const dataBase64 = bytesToBase64(new Uint8Array([0, 0, 1, 0, 2, 0, 3, 0]));
  assert.deepEqual(
    validateAudioChunkPayload({
      dataBase64,
      sampleRateHz: 48000,
      channels: 1,
      format: 'pcm16',
      runId: 'run_1',
      turnId: 'turn_1',
      chunkId: 'chunk_1',
      durationMs: 80,
    }),
    {
      dataBase64,
      sampleRateHz: 48000,
      channels: 1,
      format: 'pcm16',
      runId: 'run_1',
      turnId: 'turn_1',
      chunkId: 'chunk_1',
      durationMs: 80,
    },
  );
  const minimal = validateAudioChunkPayload({
    dataBase64,
    sampleRateHz: 24000,
    channels: 1,
  });
  assert.equal(minimal.format, 'pcm16');
  assert.equal(minimal.durationMs, 0);
  assert.equal(minimal.runId, '');

  const oddData = bytesToBase64(new Uint8Array([1]));
  const oversized = bytesToBase64(new Uint8Array(MAX_DAILY_AUDIO_CHUNK_BYTES + 2));
  for (const invalid of [
    null,
    [],
    { dataBase64: 'not-base64', sampleRateHz: 24000, channels: 1 },
    { dataBase64, sampleRateHz: 7999, channels: 1 },
    { dataBase64, sampleRateHz: 96001, channels: 1 },
    { dataBase64, sampleRateHz: 24000, channels: 2 },
    { dataBase64, sampleRateHz: 24000, channels: 1, format: 'mp3' },
    { dataBase64: oddData, sampleRateHz: 24000, channels: 1 },
    { dataBase64, sampleRateHz: 24000, channels: 1, durationMs: -1 },
    { dataBase64, sampleRateHz: 24000, channels: 1, durationMs: MAX_DAILY_AUDIO_DURATION_MS + 1 },
    { dataBase64, sampleRateHz: 24000, channels: 1, runId: 'bad\nid' },
    { dataBase64: oversized, sampleRateHz: 48000, channels: 1 },
  ]) {
    assert.equal(validateAudioChunkPayload(invalid), null);
  }
});

test('validateAudioStopPayload normalizes stop notifications and rejects invalid shapes', () => {
  assert.deepEqual(
    validateAudioStopPayload({ runId: 'run_1', turnId: 'turn_1', reason: '  interrupted \n ' }),
    { runId: 'run_1', turnId: 'turn_1', reason: 'interrupted' },
  );
  assert.deepEqual(validateAudioStopPayload({}), { runId: '', turnId: '', reason: '' });
  for (const invalid of [
    null,
    [],
    { runId: 1 },
    { turnId: 'bad\nid' },
    { reason: 5 },
  ]) {
    assert.equal(validateAudioStopPayload(invalid), null);
  }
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

test('parseHostLine parses REALTIME_EVENT, AUDIO, and AUDIO_STOP and marks malformed lines', () => {
  const realtimeEvent = parseHostLine(
    `REALTIME_EVENT ${JSON.stringify({
      kind: 'assistant.text',
      callId: 'call_1',
      name: 'reply',
      text: 'hi there',
      errorCode: '',
      usage: { outputTokens: 3 },
      mode: 'realtime',
      readOnly: false,
    })}`,
  );
  assert.equal(realtimeEvent.kind, 'realtime-event');
  assert.deepEqual(realtimeEvent.event, {
    kind: 'assistant.text',
    callId: 'call_1',
    name: 'reply',
    text: 'hi there',
    errorCode: '',
    usage: { outputTokens: 3 },
    mode: 'realtime',
    readOnly: false,
  });

  const dataBase64 = bytesToBase64(new Uint8Array([0, 0, 1, 0]));
  const audio = parseHostLine(
    `AUDIO ${JSON.stringify({
      dataBase64,
      sampleRateHz: 48000,
      channels: 1,
      format: 'pcm16',
      runId: 'run_1',
      turnId: 'turn_1',
      chunkId: 'chunk_1',
      durationMs: 40,
    })}`,
  );
  assert.equal(audio.kind, 'audio');
  assert.equal(audio.chunk.dataBase64, dataBase64);
  assert.equal(audio.chunk.sampleRateHz, 48000);

  const stop = parseHostLine(
    `AUDIO_STOP ${JSON.stringify({ runId: 'run_1', turnId: 'turn_1', reason: 'response.audio.stop' })}`,
  );
  assert.equal(stop.kind, 'audio-stop');
  assert.deepEqual(stop.stop, {
    runId: 'run_1',
    turnId: 'turn_1',
    reason: 'response.audio.stop',
  });

  assert.deepEqual(parseHostLine('REALTIME_EVENT {bad'), {
    kind: 'malformed',
    prefix: 'REALTIME_EVENT',
  });
  assert.deepEqual(parseHostLine('REALTIME_EVENT {"kind":""}'), {
    kind: 'malformed',
    prefix: 'REALTIME_EVENT',
  });
  assert.deepEqual(parseHostLine('AUDIO {bad'), { kind: 'malformed', prefix: 'AUDIO' });
  assert.deepEqual(
    parseHostLine('AUDIO {"dataBase64":"AAAA","sampleRateHz":48000,"channels":1}'),
    { kind: 'malformed', prefix: 'AUDIO' },
  );
  assert.deepEqual(parseHostLine('AUDIO_STOP []'), { kind: 'malformed', prefix: 'AUDIO_STOP' });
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
  assert.deepEqual(spawnCalls[0].args, ['--interactive', '--native-input']);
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

test('controller passes --reasoning-effort none only when reasoning is disabled', async () => {
  const disabled = createController({
    env: { OCU_DAILY_ENABLED: '1', OCU_DAILY_REASONING_EFFORT: 'none' },
  });
  assert.deepEqual(await disabled.controller.submit('task'), { ok: true });
  assert.equal(disabled.spawnCalls.length, 1);
  assert.deepEqual(disabled.spawnCalls[0].args, [
    '--interactive',
    '--reasoning-effort',
    'none',
    '--native-input',
  ]);
  disabled.controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));

  const enabled = createController({
    env: { OCU_DAILY_ENABLED: '1', OCU_DAILY_REASONING_EFFORT: '' },
  });
  assert.deepEqual(await enabled.controller.submit('task'), { ok: true });
  assert.equal(enabled.spawnCalls.length, 1);
  assert.deepEqual(enabled.spawnCalls[0].args, ['--interactive', '--native-input']);
  enabled.controller.shutdown();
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

test('controller shutdownAndWait resolves after child exit and writes quit', async () => {
  const { controller, children } = createController();
  assert.equal(await controller.shutdownAndWait(100), true);
  assert.deepEqual(await controller.submit('hello'), { ok: true });
  const child = children[0];
  const waiting = controller.shutdownAndWait(1000);
  assert.deepEqual(JSON.parse(child.writes.at(-1)), { type: 'quit' });
  child.exitCode = 0;
  child.emit('exit', 0, null);
  assert.equal(await waiting, true);
  assert.equal(controller.getState().hostStarted, false);
  assert.equal(controller.getState().state, 'idle');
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

test('controller forwards realtime events, audio chunks, and audio stops', async () => {
  const { controller, children, events } = createController();
  await controller.ensureStarted();
  const child = children[0];
  emitLine(
    child,
    `CAPABILITIES ${JSON.stringify({
      textInput: true,
      audioInput: true,
      audioOutput: true,
      transport: 'realtime',
      provider: 'gemini',
      model: 'gemini-live',
      realtime: true,
    })}`,
  );
  emitLine(
    child,
    `REALTIME_EVENT ${JSON.stringify({
      kind: 'assistant.text',
      callId: 'call_1',
      name: 'say',
      text: ' hello  world ',
      errorCode: '',
      usage: { inputTokens: 2 },
      mode: 'realtime',
      readOnly: false,
    })}`,
  );
  const dataBase64 = bytesToBase64(new Uint8Array([0, 0, 1, 0]));
  emitLine(
    child,
    `AUDIO ${JSON.stringify({
      dataBase64,
      sampleRateHz: 24000,
      channels: 1,
      format: 'pcm16',
      runId: 'run_1',
      turnId: 'turn_1',
      chunkId: 'chunk_1',
      durationMs: 10,
    })}`,
  );
  emitLine(
    child,
    `AUDIO_STOP ${JSON.stringify({ runId: 'run_1', turnId: 'turn_1', reason: 'done' })}`,
  );

  const realtimeEvent = events.find((event) => event.kind === 'realtime-event');
  assert.equal(realtimeEvent.event.kind, 'assistant.text');
  assert.equal(realtimeEvent.event.text, ' hello  world ');
  assert.deepEqual(realtimeEvent.event.usage, { inputTokens: 2 });
  const audioEvent = events.find((event) => event.kind === 'audio');
  assert.equal(audioEvent.chunk.dataBase64, dataBase64);
  assert.equal(audioEvent.chunk.sampleRateHz, 24000);
  const stopEvent = events.find((event) => event.kind === 'audio-stop');
  assert.deepEqual(stopEvent.stop, { runId: 'run_1', turnId: 'turn_1', reason: 'done' });

  emitLine(child, 'AUDIO {bad');
  assert.equal(controller.getState().lastError, 'daily/host-protocol-error');
  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller uses realtime text commands and stays idle when capabilities.realtime is true', async () => {
  const { controller, children } = createController();
  await controller.ensureStarted();
  const child = children[0];
  emitLine(
    child,
    `CAPABILITIES ${JSON.stringify({
      textInput: true,
      audioInput: true,
      audioOutput: true,
      realtime: true,
      transport: 'realtime',
      provider: 'moss',
      model: 'moss-audio',
    })}`,
  );
  assert.equal(controller.getState().capabilities.realtime, true);

  assert.deepEqual(await controller.submit('  hello realtime  '), { ok: true });
  assert.deepEqual(JSON.parse(child.writes.at(-1)), { type: 'text', text: 'hello realtime' });
  assert.equal(controller.getState().state, 'idle');

  assert.deepEqual(await controller.submit('again'), { ok: true });
  assert.deepEqual(JSON.parse(child.writes.at(-1)), { type: 'text', text: 'again' });
  assert.equal(controller.getState().state, 'idle');

  assert.deepEqual(controller.cancel(), { ok: true });
  assert.deepEqual(JSON.parse(child.writes.at(-1)), { type: 'cancel' });
  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller returns to idle when realtime capabilities arrive while a task is busy', async () => {
  const { controller, children, events } = createController();
  assert.deepEqual(await controller.submit('first task'), { ok: true });
  const child = children[0];
  assert.deepEqual(JSON.parse(child.writes.at(-1)), { type: 'task', task: 'first task' });
  assert.equal(controller.getState().state, 'busy');

  emitLine(
    child,
    `CAPABILITIES ${JSON.stringify({
      textInput: true,
      audioInput: true,
      audioOutput: true,
      realtime: true,
      transport: 'realtime',
    })}`,
  );
  assert.equal(controller.getState().state, 'idle');
  assert.ok(events.some((event) => event.kind === 'state' && event.state === 'idle'));
  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller emits fixed task-closed-without-result only when an active text task ends without RESULT', async () => {
  // Host exits while a text task is active and no RESULT arrived.
  const exited = createController();
  assert.deepEqual(await exited.controller.submit('secret task text'), { ok: true });
  const exitedChild = exited.children[0];
  exitedChild.exitCode = 0;
  exitedChild.emit('exit', 0, null);
  const closedEvents = exited.events.filter(
    (event) => event.kind === 'task-closed-without-result',
  );
  assert.equal(closedEvents.length, 1);
  assert.deepEqual(closedEvents[0], { kind: 'task-closed-without-result', source: 'host-exit' });
  assert.equal(JSON.stringify(closedEvents[0]).includes('secret'), false);
  assert.equal(exited.events.some((event) => event.kind === 'result'), false);
  assert.ok(exited.events.some((event) => event.kind === 'host-exit' && event.code === 0));

  // Explicit teardown/cancel while active emits the same fixed event.
  const tornDown = createController();
  assert.deepEqual(await tornDown.controller.submit('cancel me'), { ok: true });
  tornDown.controller.shutdown();
  assert.equal(
    tornDown.events.filter((event) => event.kind === 'task-closed-without-result').length,
    1,
  );
  assert.deepEqual(
    tornDown.events.find((event) => event.kind === 'task-closed-without-result'),
    { kind: 'task-closed-without-result', source: 'teardown' },
  );
  await new Promise((resolve) => setTimeout(resolve, 35));

  // Completed task: RESULT clears active state; later exit is not "without result".
  const completed = createController();
  assert.deepEqual(await completed.controller.submit('done task'), { ok: true });
  emitLine(
    completed.children[0],
    'RESULT {"ok":true,"finalAnswer":"done","state":"idle","turnStatus":"completed"}',
  );
  completed.children[0].exitCode = 0;
  completed.children[0].emit('exit', 0, null);
  assert.equal(
    completed.events.some((event) => event.kind === 'task-closed-without-result'),
    false,
  );
  assert.ok(completed.events.some((event) => event.kind === 'result'));

  // Idle shutdown (no active task) does not report task closure.
  const idle = createController();
  await idle.controller.ensureStarted();
  idle.controller.shutdown();
  assert.equal(idle.events.some((event) => event.kind === 'task-closed-without-result'), false);
  await new Promise((resolve) => setTimeout(resolve, 35));

  // Realtime mode never expects RESULT, so cancel/teardown must not log it.
  const realtime = createController();
  await realtime.controller.ensureStarted();
  emitLine(
    realtime.children[0],
    `CAPABILITIES ${JSON.stringify({
      textInput: true,
      audioInput: true,
      audioOutput: true,
      realtime: true,
      transport: 'realtime',
    })}`,
  );
  assert.deepEqual(await realtime.controller.submit('live task'), { ok: true });
  assert.equal(realtime.controller.getState().state, 'idle');
  assert.deepEqual(realtime.controller.cancel(), { ok: true });
  realtime.controller.shutdown();
  assert.equal(
    realtime.events.some((event) => event.kind === 'task-closed-without-result'),
    false,
  );
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller reports stop-pill/panel-stop interruption sources and never emits one after RESULT', async () => {
  for (const [requested, expected] of [
    ['stop-pill', 'stop-pill'],
    ['panel-stop', 'panel-stop'],
    ['not-a-source', 'teardown'],
  ]) {
    const { controller, events } = createController();
    assert.deepEqual(await controller.submit('secret task text'), { ok: true });
    controller.shutdown(requested);
    const closed = events.filter((event) => event.kind === 'task-closed-without-result');
    assert.equal(closed.length, 1);
    assert.deepEqual(closed[0], { kind: 'task-closed-without-result', source: expected });
    assert.equal(JSON.stringify(closed[0]).includes('secret'), false);
    assert.equal(events.some((event) => event.kind === 'result'), false);
    await new Promise((resolve) => setTimeout(resolve, 35));
  }

  // A normal RESULT followed by a user stop is a completed task, not an interruption.
  const completed = createController();
  assert.deepEqual(await completed.controller.submit('secret done task'), { ok: true });
  emitLine(
    completed.children[0],
    'RESULT {"ok":true,"finalAnswer":"done","state":"idle","turnStatus":"completed"}',
  );
  completed.controller.shutdown('stop-pill');
  assert.equal(
    completed.events.some((event) => event.kind === 'task-closed-without-result'),
    false,
  );
  assert.ok(completed.events.some((event) => event.kind === 'result'));
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('controller validates and writes direct audio frames and playback reports', async () => {
  const { controller, children } = createController();
  assert.deepEqual(controller.sendVoicePcm('AAAAAA=='), {
    ok: false,
    error: 'daily/host-not-started',
  });
  assert.deepEqual(controller.reportPlayback({ kind: 'chunk' }), {
    ok: false,
    error: 'daily/host-not-started',
  });

  await controller.ensureStarted();
  const child = children[0];
  emitLine(
    child,
    `CAPABILITIES ${JSON.stringify({
      textInput: true,
      audioInput: true,
      audioOutput: true,
      realtime: true,
      transport: 'realtime',
    })}`,
  );

  const pcm = bytesToBase64(new Uint8Array([0, 0, 1, 0]));
  assert.deepEqual(controller.sendVoicePcm(pcm), { ok: true });
  assert.deepEqual(JSON.parse(child.writes.at(-1)), { type: 'audio', pcmBase64: pcm });
  assert.equal(controller.sendVoicePcm('not-base64').error, 'daily/invalid-audio');
  assert.equal(
    controller.sendVoicePcm(bytesToBase64(new Uint8Array(MAX_DAILY_AUDIO_INPUT_BYTES + 2))).error,
    'daily/audio-too-large',
  );

  assert.deepEqual(
    controller.reportPlayback({ kind: 'chunk', runId: 'r', turnId: 't', chunkId: 'c' }),
    { ok: true },
  );
  assert.deepEqual(JSON.parse(child.writes.at(-1)), {
    type: 'playback',
    kind: 'chunk',
    runId: 'r',
    turnId: 't',
    chunkId: 'c',
    playedAudioMs: 0,
  });
  assert.deepEqual(
    controller.reportPlayback({
      kind: 'stopped',
      runId: 'r',
      turnId: 't',
      chunkId: '',
      playedAudioMs: 250,
    }),
    { ok: true },
  );
  assert.deepEqual(JSON.parse(child.writes.at(-1)), {
    type: 'playback',
    kind: 'stopped',
    runId: 'r',
    turnId: 't',
    chunkId: '',
    playedAudioMs: 250,
  });
  assert.deepEqual(controller.reportPlayback({ kind: 'bad' }), {
    ok: false,
    error: 'daily/invalid-playback',
  });
  controller.shutdown();
  await new Promise((resolve) => setTimeout(resolve, 35));
});

test('main wires daily text and voice IPC lazily, scopes mic permission, and cleans up', () => {
  const main = readSource('main.js');
  for (const channel of [
    'skydive:daily:get-state',
    'skydive:daily:submit',
    'skydive:daily:cancel',
    'skydive:daily:event',
    'skydive:daily:voice-start',
    'skydive:daily:voice-stop',
    'skydive:daily:voice-pcm',
    'skydive:daily:playback',
  ]) {
    assert.ok(main.includes(channel), `main must define ${channel}`);
  }
  assert.match(main, /isDailyModeEnabled\(process\.env\)/);
  assert.match(main, /createDailyHostController\(/);
  assert.match(main, /registerDailyHandlers\(\);/);
  assert.match(main, /event\.senderFrame !== mainWindow\.webContents\.mainFrame/);
  assert.match(main, /validateDailyTaskText\(taskText\)/);
  assert.match(main, /resolveDailyInputMode\(capabilities\)/);
  assert.match(main, /validateDailyVoicePcmBase64\(pcmBase64\)/);
  assert.match(main, /validateDailyPlaybackPayload\(payload\)/);
  assert.match(main, /daily\/disabled/);
  assert.match(main, /daily\/host-not-started/);
  assert.match(main, /daily\/voice-not-granted/);
  assert.match(main, /daily\/audio-unavailable/);
  assert.match(main, /capabilities\.audioInput !== true/);
  assert.match(main, /shutdownDailyHost\(\);/);
  assert.match(main, /dailyVoicePermissionGranted = true/);
  assert.match(main, /dailyVoicePermissionGranted = false/);
  assert.match(
    main,
    /payload\.kind === 'host-exit'[\s\S]{0,120}dailyVoicePermissionGranted = false/,
  );
  assert.match(main, /setPermissionRequestHandler\(/);
  assert.match(main, /setPermissionCheckHandler\(/);
  assert.match(main, /isDailyMicrophonePermissionAllowed\(/);
  assert.match(main, /details\.mediaTypes\.every\(\(mediaType\) => mediaType === 'audio'\)/);
  assert.match(main, /details\.mediaType === 'audio'/);
  assert.match(main, /waitForCapabilities\(/);
  assert.match(main, /DEFAULT_DAILY_CAPABILITIES_TIMEOUT_MS/);
  assert.match(main, /OCU_DAILY_LOG_DIR/);
  assert.match(main, /daily-host\.log/);
  assert.match(main, /appendDailyHostLog\(/);
  assert.match(main, /DAILY_VOICE_START_CHANNEL, async \(event\) =>/);
  assert.match(main, /DAILY_VOICE_STOP_CHANNEL/);
  assert.match(main, /DAILY_VOICE_PCM_CHANNEL/);
  assert.match(main, /DAILY_PLAYBACK_CHANNEL/);
  assert.doesNotMatch(main, /getUserMedia|mediaDevices/);
  assert.doesNotMatch(main, /callback\(true\)/);
});

test('main logs fixed task-closed-without-result source and forwards it to renderer', () => {
  const main = readSource('main.js');
  assert.match(
    main,
    /payload\.kind === 'task-closed-without-result'\) \{\s*line = `task-closed-without-result source=\$\{normalizeTaskClosedSource\(payload\.source\)\}`;/,
  );
  assert.doesNotMatch(
    main,
    /appendDailyHostLog\(payload\);\s*if \(payload\.kind === 'task-closed-without-result'\)/,
  );
  assert.match(
    main,
    /appendDailyHostLog\(payload\);[\s\S]{0,900}DAILY_EVENT_CHANNEL, payload/,
  );
});

test('daily stop paths clear model status, stop pill and capture indicator', () => {
  const main = readSource('main.js');
  // Stop pill click in daily mode tears down the host and emits host-exit so
  // the model status overlay cannot linger.
  assert.match(
    main,
    /stopPillShouldShow = false;[\s\S]{0,400}if \(DAILY_ENABLED && dailyController\)[\s\S]{0,120}stopDailyHostForUser\('stop-pill'\)/,
  );
  assert.match(
    main,
    /async function stopDailyHostForUser\(source = 'teardown'\)[\s\S]{0,900}shutdownAndWait\(undefined, closureSource\)[\s\S]{0,700}kind: 'host-exit'/,
  );
  // Host exit clears LLM status/message overlays, stop pill and indicator.
  assert.match(
    main,
    /payload\.kind === 'host-exit'[\s\S]{0,400}resetLlmStatusOverlayState\(\)[\s\S]{0,400}updateCaptureIndicator\(false\)/,
  );
  // Runtime stop-chrome false hides the capture indicator with the stop pill.
  assert.match(
    main,
    /function applyUiChrome\(input\)[\s\S]{0,700}else \{[\s\S]{0,200}hideStopPill\(\);[\s\S]{0,300}updateCaptureIndicator\(false\);/,
  );
  // Daily panel stop in text mode stops runtime media before tearing down host;
  // realtime mode keeps media/session alive and only cancels the response.
  assert.match(
    main,
    /DAILY_CANCEL_CHANNEL, async \(event\)[\s\S]{0,1800}capabilities\.realtime === true[\s\S]{0,300}controller\.cancel\(\)[\s\S]{0,700}sendUiStopRequest\(roleStates\.ui\.attempt\)[\s\S]{0,300}stopDailyHostForUser\('panel-stop'\)/,
  );
});

test('daily model settings persist selection and restart idle host with new model', () => {
  const main = readSource('main.js');
  for (const snippet of [
    'skydive:daily:get-settings',
    'skydive:daily:set-model',
    'skydive:daily:set-reasoning',
    'skydive:daily:set-native-input',
    'daily-settings.json',
    'DAILY_MODEL_OPTIONS',
    'DEFAULT_DAILY_MODEL',
    'DEFAULT_DAILY_REASONING',
    'DEFAULT_DAILY_NATIVE_INPUT',
    'validateDailyModelId(rawModel)',
    'validateDailyReasoning(rawReasoning)',
    'validateDailyNativeInput(rawNativeInput)',
    'normalizeDailyReasoning(parsed.reasoning)',
    'normalizeDailyNativeInput(parsed.nativeInput)',
    'saveDailySettings({ model: validated.model })',
    'saveDailySettings({ reasoning: validated.reasoning })',
    'saveDailySettings({ nativeInput: validated.nativeInput })',
    'savedReasoning: normalizeDailyReasoning(dailySettings.reasoning)',
    'defaultReasoning: DEFAULT_DAILY_REASONING',
    'savedNativeInput: normalizeDailyNativeInput(dailySettings.nativeInput)',
    'defaultNativeInput: DEFAULT_DAILY_NATIVE_INPUT',
    'nativeInput: effectiveDailyNativeInput()',
    'reasoningEffort: effectiveDailyReasoningEffort()',
    'env: buildDailyControllerEnv()',
    'OCU_DAILY_MODEL: effectiveDailyModel()',
    'OCU_DAILY_REASONING_EFFORT: effectiveDailyReasoningEffort()',
    'OCU_DAILY_NATIVE_INPUT',
    'await loadDailySettings();',
  ]) {
    assert.ok(main.includes(snippet), `main must include ${snippet}`);
  }
  assert.match(
    main,
    /DAILY_SET_MODEL_CHANNEL, async \(event, rawModel\)[\s\S]{0,1200}controller\.state === 'busy'[\s\S]{0,800}saveDailySettings\(\{ model: validated\.model \}\)[\s\S]{0,700}stopDailyHostForUser\(\)/,
  );
  assert.match(main, /if \(changed && controller\)[\s\S]{0,300}stopDailyHostForUser\(\)/);
  assert.match(
    main,
    /DAILY_SET_REASONING_CHANNEL, async \(event, rawReasoning\)[\s\S]{0,1200}controller\.state === 'busy'[\s\S]{0,600}saveDailySettings\(\{ reasoning: validated\.reasoning \}\)[\s\S]{0,600}stopDailyHostForUser\(\)/,
  );
  assert.match(
    main,
    /async function saveDailySettings\(nextSettings = \{\}\)[\s\S]{0,600}validateDailyModelId\(input\.model\)[\s\S]{0,500}validateDailyReasoning\(input\.reasoning\)[\s\S]{0,600}if \(nextModel\) \{[\s\S]{0,100}payload\.model = nextModel;[\s\S]{0,200}payload\.reasoning = nextReasoning/,
  );
  assert.doesNotMatch(main, /saveDailyReasoningSetting/);
  assert.match(
    main,
    /function envDailyReasoningEffort\(\)[\s\S]{0,300}raw === 'none'[\s\S]{0,100}raw === 'low'[\s\S]{0,100}raw === 'high'[\s\S]{0,100}raw === 'max'/,
  );
  assert.match(
    main,
    /function effectiveDailyReasoningEffort\(\)[\s\S]{0,900}envDailyReasoningEffort\(\)[\s\S]{0,400}return envEffort[\s\S]{0,400}dailySettings\.reasoning/,
  );
  assert.match(
    main,
    /function effectiveDailyReasoning\(\)[\s\S]{0,200}DAILY_REASONING_EFFORT_DISABLED/,
  );
  assert.doesNotMatch(main, /OCU_DAILY_REASONING_EFFORT:\s*'none'/);
});

test('daily observe acceleration setting persists, honors env override, guards busy, and restarts idle host', () => {
  const main = readSource('main.js');
  assert.match(
    main,
    /DAILY_SET_NATIVE_INPUT_CHANNEL, async \(event, rawNativeInput\)[\s\S]{0,1400}controller\.state === 'busy'[\s\S]{0,800}saveDailySettings\(\{ nativeInput: validated\.nativeInput \}\)[\s\S]{0,700}stopDailyHostForUser\(\)/,
  );
  assert.match(
    main,
    /async function saveDailySettings\(nextSettings = \{\}\)[\s\S]{0,1800}validateDailyNativeInput\(input\.nativeInput\)[\s\S]{0,1000}payload\.nativeInput = nextNativeInput/,
  );
  assert.match(
    main,
    /function effectiveDailyNativeInput\(\)[\s\S]{0,400}envDailyNativeInput\(\)[\s\S]{0,400}normalizeDailyNativeInput\(dailySettings\.nativeInput\)/,
  );
  assert.match(
    main,
    /function envDailyNativeInput\(\)[\s\S]{0,500}raw === '1'[\s\S]{0,200}raw === '0'/,
  );
  assert.match(
    main,
    /function buildDailyControllerEnv\(\)[\s\S]{0,900}OCU_DAILY_NATIVE_INPUT = nativeInput \? '1' : '0'/,
  );
  assert.match(
    main,
    /nativeInputEnvOverride = Boolean\([\s\S]{0,200}envDailyNativeInput\(\) !== null && typeof dailyNativeInputOverride !== 'boolean'/,
  );
  assert.match(
    main,
    /hostNativeMode = resolveDailyNativeInputMode\(controllerEnv\)[\s\S]{0,1800}effectiveNativeInput: hostNativeMode\.nativeInput[\s\S]{0,400}nativeInputIncompatible:[\s\S]{0,300}hostNativeMode\.reason === 'pinned-window'[\s\S]{0,100}hostNativeMode\.reason === 'realtime'/,
  );
  assert.match(
    main,
    /nativeInputFramePushUpgraded: Boolean\([\s\S]{0,180}hostNativeMode\.nativeInput && rawFramePush === 'off'/,
  );
});

test('daily app shortcuts persist as structured launch rules, preserve other settings, and compose instructions', () => {
  const main = readSource('main.js');
  for (const snippet of [
    'skydive:daily:set-app-shortcuts',
    'MAX_DAILY_APP_SHORTCUTS',
    'MAX_DAILY_INSTRUCTIONS_CHARS',
    'validateDailyAppShortcuts(rawAppShortcuts)',
    'normalizeDailyAppShortcuts(parsed.appShortcuts)',
    'normalizeDailyAppShortcuts(dailySettings.appShortcuts)',
    'saveDailySettings({ appShortcuts: validated.appShortcuts })',
    'payload.appShortcuts = nextAppShortcuts;',
    'appShortcuts: savedAppShortcuts',
    'appShortcutLimits: {',
    'composeDailyInstructions(baseInstructions, savedAppShortcuts)',
    'composeDailyInstructions(baseInstructions, validated.appShortcuts)',
    'await stopDailyHostForUser();',
  ]) {
    assert.ok(main.includes(snippet), `main must include ${snippet}`);
  }
  assert.match(
    main,
    /DAILY_SET_APP_SHORTCUTS_CHANNEL, async \(event, rawAppShortcuts\)[\s\S]{0,400}senderFrame !== mainWindow\.webContents\.mainFrame[\s\S]{0,1200}controller\.state === 'busy'[\s\S]{0,800}composeDailyInstructions\(baseInstructions, validated\.appShortcuts\)[\s\S]{0,800}saveDailySettings\(\{ appShortcuts: validated\.appShortcuts \}\)[\s\S]{0,700}stopDailyHostForUser\(\)/,
  );
  assert.match(
    main,
    /async function saveDailySettings\(nextSettings = \{\}\)[\s\S]{0,2200}nextAppShortcuts = normalizeDailyAppShortcuts\(dailySettings\.appShortcuts\)[\s\S]{0,2000}validateDailyAppShortcuts\(input\.appShortcuts\)[\s\S]{0,400}payload\.appShortcuts = nextAppShortcuts;/,
  );
  assert.match(
    main,
    /dailySettings = \{[\s\S]{0,400}appShortcuts: nextAppShortcuts,[\s\S]{0,100}\};/,
  );
  assert.match(
    main,
    /function loadDailySettings\(\)[\s\S]{0,900}normalizeDailyAppShortcuts\(parsed\.appShortcuts\)/,
  );
  assert.match(
    main,
    /function buildDailyControllerEnv\(\)[\s\S]{0,1600}composeDailyInstructions\(baseInstructions, savedAppShortcuts\)[\s\S]{0,500}env\.OCU_DAILY_INSTRUCTIONS = composed\.instructions/,
  );
  // Other single-setting saves must not overwrite appShortcuts.
  for (const snippet of [
    'saveDailySettings({ model: validated.model })',
    'saveDailySettings({ reasoning: validated.reasoning })',
    'saveDailySettings({ nativeInput: validated.nativeInput })',
  ]) {
    assert.ok(main.includes(snippet), `main must preserve shortcut saves through ${snippet}`);
  }
});

test('preload exposes fixed daily text and voice API methods with preload-side validation', () => {
  const preload = readSource('preload.cjs');
  for (const snippet of [
    'getDailyState()',
    'submitDailyTask(text)',
    'cancelDailyTask()',
    'getDailySettings()',
    'setDailyModel(model)',
    'setDailyReasoning(enabled)',
    'setDailyReasoningLog(enabled)',
    'setDailyNativeInput(enabled)',
    'setDailyAppShortcuts(rules)',
    'startDailyVoice()',
    'stopDailyVoice()',
    'sendDailyVoicePcm(pcmBase64)',
    'reportDailyPlayback(payload)',
    'onDailyEvent(callback)',
    "'skydive:daily:get-state'",
    "'skydive:daily:submit'",
    "'skydive:daily:cancel'",
    "'skydive:daily:event'",
    "'skydive:daily:get-settings'",
    "'skydive:daily:set-model'",
    "'skydive:daily:set-reasoning'",
    "'skydive:daily:set-reasoning-log'",
    "'skydive:daily:set-native-input'",
    "'skydive:daily:set-app-shortcuts'",
    'daily/invalid-reasoning',
    'daily/invalid-reasoning-log',
    'daily/invalid-native-input',
    'daily/invalid-app-shortcuts',
    'DAILY_MAX_APP_SHORTCUTS = 32',
    "'skydive:daily:voice-start'",
    "'skydive:daily:voice-stop'",
    "'skydive:daily:voice-pcm'",
    "'skydive:daily:playback'",
    'DAILY_MAX_TASK_RUNES = 8000',
    'DAILY_MAX_AUDIO_INPUT_BYTES = 64 * 1024',
    'DAILY_MAX_PLAYED_AUDIO_MS',
    'validateDailyTaskInput(text)',
    'validateVoicePcmBase64(pcmBase64)',
    'validatePlaybackPayload(payload)',
    "return Promise.resolve({ ok: false, error: validated.error });",
  ]) {
    assert.ok(preload.includes(snippet), `preload must include ${snippet}`);
  }
  assert.doesNotMatch(preload, /exposeInMainWorld\(\s*['"][^'"]+['"]\s*,\s*ipcRenderer/);
});

test('preload validates voice PCM and playback payloads before invoking IPC', async () => {
  const preload = readSource('preload.cjs');
  const calls = [];
  let exposed = null;
  let exposedName = '';
  const ipcRenderer = {
    invoke: (channel, ...args) => {
      calls.push({ channel, args });
      return Promise.resolve({ ok: true });
    },
    on: () => {},
    removeListener: () => {},
  };
  const contextBridge = {
    exposeInMainWorld: (name, api) => {
      exposedName = name;
      exposed = api;
    },
  };
  const moduleObject = { exports: {} };
  const load = new Function('require', 'module', 'exports', preload);
  load(
    (id) => (id === 'electron' ? { contextBridge, ipcRenderer } : {}),
    moduleObject,
    moduleObject.exports,
  );
  assert.equal(exposedName, 'skydiveHost');
  assert.ok(exposed);

  assert.deepEqual(await exposed.sendDailyVoicePcm('not-base64'), {
    ok: false,
    error: 'daily/invalid-audio',
  });
  assert.deepEqual(await exposed.sendDailyVoicePcm('AAAA'), {
    ok: false,
    error: 'daily/invalid-audio',
  });
  assert.equal(calls.length, 0);

  const pcm = bytesToBase64(new Uint8Array([0, 0, 1, 0]));
  assert.deepEqual(await exposed.sendDailyVoicePcm(pcm), { ok: true });
  assert.deepEqual(calls.at(-1), { channel: 'skydive:daily:voice-pcm', args: [pcm] });
  const tooLarge = bytesToBase64(new Uint8Array(MAX_DAILY_AUDIO_INPUT_BYTES + 2));
  assert.deepEqual(await exposed.sendDailyVoicePcm(tooLarge), {
    ok: false,
    error: 'daily/audio-too-large',
  });
  assert.equal(calls.length, 1);

  assert.deepEqual(await exposed.reportDailyPlayback({ kind: 'chunk', runId: 'r' }), {
    ok: false,
    error: 'daily/invalid-playback',
  });
  assert.equal(calls.length, 1);
  assert.deepEqual(
    await exposed.reportDailyPlayback({
      kind: 'chunk',
      runId: 'r',
      turnId: 't',
      chunkId: 'c',
      playedAudioMs: 12,
      extra: 'ignored',
    }),
    { ok: true },
  );
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:playback',
    args: [{ kind: 'chunk', runId: 'r', turnId: 't', chunkId: 'c', playedAudioMs: 12 }],
  });
  assert.deepEqual(
    await exposed.reportDailyPlayback({ kind: 'stopped', runId: 'r', turnId: 't', playedAudioMs: 50 }),
    { ok: true },
  );
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:playback',
    args: [{ kind: 'stopped', runId: 'r', turnId: 't', chunkId: '', playedAudioMs: 50 }],
  });

  await exposed.startDailyVoice();
  await exposed.stopDailyVoice();
  assert.equal(calls.at(-2).channel, 'skydive:daily:voice-start');
  assert.equal(calls.at(-1).channel, 'skydive:daily:voice-stop');

  await exposed.getDailySettings();
  assert.deepEqual(calls.at(-1), { channel: 'skydive:daily:get-settings', args: [] });
  assert.deepEqual(await exposed.setDailyModel(' deepseek-v4.1-flash '), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-model',
    args: ['deepseek-v4.1-flash'],
  });
  const beforeInvalid = calls.length;
  assert.deepEqual(await exposed.setDailyModel(''), { ok: false, error: 'daily/invalid-model' });
  assert.deepEqual(await exposed.setDailyModel(null), { ok: false, error: 'daily/invalid-model' });
  assert.equal(calls.length, beforeInvalid);

  assert.deepEqual(await exposed.setDailyReasoning(false), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-reasoning',
    args: [false],
  });
  assert.deepEqual(await exposed.setDailyReasoning(true), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-reasoning',
    args: [true],
  });
  const beforeInvalidReasoning = calls.length;
  assert.deepEqual(await exposed.setDailyReasoning('false'), {
    ok: false,
    error: 'daily/invalid-reasoning',
  });
  assert.deepEqual(await exposed.setDailyReasoning(0), {
    ok: false,
    error: 'daily/invalid-reasoning',
  });
  assert.deepEqual(await exposed.setDailyReasoning(null), {
    ok: false,
    error: 'daily/invalid-reasoning',
  });
  assert.equal(calls.length, beforeInvalidReasoning);

  assert.deepEqual(await exposed.setDailyReasoningLog(true), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-reasoning-log',
    args: [true],
  });
  assert.deepEqual(await exposed.setDailyReasoningLog(false), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-reasoning-log',
    args: [false],
  });
  const beforeInvalidReasoningLog = calls.length;
  for (const invalid of ['true', 1, null, undefined]) {
    assert.deepEqual(await exposed.setDailyReasoningLog(invalid), {
      ok: false,
      error: 'daily/invalid-reasoning-log',
    });
  }
  assert.equal(calls.length, beforeInvalidReasoningLog);

  assert.deepEqual(await exposed.setDailyNativeInput(false), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-native-input',
    args: [false],
  });
  assert.deepEqual(await exposed.setDailyNativeInput(true), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-native-input',
    args: [true],
  });
  const beforeInvalidNativeInput = calls.length;
  assert.deepEqual(await exposed.setDailyNativeInput('false'), {
    ok: false,
    error: 'daily/invalid-native-input',
  });
  assert.deepEqual(await exposed.setDailyNativeInput(0), {
    ok: false,
    error: 'daily/invalid-native-input',
  });
  assert.deepEqual(await exposed.setDailyNativeInput(null), {
    ok: false,
    error: 'daily/invalid-native-input',
  });
  assert.equal(calls.length, beforeInvalidNativeInput);

  const beforeInvalidShortcuts = calls.length;
  assert.deepEqual(await exposed.setDailyAppShortcuts('bad'), {
    ok: false,
    error: 'daily/invalid-app-shortcuts',
  });
  assert.deepEqual(await exposed.setDailyAppShortcuts(null), {
    ok: false,
    error: 'daily/invalid-app-shortcuts',
  });
  assert.deepEqual(
    await exposed.setDailyAppShortcuts(
      Array.from({ length: MAX_DAILY_APP_SHORTCUTS + 1 }, (_, index) => ({
        app: `App${index}`,
        chord: 'ctrl+alt+e',
      })),
    ),
    { ok: false, error: 'daily/invalid-app-shortcuts' },
  );
  assert.equal(calls.length, beforeInvalidShortcuts);
  const shortcutRules = [{ app: 'Everything', chord: 'ctrl+alt+e', note: '' }];
  assert.deepEqual(await exposed.setDailyAppShortcuts(shortcutRules), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-app-shortcuts',
    args: [shortcutRules],
  });
});

test('renderer daily panel hidden by default, uses required IDs, and wires full-duplex voice', () => {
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
    'daily-voice-toggle',
    'daily-voice-status',
    'daily-settings-toggle',
    'daily-settings-panel',
    'daily-settings-close',
    'daily-model-select',
    'daily-model-custom-row',
    'daily-model-custom',
    'daily-model-effective',
    'daily-model-save',
    'daily-reasoning-toggle',
    'daily-reasoning-effective',
    'daily-observe-acceleration-toggle',
    'daily-observe-acceleration-effective',
    'daily-app-shortcuts-list',
    'daily-app-shortcuts-effective',
    'daily-app-shortcuts-saved',
    'daily-app-shortcuts-add',
    'daily-app-shortcuts-reset',
    'daily-app-shortcuts-save',
    'daily-settings-status',
  ]) {
    assert.match(html, new RegExp(`id="${id}"`));
  }
  assert.match(html, /<section id="daily-panel"[\s\S]*?hidden>/);
  assert.match(html, /connect-src 'none'/);
  assert.match(html, /worker-src 'none'/);
  assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)/i);
  assert.match(js, /querySelector\('#daily-panel'\)/);
  assert.match(js, /querySelector\('#daily-task-input'\)/);
  assert.match(js, /querySelector\('#daily-submit'\)/);
  assert.match(js, /querySelector\('#daily-stop'\)/);
  assert.match(js, /querySelector\('#daily-status'\)/);
  assert.match(js, /querySelector\('#daily-result'\)/);
  assert.match(js, /querySelector\('#daily-voice-toggle'\)/);
  assert.match(js, /querySelector\('#daily-voice-status'\)/);
  assert.match(js, /querySelector\('#daily-settings-toggle'\)/);
  assert.match(js, /querySelector\('#daily-settings-panel'\)/);
  assert.match(js, /querySelector\('#daily-model-select'\)/);
  assert.match(js, /querySelector\('#daily-reasoning-toggle'\)/);
  assert.match(js, /querySelector\('#daily-observe-acceleration-toggle'\)/);
  assert.match(js, /getDailySettings\(\)/);
  assert.match(js, /setDailyModel\(model\)/);
  assert.match(js, /setDailyReasoning\(enabled/);
  assert.match(js, /setDailyNativeInput\(/);
  assert.match(js, /openDailySettings\(\)/);
  assert.match(js, /saveDailyModelSelection\(\)/);
  assert.match(js, /saveDailyReasoningSelection\(/);
  assert.match(js, /saveDailyObserveAccelerationSelection\(/);
  assert.match(js, /dailyReasoningToggle\.addEventListener\('change'/);
  assert.match(js, /dailyReasoningToggle\.disabled = !dailyEnabled \|\| dailySettingsPending \|\| busy/);
  assert.match(js, /dailyObserveAccelerationToggle\.addEventListener\('change'/);
  assert.match(
    js,
    /dailyObserveAccelerationToggle\.disabled = !dailyEnabled \|\| dailySettingsPending \|\| busy/,
  );
  assert.match(js, /function renderDailyReasoning\(\)/);
  assert.match(js, /function renderDailyObserveAcceleration\(\)/);
  assert.match(
    js,
    /function renderDailySettings\(\)[\s\S]{0,2600}renderDailyReasoning\(\)[\s\S]{0,200}renderDailyObserveAcceleration\(\)/,
  );
  const reasoningSaveFn = js.slice(
    js.indexOf('async function saveDailyReasoningSelection'),
    js.indexOf('async function saveDailyObserveAccelerationSelection'),
  );
  assert.ok(reasoningSaveFn.length > 0);
  assert.match(reasoningSaveFn, /renderDailyReasoning\(\)/);
  assert.doesNotMatch(reasoningSaveFn, /renderDailySettings\(/);
  assert.match(
    js,
    /dailyObserveAccelerationToggle\.checked = nativeInput;/,
  );
  assert.match(js, /snapshot\.effectiveNativeInput/);
  assert.match(js, /snapshot\.nativeInputIncompatible/);
  const observeSaveFn = js.slice(
    js.indexOf('async function saveDailyObserveAccelerationSelection'),
    js.indexOf('async function initDaily'),
  );
  assert.ok(observeSaveFn.length > 0);
  assert.match(observeSaveFn, /renderDailyObserveAcceleration\(\)/);
  assert.doesNotMatch(observeSaveFn, /renderDailySettings\(/);
  assert.doesNotMatch(observeSaveFn, /dailyModelCustom\.value/);
  assert.match(observeSaveFn, /host\.setDailyNativeInput\(nativeInput === true\)/);
  assert.doesNotMatch(observeSaveFn, /setDailyNativeInput\(observeEnabled/);
  assert.match(observeSaveFn, /dailyState === 'busy'[\s\S]{0,200}任务运行中/);
  assert.match(html, /--reasoning-effort none/);
  assert.match(html, /取决于所用模型与提供方/);
  assert.match(html, /禁用 Observe（仅截图和原生键鼠）/);
  assert.match(html, /id="daily-observe-acceleration-toggle" type="checkbox" checked/);
  assert.match(html, /固定窗口与实时模式不兼容原生输入/);
  assert.match(html, /id="daily-app-shortcuts-list"/);
  assert.match(html, /id="daily-app-shortcuts-add"[^>]*>添加规则/);
  assert.match(html, /id="daily-app-shortcuts-reset"[^>]*>放弃未保存修改/);
  assert.match(html, /id="daily-app-shortcuts-save"[^>]*>保存快捷启动规则/);
  assert.match(html, /id="daily-app-shortcuts-saved"[^>]*>/);
  assert.doesNotMatch(html, /id="daily-app-shortcuts-saved"[^>]*role="status"/);
  assert.ok(html.indexOf('id="daily-app-shortcuts-add"') < html.indexOf('id="daily-app-shortcuts-list"'));
  assert.ok(html.indexOf('id="daily-app-shortcuts-save"') < html.indexOf('id="daily-app-shortcuts-list"'));
  assert.match(html, /最多 32 条/);
  assert.match(html, /自定义应用快捷启动请勿使用 Win 修饰键/);
  assert.match(html, /仅接受精确的 win\+r/);
  assert.match(js, /querySelector\('#daily-app-shortcuts-list'\)/);
  assert.match(js, /querySelector\('#daily-app-shortcuts-add'\)/);
  assert.match(js, /querySelector\('#daily-app-shortcuts-reset'\)/);
  assert.match(js, /querySelector\('#daily-app-shortcuts-save'\)/);
  assert.match(js, /querySelector\('#daily-app-shortcuts-saved'\)/);
  assert.match(js, /setDailyAppShortcuts\(rules\)/);
  assert.match(js, /function renderDailyAppShortcuts\(\)/);
  assert.match(js, /function addDailyAppShortcutRow\(\)/);
  assert.match(js, /function removeDailyAppShortcutRow\(index\)/);
  assert.match(js, /function saveDailyAppShortcutsSelection\(\)/);
  assert.match(js, /function syncDailyAppShortcutsDraft\(rules\)/);
  assert.match(js, /function validateDailyAppShortcutsDraftForUi\(\)/);
  assert.match(js, /function applyDailyAppShortcutErrors\(errors\)/);
  assert.match(js, /function resetDailyAppShortcutsDraft\(\)/);
  assert.match(js, /dailyAppShortcutsAdd\.addEventListener\('click'/);
  assert.match(js, /dailyAppShortcutsReset\.addEventListener\('click'/);
  assert.match(js, /dailyAppShortcutsSave\.addEventListener\('click'/);
  assert.match(js, /function dailyShortcutControlsDisabled\(\)/);
  assert.match(js, /!dailyEnabled \|\| !dailySettingsLoaded \|\| dailySettingsPending \|\| dailyState === 'busy'/);
  assert.match(js, /control\.disabled = shortcutsDisabled/);
  assert.match(js, /dailyAppShortcutsAdd\.disabled = shortcutsDisabled/);
  assert.match(js, /dailyAppShortcutsSave\.disabled = shortcutsDisabled/);
  assert.match(js, /dailyAppShortcutsReset\.disabled =[\s\S]{0,120}shortcutsDisabled \|\| !isDailyAppShortcutsDraftDirty\(\)/);
  assert.match(js, /if \(!dailyAppShortcutsDraftLoaded\) \{[\s\S]{0,160}syncDailyAppShortcutsDraft\(snapshot\.appShortcuts\)/);
  assert.match(js, /dailyAppShortcutsDraftLoaded = true/);
  assert.match(js, /function isDailyAppShortcutsDraftDirty\(\)/);
  assert.match(js, /function renderDailyAppShortcutSummaries\(\)/);
  assert.match(js, /function setElementTextIfChanged\(element, text\)/);
  assert.match(js, /setElementTextIfChanged\(elements\.dailyAppShortcutsEffective, statusText\)/);
  assert.match(js, /已保存规则：未知（设置读取失败）/);
  assert.match(js, /设置读取失败，快捷规则暂不可编辑/);
  assert.match(js, /dailySettingsLoadError = 'daily\/settings-read-failed'/);
  assert.match(js, /dailySettingsLoaded = false/);
  assert.match(js, /function focusDailyAppShortcutRowControl\(rowIndex\)/);
  assert.match(js, /role', 'group'/);
  assert.match(js, /remove\.setAttribute\([\s\S]{0,120}aria-label/);
  assert.match(js, /if \(!onlyBlankRow\) \{/);
  assert.match(js, /onlyBlankRow =[\s\S]{0,160}isDailyAppShortcutRowBlank/);
  assert.match(js, /input\.setAttribute\('aria-invalid', 'true'\)/);
  assert.match(js, /input\.removeAttribute\('aria-invalid'\)/);
  assert.match(js, /firstInvalid\.focus\(\)/);
  assert.match(js, /应用名称与启动组合键必须成对填写/);
  assert.match(js, /不能只填备注/);
  assert.match(js, /自定义应用快捷启动请勿使用 Win 修饰键/);
  assert.match(js, /仅精确 win\+r 可作为 Windows Run 回退/);
  assert.match(js, /host\.setDailyAppShortcuts\(rules\)/);
  assert.match(js, /list\.textContent = ''/);
  assert.match(js, /input\.value = value/);
  assert.match(css, /\.daily-app-shortcuts-actions/);
  assert.match(css, /\.daily-app-shortcuts-list/);
  assert.match(css, /\.daily-app-shortcut-row/);
  assert.match(css, /\.daily-app-shortcut-error/);
  assert.match(css, /\.daily-app-shortcut-row input\[aria-invalid="true"\]/);
  assert.match(css, /\.daily-app-shortcut-remove/);
  assert.match(js, /getDailyState\(\)/);
  assert.match(js, /submitDailyTask\(validated\.text\)/);
  assert.match(js, /cancelDailyTask\(\)/);
  assert.match(js, /onDailyEvent\(handleDailyEvent\)/);
  assert.match(js, /validateDailyTaskText\(/);
  assert.match(js, /elements\.dailyPanel\.hidden = false/);
  assert.match(js, /event\.key === 'Enter' && !event\.shiftKey/);
  assert.match(js, /startDailyVoice\(\)/);
  assert.match(js, /stopDailyVoice\(\)/);
  assert.match(js, /navigator\.mediaDevices\.getUserMedia\(\{ audio: true \}\)/);
  assert.match(js, /new AudioContextCtor\(\{ sampleRate: 16000 \}\)/);
  assert.match(js, /createScriptProcessor\(2048, 1, 1\)/);
  assert.match(js, /float32ToPcm16Base64\(channelData\)/);
  assert.match(js, /sendDailyVoicePcm\(pcmBase64\)/);
  assert.match(js, /decodePcm16Base64ToFloat32\(/);
  assert.match(js, /createBufferSource\(\)/);
  assert.match(js, /reportDailyPlayback\(\{/);
  assert.match(js, /'realtime-event'/);
  assert.match(js, /'audio-stop'/);
  assert.match(js, /dailyVoiceToggle\.addEventListener\('click'/);
  assert.match(js, /当前模型支持音轨输入：直接发送麦克风音频/);
  assert.match(js, /当前模型不支持音轨输入，已回退到输入框打字输入/);
  assert.doesNotMatch(js, /AudioWorkletNode|audioWorklet/);
  assert.doesNotMatch(js, /innerHTML|insertAdjacentHTML|document\.write/);
  assert.match(css, /\.daily-panel/);
  assert.match(css, /\.daily-voice-toggle/);
  assert.match(css, /\.daily-voice-status/);
  assert.match(css, /\.daily-settings-panel/);
});

test('daily reasoning sidecar log setting is off by default, busy-guarded, validated and wired to host path', () => {
  const main = readSource('main.js');
  const preload = readSource('preload.cjs');
  const html = readSource('renderer/index.html');
  const js = readSource('renderer/renderer.js');
  const hostMain = fs.readFileSync(
    path.resolve(here, '../../apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go'),
    'utf8',
  );
  const reasoningLog = fs.readFileSync(
    path.resolve(here, '../../apps/OpenComputerUseWindows/internal/agentopenai/reasoning_log.go'),
    'utf8',
  );
  for (const snippet of [
    'skydive:daily:set-reasoning-log',
    'DAILY_SET_REASONING_LOG_CHANNEL',
    'DEFAULT_DAILY_REASONING_LOG',
    'reasoningLog: DEFAULT_DAILY_REASONING_LOG',
    'normalizeDailyReasoningLog(parsed.reasoningLog)',
    'validateDailyReasoningLog(rawReasoningLog)',
    'saveDailySettings({ reasoningLog: validated.reasoningLog })',
    'payload.reasoningLog = nextReasoningLog;',
    'reasoningLog: nextReasoningLog',
    'reasoningLog: effectiveDailyReasoningLog()',
    'savedReasoningLog: normalizeDailyReasoningLog(dailySettings.reasoningLog)',
    'defaultReasoningLog: DEFAULT_DAILY_REASONING_LOG',
    "OCU_DAILY_REASONING_LOG: effectiveDailyReasoningLog() ? '1' : '0'",
    'await loadDailySettings();',
  ]) {
    assert.ok(main.includes(snippet), `main must include ${snippet}`);
  }
  assert.match(
    main,
    /DAILY_SET_REASONING_LOG_CHANNEL, async \(event, rawReasoningLog\)[\s\S]{0,500}senderFrame !== mainWindow\.webContents\.mainFrame[\s\S]{0,400}if \(!DAILY_ENABLED\)[\s\S]{0,1500}controller\.state === 'busy'[\s\S]{0,700}saveDailySettings\(\{ reasoningLog: validated\.reasoningLog \}\)[\s\S]{0,700}stopDailyHostForUser\(\)/,
  );
  assert.match(
    main,
    /async function saveDailySettings\(nextSettings = \{\}\)[\s\S]{0,700}nextReasoningLog = normalizeDailyReasoningLog\(dailySettings\.reasoningLog\)[\s\S]{0,2200}validateDailyReasoningLog\(input\.reasoningLog\)[\s\S]{0,600}payload\.reasoningLog = nextReasoningLog;/,
  );
  assert.match(
    main,
    /function effectiveDailyReasoningLog\(\)[\s\S]{0,200}normalizeDailyReasoningLog\(dailySettings\.reasoningLog\)/,
  );
  assert.match(
    main,
    /function buildDailyControllerEnv\(\)[\s\S]{0,900}OCU_DAILY_REASONING_LOG: effectiveDailyReasoningLog\(\) \? '1' : '0'/,
  );
  assert.match(
    preload,
    /setDailyReasoningLog\(enabled\)[\s\S]{0,200}typeof enabled !== 'boolean'[\s\S]{0,240}daily\/invalid-reasoning-log[\s\S]{0,200}DAILY_SET_REASONING_LOG_CHANNEL, enabled/,
  );
  assert.match(html, /id="daily-reasoning-log-toggle" type="checkbox"\s*\/>/);
  for (const snippet of [
    'daily-reasoning.log',
    ' reasoning_details',
    '默认关闭',
    '敏感调试',
    '256 KiB',
    '5 MiB',
    '--reasoning-effort none',
    'reasoning_content',
  ]) {
    assert.ok(html.includes(snippet), `settings HTML must mention ${snippet}`);
  }
  for (const snippet of [
    "querySelector('#daily-reasoning-log-toggle')",
    "querySelector('#daily-reasoning-log-effective')",
    'function renderDailyReasoningLog()',
    'function saveDailyReasoningLogSelection(enabled)',
    "dailyReasoningLogToggle.addEventListener('change'",
    'host.setDailyReasoningLog(enabled === true)',
    'renderDailyReasoningLog()',
    'daily/invalid-reasoning-log',
  ]) {
    assert.ok(js.includes(snippet), `renderer must include ${snippet}`);
  }
  assert.match(
    js,
    /dailyReasoningLogToggle\.disabled = !dailyEnabled \|\| dailySettingsPending \|\| busy/,
  );
  assert.match(
    js,
    /function renderDailySettings\(\)[\s\S]{0,2600}renderDailyReasoning\(\)[\s\S]{0,200}renderDailyReasoningLog\(\)/,
  );
  const reasoningLogSaveFn = js.slice(
    js.indexOf('async function saveDailyReasoningLogSelection'),
    js.indexOf('async function saveDailyObserveAccelerationSelection'),
  );
  assert.ok(reasoningLogSaveFn.length > 0);
  assert.match(reasoningLogSaveFn, /dailyState === 'busy'[\s\S]{0,250}任务运行中/);
  assert.match(reasoningLogSaveFn, /renderDailyReasoningLog\(\)/);
  assert.doesNotMatch(reasoningLogSaveFn, /renderDailySettings\(/);
  assert.match(hostMain, /flag\.Bool\("reasoning-log"/);
  assert.match(
    hostMain,
    /func reasoningLogPathFromEnv\(enabled bool, reasoningEffort string\) string[\s\S]{0,500}OCU_DAILY_LOG_DIR[\s\S]{0,300}daily-reasoning\.log/,
  );
  assert.match(hostMain, /ReasoningLogPath:\s*reasoningLogPathFromEnv\(/);
  for (const snippet of [
    'maxReasoningLogChunkBytes',
    'maxReasoningLogRequestBytes',
    'maxReasoningLogFileBytes',
    'agentbackend.RedactString(delta, l.credential)',
    'SENSITIVE local debug log',
  ]) {
    assert.ok(reasoningLog.includes(snippet), `reasoning log implementation must include ${snippet}`);
  }
  assert.doesNotMatch(reasoningLog, /ReasoningDetails/);
});

test('renderer preserves the interruption reason through host-exit and control refresh', async () => {
  const { runInNewContext } = await import('node:vm');
  const js = readSource('renderer/renderer.js');
  const code = [js.match(/const DAILY_INTERRUPTION_TEXT = [\s\S]*?\n\}\);/)[0],
    ...['handleDailyEvent', 'updateDailyControls', 'describeDailyInterruption', 'setDailyResult'].map(
      (name) => js.match(new RegExp(`function ${name}\\([\\s\\S]*?\\n\\}`))[0],
    ),
  ].join('\n');
  const noop = () => {};
  const elements = { dailyStatus: {}, dailyResult: { dataset: {} } };
  const ui = { elements, dailyEnabled: true, dailySubmitPending: false, dailyState: 'busy',
    dailyVoiceEpoch: 0, dailyRealtimeActive: () => false, updateDailyVoiceControls: noop,
    detachDailyVoiceCapture: noop, stopAllDailyPlayback: noop, renderDailyCapabilities: noop,
    appendDailyTranscript: noop, truncateText: (text) => text };
  runInNewContext(code, ui);
  for (const [source, reason] of [['stop-pill', '停止浮窗'], ['panel-stop', '面板'],
    ['host-exit', '代理意外退出'], ['teardown', '代理已关闭'], ['constructor', '原因未知']]) {
    ui.handleDailyEvent({ kind: 'task-closed-without-result', source });
    ui.handleDailyEvent({ kind: 'host-exit', code: 0 });
    ui.updateDailyControls();
    assert.equal(ui.dailyState, 'idle');
    assert.equal(elements.dailyResult.dataset.status, 'error');
    assert.ok(elements.dailyResult.textContent.includes(reason));
    assert.match(elements.dailyResult.textContent, /未收到最终结果。无法确认最后一次输入是否已送达/);
    assert.equal(elements.dailyStatus.textContent, elements.dailyResult.textContent);
  }
  ui.handleDailyEvent({ kind: 'result', result: { ok: true, finalAnswer: 'done' } });
  ui.handleDailyEvent({ kind: 'host-exit', code: 0 });
  assert.equal(elements.dailyResult.textContent, 'done');
  assert.equal(elements.dailyResult.dataset.status, 'ok');
  assert.match(js, /dailyInterruptionNotice = '';[\s\S]{0,400}setDailyResult\('', null\)/);
});

test('daily safety guards setting defaults on, validates booleans, and maps opt-out to host arg', () => {
  assert.equal(DEFAULT_DAILY_SAFETY_GUARDS, true);
  assert.deepEqual(validateDailySafetyGuards(true), { ok: true, safetyGuards: true });
  assert.deepEqual(validateDailySafetyGuards(false), { ok: true, safetyGuards: false });
  for (const invalid of ['false', '0', 0, 1, null, undefined, {}, []]) {
    assert.deepEqual(validateDailySafetyGuards(invalid), {
      ok: false,
      error: 'daily/invalid-safety-guards',
    });
  }
  assert.equal(normalizeDailySafetyGuards(true), true);
  assert.equal(normalizeDailySafetyGuards(false), false);
  assert.equal(normalizeDailySafetyGuards(undefined), true);
  assert.equal(normalizeDailySafetyGuards(null), true);
  assert.equal(normalizeDailySafetyGuards('false'), true);
  assert.equal(normalizeDailySafetyGuards(0), true);
  assert.deepEqual(buildHostArgs({}), ['--interactive', '--native-input']);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_SAFETY_GUARDS: '1' }), [
    '--interactive',
    '--native-input',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_SAFETY_GUARDS: '0' }), [
    '--interactive',
    '--native-input',
    '--safety-guards=false',
  ]);
  assert.deepEqual(buildHostArgs({ OCU_DAILY_SAFETY_GUARDS: ' 0 ' }), [
    '--interactive',
    '--native-input',
    '--safety-guards=false',
  ]);
});

test('main persists master safety-guards switch, syncs UI pipe, auto-allows when off, and tears down idle host', () => {
  const main = readSource('main.js');
  for (const snippet of [
    "skydive:daily:set-safety-guards",
    'DAILY_SET_SAFETY_GUARDS_CHANNEL',
    'DEFAULT_DAILY_SAFETY_GUARDS',
    'normalizeDailySafetyGuards(parsed.safetyGuards)',
    'validateDailySafetyGuards(rawSafetyGuards)',
    'saveDailySettings({ safetyGuards: validated.safetyGuards })',
    'payload.safetyGuards = nextSafetyGuards;',
    'safetyGuards: nextSafetyGuards',
    'normalizeDailySafetyGuards(dailySettings.safetyGuards)',
    "OCU_DAILY_SAFETY_GUARDS: effectiveDailySafetyGuards() ? '1' : '0'",
    'safetyGuards: effectiveDailySafetyGuards()',
    'savedSafetyGuards: normalizeDailySafetyGuards(dailySettings.safetyGuards)',
    'defaultSafetyGuards: DEFAULT_DAILY_SAFETY_GUARDS',
    "OCU_DAILY_SAFETY_GUARDS.trim()",
    "raw === '0'",
    "raw === '1'",
    "'ui.setSafetyGuards'",
    'validateUiSetSafetyGuardsResult',
    'syncSafetyGuardsToRuntime',
    'sendUiSafetyGuardsRequest',
    'safetyGuardsRuntimeSynced',
    'function effectiveDailySafetyGuards()',
    'function envDailySafetyGuards()',
  ]) {
    assert.ok(main.includes(snippet), `main must include ${snippet}`);
  }
  assert.match(
    main,
    /DAILY_SET_SAFETY_GUARDS_CHANNEL, async \(event, rawSafetyGuards\)[\s\S]{0,500}senderFrame !== mainWindow\.webContents\.mainFrame[\s\S]{0,500}controller\.state === 'busy'[\s\S]{0,900}saveDailySettings\(\{ safetyGuards: validated\.safetyGuards \}\)[\s\S]{0,700}stopDailyHostForUser\(\)/,
  );
  assert.match(
    main,
    /async function saveDailySettings\(nextSettings = \{\}\)[\s\S]{0,2600}validateDailySafetyGuards\(input\.safetyGuards\)[\s\S]{0,300}payload\.safetyGuards = nextSafetyGuards;/,
  );
  assert.match(
    main,
    /function loadDailySettings\(\)[\s\S]{0,700}envDailySafetyGuards\(\)[\s\S]{0,1200}normalizeDailySafetyGuards\(parsed\.safetyGuards\)/,
  );
  assert.match(
    main,
    /function effectiveDailySafetyGuards\(\)[\s\S]{0,300}if \(!dailySettingsLoaded\)[\s\S]{0,300}envDailySafetyGuards\(\)[\s\S]{0,300}normalizeDailySafetyGuards\(dailySettings\.safetyGuards\)/,
  );
  assert.match(
    main,
    /const safetyGuardsOff = DAILY_ENABLED && !effectiveDailySafetyGuards\(\);[\s\S]{0,1200}if \(safetyGuardsOff\)[\s\S]{0,800}sendUiDecision\(attempt, requestId, 'allow'\)/,
  );
  assert.match(
    main,
    /function handleUiConfirm\(attempt, params\)[\s\S]{0,2500}const safetyGuardsOff = DAILY_ENABLED && !effectiveDailySafetyGuards\(\);[\s\S]{0,900}if \(safetyGuardsOff\)[\s\S]{0,200}sendUiDecision\(attempt, requestId, 'allow'\)/,
  );
  assert.match(
    main,
    /handleRoleConnected\(role\)[\s\S]{0,1200}requestThinkingSummarySync\(\)[\s\S]{0,400}syncSafetyGuardsToRuntime\(\)/,
  );
  assert.match(
    main,
    /app\.whenReady\(\)\.then\(async \(\) => \{[\s\S]{0,200}await loadDailySettings\(\);[\s\S]{0,2500}startRuntimeBridge\(\)/,
  );
});

test('preload validates setDailySafetyGuards boolean before invoking IPC', async () => {
  const preload = readSource('preload.cjs');
  const calls = [];
  let exposed = null;
  const ipcRenderer = {
    invoke: (channel, ...args) => {
      calls.push({ channel, args });
      return Promise.resolve({ ok: true });
    },
    on: () => {},
    removeListener: () => {},
  };
  const contextBridge = {
    exposeInMainWorld: (_name, api) => {
      exposed = api;
    },
  };
  const moduleObject = { exports: {} };
  const load = new Function('require', 'module', 'exports', preload);
  load(
    (id) => (id === 'electron' ? { contextBridge, ipcRenderer } : {}),
    moduleObject,
    moduleObject.exports,
  );
  assert.ok(exposed && typeof exposed.setDailySafetyGuards === 'function');
  assert.deepEqual(await exposed.setDailySafetyGuards(false), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-safety-guards',
    args: [false],
  });
  assert.deepEqual(await exposed.setDailySafetyGuards(true), { ok: true });
  assert.deepEqual(calls.at(-1), {
    channel: 'skydive:daily:set-safety-guards',
    args: [true],
  });
  const beforeInvalid = calls.length;
  for (const invalid of ['false', 0, 1, null, undefined, {}]) {
    assert.deepEqual(await exposed.setDailySafetyGuards(invalid), {
      ok: false,
      error: 'daily/invalid-safety-guards',
    });
  }
  assert.equal(calls.length, beforeInvalid);
});

test('renderer exposes safety-guards master switch with warning, status, busy guard and wiring', () => {
  const html = readSource('renderer/index.html');
  const js = readSource('renderer/renderer.js');
  assert.match(html, /id="daily-safety-guards-toggle" type="checkbox" checked/);
  assert.match(html, /id="daily-safety-guards-effective"/);
  for (const snippet of [
    '采集授权',
    '受保护目标确认',
    '密码字段拒绝',
    'UIPI/管理员完整性拦截',
    '提权拒绝',
    '动作循环守卫',
    '新鲜度（freshness）校验',
    '关闭仅用于明确知晓风险的本地调试',
    '默认必须保持开启',
  ]) {
    assert.ok(html.includes(snippet), `safety guards warning must mention ${snippet}`);
  }
  for (const snippet of [
    "querySelector('#daily-safety-guards-toggle')",
    "querySelector('#daily-safety-guards-effective')",
    'function renderDailySafetyGuards()',
    'function saveDailySafetyGuardsSelection(enabled)',
    "dailySafetyGuardsToggle.addEventListener('change'",
    "dailySafetyGuardsToggle.disabled = !dailyEnabled || dailySettingsPending || busy",
    'host.setDailySafetyGuards(enabled === true)',
    'renderDailySafetyGuards()',
    'daily/invalid-safety-guards',
    'snapshot.safetyGuards !== false',
  ]) {
    assert.ok(js.includes(snippet), `renderer must include ${snippet}`);
  }
  const saveFn = js.slice(
    js.indexOf('async function saveDailySafetyGuardsSelection'),
    js.indexOf('async function initDaily'),
  );
  assert.ok(saveFn.length > 0);
  assert.match(saveFn, /dailyState === 'busy'[\s\S]{0,250}任务运行中/);
  assert.doesNotMatch(saveFn, /renderDailySettings\(/);
});

test('launcher reads saved safetyGuards and passes runtime/Electron guard env', () => {
  const launcher = fs.readFileSync(path.resolve(here, '../skydive-daily.mjs'), 'utf8');
  for (const snippet of [
    "const DAILY_SETTINGS_DIR_NAME = 'skydive-electron-reference-host'",
    "const DAILY_SETTINGS_FILE_NAME = 'daily-settings.json'",
    'function defaultAppDataDir()',
    "const env = process.env.APPDATA",
    "path.join(os.homedir(), 'AppData', 'Roaming')",
    'function resolveSafetyGuardsEnabled()',
    'parsed.safetyGuards === false',
    'safetyGuards: resolveSafetyGuardsEnabled()',
    "OCU_SAFETY_GUARDS: config.safetyGuards ? '1' : '0'",
    "OCU_DAILY_SAFETY_GUARDS: config.safetyGuards ? '1' : '0'",
    'Safety guards are DISABLED',
  ]) {
    assert.ok(launcher.includes(snippet), `launcher must include ${snippet}`);
  }
});

test('host main wires --safety-guards default-on flag into backend and provider configs', () => {
  const hostMain = fs.readFileSync(
    path.resolve(here, '../../apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go'),
    'utf8',
  );
  assert.match(hostMain, /flag\.Bool\("safety-guards", true/);
  assert.match(hostMain, /DisableSafetyGuards:\s*!\*safetyGuards/);
  assert.match(
    hostMain,
    /agentopenai\.Config\{[\s\S]{0,300}DisableSafetyGuards:\s*!\*safetyGuards/,
  );
  assert.match(
    hostMain,
    /agentbackend\.Options\{[\s\S]{0,800}DisableSafetyGuards:\s*!\*safetyGuards/,
  );
});
