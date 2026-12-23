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
    [int]$EditDelayMs = 0,
    [string]$ChordOutFile = '',
    [string]$ChordSpec = 'ctrl+alt+e',
    [string]$ChildTitle = 'OCU Fixture Child Window',
    [switch]$HoldForeground,
    [switch]$EnterProbe,
    [switch]$ChurnIndexAfterEdit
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
# keeps the existing fast behavior). With -ClickDelayMs > 0 the click handler
# records lastEvent=click_started in -StateFile before sleeping (cancel tests).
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

if (-not [string]::IsNullOrEmpty($ChordOutFile)) {
    $chordDir = Split-Path -Parent $ChordOutFile
    if ($chordDir -and -not (Test-Path -LiteralPath $chordDir)) {
        New-Item -ItemType Directory -Force -Path $chordDir | Out-Null
    }
}
$script:verifyClicks = 0
$script:recordClicks = 0
$script:openClicks = 0
$script:doubleClicks = 0
$script:lastEvent = 'init'
$script:lastChord = ''
$script:chordCount = 0
$script:hoverEnters = 0
$script:hoverLeaves = 0
$script:dragStarts = 0
$script:dragMoves = 0
$script:dragCompletes = 0
$script:dragArmed = $false
$script:lastMouseX = -1
$script:lastMouseY = -1
$script:lastDragStart = $null
$script:lastDragEnd = $null
$script:editFocusGained = 0
$script:enterKeyDowns = 0
$script:enterOnEdit = 0
$script:enterWhileFocused = 0
$script:indexChurnInserts = 0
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
            openClicks = $script:openClicks
            doubleClicks = $script:doubleClicks
            lastChord = $script:lastChord
            chordCount = $script:chordCount
            hoverEnters = $script:hoverEnters
            hoverLeaves = $script:hoverLeaves
            dragStarts = $script:dragStarts
            dragMoves = $script:dragMoves
            dragCompletes = $script:dragCompletes
            lastMouseX = $script:lastMouseX
            lastMouseY = $script:lastMouseY
            lastDragStart = $script:lastDragStart
            lastDragEnd = $script:lastDragEnd
            lastEvent = $script:lastEvent
            updatedAt = (Get-Date -Format o)
        }
        if ($EnterProbe) {
            $state.editFocused = [bool]$edit.IsKeyboardFocused
            $state.windowActive = [bool]$window.IsActive
            $state.editFocusGained = $script:editFocusGained
            $state.enterKeyDowns = $script:enterKeyDowns
            $state.enterOnEdit = $script:enterOnEdit
            $state.enterWhileFocused = $script:enterWhileFocused
        }
        if ($ChurnIndexAfterEdit) {
            $state.indexChurnInserts = $script:indexChurnInserts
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
        if ($ChurnIndexAfterEdit -and $script:indexChurnInserts -eq 0) {
            $churnControl = New-Object System.Windows.Controls.Button
            $churnControl.Content = 'Churn'
            $churnControl.Name = 'indexChurnInsert'
            [System.Windows.Automation.AutomationProperties]::SetAutomationId($churnControl, 'indexChurnInsert')
            $churnControl.Width = 80
            $churnControl.Height = 8
            # Reorder UIA children without moving the edit's screen rectangle.
            $churnControl.Margin = New-Object System.Windows.Thickness(0,0,0,-8)
            $churnControl.Focusable = $false
            [void]$panel.Children.Insert(0, $churnControl)
            $script:indexChurnInserts += 1
            Write-FixtureState
        }
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

if ($EnterProbe) {
    $edit.Add_GotKeyboardFocus({
        try {
            $script:editFocusGained += 1
            Write-FixtureState
        } catch { }
    })
    $edit.Add_LostKeyboardFocus({
        try { Write-FixtureState } catch { }
    })
    $window.Add_Activated({
        try { Write-FixtureState } catch { }
    })
    $window.Add_Deactivated({
        try { Write-FixtureState } catch { }
    })
    $edit.Add_PreviewKeyDown({
        param($sender, $e)
        try {
            if ($e.Key -eq [System.Windows.Input.Key]::Return) {
                $script:enterKeyDowns += 1
                $script:enterOnEdit += 1
                if ($edit.IsKeyboardFocused) { $script:enterWhileFocused += 1 }
                $script:lastEvent = 'edit_enter'
                Write-FixtureState
            }
        } catch {
            try { [IO.File]::WriteAllText($OutFile + '.enter-error.txt', [string]$_) } catch { }
        }
    })
}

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
            # Marker is written BEFORE the slow handler sleeps so a cancel test
            # knows the click was dispatched (the UIA invoke reached the button).
            # Guarded by ClickDelayMs > 0 so default (fast) behavior is unchanged.
            $script:lastEvent = 'click_started'
            Write-FixtureState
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

$openButton = New-Object System.Windows.Controls.Button
$openButton.Content = 'Open Child Window'
$openButton.Name = 'openWindowButton'
[System.Windows.Automation.AutomationProperties]::SetAutomationId($openButton, 'openWindowButton')
$openButton.Width = 180
$openButton.Height = 32
$openButton.HorizontalAlignment = 'Center'
$openButton.Margin = New-Object System.Windows.Thickness(0, 8, 0, 0)
$script:childWindow = $null
$openButton.Add_Click({
    try {
        $script:openClicks += 1
        $script:lastEvent = 'open_window_click'
        if ($null -eq $script:childWindow -or -not $script:childWindow.IsLoaded) {
            $child = New-Object System.Windows.Window
            $child.Title = $ChildTitle
            $child.Width = 360
            $child.Height = 180
            $child.Owner = $window
            $child.WindowStartupLocation = 'CenterOwner'
            $label = New-Object System.Windows.Controls.TextBlock
            $label.Text = 'Child window opened by fixture button'
            $label.HorizontalAlignment = 'Center'
            $label.VerticalAlignment = 'Center'
            $child.Content = $label
            $script:childWindow = $child
            $child.Show()
        } else {
            $script:childWindow.Activate()
        }
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$hoverTarget = New-Object System.Windows.Controls.Button
$hoverTarget.Content = 'Hover Target'
$hoverTarget.Name = 'hoverTarget'
[System.Windows.Automation.AutomationProperties]::SetAutomationId($hoverTarget, 'hoverTarget')
[System.Windows.Automation.AutomationProperties]::SetName($hoverTarget, 'OCU hover target')
$hoverTarget.Width = 180
$hoverTarget.Height = 32
$hoverTarget.HorizontalAlignment = 'Center'
$hoverTarget.Margin = New-Object System.Windows.Thickness(0, 8, 0, 0)
$hoverTarget.Add_MouseEnter({
    try {
        $script:hoverEnters += 1
        $script:lastEvent = 'hover_enter'
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})
$hoverTarget.Add_MouseLeave({
    try {
        $script:hoverLeaves += 1
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$dragTarget = New-Object System.Windows.Controls.Button
$dragTarget.Content = 'Drag Target'
$dragTarget.Name = 'dragTarget'
[System.Windows.Automation.AutomationProperties]::SetAutomationId($dragTarget, 'dragTarget')
[System.Windows.Automation.AutomationProperties]::SetName($dragTarget, 'OCU drag target')
$dragTarget.Width = 180
$dragTarget.Height = 32
$dragTarget.HorizontalAlignment = 'Center'
$dragTarget.Margin = New-Object System.Windows.Thickness(0, 8, 0, 0)
$dragTarget.Add_PreviewMouseLeftButtonDown({
    param($sender, $e)
    try {
        $point = $e.GetPosition($window)
        $script:dragArmed = $true
        $script:dragStarts += 1
        $script:dragMoves = 0
        $script:lastDragStart = [ordered]@{ x = [int][math]::Round($point.X); y = [int][math]::Round($point.Y) }
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$window.Add_PreviewMouseMove({
    param($sender, $e)
    try {
        $point = $e.GetPosition($window)
        $script:lastMouseX = [int][math]::Round($point.X)
        $script:lastMouseY = [int][math]::Round($point.Y)
        if ($script:dragArmed) { $script:dragMoves += 1 }
    } catch { }
})

$window.Add_PreviewMouseLeftButtonUp({
    param($sender, $e)
    try {
        if (-not $script:dragArmed) { return }
        $point = $e.GetPosition($window)
        $script:dragArmed = $false
        $script:dragCompletes += 1
        $script:lastDragEnd = [ordered]@{ x = [int][math]::Round($point.X); y = [int][math]::Round($point.Y) }
        $script:lastEvent = 'drag_completed'
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$window.Add_PreviewMouseDoubleClick({
    try {
        $script:doubleClicks += 1
        $script:lastEvent = 'window_double_click'
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_) } catch { }
    }
})

$window.Add_Loaded({
    $script:lastEvent = 'loaded'
    Write-EditOutput
    Write-FixtureState
    try {
        $window.Topmost = $true
        $window.Topmost = $false
        $window.Activate()
        [void]$edit.Focus()
        if ($HoldForeground) {
            $script:foregroundTimer = New-Object System.Windows.Threading.DispatcherTimer
            $script:foregroundTimer.Interval = [TimeSpan]::FromMilliseconds(150)
            $script:foregroundTimer.Add_Tick({
                try {
                    # Do not compete with the native capture consent dialog.
                    # The local stub signals only once the first request arrives.
                    if ($EnterProbe -and -not (Test-Path -LiteralPath "$StateFile.focus")) { return }
                    $window.Activate()
                    [void]$edit.Focus()
                    if ($EnterProbe -and $edit.IsKeyboardFocused) {
                        Write-FixtureState
                        $script:foregroundTimer.Stop()
                    }
                } catch { }
            })
            $script:foregroundTimer.Start()
        }
    } catch { }
})

$window.Add_PreviewKeyDown({
    param($sender, $e)
    try {
        $mods = [System.Windows.Input.Keyboard]::Modifiers
        $parts = @()
        if (($mods -band [System.Windows.Input.ModifierKeys]::Control) -ne 0) { $parts += 'ctrl' }
        if (($mods -band [System.Windows.Input.ModifierKeys]::Alt) -ne 0) { $parts += 'alt' }
        if (($mods -band [System.Windows.Input.ModifierKeys]::Shift) -ne 0) { $parts += 'shift' }
        if (($mods -band [System.Windows.Input.ModifierKeys]::Windows) -ne 0) { $parts += 'win' }
        $keyValue = if ($e.Key -eq [System.Windows.Input.Key]::System) { $e.SystemKey } else { $e.Key }
        $keyName = ([string]$keyValue).ToLowerInvariant()
        if ($keyName -match '^(left|right)?(ctrl|control|alt|shift|win|lwin|rwin)$') { return }
        if ($keyName -eq 'return') { $keyName = 'enter' }
        elseif ($keyName -eq 'escape') { $keyName = 'escape' }
        elseif ($keyName -eq 'delete') { $keyName = 'delete' }
        elseif ($keyName -eq 'back') { $keyName = 'backspace' }
        elseif ($keyName -eq 'next') { $keyName = 'pagedown' }
        elseif ($keyName -eq 'prior') { $keyName = 'pageup' }
        $parts += $keyName
        $chord = $parts -join '+'
        $script:lastChord = $chord
        if ($chord -ceq $ChordSpec.ToLowerInvariant()) {
            $script:chordCount += 1
            $script:lastEvent = 'chord_match'
            if (-not [string]::IsNullOrEmpty($ChordOutFile)) {
                [IO.File]::WriteAllText($ChordOutFile, $chord, $utf8NoBom)
            }
        }
        Write-FixtureState
    } catch {
        try { [IO.File]::WriteAllText($OutFile + '.chord-error.txt', [string]$_) } catch { }
    }
})

[void]$panel.Children.Add($edit)
[void]$panel.Children.Add($button)
[void]$panel.Children.Add($recordButton)
[void]$panel.Children.Add($openButton)
[void]$panel.Children.Add($hoverTarget)
[void]$panel.Children.Add($dragTarget)
$window.Content = $panel
[void]$window.ShowDialog()
