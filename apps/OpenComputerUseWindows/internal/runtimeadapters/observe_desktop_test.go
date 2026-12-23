package runtimeadapters

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func observeResultWindow() map[string]any {
	return map[string]any{
		"snapshotId":          "snap_1",
		"observationRevision": 1,
		"geometryRevision":    1,
		"windowId":            100,
		"elements":            []any{},
	}
}

func TestExplicitWindowScopeRequiresMatchingReply(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("observe", func(context.Context, json.RawMessage) (any, error) {
		return observeResultWindow(), nil
	})
	for _, id := range []int64{100, 101} {
		obs, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "window", WindowID: id})
		if err != nil || (obs.Scope == "window") != (id == 100) || obs.BoundWindowID != 0 {
			t.Fatalf("requested %d: got scope=%q binding=%d err=%v", id, obs.Scope, obs.BoundWindowID, err)
		}
	}
	obs, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{WindowID: 100})
	if err != nil || obs.Scope != "window" || obs.BoundWindowID != 0 {
		t.Fatalf("window ID without explicit scope: scope=%q binding=%d err=%v", obs.Scope, obs.BoundWindowID, err)
	}
}

func TestObserveScopeSelectionAndPinnedFallback(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{WindowID: 777})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		return observeResultWindow(), nil
	})

	// Pinned fallback for legacy/window observe is unchanged.
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{}); err != nil {
		t.Fatalf("Observe pinned: %v", err)
	}
	calls := fake.callsFor("observe")
	p := decodeRawObject(t, calls[len(calls)-1].Params)
	if got := jsonNumberString(t, p["windowId"]); got != "777" {
		t.Fatalf("pinned observe windowId = %s, want 777", got)
	}
	if _, present := p["scope"]; present {
		t.Fatalf("pinned legacy observe unexpectedly sent scope: %s", calls[len(calls)-1].Params)
	}

	// Desktop scope must never be overwritten by the pinned fallback.
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "desktop"}); err != nil {
		t.Fatalf("Observe desktop: %v", err)
	}
	calls = fake.callsFor("observe")
	p = decodeRawObject(t, calls[len(calls)-1].Params)
	if p["scope"] != "desktop" {
		t.Fatalf("desktop observe scope = %#v", p["scope"])
	}
	if _, present := p["windowId"]; present {
		t.Fatalf("desktop observe must omit pinned windowId: %s", calls[len(calls)-1].Params)
	}

	// Explicit windowId/new window still overrides the pinned fallback.
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{WindowID: 888}); err != nil {
		t.Fatalf("Observe explicit: %v", err)
	}
	calls = fake.callsFor("observe")
	p = decodeRawObject(t, calls[len(calls)-1].Params)
	if got := jsonNumberString(t, p["windowId"]); got != "888" {
		t.Fatalf("explicit observe windowId = %s, want 888", got)
	}

	// Unpinned adapter: empty scope requests additive auto; desktop still explicit.
	unpinned, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter unpinned: %v", err)
	}
	t.Cleanup(func() { _ = unpinned.Close() })
	if _, err := unpinned.Observe(context.Background(), agentbackend.ObserveRequest{}); err != nil {
		t.Fatalf("Observe unpinned: %v", err)
	}
	calls = fake.callsFor("observe")
	p = decodeRawObject(t, calls[len(calls)-1].Params)
	if p["scope"] != "auto" {
		t.Fatalf("unpinned observe scope = %#v, want auto", p["scope"])
	}
	if _, present := p["windowId"]; present {
		t.Fatalf("unpinned auto observe unexpectedly included windowId")
	}
	if _, err := unpinned.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "desktop"}); err != nil {
		t.Fatalf("Observe desktop unpinned: %v", err)
	}
	calls = fake.callsFor("observe")
	p = decodeRawObject(t, calls[len(calls)-1].Params)
	if p["scope"] != "desktop" {
		t.Fatalf("desktop scope = %#v", p["scope"])
	}
	before := len(fake.callsFor("observe"))
	if _, err := unpinned.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "bogus"}); err == nil {
		t.Fatal("unknown observe scope must be rejected")
	}
	if len(fake.callsFor("observe")) != before {
		t.Fatal("invalid scope must not issue observe RPC")
	}
}

func TestNativeInputUsesFrameGuardNeverObserve(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{NativeInput: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("observe", func(ctx context.Context, raw json.RawMessage) (any, error) {
		t.Error("native mode sent Observe RPC")
		return nil, nil
	})
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{}); err == nil {
		t.Fatal("native Observe accepted")
	}
	guard := map[string]any{"scope": "desktop", "snapshotId": "snap_9", "observationRevision": 3, "geometryRevision": 2, "observedAt": "2026-12-20T11:59:00Z", "virtualScreen": map[string]int{"x": 0, "y": 0, "width": 1280, "height": 800}}
	fake.handle("images.pull", func(ctx context.Context, raw json.RawMessage) (any, error) {
		return map[string]any{"frames": []any{}, "inputGuard": guard}, nil
	})
	result, err := adapter.RequestImagesResult(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
	if err != nil || result.InputGuard == nil || result.InputGuard.SnapshotID != "snap_9" {
		t.Fatalf("native frame guard: %v", err)
	}
	guard["text"] = "unexpected"
	if _, err := adapter.RequestImagesResult(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest}); err == nil {
		t.Fatal("unexpected control data accepted")
	}
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{WindowID: 123}); err == nil {
		t.Fatal("native mode accepted window selector")
	}
}

func TestObserveDesktopMapping(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"snapshotId":          "snap_9",
			"observationRevision": 3,
			"geometryRevision":    2,
			"observedAt":          "2026-12-20T11:59:00Z",
			"scope":               "desktop",
			"desktop":             true,
			"windowId":            100,
			"virtualScreen":       map[string]any{"x": 0, "y": 0, "width": 1920, "height": 1080},
			"foregroundWindow": map[string]any{
				"windowId": 100, "pid": 4242, "processName": "notepad", "windowTitle": "Test Window",
				"windowClass": "Notepad", "bounds": map[string]any{"x": 100, "y": 100, "width": 800, "height": 600},
				"enabled": true, "hosted": false, "foreground": true, "hasTaskbar": false, "shellRole": "window",
			},
			"windows": []any{
				map[string]any{
					"windowId": 900, "pid": 500, "processName": "explorer", "windowTitle": "",
					"windowClass": "Shell_TrayWnd", "bounds": map[string]any{"x": 0, "y": 1040, "width": 1920, "height": 40},
					"enabled": true, "hosted": false, "foreground": false, "hasTaskbar": true, "shellRole": "taskbar",
				},
			},
			"taskbar":      map[string]any{"present": true, "windowIds": []any{900}},
			"startMenu":    map[string]any{"visible": false, "windowIds": []any{}},
			"desktopShell": map[string]any{"present": true, "windowIds": []any{910}},
			"limitations":  []any{"shell_uwp_best_effort"},
			"truncated":    true,
			"elements": []any{
				map[string]any{
					"index": 0, "windowId": 900, "runtimeId": []string{"900", "1"},
					"controlType": "ControlType.Button", "automationId": "StartButton",
					"nameDigest": "sha256:start", "name": "Start", "actions": []string{"Invoke"},
					"frame": map[string]any{"x": 10, "y": 1045, "width": 30, "height": 30},
				},
			},
			"text": "text rendering",
		}, nil
	})
	obs, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "desktop"})
	if err != nil {
		t.Fatalf("Observe desktop: %v", err)
	}
	if obs.SnapshotID != "snap_9" || obs.Scope != "desktop" || obs.Desktop == nil {
		t.Fatalf("desktop observation = %+v", obs)
	}
	if obs.Desktop.VirtualScreen != (agentbackend.ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080}) {
		t.Fatalf("virtualScreen = %+v", obs.Desktop.VirtualScreen)
	}
	if obs.Desktop.ForegroundWindow == nil || obs.Desktop.ForegroundWindow.WindowID != 100 || obs.Desktop.ForegroundWindow.ProcessName != "notepad" {
		t.Fatalf("foregroundWindow = %+v", obs.Desktop.ForegroundWindow)
	}
	if len(obs.Desktop.Windows) != 1 || obs.Desktop.Windows[0].WindowID != 900 || !obs.Desktop.Windows[0].HasTaskbar {
		t.Fatalf("windows = %+v", obs.Desktop.Windows)
	}
	if !obs.Desktop.TaskbarPresent || obs.Desktop.StartMenuVisible || !obs.Desktop.DesktopPresent || !obs.Desktop.Truncated {
		t.Fatalf("desktop flags = %+v", obs.Desktop)
	}
	if len(obs.Desktop.Limitations) != 1 || obs.Desktop.Limitations[0] != "shell_uwp_best_effort" {
		t.Fatalf("limitations = %+v", obs.Desktop.Limitations)
	}
	if len(obs.Elements) != 1 || obs.Elements[0].Name != "Start" || obs.Elements[0].WindowID != 900 || obs.Elements[0].Frame == nil || obs.Elements[0].Frame.Y != 1045 {
		t.Fatalf("desktop elements = %+v", obs.Elements)
	}
	if obs.Text != "text rendering" {
		t.Fatalf("text = %q", obs.Text)
	}

	// Missing/short virtualScreen is rejected as malformed.
	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"snapshotId": "snap_10", "observationRevision": 1, "geometryRevision": 1,
			"scope": "desktop", "virtualScreen": map[string]any{"x": 0, "y": 0, "width": 0, "height": 100},
		}, nil
	})
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "desktop"}); err == nil || !strings.Contains(err.Error(), "virtualScreen") {
		t.Fatalf("invalid virtualScreen error = %v", err)
	}
	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"snapshotId": "snap_11", "observationRevision": 1, "geometryRevision": 1,
			"scope": "desktop", "windows": []any{},
		}, nil
	})
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{Scope: "desktop"}); err == nil {
		t.Fatal("desktop fields without virtualScreen must be rejected")
	}
}

func TestDesktopPointActionPassthrough(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	fake.handle("actions.append", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"acceptedAppendSeq": 0, "parsedCount": 1, "queueDepth": 1}, nil
	})
	fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
		fake.emit(Notification{
			Method: "notifications/action.result",
			Params: json.RawMessage(`{"actionId":"agent-1:0","streamId":"agent-1","actionSeq":0,"type":"click","status":"ok","delivery":"delivered","windowDiscovery":{"status":"window_found","windowFound":true,"newWindow":true,"foregroundChanged":true,"waitedMs":120,"windowId":200},"boundWindowId":200,"releasedHeldInputs":[]}`),
		})
		return map[string]any{"streamId": "agent-1", "state": "finished", "acceptedAppendSeq": 0, "finalAppendSeq": 0, "parsedCount": 1, "queueDepth": 1}, nil
	})
	action := agentbackend.Action{
		ID:   "a1",
		Type: agentbackend.ActionClick,
		Target: map[string]any{
			"kind": "desktopPoint", "snapshotId": "snap_3", "x": int64(-10), "y": int64(200),
		},
		Params: map[string]any{
			"method": "auto", "button": "left", "clickCount": int64(1), "waitForWindowMs": int64(500),
		},
	}
	result, err := adapter.SubmitAction(context.Background(), action)
	if err != nil {
		t.Fatalf("SubmitAction desktopPoint: %v", err)
	}
	if result.ActionID != "a1" || result.Status != agentbackend.ActionStatusDelivered || result.Delivery != agentbackend.DeliveryDelivered {
		t.Fatalf("result = %+v", result)
	}
	if result.WindowDiscovery == nil ||
		result.WindowDiscovery.Status != "window_found" ||
		!result.WindowDiscovery.WindowFound ||
		!result.WindowDiscovery.NewWindow ||
		!result.WindowDiscovery.ForegroundChanged ||
		result.WindowDiscovery.WaitedMs != 120 ||
		result.WindowDiscovery.WindowID != 200 ||
		result.BoundWindowID != 200 {
		t.Fatalf("windowDiscovery = %+v boundWindowId=%d", result.WindowDiscovery, result.BoundWindowID)
	}
	appendCalls := fake.callsFor("actions.append")
	if len(appendCalls) != 1 {
		t.Fatalf("actions.append calls = %d", len(appendCalls))
	}
	params := decodeRawObject(t, appendCalls[0].Params)
	delta, _ := params["delta"].(string)
	var wire map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(delta)), &wire); err != nil {
		t.Fatalf("wire action json: %v (%q)", err, delta)
	}
	target := wire["target"].(map[string]any)
	if target["kind"] != "desktopPoint" || target["snapshotId"] != "snap_3" {
		t.Fatalf("wire target = %#v", target)
	}
	wireParams := wire["params"].(map[string]any)
	if wireParams["waitForWindowMs"] != float64(500) || wireParams["method"] != "auto" {
		t.Fatalf("wire params = %#v", wireParams)
	}
}
