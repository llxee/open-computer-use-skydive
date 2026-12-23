//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func nativePullWire(t *testing.T, h *rtTestHarness, params map[string]any) map[string]any {
	t.Helper()
	id := h.send("images.pull", params)
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatalf("images.pull result is not an object")
	}
	if _, err := encodeWireResponse(WireResponse{ID: json.RawMessage("9001"), Result: res}, MaxControlMessageBytes); err != nil {
		t.Fatalf("native images.pull response exceeds control wire budget: %v", err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal native images.pull result: %v", err)
	}
	if len(raw) > imagePullResponseBudget {
		t.Fatalf("native images.pull result = %d bytes, exceeds response budget %d", len(raw), imagePullResponseBudget)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal native images.pull result: %v", err)
	}
	return wire
}

func assertNativeInputGuard(t *testing.T, wire map[string]any) map[string]any {
	t.Helper()
	guard, ok := wire["inputGuard"].(map[string]any)
	if !ok || guard == nil {
		t.Fatalf("images.pull missing inputGuard: %#v", wire)
	}
	wantKeys := map[string]bool{
		"snapshotId": true, "observationRevision": true, "geometryRevision": true,
		"observedAt": true, "scope": true, "windowId": true,
		"virtualScreen": true, "foregroundWindow": true,
	}
	if len(guard) != len(wantKeys) {
		t.Fatalf("inputGuard keys = %#v, want minimal %v", guard, wantKeys)
	}
	for key := range wantKeys {
		if _, ok := guard[key]; !ok {
			t.Fatalf("inputGuard missing %q: %#v", key, guard)
		}
	}
	for _, forbidden := range []string{"windows", "elements", "text", "focus", "desktop", "taskbar", "startMenu", "desktopShell", "limitations", "truncated"} {
		if _, ok := guard[forbidden]; ok {
			t.Fatalf("inputGuard exposes control/observation data %q: %#v", forbidden, guard)
		}
	}
	if guard["scope"] != "desktop" {
		t.Fatalf("inputGuard scope = %#v", guard["scope"])
	}
	if snapID, _ := guard["snapshotId"].(string); snapID == "" {
		t.Fatalf("inputGuard snapshotId = %#v", guard["snapshotId"])
	}
	observedAt, _ := guard["observedAt"].(string)
	when, err := time.Parse(time.RFC3339Nano, observedAt)
	if err != nil || time.Since(when) > time.Minute {
		t.Fatalf("inputGuard observedAt = %q (%v)", observedAt, err)
	}
	if helperInt(guard["windowId"]) != 100 {
		t.Fatalf("inputGuard windowId = %#v, want 100", guard["windowId"])
	}
	vs, ok := guard["virtualScreen"].(map[string]any)
	if !ok || helperInt(vs["width"]) != 1920 || helperInt(vs["height"]) != 1080 {
		t.Fatalf("inputGuard virtualScreen = %#v", guard["virtualScreen"])
	}
	fg, ok := guard["foregroundWindow"].(map[string]any)
	if !ok || helperInt(fg["windowId"]) != 100 || helperInt(fg["pid"]) != 4242 ||
		fg["processName"] != "notepad" || fg["windowTitle"] != "Mock Title" ||
		fg["windowClass"] != "Notepad" || fg["shellRole"] != "window" {
		t.Fatalf("inputGuard foregroundWindow = %#v", guard["foregroundWindow"])
	}
	if bounds, _ := fg["bounds"].(map[string]any); bounds == nil ||
		helperInt(bounds["x"]) != 100 || helperInt(bounds["y"]) != 100 ||
		helperInt(bounds["width"]) != 400 || helperInt(bounds["height"]) != 300 {
		t.Fatalf("inputGuard foreground bounds = %#v", fg["bounds"])
	}
	for _, field := range []string{"enabled", "hosted", "minimized", "foreground", "hasTaskbar"} {
		if _, ok := fg[field].(bool); !ok {
			t.Fatalf("inputGuard foreground %s = %#v", field, fg[field])
		}
	}
	return guard
}

func assertNativeGuardSnapshot(t *testing.T, h *rtTestHarness, guard map[string]any) {
	t.Helper()
	snapID, _ := guard["snapshotId"].(string)
	rt := h.server.rt
	rt.mu.Lock()
	defer rt.mu.Unlock()
	snap := rt.snapshot
	if snap == nil || snap.id != snapID || snap.scope != "desktop" {
		t.Fatalf("private guard snapshot = %#v, want desktop %q", snap, snapID)
	}
	if snap.observationRevision != helperInt(guard["observationRevision"]) ||
		snap.geometryRevision != helperInt(guard["geometryRevision"]) {
		t.Fatalf("snapshot revisions = %d/%d, guard = %#v", snap.observationRevision, snap.geometryRevision, guard)
	}
	if snap.maxElements != 0 || snap.desktop == nil || snap.desktop.Foreground == nil ||
		snap.desktop.Foreground.WindowID != 100 || !focusedRuntimeIDsEqual(snap.desktop.Focus, []string{"100", "1"}) {
		t.Fatalf("private guard snapshot fields = %#v", snap)
	}
}

func TestNativeImagesPullInputGuardMinimalAndBeforeFrameSelection(t *testing.T) {
	h, fake := startFocusedInputHarness(t, true)
	small := makeTestJPEG(t, 64, 36, 70, false)
	nowUs := time.Now().UnixMicro()
	pushHistoryFrame(t, h, simpleHistoryFrame(1, nowUs-1_000_000), small)

	fake.setOnGuard(func(request map[string]any) {
		// The guard snapshot is prepared before selecting the latest frame,
		// so a frame arriving during the guard call must be the selected one.
		pushHistoryFrame(t, h, simpleHistoryFrame(2, time.Now().UnixMicro()), small)
	})
	wire := nativePullWire(t, h, map[string]any{"kind": "latest"})
	fake.setOnGuard(nil)

	guard := assertNativeInputGuard(t, wire)
	assertNativeGuardSnapshot(t, h, guard)
	frames, _ := wire["frames"].([]any)
	if len(frames) != 1 {
		t.Fatalf("native latest frames = %#v, want one", wire["frames"])
	}
	frame, _, _, _ := decodePullFrame(t, frames[0])
	if int(helperInt(frame["frameId"])) != 2 {
		t.Fatalf("selected frameId = %v, want frame 2 captured during guard", frame["frameId"])
	}
	if fake.desktopObserveCount() != 0 {
		t.Fatalf("native images.pull used realtime_desktop_observe %d times", fake.desktopObserveCount())
	}
	requests := fake.getGuardRequests()
	if len(requests) != 1 || requests[0]["tool"] != "realtime_input_guard" {
		t.Fatalf("native guard requests = %#v", requests)
	}
	if requests[0]["runtime_pid"] != os.Getpid() {
		t.Fatalf("native guard runtime_pid = %#v, want %d", requests[0]["runtime_pid"], os.Getpid())
	}

	// The returned private snapshotId is usable by native focused input and
	// fresh preflight also goes through realtime_input_guard.
	snapID, _ := guard["snapshotId"].(string)
	_, actionResult := submitActionLine(t, h, "guardUse", focusedPressAction(snapID, "enter"))
	if actionResult["status"] != "ok" || actionResult["delivery"] != "delivered" {
		t.Fatalf("focused action on inputGuard snapshot = %#v", actionResult)
	}
	if fake.desktopObserveCount() != 0 || fake.guardCount() < 2 {
		t.Fatalf("focused native action guard calls = %d desktopObserve=%d", fake.guardCount(), fake.desktopObserveCount())
	}
}

func TestNativeImagesPullInputGuardChunkedWindowAndBudget(t *testing.T) {
	t.Run("chunked direct fallback carries guard within wire budget", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		noisy := makeTestJPEG(t, 960, 600, 92, true)
		meta := simpleHistoryFrame(7, time.Now().UnixMicro())
		meta.SourceWidth = 1920
		meta.SourceHeight = 1200
		meta.ImageWidth = 960
		meta.ImageHeight = 600
		meta.ScalePercent = 50
		meta.Quality = 92
		pushHistoryFrame(t, h, meta, noisy)

		wire := nativePullWire(t, h, map[string]any{"kind": "latest"})
		guard := assertNativeInputGuard(t, wire)
		assertNativeGuardSnapshot(t, h, guard)
		if _, hasFrames := wire["frames"]; hasFrames {
			t.Fatalf("oversized native frame unexpectedly returned direct frames: %#v", wire)
		}
		manifest, ok := wire["manifest"].([]any)
		if !ok || len(manifest) != 1 {
			t.Fatalf("native chunked manifest = %#v", wire["manifest"])
		}
		if _, ok := wire["resource"].(map[string]any); !ok {
			t.Fatalf("native chunked resource = %#v", wire["resource"])
		}
		if fake.desktopObserveCount() != 0 {
			t.Fatalf("native chunked pull used realtime_desktop_observe")
		}
	})

	t.Run("window pull carries guard", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		small := makeTestJPEG(t, 64, 36, 70, false)
		pushHistoryFrame(t, h, simpleHistoryFrame(3, time.Now().UnixMicro()), small)
		wire := nativePullWire(t, h, map[string]any{"kind": "window", "windowMs": 5000})
		guard := assertNativeInputGuard(t, wire)
		assertNativeGuardSnapshot(t, h, guard)
		frames, _ := wire["frames"].([]any)
		if len(frames) != 1 {
			t.Fatalf("native window frames = %#v", wire["frames"])
		}
		for _, key := range windowKeySet() {
			if _, ok := wire[key]; !ok {
				t.Fatalf("native window result missing %q", key)
			}
		}
		if fake.desktopObserveCount() != 0 {
			t.Fatalf("native window pull used realtime_desktop_observe")
		}
	})
}

func TestNativeImagesPullGuardOffControlLoopAndCancellable(t *testing.T) {
	h, _ := startFocusedInputHarness(t, true)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	guardDesktop := map[string]any{
		"virtualScreen":    map[string]any{"x": 0, "y": 0, "width": 1920, "height": 1080},
		"foregroundWindow": map[string]any{"windowId": 100, "pid": 4242, "processName": "notepad", "windowTitle": "Mock Title", "windowClass": "Notepad", "shellRole": "window", "bounds": map[string]any{"x": 100, "y": 100, "width": 400, "height": 300}, "enabled": true, "hosted": false, "minimized": false, "foreground": true, "hasTaskbar": false},
		"windows":          []any{},
		"focus":            []string{"100", "1"},
		"elements":         []any{},
	}
	prev := psEngine
	psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
		tool, _ := request["tool"].(string)
		if tool != "realtime_input_guard" {
			return nil, fmt.Errorf("unexpected tool %q during native images.pull", tool)
		}
		once.Do(func() { close(started) })
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return json.Marshal(map[string]any{"ok": true, "desktop": guardDesktop})
		}
	}
	t.Cleanup(func() { psEngine = prev })

	pullID := h.send("images.pull", map[string]any{"kind": "latest"})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("native images.pull did not reach guard backend")
	}

	// Control events stay responsive while the blocking guard PS call runs.
	stateID := h.send("session.state", map[string]any{})
	state, ok := h.peer.waitResult(t, stateID).(map[string]any)
	if !ok || state["phase"] != "attached" {
		t.Fatalf("session.state during native image guard = %#v", state)
	}

	notifyRequestCancelled(t, h, pullID)
	close(release)
	waitObserveClean(t, h)
	if hasRes, hasErr := peerOutcomePresent(h, pullID); hasRes || hasErr {
		t.Fatalf("cancelled native images.pull produced a response: result=%v error=%v", hasRes, hasErr)
	}
	rt := h.server.rt
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.snapshot != nil || rt.observationRevision != 0 || rt.nextSnapshotSeq != 0 {
		t.Fatalf("cancelled native images.pull mutated snapshot state: %#v rev=%d seq=%d", rt.snapshot, rt.observationRevision, rt.nextSnapshotSeq)
	}
}
