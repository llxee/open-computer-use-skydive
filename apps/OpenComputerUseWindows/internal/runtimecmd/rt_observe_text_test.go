//go:build windows

package runtimecmd

import (
	"strings"
	"testing"
)

func TestBuildObservationTextUnnamedActionableControls(t *testing.T) {
	elements := []rtObservedElement{
		{Index: 1, ControlType: "ControlType.Group", Actions: []string{"ScrollIntoView"}},
		{Index: 2, AutomationID: "nav-searchform", ControlType: "ControlType.Group", Actions: []string{"ScrollIntoView"}},
		{Index: 3, ControlType: "ControlType.Edit", Actions: []string{"ScrollIntoView", "SetValue"}},
		{Index: 4, Name: "IPv4 地址", Value: "192.0.2.1", ControlType: "ControlType.Edit", Actions: []string{"SetValue"}},
		{Index: 5, ControlType: "ControlType.Group", Actions: []string{"Invoke", "ScrollIntoView"}},
	}
	text := buildObservationText(elements)
	for _, want := range []string{
		"[3] Edit actions=SetValue",
		"[4] Edit name=IPv4 地址 value=192.0.2.1",
		"[5] Group actions=Invoke",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("observation text missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"[1]", "[2]"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("scroll-only unnamed control %q should be omitted:\n%s", unwanted, text)
		}
	}
	if strings.Contains(text, "[4] Edit automationId") || strings.Contains(text, "IPv4 地址 actions=") {
		t.Fatalf("named line should keep the compact name/value form:\n%s", text)
	}
}

func TestCompactObservedElementIncludesActionableUnnamedControls(t *testing.T) {
	search := rtObservedElement{Index: 5, ControlType: "ControlType.Group", Actions: []string{"Invoke", "ScrollIntoView"}}
	if !isCompactObservedElement(search) {
		t.Fatal("unnamed Invoke control must be kept in compact elements")
	}
	compact := compactV02ElementResponse(search)
	actions, ok := compact["actions"].([]string)
	if !ok || len(actions) != 1 || actions[0] != "Invoke" {
		t.Fatalf("compact actions = %#v", compact["actions"])
	}
	scrollOnly := rtObservedElement{Index: 6, ControlType: "ControlType.Group", Actions: []string{"ScrollIntoView"}}
	if isCompactObservedElement(scrollOnly) {
		t.Fatal("scroll-only unnamed control should not be kept in compact elements")
	}
}
