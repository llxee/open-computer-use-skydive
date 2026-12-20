package agentopenai

import (
	"encoding/json"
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
			name: "window count passed through for backend rejection",
			args: `{"kind":"window","count":2,"windowMs":1000,"maxFrames":3}`,
			want: agentbackend.ImageRequest{
				Kind:      agentbackend.ImageWindow,
				Count:     2,
				WindowMs:  1000,
				MaxFrames: 3,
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
			name: "latest window fields passed through for backend rejection",
			args: `{"kind":"latest","windowMs":500}`,
			want: agentbackend.ImageRequest{Kind: agentbackend.ImageLatest, WindowMs: 500},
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

	if _, err := parseToolCall("request_images", json.RawMessage(`{"kind":"first"}`)); err == nil || !strings.Contains(err.Error(), "unsupported request_images kind") {
		t.Fatalf("unsupported kind error = %v", err)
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
	text, ok := messages[1].Content.(string)
	if !ok {
		parts, partsOK := messages[1].Content.([]map[string]any)
		if !partsOK || len(parts) == 0 {
			t.Fatalf("user content = %T, want text or text+image parts", messages[1].Content)
		}
		body, bodyOK := parts[0]["text"].(string)
		if !bodyOK {
			t.Fatalf("first user content part = %#v, want text", parts[0])
		}
		text = body
	}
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
