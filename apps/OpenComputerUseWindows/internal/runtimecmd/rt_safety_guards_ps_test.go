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

type safetyGuardsPSResult struct {
	FocusedDisablePreflight struct {
		OK    bool     `json:"ok"`
		Focus []string `json:"focus"`
	} `json:"focused_disable_preflight"`
	FocusedDisableDispatch struct {
		OK        bool     `json:"ok"`
		Phase     string   `json:"phase"`
		Delivered string   `json:"delivered"`
		Events    []string `json:"events"`
	} `json:"focused_disable_dispatch"`
	FocusedDefaultPreflight struct {
		OK    bool   `json:"ok"`
		Phase string `json:"phase"`
	} `json:"focused_default_preflight"`
	FocusedDefaultDispatch struct {
		OK     bool     `json:"ok"`
		Phase  string   `json:"phase"`
		Events []string `json:"events"`
	} `json:"focused_default_dispatch"`
	DesktopDisableHit struct {
		OK    bool           `json:"ok"`
		Hit   map[string]any `json:"hit"`
		Error string         `json:"error"`
	} `json:"desktop_disable_hit"`
	DesktopDefaultHit struct {
		OK        bool   `json:"ok"`
		ErrorCode string `json:"errorCode"`
	} `json:"desktop_default_hit"`
}

func TestSafetyGuardsPowerShellDisableBypassesFocusedAndDesktopGates(t *testing.T) {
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
	script := strings.Join(lines[:cut], "\n") + "\n" + safetyGuardsPSFixture
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "safety-guards.ps1")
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
	var results safetyGuardsPSResult
	if err := json.Unmarshal([]byte(text), &results); err != nil {
		t.Fatalf("decode fixture output: %v\n%s", err, string(out))
	}

	if !results.FocusedDisablePreflight.OK || len(results.FocusedDisablePreflight.Focus) != 0 {
		t.Fatalf("disabled focused preflight = %#v, want ok with empty focus", results.FocusedDisablePreflight)
	}
	if !results.FocusedDisableDispatch.OK || results.FocusedDisableDispatch.Phase != "dispatch" ||
		results.FocusedDisableDispatch.Delivered != "delivered" {
		t.Fatalf("disabled focused dispatch = %#v, want delivered", results.FocusedDisableDispatch)
	}
	if len(results.FocusedDisableDispatch.Events) != 2 ||
		results.FocusedDisableDispatch.Events[0] != "k:13:0" || results.FocusedDisableDispatch.Events[1] != "k:13:1" {
		t.Fatalf("disabled focused dispatch events = %#v, want k:13:0,k:13:1", results.FocusedDisableDispatch.Events)
	}
	if results.FocusedDefaultPreflight.OK || results.FocusedDefaultPreflight.Phase != "preflight" {
		t.Fatalf("default focused preflight = %#v, want refusal", results.FocusedDefaultPreflight)
	}
	if results.FocusedDefaultDispatch.OK || len(results.FocusedDefaultDispatch.Events) != 0 {
		t.Fatalf("default focused dispatch = %#v, want refusal with no input", results.FocusedDefaultDispatch)
	}
	if !results.DesktopDisableHit.OK || results.DesktopDisableHit.Hit == nil ||
		results.DesktopDisableHit.Hit["windowId"] != float64(100) {
		t.Fatalf("disabled desktop hit = %#v, want ok hit window 100", results.DesktopDisableHit)
	}
	if results.DesktopDefaultHit.OK || results.DesktopDefaultHit.ErrorCode == "" {
		t.Fatalf("default desktop hit = %#v, want guarded refusal", results.DesktopDefaultHit)
	}
}

const safetyGuardsPSFixture = `
$script:Events = New-Object System.Collections.Generic.List[string]
function Test-DesktopMouseDisabled { return $true }
function Test-DefaultInputDesktopAvailable { return $true }
function Get-FocusedInputContext($operation, [int]$ownPid, [int]$runtimePid) { return $null }
function Test-FocusedInputStable($operation, [int]$ownPid, [int]$runtimePid, $expectedFocus) { return $false }
function Test-VirtualKeyDown([int]$virtualKey) { return $true }
function Send-FocusedVirtualKeyEvent([int]$virtualKey, [bool]$up) {
    $script:Events.Add(("k:{0}:{1}" -f $virtualKey, [int]$up))
}
function Send-FocusedUnicodeKeyEvent([int]$charCode, [bool]$up) {
    $script:Events.Add(("u:{0}:{1}" -f $charCode, [int]$up))
}
function New-SafetyFocusedOp([bool]$disable, [string]$phase) {
    return [pscustomobject]@{
        tool = "realtime_focused_input"
        window_id = [long]100
        expected_pid = [int]4242
        action_type = "press_key"
        key = "enter"
        text = ""
        expected_window_class = "Notepad"
        expected_process_name = "notepad"
        expected_bounds = [pscustomobject]@{ x = 0; y = 0; width = 400; height = 300 }
        phase = $phase
        expected_focus = @()
        runtime_pid = [int]99999
        disable_safety_guards = $disable
    }
}
function Get-SafetyFocusedOp($op) {
    $script:Events.Clear()
    $r = Invoke-RealtimeFocusedInput $op
    return [pscustomobject]@{
        ok = [bool]$r.ok
        phase = [string]$r.phase
        delivered = [string]$r.delivered
        error = [string]$r.error
        focus = [string[]]@($r.focus | Where-Object { $null -ne $_ })
        events = [string[]]$script:Events.ToArray()
    }
}
$focusedDisablePre = Get-SafetyFocusedOp (New-SafetyFocusedOp $true "preflight")
$focusedDisableDispatch = Get-SafetyFocusedOp (New-SafetyFocusedOp $true "dispatch")
$focusedDefaultPre = Get-SafetyFocusedOp (New-SafetyFocusedOp $false "preflight")
$focusedDefaultDispatch = Get-SafetyFocusedOp (New-SafetyFocusedOp $false "dispatch")

# Desktop hit info mocks: every safety rejection would trigger unless disabled.
function Get-VirtualScreenFrame { return (New-Frame 0 0 1920 1080) }
function Test-DesktopPointOnMonitor([int]$x, [int]$y) { return $false }
function Get-DesktopRootWindowAtPoint([int]$x, [int]$y) { return [IntPtr]100 }
function Test-DesktopWindowCloaked([IntPtr]$hwnd) { return $true }
function Test-DesktopStopOverlayWindow($window) { return $true }
function Get-DesktopTopLevelWindows {
    return @([pscustomobject]@{
        Handle = [IntPtr]100
        ProcessId = [uint32]4242
        ClassName = "Notepad"
        Title = "Mock"
        Enabled = $false
        Hosted = $false
        ExStyle = [uint32]0
    })
}
function Get-WindowRectFrame([IntPtr]$hwnd) { return (New-Frame 100 100 400 300) }
function Get-ProcessNameById([int]$processId) { return "notepad" }
function Get-DesktopForegroundRootId { return [long]100 }
function New-DesktopOperation([bool]$disable) {
    return [pscustomobject]@{
        x = [int]150
        y = [int]150
        runtime_pid = [int]99999
        disable_safety_guards = $disable
        expected = [pscustomobject]@{
            virtualScreen = [pscustomobject]@{ x = 999; y = 999; width = 1; height = 1 }
            foregroundWindowId = [long]999
            hit = [pscustomobject]@{
                windowId = [long]999
                pid = [int]999
                processName = "other"
                windowClass = "Other"
                bounds = [pscustomobject]@{ x = 1; y = 1; width = 10; height = 10 }
            }
        }
    }
}
function Get-SafetyDesktopHit([bool]$disable) {
    try {
        $hit = Get-DesktopHitInfo 150 150 (New-DesktopOperation $disable)
        return [pscustomobject]@{ ok = $true; hit = $hit.hit; errorCode = ""; error = "" }
    } catch {
        return [pscustomobject]@{ ok = $false; hit = $null; errorCode = (Get-DesktopErrorCode $_ ""); error = $_.Exception.Message }
    }
}
$desktopDisable = Get-SafetyDesktopHit $true
$desktopDefault = Get-SafetyDesktopHit $false

[pscustomobject]@{
    focused_disable_preflight = $focusedDisablePre
    focused_disable_dispatch = $focusedDisableDispatch
    focused_default_preflight = $focusedDefaultPre
    focused_default_dispatch = $focusedDefaultDispatch
    desktop_disable_hit = $desktopDisable
    desktop_default_hit = $desktopDefault
} | ConvertTo-Json -Depth 8 -Compress
`
