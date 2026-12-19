package runtimeadapters

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestObserveWindowElementsMapping(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{WindowID: 777, MaxElements: 1000, TextLimit: 4000})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"snapshotId":          "snap_1",
			"observationRevision": 4,
			"geometryRevision":    2,
			"observedAt":          "2026-12-20T11:59:00Z",
			"windowId":            555,
			"focusedSummary":      "fixture",
			"elements": []any{
				map[string]any{
					"index":        2,
					"runtimeId":    []string{"42", "7"},
					"controlType":  "ControlType.Button",
					"automationId": "verifyButton",
					"nameDigest":   "sha256:abcd",
					"actions":      []string{"SetValue", "ScrollIntoView"},
					"frame":        map[string]any{"x": 1, "y": 2, "width": 300, "height": 40},
					"windowHandle": 99,
				},
			},
		}, nil
	})

	obs, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.WindowID != 555 || len(obs.Elements) != 1 {
		t.Fatalf("Observation = %+v", obs)
	}
	el := obs.Elements[0]
	if el.Index != 2 || el.ControlType != "ControlType.Button" || el.AutomationID != "verifyButton" || el.NameDigest != "sha256:abcd" {
		t.Fatalf("element = %+v", el)
	}
	if el.Frame == nil || *el.Frame != (agentbackend.ObservationRect{X: 1, Y: 2, Width: 300, Height: 40}) {
		t.Fatalf("frame = %+v", el.Frame)
	}
	if el.WindowHandle == nil || *el.WindowHandle != 99 || len(el.RuntimeID) != 2 || el.RuntimeID[0] != "42" {
		t.Fatalf("element handle/runtimeId = %+v", el)
	}
	if len(el.Actions) != 2 || el.Actions[0] != "SetValue" || el.Actions[1] != "ScrollIntoView" {
		t.Fatalf("element actions = %+v", el.Actions)
	}
	calls := fake.callsFor("observe")
	params := decodeRawObject(t, calls[0].Params)
	if got := jsonNumberString(t, params["windowId"]); got != "777" {
		t.Fatalf("fallback observe windowId = %s", got)
	}
	if got := jsonNumberString(t, params["maxElements"]); got != "1000" {
		t.Fatalf("observe maxElements = %s", got)
	}
	if got := jsonNumberString(t, params["textLimit"]); got != "4000" {
		t.Fatalf("observe textLimit = %s", got)
	}

	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{WindowID: 888, IncludeImage: true}); err != nil {
		t.Fatalf("Observe explicit window: %v", err)
	}
	calls = fake.callsFor("observe")
	params = decodeRawObject(t, calls[1].Params)
	if got := jsonNumberString(t, params["windowId"]); got != "888" {
		t.Fatalf("explicit observe windowId = %s", got)
	}
	if params["includeImage"] != true {
		t.Fatalf("includeImage = %#v", params["includeImage"])
	}

	before := len(fake.callsFor("observe"))
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{WindowID: -1}); err == nil {
		t.Fatal("negative request windowId must be rejected")
	}
	if len(fake.callsFor("observe")) != before {
		t.Fatal("invalid windowId must not issue observe RPC")
	}
	if _, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{WindowID: -2}); err == nil {
		t.Fatal("negative fallback WindowID must be rejected")
	}
	if _, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxElements: 1001}); err == nil {
		t.Fatal("MaxElements above 1000 must be rejected")
	}
	if _, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{TextLimit: 10001}); err == nil {
		t.Fatal("TextLimit above 10000 must be rejected")
	}
}

func TestObserveMalformedElementsRejected(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	cases := []any{
		map[string]any{"index": 1, "frame": map[string]any{"x": 0, "y": 0, "width": 10}},
		map[string]any{"index": -1, "frame": map[string]any{"x": 0, "y": 0, "width": 10, "height": 10}},
		map[string]any{"index": 1, "frame": map[string]any{"x": 0, "y": 0, "width": -3, "height": 10}},
		map[string]any{"index": 1, "actions": []any{"NotAnAction"}},
		map[string]any{"index": 1, "actions": []any{"SetValue", "", "Invoke"}},
		"not-an-object",
	}
	for i, rawEl := range cases {
		fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{
				"snapshotId":          "snap_1",
				"observationRevision": 1,
				"geometryRevision":    1,
				"windowId":            10,
				"elements":            []any{rawEl},
			}, nil
		})
		if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{}); err == nil {
			t.Fatalf("case %d: malformed elements were accepted", i)
		}
	}
}
