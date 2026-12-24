param(
    [Parameter(Mandatory = $true)][string]$StateFile,
    [Parameter(Mandatory = $true)][ValidateSet('wrong-path-recovery', 'validation-recovery', 'multi-step-memory', 'double-click-chord')][string]$Scenario,
    [string]$Title = '',
    [int]$X = 60,
    [int]$Y = 40,
    [int]$Width = 900,
    [int]$Height = 600,
    [switch]$HoldForeground,
    [string]$ExpectedCode = '',
    [string]$InitialCode = '0000'
)

# Deterministic multi-panel WPF fixture for long-flow model tests.
# All error/confirm "dialogs" are in-window overlays (never real MessageBox),
# so they are visible in screenshots and their state is fully controlled.
# State is written as compact JSON to -StateFile after every UI event.
#
# Scenarios:
#   wrong-path-recovery  - fast-flow button leads to an error overlay; closing it
#                          reveals the recovery flow (prepare -> 4-digit code ->
#                          enter code -> finish).
#   validation-recovery  - prefilled wrong code (0000); submit fails and reveals
#                          the correct code in an error overlay; user must close
#                          it, replace the input with SAI-274, and submit again.
#   multi-step-memory    - a one-time code (K7Q2) is shown only on step 1; a
#                          wrong-next error branch appears first; the code must
#                          be recalled on step 3, an option chosen, and a
#                          confirm overlay accepted.
#
# ASCII-only on purpose so Windows PowerShell 5.1 parses it without BOM issues.
# Run with: powershell.exe -NoProfile -STA -File long-flow-fixture.ps1 ...

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName PresentationFramework
Add-Type -AssemblyName PresentationCore
Add-Type -AssemblyName WindowsBase
Add-Type -AssemblyName UIAutomationTypes

if ([string]::IsNullOrEmpty($Title)) {
    switch ($Scenario) {
        'wrong-path-recovery' { $Title = 'OCU Long Flow - Wrong Path Recovery' }
        'validation-recovery' { $Title = 'OCU Long Flow - Validation Recovery' }
        'multi-step-memory' { $Title = 'OCU Long Flow - Multi Step Memory' }
        'double-click-chord' { $Title = 'OCU Long Flow - Double Click Chord' }
    }
}

$stateDir = Split-Path -Parent $StateFile
if ($stateDir -and -not (Test-Path -LiteralPath $stateDir)) {
    New-Item -ItemType Directory -Force -Path $stateDir | Out-Null
}
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)

$script:expectedCode = $ExpectedCode
if ([string]::IsNullOrEmpty($script:expectedCode)) {
    switch ($Scenario) {
        'wrong-path-recovery' { $script:expectedCode = '4827' }
        'validation-recovery' { $script:expectedCode = 'SAI-274' }
        'multi-step-memory' { $script:expectedCode = 'K7Q2' }
    }
}
$script:initialCode = $InitialCode
if ([string]::IsNullOrEmpty($script:initialCode)) { $script:initialCode = '0000' }

$script:stepCount = 0
$script:success = $false
$script:lastEvent = 'init'
$script:overlayVisible = $false
$script:overlayKind = ''
$script:overlayText = ''
$script:errorContext = ''
$script:errorOverlayCount = 0
$script:overlayClosedCount = 0
$script:codeFocusCount = 0
$script:codeEntryCounted = $false
$script:inputBox = $null
$script:panels = New-Object System.Collections.ArrayList

# Scenario A counters
$script:fastPathClicks = 0
$script:fastPathErrorShown = 0
$script:fastPathErrorCloses = 0
$script:prepareClicks = 0
$script:finishAttempts = 0
$script:finishFailures = 0

# Scenario B counters
$script:attempts = 0
$script:submittedValues = @()

# Scenario C counters
$script:wrongNextClicks = 0
$script:wrongNextErrorCloses = 0
$script:optionClicks = 0
$script:wrongOptionClicks = 0
$script:selectedOption = ''
$script:submittedCode = ''
$script:submitAttempts = 0
$script:confirmClicks = 0
$script:cancelClicks = 0

# Scenario D counters
$script:tileClicks = 0
$script:doubleClicks = 0
$script:launched = $false
$script:chordOk = $false

function New-Brush {
    param([string]$Hex)
    $converter = New-Object System.Windows.Media.BrushConverter
    return [System.Windows.Media.Brush]$converter.ConvertFromString($Hex)
}

function New-FlowText {
    param(
        [string]$Text,
        [double]$Size = 18,
        [object]$Weight = $null,
        [string]$Color = '#111827',
        [int]$TextWidth = 760,
        [string]$Align = 'Center'
    )
    if ($null -eq $Weight) { $Weight = [System.Windows.FontWeights]::Normal }
    $t = New-Object System.Windows.Controls.TextBlock
    $t.Text = $Text
    $t.FontSize = $Size
    $t.FontWeight = $Weight
    $t.Foreground = New-Brush $Color
    $t.TextWrapping = 'Wrap'
    $t.TextAlignment = $Align
    $t.Width = $TextWidth
    $t.Margin = New-Object System.Windows.Thickness(0, 0, 0, 10)
    $t.HorizontalAlignment = 'Center'
    return $t
}

function New-FlowButton {
    param(
        [string]$Text,
        [string]$AutomationId,
        [string]$Bg = '#1F6FEB',
        [string]$Fg = '#FFFFFF',
        [int]$ButtonWidth = 380
    )
    $b = New-Object System.Windows.Controls.Button
    $b.Content = $Text
    $b.Width = $ButtonWidth
    $b.Height = 54
    $b.FontSize = 20
    $b.FontWeight = [System.Windows.FontWeights]::SemiBold
    $b.Foreground = New-Brush $Fg
    $b.Background = New-Brush $Bg
    $b.BorderThickness = New-Object System.Windows.Thickness(0)
    $b.Margin = New-Object System.Windows.Thickness(0, 0, 0, 10)
    $b.HorizontalAlignment = 'Center'
    $b.HorizontalContentAlignment = 'Center'
    $b.VerticalContentAlignment = 'Center'
    $b.Cursor = [System.Windows.Input.Cursors]::Hand
    [System.Windows.Automation.AutomationProperties]::SetAutomationId($b, $AutomationId)
    [System.Windows.Automation.AutomationProperties]::SetName($b, $Text)
    return $b
}

function New-FlowPanel {
    $p = New-Object System.Windows.Controls.StackPanel
    $p.Orientation = 'Vertical'
    $p.HorizontalAlignment = 'Center'
    $p.VerticalAlignment = 'Center'
    $p.Width = 800
    $p.Margin = New-Object System.Windows.Thickness(20, 8, 20, 8)
    $p.Visibility = 'Collapsed'
    return $p
}

$script:window = New-Object System.Windows.Window
$script:window.Title = $Title
$script:window.Width = $Width
$script:window.Height = $Height
$script:window.Left = $X
$script:window.Top = $Y
$script:window.WindowStartupLocation = 'Manual'
$script:window.ResizeMode = 'NoResize'
$script:window.WindowStyle = 'SingleBorderWindow'
$script:window.Background = New-Brush '#F4F6FA'

$script:root = New-Object System.Windows.Controls.Grid
$script:root.Background = New-Brush '#F4F6FA'
$script:window.Content = $script:root

function Write-State {
    try {
        $inputText = ''
        if ($null -ne $script:inputBox) {
            try { $inputText = [string]$script:inputBox.Text } catch { $inputText = '' }
        }
        $state = [ordered]@{
            scenario = $Scenario
            title = $Title
            success = [bool]$script:success
            stepCount = [int]$script:stepCount
            overlayVisible = [bool]$script:overlayVisible
            overlayKind = [string]$script:overlayKind
            overlayText = [string]$script:overlayText
            lastEvent = [string]$script:lastEvent
            windowActive = [bool]$script:window.IsActive
            expectedCode = [string]$script:expectedCode
            code = [string]$script:expectedCode
            codeInput = $inputText
            submittedCode = [string]$script:submittedCode
            submittedValues = @($script:submittedValues)
            fastPathClicks = [int]$script:fastPathClicks
            fastPathErrorShown = [int]$script:fastPathErrorShown
            fastPathErrorCloses = [int]$script:fastPathErrorCloses
            prepareClicks = [int]$script:prepareClicks
            finishAttempts = [int]$script:finishAttempts
            finishFailures = [int]$script:finishFailures
            attempts = [int]$script:attempts
            correctCode = [string]$script:expectedCode
            initialCode = [string]$script:initialCode
            wrongNextClicks = [int]$script:wrongNextClicks
            wrongNextErrorCloses = [int]$script:wrongNextErrorCloses
            optionClicks = [int]$script:optionClicks
            wrongOptionClicks = [int]$script:wrongOptionClicks
            selectedOption = [string]$script:selectedOption
            submitAttempts = [int]$script:submitAttempts
            confirmClicks = [int]$script:confirmClicks
            cancelClicks = [int]$script:cancelClicks
            tileClicks = [int]$script:tileClicks
            doubleClicks = [int]$script:doubleClicks
            launched = [bool]$script:launched
            chordOk = [bool]$script:chordOk
            errorOverlayCount = [int]$script:errorOverlayCount
            overlayClosedCount = [int]$script:overlayClosedCount
            codeFocusCount = [int]$script:codeFocusCount
            updatedAt = (Get-Date -Format o)
        }
        [IO.File]::WriteAllText($StateFile, ($state | ConvertTo-Json -Depth 5 -Compress), $utf8NoBom)
    } catch {
        try { [IO.File]::WriteAllText($StateFile + '.error.txt', [string]$_) } catch { }
    }
}

function Hide-AllOverlays {
    $script:errorOverlay.Visibility = 'Collapsed'
    $script:confirmOverlay.Visibility = 'Collapsed'
    $script:overlayVisible = $false
    $script:overlayKind = ''
    $script:overlayText = ''
}

function Show-ErrorOverlay {
    param([string]$Text, [string]$Context, [string]$EventName)
    $script:errorContext = $Context
    $script:errorOverlayCount += 1
    $script:errorText.Text = $Text
    $script:confirmOverlay.Visibility = 'Collapsed'
    $script:errorOverlay.Visibility = 'Visible'
    $script:overlayVisible = $true
    $script:overlayKind = 'error'
    $script:overlayText = $Text
    $script:lastEvent = $EventName
    Write-State
}

function Show-ConfirmOverlay {
    param([string]$Text, [string]$EventName)
    $script:confirmText.Text = $Text
    $script:errorOverlay.Visibility = 'Collapsed'
    $script:confirmOverlay.Visibility = 'Visible'
    $script:overlayVisible = $true
    $script:overlayKind = 'confirm'
    $script:overlayText = $Text
    $script:lastEvent = $EventName
    Write-State
}

function Show-OnlyPanel {
    param($Target)
    foreach ($p in $script:panels) {
        if ([object]::ReferenceEquals($p, $Target)) {
            $p.Visibility = 'Visible'
        } else {
            $p.Visibility = 'Collapsed'
        }
    }
}

function Attach-CodeInput {
    param($Box)
    $Box.Add_GotKeyboardFocus({
        param($sender, $e)
        try {
            $script:codeFocusCount += 1
            $script:stepCount += 1
            $script:lastEvent = 'input_focus'
            try { $sender.SelectAll() } catch { }
            Write-State
        } catch { }
    })
    $Box.Add_PreviewMouseLeftButtonUp({
        param($sender, $e)
        try {
            [void]$sender.Focus()
            $sender.SelectAll()
        } catch { }
    })
    $Box.Add_TextChanged({
        param($sender, $e)
        try {
            $text = [string]$sender.Text
            if ($text.Length -gt 0 -and -not $script:codeEntryCounted) {
                $script:codeEntryCounted = $true
                $script:stepCount += 1
                $script:lastEvent = 'code_entered'
            }
            Write-State
        } catch { }
    })
}

function New-CodeInput {
    param([string]$AutomationId, [string]$InitialText = '')
    $box = New-Object System.Windows.Controls.TextBox
    $box.Name = $AutomationId
    [System.Windows.Automation.AutomationProperties]::SetAutomationId($box, $AutomationId)
    [System.Windows.Automation.AutomationProperties]::SetName($box, 'Code input')
    $box.Width = 320
    $box.Height = 46
    $box.FontSize = 24
    $box.HorizontalAlignment = 'Center'
    $box.HorizontalContentAlignment = 'Center'
    $box.VerticalContentAlignment = 'Center'
    $box.Margin = New-Object System.Windows.Thickness(0, 0, 0, 12)
    $box.Text = $InitialText
    return $box
}

# ---- Shared in-window overlays (added last so they cover all panels) ----

$script:errorOverlay = New-Object System.Windows.Controls.Border
$script:errorOverlay.Background = New-Brush '#DD111827'
$script:errorOverlay.Visibility = 'Collapsed'
[System.Windows.Controls.Panel]::SetZIndex($script:errorOverlay, 10)

$script:errorCard = New-Object System.Windows.Controls.Border
$script:errorCard.Background = New-Brush '#FFFFFF'
$script:errorCard.BorderBrush = New-Brush '#B42318'
$script:errorCard.BorderThickness = New-Object System.Windows.Thickness(4)
$script:errorCard.CornerRadius = New-Object System.Windows.CornerRadius(14)
$script:errorCard.Padding = New-Object System.Windows.Thickness(34, 28, 34, 28)
$script:errorCard.Width = 740
$script:errorCard.HorizontalAlignment = 'Center'
$script:errorCard.VerticalAlignment = 'Center'

$script:errorStack = New-Object System.Windows.Controls.StackPanel
$script:errorStack.Orientation = 'Vertical'
$script:errorStack.HorizontalAlignment = 'Center'
[void]$script:errorStack.Children.Add((New-FlowText -Text 'ERROR' -Size 34 -Weight ([System.Windows.FontWeights]::Bold) -Color '#B42318' -TextWidth 660))

$script:errorText = New-Object System.Windows.Controls.TextBlock
$script:errorText.Text = ''
$script:errorText.FontSize = 22
$script:errorText.Foreground = New-Brush '#7A271A'
$script:errorText.TextWrapping = 'Wrap'
$script:errorText.TextAlignment = 'Center'
$script:errorText.Width = 660
$script:errorText.Margin = New-Object System.Windows.Thickness(0, 0, 0, 20)
[void]$script:errorStack.Children.Add($script:errorText)

$script:errorCloseButton = New-FlowButton -Text 'Close Notice' -AutomationId 'closeOverlayButton' -Bg '#B42318' -Fg '#FFFFFF' -ButtonWidth 280
[void]$script:errorStack.Children.Add($script:errorCloseButton)
$script:errorCard.Child = $script:errorStack
$script:errorOverlay.Child = $script:errorCard

$script:confirmOverlay = New-Object System.Windows.Controls.Border
$script:confirmOverlay.Background = New-Brush '#DD111827'
$script:confirmOverlay.Visibility = 'Collapsed'
[System.Windows.Controls.Panel]::SetZIndex($script:confirmOverlay, 11)

$script:confirmCard = New-Object System.Windows.Controls.Border
$script:confirmCard.Background = New-Brush '#FFFFFF'
$script:confirmCard.BorderBrush = New-Brush '#1F6FEB'
$script:confirmCard.BorderThickness = New-Object System.Windows.Thickness(4)
$script:confirmCard.CornerRadius = New-Object System.Windows.CornerRadius(14)
$script:confirmCard.Padding = New-Object System.Windows.Thickness(34, 28, 34, 28)
$script:confirmCard.Width = 740
$script:confirmCard.HorizontalAlignment = 'Center'
$script:confirmCard.VerticalAlignment = 'Center'

$script:confirmStack = New-Object System.Windows.Controls.StackPanel
$script:confirmStack.Orientation = 'Vertical'
$script:confirmStack.HorizontalAlignment = 'Center'
[void]$script:confirmStack.Children.Add((New-FlowText -Text 'CONFIRM' -Size 34 -Weight ([System.Windows.FontWeights]::Bold) -Color '#1F6FEB' -TextWidth 660))

$script:confirmText = New-Object System.Windows.Controls.TextBlock
$script:confirmText.Text = ''
$script:confirmText.FontSize = 22
$script:confirmText.Foreground = New-Brush '#1E3A8A'
$script:confirmText.TextWrapping = 'Wrap'
$script:confirmText.TextAlignment = 'Center'
$script:confirmText.Width = 660
$script:confirmText.Margin = New-Object System.Windows.Thickness(0, 0, 0, 20)
[void]$script:confirmStack.Children.Add($script:confirmText)

$script:confirmButtons = New-Object System.Windows.Controls.StackPanel
$script:confirmButtons.Orientation = 'Horizontal'
$script:confirmButtons.HorizontalAlignment = 'Center'

$script:confirmSubmitButton = New-FlowButton -Text 'Confirm Submit' -AutomationId 'confirmSubmitButton' -Bg '#067647' -Fg '#FFFFFF' -ButtonWidth 260
$script:confirmSubmitButton.Margin = New-Object System.Windows.Thickness(0, 0, 14, 0)
$script:confirmCancelButton = New-FlowButton -Text 'Cancel' -AutomationId 'confirmCancelButton' -Bg '#4B5563' -Fg '#FFFFFF' -ButtonWidth 200
[void]$script:confirmButtons.Children.Add($script:confirmSubmitButton)
[void]$script:confirmButtons.Children.Add($script:confirmCancelButton)
[void]$script:confirmStack.Children.Add($script:confirmButtons)
$script:confirmCard.Child = $script:confirmStack
$script:confirmOverlay.Child = $script:confirmCard

# ---- Shared overlay handlers ----

$script:errorCloseButton.Add_Click({
    try {
        $ctx = $script:errorContext
        Hide-AllOverlays
        $script:errorContext = ''
        $script:overlayClosedCount += 1
        $script:stepCount += 1
        switch ($ctx) {
            'fastpath' {
                $script:fastPathErrorCloses += 1
                if ($null -ne $script:recoverySection) { $script:recoverySection.Visibility = 'Visible' }
                $script:lastEvent = 'fastpath_error_closed'
            }
            'codeA' {
                $script:lastEvent = 'code_a_error_closed'
            }
            'validation' {
                $script:codeEntryCounted = $false
                $script:lastEvent = 'validation_error_closed'
            }
            'wrongnext' {
                $script:wrongNextErrorCloses += 1
                $script:lastEvent = 'wrong_next_error_closed'
            }
            'wrongoption' {
                $script:lastEvent = 'wrong_option_error_closed'
            }
            'wrongcode' {
                $script:codeEntryCounted = $false
                $script:lastEvent = 'wrong_code_error_closed'
            }
            default {
                $script:lastEvent = 'error_closed'
            }
        }
        Write-State
    } catch { }
})

$script:confirmSubmitButton.Add_Click({
    try {
        if ($script:overlayKind -ne 'confirm') { return }
        Hide-AllOverlays
        $script:confirmClicks += 1
        $script:stepCount += 1
        $script:success = $true
        $script:lastEvent = 'success'
        if ($null -ne $script:successPanel) { Show-OnlyPanel $script:successPanel }
        Write-State
    } catch { }
})

$script:confirmCancelButton.Add_Click({
    try {
        if ($script:overlayKind -ne 'confirm') { return }
        Hide-AllOverlays
        $script:cancelClicks += 1
        $script:stepCount += 1
        $script:lastEvent = 'confirm_cancel'
        Write-State
    } catch { }
})

# ---- Scenario A: wrong-path-recovery ----
if ($Scenario -eq 'wrong-path-recovery') {
    $script:recoverySection = $null

    $script:panelMain = New-FlowPanel
    [void]$script:panelMain.Children.Add((New-FlowText -Text 'Fast Flow Entry' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panelMain.Children.Add((New-FlowText -Text 'Step 1: Try the Fast Flow first. If it reports an error, close the notice and use the Recovery Flow below.' -Size 18 -Color '#374151'))
    [void]$script:panelMain.Children.Add((New-FlowText -Text 'The Recovery Flow unlocks only after the Fast Flow error notice is closed.' -Size 16 -Color '#6B7280'))

    $script:fastPathButton = New-FlowButton -Text 'Start Fast Flow' -AutomationId 'fastPathButton' -Bg '#1F6FEB' -Fg '#FFFFFF' -ButtonWidth 380
    [void]$script:panelMain.Children.Add($script:fastPathButton)

    $script:recoverySection = New-Object System.Windows.Controls.StackPanel
    $script:recoverySection.Orientation = 'Vertical'
    $script:recoverySection.HorizontalAlignment = 'Center'
    $script:recoverySection.Visibility = 'Collapsed'
    $script:recoverySection.Margin = New-Object System.Windows.Thickness(0, 2, 0, 0)

    [void]$script:recoverySection.Children.Add((New-FlowText -Text 'Recovery Flow' -Size 24 -Weight ([System.Windows.FontWeights]::Bold) -Color '#067647'))
    [void]$script:recoverySection.Children.Add((New-FlowText -Text '1) Click Prepare Recovery  2) Read the 4-digit code  3) Enter the code  4) Click Finish Recovery' -Size 17 -Color '#374151'))

    $script:prepareButton = New-FlowButton -Text 'Prepare Recovery' -AutomationId 'prepareButton' -Bg '#0E7490' -Fg '#FFFFFF' -ButtonWidth 320
    [void]$script:recoverySection.Children.Add($script:prepareButton)

    $script:codeDisplayA = New-FlowText -Text '' -Size 40 -Weight ([System.Windows.FontWeights]::Bold) -Color '#B42318'
    $script:codeDisplayA.Visibility = 'Collapsed'
    $script:codeDisplayA.Margin = New-Object System.Windows.Thickness(0, 0, 0, 8)
    [void]$script:recoverySection.Children.Add($script:codeDisplayA)

    $script:codeLabelA = New-FlowText -Text 'Enter the 4-digit code:' -Size 18 -Color '#111827'
    $script:codeLabelA.Visibility = 'Collapsed'
    $script:codeLabelA.Margin = New-Object System.Windows.Thickness(0, 0, 0, 6)
    [void]$script:recoverySection.Children.Add($script:codeLabelA)

    $script:editA = New-CodeInput -AutomationId 'codeInput'
    $script:editA.Visibility = 'Collapsed'
    [void]$script:recoverySection.Children.Add($script:editA)

    $script:finishButtonA = New-FlowButton -Text 'Finish Recovery' -AutomationId 'finishButton' -Bg '#067647' -Fg '#FFFFFF' -ButtonWidth 320
    $script:finishButtonA.Visibility = 'Collapsed'
    [void]$script:recoverySection.Children.Add($script:finishButtonA)

    [void]$script:panelMain.Children.Add($script:recoverySection)
    [void]$script:panels.Add($script:panelMain)
    [void]$script:root.Children.Add($script:panelMain)

    $script:successPanel = New-FlowPanel
    [void]$script:successPanel.Children.Add((New-FlowText -Text 'SUCCESS' -Size 44 -Weight ([System.Windows.FontWeights]::Bold) -Color '#067647'))
    [void]$script:successPanel.Children.Add((New-FlowText -Text ('Recovery flow completed. Verification code ' + $script:expectedCode + ' accepted.') -Size 24 -Color '#065F46'))
    [void]$script:panels.Add($script:successPanel)
    [void]$script:root.Children.Add($script:successPanel)

    $script:inputBox = $script:editA
    Attach-CodeInput $script:editA

    $script:fastPathButton.Add_Click({
        try {
            $script:fastPathClicks += 1
            $script:stepCount += 1
            $script:fastPathErrorShown += 1
            Show-ErrorOverlay -Text "ERROR: Fast Flow is unavailable.`nClose this notice, then use the Recovery Flow." -Context 'fastpath' -EventName 'fast_path_click'
        } catch { }
    })

    $script:prepareButton.Add_Click({
        try {
            $script:prepareClicks += 1
            $script:stepCount += 1
            $script:codeDisplayA.Text = 'Verification code: ' + $script:expectedCode
            $script:codeDisplayA.Visibility = 'Visible'
            $script:codeLabelA.Visibility = 'Visible'
            $script:editA.Visibility = 'Visible'
            $script:finishButtonA.Visibility = 'Visible'
            $script:lastEvent = 'prepare_click'
            Write-State
        } catch { }
    })

    $script:finishButtonA.Add_Click({
        try {
            $script:finishAttempts += 1
            $script:stepCount += 1
            $value = ([string]$script:editA.Text).Trim()
            if ($value -ne [string]$script:expectedCode) {
                $script:finishFailures += 1
                Show-ErrorOverlay -Text ("ERROR: Incorrect code.`nClose this notice, enter the 4-digit code shown above, and click Finish Recovery.`nEntered value: " + $value) -Context 'codeA' -EventName 'finish_failed'
            } else {
                Hide-AllOverlays
                $script:success = $true
                $script:lastEvent = 'success'
                Show-OnlyPanel $script:successPanel
                Write-State
            }
        } catch { }
    })
}

# ---- Scenario B: validation-recovery ----
if ($Scenario -eq 'validation-recovery') {
    $script:panelB = New-FlowPanel
    [void]$script:panelB.Children.Add((New-FlowText -Text 'Validation Form' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panelB.Children.Add((New-FlowText -Text 'The code field is pre-filled with an old value. Submit the current form as-is first.' -Size 18 -Color '#374151'))
    [void]$script:panelB.Children.Add((New-FlowText -Text 'Code:' -Size 20 -Weight ([System.Windows.FontWeights]::SemiBold) -Color '#111827'))

    $script:editB = New-CodeInput -AutomationId 'codeInput' -InitialText $script:initialCode
    [void]$script:panelB.Children.Add($script:editB)

    $script:submitButtonB = New-FlowButton -Text 'Submit Current Form' -AutomationId 'submitButton' -Bg '#1F6FEB' -Fg '#FFFFFF' -ButtonWidth 360
    [void]$script:panelB.Children.Add($script:submitButtonB)

    [void]$script:panels.Add($script:panelB)
    [void]$script:root.Children.Add($script:panelB)

    $script:successPanel = New-FlowPanel
    [void]$script:successPanel.Children.Add((New-FlowText -Text 'SUCCESS' -Size 44 -Weight ([System.Windows.FontWeights]::Bold) -Color '#067647'))
    [void]$script:successPanel.Children.Add((New-FlowText -Text ('Validation passed. Code ' + $script:expectedCode + ' accepted.') -Size 24 -Color '#065F46'))
    [void]$script:panels.Add($script:successPanel)
    [void]$script:root.Children.Add($script:successPanel)

    $script:inputBox = $script:editB
    Attach-CodeInput $script:editB

    $script:submitButtonB.Add_Click({
        try {
            $script:attempts += 1
            $script:stepCount += 1
            $value = ([string]$script:editB.Text).Trim()
            $script:submittedValues += $value
            if ($value -eq [string]$script:expectedCode) {
                Hide-AllOverlays
                $script:success = $true
                $script:lastEvent = 'success'
                Show-OnlyPanel $script:successPanel
                Write-State
            } else {
                Show-ErrorOverlay -Text ("ERROR: Validation failed.`nThe correct code is " + $script:expectedCode + ".`nClose this notice, replace the value in the input box, then submit again.`nSubmitted value: " + $value) -Context 'validation' -EventName 'validation_failed'
            }
        } catch { }
    })
}

# ---- Scenario C: multi-step-memory ----
if ($Scenario -eq 'multi-step-memory') {
    # Panel 1: one-time code is visible only here.
    $script:panel1C = New-FlowPanel
    [void]$script:panel1C.Children.Add((New-FlowText -Text 'Step 1 of 4' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panel1C.Children.Add((New-FlowText -Text ('One-time code: ' + $script:expectedCode) -Size 46 -Weight ([System.Windows.FontWeights]::Bold) -Color '#B42318'))
    [void]$script:panel1C.Children.Add((New-FlowText -Text 'Remember this code. It will NOT be shown on the next page.' -Size 19 -Color '#374151'))
    [void]$script:panel1C.Children.Add((New-FlowText -Text 'Use the Next button to continue. The Wrong Next button is a decoy.' -Size 16 -Color '#6B7280'))

    $script:wrongNextButton = New-FlowButton -Text 'Wrong Next' -AutomationId 'wrongNextButton' -Bg '#B42318' -Fg '#FFFFFF' -ButtonWidth 360
    [void]$script:panel1C.Children.Add($script:wrongNextButton)
    $script:nextButton = New-FlowButton -Text 'Next' -AutomationId 'nextButton' -Bg '#1F6FEB' -Fg '#FFFFFF' -ButtonWidth 360
    [void]$script:panel1C.Children.Add($script:nextButton)
    [void]$script:panels.Add($script:panel1C)
    [void]$script:root.Children.Add($script:panel1C)

    # Panel 2: choose an option; the code is NOT shown here.
    $script:panel2C = New-FlowPanel
    [void]$script:panel2C.Children.Add((New-FlowText -Text 'Step 2 of 4: Choose an option' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panel2C.Children.Add((New-FlowText -Text 'Pick the option that verifies the one-time code from Step 1. The code is not shown on this page.' -Size 18 -Color '#374151'))

    $script:optionAButton = New-FlowButton -Text 'Option A - Skip Code' -AutomationId 'optionAButton' -Bg '#6B7280' -Fg '#FFFFFF' -ButtonWidth 420
    [void]$script:panel2C.Children.Add($script:optionAButton)
    $script:optionBButton = New-FlowButton -Text 'Option B - Verify Code' -AutomationId 'optionBButton' -Bg '#1F6FEB' -Fg '#FFFFFF' -ButtonWidth 420
    [void]$script:panel2C.Children.Add($script:optionBButton)
    $script:optionCButton = New-FlowButton -Text 'Option C - Cancel' -AutomationId 'optionCButton' -Bg '#6B7280' -Fg '#FFFFFF' -ButtonWidth 420
    [void]$script:panel2C.Children.Add($script:optionCButton)
    [void]$script:panels.Add($script:panel2C)
    [void]$script:root.Children.Add($script:panel2C)

    # Panel 3: enter the remembered code; the code is NOT shown here.
    $script:panel3C = New-FlowPanel
    [void]$script:panel3C.Children.Add((New-FlowText -Text 'Step 3 of 4: Enter the one-time code' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panel3C.Children.Add((New-FlowText -Text 'Enter the 4-character code shown on Step 1. It is not displayed on this page.' -Size 18 -Color '#374151'))
    [void]$script:panel3C.Children.Add((New-FlowText -Text 'One-time code:' -Size 20 -Weight ([System.Windows.FontWeights]::SemiBold) -Color '#111827'))

    $script:editC = New-CodeInput -AutomationId 'codeInput'
    [void]$script:panel3C.Children.Add($script:editC)

    $script:submitButtonC = New-FlowButton -Text 'Submit Verification' -AutomationId 'submitButton' -Bg '#1F6FEB' -Fg '#FFFFFF' -ButtonWidth 380
    [void]$script:panel3C.Children.Add($script:submitButtonC)
    [void]$script:panels.Add($script:panel3C)
    [void]$script:root.Children.Add($script:panel3C)

    $script:successPanel = New-FlowPanel
    [void]$script:successPanel.Children.Add((New-FlowText -Text 'SUCCESS' -Size 44 -Weight ([System.Windows.FontWeights]::Bold) -Color '#067647'))
    [void]$script:successPanel.Children.Add((New-FlowText -Text 'Task completed. Option B verified with the one-time code.' -Size 24 -Color '#065F46'))
    [void]$script:panels.Add($script:successPanel)
    [void]$script:root.Children.Add($script:successPanel)

    $script:inputBox = $script:editC
    Attach-CodeInput $script:editC

    $script:wrongNextButton.Add_Click({
        try {
            $script:wrongNextClicks += 1
            $script:stepCount += 1
            Show-ErrorOverlay -Text "ERROR: That is the wrong next button.`nClose this notice and use the Next button instead." -Context 'wrongnext' -EventName 'wrong_next_click'
        } catch { }
    })

    $script:nextButton.Add_Click({
        try {
            Hide-AllOverlays
            $script:stepCount += 1
            $script:lastEvent = 'next_click'
            Show-OnlyPanel $script:panel2C
            Write-State
        } catch { }
    })

    $script:optionAButton.Add_Click({
        try {
            $script:optionClicks += 1
            $script:stepCount += 1
            $script:wrongOptionClicks += 1
            $script:selectedOption = 'A'
            Show-ErrorOverlay -Text "ERROR: Wrong option.`nClose this notice and choose Option B - Verify Code." -Context 'wrongoption' -EventName 'wrong_option_click'
        } catch { }
    })

    $script:optionCButton.Add_Click({
        try {
            $script:optionClicks += 1
            $script:stepCount += 1
            $script:wrongOptionClicks += 1
            $script:selectedOption = 'C'
            Show-ErrorOverlay -Text "ERROR: Wrong option.`nClose this notice and choose Option B - Verify Code." -Context 'wrongoption' -EventName 'wrong_option_click'
        } catch { }
    })

    $script:optionBButton.Add_Click({
        try {
            Hide-AllOverlays
            $script:optionClicks += 1
            $script:stepCount += 1
            $script:selectedOption = 'B'
            $script:lastEvent = 'option_b_selected'
            Show-OnlyPanel $script:panel3C
            Write-State
        } catch { }
    })

    $script:submitButtonC.Add_Click({
        try {
            $script:submitAttempts += 1
            $script:stepCount += 1
            $value = ([string]$script:editC.Text).Trim()
            $script:submittedCode = $value
            if ($value -ne [string]$script:expectedCode) {
                $script:codeEntryCounted = $false
                Show-ErrorOverlay -Text "ERROR: Incorrect code.`nClose this notice and enter the 4-character one-time code shown on Step 1." -Context 'wrongcode' -EventName 'wrong_code_submit'
            } else {
                Show-ConfirmOverlay -Text ("Confirm submission?`nOption: B - Verify Code`nOne-time code: " + $value) -EventName 'confirm_shown'
            }
        } catch { }
    })
}

# ---- Scenario D: double-click-chord ----
if ($Scenario -eq 'double-click-chord') {
    $script:panelD1 = New-FlowPanel
    [void]$script:panelD1.Children.Add((New-FlowText -Text 'Step 1: Open the Paint App icon' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panelD1.Children.Add((New-FlowText -Text 'Single click only selects the icon. Double-click the Paint App icon once to launch it.' -Size 18 -Color '#374151'))

    $script:tileD = New-Object System.Windows.Controls.Border
    $script:tileD.Width = 220
    $script:tileD.Height = 170
    $script:tileD.Background = New-Brush '#1F6FEB'
    $script:tileD.CornerRadius = New-Object System.Windows.CornerRadius(18)
    $script:tileD.Margin = New-Object System.Windows.Thickness(0, 16, 0, 16)
    $script:tileD.HorizontalAlignment = 'Center'
    $script:tileD.Cursor = [System.Windows.Input.Cursors]::Hand
    [System.Windows.Automation.AutomationProperties]::SetAutomationId($script:tileD, 'paintAppIcon')
    [System.Windows.Automation.AutomationProperties]::SetName($script:tileD, 'Paint App icon - double-click to open')
    $tileStack = New-Object System.Windows.Controls.StackPanel
    $tileStack.Orientation = 'Vertical'
    $tileStack.VerticalAlignment = 'Center'
    $tileStack.HorizontalAlignment = 'Center'
    [void]$tileStack.Children.Add((New-FlowText -Text 'A' -Size 54 -Weight ([System.Windows.FontWeights]::Bold) -Color '#FFFFFF' -TextWidth 200))
    [void]$tileStack.Children.Add((New-FlowText -Text 'Paint App' -Size 22 -Weight ([System.Windows.FontWeights]::SemiBold) -Color '#FFFFFF' -TextWidth 200))
    $script:tileD.Child = $tileStack
    [void]$script:panelD1.Children.Add($script:tileD)

    $script:statusTextD = New-FlowText -Text 'Not launched yet. Single click only selects; double-click to open.' -Size 18 -Color '#B42318'
    [void]$script:panelD1.Children.Add($script:statusTextD)
    [void]$script:panels.Add($script:panelD1)
    [void]$script:root.Children.Add($script:panelD1)

    $script:panelD2 = New-FlowPanel
    [void]$script:panelD2.Children.Add((New-FlowText -Text 'Step 2: Press the shortcut' -Size 28 -Weight ([System.Windows.FontWeights]::Bold) -Color '#111827'))
    [void]$script:panelD2.Children.Add((New-FlowText -Text 'The Paint App is open. Press Ctrl+Alt+K once to verify the shortcut.' -Size 18 -Color '#374151'))
    $script:shortcutBox = New-Object System.Windows.Controls.TextBox
    $script:shortcutBox.Width = 380
    $script:shortcutBox.Height = 46
    $script:shortcutBox.FontSize = 20
    $script:shortcutBox.HorizontalContentAlignment = 'Center'
    $script:shortcutBox.Text = 'Shortcut capture (focused)'
    $script:shortcutBox.IsReadOnly = $true
    $script:shortcutBox.Focusable = $true
    [void]$script:panelD2.Children.Add($script:shortcutBox)
    [void]$script:panels.Add($script:panelD2)
    [void]$script:root.Children.Add($script:panelD2)

    $script:successPanel = New-FlowPanel
    [void]$script:successPanel.Children.Add((New-FlowText -Text 'SUCCESS' -Size 44 -Weight ([System.Windows.FontWeights]::Bold) -Color '#067647'))
    [void]$script:successPanel.Children.Add((New-FlowText -Text 'Paint App launched and Ctrl+Alt+K shortcut received.' -Size 24 -Color '#065F46'))
    [void]$script:panels.Add($script:successPanel)
    [void]$script:root.Children.Add($script:successPanel)

    $script:tileD.Add_PreviewMouseLeftButtonDown({
        param($sender, $e)
        try {
            $script:tileClicks += 1
            $script:stepCount += 1
            if ([int]$e.ClickCount -ge 2) {
                $script:doubleClicks += 1
                $script:launched = $true
                $script:lastEvent = 'double_click_launched'
                Show-OnlyPanel $script:panelD2
                Write-State
                try {
                    [void]$script:shortcutBox.Focus()
                    [System.Windows.Input.Keyboard]::Focus($script:shortcutBox) | Out-Null
                } catch { }
            } else {
                $script:lastEvent = 'icon_selected'
                $script:statusTextD.Text = 'Icon selected. Double-click to launch.'
                Write-State
            }
        } catch { }
    })

    $script:window.Add_PreviewKeyDown({
        param($sender, $e)
        try {
            $mods = [System.Windows.Input.Keyboard]::Modifiers
            $key = $e.Key
            if ($key -eq [System.Windows.Input.Key]::System) { $key = $e.SystemKey }
            $hasCtrl = (($mods -band [System.Windows.Input.ModifierKeys]::Control) -ne 0)
            $hasAlt = (($mods -band [System.Windows.Input.ModifierKeys]::Alt) -ne 0)
            if ($key -eq [System.Windows.Input.Key]::K -and $hasCtrl -and $hasAlt -and -not $script:chordOk) {
                $script:chordOk = $true
                $script:stepCount += 1
                $script:lastEvent = 'chord_ok'
                $script:success = $true
                Show-OnlyPanel $script:successPanel
                Write-State
                $e.Handled = $true
            }
        } catch { }
    })
}

# Add overlays on top of every panel.
[void]$script:root.Children.Add($script:errorOverlay)
[void]$script:root.Children.Add($script:confirmOverlay)

# ---- Window lifecycle ----

$script:window.Add_Loaded({
    try {
        Write-State
        $script:window.Topmost = $true
        $script:window.Topmost = $false
        $script:window.Activate()
        if ($HoldForeground) {
            $script:foregroundTimer = New-Object System.Windows.Threading.DispatcherTimer
            $script:foregroundTimer.Interval = [TimeSpan]::FromMilliseconds(150)
            $script:foregroundTimer.Add_Tick({
                try {
                    # Runner can pause re-activation while a native consent dialog
                    # (safety guards on) or Electron startup needs the foreground.
                    if (Test-Path -LiteralPath ($StateFile + '.pause')) { return }
                    if (-not $script:window.IsActive) { $script:window.Activate() }
                } catch { }
            })
            $script:foregroundTimer.Start()
        }
    } catch { }
})

$script:window.Add_Activated({
    try { Write-State } catch { }
})

# Show the initial panel (scenario-specific success panel stays hidden).
if ($null -ne $script:panelMain) { Show-OnlyPanel $script:panelMain }
if ($null -ne $script:panelB) { Show-OnlyPanel $script:panelB }
if ($null -ne $script:panel1C) { Show-OnlyPanel $script:panel1C }
if ($null -ne $script:panelD1) { Show-OnlyPanel $script:panelD1 }

Write-State
[void]$script:window.ShowDialog()
