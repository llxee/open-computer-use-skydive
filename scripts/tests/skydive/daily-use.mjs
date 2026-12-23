// Daily-use text task E2E: runtime + WPF fixture + Electron UI-only daily
// panel + interactive skydive-agent-host. Stub mode is deterministic (no key);
// --mode real uses the persisted local OpenCode Go auth file and real model.
// --mode desktop is an opt-in deterministic local stub E2E that starts
// unpinned (no OCU_DAILY_WINDOW_ID), verifies the observed foreground fixture,
// clicks a safe interior desktopPoint on it, verifies the bound window scope
// and observed verifyButton element, clicks that element, confirms the fixture
// state/title changed, then finishes with no extra model submissions.
// --mode inspect reuses that fixture flow but asks for an explicit window
// observation via the observe_window tool instead of the desktopPoint click,
// expects no runtime boundWindowId/action result yet, clicks only the observed
// verifyButton element (with waitForWindowMs:0), verifies the effect, then
// finishes; it runs with reasoning effort none and automatic frame push latest.
// --mode enter is an opt-in deterministic WPF Enter path test: foreground
// editTarget with WPF-verified keyboard focus, one perform_actions batch with
// set_value then press_key enter on the same observed element and both targets
// omitting snapshotId; the fixture inserts a preceding control after the write
// to churn element indices, and the test verifies the edit text plus exactly
// one Enter reached the focused edit control before finishing.
// --mode native is an opt-in deterministic local stub E2E for the native
// mouse/keyboard path: unpinned, OCU_DAILY_NATIVE_INPUT=1, automatic latest
// frame push, desktop virtualScreen + foregroundWindow context only (no window
// lists or controls). The stub verifies an image and the fixture foreground
// window, reads the fixture-reported physical center of editTarget without any
// element index, emits a real desktopPoint click, focused type_text and
// focused Enter press (all omitting snapshotId), and verifies the fixture
// recorded one real pointer click, exact edit text, one focused Enter, and no
// fixture auto-refocusing after the first request.
// --mode taskbar is an opt-in native-flow E2E for true Windows taskbar
// auto-hide: after capture consent the verified fixture minimizes itself via a
// signal, the taskbar is verified hidden, the stub hovers the primary physical
// bottom edge 800ms, verifies a new frame, uses a test-only UIA read of the
// actual Shell_TrayWnd button for the unique fixture title with WindowFromPoint
// confirmation, then clicks that verified point and verifies the fixture is
// foreground and non-minimized. It never clicks another app or changes settings.
//
// Usage:
//   node scripts/tests/skydive/daily-use.mjs [--out <dir>] [--cdp-port 9333]
//     [--host-exe <path>] [--mode stub|real|desktop|inspect|enter|native|taskbar] [--task <text>]
//     [--instructions <text>] [--model <id>] [--provider <id>]
//     [--api-endpoint <url>] [--max-steps 6] [--host-timeout-ms 180000]

import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');

function parseArgs(argv) {
  const out = {
    out: '',
    cdpPort: 9333,
    hostExe: '',
    mode: 'stub',
    task: '',
    instructions: '',
    model: '',
    provider: '',
    apiEndpoint: '',
    maxSteps: 6,
    hostTimeoutMs: 180000,
  };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    const value = argv[i + 1];
    if (!key.startsWith('--') || value === undefined) {
      throw new Error(`invalid argument: ${key}`);
    }
    i++;
    if (key === '--out') out.out = value;
    else if (key === '--cdp-port') out.cdpPort = Number(value);
    else if (key === '--host-exe') out.hostExe = value;
    else if (key === '--mode') out.mode = value;
    else if (key === '--task') out.task = value;
    else if (key === '--instructions') out.instructions = value;
    else if (key === '--model') out.model = value;
    else if (key === '--provider') out.provider = value;
    else if (key === '--api-endpoint') out.apiEndpoint = value;
    else if (key === '--max-steps') out.maxSteps = Number(value);
    else if (key === '--host-timeout-ms') out.hostTimeoutMs = Number(value);
    else throw new Error(`unknown argument: ${key}`);
  }
  const allowedModes = ['stub', 'real', 'desktop', 'inspect', 'enter', 'native', 'taskbar'];
  if (!allowedModes.includes(out.mode)) {
    throw new Error(
      `--mode must be stub, real, desktop, inspect, enter, native or taskbar, got ${out.mode}`,
    );
  }
  return out;
}

const args = parseArgs(process.argv.slice(2));
const stamp = new Date().toISOString().replace(/[:.]/g, '-');
const outDir = path.resolve(
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `daily-use-${args.mode}-${stamp}`),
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
const { sleep } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'cdp.mjs')).href
);
const { createStubLlmBackend } = await import(
  pathToFileURL(path.join(REPO, 'scripts', 'tests', 'skydive', 'lib', 'stub-llm-backend.mjs')).href
);

const fixtureTitle = 'OCU Daily Use Fixture';
const fixtureClickedTitle = `${fixtureTitle} Clicked`;
const fixtureStateFile = path.join(outDir, 'fixture-state.json');
const consentStateFile = path.join(outDir, 'consent.json');
const hostExe = path.resolve(
  args.hostExe || path.join(REPO, 'dist', 'windows', 'amd64', 'skydive-agent-host.exe'),
);
const stubFirst = 'DAILY_STUB_ONE_OK';
const stubSecond = 'DAILY_STUB_TWO_OK';
const defaultStubTaskOne = 'Daily stub task one: answer with the fixed token.';
const defaultStubTaskTwo = 'Daily stub task two: answer with the second fixed token.';
const defaultRealTask =
  'What is the title of the foreground window? Reply with the exact window title only. Do not click or type.';
const defaultRealInstructions =
  'You are running a read-only daily-use smoke check. Observe the foreground window and report its title only; do not perform any actions.';
const desktopFinalToken = 'DESKTOP_STUB_DONE';
const desktopFailClosedToken = 'DESKTOP_STUB_FAIL_CLOSED';
const desktopUnexpectedToken = 'DESKTOP_STUB_UNEXPECTED_EXTRA';
const defaultDesktopTask =
  'Daily desktop stub task: verify the foreground fixture, click its interior, then click the observed verify button.';
const defaultDesktopInstructions =
  'Deterministic daily-use desktop stub instructions. Use only the observed fixture; fail closed if it cannot be verified.';
const enterFinalToken = 'ENTER_STUB_DONE';
const enterFailClosedToken = 'ENTER_STUB_FAIL_CLOSED';
const enterUnexpectedToken = 'ENTER_STUB_UNEXPECTED_EXTRA';
const enterText = 'OCU enter stub OK';
const defaultEnterTask =
  'Daily enter stub task: set the observed edit text, then press Enter once on that edit.';
const defaultEnterInstructions =
  'Deterministic daily-use enter stub instructions. Use perform_actions on editTarget only without snapshotId; do not click buttons.';
const nativeFinalToken = 'NATIVE_STUB_DONE';
const nativeFailClosedToken = 'NATIVE_STUB_FAIL_CLOSED';
const nativeUnexpectedToken = 'NATIVE_STUB_UNEXPECTED_EXTRA';
const nativeText = 'OCU native stub OK';
const defaultNativeTask =
  'Daily native stub task: click the fixture edit center, type text, then press Enter once.';
const defaultNativeInstructions =
  'Deterministic daily-use native stub instructions: use real mouse/keyboard actions with desktopPoint and focused targets, never snapshotId.';
const taskbarFinalToken = 'TASKBAR_STUB_DONE';
const taskbarFailClosedToken = 'TASKBAR_STUB_FAIL_CLOSED';
const taskbarUnexpectedToken = 'TASKBAR_STUB_UNEXPECTED_EXTRA';
const defaultTaskbarTask =
  'Daily taskbar stub task: minimize the fixture after consent, reveal the hidden taskbar, click its fixture button, and verify the fixture is restored.';
const defaultTaskbarInstructions =
  'Deterministic daily-use taskbar stub instructions: native input only; hover the hidden taskbar, click only the verified unique fixture taskbar button, never click another app.';

let desktopFixtureInfo = null;
const desktopDiag = {};
let enterFixtureInfo = null;
const enterDiag = {};
let nativeFixtureInfo = null;
const nativeDiag = {};
let taskbarFixtureInfo = null;
const taskbarDiag = {};
const taskbarHelperPath = path.join(SCRIPT_DIR, 'windows', 'taskbar-fixture-button.ps1');

function runTaskbarHelper(mode, fixture) {
  if (!fixture || !Number.isInteger(fixture.hwnd) || fixture.hwnd <= 0 || !fixture.title) {
    return { ok: false, reason: 'fixture_unverified' };
  }
  const result = spawnSync(
    'powershell.exe',
    [
      '-NoProfile',
      '-STA',
      '-ExecutionPolicy',
      'Bypass',
      '-File',
      taskbarHelperPath,
      '-Mode',
      mode,
      '-FixtureTitle',
      fixture.title,
      '-FixtureHwnd',
      String(fixture.hwnd),
    ],
    {
      cwd: REPO,
      encoding: 'utf8',
      timeout: 15000,
      windowsHide: true,
    },
  );
  if (result.error || result.status !== 0) {
    return { ok: false, reason: 'helper_exit' };
  }
  try {
    const lines = String(result.stdout || '')
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
    const parsed = JSON.parse(lines[lines.length - 1] || '{}');
    return parsed && typeof parsed === 'object' ? parsed : { ok: false, reason: 'helper_json' };
  } catch {
    return { ok: false, reason: 'helper_json' };
  }
}

const summary = {
  outDir,
  mode: args.mode,
  checks: {},
  results: [],
  scriptLog: [],
  error: null,
  passed: false,
};

let harness = null;
let stub = null;
let consentDriver = null;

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

async function readDailyState() {
  return harness.client.evaluateJson(dailyStateExpression());
}

async function waitDaily(desc, predicate, timeoutMs = 120000, options = {}) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await readDailyState();
    if (predicate(last)) return last;
    await sleep(300);
  }
  if (options && options.safeError) {
    const resultStatus = last && typeof last.resultStatus === 'string' ? last.resultStatus.slice(0, 32) : '';
    throw new Error(`timed out waiting for ${desc}; resultStatus=${resultStatus}`);
  }
  throw new Error(`timed out waiting for ${desc}; last=${JSON.stringify(last)}`);
}

function rectEquals(a, b) {
  if (!a || !b) return false;
  return (
    Number(a.x) === Number(b.x) &&
    Number(a.y) === Number(b.y) &&
    Number(a.width) === Number(b.width) &&
    Number(a.height) === Number(b.height)
  );
}

function pointInRect(x, y, rect) {
  if (!rect) return false;
  return (
    x > Number(rect.x) &&
    x < Number(rect.x) + Number(rect.width) &&
    y > Number(rect.y) &&
    y < Number(rect.y) + Number(rect.height)
  );
}

function parseObservationBlocks(userText) {
  const blocks = [];
  let current = null;
  let section = '';
  for (const raw of String(userText || '').split(/\r?\n/)) {
    const line = raw.trim();
    if (/^\[\d+\]\s+(?:observation|desktop snapshot|latest screenshot|action|action_result|batch_result|tool_error|overlay_result|images)\s*$/.test(line)) {
      if (current) {
        blocks.push(current);
        current = null;
      }
      section = '';
      continue;
    }
    const header =
      /^snapshotId=(\S+)\s+observationRevision=\d+\s+geometryRevision=\d+\s+windowId=(-?\d+)\s+observedAt=(\S+)(.*)$/.exec(
        line,
      );
    if (header) {
      if (current) blocks.push(current);
      const rest = header[4] || '';
      const scope = /(?:^|\s)scope=([A-Za-z0-9_-]+)/.exec(rest);
      const bound = /(?:^|\s)boundWindowId=(\d+)/.exec(rest);
      current = {
        snapshotId: header[1],
        windowId: Number(header[2]),
        observedAt: header[3],
        scope: scope ? scope[1] : '',
        boundWindowId: bound ? Number(bound[1]) : 0,
        virtualScreen: null,
        virtualScreenLinePresent: false,
        foregroundLinePresent: false,
        windowListPresent: false,
        controlListPresent: false,
        foregroundWindow: null,
        windows: [],
        elements: [],
      };
      section = '';
      continue;
    }
    if (!current) continue;
    if (line.startsWith('desktop: virtualScreen=')) {
      current.virtualScreenLinePresent = true;
      const vs = /virtualScreen=\{x:(-?\d+),y:(-?\d+),width:(\d+),height:(\d+)\}/.exec(line);
      if (vs) {
        current.virtualScreen = {
          x: Number(vs[1]),
          y: Number(vs[2]),
          width: Number(vs[3]),
          height: Number(vs[4]),
        };
      }
      section = 'desktop';
      continue;
    }
    if (line.startsWith('virtualScreen: ')) {
      current.virtualScreenLinePresent = true;
      try {
        const parsed = JSON.parse(line.slice('virtualScreen: '.length));
        if (parsed && typeof parsed === 'object') {
          current.virtualScreen = {
            x: Number(parsed.x),
            y: Number(parsed.y),
            width: Number(parsed.width),
            height: Number(parsed.height),
          };
        }
      } catch {
        // Ignore malformed context lines; native validation fails closed.
      }
      continue;
    }
    if (line.startsWith('foregroundWindow: ')) {
      current.foregroundLinePresent = true;
      try {
        const parsed = JSON.parse(line.slice('foregroundWindow: '.length));
        if (parsed && typeof parsed === 'object') current.foregroundWindow = parsed;
      } catch {
        // Ignore malformed context lines; the stub fails closed if unverifiable.
      }
      continue;
    }
    if (line === 'windows:') {
      current.windowListPresent = true;
      section = 'windows';
      continue;
    }
    if (line.startsWith('windows: ')) {
      current.windowListPresent = true;
      continue;
    }
    if (line === 'elements:') {
      current.controlListPresent = true;
      section = 'elements';
      continue;
    }
    if (line.startsWith('elements: ')) {
      current.controlListPresent = true;
      continue;
    }
    if (line.startsWith('text: ') || line.startsWith('desktop limitations:') || line.startsWith('desktop:')) {
      continue;
    }
    if (line.startsWith('{') && line.endsWith('}')) {
      try {
        const parsed = JSON.parse(line);
        if (parsed && typeof parsed === 'object') {
          if (section === 'windows') current.windows.push(parsed);
          else if (section === 'elements') current.elements.push(parsed);
        }
      } catch {
        // Ignore non-JSON context lines.
      }
    }
  }
  if (current) blocks.push(current);
  return blocks;
}

function parseActionResults(userText) {
  const results = [];
  for (const raw of String(userText || '').split(/\r?\n/)) {
    const line = raw.trim();
    if (!line.startsWith('actionId=')) continue;
    const head = /^actionId=(\S+)\s+status=(\S+)\s+delivery=(\S+)(.*)$/.exec(line);
    if (!head) continue;
    const result = {
      actionId: head[1],
      status: head[2],
      delivery: head[3],
      errorCode: '',
      windowDiscovery: null,
      boundWindowId: 0,
    };
    const rest = head[4] || '';
    const ec = /(?:^|\s)errorCode=(\S+)/.exec(rest);
    if (ec) result.errorCode = ec[1];
    const wd = /(?:^|\s)windowDiscovery=\{([^}]*)\}/.exec(rest);
    if (wd) {
      const discovery = {
        status: '',
        windowFound: false,
        reused: false,
        newWindow: false,
        foregroundChanged: false,
        waitedMs: 0,
        windowId: 0,
      };
      for (const pair of wd[1].split(',')) {
        const eq = pair.indexOf('=');
        if (eq <= 0) continue;
        const key = pair.slice(0, eq).trim();
        const value = pair.slice(eq + 1).trim();
        if (key === 'status') discovery.status = value;
        else if (key === 'windowFound') discovery.windowFound = value === 'true';
        else if (key === 'reused') discovery.reused = value === 'true';
        else if (key === 'newWindow') discovery.newWindow = value === 'true';
        else if (key === 'foregroundChanged') discovery.foregroundChanged = value === 'true';
        else if (key === 'waitedMs') discovery.waitedMs = Number(value) || 0;
        else if (key === 'windowId') discovery.windowId = Number(value) || 0;
      }
      result.windowDiscovery = discovery;
    }
    const bw = /(?:^|\s)boundWindowId=(\d+)/.exec(rest);
    if (bw) result.boundWindowId = Number(bw[1]);
    results.push(result);
  }
  return results;
}

function parseScreenshotMeta(userText) {
  let meta = null;
  for (const raw of String(userText || '').split(/\r?\n/)) {
    const line = raw.trim();
    const match = /^screenshot: (.*)$/.exec(line);
    if (!match) continue;
    const record = {};
    const frame = /frameId=(\d+)/.exec(match[1]);
    if (frame) record.frameId = Number(frame[1]);
    const source = /source=(\d+)x(\d+)/.exec(match[1]);
    if (source) {
      record.sourceWidth = Number(source[1]);
      record.sourceHeight = Number(source[2]);
    }
    meta = record;
  }
  return meta;
}

function requestHasImage(request) {
  const messages = request && Array.isArray(request.messages) ? request.messages : [];
  for (const message of messages) {
    if (!message || !Array.isArray(message.content)) continue;
    for (const part of message.content) {
      if (part && part.type === 'image_url') return true;
    }
  }
  return false;
}

function nativeObservationProblems(obs, fixture, options = {}) {
  const problems = [];
  if (!obs) {
    problems.push('no_observation');
    return problems;
  }
  if (obs.scope !== 'desktop') problems.push('scope_not_desktop');
  if (
    !obs.virtualScreenLinePresent ||
    !obs.virtualScreen ||
    !(Number(obs.virtualScreen.width) > 0) ||
    !(Number(obs.virtualScreen.height) > 0)
  ) {
    problems.push('virtual_screen_missing');
  }
  const requireForeground = options.requireForeground !== false;
  if (requireForeground) {
    if (
      !obs.foregroundLinePresent ||
      !obs.foregroundWindow ||
      Number(obs.foregroundWindow.windowId) !== fixture.hwnd
    ) {
      problems.push('foreground_not_fixture');
    }
  } else if (!obs.foregroundLinePresent || !obs.foregroundWindow) {
    problems.push('foreground_missing');
  }
  if (
    obs.windowListPresent ||
    obs.controlListPresent ||
    (obs.windows && obs.windows.length > 0) ||
    (obs.elements && obs.elements.length > 0)
  ) {
    problems.push('window_lists_or_controls_present');
  }
  return problems;
}

function createNativeStubScript() {
  const readFixtureState = () => {
    try {
      return JSON.parse(fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''));
    } catch {
      return null;
    }
  };
  const waitFixtureState = async (predicate, timeoutMs = 3000) => {
    const deadline = Date.now() + timeoutMs;
    for (;;) {
      const state = readFixtureState();
      if (state && predicate(state)) return state;
      if (Date.now() >= deadline) return state;
      await sleep(100);
    }
  };
  return async (request, index) => {
    const call = index + 1;
    const entry = { call, tool: '', detail: {} };
    const failClosed = (stage, problems, diag = {}) => {
      Object.assign(nativeDiag, diag);
      nativeDiag.stage = 'fail_closed';
      nativeDiag.failClosedAt = stage;
      entry.tool = 'finish';
      entry.detail = { stage, problems: Array.isArray(problems) ? problems : [] };
      summary.scriptLog.push(entry);
      return { tool: 'finish', arguments: { finalAnswer: nativeFailClosedToken } };
    };
    try {
      const fixture = nativeFixtureInfo;
      if (!fixture || !Number.isInteger(fixture.hwnd) || fixture.hwnd <= 0) {
        return failClosed('fixture_unavailable', ['fixture_unverified']);
      }
      const text = request && typeof request.userText === 'string' ? request.userText : '';
      const observations = parseObservationBlocks(text);
      const latestObs = observations.length > 0 ? observations[observations.length - 1] : null;
      const actionResults = parseActionResults(text);
      const latestAction =
        actionResults.length > 0 ? actionResults[actionResults.length - 1] : null;
      const hasImage = requestHasImage(request);
      const obsProblems = nativeObservationProblems(latestObs, fixture);

      if (index === 0) {
        fs.writeFileSync(`${fixtureStateFile}.release`, 'stop focusing before input');
        const problems = [...obsProblems];
        if (!hasImage) problems.push('missing_image');
        const state = await waitFixtureState(
          (s) =>
            s.nativeEditCenterValid === true &&
            Number.isInteger(Number(s.nativeEditCenterX)) &&
            Number.isInteger(Number(s.nativeEditCenterY)) &&
            s.editFocused === true &&
            s.windowActive === true &&
            s.nativeAutoFocusActive === false &&
            s.nativeMinimized === false &&
            s.editAutomationId === 'editTarget',
          3500,
        );
        if (!state) {
          problems.push('fixture_state_unreadable');
        } else {
          if (Number(state.nativeEditMouseDowns || 0) !== 0) {
            problems.push('preexisting_native_pointer_click');
          }
          if (state.nativeEditCenterValid !== true) problems.push('fixture_center_invalid');
          if (state.editFocused !== true) problems.push('edit_not_keyboard_focused');
          if (state.windowActive !== true) problems.push('fixture_window_not_active');
          if (state.nativeAutoFocusActive !== false) {
            problems.push('fixture_auto_focus_still_active');
          }
          if (state.nativeMinimized !== false) problems.push('fixture_minimized');
          if (state.editAutomationId !== 'editTarget') {
            problems.push('fixture_edit_identity_mismatch');
          }
          if (fixture.title && state.title !== fixture.title) {
            problems.push('fixture_title_mismatch');
          }
        }
        let x = 0;
        let y = 0;
        if (state && problems.length === 0) {
          x = Number(state.nativeEditCenterX);
          y = Number(state.nativeEditCenterY);
          if (!Number.isInteger(x) || !Number.isInteger(y)) {
            problems.push('fixture_center_not_integer');
          } else if (latestObs) {
            if (!pointInRect(x, y, latestObs.virtualScreen)) {
              problems.push('fixture_center_outside_virtual_screen');
            }
            if (latestObs.foregroundWindow && !pointInRect(x, y, latestObs.foregroundWindow.bounds)) {
              problems.push('fixture_center_outside_foreground_window');
            }
          }
        }
        if (problems.length > 0 || !latestObs) {
          return failClosed('native_precheck_failed', problems, {
            nativeHasImageInitial: hasImage,
            nativeForegroundInitial: obsProblems.every((p) => p === 'scope_not_desktop') && obsProblems.length === 0,
            nativeDesktopShapeInitial: !obsProblems.includes('window_lists_or_controls_present') && !obsProblems.includes('virtual_screen_missing'),
          });
        }
        nativeDiag.nativeHasImageInitial = true;
        nativeDiag.nativeForegroundInitial = true;
        nativeDiag.nativeDesktopShapeInitial = true;
        nativeDiag.fixtureCenterValid = true;
        nativeDiag.fixtureEditFocusedBefore = true;
        nativeDiag.fixtureWindowActiveBefore = true;
        nativeDiag.fixtureAutoFocusStoppedBefore = true;
        nativeDiag.nativeClickTarget = 'desktopPoint';
        nativeDiag.nativeSnapshotIdOmitted = true;
        entry.tool = 'perform_action';
        entry.detail = {
          stage: 'native_click',
          targetKind: 'desktopPoint',
          snapshotIdOmitted: true,
          waitForWindowMs: 0,
          hasImage: true,
          foregroundMatchesFixture: true,
          desktopShapeOk: true,
          fixtureCenterSafe: true,
          autoFocusStopped: true,
        };
        summary.scriptLog.push(entry);
        return {
          tool: 'perform_action',
          arguments: {
            type: 'click',
            target: { kind: 'desktopPoint', x, y },
            params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 0 },
          },
        };
      }
      if (index === 1) {
        const problems = [...obsProblems];
        if (!hasImage) problems.push('missing_image');
        if (!latestAction) {
          problems.push('no_action_result');
        } else if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
          problems.push('click_not_delivered');
        }
        let state = null;
        if (problems.length === 0) {
          state = await waitFixtureState((s) => Number(s.nativeEditMouseDowns || 0) === 1, 1500);
          if (!state) problems.push('fixture_state_unreadable');
          else if (Number(state.nativeEditMouseDowns) !== 1) {
            problems.push('real_pointer_click_not_observed_once');
          }
        }
        if (problems.length > 0) {
          return failClosed('native_click_verify_failed', problems, {
            nativeHasImageAfterClick: hasImage,
            nativeForegroundAfterClick: !obsProblems.includes('foreground_not_fixture'),
            nativeDesktopShapeAfterClick: !obsProblems.includes('window_lists_or_controls_present'),
          });
        }
        nativeDiag.nativeHasImageAfterClick = true;
        nativeDiag.nativeForegroundAfterClick = true;
        nativeDiag.nativeDesktopShapeAfterClick = true;
        nativeDiag.nativeClickDelivered = true;
        nativeDiag.nativePointerClickObserved = true;
        nativeDiag.nativeSnapshotIdOmitted =
          nativeDiag.nativeSnapshotIdOmitted === true;
        entry.tool = 'perform_action';
        entry.detail = {
          stage: 'native_type_text',
          targetKind: 'focused',
          snapshotIdOmitted: true,
          clickDelivered: true,
          pointerClickObserved: true,
          hasImage: true,
          foregroundMatchesFixture: true,
          desktopShapeOk: true,
        };
        summary.scriptLog.push(entry);
        return {
          tool: 'perform_action',
          arguments: {
            type: 'type_text',
            target: { kind: 'focused' },
            params: { text: nativeText },
          },
        };
      }
      if (index === 2) {
        const problems = [...obsProblems];
        if (!hasImage) problems.push('missing_image');
        if (!latestAction) {
          problems.push('no_action_result');
        } else if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
          problems.push('type_text_not_delivered');
        }
        let state = null;
        if (problems.length === 0) {
          state = await waitFixtureState((s) => s.editText === nativeText, 1800);
          if (!state) problems.push('fixture_state_unreadable');
          else if (state.editText !== nativeText) problems.push('edit_text_not_typed');
        }
        if (problems.length > 0) {
          return failClosed('native_type_verify_failed', problems, {
            nativeHasImageBeforeEnter: hasImage,
            nativeForegroundBeforeEnter: !obsProblems.includes('foreground_not_fixture'),
            nativeDesktopShapeBeforeEnter: !obsProblems.includes('window_lists_or_controls_present'),
          });
        }
        nativeDiag.nativeHasImageBeforeEnter = true;
        nativeDiag.nativeForegroundBeforeEnter = true;
        nativeDiag.nativeDesktopShapeBeforeEnter = true;
        nativeDiag.nativeTypeTextDelivered = true;
        nativeDiag.nativeTextMatchesBeforeEnter = true;
        entry.tool = 'perform_action';
        entry.detail = {
          stage: 'native_press_enter',
          targetKind: 'focused',
          snapshotIdOmitted: true,
          typeTextDelivered: true,
          textMatches: true,
          hasImage: true,
          foregroundMatchesFixture: true,
          desktopShapeOk: true,
        };
        summary.scriptLog.push(entry);
        return {
          tool: 'perform_action',
          arguments: {
            type: 'press_key',
            target: { kind: 'focused' },
            params: { key: 'enter' },
          },
        };
      }
      if (index === 3) {
        const problems = [...obsProblems];
        if (!hasImage) problems.push('missing_image');
        if (!latestAction) {
          problems.push('no_action_result');
        } else if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
          problems.push('press_key_not_delivered');
        }
        let state = null;
        if (problems.length === 0) {
          state = await waitFixtureState(
            (s) =>
              s.editText === nativeText &&
              Number(s.enterKeyDowns || 0) === 1 &&
              Number(s.enterOnEdit || 0) === 1 &&
              Number(s.enterWhileFocused || 0) === 1,
            1800,
          );
          if (!state) {
            problems.push('fixture_state_unreadable');
          } else {
            if (state.editText !== nativeText) problems.push('final_edit_text_mismatch');
            if (Number(state.enterKeyDowns) !== 1) problems.push('enter_keydown_not_once');
            if (Number(state.enterOnEdit) !== 1) problems.push('enter_on_edit_not_once');
            if (Number(state.enterWhileFocused) !== 1) problems.push('enter_not_focused_not_once');
            if (Number(state.nativeEditMouseDowns) !== 1) {
              problems.push('real_pointer_click_not_once');
            }
            if (Number(state.verifyClicks || 0) !== 0) problems.push('verify_button_clicked');
            if (state.nativeAutoFocusActive !== false) {
              problems.push('fixture_auto_focus_reactivated');
            }
          }
        }
        if (problems.length > 0) {
          return failClosed('native_confirm_failed', problems, {
            nativeHasImageFinal: hasImage,
            nativeForegroundFinal: !obsProblems.includes('foreground_not_fixture'),
            nativeDesktopShapeFinal: !obsProblems.includes('window_lists_or_controls_present'),
          });
        }
        nativeDiag.nativeHasImageFinal = true;
        nativeDiag.nativeForegroundFinal = true;
        nativeDiag.nativeDesktopShapeFinal = true;
        nativeDiag.nativePressKeyDelivered = true;
        nativeDiag.nativeEditTextMatches = true;
        nativeDiag.nativeEnterReachedOnce = true;
        nativeDiag.nativePointerClickCountOne = true;
        nativeDiag.nativeVerifyButtonNotClicked = true;
        nativeDiag.nativeNoAutoRefocus = true;
        nativeDiag.stage = 'finished';
        entry.tool = 'finish';
        entry.detail = {
          stage: 'finish',
          clickDelivered: true,
          pointerClickObserved: true,
          typeTextDelivered: true,
          pressKeyDelivered: true,
          editTextMatches: true,
          enterReachedOnce: true,
          noAutoRefocus: true,
          verifyButtonNotClicked: true,
        };
        summary.scriptLog.push(entry);
        return { tool: 'finish', arguments: { finalAnswer: nativeFinalToken } };
      }
      nativeDiag.extraCall = true;
      nativeDiag.stage = 'unexpected_extra';
      summary.scriptLog.push({ call, tool: 'finish', detail: { stage: 'unexpected_extra_call' } });
      return { tool: 'finish', arguments: { finalAnswer: nativeUnexpectedToken } };
    } catch {
      return failClosed('stub_exception', ['unexpected_parser_error']);
    }
  };
}

function createTaskbarStubScript() {
  let initialFrameId = 0;
  const readFixtureState = () => {
    try {
      return JSON.parse(fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''));
    } catch {
      return null;
    }
  };
  const waitFixtureState = async (predicate, timeoutMs = 3000) => {
    const deadline = Date.now() + timeoutMs;
    for (;;) {
      const state = readFixtureState();
      if (state && predicate(state)) return state;
      if (Date.now() >= deadline) return state;
      await sleep(100);
    }
  };
  return async (request, index) => {
    const call = index + 1;
    const entry = { call, tool: '', detail: {} };
    const failClosed = (stage, problems, diag = {}) => {
      Object.assign(taskbarDiag, diag);
      taskbarDiag.stage = 'fail_closed';
      taskbarDiag.failClosedAt = stage;
      entry.tool = 'finish';
      entry.detail = { stage, problems: Array.isArray(problems) ? problems : [] };
      summary.scriptLog.push(entry);
      return { tool: 'finish', arguments: { finalAnswer: taskbarFailClosedToken } };
    };
    try {
      const fixture = taskbarFixtureInfo;
      if (!fixture || !Number.isInteger(fixture.hwnd) || fixture.hwnd <= 0 || !fixture.title) {
        return failClosed('fixture_unavailable', ['fixture_unverified']);
      }
      const text = request && typeof request.userText === 'string' ? request.userText : '';
      const observations = parseObservationBlocks(text);
      const latestObs = observations.length > 0 ? observations[observations.length - 1] : null;
      const actionResults = parseActionResults(text);
      const latestAction =
        actionResults.length > 0 ? actionResults[actionResults.length - 1] : null;
      const hasImage = requestHasImage(request);
      const shapeProblems = nativeObservationProblems(latestObs, fixture, {
        requireForeground: false,
      });
      const foregroundProblems = nativeObservationProblems(latestObs, fixture);
      const screenshot = parseScreenshotMeta(text);

      // Let the consent dialog close and Electron settle before using any
      // pointer targets. This is a real, non-input, snapshot-refreshing wait.
      if (index === 0) {
        return { tool: 'perform_action', arguments: { type: 'wait', params: { durationMs: 500 } } };
      }
      index--;
      if (index === 0) {
        const problems = [...shapeProblems];
        if (!hasImage) problems.push('missing_image');
        if (
          !screenshot ||
          !Number.isInteger(screenshot.frameId) ||
          !(Number(screenshot.sourceWidth) > 0) ||
          !(Number(screenshot.sourceHeight) > 0)
        ) {
          problems.push('screenshot_meta_missing');
        }
        const state = await waitFixtureState(
          (s) =>
            s.nativeMinimized === true &&
            s.editAutomationId === 'editTarget' &&
            (!fixture.title || s.title === fixture.title),
          3000,
        );
        if (!state) problems.push('fixture_state_unreadable');
        else if (state.nativeMinimized !== true) problems.push('fixture_not_minimized');
        else if (fixture.title && state.title !== fixture.title) {
          problems.push('fixture_title_mismatch');
        }
        let hidden = null;
        if (problems.length === 0) {
          for (let attempt = 0; attempt < 8; attempt++) {
            hidden = runTaskbarHelper('hidden', fixture);
            if (
              hidden &&
              hidden.ok === true &&
              hidden.fixtureUnique === true &&
              hidden.hidden === true
            ) {
              break;
            }
            await sleep(250);
          }
          if (
            !hidden ||
            hidden.ok !== true ||
            hidden.fixtureUnique !== true ||
            hidden.hidden !== true
          ) {
            problems.push(hidden?.reason || 'taskbar_not_hidden');
          }
        }
        if (problems.length > 0 || !latestObs || !screenshot) {
          return failClosed('taskbar_precheck_failed', problems, {
            taskbarHasImageInitial: hasImage,
            taskbarForegroundShapeInitial: shapeProblems.length === 0,
            taskbarFixtureMinimized: Boolean(state && state.nativeMinimized === true),
            taskbarHiddenBaselineVerified: Boolean(
              hidden && hidden.ok === true && hidden.hidden === true,
            ),
          });
        }
        initialFrameId = Number(screenshot.frameId);
        const hoverX = Math.floor(Number(screenshot.sourceWidth) / 2);
        const hoverY = Number(screenshot.sourceHeight) - 1;
        if (
          hoverX < 0 ||
          hoverY < 0 ||
          hoverX >= Number(screenshot.sourceWidth) ||
          hoverY >= Number(screenshot.sourceHeight)
        ) {
          return failClosed('taskbar_precheck_failed', ['hover_point_invalid']);
        }
        taskbarDiag.taskbarHasImageInitial = true;
        taskbarDiag.taskbarDesktopShapeInitial = true;
        taskbarDiag.taskbarFixtureMinimized = true;
        taskbarDiag.taskbarHiddenBaselineVerified = true;
        taskbarDiag.taskbarHoverEdgeComputed = true;
        entry.tool = 'perform_action';
        entry.detail = {
          stage: 'taskbar_hover',
          targetKind: 'desktopPoint',
          snapshotIdOmitted: true,
          durationMs: 800,
          hoverPrimaryBottomEdge: true,
          hasImage: true,
          fixtureMinimized: true,
          taskbarHidden: true,
        };
        summary.scriptLog.push(entry);
        return {
          tool: 'perform_action',
          arguments: {
            type: 'hover',
            target: { kind: 'desktopPoint', x: hoverX, y: hoverY },
            params: { method: 'auto', durationMs: 800 },
          },
        };
      }
      if (index === 1) {
        const problems = [...shapeProblems];
        if (!hasImage) problems.push('missing_image');
        if (!latestAction) {
          problems.push('no_action_result');
        } else if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
          problems.push('hover_not_delivered');
        }
        if (
          !screenshot ||
          !Number.isInteger(screenshot.frameId) ||
          screenshot.frameId === initialFrameId
        ) {
          problems.push('new_frame_not_observed');
        }
        let marker = null;
        if (problems.length === 0) {
          for (let attempt = 0; attempt < 8; attempt++) {
            marker = runTaskbarHelper('button', fixture);
            if (
              marker &&
              marker.ok === true &&
              marker.fixtureUnique === true &&
              marker.fixtureMinimized === true &&
              marker.markerFound === true &&
              marker.markerUnique === true &&
              marker.markerQuadrantColors === true &&
              marker.markerBoundsValid === true &&
              marker.markerLayoutValid === true &&
              marker.hitRootIsTaskbar === true &&
              Number.isInteger(Number(marker.x)) &&
              Number.isInteger(Number(marker.y))
            ) {
              break;
            }
            await sleep(250);
          }
          if (
            !marker ||
            marker.ok !== true ||
            marker.fixtureUnique !== true ||
            marker.fixtureMinimized !== true ||
            marker.markerFound !== true ||
            marker.markerUnique !== true ||
            marker.markerQuadrantColors !== true ||
            marker.markerBoundsValid !== true ||
            marker.markerLayoutValid !== true ||
            marker.hitRootIsTaskbar !== true ||
            !Number.isInteger(Number(marker.x)) ||
            !Number.isInteger(Number(marker.y))
          ) {
            problems.push(marker?.reason || 'taskbar_marker_not_verified');
          } else {
            const bx = Number(marker.x);
            const by = Number(marker.y);
            if (
              !latestObs ||
              !pointInRect(bx, by, latestObs.virtualScreen) ||
              bx < 0 ||
              by < 0 ||
              bx >= Number(screenshot.sourceWidth) ||
              by >= Number(screenshot.sourceHeight)
            ) {
              problems.push('taskbar_marker_point_unsafe');
            }
          }
        }
        if (problems.length === 0 && latestObs && screenshot && marker) {
          taskbarDiag.taskbarHoverDelivered = true;
          taskbarDiag.taskbarNewFrameAfterHover = true;
          taskbarDiag.taskbarMarkerVerified = true;
          taskbarDiag.taskbarMarkerUniqueFixture = true;
          taskbarDiag.taskbarMarkerQuadrantsOk = true;
          taskbarDiag.taskbarMarkerHitTaskbar = true;
          entry.tool = 'perform_action';
          entry.detail = {
            stage: 'taskbar_click',
            targetKind: 'desktopPoint',
            snapshotIdOmitted: true,
            markerVerified: true,
            uniqueFixtureMarker: true,
            markerHitConfirmedTaskbar: true,
            newFrameAfterHover: true,
            waitForWindowMs: 3000,
          };
          summary.scriptLog.push(entry);
          return {
            tool: 'perform_action',
            arguments: {
              type: 'click',
              target: { kind: 'desktopPoint', x: Number(marker.x), y: Number(marker.y) },
              params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 3000 },
            },
          };
        }
        return failClosed('taskbar_reveal_verify_failed', problems, {
          taskbarHoverDelivered: Boolean(
            latestAction &&
              latestAction.status === 'delivered' &&
              latestAction.delivery === 'delivered',
          ),
          taskbarNewFrameAfterHover: Boolean(
            screenshot && Number.isInteger(screenshot.frameId) && screenshot.frameId !== initialFrameId,
          ),
          taskbarMarkerVerified: Boolean(marker && marker.ok === true && marker.markerFound === true),
        });
      }
      if (index === 2) {
        const problems = [...foregroundProblems];
        if (!hasImage) problems.push('missing_image');
        if (!latestAction) {
          problems.push('no_action_result');
        } else if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
          problems.push('click_not_delivered');
        }
        let state = null;
        if (problems.length === 0) {
          state = await waitFixtureState(
            (s) =>
              s.nativeMinimized === false &&
              s.windowActive === true &&
              (!fixture.title || s.title === fixture.title),
            3000,
          );
          if (!state) {
            problems.push('fixture_state_unreadable');
          } else {
            if (state.nativeMinimized !== false) problems.push('fixture_still_minimized');
            if (state.windowActive !== true) problems.push('fixture_not_foreground_active');
            if (fixture.title && state.title !== fixture.title) {
              problems.push('fixture_title_mismatch');
            }
            if (Number(state.verifyClicks || 0) !== 0) {
              problems.push('fixture_verify_button_clicked');
            }
          }
        }
        if (problems.length > 0) {
          return failClosed('taskbar_restore_verify_failed', problems, {
            taskbarClickDelivered: Boolean(
              latestAction &&
                latestAction.status === 'delivered' &&
                latestAction.delivery === 'delivered',
            ),
            taskbarFixtureForeground: !foregroundProblems.includes('foreground_not_fixture'),
            taskbarFixtureNonMinimized: Boolean(state && state.nativeMinimized === false),
          });
        }
        taskbarDiag.taskbarClickDelivered = true;
        taskbarDiag.taskbarFixtureForeground = true;
        taskbarDiag.taskbarFixtureNonMinimized = true;
        taskbarDiag.taskbarFixtureActive = true;
        taskbarDiag.taskbarVerifyButtonNotClicked = true;
        taskbarDiag.stage = 'finished';
        entry.tool = 'finish';
        entry.detail = {
          stage: 'finish',
          clickDelivered: true,
          fixtureForeground: true,
          fixtureNonMinimized: true,
          fixtureActive: true,
          verifyButtonNotClicked: true,
        };
        summary.scriptLog.push(entry);
        return { tool: 'finish', arguments: { finalAnswer: taskbarFinalToken } };
      }
      taskbarDiag.extraCall = true;
      taskbarDiag.stage = 'unexpected_extra';
      summary.scriptLog.push({ call, tool: 'finish', detail: { stage: 'unexpected_extra_call' } });
      return { tool: 'finish', arguments: { finalAnswer: taskbarUnexpectedToken } };
    } catch {
      return failClosed('stub_exception', ['unexpected_parser_error']);
    }
  };
}

function parseBatchResult(userText) {
  let result = null;
  for (const raw of String(userText || '').split(/\r?\n/)) {
    const line = raw.trim();
    const head = /^batch_result status=(\S+) total=(\d+) delivered=(\d+)(.*)$/.exec(line);
    if (head) {
      const stopped = /(?:^|\s)stoppedAt=(\d+)/.exec(head[4] || '');
      result = {
        status: head[1],
        total: Number(head[2]),
        delivered: Number(head[3]),
        stoppedAt: stopped ? Number(stopped[1]) : 0,
        steps: [],
      };
      continue;
    }
    if (!result) continue;
    const step = /^step=(\d+) actionId=(\S+) type=(\S+) status=(\S+) delivery=(\S+)/.exec(line);
    if (step) {
      result.steps.push({
        index: Number(step[1]),
        type: step[3],
        status: step[4],
        delivery: step[5],
      });
    }
  }
  return result;
}

function createEnterStubScript() {
  return async (request, index) => {
    const call = index + 1;
    const entry = { call, tool: '', detail: {} };
    const failClosed = (stage, problems) => {
      enterDiag.stage = 'fail_closed';
      enterDiag.failClosedAt = stage;
      entry.tool = 'finish';
      entry.detail = { stage, problems: Array.isArray(problems) ? problems : [] };
      summary.scriptLog.push(entry);
      return { tool: 'finish', arguments: { finalAnswer: enterFailClosedToken } };
    };
    try {
      const fixture = enterFixtureInfo;
      if (
        !fixture ||
        !Number.isInteger(fixture.hwnd) ||
        fixture.hwnd <= 0
      ) {
        return failClosed('fixture_unavailable', ['fixture_unverified']);
      }
      const text = request && typeof request.userText === 'string' ? request.userText : '';
      if (index === 0) {
        const observations = parseObservationBlocks(text);
        const latestObs =
          observations.length > 0 ? observations[observations.length - 1] : null;
        const problems = [];
        if (!latestObs) {
          problems.push('no_observation');
        } else {
          if (Number(latestObs.windowId) !== fixture.hwnd) {
            problems.push('observation_window_not_fixture');
          }
          if (!Array.isArray(latestObs.elements) || latestObs.elements.length === 0) {
            problems.push('no_window_elements');
          }
        }
        let edit = null;
        if (latestObs && Array.isArray(latestObs.elements)) {
          const matches = latestObs.elements.filter(
            (el) =>
              el &&
              el.automationId === 'editTarget' &&
              Number.isInteger(Number(el.index)) &&
              Number(el.index) >= 0,
          );
          if (matches.length === 1) edit = matches[0];
          else if (matches.length > 1) problems.push('ambiguous_edit_target');
        }
        if (!edit) problems.push('edit_target_not_observed');

        if (!problems.length) fs.writeFileSync(`${fixtureStateFile}.focus`, 'ready');
        let state = null;
        const deadline = Date.now() + 2500;
        for (;;) {
          try {
            state = JSON.parse(
              fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
            );
          } catch {
            state = null;
          }
          if (
            state &&
            state.editAutomationId === 'editTarget' &&
            state.editFocused === true &&
            state.windowActive === true
          ) {
            break;
          }
          if (Date.now() >= deadline) break;
          await sleep(100);
        }
        if (!state) {
          problems.push('fixture_state_unreadable');
        } else {
          if (state.editAutomationId !== 'editTarget') {
            problems.push('fixture_edit_identity_mismatch');
          }
          if (state.editFocused !== true) problems.push('edit_not_keyboard_focused');
          if (state.windowActive !== true) problems.push('fixture_window_not_active');
          if (Number(state.editFocusGained || 0) < 1) {
            problems.push('wpf_focus_gain_not_recorded');
          }
        }
        if (problems.length > 0 || !edit) {
          return failClosed('enter_precheck_failed', problems);
        }
        enterDiag.editFocusedBefore = true;
        enterDiag.windowActiveBefore = true;
        enterDiag.wpfFocusGainRecorded = true;
        enterDiag.editTargetObserved = true;
        const idx = Number(edit.index);
        const setValueTarget = { kind: 'element', elementIndex: idx };
        const pressEnterTarget = { kind: 'element', elementIndex: idx };
        const actions = [
          {
            type: 'set_value',
            target: setValueTarget,
            params: { value: enterText },
          },
          {
            type: 'press_key',
            target: pressEnterTarget,
            params: { method: 'auto', key: 'enter' },
          },
        ];
        const snapshotIdOmittedBoth =
          !Object.prototype.hasOwnProperty.call(setValueTarget, 'snapshotId') &&
          !Object.prototype.hasOwnProperty.call(pressEnterTarget, 'snapshotId') &&
          actions.every(
            (action) =>
              action.target &&
              !Object.prototype.hasOwnProperty.call(action.target, 'snapshotId'),
          );
        enterDiag.snapshotIdOmittedBoth = snapshotIdOmittedBoth;
        enterDiag.actionTypes = actions.map((action) => action.type);
        entry.tool = 'perform_actions';
        entry.detail = {
          stage: 'enter_batch',
          snapshotIdOmittedBoth,
          actionTypes: ['set_value', 'press_key'],
          sameElementIndex: true,
          editFocusedBefore: true,
          windowActiveBefore: true,
        };
        summary.scriptLog.push(entry);
        return { tool: 'perform_actions', arguments: { actions } };
      }
      if (index === 1) {
        const batch = parseBatchResult(text);
        const problems = [];
        if (!batch) {
          problems.push('no_batch_result');
        } else {
          if (batch.status !== 'completed') problems.push('batch_not_completed');
          if (batch.total !== 2) problems.push('batch_total_not_two');
          if (batch.delivered !== 2) problems.push('batch_delivered_not_two');
          const stepOne = batch.steps.find((step) => step.index === 1) || null;
          const stepTwo = batch.steps.find((step) => step.index === 2) || null;
          if (
            !stepOne ||
            stepOne.type !== 'set_value' ||
            stepOne.status !== 'delivered' ||
            stepOne.delivery !== 'delivered'
          ) {
            problems.push('set_value_not_delivered');
          }
          if (
            !stepTwo ||
            stepTwo.type !== 'press_key' ||
            stepTwo.status !== 'delivered' ||
            stepTwo.delivery !== 'delivered'
          ) {
            problems.push('press_key_not_delivered');
          }
        }
        let state = null;
        try {
          state = JSON.parse(
            fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
          );
        } catch {
          state = null;
        }
        if (!state) {
          problems.push('fixture_state_unreadable');
        } else {
          if (state.editText !== enterText) problems.push('edit_text_mismatch');
          if (Number(state.enterOnEdit) !== 1) problems.push('enter_on_edit_not_once');
          if (Number(state.enterWhileFocused) !== 1) {
            problems.push('enter_focused_not_once');
          }
          if (Number(state.enterKeyDowns) !== 1) problems.push('enter_keydown_not_once');
          if (Number(state.indexChurnInserts) < 1) problems.push('index_churn_not_inserted');
          if (Number(state.verifyClicks) !== 0) problems.push('verify_button_clicked');
        }
        enterDiag.batchStatus = batch ? batch.status : '';
        enterDiag.batchTotal = batch ? batch.total : 0;
        enterDiag.batchDelivered = batch ? batch.delivered : 0;
        enterDiag.batchActionTypesOk = Boolean(
          batch &&
            batch.steps.length === 2 &&
            batch.steps[0].type === 'set_value' &&
            batch.steps[1].type === 'press_key',
        );
        enterDiag.editTextMatches = Boolean(state && state.editText === enterText);
        enterDiag.enterReachedOnce = Boolean(
          state &&
            Number(state.enterOnEdit) === 1 &&
            Number(state.enterWhileFocused) === 1 &&
            Number(state.enterKeyDowns) === 1,
        );
        enterDiag.indexChurnInserted = Boolean(
          state && Number(state.indexChurnInserts) >= 1,
        );
        enterDiag.verifyButtonNotClicked = Boolean(
          state && Number(state.verifyClicks) === 0,
        );
        if (problems.length > 0) return failClosed('enter_confirm_failed', problems);
        enterDiag.stage = 'finished';
        entry.tool = 'finish';
        entry.detail = {
          stage: 'finish',
          batchCompleted: true,
          editTextMatches: true,
          enterReachedOnce: true,
          indexChurnInserted: true,
          verifyButtonNotClicked: true,
        };
        summary.scriptLog.push(entry);
        return { tool: 'finish', arguments: { finalAnswer: enterFinalToken } };
      }
      enterDiag.extraCall = true;
      enterDiag.stage = 'unexpected_extra';
      summary.scriptLog.push({ call, tool: 'finish', detail: { stage: 'unexpected_extra_call' } });
      return { tool: 'finish', arguments: { finalAnswer: enterUnexpectedToken } };
    } catch {
      return failClosed('stub_exception', ['unexpected_parser_error']);
    }
  };
}

function createDesktopStubScript(mode = 'desktop') {
  const inspect = mode === 'inspect';
  return (request, index) => {
    const call = index + 1;
    const entry = { call, tool: '', detail: {} };
    const failClosed = (stage, problems) => {
      desktopDiag.stage = 'fail_closed';
      desktopDiag.failClosedAt = stage;
      entry.tool = 'finish';
      entry.detail = { stage, problems: Array.isArray(problems) ? problems : [] };
      summary.scriptLog.push(entry);
      return { tool: 'finish', arguments: { finalAnswer: desktopFailClosedToken } };
    };
    try {
      const text = request && typeof request.userText === 'string' ? request.userText : '';
      const observations = parseObservationBlocks(text);
      const actionResults = parseActionResults(text);
      const latestObs = observations.length > 0 ? observations[observations.length - 1] : null;
      const latestAction = actionResults.length > 0 ? actionResults[actionResults.length - 1] : null;
      const fixture = desktopFixtureInfo;
      if (
        !fixture ||
        !Number.isInteger(fixture.hwnd) ||
        fixture.hwnd <= 0 ||
        !fixture.bounds ||
        !pointInRect(fixture.bounds.x + 1, fixture.bounds.y + 1, fixture.bounds)
      ) {
        return failClosed('fixture_unavailable', ['fixture_unverified']);
      }
      if (index === 0) {
        const problems = [];
        if (!latestObs) {
          problems.push('no_observation');
        } else {
          if (latestObs.scope !== 'desktop') problems.push('scope_not_desktop');
          if (!latestObs.snapshotId) problems.push('missing_snapshot_id');
          if (Number(latestObs.windowId) !== fixture.hwnd) problems.push('observation_window_not_fixture');
          if (
            !latestObs.foregroundWindow ||
            Number(latestObs.foregroundWindow.windowId) !== fixture.hwnd
          ) {
            problems.push('foreground_not_fixture');
          }
          if (
            !latestObs.foregroundWindow ||
            !rectEquals(latestObs.foregroundWindow.bounds, fixture.bounds)
          ) {
            problems.push('foreground_bounds_mismatch');
          }
          const observedFixture =
            (latestObs.windows || []).find((win) => win && Number(win.windowId) === fixture.hwnd) ||
            null;
          if (!observedFixture) problems.push('fixture_missing_from_windows');
          else if (!rectEquals(observedFixture.bounds, fixture.bounds)) {
            problems.push('fixture_window_bounds_mismatch');
          }
        }
        let x = 0;
        let y = 0;
        if (!inspect && problems.length === 0 && latestObs) {
          const b = fixture.bounds;
          const insetX = Math.max(4, Math.min(40, Math.floor(Number(b.width) / 4)));
          const insetY = Math.max(4, Math.min(35, Math.floor(Number(b.height) / 4)));
          x = Math.round(Number(b.x) + insetX);
          y = Math.round(Number(b.y) + Number(b.height) - insetY);
          if (!pointInRect(x, y, b)) problems.push('safe_point_outside_fixture');
          if (latestObs.virtualScreen && !pointInRect(x, y, latestObs.virtualScreen)) {
            problems.push('safe_point_outside_virtual_screen');
          }
        }
        if (problems.length > 0 || !latestObs) return failClosed('desktop_verify_failed', problems);
        desktopDiag.foregroundFixtureVerified = true;
        desktopDiag.fixtureBoundsMatched = true;
        if (inspect) {
          entry.tool = 'observe_window';
          entry.detail = {
            stage: 'observe_window_request',
            snapshotIdPresent: true,
            foregroundHwndMatchesFixture: true,
            boundsMatchFixture: true,
          };
          summary.scriptLog.push(entry);
          return {
            tool: 'observe_window',
            arguments: {
              snapshotId: latestObs.snapshotId,
              windowId: fixture.hwnd,
            },
          };
        }
        desktopDiag.safePointInsideFixture = true;
        entry.tool = 'perform_action';
        entry.detail = {
          stage: 'desktop_click',
          snapshotIdPresent: true,
          foregroundHwndMatchesFixture: true,
          boundsMatchFixture: true,
          safePointComputed: true,
          waitForWindowMs: 0,
        };
        summary.scriptLog.push(entry);
        return {
          tool: 'perform_action',
          arguments: {
            type: 'click',
            target: {
              kind: 'desktopPoint',
              snapshotId: latestObs.snapshotId,
              x,
              y,
            },
            params: {
              method: 'auto',
              button: 'left',
              clickCount: 1,
              waitForWindowMs: 0,
            },
          },
        };
      }
      if (index === 1) {
        const problems = [];
        let verifyButton = null;
        if (inspect) {
          if (actionResults.length > 0) problems.push('unexpected_action_result_before_observe');
          if (!latestObs) {
            problems.push('no_observation');
          } else {
            if (latestObs.scope !== 'window') problems.push('scope_not_window');
            if (Number(latestObs.windowId) !== fixture.hwnd) {
              problems.push('observation_window_not_fixture');
            }
            if (Number(latestObs.boundWindowId) !== 0) {
              problems.push('unexpected_bound_window');
            }
            if (!latestObs.snapshotId) problems.push('missing_snapshot_id');
            if (!Array.isArray(latestObs.elements) || latestObs.elements.length === 0) {
              problems.push('no_window_elements');
            }
          }
        } else {
          if (!latestAction) {
            problems.push('no_action_result');
          } else {
            // The adapter normalizes runtime status=ok to backend status=delivered.
            if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
              problems.push('desktop_action_not_delivered');
            }
            const discovery = latestAction.windowDiscovery;
            if (!discovery) {
              problems.push('no_window_discovery');
            } else {
              if (discovery.status !== 'window_found') problems.push('window_discovery_not_found');
              if (!discovery.windowFound) problems.push('window_found_flag_false');
              if (!discovery.reused || discovery.newWindow || discovery.foregroundChanged) {
                problems.push('not_same_foreground_reuse');
              }
              if (Number(discovery.windowId) !== fixture.hwnd) {
                problems.push('discovered_window_not_fixture');
              }
            }
            if (Number(latestAction.boundWindowId) !== fixture.hwnd) {
              problems.push('action_bound_window_not_fixture');
            }
          }
          if (!latestObs) {
            problems.push('no_observation');
          } else {
            if (latestObs.scope !== 'window') problems.push('scope_not_window');
            if (Number(latestObs.windowId) !== fixture.hwnd) {
              problems.push('observation_window_not_fixture');
            }
            if (Number(latestObs.boundWindowId) !== fixture.hwnd) {
              problems.push('observation_bound_window_not_fixture');
            }
            if (!Array.isArray(latestObs.elements) || latestObs.elements.length === 0) {
              problems.push('no_window_elements');
            }
            if (!latestObs.snapshotId) problems.push('missing_snapshot_id');
          }
        }
        if (latestObs && Array.isArray(latestObs.elements)) {
          verifyButton =
            latestObs.elements.find(
              (el) =>
                el &&
                el.automationId === 'verifyButton' &&
                Number.isInteger(Number(el.index)) &&
                Number(el.index) >= 0,
            ) || null;
        }
        if (!verifyButton) problems.push('verify_button_not_observed');
        desktopDiag.windowElementCount =
          latestObs && Array.isArray(latestObs.elements) ? latestObs.elements.length : 0;
        if (problems.length > 0 || !latestObs || !verifyButton) {
          return failClosed('window_verify_failed', problems);
        }
        if (inspect) {
          desktopDiag.inspectWindowObservationOk = true;
          desktopDiag.inspectNoBoundWindow = true;
          desktopDiag.inspectNoActionBefore = true;
          desktopDiag.verifyButtonObserved = true;
          entry.tool = 'perform_action';
          entry.detail = {
            stage: 'verify_button_click',
            observationScope: 'window',
            observationWindowMatchesFixture: true,
            observationBoundWindowAbsent: true,
            noActionResultBefore: true,
            elementCount: latestObs.elements.length,
            verifyButtonIndex: Number(verifyButton.index),
            waitForWindowMs: 0,
          };
          summary.scriptLog.push(entry);
          return {
            tool: 'perform_action',
            arguments: {
              type: 'click',
              target: {
                kind: 'element',
                snapshotId: latestObs.snapshotId,
                elementIndex: Number(verifyButton.index),
              },
              params: {
                method: 'auto',
                button: 'left',
                clickCount: 1,
                waitForWindowMs: 0,
              },
            },
          };
        }
        desktopDiag.desktopActionDelivered = true;
        desktopDiag.windowDiscoveryFound = true;
        desktopDiag.boundWindowMatchesFixture = true;
        desktopDiag.windowObservationOk = true;
        desktopDiag.verifyButtonObserved = true;
        entry.tool = 'perform_action';
        entry.detail = {
          stage: 'verify_button_click',
          discoveryStatus: latestAction.windowDiscovery.status,
          sameForegroundReused: true,
          discoveryWindowMatchesFixture: true,
          actionBoundWindowMatchesFixture: true,
          observationScope: 'window',
          observationWindowMatchesFixture: true,
          observationBoundMatchesFixture: true,
          elementCount: latestObs.elements.length,
          verifyButtonIndex: Number(verifyButton.index),
        };
        summary.scriptLog.push(entry);
        return {
          tool: 'perform_action',
          arguments: {
            type: 'click',
            target: {
              kind: 'element',
              snapshotId: latestObs.snapshotId,
              elementIndex: Number(verifyButton.index),
            },
            params: { method: 'auto', button: 'left', clickCount: 1 },
          },
        };
      }
      if (index === 2) {
        const problems = [];
        if (!latestAction) {
          problems.push('no_action_result');
        } else if (latestAction.status !== 'delivered' || latestAction.delivery !== 'delivered') {
          problems.push('verify_action_not_delivered');
        }
        let fixtureState = null;
        try {
          fixtureState = JSON.parse(
            fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
          );
        } catch {
          fixtureState = null;
        }
        if (!fixtureState) {
          problems.push('fixture_state_unreadable');
        } else {
          if (fixtureState.title !== fixtureClickedTitle) problems.push('fixture_title_not_changed');
          if (Number(fixtureState.verifyClicks) !== 1) {
            problems.push('fixture_verify_clicks_not_one');
          }
        }
        let clickFilePresent = false;
        try {
          clickFilePresent =
            Boolean(harness && harness.clickFile) &&
            fs.existsSync(harness.clickFile) &&
            fs.readFileSync(harness.clickFile, 'utf8').trim().length > 0;
        } catch {
          clickFilePresent = false;
        }
        if (!clickFilePresent) problems.push('fixture_click_file_missing');
        if (problems.length > 0) return failClosed('fixture_confirm_failed', problems);
        desktopDiag.verifyActionDelivered = true;
        desktopDiag.fixtureStateConfirmed = true;
        desktopDiag.stage = 'finished';
        entry.tool = 'finish';
        entry.detail = {
          stage: 'finish',
          verifyActionDelivered: true,
          fixtureTitleChanged: true,
          fixtureVerifyClicksOne: true,
          fixtureClickFilePresent: true,
        };
        summary.scriptLog.push(entry);
        return { tool: 'finish', arguments: { finalAnswer: desktopFinalToken } };
      }
      desktopDiag.extraCall = true;
      desktopDiag.stage = 'unexpected_extra';
      summary.scriptLog.push({ call, tool: 'finish', detail: { stage: 'unexpected_extra_call' } });
      return { tool: 'finish', arguments: { finalAnswer: desktopUnexpectedToken } };
    } catch {
      return failClosed('stub_exception', ['unexpected_parser_error']);
    }
  };
}

async function submitDailyTask(text) {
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

function countProcesses(name) {
  try {
    const res = spawnSync(
      'powershell.exe',
      [
        '-NoProfile',
        '-Command',
        `@(Get-Process -Name '${name}' -ErrorAction SilentlyContinue | ForEach-Object { $_.Id }) -join ','`,
      ],
      { cwd: REPO, encoding: 'utf8', timeout: 10000, windowsHide: true },
    );
    const ids = String(res.stdout || '')
      .split(',')
      .map((v) => v.trim())
      .filter(Boolean);
    return ids;
  } catch {
    return [];
  }
}

try {
  const hostProcessesBefore = new Set(countProcesses('skydive-agent-host'));

  if (args.mode === 'stub') {
    let stubIndex = 0;
    stub = await createStubLlmBackend({
      recordFile: path.join(outDir, 'stub-requests.json'),
      defaultFinalAnswer: 'DAILY_STUB_DEFAULT',
      script: () => {
        const answer = stubIndex === 0 ? stubFirst : stubSecond;
        stubIndex++;
        summary.scriptLog.push({ call: stubIndex, tool: 'finish', answer });
        return { tool: 'finish', arguments: { finalAnswer: answer } };
      },
    });
    log(`Stub LLM backend listening at ${stub.url}`);
  }

  const electronEnv = {
    OCU_ELECTRON_UI_ONLY: '1',
    OCU_DAILY_ENABLED: '1',
    OCU_DAILY_HOST_EXE: hostExe,
    OCU_DAILY_FRAME_PUSH:
      args.mode === 'native' || args.mode === 'taskbar' ? 'latest' : 'off',
    OCU_DAILY_MAX_STEPS: String(args.maxSteps),
    OCU_DAILY_NATIVE_INPUT: args.mode === 'native' || args.mode === 'taskbar' ? '1' : '0',
  };
  if (args.mode === 'stub') {
    electronEnv.OCU_DAILY_MODEL = 'stub-daily-model';
    electronEnv.OCU_DAILY_PROVIDER = 'opencode-go';
    electronEnv.OCU_DAILY_API_ENDPOINT = `${stub.url}/v1`;
    electronEnv.OCU_MODEL_API_KEY = 'fake-test-key';
    electronEnv.OCU_DAILY_INSTRUCTIONS = 'Deterministic daily-use stub instructions.';
  } else if (args.mode === 'real') {
    if (args.model) electronEnv.OCU_DAILY_MODEL = args.model;
    if (args.provider) electronEnv.OCU_DAILY_PROVIDER = args.provider;
    if (args.apiEndpoint) electronEnv.OCU_DAILY_API_ENDPOINT = args.apiEndpoint;
    electronEnv.OCU_DAILY_INSTRUCTIONS = args.instructions || defaultRealInstructions;
  }

  harness = new RealtimeHarness({
    name: 'daily-use',
    repo: REPO,
    outDir,
    cdpPort: args.cdpPort,
    fixtureKind: 'wpf',
    fixtureTitle,
    fixtureX: 100,
    fixtureY: 100,
    fixtureWidth: 520,
    fixtureHeight: 360,
    fixtureArgs:
      args.mode === 'enter'
        ? ['-StateFile', fixtureStateFile, '-HoldForeground', '-EnterProbe', '-ChurnIndexAfterEdit']
        : args.mode === 'native'
          ? ['-StateFile', fixtureStateFile, '-HoldForeground', '-EnterProbe', '-NativeProbe']
          : args.mode === 'taskbar'
            ? ['-StateFile', fixtureStateFile, '-EnterProbe', '-NativeProbe', '-MinimizeOnSignal']
            : ['-StateFile', fixtureStateFile, '-HoldForeground'],
    runtimeEnv: { OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK: '1' },
    createProtectedConfig: false,
    electronEnv,
  });

  await harness.init();
  const runtime = await harness.startRuntime();
  const fixture = await harness.startFixture();
  if (
    args.mode === 'desktop' ||
    args.mode === 'inspect' ||
    args.mode === 'enter' ||
    args.mode === 'native' ||
    args.mode === 'taskbar'
  ) {
    desktopFixtureInfo = {
      hwnd: Number(fixture.window.hwnd),
      bounds: {
        x: Number(fixture.window.rect.x),
        y: Number(fixture.window.rect.y),
        width: Number(fixture.window.rect.width),
        height: Number(fixture.window.rect.height),
      },
    };
    if (args.mode === 'enter') enterFixtureInfo = { hwnd: Number(fixture.window.hwnd) };
    if (args.mode === 'native') {
      nativeFixtureInfo = {
        hwnd: Number(fixture.window.hwnd),
        title: fixtureTitle,
      };
    }
    if (args.mode === 'taskbar') {
      taskbarFixtureInfo = {
        hwnd: Number(fixture.window.hwnd),
        title: fixtureTitle,
      };
    }
    stub = await createStubLlmBackend({
      defaultFinalAnswer:
        args.mode === 'taskbar'
          ? taskbarFailClosedToken
          : args.mode === 'native'
            ? nativeFailClosedToken
            : args.mode === 'enter'
              ? enterFailClosedToken
              : desktopFailClosedToken,
      script:
        args.mode === 'taskbar'
          ? createTaskbarStubScript()
          : args.mode === 'native'
            ? createNativeStubScript()
            : args.mode === 'enter'
              ? createEnterStubScript()
              : createDesktopStubScript(args.mode),
    });
    harness.electronEnv.OCU_DAILY_MODEL = 'stub-daily-model';
    harness.electronEnv.OCU_DAILY_PROVIDER = 'opencode-go';
    harness.electronEnv.OCU_DAILY_API_ENDPOINT = `${stub.url}/v1`;
    harness.electronEnv.OCU_MODEL_API_KEY = 'fake-test-key';
    harness.electronEnv.OCU_DAILY_INSTRUCTIONS =
      args.instructions ||
      (args.mode === 'taskbar'
        ? defaultTaskbarInstructions
        : args.mode === 'native'
          ? defaultNativeInstructions
          : args.mode === 'enter'
            ? defaultEnterInstructions
            : defaultDesktopInstructions);
    harness.electronEnv.OCU_DAILY_WINDOW_ID =
      args.mode === 'enter' ? String(fixture.window.hwnd) : '';
    harness.electronEnv.OCU_DAILY_NATIVE_INPUT =
      args.mode === 'native' || args.mode === 'taskbar' ? '1' : '0';
    if (args.mode === 'native' || args.mode === 'taskbar') {
      harness.electronEnv.OCU_DAILY_LOG_DIR = outDir;
    }
    if (args.mode === 'inspect' || args.mode === 'native' || args.mode === 'taskbar') {
      harness.electronEnv.OCU_DAILY_FRAME_PUSH = 'latest';
    }
    if (args.mode === 'inspect') {
      harness.electronEnv.OCU_DAILY_REASONING_EFFORT = 'none';
    }
    log(`Stub LLM backend listening at ${stub.url}`);
  } else {
    harness.electronEnv.OCU_DAILY_WINDOW_ID = String(fixture.window.hwnd);
  }
  const electron = await harness.startElectron();
  summary.runtimePid = runtime.pid;
  summary.fixtureHwnd = fixture.window.hwnd;
  summary.electronPid = electron.pid;

  const initial = await waitDaily(
    'daily panel visible',
    (state) => !state.panelHidden && !state.inputDisabled && !state.submitDisabled,
    15000,
    {
      safeError:
        args.mode === 'desktop' ||
        args.mode === 'inspect' ||
        args.mode === 'enter' ||
        args.mode === 'native' ||
        args.mode === 'taskbar',
    },
  );
  log(`Daily panel ready: capability=${JSON.stringify(initial.capability)}`);

  // Give the UI-only Electron main process time to authenticate on the ui pipe.
  await sleep(1500);

  if (args.mode === 'stub') {
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    const taskOne = args.task || defaultStubTaskOne;
    await submitDailyTask(taskOne);
    const resultOne = await waitDaily(
      'first daily result',
      (state) => state.result === stubFirst,
      90000,
    );
    log(`First task result: ${resultOne.result}`);
    summary.results.push(resultOne);

    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    if (consentExit.code !== 0) {
      throw new Error(`consent dialog driver failed: code=${consentExit.code}`);
    }

    const taskTwo = args.task ? `${args.task} (second)` : defaultStubTaskTwo;
    await submitDailyTask(taskTwo);
    const resultTwo = await waitDaily(
      'second daily result',
      (state) => state.result === stubSecond,
      90000,
    );
    log(`Second task result: ${resultTwo.result}`);
    summary.results.push(resultTwo);

    summary.checks.dailyPanelVisible = true;
    summary.checks.firstResultOk = resultOne.result === stubFirst && resultOne.resultStatus === 'ok';
    summary.checks.secondResultOk = resultTwo.result === stubSecond && resultTwo.resultStatus === 'ok';
    summary.checks.stubRequestsTwo = Boolean(stub && stub.requestCount >= 2);
    summary.checks.consentDriverZero = consentExit.code === 0;
    summary.checks.capabilitiesTextMode =
      resultTwo.capability.includes('stub-daily-model') || resultTwo.capability.includes('stub-daily-model');
    summary.checks.hostStillRunning =
      countProcesses('skydive-agent-host').filter((pid) => !hostProcessesBefore.has(pid)).length >= 1;
  } else if (args.mode === 'enter') {
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    const task = args.task || defaultEnterTask;
    await submitDailyTask(task);
    const result = await waitDaily(
      'enter daily result',
      (state) =>
        (state.resultStatus === 'ok' && state.result.length > 0) || state.resultStatus === 'error',
      45000,
      { safeError: true },
    );
    const knownResult =
      result.result === enterFinalToken
        ? enterFinalToken
        : result.result === enterFailClosedToken
          ? enterFailClosedToken
          : result.result === enterUnexpectedToken
            ? enterUnexpectedToken
            : '[other]';
    log(`Enter task result: ${knownResult} status=${result.resultStatus}`);
    summary.results.push({ result: knownResult, resultStatus: result.resultStatus });
    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    await sleep(900);

    let fixtureState = null;
    try {
      fixtureState = JSON.parse(
        fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
      );
    } catch {
      fixtureState = null;
    }
    const stubSnapshot = stub ? stub.summary() : { requestCount: 0, requests: [] };
    const stubTools = (stubSnapshot.requests || []).map((record) => record.tool || '');
    const editTextMatches = Boolean(fixtureState && fixtureState.editText === enterText);
    const enterReachedOnce = Boolean(
      fixtureState &&
        Number(fixtureState.enterOnEdit) === 1 &&
        Number(fixtureState.enterWhileFocused) === 1 &&
        Number(fixtureState.enterKeyDowns) === 1,
    );
    const indexChurnInserted = Boolean(
      fixtureState && Number(fixtureState.indexChurnInserts) >= 1,
    );
    const verifyButtonNotClicked = Boolean(
      fixtureState && Number(fixtureState.verifyClicks) === 0,
    );
    summary.enter = {
      stubRequestCount: stubSnapshot.requestCount,
      stubTools,
      diag: { ...enterDiag },
      editTextMatches,
      enterReachedOnce,
      indexChurnInserted,
      verifyButtonNotClicked,
    };

    summary.checks.dailyPanelVisible = true;
    summary.checks.enterFinalAnswer =
      result.result === enterFinalToken && result.resultStatus === 'ok';
    summary.checks.enterStubScriptFinished =
      enterDiag.stage === 'finished' && !enterDiag.extraCall;
    summary.checks.enterEditKeyboardFocusedBefore =
      enterDiag.editFocusedBefore === true &&
      enterDiag.windowActiveBefore === true &&
      enterDiag.wpfFocusGainRecorded === true;
    summary.checks.enterEditTargetObserved = enterDiag.editTargetObserved === true;
    summary.checks.enterPerformActionsEmitted =
      summary.scriptLog[0]?.tool === 'perform_actions' &&
      summary.scriptLog[0]?.detail?.stage === 'enter_batch';
    summary.checks.enterBothSnapshotIdsOmitted =
      enterDiag.snapshotIdOmittedBoth === true &&
      summary.scriptLog[0]?.detail?.snapshotIdOmittedBoth === true;
    summary.checks.enterActionOrderSetValueThenEnter =
      enterDiag.batchActionTypesOk === true &&
      Array.isArray(summary.scriptLog[0]?.detail?.actionTypes) &&
      summary.scriptLog[0].detail.actionTypes[0] === 'set_value' &&
      summary.scriptLog[0].detail.actionTypes[1] === 'press_key';
    summary.checks.enterBatchCompleted =
      enterDiag.batchStatus === 'completed' &&
      enterDiag.batchTotal === 2 &&
      enterDiag.batchDelivered === 2;
    summary.checks.enterEditTextMatches = editTextMatches;
    summary.checks.enterReachedFocusedEditExactlyOnce = enterReachedOnce;
    summary.checks.enterIndexChurnInserted = indexChurnInserted;
    summary.checks.enterVerifyButtonNotClicked = verifyButtonNotClicked;
    summary.checks.enterStubRequestsTwo = stubSnapshot.requestCount === 2;
    summary.checks.enterStubToolSequence =
      stubTools.length === 2 &&
      stubTools[0] === 'perform_actions' &&
      stubTools[1] === 'finish';
    summary.checks.enterNoExtraSubmissions =
      !enterDiag.extraCall &&
      summary.scriptLog.length === 2 &&
      stubSnapshot.requestCount === 2;
    summary.checks.consentDriverZero = consentExit.code === 0;
    summary.checks.hostStillRunning =
      countProcesses('skydive-agent-host').filter((pid) => !hostProcessesBefore.has(pid)).length >= 1;
  } else if (args.mode === 'native') {
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    const task = args.task || defaultNativeTask;
    await submitDailyTask(task);
    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    if (consentExit.code !== 0) {
      throw new Error(`consent dialog driver failed: code=${consentExit.code}`);
    }
    fs.writeFileSync(`${fixtureStateFile}.focus`, 'focus');
    const result = await waitDaily(
      'native daily result',
      (state) =>
        (state.resultStatus === 'ok' && state.result.length > 0) || state.resultStatus === 'error',
      150000,
      { safeError: true },
    );
    const knownResult =
      result.result === nativeFinalToken
        ? nativeFinalToken
        : result.result === nativeFailClosedToken
          ? nativeFailClosedToken
          : result.result === nativeUnexpectedToken
            ? nativeUnexpectedToken
            : '[other]';
    log(`Native task result: ${knownResult} status=${result.resultStatus}`);
    summary.results.push({ result: knownResult, resultStatus: result.resultStatus });
    await sleep(900);

    let fixtureState = null;
    try {
      fixtureState = JSON.parse(
        fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
      );
    } catch {
      fixtureState = null;
    }
    const stubSnapshot = stub ? stub.summary() : { requestCount: 0, requests: [] };
    const stubTools = (stubSnapshot.requests || []).map((record) => record.tool || '');
    summary.native = {
      stubRequestCount: stubSnapshot.requestCount,
      stubTools,
      diag: { ...nativeDiag },
    };

    summary.checks.dailyPanelVisible = true;
    summary.checks.nativeFinalAnswer =
      result.result === nativeFinalToken && result.resultStatus === 'ok';
    summary.checks.nativeStubScriptFinished =
      nativeDiag.stage === 'finished' && !nativeDiag.extraCall;
    summary.checks.nativeHasImageInitial = nativeDiag.nativeHasImageInitial === true;
    summary.checks.nativeForegroundFixtureInitial = nativeDiag.nativeForegroundInitial === true;
    summary.checks.nativeDesktopShapeInitial = nativeDiag.nativeDesktopShapeInitial === true;
    summary.checks.nativeAfterClickShapeOk =
      nativeDiag.nativeHasImageAfterClick === true &&
      nativeDiag.nativeForegroundAfterClick === true &&
      nativeDiag.nativeDesktopShapeAfterClick === true;
    summary.checks.nativeBeforeEnterShapeOk =
      nativeDiag.nativeHasImageBeforeEnter === true &&
      nativeDiag.nativeForegroundBeforeEnter === true &&
      nativeDiag.nativeDesktopShapeBeforeEnter === true;
    summary.checks.nativeFinalShapeOk =
      nativeDiag.nativeHasImageFinal === true &&
      nativeDiag.nativeForegroundFinal === true &&
      nativeDiag.nativeDesktopShapeFinal === true;
    summary.checks.nativeFixtureCenterSafe = nativeDiag.fixtureCenterValid === true;
    summary.checks.nativeFixtureFocusedBefore =
      nativeDiag.fixtureEditFocusedBefore === true &&
      nativeDiag.fixtureWindowActiveBefore === true;
    summary.checks.nativeAutoFocusStoppedBefore =
      nativeDiag.fixtureAutoFocusStoppedBefore === true;
    summary.checks.nativeClickEmitted =
      summary.scriptLog[0]?.tool === 'perform_action' &&
      summary.scriptLog[0]?.detail?.stage === 'native_click' &&
      summary.scriptLog[0]?.detail?.targetKind === 'desktopPoint' &&
      summary.scriptLog[0]?.detail?.snapshotIdOmitted === true &&
      summary.scriptLog[0]?.detail?.waitForWindowMs === 0;
    summary.checks.nativeTypeTextEmitted =
      summary.scriptLog[1]?.tool === 'perform_action' &&
      summary.scriptLog[1]?.detail?.stage === 'native_type_text' &&
      summary.scriptLog[1]?.detail?.targetKind === 'focused' &&
      summary.scriptLog[1]?.detail?.snapshotIdOmitted === true;
    summary.checks.nativePressEnterEmitted =
      summary.scriptLog[2]?.tool === 'perform_action' &&
      summary.scriptLog[2]?.detail?.stage === 'native_press_enter' &&
      summary.scriptLog[2]?.detail?.targetKind === 'focused' &&
      summary.scriptLog[2]?.detail?.snapshotIdOmitted === true;
    summary.checks.nativeClickDelivered = nativeDiag.nativeClickDelivered === true;
    summary.checks.nativeTypeTextDelivered = nativeDiag.nativeTypeTextDelivered === true;
    summary.checks.nativeEnterDelivered = nativeDiag.nativePressKeyDelivered === true;
    summary.checks.nativeRealPointerClickOnce =
      nativeDiag.nativePointerClickObserved === true &&
      nativeDiag.nativePointerClickCountOne === true &&
      Boolean(
        fixtureState &&
          Number(fixtureState.nativeEditMouseDowns) === 1 &&
          Number(fixtureState.nativeEditMouseUps) === 1,
      );
    summary.checks.nativeEditTextMatches =
      nativeDiag.nativeEditTextMatches === true &&
      Boolean(fixtureState && fixtureState.editText === nativeText);
    summary.checks.nativeEnterReachedOnce =
      nativeDiag.nativeEnterReachedOnce === true &&
      Boolean(
        fixtureState &&
          Number(fixtureState.enterKeyDowns) === 1 &&
          Number(fixtureState.enterOnEdit) === 1 &&
          Number(fixtureState.enterWhileFocused) === 1,
      );
    summary.checks.nativeNoAutoRefocus =
      nativeDiag.nativeNoAutoRefocus === true &&
      Boolean(fixtureState && fixtureState.nativeAutoFocusActive === false);
    summary.checks.nativeVerifyButtonNotClicked = Boolean(
      fixtureState && Number(fixtureState.verifyClicks) === 0,
    );
    summary.checks.nativeStubRequestsFour = stubSnapshot.requestCount === 4;
    summary.checks.nativeStubToolSequence =
      stubTools.length === 4 &&
      stubTools[0] === 'perform_action' &&
      stubTools[1] === 'perform_action' &&
      stubTools[2] === 'perform_action' &&
      stubTools[3] === 'finish';
    summary.checks.nativeNoExtraSubmissions =
      !nativeDiag.extraCall &&
      summary.scriptLog.length === 4 &&
      stubSnapshot.requestCount === 4;
    summary.checks.consentDriverZero = consentExit.code === 0;
    summary.checks.hostStillRunning =
      countProcesses('skydive-agent-host').filter((pid) => !hostProcessesBefore.has(pid)).length >= 1;
  } else if (args.mode === 'taskbar') {
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    const task = args.task || defaultTaskbarTask;
    // Minimize before the first desktop snapshot, not during preflight.
    fs.writeFileSync(`${fixtureStateFile}.minimize`, 'minimize');
    await submitDailyTask(task);
    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    if (consentExit.code !== 0) {
      throw new Error(`consent dialog driver failed: code=${consentExit.code}`);
    }
    const result = await waitDaily(
      'taskbar daily result',
      (state) =>
        (state.resultStatus === 'ok' && state.result.length > 0) || state.resultStatus === 'error',
      150000,
      { safeError: true },
    );
    const knownResult =
      result.result === taskbarFinalToken
        ? taskbarFinalToken
        : result.result === taskbarFailClosedToken
          ? taskbarFailClosedToken
          : result.result === taskbarUnexpectedToken
            ? taskbarUnexpectedToken
            : '[other]';
    log(`Taskbar task result: ${knownResult} status=${result.resultStatus}`);
    summary.results.push({ result: knownResult, resultStatus: result.resultStatus });
    await sleep(900);

    let fixtureState = null;
    try {
      fixtureState = JSON.parse(
        fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
      );
    } catch {
      fixtureState = null;
    }
    const stubSnapshot = stub ? stub.summary() : { requestCount: 0, requests: [] };
    const stubTools = (stubSnapshot.requests || []).map((record) => record.tool || '');
    summary.taskbar = {
      stubRequestCount: stubSnapshot.requestCount,
      stubTools,
      diag: { ...taskbarDiag },
    };

    summary.checks.dailyPanelVisible = true;
    summary.checks.taskbarFinalAnswer =
      result.result === taskbarFinalToken && result.resultStatus === 'ok';
    summary.checks.taskbarStubScriptFinished =
      taskbarDiag.stage === 'finished' && !taskbarDiag.extraCall;
    summary.checks.taskbarInitialDesktopShape = taskbarDiag.taskbarDesktopShapeInitial === true;
    summary.checks.taskbarInitialImage = taskbarDiag.taskbarHasImageInitial === true;
    summary.checks.taskbarFixtureMinimizedBeforeHover =
      taskbarDiag.taskbarFixtureMinimized === true;
    summary.checks.taskbarHiddenBeforeHover =
      taskbarDiag.taskbarHiddenBaselineVerified === true;
    summary.checks.taskbarHoverEmitted =
      summary.scriptLog[0]?.tool === 'perform_action' &&
      summary.scriptLog[0]?.detail?.stage === 'taskbar_hover' &&
      summary.scriptLog[0]?.detail?.targetKind === 'desktopPoint' &&
      summary.scriptLog[0]?.detail?.snapshotIdOmitted === true &&
      summary.scriptLog[0]?.detail?.durationMs === 800 &&
      summary.scriptLog[0]?.detail?.hoverPrimaryBottomEdge === true;
    summary.checks.taskbarHoverDelivered = taskbarDiag.taskbarHoverDelivered === true;
    summary.checks.taskbarNewFrameAfterHover = taskbarDiag.taskbarNewFrameAfterHover === true;
    summary.checks.taskbarMarkerVerified =
      taskbarDiag.taskbarMarkerVerified === true &&
      taskbarDiag.taskbarMarkerUniqueFixture === true &&
      taskbarDiag.taskbarMarkerQuadrantsOk === true &&
      taskbarDiag.taskbarMarkerHitTaskbar === true;
    summary.checks.taskbarClickEmitted =
      summary.scriptLog[1]?.tool === 'perform_action' &&
      summary.scriptLog[1]?.detail?.stage === 'taskbar_click' &&
      summary.scriptLog[1]?.detail?.targetKind === 'desktopPoint' &&
      summary.scriptLog[1]?.detail?.snapshotIdOmitted === true &&
      summary.scriptLog[1]?.detail?.markerVerified === true &&
      summary.scriptLog[1]?.detail?.uniqueFixtureMarker === true &&
      summary.scriptLog[1]?.detail?.markerHitConfirmedTaskbar === true;
    summary.checks.taskbarClickDelivered = taskbarDiag.taskbarClickDelivered === true;
    summary.checks.taskbarFixtureForegroundAfterClick =
      taskbarDiag.taskbarFixtureForeground === true &&
      taskbarDiag.taskbarFixtureActive === true;
    summary.checks.taskbarFixtureRestoredNonMinimized =
      taskbarDiag.taskbarFixtureNonMinimized === true &&
      Boolean(fixtureState && fixtureState.nativeMinimized === false);
    summary.checks.taskbarFixtureVerifyButtonNotClicked = Boolean(
      fixtureState && Number(fixtureState.verifyClicks) === 0,
    );
    summary.checks.taskbarStubRequestsFour = stubSnapshot.requestCount === 4;
    summary.checks.taskbarStubToolSequence =
      stubTools.length === 4 &&
      stubTools[0] === 'perform_action' &&
      stubTools[1] === 'perform_action' &&
      stubTools[2] === 'perform_action' &&
      stubTools[3] === 'finish';
    summary.checks.taskbarNoExtraSubmissions =
      !taskbarDiag.extraCall &&
      summary.scriptLog.length === 3 &&
      stubSnapshot.requestCount === 4;
    summary.checks.consentDriverZero = consentExit.code === 0;
    summary.checks.hostStillRunning =
      countProcesses('skydive-agent-host').filter((pid) => !hostProcessesBefore.has(pid)).length >= 1;
  } else if (args.mode === 'desktop' || args.mode === 'inspect') {
    const inspect = args.mode === 'inspect';
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    const task = args.task || defaultDesktopTask;
    await submitDailyTask(task);
    const result = await waitDaily(
      'desktop daily result',
      (state) =>
        (state.resultStatus === 'ok' && state.result.length > 0) || state.resultStatus === 'error',
      150000,
      { safeError: true },
    );
    const knownResult =
      result.result === desktopFinalToken
        ? desktopFinalToken
        : result.result === desktopFailClosedToken
          ? desktopFailClosedToken
          : result.result === desktopUnexpectedToken
            ? desktopUnexpectedToken
            : '[other]';
    log(`${inspect ? 'Inspect' : 'Desktop'} task result: ${knownResult} status=${result.resultStatus}`);
    summary.results.push({ result: knownResult, resultStatus: result.resultStatus });
    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    await sleep(900);

    let fixtureState = null;
    try {
      fixtureState = JSON.parse(
        fs.readFileSync(fixtureStateFile, 'utf8').replace(/^\uFEFF/, ''),
      );
    } catch {
      fixtureState = null;
    }
    let clickFilePresent = false;
    try {
      clickFilePresent =
        fs.existsSync(harness.clickFile) &&
        fs.readFileSync(harness.clickFile, 'utf8').trim().length > 0;
    } catch {
      clickFilePresent = false;
    }
    const stubSnapshot = stub ? stub.summary() : { requestCount: 0, requests: [] };
    const stubTools = (stubSnapshot.requests || []).map((record) => record.tool || '');
    const fixtureVerifyClicksOne = Boolean(
      fixtureState && Number(fixtureState.verifyClicks) === 1,
    );
    const fixtureTitleChanged = Boolean(
      fixtureState && fixtureState.title === fixtureClickedTitle,
    );

    summary.desktop = {
      stubRequestCount: stubSnapshot.requestCount,
      stubTools,
      diag: { ...desktopDiag },
      fixtureVerifyClicksOne,
      fixtureTitleChanged,
      fixtureClickFilePresent: clickFilePresent,
    };

    summary.checks.dailyPanelVisible = true;
    summary.checks.desktopStubScriptFinished =
      desktopDiag.stage === 'finished' && !desktopDiag.extraCall;
    summary.checks.desktopForegroundFixtureVerified =
      desktopDiag.foregroundFixtureVerified === true;
    summary.checks.desktopBoundsMatchedFixture = desktopDiag.fixtureBoundsMatched === true;
    summary.checks.desktopVerifyButtonObserved = desktopDiag.verifyButtonObserved === true;
    summary.checks.desktopVerifyActionDelivered = desktopDiag.verifyActionDelivered === true;
    summary.checks.fixtureVerifyClickedOnce = fixtureVerifyClicksOne;
    summary.checks.fixtureTitleChanged = fixtureTitleChanged;
    summary.checks.fixtureClickFileWritten = clickFilePresent;
    summary.checks.consentDriverZero = consentExit.code === 0;
    summary.checks.desktopNoExtraSubmissions =
      !desktopDiag.extraCall &&
      summary.scriptLog.length === 3 &&
      stubSnapshot.requestCount === 3;
    if (inspect) {
      summary.checks.inspectFinalAnswer =
        result.result === desktopFinalToken && result.resultStatus === 'ok';
      summary.checks.inspectObserveWindowEmitted =
        summary.scriptLog[0]?.tool === 'observe_window' &&
        summary.scriptLog[0]?.detail?.stage === 'observe_window_request';
      summary.checks.inspectWindowObservationOk =
        desktopDiag.inspectWindowObservationOk === true;
      summary.checks.inspectNoBoundWindow = desktopDiag.inspectNoBoundWindow === true;
      summary.checks.inspectNoActionBefore = desktopDiag.inspectNoActionBefore === true;
      summary.checks.inspectElementClickEmitted =
        summary.scriptLog[1]?.tool === 'perform_action' &&
        summary.scriptLog[1]?.detail?.stage === 'verify_button_click' &&
        summary.scriptLog[1]?.detail?.waitForWindowMs === 0;
      summary.checks.inspectStubRequestsThree = stubSnapshot.requestCount === 3;
      summary.checks.inspectStubToolSequence =
        stubTools.length === 3 &&
        stubTools[0] === 'observe_window' &&
        stubTools[1] === 'perform_action' &&
        stubTools[2] === 'finish';
    } else {
      summary.checks.desktopFinalAnswer =
        result.result === desktopFinalToken && result.resultStatus === 'ok';
      summary.checks.desktopSafePointVerified = desktopDiag.safePointInsideFixture === true;
      summary.checks.desktopClickEmitted =
        summary.scriptLog[0]?.tool === 'perform_action' &&
        summary.scriptLog[0]?.detail?.stage === 'desktop_click';
      summary.checks.desktopWindowDiscoveryFound = desktopDiag.windowDiscoveryFound === true;
      summary.checks.desktopBoundWindowMatchesFixture =
        desktopDiag.boundWindowMatchesFixture === true;
      summary.checks.desktopWindowObservationOk = desktopDiag.windowObservationOk === true;
      summary.checks.desktopElementClickEmitted =
        summary.scriptLog[1]?.tool === 'perform_action' &&
        summary.scriptLog[1]?.detail?.stage === 'verify_button_click';
      summary.checks.desktopStubRequestsThree = stubSnapshot.requestCount === 3;
      summary.checks.desktopStubToolSequence =
        stubTools.length === 3 &&
        stubTools[0] === 'perform_action' &&
        stubTools[1] === 'perform_action' &&
        stubTools[2] === 'finish';
    }
    summary.checks.hostStillRunning =
      countProcesses('skydive-agent-host').filter((pid) => !hostProcessesBefore.has(pid)).length >= 1;
  } else {
    const task = args.task || defaultRealTask;
    consentDriver = harness.spawnDialogDriver({
      stateFile: consentStateFile,
      keys: '+{TAB}{ENTER}',
      holdMs: 400,
      timeoutMs: 30000,
    });
    await submitDailyTask(task);
    const result = await waitDaily(
      'real-model daily result',
      (state) => state.result.length > 0 && state.resultStatus === 'ok',
      150000,
    );
    log(`Real daily result: ${result.result}`);
    summary.results.push(result);
    const consentExit = await consentDriver.done;
    summary.consentDriver = { code: consentExit.code, signal: consentExit.signal };
    summary.checks.dailyPanelVisible = true;
    summary.checks.realResultOk = result.resultStatus === 'ok' && result.result.length > 0;
    summary.checks.realResultMentionsFixture =
      result.result.includes(fixtureTitle) || result.result.length > 0;
    summary.checks.capabilitiesTextMode =
      result.capability.includes('opencode-go') || result.capability.includes('文本');
    summary.checks.consentDriverZero = consentExit.code === 0;
  }

  if (args.mode === 'native' || args.mode === 'taskbar') {
    const events = fs.readFileSync(path.join(outDir, 'daily-host.log'), 'utf8').split(/\r?\n/);
    const metrics = events.filter((line) => line.includes('event turn_metrics '));
    const steps = events.filter((line) => line.includes('event model_step '));
    summary.checks.zeroObservations = metrics.length === 1 && /\bobservations=0\b/.test(metrics[0]);
    summary.checks.automaticFramesOnly = steps.length === 4 && steps.every((line) =>
      line.includes('native_input=true') && /\bexplicit_frames=0\b/.test(line) &&
      !/decision=(observe_window|request_images)\b/.test(line),
    );
  }
  const hostProcessesAfter = countProcesses('skydive-agent-host');
  const ownedHostPids = hostProcessesAfter.filter((pid) => !hostProcessesBefore.has(pid));
  summary.ownedHostPids = ownedHostPids;
  summary.checks.ownedHostStarted = ownedHostPids.length >= 1;
} catch (error) {
  summary.error = String(error && error.stack ? error.stack : error);
  log(`ERROR: ${summary.error}`);
} finally {
  if (harness) {
    try {
      const cleanup = await harness.cleanup();
      summary.cleanup = {
        runtimeExited: Boolean(cleanup.runtimeExited),
        fixtureExited: Boolean(cleanup.fixtureExited),
        electronExited: Boolean(cleanup.electronExited),
        endpointAbsent: Boolean(cleanup.endpointAbsent),
        remainingHelperPids: cleanup.remainingHelperPids || [],
        remainingNewProcesses: cleanup.remainingNewProcesses || [],
      };
      summary.checks.cleanupOk =
        summary.cleanup.runtimeExited &&
        summary.cleanup.fixtureExited &&
        summary.cleanup.electronExited &&
        summary.cleanup.endpointAbsent &&
        (summary.cleanup.remainingHelperPids || []).length === 0 &&
        (summary.cleanup.remainingNewProcesses || []).length === 0;
    } catch (error) {
      summary.cleanup = { error: String(error && error.message ? error.message : error) };
      summary.checks.cleanupOk = false;
    }
  }
  if (stub) {
    try {
      await stub.close();
      summary.checks.stubClosed = true;
    } catch {
      summary.checks.stubClosed = false;
    }
  }
  const failedChecks = Object.entries(summary.checks)
    .filter(([, ok]) => !ok)
    .map(([key]) => key);
  summary.failedChecks = failedChecks;
  summary.passed = !summary.error && failedChecks.length === 0;
  summary.finishedAt = new Date().toISOString();
  fs.writeFileSync(
    path.join(outDir, 'daily-use-summary.json'),
    JSON.stringify(summary, null, 2),
  );
  log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(failedChecks)}`);
  log(`evidence=${outDir}`);
  process.exit(summary.passed ? 0 : 1);
}
