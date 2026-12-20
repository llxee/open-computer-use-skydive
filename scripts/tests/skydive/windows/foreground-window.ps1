# Reports the current foreground window as compact JSON (hwnd/pid/title).
# Used by overlay-exclusion.mjs to prove a real click on the non-focusable
# stop pill does not steal foreground.
$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

Add-Type -TypeDefinition @"
using System;
using System.Text;
using System.Runtime.InteropServices;

public class SkydiveForegroundWindow {
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint processId);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int count);
}
"@

$hwnd = [SkydiveForegroundWindow]::GetForegroundWindow()
$ownerPid = [uint32]0
[void][SkydiveForegroundWindow]::GetWindowThreadProcessId($hwnd, [ref]$ownerPid)
$title = New-Object System.Text.StringBuilder 512
[void][SkydiveForegroundWindow]::GetWindowText($hwnd, $title, 512)

$result = [ordered]@{
    hwnd = $hwnd.ToInt64()
    pid = $ownerPid
    title = $title.ToString()
}
$result | ConvertTo-Json -Depth 4 -Compress
