param(
    [Parameter(Mandatory = $true)][long]$Hwnd,
    [int]$Dx = 40,
    [int]$Dy = 0
)

# Moves a top-level window by (dx, dy) physical screen pixels without resizing,
# changing z-order, or activating it. Used by protected-negative stale-target
# scenarios to change window geometry while a confirmation dialog is pending.
# Emits JSON { hwnd, dx, dy, before, after, moved }.

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;

public class SkydiveWindowMover {
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr h);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint flags);

    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left, Top, Right, Bottom; }

    public static void MakeDpiAware() {
        try {
            if (SetProcessDpiAwarenessContext(new IntPtr(-4))) { return; }
        } catch { }
        try { SetProcessDPIAware(); } catch { }
    }

    public static bool Exists(long hwnd) {
        return IsWindow(new IntPtr(hwnd));
    }

    public static int[] RectOf(long hwnd) {
        RECT rc;
        GetWindowRect(new IntPtr(hwnd), out rc);
        return new int[] { rc.Left, rc.Top, rc.Right - rc.Left, rc.Bottom - rc.Top };
    }

    public static bool MoveBy(long hwnd, int dx, int dy) {
        RECT rc;
        if (!GetWindowRect(new IntPtr(hwnd), out rc)) { return false; }
        // SWP_NOSIZE (0x0001) | SWP_NOZORDER (0x0004) | SWP_NOACTIVATE (0x0010)
        return SetWindowPos(new IntPtr(hwnd), IntPtr.Zero, rc.Left + dx, rc.Top + dy, 0, 0, 0x0015);
    }
}
"@

[SkydiveWindowMover]::MakeDpiAware()

if (-not [SkydiveWindowMover]::Exists($Hwnd)) {
    $notFound = [ordered]@{
        hwnd = $Hwnd
        dx = $Dx
        dy = $Dy
        error = 'window not found'
        moved = $false
    }
    $notFound | ConvertTo-Json -Depth 5 -Compress
    exit 1
}

$before = [SkydiveWindowMover]::RectOf($Hwnd)
$ok = [SkydiveWindowMover]::MoveBy($Hwnd, $Dx, $Dy)
Start-Sleep -Milliseconds 120
$after = [SkydiveWindowMover]::RectOf($Hwnd)

$result = [ordered]@{
    hwnd = $Hwnd
    dx = $Dx
    dy = $Dy
    before = [ordered]@{ x = $before[0]; y = $before[1]; width = $before[2]; height = $before[3] }
    after = [ordered]@{ x = $after[0]; y = $after[1]; width = $after[2]; height = $after[3] }
    moved = [bool]$ok
}
$result | ConvertTo-Json -Depth 5 -Compress
if (-not $ok) { exit 1 }
