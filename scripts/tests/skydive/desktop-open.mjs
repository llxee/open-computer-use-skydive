// Real M-7 desktop opening probe (no model provider required):
// runtime serve -> baseline desktop observe -> desktopPoint hover at the
// bottom edge -> realtime Ctrl+Alt+E chord sent with the same press_key
// element payload as chord-action.mjs (foreground WPF fixture) -> Everything
// window/process evidence -> WM_CLOSE cleanup only when this probe started
// Everything -> real click on the taskbar clock (flyout opened/closed) ->
// real click on Start (menu observed, Notepad opened if hittable, closed via
// WM_CLOSE) -> pointer away -> final cleanup.
//
// This is the user-authorized real-desktop probe: it clicks only the taskbar
// clock and the Start button, closes every menu/flyout it opens, never changes
// a user setting and never touches Edge/fullscreen. Every point, window id,
// class, process and rect is recorded in the summary JSON.
//
// Usage: node scripts/tests/skydive/desktop-open.mjs [--out <dir>] [--cdp-port 9335]

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..', '..');
const WIN_SCRIPTS = path.join(SCRIPT_DIR, 'windows');
const HOTKEY = 'ctrl+alt+e';
const EDGE_TOLERANCE_PX = 2;
const REVEAL_WAIT_MS = 4000;
const HOTKEY_WAIT_MS = 5000;

function parseArgs(argv) {
  const out = { out: '', cdpPort: 9335 };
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
  args.out || path.join(os.tmpdir(), 'opencode', 'skydive-test', `desktop-open-${stamp}`),
);
fs.mkdirSync(outDir, { recursive: true });
const stateFile = path.join(outDir, 'fixture-state.json');
const chordFile = path.join(outDir, 'fixture-chord.txt');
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

const fixtureTitle = 'OCU M7 Desktop Open Probe';
const harness = new RealtimeHarness({
  name: 'desktop-open',
  repo: REPO,
  outDir,
  cdpPort: args.cdpPort,
  fixtureKind: 'wpf',
  fixtureTitle,
  fixtureX: 240,
  fixtureY: 180,
  fixtureWidth: 520,
  fixtureHeight: 420,
  fixtureArgs: [
    '-StateFile',
    stateFile,
    '-ChordOutFile',
    chordFile,
    '-ChordSpec',
    HOTKEY,
    '-HoldForeground',
  ],
  createProtectedConfig: false,
});

const summary = {
  outDir,
  startedAt: new Date().toISOString(),
  hotkey: HOTKEY,
  coordinateNote:
    'The virtual screen spans multiple monitors with different heights; the bottom-edge point is derived exactly from the observed virtualScreen (x = left + width/2, y = top + height - 2).',
  baseline: null,
  taskbar: {},
  everything: {},
  hotkeyProbe: {},
  pointerAway: {},
  fixtureStopped: null,
  checks: {},
  notApplicableChecks: [],
  failedChecks: [],
  cleanup: null,
  error: null,
  passed: false,
};
let socket = null;
let observationSeq = 0;
// Assigned once the controller pipe is connected so the finally block can
// still run best-effort menu cleanup after a mid-phase failure.
let call = null;
let runAction = null;
let observeDesktop = null;
let emergencyState = null;

// --- Real-desktop helpers (no user state is changed) -----------------------

const visibleWindowInfo = () => harness.runPowerShellJson('window-info.ps1', ['-AllVisible']);
const foregroundWindow = () => harness.runPowerShellJson('foreground-window.ps1', []);
const closeWindow = (hwnd) =>
  harness.runPowerShellJson('close-window.ps1', ['-Hwnd', String(hwnd)]);

const queryProcesses = (name) => {
  const command = [
    `$items = @(Get-Process ${name} -ErrorAction SilentlyContinue | ForEach-Object {`,
    "  [pscustomobject]@{ id = [int]$_.Id; processName = [string]$_.ProcessName; path = $(try { [string]$_.Path } catch { '' }); mainWindowHandle = [long]$_.MainWindowHandle; mainWindowTitle = [string]$_.MainWindowTitle }",
    '});',
    'ConvertTo-Json -InputObject @($items) -Compress',
  ].join(' ');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', command], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  });
  const text = (result.stdout || '').trim();
  if (!text) return [];
  const parsed = JSON.parse(text);
  return (Array.isArray(parsed) ? parsed : [parsed]).map((item) => ({
    id: Number(item.id),
    processName: item.processName,
    path: item.path || '',
    mainWindowHandle: Number(item.mainWindowHandle) || 0,
    mainWindowTitle: item.mainWindowTitle || '',
  }));
};

const everythingProcesses = () => queryProcesses('Everything');
const notepadProcesses = () => queryProcesses('notepad');

// Read-only check: is Ctrl+Alt+E registered as a system-wide hotkey right now?
// When free, the probe registers it for an instant and unregisters it again;
// when taken, RegisterHotKey fails with ERROR_HOTKEY_ALREADY_REGISTERED(1409).
const probeHotkeyRegistration = () => {
  const script = [
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Runtime.InteropServices;',
    'public class SkydiveHotkeyProbe {',
    '    [DllImport("user32.dll", SetLastError = true)] public static extern bool RegisterHotKey(IntPtr hWnd, int id, uint fsModifiers, uint vk);',
    '    [DllImport("user32.dll", SetLastError = true)] public static extern bool UnregisterHotKey(IntPtr hWnd, int id);',
    '}',
    '"@',
    '$id = 0x4F43',
    '$registered = [SkydiveHotkeyProbe]::RegisterHotKey([IntPtr]::Zero, $id, 0x0003, 0x45)',
    '$errorCode = [Runtime.InteropServices.Marshal]::GetLastWin32Error()',
    'if ($registered) { [void][SkydiveHotkeyProbe]::UnregisterHotKey([IntPtr]::Zero, $id) }',
    '[pscustomobject]@{ registeredNow = $registered; win32Error = $errorCode; alreadyRegistered = ((-not $registered) -and $errorCode -eq 1409) } | ConvertTo-Json -Compress',
  ].join('\n');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', script], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  });
  const text = (result.stdout || '').trim();
  if (!text) {
    return { parseError: true, stderr: (result.stderr || '').trim().slice(0, 600) };
  }
  try {
    return JSON.parse(text);
  } catch {
    return { parseError: true, raw: text.slice(0, 600) };
  }
};

// Samples the foreground window at ~20ms while the chord is injected so a
// brief activation (for example the hotkey's program) is not missed even when
// the foreground fixture immediately reclaims the foreground.
const startForegroundSampler = (durationMs) => {
  const script = [
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Runtime.InteropServices;',
    'using System.Text;',
    'public class SkydiveForegroundSampler {',
    '    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();',
    '    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint processId);',
    '    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int count);',
    '}',
    '"@',
    '$seen = New-Object System.Collections.Generic.List[string]',
    `$deadline = [DateTime]::UtcNow.AddMilliseconds(${Number(durationMs)})`,
    'while ([DateTime]::UtcNow -lt $deadline) {',
    '  $handle = [SkydiveForegroundSampler]::GetForegroundWindow()',
    '  [uint32]$ownerPid = 0',
    '  [void][SkydiveForegroundSampler]::GetWindowThreadProcessId($handle, [ref]$ownerPid)',
    '  $text = New-Object System.Text.StringBuilder 256',
    '  [void][SkydiveForegroundSampler]::GetWindowText($handle, $text, 256)',
    '  $entry = "{0}|{1}|{2}" -f $handle.ToInt64(), $ownerPid, $text.ToString()',
    '  if ($seen.Count -eq 0 -or $seen[$seen.Count - 1] -ne $entry) { $seen.Add($entry) }',
    '  Start-Sleep -Milliseconds 20',
    '}',
    '$seen | ForEach-Object { $_ }',
  ].join('\n');
  const child = spawn('powershell.exe', ['-NoProfile', '-Command', script], {
    windowsHide: true,
    stdio: ['ignore', 'pipe', 'pipe'],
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
    child.on('error', (error) =>
      resolve({ code: null, signal: null, stdout, stderr: `${stderr}\n${String(error)}` }),
    );
  });
  return { child, done };
};

// Per-monitor DPI aware hit test for a physical-pixel point. Unlike the
// runtime's internal preflight this result is recorded, so the probe never
// clicks blind: a point that resolves to a non-taskbar window is refused.
const hitTestPoint = (point) => {
  const script = [
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Text;',
    'using System.Runtime.InteropServices;',
    'public class SkydiveHitTest {',
    '  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X; public int Y; }',
    '  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }',
    '  [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);',
    '  [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(POINT p);',
    '  [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr h, uint flags);',
    '  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint processId);',
    '  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder text, int count);',
    '  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT rect);',
    '}',
    '"@',
    '[void][SkydiveHitTest]::SetProcessDpiAwarenessContext([IntPtr](-4))',
    `$p = New-Object SkydiveHitTest+POINT; $p.X = ${Number(point.x)}; $p.Y = ${Number(point.y)}`,
    '$direct = [SkydiveHitTest]::WindowFromPoint($p)',
    '$root = [SkydiveHitTest]::GetAncestor($direct, 2)',
    'if ($root -eq [IntPtr]::Zero) { $root = $direct }',
    '$directClass = New-Object System.Text.StringBuilder 256; [void][SkydiveHitTest]::GetClassName($direct, $directClass, 256)',
    '$rootClass = New-Object System.Text.StringBuilder 256; [void][SkydiveHitTest]::GetClassName($root, $rootClass, 256)',
    '[uint32]$rootPid = 0; [void][SkydiveHitTest]::GetWindowThreadProcessId($root, [ref]$rootPid)',
    '$processName = ""; try { $processName = [string](Get-Process -Id $rootPid -ErrorAction Stop).ProcessName } catch { }',
    '$r = New-Object SkydiveHitTest+RECT; [void][SkydiveHitTest]::GetWindowRect($root, [ref]$r)',
    `[pscustomobject]@{ x = ${Number(point.x)}; y = ${Number(point.y)}; directHwnd = $direct.ToInt64(); directClass = $directClass.ToString(); rootHwnd = $root.ToInt64(); rootClass = $rootClass.ToString(); rootPid = [int]$rootPid; rootProcessName = $processName; rootRect = [ordered]@{ x = $r.Left; y = $r.Top; width = ($r.Right - $r.Left); height = ($r.Bottom - $r.Top) } } | ConvertTo-Json -Depth 4 -Compress`,
  ].join('\n');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', script], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  });
  const text = (result.stdout || '').trim();
  if (!text) return { parseError: true, stderr: (result.stderr || '').trim().slice(0, 600) };
  try {
    return JSON.parse(text);
  } catch {
    return { parseError: true, raw: text.slice(0, 600) };
  }
};

const isTaskbarHit = (hit, taskbarIds) => {
  if (!hit || hit.parseError) return false;
  if (taskbarIds.has(Number(hit.rootHwnd))) return true;
  return /^Shell_(Secondary)?TrayWnd$/.test(String(hit.rootClass || ''));
};

const normalizeWinInfo = (window) => ({
  hwnd: Number(window.hwnd),
  pid: Number(window.pid),
  title: window.title || '',
  className: window.className || '',
  rect: window.rect || null,
  visible: Boolean(window.visible),
});

const normalizeObserved = (window) => ({
  hwnd: Number(window.windowId),
  pid: Number(window.pid),
  processName: window.processName || '',
  title: window.windowTitle || '',
  className: window.windowClass || '',
  rect: window.bounds || null,
  shellRole: window.shellRole || '',
  hasTaskbar: Boolean(window.hasTaskbar),
  minimized: Boolean(window.minimized),
  foreground: Boolean(window.foreground),
});

const everythingMatches = (window, everythingPids) => {
  if (everythingPids.has(Number(window.pid))) return true;
  return /everything/i.test(String(window.title || '')) || /everything/i.test(String(window.className || ''));
};

const isTaskbarWindow = (window, taskbarIds) => {
  if (taskbarIds.has(Number(window.hwnd))) return true;
  if (String(window.shellRole || '') === 'taskbar') return true;
  return /^Shell_(Secondary)?TrayWnd$/.test(String(window.className || ''));
};

const rectKey = (rect) =>
  rect ? `${Number(rect.x)},${Number(rect.y)},${Number(rect.width)},${Number(rect.height)}` : 'none';

const bottomEdgeWindows = (windows, virtualScreen) => {
  if (!virtualScreen) return [];
  const vsLeft = Number(virtualScreen.x);
  const vsTop = Number(virtualScreen.y);
  const vsRight = vsLeft + Number(virtualScreen.width);
  const vsBottom = vsTop + Number(virtualScreen.height);
  return windows.filter((window) => {
    const rect = window.rect;
    if (!rect) return false;
    const width = Number(rect.width);
    const height = Number(rect.height);
    if (!(width > 0 && height > 0)) return false;
    const left = Number(rect.x);
    const top = Number(rect.y);
    const right = left + width;
    const bottom = top + height;
    if (right <= vsLeft || left >= vsRight || bottom <= vsTop || top >= vsBottom) return false;
    return bottom >= vsBottom - EDGE_TOLERANCE_PX;
  });
};

const compactWindow = (window) => ({
  hwnd: window.hwnd,
  pid: window.pid,
  title: window.title,
  className: window.className,
  rect: window.rect,
});

const readJsonIfPresent = (file) => {
  try {
    if (!fs.existsSync(file)) return null;
    return JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
  } catch {
    return null;
  }
};

const visibleWindowsNow = () => (visibleWindowInfo().windows || []).map(normalizeWinInfo);
const hwndSet = (windows) => new Set(windows.map((window) => Number(window.hwnd)));
const newWindowsSince = (windows, beforeSet) =>
  windows.filter((window) => !beforeSet.has(Number(window.hwnd)));

const summarizeObservation = (observation) => ({
  label: observation.label,
  at: observation.at,
  snapshotId: observation.snapshotId,
  virtualScreen: observation.virtualScreen,
  foregroundWindow: observation.foregroundWindow,
  taskbar: observation.taskbar,
  startMenu: observation.startMenu,
  desktopShell: observation.desktopShell,
  windows: observation.windows.map((window) => ({
    windowId: window.hwnd,
    pid: window.pid,
    processName: window.processName,
    windowTitle: window.title,
    windowClass: window.className,
    bounds: window.rect,
    shellRole: window.shellRole,
  })),
  elementCount: observation.elements.length,
  limitations: observation.limitations,
  truncated: observation.truncated,
  text: observation.text,
});

const findPrimaryTaskbar = (observation, infoWindows) => {
  const observed = (observation.windows || []).find(
    (window) => window.className === 'Shell_TrayWnd' && window.rect,
  );
  if (observed) return { source: 'observe', ...observed };
  const fromInfo = (infoWindows || []).find(
    (window) => window.className === 'Shell_TrayWnd' && window.rect,
  );
  if (fromInfo) return { source: 'window-info', ...fromInfo };
  const taskbarIds = new Set(((observation.taskbar && observation.taskbar.windowIds) || []).map(Number));
  const anyTaskbar = (infoWindows || []).find(
    (window) => taskbarIds.has(Number(window.hwnd)) && window.rect,
  );
  if (anyTaskbar) return { source: 'window-info-taskbar-id', ...anyTaskbar };
  return null;
};

const findStartElement = (elements) => {
  const candidates = (elements || []).filter((element) => {
    const label = `${element.name || ''} ${element.automationId || ''}`.toLowerCase();
    return /start|开始/.test(label) && element.frame;
  });
  return (
    candidates.find((element) => /button/i.test(String(element.controlType || ''))) ||
    candidates[0] ||
    null
  );
};

const findNotepadElement = (elements) =>
  (elements || []).find((element) => {
    const label = `${element.name || ''} ${element.automationId || ''}`.toLowerCase();
    return (
      /notepad|记事本/.test(label) &&
      element.frame &&
      Number(element.frame.width) > 0 &&
      Number(element.frame.height) > 0
    );
  }) || null;

const findNotepadElementIn = (elements, windowIds) => {
  const scoped =
    windowIds && windowIds.size > 0
      ? (elements || []).filter((element) => windowIds.has(Number(element.windowId)))
      : elements || [];
  return findNotepadElement(scoped);
};

const isStartMenuLikeWindow = (window, observation) => {
  const startIds = ((observation.startMenu && observation.startMenu.windowIds) || []).map(Number);
  if (startIds.includes(Number(window.hwnd))) return true;
  const label = `${window.title || ''} ${window.className || ''}`.toLowerCase();
  return /startmenu|startui|searchhost|searchapp|shellexperience|start11|startallback/.test(label);
};

const collectStartElementLabels = (observation) =>
  (observation.elements || []).slice(0, 60).map((element) => ({
    index: element.index,
    controlType: element.controlType,
    name: element.name,
    automationId: element.automationId,
    frame: element.frame,
  }));

const safeRunAction = async (streamId, action) => {
  const record = { streamId, action, result: null, error: null };
  if (!runAction) {
    record.error = 'controller pipe is not connected';
    return record;
  }
  try {
    record.result = await runAction(streamId, action);
  } catch (error) {
    record.error = String((error && error.message) || error);
  }
  return record;
};

// A desktop click is refused with action/stale_target when the foreground
// window changes between the observation and dispatch (the live desktop can
// change foreground on its own). That is environmental, not a security block,
// so retry a bounded number of times with a fresh observation each attempt.
const isStaleTarget = (record) =>
  Boolean(
    record &&
      record.result &&
      record.result.error &&
      record.result.error.ocuCode === 'action/stale_target',
  );

const clickDesktopPointWithRetries = async (streamBase, point, attempts, waitForWindowMs, guard = null) => {
  const records = [];
  if (guard) {
    const hit = hitTestPoint(point);
    const verdict = guard(hit) || { allowed: true };
    if (!verdict.allowed) {
      records.push({
        attempt: null,
        point,
        hit,
        blocked: verdict.reason,
        result: null,
        error: null,
      });
      return records;
    }
  }
  for (let attempt = 0; attempt < attempts; attempt++) {
    const observation = await observeDesktop(`${streamBase}-attempt-${attempt}`);
    const record = await safeRunAction(`${streamBase}-${attempt}`, {
      type: 'click',
      target: {
        kind: 'desktopPoint',
        snapshotId: observation.snapshotId,
        x: point.x,
        y: point.y,
      },
      params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs },
    });
    records.push({
      attempt,
      snapshotId: observation.snapshotId,
      foregroundWindow: observation.foregroundWindow,
      result: record.result,
      error: record.error,
    });
    if (record.result && record.result.status === 'ok') break;
    if (!isStaleTarget(record)) break;
    await sleep(800);
  }
  return records;
};

const pressEscapeOnWindow = async (hwnd, streamId) => {
  const record = { streamId, hwnd, snapshotId: null, element: null, result: null, error: null };
  if (!call || !runAction) {
    record.error = 'controller pipe is not connected';
    return record;
  }
  try {
    const response = await call('observe', { windowId: hwnd, maxElements: 200, textLimit: 500 });
    if (response.error) throw new Error(`window observe: ${JSON.stringify(response.error)}`);
    const snapshot = response.result;
    record.snapshotId = snapshot.snapshotId;
    const element = (snapshot.elements || [])[0];
    if (!element) throw new Error('no targetable element in the window');
    record.element = element;
    record.result = await runAction(streamId, {
      type: 'press_key',
      target: {
        kind: 'element',
        snapshotId: snapshot.snapshotId,
        elementIndex: element.index,
      },
      params: { method: 'auto', key: 'escape' },
    });
  } catch (error) {
    record.error = String((error && error.message) || error);
  }
  return record;
};

const notepadWindowMatches = (window, pids) =>
  pids.has(Number(window.pid)) ||
  /notepad|记事本/i.test(String(window.title || '')) ||
  /notepad/i.test(String(window.className || ''));

// Best-effort cleanup that always runs: closes Notepad processes this probe
// started and any clock flyout / Start menu window still visible. User
// processes are never killed.
const runEmergencyCleanup = async (state) => {
  const result = { notepad: null, menus: null };
  if (state.notepadBaselinePids) {
    let remaining = notepadProcesses().filter(
      (process) => !state.notepadBaselinePids.has(process.id),
    );
    if (remaining.length > 0) {
      const pids = new Set(remaining.map((process) => process.id));
      const windows = visibleWindowsNow().filter((window) => notepadWindowMatches(window, pids));
      const closed = [];
      for (const window of windows) {
        closed.push({ hwnd: window.hwnd, result: closeWindow(window.hwnd) });
      }
      const deadline = Date.now() + 6000;
      while (remaining.length > 0 && Date.now() < deadline) {
        await sleep(300);
        remaining = notepadProcesses().filter(
          (process) => !state.notepadBaselinePids.has(process.id),
        );
      }
      result.notepad = { closed, remaining };
    } else {
      result.notepad = { remaining: [] };
    }
  }
  const tracked = new Set([...(state.clockFlyoutHwnds || []), ...(state.startHwnds || [])]);
  if (tracked.size > 0 && call && runAction && observeDesktop) {
    try {
      const stillOpen = visibleWindowsNow().filter((window) => tracked.has(Number(window.hwnd)));
      if (stillOpen.length > 0) {
        const observation = await observeDesktop('emergency-cleanup');
        const startStillOpen = stillOpen.some((window) =>
          (state.startHwnds || []).includes(Number(window.hwnd)),
        );
        const point = startStillOpen ? state.startPoint : state.clockPoint;
        let clickRecord = null;
        if (point) {
          clickRecord = await safeRunAction('emergency-menu-close', {
            type: 'click',
            target: {
              kind: 'desktopPoint',
              snapshotId: observation.snapshotId,
              x: point.x,
              y: point.y,
            },
            params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 0 },
          });
          await sleep(800);
        }
        result.menus = {
          attemptedPoint: point,
          click: clickRecord,
          stillOpenWindows: visibleWindowsNow()
            .filter((window) => tracked.has(Number(window.hwnd)))
            .map(compactWindow),
        };
      } else {
        result.menus = { stillOpenWindows: [] };
      }
    } catch (error) {
      result.menus = { error: String((error && error.message) || error) };
    }
  }
  return result;
};

try {
  await harness.init();
  await harness.startRuntime();

  const endpoint = JSON.parse(
    fs.readFileSync(
      path.join(process.env.LOCALAPPDATA, 'OpenComputerUse', 'runtime', 'endpoint.json'),
      'utf8',
    ),
  );
  socket = net.createConnection(endpoint.pipeName);
  socket.setEncoding('utf8');
  let buffer = '';
  let nextId = 1;
  const waiters = new Map();
  const notifications = [];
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
      } else {
        notifications.push(message);
      }
    }
  });
  await new Promise((resolve, reject) => {
    socket.once('connect', resolve);
    socket.once('error', reject);
  });
  socket.on('error', () => {});
  call = (method, params, timeoutMs = 20000) =>
    new Promise((resolve, reject) => {
      const id = nextId++;
      waiters.set(id, resolve);
      socket.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
      setTimeout(() => {
        if (waiters.delete(id)) reject(new Error(`timeout ${method}`));
      }, timeoutMs).unref();
    });
  const waitAction = async (streamId) => {
    for (let attempt = 0; attempt < 240; attempt++) {
      const found = notifications.find(
        (entry) =>
          entry.method === 'notifications/action.result' &&
          entry.params &&
          entry.params.streamId === streamId,
      );
      if (found) return found.params;
      await sleep(150);
    }
    throw new Error(`timeout waiting for action ${streamId}`);
  };
  runAction = async (streamId, action) => {
    const line = `${JSON.stringify(action)}\n`;
    const append = await call('actions.append', {
      streamId,
      appendSeq: 0,
      delta: line,
    });
    if (append.error) throw new Error(`actions.append ${streamId}: ${JSON.stringify(append.error)}`);
    const finish = await call('actions.finish', { streamId, finalAppendSeq: 0 });
    if (finish.error) throw new Error(`actions.finish ${streamId}: ${JSON.stringify(finish.error)}`);
    return waitAction(streamId);
  };
  observeDesktop = async (label) => {
    const response = await call('observe', {
      scope: 'desktop',
      maxElements: 256,
      textLimit: 500,
    });
    if (response.error) throw new Error(`desktop observe (${label}): ${JSON.stringify(response.error)}`);
    const result = response.result;
    const observation = {
      label,
      at: new Date().toISOString(),
      snapshotId: result.snapshotId,
      virtualScreen: result.virtualScreen,
      foregroundWindow: result.foregroundWindow ? normalizeObserved(result.foregroundWindow) : null,
      taskbar: result.taskbar || null,
      startMenu: result.startMenu || null,
      desktopShell: result.desktopShell || null,
      windows: (result.windows || []).map(normalizeObserved),
      elements: result.elements || [],
      limitations: result.limitations || [],
      truncated: Boolean(result.truncated),
      text: String(result.text || '').slice(0, 4000),
    };
    fs.writeFileSync(
      path.join(outDir, `observe-${String(observationSeq++).padStart(2, '0')}-${label}.json`),
      JSON.stringify(result, null, 2),
    );
    return observation;
  };

  await call('hello', {
    token: endpoint.token,
    role: 'controller',
    clientName: 'desktop-open-probe',
    protocolVersion: '0.1',
  });
  await call('initialize', {
    protocolVersion: '2025-03-26',
    capabilities: {
      experimental: { 'io.opencomputeruse/realtime/v1': { specVersion: '0.2' } },
    },
    clientInfo: { name: 'desktop-open-probe', version: '1' },
  });
  await call('session.start', { commandId: 'desktop-open-session' });
  emergencyState = {
    clockPoint: null,
    startPoint: null,
    clockFlyoutHwnds: [],
    startHwnds: [],
    notepadBaselinePids: null,
  };

  // --- Step 1: baseline desktop state --------------------------------------
  const baselineObs = await observeDesktop('baseline');
  const baselineInfo = visibleWindowInfo();
  const baselineInfoWindows = (baselineInfo.windows || []).map(normalizeWinInfo);
  const baselineTaskbarIds = new Set(
    ((baselineObs.taskbar && baselineObs.taskbar.windowIds) || []).map(Number),
  );
  const baselineBottom = bottomEdgeWindows(baselineInfoWindows, baselineObs.virtualScreen);
  const baselineTaskbarBottom = baselineBottom.filter((window) =>
    isTaskbarWindow(window, baselineTaskbarIds),
  );
  const baselineTaskbarWindows = baselineInfoWindows.filter((window) =>
    isTaskbarWindow(window, baselineTaskbarIds),
  );
  const baselineEverythingProcesses = everythingProcesses();
  const baselineEverythingPids = new Set(baselineEverythingProcesses.map((process) => process.id));
  const baselineEverythingWindows = baselineInfoWindows.filter((window) =>
    everythingMatches(window, baselineEverythingPids),
  );
  const baselineEverythingHwnds = new Set(baselineEverythingWindows.map((window) => window.hwnd));
  const baselineBottomHwnds = new Set(baselineBottom.map((window) => window.hwnd));
  const baselineTaskbarRects = new Map(
    baselineTaskbarWindows.map((window) => [window.hwnd, rectKey(window.rect)]),
  );
  summary.baseline = {
    observe: summarizeObservation(baselineObs),
    physicalScreen: baselineInfo.physicalScreen,
    bottomEdgeWindows: baselineBottom.map(compactWindow),
    taskbarBottomEdgeWindows: baselineTaskbarBottom.map(compactWindow),
    taskbarWindows: baselineTaskbarWindows.map(compactWindow),
    foregroundFromHelper: await foregroundWindow(),
    everythingProcesses: baselineEverythingProcesses,
    everythingVisibleWindows: baselineEverythingWindows.map(compactWindow),
  };
  log(
    `baseline: vs=${JSON.stringify(baselineObs.virtualScreen)} windows=${baselineInfoWindows.length} taskbarBottom=${baselineTaskbarBottom.length} everythingPids=${[...baselineEverythingPids].join(',') || 'none'}`,
  );

  // --- Step 2: hover at the bottom edge center -----------------------------
  // The specified point is virtualScreen.left + width/2, top + height - 2.
  // On multi-monitor layouts that point can fall off every monitor (this
  // machine's virtual screen spans monitors of different heights); when the
  // first hover is not delivered, the hover is retried at the primary
  // monitor's bottom edge center and both attempts are recorded.
  const performEdgeHover = async (streamId, point, observation) => {
    const record = {
      streamId,
      point,
      snapshotId: observation.snapshotId,
      foregroundWindow: observation.foregroundWindow,
      result: null,
      error: null,
    };
    try {
      record.result = await runAction(streamId, {
        type: 'hover',
        target: {
          kind: 'desktopPoint',
          snapshotId: observation.snapshotId,
          x: point.x,
          y: point.y,
        },
        params: { method: 'auto', durationMs: 600 },
      });
    } catch (error) {
      record.error = String((error && error.message) || error);
    }
    return record;
  };
  const hoverObs = await observeDesktop('before-hover');
  const virtualScreen = hoverObs.virtualScreen;
  const edgePoint = {
    x: Number(virtualScreen.x) + Math.floor(Number(virtualScreen.width) / 2),
    y: Number(virtualScreen.y) + Number(virtualScreen.height) - 2,
  };
  const hoverAttempts = [await performEdgeHover('taskbar-hover', edgePoint, hoverObs)];
  const firstHover = hoverAttempts[0];
  if (!firstHover.result || firstHover.result.status !== 'ok') {
    const primary = (summary.baseline && summary.baseline.physicalScreen) || { width: 0, height: 0 };
    if (Number(primary.width) > 0 && Number(primary.height) > 0) {
      const retryObs = await observeDesktop('before-hover-primary-edge');
      const primaryEdgePoint = {
        x: Math.floor(Number(primary.width) / 2),
        y: Number(primary.height) - 2,
      };
      hoverAttempts.push(
        await performEdgeHover('taskbar-hover-primary-edge', primaryEdgePoint, retryObs),
      );
    }
  }
  const lastHover = hoverAttempts[hoverAttempts.length - 1];
  summary.taskbar.edgePoint = edgePoint;
  summary.taskbar.hoverAttempts = hoverAttempts;
  summary.taskbar.hoverResult = lastHover.result;
  summary.taskbar.hoverError = lastHover.error;
  log(
    `hover attempts=${hoverAttempts
      .map(
        (attempt) =>
          `${attempt.streamId}@(${attempt.point.x},${attempt.point.y})=${attempt.result ? attempt.result.status : 'none'}${attempt.error ? ` error=${attempt.error}` : ''}`,
      )
      .join('; ')}`,
  );

  const revealPolls = [];
  let revealHit = null;
  let taskbarRectChangedOnHover = false;
  const revealStarted = Date.now();
  for (let attempt = 0; Date.now() - revealStarted < REVEAL_WAIT_MS; attempt++) {
    await sleep(attempt === 0 ? 250 : 500);
    const observed = await observeDesktop(`after-hover-${attempt}`);
    const info = visibleWindowInfo();
    const infoWindows = (info.windows || []).map(normalizeWinInfo);
    const taskbarIds = new Set(((observed.taskbar && observed.taskbar.windowIds) || []).map(Number));
    const bottom = bottomEdgeWindows(infoWindows, observed.virtualScreen);
    const taskbarBottom = bottom.filter((window) => isTaskbarWindow(window, taskbarIds));
    const taskbarWindows = infoWindows.filter((window) => isTaskbarWindow(window, taskbarIds));
    const newBottomEdgeWindows = bottom.filter((window) => !baselineBottomHwnds.has(window.hwnd));
    const newTaskbarBottomEdgeWindows = taskbarBottom.filter(
      (window) => !baselineTaskbarRects.has(window.hwnd),
    );
    const rectChanged = taskbarWindows.some(
      (window) =>
        baselineTaskbarRects.has(window.hwnd) &&
        baselineTaskbarRects.get(window.hwnd) !== rectKey(window.rect),
    );
    if (rectChanged) taskbarRectChangedOnHover = true;
    const record = {
      attempt,
      at: observed.at,
      snapshotId: observed.snapshotId,
      foregroundWindow: observed.foregroundWindow,
      taskbarPresent: Boolean(observed.taskbar && observed.taskbar.present),
      taskbarWindowIds: [...taskbarIds],
      taskbarWindows: taskbarWindows.map(compactWindow),
      bottomEdgeWindows: bottom.map(compactWindow),
      taskbarBottomEdgeWindows: taskbarBottom.map(compactWindow),
      newBottomEdgeWindows: newBottomEdgeWindows.map(compactWindow),
      newTaskbarBottomEdgeWindows: newTaskbarBottomEdgeWindows.map(compactWindow),
      taskbarRectChanged: rectChanged,
      limitations: observed.limitations,
    };
    revealPolls.push(record);
    if (
      !revealHit &&
      (newBottomEdgeWindows.some((window) => Number(window.rect.height) >= 8) ||
        newTaskbarBottomEdgeWindows.length > 0)
    ) {
      revealHit = record;
      break;
    }
  }
  summary.taskbar.revealPolls = revealPolls;
  summary.taskbar.revealHit = revealHit;
  summary.taskbar.taskbarRectChangedOnHover = taskbarRectChangedOnHover;
  summary.taskbar.baselineTaskbarRects = Object.fromEntries(baselineTaskbarRects);
  const revealCheck =
    baselineTaskbarBottom.length > 0
      ? 'not-applicable'
      : revealHit
        ? true
        : false;
  summary.checks.taskbarRevealedOnHover = revealCheck;
  if (revealCheck === 'not-applicable') {
    summary.taskbar.notApplicableReason =
      'A taskbar window already touched the virtual-screen bottom edge at baseline, so there was nothing to reveal (recorded honestly, not counted as a pass).';
  }
  log(`taskbar reveal check=${String(revealCheck)} rectChanged=${taskbarRectChangedOnHover}`);

  // --- Step 3: user-authorized Ctrl+Alt+E chord ----------------------------
  // Same element press_key payload shape as chord-action.mjs; the WPF fixture
  // only supplies a foreground, throwaway target window.
  const fixture = await harness.startFixture();
  const fixtureHwnd = Number(fixture.window.hwnd);
  summary.fixture = {
    hwnd: fixtureHwnd,
    pid: fixture.pid,
    rect: fixture.window.rect,
    title: fixtureTitle,
    args: ['-StateFile', stateFile, '-ChordOutFile', chordFile, '-ChordSpec', HOTKEY, '-HoldForeground'],
  };
  await sleep(700);

  const fixtureObsResponse = await call('observe', {
    windowId: fixtureHwnd,
    maxElements: 200,
    textLimit: 500,
  });
  if (fixtureObsResponse.error) {
    throw new Error(`fixture observe: ${JSON.stringify(fixtureObsResponse.error)}`);
  }
  const fixtureSnapshot = fixtureObsResponse.result;
  const editTarget = (fixtureSnapshot.elements || []).find(
    (element) => element.automationId === 'editTarget',
  );
  if (!editTarget) throw new Error('editTarget missing from fixture observation');
  const chordPayload = {
    type: 'press_key',
    target: {
      kind: 'element',
      snapshotId: fixtureSnapshot.snapshotId,
      elementIndex: editTarget.index,
    },
    params: { method: 'auto', key: HOTKEY },
  };
  summary.hotkeyProbe.fixtureSnapshotId = fixtureSnapshot.snapshotId;
  summary.hotkeyProbe.editTarget = editTarget;
  summary.hotkeyProbe.foregroundBefore = await foregroundWindow();
  const hotkeyRegistration = probeHotkeyRegistration();
  summary.hotkeyProbe.registration = hotkeyRegistration;
  log(`hotkey registration probe=${JSON.stringify(hotkeyRegistration)}`);
  summary.hotkeyProbe.payload = chordPayload;
  let chordResult = null;
  let chordError = null;
  const foregroundSampler = startForegroundSampler(4000);
  try {
    chordResult = await runAction('open-hotkey', chordPayload);
  } catch (error) {
    chordError = String((error && error.message) || error);
  }
  const samplerResult = await foregroundSampler.done;
  const foregroundTransitions = String(samplerResult.stdout || '')
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  const everythingActivatedDuringChord = foregroundTransitions.some((line) => {
    const parts = line.split('|');
    const hwnd = Number(parts[0]);
    const pid = Number(parts[1]);
    const title = parts.slice(2).join('|');
    return (
      baselineEverythingHwnds.has(hwnd) ||
      baselineEverythingPids.has(pid) ||
      /everything/i.test(title)
    );
  });
  summary.hotkeyProbe.foregroundTransitions = foregroundTransitions;
  summary.hotkeyProbe.foregroundSampler = {
    code: samplerResult.code,
    signal: samplerResult.signal,
    stderr: String(samplerResult.stderr || '').trim().slice(0, 600),
  };
  summary.hotkeyProbe.everythingActivatedDuringChord = everythingActivatedDuringChord;
  summary.hotkeyProbe.result = chordResult;
  // Explicit result fields of the press_key action (the rebuilt runtime adds
  // foregroundChanged + a limitation when the foreground changed after a
  // fully delivered chord).
  summary.hotkeyProbe.resultFields = chordResult
    ? {
        status: chordResult.status,
        delivery: chordResult.delivery,
        foregroundChanged: chordResult.foregroundChanged ?? null,
        limitations: chordResult.limitations ?? null,
        error: chordResult.error || null,
      }
    : null;
  summary.hotkeyProbe.actionError = chordError;
  log(`chord ${HOTKEY} status=${chordResult ? chordResult.status : 'none'} delivery=${chordResult ? chordResult.delivery : 'none'} error=${chordError || 'none'}`);

  const foregroundRightAfter = await foregroundWindow();
  const hotkeyPolls = [];
  let hotkeyHit = null;
  const hotkeyStarted = Date.now();
  let hotkeyPollIndex = 0;
  while (Date.now() - hotkeyStarted < HOTKEY_WAIT_MS) {
    hotkeyPollIndex++;
    const processes = everythingProcesses();
    const info = visibleWindowInfo();
    const infoWindows = (info.windows || []).map(normalizeWinInfo);
    const knownPids = new Set([...baselineEverythingPids, ...processes.map((process) => process.id)]);
    const everythingWindows = infoWindows.filter((window) => everythingMatches(window, knownPids));
    const newEverythingWindows = everythingWindows.filter(
      (window) => !baselineEverythingHwnds.has(window.hwnd),
    );
    const newProcessIds = processes
      .filter((process) => !baselineEverythingPids.has(process.id))
      .map((process) => process.id);
    const record = {
      index: hotkeyPollIndex,
      at: new Date().toISOString(),
      processIds: processes.map((process) => process.id),
      everythingWindows: everythingWindows.map((window) => ({
        ...compactWindow(window),
        zIndex: infoWindows.findIndex((candidate) => candidate.hwnd === window.hwnd),
      })),
      newEverythingWindows: newEverythingWindows.map(compactWindow),
      newProcessIds,
    };
    hotkeyPolls.push(record);
    if (newEverythingWindows.length > 0 || newProcessIds.length > 0) {
      hotkeyHit = record;
      break;
    }
    await sleep(200);
  }
  const foregroundAfterHotkey = await foregroundWindow();
  const everythingProcessesAfter = everythingProcesses();
  const everythingPidsAfter = new Set(everythingProcessesAfter.map((process) => process.id));
  const everythingWindowActivated = foregroundAfterHotkey
    ? everythingPidsAfter.has(Number(foregroundAfterHotkey.pid)) ||
      /everything/i.test(String(foregroundAfterHotkey.title || ''))
    : false;
  const fixtureStateAfterHotkey = readJsonIfPresent(stateFile);
  const fixtureChordFile = fs.existsSync(chordFile)
    ? fs.readFileSync(chordFile, 'utf8').replace(/^\uFEFF/, '')
    : null;
  summary.hotkeyProbe.foregroundRightAfter = foregroundRightAfter;
  summary.hotkeyProbe.foregroundAfterWait = foregroundAfterHotkey;
  summary.hotkeyProbe.everythingWindowActivated = everythingWindowActivated;
  summary.hotkeyProbe.polls = hotkeyPolls;
  summary.hotkeyProbe.hit = hotkeyHit;
  summary.hotkeyProbe.everythingProcessesAfter = everythingProcessesAfter;
  summary.hotkeyProbe.fixtureStateAfter = fixtureStateAfterHotkey;
  summary.hotkeyProbe.fixtureChordFile = fixtureChordFile;
  const hotkeyOpenedNewWindow = hotkeyHit
    ? true
    : baselineEverythingPids.size > 0
      ? 'not-applicable'
      : false;
  const hotkeyActivatedProgram =
    everythingActivatedDuringChord || everythingWindowActivated || hotkeyHit !== null;
  summary.hotkeyProbe.activationEvidence = {
    foregroundSamplerSawEverything: everythingActivatedDuringChord,
    foregroundAfterWaitWasEverything: everythingWindowActivated,
    newEverythingWindowOrProcess: Boolean(hotkeyHit),
  };
  summary.hotkeyProbe.openedNewWindowReason =
    hotkeyOpenedNewWindow === 'not-applicable'
      ? 'Everything was already running with a visible window at baseline; activation of the existing window is the meaningful proof and no new window was expected.'
      : null;
  summary.checks.hotkeyActivatedProgram = hotkeyActivatedProgram;
  summary.checks.hotkeyOpenedNewWindow = hotkeyOpenedNewWindow;
  log(
    `hotkey activated=${hotkeyActivatedProgram} newWindow=${String(hotkeyOpenedNewWindow)} samplerActivated=${everythingActivatedDuringChord} foregroundAfterWait=${everythingWindowActivated} fixtureChord=${fixtureChordFile || 'none'} fixtureLastChord=${fixtureStateAfterHotkey ? fixtureStateAfterHotkey.lastChord : 'none'}`,
  );

  // Stop the throwaway fixture so the pointer-away hover has a stable
  // foreground; this is a harness-started process only.
  spawnSync(
    'powershell.exe',
    ['-NoProfile', '-Command', `Stop-Process -Id ${fixture.pid} -Force -ErrorAction SilentlyContinue`],
    { windowsHide: true, timeout: 15000 },
  );
  const stopStarted = Date.now();
  while (!harness.fixtureInfo.exited && Date.now() - stopStarted < 5000) {
    await sleep(150);
  }
  summary.fixtureStopped = {
    pid: fixture.pid,
    exited: Boolean(harness.fixtureInfo.exited),
    elapsedMs: Date.now() - stopStarted,
  };

  // --- Step 4: Everything cleanup (only what this probe started) -----------
  const everythingAfter = {
    processes: everythingProcesses(),
    visibleWindows: (visibleWindowInfo().windows || [])
      .map(normalizeWinInfo)
      .filter((window) => everythingMatches(window, everythingPidsAfter)),
  };
  const newEverythingProcessIds = everythingAfter.processes
    .filter((process) => !baselineEverythingPids.has(process.id))
    .map((process) => process.id);
  const newEverythingWindows = everythingAfter.visibleWindows.filter(
    (window) => !baselineEverythingHwnds.has(window.hwnd),
  );
  if (baselineEverythingPids.size === 0 && everythingAfter.processes.length > 0) {
    const closed = [];
    for (const window of newEverythingWindows) {
      closed.push({ hwnd: window.hwnd, title: window.title, className: window.className, result: closeWindow(window.hwnd) });
    }
    const deadline = Date.now() + 6000;
    let remaining = everythingAfter.processes;
    while (remaining.length > 0 && Date.now() < deadline) {
      await sleep(300);
      remaining = everythingProcesses();
    }
    summary.everything.cleanup = {
      mode: 'closed',
      reason: 'Everything was not running at baseline, so the windows this probe opened were closed with WM_CLOSE.',
      closed,
      remainingProcesses: remaining,
      exited: remaining.length === 0,
    };
  } else if (baselineEverythingPids.size > 0) {
    summary.everything.cleanup = {
      mode: 'left-untouched',
      reason: 'Everything was already running at baseline; the user process and window were left untouched.',
      newEverythingProcessIds,
      newEverythingWindows: newEverythingWindows.map(compactWindow),
    };
  } else {
    summary.everything.cleanup = {
      mode: 'nothing-to-clean',
      reason: 'Everything was not running at baseline and did not start.',
      newEverythingProcessIds,
      newEverythingWindows: newEverythingWindows.map(compactWindow),
    };
  }
  log(`everything cleanup=${summary.everything.cleanup.mode}`);

  // --- Phase B: real click on the taskbar clock -> flyout -> close --------
  const clockPhase = {
    point: null,
    openAttempt: null,
    closeAttempt: null,
    flyoutWindows: [],
    flyoutStillOpen: [],
  };
  summary.clock = clockPhase;
  const clockObs = await observeDesktop('before-clock-click');
  const clockInfoWindows = visibleWindowsNow();
  const primaryTaskbar = findPrimaryTaskbar(clockObs, clockInfoWindows);
  if (!primaryTaskbar || !primaryTaskbar.rect) {
    clockPhase.skipped = 'Primary taskbar rect was not observed.';
    summary.checks.clockFlyoutOpened = 'not-applicable';
    summary.checks.flyoutClosed = 'not-applicable';
    log('clock phase skipped: taskbar not observed');
  } else {
    const taskbarRect = primaryTaskbar.rect;
    clockPhase.taskbar = {
      hwnd: primaryTaskbar.hwnd,
      source: primaryTaskbar.source,
      rect: taskbarRect,
    };
    // Right end of the observed taskbar, vertical center (physical pixels).
    clockPhase.point = {
      x: Number(taskbarRect.x) + Number(taskbarRect.width) - 60,
      y: Number(taskbarRect.y) + Math.floor(Number(taskbarRect.height) / 2),
    };
    emergencyState.clockPoint = clockPhase.point;
    log(
      `clock point=(${clockPhase.point.x},${clockPhase.point.y}) taskbar=${JSON.stringify(taskbarRect)} source=${primaryTaskbar.source}`,
    );

    const clockTaskbarIds = new Set([
      ...((clockObs.taskbar && clockObs.taskbar.windowIds) || []).map(Number),
      ...clockInfoWindows
        .filter((window) => /^Shell_(Secondary)?TrayWnd$/.test(String(window.className || '')))
        .map((window) => Number(window.hwnd)),
    ]);
    const beforeClock = visibleWindowsNow();
    const beforeClockSet = hwndSet(beforeClock);
    clockPhase.windowsBefore = beforeClock.map(compactWindow);

    clockPhase.openAttempts = await clickDesktopPointWithRetries(
      'clock-open',
      clockPhase.point,
      3,
      3000,
      (hit) => {
        clockPhase.hit = hit;
        if (isTaskbarHit(hit, clockTaskbarIds)) return { allowed: true };
        return {
          allowed: false,
          reason:
            'The derived clock point does not resolve to a taskbar window; no click was sent so the covering window is not activated.',
        };
      },
    );
    clockPhase.openAttempt = clockPhase.openAttempts[clockPhase.openAttempts.length - 1];
    await sleep(1200);
    const afterClockOpen = visibleWindowsNow();
    clockPhase.windowsAfterOpen = afterClockOpen.map(compactWindow);
    clockPhase.flyoutWindows = newWindowsSince(afterClockOpen, beforeClockSet).map(compactWindow);
    clockPhase.observationAfterOpen = summarizeObservation(
      await observeDesktop('after-clock-click'),
    );
    emergencyState.clockFlyoutHwnds = clockPhase.flyoutWindows.map((window) => window.hwnd);
    const clockDelivered = Boolean(
      clockPhase.openAttempt.result && clockPhase.openAttempt.result.status === 'ok',
    );
    clockPhase.blocked = clockPhase.openAttempt.blocked || null;
    summary.checks.clockFlyoutOpened = clockPhase.blocked
      ? 'not-applicable'
      : clockDelivered
        ? clockPhase.flyoutWindows.length > 0
        : false;
    if (clockPhase.blocked) {
      clockPhase.note = clockPhase.blocked;
      log(`clock point blocked: ${clockPhase.blocked}`);
    } else if (!clockDelivered) {
      clockPhase.note = 'The clock click was not delivered; see openAttempt.error/result.';
    }
    log(
      `clock click delivered=${clockDelivered} newWindows=${clockPhase.flyoutWindows.length}`,
    );

    if (clockPhase.flyoutWindows.length > 0) {
      clockPhase.closeAttempts = await clickDesktopPointWithRetries(
        'clock-close',
        clockPhase.point,
        2,
        1000,
        (hit) => {
          clockPhase.closeHit = hit;
          if (isTaskbarHit(hit, clockTaskbarIds)) return { allowed: true };
          return {
            allowed: false,
            reason:
              'The clock point is no longer on the taskbar; the flyout is closed with Escape instead.',
          };
        },
      );
      clockPhase.closeAttempt = clockPhase.closeAttempts[clockPhase.closeAttempts.length - 1];
      await sleep(1000);
      const flyoutHwnds = new Set(clockPhase.flyoutWindows.map((window) => window.hwnd));
      let afterClose = visibleWindowsNow();
      clockPhase.windowsAfterClose = afterClose.map(compactWindow);
      clockPhase.flyoutStillOpenAfterClick = afterClose
        .filter((window) => flyoutHwnds.has(window.hwnd))
        .map(compactWindow);
      if (clockPhase.flyoutStillOpenAfterClick.length > 0) {
        clockPhase.escapeFallback = await pressEscapeOnWindow(
          clockPhase.flyoutStillOpenAfterClick[0].hwnd,
          'clock-flyout-escape',
        );
        await sleep(800);
        afterClose = visibleWindowsNow();
        clockPhase.flyoutStillOpenAfterEscape = afterClose
          .filter((window) => flyoutHwnds.has(window.hwnd))
          .map(compactWindow);
      }
      clockPhase.flyoutStillOpen =
        clockPhase.flyoutStillOpenAfterEscape || clockPhase.flyoutStillOpenAfterClick;
      summary.checks.flyoutClosed = clockPhase.flyoutStillOpen.length === 0;
      clockPhase.observationAfterClose = summarizeObservation(
        await observeDesktop('after-clock-close'),
      );
      log(
        `clock flyout windows=${clockPhase.flyoutWindows.length} stillOpen=${clockPhase.flyoutStillOpen.length}`,
      );
    } else {
      summary.checks.flyoutClosed = 'not-applicable';
    }
  }

  // --- Phase C: real click on Start -> Notepad -> close --------------------
  const startPhase = { point: null, newWindows: [] };
  summary.start = startPhase;
  const notepadBaseline = notepadProcesses();
  const notepadBaselinePids = new Set(notepadBaseline.map((process) => process.id));
  emergencyState.notepadBaselinePids = notepadBaselinePids;
  const notepadBaselineWindows = visibleWindowsNow().filter((window) =>
    notepadWindowMatches(window, notepadBaselinePids),
  );
  const notepadBaselineHwnds = hwndSet(notepadBaselineWindows);
  startPhase.notepadBaseline = {
    processes: notepadBaseline,
    windows: notepadBaselineWindows.map(compactWindow),
  };

  const startObs = await observeDesktop('before-start-click');
  const startInfoWindows = visibleWindowsNow();
  const taskbarForStart = findPrimaryTaskbar(startObs, startInfoWindows);
  const startElement = findStartElement(startObs.elements);
  startPhase.taskbar = taskbarForStart
    ? { hwnd: taskbarForStart.hwnd, source: taskbarForStart.source, rect: taskbarForStart.rect }
    : null;
  if (startElement) {
    startPhase.startElement = {
      index: startElement.index,
      controlType: startElement.controlType,
      name: startElement.name,
      automationId: startElement.automationId,
      frame: startElement.frame,
    };
  }
  if (startElement && startElement.frame) {
    startPhase.source = 'observed-start-element';
    startPhase.point = {
      x: Number(startElement.frame.x) + Math.floor(Number(startElement.frame.width) / 2),
      y: Number(startElement.frame.y) + Math.floor(Number(startElement.frame.height) / 2),
    };
  } else if (taskbarForStart && taskbarForStart.rect) {
    startPhase.source = 'taskbar-left-end-fallback';
    startPhase.point = {
      x: Number(taskbarForStart.rect.x) + 24,
      y: Number(taskbarForStart.rect.y) + Math.floor(Number(taskbarForStart.rect.height) / 2),
    };
  }
  emergencyState.startPoint = startPhase.point;
  log(
    `start point=${startPhase.point ? `(${startPhase.point.x},${startPhase.point.y})` : 'none'} source=${startPhase.source || 'none'} element=${startElement ? `${startElement.controlType} ${startElement.name}` : 'none'}`,
  );

  if (!startPhase.point) {
    summary.checks.startMenuOpened = 'not-applicable';
    summary.checks.appOpenedFromStart = 'not-applicable';
    summary.checks.appClosed = 'not-applicable';
    startPhase.skipped = 'No Start point could be derived from the observation.';
  } else {
    const beforeStart = visibleWindowsNow();
    const beforeStartSet = hwndSet(beforeStart);
    startPhase.windowsBefore = beforeStart.map(compactWindow);
    const startClickAttempts = [];
    let startAttemptObs = startObs;
    let startAttemptElement = startElement;
    for (let attempt = 0; attempt < 3; attempt++) {
      if (attempt > 0) {
        startAttemptObs = await observeDesktop(`start-open-attempt-${attempt}`);
        startAttemptElement = findStartElement(startAttemptObs.elements);
      }
      const taskbarNow = findPrimaryTaskbar(startAttemptObs, visibleWindowsNow());
      const attemptPoint =
        startAttemptElement && startAttemptElement.frame
          ? {
              x:
                Number(startAttemptElement.frame.x) +
                Math.floor(Number(startAttemptElement.frame.width) / 2),
              y:
                Number(startAttemptElement.frame.y) +
                Math.floor(Number(startAttemptElement.frame.height) / 2),
            }
          : taskbarNow && taskbarNow.rect
            ? {
                x: Number(taskbarNow.rect.x) + 24,
                y: Number(taskbarNow.rect.y) + Math.floor(Number(taskbarNow.rect.height) / 2),
              }
            : null;
      if (!attemptPoint) {
        startClickAttempts.push({ attempt, skipped: 'No Start point could be derived' });
        break;
      }
      startPhase.point = attemptPoint;
      startPhase.source =
        startAttemptElement && startAttemptElement.frame
          ? 'observed-start-element'
          : 'taskbar-left-end-fallback';
      startPhase.startElement = startAttemptElement
        ? {
            index: startAttemptElement.index,
            controlType: startAttemptElement.controlType,
            name: startAttemptElement.name,
            automationId: startAttemptElement.automationId,
            frame: startAttemptElement.frame,
          }
        : null;
      const record = await safeRunAction(
        `start-open-${attempt}`,
        startAttemptElement && startAttemptElement.frame
          ? {
              type: 'click',
              target: {
                kind: 'desktopElement',
                snapshotId: startAttemptObs.snapshotId,
                elementIndex: startAttemptElement.index,
              },
              params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 3000 },
            }
          : {
              type: 'click',
              target: {
                kind: 'desktopPoint',
                snapshotId: startAttemptObs.snapshotId,
                x: attemptPoint.x,
                y: attemptPoint.y,
              },
              params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 3000 },
            },
      );
      startClickAttempts.push({
        attempt,
        snapshotId: startAttemptObs.snapshotId,
        foregroundWindow: startAttemptObs.foregroundWindow,
        point: attemptPoint,
        source: startPhase.source,
        startElement: startPhase.startElement,
        result: record.result,
        error: record.error,
      });
      if (record.result && record.result.status === 'ok') break;
      if (!isStaleTarget(record)) break;
      const refusal = String((record.result.error && record.result.error.message) || '');
      if (/window under the desktop element point changed/i.test(refusal)) break;
      await sleep(800);
    }
    startPhase.hit = hitTestPoint(startPhase.point);
    startPhase.clickAttempts = startClickAttempts;
    startPhase.click = startClickAttempts[startClickAttempts.length - 1];
    emergencyState.startPoint = startPhase.point;
    await sleep(1500);
    const afterStartOpen = visibleWindowsNow();
    startPhase.windowsAfterOpen = afterStartOpen.map(compactWindow);
    startPhase.newWindows = newWindowsSince(afterStartOpen, beforeStartSet).map(compactWindow);
    const startObsAfterOpen = await observeDesktop('after-start-click');
    startPhase.observationAfterOpen = summarizeObservation(startObsAfterOpen);
    startPhase.startMenuVisible = Boolean(
      startObsAfterOpen.startMenu && startObsAfterOpen.startMenu.visible,
    );
    startPhase.startMenuWindowIds = (startObsAfterOpen.startMenu && startObsAfterOpen.startMenu.windowIds) || [];
    startPhase.startMenuWindowAppeared = startPhase.newWindows.some((window) =>
      isStartMenuLikeWindow(window, startObsAfterOpen),
    );
    summary.checks.startMenuOpened =
      startPhase.startMenuVisible || startPhase.startMenuWindowAppeared;
    emergencyState.startHwnds = startPhase.newWindows.map((window) => window.hwnd);
    log(
      `start menu opened=${summary.checks.startMenuOpened} visible=${startPhase.startMenuVisible} newWindows=${startPhase.newWindows.length}`,
    );

    if (summary.checks.startMenuOpened) {
      const startWindowCandidates = [
        ...new Set([
          ...startPhase.startMenuWindowIds.map(Number),
          ...startPhase.newWindows.map((window) => Number(window.hwnd)),
        ]),
      ];
      startPhase.startWindowCandidates = startWindowCandidates;
      const candidateSet = new Set(startWindowCandidates);
      let notepadElement = findNotepadElementIn(startObsAfterOpen.elements, candidateSet);
      let notepadSnapshotId = startObsAfterOpen.snapshotId;
      let notepadSource = notepadElement ? { kind: 'desktop-observe' } : null;
      startPhase.startMenuWindowObserves = [];
      if (!notepadElement) {
        for (const windowId of startWindowCandidates) {
          let response = null;
          try {
            response = await call('observe', { windowId, maxElements: 1000, textLimit: 500 });
          } catch (error) {
            startPhase.startMenuWindowObserves.push({
              windowId,
              error: String((error && error.message) || error),
            });
            continue;
          }
          if (response.error) {
            startPhase.startMenuWindowObserves.push({ windowId, error: response.error });
            continue;
          }
          const snapshot = response.result;
          startPhase.startMenuWindowObserves.push({
            windowId,
            windowTitle: snapshot.windowTitle,
            processName: snapshot.processName,
            elements: (snapshot.elements || []).length,
          });
          const found = findNotepadElement(snapshot.elements || []);
          if (found) {
            notepadElement = found;
            notepadSnapshotId = snapshot.snapshotId;
            notepadSource = { kind: 'window-observe', windowId };
            break;
          }
        }
      }
      startPhase.notepadElement = notepadElement;
      startPhase.notepadSource = notepadSource;
      if (!notepadElement) {
        summary.checks.appOpenedFromStart = 'blocked';
        summary.checks.appClosed = 'not-applicable';
        startPhase.blockedReason =
          'Notepad/记事本 was not exposed in the observed Start-menu elements or Start-menu window observations; the phase stopped without forcing a click.';
        startPhase.observedStartElements = collectStartElementLabels(startObsAfterOpen);
        log('notepad entry not found in the Start menu observation');
      } else {
        startPhase.notepadClick = await safeRunAction('notepad-open', {
          type: 'click',
          target: {
            kind: 'element',
            snapshotId: notepadSnapshotId,
            elementIndex: notepadElement.index,
          },
          params: { method: 'auto', button: 'left', clickCount: 1 },
        });
        let newNotepadProcesses = [];
        let newNotepadWindows = [];
        const notepadDeadline = Date.now() + 8000;
        while (Date.now() < notepadDeadline) {
          const processes = notepadProcesses();
          newNotepadProcesses = processes.filter(
            (process) => !notepadBaselinePids.has(process.id),
          );
          if (newNotepadProcesses.length > 0) {
            const newPids = new Set(newNotepadProcesses.map((process) => process.id));
            newNotepadWindows = visibleWindowsNow().filter(
              (window) =>
                !notepadBaselineHwnds.has(window.hwnd) && notepadWindowMatches(window, newPids),
            );
            if (newNotepadWindows.length > 0) break;
          }
          await sleep(300);
        }
        startPhase.newNotepadProcesses = newNotepadProcesses;
        startPhase.newNotepadWindows = newNotepadWindows.map(compactWindow);
        summary.checks.appOpenedFromStart = newNotepadProcesses.length > 0;
        if (newNotepadProcesses.length > 0) {
          const newPids = new Set(newNotepadProcesses.map((process) => process.id));
          const windowsToClose = visibleWindowsNow().filter(
            (window) =>
              !notepadBaselineHwnds.has(window.hwnd) && notepadWindowMatches(window, newPids),
          );
          startPhase.notepadCloseResults = windowsToClose.map((window) => ({
            hwnd: window.hwnd,
            result: closeWindow(window.hwnd),
          }));
          let remaining = notepadProcesses().filter(
            (process) => !notepadBaselinePids.has(process.id),
          );
          if (remaining.length > 0) {
            startPhase.notepadCloseFallbackResults = remaining
              .filter((process) => process.mainWindowHandle > 0)
              .map((process) => ({
                hwnd: process.mainWindowHandle,
                result: closeWindow(process.mainWindowHandle),
              }));
          }
          const closeDeadline = Date.now() + 8000;
          while (remaining.length > 0 && Date.now() < closeDeadline) {
            await sleep(300);
            remaining = notepadProcesses().filter(
              (process) => !notepadBaselinePids.has(process.id),
            );
          }
          startPhase.remainingNewNotepadProcesses = remaining;
          summary.checks.appClosed = remaining.length === 0;
        } else {
          summary.checks.appClosed = 'not-applicable';
        }
        log(
          `notepad opened=${summary.checks.appOpenedFromStart} closed=${String(summary.checks.appClosed)}`,
        );
      }
    } else {
      const lastAttempt = startClickAttempts[startClickAttempts.length - 1] || {};
      const lastError = lastAttempt.result && lastAttempt.result.error;
      const occluded =
        lastError &&
        /window under the desktop element point changed/i.test(String(lastError.message || ''));
      if (occluded) {
        startPhase.blocked = {
          reason:
            'The Start button point is covered: the runtime validated that the window under the point is not the observed Start button owner, so no click was delivered.',
          runtimeError: lastError,
          hit: startPhase.hit,
        };
        summary.checks.appOpenedFromStart = 'blocked';
      } else {
        summary.checks.appOpenedFromStart = 'not-applicable';
      }
      summary.checks.appClosed = 'not-applicable';
      startPhase.note = 'The Start menu did not open, so no app entry was attempted.';
    }

    // Close the Start menu if it is still open (an app click normally closes it).
    const startMenuWindowsStillVisible = () => {
      const current = hwndSet(visibleWindowsNow());
      return startPhase.newWindows
        .map((window) => window.hwnd)
        .filter((hwnd) => current.has(Number(hwnd)));
    };
    const preCloseObs = await observeDesktop('before-start-close');
    const startMenuVisibleBeforeClose = Boolean(
      preCloseObs.startMenu && preCloseObs.startMenu.visible,
    );
    startPhase.beforeClose = {
      startMenuVisible: startMenuVisibleBeforeClose,
      trackedWindowsVisible: startMenuWindowsStillVisible(),
    };
    if (startMenuVisibleBeforeClose || startMenuWindowsStillVisible().length > 0) {
      startPhase.closeAttempt = await safeRunAction('start-close', {
        type: 'click',
        target: {
          kind: 'desktopPoint',
          snapshotId: preCloseObs.snapshotId,
          x: startPhase.point.x,
          y: startPhase.point.y,
        },
        params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 1000 },
      });
      await sleep(1000);
      const postCloseObs = await observeDesktop('after-start-close');
      startPhase.afterClose = {
        startMenuVisible: Boolean(postCloseObs.startMenu && postCloseObs.startMenu.visible),
        trackedWindowsVisible: startMenuWindowsStillVisible(),
      };
      if (
        startPhase.afterClose.startMenuVisible ||
        startPhase.afterClose.trackedWindowsVisible.length > 0
      ) {
        const escapeTarget =
          startPhase.afterClose.trackedWindowsVisible[0] ||
          (startPhase.newWindows[0] && startPhase.newWindows[0].hwnd);
        if (escapeTarget) {
          startPhase.escapeFallback = await pressEscapeOnWindow(escapeTarget, 'start-menu-escape');
          await sleep(800);
          const postEscapeObs = await observeDesktop('after-start-escape');
          startPhase.afterEscape = {
            startMenuVisible: Boolean(postEscapeObs.startMenu && postEscapeObs.startMenu.visible),
            trackedWindowsVisible: startMenuWindowsStillVisible(),
          };
        }
      }
    }
    log(
      `start menu after close: visible=${startPhase.afterClose ? startPhase.afterClose.startMenuVisible : startMenuVisibleBeforeClose} tracked=${startPhase.afterClose ? startPhase.afterClose.trackedWindowsVisible.length : startPhase.beforeClose.trackedWindowsVisible.length}`,
    );
  }

  // --- Step 5: move the pointer away and check the taskbar hides ------------
  const awayObs = await observeDesktop('pointer-away');
  const awayVirtual = awayObs.virtualScreen;
  const centerPoint = {
    x: Number(awayVirtual.x) + Math.floor(Number(awayVirtual.width) / 2),
    y: Number(awayVirtual.y) + Math.floor(Number(awayVirtual.height) / 2),
  };
  let awayResult = null;
  let awayError = null;
  try {
    awayResult = await runAction('pointer-away', {
      type: 'hover',
      target: {
        kind: 'desktopPoint',
        snapshotId: awayObs.snapshotId,
        x: centerPoint.x,
        y: centerPoint.y,
      },
      params: { method: 'auto', durationMs: 300 },
    });
  } catch (error) {
    awayError = String((error && error.message) || error);
  }
  await sleep(900);
  const finalObs = await observeDesktop('final');
  const finalInfo = visibleWindowInfo();
  const finalInfoWindows = (finalInfo.windows || []).map(normalizeWinInfo);
  const finalTaskbarIds = new Set(((finalObs.taskbar && finalObs.taskbar.windowIds) || []).map(Number));
  const finalBottom = bottomEdgeWindows(finalInfoWindows, finalObs.virtualScreen);
  const finalTaskbarBottom = finalBottom.filter((window) => isTaskbarWindow(window, finalTaskbarIds));
  summary.pointerAway = {
    centerPoint,
    snapshotId: awayObs.snapshotId,
    result: awayResult,
    error: awayError,
    finalObservation: summarizeObservation(finalObs),
    finalBottomEdgeWindows: finalBottom.map(compactWindow),
    finalTaskbarBottomEdgeWindows: finalTaskbarBottom.map(compactWindow),
    finalTaskbarWindows: finalInfoWindows
      .filter((window) => isTaskbarWindow(window, finalTaskbarIds))
      .map(compactWindow),
  };
  const hideCheck =
    baselineTaskbarBottom.length > 0
      ? 'not-applicable'
      : revealCheck !== true
        ? 'not-applicable'
        : finalTaskbarBottom.length === 0
          ? true
          : false;
  summary.checks.taskbarHiddenAfterLeave = hideCheck;
  if (hideCheck === 'not-applicable') {
    summary.pointerAway.notApplicableReason =
      baselineTaskbarBottom.length > 0
        ? 'The taskbar was already visible at baseline.'
        : 'No taskbar reveal was observed, so there was nothing to hide.';
  }
  log(`taskbar hide-after-leave check=${String(hideCheck)}`);

  await call('session.stop', { commandId: 'desktop-open-stop' }).catch(() => {});
} catch (error) {
  summary.error = String((error && error.stack) || error);
  log(`fatal: ${String((error && error.message) || error)}`);
} finally {
  // Best-effort cleanup of anything this probe opened, even after a failure:
  // only Notepad processes it started and menus it opened are touched.
  if (emergencyState) {
    try {
      summary.emergencyCleanup = await runEmergencyCleanup(emergencyState);
    } catch (error) {
      summary.emergencyCleanup = { error: String((error && error.message) || error) };
    }
  }
  try {
    socket && socket.end();
  } catch {}
  const cleanup = await harness.cleanup().catch((error) => ({ error: String(error) }));
  summary.cleanup = {
    runtimeExited: Boolean(cleanup.runtimeExited),
    endpointAbsent: Boolean(cleanup.endpointAbsent),
    fixtureExited: Boolean(cleanup.fixtureExited),
    remainingHelperPids: cleanup.remainingHelperPids || [],
    remainingNewProcesses: cleanup.remainingNewProcesses || [],
  };
  if (cleanup.error) summary.cleanup.error = cleanup.error;
}

// The surrounding OpenCode session can (re)spawn `open-computer-use.exe mcp`
// from the globally installed npm package while the probe runs. Those are not
// harness processes: they are recorded and never killed.
const isUnrelatedMcpProcess = (item) =>
  Boolean(item) &&
  item.name === 'open-computer-use.exe' &&
  /(^|\s)mcp(\s|$)/i.test(String(item.commandLine || ''));
const remainingNewProcesses = (summary.cleanup && summary.cleanup.remainingNewProcesses) || [];
const harnessOwnedNewProcesses = remainingNewProcesses.filter((item) => !isUnrelatedMcpProcess(item));
const unrelatedNewProcesses = remainingNewProcesses.filter(isUnrelatedMcpProcess);
if (summary.cleanup) {
  summary.cleanup.harnessOwnedNewProcesses = harnessOwnedNewProcesses;
  summary.cleanup.unrelatedNewProcesses = unrelatedNewProcesses;
  if (unrelatedNewProcesses.length > 0) {
    summary.cleanup.unrelatedNewProcessNote =
      'open-computer-use.exe "mcp" processes belong to the globally installed npm package used by the surrounding OpenCode session; this probe did not start them and never kills them.';
  }
}
summary.checks.cleanupOk =
  Boolean(summary.cleanup) &&
  summary.cleanup.runtimeExited &&
  summary.cleanup.endpointAbsent &&
  summary.cleanup.fixtureExited &&
  (summary.cleanup.remainingHelperPids || []).length === 0 &&
  harnessOwnedNewProcesses.length === 0;
summary.failedChecks = Object.entries(summary.checks)
  .filter(([, value]) => value === false)
  .map(([key]) => key);
summary.notApplicableChecks = Object.entries(summary.checks)
  .filter(([, value]) => value === 'not-applicable')
  .map(([key]) => key);
summary.conclusions = {
  taskbarRevealOnHover:
    summary.checks.taskbarRevealedOnHover === true
      ? 'proven'
      : summary.checks.taskbarRevealedOnHover === false
        ? 'disproven'
        : 'not-applicable',
  hotkeyActivatesEverything: summary.checks.hotkeyActivatedProgram
    ? 'proven-existing-or-new-window-activated'
    : 'not-observed',
  hotkeyOpensNewEverythingWindow:
    summary.checks.hotkeyOpenedNewWindow === true
      ? 'proven-new-window-or-process'
      : summary.checks.hotkeyOpenedNewWindow === 'not-applicable'
        ? 'not-applicable-existing-window-already-open'
        : 'not-observed',
  taskbarHidesAfterLeave:
    summary.checks.taskbarHiddenAfterLeave === true
      ? 'proven'
      : summary.checks.taskbarHiddenAfterLeave === false
        ? 'disproven'
        : 'not-applicable',
  clockFlyout:
    summary.checks.clockFlyoutOpened === true
      ? 'opened'
      : summary.checks.clockFlyoutOpened === false
        ? 'not-opened'
        : 'not-applicable',
  clockFlyoutClosed:
    summary.checks.flyoutClosed === true
      ? 'closed'
      : summary.checks.flyoutClosed === false
        ? 'still-open'
        : 'not-applicable',
  startMenu:
    summary.checks.startMenuOpened === true
      ? 'opened'
      : summary.checks.startMenuOpened === false
        ? 'not-opened'
        : 'not-applicable',
  startApp:
    summary.checks.appOpenedFromStart === true
      ? 'notepad-opened'
      : summary.checks.appOpenedFromStart === 'blocked'
        ? 'blocked-app-entry-not-hittable'
        : summary.checks.appOpenedFromStart === false
          ? 'not-opened'
          : 'not-applicable',
  startAppClosed:
    summary.checks.appClosed === true
      ? 'closed'
      : summary.checks.appClosed === false
        ? 'still-running'
        : 'not-applicable',
};
summary.finishedAt = new Date().toISOString();
summary.passed = !summary.error && summary.failedChecks.length === 0;
fs.writeFileSync(path.join(outDir, 'desktop-open-summary.json'), JSON.stringify(summary, null, 2));
log(`PASSED=${summary.passed} failedChecks=${JSON.stringify(summary.failedChecks)} notApplicable=${JSON.stringify(summary.notApplicableChecks)}`);
log(`evidence=${outDir}`);
process.exit(summary.passed ? 0 : 1);
