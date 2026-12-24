package agentopenai

import (
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestDisableSafetyGuardsBypassesFreshnessButKeepsSnapshotInjection(t *testing.T) {
	obs := nativeTestDesktopObs("snap_latest")
	obs.CaptureEpoch = 5
	obs.ObservedAfterAction = true
	obs.AfterActionID = "turn-1-step-2"
	obs.Stale = true
	frame := nativeTestFrame(1, "stale-frame")
	frame.CaptureEpoch = 1
	frame.Stale = true
	frame.StaleGeometry = true
	history := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
	}

	turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse native action: %v", err)
	}
	// Default behavior still rejects stale observation/state.
	gotDefault := checkObservationTargetsForMode(turn, history, true)
	if gotDefault.ToolError == nil || gotDefault.Action != nil {
		t.Fatalf("default guards should reject stale observation/frame: %+v", gotDefault)
	}

	got := checkObservationTargetsWithSafety(turn, history, true, true)
	if got.ToolError != nil || got.Action == nil {
		t.Fatalf("disabled guards should accept stale observation/frame: %+v", got)
	}
	if sid, _ := got.Action.Target["snapshotId"].(string); sid != "snap_latest" {
		t.Fatalf("omitted snapshotId = %q, want snap_latest injected from latest observation", sid)
	}

	explicit, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","snapshotId":"snap_old","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse explicit snapshot action: %v", err)
	}
	gotExplicit := checkObservationTargetsWithSafety(explicit, history, true, true)
	if gotExplicit.ToolError != nil || gotExplicit.Action == nil {
		t.Fatalf("disabled guards should accept explicit stale snapshotId: %+v", gotExplicit)
	}
	if sid, _ := gotExplicit.Action.Target["snapshotId"].(string); sid != "snap_old" {
		t.Fatalf("explicit snapshotId mutated to %q", sid)
	}
}

func TestDisableSafetyGuardsNativeFrameSelectionAndMessagesAcceptStaleFrames(t *testing.T) {
	obs := nativeTestDesktopObs("snap_latest")
	obs.CaptureEpoch = 3
	frame := nativeTestFrame(1, "stale-frame")
	frame.CaptureEpoch = 1
	frame.Stale = true
	frame.StaleGeometry = true
	history := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
	}
	if _, _, _, ok := latestNativeFrame(history); ok {
		t.Fatal("default guards must reject stale frame")
	}
	found, _, _, ok := latestNativeFrameWithSafety(history, true)
	if !ok || found == nil {
		t.Fatal("disabled guards should accept stale frame")
	}

	req := agentbackend.ProviderRequest{
		Input:   "click stale frame",
		Context: history,
	}
	msgs, err := buildMessagesWithSafety(req, true, true)
	if err != nil {
		t.Fatalf("buildMessagesWithSafety: %v", err)
	}
	text := freshnessContextText(t, msgs[1])
	if !strings.Contains(text, "screenshot: frameId=1") {
		t.Fatalf("native context should include stale screenshot metadata:\n%s", text)
	}
	if !strings.Contains(msgs[1].Content.([]map[string]any)[1]["type"].(string), "image_url") {
		t.Fatalf("native context should attach stale screenshot image: %#v", msgs[1].Content)
	}
}

func TestDisableSafetyGuardsKeepsFunctionalFrameValidation(t *testing.T) {
	valid := nativeTestFrame(1, "frame")
	if !usableNativeFrameWithSafety(valid, true) {
		t.Fatal("valid frame should stay usable with guards disabled")
	}
	badFormat := valid
	badFormat.Format = "bmp"
	if usableNativeFrameWithSafety(badFormat, true) {
		t.Fatal("unsupported frame format must still fail with guards disabled")
	}
	empty := valid
	empty.Data = nil
	if usableNativeFrameWithSafety(empty, true) {
		t.Fatal("empty frame data must still fail with guards disabled")
	}
	noDims := valid
	noDims.SourceWidth = 0
	if usableNativeFrameWithSafety(noDims, true) {
		t.Fatal("missing frame dimensions must still fail with guards disabled")
	}
}

func TestProviderConfigDisableSafetyGuardsWiring(t *testing.T) {
	p, err := New(Config{DisableSafetyGuards: true, NativeInput: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !p.disableSafetyGuards {
		t.Fatal("provider did not store DisableSafetyGuards")
	}
	obs := nativeTestDesktopObs("snap_latest")
	obs.Stale = true
	frame := nativeTestFrame(1, "stale-frame")
	frame.Stale = true
	history := []agentbackend.ContextItem{
		{Kind: agentbackend.ContextObservation, Observation: obs},
		{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{frame}},
	}
	turn, err := parseToolCallForMode("perform_action", []byte(`{"type":"click","target":{"kind":"desktopPoint","x":100,"y":200}}`), true)
	if err != nil {
		t.Fatalf("parse native action: %v", err)
	}
	decided := p.completeDecision(turn, history, nil)
	if decided.ToolError != nil || decided.Action == nil {
		t.Fatalf("provider with DisableSafetyGuards should accept stale target: %+v", decided)
	}

	defaultProvider, err := New(Config{NativeInput: true})
	if err != nil {
		t.Fatalf("New default: %v", err)
	}
	if defaultProvider.disableSafetyGuards {
		t.Fatal("safety guards must default on")
	}
	rejected := defaultProvider.completeDecision(turn, history, nil)
	if rejected.ToolError == nil || rejected.Action != nil {
		t.Fatalf("default provider should reject stale target: %+v", rejected)
	}
}
