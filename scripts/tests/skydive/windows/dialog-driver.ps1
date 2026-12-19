param(
    [Parameter(Mandatory = $true)][int]$TargetPid,
    [Parameter(Mandatory = $true)][string]$StateFile,
    [string]$Keys = '',
    [string]$ReleaseFile = '',
    [int]$TimeoutMs = 15000,
    [int]$HoldMs = 500,
    [string]$ExcludeTitlePrefix = 'Skydive Reference Host',
    [int]$MinWidth = 500,
    [int]$MinHeight = 200,
    [ValidateSet('keys', 'close', 'timeout')][string]$Mode = 'keys',
    [int]$TimeoutWaitMs = 70000,
    [int]$PostCloseWaitMs = 4000
)

# Finds a visible top-level dialog owned by TargetPid, records its physical
# screen rect into StateFile, holds it open, then performs the requested
# decision without ever clicking allow implicitly:
#   keys    (default) - send Keys (SendKeys syntax) to the foreground dialog.
#                       Used by existing allow (+{TAB}{ENTER}) and deny ({ENTER})
#                       flows; behavior is unchanged when -Mode is omitted.
#   close             - post WM_CLOSE to the dialog (no keyboard input). This
#                       matches the user closing the native dialog with its
#                       window close button.
#   timeout           - hold without any input until ReleaseFile appears or
#                       TimeoutWaitMs elapses, then post WM_CLOSE to dismiss the
#                       dialog for cleanup. No keys are ever sent.
# Hold waits for ReleaseFile (if provided) or HoldMs; timeout waits for
# ReleaseFile (if provided) or TimeoutWaitMs.
# State phases: not_found | found | sent | closed_before_action.
# Exit codes: 0 = keys sent or close requested, 2 = dialog not found, 1 = error.

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

Add-Type -TypeDefinition @"
using System;
using System.Text;
using System.Collections.Generic;
using System.Runtime.InteropServices;

public class SkydiveDialogFinder {
    public delegate bool EnumProc(IntPtr h, IntPtr l);
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb, IntPtr l);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr h);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder sb, int n);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder sb, int n);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
    [DllImport("user32.dll")] public static extern bool BringWindowToTop(IntPtr h);
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern bool AttachThreadInput(uint idAttach, uint idAttachTo, bool attach);
    [DllImport("kernel32.dll")] public static extern uint GetCurrentThreadId();
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam);

    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left, Top, Right, Bottom; }

    public static void MakeDpiAware() {
        try {
            if (SetProcessDpiAwarenessContext(new IntPtr(-4))) { return; }
        } catch { }
        try { SetProcessDPIAware(); } catch { }
    }

    public static long FindDialog(uint targetPid, string excludePrefix, int minWidth, int minHeight) {
        long found = 0;
        EnumWindows(delegate(IntPtr h, IntPtr l) {
            if (!IsWindowVisible(h)) { return true; }
            uint pid;
            GetWindowThreadProcessId(h, out pid);
            if (pid != targetPid) { return true; }
            var title = new StringBuilder(512);
            GetWindowText(h, title, 512);
            string text = title.ToString();
            if (text.Length == 0) { return true; }
            if (excludePrefix.Length > 0 && text.StartsWith(excludePrefix, StringComparison.Ordinal)) { return true; }
            RECT rc;
            GetWindowRect(h, out rc);
            int width = rc.Right - rc.Left;
            int height = rc.Bottom - rc.Top;
            if (width < minWidth || height < minHeight) { return true; }
            found = h.ToInt64();
            return false;
        }, IntPtr.Zero);
        return found;
    }

    public static bool Exists(long hwnd) {
        IntPtr h = new IntPtr(hwnd);
        return IsWindow(h) && IsWindowVisible(h);
    }

    public static bool Activate(long hwnd) {
        return SetForegroundWindow(new IntPtr(hwnd));
    }

    // Best-effort forced activation across foreground-lock conditions. Returns
    // true when the target dialog is the foreground window afterwards.
    public static bool ForceForeground(long hwnd) {
        IntPtr target = new IntPtr(hwnd);
        IntPtr current = GetForegroundWindow();
        if (current == target) { return true; }
        uint fgPid;
        uint fgThread = GetWindowThreadProcessId(current, out fgPid);
        uint targetPid;
        uint targetThread = GetWindowThreadProcessId(target, out targetPid);
        uint me = GetCurrentThreadId();
        bool a1 = false;
        bool a2 = false;
        try {
            if (fgThread != 0 && fgThread != me) { a1 = AttachThreadInput(me, fgThread, true); }
            if (targetThread != 0 && targetThread != me) { a2 = AttachThreadInput(me, targetThread, true); }
            BringWindowToTop(target);
            SetForegroundWindow(target);
        } finally {
            if (a2) { AttachThreadInput(me, targetThread, false); }
            if (a1) { AttachThreadInput(me, fgThread, false); }
        }
        return GetForegroundWindow() == target;
    }

    public static long Foreground() {
        return GetForegroundWindow().ToInt64();
    }

    public static string TitleOf(long hwnd) {
        var title = new StringBuilder(512);
        GetWindowText(new IntPtr(hwnd), title, 512);
        return title.ToString();
    }

    public static string ClassOf(long hwnd) {
        var cls = new StringBuilder(256);
        GetClassName(new IntPtr(hwnd), cls, 256);
        return cls.ToString();
    }

    public static int[] RectOf(long hwnd) {
        RECT rc;
        GetWindowRect(new IntPtr(hwnd), out rc);
        return new int[] { rc.Left, rc.Top, rc.Right - rc.Left, rc.Bottom - rc.Top };
    }

    // Posts WM_CLOSE to the dialog window (user window-close equivalent).
    public static bool RequestClose(long hwnd) {
        return PostMessage(new IntPtr(hwnd), 0x0010, IntPtr.Zero, IntPtr.Zero);
    }
}
"@

Add-Type -AssemblyName System.Windows.Forms
[SkydiveDialogFinder]::MakeDpiAware()

$stateDir = Split-Path -Parent $StateFile
if ($stateDir -and -not (Test-Path -LiteralPath $stateDir)) {
    New-Item -ItemType Directory -Force -Path $stateDir | Out-Null
}

function Write-State {
    param([hashtable]$State)
    $json = $State | ConvertTo-Json -Depth 6 -Compress
    $tmp = "$StateFile.tmp"
    Set-Content -LiteralPath $tmp -Value $json -Encoding utf8
    Move-Item -LiteralPath $tmp -Destination $StateFile -Force
}

if ($Mode -eq 'keys' -and $Keys.Length -eq 0) {
    Write-State @{ phase = 'error'; mode = $Mode; message = 'keys mode requires -Keys' }
    Write-Output (Get-Content -LiteralPath $StateFile -Raw)
    exit 1
}

$stopwatch = [System.Diagnostics.Stopwatch]::StartNew()
$dialogHwnd = 0L
while ($stopwatch.ElapsedMilliseconds -lt $TimeoutMs) {
    $dialogHwnd = [SkydiveDialogFinder]::FindDialog([uint32]$TargetPid, $ExcludeTitlePrefix, $MinWidth, $MinHeight)
    if ($dialogHwnd -ne 0L) { break }
    Start-Sleep -Milliseconds 40
}

if ($dialogHwnd -eq 0L) {
    Write-State @{ phase = 'not_found'; mode = $Mode; targetPid = $TargetPid; timeoutMs = $TimeoutMs; elapsedMs = $stopwatch.ElapsedMilliseconds }
    Write-Output (Get-Content -LiteralPath $StateFile -Raw)
    exit 2
}

# Give the native dialog time to finish painting before exposing it for sampling.
Start-Sleep -Milliseconds 300
$rect = [SkydiveDialogFinder]::RectOf($dialogHwnd)
$title = [SkydiveDialogFinder]::TitleOf($dialogHwnd)
$class = [SkydiveDialogFinder]::ClassOf($dialogHwnd)
$foundAtMs = $stopwatch.ElapsedMilliseconds
Write-State @{
    phase = 'found'
    mode = $Mode
    targetPid = $TargetPid
    hwnd = $dialogHwnd
    title = $title
    className = $class
    rect = @{ x = $rect[0]; y = $rect[1]; width = $rect[2]; height = $rect[3] }
    foundAtMs = $foundAtMs
}

# Hold the dialog open without any input until ReleaseFile appears or the
# configured hold expires. timeout mode uses TimeoutWaitMs; other modes HoldMs.
$holdDurationMs = $HoldMs
if ($Mode -eq 'timeout') { $holdDurationMs = $TimeoutWaitMs }
$holdDeadline = $stopwatch.ElapsedMilliseconds + $holdDurationMs
if ($ReleaseFile.Length -gt 0) {
    while ($stopwatch.ElapsedMilliseconds -lt $holdDeadline -and -not (Test-Path -LiteralPath $ReleaseFile)) {
        Start-Sleep -Milliseconds 50
    }
} else {
    $remaining = $holdDeadline - $stopwatch.ElapsedMilliseconds
    if ($remaining -gt 0) { Start-Sleep -Milliseconds $remaining }
}
$heldUntilMs = $stopwatch.ElapsedMilliseconds

if (-not [SkydiveDialogFinder]::Exists($dialogHwnd)) {
    Write-State @{ phase = 'closed_before_action'; mode = $Mode; hwnd = $dialogHwnd; elapsedMs = $stopwatch.ElapsedMilliseconds }
    Write-Output (Get-Content -LiteralPath $StateFile -Raw)
    exit 1
}

if ($Mode -eq 'keys') {
    $activated = [SkydiveDialogFinder]::ForceForeground($dialogHwnd)
    $fgWait = [System.Diagnostics.Stopwatch]::StartNew()
    while ($fgWait.ElapsedMilliseconds -lt 2000 -and [SkydiveDialogFinder]::Foreground() -ne $dialogHwnd) {
        Start-Sleep -Milliseconds 60
        $activated = [SkydiveDialogFinder]::ForceForeground($dialogHwnd) -or $activated
    }
    $foregroundBefore = [SkydiveDialogFinder]::Foreground()
    $foregroundMatched = ($foregroundBefore -eq $dialogHwnd)
    $keyTokens = @([regex]::Matches($Keys, '(?:\+|\^|%|~)?(?:\{[^}]+\}|.)') | ForEach-Object { $_.Value })
    foreach ($keyToken in $keyTokens) {
        if (-not [SkydiveDialogFinder]::Exists($dialogHwnd)) { break }
        if ([SkydiveDialogFinder]::Foreground() -ne $dialogHwnd) {
            [void][SkydiveDialogFinder]::ForceForeground($dialogHwnd)
            $tokenFgWait = [System.Diagnostics.Stopwatch]::StartNew()
            while ($tokenFgWait.ElapsedMilliseconds -lt 800 -and [SkydiveDialogFinder]::Foreground() -ne $dialogHwnd) {
                Start-Sleep -Milliseconds 50
                [void][SkydiveDialogFinder]::ForceForeground($dialogHwnd)
            }
        }
        # Only send tokens when the dialog truly owns the foreground; sending a
        # partial chord to the wrong window can activate the default (deny) button.
        if ([SkydiveDialogFinder]::Foreground() -eq $dialogHwnd) {
            [System.Windows.Forms.SendKeys]::SendWait($keyToken)
            Start-Sleep -Milliseconds 160
        }
    }

    $closedWithin = $null
    $closeWatch = [System.Diagnostics.Stopwatch]::StartNew()
    while ($closeWatch.ElapsedMilliseconds -lt $PostCloseWaitMs) {
        if (-not [SkydiveDialogFinder]::Exists($dialogHwnd)) {
            $closedWithin = $closeWatch.ElapsedMilliseconds
            break
        }
        Start-Sleep -Milliseconds 40
    }

    Write-State @{
        phase = 'sent'
        mode = $Mode
        targetPid = $TargetPid
        hwnd = $dialogHwnd
        title = $title
        keys = $Keys
        activated = $activated
        foregroundMatched = $foregroundMatched
        rect = @{ x = $rect[0]; y = $rect[1]; width = $rect[2]; height = $rect[3] }
        foundAtMs = $foundAtMs
        heldUntilMs = $heldUntilMs
        sentAtMs = $stopwatch.ElapsedMilliseconds
        dialogClosed = ($closedWithin -ne $null)
        closedWithinMs = $closedWithin
    }
    Write-Output (Get-Content -LiteralPath $StateFile -Raw)
    exit 0
}

# close / timeout modes: never send keys; post WM_CLOSE to dismiss the dialog.
$closeRequested = [SkydiveDialogFinder]::RequestClose($dialogHwnd)
$closedWithin = $null
$closeWatch = [System.Diagnostics.Stopwatch]::StartNew()
while ($closeWatch.ElapsedMilliseconds -lt $PostCloseWaitMs) {
    if (-not [SkydiveDialogFinder]::Exists($dialogHwnd)) {
        $closedWithin = $closeWatch.ElapsedMilliseconds
        break
    }
    Start-Sleep -Milliseconds 40
}

Write-State @{
    phase = 'sent'
    mode = $Mode
    targetPid = $TargetPid
    hwnd = $dialogHwnd
    title = $title
    keys = ''
    closeRequested = $closeRequested
    rect = @{ x = $rect[0]; y = $rect[1]; width = $rect[2]; height = $rect[3] }
    foundAtMs = $foundAtMs
    heldUntilMs = $heldUntilMs
    sentAtMs = $stopwatch.ElapsedMilliseconds
    timeoutWaitMs = $(if ($Mode -eq 'timeout') { $TimeoutWaitMs } else { $null })
    dialogClosed = ($closedWithin -ne $null)
    closedWithinMs = $closedWithin
}
Write-Output (Get-Content -LiteralPath $StateFile -Raw)
exit 0
