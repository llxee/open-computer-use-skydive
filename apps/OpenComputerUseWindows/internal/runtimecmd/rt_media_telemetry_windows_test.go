//go:build windows

package runtimecmd

import (
	"errors"
	"testing"
	"time"
)

var errFakeMediaStatus = errors.New("helper media.feedback unavailable")

func assertMediaTelemetry(t *testing.T, label string, got map[string]any,
	measuredFps, skippedFrames, droppedFrames, imageTapEncoded, imageTapDropped int64) {
	t.Helper()
	want := map[string]int64{
		"measuredFps":     measuredFps,
		"skippedFrames":   skippedFrames,
		"droppedFrames":   droppedFrames,
		"imageTapEncoded": imageTapEncoded,
		"imageTapDropped": imageTapDropped,
	}
	for key, value := range want {
		if helperInt(got[key]) != value {
			t.Fatalf("%s %s = %#v, want %d (map=%#v)", label, key, got[key], value, got)
		}
	}
}

func TestMediaTelemetryExposedInFrameMetaAndImagesPull(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	helper.mu.Lock()
	helper.mediaStatusResult = map[string]any{
		"state":           "streaming",
		"measuredFps":     float64(7),
		"skippedFrames":   float64(3),
		"droppedFrames":   float64(11),
		"imageTapEncoded": float64(7),
		"imageTapDropped": float64(29),
		"actual": map[string]any{
			"width":           float64(1920),
			"height":          float64(1080),
			"fps":             float64(30),
			"bitrateKbps":     float64(4000),
			"measuredFps":     float64(7),
			"skippedFrames":   float64(3),
			"droppedFrames":   float64(11),
			"imageTapEncoded": float64(7),
			"imageTapDropped": float64(29),
		},
	}
	helper.mu.Unlock()

	jpegData := makeTestJPEG(t, 320, 180, 80, false)
	emitFakeImage(t, helper, testImageSample(1, jpegData))

	// Before any streaming media.state refresh, metadata reports honest zeros
	// even though the fake helper would return real values when queried.
	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	frames, ok := wire["frames"].([]any)
	if !ok || len(frames) != 1 {
		t.Fatalf("images.pull before refresh frames = %#v", wire["frames"])
	}
	frame, ok := frames[0].(map[string]any)
	if !ok {
		t.Fatalf("images.pull frame is %T", frames[0])
	}
	assertMediaTelemetry(t, "pre-refresh frame", frame, 0, 0, 0, 0, 0)
	assertMediaTelemetry(t, "pre-refresh images.pull", wire, 0, 0, 0, 0, 0)

	sendFakeSample(helper, 40, 4000000)
	meta := h.peer.waitNotification(t, "notifications/frame.meta", func(p map[string]any) bool {
		return helperInt(p["frameId"]) == 40
	})
	assertMediaTelemetry(t, "pre-refresh frame.meta", meta, 0, 0, 0, 0, 0)

	// Streaming media.state refreshes the cached media.feedback snapshot.
	stateID := h.send("media.state", map[string]any{})
	state, ok := h.peer.waitResult(t, stateID).(map[string]any)
	if !ok {
		t.Fatalf("media.state result is not an object")
	}
	actual, ok := state["actual"].(map[string]any)
	if !ok {
		t.Fatalf("media.state actual missing: %#v", state)
	}
	if helperInt(actual["measuredFps"]) != 7 || helperInt(actual["skippedFrames"]) != 3 ||
		helperInt(actual["imageTapEncoded"]) != 7 || helperInt(actual["imageTapDropped"]) != 29 ||
		helperInt(state["droppedFrames"]) != 11 {
		t.Fatalf("media.state refreshed telemetry = actual:%#v dropped:%v", actual, state["droppedFrames"])
	}
	helper.mu.Lock()
	calls := helper.mediaStatusCalls
	helper.mu.Unlock()
	if calls != 1 {
		t.Fatalf("helper MediaStatus calls = %d, want 1", calls)
	}

	sendFakeSample(helper, 42, 4200000)
	meta = h.peer.waitNotification(t, "notifications/frame.meta", func(p map[string]any) bool {
		return helperInt(p["frameId"]) == 42
	})
	assertMediaTelemetry(t, "frame.meta after refresh", meta, 7, 3, 11, 7, 29)

	emitFakeImage(t, helper, testImageSample(2, jpegData))
	wire, _ = pullImagesWire(t, h, map[string]any{"kind": "latest"})
	frames, _ = wire["frames"].([]any)
	frame = frames[0].(map[string]any)
	assertMediaTelemetry(t, "frame after refresh", frame, 7, 3, 11, 7, 29)
	assertMediaTelemetry(t, "images.pull after refresh", wire, 7, 3, 11, 7, 29)

	// A stale cached snapshot falls back to 0 for helper feedback counters;
	// droppedFrames still comes from live sample headers/status (11).
	rt := h.server.rt
	rt.mu.Lock()
	rt.mediaTelemetry.updatedAt = time.Now().Add(-rtMediaTelemetryTTL - time.Second)
	rt.mu.Unlock()

	sendFakeSample(helper, 43, 4300000)
	meta = h.peer.waitNotification(t, "notifications/frame.meta", func(p map[string]any) bool {
		return helperInt(p["frameId"]) == 43
	})
	assertMediaTelemetry(t, "stale frame.meta", meta, 0, 0, 11, 0, 0)

	emitFakeImage(t, helper, testImageSample(3, jpegData))
	wire, _ = pullImagesWire(t, h, map[string]any{"kind": "latest"})
	frames, _ = wire["frames"].([]any)
	frame = frames[0].(map[string]any)
	assertMediaTelemetry(t, "stale frame", frame, 0, 0, 11, 0, 0)
	assertMediaTelemetry(t, "stale images.pull", wire, 0, 0, 11, 0, 0)

	// Refresh again, then configure: stale pre-configure telemetry must be
	// invalidated in both metadata paths until the next refresh.
	stateID = h.send("media.state", map[string]any{})
	if _, ok := h.peer.waitResult(t, stateID).(map[string]any); !ok {
		t.Fatalf("media.state result is not an object")
	}
	cfgID := h.send("media.configure", map[string]any{"maxFps": 10})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); !applied {
		t.Fatalf("media.configure appliedToCapture = %v, want true: %#v", cfgRes["appliedToCapture"], cfgRes)
	}

	emitFakeImage(t, helper, testImageSample(4, jpegData))
	wire, _ = pullImagesWire(t, h, map[string]any{"kind": "latest"})
	frames, _ = wire["frames"].([]any)
	if len(frames) != 1 {
		t.Fatalf("post-configure pull frames = %#v, want 1", wire["frames"])
	}
	frame = frames[0].(map[string]any)
	assertMediaTelemetry(t, "post-configure frame", frame, 0, 0, 0, 0, 0)
	assertMediaTelemetry(t, "post-configure images.pull", wire, 0, 0, 0, 0, 0)

	sendFakeSample(helper, 44, 4400000)
	meta = h.peer.waitNotification(t, "notifications/frame.meta", func(p map[string]any) bool {
		return helperInt(p["frameId"]) == 44
	})
	assertMediaTelemetry(t, "post-configure frame.meta", meta, 0, 0, 0, 0, 0)

	// Refresh again and verify media.stop clears cached telemetry and drops.
	stateID = h.send("media.state", map[string]any{})
	if _, ok := h.peer.waitResult(t, stateID).(map[string]any); !ok {
		t.Fatalf("media.state result is not an object")
	}
	stopID := h.send("media.stop", map[string]any{"commandId": "stop-telemetry"})
	stopRes, ok := h.peer.waitResult(t, stopID).(map[string]any)
	if !ok || stopRes["state"] != "stopped" {
		t.Fatalf("media.stop result = %#v, want stopped", stopRes)
	}
	wire, _ = pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(wire["count"]) != 0 {
		t.Fatalf("post-stop images.pull count = %v, want 0", wire["count"])
	}
	assertMediaTelemetry(t, "post-stop images.pull", wire, 0, 0, 0, 0, 0)
}

func TestMediaTelemetryUnavailableReportsZero(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)
	helper.mu.Lock()
	helper.mediaStatusErr = errFakeMediaStatus
	helper.mu.Unlock()

	stateID := h.send("media.state", map[string]any{})
	state, ok := h.peer.waitResult(t, stateID).(map[string]any)
	if !ok || state["state"] != "streaming" {
		t.Fatalf("media.state with unavailable feedback = %#v, want streaming", state)
	}
	emitFakeImage(t, helper, testImageSample(1, makeTestJPEG(t, 320, 180, 80, false)))
	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	frames, _ := wire["frames"].([]any)
	if len(frames) != 1 {
		t.Fatalf("images.pull frames = %#v", wire["frames"])
	}
	assertMediaTelemetry(t, "unavailable frame", frames[0].(map[string]any), 0, 0, 0, 0, 0)
	assertMediaTelemetry(t, "unavailable images.pull", wire, 0, 0, 0, 0, 0)
}
