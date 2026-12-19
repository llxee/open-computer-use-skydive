param(
    [Parameter(Mandatory = $true)][string]$OutFile,
    [string]$Title = 'OCU Skydive Test Fixture',
    [string]$ClickedTitle = '',
    [string]$ButtonText = 'Verify Click',
    [int]$X = 200,
    [int]$Y = 200,
    [int]$Width = 420,
    [int]$Height = 220,
    [int]$ClickDelayMs = 0,
    [string]$StateFile = '',
    [string]$EditOutFile = '',
    [string]$EditAutomationId = 'editTarget',
    [string]$InitialText = '',
    [int]$EditDelayMs = 0
)

# WPF fixture: deterministic controls for realtime action tests.
# - verifyButton (existing): writes a timestamp line to OutFile and changes the
#   window title to ClickedTitle.
# - editTarget (TextBox): UIA Edit/ValuePattern target for set_value/type_text.
#   Optional -EditOutFile records the exact current text; optional -StateFile
#   records JSON state (title, editText, click counts, lastEvent).
# - recordEditButton: records the current edit text/state without changing the
#   window title.
# -ClickDelayMs / -EditDelayMs simulate slow UI-thread handlers (default 0
# keeps the existing fast behavior).
# Run with Windows PowerShell: powershell.exe -NoProfile -STA -File wpf-fixture.ps1 ...
# The process name observed by UIA is "powershell".

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName PresentationFramework
Add-Type -AssemblyName PresentationCore
Add-Type -AssemblyName WindowsBase
Add-Type -AssemblyName UIAutomationTypes

$outDir = Split-Path -Parent $OutFile
if ($outDir -and -not (Test-Path -LiteralPath $outDir)) {
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
}
if (-not [string]::IsNullOrEmpty($EditOutFile)) {
    $editDir = Split-Path -Parent $EditOutFile
    if ($editDir -and -not (Test-Path -LiteralPath $editDir)) {
        New-Item -ItemType Directory -Force -Path $editDir | Out-Null
    }
}
if (-not [string]::IsNullOrEmpty($StateFile)) {
    $stateDir = Split-Path -Parent $StateFile
    if ($stateDir -and -not (Test-Path -LiteralPath $stateDir)) {
        New-Item -ItemType Directory -Force -Path $stateDir | Out-Null
    }
}
if ([string]::IsNullOrEmpty($ClickedTitle)) {
    $ClickedTitle = "$Title Clicked"
}

$script:verifyClicks = 0
$script:recordClicks = 0
$script:lastEvent = 'init'
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)

$window = New-Object System.Windows.Window
$window.Title = $Title
$window.Width = $Width
$window.Height = $Height
$window.Left = $X
$window.Top = $Y
$window.WindowStartupLocation = 'Manual'

function Write-FixtureState {
    if ([string]::IsNullOrEmpty($StateFile)) { return }
    try {
        $text = [string]$edit.Text
        $state = [ordered]@{
            title = [string]$window.Title
            editAutomationId = $EditAutomationId
            editText = $text
            editLength = $text.Length
            verifyClicks = $script:verifyClicks
            recordClicks = $script:recordClicks
            lastEvent = $script:lastEvent
            updatedAt = (Get-Date -Format o)
        }
        [IO.File]::WriteAllText($StateFile, ($state | ConvertTo-Json -Depth 4 -Compress), $utf8NoBom)
    } catch {
        try { [IO.File]::WriteAllText($StateFile + '.error.txt', [string]$_) } catch { }
    }
}

function Write-EditOutput {
    try {
        if ([string]::IsNullOrEmpty($EditOutFile)) { return }
        [IO.File]::WriteAllText($EditOutFile, [string]$edit.Text, $utf8NoBom)
    } catch {
        try { [IO.File]::WriteAllText($EditOutFile + '.error.txt', [string]$_) } catch { }
    }
}

$panel = New-Object System.Windows.Controls.StackPanel
$panel.Orientation = 'Vertical'
$panel.HorizontalAlignment = 'Center'
$panel.VerticalAlignment = 'Center'

$edit = New-Object System.Windows.Controls.TextBox
$edit.Name = 'editTarget'
[System.Windows.Automation.AutomationProperties]::SetAutomationId($edit, $EditAutomationId)
[System.Windows.Automation.AutomationProperties]::SetName($edit, 'OCU edit target')
$edit.Width = 280
$edit.Height = 30
$edit.Margin = New-Object System.Windows.Thickness(0, 0, 0, 10)
$edit.Text = $InitialText
$edit.Add_TextChanged({
    try {
        if ($EditDelayMs -gt 0) {
            Start-Sleep -Milliseconds $EditDelayMs
        }
        $script:lastEvent = 'text_changed'
        Write-EditOutput
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$button = New-Object System.Windows.Controls.Button
$button.Content = $ButtonText
$button.Name = 'verifyButton'
$button.Width = 180
$button.Height = 40
$button.HorizontalAlignment = 'Center'
$button.Margin = New-Object System.Windows.Thickness(0, 0, 0, 8)
$button.Add_Click({
    try {
        if ($ClickDelayMs -gt 0) {
            Start-Sleep -Milliseconds $ClickDelayMs
        }
        $script:verifyClicks += 1
        $script:lastEvent = 'verify_click'
        $line = "clicked " + (Get-Date -Format o)
        [IO.File]::WriteAllText($OutFile, $line)
        $window.Title = $ClickedTitle
        Write-FixtureState
    } catch {
        [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_)
    }
})

$recordButton = New-Object System.Windows.Controls.Button
$recordButton.Content = 'Record Edit'
$recordButton.Name = 'recordEditButton'
[System.Windows.Automation.AutomationProperties]::SetAutomationId($recordButton, 'recordEditButton')
$recordButton.Width = 180
$recordButton.Height = 32
$recordButton.HorizontalAlignment = 'Center'
$recordButton.Add_Click({
    try {
        $script:recordClicks += 1
        $script:lastEvent = 'record_click'
        Write-EditOutput
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$window.Add_Loaded({
    $script:lastEvent = 'loaded'
    Write-EditOutput
    Write-FixtureState
})

[void]$panel.Children.Add($edit)
[void]$panel.Children.Add($button)
[void]$panel.Children.Add($recordButton)
$window.Content = $panel
[void]$window.ShowDialog()
