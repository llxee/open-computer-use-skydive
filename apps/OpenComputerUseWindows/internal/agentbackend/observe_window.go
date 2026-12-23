package agentbackend

import (
	"reflect"
	"strings"
)

// WindowSelectionBlocker returns an empty string when win is selectable by
// observe_window, otherwise a fixed categorical token describing why it is
// blocked. The screen rectangle is the observed virtual screen.
func WindowSelectionBlocker(win ObservationWindow, screen ObservationRect) string {
	if win.Minimized {
		return "minimized"
	}
	role := strings.TrimSpace(win.ShellRole)
	if win.HasTaskbar || (role != "" && role != "window") {
		return "shell"
	}
	if win.WindowID <= 0 || win.PID <= 0 {
		return "missing_identity"
	}
	if win.Bounds == nil || win.Bounds.Width <= 0 || win.Bounds.Height <= 0 {
		return "missing_bounds"
	}
	if screen.Width > 0 && screen.Height > 0 && !windowIntersectsRect(*win.Bounds, screen) {
		return "off_screen"
	}
	return ""
}

// ObserveWindowBlocker returns an empty string when selector is valid against
// latest, otherwise a stable categorical token such as stale_snapshot,
// unknown_window, wrong_scope, wrong_window, or a WindowSelectionBlocker token.
func ObserveWindowBlocker(selector *ObserveWindowRequest, latest *Observation) string {
	if selector == nil {
		return "missing_selector"
	}
	if strings.TrimSpace(selector.SnapshotID) == "" {
		return "missing_snapshot"
	}
	if selector.WindowID <= 0 {
		return "invalid_window"
	}
	if latest == nil {
		return "missing_observation"
	}
	switch {
	case latest.Scope == "desktop" && latest.Desktop != nil:
		if selector.SnapshotID != latest.SnapshotID {
			return "stale_snapshot"
		}
		var target *ObservationWindow
		for i := range latest.Desktop.Windows {
			if latest.Desktop.Windows[i].WindowID == selector.WindowID {
				target = &latest.Desktop.Windows[i]
				break
			}
		}
		if target == nil {
			return "unknown_window"
		}
		return WindowSelectionBlocker(*target, latest.Desktop.VirtualScreen)
	case latest.Scope == "window" && latest.WindowID > 0:
		if selector.SnapshotID != latest.SnapshotID {
			return "stale_snapshot"
		}
		if selector.WindowID != latest.WindowID {
			return "wrong_window"
		}
		return ""
	default:
		return "wrong_scope"
	}
}

// validateObserveWindowSelection checks a provider observe_window selector
// against the latest observation without guessing or activating any window.
// From a desktop observation it returns a listed visible normal non-minimized
// non-shell window with PID and bounds. From a window observation it permits
// refreshing only that same window with the current snapshot. refresh reports
// whether the request is a same-window refresh.
func validateObserveWindowSelection(selector *ObserveWindowRequest, latest *Observation) (windowID int64, refresh bool, problem string) {
	blocker := ObserveWindowBlocker(selector, latest)
	if blocker != "" {
		return 0, false, observeWindowBlockerMessage(blocker)
	}
	if latest.Scope == "window" {
		return latest.WindowID, true, ""
	}
	return selector.WindowID, false, ""
}

func observeWindowBlockerMessage(blocker string) string {
	switch blocker {
	case "missing_selector":
		return "observe_window blocked (missing_selector): provide snapshotId and a positive windowId from the current observation; never guess; do not retry the same selector."
	case "missing_snapshot":
		return "observe_window blocked (missing_snapshot): use the latest observation snapshotId; never guess; do not retry the same selector."
	case "invalid_window":
		return "observe_window blocked (invalid_window): use a positive listed windowId from the current observation; never guess; do not retry the same selector."
	case "missing_observation":
		return "observe_window blocked (missing_observation): observe the desktop or current window first; never guess; do not retry the same selector."
	case "wrong_scope":
		return "observe_window blocked (wrong_scope): observe the desktop to select a listed window or refresh the current window observation; never guess; do not retry the same selector."
	case "stale_snapshot":
		return "observe_window blocked (stale_snapshot): use the snapshotId from the latest observation instead of an older snapshot; never guess; do not retry the stale selector."
	case "wrong_window":
		return "observe_window blocked (wrong_window): from a window observation only the same observed windowId can be refreshed; never guess; do not retry a different window."
	case "unknown_window":
		return "observe_window blocked (unknown_window): choose a listed windowId from the latest desktop observation; never guess; do not retry an unknown window."
	case "minimized":
		return "observe_window blocked (minimized): this window is minimized; choose a visible listed window or a taskbar entry instead; never guess; do not retry the minimized window."
	case "shell":
		return "observe_window blocked (shell): shell windows are not selectable; choose a visible normal application window instead; never guess; do not retry the shell window."
	case "missing_identity":
		return "observe_window blocked (missing_identity): this window has no selectable PID/window identity; choose another listed visible window; never guess; do not retry."
	case "missing_bounds":
		return "observe_window blocked (missing_bounds): this window has no usable bounds; choose another listed visible window; never guess; do not retry."
	case "off_screen":
		return "observe_window blocked (off_screen): this window is outside the observed screen; choose an on-screen visible window instead; never guess; do not retry."
	default:
		return "observe_window blocked (" + blocker + "): choose a visible selectable window from the latest observation or refresh the current window; never guess; do not retry the same selector."
	}
}

func isObservableNormalWindow(win ObservationWindow, virtualScreen ObservationRect) bool {
	return WindowSelectionBlocker(win, virtualScreen) == ""
}

func windowObservationChanged(prev, next *Observation) bool {
	if prev == nil || next == nil {
		return prev != next
	}
	if prev.Scope != next.Scope || prev.WindowID != next.WindowID ||
		prev.BoundWindowID != next.BoundWindowID || prev.GeometryRevision != next.GeometryRevision ||
		prev.Text != next.Text {
		return true
	}
	if (prev.Desktop == nil) != (next.Desktop == nil) {
		return true
	}
	if prev.Desktop != nil && !reflect.DeepEqual(*prev.Desktop, *next.Desktop) {
		return true
	}
	return !reflect.DeepEqual(prev.Elements, next.Elements)
}

func windowIntersectsRect(window, screen ObservationRect) bool {
	return window.X < screen.X+screen.Width &&
		window.X+window.Width > screen.X &&
		window.Y < screen.Y+screen.Height &&
		window.Y+window.Height > screen.Y
}
