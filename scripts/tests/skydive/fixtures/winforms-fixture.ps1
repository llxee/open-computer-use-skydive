param(
    [Parameter(Mandatory = $true)][string]$OutFile,
    [string]$Title = 'OCU Skydive WinForms Fixture',
    [string]$ClickedTitle = '',
    [string]$ButtonText = 'Verify Click',
    [int]$X = 200,
    [int]$Y = 200,
    [int]$Width = 420,
    [int]$Height = 220
)

# WinForms fixture: a single Button named "Verify Click".
# Clicking writes a timestamp line to OutFile and changes the window title.
# Run with Windows PowerShell: powershell.exe -NoProfile -STA -File winforms-fixture.ps1 ...
# Note: WinForms buttons are exposed by UIA as Pane/InvokePattern and may not
# deliver clicks with method=auto when the fixture is not the foreground window.

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$outDir = Split-Path -Parent $OutFile
if ($outDir -and -not (Test-Path -LiteralPath $outDir)) {
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
}
if ([string]::IsNullOrEmpty($ClickedTitle)) {
    $ClickedTitle = "$Title Clicked"
}

$form = New-Object System.Windows.Forms.Form
$form.Text = $Title
$form.StartPosition = 'Manual'
$form.Location = New-Object System.Drawing.Point($X, $Y)
$form.ClientSize = New-Object System.Drawing.Size($Width, $Height)
$form.TopMost = $false

$button = New-Object System.Windows.Forms.Button
$button.Text = $ButtonText
$button.Name = 'verifyButton'
$button.Width = 180
$button.Height = 40
$button.Location = New-Object System.Drawing.Point(
    [int](($Width - $button.Width) / 2),
    [int](($Height - $button.Height) / 2)
)
$button.Add_Click({
    try {
        $line = "clicked " + (Get-Date -Format o)
        [IO.File]::WriteAllText($OutFile, $line)
        $form.Text = $ClickedTitle
    } catch {
        [IO.File]::WriteAllText($OutFile + '.error.txt', [string]$_)
    }
})

$form.Controls.Add($button)
[void][System.Windows.Forms.Application]::Run($form)
