package agentopenai

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func testPromptFrame(id uint64, data string) agentbackend.ImageRef {
	return agentbackend.ImageRef{
		FrameID: id, PTSus: int64(id) * 1000, GeometryRevision: 1,
		SourceWidth: 1280, SourceHeight: 720, ImageWidth: 640, ImageHeight: 360,
		ScalePercent: 50, Format: "jpeg", Data: []byte(data),
	}
}

func promptPartTypes(parts []map[string]any) []string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		s, _ := part["type"].(string)
		out = append(out, s)
	}
	return out
}

func promptPartText(parts []map[string]any, index int) string {
	if index < 0 || index >= len(parts) {
		return ""
	}
	s, _ := parts[index]["text"].(string)
	return s
}

func promptPartImageURL(parts []map[string]any, index int) string {
	if index < 0 || index >= len(parts) {
		return ""
	}
	img, _ := parts[index]["image_url"].(map[string]any)
	url, _ := img["url"].(string)
	return url
}

func allPromptText(parts []map[string]any) string {
	var b strings.Builder
	for _, part := range parts {
		if s, ok := part["text"].(string); ok {
			b.WriteString(s)
		}
	}
	return b.String()
}

func TestBuildMessagesInterleavesHistoryAndCurrentImagesAccelerated(t *testing.T) {
	tPrev := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	tCur := time.Date(2026, 12, 24, 1, 0, 5, 0, time.UTC)
	prevObs := &agentbackend.Observation{
		SnapshotID: "snap_prev", ObservationRevision: 3, GeometryRevision: 1, ObservedAt: tPrev,
		Scope: "desktop", Text: "previous page text",
		CaptureEpoch: 1, AfterActionID: "turn-1-step-1", ObservedAfterAction: true,
		Desktop: &agentbackend.ObservationDesktop{
			VirtualScreen:    agentbackend.ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
			ForegroundWindow: &agentbackend.ObservationWindow{WindowID: 55, PID: 99, ProcessName: "chrome", WindowTitle: "Old Page", Foreground: true},
		},
	}
	curObs := &agentbackend.Observation{
		SnapshotID: "snap_cur", ObservationRevision: 4, GeometryRevision: 1, ObservedAt: tCur,
		Scope: "desktop", Text: "current page text",
		Desktop: &agentbackend.ObservationDesktop{
			VirtualScreen:    agentbackend.ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
			ForegroundWindow: &agentbackend.ObservationWindow{WindowID: 77, PID: 43, ProcessName: "notepad", WindowTitle: "Current", Foreground: true},
		},
	}
	prevFrame := testPromptFrame(11, "prev-image")
	curFrame := testPromptFrame(22, "cur-image")
	curObs.Image = &curFrame
	action1 := agentbackend.Action{ID: "a1", Type: agentbackend.ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_prev", "elementIndex": 0}}
	action2 := agentbackend.Action{ID: "a2", Type: agentbackend.ActionTypeText, Target: map[string]any{"kind": "element", "snapshotId": "snap_cur", "elementIndex": 1}, Params: map[string]any{"text": "hello"}}
	msgs, err := buildMessages(agentbackend.ProviderRequest{
		Input: "use history",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextAction, Action: &action1},
			{Kind: agentbackend.ContextObservationHistory, Observation: prevObs, Images: []agentbackend.ImageRef{prevFrame}},
			{Kind: agentbackend.ContextAction, Action: &action2},
			{Kind: agentbackend.ContextObservation, Observation: curObs},
		},
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok || len(parts) != 4 {
		t.Fatalf("accelerated content parts = %T len=%d, want 4: %#v", msgs[1].Content, len(parts), msgs[1].Content)
	}
	if got := promptPartTypes(parts); strings.Join(got, ",") != "text,image_url,text,image_url" {
		t.Fatalf("part types = %v, want text,image_url,text,image_url", got)
	}
	firstText := promptPartText(parts, 0)
	for _, want := range []string{
		"TURN CONTEXT", "actionId=a1",
		"previous observation (HISTORY ONLY; not current screen; do not use its snapshotId/coordinates for targets)",
		"snapshotId=snap_prev", "observationRevision=3", "scope=desktop",
		"freshness: captureEpoch=1 observedAfterAction=true stale=false afterActionId=turn-1-step-1",
		`foregroundWindow=`, `"processName":"chrome"`, `"windowId":55`,
		"text: previous page text", "previous screenshot: frameId=11",
	} {
		if !strings.Contains(firstText, want) {
			t.Fatalf("first text part missing %q:\n%s", want, firstText)
		}
	}
	if strings.Contains(firstText, "actionId=a2") || strings.Contains(firstText, "snapshotId=snap_cur") {
		t.Fatalf("first text part leaked later context:\n%s", firstText)
	}
	if got := promptPartImageURL(parts, 1); got != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte("prev-image")) {
		t.Fatalf("previous image url = %q", got)
	}
	secondText := promptPartText(parts, 2)
	for _, want := range []string{"actionId=a2", "snapshotId=snap_cur", `"processName":"notepad"`} {
		if !strings.Contains(secondText, want) {
			t.Fatalf("second text part missing %q:\n%s", want, secondText)
		}
	}
	if got := promptPartImageURL(parts, 3); got != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte("cur-image")) {
		t.Fatalf("current image url = %q", got)
	}
}

func TestBuildNativeMessagesInterleavesHistoryAndCurrentImages(t *testing.T) {
	prevObs := nativeTestDesktopObs("snap_prev")
	prevObs.ObservationRevision = 1
	prevObs.Text = "PREVIOUS_OBSERVATION_TEXT_SHOULD_NOT_RENDER_IN_NATIVE"
	curObs := nativeTestDesktopObs("snap_cur")
	curObs.ObservationRevision = 2
	prevFrame := nativeTestFrame(1, "prev-frame")
	curFrame := nativeTestFrame(2, "cur-frame")
	action := agentbackend.Action{ID: "a1", Type: agentbackend.ActionClick, Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_prev", "x": 10, "y": 20}}
	msgs, err := buildMessagesForMode(agentbackend.ProviderRequest{
		Input: "click with history",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservationHistory, Observation: prevObs, Images: []agentbackend.ImageRef{prevFrame}},
			{Kind: agentbackend.ContextAction, Action: &action},
			{Kind: agentbackend.ContextObservation, Observation: curObs},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{curFrame}},
		},
	}, true)
	if err != nil {
		t.Fatalf("buildMessagesForMode native: %v", err)
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok || len(parts) != 4 {
		t.Fatalf("native content parts = %T len=%d, want 4: %#v", msgs[1].Content, len(parts), msgs[1].Content)
	}
	if got := promptPartTypes(parts); strings.Join(got, ",") != "text,image_url,text,image_url" {
		t.Fatalf("native part types = %v, want text,image_url,text,image_url", got)
	}
	firstText := promptPartText(parts, 0)
	for _, want := range []string{
		"NATIVE INPUT CONTEXT",
		"previous observation (HISTORY ONLY; not current screen; do not use its snapshotId/coordinates for targets)",
		"snapshotId=snap_prev", `foregroundWindow=`, `"processName":"notepad"`,
		"previous screenshot: frameId=1",
	} {
		if !strings.Contains(firstText, want) {
			t.Fatalf("native first text part missing %q:\n%s", want, firstText)
		}
	}
	if strings.Contains(firstText, "PREVIOUS_OBSERVATION_TEXT_SHOULD_NOT_RENDER_IN_NATIVE") {
		t.Fatalf("native history unexpectedly rendered observation text:\n%s", firstText)
	}
	if got := promptPartImageURL(parts, 1); got != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte("prev-frame")) {
		t.Fatalf("native previous image url = %q", got)
	}
	secondText := promptPartText(parts, 2)
	for _, want := range []string{"actionId=a1", "snapshotId=snap_cur", "latest screenshot", "screenshot: frameId=2"} {
		if !strings.Contains(secondText, want) {
			t.Fatalf("native second text part missing %q:\n%s", want, secondText)
		}
	}
	if got := promptPartImageURL(parts, 3); got != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte("cur-frame")) {
		t.Fatalf("native current image url = %q", got)
	}
}

func TestHistoryItemsIgnoredForLatestObservationFrameAndTargetValidation(t *testing.T) {
	curObs := nativeTestDesktopObs("snap_cur")
	oldObs := nativeTestDesktopObs("snap_old")
	oldFrame := nativeTestFrame(1, "old-frame")
	curFrame := nativeTestFrame(2, "cur-frame")
	ctx := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: curObs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{curFrame}},
		{Kind: agentbackend.ContextObservationHistory, Observation: oldObs, Images: []agentbackend.ImageRef{oldFrame}},
	}
	if got := latestObservation(ctx); got == nil || got.SnapshotID != "snap_cur" {
		t.Fatalf("latestObservation = %+v, want snap_cur", got)
	}
	frame, _, _, ok := latestNativeFrame(ctx)
	if !ok || frame == nil || frame.FrameID != 2 {
		t.Fatalf("latestNativeFrame = %+v ok=%t, want current frame 2", frame, ok)
	}
	turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","snapshotId":"snap_old","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse stale target: %v", err)
	}
	rejected := checkObservationTargetsForMode(turn, ctx, true)
	if rejected.ToolError == nil || rejected.Action != nil || !strings.Contains(rejected.ToolError.Message, "latest observation snapshotId") {
		t.Fatalf("history snapshot target was not rejected: %+v", rejected)
	}
	turn, err = parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse omitted target: %v", err)
	}
	accepted := checkObservationTargetsForMode(turn, ctx, true)
	if accepted.ToolError != nil || accepted.Action == nil || accepted.Action.Target["snapshotId"] != "snap_cur" {
		t.Fatalf("omitted snapshot did not resolve to current observation: %+v", accepted)
	}
}

func TestHistoryImagesNeverDisplaceCurrentFrameBudget(t *testing.T) {
	prevObs := nativeTestDesktopObs("snap_prev")
	huge := testPromptFrame(1, "")
	huge.Data = make([]byte, maxImageBytesInPrompt-4)
	curFrame := nativeTestFrame(2, "current-frame-bytes")
	msgs, err := buildMessagesForMode(agentbackend.ProviderRequest{
		Input: "budget",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservationHistory, Observation: prevObs, Images: []agentbackend.ImageRef{huge}},
			{Kind: agentbackend.ContextObservation, Observation: nativeTestDesktopObs("snap_cur")},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{curFrame}},
		},
	}, true)
	if err != nil {
		t.Fatalf("buildMessagesForMode: %v", err)
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok {
		t.Fatalf("content = %T, want parts due to current frame", msgs[1].Content)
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
		t.Fatalf("image parts = %d, want only current frame", len(imageParts))
	}
	url, _ := imageParts[0]["image_url"].(map[string]any)["url"].(string)
	if want := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte("current-frame-bytes")); url != want {
		t.Fatalf("attached image = %q, want current frame", url)
	}
	text := textBuilder.String()
	for _, want := range []string{"attached=false", "previous screenshot: frameId=1", "screenshot: frameId=2"} {
		if !strings.Contains(text, want) {
			t.Fatalf("budget context missing %q:\n%s", want, text)
		}
	}
}

func TestNativeFocusedTargetOmittedNormalizesAndExplicitInvalidRejected(t *testing.T) {
	for _, tc := range []struct {
		args string
		typ  agentbackend.ActionType
	}{
		{`{"type":"press_key","params":{"key":"enter"}}`, agentbackend.ActionPressKey},
		{`{"type":"type_text","params":{"text":"hello"}}`, agentbackend.ActionTypeText},
		{`{"type":"press_key","target":{},"params":{"key":"enter"}}`, agentbackend.ActionPressKey},
	} {
		turn, err := parseToolCallForMode("perform_action", []byte(tc.args), true)
		if err != nil || turn.Action == nil {
			t.Fatalf("omitted native focused target %s: turn=%+v err=%v", tc.args, turn, err)
		}
		if turn.Action.Type != tc.typ || turn.Action.Target["kind"] != "focused" {
			t.Fatalf("normalized action = %+v target=%#v", turn.Action, turn.Action.Target)
		}
	}
	invalid := []string{
		`{"type":"press_key","target":{"kind":"element","elementIndex":0},"params":{"key":"enter"}}`,
		`{"type":"type_text","target":{"kind":"desktopPoint","x":1,"y":2},"params":{"text":"x"}}`,
		`{"type":"wait","target":{"kind":"focused"},"params":{"durationMs":100}}`,
	}
	for _, args := range invalid {
		if _, err := parseToolCallForMode("perform_action", []byte(args), true); err == nil {
			t.Fatalf("native invalid target accepted: %s", args)
		}
	}
	if _, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","params":{"method":"auto"}}`), true); err == nil || !strings.Contains(err.Error(), "requires target") {
		t.Fatalf("native click without target error = %v", err)
	}
}

func TestObservationSummaryRenderedInCurrentAndHistoryContext(t *testing.T) {
	now := time.Date(2026, 12, 24, 1, 30, 0, 0, time.UTC)
	frame := testPromptFrame(91, "current-image")
	prev := &agentbackend.Observation{
		SnapshotID: "snap_prev", ObservationRevision: 1, GeometryRevision: 1, ObservedAt: now.Add(-time.Second),
		Scope: "desktop", Summary: "Old error dialog: validation failed; Close Notice button visible.",
		Desktop: &agentbackend.ObservationDesktop{
			VirtualScreen:    agentbackend.ObservationRect{Width: 1920, Height: 1080},
			ForegroundWindow: &agentbackend.ObservationWindow{WindowID: 5, PID: 42, ProcessName: "powershell", WindowTitle: "Fixture", Foreground: true},
		},
	}
	cur := &agentbackend.Observation{
		SnapshotID: "snap_cur", ObservationRevision: 2, GeometryRevision: 1, ObservedAt: now,
		Scope: "desktop", Summary: "Validation form with SAI-274 entered and Submit button.",
		Desktop: &agentbackend.ObservationDesktop{
			VirtualScreen:    agentbackend.ObservationRect{Width: 1920, Height: 1080},
			ForegroundWindow: &agentbackend.ObservationWindow{WindowID: 5, PID: 42, ProcessName: "powershell", WindowTitle: "Fixture", Foreground: true},
		},
	}
	for _, native := range []bool{true, false} {
		msgs, err := buildMessagesForMode(agentbackend.ProviderRequest{
			Input: "continue",
			Context: []agentbackend.ContextItem{
				{Kind: agentbackend.ContextObservationHistory, Observation: prev},
				{Kind: agentbackend.ContextObservation, Observation: cur, Images: []agentbackend.ImageRef{frame}},
			},
		}, native)
		if err != nil {
			t.Fatalf("buildMessagesForMode(native=%t): %v", native, err)
		}
		var text string
		switch content := msgs[1].Content.(type) {
		case string:
			text = content
		case []map[string]any:
			text = allPromptText(content)
		default:
			t.Fatalf("content = %T", msgs[1].Content)
		}
		for _, want := range []string{
			"previous observation (HISTORY ONLY; not current screen; do not use its snapshotId/coordinates for targets)",
			"screenSummary: Old error dialog: validation failed; Close Notice button visible.",
			"screenSummary: Validation form with SAI-274 entered and Submit button.",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("native=%t context missing %q:\n%s", native, want, text)
			}
		}
	}
}

func TestToolErrorRenderingIncludesExactShapeReminder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		native bool
		tool   string
	}{
		{"native perform_action", true, "perform_action"},
		{"native tool_error", true, "tool_error"},
		{"accelerated perform_action", false, "perform_action"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs, err := buildMessagesForMode(agentbackend.ProviderRequest{
				Input: "UNIQUE_USER_REQUEST_TEXT",
				Context: []agentbackend.ContextItem{{
					Kind:      agentbackend.ContextToolError,
					ToolError: &agentbackend.ToolError{Tool: tc.tool, Message: "perform_action requires type"},
				}},
			}, tc.native)
			if err != nil {
				t.Fatalf("buildMessagesForMode: %v", err)
			}
			var text string
			switch content := msgs[1].Content.(type) {
			case string:
				text = content
			case []map[string]any:
				text = allPromptText(content)
			default:
				t.Fatalf("content = %T", msgs[1].Content)
			}
			const marker = "Exact perform_action JSON shape:"
			idx := strings.Index(text, marker)
			if idx < 0 {
				t.Fatalf("tool_error context missing shape reminder:\n%s", text)
			}
			reminder := text[idx:]
			for _, want := range []string{`{"type":"...","target":{...},"params":{...}}`, "press_key", "type_text", "click", "wait", `{"durationMs":100}`, "Include type, target (except wait) and params."} {
				if !strings.Contains(reminder, want) {
					t.Fatalf("shape reminder missing %q: %s", want, reminder)
				}
			}
			if tc.native && !strings.Contains(reminder, `{"kind":"focused"}`) {
				t.Fatalf("native shape reminder missing focused example: %s", reminder)
			}
			if strings.Contains(reminder, "UNIQUE_USER_REQUEST_TEXT") {
				t.Fatalf("shape reminder leaked user text: %s", reminder)
			}
		})
	}
}
