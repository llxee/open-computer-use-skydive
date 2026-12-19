//go:build windows

package runtimecmd

import (
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
)

// A native consent/confirm dialog takes foreground focus while it is open.
// Post-confirmation target validation must not reject an otherwise unchanged
// target merely because focusedSummary moved away from the target window.
func TestRealtimeTargetValidationIgnoresFocusChange(t *testing.T) {
	bounds := rtcore.Rect{X: 100, Y: 120, Width: 800, Height: 600}
	element := rtObservedElement{
		Index:        0,
		RuntimeID:    []string{"42", "7"},
		ControlType:  "ControlType.Button",
		AutomationID: "submit",
		NameDigest:   "sha256:abc",
		Frame:        rtcore.Rect{X: 10, Y: 20, Width: 80, Height: 32},
	}
	snap := &rtSnapshot{
		id:             "snap_1",
		windowID:       100,
		pid:            4242,
		windowBounds:   bounds,
		elements:       []rtObservedElement{element},
		focusedSummary: "button submit",
	}
	observed := &rtObservedWindow{
		WindowID:       100,
		PID:            4242,
		WindowBounds:   bounds,
		Elements:       []rtObservedElement{element},
		FocusedSummary: "",
	}
	target := map[string]any{
		"kind":         "element",
		"snapshotId":   "snap_1",
		"elementIndex": int64(0),
	}
	identity, rtErr := validateTargetAgainstObserved(snap, target, observed)
	if rtErr != nil {
		t.Fatalf("focus change must not fail target validation, got %+v", rtErr)
	}
	if identity.Element == nil || identity.Element.ControlType != "ControlType.Button" {
		t.Fatalf("unexpected identity: %+v", identity)
	}

	// Genuine target geometry movement must still be rejected.
	moved := *observed
	moved.WindowBounds = rtcore.Rect{X: 500, Y: 120, Width: 800, Height: 600}
	if _, err := validateTargetAgainstObserved(snap, target, &moved); err == nil || err.OcuCode != "action/stale_target" {
		t.Fatalf("moved window must still be stale, got %+v", err)
	}
}
