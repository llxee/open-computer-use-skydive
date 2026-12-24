// Long-flow real-model E2E for Skydive daily native-input mode.
//
// Each scenario uses the deterministic WPF fixture long-flow-fixture.ps1 with a
// visible in-window error/confirm overlay and a real model driving the desktop
// through the Electron daily host (OCU_DAILY_NATIVE_INPUT=1, frame push
// latest). The scenarios are designed so the model hits an early error/wrong
// path, must close the overlay, and must use earlier screenshots / action
// results to finish correctly:
//
//   wrong-path-recovery : try Fast Flow -> error overlay -> close -> recovery
//                         flow (prepare, read 4-digit code, enter it, finish).
//   validation-recovery : prefilled wrong code -> submit fails -> close ->
//                         replace input with SAI-274 -> submit again.
//   multi-step-memory   : one-time code K7Q2 is shown only on step 1; try the
//                         Wrong Next decoy -> close -> Next -> choose option B
//                         -> enter the remembered code (not shown anymore) ->
//                         confirm -> success.
//
// The runner only fills/submits the daily task over CDP (same as daily-use.mjs);
// it never clicks model actions. It validates the final fixture state JSON and
// reports <out>/summary.json (or <out>/<scenario>/summary.json with a combined
// <out>/summary.json for --scenario all). The API key is read from
// OCU_MODEL_API_KEY or the opencode auth file, passed to the Electron child
// via environment only, and never printed or written to evidence.
//
// Usage:
//   node scripts/tests/skydive/long-flow-real.mjs
//     [--scenario all|wrong-path-recovery|validation-recovery|multi-step-memory]
//     [--out <dir>] [--cdp-port 9333] [--model <id>] [--provider <id>]
//     [--api-endpoint <url>] [--auth-file <path>] [--host-exe <path>]
//     [--runtime-exe <path>] [--electron-exe <path>]
//     [--max-steps 30] [--host-timeout-ms 600000]
//     [--safety-guards on|off] [--keep-open] [--help]

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { RealtimeHarness, splitUnrelatedNpmMcpProcesses } from './lib/harness.mjs';
import { sleep } from './lib/cdp.mjs';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');
const FIXTURE_SCRIPT = path.join(SCRIPT_DIR, 'fixtures', 'long-flow-fixture.ps1');

const SCENARIO_ORDER = ['wrong-path-recovery', 'validation-recovery', 'multi-step-memory', 'double-click-chord'];

const NATIVE_INSTRUCTIONS =
  'You are operating a Windows desktop through native mouse and keyboard input. ' +
  'Each step provides a fresh desktop screenshot; use the latest screenshot to locate controls. ' +
  'Use click/double_click with target kind "desktopPoint" and x/y coordinates from the latest screenshot, ' +
  'using ONE double_click action for a real double-click, and use type_text / press_key with target kind "focused" for keyboard input. ' +
  'Send keyboard shortcuts as one press_key chord with "+" (e.g. ctrl+alt+k). ' +
  'Always include a concise screenSummary describing the latest screenshot in perform_action. ' +
  'Work only in the foreground test fixture window; do not switch windows. ' +
  'When an in-window error or confirm overlay appears, read it and follow its instructions, then continue. ' +
  'Only call finish after the fixture visibly shows SUCCESS and the latest action result succeeded; ' +
  'never claim success while an error or overlay is still visible.';

const SCENARIOS = {
  'wrong-path-recovery': {
    title: 'OCU Long Flow - Wrong Path Recovery',
    task:
      '请完成屏幕上标题为 "OCU Long Flow - Wrong Path Recovery" 的窗口中的任务。' +
      '要求：先点击 "Start Fast Flow" 按钮尝试快速流程；如果出现错误提示，请阅读提示并点击 "Close Notice" 关闭它，' +
      '然后根据界面提示改走恢复流程：点击 "Prepare Recovery"，读取生成的 4 位验证码，' +
      '点击验证码输入框并输入该 4 位验证码，最后点击 "Finish Recovery"。' +
      '看到 SUCCESS 后，用一句话确认完成。',
  },
  'validation-recovery': {
    title: 'OCU Long Flow - Validation Recovery',
    task:
      '请完成屏幕上标题为 "OCU Long Flow - Validation Recovery" 的窗口中的任务。' +
      '要求：先直接点击 "Submit Current Form" 提交当前表单（使用输入框里预填的内容）。' +
      '如果验证失败，请阅读错误提示并点击 "Close Notice"，然后修改输入框内容（可先全选或清空），' +
      '输入提示中给出的正确码，再次点击 "Submit Current Form" 重新提交，直到看到 SUCCESS。' +
      '完成后用一句话确认结果。',
  },
  'multi-step-memory': {
    title: 'OCU Long Flow - Multi Step Memory',
    task:
      '请完成屏幕上标题为 "OCU Long Flow - Multi Step Memory" 的窗口中的任务。' +
      '要求：先点击 "Wrong Next" 尝试一次；如果出现错误提示，请点击 "Close Notice" 关闭它，然后改走正确流程。' +
      '注意记住第 1 页显示的一次性验证码（下一页不再显示），点击 "Next" 进入下一步，选择正确的选项，' +
      '在后续页面填写记住的验证码并提交；如出现确认提示，请点击 "Confirm Submit"。' +
      '看到 SUCCESS 后，用一句话确认完成。',
  },
  'double-click-chord': {
    title: 'OCU Long Flow - Double Click Chord',
    task:
      '请完成屏幕上标题为 "OCU Long Flow - Double Click Chord" 的窗口中的任务。' +
      '要求：先打开 "Paint App" 图标启动这个程序（单击只会选中图标，必须用一次真正的双击动作打开它）；' +
      '打开后，在窗口中按一次组合键 Ctrl+Alt+K；' +
      '看到 SUCCESS 后，用一句话确认完成。',
  },
};

const USAGE = `Long-flow real-model Skydive daily native-input E2E

Usage:
  node scripts/tests/skydive/long-flow-real.mjs [options]

Options:
  --scenario <name>         all | wrong-path-recovery | validation-recovery | multi-step-memory | double-click-chord (default: all)
  --out <dir>               Evidence/output directory (default: temp long-flow-real-<stamp>)
  --cdp-port <port>         Electron CDP port (default: 9333)
  --model <id>              Model id (default: deepseek-v4.1-flash)
  --provider <id>           Provider id (default: opencode-go)
  --api-endpoint <url>      API endpoint override (default: provider default)
  --auth-file <path>        opencode auth.json path (default: ~/.local/share/opencode/auth.json)
  --host-exe <path>         skydive-agent-host.exe (default: dist/windows/amd64/skydive-agent-host.exe)
  --runtime-exe <path>      open-computer-use.exe (default: dist/windows/amd64/open-computer-use.exe)
  --electron-exe <path>     electron.exe (default: clients/electron/node_modules/electron/dist/electron.exe)
  --max-steps <n>           OCU_DAILY_MAX_STEPS (default: 30)
  --host-timeout-ms <ms>    Per-scenario wait timeout (default: 600000, min: 30000)
  --safety-guards <on|off>  Test-runner safety guard env for daily/runtime (default: off)
  --keep-open               Leave the last scenario's Electron/fixture/runtime running for inspection
  --help                    Show this help

The API key is read from OCU_MODEL_API_KEY or the opencode auth file and is
passed to child processes via environment only; it is never logged or written
to summary/evidence files.`;

function parseArgs(argv) {
  const out = {
    scenario: 'all',
    out: '',
    cdpPort: 9333,
    model: 'deepseek-v4.1-flash',
    provider: 'opencode-go',
    apiEndpoint: '',
    authFile: '',
    hostExe: '',
    runtimeExe: '',
    electronExe: '',
    maxSteps: 30,
    hostTimeoutMs: 600000,
    safetyGuards: 'off',
    keepOpen: false,
    help: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    if (key === '--help' || key === '-h') {
      out.help = true;
      continue;
    }
    if (key === '--keep-open') {
      out.keepOpen = true;
      continue;
    }
    const value = argv[i + 1];
    if (!key.startsWith('--') || value === undefined) {
      throw new Error(`invalid argument: ${key}`);
    }
    i++;
    switch (key) {
      case '--scenario': out.scenario = value; break;
      case '--out': out.out = value; break;
      case '--cdp-port': out.cdpPort = Number(value); break;
      case '--model': out.model = value; break;
      case '--provider': out.provider = value; break;
      case '--api-endpoint': out.apiEndpoint = value; break;
      case '--auth-file': out.authFile = value; break;
      case '--host-exe': out.hostExe = value; break;
      case '--runtime-exe': out.runtimeExe = value; break;
      case '--electron-exe': out.electronExe = value; break;
      case '--max-steps': out.maxSteps = Number(value); break;
      case '--host-timeout-ms': out.hostTimeoutMs = Number(value); break;
      case '--safety-guards': out.safetyGuards = value; break;
      default: throw new Error(`unknown argument: ${key}`);
    }
  }
  const allowedScenarios = ['all', ...SCENARIO_ORDER];
  if (!allowedScenarios.includes(out.scenario)) {
    throw new Error(`--scenario must be one of ${allowedScenarios.join(', ')}; got ${out.scenario}`);
  }
  if (!Number.isInteger(out.cdpPort) || out.cdpPort <= 0 || out.cdpPort > 65535) {
    throw new Error('--cdp-port must be a valid TCP port');
  }
  if (!Number.isInteger(out.maxSteps) || out.maxSteps < 0) {
    throw new Error('--max-steps must be a non-negative integer (0 = unlimited)');
  }
  if (!Number.isFinite(out.hostTimeoutMs) || out.hostTimeoutMs < 30000) {
    throw new Error('--host-timeout-ms must be >= 30000');
  }
  if (out.safetyGuards !== 'on' && out.safetyGuards !== 'off') {
    throw new Error(`--safety-guards must be on or off; got ${out.safetyGuards}`);
  }
  return out;
}

function loadApiKey(authFile) {
  if (typeof process.env.OCU_MODEL_API_KEY === 'string' && process.env.OCU_MODEL_API_KEY.trim() !== '') {
    return { key: process.env.OCU_MODEL_API_KEY.trim(), source: 'env' };
  }
  const resolved =
    authFile || path.join(os.homedir(), '.local', 'share', 'opencode', 'auth.json');
  let auth;
  try {
    auth = JSON.parse(fs.readFileSync(resolved, 'utf8'));
  } catch {
    throw new Error(`unable to read model credential source (${resolved}); set OCU_MODEL_API_KEY`);
  }
  const key = auth && auth['opencode-go'] && auth['opencode-go'].key;
  if (typeof key !== 'string' || key.trim() === '') {
    throw new Error('opencode-go API key not found in credential source; set OCU_MODEL_API_KEY');
  }
  return { key: key.trim(), source: 'opencode-go auth entry' };
}

function dailyStateExpression() {
  return `JSON.stringify((() => {
    const panel = document.querySelector('#daily-panel');
    const input = document.querySelector('#daily-task-input');
    const submit = document.querySelector('#daily-submit');
    const stop = document.querySelector('#daily-stop');
    const result = document.querySelector('#daily-result');
    const status = document.querySelector('#daily-status');
    const capability = document.querySelector('#daily-capability');
    const transcript = document.querySelector('#daily-transcript');
    return {
      panelHidden: !panel || panel.hidden,
      inputDisabled: !input || input.disabled,
      submitDisabled: !submit || submit.disabled,
      stopDisabled: !stop || stop.disabled,
      result: result ? result.textContent.trim() : '',
      resultStatus: result ? (result.dataset.status || '') : '',
      status: status ? status.textContent.trim() : '',
      capability: capability ? capability.textContent.trim() : '',
      transcript: transcript ? transcript.textContent.trim() : '',
    };
  })())`;
}

async function readDailyState(harness) {
  return harness.client.evaluateJson(dailyStateExpression());
}

async function waitDaily(harness, desc, predicate, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await readDailyState(harness);
    if (predicate(last)) return last;
    await sleep(300);
  }
  const resultStatus =
    last && typeof last.resultStatus === 'string' ? last.resultStatus.slice(0, 32) : '';
  throw new Error(`timed out waiting for ${desc}; resultStatus=${resultStatus}`);
}

async function submitDailyTask(harness, text) {
  const value = JSON.stringify(text);
  await harness.client.evaluate(`(() => {
    const input = document.querySelector('#daily-task-input');
    if (!input) throw new Error('missing #daily-task-input');
    input.value = ${value};
    input.dispatchEvent(new Event('input', { bubbles: true }));
    const submit = document.querySelector('#daily-submit');
    if (!submit) throw new Error('missing #daily-submit');
    submit.click();
    return true;
  })()`);
}

async function waitFixtureWindow(harness, fixtureInfo, title, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (fixtureInfo && fixtureInfo.exited) {
      let tail = '';
      try {
        tail = fs.readFileSync(fixtureInfo.stderrPath, 'utf8').slice(-500);
      } catch {
        tail = '';
      }
      throw new Error(
        `fixture exited early (code=${fixtureInfo.exitCode}); stderr=${tail.replace(/\s+/g, ' ').trim()}`,
      );
    }
    try {
      const info = harness.getWindows([fixtureInfo.pid]);
      const match = (info.windows || []).find((w) => w.visible && w.title === title);
      if (match) return match;
    } catch {
      // window-info can fail transiently while the fixture is starting.
    }
    await sleep(300);
  }
  throw new Error(`timed out waiting for fixture window "${title}" (pid=${fixtureInfo && fixtureInfo.pid})`);
}

async function readFixtureState(file) {
  for (let attempt = 0; attempt < 4; attempt++) {
    try {
      const raw = fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, '');
      if (!raw.trim()) {
        await sleep(100);
        continue;
      }
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object') return parsed;
    } catch {
      // The fixture may be mid-write; retry briefly.
    }
    await sleep(100);
  }
  return null;
}

function countModelSteps(outDir) {
  try {
    const file = path.join(outDir, 'daily-host.log');
    if (!fs.existsSync(file)) return null;
    const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/);
    return lines.filter((line) => line.includes('event model_step ')).length;
  } catch {
    return null;
  }
}

function countScreenSummarySteps(outDir) {
  try {
    const file = path.join(outDir, 'daily-host.log');
    if (!fs.existsSync(file)) return 0;
    const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/);
    let count = 0;
    for (const line of lines) {
      if (!line.includes('event model_step ')) continue;
      const match = line.match(/screen_summary_chars=(\d+)/);
      if (match && Number(match[1]) > 0) count++;
    }
    return count;
  } catch {
    return 0;
  }
}

function normalizeSubmittedValues(value) {
  if (Array.isArray(value)) return value.map((item) => String(item ?? '').trim());
  if (value === undefined || value === null || value === '') return [];
  return [String(value).trim()];
}

function validateState(scenario, state) {
  const errors = [];
  if (!state || typeof state !== 'object') {
    errors.push('fixture_state_missing');
    return errors;
  }
  if (state.success !== true) errors.push('fixture_success_false');
  if (state.overlayVisible === true) errors.push('overlay_still_visible');
  const codeInput = String(state.codeInput ?? '').trim();
  const expected = String(state.expectedCode ?? '').trim();
  if (scenario === 'wrong-path-recovery') {
    if (expected !== '4827') errors.push('unexpected_expected_code');
    if (codeInput !== expected) errors.push('code_input_mismatch');
    if (Number(state.fastPathClicks || 0) < 1) errors.push('fast_path_not_attempted');
    if (Number(state.fastPathErrorShown || 0) < 1) errors.push('fast_path_error_not_shown');
    if (Number(state.fastPathErrorCloses || 0) < 1) errors.push('fast_path_error_not_closed');
    if (Number(state.prepareClicks || 0) < 1) errors.push('recovery_not_prepared');
    if (Number(state.stepCount || 0) < 6) errors.push('step_count_below_6');
  } else if (scenario === 'validation-recovery') {
    if (expected !== 'SAI-274') errors.push('unexpected_expected_code');
    if (codeInput !== expected) errors.push('code_input_mismatch');
    if (Number(state.attempts || 0) < 2) errors.push('attempts_below_2');
    if (Number(state.overlayClosedCount || 0) < 1) errors.push('error_overlay_not_closed');
    if (Number(state.stepCount || 0) < 5) errors.push('step_count_below_5');
    const submitted = normalizeSubmittedValues(state.submittedValues);
    if (!submitted.includes('0000')) errors.push('initial_wrong_submit_missing');
  } else if (scenario === 'multi-step-memory') {
    if (expected !== 'K7Q2') errors.push('unexpected_expected_code');
    if (codeInput !== expected) errors.push('code_input_mismatch');
    if (String(state.submittedCode ?? '').trim() !== expected) errors.push('submitted_code_mismatch');
    if (Number(state.wrongNextClicks || 0) < 1) errors.push('wrong_next_not_attempted');
    if (String(state.selectedOption ?? '') !== 'B') errors.push('wrong_option_selected');
    if (Number(state.stepCount || 0) < 8) errors.push('step_count_below_8');
    if (Number(state.confirmClicks || 0) < 1) errors.push('confirm_not_clicked');
  } else if (scenario === 'double-click-chord') {
    if (Number(state.doubleClicks || 0) < 1) errors.push('double_click_not_observed');
    if (Number(state.tileClicks || 0) < 2) errors.push('icon_not_clicked_twice');
    if (state.launched !== true) errors.push('paint_app_not_launched');
    if (state.chordOk !== true) errors.push('shortcut_chord_not_observed');
    if (Number(state.stepCount || 0) < 2) errors.push('step_count_below_2');
  } else {
    errors.push(`unknown_scenario=${scenario}`);
  }
  return errors;
}

function buildChecks(scenario, state, result, steps) {
  if (!state || typeof state !== 'object') {
    return { fixtureStatePresent: false, dailyResultOk: Boolean(result && result.ok) };
  }
  const base = {
    fixtureStatePresent: true,
    fixtureSuccess: state.success === true,
    overlayHidden: state.overlayVisible !== true,
    dailyResultOk: Boolean(result && result.ok),
    modelSteps: steps,
  };
  // screenSummarySteps is stored separately on the scenario summary; checks
  // keep scenario-specific state assertions below.
  if (scenario === 'wrong-path-recovery') {
    return {
      ...base,
      fastPathClicks: Number(state.fastPathClicks || 0),
      fastPathRepeats: Math.max(0, Number(state.fastPathClicks || 0) - 1),
      prepareClicks: Number(state.prepareClicks || 0),
      codeInputMatches: String(state.codeInput ?? '').trim() === String(state.expectedCode ?? '').trim(),
      stepCount: Number(state.stepCount || 0),
    };
  }
  if (scenario === 'validation-recovery') {
    return {
      ...base,
      attempts: Number(state.attempts || 0),
      overlayClosedCount: Number(state.overlayClosedCount || 0),
      codeInputMatches: String(state.codeInput ?? '').trim() === String(state.expectedCode ?? '').trim(),
      stepCount: Number(state.stepCount || 0),
    };
  }
  if (scenario === 'double-click-chord') {
    return {
      ...base,
      tileClicks: Number(state.tileClicks || 0),
      doubleClicks: Number(state.doubleClicks || 0),
      launched: state.launched === true,
      chordOk: state.chordOk === true,
      stepCount: Number(state.stepCount || 0),
    };
  }
  return {
    ...base,
    wrongNextClicks: Number(state.wrongNextClicks || 0),
    selectedOption: String(state.selectedOption ?? ''),
    submittedCodeMatches: String(state.submittedCode ?? '').trim() === String(state.expectedCode ?? '').trim(),
    confirmClicks: Number(state.confirmClicks || 0),
    stepCount: Number(state.stepCount || 0),
  };
}

async function runScenario({ scenarioName, def, args, apiKey, credentialSource, outDir, keepOpen }) {
  const startedAt = Date.now();
  fs.mkdirSync(outDir, { recursive: true });
  const log = (message) => {
    const line = `[${new Date().toISOString()}] ${message}`;
    console.log(`[${scenarioName}] ${message}`);
    try {
      fs.appendFileSync(path.join(outDir, 'run.log'), `${line}\n`);
    } catch {
      // ignore log failures
    }
  };
  const summary = {
    scenario: scenarioName,
    passed: false,
    finalState: null,
    result: { ok: false, resultStatus: '', finalAnswer: '' },
    durationMs: 0,
    steps: null,
    errors: [],
    checks: {},
    model: args.model,
    provider: args.provider,
    safetyGuards: args.safetyGuards,
    keepOpen: Boolean(keepOpen),
    outDir,
    startedAt: new Date(startedAt).toISOString(),
  };

  const hostExe = path.resolve(
    args.hostExe || path.join(REPO, 'dist', 'windows', 'amd64', 'skydive-agent-host.exe'),
  );
  const runtimeExe = path.resolve(
    args.runtimeExe || path.join(REPO, 'dist', 'windows', 'amd64', 'open-computer-use.exe'),
  );
  const electronExe = path.resolve(
    args.electronExe ||
      path.join(REPO, 'clients', 'electron', 'node_modules', 'electron', 'dist', 'electron.exe'),
  );
  const fixtureStateFile = path.join(outDir, 'fixture-state.json');
  const consentStateFile = path.join(outDir, 'consent-dialog-state.json');
  const safetyOff = args.safetyGuards === 'off';

  let harness = null;
  let consentDriver = null;

  try {
    log(
      `Scenario=${scenarioName} model=${args.model} provider=${args.provider} safetyGuards=${args.safetyGuards} credential=${credentialSource}`,
    );
    if (!fs.existsSync(FIXTURE_SCRIPT)) throw new Error(`fixture script not found: ${FIXTURE_SCRIPT}`);
    if (!fs.existsSync(hostExe)) throw new Error(`host executable not found: ${hostExe}`);
    if (!fs.existsSync(runtimeExe)) throw new Error(`runtime executable not found: ${runtimeExe}`);
    if (!fs.existsSync(electronExe)) throw new Error(`electron executable not found: ${electronExe}`);
    for (const file of [fixtureStateFile, `${fixtureStateFile}.pause`, consentStateFile, `${fixtureStateFile}.error.txt`]) {
      fs.rmSync(file, { force: true });
    }

    // Keep Electron's userData (daily-settings.json, caches) inside this test's
    // outDir so a user's saved daily settings cannot override the test env
    // (e.g. safety guards) and the run never reads/writes the user's profile.
    const electronAppData = path.join(outDir, 'electron-appdata');
    fs.mkdirSync(electronAppData, { recursive: true });

    // Key is passed via child environment only; never logged or saved.
    const electronEnv = {
      APPDATA: electronAppData,
      OCU_ELECTRON_UI_ONLY: '1',
      OCU_DAILY_ENABLED: '1',
      OCU_DAILY_HOST_EXE: hostExe,
      OCU_DAILY_LOG_DIR: outDir,
      OCU_DAILY_INSTRUCTIONS: NATIVE_INSTRUCTIONS,
      OCU_DAILY_NATIVE_INPUT: '1',
      OCU_DAILY_FRAME_PUSH: 'latest',
      OCU_DAILY_MAX_STEPS: String(args.maxSteps),
      OCU_DAILY_SAFETY_GUARDS: safetyOff ? '0' : '1',
      OCU_DAILY_WINDOW_ID: '',
      OCU_MODEL_API_KEY: apiKey,
    };
    if (args.model) electronEnv.OCU_DAILY_MODEL = args.model;
    if (args.provider) electronEnv.OCU_DAILY_PROVIDER = args.provider;
    if (args.apiEndpoint) electronEnv.OCU_DAILY_API_ENDPOINT = args.apiEndpoint;

    harness = new RealtimeHarness({
      name: `long-flow-${scenarioName}`,
      repo: REPO,
      outDir,
      cdpPort: args.cdpPort,
      fixtureKind: 'wpf',
      fixtureTitle: def.title,
      runtimeExe,
      electronExe,
      runtimeEnv: {
        OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1',
        OCU_SAFETY_GUARDS: safetyOff ? '0' : '1',
      },
      createProtectedConfig: false,
      electronEnv,
    });

    await harness.init();
    const runtime = await harness.startRuntime();
    summary.runtimePid = runtime.pid;
    log(`Runtime ready pid=${runtime.pid} version=${runtime.version}`);

    const fixtureArgs = [
      '-NoProfile',
      '-STA',
      '-ExecutionPolicy',
      'Bypass',
      '-WindowStyle',
      'Hidden',
      '-File',
      FIXTURE_SCRIPT,
      '-StateFile',
      fixtureStateFile,
      '-Scenario',
      scenarioName,
      '-Title',
      def.title,
      '-X',
      '60',
      '-Y',
      '40',
      '-Width',
      '900',
      '-Height',
      '600',
      '-HoldForeground',
    ];
    const fixtureInfo = harness.spawnLogged('fixture', 'powershell.exe', fixtureArgs, { cwd: REPO });
    if (fixtureInfo.spawnError) throw new Error(`fixture spawn failed: ${fixtureInfo.spawnError}`);
    harness.fixtureInfo = fixtureInfo;
    const fixtureWindow = await waitFixtureWindow(harness, fixtureInfo, def.title, 15000);
    summary.fixturePid = fixtureInfo.pid;
    summary.fixtureHwnd = fixtureWindow.hwnd;
    summary.fixtureWindow = { hwnd: fixtureWindow.hwnd, rect: fixtureWindow.rect };
    log(
      `Fixture ready pid=${fixtureInfo.pid} hwnd=${fixtureWindow.hwnd} rect=${JSON.stringify(fixtureWindow.rect)}`,
    );

    const electron = await harness.startElectron();
    summary.electronPid = electron.pid;
    const initial = await waitDaily(
      harness,
      'daily panel visible',
      (state) => !state.panelHidden && !state.inputDisabled && !state.submitDisabled,
      15000,
    );
    log(`Daily panel ready: capability=${JSON.stringify(initial.capability)}`);

    // Give the UI-only Electron main process time to authenticate on the ui pipe.
    await sleep(1500);

    const pauseFile = `${fixtureStateFile}.pause`;
    if (!safetyOff) {
      // Safety guards on: Electron shows a native capture consent dialog.
      fs.writeFileSync(pauseFile, 'pause');
      consentDriver = harness.spawnDialogDriver({
        stateFile: consentStateFile,
        keys: '+{TAB}{ENTER}',
        holdMs: 400,
        timeoutMs: 30000,
      });
    }

    await submitDailyTask(harness, def.task);
    log('Task submitted over CDP.');

    if (consentDriver) {
      const consentExit = await consentDriver.done;
      summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
      fs.rmSync(pauseFile, { force: true });
      if (consentExit.code !== 0) {
        log(`consent dialog driver exited code=${consentExit.code}`);
      }
    }

    const result = await waitDaily(
      harness,
      'real-model daily result',
      (state) =>
        (state.resultStatus === 'ok' && state.result.length > 0) || state.resultStatus === 'error',
      args.hostTimeoutMs,
    );
    summary.result = {
      ok: result.resultStatus === 'ok' && result.result.length > 0,
      resultStatus: result.resultStatus,
      finalAnswer: result.result,
      capability: result.capability,
    };
    log(
      `Daily result: status=${result.resultStatus} answer=${JSON.stringify(
        String(result.result || '').slice(0, 200),
      )}`,
    );

    await sleep(600);
    const finalState = await readFixtureState(fixtureStateFile);
    summary.finalState = finalState;
    summary.steps = countModelSteps(outDir);
    summary.screenSummarySteps = countScreenSummarySteps(outDir);
    if (summary.screenSummarySteps < 1) summary.errors.push('no_screen_summary_recorded');

    if (result.resultStatus !== 'ok') {
      summary.errors.push(`daily_result_status=${String(result.resultStatus || '').slice(0, 32)}`);
    } else if (!String(result.result || '').trim()) {
      summary.errors.push('daily_final_answer_empty');
    }
    for (const problem of validateState(scenarioName, finalState)) {
      summary.errors.push(problem);
    }
  } catch (error) {
    summary.errors.push(String(error && error.message ? error.message : error));
    log(`ERROR: ${String(error && error.stack ? error.stack : error)}`);
  } finally {
    if (!summary.finalState) {
      try {
        summary.finalState = await readFixtureState(fixtureStateFile);
      } catch {
        // ignore
      }
    }
    if (harness) {
      if (keepOpen) {
        summary.cleanup = { skipped: true, reason: '--keep-open' };
        log('--keep-open set: leaving Electron/fixture/runtime running for inspection.');
      } else {
        try {
          const cleanup = await harness.cleanup();
          const remainingHelpers = cleanup.remainingHelperPids || [];
          // The surrounding OpenCode environment may (re)spawn unrelated
          // globally-installed npm `open-computer-use.exe mcp` processes while
          // the E2E runs. They are never ours and must not be killed or counted
          // as leaks.
          const { owned: remainingNew, unrelated: unrelatedNpmMcp } =
            splitUnrelatedNpmMcpProcesses(cleanup.remainingNewProcesses || []);
          const cleanupOk = Boolean(
            cleanup.runtimeExited &&
              cleanup.fixtureExited &&
              cleanup.electronExited &&
              cleanup.endpointAbsent &&
              remainingHelpers.length === 0 &&
              remainingNew.length === 0,
          );
          summary.cleanup = {
            runtimeExited: Boolean(cleanup.runtimeExited),
            fixtureExited: Boolean(cleanup.fixtureExited),
            electronExited: Boolean(cleanup.electronExited),
            endpointAbsent: Boolean(cleanup.endpointAbsent),
            remainingHelperPids: remainingHelpers,
            remainingNewProcessCount: remainingNew.length,
            remainingUnrelatedNpmMcpProcessPids: unrelatedNpmMcp.map((item) => item && item.pid),
            cleanupOk,
          };
          if (!cleanupOk) summary.errors.push('cleanup_incomplete');
          log(`Cleanup ok=${cleanupOk} unrelatedNpmMcp=${unrelatedNpmMcp.length}`);
        } catch (error) {
          const message = String(error && error.message ? error.message : error);
          summary.cleanup = { error: message };
          summary.errors.push('cleanup_exception');
          log(`Cleanup ERROR: ${message}`);
        }
      }
    }
  }

  summary.checks = buildChecks(scenarioName, summary.finalState, summary.result, summary.steps);
  summary.durationMs = Date.now() - startedAt;
  summary.finishedAt = new Date().toISOString();
  summary.passed = summary.errors.length === 0;
  fs.writeFileSync(path.join(outDir, 'summary.json'), JSON.stringify(summary, null, 2));
  log(`PASSED=${summary.passed} errors=${JSON.stringify(summary.errors)}`);
  log(`evidence=${outDir}`);
  return summary;
}

async function main() {
  let args;
  try {
    args = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(String(error && error.message ? error.message : error));
    console.error('');
    console.error(USAGE);
    process.exit(2);
  }
  if (args.help) {
    console.log(USAGE);
    process.exit(0);
  }

  let credential;
  try {
    credential = loadApiKey(args.authFile);
  } catch (error) {
    console.error(String(error && error.message ? error.message : error));
    process.exit(2);
  }

  const stamp = new Date().toISOString().replace(/[:.]/g, '-');
  const baseOut = path.resolve(
    args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `long-flow-real-${stamp}`),
  );
  fs.mkdirSync(baseOut, { recursive: true });
  console.log(`Credential loaded from ${credential.source} (not logged).`);
  console.log(`Evidence base directory: ${baseOut}`);

  const scenarioNames = args.scenario === 'all' ? [...SCENARIO_ORDER] : [args.scenario];
  const summaries = [];
  for (let i = 0; i < scenarioNames.length; i++) {
    const scenarioName = scenarioNames[i];
    const outDir = args.scenario === 'all' ? path.join(baseOut, scenarioName) : baseOut;
    const keepOpen = args.keepOpen && i === scenarioNames.length - 1;
    const summary = await runScenario({
      scenarioName,
      def: SCENARIOS[scenarioName],
      args,
      apiKey: credential.key,
      credentialSource: credential.source,
      outDir,
      keepOpen,
    });
    summaries.push(summary);
  }

  let passed = false;
  if (args.scenario === 'all') {
    passed = summaries.every((item) => item.passed);
    const combined = {
      scenario: 'all',
      passed,
      durationMs: summaries.reduce((total, item) => total + (item.durationMs || 0), 0),
      scenarios: summaries,
      errors: summaries.flatMap((item) =>
        (item.errors || []).map((message) => `${item.scenario}: ${message}`),
      ),
      model: args.model,
      provider: args.provider,
      safetyGuards: args.safetyGuards,
      outDir: baseOut,
      finishedAt: new Date().toISOString(),
    };
    fs.writeFileSync(path.join(baseOut, 'summary.json'), JSON.stringify(combined, null, 2));
    console.log(`ALL PASSED=${passed} errors=${JSON.stringify(combined.errors)}`);
  } else {
    passed = summaries[0].passed;
  }
  console.log(`evidence=${baseOut}`);
  process.exit(passed ? 0 : 1);
}

main().catch((error) => {
  console.error(String(error && error.stack ? error.stack : error));
  process.exit(1);
});
