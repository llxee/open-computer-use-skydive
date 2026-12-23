//go:build windows

package runtimecmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type psDiscoveryCase struct {
	Status            string `json:"status"`
	WindowFound       bool   `json:"windowFound"`
	WindowID          int64  `json:"windowId"`
	PID               int    `json:"pid"`
	ProcessName       string `json:"processName"`
	WindowClassName   string `json:"windowClass"`
	Reused            bool   `json:"reused"`
	NewWindow         bool   `json:"newWindow"`
	ForegroundChanged bool   `json:"foregroundChanged"`
	WaitedMs          int64  `json:"waitedMs"`
}

type psShellElement struct {
	Index    int    `json:"index"`
	WindowID int64  `json:"windowId"`
	Name     string `json:"name"`
}

type psShellObservationCase struct {
	Elements    []psShellElement `json:"elements"`
	Truncated   bool             `json:"truncated"`
	Limitations []string         `json:"limitations"`
}

type psDesktopBranchResults struct {
	ReuseZeroWait                   psDiscoveryCase        `json:"reuse_zero_wait"`
	DelayedNewWindow                psDiscoveryCase        `json:"delayed_new_window"`
	TimeoutReuse                    psDiscoveryCase        `json:"timeout_reuse"`
	ForegroundHitWindow             psDiscoveryCase        `json:"foreground_hit_window"`
	ShellHit                        psDiscoveryCase        `json:"shell_hit"`
	IdentityMismatch                psDiscoveryCase        `json:"identity_mismatch"`
	MinimizedHit                    psDiscoveryCase        `json:"minimized_hit"`
	ToolWindowHit                   psDiscoveryCase        `json:"tool_window_hit"`
	ShellOccluded                   psShellObservationCase `json:"shell_occluded"`
	ShellVisible                    psShellObservationCase `json:"shell_visible"`
	DesktopWrongRootRej             bool                   `json:"desktop_wrong_root_rejected"`
	DesktopOwnerRootOk              bool                   `json:"desktop_owner_root_visible"`
	DesktopRoundedCenter            bool                   `json:"desktop_rounded_center_visible"`
	GapRejectedCode                 string                 `json:"gap_rejected_code"`
	GapRejectedMessage              string                 `json:"gap_rejected_message"`
	GapMonitorCalls                 int                    `json:"gap_monitor_calls"`
	EndpointGapCode                 string                 `json:"endpoint_gap_code"`
	OutsideBoundsCode               string                 `json:"outside_bounds_code"`
	OutsideMonitorCalls             int                    `json:"outside_monitor_calls"`
	RealtimeFocusOk                 bool                   `json:"realtime_focus_ok"`
	FocusForegroundMismatchCode     string                 `json:"focus_foreground_mismatch_code"`
	FocusRuntimeIdMismatchCode      string                 `json:"focus_runtime_id_mismatch_code"`
	FocusNoKeyboardFocusCode        string                 `json:"focus_no_keyboard_focus_code"`
	FocusPasswordCode               string                 `json:"focus_password_code"`
	FocusKeyTargetMismatchCode      string                 `json:"focus_key_target_mismatch_code"`
	FocusUnverifiableCode           string                 `json:"focus_unverifiable_code"`
	RealtimeActionFocusStaleOk      bool                   `json:"realtime_action_focus_stale_ok"`
	RealtimeActionFocusStalePhase   string                 `json:"realtime_action_focus_stale_phase"`
	RealtimeActionFocusStaleMessage string                 `json:"realtime_action_focus_stale_message"`
}

// TestDesktopPowerShellDiscoveryAndShellBranches executes the real runtime.ps1
// PowerShell logic with mocked Win32/window inputs. This covers the discovery
// branch semantics (reuse vs delayed new window vs foreground activation) and
// shell element occlusion filtering without touching the live desktop.
func TestDesktopPowerShellDiscoveryAndShellBranches(t *testing.T) {
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe is not available")
	}
	runtimePath, err := filepath.Abs(filepath.Join("..", "..", "runtime.ps1"))
	if err != nil {
		t.Fatalf("resolve runtime.ps1: %v", err)
	}
	raw, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatalf("read runtime.ps1: %v", err)
	}
	lines := strings.Split(string(raw), "\n")
	cut := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "$operationJson = [System.IO.File]::ReadAllText") {
			cut = i
			break
		}
	}
	if cut <= 0 {
		t.Fatalf("runtime.ps1 operation dispatch marker not found")
	}
	prefix := strings.Join(lines[:cut], "\n")

	script := prefix + "\n" + psDesktopBranchFixture
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "desktop-branches.ps1")
	// Windows PowerShell 5.1 reads BOM-less scripts as ANSI; keep the extracted
	// UTF-8 prefix readable by writing it with a UTF-8 BOM.
	if err := os.WriteFile(scriptPath, append([]byte{0xEF, 0xBB, 0xBF}, []byte(script)...), 0o600); err != nil {
		t.Fatalf("write fixture script: %v", err)
	}
	opPath := filepath.Join(dir, "operation.json")
	if err := os.WriteFile(opPath, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write operation file: %v", err)
	}
	cmd := exec.Command(powershell, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", scriptPath, "-OperationPath", opPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("powershell fixture failed: %v\n%s", err, string(out))
	}
	// The runtime sets UTF-8 console output; tolerate a UTF-8 BOM or leading noise.
	text := strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF"))
	if !strings.HasPrefix(text, "{") {
		if idx := strings.Index(text, "{"); idx >= 0 {
			text = text[idx:]
		}
	}
	var results psDesktopBranchResults
	if err := json.Unmarshal([]byte(text), &results); err != nil {
		t.Fatalf("decode powershell fixture output: %v\n%s", err, string(out))
	}

	if r := results.ReuseZeroWait; r.Status != "window_found" || !r.WindowFound || r.WindowID != 100 || r.PID != 4242 ||
		r.WindowClassName != "Notepad" || !r.Reused || r.NewWindow || r.ForegroundChanged || r.WaitedMs > 100 {
		t.Fatalf("unchanged-foreground zero-wait reuse = %#v", r)
	}
	if r := results.DelayedNewWindow; r.Status != "window_found" || !r.WindowFound || r.WindowID != 200 ||
		r.Reused || !r.NewWindow || r.ForegroundChanged {
		t.Fatalf("delayed new window should win over reuse = %#v", r)
	}
	if r := results.TimeoutReuse; r.Status != "window_found" || !r.WindowFound || r.WindowID != 100 ||
		!r.Reused || r.NewWindow || r.ForegroundChanged || r.WaitedMs < 20 || r.WaitedMs > 2000 {
		t.Fatalf("positive-wait deadline reuse = %#v", r)
	}
	if r := results.ForegroundHitWindow; r.Status != "window_found" || !r.WindowFound || r.WindowID != 100 ||
		!r.Reused || r.NewWindow || !r.ForegroundChanged {
		t.Fatalf("foreground activation of clicked background window = %#v", r)
	}
	if r := results.ShellHit; r.WindowFound || r.Reused || r.NewWindow || r.ForegroundChanged || r.WindowID != 0 {
		t.Fatalf("shell hit must not bind = %#v", r)
	}
	if r := results.IdentityMismatch; r.WindowFound || r.WindowID != 0 {
		t.Fatalf("hit identity mismatch must not bind = %#v", r)
	}
	if r := results.MinimizedHit; r.WindowFound || r.WindowID != 0 {
		t.Fatalf("minimized hit window must not bind = %#v", r)
	}
	if r := results.ToolWindowHit; r.WindowFound || r.WindowID != 0 {
		t.Fatalf("tool window hit must not bind = %#v", r)
	}

	occluded := results.ShellOccluded
	if occluded.Truncated || len(occluded.Elements) != 2 {
		t.Fatalf("occluded shell observation = %#v", occluded)
	}
	if occluded.Elements[0].Index != 0 || occluded.Elements[0].Name != "Visible 1" ||
		occluded.Elements[1].Index != 1 || occluded.Elements[1].Name != "Visible 2" {
		t.Fatalf("occluded filtered elements = %#v", occluded.Elements)
	}
	if !desktopTestContainsString(occluded.Limitations, "shell_elements_occluded") {
		t.Fatalf("occluded observation limitations = %#v", occluded.Limitations)
	}
	visible := results.ShellVisible
	if visible.Truncated || len(visible.Elements) != 3 {
		t.Fatalf("visible shell observation = %#v", visible)
	}
	for i, el := range visible.Elements {
		if el.Index != i {
			t.Fatalf("visible element indices not contiguous: %#v", visible.Elements)
		}
	}
	if desktopTestContainsString(visible.Limitations, "shell_elements_occluded") {
		t.Fatalf("visible observation must not report occlusion: %#v", visible.Limitations)
	}
	if !results.DesktopWrongRootRej {
		t.Fatalf("shell element with a different hit root must be rejected")
	}
	if !results.DesktopOwnerRootOk {
		t.Fatalf("shell element hit matching its owner window must remain visible")
	}
	if !results.DesktopRoundedCenter {
		t.Fatalf("shell element center must use the rounded integer rect (floor(width/2))")
	}
	if results.GapRejectedCode != "action/stale_target" || !strings.Contains(results.GapRejectedMessage, "active monitor") || results.GapMonitorCalls != 1 {
		t.Fatalf("monitor gap rejection = code %q message %q monitorCalls %d", results.GapRejectedCode, results.GapRejectedMessage, results.GapMonitorCalls)
	}
	if results.EndpointGapCode != "action/stale_target" {
		t.Fatalf("drag endpoint monitor gap rejection code = %q", results.EndpointGapCode)
	}
	if results.OutsideBoundsCode != "action/stale_target" || results.OutsideMonitorCalls != 0 {
		t.Fatalf("outside virtual screen rejection = code %q monitorCalls %d", results.OutsideBoundsCode, results.OutsideMonitorCalls)
	}
	if !results.RealtimeFocusOk {
		t.Fatalf("verified live focus should pass dispatch-time Enter verification")
	}
	for name, code := range map[string]string{
		"foreground mismatch": results.FocusForegroundMismatchCode,
		"runtime id mismatch": results.FocusRuntimeIdMismatchCode,
		"no keyboard focus":   results.FocusNoKeyboardFocusCode,
		"password element":    results.FocusPasswordCode,
		"key target mismatch": results.FocusKeyTargetMismatchCode,
		"unverifiable focus":  results.FocusUnverifiableCode,
	} {
		if code != "action/stale_target" {
			t.Fatalf("%s Enter focus rejection code = %q", name, code)
		}
	}
	if results.RealtimeActionFocusStaleOk || results.RealtimeActionFocusStalePhase != "preflight" ||
		!strings.Contains(results.RealtimeActionFocusStaleMessage, "could not be verified") ||
		strings.Contains(strings.ToLower(results.RealtimeActionFocusStaleMessage), "password") {
		t.Fatalf("realtime action focus rejection = ok %v phase %q message %q",
			results.RealtimeActionFocusStaleOk, results.RealtimeActionFocusStalePhase, results.RealtimeActionFocusStaleMessage)
	}
}

func desktopTestContainsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

const psDesktopBranchFixture = `
$script:MockVirtualScreen = New-Frame 0 0 1920 1080
$script:MockMinimized = @{}
$script:MockRoots = @{}
$script:MockTreeRecords = @()
$script:MockTreeTruncated = $false
$script:MockPolls = @()
$script:MockPollCursor = 0
$script:MockCalls = 0
$script:MockMonitorHitPoints = @{}
$script:MockMonitorCalls = @()
$script:MockForegroundOverride = $null
$script:MockFocusedElement = $null
$script:MockRealtimeElement = $null
$script:MockRootElement = $null

function Get-VirtualScreenFrame { return $script:MockVirtualScreen }
function Assert-DesktopMouseAvailable { }
function Assert-InputAllowed($process) { }
function Assert-WindowResponds([IntPtr]$hwnd, [string]$name) { }
function Get-PostedKeyTarget([IntPtr]$hwnd) { return $hwnd }
function Get-RealtimeFocusedAutomationElement { return $script:MockFocusedElement }
function Get-MainElement($process) { return $script:MockRootElement }
function Get-AllElements($root) { return @($script:MockRealtimeElement) }
function Resolve-RealtimeWindow([long]$windowId) { return $script:MockRealtimeProcess }
function Test-DesktopPointOnMonitor([int]$x, [int]$y) {
    $key = "$x,$y"
    $script:MockMonitorCalls += $key
    if ($script:MockMonitorHitPoints.ContainsKey($key)) { return [bool]$script:MockMonitorHitPoints[$key] }
    return $true
}
function Test-DesktopWindowCloaked([IntPtr]$hwnd) { return $false }
function Test-DesktopWindowMinimized([IntPtr]$hwnd) {
    return $script:MockMinimized.ContainsKey([long]$hwnd)
}
function Get-ProcessNameById([int]$processId) { return "mockapp" }
function Get-WindowRectFrame([IntPtr]$hwnd) { return (New-Frame 100 100 400 300) }
function Get-DesktopAutomationRoot([IntPtr]$hwnd) { return $null }
function Render-Tree($element, $windowBounds, $TextLimit = 0, [int]$MaxTreeNodes = 0, [int]$MaxTreeDepth = 0, [int]$StartIndex = 0) {
    return [pscustomobject]@{ records = $script:MockTreeRecords; truncated = [bool]$script:MockTreeTruncated }
}
function Get-DesktopRootWindowAtPoint([int]$x, [int]$y) {
    $key = "$x,$y"
    if ($script:MockRoots.ContainsKey($key)) { return [IntPtr]([long]$script:MockRoots[$key]) }
    return [IntPtr]::Zero
}
function Get-DesktopTopLevelWindows {
    if ($script:MockPolls.Count -eq 0) { return @() }
    $at = [math]::Min($script:MockPollCursor, $script:MockPolls.Count - 1)
    $script:MockCalls++
    return @($script:MockPolls[$at].windows)
}
function Get-DesktopForegroundRootId {
    if ($null -ne $script:MockForegroundOverride) { return [long]$script:MockForegroundOverride }
    if ($script:MockPolls.Count -eq 0) { return [long]0 }
    $at = [math]::Min($script:MockPollCursor, $script:MockPolls.Count - 1)
    $fg = [long]$script:MockPolls[$at].foreground
    if ($script:MockPollCursor -lt ($script:MockPolls.Count - 1)) { $script:MockPollCursor++ }
    return $fg
}
function Move-DesktopPointerSmooth([int]$fromX, [int]$fromY, [int]$toX, [int]$toY, [int]$durationMs) { }
function Wait-DesktopPointerAt([int]$targetX, [int]$targetY, [int]$timeoutMs = 200) { return [pscustomobject]@{ ok = $true; read = $true; x = $targetX; y = $targetY } }
function New-MockAutomationElement([int]$processId, [int[]]$runtimeId, [string]$controlType = "ControlType.Edit", [string]$automationId = "edit", [string]$name = "Field", [bool]$hasFocus = $true, [bool]$isPassword = $false) {
    $obj = [pscustomobject]@{
        Current = [pscustomobject]@{
            ProcessId = [uint32]$processId
            HasKeyboardFocus = $hasFocus
            IsPassword = $isPassword
            ControlType = [pscustomobject]@{ ProgrammaticName = $controlType }
            AutomationId = $automationId
            Name = $name
        }
        MockRuntimeId = @($runtimeId)
    }
    $obj | Add-Member -MemberType ScriptMethod -Name GetRuntimeId -Value { return @($this.MockRuntimeId) }
    return $obj
}
function Invoke-MockEnterVerify($process, $element, $record, [IntPtr]$win, [IntPtr]$keyTarget) {
    try {
        Assert-RealtimeElementEnterTarget $process $element $record $win $keyTarget
        return "ok"
    } catch {
        return (Get-DesktopErrorCode $_ "missing")
    }
}
function New-MockWindow([long]$id, [int]$processId, [string]$cls, [uint32]$exStyle = 0, [string]$title = "Mock Window") {
    return [pscustomobject]@{
        Handle = [IntPtr]$id
        ProcessId = [uint32]$processId
        ClassName = $cls
        Title = $title
        Enabled = $true
        Hosted = $false
        ExStyle = $exStyle
        Owner = [IntPtr]::Zero
    }
}
function New-MockHitInfo([long]$id, [int]$processId, [string]$cls, [string]$proc) {
    return [pscustomobject]@{
        hit = [ordered]@{
            windowId = [long]$id
            pid = [int]$processId
            processName = $proc
            windowClass = $cls
        }
    }
}
function Invoke-MockDiscovery($beforeIds, [long]$beforeForeground, $hitInfo, [int]$waitMs) {
    $beforeSet = @{}
    foreach ($beforeId in $beforeIds) { $beforeSet[[long]$beforeId] = $true }
    return (Get-DesktopWindowDiscovery $beforeSet $beforeForeground $hitInfo $waitMs)
}
function Set-MockPolls($polls) {
    $script:MockPolls = @($polls)
    $script:MockPollCursor = 0
    $script:MockCalls = 0
}

$script:DesktopPollIntervalMs = 10
$hitInfo = New-MockHitInfo 100 4242 "Notepad" "notepad"
$hitWindow = New-MockWindow 100 4242 "Notepad"

Set-MockPolls @(
    @{ windows = @($hitWindow); foreground = 100 }
)
$null = Invoke-MockDiscovery @(100) 100 $hitInfo 0
Set-MockPolls @(
    @{ windows = @($hitWindow); foreground = 100 }
)
$reuseZeroWait = Invoke-MockDiscovery @(100) 100 $hitInfo 0

$newWindow = New-MockWindow 200 5252 "Dialog" 0 "Delayed Dialog"
Set-MockPolls @(
    @{ windows = @($hitWindow); foreground = 100 },
    @{ windows = @($hitWindow, $newWindow); foreground = 100 }
)
$delayedNewWindow = Invoke-MockDiscovery @(100) 100 $hitInfo 120

Set-MockPolls @(
    @{ windows = @($hitWindow); foreground = 100 }
)
$timeoutReuse = Invoke-MockDiscovery @(100) 100 $hitInfo 40

$otherWindow = New-MockWindow 300 5555 "Other" 0 "Previous"
Set-MockPolls @(
    @{ windows = @($otherWindow, $hitWindow); foreground = 100 }
)
$foregroundHitWindow = Invoke-MockDiscovery @(100, 300) 300 $hitInfo 0

$shellWindow = New-MockWindow 900 500 "Shell_TrayWnd" 0 ""
$shellHitInfo = New-MockHitInfo 900 500 "Shell_TrayWnd" "explorer"
Set-MockPolls @(
    @{ windows = @($shellWindow); foreground = 900 }
)
$shellHit = Invoke-MockDiscovery @(900) 900 $shellHitInfo 0

$mismatchHitInfo = New-MockHitInfo 100 9999 "Notepad" "notepad"
Set-MockPolls @(
    @{ windows = @($hitWindow); foreground = 100 }
)
$identityMismatch = Invoke-MockDiscovery @(100) 100 $mismatchHitInfo 0

$script:MockMinimized[[long]100] = $true
Set-MockPolls @(
    @{ windows = @($hitWindow); foreground = 100 }
)
$minimizedHit = Invoke-MockDiscovery @(100) 100 $hitInfo 0
$script:MockMinimized[[long]100] = $false

$toolWindow = New-MockWindow 100 4242 "Notepad" 0x80
Set-MockPolls @(
    @{ windows = @($toolWindow); foreground = 100 }
)
$toolWindowHit = Invoke-MockDiscovery @(100) 100 $hitInfo 0

$shellWindows = @([pscustomobject]@{
    windowId = [long]900
    shellRole = "taskbar"
    windowClass = "Shell_TrayWnd"
    windowTitle = ""
    processName = "explorer"
    pid = 500
})
$script:MockRoots = @{
    "20,20" = 900
    "110,20" = 700
    "60,20" = 900
}
$script:MockTreeTruncated = $false
$script:MockTreeRecords = @(
    [pscustomobject]@{
        frame = New-Frame 10 10 20 20; runtimeId = @("900", "1"); controlType = "ControlType.Button"
        automationId = "visible1"; nameDigest = "sha256:v1"; name = "Visible 1"; actions = @("Invoke")
    },
    [pscustomobject]@{
        frame = New-Frame 100 10 20 20; runtimeId = @("900", "2"); controlType = "ControlType.Button"
        automationId = "occluded"; nameDigest = "sha256:o"; name = "Occluded"; actions = @("Invoke")
    },
    [pscustomobject]@{
        frame = New-Frame 50 10 20 20; runtimeId = @("900", "3"); controlType = "ControlType.Button"
        automationId = "visible2"; nameDigest = "sha256:v2"; name = "Visible 2"; actions = @("Invoke")
    }
)
$shellOccluded = Get-DesktopShellObservation $shellWindows $script:MockVirtualScreen 256 200

$script:MockRoots = @{
    "20,20" = 900
    "110,20" = 900
    "60,20" = 900
}
$shellVisible = Get-DesktopShellObservation $shellWindows $script:MockVirtualScreen 256 200

$script:MockRoots = @{ "5,10" = 910 }
$desktopWrongRootVisible = Test-DesktopShellElementVisible (New-Frame 0 5 10 10) ([long]900)
$script:MockRoots = @{ "5,10" = 900 }
$desktopOwnerRootVisible = Test-DesktopShellElementVisible (New-Frame 0 5 10 10) ([long]900)
$script:MockRoots = @{ "10,20" = 900; "11,21" = 700 }
$desktopRoundedCenterVisible = Test-DesktopShellElementVisible (New-Frame 10.4 20.4 1.2 1.2) ([long]900)

$script:MockVirtualScreen = New-Frame 0 0 5120 1600
$script:MockMonitorHitPoints = @{ "3210,1540" = $false; "3210,1439" = $true }
$script:MockMonitorCalls = @()
$gapCode = ""
$gapMessage = ""
try { $null = Get-DesktopHitInfo 3210 1540 $null } catch {
    $gapCode = Get-DesktopErrorCode $_ "missing"
    $gapMessage = [string]$_.Exception.Message
}
$gapMonitorCalls = @($script:MockMonitorCalls).Count
$endpointGapCode = ""
try { $null = Get-DesktopHitInfo 3210 1540 ([pscustomobject]@{ runtime_pid = $PID; expected = $null }) } catch {
    $endpointGapCode = Get-DesktopErrorCode $_ "missing"
}
$script:MockMonitorCalls = @()
$outsideBoundsCode = ""
try { $null = Get-DesktopHitInfo 6000 100 $null } catch {
    $outsideBoundsCode = Get-DesktopErrorCode $_ "missing"
}
$outsideMonitorCalls = @($script:MockMonitorCalls).Count

# Real preflight with a simulated hit on the Electron stop window. The
# position and process name must not be part of the protection decision.
$script:MockRoots = @{ "123,456" = 920 }
 $pill = New-MockWindow 920 4242 "Chrome_WidgetWin_1" 0x08200008 "停止"
$appWindow = New-MockWindow 921 4242 "Chrome_WidgetWin_1" 0x08200008 "Ordinary application"
$untitledWindow = New-MockWindow 922 4242 "Chrome_WidgetWin_1" 0x08200008 ""
if (-not (Test-DesktopStopOverlayWindow $pill)) { throw "stop pill was not identified" }
if ((Test-DesktopStopOverlayWindow $appWindow) -or (Test-DesktopStopOverlayWindow $untitledWindow)) { throw "ordinary Electron window was misclassified" }
 $script:MockPolls = @([pscustomobject]@{ windows = @($pill); foreground = 10 })
 $check = Get-RealtimeDesktopPreflight ([pscustomobject]@{ x = 123; y = 456 })
if ($check.ok -or $check.errorCode -ne "safety/protected_target" -or $check.error -notlike "*stop overlay*") {
    throw "stop pill preflight did not refuse the hit"
}
$dispatchOperation = [pscustomobject]@{ action_type = "click"; x = 123; y = 456; mouse_button = "left"; click_count = 1; wait_for_window_ms = 0; runtime_pid = $PID; expected = $null }
$dispatch = Invoke-RealtimeDesktopAction $dispatchOperation
if ($dispatch.ok -or $dispatch.errorCode -ne "safety/protected_target") { throw "stop pill dispatch was not refused" }
$script:MockPolls = @()

$realtimeProcess = [pscustomobject]@{
    Id = 4242
    MainWindowHandle = [IntPtr]100
    Enabled = $true
    Hosted = $false
    ProcessName = "mockapp"
    MainWindowTitle = "Mock"
    WindowClass = "MockClass"
    ModalOwner = $null
}
$script:MockRealtimeProcess = $realtimeProcess
$targetRuntimeId = @(100, 1)
$targetElement = New-MockAutomationElement 4242 $targetRuntimeId "ControlType.Edit" "edit" "Field" $true $false
$focusElement = New-MockAutomationElement 4242 $targetRuntimeId "ControlType.Edit" "edit" "Field" $true $false
$script:MockRealtimeElement = $targetElement
$script:MockRootElement = New-MockAutomationElement 4242 $targetRuntimeId "ControlType.Window" "" "Root" $true $false
$realtimeRecord = [pscustomobject]@{
    index = 7
    runtimeId = @("100", "1")
    controlType = "ControlType.Edit"
    automationId = "edit"
    nameDigest = (Get-NameDigest "Field")
    frame = (New-Frame 10 10 100 20)
}
$script:MockForegroundOverride = 100
$script:MockFocusedElement = $focusElement
$realtimeFocusOk = $true
try {
    Assert-RealtimeElementEnterTarget $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]100)
} catch {
    $realtimeFocusOk = $false
}

$script:MockForegroundOverride = 200
$focusForegroundMismatchCode = Invoke-MockEnterVerify $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]100)
$script:MockForegroundOverride = 100

$mismatchFocus = New-MockAutomationElement 4242 @(100, 2) "ControlType.Edit" "edit" "Field" $true $false
$script:MockFocusedElement = $mismatchFocus
$focusRuntimeIdMismatchCode = Invoke-MockEnterVerify $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]100)

$noFocus = New-MockAutomationElement 4242 $targetRuntimeId "ControlType.Edit" "edit" "Field" $false $false
$script:MockFocusedElement = $noFocus
$focusNoKeyboardFocusCode = Invoke-MockEnterVerify $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]100)

$passwordFocus = New-MockAutomationElement 4242 $targetRuntimeId "ControlType.Edit" "edit" "Field" $true $true
$script:MockFocusedElement = $passwordFocus
$focusPasswordCode = Invoke-MockEnterVerify $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]100)

$script:MockFocusedElement = $focusElement
$focusKeyTargetMismatchCode = Invoke-MockEnterVerify $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]200)

$script:MockFocusedElement = $null
$focusUnverifiableCode = Invoke-MockEnterVerify $realtimeProcess $targetElement $realtimeRecord ([IntPtr]100) ([IntPtr]100)
$script:MockFocusedElement = $mismatchFocus

$operation = [pscustomobject]@{
    window_id = 100
    action_type = "press_key"
    key = "Enter"
    verify_focused_enter = $true
    element = [pscustomobject]@{
        index = 7
        runtimeId = @("100", "1")
        controlType = "ControlType.Edit"
        automationId = "edit"
        nameDigest = (Get-NameDigest "Field")
        frame = (New-Frame 10 10 100 20)
    }
}
$actionResult = Invoke-RealtimeAction $operation

$output = [ordered]@{
    reuse_zero_wait = $reuseZeroWait
    delayed_new_window = $delayedNewWindow
    timeout_reuse = $timeoutReuse
    foreground_hit_window = $foregroundHitWindow
    shell_hit = $shellHit
    identity_mismatch = $identityMismatch
    minimized_hit = $minimizedHit
    tool_window_hit = $toolWindowHit
    shell_occluded = $shellOccluded
    shell_visible = $shellVisible
    desktop_wrong_root_rejected = (-not [bool]$desktopWrongRootVisible)
    desktop_owner_root_visible = [bool]$desktopOwnerRootVisible
    desktop_rounded_center_visible = [bool]$desktopRoundedCenterVisible
    gap_rejected_code = $gapCode
    gap_rejected_message = $gapMessage
    gap_monitor_calls = $gapMonitorCalls
    endpoint_gap_code = $endpointGapCode
    outside_bounds_code = $outsideBoundsCode
    outside_monitor_calls = $outsideMonitorCalls
    protected_stop_dispatch_code = [string]$dispatch.errorCode
    realtime_focus_ok = [bool]$realtimeFocusOk
    focus_foreground_mismatch_code = $focusForegroundMismatchCode
    focus_runtime_id_mismatch_code = $focusRuntimeIdMismatchCode
    focus_no_keyboard_focus_code = $focusNoKeyboardFocusCode
    focus_password_code = $focusPasswordCode
    focus_key_target_mismatch_code = $focusKeyTargetMismatchCode
    focus_unverifiable_code = $focusUnverifiableCode
    realtime_action_focus_stale_ok = [bool]$actionResult.ok
    realtime_action_focus_stale_phase = [string]$actionResult.phase
    realtime_action_focus_stale_message = [string]$actionResult.error
}
$output | ConvertTo-Json -Depth 12 -Compress
`
