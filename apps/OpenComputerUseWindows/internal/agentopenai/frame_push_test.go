package agentopenai

import (
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestBuildMessagesFramePushMetadataAndImages(t *testing.T) {
	img := func(id uint64) agentbackend.ImageRef {
		return agentbackend.ImageRef{
			FrameID: id, PTSus: int64(id) * 1000, CapturedAtUs: int64(id) * 2000,
			GeometryRevision: 2, SourceWidth: 1280, SourceHeight: 800,
			ImageWidth: 640, ImageHeight: 400, ScalePercent: 50, Format: "jpeg",
			Data: []byte("img-" + string(rune('0'+id))),
		}
	}
	req := agentbackend.ProviderRequest{
		Input: "look at the screen",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: &agentbackend.Observation{
				SnapshotID: "snap_1", ObservationRevision: 1, GeometryRevision: 2, Text: "fixture",
			}},
			{
				Kind:   agentbackend.ContextImages,
				Images: []agentbackend.ImageRef{img(1), img(2)},
				FramePush: &agentbackend.FramePushMeta{
					Mode: agentbackend.FramePushWindow, WindowMs: 3000, MaxFrames: 3,
					Returned: 4, Delivered: 2, SkippedDuplicates: 1, Truncated: true,
					Degraded: true, StaleGeometry: true, WindowAvailableMs: 2500,
					DegradedReasons: []string{"history_shorter_than_requested", "no_frames_in_window"},
				},
			},
		},
	}
	msgs, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2", len(msgs))
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok || len(parts) != 4 {
		t.Fatalf("user content should interleave 2 text + 2 images, got %T len=%d", msgs[1].Content, len(parts))
	}
	if parts[0]["type"] != "text" || parts[1]["type"] != "image_url" || parts[2]["type"] != "text" || parts[3]["type"] != "image_url" {
		t.Fatalf("unexpected interleaved part types: %#v", parts)
	}
	text := parts[0]["text"].(string)
	secondText := parts[2]["text"].(string)
	for _, want := range []string{
		"auto_frames: mode=window returned=4 delivered=2 windowMs=3000 maxFrames=3 skippedDuplicates=1 truncated=true degraded=true staleGeometry=true availableWindowMs=2500 degradedReasons=history_shorter_than_requested,no_frames_in_window",
		"auto frame metadata: frameId=1",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame push prompt missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(secondText, "auto frame metadata: frameId=2") {
		t.Fatalf("second frame metadata missing:\n%s", secondText)
	}
	if strings.Contains(text, "image metadata:") {
		t.Fatalf("auto frames unexpectedly rendered as explicit image metadata:\n%s", text)
	}
	if !strings.Contains(msgs[0].Content.(string), "auto_frames metadata") {
		t.Fatalf("system prompt missing frame push guidance")
	}
}

func TestBuildMessagesFramePushZeroFrameDegraded(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "look",
		Context: []agentbackend.ContextItem{
			{
				Kind:   agentbackend.ContextImages,
				Images: []agentbackend.ImageRef{},
				FramePush: &agentbackend.FramePushMeta{
					Mode: agentbackend.FramePushWindow, WindowMs: 3000, MaxFrames: 3,
					Returned: 0, Delivered: 0, Degraded: true,
					DegradedReasons: []string{"no_frames_in_window"},
				},
			},
		},
	}
	msgs, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	text, ok := msgs[1].Content.(string)
	if !ok {
		t.Fatalf("zero-frame degraded push must not fabricate image parts: %T", msgs[1].Content)
	}
	for _, want := range []string{
		"auto_frames: mode=window returned=0 delivered=0 windowMs=3000 maxFrames=3 degraded=true degradedReasons=no_frames_in_window",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("zero-frame degraded prompt missing %q:\n%s", want, text)
		}
	}
}

func TestBuildMessagesFramePushBudgetMetadata(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "look",
		Context: []agentbackend.ContextItem{
			{
				Kind:   agentbackend.ContextImages,
				Images: []agentbackend.ImageRef{},
				FramePush: &agentbackend.FramePushMeta{
					Mode: agentbackend.FramePushWindow, WindowMs: 3000, MaxFrames: 3,
					MaxBytes: agentbackend.MinFramePushMaxBytes,
					Returned: 3, Delivered: 0, OmittedFrames: 3, Truncated: true,
					Degraded:        true,
					DegradedReasons: []string{agentbackend.FramePushBudgetDegradedReason},
				},
			},
		},
	}
	msgs, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	text, ok := msgs[1].Content.(string)
	if !ok {
		t.Fatalf("zero-frame budget push must not fabricate image parts: %T", msgs[1].Content)
	}
	want := "auto_frames: mode=window returned=3 delivered=0 windowMs=3000 maxFrames=3 maxBytes=65536 omittedFrames=3 truncated=true degraded=true degradedReasons=frames_omitted_for_frame_push_budget"
	if !strings.Contains(text, want) {
		t.Fatalf("zero-frame budget prompt missing %q:\n%s", want, text)
	}
}

func TestBuildMessagesExplicitImagesKeepLegacyMetadataLabel(t *testing.T) {
	req := agentbackend.ProviderRequest{
		Input: "explicit",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{{
				FrameID: 9, PTSus: 9000, GeometryRevision: 1, SourceWidth: 100, SourceHeight: 50,
				ImageWidth: 50, ImageHeight: 25, ScalePercent: 50, Format: "jpeg", Data: []byte("x"),
			}}},
		},
	}
	msgs, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	parts, ok := msgs[1].Content.([]map[string]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("explicit image content = %T", msgs[1].Content)
	}
	text := parts[0]["text"].(string)
	if !strings.Contains(text, "image metadata: frameId=9") || strings.Contains(text, "auto_frames:") {
		t.Fatalf("explicit image metadata changed unexpectedly:\n%s", text)
	}
}
