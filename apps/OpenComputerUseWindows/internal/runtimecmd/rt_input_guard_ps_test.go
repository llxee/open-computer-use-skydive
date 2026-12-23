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

type guardCase struct {
	Name   string          `json:"name"`
	Result json.RawMessage `json:"result"`
}

type guardWindow struct {
	WindowID    int64          `json:"windowId"`
	PID         int            `json:"pid"`
	ProcessName string         `json:"processName"`
	WindowTitle string         `json:"windowTitle"`
	WindowClass string         `json:"windowClass"`
	Bounds      map[string]any `json:"bounds"`
	Foreground  bool           `json:"foreground"`
	ShellRole   string         `json:"shellRole"`
}

type guardDesktop struct {
	VirtualScreen    map[string]any `json:"virtualScreen"`
	ForegroundWindow *guardWindow   `json:"foregroundWindow"`
	Windows          []guardWindow  `json:"windows"`
	Focus            []string       `json:"focus"`
	Elements         []any          `json:"elements"`
}

type guardResponse struct {
	OK        bool          `json:"ok"`
	ErrorCode string        `json:"errorCode"`
	Error     string        `json:"error"`
	Desktop   *guardDesktop `json:"desktop"`
}

func TestRealtimeInputGuardPowerShell(t *testing.T) {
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
	script := strings.Join(lines[:cut], "\n") + "\n" + inputGuardFixture
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "input-guard.ps1")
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
	text := strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF"))
	if !strings.HasPrefix(text, "[") {
		if idx := strings.Index(text, "["); idx >= 0 {
			text = text[idx:]
		}
	}
	var cases []guardCase
	if err := json.Unmarshal([]byte(text), &cases); err != nil {
		t.Fatalf("decode guard fixture: %v\n%s", err, string(out))
	}
	byName := make(map[string]json.RawMessage, len(cases))
	for _, c := range cases {
		byName[c.Name] = c.Result
	}
	decode := func(name string) guardResponse {
		t.Helper()
		raw, ok := byName[name]
		if !ok {
			t.Fatalf("missing guard case %q", name)
		}
		var resp guardResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode case %q: %v (%s)", name, err, string(raw))
		}
		return resp
	}
	rawDesktop := func(name string) map[string]json.RawMessage {
		t.Helper()
		raw, ok := byName[name]
		if !ok {
			t.Fatalf("missing guard case %q", name)
		}
		var outer struct {
			Desktop map[string]json.RawMessage `json:"desktop"`
		}
		if err := json.Unmarshal(raw, &outer); err != nil {
			t.Fatalf("decode case %q desktop: %v", name, err)
		}
		return outer.Desktop
	}

	success := decode("success")
	if !success.OK || success.Desktop == nil {
		t.Fatalf("success response = %#v", success)
	}
	keys := rawDesktop("success")
	if len(keys) != 5 {
		t.Fatalf("guard desktop keys = %d, want only virtualScreen/foregroundWindow/windows/focus/elements: %#v", len(keys), keys)
	}
	for _, forbidden := range []string{"taskbar", "startMenu", "desktopShell", "truncated", "limitations", "desktop"} {
		if _, ok := keys[forbidden]; ok {
			t.Fatalf("guard desktop unexpectedly contains %q", forbidden)
		}
	}
	for _, required := range []string{"virtualScreen", "foregroundWindow", "windows", "focus", "elements"} {
		if _, ok := keys[required]; !ok {
			t.Fatalf("guard desktop missing %q", required)
		}
	}
	if success.Desktop.ForegroundWindow == nil || success.Desktop.ForegroundWindow.WindowID != 100 ||
		success.Desktop.ForegroundWindow.PID != 4242 || success.Desktop.ForegroundWindow.WindowTitle != "Mock Title" ||
		success.Desktop.ForegroundWindow.WindowClass != "Notepad" {
		t.Fatalf("foregroundWindow = %#v", success.Desktop.ForegroundWindow)
	}
	if len(success.Desktop.Windows) != 2 || success.Desktop.Windows[0].WindowID != 100 || success.Desktop.Windows[1].WindowID != 200 {
		t.Fatalf("windows = %#v", success.Desktop.Windows)
	}
	if success.Desktop.Windows[0].WindowTitle != "Mock Title" || success.Desktop.Windows[1].WindowTitle != "Tray Title" {
		t.Fatalf("internal titles not preserved: %#v", success.Desktop.Windows)
	}
	if success.Desktop.Windows[1].PID != 500 || success.Desktop.Windows[1].ShellRole != "taskbar" || success.Desktop.Windows[1].ProcessName != "explorer" {
		t.Fatalf("taskbar metadata = %#v", success.Desktop.Windows[1])
	}
	if len(success.Desktop.Focus) != 2 || success.Desktop.Focus[0] != "100" || success.Desktop.Focus[1] != "1" {
		t.Fatalf("focus = %#v", success.Desktop.Focus)
	}
	if success.Desktop.Elements == nil || len(success.Desktop.Elements) != 0 {
		t.Fatalf("elements = %#v, want empty array", success.Desktop.Elements)
	}
	if success.Desktop.VirtualScreen["width"] != float64(1920) || success.Desktop.VirtualScreen["height"] != float64(1080) {
		t.Fatalf("virtualScreen = %#v", success.Desktop.VirtualScreen)
	}

	for _, name := range []string{"focus_password", "focus_no_focus", "focus_wrong_pid", "focus_missing", "focus_throws", "focus_empty_id"} {
		resp := decode(name)
		if !resp.OK || resp.Desktop == nil || len(resp.Desktop.Focus) != 0 {
			t.Fatalf("%s focus = %#v, want empty focus marker", name, resp)
		}
		if len(resp.Desktop.Windows) != 2 {
			t.Fatalf("%s windows = %#v", name, resp.Desktop.Windows)
		}
	}
	noForeground := decode("no_foreground")
	if !noForeground.OK || noForeground.Desktop == nil || noForeground.Desktop.ForegroundWindow != nil ||
		len(noForeground.Desktop.Focus) != 0 || len(noForeground.Desktop.Windows) != 2 {
		t.Fatalf("no_foreground = %#v", noForeground)
	}
	secure := decode("secure_desktop")
	if secure.OK || secure.ErrorCode != "safety/secure_desktop" || !strings.Contains(secure.Error, "secure desktop") {
		t.Fatalf("secure_desktop = %#v", secure)
	}
	noScreen := decode("no_virtual_screen")
	if noScreen.OK || noScreen.ErrorCode != "action/target_not_found" || !strings.Contains(noScreen.Error, "Virtual screen") {
		t.Fatalf("no_virtual_screen = %#v", noScreen)
	}
}

const inputGuardFixture = `
$script:MockSecureOk = $true
$script:MockVirtualScreen = $null
$script:MockForeground = 100
$script:MockCloaked = @{}
$script:MockFocus = $null
$script:MockFocusThrows = $false
$script:MockWindows = @()

function Test-DefaultInputDesktopAvailable { return [bool]$script:MockSecureOk }
function Get-VirtualScreenFrame { return $script:MockVirtualScreen }
function Get-DesktopForegroundRootId { return [long]$script:MockForeground }
function Get-DesktopTopLevelWindows { return @($script:MockWindows) }
function Test-DesktopWindowCloaked([IntPtr]$hwnd) { return [bool]$script:MockCloaked.ContainsKey([long]$hwnd) }
function Get-WindowRectFrame([IntPtr]$hwnd) { return (New-Frame 100 100 400 300) }
function Get-ProcessNameById([int]$processId) {
    if ($processId -eq 4242) { return "notepad" }
    if ($processId -eq 500) { return "explorer" }
    return "mockapp"
}
function Get-RealtimeFocusedAutomationElement {
    if ($script:MockFocusThrows) { throw "focus lookup failed" }
    return $script:MockFocus
}
function Get-DesktopShellObservation { throw "shell observation must not run" }
function Render-Tree { throw "UIA tree traversal must not run" }
function Get-DesktopAutomationRoot { throw "UIA root lookup must not run" }

function New-GuardWindow([long]$id, [int]$processId, [string]$cls, [string]$title) {
    return [pscustomobject]@{
        Handle = [IntPtr]$id
        ProcessId = [uint32]$processId
        ClassName = $cls
        Title = $title
        Enabled = $true
        Hosted = $false
        ExStyle = [uint32]0
        Owner = [IntPtr]::Zero
        Style = [uint32]0
    }
}
function New-GuardElement([int]$processId, [int[]]$runtimeId, [bool]$hasFocus, [bool]$isPassword) {
    $obj = [pscustomobject]@{
        Current = [pscustomobject]@{
            ProcessId = [uint32]$processId
            HasKeyboardFocus = $hasFocus
            IsPassword = $isPassword
        }
        MockRuntimeId = @($runtimeId)
    }
    $obj | Add-Member -MemberType ScriptMethod -Name GetRuntimeId -Value { return @($this.MockRuntimeId) }
    return $obj
}
function Set-GuardBaseState {
    $script:MockSecureOk = $true
    $script:MockVirtualScreen = New-Frame 0 0 1920 1080
    $script:MockForeground = 100
    $script:MockCloaked = @{}
    $script:MockCloaked[[long]300] = $true
    $script:MockFocus = New-GuardElement 4242 @(100, 1) $true $false
    $script:MockFocusThrows = $false
    $script:MockWindows = @(
        (New-GuardWindow 100 4242 "Notepad" "Mock Title"),
        (New-GuardWindow 200 500 "Shell_TrayWnd" "Tray Title"),
        (New-GuardWindow 300 555 "Other" "Hidden Title"),
        (New-GuardWindow 400 99999 "Runtime" "Runtime Title")
    )
}
function Invoke-GuardCase([string]$name, [scriptblock]$setup) {
    Set-GuardBaseState
    if ($null -ne $setup) { & $setup }
    $op = [pscustomobject]@{ tool = "realtime_input_guard"; runtime_pid = 99999 }
    return [ordered]@{ name = $name; result = (Get-RealtimeInputGuard $op) }
}

$results = @()
$results += Invoke-GuardCase "success" $null
$results += Invoke-GuardCase "focus_password" { $script:MockFocus = New-GuardElement 4242 @(100, 1) $true $true }
$results += Invoke-GuardCase "focus_no_focus" { $script:MockFocus = New-GuardElement 4242 @(100, 1) $false $false }
$results += Invoke-GuardCase "focus_wrong_pid" { $script:MockFocus = New-GuardElement 5252 @(100, 1) $true $false }
$results += Invoke-GuardCase "focus_missing" { $script:MockFocus = $null }
$results += Invoke-GuardCase "focus_throws" { $script:MockFocusThrows = $true }
$results += Invoke-GuardCase "focus_empty_id" { $script:MockFocus = New-GuardElement 4242 @() $true $false }
$results += Invoke-GuardCase "no_foreground" { $script:MockForeground = 999 }
$results += Invoke-GuardCase "secure_desktop" { $script:MockSecureOk = $false }
$results += Invoke-GuardCase "no_virtual_screen" { $script:MockVirtualScreen = $null }

$results | ConvertTo-Json -Depth 12 -Compress
`
