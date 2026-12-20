//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func sendUIOverlayProtectionRequest(t *testing.T, pc *pipeConn, id string, params map[string]any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal ui.overlayProtection request: %v", err)
	}
	pc.handleUIRequest(WireFrame{
		HasID:  true,
		ID:     json.RawMessage(id),
		Method: "ui.overlayProtection",
		Params: raw,
	})
}

func uiOverlayProtectionResult(t *testing.T, conn *captureConn, id string) map[string]any {
	t.Helper()
	frame := waitUIFrameByID(t, conn, id)
	if code := uiFrameOcuCode(frame); code != "" {
		t.Fatalf("ui.overlayProtection %s returned error %s: %#v", id, code, frame)
	}
	res, ok := frame["result"].(map[string]any)
	if !ok {
		t.Fatalf("ui.overlayProtection %s result is not an object: %#v", id, frame)
	}
	return res
}

func expectUIOverlayProtectionResult(t *testing.T, conn *captureConn, id string, applied bool, ignored string) map[string]any {
	t.Helper()
	res := uiOverlayProtectionResult(t, conn, id)
	if res["ok"] != true || helperInt(res["version"]) != 1 {
		t.Fatalf("ui.overlayProtection %s result envelope = %#v", id, res)
	}
	if got, _ := res["applied"].(bool); got != applied {
		t.Fatalf("ui.overlayProtection %s applied = %#v, want %v (result=%#v)", id, res["applied"], applied, res)
	}
	gotIgnored, hasIgnored := res["ignored"].(string)
	if ignored == "" {
		if hasIgnored {
			t.Fatalf("ui.overlayProtection %s ignored = %q, want omitted: %#v", id, gotIgnored, res)
		}
	} else if !hasIgnored || gotIgnored != ignored {
		t.Fatalf("ui.overlayProtection %s ignored = %#v, want %q (result=%#v)", id, res["ignored"], ignored, res)
	}
	return res
}

func expectUIOverlayProtectionError(t *testing.T, conn *captureConn, id, wantCode string) map[string]any {
	t.Helper()
	frame := waitUIFrameByID(t, conn, id)
	if code := uiFrameOcuCode(frame); code != wantCode {
		t.Fatalf("ui.overlayProtection %s error code = %q (%#v), want %q", id, code, frame, wantCode)
	}
	if _, hasResult := frame["result"]; hasResult {
		t.Fatalf("ui.overlayProtection %s error frame must not carry a result: %#v", id, frame)
	}
	return frame
}

func findCapabilityLimitation(caps map[string]any, code string) map[string]any {
	switch limitations := caps["limitations"].(type) {
	case []map[string]any:
		for _, lim := range limitations {
			if lim["code"] == code {
				return lim
			}
		}
	case []any:
		for _, raw := range limitations {
			lim, ok := raw.(map[string]any)
			if ok && lim["code"] == code {
				return lim
			}
		}
	}
	return nil
}

func expectImagesUnavailableGateError(t *testing.T, h *rtTestHarness, method string, params map[string]any, surface, failureReason string) {
	t.Helper()
	id := h.send(method, params)
	rtErr := h.peer.waitError(t, id)
	if rtErr == nil {
		t.Fatalf("%s: expected images/unavailable gate error, got none", method)
	}
	if rtErr.OcuCode != "images/unavailable" ||
		rtErr.Message != "Overlay content protection failed; display frames withheld" ||
		rtErr.Retryable {
		t.Fatalf("%s gate error = %#v", method, rtErr)
	}
	if rtErr.Details == nil ||
		rtErr.Details["reason"] != "overlay_exclusion_degraded" ||
		rtErr.Details["surface"] != surface ||
		rtErr.Details["failureReason"] != failureReason {
		t.Fatalf("%s gate error details = %#v", method, rtErr.Details)
	}
}

func TestOverlayProtectionDefaultNoReportServesFrames(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	if h.server.overlayProtectionDegraded() {
		t.Fatal("server degraded without any UI report")
	}
	if lim := findCapabilityLimitation(h.server.runtimeCapabilities(), "overlay_exclusion_degraded"); lim != nil {
		t.Fatalf("default capabilities unexpectedly include degraded limitation: %#v", lim)
	}

	jpegData := makeTestJPEG(t, 320, 180, 80, false)
	emitFakeImage(t, helper, testImageSample(1, jpegData))
	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if wire["state"] != "ok" || helperInt(wire["count"]) != 1 {
		t.Fatalf("default images.pull = %#v, want one frame", wire)
	}
	frames := wire["frames"].([]any)
	if int(helperInt(frames[0].(map[string]any)["frameId"])) != 1 {
		t.Fatalf("default frame = %#v, want frameId 1", frames[0])
	}
	if !hasString(wire["limitations"], "overlay_exclusion_unverified") ||
		hasString(wire["limitations"], "overlay_exclusion_degraded") {
		t.Fatalf("default images.pull limitations = %#v", wire["limitations"])
	}

	// Direct capability facts: only the degraded fact adds the dynamic
	// limitation, with the pinned code/severity/message.
	healthy := buildRuntimeCapabilities(rtCapabilityFacts{})
	if findCapabilityLimitation(healthy, "overlay_exclusion_degraded") != nil {
		t.Fatal("non-degraded buildRuntimeCapabilities included overlay_exclusion_degraded")
	}
	degraded := buildRuntimeCapabilities(rtCapabilityFacts{overlayProtectionDegraded: true})
	lim := findCapabilityLimitation(degraded, "overlay_exclusion_degraded")
	if lim == nil || lim["severity"] != "unavailable" ||
		lim["message"] != "Overlay content protection failed; display frames are withheld until protection recovers." {
		t.Fatalf("degraded capability limitation = %#v", lim)
	}
}

func TestOverlayProtectionFailureGatesImagesAndRecovers(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	uiPC, uiConn, helper := startV2MediaForTest(t, h)

	// Buffer one small frame and one oversized frame that creates a chunked
	// image resource before the protection failure.
	small := makeTestJPEG(t, 64, 36, 70, false)
	emitFakeImage(t, helper, testImageSample(1, small))
	noisy := makeTestJPEG(t, 960, 600, 92, true)
	if len(noisy) <= 48*1024 {
		t.Fatalf("test setup: noisy JPEG %d bytes is unexpectedly small", len(noisy))
	}
	sample := testImageSample(7, noisy)
	sample.SourceWidth = 1920
	sample.SourceHeight = 1200
	sample.ImageWidth = 960
	sample.ImageHeight = 600
	sample.ScalePercent = 50
	sample.Quality = 92
	emitFakeImage(t, helper, sample)
	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(wire["count"]) != 1 {
		t.Fatalf("pre-failure chunked pull count = %v, want 1", wire["count"])
	}
	entry, _ := fetchChunkedPullFrame(t, h, wire)
	resource := wire["resource"].(map[string]any)
	resourceID, _ := resource["resourceId"].(string)
	transferID, _ := entry["transferId"].(string)
	chunkParams := map[string]any{
		"resourceId": resourceID,
		"transferId": transferID,
		"chunkIndex": 0,
	}

	// UI reports a content-protection failure.
	sendUIOverlayProtectionRequest(t, uiPC, "700", map[string]any{
		"version": 1, "seq": 1, "ok": false,
		"surface": "status_card", "reason": "content_protection_failed",
	})
	expectUIOverlayProtectionResult(t, uiConn, "700", true, "")

	expectImagesUnavailableGateError(t, h, "images.pull", map[string]any{"kind": "latest"}, "status_card", "content_protection_failed")
	expectImagesUnavailableGateError(t, h, "images.chunk", chunkParams, "status_card", "content_protection_failed")

	// Buffer and chunked resource were cleared and late tap samples are
	// suppressed (not enqueued).
	rt := h.server.rt
	rt.mu.Lock()
	if rt.v2 == nil {
		rt.mu.Unlock()
		t.Fatal("v0.2 state missing after media start")
	}
	if images := rt.v2.buffer.Stats().Images; images != 0 {
		rt.mu.Unlock()
		t.Fatalf("degraded buffer images = %d, want 0", images)
	}
	if rt.v2.imageResource != nil {
		resourceLeft := rt.v2.imageResource.id
		rt.mu.Unlock()
		t.Fatalf("degraded image resource not cleared: %s", resourceLeft)
	}
	suppressedBefore := rt.v2.tapSuppressed
	rt.mu.Unlock()

	emitFakeImage(t, helper, testImageSample(9, small))
	rt.mu.Lock()
	if images := rt.v2.buffer.Stats().Images; images != 0 {
		rt.mu.Unlock()
		t.Fatalf("suppressed tap sample entered buffer: images=%d", images)
	}
	if rt.v2.tapSuppressed <= suppressedBefore {
		rt.mu.Unlock()
		t.Fatalf("degraded tap sample not counted suppressed: before=%d after=%d", suppressedBefore, rt.v2.tapSuppressed)
	}
	rt.mu.Unlock()

	// Video/media state stays streaming while the image gate is closed.
	stateID := h.send("media.state", map[string]any{})
	stateRes := h.peer.waitResult(t, stateID).(map[string]any)
	if stateRes["state"] != "streaming" {
		t.Fatalf("media.state while degraded = %#v, want streaming", stateRes["state"])
	}

	// Runtime capabilities carry the dynamic unavailable limitation.
	caps := h.server.runtimeCapabilities()
	lim := findCapabilityLimitation(caps, "overlay_exclusion_degraded")
	if lim == nil || lim["severity"] != "unavailable" ||
		lim["message"] != "Overlay content protection failed; display frames are withheld until protection recovers." {
		t.Fatalf("runtime capabilities degraded limitation = %#v", lim)
	}
	sessionStateID := h.send("session.state", map[string]any{})
	sessionState := h.peer.waitResult(t, sessionStateID).(map[string]any)
	sessionCaps, _ := sessionState["capabilities"].(map[string]any)
	if lim := findCapabilityLimitation(sessionCaps, "overlay_exclusion_degraded"); lim == nil {
		t.Fatalf("session.state capabilities missing overlay_exclusion_degraded: %#v", sessionState["capabilities"])
	}

	// Recovery from the same UI connection clears the latch and limitation.
	sendUIOverlayProtectionRequest(t, uiPC, "701", map[string]any{
		"version": 1, "seq": 2, "ok": true, "surface": "all",
	})
	expectUIOverlayProtectionResult(t, uiConn, "701", true, "")
	if h.server.overlayProtectionDegraded() {
		t.Fatal("server still degraded after ok:true from failedBy connection")
	}
	if lim := findCapabilityLimitation(h.server.runtimeCapabilities(), "overlay_exclusion_degraded"); lim != nil {
		t.Fatalf("degraded capability limitation still present after recovery: %#v", lim)
	}

	// No pre-failure frames or resource survive recovery.
	emptyWire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if emptyWire["state"] != "ok" || helperInt(emptyWire["count"]) != 0 {
		t.Fatalf("post-recovery pull before fresh frame = %#v, want 0 frames", emptyWire)
	}
	oldChunkID := h.send("images.chunk", chunkParams)
	if rtErr := h.peer.waitError(t, oldChunkID); rtErr == nil || rtErr.OcuCode != "images/unavailable" {
		t.Fatalf("pre-failure resource after recovery = %#v, want images/unavailable", rtErr)
	} else if rtErr.Details != nil && rtErr.Details["reason"] == "overlay_exclusion_degraded" {
		t.Fatalf("post-recovery chunk unexpectedly hit gate error: %#v", rtErr)
	}

	// Fresh frames ingest again and are served normally.
	emitFakeImage(t, helper, testImageSample(12, small))
	freshWire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if freshWire["state"] != "ok" || helperInt(freshWire["count"]) != 1 {
		t.Fatalf("post-recovery pull = %#v, want 1 fresh frame", freshWire)
	}
	freshFrames := freshWire["frames"].([]any)
	freshFrame := freshFrames[0].(map[string]any)
	if int(helperInt(freshFrame["frameId"])) != 12 {
		t.Fatalf("post-recovery frame = %#v, want frameId 12 (no stale pre-failure frames)", freshFrame)
	}
	if !hasString(freshWire["limitations"], "overlay_exclusion_unverified") ||
		hasString(freshWire["limitations"], "overlay_exclusion_degraded") {
		t.Fatalf("post-recovery limitations = %#v", freshWire["limitations"])
	}
}

func TestOverlayProtectionDisconnectOwnershipAndNewConnectionRecovery(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	uiPC1, uiConn1, helper := startV2MediaForTest(t, h)
	uiPC2, uiConn2 := h.addUI()

	sendUIOverlayProtectionRequest(t, uiPC1, "720", map[string]any{
		"version": 1, "seq": 1, "ok": false,
		"surface": "agent_overlay", "reason": "content_protection_unavailable",
	})
	expectUIOverlayProtectionResult(t, uiConn1, "720", true, "")

	// An unrelated active UI connection cannot clear the latch while the
	// failing connection is still connected.
	small := makeTestJPEG(t, 64, 36, 70, false)
	sendUIOverlayProtectionRequest(t, uiPC2, "721", map[string]any{
		"version": 1, "seq": 1, "ok": true, "surface": "all",
	})
	expectUIOverlayProtectionResult(t, uiConn2, "721", false, "")
	expectImagesUnavailableGateError(t, h, "images.pull", map[string]any{"kind": "latest"}, "agent_overlay", "content_protection_unavailable")

	// Disconnecting the failing UI never clears the latch directly.
	h.server.remove(uiPC1)
	if !h.server.overlayProtectionDegraded() {
		t.Fatal("UI disconnect cleared degraded latch")
	}
	expectImagesUnavailableGateError(t, h, "images.pull", map[string]any{"kind": "latest"}, "agent_overlay", "content_protection_unavailable")
	stateID := h.send("media.state", map[string]any{})
	stateRes := h.peer.waitResult(t, stateID).(map[string]any)
	if stateRes["state"] != "streaming" {
		t.Fatalf("media.state after UI disconnect = %#v, want streaming", stateRes["state"])
	}

	// A new UI connection reporting ok:true clears the latch once failedBy is
	// no longer among active UI connections.
	uiPC3, uiConn3 := h.addUI()
	sendUIOverlayProtectionRequest(t, uiPC3, "722", map[string]any{
		"version": 1, "seq": 1, "ok": true, "surface": "all",
	})
	expectUIOverlayProtectionResult(t, uiConn3, "722", true, "")
	if h.server.overlayProtectionDegraded() {
		t.Fatal("new UI connection ok:true did not clear latch after failedBy disconnect")
	}
	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if wire["state"] != "ok" || helperInt(wire["count"]) != 0 {
		t.Fatalf("post-reconnect pull = %#v, want 0 frames (old buffer cleared)", wire)
	}
	emitFakeImage(t, helper, testImageSample(3, small))
	freshWire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if freshWire["state"] != "ok" || helperInt(freshWire["count"]) != 1 {
		t.Fatalf("post-reconnect fresh pull = %#v, want 1 frame", freshWire)
	}
	frame := freshWire["frames"].([]any)[0].(map[string]any)
	if int(helperInt(frame["frameId"])) != 3 {
		t.Fatalf("post-reconnect frame = %#v, want frameId 3", frame)
	}
}

func TestOverlayProtectionLatchAppliesToLaterSession(t *testing.T) {
	h := newRTTestHarness(t)
	uiPC, uiConn := h.addUI()

	// Protection failure is reported before any session/media exists.
	sendUIOverlayProtectionRequest(t, uiPC, "730", map[string]any{
		"version": 1, "seq": 1, "ok": false,
		"surface": "indicator", "reason": "content_protection_failed",
	})
	expectUIOverlayProtectionResult(t, uiConn, "730", true, "")
	if !h.server.overlayProtectionDegraded() {
		t.Fatal("pre-session protection failure did not latch")
	}

	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	small := makeTestJPEG(t, 64, 36, 70, false)
	emitFakeImage(t, helper, testImageSample(1, small))
	rt := h.server.rt
	rt.mu.Lock()
	if rt.v2 == nil {
		rt.mu.Unlock()
		t.Fatal("v0.2 state missing for later session")
	}
	images := rt.v2.buffer.Stats().Images
	suppressed := rt.v2.tapSuppressed
	rt.mu.Unlock()
	if images != 0 {
		t.Fatalf("later session buffered frames while degraded: %d", images)
	}
	if suppressed < 1 {
		t.Fatalf("later session tap sample not suppressed: %d", suppressed)
	}
	expectImagesUnavailableGateError(t, h, "images.pull", map[string]any{"kind": "latest"}, "indicator", "content_protection_failed")

	// Recovery from the failedBy connection lets fresh frames through.
	sendUIOverlayProtectionRequest(t, uiPC, "731", map[string]any{
		"version": 1, "seq": 2, "ok": true, "surface": "all",
	})
	expectUIOverlayProtectionResult(t, uiConn, "731", true, "")
	emitFakeImage(t, helper, testImageSample(2, small))
	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if wire["state"] != "ok" || helperInt(wire["count"]) != 1 {
		t.Fatalf("later session post-recovery pull = %#v, want one fresh frame", wire)
	}
	frame := wire["frames"].([]any)[0].(map[string]any)
	if int(helperInt(frame["frameId"])) != 2 {
		t.Fatalf("later session post-recovery frame = %#v, want frameId 2", frame)
	}
}

func TestOverlayProtectionSchemaValidationAndRole(t *testing.T) {
	h := newRTTestHarness(t)
	uiPC, uiConn := h.addUI()

	validFail := func(seq int) map[string]any {
		return map[string]any{
			"version": 1, "seq": seq, "ok": false,
			"surface": "indicator", "reason": "content_protection_failed",
		}
	}
	invalid := []struct {
		name   string
		params map[string]any
	}{
		{"missing version", map[string]any{"seq": 1, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"version 2", map[string]any{"version": 2, "seq": 1, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"version string", map[string]any{"version": "1", "seq": 1, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"missing seq", map[string]any{"version": 1, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"seq zero", map[string]any{"version": 1, "seq": 0, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"seq negative", map[string]any{"version": 1, "seq": -1, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"seq fraction", map[string]any{"version": 1, "seq": 1.5, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"seq string", map[string]any{"version": 1, "seq": "1", "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"seq bool", map[string]any{"version": 1, "seq": true, "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"seq above safe int", map[string]any{"version": 1, "seq": float64(1 << 53), "ok": false, "surface": "indicator", "reason": "content_protection_failed"}},
		{"missing ok", map[string]any{"version": 1, "seq": 1, "surface": "indicator", "reason": "content_protection_failed"}},
		{"ok string", map[string]any{"version": 1, "seq": 1, "ok": "false", "surface": "indicator", "reason": "content_protection_failed"}},
		{"ok number", map[string]any{"version": 1, "seq": 1, "ok": 1, "surface": "indicator", "reason": "content_protection_failed"}},
		{"ok null", map[string]any{"version": 1, "seq": 1, "ok": nil, "surface": "indicator", "reason": "content_protection_failed"}},
		{"missing surface", map[string]any{"version": 1, "seq": 1, "ok": false, "reason": "content_protection_failed"}},
		{"false surface all", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "all", "reason": "content_protection_failed"}},
		{"false surface unknown", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "bogus", "reason": "content_protection_failed"}},
		{"false surface number", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": 5, "reason": "content_protection_failed"}},
		{"false missing reason", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "indicator"}},
		{"false reason unknown", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "indicator", "reason": "bogus"}},
		{"false reason null", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "indicator", "reason": nil}},
		{"false reason number", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "indicator", "reason": 7}},
		{"true missing surface", map[string]any{"version": 1, "seq": 1, "ok": true}},
		{"true surface indicator", map[string]any{"version": 1, "seq": 1, "ok": true, "surface": "indicator"}},
		{"true surface unknown", map[string]any{"version": 1, "seq": 1, "ok": true, "surface": "bogus"}},
		{"true reason string", map[string]any{"version": 1, "seq": 1, "ok": true, "surface": "all", "reason": "content_protection_failed"}},
		{"true reason number", map[string]any{"version": 1, "seq": 1, "ok": true, "surface": "all", "reason": 5}},
		{"true reason bool", map[string]any{"version": 1, "seq": 1, "ok": true, "surface": "all", "reason": false}},
		{"unknown field", map[string]any{"version": 1, "seq": 1, "ok": false, "surface": "indicator", "reason": "content_protection_failed", "extra": true}},
	}
	for i, tc := range invalid {
		id := fmt.Sprintf("700%02d", i)
		sendUIOverlayProtectionRequest(t, uiPC, id, tc.params)
		expectUIOverlayProtectionError(t, uiConn, id, "protocol/invalid_params")
		if h.server.overlayProtectionDegraded() {
			t.Fatalf("validation error %q changed degraded state", tc.name)
		}
	}

	// Accepted any time without an active session; rejected validation while
	// degraded leaves the latched state untouched.
	if h.server.rt != nil {
		t.Fatal("test harness unexpectedly has an active session")
	}
	sendUIOverlayProtectionRequest(t, uiPC, "750", validFail(1))
	expectUIOverlayProtectionResult(t, uiConn, "750", true, "")
	state := h.server.overlayProtectionState()
	if !state.degraded || state.surface != "indicator" || state.reason != "content_protection_failed" {
		t.Fatalf("latched protection state = %#v", state)
	}
	sendUIOverlayProtectionRequest(t, uiPC, "751", map[string]any{
		"version": 1, "seq": 2, "ok": false, "surface": "bogus", "reason": "content_protection_failed",
	})
	expectUIOverlayProtectionError(t, uiConn, "751", "protocol/invalid_params")
	state = h.server.overlayProtectionState()
	if !state.degraded || state.surface != "indicator" || state.reason != "content_protection_failed" {
		t.Fatalf("invalid report mutated latched state: %#v", state)
	}

	// ok:true accepts explicit reason:null.
	sendUIOverlayProtectionRequest(t, uiPC, "752", map[string]any{
		"version": 1, "seq": 2, "ok": true, "surface": "all", "reason": nil,
	})
	expectUIOverlayProtectionResult(t, uiConn, "752", true, "")
	if h.server.overlayProtectionDegraded() {
		t.Fatal("ok:true reason:null did not clear latch")
	}

	// Controller role rejects ui.overlayProtection with the existing
	// protocol/unsupported_method error and never changes state.
	hc := newRTTestHarness(t)
	initID := hc.send("initialize", initializeV2Params("0.2"))
	if _, ok := hc.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("controller initialize result is not an object")
	}
	startV2Session(t, hc)
	controllerID := hc.send("ui.overlayProtection", validFail(1))
	controllerErr := hc.peer.waitError(t, controllerID)
	if controllerErr == nil || controllerErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("controller ui.overlayProtection error = %#v, want protocol/unsupported_method", controllerErr)
	}
	if hc.server.overlayProtectionDegraded() {
		t.Fatal("controller ui.overlayProtection changed degraded state")
	}
}

func TestOverlayProtectionSeqDedupeAndRateLimit(t *testing.T) {
	t.Run("seq and duplicate", func(t *testing.T) {
		h := newRTTestHarness(t)
		uiPC, uiConn := h.addUI()

		sendUIOverlayProtectionRequest(t, uiPC, "800", map[string]any{
			"version": 1, "seq": 1, "ok": false,
			"surface": "indicator", "reason": "content_protection_failed",
		})
		expectUIOverlayProtectionResult(t, uiConn, "800", true, "")

		// Same snapshot with same seq -> duplicate, no state change.
		sendUIOverlayProtectionRequest(t, uiPC, "801", map[string]any{
			"version": 1, "seq": 1, "ok": false,
			"surface": "indicator", "reason": "content_protection_failed",
		})
		expectUIOverlayProtectionResult(t, uiConn, "801", false, "duplicate")

		// Same snapshot with a higher seq -> also deduped as duplicate.
		sendUIOverlayProtectionRequest(t, uiPC, "802", map[string]any{
			"version": 1, "seq": 2, "ok": false,
			"surface": "indicator", "reason": "content_protection_failed",
		})
		expectUIOverlayProtectionResult(t, uiConn, "802", false, "duplicate")

		// Non-increasing seq with a different snapshot -> stale_seq.
		sendUIOverlayProtectionRequest(t, uiPC, "803", map[string]any{
			"version": 1, "seq": 1, "ok": true, "surface": "all",
		})
		expectUIOverlayProtectionResult(t, uiConn, "803", false, "stale_seq")
		sendUIOverlayProtectionRequest(t, uiPC, "804", map[string]any{
			"version": 1, "seq": 2, "ok": true, "surface": "all",
		})
		expectUIOverlayProtectionResult(t, uiConn, "804", false, "stale_seq")
		if !h.server.overlayProtectionDegraded() {
			t.Fatal("stale/duplicate reports cleared degraded latch")
		}

		// A higher seq recovery is applied exactly once.
		sendUIOverlayProtectionRequest(t, uiPC, "805", map[string]any{
			"version": 1, "seq": 3, "ok": true, "surface": "all",
		})
		expectUIOverlayProtectionResult(t, uiConn, "805", true, "")
		if h.server.overlayProtectionDegraded() {
			t.Fatal("recovery did not clear latch")
		}
		// Replaying the same snapshot is duplicate; healthy state stays.
		sendUIOverlayProtectionRequest(t, uiPC, "806", map[string]any{
			"version": 1, "seq": 4, "ok": true, "surface": "all",
		})
		expectUIOverlayProtectionResult(t, uiConn, "806", false, "duplicate")
	})

	t.Run("rate limit per connection", func(t *testing.T) {
		h := newRTTestHarness(t)
		uiPC, uiConn := h.addUI()
		for i := 1; i <= overlayProtectionMaxChanges; i++ {
			params := map[string]any{"version": 1, "seq": i}
			if i%2 == 1 {
				params["ok"] = false
				params["surface"] = "indicator"
				params["reason"] = "content_protection_failed"
			} else {
				params["ok"] = true
				params["surface"] = "all"
			}
			id := fmt.Sprintf("600%02d", i)
			sendUIOverlayProtectionRequest(t, uiPC, id, params)
			expectUIOverlayProtectionResult(t, uiConn, id, true, "")
		}
		// The 21st accepted change in the window is rate limited and must not
		// mutate state (state is healthy after the 20th alternating recovery).
		sendUIOverlayProtectionRequest(t, uiPC, "620", map[string]any{
			"version": 1, "seq": overlayProtectionMaxChanges + 1, "ok": false,
			"surface": "status_card", "reason": "content_protection_failed",
		})
		expectUIOverlayProtectionResult(t, uiConn, "620", false, "rate_limited")
		if h.server.overlayProtectionDegraded() {
			t.Fatal("rate-limited failure report latched degraded state")
		}

		// The limit is per connection: a new UI connection still applies.
		uiPC2, uiConn2 := h.addUI()
		sendUIOverlayProtectionRequest(t, uiPC2, "650", map[string]any{
			"version": 1, "seq": 1, "ok": false,
			"surface": "stop_pill", "reason": "content_protection_unavailable",
		})
		expectUIOverlayProtectionResult(t, uiConn2, "650", true, "")
		state := h.server.overlayProtectionState()
		if !state.degraded || state.surface != "stop_pill" || state.reason != "content_protection_unavailable" {
			t.Fatalf("second connection report state = %#v", state)
		}
	})
}

func TestOverlayProtectionV01LegacyUnaffected(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	_, _, helper, rec := startRealtimeMediaForTest(t, h)

	if h.server.overlayProtectionDegraded() {
		t.Fatal("v0.1 session degraded without any UI report")
	}
	sendFakeSample(helper, 1, 1000)
	waitUntilRT(t, 2*time.Second, "v0.1 video sample", func() bool { return rec.count() == 1 })

	stateID := h.send("session.state", map[string]any{})
	stateRes := h.peer.waitResult(t, stateID).(map[string]any)
	if stateRes["media"] != "streaming" {
		t.Fatalf("v0.1 session.state media = %#v, want streaming", stateRes["media"])
	}
	caps, _ := stateRes["capabilities"].(map[string]any)
	if lim := findCapabilityLimitation(caps, "overlay_exclusion_degraded"); lim != nil {
		t.Fatalf("v0.1 capabilities unexpectedly include degraded limitation: %#v", lim)
	}

	// v0.2 image methods remain unsupported on a v0.1 session.
	pullID := h.send("images.pull", map[string]any{"kind": "latest"})
	rtErr := h.peer.waitError(t, pullID)
	if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.1 images.pull error = %#v, want protocol/unsupported_method", rtErr)
	}

	// No new gate fields are added to legacy success results.
	mediaID := h.send("media.state", map[string]any{})
	mediaRes := h.peer.waitResult(t, mediaID).(map[string]any)
	for _, key := range []string{"overlayProtection", "overlayProtectionDegraded", "overlayExclusion"} {
		if _, exists := mediaRes[key]; exists {
			t.Fatalf("v0.1 media.state unexpectedly contains %q: %#v", key, mediaRes)
		}
	}
}
