package agentbackend

import (
	"encoding/json"
	"fmt"
	"strconv"
)

const (
	failedDesktopClickLimit = 2

	desktopClickLoopMessage = "repeated desktop click on the same unchanged target made no progress; stopping loop"
	toolErrorLoopMessage    = "repeated tool errors detected; stopping loop"
)

// desktopClickGuard tracks consecutive no-progress desktop clicks against the
// identity derived from the latest observation. It stores only a compact
// fingerprint string, never an Observation pointer.
type desktopClickGuard struct {
	key      string
	failures int
}

func (g *desktopClickGuard) blocked(action Action, obs *Observation) bool {
	key := desktopClickTargetKey(action, obs)
	return key != "" && key == g.key && g.failures >= failedDesktopClickLimit
}

func (g *desktopClickGuard) record(action Action, obs *Observation, result ActionResult) {
	// Waiting alone does not establish progress. The next click rechecks the
	// target and foreground against its fresh observation.
	if action.Type == ActionWait {
		return
	}
	key := desktopClickTargetKey(action, obs)
	if key == "" || !isNoProgressDesktopClickFailure(result) {
		g.key = ""
		g.failures = 0
		return
	}
	if key == g.key {
		g.failures++
		return
	}
	g.key = key
	g.failures = 1
}

func isNoProgressDesktopClickFailure(result ActionResult) bool {
	if result.Status == ActionStatusFailed && result.Delivery == DeliveryNotStarted &&
		result.ErrorCode == "action/stale_target" {
		return true
	}
	if result.Status == ActionStatusDelivered && result.Delivery == DeliveryDelivered &&
		result.WindowDiscovery != nil &&
		(result.WindowDiscovery.Status == "timed_out" || result.WindowDiscovery.Status == "no_window_observed") {
		return true
	}
	return false
}

func desktopClickTargetKey(action Action, obs *Observation) string {
	if action.Type != ActionClick || action.Target == nil {
		return ""
	}
	kind, _ := action.Target["kind"].(string)
	if kind != "desktopPoint" && kind != "desktopElement" {
		return ""
	}
	identity := progressDesktopIdentity{Kind: kind}
	if obs != nil {
		identity.Scope = obs.Scope
		identity.WindowID = obs.WindowID
		identity.BoundWindowID = obs.BoundWindowID
		if obs.Desktop != nil {
			identity.VirtualScreen = copyProgressRect(&obs.Desktop.VirtualScreen)
			if fg := desktopForegroundWindow(obs.Desktop); fg != nil {
				identity.Foreground = progressWindowIdentityOf(*fg)
			}
		}
	}
	switch kind {
	case "desktopPoint":
		identity.Point = actionNumberString(action.Target, "x") + "," + actionNumberString(action.Target, "y")
		if obs != nil && obs.Desktop != nil {
			if x, okx := actionInt(action.Target, "x"); okx {
				if y, oky := actionInt(action.Target, "y"); oky {
					if hit := desktopWindowAt(obs.Desktop, x, y); hit != nil {
						identity.HitWindow = progressWindowIdentityOf(*hit)
					}
				}
			}
		}
	case "desktopElement":
		identity.ElementFallback = actionNumberString(action.Target, "elementIndex")
		if obs != nil {
			if idx, ok := actionInt(action.Target, "elementIndex"); ok {
				if el := findObservationElement(obs.Elements, idx); el != nil {
					element := progressElementIdentity{
						RuntimeID:    append([]string(nil), el.RuntimeID...),
						ControlType:  el.ControlType,
						AutomationID: el.AutomationID,
						NameDigest:   el.NameDigest,
						Name:         el.Name,
						Frame:        copyProgressRect(el.Frame),
						WindowID:     el.WindowID,
					}
					if el.WindowHandle != nil {
						handle := *el.WindowHandle
						element.WindowHandle = &handle
					}
					if obs.Desktop != nil {
						if owner := findObservationWindow(obs.Desktop, el.WindowID); owner != nil {
							element.Owner = progressWindowIdentityOf(*owner)
						} else if el.WindowHandle != nil {
							if owner := findObservationWindow(obs.Desktop, *el.WindowHandle); owner != nil {
								element.Owner = progressWindowIdentityOf(*owner)
							}
						}
					}
					if hasProgressElementIdentity(element) {
						identity.Element = &element
						identity.ElementFallback = ""
					}
				}
			}
		}
	}
	raw, err := json.Marshal(identity)
	if err != nil {
		return fmt.Sprintf("%s|%s|%s|%s|%d", kind, identity.Point, identity.ElementFallback, identity.Scope, identity.WindowID)
	}
	return string(raw)
}

type progressDesktopIdentity struct {
	Kind            string                   `json:"kind"`
	Scope           string                   `json:"scope,omitempty"`
	WindowID        int64                    `json:"windowId,omitempty"`
	BoundWindowID   int64                    `json:"boundWindowId,omitempty"`
	VirtualScreen   *ObservationRect         `json:"virtualScreen,omitempty"`
	Foreground      *progressWindowIdentity  `json:"foreground,omitempty"`
	Element         *progressElementIdentity `json:"element,omitempty"`
	ElementFallback string                   `json:"elementFallback,omitempty"`
	Point           string                   `json:"point,omitempty"`
	HitWindow       *progressWindowIdentity  `json:"hitWindow,omitempty"`
}

type progressWindowIdentity struct {
	WindowID    int64            `json:"windowId,omitempty"`
	PID         int              `json:"pid,omitempty"`
	ProcessName string           `json:"processName,omitempty"`
	WindowClass string           `json:"windowClass,omitempty"`
	Bounds      *ObservationRect `json:"bounds,omitempty"`
	ShellRole   string           `json:"shellRole,omitempty"`
	HasTaskbar  bool             `json:"hasTaskbar,omitempty"`
}

type progressElementIdentity struct {
	RuntimeID    []string                `json:"runtimeId,omitempty"`
	ControlType  string                  `json:"controlType,omitempty"`
	AutomationID string                  `json:"automationId,omitempty"`
	NameDigest   string                  `json:"nameDigest,omitempty"`
	Name         string                  `json:"name,omitempty"`
	Frame        *ObservationRect        `json:"frame,omitempty"`
	WindowHandle *int64                  `json:"windowHandle,omitempty"`
	WindowID     int64                   `json:"windowId,omitempty"`
	Owner        *progressWindowIdentity `json:"owner,omitempty"`
}

func hasProgressElementIdentity(el progressElementIdentity) bool {
	return len(el.RuntimeID) > 0 || el.ControlType != "" || el.AutomationID != "" ||
		el.NameDigest != "" || el.Name != "" || el.Frame != nil ||
		el.WindowHandle != nil || el.WindowID != 0
}

func progressWindowIdentityOf(win ObservationWindow) *progressWindowIdentity {
	return &progressWindowIdentity{
		WindowID:    win.WindowID,
		PID:         win.PID,
		ProcessName: win.ProcessName,
		WindowClass: win.WindowClass,
		Bounds:      copyProgressRect(win.Bounds),
		ShellRole:   win.ShellRole,
		HasTaskbar:  win.HasTaskbar,
	}
}

func copyProgressRect(rect *ObservationRect) *ObservationRect {
	if rect == nil {
		return nil
	}
	copied := *rect
	return &copied
}

func desktopForegroundWindow(desktop *ObservationDesktop) *ObservationWindow {
	if desktop == nil {
		return nil
	}
	if desktop.ForegroundWindow != nil {
		return desktop.ForegroundWindow
	}
	for i := range desktop.Windows {
		if desktop.Windows[i].Foreground {
			return &desktop.Windows[i]
		}
	}
	return nil
}

func desktopWindowAt(desktop *ObservationDesktop, x, y int) *ObservationWindow {
	if desktop == nil {
		return nil
	}
	for i := range desktop.Windows {
		bounds := desktop.Windows[i].Bounds
		if bounds == nil || bounds.Width <= 0 || bounds.Height <= 0 {
			continue
		}
		if x >= bounds.X && x < bounds.X+bounds.Width && y >= bounds.Y && y < bounds.Y+bounds.Height {
			return &desktop.Windows[i]
		}
	}
	return nil
}

func findObservationWindow(desktop *ObservationDesktop, windowID int64) *ObservationWindow {
	if desktop == nil || windowID == 0 {
		return nil
	}
	for i := range desktop.Windows {
		if desktop.Windows[i].WindowID == windowID {
			return &desktop.Windows[i]
		}
	}
	if desktop.ForegroundWindow != nil && desktop.ForegroundWindow.WindowID == windowID {
		return desktop.ForegroundWindow
	}
	return nil
}

func findObservationElement(elements []ObservationElement, index int) *ObservationElement {
	for i := range elements {
		if elements[i].Index == index {
			return &elements[i]
		}
	}
	return nil
}

func actionNumberString(target map[string]any, key string) string {
	raw, ok := target[key]
	if !ok {
		return ""
	}
	formatted, _ := logNumber(raw)
	return formatted
}

func actionInt(target map[string]any, key string) (int, bool) {
	formatted := actionNumberString(target, key)
	if formatted == "" {
		return 0, false
	}
	value, err := strconv.Atoi(formatted)
	if err != nil {
		return 0, false
	}
	return value, true
}
