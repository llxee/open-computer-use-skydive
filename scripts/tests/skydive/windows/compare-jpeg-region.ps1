param(
    [Parameter(Mandatory = $true)][string]$Before,
    [Parameter(Mandatory = $true)][string]$During,
    [Parameter(Mandatory = $true)][int]$X0,
    [Parameter(Mandatory = $true)][int]$Y0,
    [Parameter(Mandatory = $true)][int]$X1,
    [Parameter(Mandatory = $true)][int]$Y1
)

# Compares the same rectangular region of two JPEG frames and prints compact
# JSON stats. Used by overlay-exclusion.mjs to prove that own overlay pixels
# did not enter helper WGC image tap frames.
Add-Type -AssemblyName System.Drawing
$b1 = New-Object System.Drawing.Bitmap($Before)
$b2 = New-Object System.Drawing.Bitmap($During)
try {
    $w = [Math]::Min($b1.Width, $b2.Width)
    $h = [Math]::Min($b1.Height, $b2.Height)
    if ($X0 -lt 0) { $X0 = 0 }
    if ($Y0 -lt 0) { $Y0 = 0 }
    if ($X1 -gt $w) { $X1 = $w }
    if ($Y1 -gt $h) { $Y1 = $h }
    $sum1 = 0.0
    $sum2 = 0.0
    $sumDiff = 0.0
    $maxDiff = 0
    $changed = 0
    $n = 0
    $dark2 = 0
    for ($y = $Y0; $y -lt $Y1; $y++) {
        for ($x = $X0; $x -lt $X1; $x++) {
            $p1 = $b1.GetPixel($x, $y)
            $p2 = $b2.GetPixel($x, $y)
            $l1 = 0.299 * $p1.R + 0.587 * $p1.G + 0.114 * $p1.B
            $l2 = 0.299 * $p2.R + 0.587 * $p2.G + 0.114 * $p2.B
            $d = [Math]::Abs($p1.R - $p2.R) + [Math]::Abs($p1.G - $p2.G) + [Math]::Abs($p1.B - $p2.B)
            $sum1 += $l1
            $sum2 += $l2
            $sumDiff += $d
            if ($d -gt $maxDiff) { $maxDiff = $d }
            if ($d -gt 24) { $changed++ }
            if ($l2 -lt 128) { $dark2++ }
            $n++
        }
    }
    [pscustomobject]@{
        width = $w
        height = $h
        region = @($X0, $Y0, $X1, $Y1)
        pixels = $n
        avgLumaBefore = [Math]::Round($sum1 / [Math]::Max(1, $n), 2)
        avgLumaDuring = [Math]::Round($sum2 / [Math]::Max(1, $n), 2)
        avgChannelDiff = [Math]::Round($sumDiff / [Math]::Max(1, $n * 3), 3)
        maxChannelDiff = $maxDiff
        changedPct = [Math]::Round(100.0 * $changed / [Math]::Max(1, $n), 3)
        darkPctDuring = [Math]::Round(100.0 * $dark2 / [Math]::Max(1, $n), 3)
    } | ConvertTo-Json -Compress
} finally {
    $b1.Dispose()
    $b2.Dispose()
}
