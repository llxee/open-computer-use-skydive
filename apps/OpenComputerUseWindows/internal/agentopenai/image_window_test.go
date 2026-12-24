package agentopenai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestRequestImagesToolSchemaWindow(t *testing.T) {
	var tool *chatTool
	for _, item := range chatTools() {
		if item.Function.Name == "request_images" {
			cp := item
			tool = &cp
			break
		}
	}
	if tool == nil {
		t.Fatal("request_images tool missing")
	}
	desc := tool.Function.Description
	for _, want := range []string{"historical window", "kind=window", "30000", "default 8", "degraded", "truncated", "visual context only"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("request_images description missing %q: %s", want, desc)
		}
	}
	params := tool.Function.Parameters
	if params["type"] != "object" || params["additionalProperties"] != false {
		t.Fatalf("request_images params schema = %#v", params)
	}
	props, ok := params["properties"].(map[string]any)
	if !ok {
		t.Fatalf("request_images properties = %#v", params["properties"])
	}
	kind := props["kind"].(map[string]any)
	enum, ok := kind["enum"].([]string)
	if !ok {
		t.Fatalf("kind enum = %#v", kind["enum"])
	}
	wantEnum := []string{"latest", "last_n", "window"}
	if len(enum) != len(wantEnum) {
		t.Fatalf("kind enum = %v, want %v", enum, wantEnum)
	}
	for i := range wantEnum {
		if enum[i] != wantEnum[i] {
			t.Fatalf("kind enum = %v, want %v", enum, wantEnum)
		}
	}

	checkIntProp := func(name string, wantMin, wantMax int, wantMaxSet bool) {
		t.Helper()
		raw, ok := props[name].(map[string]any)
		if !ok {
			t.Fatalf("%s property = %#v", name, props[name])
		}
		if raw["type"] != "integer" {
			t.Fatalf("%s type = %#v, want integer", name, raw["type"])
		}
		min := schemaInt(t, raw["minimum"], name+".minimum")
		if min != wantMin {
			t.Fatalf("%s minimum = %d, want %d", name, min, wantMin)
		}
		if wantMaxSet {
			max := schemaInt(t, raw["maximum"], name+".maximum")
			if max != wantMax {
				t.Fatalf("%s maximum = %d, want %d", name, max, wantMax)
			}
		} else if _, present := raw["maximum"]; present {
			t.Fatalf("%s unexpectedly has maximum: %#v", name, raw["maximum"])
		}
	}
	checkIntProp("count", 0, 8, true)
	checkIntProp("windowMs", agentbackend.MinImageWindowMs, agentbackend.MaxImageWindowMs, true)
	checkIntProp("endMs", 0, 0, false)
	checkIntProp("maxFrames", 1, agentbackend.MaxImageWindowFrames, true)
}

func schemaInt(t *testing.T, v any, what string) int {
	t.Helper()
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		t.Fatalf("%s = %#v, want integer", what, v)
		return 0
	}
}

func TestParseRequestImagesWindowAndDefaults(t *testing.T) {
	cases := []struct {
		name string
		args string
		want agentbackend.ImageRequest
	}{
		{
			name: "window defaults",
			args: `{"kind":"window"}`,
			want: agentbackend.ImageRequest{
				Kind:      agentbackend.ImageWindow,
				WindowMs:  agentbackend.DefaultImageWindowMs,
				EndMs:     0,
				MaxFrames: agentbackend.DefaultImageWindowFrames,
			},
		},
		{
			name: "window explicit",
			args: `{"kind":"window","windowMs":1500,"endMs":200,"maxFrames":4}`,
			want: agentbackend.ImageRequest{
				Kind:      agentbackend.ImageWindow,
				WindowMs:  1500,
				EndMs:     200,
				MaxFrames: 4,
			},
		},
		{
			name: "window zero values normalized",
			args: `{"kind":"window","windowMs":0,"endMs":0,"maxFrames":0}`,
			want: agentbackend.ImageRequest{
				Kind:      agentbackend.ImageWindow,
				WindowMs:  agentbackend.DefaultImageWindowMs,
				MaxFrames: agentbackend.DefaultImageWindowFrames,
			},
		},
		{
			name: "last_n default count preserved",
			args: `{"kind":"last_n"}`,
			want: agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 1},
		},
		{
			name: "empty kind stays latest",
			args: `{}`,
			want: agentbackend.ImageRequest{Kind: agentbackend.ImageLatest},
		},
		{
			name: "latest count above one normalized to last_n",
			args: `{"kind":"latest","count":2}`,
			want: agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			turn, err := parseToolCall("request_images", json.RawMessage(tc.args))
			if err != nil {
				t.Fatalf("parseToolCall: %v", err)
			}
			if turn.RequestImages == nil {
				t.Fatalf("turn missing RequestImages: %+v", turn)
			}
			if *turn.RequestImages != tc.want {
				t.Fatalf("RequestImages = %+v, want %+v", *turn.RequestImages, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		args string
		want string
	}{
		{"unsupported kind", `{"kind":"first"}`, "unsupported request_images kind"},
		{"window count set", `{"kind":"window","count":2,"windowMs":1000,"maxFrames":3}`, "kind=window must not set count"},
		{"latest window fields", `{"kind":"latest","windowMs":500}`, "kind=latest must not set windowMs/endMs/maxFrames"},
		{"last_n window fields", `{"kind":"last_n","count":2,"windowMs":500}`, "kind=last_n must not set windowMs/endMs/maxFrames"},
		{"latest count too large", `{"kind":"latest","count":9}`, "count must be between 1 and 8"},
		{"last_n count too large", `{"kind":"last_n","count":9}`, "count must be between 1 and 8"},
		{"negative count", `{"kind":"last_n","count":-1}`, "count must not be negative"},
		{"window endMs out of range", `{"kind":"window","windowMs":1000,"endMs":1000}`, "endMs must be within"},
		{"window maxFrames out of range", `{"kind":"window","maxFrames":17}`, "maxFrames must be within"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if _, err := parseToolCall("request_images", json.RawMessage(tc.args)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestRequestImagesParseErrorBecomesToolError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"request_images","arguments":"{\"kind\":\"window\",\"count\":2}"}}]}}]}`))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, SessionID: "s"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "x",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test"),
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.ToolError == nil || turn.ToolError.Tool != "request_images" || !strings.Contains(turn.ToolError.Message, "kind=window must not set count") {
		t.Fatalf("tool error = %+v, want request_images count error", turn.ToolError)
	}
}

func TestParseActionTargetKindValidation(t *testing.T) {
	valid := []string{
		`{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":1},"params":{}}`,
		`{"type":"click","target":{"kind":"desktopPoint","snapshotId":"snap_1","x":10,"y":20},"params":{}}`,
		`{"type":"hover","target":{"kind":"desktopElement","snapshotId":"snap_1","elementIndex":2},"params":{}}`,
		`{"type":"drag","target":{"kind":"desktopPoint","snapshotId":"snap_1","x":10,"y":20},"params":{}}`,
		`{"type":"move","target":{"kind":"desktopPoint","snapshotId":"snap_1","x":10,"y":20},"params":{}}`,
		`{"type":"type_text","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"text":"hi"}}`,
		`{"type":"press_key","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"key":"enter"}}`,
		`{"type":"set_value","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"value":"hi"}}`,
		`{"type":"scroll","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"direction":"down"}}`,
		`{"type":"wait","params":{"durationMs":100}}`,
	}
	for _, args := range valid {
		if _, err := parseToolCall("perform_action", []byte(args)); err != nil {
			t.Fatalf("valid perform_action %s rejected: %v", args, err)
		}
	}
	invalid := []struct {
		name string
		args string
		want string
	}{
		{"type_text desktopPoint", `{"type":"type_text","target":{"kind":"desktopPoint","snapshotId":"snap_1","x":1,"y":2},"params":{"text":"hi"}}`, "requires target.kind=element"},
		{"press_key desktopElement", `{"type":"press_key","target":{"kind":"desktopElement","snapshotId":"snap_1","elementIndex":2},"params":{"key":"enter"}}`, "requires target.kind=element"},
		{"type_text missing target", `{"type":"type_text","params":{"text":"hi"}}`, "requires target"},
		{"hover element target", `{"type":"hover","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{}}`, "requires target.kind=desktopPoint or desktopElement"},
		{"wait with target", `{"type":"wait","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{}}`, "wait must not include target"},
		{"unknown type", `{"type":"teleport","params":{}}`, "unsupported action type"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseToolCall("perform_action", []byte(tc.args)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
	if _, err := parseToolCall("perform_actions", []byte(`{"actions":[{"type":"type_text","target":{"kind":"desktopPoint","snapshotId":"snap_1","x":1,"y":2},"params":{"text":"hi"}}]}`)); err == nil || !strings.Contains(err.Error(), "step 1") || !strings.Contains(err.Error(), "requires target.kind=element") {
		t.Fatalf("batch target kind error = %v", err)
	}
}

func TestBuildMessagesIncludesWindowDiscovery(t *testing.T) {
	msgs, err := buildMessages(agentbackend.ProviderRequest{
		Input: "click taskbar",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextAction, Action: &agentbackend.Action{
				ID: "a1", Type: agentbackend.ActionClick,
				Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_1", "x": 10, "y": 20},
			}},
			{Kind: agentbackend.ContextActionResult, ActionResult: &agentbackend.ActionResult{
				ActionID: "a1", Status: agentbackend.ActionStatusDelivered, Delivery: agentbackend.DeliveryDelivered,
				WindowDiscovery: &agentbackend.WindowDiscovery{
					Status: "timed_out", WindowFound: false, WaitedMs: 5000,
				},
				BoundWindowID: 0,
			}},
		},
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	content, _ := msgs[1].Content.(string)
	for _, want := range []string{
		"windowDiscovery={status=timed_out,windowFound=false,reused=false,newWindow=false,foregroundChanged=false,waitedMs=5000}",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("prompt missing %q:\n%s", want, content)
		}
	}
}

func TestSystemPromptHistoricalWindowGuidance(t *testing.T) {
	for _, want := range []string{
		"kind=window",
		"windowMs (default 30000",
		"endMs",
		"maxFrames (default 8, max 16)",
		"Historical frames are visual context only and must never be used for action targeting or coordinate validation",
		"staleGeometry",
		"degraded",
		"do not retry endlessly",
		// Existing rules must remain present.
		"1. Only use a snapshotId/elementIndex from the latest \"observation\" context entry.",
		"15. perform_actions batches only consecutive steps",
	} {
		if !strings.Contains(systemProtocolPrompt, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
}

func TestBuildMessagesImageWindowMetadata(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "inspect window",
		Context: []agentbackend.ContextItem{{
			Kind: agentbackend.ContextImages,
			Images: []agentbackend.ImageRef{
				{
					FrameID:                7,
					PTSus:                  7000,
					CapturedAtUs:           123456,
					GeometryRevision:       2,
					SourceWidth:            100,
					SourceHeight:           50,
					ImageWidth:             50,
					ImageHeight:            25,
					ScalePercent:           50,
					Format:                 "jpeg",
					StaleGeometry:          true,
					HistoryDegraded:        true,
					HistoryDegradedReasons: []string{"low_buffer", "truncated"},
					WindowRequestedMs:      15000,
					WindowAvailableMs:      12000,
					Data:                   []byte("secretbytes"),
				},
				{
					FrameID:          8,
					PTSus:            8000,
					GeometryRevision: 2,
					SourceWidth:      100,
					SourceHeight:     50,
					ImageWidth:       50,
					ImageHeight:      25,
					ScalePercent:     50,
					Format:           "jpeg",
				},
			},
		}},
	}
	messages, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	var textBuilder strings.Builder
	if text, ok := messages[1].Content.(string); ok {
		textBuilder.WriteString(text)
	} else {
		parts, partsOK := messages[1].Content.([]map[string]any)
		if !partsOK || len(parts) == 0 {
			t.Fatalf("user content = %T, want text or text+image parts", messages[1].Content)
		}
		for _, part := range parts {
			if body, bodyOK := part["text"].(string); bodyOK {
				textBuilder.WriteString(body)
			}
		}
	}
	text := textBuilder.String()
	var frame7Line, frame8Line string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "image metadata: frameId=7 ") {
			frame7Line = line
		}
		if strings.HasPrefix(line, "image metadata: frameId=8 ") {
			frame8Line = line
		}
	}
	if frame7Line == "" || frame8Line == "" {
		t.Fatalf("missing metadata lines in prompt: %s", text)
	}
	for _, want := range []string{
		"capturedAtUs=123456",
		"staleGeometry=true",
		"historyDegraded=true",
		"windowRequestedMs=15000",
		"windowAvailableMs=12000",
		"degradedReasons=low_buffer,truncated",
	} {
		if !strings.Contains(frame7Line, want) {
			t.Fatalf("frame 7 metadata line missing %q: %s", want, frame7Line)
		}
	}
	for _, unwanted := range []string{"capturedAtUs=", "staleGeometry", "historyDegraded", "windowRequestedMs", "windowAvailableMs", "degradedReasons"} {
		if strings.Contains(frame8Line, unwanted) {
			t.Fatalf("frame 8 metadata line unexpectedly includes %q: %s", unwanted, frame8Line)
		}
	}
	if strings.Contains(text, "secretbytes") {
		t.Fatalf("prompt leaked image bytes: %s", text)
	}
}

func buildMessagesUserText(t *testing.T, req agentbackend.ProviderRequest) string {
	t.Helper()
	messages, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	content, ok := messages[1].Content.(string)
	if !ok {
		t.Fatalf("user content = %T, want plain text with no image parts", messages[1].Content)
	}
	return content
}

func TestBuildMessagesZeroFrameDegradedWindowMetadata(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "inspect history",
		Context: []agentbackend.ContextItem{{
			Kind:   agentbackend.ContextImages,
			Images: []agentbackend.ImageRef{},
			ImageMeta: &agentbackend.ImagePullMeta{
				Kind:               agentbackend.ImageWindow,
				RequestedWindowMs:  1500,
				EndMs:              200,
				AvailableWindowMs:  1400,
				OldestCapturedAtUs: 111000,
				NewestCapturedAtUs: 222000,
				Truncated:          true,
				Degraded:           true,
				DegradedReasons:    []string{"history_empty", "no_frames_in_window"},
				StaleGeometry:      true,
			},
		}},
	}
	text := buildMessagesUserText(t, req)
	for _, want := range []string{
		"images: [] window requestedWindowMs=1500 endMs=200 availableWindowMs=1400 degraded=true",
		"oldestCapturedAtUs=111000",
		"newestCapturedAtUs=222000",
		"truncated=true",
		"staleGeometry=true",
		"degradedReasons=history_empty,no_frames_in_window",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("zero-frame metadata prompt missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "image_url") {
		t.Fatalf("zero-frame prompt unexpectedly contains image part: %s", text)
	}
	if again := buildMessagesUserText(t, req); again != text {
		t.Fatalf("zero-frame metadata rendering is not deterministic")
	}
}

func TestBuildMessagesZeroFrameDegradedReasonsBounded(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "inspect history",
		Context: []agentbackend.ContextItem{{
			Kind:   agentbackend.ContextImages,
			Images: []agentbackend.ImageRef{},
			ImageMeta: &agentbackend.ImagePullMeta{
				Kind:            agentbackend.ImageWindow,
				Degraded:        true,
				DegradedReasons: []string{"History_Empty", "history_empty", "bad reason", strings.Repeat("x", 65), "no_frames_in_window"},
			},
		}},
	}
	text := buildMessagesUserText(t, req)
	if !strings.Contains(text, "degradedReasons=history_empty,no_frames_in_window") {
		t.Fatalf("bounded reasons line missing: %s", text)
	}
	if strings.Contains(text, "bad reason") || strings.Contains(text, strings.Repeat("x", 65)) {
		t.Fatalf("invalid reasons leaked into prompt: %s", text)
	}
}

func TestBuildMessagesEmptyImagesNilMetaUnchanged(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "inspect",
		Context: []agentbackend.ContextItem{{
			Kind:   agentbackend.ContextImages,
			Images: []agentbackend.ImageRef{},
		}},
	}
	text := buildMessagesUserText(t, req)
	const want = "images: [] (runtime returned no frames or reported a capture limitation)"
	if !strings.Contains(text, want) {
		t.Fatalf("legacy empty images line missing: %s", text)
	}
	if strings.Contains(text, "requestedWindowMs=") || strings.Contains(text, "degradedReasons=") {
		t.Fatalf("nil ImageMeta unexpectedly rendered window metadata: %s", text)
	}
}

func TestZeroFrameDegradedMetadataGuidance(t *testing.T) {
	var tool *chatTool
	for _, item := range chatTools() {
		if item.Function.Name == "request_images" {
			cp := item
			tool = &cp
			break
		}
	}
	if tool == nil {
		t.Fatal("request_images tool missing")
	}
	for _, want := range []string{
		"zero-frame window response",
		"degradedReasons",
		"visual-history context only",
		"evidence of screen content",
		"do not retry endlessly",
	} {
		if !strings.Contains(tool.Function.Description, want) {
			t.Fatalf("request_images description missing %q: %s", want, tool.Function.Description)
		}
	}
	for _, want := range []string{
		"zero frames with degradedReasons",
		"visual-history context only",
		"evidence of screen content",
		"action targeting or coordinate validation",
		"do not retry endlessly",
	} {
		if !strings.Contains(systemProtocolPrompt, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
}
