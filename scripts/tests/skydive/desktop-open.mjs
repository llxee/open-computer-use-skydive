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

// Foreground window with class + process name (UTF-8 output). The runtime's
// desktop observation excludes cloaked UWP shell windows (Start/search,
// notification center), so the probe reads the real foreground directly.
const foregroundWindowDetailed = () => {
  const script = [
    '[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)',
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Text;',
    'using System.Runtime.InteropServices;',
    'public class SkydiveFgDetail {',
    '  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();',
    '  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);',
    '  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder sb, int n);',
    '  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder sb, int n);',
    '}',
    '"@',
    '$h = [SkydiveFgDetail]::GetForegroundWindow()',
    '[uint32]$ownerPid = 0',
    '[void][SkydiveFgDetail]::GetWindowThreadProcessId($h, [ref]$ownerPid)',
    '$t = New-Object System.Text.StringBuilder 512',
    '[void][SkydiveFgDetail]::GetWindowText($h, $t, 512)',
    '$c = New-Object System.Text.StringBuilder 256',
    '[void][SkydiveFgDetail]::GetClassName($h, $c, 256)',
    '$proc = ""; try { $proc = [string](Get-Process -Id $ownerPid -ErrorAction Stop).ProcessName } catch { }',
    '[pscustomobject]@{ hwnd = $h.ToInt64(); pid = [int]$ownerPid; processName = $proc; className = $c.ToString(); title = $t.ToString() } | ConvertTo-Json -Compress',
  ].join('\n');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', script], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  });
  const text = String(result.stdout || '')
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.startsWith('{'))
    .pop();
  if (!text) return null;
  try {
    const parsed = JSON.parse(text);
    return {
      hwnd: Number(parsed.hwnd),
      pid: Number(parsed.pid),
      processName: String(parsed.processName || ''),
      className: String(parsed.className || ''),
      title: String(parsed.title || ''),
    };
  } catch {
    return null;
  }
};

// Start (Windows 11 search host) and classic Start are cloaked UWP CoreWindow
// surfaces: visible to the user and foreground, but not in runtime windows.
const isStartCoreWindow = (fg) =>
  Boolean(fg) &&
  /^Windows\.UI\.Core\.CoreWindow$/i.test(String(fg.className || '')) &&
  (/^(搜索|开始|Start|Search)/i.test(String(fg.title || '')) ||
    /^(SearchHost|StartMenuExperienceHost)$/i.test(String(fg.processName || '')));

// Real Escape key press (SendInput), used only when the probe itself opened
// the cloaked Start CoreWindow: the runtime refuses to click its Start point
// while that window is foreground (action/target_not_found) and cannot
// observe the cloak-excluded window, so this is the safe guarded close.
const rawEscape = () => {
  const script = [
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Runtime.InteropServices;',
    'public class SkydiveRawEscape {',
    '  [DllImport("user32.dll")] public static extern void keybd_event(byte vk, byte scan, uint flags, UIntPtr extra);',
    '}',
    '"@',
    '[SkydiveRawEscape]::keybd_event(0x1B, 0, 0, [UIntPtr]::Zero)',
    'Start-Sleep -Milliseconds 25',
    '[SkydiveRawEscape]::keybd_event(0x1B, 0, 2, [UIntPtr]::Zero)',
    '"ok"',
  ].join('\n');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', script], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  });
  return { ok: result.status === 0, status: result.status };
};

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

// Samples the foreground (class + title, UTF-8) every ~50ms while a Start
// click is in flight, so a transient cloaked Start/search CoreWindow is seen.
const startUiForegroundSampler = (maxDurationMs = 15000) => {
  const script = [
    '[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)',
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Runtime.InteropServices;',
    'using System.Text;',
    'public class SkydiveStartSampler {',
    '    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();',
    '    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint processId);',
    '    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int count);',
    '    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hWnd, StringBuilder text, int count);',
    '}',
    '"@',
    '$seen = New-Object System.Collections.Generic.List[string]',
    `$deadline = [DateTime]::UtcNow.AddMilliseconds(${Number(maxDurationMs)})`,
    'while ([DateTime]::UtcNow -lt $deadline) {',
    '  $handle = [SkydiveStartSampler]::GetForegroundWindow()',
    '  [uint32]$ownerPid = 0',
    '  [void][SkydiveStartSampler]::GetWindowThreadProcessId($handle, [ref]$ownerPid)',
    '  $text = New-Object System.Text.StringBuilder 256',
    '  [void][SkydiveStartSampler]::GetWindowText($handle, $text, 256)',
    '  $cls = New-Object System.Text.StringBuilder 256',
    '  [void][SkydiveStartSampler]::GetClassName($handle, $cls, 256)',
    '  $proc = ""; try { $proc = [string](Get-Process -Id $ownerPid -ErrorAction Stop).ProcessName } catch { }',
    '  $entry = "{0}|{1}|{2}|{3}|{4}" -f $handle.ToInt64(), $ownerPid, $proc, $cls.ToString(), $text.ToString()',
    '  if ($seen.Count -eq 0 -or $seen[$seen.Count - 1] -ne $entry) { $seen.Add($entry) }',
    '  Start-Sleep -Milliseconds 50',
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
  const stop = () => {
    try {
      child.kill();
    } catch {}
  };
  return { child, done, stop };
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

// Tooltips/shadows owned by an app are not program windows; the runtime's own
// window discovery excludes the same shell helper classes.
const isTransientShellWindow = (window) =>
  /^(tooltips_class32|SysShadow|IME|MSCTFIME UI|#32768|ComboLBox|DummyDWMListenerWindow)$/i.test(
    String(window.className || ''),
  );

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

// Own-process read of the primary taskbar window: the shell can stop
// enumerating the auto-hidden Shell_TrayWnd (EnumWindows-based observations
// then only list the secondary taskbar) even though FindWindow/GetWindowRect
// and hit tests still see it.
const primaryTaskbarByFindWindow = () => {
  const script = [
    'Add-Type -TypeDefinition @"',
    'using System;',
    'using System.Runtime.InteropServices;',
    'public class SkydiveFindTray {',
    '  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string cls, string title);',
    '  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);',
    '  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);',
    '  [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr v);',
    '  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }',
    '}',
    '"@',
    '[void][SkydiveFindTray]::SetProcessDpiAwarenessContext([IntPtr](-4))',
    '$h = [SkydiveFindTray]::FindWindow("Shell_TrayWnd", $null)',
    'if ($h -eq [IntPtr]::Zero) { "null"; exit 0 }',
    '$r = New-Object SkydiveFindTray+RECT; [void][SkydiveFindTray]::GetWindowRect($h, [ref]$r)',
    '[pscustomobject]@{ hwnd = $h.ToInt64(); visible = [SkydiveFindTray]::IsWindowVisible($h); rect = [ordered]@{ x = $r.Left; y = $r.Top; width = ($r.Right - $r.Left); height = ($r.Bottom - $r.Top) } } | ConvertTo-Json -Compress',
  ].join('\n');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-Command', script], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  });
  const text = (result.stdout || '')
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.startsWith('{'))
    .pop();
  if (!text) return null;
  try {
    const parsed = JSON.parse(text);
    return {
      hwnd: Number(parsed.hwnd),
      visible: Boolean(parsed.visible),
      rect: parsed.rect || null,
    };
  } catch {
    return null;
  }
};

const findPrimaryTaskbar = (observation, infoWindows) => {
  const observed = (observation.windows || []).find(
    (window) => window.className === 'Shell_TrayWnd' && window.rect,
  );
  if (observed) return { source: 'observe', ...observed };
  const fromInfo = (infoWindows || []).find(
    (window) => window.className === 'Shell_TrayWnd' && window.rect,
  );
  if (fromInfo) return { source: 'window-info', ...fromInfo };
  const byFindWindow = primaryTaskbarByFindWindow();
  if (byFindWindow && byFindWindow.rect) {
    return {
      source: 'findwindow',
      hwnd: byFindWindow.hwnd,
      visible: byFindWindow.visible,
      rect: byFindWindow.rect,
      className: 'Shell_TrayWnd',
      title: '',
    };
  }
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
  const result = { notepad: null, menus: null, startCoreWindow: null };
  // A cloaked Start/search CoreWindow left foreground: close with a guarded
  // real Escape (the runtime cannot observe/click it).
  try {
    const fgNow = foregroundWindowDetailed();
    if (isStartCoreWindow(fgNow)) {
      const escapeAttempts = [];
      for (let i = 0; i < 3; i++) {
        const escapeResult = rawEscape();
        await sleep(550);
        const after = foregroundWindowDetailed();
        escapeAttempts.push({ attempt: i, escape: escapeResult, foregroundAfter: after });
        if (!isStartCoreWindow(after)) break;
      }
      result.startCoreWindow = {
        foregroundBefore: fgNow,
        escapeAttempts,
        foregroundAfter: foregroundWindowDetailed(),
      };
    }
  } catch (error) {
    result.startCoreWindow = { error: String((error && error.message) || error) };
  }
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
      const currentForeground = foregroundWindow();
      const foregroundTracked = Boolean(
        currentForeground && tracked.has(Number(currentForeground.hwnd)),
      );
      const stillOpen = visibleWindowsNow().filter((window) => tracked.has(Number(window.hwnd)));
      if (stillOpen.length > 0 || foregroundTracked) {
        const observation = await observeDesktop('emergency-cleanup');
        const startStillOpen =
          foregroundTracked && (state.startHwnds || []).includes(Number(currentForeground.hwnd))
            ? true
            : stillOpen.some((window) => (state.startHwnds || []).includes(Number(window.hwnd)));
        const point = startStillOpen ? state.startPoint : state.clockPoint;
        let clickRecord = null;
        let skippedClick = null;
        if (point) {
          const hit = hitTestPoint(point);
          if (isPrimaryTaskbarHit(hit)) {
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
          } else {
            skippedClick = {
              reason: 'point no longer resolves to the taskbar; no click sent',
              hit,
            };
          }
        }
        let finalForeground = foregroundWindow();
        let escapeClose = null;
        const fgStillTracked = Boolean(
          finalForeground && tracked.has(Number(finalForeground.hwnd)),
        );
        if (fgStillTracked || visibleWindowsNow().some((window) => tracked.has(window.hwnd))) {
          const detail = foregroundWindowDetailed();
          if (detail && /^Windows\.UI\.Core\.CoreWindow$/i.test(detail.className)) {
            const escapeResult = rawEscape();
            await sleep(700);
            finalForeground = foregroundWindow();
            escapeClose = { escape: escapeResult, foregroundAfter: foregroundWindowDetailed() };
          }
        }
        result.menus = {
          attemptedPoint: point,
          click: clickRecord,
          skippedClick,
          foregroundBefore: currentForeground,
          foregroundAfter: finalForeground,
          escapeClose,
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
  const performEdgeHover = async (streamId, point, observation, durationMs = 600) => {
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
        params: { method: 'auto', durationMs },
      });
    } catch (error) {
      record.error = String((error && error.message) || error);
    }
    return record;
  };
  const hoverObs = await observeDesktop('before-hover');
  const taskbarForHover = findPrimaryTaskbar(hoverObs, visibleWindowsNow());
  if (!taskbarForHover || !taskbarForHover.rect) {
    throw new Error('Primary taskbar window was not observed');
  }
  const taskbarRect = taskbarForHover.rect;
  const taskbarHwnd = Number(taskbarForHover.hwnd);
  // Reveal trigger verified on this desktop: the LAST pixel row of the
  // primary taskbar (a move to height-2 does not reveal it).
  const hoverPoint = {
    x: Number(taskbarRect.x) + Math.floor(Number(taskbarRect.width) / 2),
    y: Number(taskbarRect.y) + Number(taskbarRect.height) - 1,
  };
  const taskbarRegionPoints = {
    center: {
      x: Number(taskbarRect.x) + Math.floor(Number(taskbarRect.width) / 2),
      y: Number(taskbarRect.y) + Number(taskbarRect.height) - 30,
    },
    clock: {
      x: Number(taskbarRect.x) + Number(taskbarRect.width) - 60,
      y: Number(taskbarRect.y) + Math.floor(Number(taskbarRect.height) / 2),
    },
    start: {
      x: Number(taskbarRect.x) + 41,
      y: Number(taskbarRect.y) + Math.floor(Number(taskbarRect.height) / 2),
    },
  };
  const isPrimaryTaskbarHit = (hit) =>
    Boolean(hit) &&
    !hit.parseError &&
    (Number(hit.rootHwnd) === taskbarHwnd || /^Shell_TrayWnd$/.test(String(hit.rootClass || '')));
  summary.taskbar = {
    taskbarWindow: { hwnd: taskbarHwnd, source: taskbarForHover.source, rect: taskbarRect },
    hoverPoint,
    regionPoints: taskbarRegionPoints,
  };
  const baselineRegionHits = {};
  for (const [name, point] of Object.entries(taskbarRegionPoints)) {
    baselineRegionHits[name] = hitTestPoint(point);
  }
  const taskbarShownAtBaseline = Object.values(baselineRegionHits).some(isPrimaryTaskbarHit);
  summary.taskbar.baselineRegionHits = baselineRegionHits;
  summary.taskbar.taskbarShownAtBaseline = taskbarShownAtBaseline;
  log(
    `taskbar baseline shown=${taskbarShownAtBaseline} hoverPoint=(${hoverPoint.x},${hoverPoint.y}) ` +
      Object.entries(baselineRegionHits)
        .map(([name, hit]) => `${name}->${hit.rootClass}#${hit.rootHwnd}`)
        .join(' '),
  );

  const hoverAttempts = [await performEdgeHover('taskbar-hover', hoverPoint, hoverObs)];
  if (!hoverAttempts[0].result || hoverAttempts[0].result.status !== 'ok') {
    // A refused hover is environmental (foreground flapping) or means the
    // taskbar appeared mid-action; the reveal poll below still decides.
    const retryObs = await observeDesktop('before-hover-retry');
    hoverAttempts.push(await performEdgeHover('taskbar-hover-retry', hoverPoint, retryObs));
  }
  summary.taskbar.hoverAttempts = hoverAttempts;
  log(
    `hover attempts=${hoverAttempts
      .map(
        (attempt) =>
          `${attempt.streamId}@(${attempt.point.x},${attempt.point.y})=${attempt.result ? attempt.result.status : 'none'}${attempt.error ? ` error=${attempt.error}` : ''}`,
      )
      .join('; ')}`,
  );

  // The taskbar counts as shown only when a hit test at its region roots to
  // Shell_TrayWnd; its window rect stays full-size even while auto-hidden.
  const revealPolls = [];
  let revealHit = null;
  const revealStarted = Date.now();
  let revealIndex = 0;
  while (Date.now() - revealStarted < REVEAL_WAIT_MS) {
    await sleep(revealIndex === 0 ? 150 : 300);
    const centerHit = hitTestPoint(taskbarRegionPoints.center);
    revealPolls.push({ attempt: revealIndex++, at: new Date().toISOString(), centerHit });
    if (isPrimaryTaskbarHit(centerHit)) {
      revealHit = centerHit;
      break;
    }
  }
  const taskbarShownAfterHover = Boolean(revealHit);
  summary.taskbar.revealPolls = revealPolls;
  summary.taskbar.revealHit = revealHit;
  summary.taskbar.taskbarShownAfterHover = taskbarShownAfterHover;
  const revealCheck = taskbarShownAtBaseline ? 'not-applicable' : taskbarShownAfterHover;
  summary.checks.taskbarRevealedOnHover = revealCheck;
  if (taskbarShownAtBaseline) {
    summary.taskbar.notApplicableReason =
      'The primary taskbar was already hit-testable at baseline (auto-hide off or already revealed).';
  }
  log(
    `taskbar reveal check=${String(revealCheck)} shownAfterHover=${taskbarShownAfterHover} polls=${revealPolls.length}`,
  );

  // Early hide/re-reveal cycle: proves auto-hide while the desktop is still
  // untouched, before any taskbar click can leave the taskbar foreground.
  if (taskbarShownAfterHover) {
    const primaryScreen = (summary.baseline && summary.baseline.physicalScreen) || {
      width: 0,
      height: 0,
    };
    const earlyAwayPoint = {
      x: Math.floor(Number(primaryScreen.width) / 2),
      y: Math.floor(Number(primaryScreen.height) / 2),
    };
    const earlyAwayObs = await observeDesktop('early-pointer-away');
    const earlyAway = await performEdgeHover('early-pointer-away', earlyAwayPoint, earlyAwayObs, 300);
    const earlyHidePolls = [];
    let earlyHiddenHit = null;
    const earlyHideStarted = Date.now();
    while (Date.now() - earlyHideStarted < 5000) {
      await sleep(400);
      const centerHit = hitTestPoint(taskbarRegionPoints.center);
      earlyHidePolls.push({
        attempt: earlyHidePolls.length,
        at: new Date().toISOString(),
        centerHit,
      });
      if (!isPrimaryTaskbarHit(centerHit)) {
        earlyHiddenHit = centerHit;
        break;
      }
    }
    summary.taskbar.earlyHide = {
      awayPoint: earlyAwayPoint,
      hover: earlyAway,
      hidePolls: earlyHidePolls,
      hidden: Boolean(earlyHiddenHit),
    };
    log(
      `taskbar early hide after pointer away=${Boolean(earlyHiddenHit)} polls=${earlyHidePolls.length}`,
    );
    if (earlyHiddenHit) {
      const reRevealObs = await observeDesktop('before-re-reveal');
      const reReveal = await performEdgeHover('re-reveal', hoverPoint, reRevealObs, 400);
      const reRevealPolls = [];
      let reRevealHit = null;
      const reRevealStarted = Date.now();
      while (Date.now() - reRevealStarted < 4000) {
        await sleep(300);
        const centerHit = hitTestPoint(taskbarRegionPoints.center);
        reRevealPolls.push({
          attempt: reRevealPolls.length,
          at: new Date().toISOString(),
          centerHit,
        });
        if (isPrimaryTaskbarHit(centerHit)) {
          reRevealHit = centerHit;
          break;
        }
      }
      summary.taskbar.reReveal = {
        hover: reReveal,
        revealPolls: reRevealPolls,
        revealed: Boolean(reRevealHit),
      };
      log(`taskbar re-reveal=${Boolean(reRevealHit)} polls=${reRevealPolls.length}`);
    }
  }

  // Ensure the auto-hidden taskbar is actually shown under a point before any
  // click: hit-test, and if hidden, hover the last row again and re-check.
  const ensureTaskbarRevealed = async (label, point) => {
    const initialHit = hitTestPoint(point);
    if (isPrimaryTaskbarHit(initialHit)) {
      return { revealed: true, initialHit, rehover: null, finalHit: initialHit };
    }
    const observation = await observeDesktop(`rehover-${label}`);
    const rehover = await performEdgeHover(`rehover-${label}`, hoverPoint, observation, 400);
    let finalHit = initialHit;
    const deadline = Date.now() + 2500;
    while (Date.now() < deadline) {
      await sleep(250);
      finalHit = hitTestPoint(point);
      if (isPrimaryTaskbarHit(finalHit)) break;
    }
    return { revealed: isPrimaryTaskbarHit(finalHit), initialHit, rehover, finalHit };
  };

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
    const everythingWindowsAll = infoWindows.filter((window) => everythingMatches(window, knownPids));
    const everythingWindows = everythingWindowsAll.filter(
      (window) => !isTransientShellWindow(window),
    );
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
      transientEverythingWindows: everythingWindowsAll
        .filter(isTransientShellWindow)
        .map(compactWindow),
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
  // Runs before the Start probe: opening the cloaked Start/search window can
  // make the shell stop enumerating the primary Shell_TrayWnd (hit tests
  // still reveal it, but runtime observation-based clicks then fail), so the
  // clock must be exercised while the taskbar is still enumerated.
  const runClockPhase = async () => {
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
  // The primary taskbar is taken from the baseline observation: after a
  // Start/search CoreWindow cycle the shell may stop enumerating the
  // auto-hidden Shell_TrayWnd window (hit tests still reveal it), so a later
  // observation may only list the secondary taskbar.
  const baselineTaskbar = summary.taskbar && summary.taskbar.taskbarWindow;
  const clockTaskbar =
    baselineTaskbar && baselineTaskbar.rect
      ? {
          hwnd: baselineTaskbar.hwnd,
          source: 'baseline-primary-taskbar',
          rect: baselineTaskbar.rect,
        }
      : primaryTaskbar;
  if (!clockTaskbar || !clockTaskbar.rect) {
    clockPhase.skipped = 'Primary taskbar rect was not observed.';
    summary.checks.clockFlyoutOpened = 'not-applicable';
    summary.checks.flyoutClosed = 'not-applicable';
    log('clock phase skipped: taskbar not observed');
  } else {
    const taskbarRect = clockTaskbar.rect;
    clockPhase.taskbar = {
      hwnd: clockTaskbar.hwnd,
      source: clockTaskbar.source,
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

    clockPhase.reveal = await ensureTaskbarRevealed('clock', clockPhase.point);
    clockPhase.foregroundBefore = await foregroundWindow();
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
        if (isPrimaryTaskbarHit(hit)) return { allowed: true };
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
    clockPhase.foregroundAfterOpen = await foregroundWindow();
    clockPhase.observationAfterOpen = summarizeObservation(
      await observeDesktop('after-clock-click'),
    );
    const clockDelivered = Boolean(
      clockPhase.openAttempt.result && clockPhase.openAttempt.result.status === 'ok',
    );
    clockPhase.blocked = clockPhase.openAttempt.blocked || null;
    // A flyout can be a XAML island that never appears as a new top-level
    // window, so a foreground change also counts as "opened".
    clockPhase.foregroundChanged =
      Boolean(clockPhase.foregroundBefore) &&
      Boolean(clockPhase.foregroundAfterOpen) &&
      Number(clockPhase.foregroundBefore.hwnd) !== Number(clockPhase.foregroundAfterOpen.hwnd);
    clockPhase.opened = clockPhase.flyoutWindows.length > 0 || clockPhase.foregroundChanged;
    emergencyState.clockFlyoutHwnds = [
      ...clockPhase.flyoutWindows.map((window) => window.hwnd),
      ...(clockPhase.foregroundChanged ? [clockPhase.foregroundAfterOpen.hwnd] : []),
    ];
    summary.checks.clockFlyoutOpened = clockPhase.blocked
      ? 'not-applicable'
      : clockDelivered
        ? clockPhase.opened
        : false;
    if (clockPhase.blocked) {
      clockPhase.note = clockPhase.blocked;
      log(`clock point blocked: ${clockPhase.blocked}`);
    } else if (!clockDelivered) {
      clockPhase.note = 'The clock click was not delivered; see openAttempt.error/result.';
    }
    log(
      `clock click delivered=${clockDelivered} newWindows=${clockPhase.flyoutWindows.length} foregroundChanged=${clockPhase.foregroundChanged}`,
    );

    if (clockPhase.opened) {
      // Toggle the flyout closed by clicking the clock point again; verify by
      // foreground and window list, with a targeted Escape fallback.
      clockPhase.closeAttempts = await clickDesktopPointWithRetries(
        'clock-close',
        clockPhase.point,
        2,
        1000,
        (hit) => {
          clockPhase.closeHit = hit;
          if (isPrimaryTaskbarHit(hit)) return { allowed: true };
          return {
            allowed: false,
            reason:
              'The clock point is no longer on the taskbar; the flyout is closed with Escape instead.',
          };
        },
      );
      clockPhase.closeAttempt = clockPhase.closeAttempts[clockPhase.closeAttempts.length - 1];
      await sleep(1200);
      clockPhase.foregroundAfterClose = await foregroundWindow();
      const afterClose = visibleWindowsNow();
      clockPhase.windowsAfterClose = afterClose.map(compactWindow);
      const flyoutHwnds = new Set([
        ...clockPhase.flyoutWindows.map((window) => window.hwnd),
        ...(clockPhase.foregroundChanged ? [clockPhase.foregroundAfterOpen.hwnd] : []),
      ]);
      clockPhase.flyoutStillOpenAfterClick = afterClose
        .filter((window) => flyoutHwnds.has(window.hwnd))
        .map(compactWindow);
      clockPhase.foregroundStillFlyout =
        clockPhase.foregroundChanged &&
        Boolean(clockPhase.foregroundAfterClose) &&
        Number(clockPhase.foregroundAfterClose.hwnd) ===
          Number(clockPhase.foregroundAfterOpen.hwnd);
      if (clockPhase.flyoutStillOpenAfterClick.length > 0 || clockPhase.foregroundStillFlyout) {
        clockPhase.escapeFallback = await pressEscapeOnWindow(
          clockPhase.foregroundAfterClose && clockPhase.foregroundAfterClose.hwnd
            ? clockPhase.foregroundAfterClose.hwnd
            : clockPhase.flyoutStillOpenAfterClick[0].hwnd,
          'clock-flyout-escape',
        );
        await sleep(900);
        clockPhase.foregroundAfterEscape = await foregroundWindow();
      }
      const finalForeground = clockPhase.foregroundAfterEscape || clockPhase.foregroundAfterClose;
      const finalWindows = visibleWindowsNow();
      const windowsStillOpen = finalWindows.filter((window) => flyoutHwnds.has(window.hwnd));
      const foregroundStillFlyout =
        clockPhase.foregroundChanged &&
        Boolean(finalForeground) &&
        Number(finalForeground.hwnd) === Number(clockPhase.foregroundAfterOpen.hwnd);
      clockPhase.flyoutStillOpen = windowsStillOpen.length > 0 || foregroundStillFlyout;
      summary.checks.flyoutClosed = !clockPhase.flyoutStillOpen;
      clockPhase.observationAfterClose = summarizeObservation(
        await observeDesktop('after-clock-close'),
      );
      log(
        `clock flyout opened=${clockPhase.opened} stillOpen=${clockPhase.flyoutStillOpen} foreground=${finalForeground ? `${finalForeground.hwnd}:${finalForeground.title}` : 'null'}`,
      );
    } else {
      summary.checks.flyoutClosed = 'not-applicable';
    }
  }
  };

  // Reveals the auto-hidden taskbar for a point WITHOUT a new observation, so
  // the caller can click immediately with the same fresh snapshotId (hover
  // does not invalidate the desktop snapshot).
  const revealForClickWithSnapshot = async (label, point, snapshotId) => {
    const initialHit = hitTestPoint(point);
    if (isPrimaryTaskbarHit(initialHit)) {
      return { revealed: true, initialHit, hover: null, finalHit: initialHit, elapsedMs: 0 };
    }
    const t0 = Date.now();
    let hover = null;
    try {
      hover = {
        result: await runAction(`rehover-${label}`, {
          type: 'hover',
          target: {
            kind: 'desktopPoint',
            snapshotId,
            x: hoverPoint.x,
            y: hoverPoint.y,
          },
          params: { method: 'auto', durationMs: 0 },
        }),
      };
    } catch (error) {
      hover = { result: null, error: String((error && error.message) || error) };
    }
    let finalHit = initialHit;
    const deadline = Date.now() + 2500;
    while (Date.now() < deadline) {
      await sleep(60);
      finalHit = hitTestPoint(point);
      if (isPrimaryTaskbarHit(finalHit)) break;
    }
    return {
      revealed: isPrimaryTaskbarHit(finalHit),
      initialHit,
      hover,
      finalHit,
      elapsedMs: Date.now() - t0,
    };
  };

  await runClockPhase();

  // If the clock interaction left the taskbar window as foreground, Windows
  // keeps the auto-hidden taskbar shown and Start-close would restore the
  // taskbar as foreground. Release it with the user-authorized Ctrl+Alt+E
  // chord targeted at the taskbar window: this only activates Everything's
  // existing window (no user state changes, no processes started/stopped).
  const releaseTaskbarForeground = async () => {
    const fg = foregroundWindowDetailed();
    if (!fg || !/^Shell_(Secondary)?TrayWnd$/i.test(String(fg.className || ''))) {
      return { attempted: false, foreground: fg };
    }
    let response = null;
    try {
      response = await call('observe', { windowId: fg.hwnd, maxElements: 100, textLimit: 200 });
    } catch (error) {
      return { attempted: true, error: String((error && error.message) || error), foreground: fg };
    }
    if (response.error) {
      return { attempted: true, error: response.error, foreground: fg };
    }
    const snap = response.result;
    const elements = snap.elements || [];
    const element =
      elements.find((e) => /StartButton/i.test(String(e.automationId || ''))) || elements[0];
    if (!element) {
      return {
        attempted: true,
        error: 'taskbar window observation exposed no elements',
        foreground: fg,
      };
    }
    let result = null;
    let error = null;
    try {
      result = await runAction('foreground-release-hotkey', {
        type: 'press_key',
        target: { kind: 'element', snapshotId: snap.snapshotId, elementIndex: element.index },
        params: { method: 'auto', key: HOTKEY },
      });
    } catch (err) {
      error = String((err && err.message) || err);
    }
    await sleep(700);
    return {
      attempted: true,
      windowId: fg.hwnd,
      snapshotId: snap.snapshotId,
      element: {
        index: element.index,
        controlType: element.controlType,
        automationId: element.automationId,
        name: element.name,
      },
      result,
      error,
      foregroundAfter: foregroundWindowDetailed(),
    };
  };
  summary.foregroundReleaseAfterClock = await releaseTaskbarForeground();
  log(
    `foreground release after clock: attempted=${summary.foregroundReleaseAfterClock.attempted} foregroundAfter=${summary.foregroundReleaseAfterClock.foregroundAfter ? summary.foregroundReleaseAfterClock.foregroundAfter.className + ' ' + summary.foregroundReleaseAfterClock.foregroundAfter.title : 'n/a'} error=${JSON.stringify(summary.foregroundReleaseAfterClock.error || null)}`,
  );

  // --- Phase C: real click on Start -> Notepad -> close --------------------
  const startPhase = { point: null, attempts: [] };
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

  const firstStartObs = await observeDesktop('before-start-click');
  const taskbarForStart = findPrimaryTaskbar(firstStartObs, visibleWindowsNow());
  const firstStartElement = findStartElement(firstStartObs.elements);
  startPhase.taskbar = taskbarForStart
    ? { hwnd: taskbarForStart.hwnd, source: taskbarForStart.source, rect: taskbarForStart.rect }
    : null;
  if (firstStartElement) {
    startPhase.startElement = {
      index: firstStartElement.index,
      controlType: firstStartElement.controlType,
      name: firstStartElement.name,
      automationId: firstStartElement.automationId,
      frame: firstStartElement.frame,
    };
  }

  const deriveStartTarget = (obs) => {
    const element = findStartElement(obs.elements);
    const taskbar = findPrimaryTaskbar(obs, visibleWindowsNow());
    let point = null;
    let source = null;
    if (element && element.frame && Number(element.frame.width) > 0) {
      point = {
        x: Number(element.frame.x) + Math.floor(Number(element.frame.width) / 2),
        y: Number(element.frame.y) + Math.floor(Number(element.frame.height) / 2),
      };
      source = 'observed-start-element';
    } else if (taskbar && taskbar.rect) {
      point = {
        x: Number(taskbar.rect.x) + 24,
        y: Number(taskbar.rect.y) + Math.floor(Number(taskbar.rect.height) / 2),
      };
      source = 'taskbar-left-end-fallback';
    }
    return {
      point,
      source,
      element: element
        ? {
            index: element.index,
            controlType: element.controlType,
            name: element.name,
            automationId: element.automationId,
            frame: element.frame,
          }
        : null,
    };
  };

  const firstTarget = deriveStartTarget(firstStartObs);
  startPhase.point = firstTarget.point;
  startPhase.source = firstTarget.source;
  if (firstTarget.element) startPhase.startElement = firstTarget.element;
  emergencyState.startPoint = startPhase.point;
  log(
    `start point=${startPhase.point ? `(${startPhase.point.x},${startPhase.point.y})` : 'none'} source=${startPhase.source || 'none'} element=${firstStartElement ? `${firstStartElement.controlType} ${firstStartElement.name}` : 'none'}`,
  );

  if (!firstTarget.point) {
    summary.checks.startMenuOpened = 'not-applicable';
    summary.checks.appOpenedFromStart = 'not-applicable';
    summary.checks.appClosed = 'not-applicable';
    startPhase.skipped = 'No Start point could be derived from the observation.';
  } else {
    const openedAttempts = [];
    for (let attempt = 0; attempt < 4; attempt++) {
      if (openedAttempts.length > 0) break;
      const rec = { attempt };
      startPhase.attempts.push(rec);
      const tObs = Date.now();
      const obs = await observeDesktop(`start-open-attempt-${attempt}`);
      rec.observeDurationMs = Date.now() - tObs;
      rec.snapshotId = obs.snapshotId;
      const target = deriveStartTarget(obs);
      rec.point = target.point;
      rec.source = target.source;
      rec.startElement = target.element;
      if (target.point) {
        startPhase.point = target.point;
        startPhase.source = target.source;
        startPhase.startElement = target.element;
        emergencyState.startPoint = target.point;
      }
      if (!target.point) {
        rec.skipped = 'No Start point could be derived';
        continue;
      }
      // Minimal-gap reveal with the SAME snapshotId the click will use.
      const reveal = await revealForClickWithSnapshot(
        `start-${attempt}`,
        target.point,
        obs.snapshotId,
      );
      rec.reveal = reveal;
      rec.preClickForeground = await foregroundWindowDetailed();
      if (!reveal.revealed) {
        rec.skipped = 'Taskbar was not revealed at the Start point (no click sent).';
        log(
          `start attempt=${attempt} not revealed: initial=${reveal.initialHit.rootClass} final=${reveal.finalHit.rootClass} hover=${reveal.hover && reveal.hover.result ? reveal.hover.result.status : reveal.hover ? reveal.hover.error : 'none'}`,
        );
        await sleep(500);
        continue;
      }
      const sampler = startUiForegroundSampler(15000);
      const tClick = Date.now();
      // A real mouse click at the observed Start button centre: the UIA
      // Toggle pattern the runtime would use for this element does not open
      // the Start menu on this shell (verified), while the real click does.
      const record = await safeRunAction(`start-open-${attempt}`, {
        type: 'click',
        target: {
          kind: 'desktopPoint',
          snapshotId: obs.snapshotId,
          x: target.point.x,
          y: target.point.y,
        },
        params: { method: 'auto', button: 'left', clickCount: 1, waitForWindowMs: 0 },
      });
      const clickLatencyMs = Date.now() - tClick;
      await sleep(700);
      sampler.stop();
      const samplerResult = await sampler.done;
      const foregroundTransitions = String(samplerResult.stdout || '')
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter(Boolean)
        .map((line) => {
          const parts = line.split('|');
          return {
            hwnd: Number(parts[0]),
            pid: Number(parts[1]),
            processName: parts[2] || '',
            className: parts[3] || '',
            title: parts.slice(4).join('|'),
          };
        });
      rec.foregroundTransitions = foregroundTransitions;
      rec.click = {
        point: target.point,
        snapshotId: obs.snapshotId,
        latencyMs: clickLatencyMs,
        result: record.result,
        error: record.error,
        revealElapsedMs: reveal.elapsedMs,
      };
      rec.foregroundAfterClick = await foregroundWindowDetailed();
      const startEvidence =
        foregroundTransitions.find(isStartCoreWindow) ||
        (isStartCoreWindow(rec.foregroundAfterClick) ? rec.foregroundAfterClick : null);
      rec.startObserved = Boolean(startEvidence);
      rec.startEvidence = startEvidence;
      const obsAfterOpen = await observeDesktop(`after-start-click-${attempt}`);
      rec.runtimeObservationAfterClick = summarizeObservation(obsAfterOpen);
      rec.runtimeStartMenuVisible = Boolean(obsAfterOpen.startMenu && obsAfterOpen.startMenu.visible);
      log(
        `start attempt=${attempt} obsMs=${rec.observeDurationMs} revealMs=${reveal.elapsedMs} click=${record.result ? `${record.result.status}/${record.result.delivery}${record.result.error ? ' ' + record.result.error.ocuCode + ': ' + record.result.error.message : ''}` : 'err ' + record.error} clickMs=${clickLatencyMs} startObserved=${rec.startObserved} evidence=${startEvidence ? `${startEvidence.className} '${startEvidence.title}' pid=${startEvidence.pid} ${startEvidence.processName}` : 'none'} fgAfter=${rec.foregroundAfterClick ? `${rec.foregroundAfterClick.className} '${rec.foregroundAfterClick.title}'` : 'null'} runtimeStartMenuVisible=${rec.runtimeStartMenuVisible}`,
      );
      if (!rec.startObserved) {
        await sleep(500);
        continue;
      }
      openedAttempts.push(rec);

      // Attempt the real runtime UI path to open Notepad from Start.
      let notepadElement = findNotepadElement(obsAfterOpen.elements);
      let notepadSnapshotId = obsAfterOpen.snapshotId;
      let notepadSource = notepadElement ? { kind: 'desktop-observe' } : null;
      rec.startWindowObserves = [];
      if (!notepadElement && startEvidence && startEvidence.hwnd) {
        let response = null;
        try {
          response = await call('observe', {
            windowId: startEvidence.hwnd,
            maxElements: 1000,
            textLimit: 500,
          });
        } catch (error) {
          rec.startWindowObserves.push({
            windowId: startEvidence.hwnd,
            error: String((error && error.message) || error),
          });
        }
        if (response) {
          if (response.error) {
            rec.startWindowObserves.push({ windowId: startEvidence.hwnd, error: response.error });
          } else {
            const snap = response.result;
            rec.startWindowObserves.push({
              windowId: startEvidence.hwnd,
              processName: snap.processName,
              windowTitle: snap.windowTitle,
              elements: (snap.elements || []).length,
            });
            const found = findNotepadElement(snap.elements || []);
            if (found) {
              notepadElement = found;
              notepadSnapshotId = snap.snapshotId;
              notepadSource = { kind: 'window-observe', windowId: startEvidence.hwnd };
            }
          }
        }
      }
      if (!notepadElement) {
        summary.checks.appOpenedFromStart = 'blocked';
        summary.checks.appClosed = 'not-applicable';
        rec.blockedReason =
          'The opened Start/search window is a cloaked UWP CoreWindow: the runtime desktop observation reports no foreground window and startMenu.visible=false, and observing the Start window by hwnd returns action/target_not_found. No observed element exists for Notepad/search, so the probe did not type blindly; the Start menu is closed with a guarded Escape.';
        rec.observedStartElements = collectStartElementLabels(obsAfterOpen);
        log('notepad entry not observable in the Start menu; app opening blocked honestly');
      } else {
        rec.notepadSource = notepadSource;
        rec.notepadElement = notepadElement;
        const notepadClick = await safeRunAction(`notepad-open-${attempt}`, {
          type: 'click',
          target: {
            kind: 'element',
            snapshotId: notepadSnapshotId,
            elementIndex: notepadElement.index,
          },
          params: { method: 'auto', button: 'left', clickCount: 1 },
        });
        rec.notepadClick = notepadClick;
        let newNotepadProcesses = [];
        let newNotepadWindows = [];
        const notepadDeadline = Date.now() + 8000;
        while (Date.now() < notepadDeadline) {
          const processes = notepadProcesses();
          newNotepadProcesses = processes.filter((process) => !notepadBaselinePids.has(process.id));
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
        rec.newNotepadProcesses = newNotepadProcesses;
        rec.newNotepadWindows = newNotepadWindows.map(compactWindow);
        summary.checks.appOpenedFromStart = newNotepadProcesses.length > 0;
        if (newNotepadProcesses.length > 0) {
          const newPids = new Set(newNotepadProcesses.map((process) => process.id));
          const windowsToClose = visibleWindowsNow().filter(
            (window) =>
              !notepadBaselineHwnds.has(window.hwnd) && notepadWindowMatches(window, newPids),
          );
          rec.notepadCloseResults = windowsToClose.map((window) => ({
            hwnd: window.hwnd,
            result: closeWindow(window.hwnd),
          }));
          let remaining = notepadProcesses().filter(
            (process) => !notepadBaselinePids.has(process.id),
          );
          if (remaining.length > 0) {
            rec.notepadCloseFallbackResults = remaining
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
          rec.remainingNewNotepadProcesses = remaining;
          summary.checks.appClosed = remaining.length === 0;
        } else {
          summary.checks.appClosed = 'not-applicable';
        }
      }
    }
    const openedAttempt = openedAttempts[0] || null;
    summary.checks.startMenuOpened = Boolean(openedAttempt);
    startPhase.click = openedAttempt
      ? openedAttempt.click
      : startPhase.attempts.length
        ? startPhase.attempts[startPhase.attempts.length - 1].click || null
        : null;
    startPhase.startEvidence = openedAttempt ? openedAttempt.startEvidence : null;
    startPhase.runtimeStartMenuVisible = openedAttempt
      ? openedAttempt.runtimeStartMenuVisible
      : false;
    if (!openedAttempt) {
      summary.checks.appOpenedFromStart = summary.checks.appOpenedFromStart || 'not-applicable';
      summary.checks.appClosed = 'not-applicable';
      startPhase.note = 'The Start menu did not open on any attempt, so no app entry was attempted.';
    }

    if (openedAttempt) {
      emergencyState.startCoreWindow = openedAttempt.startEvidence;
      // Close the cloaked Start/search CoreWindow if it is still foreground.
      const foregroundBeforeClose = await foregroundWindowDetailed();
      startPhase.beforeClose = foregroundBeforeClose;
      if (isStartCoreWindow(foregroundBeforeClose)) {
        startPhase.closeMethod = 'raw-sendinput-escape';
        startPhase.escapeAttempts = [];
        for (let i = 0; i < 3; i++) {
          const escapeResult = rawEscape();
          await sleep(600);
          const after = await foregroundWindowDetailed();
          startPhase.escapeAttempts.push({
            attempt: i,
            escape: escapeResult,
            foregroundAfter: after,
          });
          if (!isStartCoreWindow(after)) break;
        }
      } else {
        startPhase.closeMethod = 'already-dismissed';
      }
      const foregroundAfterClose = await foregroundWindowDetailed();
      const afterCloseObs = await observeDesktop('after-start-close');
      startPhase.afterClose = {
        foreground: foregroundAfterClose,
        runtimeObservation: summarizeObservation(afterCloseObs),
        startMenuVisible: Boolean(afterCloseObs.startMenu && afterCloseObs.startMenu.visible),
      };
      startPhase.closedCleanly = !isStartCoreWindow(foregroundAfterClose);
      log(
        `start close method=${startPhase.closeMethod} fg=${foregroundAfterClose ? `${foregroundAfterClose.className} '${foregroundAfterClose.title}'` : 'null'} cleaned=${startPhase.closedCleanly}`,
      );
      emergencyState.startCoreWindow = startPhase.closedCleanly ? null : foregroundAfterClose;
    }
  }

  // --- Step 5: move the pointer away and check the taskbar hides ------------
  const awayObs = await observeDesktop('pointer-away');
  const primaryScreen = (summary.baseline && summary.baseline.physicalScreen) || {
    width: 0,
    height: 0,
  };
  const awayPoint = {
    x: Math.floor(Number(primaryScreen.width) / 2),
    y: Math.floor(Number(primaryScreen.height) / 2),
  };
  let awayResult = null;
  let awayError = null;
  try {
    awayResult = await runAction('pointer-away', {
      type: 'hover',
      target: {
        kind: 'desktopPoint',
        snapshotId: awayObs.snapshotId,
        x: awayPoint.x,
        y: awayPoint.y,
      },
      params: { method: 'auto', durationMs: 300 },
    });
  } catch (error) {
    awayError = String((error && error.message) || error);
  }
  const hidePolls = [];
  let hiddenHit = null;
  const hideStarted = Date.now();
  while (Date.now() - hideStarted < 5000) {
    await sleep(400);
    const centerHit = hitTestPoint(taskbarRegionPoints.center);
    hidePolls.push({ attempt: hidePolls.length, at: new Date().toISOString(), centerHit });
    if (!isPrimaryTaskbarHit(centerHit)) {
      hiddenHit = centerHit;
      break;
    }
  }
  const finalObs = await observeDesktop('final');
  summary.pointerAway = {
    awayPoint,
    snapshotId: awayObs.snapshotId,
    result: awayResult,
    error: awayError,
    hidePolls,
    hiddenHit,
    finalObservation: summarizeObservation(finalObs),
    finalRegionHits: {
      center: hitTestPoint(taskbarRegionPoints.center),
      start: hitTestPoint(taskbarRegionPoints.start),
      clock: hitTestPoint(taskbarRegionPoints.clock),
    },
  };
  const hideCheck = taskbarShownAtBaseline
    ? 'not-applicable'
    : revealCheck !== true
      ? 'not-applicable'
      : Boolean(hiddenHit)
        ? true
        : false;
  summary.checks.taskbarHiddenAfterLeave = hideCheck;
  if (hideCheck === 'not-applicable') {
    summary.pointerAway.notApplicableReason = taskbarShownAtBaseline
      ? 'The taskbar was already shown at baseline (auto-hide off or already revealed).'
      : 'No taskbar reveal was observed, so there was nothing to hide.';
  }
  log(
    `taskbar hide-after-leave check=${String(hideCheck)} hidden=${Boolean(hiddenHit)} polls=${hidePolls.length}`,
  );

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
