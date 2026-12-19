param(
    [string]$PidList = '',
    [switch]$AllVisible,
    [string]$TitleContains = ''
)

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }
$Pids = @()
if ($PidList.Length -gt 0) {
    $Pids = @($PidList.Split(',') | Where-Object { $_.Trim().Length -gt 0 } | ForEach-Object { [int]$_.Trim() })
}

Add-Type -TypeDefinition @"
using System;
using System.Text;
using System.Collections.Generic;
using System.Runtime.InteropServices;

public class SkydiveWinRow {
    public long Hwnd { get; set; }
    public uint Pid { get; set; }
    public string Title { get; set; }
    public string ClassName { get; set; }
    public bool Visible { get; set; }
    public int X { get; set; }
    public int Y { get; set; }
    public int Width { get; set; }
    public int Height { get; set; }
}

public class SkydiveWindowInfo {
    public delegate bool EnumProc(IntPtr h, IntPtr l);
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb, IntPtr l);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder sb, int n);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder sb, int n);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] public static extern int GetSystemMetrics(int n);

    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left, Top, Right, Bottom; }

    public static void MakeDpiAware() {
        try {
            if (SetProcessDpiAwarenessContext(new IntPtr(-4))) { return; }
        } catch { }
        try { SetProcessDPIAware(); } catch { }
    }

    public static SkydiveWinRow[] GetWindows() {
        var list = new List<SkydiveWinRow>();
        EnumWindows(delegate(IntPtr h, IntPtr l) {
            uint pid;
            GetWindowThreadProcessId(h, out pid);
            var title = new StringBuilder(512);
            GetWindowText(h, title, 512);
            var cls = new StringBuilder(256);
            GetClassName(h, cls, 256);
            RECT rc;
            GetWindowRect(h, out rc);
            list.Add(new SkydiveWinRow {
                Hwnd = h.ToInt64(),
                Pid = pid,
                Title = title.ToString(),
                ClassName = cls.ToString(),
                Visible = IsWindowVisible(h),
                X = rc.Left,
                Y = rc.Top,
                Width = rc.Right - rc.Left,
                Height = rc.Bottom - rc.Top
            });
            return true;
        }, IntPtr.Zero);
        return list.ToArray();
    }
}
"@

[SkydiveWindowInfo]::MakeDpiAware()
$screenWidth = [SkydiveWindowInfo]::GetSystemMetrics(0)
$screenHeight = [SkydiveWindowInfo]::GetSystemMetrics(1)

$rows = [SkydiveWindowInfo]::GetWindows()
$filtered = @()
foreach ($row in $rows) {
    if (-not $AllVisible -and $Pids.Count -eq 0) { continue }
    if ($Pids.Count -gt 0 -and ($Pids -notcontains [int]$row.Pid)) { continue }
    if ($AllVisible -and -not $row.Visible) { continue }
    if ($TitleContains.Length -gt 0 -and $row.Title.IndexOf($TitleContains, [StringComparison]::Ordinal) -lt 0) { continue }
    $filtered += [ordered]@{
        hwnd = $row.Hwnd
        pid = $row.Pid
        title = $row.Title
        className = $row.ClassName
        visible = $row.Visible
        rect = [ordered]@{ x = $row.X; y = $row.Y; width = $row.Width; height = $row.Height }
    }
}

$result = [ordered]@{
    physicalScreen = [ordered]@{ width = $screenWidth; height = $screenHeight }
    windows = @($filtered)
}
$result | ConvertTo-Json -Depth 8 -Compress
