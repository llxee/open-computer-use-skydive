# Posts WM_CLOSE to a window handle (no focus change, no forced terminate).
# Used by desktop-open.mjs to close only windows this probe opened.
param(
    [Parameter(Mandatory = $true)][long]$Hwnd
)

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;

public class SkydiveCloseWindow {
    [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr hWnd);
    [DllImport("user32.dll", SetLastError = true)] public static extern bool PostMessage(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam);
}
"@

$WM_CLOSE = 0x0010
$handle = [IntPtr]$Hwnd
$result = [ordered]@{
    hwnd = $Hwnd
    exists = $false
    posted = $false
}
if ([SkydiveCloseWindow]::IsWindow($handle)) {
    $result.exists = $true
    $result.posted = [SkydiveCloseWindow]::PostMessage($handle, $WM_CLOSE, [IntPtr]::Zero, [IntPtr]::Zero)
}
$result | ConvertTo-Json -Depth 4 -Compress
