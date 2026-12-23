package agentopenai

import (
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func observationForSnapshotTest(kind, snapshotID string, indices ...int) agentbackend.ContextItem {
	elements := make([]agentbackend.ObservationElement, 0, len(indices))
	for _, idx := range indices {
		elements = append(elements, agentbackend.ObservationElement{Index: idx})
	}
	obs := &agentbackend.Observation{
		SnapshotID: snapshotID,
		Scope:      kind,
		WindowID:   10,
		Elements:   elements,
	}
	if kind == "desktop" {
		obs.Desktop = &agentbackend.ObservationDesktop{
			VirtualScreen: agentbackend.ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
		}
	}
	return agentbackend.ContextItem{Kind: agentbackend.ContextObservation, Observation: obs}
}

func TestActionTargetSchemaSnapshotIDOptionalButRequiredFieldsStay(t *testing.T) {
	perform := findChatTool(t, "perform_action")
	props := perform.Function.Parameters["properties"].(map[string]any)
	target := props["target"].(map[string]any)
	required := target["required"].([]string)
	if len(required) != 1 || required[0] != "kind" {
		t.Fatalf("target required = %#v, want only kind (snapshotId optional)", required)
	}
	targetProps := target["properties"].(map[string]any)
	snapshot := targetProps["snapshotId"].(map[string]any)
	if snapshot["type"] != "string" {
		t.Fatalf("snapshotId schema = %#v", snapshot)
	}
	desc := target["description"].(string)
	if !strings.Contains(desc, "snapshotId is optional") || !strings.Contains(desc, "latest observation snapshotId") {
		t.Fatalf("target description missing optional snapshotId guidance: %s", desc)
	}
	anyOf := target["anyOf"].([]any)
	if len(anyOf) != 2 {
		t.Fatalf("target anyOf = %#v", anyOf)
	}
	elementBranch := anyOf[0].(map[string]any)
	elementRequired := elementBranch["required"].([]string)
	if len(elementRequired) != 1 || elementRequired[0] != "elementIndex" {
		t.Fatalf("element/desktopElement branch required = %#v, want elementIndex", elementRequired)
	}
	pointBranch := anyOf[1].(map[string]any)
	pointRequired := pointBranch["required"].([]string)
	if len(pointRequired) != 2 || pointRequired[0] != "x" || pointRequired[1] != "y" {
		t.Fatalf("desktopPoint branch required = %#v, want x,y", pointRequired)
	}
}

func TestCheckObservationTargetsFillsOmittedSnapshotIDForAllActionTargets(t *testing.T) {
	window := observationForSnapshotTest("window", "snap_w", 0, 3)
	desktop := observationForSnapshotTest("desktop", "snap_d", 0)
	cases := []struct {
		name       string
		args       string
		obs        agentbackend.ContextItem
		wantSnap   string
		wantFields map[string]any
	}{
		{
			"press_key element",
			`{"type":"press_key","target":{"kind":"element","elementIndex":3},"params":{"method":"auto","key":"enter"}}`,
			window, "snap_w", map[string]any{"kind": "element", "elementIndex": float64(3)},
		},
		{
			"type_text element",
			`{"type":"type_text","target":{"kind":"element","elementIndex":0},"params":{"method":"auto","text":"hi"}}`,
			window, "snap_w", map[string]any{"kind": "element", "elementIndex": float64(0)},
		},
		{
			"set_value element",
			`{"type":"set_value","target":{"kind":"element","elementIndex":0},"params":{"value":"filled"}}`,
			window, "snap_w", map[string]any{"kind": "element", "elementIndex": float64(0)},
		},
		{
			"click element",
			`{"type":"click","target":{"kind":"element","elementIndex":0},"params":{"method":"auto","button":"left","clickCount":1}}`,
			window, "snap_w", map[string]any{"kind": "element", "elementIndex": float64(0)},
		},
		{
			"scroll element",
			`{"type":"scroll","target":{"kind":"element","elementIndex":0},"params":{"direction":"down","pages":1}}`,
			window, "snap_w", map[string]any{"kind": "element", "elementIndex": float64(0)},
		},
		{
			"click desktopPoint",
			`{"type":"click","target":{"kind":"desktopPoint","x":120,"y":240},"params":{"method":"auto","button":"left","clickCount":1}}`,
			desktop, "snap_d", map[string]any{"kind": "desktopPoint", "x": float64(120), "y": float64(240)},
		},
		{
			"hover desktopElement",
			`{"type":"hover","target":{"kind":"desktopElement","elementIndex":0},"params":{"method":"auto","durationMs":300}}`,
			desktop, "snap_d", map[string]any{"kind": "desktopElement", "elementIndex": float64(0)},
		},
		{
			"drag desktopPoint",
			`{"type":"drag","target":{"kind":"desktopPoint","x":10,"y":20},"params":{"method":"auto","button":"left","toX":100,"toY":200,"durationMs":300}}`,
			desktop, "snap_d", map[string]any{"kind": "desktopPoint", "x": float64(10), "y": float64(20)},
		},
		{
			"move desktopElement",
			`{"type":"move","target":{"kind":"desktopElement","elementIndex":0},"params":{"method":"auto","speedPxPerSec":900}}`,
			desktop, "snap_d", map[string]any{"kind": "desktopElement", "elementIndex": float64(0)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			turn, err := parseToolCall("perform_action", []byte(tc.args))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if _, exists := turn.Action.Target["snapshotId"]; exists {
				t.Fatalf("parse should keep omitted snapshotId absent before observation: %#v", turn.Action.Target)
			}
			got := checkObservationTargets(turn, []agentbackend.ContextItem{tc.obs})
			if got.ToolError != nil || got.Action == nil {
				t.Fatalf("unexpected rejected turn: %+v", got)
			}
			if got.Action.Target["snapshotId"] != tc.wantSnap {
				t.Fatalf("snapshotId = %#v, want %q", got.Action.Target["snapshotId"], tc.wantSnap)
			}
			for key, want := range tc.wantFields {
				if got.Action.Target[key] != want {
					t.Fatalf("target[%q] = %#v, want %#v", key, got.Action.Target[key], want)
				}
			}
		})
	}
}

func TestCheckObservationTargetsExplicitInvalidOrStaleSnapshotIDNeverOverwritten(t *testing.T) {
	obs := observationForSnapshotTest("window", "snap_new", 0)
	t.Run("stale single", func(t *testing.T) {
		turn, err := parseToolCall("perform_action", []byte(`{"type":"click","target":{"kind":"element","snapshotId":"snap_old","elementIndex":0}}`))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		target := turn.Action.Target
		got := checkObservationTargets(turn, []agentbackend.ContextItem{obs})
		if got.ToolError == nil || got.ToolError.Tool != "perform_action" || got.Action != nil {
			t.Fatalf("stale snapshot should become ToolError: %+v", got)
		}
		if target["snapshotId"] != "snap_old" {
			t.Fatalf("explicit stale snapshotId was overwritten: %#v", target)
		}
		if !strings.Contains(got.ToolError.Message, "latest observation snapshotId") {
			t.Fatalf("stale message = %q", got.ToolError.Message)
		}
	})
	t.Run("invalid direct empty", func(t *testing.T) {
		target := map[string]any{"kind": "element", "snapshotId": "", "elementIndex": float64(0)}
		action := agentbackend.Action{Type: agentbackend.ActionClick, Target: target}
		got := checkObservationTargets(agentbackend.ProviderTurn{Action: &action}, []agentbackend.ContextItem{obs})
		if got.ToolError == nil || got.ToolError.Tool != "perform_action" || got.Action != nil {
			t.Fatalf("empty snapshot should become ToolError: %+v", got)
		}
		if target["snapshotId"] != "" {
			t.Fatalf("explicit invalid snapshotId was overwritten: %#v", target)
		}
	})
	t.Run("invalid direct non-string", func(t *testing.T) {
		target := map[string]any{"kind": "element", "snapshotId": float64(42), "elementIndex": float64(0)}
		action := agentbackend.Action{Type: agentbackend.ActionClick, Target: target}
		got := checkObservationTargets(agentbackend.ProviderTurn{Action: &action}, []agentbackend.ContextItem{obs})
		if got.ToolError == nil || got.Action != nil {
			t.Fatalf("non-string snapshot should become ToolError: %+v", got)
		}
		if target["snapshotId"] != float64(42) {
			t.Fatalf("explicit invalid snapshotId was overwritten: %#v", target)
		}
	})
	t.Run("parse rejects explicit invalid", func(t *testing.T) {
		for _, args := range []string{
			`{"type":"click","target":{"kind":"element","snapshotId":"","elementIndex":0}}`,
			`{"type":"click","target":{"kind":"element","snapshotId":42,"elementIndex":0}}`,
		} {
			if _, err := parseToolCall("perform_action", []byte(args)); err == nil || !strings.Contains(err.Error(), "target.snapshotId must be a non-empty string") {
				t.Fatalf("parse %s error = %v", args, err)
			}
		}
		if _, err := parseToolCall("perform_actions", []byte(`{"actions":[{"type":"click","target":{"kind":"element","snapshotId":"","elementIndex":0}}]}`)); err == nil || !strings.Contains(err.Error(), "step 1") || !strings.Contains(err.Error(), "target.snapshotId must be a non-empty string") {
			t.Fatalf("batch invalid snapshot error = %v", err)
		}
	})
	t.Run("stale batch leaves omitted step unfilled and explicit unchanged", func(t *testing.T) {
		turn, err := parseToolCall("perform_actions", []byte(`{"actions":[
			{"type":"set_value","target":{"kind":"element","elementIndex":0},"params":{"value":"hello"}},
			{"type":"press_key","target":{"kind":"element","snapshotId":"snap_old","elementIndex":0},"params":{"key":"enter"}}
		]}`))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		omittedTarget := turn.Actions[0].Target
		staleTarget := turn.Actions[1].Target
		got := checkObservationTargets(turn, []agentbackend.ContextItem{obs})
		if got.ToolError == nil || got.ToolError.Tool != "perform_actions" || len(got.Actions) != 0 {
			t.Fatalf("stale batch snapshot should become ToolError: %+v", got)
		}
		if _, exists := omittedTarget["snapshotId"]; exists {
			t.Fatalf("omitted target was filled on rejected batch: %#v", omittedTarget)
		}
		if staleTarget["snapshotId"] != "snap_old" {
			t.Fatalf("explicit stale batch snapshotId was overwritten: %#v", staleTarget)
		}
	})
}

func TestCheckObservationTargetsOmittedSnapshotRejectsWrongScopeAndMissingContext(t *testing.T) {
	window := observationForSnapshotTest("window", "snap_w", 0)
	desktop := observationForSnapshotTest("desktop", "snap_d", 0)
	wrongScope := []struct {
		name string
		args string
		obs  agentbackend.ContextItem
		want string
	}{
		{"desktop click element", `{"type":"click","target":{"kind":"element","elementIndex":0}}`, desktop, "Desktop has shell targets only"},
		{"desktop press_key element", `{"type":"press_key","target":{"kind":"element","elementIndex":0},"params":{"key":"enter"}}`, desktop, "Desktop has shell targets only"},
		{"window click desktopPoint", `{"type":"click","target":{"kind":"desktopPoint","x":10,"y":20}}`, window, "Window observation requires kind=element"},
		{"window click desktopElement", `{"type":"click","target":{"kind":"desktopElement","elementIndex":0}}`, window, "Window observation requires kind=element"},
		{"window hover desktopPoint", `{"type":"hover","target":{"kind":"desktopPoint","x":10,"y":20}}`, window, "Window observation requires kind=element"},
	}
	for _, tc := range wrongScope {
		t.Run(tc.name, func(t *testing.T) {
			turn, err := parseToolCall("perform_action", []byte(tc.args))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got := checkObservationTargets(turn, []agentbackend.ContextItem{tc.obs})
			if got.ToolError == nil || got.ToolError.Tool != "perform_action" || got.Action != nil {
				t.Fatalf("wrong scope should become ToolError: %+v", got)
			}
			if !strings.Contains(got.ToolError.Message, tc.want) {
				t.Fatalf("message = %q, want containing %q", got.ToolError.Message, tc.want)
			}
		})
	}
	t.Run("wrong scope batch", func(t *testing.T) {
		turn, err := parseToolCall("perform_actions", []byte(`{"actions":[{"type":"click","target":{"kind":"desktopPoint","x":10,"y":20}}]}`))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got := checkObservationTargets(turn, []agentbackend.ContextItem{window})
		if got.ToolError == nil || got.ToolError.Tool != "perform_actions" || len(got.Actions) != 0 || !strings.Contains(got.ToolError.Message, "Window observation requires kind=element") {
			t.Fatalf("wrong scope batch = %+v", got)
		}
	})
	t.Run("missing elementIndex still rejected", func(t *testing.T) {
		turn, err := parseToolCall("perform_action", []byte(`{"type":"press_key","target":{"kind":"element"},"params":{"key":"enter"}}`))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got := checkObservationTargets(turn, []agentbackend.ContextItem{window})
		if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, "No such index") {
			t.Fatalf("missing elementIndex = %+v", got)
		}
	})
	t.Run("missing observation fails closed", func(t *testing.T) {
		contexts := []struct {
			name string
			ctx  []agentbackend.ContextItem
		}{
			{"empty history", nil},
			{"non-observation history", []agentbackend.ContextItem{{Kind: agentbackend.ContextImages}}},
			{"observation without snapshotId", []agentbackend.ContextItem{observationForSnapshotTest("window", "", 0)}},
		}
		for _, tc := range contexts {
			t.Run(tc.name, func(t *testing.T) {
				turn, err := parseToolCall("perform_action", []byte(`{"type":"click","target":{"kind":"element","elementIndex":0}}`))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				got := checkObservationTargets(turn, tc.ctx)
				if got.ToolError == nil || got.ToolError.Tool != "perform_action" || got.Action != nil {
					t.Fatalf("missing observation should fail closed: %+v", got)
				}
				if !strings.Contains(got.ToolError.Message, "observation") {
					t.Fatalf("message = %q", got.ToolError.Message)
				}
				batch, err := parseToolCall("perform_actions", []byte(`{"actions":[
					{"type":"set_value","target":{"kind":"element","elementIndex":0},"params":{"value":"hello"}},
					{"type":"press_key","target":{"kind":"element","elementIndex":0},"params":{"key":"enter"}}
				]}`))
				if err != nil {
					t.Fatalf("parse batch: %v", err)
				}
				gotBatch := checkObservationTargets(batch, tc.ctx)
				if gotBatch.ToolError == nil || gotBatch.ToolError.Tool != "perform_actions" || len(gotBatch.Actions) != 0 {
					t.Fatalf("missing observation batch should fail closed: %+v", gotBatch)
				}
			})
		}
	})
	t.Run("wait does not need observation", func(t *testing.T) {
		turn, err := parseToolCall("perform_action", []byte(`{"type":"wait","params":{"durationMs":100}}`))
		if err != nil {
			t.Fatalf("parse wait: %v", err)
		}
		got := checkObservationTargets(turn, nil)
		if got.ToolError != nil || got.Action == nil {
			t.Fatalf("wait should not require observation: %+v", got)
		}
		batch, err := parseToolCall("perform_actions", []byte(`{"actions":[{"type":"wait","params":{"durationMs":100}}]}`))
		if err != nil {
			t.Fatalf("parse wait batch: %v", err)
		}
		gotBatch := checkObservationTargets(batch, nil)
		if gotBatch.ToolError != nil || len(gotBatch.Actions) != 1 {
			t.Fatalf("wait batch should not require observation: %+v", gotBatch)
		}
	})
}

func TestBatchOmittedSnapshotIDsResolveSetValueThenPressKeySameElement(t *testing.T) {
	obs := observationForSnapshotTest("window", "snap_w", 4)
	turn, err := parseToolCall("perform_actions", []byte(`{"actions":[
		{"type":"set_value","target":{"kind":"element","elementIndex":4},"params":{"value":"hello"}},
		{"type":"press_key","target":{"kind":"element","elementIndex":4},"params":{"method":"auto","key":"enter"}}
	]}`))
	if err != nil {
		t.Fatalf("parse omitted snapshot batch: %v", err)
	}
	if len(turn.Actions) != 2 {
		t.Fatalf("actions = %+v", turn.Actions)
	}
	for i, action := range turn.Actions {
		if _, exists := action.Target["snapshotId"]; exists {
			t.Fatalf("action %d snapshotId should be omitted before observation: %#v", i, action.Target)
		}
	}
	got := checkObservationTargets(turn, []agentbackend.ContextItem{obs})
	if got.ToolError != nil || len(got.Actions) != 2 {
		t.Fatalf("batch with omitted snapshotIds rejected: %+v", got)
	}
	if got.Actions[0].Type != agentbackend.ActionSetValue || got.Actions[1].Type != agentbackend.ActionPressKey {
		t.Fatalf("action types = %q, %q", got.Actions[0].Type, got.Actions[1].Type)
	}
	for i, action := range got.Actions {
		if action.Target["snapshotId"] != "snap_w" {
			t.Fatalf("action %d snapshotId = %#v, want snap_w", i, action.Target["snapshotId"])
		}
		if action.Target["elementIndex"] != float64(4) || action.Target["kind"] != "element" {
			t.Fatalf("action %d target = %#v", i, action.Target)
		}
	}
	if got.Actions[0].Params["value"] != "hello" || got.Actions[1].Params["key"] != "enter" {
		t.Fatalf("params changed: %#v / %#v", got.Actions[0].Params, got.Actions[1].Params)
	}

	// Mixed explicit-latest and omitted IDs both resolve to the same latest snapshot.
	mixed, err := parseToolCall("perform_actions", []byte(`{"actions":[
		{"type":"set_value","target":{"kind":"element","snapshotId":"snap_w","elementIndex":4},"params":{"value":"hello"}},
		{"type":"press_key","target":{"kind":"element","elementIndex":4},"params":{"key":"enter"}}
	]}`))
	if err != nil {
		t.Fatalf("parse mixed explicit/omitted batch: %v", err)
	}
	gotMixed := checkObservationTargets(mixed, []agentbackend.ContextItem{obs})
	if gotMixed.ToolError != nil || len(gotMixed.Actions) != 2 {
		t.Fatalf("mixed explicit/omitted batch rejected: %+v", gotMixed)
	}
	for i, action := range gotMixed.Actions {
		if action.Target["snapshotId"] != "snap_w" {
			t.Fatalf("mixed action %d snapshotId = %#v", i, action.Target["snapshotId"])
		}
	}
}

func TestSystemPromptOmittedSnapshotWindowRefreshAndFinishGuidance(t *testing.T) {
	for _, want := range []string{
		"target.snapshotId is optional",
		"resolves only from the latest observation snapshotId",
		"stale or invalid explicit IDs are rejected and never overwritten",
		"Never omit elementIndex",
		"current desktop snapshotId",
		"current snapshotId/windowId from the latest observation",
		"do not repeat unchanged calls or retry a rejected call repeatedly",
		"finish directly instead of adding an extra show_overlay",
	} {
		if !strings.Contains(systemProtocolPrompt, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
	overlay := findChatTool(t, "finish")
	if !strings.Contains(overlay.Function.Description, "without an extra show_overlay") {
		t.Fatalf("finish description missing direct-finish guidance: %s", overlay.Function.Description)
	}
}
