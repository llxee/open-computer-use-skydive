param(
    [ValidateSet('hidden', 'button')][string]$Mode = 'button',
    [Parameter(Mandatory = $true)][string]$FixtureTitle,
    [Parameter(Mandatory = $true)][long]$FixtureHwnd
)

# Test-only probe for the verified unique minimized WPF fixture taskbar icon.
# - hidden: checks the primary monitor bottom row (inside the hidden taskbar
#   row) is not Shell_TrayWnd while the fixture is minimized.
# - button: captures the primary taskbar strip into memory only, searches for
#   the fixture's exact four-quadrant rare solid color marker, validates one
#   unique 2x2 pattern layout, computes its center, and verifies WindowFromPoint
#   at that center resolves to Shell_TrayWnd. It never writes pixels, never
#   clicks, never changes settings, and fails closed on missing/ambiguous
#   markers, a non-unique/non-minimized fixture, or a hit-test mismatch.

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

Add-Type -TypeDefinition @"
using System;
using System.Text;
using System.Collections.Generic;
using System.Runtime.InteropServices;

public class SkydiveTaskbarButtonProbe {
    public delegate bool EnumProc(IntPtr h, IntPtr l);
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string className, string windowName);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb, IntPtr l);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder sb, int n);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder sb, int n);
    [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(POINT p);
    [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr h, uint flags);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT rect);
    [DllImport("user32.dll")] public static extern int GetSystemMetrics(int n);

    [StructLayout(LayoutKind.Sequential)]
    public struct POINT { public int X; public int Y; }
    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left; public int Top; public int Right; public int Bottom; }

    public class HitResult {
        public long Direct { get; set; }
        public long RootHwnd { get; set; }
        public string RootClass { get; set; }
    }

    public static void MakeDpiAware() {
        try { if (SetProcessDpiAwarenessContext(new IntPtr(-4))) { return; } } catch { }
        try { SetProcessDPIAware(); } catch { }
    }

    public static HitResult HitTest(int x, int y) {
        var point = new POINT();
        point.X = x;
        point.Y = y;
        IntPtr direct = WindowFromPoint(point);
        IntPtr root = GetAncestor(direct, 2);
        if (root == IntPtr.Zero) { root = direct; }
        var cls = new StringBuilder(256);
        if (root != IntPtr.Zero) { GetClassName(root, cls, 256); }
        return new HitResult { Direct = direct.ToInt64(), RootHwnd = root.ToInt64(), RootClass = cls.ToString() };
    }

    public static long[] VisibleWindowsWithExactTitle(string title) {
        var list = new List<long>();
        EnumWindows(delegate(IntPtr h, IntPtr l) {
            if (!IsWindowVisible(h)) { return true; }
            var sb = new StringBuilder(512);
            GetWindowText(h, sb, 512);
            if (sb.ToString() == title) { list.Add(h.ToInt64()); }
            return true;
        }, IntPtr.Zero);
        return list.ToArray();
    }

    public static bool Minimized(long hwnd) {
        return IsIconic(new IntPtr(hwnd));
    }

    public static int[] WindowRect(long hwnd) {
        RECT rect;
        if (!GetWindowRect(new IntPtr(hwnd), out rect)) { return new int[] { 0, 0, 0, 0 }; }
        return new int[] { rect.Left, rect.Top, rect.Right - rect.Left, rect.Bottom - rect.Top };
    }
}
"@

function Write-Result($value) {
    Write-Output ($value | ConvertTo-Json -Depth 6 -Compress)
    exit 0
}

try {
    [SkydiveTaskbarButtonProbe]::MakeDpiAware()
    $trayHwnd = [SkydiveTaskbarButtonProbe]::FindWindow('Shell_TrayWnd', $null)
    if ($trayHwnd -eq [IntPtr]::Zero) {
        Write-Result @{ ok = $false; reason = 'no_taskbar' }
    }
    $trayHwndValue = $trayHwnd.ToInt64()

    $fixtureWindows = @([SkydiveTaskbarButtonProbe]::VisibleWindowsWithExactTitle($FixtureTitle))
    $fixtureUnique = ($fixtureWindows.Count -eq 1 -and [long]$fixtureWindows[0] -eq $FixtureHwnd)
    if (-not $fixtureUnique) {
        Write-Result @{ ok = $false; reason = 'fixture_not_unique'; fixtureUnique = $false }
    }
    $fixtureMinimized = [SkydiveTaskbarButtonProbe]::Minimized($FixtureHwnd)
    if (-not $fixtureMinimized) {
        Write-Result @{ ok = $false; reason = 'fixture_not_minimized'; fixtureUnique = $true; fixtureMinimized = $false }
    }

    $primaryWidth = [int][SkydiveTaskbarButtonProbe]::GetSystemMetrics(0)
    $primaryHeight = [int][SkydiveTaskbarButtonProbe]::GetSystemMetrics(1)
    if ($primaryWidth -le 0 -or $primaryHeight -le 0) {
        Write-Result @{ ok = $false; reason = 'primary_screen_unavailable'; fixtureUnique = $true; fixtureMinimized = $true }
    }

    if ($Mode -eq 'hidden') {
        $bottomX = [int][math]::Floor($primaryWidth / 2.0)
        # Auto-hide retains a thin Windows activation strip at the last pixel.
        # Probe inside the button row instead; the action itself hits the edge.
        $bottomY = $primaryHeight - 16
        $hit = [SkydiveTaskbarButtonProbe]::HitTest($bottomX, $bottomY)
        $hitIsTaskbar = ([long]$hit.RootHwnd -eq $trayHwndValue -or $hit.RootClass -eq 'Shell_TrayWnd')
        Write-Result @{
            ok = $true
            mode = 'hidden'
            fixtureUnique = $true
            fixtureMinimized = $true
            hidden = (-not $hitIsTaskbar)
            bottomHitIsTaskbar = $hitIsTaskbar
        }
    }

    $taskbarRect = [SkydiveTaskbarButtonProbe]::WindowRect($trayHwndValue)
    $stripX = [int]$taskbarRect[0]
    $stripY = [int]$taskbarRect[1]
    $stripW = [int]$taskbarRect[2]
    $stripH = [int]$taskbarRect[3]
    if ($stripX -lt 0) { $stripW += $stripX; $stripX = 0 }
    if ($stripY -lt 0) { $stripH += $stripY; $stripY = 0 }
    if ($stripX + $stripW -gt $primaryWidth) { $stripW = $primaryWidth - $stripX }
    if ($stripY + $stripH -gt $primaryHeight) { $stripH = $primaryHeight - $stripY }
    if ($stripW -le 0 -or $stripH -le 0) {
        Write-Result @{ ok = $false; reason = 'taskbar_rect_unavailable'; fixtureUnique = $true; fixtureMinimized = $true }
    }
    if ($stripH -lt 16) { Write-Result @{ ok = $false; reason = 'taskbar_still_hidden' } }

    Add-Type -AssemblyName System.Drawing
    $bitmap = New-Object System.Drawing.Bitmap($stripW, $stripH, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $bytes = $null
    $stride = 0
    try {
        $gfx = [System.Drawing.Graphics]::FromImage($bitmap)
        try {
            $gfx.CopyFromScreen($stripX, $stripY, 0, 0, (New-Object System.Drawing.Size($stripW, $stripH)))
        } finally {
            $gfx.Dispose()
        }
        $lockRect = New-Object System.Drawing.Rectangle(0, 0, $stripW, $stripH)
        $data = $bitmap.LockBits($lockRect, [System.Drawing.Imaging.ImageLockMode]::ReadOnly, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
        $stride = [int]$data.Stride
        $bytes = New-Object byte[] ($stride * $stripH)
        try {
            [System.Runtime.InteropServices.Marshal]::Copy($data.Scan0, $bytes, 0, $bytes.Length)
        } finally {
            $bitmap.UnlockBits($data)
        }
    } finally {
        $bitmap.Dispose()
    }

    $matchedPoints = New-Object System.Collections.Generic.List[object]
    for ($py = 0; $py -lt $stripH; $py++) {
        $row = $py * $stride
        for ($px = 0; $px -lt $stripW; $px++) {
            $idx = $row + ($px * 4)
            $blue = [int]$bytes[$idx]
            $green = [int]$bytes[$idx + 1]
            $red = [int]$bytes[$idx + 2]
            $kind = ''
            if ($red -ge 235 -and $green -le 20 -and $blue -ge 235) { $kind = 'tl' }
            elseif ($red -le 20 -and $green -ge 235 -and $blue -ge 235) { $kind = 'tr' }
            elseif ($red -ge 235 -and $green -ge 235 -and $blue -le 20) { $kind = 'bl' }
            elseif ($red -le 20 -and $green -ge 235 -and $blue -le 20) { $kind = 'br' }
            if ($kind.Length -gt 0) {
                $matchedPoints.Add([pscustomobject]@{ x = $px; y = $py; c = $kind })
            }
        }
    }
    if ($matchedPoints.Count -lt 4) {
        Write-Result @{ ok = $false; reason = 'marker_not_found'; fixtureUnique = $true; fixtureMinimized = $true; matchedPixels = $matchedPoints.Count }
    }

    $clusters = New-Object System.Collections.Generic.List[object]
    foreach ($pt in $matchedPoints) {
        $hits = @()
        for ($ci = 0; $ci -lt $clusters.Count; $ci++) {
            $cl = $clusters[$ci]
            if ($pt.x -ge ($cl.minX - 4) -and $pt.x -le ($cl.maxX + 4) -and
                $pt.y -ge ($cl.minY - 4) -and $pt.y -le ($cl.maxY + 4)) {
                $hits += $ci
            }
        }
        if ($hits.Count -eq 0) {
            $pts = New-Object System.Collections.Generic.List[object]
            $pts.Add($pt)
            $clusters.Add([pscustomobject]@{ points = $pts; minX = $pt.x; maxX = $pt.x; minY = $pt.y; maxY = $pt.y })
        } else {
            $mergedPoints = New-Object System.Collections.Generic.List[object]
            $minX = $pt.x; $maxX = $pt.x; $minY = $pt.y; $maxY = $pt.y
            for ($hi = 0; $hi -lt $hits.Count; $hi++) {
                $other = $clusters[$hits[$hi]]
                foreach ($p in $other.points) { $mergedPoints.Add($p) }
                if ($other.minX -lt $minX) { $minX = $other.minX }
                if ($other.maxX -gt $maxX) { $maxX = $other.maxX }
                if ($other.minY -lt $minY) { $minY = $other.minY }
                if ($other.maxY -gt $maxY) { $maxY = $other.maxY }
            }
            $mergedPoints.Add($pt)
            $nextClusters = New-Object System.Collections.Generic.List[object]
            for ($ci = 0; $ci -lt $clusters.Count; $ci++) {
                if ($hits -notcontains $ci) { $nextClusters.Add($clusters[$ci]) }
            }
            $nextClusters.Add([pscustomobject]@{ points = $mergedPoints; minX = $minX; maxX = $maxX; minY = $minY; maxY = $maxY })
            $clusters = $nextClusters
        }
    }

    $valid = @()
    $clustersWithAllColors = 0
    foreach ($cl in $clusters) {
        $groups = @{
            tl = New-Object System.Collections.Generic.List[object]
            tr = New-Object System.Collections.Generic.List[object]
            bl = New-Object System.Collections.Generic.List[object]
            br = New-Object System.Collections.Generic.List[object]
        }
        foreach ($p in $cl.points) { $groups[$p.c].Add($p) }
        if ($groups.tl.Count -eq 0 -or $groups.tr.Count -eq 0 -or $groups.bl.Count -eq 0 -or $groups.br.Count -eq 0) {
            continue
        }
        $clustersWithAllColors++
        $w = $cl.maxX - $cl.minX + 1
        $h = $cl.maxY - $cl.minY + 1
        if ($w -lt 8 -or $h -lt 8 -or $w -gt 64 -or $h -gt 64) { continue }
        if ([math]::Abs($w - $h) -gt 6) { continue }
        $midX = ($cl.minX + $cl.maxX) / 2.0
        $midY = ($cl.minY + $cl.maxY) / 2.0
        $layoutOk = $true
        $expect = @{
            tl = @{ x = 'lt'; y = 'lt' }
            tr = @{ x = 'gt'; y = 'lt' }
            bl = @{ x = 'lt'; y = 'gt' }
            br = @{ x = 'gt'; y = 'gt' }
        }
        foreach ($key in @('tl', 'tr', 'bl', 'br')) {
            $pts = $groups[$key]
            $sx = 0.0; $sy = 0.0
            foreach ($p in $pts) { $sx += $p.x; $sy += $p.y }
            $avgX = $sx / $pts.Count
            $avgY = $sy / $pts.Count
            if ($expect[$key].x -eq 'lt' -and -not ($avgX -lt $midX)) { $layoutOk = $false; break }
            if ($expect[$key].x -eq 'gt' -and -not ($avgX -gt $midX)) { $layoutOk = $false; break }
            if ($expect[$key].y -eq 'lt' -and -not ($avgY -lt $midY)) { $layoutOk = $false; break }
            if ($expect[$key].y -eq 'gt' -and -not ($avgY -gt $midY)) { $layoutOk = $false; break }
        }
        if ($layoutOk) {
            $valid += [pscustomobject]@{
                midX = $midX
                midY = $midY
                width = $w
                height = $h
            }
        }
    }
    if ($valid.Count -eq 0) {
        Write-Result @{
            ok = $false
            reason = 'marker_pattern_invalid'
            fixtureUnique = $true
            fixtureMinimized = $true
            markerFound = ($matchedPoints.Count -ge 4)
            markerQuadrantColors = ($clustersWithAllColors -ge 1)
            markerBoundsValid = $false
            markerLayoutValid = $false
        }
    }
    if ($valid.Count -gt 1) {
        Write-Result @{
            ok = $false
            reason = 'marker_ambiguous'
            fixtureUnique = $true
            fixtureMinimized = $true
            markerFound = $true
            markerQuadrantColors = $true
            markerBoundsValid = $true
            markerLayoutValid = false
        }
    }
    $marker = $valid[0]
    $centerX = $stripX + [int][math]::Round([double]$marker.midX)
    $centerY = $stripY + [int][math]::Round([double]$marker.midY)
    if ($centerX -lt 0 -or $centerY -lt 0 -or $centerX -ge $primaryWidth -or $centerY -ge $primaryHeight) {
        Write-Result @{ ok = $false; reason = 'marker_off_primary'; fixtureUnique = $true; fixtureMinimized = $true; markerFound = $true }
    }
    $hit = [SkydiveTaskbarButtonProbe]::HitTest($centerX, $centerY)
    $hitRootIsTaskbar = ([long]$hit.RootHwnd -eq $trayHwndValue -and $hit.RootClass -eq 'Shell_TrayWnd')
    if (-not $hitRootIsTaskbar) {
        Write-Result @{
            ok = $false
            reason = 'hit_test_failed'
            fixtureUnique = $true
            fixtureMinimized = $true
            markerFound = $true
            markerUnique = $true
            markerQuadrantColors = $true
            markerBoundsValid = $true
            markerLayoutValid = $true
            hitRootIsTaskbar = $false
        }
    }
    Write-Result @{
        ok = $true
        mode = 'button'
        fixtureUnique = $true
        fixtureMinimized = $true
        markerFound = $true
        markerUnique = $true
        markerQuadrantColors = $true
        markerBoundsValid = $true
        markerLayoutValid = $true
        hitRootIsTaskbar = $true
        x = $centerX
        y = $centerY
    }
} catch {
    Write-Result @{ ok = $false; reason = 'helper_error' }
}
