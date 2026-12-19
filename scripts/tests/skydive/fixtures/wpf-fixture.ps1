param(
    [Parameter(Mandatory = $true)][string]$OutFile,
    [string]$Title = 'OCU Skydive Test Fixture',
    [string]$ClickedTitle = '',
    [string]$ButtonText = 'Verify Click',
    [int]$X = 200,
    [int]$Y = 200,
    [int]$Width = 420,
    [int]$Height = 220,
    [int]$ClickDelayMs = 0
)

# WPF fixture: a single button with automationId "verifyButton".
# Clicking writes a timestamp line to OutFile and changes the window title.
# -ClickDelayMs simulates a slow/blocked UIA target: the click handler sleeps on
# the UI thread before writing the file/title (default 0 keeps fast behavior).
# Run with Windows PowerShell: powershell.exe -NoProfile -STA -File wpf-fixture.ps1 ...
# The process name observed by UIA is "powershell".

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName PresentationFramework
Add-Type -AssemblyName PresentationCore
Add-Type -AssemblyName WindowsBase

$outDir = Split-Path -Parent $OutFile
if ($outDir -and -not (Test-Path -LiteralPath $outDir)) {
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
}
if ([string]::IsNullOrEmpty($ClickedTitle)) {
    $ClickedTitle = "$Title Clicked"
}

$window = New-Object System.Windows.Window
$window.Title = $Title
$window.Width = $Width
$window.Height = $Height
$window.Left = $X
$window.Top = $Y
$window.WindowStartupLocation = 'Manual'

$button = New-Object System.Windows.Controls.Button
$button.Content = $ButtonText
$button.Name = 'verifyButton'
$button.Width = 180
$button.Height = 40
$button.HorizontalAlignment = 'Center'
$button.VerticalAlignment = 'Center'
$button.Add_Click({
    try {
        if ($ClickDelayMs -gt 0) {
            Start-Sleep -Milliseconds $ClickDelayMs
        }
        $line = "clicked " + (Get-Date -Format o)
        [IO.File]::WriteAllText($OutFile, $line)
        $window.Title = $ClickedTitle
    } catch {
        [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_)
    }
})

$window.Content = $button
[void]$window.ShowDialog()
