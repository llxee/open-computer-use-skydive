package agentbackend

import (
	"reflect"
	"strings"
)

// validateObserveWindowSelection checks a provider observe_window selector
// against the latest observation without guessing or activating any window.
// From a desktop observation it returns a listed visible normal non-minimized
// non-shell window with PID and bounds. From a window observation it permits
// refreshing only that same window with the current snapshot. refresh reports
// whether the request is a same-window refresh.
func validateObserveWindowSelection(selector *ObserveWindowRequest, latest *Observation) (windowID int64, refresh bool, problem string) {
	if selector == nil {
		return 0, false, "observe_window requires snapshotId and a positive windowId from the current observation"
	}
	if strings.TrimSpace(selector.SnapshotID) == "" {
		return 0, false, "observe_window requires the latest observation snapshotId"
	}
	if selector.WindowID <= 0 {
		return 0, false, "observe_window requires a positive windowId"
	}
	if latest == nil {
		return 0, false, "observe_window requires a desktop or observed window snapshot"
	}
	if latest.Scope == "desktop" && latest.Desktop != nil {
		if selector.SnapshotID != latest.SnapshotID {
			return 0, false, "observe_window snapshotId does not match the latest desktop observation"
		}
		var target *ObservationWindow
		for i := range latest.Desktop.Windows {
			if latest.Desktop.Windows[i].WindowID == selector.WindowID {
				target = &latest.Desktop.Windows[i]
				break
			}
		}
		if target == nil {
			return 0, false, "observe_window windowId is not listed in the latest desktop observation"
		}
		if !isObservableNormalWindow(*target, latest.Desktop.VirtualScreen) {
			return 0, false, "observe_window windowId is not a visible normal non-minimized non-shell window with PID and bounds"
		}
		return target.WindowID, false, ""
	}
	if latest.Scope == "window" && latest.WindowID > 0 {
		if selector.SnapshotID != latest.SnapshotID {
			return 0, false, "observe_window snapshotId does not match the latest window observation"
		}
		if selector.WindowID != latest.WindowID {
			return 0, false, "observe_window cannot select a different window from a window observation"
		}
		return latest.WindowID, true, ""
	}
	return 0, false, "observe_window requires a desktop or observed window snapshot"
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

func isObservableNormalWindow(win ObservationWindow, virtualScreen ObservationRect) bool {
	if win.WindowID <= 0 || win.PID <= 0 || win.Bounds == nil {
		return false
	}
	if win.Bounds.Width <= 0 || win.Bounds.Height <= 0 {
		return false
	}
	if win.Minimized || win.HasTaskbar {
		return false
	}
	role := strings.TrimSpace(win.ShellRole)
	if role != "" && role != "window" {
		return false
	}
	if virtualScreen.Width > 0 && virtualScreen.Height > 0 &&
		!windowIntersectsRect(*win.Bounds, virtualScreen) {
		return false
	}
	return true
}

func windowIntersectsRect(window, screen ObservationRect) bool {
	return window.X < screen.X+screen.Width &&
		window.X+window.Width > screen.X &&
		window.Y < screen.Y+screen.Height &&
		window.Y+window.Height > screen.Y
}
