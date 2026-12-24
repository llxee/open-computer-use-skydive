package agentopenai

import (
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestPerformActionSchemaAllowsDesktopPointOnlyForClick(t *testing.T) {
	var perform *chatTool
	for _, tool := range chatTools() {
		if tool.Function.Name == "perform_action" {
			copy := tool
			perform = &copy
		}
	}
	if perform == nil {
		t.Fatal("perform_action tool missing")
	}
	props := perform.Function.Parameters["properties"].(map[string]any)
	types := props["type"].(map[string]any)["enum"].([]string)
	for _, typ := range types {
		if typ == "launch_app" || typ == "global" {
			t.Fatalf("perform_action type enum exposed forbidden action %q", typ)
		}
	}
	seenHover, seenDrag, seenMove := false, false, false
	for _, typ := range types {
		if typ == "hover" {
			seenHover = true
		}
		if typ == "drag" {
			seenDrag = true
		}
		if typ == "move" {
			seenMove = true
		}
	}
	if !seenHover || !seenDrag || !seenMove {
		t.Fatalf("perform_action type enum missing hover/drag/move: %#v", types)
	}
	target := props["target"].(map[string]any)
	targetProps := target["properties"].(map[string]any)
	kinds := targetProps["kind"].(map[string]any)["enum"].([]string)
	if len(kinds) != 3 || kinds[0] != "element" || kinds[1] != "desktopPoint" || kinds[2] != "desktopElement" {
		t.Fatalf("target kinds = %#v", kinds)
	}
	x := targetProps["x"].(map[string]any)
	if x["minimum"] != -100000 || x["maximum"] != 100000 {
		t.Fatalf("desktopPoint x bounds = %#v", x)
	}
	params := props["params"].(map[string]any)
	paramProps := params["properties"].(map[string]any)
	methodEnum := paramProps["method"].(map[string]any)["enum"].([]string)
	if len(methodEnum) != 1 || methodEnum[0] != "auto" {
		t.Fatalf("click method enum = %#v, want only auto", methodEnum)
	}
	wait := paramProps["waitForWindowMs"].(map[string]any)
	if wait["minimum"] != 0 || wait["maximum"] != 15000 {
		t.Fatalf("waitForWindowMs schema = %#v", wait)
	}
	speed := paramProps["speedPxPerSec"].(map[string]any)
	if speed["minimum"] != 50 || speed["maximum"] != 20000 {
		t.Fatalf("speedPxPerSec schema = %#v", speed)
	}
	// show_overlay tool must remain present alongside the additive schema.
	hasOverlay := false
	for _, tool := range chatTools() {
		if tool.Function.Name == "show_overlay" {
			hasOverlay = true
		}
	}
	if !hasOverlay {
		t.Fatal("show_overlay tool lost")
	}
	if !strings.Contains(systemProtocolPrompt, "desktopPoint") || !strings.Contains(systemProtocolPrompt, "windowDiscovery") {
		t.Fatal("system prompt missing desktop opening guidance")
	}
	if !strings.Contains(systemProtocolPrompt, "toX") || !strings.Contains(systemProtocolPrompt, "Hover, drag and move") || !strings.Contains(systemProtocolPrompt, "speedPxPerSec") {
		t.Fatal("system prompt missing desktop hover/drag/move guidance")
	}
	if !strings.Contains(systemProtocolPrompt, "launch_app") {
		t.Fatal("system prompt should explicitly reference the launch_app non-goal")
	}
}

func TestParseDesktopPointPerformAction(t *testing.T) {
	turn, err := parseToolCall("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","snapshotId":"snap_3","x":-120,"y":400},"params":{"method":"auto","button":"left","clickCount":1,"waitForWindowMs":1000}}`))
	if err != nil {
		t.Fatalf("parse desktopPoint: %v", err)
	}
	if turn.Action == nil || turn.Action.Type != agentbackend.ActionClick {
		t.Fatalf("turn = %+v", turn)
	}
	if turn.Action.Target["kind"] != "desktopPoint" || turn.Action.Target["snapshotId"] != "snap_3" {
		t.Fatalf("target = %#v", turn.Action.Target)
	}
	if turn.Action.Params["waitForWindowMs"] != float64(1000) {
		t.Fatalf("params = %#v", turn.Action.Params)
	}
}

func TestBuildMessagesIncludesDesktopObservation(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	obs := &agentbackend.Observation{
		SnapshotID:          "snap_5",
		ObservationRevision: 2,
		GeometryRevision:    1,
		ObservedAt:          now,
		WindowID:            100,
		Scope:               "desktop",
		Text:                "[0] window=900 Button name=Start",
		Desktop: &agentbackend.ObservationDesktop{
			VirtualScreen:    agentbackend.ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
			TaskbarPresent:   true,
			StartMenuVisible: false,
			DesktopPresent:   true,
			ForegroundWindow: &agentbackend.ObservationWindow{
				WindowID: 100, PID: 4242, ProcessName: "notepad", WindowTitle: "Test Window",
				WindowClass: "Notepad", Bounds: &agentbackend.ObservationRect{X: 100, Y: 100, Width: 800, Height: 600},
				Foreground: true, ShellRole: "window",
			},
			Windows: []agentbackend.ObservationWindow{
				{WindowID: 900, PID: 500, ProcessName: "explorer", WindowClass: "Shell_TrayWnd", HasTaskbar: true, ShellRole: "taskbar", Bounds: &agentbackend.ObservationRect{X: 0, Y: 1040, Width: 1920, Height: 40}},
			},
			Limitations: []string{"shell_uwp_best_effort"},
		},
		Elements: []agentbackend.ObservationElement{
			{Index: 0, WindowID: 900, ControlType: "ControlType.Button", AutomationID: "StartButton", Name: "Start", Frame: &agentbackend.ObservationRect{X: 10, Y: 1045, Width: 30, Height: 30}},
		},
	}
	req := agentbackend.ProviderRequest{
		Input: "open the fixture app",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: obs},
		},
	}
	msgs, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if len(msgs) < 2 {
		t.Fatalf("messages = %#v", msgs)
	}
	content, _ := msgs[1].Content.(string)
	for _, want := range []string{
		"snapshotId=snap_5", "scope=desktop", "virtualScreen={x:0,y:0,width:1920,height:1080}",
		"foregroundWindow: ", "\"processName\":\"notepad\"", "\"processName\":\"explorer\"",
		"\"windowId\":900", "\"name\":\"Start\"", "elements:",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("prompt missing %q:\n%s", want, content)
		}
	}
	// Desktop text is derived from the same elements and is omitted to avoid
	// duplicating the shell element list in the prompt.
	if strings.Contains(content, "text: [0] window=900 Button name=Start") {
		t.Fatalf("desktop prompt duplicated element text:\n%s", content)
	}
}

func TestCheckObservationTargets(t *testing.T) {
	desktop := agentbackend.ContextItem{Kind: agentbackend.ContextObservation, Observation: &agentbackend.Observation{SnapshotID: "snap_1", Scope: "desktop", WindowID: 10}}
	window := agentbackend.ContextItem{Kind: agentbackend.ContextObservation, Observation: &agentbackend.Observation{SnapshotID: "snap_2", Scope: "window", WindowID: 10}}
	click := func(kind, snapshot string) agentbackend.Action {
		return agentbackend.Action{Type: agentbackend.ActionClick, Target: map[string]any{"kind": kind, "snapshotId": snapshot}}
	}
	point, field := click("desktopPoint", "snap_1"), click("element", "snap_2")
	for _, tc := range []struct {
		name    string
		history []agentbackend.ContextItem
		turn    agentbackend.ProviderTurn
		blocked bool
	}{
		{"point", []agentbackend.ContextItem{desktop}, agentbackend.ProviderTurn{Action: &point}, false},
		{"current window", []agentbackend.ContextItem{desktop, window}, agentbackend.ProviderTurn{Action: &field}, false},
		{"old snapshot", []agentbackend.ContextItem{desktop, window}, agentbackend.ProviderTurn{Action: &point}, true},
		{"mixed batch", []agentbackend.ContextItem{desktop}, agentbackend.ProviderTurn{Actions: []agentbackend.Action{point, click("element", "snap_1")}}, true},
		{"desktop on window", []agentbackend.ContextItem{window}, agentbackend.ProviderTurn{Actions: []agentbackend.Action{click("desktopElement", "snap_2")}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.turn.Timing = &agentbackend.ProviderTiming{Streamed: true}
			got := checkObservationTargets(tc.turn, tc.history)
			if (got.ToolError != nil) != tc.blocked || (got.Action == nil && len(got.Actions) == 0) != tc.blocked || got.Timing != tc.turn.Timing {
				t.Fatalf("unexpected decision: %+v", got)
			}
		})
	}
}

func TestPrimaryMonitorOnlyContext(t *testing.T) {
	msgs, err := buildMessages(agentbackend.ProviderRequest{Input: "inspect", Context: []agentbackend.ContextItem{{Kind: agentbackend.ContextImages}}})
	if err != nil || !strings.Contains(msgs[1].Content.(string), "captureScope=primaryMonitor only") {
		t.Fatalf("missing primary monitor limitation: %v", err)
	}
}

func TestInspectWindowAndRequestSummary(t *testing.T) {
	turn, err := parseToolCall("observe_window", []byte(`{"snapshotId":"snap_1","windowId":43}`))
	if err != nil || turn.ObserveWindow == nil || turn.ObserveWindow.WindowID != 43 {
		t.Fatal("selector not parsed")
	}
	for _, raw := range []string{`{"windowId":43}`, `{"snapshotId":"s","windowId":0}`, `{"snapshotId":"s","windowId":43,"activate":true}`} {
		if _, err := parseToolCall("observe_window", []byte(raw)); err == nil {
			t.Fatal("accepted invalid selector")
		}
	}
	ctx := []agentbackend.ContextItem{{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{{Format: "jpeg", Data: []byte{1}, ImageWidth: 1280, ImageHeight: 800}, {Format: "invalid", Data: []byte{2}}}}}
	msgs, err := buildMessages(agentbackend.ProviderRequest{Input: "inspect", Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	parts := msgs[1].Content.([]map[string]any)
	var textParts strings.Builder
	for _, part := range parts {
		if s, ok := part["text"].(string); ok {
			textParts.WriteString(s)
		}
	}
	if !strings.Contains(textParts.String(), "attached=false") {
		t.Fatal("omitted frame not reported")
	}
	var summary StepSummary
	p := Provider{onStep: func(s StepSummary) { summary = s }}
	p.completeDecision(turn, ctx, msgs)
	if summary.Attached != 1 || summary.RequestedFrames != 2 || summary.AutoFrames != 0 || summary.Decision != "observe_window" {
		t.Fatalf("summary: %+v", summary)
	}
}

func TestObservedActionReplay(t *testing.T) {
	desktop := &agentbackend.Observation{SnapshotID: "s", Scope: "desktop", Desktop: &agentbackend.ObservationDesktop{VirtualScreen: agentbackend.ObservationRect{Width: 5120, Height: 1600}}}
	window := &agentbackend.Observation{SnapshotID: "s", Scope: "window", Elements: []agentbackend.ObservationElement{{Index: 0}}}
	for _, tc := range []struct {
		obs   *agentbackend.Observation
		args  string
		block bool
	}{
		{desktop, `{"type":"move","target":{"kind":"desktopPoint","snapshotId":"s","x":5741,"y":1585}}`, true},
		{desktop, `{"type":"click","target":{"kind":"desktopElement","snapshotId":"s","elementIndex":0}}`, true},
		{window, `{"type":"click","target":{"kind":"element","snapshotId":"s","elementIndex":0},"params":{"waitForWindowMs":0}}`, false},
		{window, `{"type":"click","target":{"kind":"element","snapshotId":"s","elementIndex":0},"params":{"waitForWindowMs":500}}`, true},
	} {
		turn, err := parseToolCall("perform_action", []byte(tc.args))
		if err != nil {
			t.Fatal(err)
		}
		turn = checkObservationTargets(turn, []agentbackend.ContextItem{{Kind: agentbackend.ContextObservation, Observation: tc.obs}})
		if (turn.ToolError != nil) != tc.block || (!tc.block && turn.Action.Params["waitForWindowMs"] != nil) {
			t.Errorf("unexpected decision for %s", tc.args)
		}
	}
}

func TestParseDesktopHoverDragPerformAction(t *testing.T) {
	turn, err := parseToolCall("perform_action", []byte(`{"type":"hover","target":{"kind":"desktopElement","snapshotId":"snap_4","elementIndex":2},"params":{"method":"auto","durationMs":250}}`))
	if err != nil || turn.Action == nil || turn.Action.Type != "hover" || turn.Action.Params["durationMs"] != float64(250) {
		t.Fatalf("hover parse = %+v err=%v", turn.Action, err)
	}
	turn, err = parseToolCall("perform_action", []byte(`{"type":"drag","target":{"kind":"desktopPoint","snapshotId":"snap_4","x":10,"y":20},"params":{"method":"auto","button":"left","toX":110,"toY":220,"durationMs":300}}`))
	if err != nil || turn.Action == nil || turn.Action.Type != "drag" || turn.Action.Params["toX"] != float64(110) || turn.Action.Params["toY"] != float64(220) {
		t.Fatalf("drag parse = %+v err=%v", turn.Action, err)
	}
	turn, err = parseToolCall("perform_action", []byte(`{"type":"move","target":{"kind":"desktopPoint","snapshotId":"snap_4","x":10,"y":20},"params":{"method":"auto","speedPxPerSec":900}}`))
	if err != nil || turn.Action == nil || turn.Action.Type != "move" || turn.Action.Params["speedPxPerSec"] != float64(900) {
		t.Fatalf("move parse = %+v err=%v", turn.Action, err)
	}
	turn, err = parseToolCall("perform_action", []byte(`{"type":"drag","target":{"kind":"desktopPoint","snapshotId":"snap_4","x":10,"y":20},"params":{"method":"auto","toX":110,"toY":220,"speedPxPerSec":600}}`))
	if err != nil || turn.Action == nil || turn.Action.Type != "drag" || turn.Action.Params["speedPxPerSec"] != float64(600) {
		t.Fatalf("drag speed parse = %+v err=%v", turn.Action, err)
	}
}
