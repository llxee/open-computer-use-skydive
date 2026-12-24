//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
)

// psFocusedInputResponse is the response shape shared by the focused input
// preflight (ok + focus runtime-id strings) and dispatch (standard
// psActionResponse fields plus optional focus).
type psFocusedInputResponse struct {
	OK        bool     `json:"ok"`
	Phase     string   `json:"phase"`
	Delivered string   `json:"delivered"`
	ErrorCode string   `json:"errorCode"`
	Error     string   `json:"error"`
	Focus     []string `json:"focus"`
}

func focusedInputDisabledError() *rtError {
	return newSimpleDomainError("safety/desktop_mouse_disabled", "Desktop input is disabled.")
}

func focusedInputPSFailure(resp *psFocusedInputResponse) *rtError {
	code := ""
	message := ""
	if resp != nil {
		code = strings.TrimSpace(resp.ErrorCode)
		message = strings.TrimSpace(resp.Error)
	}
	lower := strings.ToLower(message)
	if code == "" {
		switch {
		case strings.Contains(lower, "desktop input is disabled"):
			return focusedInputDisabledError()
		case strings.Contains(lower, "desktop input is unavailable"):
			return newSimpleDomainError("safety/secure_desktop", "Desktop input is unavailable on the active desktop")
		case strings.Contains(lower, "password"):
			return newSimpleDomainError("safety/protected_target", "Refusing to act on a password field")
		case strings.Contains(lower, "focused input target changed") || strings.Contains(lower, "could not be verified"):
			return newSimpleDomainError("action/stale_target", "Focused input target changed or could not be verified")
		}
	}
	return mapDesktopPSError(code, message, "action/preflight_failed", "Focused input preflight failed")
}

// focusedInputEligibleWindow mirrors the normal-window gate used by native
// desktop focused input: a listed normal top-level window, enabled, visible
// (not minimized), not hosted and not a shell surface.
func focusedInputEligibleWindow(win rtDesktopWindow) bool {
	if win.WindowID <= 0 || win.PID <= 0 {
		return false
	}
	if strings.TrimSpace(win.ProcessName) == "" || strings.TrimSpace(win.WindowClass) == "" {
		return false
	}
	if win.Bounds.Width <= 0 || win.Bounds.Height <= 0 {
		return false
	}
	if !win.Enabled || win.Minimized || win.Hosted {
		return false
	}
	if win.ShellRole != "window" {
		return false
	}
	switch win.WindowClass {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Progman", "WorkerW",
		"tooltips_class32", "SysShadow", "IME", "MSCTFIME UI", "#32768", "ComboLBox":
		return false
	}
	return true
}

// validateFocusedInputTarget binds the focused keyboard action to the
// desktop snapshot's observed foreground normal window and rechecks that the
// same window is still the fresh foreground with unchanged identity.
func validateFocusedInputTarget(snap *rtSnapshot, fresh *rtDesktopObservation) (rtDesktopWindow, *rtError) {
	if snap == nil || snap.scope != "desktop" || snap.desktop == nil {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Focused input requires a desktop observation snapshot")
	}
	if fresh == nil {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Desktop observation is unavailable")
	}
	observed := snap.desktop.Foreground
	if observed == nil {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Desktop observation has no foreground window")
	}
	if !focusedInputEligibleWindow(*observed) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Foreground window is not an eligible normal window")
	}
	if !focusedRuntimeIDsValid(snap.desktop.Focus) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Focused element could not be verified; observe the desktop again")
	}
	if fresh.Foreground == nil || !focusedInputEligibleWindow(*fresh.Foreground) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Foreground window changed; observe the desktop again")
	}
	if !desktopWindowConsentIdentityEqual(*observed, *fresh.Foreground) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Foreground window changed; observe the desktop again")
	}
	if !focusedRuntimeIDsValid(fresh.Focus) || !focusedRuntimeIDsEqual(snap.desktop.Focus, fresh.Focus) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Focused element changed; observe the desktop again")
	}
	return *observed, nil
}

func focusedRuntimeIDsValid(ids []string) bool {
	if len(ids) == 0 || len(ids) > 64 {
		return false
	}
	for _, id := range ids {
		if id == "" || len(id) > 1024 {
			return false
		}
	}
	return true
}

func focusedRuntimeIDsEqual(a, b []string) bool {
	if !focusedRuntimeIDsValid(a) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// focusedInputIdentity uses the existing element identity kind so the shared
// canonical action digest binds both the observed foreground window and the
// verified focused-element runtime ids.
func focusedInputIdentity(win rtDesktopWindow, focus []string) rtcore.TargetIdentity {
	runtimeID := append([]string(nil), focus...)
	element := rtcore.ElementIdentity{
		Index:       0,
		RuntimeID:   runtimeID,
		ControlType: "focused",
	}
	return rtcore.TargetIdentity{
		Kind:         "element",
		WindowID:     win.WindowID,
		PID:          win.PID,
		WindowBounds: win.Bounds,
		Element:      &element,
	}
}

func focusedInputRequest(win rtDesktopWindow, parsed rtcore.ParsedAction, phase string, expectedFocus []string) map[string]any {
	request := focusedInputRequestWithSafety(win, parsed, phase, expectedFocus, false)
	return request
}

func focusedInputRequestWithSafety(win rtDesktopWindow, parsed rtcore.ParsedAction, phase string, expectedFocus []string, disableSafetyGuards bool) map[string]any {
	request := map[string]any{
		"tool":                  "realtime_focused_input",
		"window_id":             win.WindowID,
		"expected_pid":          int64(win.PID),
		"action_type":           parsed.Type,
		"expected_window_class": win.WindowClass,
		"expected_process_name": win.ProcessName,
		"expected_bounds":       rectToMap(win.Bounds),
		"phase":                 phase,
		"runtime_pid":           os.Getpid(),
	}
	if disableSafetyGuards {
		request["disable_safety_guards"] = true
	}
	switch parsed.Type {
	case "press_key":
		request["key"], _ = parsed.Params["key"].(string)
	case "type_text":
		request["text"], _ = parsed.Params["text"].(string)
	}
	if phase == "dispatch" {
		request["expected_focus"] = append([]string(nil), expectedFocus...)
	}
	return request
}

func preflightFocusedInput(ctx context.Context, win rtDesktopWindow, parsed rtcore.ParsedAction) ([]string, *rtError) {
	return preflightFocusedInputWithSafety(ctx, win, parsed, false)
}

func preflightFocusedInputWithSafety(ctx context.Context, win rtDesktopWindow, parsed rtcore.ParsedAction, disableSafetyGuards bool) ([]string, *rtError) {
	if !disableSafetyGuards && desktopMouseDisabledByEnv() {
		return nil, focusedInputDisabledError()
	}
	raw, err := runPSEngine(ctx, focusedInputRequestWithSafety(win, parsed, "preflight", nil, disableSafetyGuards))
	if err != nil {
		if errorsIsPSEngineUnavailable(err) {
			return nil, newInternalError("Focused input backend is unavailable")
		}
		return nil, newInternalError("Focused input backend failed")
	}
	var resp psFocusedInputResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, newInternalError("Focused input backend returned invalid data")
	}
	if !resp.OK {
		return nil, focusedInputPSFailure(&resp)
	}
	if !disableSafetyGuards && !focusedRuntimeIDsValid(resp.Focus) {
		return nil, newSimpleDomainError("action/stale_target", "Focused element could not be verified")
	}
	return append([]string(nil), resp.Focus...), nil
}

func dispatchFocusedInput(ctx context.Context, win rtDesktopWindow, parsed rtcore.ParsedAction, expectedFocus []string) (*psActionResponse, error) {
	return dispatchFocusedInputWithSafety(ctx, win, parsed, expectedFocus, false)
}

func dispatchFocusedInputWithSafety(ctx context.Context, win rtDesktopWindow, parsed rtcore.ParsedAction, expectedFocus []string, disableSafetyGuards bool) (*psActionResponse, error) {
	raw, err := runPSEngine(ctx, focusedInputRequestWithSafety(win, parsed, "dispatch", expectedFocus, disableSafetyGuards))
	if err != nil {
		return nil, err
	}
	var resp psActionResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, errors.New("focused input backend returned invalid data")
	}
	return &resp, nil
}

func classifyFocusedPreflightError(errText string) (string, *rtError) {
	return classifyFocusedPreflightErrorWithSafety(errText, true)
}

func classifyFocusedPreflightErrorWithSafety(errText string, guardsEnabled bool) (string, *rtError) {
	if !guardsEnabled {
		lower := strings.ToLower(errText)
		switch {
		case strings.Contains(lower, "desktop input is disabled"):
			return "denied", focusedInputDisabledError()
		case strings.Contains(lower, "password"):
			return "error", newSimpleDomainError("action/preflight_failed", "Focused input preflight failed")
		default:
			return "error", newSimpleDomainError("action/preflight_failed", "Focused input preflight failed")
		}
	}
	lower := strings.ToLower(errText)
	switch {
	case strings.Contains(lower, "desktop input is disabled"):
		return "denied", focusedInputDisabledError()
	case strings.Contains(lower, "desktop input is unavailable"):
		return "denied", newSimpleDomainError("safety/secure_desktop", "Desktop input is unavailable on the active desktop")
	case strings.Contains(lower, "focused input target changed") || strings.Contains(lower, "could not be verified"):
		return "error", newSimpleDomainError("action/stale_target", "Focused input target changed or could not be verified")
	default:
		return classifyPreflightError(errText)
	}
}
