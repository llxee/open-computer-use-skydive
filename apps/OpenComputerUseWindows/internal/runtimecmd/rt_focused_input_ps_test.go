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

type focusedInputCaseResult struct {
	Name      string   `json:"name"`
	OK        bool     `json:"ok"`
	Phase     string   `json:"phase"`
	Delivered string   `json:"delivered"`
	ErrorCode string   `json:"errorCode"`
	Error     string   `json:"error"`
	Focus     []string `json:"focus"`
	Events    []string `json:"events"`
}

const (
	focusedInputPreflightError = "The focused input target changed or could not be verified; observe the window again. Nothing was sent."
	focusedInputDispatchError  = "Native focused input failed after dispatch; observe the window again."
)

func TestRealtimeFocusedInputPowerShellBranches(t *testing.T) {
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
	script := strings.Join(lines[:cut], "\n") + "\n" + focusedInputFixture
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "focused-input.ps1")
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
	var results []focusedInputCaseResult
	if err := json.Unmarshal([]byte(text), &results); err != nil {
		t.Fatalf("decode fixture output: %v\n%s", err, string(out))
	}
	byName := make(map[string]focusedInputCaseResult, len(results))
	for _, result := range results {
		byName[result.Name] = result
	}
	require := func(name string) focusedInputCaseResult {
		t.Helper()
		result, ok := byName[name]
		if !ok {
			t.Fatalf("missing focused input case %q", name)
		}
		return result
	}
	expectEvents := func(name string, want []string) {
		t.Helper()
		got := require(name)
		if len(got.Events) != len(want) {
			t.Fatalf("%s events = %#v, want %#v", name, got.Events, want)
		}
		for i := range want {
			if got.Events[i] != want[i] {
				t.Fatalf("%s events = %#v, want %#v", name, got.Events, want)
			}
		}
	}
	expectPreflightFailure := func(name string) {
		t.Helper()
		got := require(name)
		if got.OK || got.Phase != "preflight" || got.Error != focusedInputPreflightError || got.Delivered != "" || len(got.Events) != 0 {
			t.Fatalf("%s = %#v, want preflight failure with no input", name, got)
		}
	}

	for _, name := range []string{"preflight_ok", "preflight_chord_ok", "preflight_chord_spaced_ok"} {
		got := require(name)
		if !got.OK || len(got.Focus) != 2 || got.Focus[0] != "100" || got.Focus[1] != "1" || len(got.Events) != 0 {
			t.Fatalf("%s = %#v", name, got)
		}
	}
	for name, wantEvents := range map[string][]string{
		"dispatch_single_key_ok":                 {"k:13:0", "k:13:1"},
		"dispatch_single_key_focus_after_key_ok": {"k:13:0", "k:13:1"},
		"dispatch_chord_ok":                      {"k:17:0", "k:65:0", "k:65:1", "k:17:1"},
		"dispatch_chord_plus_ok":                 {"k:17:0", "k:187:0", "k:187:1", "k:17:1"},
		"dispatch_chord_focus_after_base_ok":     {"k:17:0", "k:84:0", "k:84:1", "k:17:1"},
		"dispatch_win_chord_focus_after_win_ok":  {"k:91:0", "k:82:0", "k:82:1", "k:91:1"},
		"dispatch_win_q_focus_after_win_ok":      {"k:91:0", "k:81:0", "k:81:1", "k:91:1"},
		"dispatch_win_s_focus_after_win_ok":      {"k:91:0", "k:83:0", "k:83:1", "k:91:1"},
		"dispatch_type_text_ok":                  {"u:65:0", "u:65:1", "u:20013:0", "u:20013:1"},
		"dispatch_type_text_focus_after_last_ok": {"u:97:0", "u:97:1", "u:98:0", "u:98:1"},
	} {
		got := require(name)
		if !got.OK || got.Phase != "dispatch" || got.Delivered != "delivered" || got.Error != "" {
			t.Fatalf("%s = %#v", name, got)
		}
		expectEvents(name, wantEvents)
	}
	winTab := require("dispatch_win_tab_focus_after_win_fail")
	if winTab.OK || winTab.Phase != "dispatch" || winTab.Error != focusedInputDispatchError || winTab.Delivered != "" {
		t.Fatalf("dispatch_win_tab_focus_after_win_fail = %#v, want dispatch failure after focus change", winTab)
	}
	expectEvents("dispatch_win_tab_focus_after_win_fail", []string{"k:91:0", "k:91:1"})
	for _, name := range []string{"dispatch_win_e_focus_after_win_fail", "dispatch_win_d_focus_after_win_fail"} {
		got := require(name)
		if got.OK || got.Phase != "dispatch" || got.Error != focusedInputDispatchError || got.Delivered != "" {
			t.Fatalf("%s = %#v, want dispatch failure after focus change", name, got)
		}
		expectEvents(name, []string{"k:91:0", "k:91:1"})
	}
	kill := require("kill_switch")
	if kill.OK || kill.Phase != "preflight" || kill.Error != "Desktop input is disabled." || len(kill.Events) != 0 {
		t.Fatalf("kill_switch = %#v", kill)
	}
	secure := require("secure_desktop")
	if secure.OK || secure.Phase != "preflight" || secure.Error != "Desktop input is unavailable on the active desktop." || len(secure.Events) != 0 {
		t.Fatalf("secure_desktop = %#v", secure)
	}
	for _, name := range []string{
		"dispatch_missing_expected_focus", "dispatch_focus_mismatch", "invalid_action", "invalid_phase",
		"key_already_down", "modifier_already_down", "wrong_pid", "wrong_class", "wrong_process",
		"wrong_bounds", "not_foreground", "missing_window", "hosted_window", "shell_window",
		"toolwindow_window", "cloaked_window", "minimized_window", "disabled_window",
		"elevated_integrity", "unknown_integrity", "self_pid", "runtime_pid", "focus_hwnd_missing",
		"focus_hwnd_wrong_root", "focus_uia_missing", "focus_uia_wrong_pid", "focus_uia_no_focus",
		"focus_uia_password", "focus_uia_empty_id", "focus_uia_native_wrong_root",
	} {
		expectPreflightFailure(name)
	}
	for _, tc := range []struct {
		name string
		want string
	}{
		{"bare_win_rejected", "win+r"},
		{"invalid_key", "Unsupported key"},
		{"invalid_chord", "Duplicate key chord modifier"},
		{"missing_key", "params.key"},
		{"missing_text", "params.text"},
	} {
		got := require(tc.name)
		if got.OK || got.Phase != "preflight" || got.ErrorCode != "action/invalid_target" ||
			!strings.Contains(got.Error, tc.want) || len(got.Events) != 0 {
			t.Fatalf("%s = %#v, want invalid_target containing %q and no input", tc.name, got, tc.want)
		}
	}
	for name, wantEvents := range map[string][]string{
		"dispatch_chord_focus_between_keys_fail": {"k:17:0", "k:17:1"},
		"dispatch_text_focus_drift":              {"u:97:0", "u:97:1"},
		"dispatch_key_send_fail":                 {"k:17:0", "k:65:0", "k:17:1"},
		"dispatch_text_send_fail":                {"u:97:0", "u:97:1"},
	} {
		got := require(name)
		if got.OK || got.Phase != "dispatch" || got.Error != focusedInputDispatchError || got.Delivered != "" {
			t.Fatalf("%s = %#v", name, got)
		}
		expectEvents(name, wantEvents)
	}

	// Exercise the real one-shot operation dispatch while the desktop input
	// kill switch is set, so no GUI/input path is reachable.
	oneShotPath := filepath.Join(dir, "one-shot-op.json")
	oneShotJSON := `{"tool":"realtime_focused_input","window_id":0,"expected_pid":0,"action_type":"press_key","key":"","text":"","expected_window_class":"","expected_process_name":"","expected_bounds":{"x":0,"y":0,"width":0,"height":0},"phase":"preflight","expected_focus":[]}`
	if err := os.WriteFile(oneShotPath, []byte(oneShotJSON), 0o600); err != nil {
		t.Fatalf("write one-shot operation: %v", err)
	}
	var env []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(entry), "OPEN_COMPUTER_USE_DESKTOP_MOUSE=") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "OPEN_COMPUTER_USE_DESKTOP_MOUSE=0")
	oneShot := exec.Command(powershell, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", runtimePath, "-OperationPath", oneShotPath)
	oneShot.Env = env
	oneOut, err := oneShot.CombinedOutput()
	if err != nil {
		t.Fatalf("one-shot focused input dispatch failed: %v\n%s", err, string(oneOut))
	}
	oneText := strings.TrimSpace(strings.TrimPrefix(string(oneOut), "\uFEFF"))
	if idx := strings.LastIndex(oneText, "{"); idx >= 0 {
		oneText = oneText[idx:]
	}
	var oneResult map[string]any
	if err := json.Unmarshal([]byte(oneText), &oneResult); err != nil {
		t.Fatalf("decode one-shot response: %v\n%s", err, string(oneOut))
	}
	if oneResult["ok"] != false || oneResult["phase"] != "preflight" || oneResult["error"] != "Desktop input is disabled." {
		t.Fatalf("one-shot kill switch response = %#v", oneResult)
	}
}

const focusedInputFixture = `
$script:MockDisabled = $false
$script:MockSecureDesktopOk = $true
$script:MockWindows = @()
$script:MockMinimized = $false
$script:MockCloaked = $false
$script:MockForegroundRoot = 100
$script:MockIntegrity = @{}
$script:MockFocusedHwnd = [IntPtr]100
$script:MockFocusedElement = $null
$script:MockHeldKeys = @{}
$script:MockEvents = @()
$script:MockEventCount = 0
$script:MockFailOnEvent = -1
$script:MockFocusChangeAfterEvent = 0
$script:MockChangedFocus = $null

function Test-DesktopMouseDisabled { return [bool]$script:MockDisabled }
function Test-DefaultInputDesktopAvailable { return [bool]$script:MockSecureDesktopOk }
function Get-DesktopTopLevelWindows { return @($script:MockWindows) }
function Get-ProcessNameById([int]$processId) {
    if ($processId -eq 4242) { return "notepad" }
    return "mockapp"
}
function Get-WindowRectFrame([IntPtr]$hwnd) { return (New-Frame 100 100 400 300) }
function Test-DesktopWindowMinimized([IntPtr]$hwnd) { return [bool]$script:MockMinimized }
function Test-DesktopWindowCloaked([IntPtr]$hwnd) { return [bool]$script:MockCloaked }
function Get-DesktopForegroundRootId { return [long]$script:MockForegroundRoot }
function Get-ProcessIntegrityLevel([int]$processId) {
    if ($script:MockIntegrity.ContainsKey($processId)) { return [int]$script:MockIntegrity[$processId] }
    return 0x2000
}
function Get-DesktopFocusedWindow([IntPtr]$hwnd) { return [IntPtr]$script:MockFocusedHwnd }
function Get-WindowRootHandle([IntPtr]$hwnd) { return [IntPtr]$hwnd }
function Get-RealtimeFocusedAutomationElement { return $script:MockFocusedElement }
function Test-VirtualKeyDown([int]$virtualKey) { return [bool]$script:MockHeldKeys.ContainsKey([int]$virtualKey) }

function Invoke-MockFocusedInputEvent([string]$eventName) {
    $script:MockEventCount++
    $script:MockEvents += $eventName
    if ($script:MockFailOnEvent -eq $script:MockEventCount) { throw "mock input failure" }
    if ($script:MockFocusChangeAfterEvent -gt 0 -and $script:MockEventCount -ge $script:MockFocusChangeAfterEvent) {
        $script:MockFocusedElement = $script:MockChangedFocus
    }
}
function Send-FocusedVirtualKeyEvent([int]$virtualKey, [bool]$up) {
    Invoke-MockFocusedInputEvent ("k:{0}:{1}" -f $virtualKey, [int]$up)
}
function Send-FocusedUnicodeKeyEvent([int]$charCode, [bool]$up) {
    Invoke-MockFocusedInputEvent ("u:{0}:{1}" -f $charCode, [int]$up)
}

function New-MockFocusWindow([long]$id, [int]$processId, [string]$cls, [string]$title, [bool]$enabled = $true, [bool]$hosted = $false, [uint32]$exStyle = 0) {
    return [pscustomobject]@{
        Handle = [IntPtr]$id
        ProcessId = [uint32]$processId
        ClassName = $cls
        Title = $title
        Enabled = $enabled
        Hosted = $hosted
        ExStyle = $exStyle
        Owner = [IntPtr]::Zero
        Style = [uint32]0
    }
}
function New-MockFocusedElement([int]$processId, [int[]]$runtimeId, [bool]$hasFocus = $true, [bool]$isPassword = $false, [long]$nativeHwnd = 0) {
    $obj = [pscustomobject]@{
        Current = [pscustomobject]@{
            ProcessId = [uint32]$processId
            HasKeyboardFocus = $hasFocus
            IsPassword = $isPassword
            NativeWindowHandle = [long]$nativeHwnd
        }
        MockRuntimeId = @($runtimeId)
    }
    $obj | Add-Member -MemberType ScriptMethod -Name GetRuntimeId -Value { return @($this.MockRuntimeId) }
    return $obj
}
function New-FocusedInputOp {
    param(
        [string]$actionType = "press_key",
        [string]$key = "Enter",
        [string]$text = "",
        [string]$phase = "preflight",
        $expectedFocus = $null,
        [int]$expectedPid = 4242,
        [long]$windowId = 100,
        [string]$windowClass = "Notepad",
        [string]$processName = "notepad",
        $bounds = $null,
        [int]$runtimeProcessId = 99999
    )
    if ($null -eq $bounds) { $bounds = [pscustomobject]@{ x = 100; y = 100; width = 400; height = 300 } }
    return [pscustomobject]@{
        tool = "realtime_focused_input"
        window_id = [long]$windowId
        expected_pid = [int]$expectedPid
        action_type = $actionType
        key = $key
        text = $text
        expected_window_class = $windowClass
        expected_process_name = $processName
        expected_bounds = $bounds
        phase = $phase
        expected_focus = $expectedFocus
        runtime_pid = [int]$runtimeProcessId
    }
}
function Set-MockFocusedBaseState {
    $script:MockDisabled = $false
    $script:MockSecureDesktopOk = $true
    $script:MockMinimized = $false
    $script:MockCloaked = $false
    $script:MockForegroundRoot = 100
    $script:MockWindows = @(New-MockFocusWindow 100 4242 "Notepad" "Mock Title" $true $false 0)
    $script:MockIntegrity = @{ 4242 = 0x2000 }
    $script:MockIntegrity[[int]$PID] = 0x2000
    $script:MockFocusedHwnd = [IntPtr]100
    $script:MockFocusedElement = New-MockFocusedElement 4242 @(100, 1) $true $false 0
    $script:MockHeldKeys = @{}
    $script:MockEvents = @()
    $script:MockEventCount = 0
    $script:MockFailOnEvent = -1
    $script:MockFocusChangeAfterEvent = 0
    $script:MockChangedFocus = New-MockFocusedElement 4242 @(100, 2) $true $false 0
}
function Invoke-FocusedInputCase([string]$name, [scriptblock]$setup, $operation) {
    Set-MockFocusedBaseState
    if ($null -ne $setup) { & $setup }
    $res = Invoke-RealtimeFocusedInput $operation
    $focusOut = @()
    if ($null -ne $res.PSObject.Properties['focus'] -and $null -ne $res.focus) {
        foreach ($part in @($res.focus)) { $focusOut += [string]$part }
    }
    return [ordered]@{
        name = $name
        ok = [bool]$res.ok
        phase = [string]$res.phase
        delivered = [string]$res.delivered
        errorCode = [string]$res.errorCode
        error = [string]$res.error
        focus = @($focusOut)
        events = @($script:MockEvents)
    }
}

$expectedFocus = @("100", "1")
$results = @()
$results += Invoke-FocusedInputCase "preflight_ok" $null (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "preflight_chord_ok" $null (New-FocusedInputOp -key "ctrl+a")
$results += Invoke-FocusedInputCase "preflight_chord_spaced_ok" $null (New-FocusedInputOp -key " ctrl + a ")
$results += Invoke-FocusedInputCase "dispatch_single_key_ok" $null (New-FocusedInputOp -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_single_key_focus_after_key_ok" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_chord_ok" $null (New-FocusedInputOp -key "ctrl+a" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_chord_plus_ok" $null (New-FocusedInputOp -key "ctrl+plus" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_chord_focus_after_base_ok" { $script:MockFocusChangeAfterEvent = 2 } (New-FocusedInputOp -key "ctrl+t" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_win_chord_focus_after_win_ok" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "win+r" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_win_q_focus_after_win_ok" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "win+q" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_win_s_focus_after_win_ok" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "win+s" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_win_tab_focus_after_win_fail" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "win+tab" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_win_e_focus_after_win_fail" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "win+e" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_win_d_focus_after_win_fail" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "win+d" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_type_text_ok" $null (New-FocusedInputOp -actionType "type_text" -text "A中" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_type_text_focus_after_last_ok" { $script:MockFocusChangeAfterEvent = 4 } (New-FocusedInputOp -actionType "type_text" -text "ab" -phase "dispatch" -expectedFocus $expectedFocus)

$results += Invoke-FocusedInputCase "kill_switch" { $script:MockDisabled = $true } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "secure_desktop" { $script:MockSecureDesktopOk = $false } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "dispatch_missing_expected_focus" $null (New-FocusedInputOp -phase "dispatch")
$results += Invoke-FocusedInputCase "dispatch_focus_mismatch" $null (New-FocusedInputOp -phase "dispatch" -expectedFocus @("100", "2"))
$results += Invoke-FocusedInputCase "invalid_action" $null (New-FocusedInputOp -actionType "click")
$results += Invoke-FocusedInputCase "invalid_phase" $null (New-FocusedInputOp -phase "other")
$results += Invoke-FocusedInputCase "invalid_key" $null (New-FocusedInputOp -key "ctrl+nope")
$results += Invoke-FocusedInputCase "invalid_chord" $null (New-FocusedInputOp -key "ctrl+ctrl+a")
$results += Invoke-FocusedInputCase "bare_win_rejected" $null (New-FocusedInputOp -key "win")
$results += Invoke-FocusedInputCase "missing_key" $null (New-FocusedInputOp -key "")
$results += Invoke-FocusedInputCase "missing_text" $null (New-FocusedInputOp -actionType "type_text" -text "")
$results += Invoke-FocusedInputCase "key_already_down" { $script:MockHeldKeys[13] = $true } (New-FocusedInputOp -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "modifier_already_down" { $script:MockHeldKeys[17] = $true } (New-FocusedInputOp -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "wrong_pid" $null (New-FocusedInputOp -expectedPid 5252)
$results += Invoke-FocusedInputCase "wrong_class" $null (New-FocusedInputOp -windowClass "Other")
$results += Invoke-FocusedInputCase "wrong_process" $null (New-FocusedInputOp -processName "other")
$results += Invoke-FocusedInputCase "wrong_bounds" $null (New-FocusedInputOp -bounds ([pscustomobject]@{ x = 100; y = 100; width = 401; height = 300 }))
$results += Invoke-FocusedInputCase "not_foreground" { $script:MockForegroundRoot = 200 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "missing_window" { $script:MockWindows = @() } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "hosted_window" { $script:MockWindows[0].Hosted = $true } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "shell_window" { $script:MockWindows[0].ClassName = "Shell_TrayWnd" } (New-FocusedInputOp -windowClass "Shell_TrayWnd")
$results += Invoke-FocusedInputCase "toolwindow_window" { $script:MockWindows[0].ExStyle = 0x80 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "cloaked_window" { $script:MockCloaked = $true } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "minimized_window" { $script:MockMinimized = $true } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "disabled_window" { $script:MockWindows[0].Enabled = $false } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "elevated_integrity" { $script:MockIntegrity[4242] = 0x3000 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "unknown_integrity" { $script:MockIntegrity[4242] = -1 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "self_pid" $null (New-FocusedInputOp -expectedPid ([int]$PID))
$results += Invoke-FocusedInputCase "runtime_pid" $null (New-FocusedInputOp -runtimeProcessId 4242)
$results += Invoke-FocusedInputCase "focus_hwnd_missing" { $script:MockFocusedHwnd = [IntPtr]::Zero } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_hwnd_wrong_root" { $script:MockFocusedHwnd = [IntPtr]200 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_uia_missing" { $script:MockFocusedElement = $null } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_uia_wrong_pid" { $script:MockFocusedElement = New-MockFocusedElement 5252 @(100, 1) $true $false 0 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_uia_no_focus" { $script:MockFocusedElement = New-MockFocusedElement 4242 @(100, 1) $false $false 0 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_uia_password" { $script:MockFocusedElement = New-MockFocusedElement 4242 @(100, 1) $true $true 0 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_uia_empty_id" { $script:MockFocusedElement = New-MockFocusedElement 4242 @() $true $false 0 } (New-FocusedInputOp)
$results += Invoke-FocusedInputCase "focus_uia_native_wrong_root" { $script:MockFocusedElement = New-MockFocusedElement 4242 @(100, 1) $true $false 200 } (New-FocusedInputOp)

$results += Invoke-FocusedInputCase "dispatch_chord_focus_between_keys_fail" { $script:MockFocusChangeAfterEvent = 1 } (New-FocusedInputOp -key "ctrl+t" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_text_focus_drift" { $script:MockFocusChangeAfterEvent = 2 } (New-FocusedInputOp -actionType "type_text" -text "ab" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_key_send_fail" { $script:MockFailOnEvent = 2 } (New-FocusedInputOp -key "ctrl+a" -phase "dispatch" -expectedFocus $expectedFocus)
$results += Invoke-FocusedInputCase "dispatch_text_send_fail" { $script:MockFailOnEvent = 1 } (New-FocusedInputOp -actionType "type_text" -text "ab" -phase "dispatch" -expectedFocus $expectedFocus)

$results | ConvertTo-Json -Depth 12 -Compress
`
