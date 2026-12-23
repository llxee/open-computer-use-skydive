package agentbackend

import "strings"

// validateObserveWindowSelection checks a provider observe_window selector
// against the latest desktop observation without guessing or activating any
// window. It returns a stable window ID only for a listed visible normal
// non-minimized non-shell window with PID and bounds.
func validateObserveWindowSelection(selector *ObserveWindowRequest, latest *Observation) (int64, string) {
	if selector == nil {
		return 0, "observe_window requires snapshotId and a positive windowId from the current desktop"
	}
	if strings.TrimSpace(selector.SnapshotID) == "" {
		return 0, "observe_window requires the latest desktop observation snapshotId"
	}
	if selector.WindowID <= 0 {
		return 0, "observe_window requires a positive windowId from the latest desktop observation"
	}
	if latest == nil || latest.Scope != "desktop" || latest.Desktop == nil {
		return 0, "observe_window requires a desktop observation snapshot"
	}
	if selector.SnapshotID != latest.SnapshotID {
		return 0, "observe_window snapshotId does not match the latest desktop observation"
	}
	var target *ObservationWindow
	for i := range latest.Desktop.Windows {
		if latest.Desktop.Windows[i].WindowID == selector.WindowID {
			target = &latest.Desktop.Windows[i]
			break
		}
	}
	if target == nil {
		return 0, "observe_window windowId is not listed in the latest desktop observation"
	}
	if !isObservableNormalWindow(*target, latest.Desktop.VirtualScreen) {
		return 0, "observe_window windowId is not a visible normal non-minimized non-shell window with PID and bounds"
	}
	return target.WindowID, ""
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
