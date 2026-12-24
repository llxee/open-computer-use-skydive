//go:build windows

package runtimecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
)

const (
	desktopMaxWindows   = 128
	desktopMaxElements  = 512
	desktopNameRunes    = 120
	desktopTitleRunes   = 200
	desktopClassRunes   = 128
	desktopPSSafeWindow = 40
	desktopCapWindows   = 40
	desktopCapElements  = 120
)

type psDesktopFlags struct {
	Present   bool    `json:"present"`
	Visible   bool    `json:"visible"`
	WindowIDs []int64 `json:"windowIds"`
}

type psDesktopWindow struct {
	WindowID    int64           `json:"windowId"`
	PID         int             `json:"pid"`
	ProcessName string          `json:"processName"`
	WindowTitle string          `json:"windowTitle"`
	WindowClass string          `json:"windowClass"`
	Bounds      *rtObservedRect `json:"bounds"`
	Enabled     bool            `json:"enabled"`
	Hosted      bool            `json:"hosted"`
	Minimized   bool            `json:"minimized"`
	Foreground  bool            `json:"foreground"`
	HasTaskbar  bool            `json:"hasTaskbar"`
	ShellRole   string          `json:"shellRole"`
}

type psDesktopElement struct {
	Index        int             `json:"index"`
	WindowID     int64           `json:"windowId"`
	RuntimeID    []string        `json:"runtimeId"`
	ControlType  string          `json:"controlType"`
	AutomationID string          `json:"automationId"`
	NameDigest   string          `json:"nameDigest"`
	Name         string          `json:"name"`
	Actions      []string        `json:"actions"`
	Frame        *rtObservedRect `json:"frame"`
}

type psDesktopObservation struct {
	Focus            []string           `json:"focus"`
	VirtualScreen    *rtObservedRect    `json:"virtualScreen"`
	ForegroundWindow *psDesktopWindow   `json:"foregroundWindow"`
	Windows          []psDesktopWindow  `json:"windows"`
	Taskbar          *psDesktopFlags    `json:"taskbar"`
	StartMenu        *psDesktopFlags    `json:"startMenu"`
	Desktop          *psDesktopFlags    `json:"desktop"`
	Elements         []psDesktopElement `json:"elements"`
	Truncated        bool               `json:"truncated"`
	Limitations      []string           `json:"limitations"`
}

type psDesktopObserveResponse struct {
	OK        bool                  `json:"ok"`
	ErrorCode string                `json:"errorCode"`
	Error     string                `json:"error"`
	Desktop   *psDesktopObservation `json:"desktop"`
}

type rtDesktopWindow struct {
	WindowID    int64
	PID         int
	ProcessName string
	WindowTitle string
	WindowClass string
	Bounds      rtcore.Rect
	Enabled     bool
	Hosted      bool
	Minimized   bool
	Foreground  bool
	HasTaskbar  bool
	ShellRole   string
}

type rtDesktopElement struct {
	Index        int
	WindowID     int64
	RuntimeID    []string
	ControlType  string
	AutomationID string
	NameDigest   string
	Name         string
	Actions      []string
	Frame        rtcore.Rect
}

type rtDesktopObservation struct {
	Focus             []string // private keyboard recipient; never included in observe replies
	VirtualScreen     rtcore.Rect
	Foreground        *rtDesktopWindow
	Windows           []rtDesktopWindow
	TaskbarPresent    bool
	TaskbarWindowIDs  []int64
	StartMenuVisible  bool
	StartMenuWindowID []int64
	DesktopPresent    bool
	DesktopWindowIDs  []int64
	Elements          []rtDesktopElement
	Truncated         bool
	Limitations       []string
}

type psDesktopPreflightWindow struct {
	WindowID    int64           `json:"windowId"`
	PID         int             `json:"pid"`
	ProcessName string          `json:"processName"`
	WindowTitle string          `json:"windowTitle"`
	WindowClass string          `json:"windowClass"`
	Bounds      *rtObservedRect `json:"bounds"`
	Enabled     bool            `json:"enabled"`
	Hosted      bool            `json:"hosted"`
}

type psDesktopPreflight struct {
	VirtualScreen      *rtObservedRect           `json:"virtualScreen"`
	ForegroundWindowID *int64                    `json:"foregroundWindowId"`
	Hit                *psDesktopPreflightWindow `json:"hit"`
}

type psDesktopPreflightResponse struct {
	OK        bool                `json:"ok"`
	Phase     string              `json:"phase"`
	ErrorCode string              `json:"errorCode"`
	Error     string              `json:"error"`
	Preflight *psDesktopPreflight `json:"preflight"`
}

type rtDesktopPreflight struct {
	VirtualScreen      rtcore.Rect
	ForegroundWindowID int64
	Hit                rtDesktopWindow
}

type psWindowDiscovery struct {
	Status                   string          `json:"status"`
	WindowFound              bool            `json:"windowFound"`
	WindowID                 int64           `json:"windowId"`
	PID                      int             `json:"pid"`
	ProcessName              string          `json:"processName"`
	WindowTitle              string          `json:"windowTitle"`
	WindowClass              string          `json:"windowClass"`
	Bounds                   *rtObservedRect `json:"bounds"`
	Reused                   bool            `json:"reused"`
	NewWindow                bool            `json:"newWindow"`
	ForegroundChanged        bool            `json:"foregroundChanged"`
	WaitedMs                 int64           `json:"waitedMs"`
	PollIntervalMs           int64           `json:"pollIntervalMs"`
	PreviousForegroundWindow int64           `json:"previousForegroundWindowId"`
}

type psDesktopActionResponse struct {
	OK              bool               `json:"ok"`
	Phase           string             `json:"phase"`
	Delivered       string             `json:"delivered"`
	ErrorCode       string             `json:"errorCode"`
	Error           string             `json:"error"`
	WindowDiscovery *psWindowDiscovery `json:"windowDiscovery"`
}

func desktopPSMessage(code, message, fallbackCode, fallbackMessage string) (string, string) {
	if strings.TrimSpace(code) == "" {
		code = fallbackCode
	}
	if strings.TrimSpace(message) == "" {
		message = fallbackMessage
	}
	return code, message
}

func mapDesktopPSError(code, message, fallbackCode, fallbackMessage string) *rtError {
	code, message = desktopPSMessage(code, message, fallbackCode, fallbackMessage)
	switch code {
	case "safety/desktop_mouse_disabled",
		"safety/secure_desktop",
		"safety/elevated_target",
		"safety/integrity_unverifiable",
		"safety/protected_target",
		"safety/button_already_held",
		"safety/pointer_unavailable",
		"action/stale_target",
		"action/target_disabled",
		"action/target_not_found",
		"action/pointer_move_failed",
		"action/invalid_target":
		return newSimpleDomainError(code, message)
	default:
		return newReasonError(fallbackCode, message, code)
	}
}

func clampRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	return truncateUTF8Text(s, max)
}

func sanitizeDesktopString(s string, max int) string {
	return clampRunes(sanitizeObservationText(s), max)
}

func desktopRectFromObserved(r *rtObservedRect) rtcore.Rect {
	if r == nil {
		return rtcore.Rect{}
	}
	return rtcore.Rect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
}

func parseDesktopWindow(win psDesktopWindow, ownPid int) (rtDesktopWindow, bool, error) {
	if win.WindowID <= 0 || win.PID <= 0 || win.PID == ownPid {
		return rtDesktopWindow{}, false, nil
	}
	if win.Bounds == nil || win.Bounds.Width < 0 || win.Bounds.Height < 0 {
		return rtDesktopWindow{}, false, fmt.Errorf("desktop window bounds invalid")
	}
	out := rtDesktopWindow{
		WindowID:    win.WindowID,
		PID:         win.PID,
		ProcessName: sanitizeDesktopString(win.ProcessName, 128),
		WindowTitle: sanitizeDesktopString(win.WindowTitle, desktopTitleRunes),
		WindowClass: sanitizeDesktopString(win.WindowClass, desktopClassRunes),
		Bounds:      desktopRectFromObserved(win.Bounds),
		Enabled:     win.Enabled,
		Hosted:      win.Hosted,
		Minimized:   win.Minimized,
		Foreground:  win.Foreground,
		HasTaskbar:  win.HasTaskbar,
		ShellRole:   sanitizeDesktopString(win.ShellRole, 32),
	}
	if out.ProcessName == "" {
		return rtDesktopWindow{}, false, nil
	}
	return out, true, nil
}

func parseDesktopObservation(ps *psDesktopObservation, ownPid int) (*rtDesktopObservation, error) {
	if ps == nil || ps.VirtualScreen == nil {
		return nil, fmt.Errorf("missing desktop fields")
	}
	virtual := desktopRectFromObserved(ps.VirtualScreen)
	if virtual.Width <= 0 || virtual.Height <= 0 {
		return nil, fmt.Errorf("invalid virtual screen")
	}
	out := &rtDesktopObservation{
		Focus:         ps.Focus,
		VirtualScreen: virtual,
		Truncated:     ps.Truncated,
		Limitations:   make([]string, 0, len(ps.Limitations)),
	}
	for _, lim := range ps.Limitations {
		lim = sanitizeDesktopString(lim, 64)
		if lim != "" {
			out.Limitations = append(out.Limitations, lim)
		}
	}
	if ps.ForegroundWindow != nil {
		if fg, ok, err := parseDesktopWindow(*ps.ForegroundWindow, ownPid); err == nil && ok {
			fg.Foreground = true
			out.Foreground = &fg
		}
	}
	if len(ps.Windows) > desktopMaxWindows {
		ps.Windows = ps.Windows[:desktopMaxWindows]
		out.Truncated = true
	}
	seen := make(map[int64]bool, len(ps.Windows))
	for _, win := range ps.Windows {
		parsed, ok, err := parseDesktopWindow(win, ownPid)
		if err != nil {
			return nil, err
		}
		if !ok || seen[parsed.WindowID] {
			continue
		}
		seen[parsed.WindowID] = true
		out.Windows = append(out.Windows, parsed)
		if parsed.Foreground && out.Foreground == nil {
			fg := parsed
			out.Foreground = &fg
		}
	}
	if ps.Taskbar != nil {
		out.TaskbarPresent = ps.Taskbar.Present
		out.TaskbarWindowIDs = append([]int64(nil), ps.Taskbar.WindowIDs...)
	}
	if ps.StartMenu != nil {
		out.StartMenuVisible = ps.StartMenu.Visible
		out.StartMenuWindowID = append([]int64(nil), ps.StartMenu.WindowIDs...)
	}
	if ps.Desktop != nil {
		out.DesktopPresent = ps.Desktop.Present
		out.DesktopWindowIDs = append([]int64(nil), ps.Desktop.WindowIDs...)
	}
	if len(ps.Elements) > desktopMaxElements {
		ps.Elements = ps.Elements[:desktopMaxElements]
		out.Truncated = true
	}
	for _, el := range ps.Elements {
		if el.WindowID <= 0 || el.Frame == nil {
			continue
		}
		frame := desktopRectFromObserved(el.Frame)
		if frame.Width <= 0 || frame.Height <= 0 {
			continue
		}
		actions := make([]string, 0, len(el.Actions))
		for _, action := range el.Actions {
			switch action {
			case "Invoke", "Toggle", "Select", "ScrollIntoView", "Scroll", "SetValue", "Expand", "Collapse":
				actions = append(actions, action)
			}
		}
		runtimeID := make([]string, 0, len(el.RuntimeID))
		for _, part := range el.RuntimeID {
			runtimeID = append(runtimeID, clampRunes(part, 64))
		}
		out.Elements = append(out.Elements, rtDesktopElement{
			Index:        len(out.Elements),
			WindowID:     el.WindowID,
			RuntimeID:    runtimeID,
			ControlType:  sanitizeDesktopString(el.ControlType, 128),
			AutomationID: sanitizeDesktopString(el.AutomationID, 120),
			NameDigest:   sanitizeDesktopString(el.NameDigest, 128),
			Name:         sanitizeDesktopString(el.Name, desktopNameRunes),
			Actions:      actions,
			Frame:        frame,
		})
	}
	return out, nil
}

func fetchRealtimeDesktopObservation(ctx context.Context, maxElements, textLimit int64) (*rtDesktopObservation, *rtError) {
	var request map[string]any
	if maxElements == 0 {
		// Native input uses the private guard tool: foreground window, focus
		// marker, virtual screen and window list only, with no shell/UIA
		// observation work.
		request = map[string]any{
			"tool":        "realtime_input_guard",
			"runtime_pid": os.Getpid(),
		}
	} else {
		request = map[string]any{
			"tool":                "realtime_desktop_observe",
			"skip_shell_controls": false,
			"max_elements":        maxElements,
			"text_limit":          textLimit,
			"runtime_pid":         os.Getpid(),
		}
	}
	raw, err := runPSEngine(ctx, request)
	if err != nil {
		if errorsIsPSEngineUnavailable(err) {
			return nil, newInternalError("Observation backend is unavailable")
		}
		return nil, newInternalError("Observation backend failed")
	}
	var resp psDesktopObserveResponse
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&resp); err != nil {
		return nil, newInternalError("Observation backend returned invalid data")
	}
	if !resp.OK || resp.Desktop == nil {
		return nil, mapDesktopPSError(resp.ErrorCode, resp.Error, "action/target_not_found", "Desktop observation is unavailable")
	}
	parsed, err := parseDesktopObservation(resp.Desktop, os.Getpid())
	if err != nil {
		return nil, newInternalError("Observation backend returned invalid data")
	}
	return parsed, nil
}

func desktopWindowToMap(win rtDesktopWindow) map[string]any {
	return map[string]any{
		"windowId":    win.WindowID,
		"pid":         int64(win.PID),
		"processName": win.ProcessName,
		"windowTitle": win.WindowTitle,
		"windowClass": win.WindowClass,
		"bounds":      rectToMap(win.Bounds),
		"enabled":     win.Enabled,
		"hosted":      win.Hosted,
		"minimized":   win.Minimized,
		"foreground":  win.Foreground,
		"hasTaskbar":  win.HasTaskbar,
		"shellRole":   win.ShellRole,
	}
}

func desktopElementToMap(el rtDesktopElement) map[string]any {
	runtimeID := el.RuntimeID
	if runtimeID == nil {
		runtimeID = []string{}
	}
	actions := el.Actions
	if actions == nil {
		actions = []string{}
	}
	return map[string]any{
		"index":        int64(el.Index),
		"windowId":     el.WindowID,
		"runtimeId":    runtimeID,
		"controlType":  el.ControlType,
		"automationId": el.AutomationID,
		"nameDigest":   el.NameDigest,
		"name":         el.Name,
		"actions":      actions,
		"frame":        rectToMap(el.Frame),
	}
}

func desktopObservationResult(desktop *rtDesktopObservation, maxElements int64) map[string]any {
	windows := make([]map[string]any, 0, len(desktop.Windows))
	for _, win := range desktop.Windows {
		windows = append(windows, desktopWindowToMap(win))
	}
	if len(desktop.Windows) > desktopPSSafeWindow {
		windows = windows[:desktopPSSafeWindow]
	}
	elements := make([]map[string]any, 0, len(desktop.Elements))
	for _, el := range desktop.Elements {
		if maxElements > 0 && int64(len(elements)) >= maxElements {
			break
		}
		elements = append(elements, desktopElementToMap(el))
	}
	var foreground any
	if desktop.Foreground != nil {
		foreground = desktopWindowToMap(*desktop.Foreground)
	}
	taskbarIDs := desktop.TaskbarWindowIDs
	if taskbarIDs == nil {
		taskbarIDs = []int64{}
	}
	startIDs := desktop.StartMenuWindowID
	if startIDs == nil {
		startIDs = []int64{}
	}
	desktopIDs := desktop.DesktopWindowIDs
	if desktopIDs == nil {
		desktopIDs = []int64{}
	}
	limitations := desktop.Limitations
	if limitations == nil {
		limitations = []string{}
	}
	out := map[string]any{
		"scope":            "desktop",
		"desktop":          true,
		"virtualScreen":    rectToMap(desktop.VirtualScreen),
		"foregroundWindow": foreground,
		"windows":          windows,
		"taskbar": map[string]any{
			"present":   desktop.TaskbarPresent,
			"windowIds": taskbarIDs,
		},
		"startMenu": map[string]any{
			"visible":   desktop.StartMenuVisible,
			"windowIds": startIDs,
		},
		"desktopShell": map[string]any{
			"present":   desktop.DesktopPresent,
			"windowIds": desktopIDs,
		},
		"elements":    elements,
		"limitations": limitations,
	}
	if desktop.Truncated {
		out["truncated"] = true
	}
	return out
}

func buildDesktopObservationText(elements []rtDesktopElement) string {
	var b strings.Builder
	for _, e := range elements {
		role := observationRole(e.ControlType)
		fmt.Fprintf(&b, "[%d] window=%d %s", e.Index, e.WindowID, role)
		if e.AutomationID != "" {
			b.WriteString(" automationId=")
			b.WriteString(sanitizeObservationText(e.AutomationID))
		}
		if e.Name != "" {
			b.WriteString(" name=")
			b.WriteString(sanitizeObservationText(e.Name))
		}
		if len(e.Actions) > 0 {
			b.WriteString(" actions=")
			b.WriteString(strings.Join(compactObservationActions(e.Actions), ","))
		}
		fmt.Fprintf(&b, " frame={x:%d,y:%d,width:%d,height:%d}\n", e.Frame.X, e.Frame.Y, e.Frame.Width, e.Frame.Height)
	}
	return strings.TrimRight(b.String(), "\n")
}

func desktopObservationForegroundID(obs *rtDesktopObservation) int64 {
	if obs != nil && obs.Foreground != nil {
		return obs.Foreground.WindowID
	}
	return 0
}

func desktopExpectedMap(expected *rtDesktopExpected) map[string]any {
	if expected == nil {
		return nil
	}
	out := map[string]any{
		"virtualScreen":      rectToMap(expected.VirtualScreen),
		"foregroundWindowId": expected.ForegroundWindowID,
	}
	if expected.Hit.WindowID > 0 {
		out["hit"] = map[string]any{
			"windowId":    expected.Hit.WindowID,
			"pid":         int64(expected.Hit.PID),
			"processName": expected.Hit.ProcessName,
			"windowTitle": expected.Hit.WindowTitle,
			"windowClass": expected.Hit.WindowClass,
			"bounds":      rectToMap(expected.Hit.Bounds),
		}
	}
	if expected.DisableSafetyGuards {
		out["disable_safety_guards"] = true
	}
	return out
}

type rtDesktopExpected struct {
	VirtualScreen       rtcore.Rect
	ForegroundWindowID  int64
	Hit                 rtDesktopWindow
	DisableSafetyGuards bool
}

func preflightDesktopClick(ctx context.Context, x, y int64, expected *rtDesktopExpected) (*rtDesktopPreflight, *rtError) {
	request := map[string]any{
		"tool":        "realtime_desktop_preflight",
		"x":           x,
		"y":           y,
		"runtime_pid": os.Getpid(),
	}
	if expected != nil {
		request["expected"] = desktopExpectedMap(expected)
		if expected.DisableSafetyGuards {
			request["disable_safety_guards"] = true
		}
	}
	raw, err := runPSEngine(ctx, request)
	if err != nil {
		if errorsIsPSEngineUnavailable(err) {
			return nil, newInternalError("Desktop input backend is unavailable")
		}
		return nil, newInternalError("Desktop input backend failed")
	}
	var resp psDesktopPreflightResponse
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&resp); err != nil {
		return nil, newInternalError("Desktop input backend returned invalid data")
	}
	if !resp.OK || resp.Preflight == nil {
		return nil, mapDesktopPSError(resp.ErrorCode, resp.Error, "action/preflight_failed", "Desktop click preflight failed")
	}
	if resp.Preflight.VirtualScreen == nil || resp.Preflight.Hit == nil {
		return nil, newInternalError("Desktop input backend returned invalid data")
	}
	virtual := desktopRectFromObserved(resp.Preflight.VirtualScreen)
	if virtual.Width <= 0 || virtual.Height <= 0 {
		return nil, newInternalError("Desktop input backend returned invalid data")
	}
	hit := resp.Preflight.Hit
	if hit.WindowID <= 0 || hit.PID <= 0 || hit.Bounds == nil {
		return nil, newInternalError("Desktop input backend returned invalid data")
	}
	hitWin := rtDesktopWindow{
		WindowID:    hit.WindowID,
		PID:         hit.PID,
		ProcessName: sanitizeDesktopString(hit.ProcessName, 128),
		WindowTitle: sanitizeDesktopString(hit.WindowTitle, 512),
		WindowClass: sanitizeDesktopString(hit.WindowClass, desktopClassRunes),
		Bounds:      desktopRectFromObserved(hit.Bounds),
		Enabled:     hit.Enabled,
		Hosted:      hit.Hosted,
	}
	if hitWin.ProcessName == "" || hitWin.WindowClass == "" {
		return nil, newInternalError("Desktop input backend returned invalid data")
	}
	out := &rtDesktopPreflight{
		VirtualScreen:      virtual,
		ForegroundWindowID: 0,
		Hit:                hitWin,
	}
	if resp.Preflight.ForegroundWindowID != nil {
		if *resp.Preflight.ForegroundWindowID < 0 {
			return nil, newInternalError("Desktop input backend returned invalid data")
		}
		out.ForegroundWindowID = *resp.Preflight.ForegroundWindowID
	}
	return out, nil
}

func desktopWindowIdentityEqual(a, b rtDesktopWindow) bool {
	return a.WindowID == b.WindowID && a.PID == b.PID && a.WindowClass == b.WindowClass && a.Bounds == b.Bounds
}

// desktopWindowConsentIdentityEqual binds the post-consent revalidation to
// the same process/title/class/window identity that was confirmed so a
// protected target cannot be swapped by title/process changes during consent.
func desktopWindowConsentIdentityEqual(a, b rtDesktopWindow) bool {
	return desktopWindowIdentityEqual(a, b) &&
		a.ProcessName == b.ProcessName && a.WindowTitle == b.WindowTitle
}

func findDesktopWindow(windows []rtDesktopWindow, windowID int64) *rtDesktopWindow {
	for i := range windows {
		if windows[i].WindowID == windowID {
			return &windows[i]
		}
	}
	return nil
}

func desktopForegroundEqual(a, b *rtDesktopWindow) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return desktopWindowIdentityEqual(*a, *b)
}

func desktopElementIdentityEqual(a, b rtDesktopElement) bool {
	if a.Index != b.Index || a.WindowID != b.WindowID || a.ControlType != b.ControlType ||
		a.AutomationID != b.AutomationID || a.NameDigest != b.NameDigest || a.Name != b.Name ||
		a.Frame != b.Frame || len(a.RuntimeID) != len(b.RuntimeID) {
		return false
	}
	for i := range a.RuntimeID {
		if a.RuntimeID[i] != b.RuntimeID[i] {
			return false
		}
	}
	return true
}

func findDesktopElement(elements []rtDesktopElement, index int64) *rtDesktopElement {
	for i := range elements {
		if int64(elements[i].Index) == index {
			return &elements[i]
		}
	}
	return nil
}

func sameDesktopRuntimeID(a, b []string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// findFreshDesktopElement resolves the expected element in a fresh desktop
// observation. Dynamic shell roots (Start/search/taskbar) can shift element
// indices between observe and action; a unique match by stable identity
// (window, role, automationId, name, frame/runtimeId) is accepted while an
// ambiguous or changed target still fails closed.
func findFreshDesktopElement(expected rtDesktopElement, elements []rtDesktopElement) *rtDesktopElement {
	if current := findDesktopElement(elements, int64(expected.Index)); current != nil && desktopElementIdentityEqual(expected, *current) {
		return current
	}
	frameMatches := make([]*rtDesktopElement, 0, 1)
	runtimeMatches := make([]*rtDesktopElement, 0, 1)
	for i := range elements {
		current := &elements[i]
		if current.WindowID != expected.WindowID || current.ControlType != expected.ControlType ||
			current.AutomationID != expected.AutomationID || current.NameDigest != expected.NameDigest ||
			current.Name != expected.Name {
			continue
		}
		if current.Frame == expected.Frame {
			frameMatches = append(frameMatches, current)
		}
		if sameDesktopRuntimeID(expected.RuntimeID, current.RuntimeID) {
			runtimeMatches = append(runtimeMatches, current)
		}
	}
	if len(frameMatches) == 1 {
		return frameMatches[0]
	}
	if len(runtimeMatches) == 1 {
		return runtimeMatches[0]
	}
	return nil
}

// desktopMinimalTargetIdentity builds the non-validated identity used when
// safety guards are disabled. It carries just the hit window identity.
func desktopMinimalTargetIdentity(snap *rtSnapshot, preflight *rtDesktopPreflight) rtcore.TargetIdentity {
	bounds := rtcore.Rect{}
	if snap != nil && snap.desktop != nil {
		bounds = snap.desktop.VirtualScreen
	}
	hit := rtDesktopWindow{}
	if preflight != nil {
		hit = preflight.Hit
	}
	return rtcore.TargetIdentity{
		Kind:         "windowPoint",
		WindowID:     hit.WindowID,
		PID:          hit.PID,
		WindowBounds: bounds,
	}
}

// resolveDesktopClickPointWithSafety resolves the desktop point while the
// safety guards are enabled (identity/geometry/hit checks) unless
// disableSafetyGuards is set. With guards disabled a desktopElement still needs
// a snapshot element, whose recorded center is used without revalidating it
// against the fresh observation.
func resolveDesktopClickPointWithSafety(snap *rtSnapshot, target map[string]any, fresh *rtDesktopObservation, disableSafetyGuards bool) (int64, int64, int64, *rtError) {
	if disableSafetyGuards {
		if snap == nil {
			return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop click requires a desktop observation snapshot")
		}
		kind, _ := target["kind"].(string)
		if kind == "desktopPoint" {
			x, _ := target["x"].(int64)
			y, _ := target["y"].(int64)
			return x, y, 0, nil
		}
		if kind != "desktopElement" {
			return 0, 0, 0, newSimpleDomainError("action/stale_target", "Unsupported desktop target")
		}
		if snap.desktop == nil {
			return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop element requires a desktop observation snapshot")
		}
		index, _ := target["elementIndex"].(int64)
		expected := findDesktopElement(snap.desktop.Elements, index)
		if expected == nil {
			return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop element index is out of range")
		}
		x := expected.Frame.X + expected.Frame.Width/2
		y := expected.Frame.Y + expected.Frame.Height/2
		return x, y, expected.WindowID, nil
	}
	return resolveDesktopClickPoint(snap, target, fresh)
}

// resolveDesktopClickPoint maps desktopPoint coordinates or an observed
// desktopElement index to absolute screen coordinates and the element's owning
// window identity. desktopElement must still match the snapshot and the fresh
// desktop observation (identity/frame), and clicks are then hit-tested against
// that owning window.
func resolveDesktopClickPoint(snap *rtSnapshot, target map[string]any, fresh *rtDesktopObservation) (int64, int64, int64, *rtError) {
	if snap == nil || snap.scope != "desktop" || snap.desktop == nil {
		return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop click requires a desktop observation snapshot")
	}
	kind, _ := target["kind"].(string)
	if kind == "desktopPoint" {
		x, _ := target["x"].(int64)
		y, _ := target["y"].(int64)
		return x, y, 0, nil
	}
	if kind != "desktopElement" {
		return 0, 0, 0, newSimpleDomainError("action/stale_target", "Unsupported desktop target")
	}
	index, _ := target["elementIndex"].(int64)
	expected := findDesktopElement(snap.desktop.Elements, index)
	if expected == nil {
		return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop element index is out of range")
	}
	if fresh == nil {
		return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop observation is unavailable")
	}
	current := findFreshDesktopElement(*expected, fresh.Elements)
	if current == nil {
		return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop element identity or geometry changed; observe the desktop again")
	}
	window := findDesktopWindow(snap.desktop.Windows, expected.WindowID)
	freshWindow := findDesktopWindow(fresh.Windows, expected.WindowID)
	if window == nil || freshWindow == nil || !desktopWindowIdentityEqual(*window, *freshWindow) {
		return 0, 0, 0, newSimpleDomainError("action/stale_target", "Desktop element's window changed; observe the desktop again")
	}
	x := current.Frame.X + current.Frame.Width/2
	y := current.Frame.Y + current.Frame.Height/2
	return x, y, current.WindowID, nil
}

func validateDesktopTargetAgainstObserved(snap *rtSnapshot, target map[string]any, fresh *rtDesktopObservation, preflight *rtDesktopPreflight, ownerWindowID int64, maxElements, textLimit int64) (rtcore.TargetIdentity, *rtError) {
	if snap == nil || snap.scope != "desktop" || snap.desktop == nil {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Desktop point requires a desktop observation snapshot")
	}
	if fresh == nil || preflight == nil {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Desktop observation is unavailable")
	}
	x, y := int64(0), int64(0)
	if kind, _ := target["kind"].(string); kind == "desktopPoint" {
		x, _ = target["x"].(int64)
		y, _ = target["y"].(int64)
	} else {
		index, _ := target["elementIndex"].(int64)
		expected := findDesktopElement(snap.desktop.Elements, index)
		if expected == nil {
			return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Desktop element index is out of range")
		}
		current := findFreshDesktopElement(*expected, fresh.Elements)
		if current == nil {
			return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Desktop element identity or geometry changed; observe the desktop again")
		}
		x = current.Frame.X + current.Frame.Width/2
		y = current.Frame.Y + current.Frame.Height/2
	}
	observed := snap.desktop
	if fresh.VirtualScreen != observed.VirtualScreen || preflight.VirtualScreen != observed.VirtualScreen {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Desktop geometry changed; observe the desktop again")
	}
	if x < observed.VirtualScreen.X || y < observed.VirtualScreen.Y ||
		x >= observed.VirtualScreen.X+observed.VirtualScreen.Width ||
		y >= observed.VirtualScreen.Y+observed.VirtualScreen.Height {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Desktop point is outside the observed virtual screen")
	}
	if !desktopForegroundEqual(observed.Foreground, fresh.Foreground) {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Foreground window changed; observe the desktop again")
	}
	freshForegroundID := int64(0)
	if fresh.Foreground != nil {
		freshForegroundID = fresh.Foreground.WindowID
	}
	if preflight.ForegroundWindowID != freshForegroundID {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Foreground window changed before dispatch")
	}
	hit := preflight.Hit
	if ownerWindowID > 0 && hit.WindowID != ownerWindowID {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Another window covers the desktop element point; do not retry the same target while covered")
	}
	observedHit := findDesktopWindow(observed.Windows, hit.WindowID)
	if observedHit == nil || !desktopWindowIdentityEqual(*observedHit, hit) {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Hit window is not the observed window at this desktop point")
	}
	freshHit := findDesktopWindow(fresh.Windows, hit.WindowID)
	if freshHit == nil || !desktopWindowIdentityEqual(*freshHit, hit) {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Hit window identity changed before dispatch")
	}
	return rtcore.TargetIdentity{
		Kind:         "windowPoint",
		WindowID:     hit.WindowID,
		PID:          hit.PID,
		WindowBounds: observed.VirtualScreen,
	}, nil
}

func validateDesktopEndpointAgainstObserved(snap *rtSnapshot, toX, toY int64, fresh *rtDesktopObservation, preflightStart, preflightEnd *rtDesktopPreflight) (rtDesktopWindow, *rtError) {
	if snap == nil || snap.scope != "desktop" || snap.desktop == nil || fresh == nil || preflightStart == nil || preflightEnd == nil {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Desktop observation is unavailable")
	}
	observed := snap.desktop
	if fresh.VirtualScreen != observed.VirtualScreen ||
		preflightStart.VirtualScreen != observed.VirtualScreen ||
		preflightEnd.VirtualScreen != observed.VirtualScreen {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Desktop geometry changed; observe the desktop again")
	}
	if toX < observed.VirtualScreen.X || toY < observed.VirtualScreen.Y ||
		toX >= observed.VirtualScreen.X+observed.VirtualScreen.Width ||
		toY >= observed.VirtualScreen.Y+observed.VirtualScreen.Height {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Desktop drag destination is outside the observed virtual screen")
	}
	if !desktopForegroundEqual(observed.Foreground, fresh.Foreground) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Foreground window changed; observe the desktop again")
	}
	freshForegroundID := int64(0)
	if fresh.Foreground != nil {
		freshForegroundID = fresh.Foreground.WindowID
	}
	if preflightStart.ForegroundWindowID != freshForegroundID || preflightEnd.ForegroundWindowID != freshForegroundID {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Foreground window changed before dispatch")
	}
	hit := preflightEnd.Hit
	observedHit := findDesktopWindow(observed.Windows, hit.WindowID)
	if observedHit == nil || !desktopWindowIdentityEqual(*observedHit, hit) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Drag destination is not an observed window at this desktop point")
	}
	freshHit := findDesktopWindow(fresh.Windows, hit.WindowID)
	if freshHit == nil || !desktopWindowIdentityEqual(*freshHit, hit) {
		return rtDesktopWindow{}, newSimpleDomainError("action/stale_target", "Drag destination window identity changed before dispatch")
	}
	return hit, nil
}

func protectedTargetMatchesDesktop(t rtProtectedTarget, hit rtDesktopWindow) bool {
	if t.ProcessName == "" && t.WindowClass == "" && t.WindowTitle == "" {
		return false
	}
	if t.ProcessName != "" {
		cur := strings.TrimSuffix(hit.ProcessName, ".exe")
		want := strings.TrimSuffix(t.ProcessName, ".exe")
		if !strings.EqualFold(cur, want) {
			return false
		}
	}
	if t.WindowClass != "" && !strings.EqualFold(hit.WindowClass, t.WindowClass) {
		return false
	}
	if t.WindowTitle != "" && hit.WindowTitle != t.WindowTitle {
		return false
	}
	return true
}

func (s *rtSession) protectedDesktopTargetConfirmLocked(hit rtDesktopWindow) bool {
	for _, t := range s.protectedTargets {
		if protectedTargetMatchesDesktop(t, hit) {
			return true
		}
	}
	return false
}

func dispatchRealtimeDesktopAction(ctx context.Context, snap *rtSnapshot, parsed rtcore.ParsedAction, preflight, endpointPreflight *rtDesktopPreflight, x, y, waitMs int64) (*psDesktopActionResponse, error) {
	return dispatchRealtimeDesktopActionWithSafety(ctx, snap, parsed, preflight, endpointPreflight, x, y, waitMs, false)
}

func dispatchRealtimeDesktopActionWithSafety(ctx context.Context, snap *rtSnapshot, parsed rtcore.ParsedAction, preflight, endpointPreflight *rtDesktopPreflight, x, y, waitMs int64, disableSafetyGuards bool) (*psDesktopActionResponse, error) {
	if snap == nil {
		return nil, fmt.Errorf("desktop snapshot is unavailable")
	}
	if !disableSafetyGuards && (preflight == nil || snap.desktop == nil) {
		return nil, fmt.Errorf("desktop preflight is unavailable")
	}
	virtualScreen := rtcore.Rect{}
	if snap.desktop != nil {
		virtualScreen = snap.desktop.VirtualScreen
	}
	expected := &rtDesktopExpected{
		VirtualScreen:       virtualScreen,
		DisableSafetyGuards: disableSafetyGuards,
	}
	if preflight != nil {
		expected.ForegroundWindowID = preflight.ForegroundWindowID
		expected.Hit = preflight.Hit
	}
	request := map[string]any{
		"tool":        "realtime_desktop_action",
		"action_type": parsed.Type,
		"x":           x,
		"y":           y,
		"runtime_pid": os.Getpid(),
		"expected":    desktopExpectedMap(expected),
	}
	if disableSafetyGuards {
		request["disable_safety_guards"] = true
	}
	switch parsed.Type {
	case "click":
		button, _ := parsed.Params["button"].(string)
		if button == "" {
			button = "left"
		}
		count, _ := parsed.Params["clickCount"].(int64)
		if count <= 0 {
			count = 1
		}
		if waitMs < 0 {
			waitMs = 0
		}
		if waitMs > rtcore.MaxDesktopWaitForWindowMs {
			waitMs = rtcore.MaxDesktopWaitForWindowMs
		}
		request["mouse_button"] = button
		request["click_count"] = count
		request["wait_for_window_ms"] = waitMs
		if speed, ok := parsed.Params["speedPxPerSec"].(int64); ok && speed > 0 {
			request["speed_px_per_sec"] = speed
		}
	case "hover":
		durationMs, _ := parsed.Params["durationMs"].(int64)
		request["duration_ms"] = durationMs
		if speed, ok := parsed.Params["speedPxPerSec"].(int64); ok && speed > 0 {
			request["speed_px_per_sec"] = speed
		}
	case "move":
		speed, _ := parsed.Params["speedPxPerSec"].(int64)
		if speed <= 0 {
			speed = rtcore.DefaultDesktopMoveSpeedPxPerSec
		}
		request["speed_px_per_sec"] = speed
	case "drag":
		if !disableSafetyGuards && endpointPreflight == nil {
			return nil, fmt.Errorf("desktop drag endpoint preflight is unavailable")
		}
		button, _ := parsed.Params["button"].(string)
		if button == "" {
			button = "left"
		}
		toX, _ := parsed.Params["toX"].(int64)
		toY, _ := parsed.Params["toY"].(int64)
		durationMs, _ := parsed.Params["durationMs"].(int64)
		request["mouse_button"] = button
		request["to_x"] = toX
		request["to_y"] = toY
		if speed, ok := parsed.Params["speedPxPerSec"].(int64); ok && speed > 0 {
			request["speed_px_per_sec"] = speed
		} else {
			request["duration_ms"] = durationMs
		}
		endpointExpected := &rtDesktopExpected{
			VirtualScreen:       virtualScreen,
			DisableSafetyGuards: disableSafetyGuards,
		}
		if endpointPreflight != nil {
			endpointExpected.ForegroundWindowID = endpointPreflight.ForegroundWindowID
			endpointExpected.Hit = endpointPreflight.Hit
		}
		request["expected_endpoint"] = desktopExpectedMap(endpointExpected)
	default:
		return nil, fmt.Errorf("unsupported desktop action type")
	}
	raw, err := runPSEngine(ctx, request)
	if err != nil {
		return nil, err
	}
	var resp psDesktopActionResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("desktop action backend returned invalid data")
	}
	if resp.WindowDiscovery != nil && resp.WindowDiscovery.Bounds != nil &&
		(resp.WindowDiscovery.Bounds.Width < 0 || resp.WindowDiscovery.Bounds.Height < 0) {
		return nil, fmt.Errorf("desktop action backend returned invalid discovery data")
	}
	return &resp, nil
}

func desktopWindowDiscoveryMap(d *psWindowDiscovery) map[string]any {
	if d == nil {
		return nil
	}
	status := strings.TrimSpace(d.Status)
	switch status {
	case "window_found", "no_window_observed", "timed_out":
	default:
		status = "unknown"
	}
	out := map[string]any{
		"status":                     status,
		"windowFound":                d.WindowFound && d.WindowID > 0,
		"reused":                     d.Reused,
		"newWindow":                  d.NewWindow,
		"foregroundChanged":          d.ForegroundChanged,
		"waitedMs":                   d.WaitedMs,
		"pollIntervalMs":             d.PollIntervalMs,
		"previousForegroundWindowId": d.PreviousForegroundWindow,
	}
	if d.WindowFound && d.WindowID > 0 {
		out["windowId"] = d.WindowID
		out["pid"] = int64(d.PID)
		out["processName"] = sanitizeDesktopString(d.ProcessName, 128)
		out["windowTitle"] = sanitizeDesktopString(d.WindowTitle, desktopTitleRunes)
		out["windowClass"] = sanitizeDesktopString(d.WindowClass, desktopClassRunes)
		if d.Bounds != nil {
			out["bounds"] = rectToMap(desktopRectFromObserved(d.Bounds))
		}
	}
	return out
}

func errorsIsPSEngineUnavailable(err error) bool {
	return err == ErrPSEngineUnavailable || (err != nil && strings.Contains(err.Error(), ErrPSEngineUnavailable.Error()))
}
