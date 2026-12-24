package agentopenai

import (
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func freshnessContextText(t *testing.T, msg chatMessage) string {
	t.Helper()
	switch content := msg.Content.(type) {
	case string:
		return content
	case []map[string]any:
		if len(content) == 0 {
			t.Fatalf("message content parts = 0")
		}
		text, ok := content[0]["text"].(string)
		if !ok {
			t.Fatalf("first content part = %#v, want text", content[0])
		}
		return text
	default:
		t.Fatalf("message content = %T", msg.Content)
		return ""
	}
}

func TestProviderContextRendersObservationAndFrameFreshness(t *testing.T) {
	obs := nativeTestDesktopObs("snap_fresh")
	obs.CaptureEpoch = 3
	obs.AfterActionID = "turn-1-step-1"
	obs.ObservedAfterAction = true
	frame := nativeTestFrame(4, "fresh-frame")
	frame.CaptureEpoch = 3
	frame.AfterActionID = "turn-1-step-1"
	frame.ObservedAfterAction = true
	req := agentbackend.ProviderRequest{
		Input: "verify freshness rendering",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: obs},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
		},
	}
	msgs, err := buildMessagesForMode(req, false)
	if err != nil {
		t.Fatalf("buildMessagesForMode: %v", err)
	}
	text := freshnessContextText(t, msgs[1])
	for _, want := range []string{
		"freshness: captureEpoch=3 observedAfterAction=true stale=false afterActionId=turn-1-step-1",
		"image metadata: frameId=4",
		" captureEpoch=3 observedAfterAction=true stale=false afterActionId=turn-1-step-1",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("accelerated context missing %q:\n%s", want, text)
		}
	}

	nativeMsgs, err := buildMessagesForMode(req, true)
	if err != nil {
		t.Fatalf("buildMessagesForMode native: %v", err)
	}
	nativeText := freshnessContextText(t, nativeMsgs[1])
	for _, want := range []string{
		"freshness: captureEpoch=3 observedAfterAction=true stale=false afterActionId=turn-1-step-1",
		"screenshot: frameId=4",
		" captureEpoch=3 observedAfterAction=true stale=false afterActionId=turn-1-step-1",
	} {
		if !strings.Contains(nativeText, want) {
			t.Fatalf("native context missing %q:\n%s", want, nativeText)
		}
	}
}

func TestNativeFrameSelectionRejectsFrameOlderThanObservationWatermark(t *testing.T) {
	obs := nativeTestDesktopObs("snap_fresh")
	obs.CaptureEpoch = 2
	obs.ObservedAfterAction = true
	obs.AfterActionID = "turn-1-step-1"

	oldFrame := nativeTestFrame(1, "old-frame")
	oldFrame.CaptureEpoch = 1
	oldHistory := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{oldFrame}},
	}
	if _, _, _, ok := latestNativeFrame(oldHistory); ok {
		t.Fatal("frame with an older capture epoch must not ground a native action")
	}
	turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse native action: %v", err)
	}
	gotOld := checkObservationTargetsForMode(turn, oldHistory, true)
	if gotOld.ToolError == nil || gotOld.Action != nil || !strings.Contains(gotOld.ToolError.Message, "screenshot frame") {
		t.Fatalf("older frame validation = %+v, want screenshot rejection", gotOld)
	}

	freshFrame := nativeTestFrame(2, "fresh-frame")
	freshFrame.CaptureEpoch = 2
	freshFrame.AfterActionID = "turn-1-step-1"
	freshFrame.ObservedAfterAction = true
	freshHistory := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{freshFrame}},
	}
	if _, _, _, ok := latestNativeFrame(freshHistory); !ok {
		t.Fatal("current post-action frame should ground a native action")
	}
	turn, err = parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse native action fresh: %v", err)
	}
	gotFresh := checkObservationTargetsForMode(turn, freshHistory, true)
	if gotFresh.ToolError != nil || gotFresh.Action == nil {
		t.Fatalf("fresh frame validation = %+v, want accepted", gotFresh)
	}

	staleFrame := freshFrame
	staleFrame.Stale = true
	staleHistory := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{staleFrame}},
	}
	if _, _, _, ok := latestNativeFrame(staleHistory); ok {
		t.Fatal("explicitly stale frame must not ground a native action")
	}

	mismatched := freshFrame
	mismatched.AfterActionID = "turn-1-step-9"
	mismatchHistory := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{mismatched}},
	}
	if _, _, _, ok := latestNativeFrame(mismatchHistory); ok {
		t.Fatal("frame from a different action cause must not ground a native action")
	}
}

func TestCheckObservationTargetsRejectsStaleObservation(t *testing.T) {
	obs := nativeTestDesktopObs("snap_stale")
	obs.CaptureEpoch = 2
	obs.Stale = true
	frame := nativeTestFrame(2, "frame")
	frame.CaptureEpoch = 2
	history := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
	}
	turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse native action: %v", err)
	}
	got := checkObservationTargetsForMode(turn, history, true)
	if got.ToolError == nil || got.Action != nil || !strings.Contains(got.ToolError.Message, "stale") {
		t.Fatalf("stale observation validation = %+v, want stale rejection", got)
	}
}
