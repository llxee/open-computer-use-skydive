//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

type focusedInputFake struct {
	mu                sync.Mutex
	desktop           map[string]any
	focusSequence     [][]string
	preflightOverride map[string]any
	dispatchOverride  map[string]any
	dispatchLiveFocus []string
	preflightCalls    int
	dispatchCalls     int
	guardCalls        int
	desktopObserve    int
	onGuard           func(request map[string]any)
	guardRequests     []map[string]any
	preflightRequests []map[string]any
	dispatchRequests  []map[string]any
}

func newFocusedInputFake() *focusedInputFake {
	notepad := map[string]any{
		"windowId": 100, "pid": 4242, "processName": "notepad",
		"windowTitle": "Mock Title", "windowClass": "Notepad",
		"bounds":  map[string]any{"x": 100, "y": 100, "width": 400, "height": 300},
		"enabled": true, "hosted": false, "minimized": false, "foreground": true,
		"hasTaskbar": false, "shellRole": "window",
	}
	taskbar := map[string]any{
		"windowId": 900, "pid": 500, "processName": "explorer",
		"windowTitle": "", "windowClass": "Shell_TrayWnd",
		"bounds":  map[string]any{"x": 0, "y": 1040, "width": 1920, "height": 40},
		"enabled": true, "hosted": false, "minimized": false, "foreground": false,
		"hasTaskbar": true, "shellRole": "taskbar",
	}
	desktopShell := map[string]any{
		"windowId": 910, "pid": 500, "processName": "explorer",
		"windowTitle": "", "windowClass": "Progman",
		"bounds":  map[string]any{"x": 0, "y": 0, "width": 1920, "height": 1040},
		"enabled": true, "hosted": false, "minimized": false, "foreground": false,
		"hasTaskbar": false, "shellRole": "desktop",
	}
	return &focusedInputFake{
		desktop: map[string]any{
			"virtualScreen":    map[string]any{"x": 0, "y": 0, "width": 1920, "height": 1080},
			"foregroundWindow": notepad,
			"windows":          []any{taskbar, notepad, desktopShell},
			"taskbar":          map[string]any{"present": true, "windowIds": []any{900}},
			"startMenu":        map[string]any{"visible": false, "windowIds": []any{}},
			"desktopShell":     map[string]any{"present": true, "windowIds": []any{910}},
			"elements":         []any{},
			"limitations":      []string{},
			"focus":            []string{"100", "1"},
		},
	}
}

func (f *focusedInputFake) install(t *testing.T) {
	t.Helper()
	prev := psEngine
	psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		tool, _ := request["tool"].(string)
		switch tool {
		case "realtime_input_guard":
			f.guardCalls++
			f.guardRequests = append(f.guardRequests, cloneAnyMap(request))
			if f.onGuard != nil {
				f.onGuard(cloneAnyMap(request))
			}
			guardDesktop := map[string]any{
				"virtualScreen":    f.desktop["virtualScreen"],
				"foregroundWindow": f.desktop["foregroundWindow"],
				"windows":          f.desktop["windows"],
				"focus":            f.desktop["focus"],
				"elements":         []any{},
			}
			return json.Marshal(map[string]any{"ok": true, "desktop": guardDesktop})
		case "realtime_desktop_observe":
			f.desktopObserve++
			return json.Marshal(map[string]any{"ok": true, "desktop": f.desktop})
		case "realtime_observe":
			return json.Marshal(map[string]any{
				"ok": true,
				"observation": map[string]any{
					"windowId": 100, "pid": 4242, "windowTitle": "Mock Title",
					"processName": "notepad", "windowClass": "Notepad",
					"windowBounds": map[string]any{"x": 100, "y": 100, "width": 400, "height": 300},
					"elements":     []any{}, "focusedSummary": "", "selectedText": "",
				},
			})
		case "realtime_focused_input":
			reqCopy := cloneAnyMap(request)
			phase, _ := request["phase"].(string)
			switch phase {
			case "preflight":
				f.preflightCalls++
				f.preflightRequests = append(f.preflightRequests, reqCopy)
				if f.preflightOverride != nil {
					return json.Marshal(f.preflightOverride)
				}
				focus := []string{"100", "1"}
				if len(f.focusSequence) > 0 {
					idx := f.preflightCalls - 1
					if idx >= len(f.focusSequence) {
						idx = len(f.focusSequence) - 1
					}
					focus = append([]string(nil), f.focusSequence[idx]...)
				}
				return json.Marshal(map[string]any{"ok": true, "phase": "preflight", "focus": focus})
			case "dispatch":
				f.dispatchCalls++
				f.dispatchRequests = append(f.dispatchRequests, reqCopy)
				if f.dispatchLiveFocus != nil {
					expected, _ := request["expected_focus"].([]string)
					if !focusedRuntimeIDsEqual(expected, f.dispatchLiveFocus) {
						return json.Marshal(map[string]any{
							"ok": false, "phase": "preflight",
							"error": "The focused input target changed or could not be verified; observe the window again. Nothing was sent.",
						})
					}
				}
				if f.dispatchOverride != nil {
					return json.Marshal(f.dispatchOverride)
				}
				return json.Marshal(map[string]any{"ok": true, "phase": "dispatch", "delivered": "delivered"})
			default:
				return json.Marshal(map[string]any{"ok": false, "error": "unsupported phase"})
			}
		default:
			return json.Marshal(map[string]any{"ok": false, "error": "unsupported"})
		}
	}
	t.Cleanup(func() { psEngine = prev })
}

func (f *focusedInputFake) mutate(fn func(desktop map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.desktop)
}

func (f *focusedInputFake) foreground(desktop map[string]any) map[string]any {
	win, _ := desktop["foregroundWindow"].(map[string]any)
	return win
}

func (f *focusedInputFake) setFocusSequence(seq ...[]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.focusSequence = seq
}

func (f *focusedInputFake) setPreflightOverride(resp map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.preflightOverride = resp
}

func (f *focusedInputFake) setDesktopFocus(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.desktop["focus"] = append([]string(nil), ids...)
}

func (f *focusedInputFake) setDispatchOverride(resp map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dispatchOverride = resp
}

func (f *focusedInputFake) setDispatchLiveFocus(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dispatchLiveFocus = append([]string(nil), ids...)
}

func (f *focusedInputFake) setOnGuard(fn func(request map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onGuard = fn
}

func (f *focusedInputFake) guardCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guardCalls
}

func (f *focusedInputFake) desktopObserveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.desktopObserve
}

func (f *focusedInputFake) getGuardRequests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]map[string]any, len(f.guardRequests))
	for i, req := range f.guardRequests {
		out[i] = cloneAnyMap(req)
	}
	return out
}

func (f *focusedInputFake) counts() (preflight, dispatch int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.preflightCalls, f.dispatchCalls
}

func (f *focusedInputFake) resetRequests() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.preflightRequests = nil
	f.dispatchRequests = nil
}

func startFocusedInputHarness(t *testing.T, native bool) (*rtTestHarness, *focusedInputFake) {
	t.Helper()
	fake := newFocusedInputFake()
	fake.install(t)
	h := newRTTestHarness(t)
	params := initializeV2Params(rtproto.SpecVersionV2)
	if native {
		params["capabilities"].(map[string]any)["experimental"].(map[string]any)[rtproto.NativeInputProfile] = true
	}
	initID := h.send("initialize", params)
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatalf("v0.2 initialize failed")
	}
	startV2Session(t, h)
	return h, fake
}

func observeFocusedDesktop(t *testing.T, h *rtTestHarness) string {
	t.Helper()
	// Native sessions have no observe RPC: images.pull prepares the private
	// safety snapshot and returns it as the minimal inputGuard.
	id := h.send("images.pull", map[string]any{"kind": "latest"})
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatalf("images.pull result is not an object")
	}
	guard, ok := res["inputGuard"].(map[string]any)
	if !ok || guard == nil {
		t.Fatalf("native images.pull missing inputGuard: %#v", res)
	}
	if guard["scope"] != "desktop" {
		t.Fatalf("native inputGuard scope = %#v", guard["scope"])
	}
	if _, has := guard["windows"]; has {
		t.Fatalf("native inputGuard must not expose windows: %#v", guard)
	}
	if _, has := guard["elements"]; has {
		t.Fatalf("native inputGuard must not expose elements: %#v", guard)
	}
	snapID, _ := guard["snapshotId"].(string)
	if snapID == "" {
		t.Fatalf("native inputGuard missing snapshotId: %#v", guard)
	}
	return snapID
}

func focusedPressAction(snapID, key string) map[string]any {
	return map[string]any{
		"type":   "press_key",
		"target": map[string]any{"kind": "focused", "snapshotId": snapID},
		"params": map[string]any{"key": key},
	}
}

func focusedTypeAction(snapID, text string) map[string]any {
	return map[string]any{
		"type":   "type_text",
		"target": map[string]any{"kind": "focused", "snapshotId": snapID},
		"params": map[string]any{"text": text},
	}
}

func TestFocusedInputPSFailureKeepsInvalidKeyCorrection(t *testing.T) {
	err := focusedInputPSFailure(&psFocusedInputResponse{
		OK:        false,
		Phase:     "preflight",
		ErrorCode: "action/invalid_target",
		Error:     "Bare Win is not supported. Use a chord such as win+r to open Run. Nothing was sent.",
	})
	if err == nil || err.OcuCode != "action/invalid_target" ||
		!strings.Contains(err.Message, "win+r") || strings.Contains(err.Message, "target changed") {
		t.Fatalf("invalid key mapping = %#v, want action/invalid_target with win+r hint", err)
	}
}

func TestFocusedInputRequiresV2NativeNegotiation(t *testing.T) {
	t.Run("legacy v0.1 rejects focused target", func(t *testing.T) {
		fake := newFocusedInputFake()
		fake.install(t)
		h := newRTTestHarness(t)
		params := initializeParams()
		params["capabilities"].(map[string]any)["experimental"].(map[string]any)[rtproto.NativeInputProfile] = true
		initID := h.send("initialize", params)
		h.peer.waitResult(t, initID)
		startV2Session(t, h)
		line := `{"type":"press_key","target":{"kind":"focused","snapshotId":"snap_1"},"params":{"key":"enter"}}` + "\n"
		id := h.send("actions.append", map[string]any{"streamId": "f1", "appendSeq": 0, "delta": line})
		rtErr := h.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" ||
			rtErr.Details["field"] != "target.kind" || rtErr.Details["reason"] != "unsupported_kind" {
			t.Fatalf("v0.1 focused parse error = %#v", rtErr)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("v0.1 focused action reached PS: preflight=%d dispatch=%d", pre, dispatch)
		}
	})

	t.Run("v0.2 without native capability rejects focused target", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, false)
		if h.server.rt.nativeInput {
			t.Fatalf("nativeInput unexpectedly enabled without native capability")
		}
		line := `{"type":"press_key","target":{"kind":"focused","snapshotId":"snap_1"},"params":{"key":"enter"}}` + "\n"
		id := h.send("actions.append", map[string]any{"streamId": "f2", "appendSeq": 0, "delta": line})
		rtErr := h.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" ||
			rtErr.Details["field"] != "target.kind" || rtErr.Details["reason"] != "unsupported_kind" {
			t.Fatalf("v0.2 non-native focused parse error = %#v", rtErr)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("non-native focused action reached PS: preflight=%d dispatch=%d", pre, dispatch)
		}
	})

	t.Run("v0.2 with native capability accepts focused target", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		if !h.server.rt.nativeInput {
			t.Fatalf("nativeInput not enabled after native capability negotiation")
		}
		snapID := observeFocusedDesktop(t, h)
		_, result := submitActionLine(t, h, "f3", focusedPressAction(snapID, "enter"))
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("native focused action result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 1 {
			t.Fatalf("native focused PS calls = preflight %d dispatch %d, want 1/1", pre, dispatch)
		}
	})
}

func TestFocusedInputPressKeyAndTypeTextDispatch(t *testing.T) {
	h, fake := startFocusedInputHarness(t, true)
	snapID := observeFocusedDesktop(t, h)

	_, result := submitActionLine(t, h, "fp1", focusedPressAction(snapID, "enter"))
	if result["status"] != "ok" || result["delivery"] != "delivered" || result["type"] != "press_key" {
		t.Fatalf("focused press_key result = %#v", result)
	}
	fake.mu.Lock()
	preflightReqs := append([]map[string]any(nil), fake.preflightRequests...)
	dispatchReqs := append([]map[string]any(nil), fake.dispatchRequests...)
	fake.mu.Unlock()
	if len(preflightReqs) != 1 || len(dispatchReqs) != 1 {
		t.Fatalf("focused press_key requests = %d preflight, %d dispatch", len(preflightReqs), len(dispatchReqs))
	}
	for i, req := range preflightReqs {
		if req["tool"] != "realtime_focused_input" || req["phase"] != "preflight" ||
			req["window_id"] != int64(100) || req["expected_pid"] != int64(4242) ||
			req["action_type"] != "press_key" || req["key"] != "enter" ||
			req["expected_window_class"] != "Notepad" || req["expected_process_name"] != "notepad" ||
			req["runtime_pid"] != os.Getpid() {
			t.Fatalf("preflight request[%d] = %#v", i, req)
		}
		if _, has := req["expected_focus"]; has {
			t.Fatalf("preflight request[%d] unexpectedly included expected_focus: %#v", i, req)
		}
		if _, has := req["text"]; has {
			t.Fatalf("press_key request[%d] unexpectedly included text: %#v", i, req)
		}
		bounds, _ := req["expected_bounds"].(map[string]any)
		if bounds == nil || bounds["x"] != int64(100) || bounds["y"] != int64(100) ||
			bounds["width"] != int64(400) || bounds["height"] != int64(300) {
			t.Fatalf("preflight request[%d] bounds = %#v", i, req["expected_bounds"])
		}
	}
	dispatch := dispatchReqs[0]
	if dispatch["phase"] != "dispatch" || dispatch["action_type"] != "press_key" || dispatch["key"] != "enter" {
		t.Fatalf("focused dispatch request = %#v", dispatch)
	}
	focus, _ := dispatch["expected_focus"].([]string)
	if len(focus) != 2 || focus[0] != "100" || focus[1] != "1" {
		t.Fatalf("focused dispatch expected_focus = %#v", dispatch["expected_focus"])
	}

	fake.resetRequests()
	_, result = submitActionLine(t, h, "fp2", focusedTypeAction(snapID, "Café 中文"))
	if result["status"] != "ok" || result["delivery"] != "delivered" || result["type"] != "type_text" {
		t.Fatalf("focused type_text result = %#v", result)
	}
	fake.mu.Lock()
	preflightReqs = append([]map[string]any(nil), fake.preflightRequests...)
	dispatchReqs = append([]map[string]any(nil), fake.dispatchRequests...)
	fake.mu.Unlock()
	if len(preflightReqs) != 1 || len(dispatchReqs) != 1 {
		t.Fatalf("focused type_text requests = %d preflight, %d dispatch", len(preflightReqs), len(dispatchReqs))
	}
	dispatch = dispatchReqs[0]
	if dispatch["action_type"] != "type_text" || dispatch["text"] != "Café 中文" {
		t.Fatalf("focused type_text dispatch request = %#v", dispatch)
	}
	if _, has := dispatch["key"]; has {
		t.Fatalf("type_text dispatch unexpectedly included key: %#v", dispatch)
	}
}

func TestFocusedInputRequiresDesktopSnapshotAndRefusesForegroundChanges(t *testing.T) {
	t.Run("native observe rejected and window snapshot stale", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		for _, params := range []map[string]any{{"scope": "desktop"}, {"windowId": 100}} {
			id := h.send("observe", params)
			rtErr := h.peer.waitError(t, id)
			if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
				t.Fatalf("native observe %#v error = %#v, want protocol/unsupported_method", params, rtErr)
			}
		}
		if fake.guardCount() != 0 || fake.desktopObserveCount() != 0 {
			t.Fatalf("rejected native observe reached PS: guard=%d desktopObserve=%d", fake.guardCount(), fake.desktopObserveCount())
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("rejected native observe reached focused PS: preflight=%d dispatch=%d", pre, dispatch)
		}
		if _, err := validateFocusedInputTarget(&rtSnapshot{scope: "window"}, &rtDesktopObservation{}); err == nil || err.OcuCode != "action/stale_target" {
			t.Fatalf("window snapshot validation = %+v, want action/stale_target", err)
		}
	})

	t.Run("ineligible observed foreground rejected", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(map[string]any)
		}{
			{"minimized", func(m map[string]any) { m["minimized"] = true }},
			{"disabled", func(m map[string]any) { m["enabled"] = false }},
			{"hosted", func(m map[string]any) { m["hosted"] = true }},
			{"shell_role", func(m map[string]any) { m["shellRole"] = "shell" }},
			{"shell_class", func(m map[string]any) { m["windowClass"] = "Shell_TrayWnd" }},
			{"zero_bounds", func(m map[string]any) { m["bounds"] = map[string]any{"x": 100, "y": 100, "width": 0, "height": 300} }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h, fake := startFocusedInputHarness(t, true)
				fake.mutate(func(desktop map[string]any) {
					tc.mutate(fake.foreground(desktop))
				})
				snapID := observeFocusedDesktop(t, h)
				_, result := submitActionLine(t, h, "fw2-"+tc.name, focusedPressAction(snapID, "enter"))
				if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
					t.Fatalf("%s focused result = %#v", tc.name, result)
				}
				if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
					t.Fatalf("%s focused action reached PS: preflight=%d dispatch=%d", tc.name, pre, dispatch)
				}
			})
		}
	})

	t.Run("fresh foreground change rejected", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(map[string]any)
		}{
			{"hwnd", func(m map[string]any) { m["windowId"] = 200 }},
			{"pid", func(m map[string]any) { m["pid"] = 5252 }},
			{"process", func(m map[string]any) { m["processName"] = "other" }},
			{"class", func(m map[string]any) { m["windowClass"] = "Other" }},
			{"title", func(m map[string]any) { m["windowTitle"] = "Changed" }},
			{"bounds", func(m map[string]any) { m["bounds"] = map[string]any{"x": 100, "y": 100, "width": 401, "height": 300} }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h, fake := startFocusedInputHarness(t, true)
				snapID := observeFocusedDesktop(t, h)
				fake.mutate(func(desktop map[string]any) {
					tc.mutate(fake.foreground(desktop))
				})
				_, result := submitActionLine(t, h, "fw3-"+tc.name, focusedPressAction(snapID, "enter"))
				if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
					t.Fatalf("%s foreground change result = %#v", tc.name, result)
				}
				if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
					t.Fatalf("%s foreground change reached PS: preflight=%d dispatch=%d", tc.name, pre, dispatch)
				}
			})
		}
	})

	t.Run("foreground switch to another normal window rejected", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.mutate(func(desktop map[string]any) {
			other := map[string]any{
				"windowId": 200, "pid": 5252, "processName": "other",
				"windowTitle": "Other", "windowClass": "Other",
				"bounds":  map[string]any{"x": 20, "y": 20, "width": 300, "height": 200},
				"enabled": true, "hosted": false, "minimized": false, "foreground": true,
				"hasTaskbar": false, "shellRole": "window",
			}
			desktop["foregroundWindow"] = other
			desktop["windows"] = append(desktop["windows"].([]any), other)
		})
		_, result := submitActionLine(t, h, "fw4", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("foreground switch result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("foreground switch reached PS: preflight=%d dispatch=%d", pre, dispatch)
		}
	})
}

func TestFocusedInputFocusChangeRefused(t *testing.T) {
	t.Run("focus changes before dispatch", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.setDispatchLiveFocus("100", "2")
		_, result := submitActionLine(t, h, "ff1", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("focus drift result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 1 {
			t.Fatalf("focus drift PS calls = preflight %d dispatch %d, want 1/1", pre, dispatch)
		}
	})

	t.Run("empty focus preflight refused", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.setPreflightOverride(map[string]any{"ok": true, "phase": "preflight", "focus": []string{}})
		_, result := submitActionLine(t, h, "ff2", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("empty focus result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
			t.Fatalf("empty focus PS calls = preflight %d dispatch %d, want 1/0", pre, dispatch)
		}
	})

	t.Run("ps preflight refusal mapped", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.setPreflightOverride(map[string]any{
			"ok": false, "phase": "preflight",
			"error": "The focused input target changed or could not be verified; observe the window again. Nothing was sent.",
		})
		_, result := submitActionLine(t, h, "ff3", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("PS preflight refusal result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
			t.Fatalf("PS preflight refusal calls = preflight %d dispatch %d, want 1/0", pre, dispatch)
		}
	})

	t.Run("snapshot focus missing refused", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		fake.setDesktopFocus()
		snapID := observeFocusedDesktop(t, h)
		_, result := submitActionLine(t, h, "ff4", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("missing snapshot focus result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("missing snapshot focus reached PS: preflight=%d dispatch=%d", pre, dispatch)
		}
	})

	t.Run("desktop focus drifts between snapshot and action", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.setDesktopFocus("100", "2")
		_, result := submitActionLine(t, h, "ff5", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("desktop focus drift result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("desktop focus drift reached PS: preflight=%d dispatch=%d", pre, dispatch)
		}
	})

	t.Run("preflight focus differs from desktop snapshot", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.setFocusSequence([]string{"100", "2"})
		_, result := submitActionLine(t, h, "ff6", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
			t.Fatalf("preflight focus mismatch result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
			t.Fatalf("preflight focus mismatch reached dispatch: preflight=%d dispatch=%d", pre, dispatch)
		}
	})
}

func asyncAppendFocusedAction(t *testing.T, h *rtTestHarness, streamID string, action map[string]any) {
	t.Helper()
	raw, err := json.Marshal(action)
	if err != nil {
		t.Fatalf("marshal focused action: %v", err)
	}
	appendID := h.send("actions.append", map[string]any{
		"streamId": streamID, "appendSeq": 0, "delta": string(raw) + "\n",
	})
	if _, ok := h.peer.waitResult(t, appendID).(map[string]any); !ok {
		t.Fatalf("focused actions.append failed")
	}
}

func finishFocusedStream(t *testing.T, h *rtTestHarness, streamID string) {
	t.Helper()
	finishID := h.send("actions.finish", map[string]any{"streamId": streamID, "finalAppendSeq": 0})
	if _, ok := h.peer.waitResult(t, finishID).(map[string]any); !ok {
		t.Fatalf("focused actions.finish failed")
	}
}

func allowFocusedConsent(t *testing.T, h *rtTestHarness, uiPC *pipeConn, uiConn *captureConn) map[string]any {
	t.Helper()
	consent := waitConsentNotification(t, h)
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	params, _ := confirmFrame["params"].(map[string]any)
	requestID, _ := params["requestId"].(string)
	if requestID == "" {
		t.Fatalf("focused ui.confirm missing requestId: %#v", confirmFrame)
	}
	decParams, _ := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("901"), Params: decParams})
	return consent
}

func TestFocusedInputConsentProtectedAndRiskyKey(t *testing.T) {
	t.Run("protected target without UI is denied", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		fake.mutate(func(desktop map[string]any) {
			fg := fake.foreground(desktop)
			fg["processName"] = "1password"
			fg["windowTitle"] = "1Password"
			fg["windowClass"] = "1Password"
		})
		snapID := observeFocusedDesktop(t, h)

		_, result := submitActionLine(t, h, "fc1", focusedTypeAction(snapID, "secret"))
		if result["status"] != "denied" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "safety/consent_unavailable" {
			t.Fatalf("protected focused no-UI result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
			t.Fatalf("protected no-UI PS calls = preflight %d dispatch %d", pre, dispatch)
		}
	})

	t.Run("protected target allow requires consent and dispatch", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		fake.mutate(func(desktop map[string]any) {
			fg := fake.foreground(desktop)
			fg["processName"] = "1password"
			fg["windowTitle"] = "1Password"
			fg["windowClass"] = "1Password"
		})
		snapID := observeFocusedDesktop(t, h)
		uiPC, uiConn := h.addUI()
		asyncAppendFocusedAction(t, h, "fc2", focusedTypeAction(snapID, "secret"))
		consent := allowFocusedConsent(t, h, uiPC, uiConn)
		summary, _ := consent["summary"].(string)
		if !strings.Contains(summary, "Type 6 bytes into focused element") {
			t.Fatalf("protected focused consent summary = %q", summary)
		}
		target, _ := consent["target"].(map[string]any)
		if target == nil || target["app"] != "1password" || target["windowTitle"] != "1Password" ||
			target["windowId"] != int64(100) || target["pid"] != int64(4242) {
			t.Fatalf("protected focused consent target = %#v", consent["target"])
		}
		finishFocusedStream(t, h, "fc2")
		result := waitActionResults(t, h, "fc2:0")
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("protected focused allow result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 2 || dispatch != 1 {
			t.Fatalf("protected allow PS calls = preflight %d dispatch %d, want 2/1", pre, dispatch)
		}
	})

	t.Run("risky key chord requires consent", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		uiPC, uiConn := h.addUI()
		asyncAppendFocusedAction(t, h, "fc3", focusedPressAction(snapID, "ctrl+w"))
		consent := waitConsentNotification(t, h)
		summary, _ := consent["summary"].(string)
		if !strings.Contains(summary, `Press key "ctrl+w" on focused element`) {
			t.Fatalf("risky key consent summary = %q", summary)
		}
		confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.confirm"
		})
		params, _ := confirmFrame["params"].(map[string]any)
		requestID, _ := params["requestId"].(string)
		decParams, _ := json.Marshal(map[string]any{"requestId": requestID, "decision": "deny"})
		finishFocusedStream(t, h, "fc3")
		h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("902"), Params: decParams})
		result := waitActionResults(t, h, "fc3:0")
		if result["status"] != "denied" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "safety/consent_denied" {
			t.Fatalf("risky key deny result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
			t.Fatalf("risky key deny PS calls = preflight %d dispatch %d", pre, dispatch)
		}
	})

	t.Run("focus drift between screenshot and consent decision refused", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		fake.mutate(func(desktop map[string]any) {
			fg := fake.foreground(desktop)
			fg["processName"] = "1password"
			fg["windowTitle"] = "1Password"
			fg["windowClass"] = "1Password"
		})
		snapID := observeFocusedDesktop(t, h)
		uiPC, uiConn := h.addUI()
		asyncAppendFocusedAction(t, h, "fc6", focusedPressAction(snapID, "enter"))
		consent := waitConsentNotification(t, h)
		if target, _ := consent["target"].(map[string]any); target == nil || target["app"] != "1password" {
			t.Fatalf("consent target = %#v", consent["target"])
		}
		confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.confirm"
		})
		params, _ := confirmFrame["params"].(map[string]any)
		requestID, _ := params["requestId"].(string)
		// Same foreground window, only the focused control drifts while the
		// native decision is pending.
		fake.setDesktopFocus("100", "2")
		finishFocusedStream(t, h, "fc6")
		decParams, _ := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
		h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("903"), Params: decParams})
		result := waitActionResults(t, h, "fc6:0")
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "safety/consent_stale" {
			t.Fatalf("post-consent desktop focus drift result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
			t.Fatalf("post-consent desktop focus drift PS calls = preflight %d dispatch %d, want 1/0", pre, dispatch)
		}
	})

	t.Run("focus drift after consent refused", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		fake.mutate(func(desktop map[string]any) {
			fg := fake.foreground(desktop)
			fg["processName"] = "1password"
			fg["windowTitle"] = "1Password"
			fg["windowClass"] = "1Password"
		})
		snapID := observeFocusedDesktop(t, h)
		fake.setFocusSequence([]string{"100", "1"}, []string{"100", "2"})
		uiPC, uiConn := h.addUI()
		asyncAppendFocusedAction(t, h, "fc4", focusedPressAction(snapID, "enter"))
		allowFocusedConsent(t, h, uiPC, uiConn)
		finishFocusedStream(t, h, "fc4")
		result := waitActionResults(t, h, "fc4:0")
		if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "safety/consent_stale" {
			t.Fatalf("post-consent focus drift result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 2 || dispatch != 0 {
			t.Fatalf("post-consent focus drift PS calls = preflight %d dispatch %d, want 2/0", pre, dispatch)
		}
	})
}

func TestFocusedInputKillSwitchAndDispatchFailure(t *testing.T) {
	t.Run("kill switch denies without PS calls", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		t.Setenv("OPEN_COMPUTER_USE_DESKTOP_MOUSE", "0")
		_, result := submitActionLine(t, h, "fk1", focusedPressAction(snapID, "enter"))
		if result["status"] != "denied" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "safety/desktop_mouse_disabled" {
			t.Fatalf("kill switch result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 0 {
			t.Fatalf("kill switch reached PS: preflight=%d dispatch=%d", pre, dispatch)
		}
	})

	t.Run("dispatch failure is unknown and not replayed", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.setDispatchOverride(map[string]any{
			"ok": false, "phase": "dispatch",
			"error": "Native focused input failed after dispatch; observe the window again.",
		})
		_, result := submitActionLine(t, h, "fk2", focusedPressAction(snapID, "enter"))
		if result["status"] != "error" || result["delivery"] != "unknown" {
			t.Fatalf("focused dispatch failure result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 1 || dispatch != 1 {
			t.Fatalf("focused dispatch failure PS calls = preflight %d dispatch %d, want 1/1", pre, dispatch)
		}
	})
}
