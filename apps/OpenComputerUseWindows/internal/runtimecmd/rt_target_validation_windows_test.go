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

func TestEnterReorderRequiresUniqueStableControl(t *testing.T) {
	edit := rtObservedElement{Index: 1, RuntimeID: []string{"42", "7"}, ControlType: "ControlType.Edit", AutomationID: "address", NameDigest: "sha256:abc", Frame: rtcore.Rect{Width: 120, Height: 20}}
	snap := &rtSnapshot{id: "snap_1", windowID: 90, pid: 42, elements: []rtObservedElement{{Index: 0}, edit}}
	act := rtcore.ParsedAction{Type: "press_key", Target: map[string]any{"kind": "element", "elementIndex": int64(1)}, Params: map[string]any{"key": "enter"}}
	shifted := edit
	shifted.Index = 0
	shifted.Value = "new text"
	obs := rtObservedWindow{WindowID: 90, PID: 42, Elements: []rtObservedElement{shifted}}
	id, moved, err := validateWindowAction(snap, act, &obs, true)
	if err != nil || !moved || id.Element == nil || id.Element.Index != 1 || obs.Elements[0].Index != 0 {
		t.Fatal("same control should retain its logical identity")
	}
	for _, name := range []string{"v1", "click", "chord", "pid", "window", "duplicate", "different runtime id", "geometry", "name", "class", "missing runtime id"} {
		t.Run(name, func(t *testing.T) {
			a, o, s := act, obs, *snap
			o.Elements = []rtObservedElement{shifted}
			s.elements = append([]rtObservedElement(nil), snap.elements...)
			switch name {
			case "click":
				a.Type = "click"
			case "chord":
				a.Params = map[string]any{"key": "ctrl+enter"}
			case "pid":
				o.PID++
			case "window":
				o.WindowID++
			case "duplicate":
				dup := shifted
				dup.Index = 2
				o.Elements = append(o.Elements, rtObservedElement{Index: 1}, dup)
			case "different runtime id":
				o.Elements[0].RuntimeID = []string{"42", "8"}
			case "geometry":
				o.Elements[0].Frame.X++
			case "name":
				o.Elements[0].NameDigest = "changed"
			case "class":
				o.WindowClass = "other"
			case "missing runtime id":
				s.elements[1].RuntimeID = nil
				o.Elements[0].RuntimeID = nil
			}
			if _, moved, err := validateWindowAction(&s, a, &o, name != "v1"); err == nil || moved {
				t.Fatal("must not rebind")
			}
		})
	}
}

func TestFreshDesktopElementMatchAllowsStableIdentityAcrossIndexShift(t *testing.T) {
	expected := rtDesktopElement{
		Index:        2,
		WindowID:     100,
		RuntimeID:    []string{"42", "7"},
		ControlType:  "ControlType.Button",
		AutomationID: "browserIcon",
		NameDigest:   "sha256:abc",
		Name:         "Browser",
		Frame:        rtcore.Rect{X: 10, Y: 20, Width: 40, Height: 40},
	}
	shifted := expected
	shifted.Index = 3
	other := rtDesktopElement{
		Index:        2,
		WindowID:     100,
		RuntimeID:    []string{"99", "1"},
		ControlType:  "ControlType.Button",
		AutomationID: "other",
		NameDigest:   "sha256:def",
		Name:         "Other",
		Frame:        rtcore.Rect{X: 60, Y: 20, Width: 40, Height: 40},
	}
	got := findFreshDesktopElement(expected, []rtDesktopElement{other, shifted})
	if got == nil || got.Index != 3 || got.AutomationID != "browserIcon" {
		t.Fatalf("shifted element match = %+v, want index 3 browserIcon", got)
	}
	// A genuinely different element at the old index must not match.
	if got := findFreshDesktopElement(expected, []rtDesktopElement{other}); got != nil {
		t.Fatalf("unexpected match for changed element: %+v", got)
	}
}
