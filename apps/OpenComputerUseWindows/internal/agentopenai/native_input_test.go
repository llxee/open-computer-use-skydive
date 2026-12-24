package agentopenai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func nativeTestFrame(id uint64, data string) agentbackend.ImageRef {
	return agentbackend.ImageRef{
		FrameID: id, PTSus: int64(id) * 1000, GeometryRevision: 3,
		SourceWidth: 1920, SourceHeight: 1080,
		ImageWidth: 960, ImageHeight: 540, ScalePercent: 50,
		Format: "jpeg", Data: []byte(data),
	}
}

func nativeTestDesktopObs(snapshotID string) *agentbackend.Observation {
	return &agentbackend.Observation{
		SnapshotID: snapshotID, ObservationRevision: 2, GeometryRevision: 3,
		ObservedAt: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
		Scope:      "desktop", WindowID: 7,
		Text: "SECRET_ELEMENT_TEXT [0] Button name=Submit",
		Elements: []agentbackend.ObservationElement{
			{Index: 0, ControlType: "Button", AutomationID: "secretAuto", Name: "SECRET_ELEMENT"},
		},
		Desktop: &agentbackend.ObservationDesktop{
			VirtualScreen:    agentbackend.ObservationRect{X: 0, Y: 0, Width: 3840, Height: 1080},
			ForegroundWindow: &agentbackend.ObservationWindow{WindowID: 20, PID: 42, ProcessName: "notepad", WindowTitle: "Doc", Bounds: &agentbackend.ObservationRect{X: 0, Y: 0, Width: 800, Height: 600}, Foreground: true},
			Windows: []agentbackend.ObservationWindow{
				{WindowID: 21, PID: 43, ProcessName: "hidden-app", WindowTitle: "HiddenWindowSummary", Minimized: true, Bounds: &agentbackend.ObservationRect{X: 10, Y: 10, Width: 400, Height: 300}},
				{WindowID: 22, PID: 44, ProcessName: "visible-app", WindowTitle: "VisibleWindow", Bounds: &agentbackend.ObservationRect{X: 50, Y: 50, Width: 400, Height: 300}},
			},
			TaskbarPresent: true,
		},
	}
}

func TestNativeInputToolSchemas(t *testing.T) {
	tools := chatToolsForMode(true)
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Function.Name)
	}
	if len(names) != 2 || names[0] != "perform_action" || names[1] != "finish" {
		t.Fatalf("native tools = %#v, want only perform_action, finish", names)
	}
	for _, forbidden := range []string{"request_images", "observe_window", "perform_actions", "show_overlay"} {
		for _, name := range names {
			if name == forbidden {
				t.Fatalf("native tools exposed forbidden %q: %#v", forbidden, names)
			}
		}
	}
	perform := tools[0]
	props := perform.Function.Parameters["properties"].(map[string]any)
	types := props["type"].(map[string]any)["enum"].([]string)
	wantTypes := map[string]bool{"click": true, "double_click": true, "hover": true, "move": true, "drag": true, "press_key": true, "type_text": true, "wait": true}
	if len(types) != len(wantTypes) {
		t.Fatalf("native action types = %#v", types)
	}
	for _, typ := range types {
		if !wantTypes[typ] {
			t.Fatalf("native action type %q not allowed", typ)
		}
	}
	target := props["target"].(map[string]any)
	targetProps := target["properties"].(map[string]any)
	kinds := targetProps["kind"].(map[string]any)["enum"].([]string)
	if len(kinds) != 2 || kinds[0] != "desktopPoint" || kinds[1] != "focused" {
		t.Fatalf("native target kinds = %#v", kinds)
	}
	if _, exists := targetProps["elementIndex"]; exists {
		t.Fatal("native target schema exposes elementIndex")
	}
	if _, exists := targetProps["windowId"]; exists {
		t.Fatal("native target schema exposes windowId")
	}
	required := target["required"].([]string)
	if len(required) != 3 || required[0] != "kind" || required[1] != "x" || required[2] != "y" {
		t.Fatalf("native target required = %#v, want kind,x,y", required)
	}
	performRequired, _ := perform.Function.Parameters["required"].([]string)
	if len(performRequired) != 3 || performRequired[0] != "type" || performRequired[1] != "params" || performRequired[2] != "screenSummary" {
		t.Fatalf("native perform_action required = %#v, want type, params and screenSummary", performRequired)
	}
	screenSummaryProp, hasScreenSummary := props["screenSummary"].(map[string]any)
	if !hasScreenSummary || screenSummaryProp["type"] != "string" {
		t.Fatalf("native perform_action screenSummary property = %#v", props["screenSummary"])
	}
	if target["additionalProperties"] != false {
		t.Fatalf("native target schema must be closed: %#v", target)
	}
	if _, exists := target["anyOf"]; exists {
		t.Fatalf("native target schema should stay flat without conditional anyOf: %#v", target)
	}
	for _, key := range []string{"x", "y"} {
		if _, exists := targetProps[key]; !exists {
			t.Fatalf("native target schema missing %q", key)
		}
	}
	params := props["params"].(map[string]any)
	paramProps := params["properties"].(map[string]any)
	for _, key := range []string{"method", "button", "clickCount", "toX", "toY", "waitForWindowMs", "speedPxPerSec", "text", "key", "durationMs"} {
		if _, exists := paramProps[key]; !exists {
			t.Fatalf("native params schema missing %q", key)
		}
	}
	for _, key := range []string{"value", "direction", "pages"} {
		if _, exists := paramProps[key]; exists {
			t.Fatalf("native params schema unexpectedly exposes %q", key)
		}
	}
	waitDesc := paramProps["waitForWindowMs"].(map[string]any)["description"].(string)
	for _, want := range []string{"0", "positive", "delayed"} {
		if !strings.Contains(waitDesc, want) {
			t.Fatalf("native waitForWindowMs description missing %q: %s", want, waitDesc)
		}
	}
	paramsDesc := params["description"].(string)
	for _, want := range []string{"waitForWindowMs:0", "positive", "delayed", "win+r", "win+q", "Windows Search", "configured local app shortcut", "not durationMs", "bare 'win' is invalid"} {
		if !strings.Contains(paramsDesc, want) {
			t.Fatalf("native params description missing %q: %s", want, paramsDesc)
		}
	}
	desc := target["description"].(string)
	for _, want := range []string{"desktopPoint", "focused", "sourceWidth", "sourceHeight", "no elementIndex, windowId"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("native target description missing %q: %s", want, desc)
		}
	}
	for _, want := range []string{"waitForWindowMs", "Verify the next fresh screenshot", "never blindly repeat hover/click", "win+r", "win+q", "Windows Search", "configured local app shortcut", "observation_history", "never send bare win", "Always provide params"} {
		if !strings.Contains(perform.Function.Description, want) {
			t.Fatalf("native perform_action description missing %q: %s", want, perform.Function.Description)
		}
	}
	for _, want := range []string{"safety/protected_target", "never retry the same point", "alternate verified safe path", "progress so far", "remaining work", "specific blocker", "what the user needs to do", "Do not finish with just a plan"} {
		if !strings.Contains(tools[1].Function.Description, want) {
			t.Fatalf("native finish description missing %q: %s", want, tools[1].Function.Description)
		}
	}
}

func TestNativeClickDefaultsWaitForWindowMs(t *testing.T) {
	native := func(t *testing.T, args string) agentbackend.ProviderTurn {
		t.Helper()
		turn, err := parseToolCallForMode("perform_action", []byte(args), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse native action %s: turn=%+v err=%v", args, turn, err)
		}
		return turn
	}
	t.Run("omitted native click inserts zero", func(t *testing.T) {
		for _, args := range []string{
			`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`,
			`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200},"params":{"method":"auto","button":"left","clickCount":1}}`,
			`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200},"params":{}}`,
			`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200},"params":null}`,
		} {
			turn := native(t, args)
			got, ok := turn.Action.Params["waitForWindowMs"]
			if !ok || got != float64(0) {
				t.Fatalf("native click %s waitForWindowMs = %#v (present=%t), want float64(0)", args, got, ok)
			}
		}
	})
	t.Run("explicit native wait values preserved", func(t *testing.T) {
		for _, tc := range []struct {
			args string
			want float64
		}{
			{`{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"waitForWindowMs":0}}`, 0},
			{`{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"method":"auto","button":"left","clickCount":1,"waitForWindowMs":1500}}`, 1500},
			{`{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"waitForWindowMs":5000}}`, 5000},
		} {
			turn := native(t, tc.args)
			if got := turn.Action.Params["waitForWindowMs"]; got != tc.want {
				t.Fatalf("native click %s waitForWindowMs = %#v, want %v", tc.args, got, tc.want)
			}
		}
	})
	t.Run("other native actions do not get waitForWindowMs", func(t *testing.T) {
		for _, args := range []string{
			`{"type":"hover","target":{"kind":"desktopPoint","x":1,"y":2}}`,
			`{"type":"move","target":{"kind":"desktopPoint","x":1,"y":2}}`,
			`{"type":"drag","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"toX":3,"toY":4}}`,
			`{"type":"press_key","target":{"kind":"focused"},"params":{"key":"enter"}}`,
			`{"type":"wait","params":{"durationMs":100}}`,
		} {
			turn := native(t, args)
			if _, exists := turn.Action.Params["waitForWindowMs"]; exists {
				t.Fatalf("%s unexpectedly got waitForWindowMs: %#v", args, turn.Action.Params)
			}
		}
	})
	t.Run("non-native click keeps omitted waitForWindowMs", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"method":"auto","button":"left","clickCount":1}}`), false)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse accelerated click: turn=%+v err=%v", turn, err)
		}
		if _, exists := turn.Action.Params["waitForWindowMs"]; exists {
			t.Fatalf("non-native click unexpectedly got waitForWindowMs: %#v", turn.Action.Params)
		}
		explicit, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"waitForWindowMs":1200}}`), false)
		if err != nil || explicit.Action == nil || explicit.Action.Params["waitForWindowMs"] != float64(1200) {
			t.Fatalf("non-native explicit waitForWindowMs not preserved: turn=%+v err=%v", explicit, err)
		}
	})
	t.Run("native content fallback inserts zero", func(t *testing.T) {
		turn, err := parseContentFallback(`{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2}}`, true)
		if err != nil || turn.Action == nil || turn.Action.Params["waitForWindowMs"] != float64(0) {
			t.Fatalf("native fallback click = %+v err=%v", turn, err)
		}
	})
}

func TestNativeInputIgnoresOldSnapshotAndStaleGeometry(t *testing.T) {
	old := nativeTestFrame(1, "before")
	stale := nativeTestFrame(2, "after")
	stale.StaleGeometry = true
	history := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{old}},
		{Kind: agentbackend.ContextObservation, Observation: nativeTestDesktopObs("snap_2")},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{stale}},
	}
	if _, _, _, ok := latestNativeFrame(history); ok {
		t.Fatal("old or stale screenshot cannot ground a new action")
	}
}

func TestNativeInputContextIsCompactAndLatestScreenshotOnly(t *testing.T) {
	obs := nativeTestDesktopObs("snap_n")
	oldFrame := nativeTestFrame(1, "old-frame")
	newFrame := nativeTestFrame(2, "new-frame")
	newFrame.StaleGeometry = false
	action := agentbackend.Action{ID: "a1", Type: agentbackend.ActionClick, Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_n", "x": 10, "y": 20}}
	result := agentbackend.ActionResult{ActionID: "a1", Status: agentbackend.ActionStatusDelivered, Delivery: agentbackend.DeliveryDelivered, BoundWindowID: 20}
	overlay := agentbackend.OverlayDeliveredResult("ovl", 1, 1, false)
	batch := agentbackend.BatchResult{Status: "completed", Total: 1, Delivered: 1}
	req := agentbackend.ProviderRequest{
		Input:        "click the button",
		Instructions: "fixture instruction",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: obs},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{oldFrame}},
			{Kind: agentbackend.ContextAction, Action: &action},
			{Kind: agentbackend.ContextActionResult, ActionResult: &result},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{oldFrame, newFrame}},
			{Kind: agentbackend.ContextOverlayResult, OverlayResult: &overlay},
			{Kind: agentbackend.ContextBatchResult, BatchResult: &batch},
			{Kind: agentbackend.ContextToolError, ToolError: &agentbackend.ToolError{Tool: "perform_action", Message: "corrected"}},
		},
	}
	msgs, err := buildMessagesForMode(req, true)
	if err != nil {
		t.Fatalf("buildMessagesForMode: %v", err)
	}
	system, _ := msgs[0].Content.(string)
	if !strings.Contains(system, "native mouse and keyboard input") || !strings.Contains(system, "Trusted task instructions:\nfixture instruction") {
		t.Fatalf("native system prompt unexpected: %s", system)
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok {
		t.Fatalf("native content should carry interleaved text + one latest image, got %T %#v", msgs[1].Content, msgs[1].Content)
	}
	var imageParts []map[string]any
	var textBuilder strings.Builder
	for _, part := range parts {
		if part["type"] == "image_url" {
			imageParts = append(imageParts, part)
		}
		if s, ok := part["text"].(string); ok {
			textBuilder.WriteString(s)
		}
	}
	if len(imageParts) != 1 {
		t.Fatalf("native content should attach only one latest image, got %d parts %#v", len(imageParts), parts)
	}
	text := textBuilder.String()
	for _, want := range []string{
		"NATIVE INPUT CONTEXT", "snapshotId=snap_n", "scope=desktop",
		"virtualScreen: {\"x\":0,\"y\":0,\"width\":3840,\"height\":1080}",
		"foregroundWindow: ", "\"processName\":\"notepad\"", "\"windowId\":20",
		"screenshot: frameId=2", "source=1920x1080", "size=960x540", "scale=50%",
		"actionId=a1", "status=delivered", "boundWindowId=20", "tool=perform_action", "error=corrected",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("native context missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{
		"SECRET_ELEMENT_TEXT", "SECRET_ELEMENT", "secretAuto", "HiddenWindowSummary", "VisibleWindow",
		"\"windows\":", "elements:", "taskbarPresent", "frameId=1", "overlayId", "batch_result", "ovl",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("native context leaked forbidden %q:\n%s", forbidden, text)
		}
	}
	imageURL := imageParts[0]["image_url"].(map[string]any)["url"].(string)
	wantData := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte("new-frame"))
	if imageURL != wantData {
		t.Fatalf("native image does not use latest frame: %q", imageURL)
	}
	noFrameMsgs, err := buildMessagesForMode(agentbackend.ProviderRequest{
		Input:   "no frame yet",
		Context: []agentbackend.ContextItem{{Kind: agentbackend.ContextObservation, Observation: nativeTestDesktopObs("snap_n")}},
	}, true)
	if err != nil {
		t.Fatalf("buildMessagesForMode no frame: %v", err)
	}
	noFrameText, ok := noFrameMsgs[1].Content.(string)
	if !ok {
		t.Fatalf("no-frame native content type = %T", noFrameMsgs[1].Content)
	}
	for _, want := range []string{"screenshot: none available", "wait once for the next automatic screenshot frame", "finish honestly without guessing", "Do not request images or observe windows explicitly"} {
		if !strings.Contains(noFrameText, want) {
			t.Fatalf("no-frame native context missing %q:\n%s", want, noFrameText)
		}
	}
	if strings.Contains(noFrameText, "call request_images") {
		t.Fatalf("no-frame native context encourages explicit image pull:\n%s", noFrameText)
	}
}

func TestNativeInputParserGuardsAndNonNativeFocusedRejection(t *testing.T) {
	valid := []string{
		`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200},"params":{"method":"auto","button":"left","clickCount":1}}`,
		`{"type":"hover","target":{"kind":"desktopPoint","x":100,"y":200},"params":{"method":"auto","durationMs":800}}`,
		`{"type":"move","target":{"kind":"desktopPoint","x":100,"y":200},"params":{"method":"auto","speedPxPerSec":900}}`,
		`{"type":"drag","target":{"kind":"desktopPoint","x":100,"y":200},"params":{"method":"auto","toX":300,"toY":400,"durationMs":300}}`,
		`{"type":"press_key","target":{"kind":"focused"},"params":{"method":"auto","key":"enter"}}`,
		`{"type":"type_text","target":{"kind":"focused"},"params":{"method":"auto","text":"hello"}}`,
		`{"type":"type_text","target":{"kind":"focused","snapshotId":"snap_n"},"params":{"text":"hello"}}`,
		`{"type":"wait","params":{"durationMs":100}}`,
	}
	for _, args := range valid {
		turn, err := parseToolCallForMode("perform_action", []byte(args), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("native valid perform_action %s rejected: %+v err=%v", args, turn, err)
		}
	}
	invalid := []struct {
		name string
		tool string
		args string
		want string
	}{
		{"native element rejected", "perform_action", `{"type":"click","target":{"kind":"element","elementIndex":0}}`, "desktopPoint"},
		{"native desktopElement rejected", "perform_action", `{"type":"click","target":{"kind":"desktopElement","elementIndex":0}}`, "desktopPoint"},
		{"native element on press_key", "perform_action", `{"type":"press_key","target":{"kind":"element","elementIndex":0},"params":{"key":"enter"}}`, "focused"},
		{"native desktopPoint on press_key", "perform_action", `{"type":"press_key","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"key":"enter"}}`, "focused"},
		{"native focused with elementIndex", "perform_action", `{"type":"press_key","target":{"kind":"focused","elementIndex":0},"params":{"key":"enter"}}`, "does not allow elementIndex"},
		{"native focused with windowId", "perform_action", `{"type":"type_text","target":{"kind":"focused","windowId":42},"params":{"text":"x"}}`, "does not allow windowId"},
		{"native desktopPoint missing x", "perform_action", `{"type":"click","target":{"kind":"desktopPoint","y":2}}`, "numeric target.x"},
		{"native desktopPoint missing y", "perform_action", `{"type":"click","target":{"kind":"desktopPoint","x":1}}`, "numeric target.y"},
		{"native set_value rejected", "perform_action", `{"type":"set_value","target":{"kind":"focused"},"params":{"value":"x"}}`, "not available in native input mode"},
		{"native scroll rejected", "perform_action", `{"type":"scroll","target":{"kind":"desktopPoint","x":1,"y":2}}`, "not available in native input mode"},
		{"native launch rejected", "perform_action", `{"type":"launch_app","target":{"kind":"desktopPoint","x":1,"y":2}}`, "not available in native input mode"},
		{"native batch rejected", "perform_actions", `{"actions":[{"type":"wait","params":{"durationMs":1}}]}`, "not available in native input mode"},
		{"native observe_window rejected", "observe_window", `{"snapshotId":"snap_1","windowId":43}`, "not available in native input mode"},
		{"native request_images rejected", "request_images", `{"kind":"latest"}`, "automatic screenshot"},
		{"native overlay rejected", "show_overlay", `{"message":{"text":"hi"}}`, "not available in native input mode"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseToolCallForMode(tc.tool, []byte(tc.args), true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("native error = %v, want containing %q", err, tc.want)
			}
		})
	}
	if _, err := parseToolCallForMode("finish", []byte(`{"finalAnswer":"done"}`), true); err != nil {
		t.Fatalf("native finish rejected: %v", err)
	}
	if turn, err := parseToolCall("request_images", []byte(`{"kind":"latest"}`)); err != nil || turn.RequestImages == nil {
		t.Fatalf("accelerated request_images must stay available: %+v err=%v", turn, err)
	}
	for _, args := range []string{
		`{"type":"press_key","target":{"kind":"focused"},"params":{"key":"enter"}}`,
		`{"type":"type_text","target":{"kind":"focused"},"params":{"text":"hi"}}`,
		`{"type":"click","target":{"kind":"focused"}}`,
	} {
		if _, err := parseToolCall("perform_action", []byte(args)); err == nil || !strings.Contains(err.Error(), "focused") || !strings.Contains(err.Error(), "native input mode") {
			t.Fatalf("non-native focused %s error = %v", args, err)
		}
	}
}

func TestNativeInputValidationFrameSnapshotAndPrimarySourceBounds(t *testing.T) {
	desktop := nativeTestDesktopObs("snap_n")
	frame := nativeTestFrame(2, "frame")
	history := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: desktop},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
	}
	parseNative := func(t *testing.T, args string) agentbackend.ProviderTurn {
		t.Helper()
		turn, err := parseToolCallForMode("perform_action", []byte(args), true)
		if err != nil {
			t.Fatalf("parse native action: %v", err)
		}
		return turn
	}
	t.Run("omitted snapshot fills latest", func(t *testing.T) {
		for _, args := range []string{
			`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200},"params":{"method":"auto","button":"left","clickCount":1}}`,
			`{"type":"press_key","target":{"kind":"focused"},"params":{"method":"auto","key":"enter"}}`,
		} {
			turn := parseNative(t, args)
			got := checkObservationTargetsForMode(turn, history, true)
			if got.ToolError != nil || got.Action == nil || got.Action.Target["snapshotId"] != "snap_n" {
				t.Fatalf("native omitted snapshot resolution = %+v", got)
			}
		}
	})
	t.Run("explicit stale never overwritten", func(t *testing.T) {
		turn := parseNative(t, `{"type":"click","target":{"kind":"desktopPoint","snapshotId":"snap_old","x":100,"y":200}}`)
		target := turn.Action.Target
		got := checkObservationTargetsForMode(turn, history, true)
		if got.ToolError == nil || got.Action != nil || target["snapshotId"] != "snap_old" {
			t.Fatalf("stale native snapshot = %+v target=%#v", got, target)
		}
	})
	t.Run("missing frame fails closed", func(t *testing.T) {
		turn := parseNative(t, `{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`)
		for _, ctx := range [][]agentbackend.ContextItem{
			{{Kind: agentbackend.ContextObservation, Observation: desktop}},
			{{Kind: agentbackend.ContextObservation, Observation: desktop}, {Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{}}},
		} {
			got := checkObservationTargetsForMode(turn, ctx, true)
			if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, "screenshot frame") {
				t.Fatalf("missing frame should fail closed: %+v", got)
			}
			for _, want := range []string{"Wait once for the next automatic screenshot frame", "finish honestly without guessing", "do not request images or observe windows"} {
				if !strings.Contains(got.ToolError.Message, want) {
					t.Fatalf("missing frame message missing %q: %s", want, got.ToolError.Message)
				}
			}
		}
		waitTurn := parseNative(t, `{"type":"wait","params":{"durationMs":100}}`)
		if got := checkObservationTargetsForMode(waitTurn, nil, true); got.ToolError != nil || got.Action == nil {
			t.Fatalf("native wait should not require frame: %+v", got)
		}
	})
	t.Run("missing observation fails closed", func(t *testing.T) {
		turn := parseNative(t, `{"type":"press_key","target":{"kind":"focused"},"params":{"key":"enter"}}`)
		got := checkObservationTargetsForMode(turn, []agentbackend.ContextItem{{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}}}, true)
		if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, "observation") {
			t.Fatalf("missing observation should fail closed: %+v", got)
		}
	})
	t.Run("primary physical source restricts mouse", func(t *testing.T) {
		valid := []string{
			`{"type":"click","target":{"kind":"desktopPoint","x":0,"y":0}}`,
			`{"type":"click","target":{"kind":"desktopPoint","x":1919,"y":1079}}`,
			`{"type":"hover","target":{"kind":"desktopPoint","x":960,"y":1079},"params":{"method":"auto","durationMs":800}}`,
			`{"type":"drag","target":{"kind":"desktopPoint","x":100,"y":100},"params":{"method":"auto","toX":1800,"toY":1000,"durationMs":300}}`,
		}
		for _, args := range valid {
			got := checkObservationTargetsForMode(parseNative(t, args), history, true)
			if got.ToolError != nil || got.Action == nil {
				t.Fatalf("valid native point %s rejected: %+v", args, got)
			}
		}
		invalid := []struct {
			args string
			want string
		}{
			{`{"type":"click","target":{"kind":"desktopPoint","x":2500,"y":100}}`, "primary physical source"},
			{`{"type":"click","target":{"kind":"desktopPoint","x":1920,"y":100}}`, "primary physical source"},
			{`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":1080}}`, "primary physical source"},
			{`{"type":"hover","target":{"kind":"desktopPoint","x":-1,"y":100}}`, "primary physical source"},
			{`{"type":"drag","target":{"kind":"desktopPoint","x":100,"y":100},"params":{"method":"auto","toX":2500,"toY":100}}`, "drag destination"},
		}
		for _, tc := range invalid {
			got := checkObservationTargetsForMode(parseNative(t, tc.args), history, true)
			if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, tc.want) {
				t.Fatalf("native out-of-source %s = %+v, want %q", tc.args, got, tc.want)
			}
		}
	})
	t.Run("focused rejects window element ids at check", func(t *testing.T) {
		target := map[string]any{"kind": "focused", "snapshotId": "snap_n", "elementIndex": float64(0)}
		action := agentbackend.Action{Type: agentbackend.ActionPressKey, Target: target, Params: map[string]any{"key": "enter"}}
		got := checkObservationTargetsForMode(agentbackend.ProviderTurn{Action: &action}, history, true)
		if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, "elementIndex") {
			t.Fatalf("focused with elementIndex = %+v", got)
		}
	})
	t.Run("mouse requires desktop observation", func(t *testing.T) {
		windowObs := &agentbackend.Observation{SnapshotID: "snap_n", Scope: "window", WindowID: 20}
		windowHistory := []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: windowObs},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
		}
		got := checkObservationTargetsForMode(parseNative(t, `{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), windowHistory, true)
		if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, "desktop observation") {
			t.Fatalf("native mouse on window observation = %+v", got)
		}
	})
	t.Run("observation image counts as frame", func(t *testing.T) {
		obsWithImage := *desktop
		f := frame
		obsWithImage.Image = &f
		ctx := []agentbackend.ContextItem{{Kind: agentbackend.ContextObservation, Observation: &obsWithImage}}
		got := checkObservationTargetsForMode(parseNative(t, `{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), ctx, true)
		if got.ToolError != nil || got.Action == nil {
			t.Fatalf("observation.Image frame rejected: %+v", got)
		}
	})
	t.Run("native batch and non-native focused rejected at check", func(t *testing.T) {
		batchAction := agentbackend.Action{Type: agentbackend.ActionWait, Params: map[string]any{"durationMs": float64(1)}}
		gotBatch := checkObservationTargetsForMode(agentbackend.ProviderTurn{Actions: []agentbackend.Action{batchAction}}, history, true)
		if gotBatch.ToolError == nil || gotBatch.ToolError.Tool != "perform_actions" || !strings.Contains(gotBatch.ToolError.Message, "native") {
			t.Fatalf("native batch check = %+v", gotBatch)
		}
		focused := agentbackend.Action{Type: agentbackend.ActionPressKey, Target: map[string]any{"kind": "focused", "snapshotId": "snap_n"}, Params: map[string]any{"key": "enter"}}
		gotFocused := checkObservationTargetsForMode(agentbackend.ProviderTurn{Action: &focused}, []agentbackend.ContextItem{{Kind: agentbackend.ContextObservation, Observation: desktop}}, false)
		if gotFocused.ToolError == nil || !strings.Contains(gotFocused.ToolError.Message, "focused") {
			t.Fatalf("non-native focused check = %+v", gotFocused)
		}
	})
}

func TestNativeStepRejectionCategories(t *testing.T) {
	var summary StepSummary
	p := Provider{nativeInput: true, onStep: func(s StepSummary) { summary = s }}
	p.completeDecision(agentbackend.ProviderTurn{ToolError: &agentbackend.ToolError{Tool: "sensitive", Message: "private"}}, nil, nil)
	if summary.Decision != "tool_error" || summary.Blocker != "invalid_tool_call" {
		t.Fatalf("invalid tool summary = %+v", summary)
	}
	p.completeDecision(agentbackend.ProviderTurn{Action: &agentbackend.Action{Type: agentbackend.ActionClick}}, nil, nil)
	if summary.Decision != "tool_error" || summary.Blocker != "target_validation" {
		t.Fatalf("missing frame summary = %+v", summary)
	}
}

func TestNativeSystemPromptLaunchFlowAndSize(t *testing.T) {
	for _, want := range []string{
		"native mouse and keyboard input",
		"perform_action or finish",
		"x=round(imageX*sourceWidth/imageWidth)",
		"y=round(imageY*sourceHeight/imageHeight)",
		"0 <= x < sourceWidth",
		"0 <= y < sourceHeight",
		`{"kind":"focused"}`,
		"no elementIndex, windowId",
		"latest primary-monitor screenshot is your visual truth",
		"wait once",
		"next automatic screenshot frame",
		"finish honestly if still unverifiable",
		"Never request screenshots or observe windows",
		"omitted waitForWindowMs defaults to 0",
		"positive waitForWindowMs 1..15000 is only for delayed window activation",
		"move accepts speedPxPerSec, not durationMs",
		`press_key {"key":"enter"}`,
		`"key":"win+r"`,
		`"key":"win+q"`,
		"Windows Search",
		"configured local app shortcut",
		"observation_history",
		"history only",
		"never Enter-loop",
		"close an error box",
		"changed action",
		"Bare \"win\" is invalid",
		"Opening an app that is not already open",
		"do NOT repeatedly hover the bottom edge or call launch_app",
		"a native confirmation may appear, wait for the result",
		"after the fresh screenshot shows Run",
		`params {"text":"<program>"}`,
		`params {"key":"enter"}`,
		"verify the requested app/window in the next screenshot",
		"shell:AppsFolder",
		"Applications window",
		"double-click the app (clickCount 2) by its visible icon or label",
		"If Run fails twice, stop and finish explaining the blocker",
		"hover the primary bottom edge once (y=sourceHeight-1)",
		"verify the next foregroundWindow and screenshot show the intended window",
		"repeat an unchanged hover/click",
		"never retry an unchanged failed click/hover/press_key/type_text",
		"do not repeat the same key/text unchanged",
		"adapt with a changed action or finish honestly",
		"There is no restore API",
		"perform_actions and launch_app are unavailable",
		"safety/protected_target",
		"never retry the same point",
		"alternate verified path",
		"progress so far",
		"remaining work",
		"specific blocker",
		"what the user must do",
		"Do not finish with just a plan when asked to execute",
		"observe_window, request_images, overlays, batches",
		"finish",
	} {
		if !strings.Contains(nativeSystemPrompt, want) {
			t.Fatalf("native prompt missing %q:\n%s", want, nativeSystemPrompt)
		}
	}
	for _, forbidden := range []string{"call request_images", "request_images with", "first inspect it by", "FIRST reveal the hidden taskbar", "Use Windows Run:"} {
		if strings.Contains(nativeSystemPrompt, forbidden) {
			t.Fatalf("native prompt must not encourage observe/explicit image pulls, blind taskbar hovering or win+r-only launch (%q):\n%s", forbidden, nativeSystemPrompt)
		}
	}
	if len(nativeSystemPrompt) > 4096 {
		t.Fatalf("native prompt too large: %d bytes", len(nativeSystemPrompt))
	}
}

func TestNativeParamValidationProvidesCorrectionHints(t *testing.T) {
	cases := []struct {
		name string
		args string
		want string
	}{
		{"press_key missing params", `{"type":"press_key","target":{"kind":"focused"}}`, "params.key"},
		{"press_key empty key", `{"type":"press_key","target":{"kind":"focused"},"params":{"key":"  "}}`, "params.key"},
		{"press_key bare win", `{"type":"press_key","target":{"kind":"focused"},"params":{"key":"win"}}`, "bare Win is not supported"},
		{"type_text missing text", `{"type":"type_text","target":{"kind":"focused"}}`, "params.text"},
		{"type_text empty text", `{"type":"type_text","target":{"kind":"focused"},"params":{"text":""}}`, "params.text"},
		{"move durationMs", `{"type":"move","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"durationMs":100}}`, "speedPxPerSec"},
		{"drag missing destination", `{"type":"drag","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"toX":3}}`, "params.toY"},
		{"wait missing duration", `{"type":"wait","params":{}}`, "params.durationMs"},
		{"unknown click param", `{"type":"click","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"direction":"up"}}`, "does not accept params.direction"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseToolCallForMode("perform_action", []byte(tc.args), true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("native action error = %v, want containing %q", err, tc.want)
			}
		})
	}
	if _, err := parseToolCallForMode("perform_action", []byte(`{"type":"press_key","target":{"kind":"focused"},"params":{"key":"enter","text":"secret"}}`), true); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected parameter error = %v, want rejection without echoing text", err)
	}
}

func TestNativeParserNormalizesCommonModelArgumentQuirks(t *testing.T) {
	t.Run("numeric strings and click defaults", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","snapshotId":"snap_1","x":"764","y":"613"},"params":{"method":"auto","button":"left","clickCount":"1","waitForWindowMs":"0"}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse numeric-string click: turn=%+v err=%v", turn, err)
		}
		if x, ok := numberValue(turn.Action.Target["x"]); !ok || x != 764 {
			t.Fatalf("target.x = %#v, want 764", turn.Action.Target["x"])
		}
		if y, ok := numberValue(turn.Action.Target["y"]); !ok || y != 613 {
			t.Fatalf("target.y = %#v, want 613", turn.Action.Target["y"])
		}
		if clickCount, ok := numberValue(turn.Action.Params["clickCount"]); !ok || clickCount != 1 {
			t.Fatalf("params.clickCount = %#v, want 1", turn.Action.Params["clickCount"])
		}
	})
	t.Run("flat desktopPoint and params", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","snapshotId":"snap_1","x":"764","y":613,"button":"left","clickCount":1}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse flat click: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Target["kind"] != "desktopPoint" || turn.Action.Target["snapshotId"] != "snap_1" {
			t.Fatalf("normalized target = %#v", turn.Action.Target)
		}
		if turn.Action.Params["button"] != "left" {
			t.Fatalf("normalized params = %#v", turn.Action.Params)
		}
		if wait, ok := numberValue(turn.Action.Params["waitForWindowMs"]); !ok || wait != 0 {
			t.Fatalf("default waitForWindowMs = %#v, want 0", turn.Action.Params["waitForWindowMs"])
		}
	})
	t.Run("params coordinates moved into desktopPoint target", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint"},"params":{"method":"auto","button":"left","clickCount":1,"x":"760","y":"620"}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse params-coordinate click: turn=%+v err=%v", turn, err)
		}
		if x, ok := numberValue(turn.Action.Target["x"]); !ok || x != 760 {
			t.Fatalf("target.x = %#v, want 760", turn.Action.Target["x"])
		}
		if y, ok := numberValue(turn.Action.Target["y"]); !ok || y != 620 {
			t.Fatalf("target.y = %#v, want 620", turn.Action.Target["y"])
		}
		for _, key := range []string{"x", "y"} {
			if _, exists := turn.Action.Params[key]; exists {
				t.Fatalf("moved coordinate %s remained in params: %#v", key, turn.Action.Params)
			}
		}
	})
	t.Run("target key case normalized", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"Kind":"DesktopPoint","X":"760","Y":"620"},"params":{"method":"auto","button":"left","clickCount":1}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse case-variant target: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Target["kind"] != "desktopPoint" {
			t.Fatalf("target.kind = %#v, want desktopPoint", turn.Action.Target["kind"])
		}
		if x, ok := numberValue(turn.Action.Target["x"]); !ok || x != 760 {
			t.Fatalf("target.x = %#v, want 760", turn.Action.Target["x"])
		}
	})
	t.Run("double_click alias and screenSummary", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"double_click","target":{"kind":"desktopPoint","x":760,"y":620},"params":{"button":"left"},"screenSummary":"Explorer shows an Everything icon."}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse double_click: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Type != agentbackend.ActionType("click") {
			t.Fatalf("double_click mapped type = %q, want click", turn.Action.Type)
		}
		if count, ok := numberValue(turn.Action.Params["clickCount"]); !ok || count != 2 {
			t.Fatalf("double_click clickCount = %#v, want 2", turn.Action.Params["clickCount"])
		}
		if turn.ScreenSummary != "Explorer shows an Everything icon." {
			t.Fatalf("screenSummary = %q", turn.ScreenSummary)
		}
	})
	t.Run("screenSummary in params moved and sanitized", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":760,"y":620},"params":{"method":"auto","button":"left","screenSummary":"  line1\n\nline2  "}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse params screenSummary: turn=%+v err=%v", turn, err)
		}
		if turn.ScreenSummary != "line1 line2" {
			t.Fatalf("normalized screenSummary = %q", turn.ScreenSummary)
		}
		if _, exists := turn.Action.Params["screenSummary"]; exists {
			t.Fatalf("screenSummary remained in params: %#v", turn.Action.Params)
		}
	})
	t.Run("flat keyboard target and params", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"press_key","key":"enter"}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse flat press_key: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Target["kind"] != "focused" || turn.Action.Params["key"] != "enter" {
			t.Fatalf("normalized keyboard action = %+v", turn.Action)
		}
	})
	t.Run("focused placeholder coordinates ignored", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"press_key","target":{"kind":"focused","x":0,"y":0},"params":{"key":"enter"}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse focused placeholder coordinates: turn=%+v err=%v", turn, err)
		}
		if _, exists := turn.Action.Target["x"]; exists {
			t.Fatalf("focused target kept x: %#v", turn.Action.Target)
		}
		if _, exists := turn.Action.Target["y"]; exists {
			t.Fatalf("focused target kept y: %#v", turn.Action.Target)
		}
	})
	t.Run("nested action wrapper", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"action":{"type":"type_text","params":{"text":"hello"}}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse wrapped action: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Type != agentbackend.ActionType("type_text") || turn.Action.Target["kind"] != "focused" || turn.Action.Params["text"] != "hello" {
			t.Fatalf("unwrapped action = %+v", turn.Action)
		}
	})
	t.Run("params text JSON and toX/toY repair", func(t *testing.T) {
		args := `{"params":{"method":"auto","text":"{\"button\":\"left\",\"clickCount\":1,\"waitForWindowMs\":0}","toX":764,"toY":621,"waitForWindowMs":0},"target":{"kind":"desktopPoint"},"type":"click"}`
		turn, err := parseToolCallForMode("perform_action", []byte(args), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse malformed params click: turn=%+v err=%v", turn, err)
		}
		if x, ok := numberValue(turn.Action.Target["x"]); !ok || x != 764 {
			t.Fatalf("target.x = %#v, want 764", turn.Action.Target["x"])
		}
		if y, ok := numberValue(turn.Action.Target["y"]); !ok || y != 621 {
			t.Fatalf("target.y = %#v, want 621", turn.Action.Target["y"])
		}
		if turn.Action.Params["button"] != "left" || turn.Action.Params["method"] != "auto" {
			t.Fatalf("repaired params = %#v", turn.Action.Params)
		}
		if _, exists := turn.Action.Params["text"]; exists {
			t.Fatalf("JSON text placeholder remained in params: %#v", turn.Action.Params)
		}
		for _, key := range []string{"toX", "toY"} {
			if _, exists := turn.Action.Params[key]; exists {
				t.Fatalf("repaired coordinate %s remained in params: %#v", key, turn.Action.Params)
			}
		}
	})
	t.Run("missing type inferred from unambiguous desktopPoint params", func(t *testing.T) {
		args := `{"params":{"method":"auto","button":"left","clickCount":1,"waitForWindowMs":0},"target":{"kind":"desktopPoint","x":760,"y":620}}`
		turn, err := parseToolCallForMode("perform_action", []byte(args), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse type-less click: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Type != agentbackend.ActionType("click") {
			t.Fatalf("inferred type = %q, want click", turn.Action.Type)
		}
	})
	t.Run("nested params wrapper", func(t *testing.T) {
		turn, err := parseToolCallForMode("perform_action", []byte(`{"params":{"type":"click","target":{"kind":"desktopPoint","x":"760","y":"620"},"method":"auto","button":"left","clickCount":1}}`), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("parse params-wrapped action: turn=%+v err=%v", turn, err)
		}
		if turn.Action.Type != agentbackend.ActionType("click") || turn.Action.Params["button"] != "left" {
			t.Fatalf("unwrapped params action = %+v", turn.Action)
		}
		if x, ok := numberValue(turn.Action.Target["x"]); !ok || x != 760 {
			t.Fatalf("target.x = %#v, want 760", turn.Action.Target["x"])
		}
	})
	for _, args := range []string{
		`{"type":"click","params":{"method":"auto"}}`,
		`{"action":{"type":"click","params":{"method":"auto"}}}`,
		`{"type":"click","x":"abc","y":613}`,
		`{"type":"type_text","target":{"kind":"element","elementIndex":0},"params":{"text":"hi"}}`,
	} {
		if _, err := parseToolCallForMode("perform_action", []byte(args), true); err == nil {
			t.Fatalf("ambiguous/incomplete native action %s unexpectedly accepted", args)
		}
	}
}

func TestNativeProviderGenerateUsesNativeToolsPromptAndContext(t *testing.T) {
	var gotBody struct {
		Tools    []chatTool `json:"tools"`
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"finish","arguments":"{\"finalAnswer\":\"verified\"}"}}]}}]}`))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, SessionID: "native", NativeInput: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	obs := nativeTestDesktopObs("snap_n")
	frame := nativeTestFrame(5, "frame")
	req := agentbackend.ProviderRequest{
		Input: "open the minimized app", Model: DefaultModel, Credential: agentbackend.Secret("sk-x"),
		Instructions: "[Configured local app launch shortcuts]\n[{\"app\":\"Everything\",\"chord\":\"ctrl+alt+e\"}]\nVerify the next fresh screenshot and foregroundWindow.",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: obs},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
		},
	}
	turn, err := prov.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.FinalAnswer != "verified" {
		t.Fatalf("turn = %+v", turn)
	}
	if len(gotBody.Tools) != 2 || gotBody.Tools[0].Function.Name != "perform_action" || gotBody.Tools[1].Function.Name != "finish" {
		t.Fatalf("native request tools = %+v", gotBody.Tools)
	}
	sys, _ := gotBody.Messages[0].Content.(string)
	if !strings.Contains(sys, "native mouse and keyboard input") || strings.Contains(sys, "18. Half-duplex") ||
		!strings.Contains(sys, "Configured local app launch shortcuts") ||
		!strings.Contains(sys, `"app":"Everything"`) || !strings.Contains(sys, "ctrl+alt+e") {
		t.Fatalf("native request used wrong system prompt: %s", sys)
	}
	parts, ok := gotBody.Messages[1].Content.([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("native request content = %T len=%d", gotBody.Messages[1].Content, len(parts))
	}
	userText := parts[0].(map[string]any)["text"].(string)
	for _, want := range []string{"NATIVE INPUT CONTEXT", "snapshotId=snap_n", "virtualScreen:", "foregroundWindow:", "screenshot: frameId=5"} {
		if !strings.Contains(userText, want) {
			t.Fatalf("native request context missing %q:\n%s", want, userText)
		}
	}
	for _, forbidden := range []string{"SECRET_ELEMENT", "HiddenWindowSummary", "elements:", "\"windows\":", "FIRST reveal the hidden taskbar"} {
		if strings.Contains(userText, forbidden) {
			t.Fatalf("native request context leaked or over-directed %q:\n%s", forbidden, userText)
		}
	}
}

func TestNativeFailedActionResultContextIncludesNonRepeatInstruction(t *testing.T) {
	obs := nativeTestDesktopObs("snap_n")
	frame := nativeTestFrame(2, "frame")
	action := agentbackend.Action{
		ID:     "a1",
		Type:   agentbackend.ActionPressKey,
		Target: map[string]any{"kind": "focused", "snapshotId": "snap_n"},
		Params: map[string]any{"method": "auto", "key": "win+r"},
	}
	failed := agentbackend.ActionResult{
		ActionID:     "a1",
		Status:       agentbackend.ActionStatusFailed,
		Delivery:     agentbackend.DeliveryNotStarted,
		ErrorCode:    "action/stale_target",
		ErrorMessage: "Target is stale",
	}
	denied := agentbackend.ActionResult{
		ActionID:  "a2",
		Status:    agentbackend.ActionStatusDenied,
		Delivery:  agentbackend.DeliveryNotStarted,
		ErrorCode: "safety/consent_denied",
	}
	cancelled := agentbackend.ActionResult{
		ActionID:  "a3",
		Status:    agentbackend.ActionStatusCancelled,
		Delivery:  agentbackend.DeliveryNotStarted,
		ErrorCode: "cancelled",
	}
	delivered := agentbackend.ActionResult{
		ActionID: "a4",
		Status:   agentbackend.ActionStatusDelivered,
		Delivery: agentbackend.DeliveryDelivered,
	}
	req := agentbackend.ProviderRequest{
		Input: "open app via Run",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: obs},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
			{Kind: agentbackend.ContextAction, Action: &action},
			{Kind: agentbackend.ContextActionResult, ActionResult: &failed},
			{Kind: agentbackend.ContextActionResult, ActionResult: &denied},
			{Kind: agentbackend.ContextActionResult, ActionResult: &cancelled},
			{Kind: agentbackend.ContextActionResult, ActionResult: &delivered},
		},
	}
	msgs, err := buildMessagesForMode(req, true)
	if err != nil {
		t.Fatalf("buildMessagesForMode: %v", err)
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok {
		t.Fatalf("native content shape = %T %#v", msgs[1].Content, msgs[1].Content)
	}
	var textBuilder strings.Builder
	for _, part := range parts {
		if s, ok := part["text"].(string); ok {
			textBuilder.WriteString(s)
		}
	}
	text := textBuilder.String()
	for _, want := range []string{
		"actionId=a1 status=failed delivery=not_started errorCode=action/stale_target errorMessage=Target is stale",
		"actionId=a2 status=denied delivery=not_started errorCode=safety/consent_denied",
		"actionId=a3 status=cancelled delivery=not_started errorCode=cancelled",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("native context missing %q:\n%s", want, text)
		}
	}
	const instruction = "Do not repeat this action unchanged; adapt with a changed action or finish honestly."
	if got := strings.Count(text, instruction); got != 3 {
		t.Fatalf("non-repeat instruction count = %d, want 3 (failed, denied and not_started):\n%s", got, text)
	}
	deliveredIndex := strings.Index(text, "actionId=a4 status=delivered delivery=delivered")
	if deliveredIndex < 0 {
		t.Fatalf("native context missing delivered action_result:\n%s", text)
	}
	if strings.Contains(text[deliveredIndex:], instruction) {
		t.Fatalf("delivered action_result must not include non-repeat instruction:\n%s", text)
	}
}

func TestAcceleratedBlockedWindowCandidatesAndStepBlocker(t *testing.T) {
	desktop := nativeTestDesktopObs("snap_1")
	obsItem := agentbackend.ContextItem{Kind: agentbackend.ContextObservation, Observation: desktop}
	msgs, err := buildMessages(agentbackend.ProviderRequest{
		Input:   "inspect",
		Context: []agentbackend.ContextItem{obsItem},
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	content, _ := msgs[1].Content.(string)
	var minimizedLine string
	for _, line := range strings.Split(content, "\n") {
		if strings.Contains(line, `"windowId":21`) {
			minimizedLine = line
		}
	}
	if !strings.Contains(minimizedLine, `"blocked":"minimized"`) {
		t.Fatalf("blocked minimized window not marked: %q\n%s", minimizedLine, content)
	}
	var normalLine string
	for _, line := range strings.Split(content, "\n") {
		if strings.Contains(line, `"windowId":22`) {
			normalLine = line
		}
	}
	if normalLine == "" || strings.Contains(normalLine, `"blocked"`) {
		t.Fatalf("normal window should not be marked blocked: %q", normalLine)
	}
	if !strings.Contains(systemProtocolPrompt, "blocked token") || !strings.Contains(systemProtocolPrompt, "keep retrying minimized windows") {
		t.Fatal("accelerated prompt missing blocked/minimized guidance")
	}

	cases := []struct {
		name     string
		selector *agentbackend.ObserveWindowRequest
		want     string
	}{
		{"valid", &agentbackend.ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 22}, ""},
		{"minimized", &agentbackend.ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 21}, "minimized"},
		{"stale", &agentbackend.ObserveWindowRequest{SnapshotID: "snap_old", WindowID: 22}, "stale_snapshot"},
		{"unknown", &agentbackend.ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 999}, "unknown_window"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var summary StepSummary
			p := Provider{onStep: func(s StepSummary) { summary = s }}
			turn := agentbackend.ProviderTurn{ObserveWindow: tc.selector}
			got := p.completeDecision(turn, []agentbackend.ContextItem{obsItem}, nil)
			if got.ObserveWindow == nil || summary.Decision != "observe_window" {
				t.Fatalf("completeDecision = %+v summary=%+v", got, summary)
			}
			if summary.Blocker != tc.want {
				t.Fatalf("step blocker = %q, want %q", summary.Blocker, tc.want)
			}
		})
	}
}
