//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

type fakeDesktopEngine struct {
	mu         sync.Mutex
	desktop    map[string]any
	windowObs  map[int64]map[string]any
	preflightE map[string]any
	actionE    map[string]any
	discovery  map[string]any

	desktopObserveCalls int
	preflightCalls      int
	actionCalls         int
	windowObserveCalls  []int64
	actionRequests      []map[string]any
}

func newFakeDesktopEngine() *fakeDesktopEngine {
	notepad := map[string]any{
		"windowId": 100, "pid": 4242, "processName": "notepad",
		"windowTitle": "Test Window", "windowClass": "Notepad",
		"bounds":  map[string]any{"x": 100, "y": 100, "width": 800, "height": 600},
		"enabled": true, "hosted": false, "foreground": true, "hasTaskbar": false, "shellRole": "window",
	}
	taskbar := map[string]any{
		"windowId": 900, "pid": 500, "processName": "explorer",
		"windowTitle": "", "windowClass": "Shell_TrayWnd",
		"bounds":  map[string]any{"x": 0, "y": 1040, "width": 1920, "height": 40},
		"enabled": true, "hosted": false, "foreground": false, "hasTaskbar": true, "shellRole": "taskbar",
	}
	desktopShell := map[string]any{
		"windowId": 910, "pid": 500, "processName": "explorer",
		"windowTitle": "", "windowClass": "Progman",
		"bounds":  map[string]any{"x": 0, "y": 0, "width": 1920, "height": 1040},
		"enabled": true, "hosted": false, "foreground": false, "hasTaskbar": false, "shellRole": "desktop",
	}
	return &fakeDesktopEngine{
		desktop: map[string]any{
			"virtualScreen":    map[string]any{"x": 0, "y": 0, "width": 1920, "height": 1080},
			"foregroundWindow": notepad,
			"windows":          []any{taskbar, notepad, desktopShell},
			"taskbar":          map[string]any{"present": true, "windowIds": []any{900}},
			"startMenu":        map[string]any{"visible": false, "windowIds": []any{}},
			"desktopShell":     map[string]any{"present": true, "windowIds": []any{910}},
			"elements": []any{
				map[string]any{
					"index": 0, "windowId": 900, "runtimeId": []string{"900", "1"},
					"controlType": "ControlType.Button", "automationId": "StartButton",
					"nameDigest": "sha256:start", "name": "Start", "actions": []string{"Invoke"},
					"frame": map[string]any{"x": 10, "y": 1045, "width": 30, "height": 30},
				},
				map[string]any{
					"index": 1, "windowId": 910, "runtimeId": []string{"910", "1"},
					"controlType": "ControlType.ListItem", "automationId": "",
					"nameDigest": "sha256:fixture", "name": "Fixture App", "actions": []string{"Invoke"},
					"frame": map[string]any{"x": 40, "y": 40, "width": 90, "height": 90},
				},
			},
			"limitations": []string{},
		},
		windowObs: map[int64]map[string]any{
			200: fakeWindowObservation(200, 5252, "fixture", "Fixture Opened", "Open"),
			300: fakeWindowObservation(300, 5353, "second", "Second Window", "Continue"),
		},
		discovery: map[string]any{
			"status": "window_found", "windowFound": true, "windowId": 200, "pid": 5252,
			"processName": "fixture", "windowTitle": "Fixture Opened", "windowClass": "FixtureWindow",
			"bounds": map[string]any{"x": 300, "y": 200, "width": 640, "height": 480},
			"reused": false, "newWindow": true, "foregroundChanged": true,
			"waitedMs": 45, "pollIntervalMs": 150, "previousForegroundWindowId": 100,
		},
	}
}

func fakeWindowObservation(windowID int64, pid int, processName, title, buttonName string) map[string]any {
	return map[string]any{
		"windowId": windowID, "pid": pid, "windowTitle": title,
		"processName": processName, "windowClass": "FixtureWindow",
		"windowBounds": map[string]any{"x": 300, "y": 200, "width": 640, "height": 480},
		"elements": []any{
			map[string]any{
				"index": 0, "runtimeId": []string{fmt.Sprintf("%d", pid), "1"},
				"controlType": "ControlType.Button", "automationId": "openButton",
				"nameDigest": "sha256:open", "name": buttonName, "value": "",
				"actions": []string{"Invoke"},
				"frame":   map[string]any{"x": 20, "y": 30, "width": 80, "height": 30},
			},
		},
		"focusedSummary": "", "selectedText": "",
	}
}

func (f *fakeDesktopEngine) install(t *testing.T) {
	t.Helper()
	prev := psEngine
	psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		tool, _ := request["tool"].(string)
		switch tool {
		case "realtime_desktop_observe":
			f.desktopObserveCalls++
			return json.Marshal(map[string]any{"ok": true, "desktop": f.desktop})
		case "realtime_desktop_preflight":
			f.preflightCalls++
			if f.preflightE != nil {
				return json.Marshal(f.preflightE)
			}
			hit := f.desktop["foregroundWindow"]
			if w, ok := request["x"].(int64); ok {
				if yVal, okY := request["y"].(int64); okY && w >= 0 && w <= 100 && yVal >= 1000 {
					hit = f.windowByID(900)
				}
			}
			fgID := int64(0)
			if fg, ok := f.desktop["foregroundWindow"].(map[string]any); ok {
				fgID = int64(fg["windowId"].(int))
			}
			return json.Marshal(map[string]any{
				"ok": true, "phase": "preflight",
				"preflight": map[string]any{
					"virtualScreen":      f.desktop["virtualScreen"],
					"foregroundWindowId": fgID,
					"hit":                hit,
				},
			})
		case "realtime_desktop_action":
			f.actionCalls++
			reqCopy := map[string]any{}
			for k, v := range request {
				reqCopy[k] = v
			}
			f.actionRequests = append(f.actionRequests, reqCopy)
			if f.actionE != nil {
				return json.Marshal(f.actionE)
			}
			return json.Marshal(map[string]any{
				"ok": true, "phase": "dispatch", "delivered": "delivered",
				"windowDiscovery": f.discovery,
			})
		case "realtime_observe":
			windowID := int64(0)
			switch v := request["window_id"].(type) {
			case int64:
				windowID = v
			case int:
				windowID = int64(v)
			case float64:
				windowID = int64(v)
			}
			f.windowObserveCalls = append(f.windowObserveCalls, windowID)
			obs, ok := f.windowObs[windowID]
			if !ok {
				return json.Marshal(map[string]any{"ok": false, "errorCode": "action/target_not_found", "error": "Target window was not found."})
			}
			return json.Marshal(map[string]any{"ok": true, "observation": obs})
		default:
			return json.Marshal(map[string]any{"ok": false, "error": "unsupported"})
		}
	}
	t.Cleanup(func() { psEngine = prev })
}

func (f *fakeDesktopEngine) windowByID(id int) map[string]any {
	windows, _ := f.desktop["windows"].([]any)
	for _, item := range windows {
		win, _ := item.(map[string]any)
		if win != nil && win["windowId"] == id {
			return win
		}
	}
	return nil
}

func (f *fakeDesktopEngine) setForeground(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.desktop["windows"].([]any) {
		win := item.(map[string]any)
		win["foreground"] = win["windowId"] == id
		if win["windowId"] == id {
			f.desktop["foregroundWindow"] = win
		}
	}
}

func (f *fakeDesktopEngine) addWindow(win map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	windows := f.desktop["windows"].([]any)
	f.desktop["windows"] = append(windows, win)
}

func startV2WithFakeDesktop(t *testing.T, fake *fakeDesktopEngine) *rtTestHarness {
	t.Helper()
	fake.install(t)
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatalf("v0.2 initialize failed")
	}
	startV2Session(t, h)
	return h
}

func waitActionResults(t *testing.T, h *rtTestHarness, actionID string) map[string]any {
	t.Helper()
	return h.peer.waitNotification(t, "notifications/action.result", func(params map[string]any) bool {
		id, _ := params["actionId"].(string)
		return id == actionID
	})
}

func submitActionLine(t *testing.T, h *rtTestHarness, streamID string, action map[string]any) (string, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(action)
	if err != nil {
		t.Fatalf("marshal action: %v", err)
	}
	appendID := h.send("actions.append", map[string]any{"streamId": streamID, "appendSeq": 0, "delta": string(raw) + "\n"})
	if _, ok := h.peer.waitResult(t, appendID).(map[string]any); !ok {
		t.Fatalf("actions.append failed")
	}
	finishID := h.send("actions.finish", map[string]any{"streamId": streamID, "finalAppendSeq": 0})
	if _, ok := h.peer.waitResult(t, finishID).(map[string]any); !ok {
		t.Fatalf("actions.finish failed")
	}
	actionID := streamID + ":0"
	return actionID, waitActionResults(t, h, actionID)
}

func actionResultErrorCode(params map[string]any) string {
	errObj, _ := params["error"].(map[string]any)
	if errObj == nil {
		return ""
	}
	code, _ := errObj["ocuCode"].(string)
	return code
}

func TestV2DesktopObserveAndAutoClickRebind(t *testing.T) {
	fake := newFakeDesktopEngine()
	h := startV2WithFakeDesktop(t, fake)

	obsID := h.send("observe", map[string]any{"scope": "desktop"})
	obs, ok := h.peer.waitResult(t, obsID).(map[string]any)
	if !ok {
		t.Fatalf("desktop observe result is not an object")
	}
	if obs["scope"] != "desktop" || obs["desktop"] != true {
		t.Fatalf("desktop observe scope fields = %#v", obs)
	}
	vs, _ := obs["virtualScreen"].(map[string]any)
	if vs == nil || vs["width"] != int64(1920) || vs["height"] != int64(1080) {
		t.Fatalf("virtualScreen = %#v", obs["virtualScreen"])
	}
	fg, _ := obs["foregroundWindow"].(map[string]any)
	if fg == nil || fg["windowId"] != int64(100) || fg["processName"] != "notepad" {
		t.Fatalf("foregroundWindow = %#v", obs["foregroundWindow"])
	}
	windows, _ := obs["windows"].([]map[string]any)
	if len(windows) != 3 {
		t.Fatalf("windows = %#v", obs["windows"])
	}
	taskbar, _ := obs["taskbar"].(map[string]any)
	if taskbar == nil || taskbar["present"] != true {
		t.Fatalf("taskbar = %#v", obs["taskbar"])
	}
	elements, _ := obs["elements"].([]map[string]any)
	if len(elements) != 2 || elements[0]["name"] != "Start" || elements[0]["windowId"] != int64(900) {
		t.Fatalf("elements = %#v", obs["elements"])
	}
	text, _ := obs["text"].(string)
	if !strings.Contains(text, "Start") || !strings.Contains(text, "Fixture App") {
		t.Fatalf("desktop observe text = %q", text)
	}
	if raw, err := json.Marshal(obs); err != nil || len(raw) > MaxControlMessageBytes {
		t.Fatalf("desktop observe exceeds budget or marshal failed: len=%d err=%v", len(raw), err)
	}

	// v0.1 must reject the additive scope field.
	h1 := newRTTestHarness(t)
	h1.initAndStart()
	id1 := h1.send("observe", map[string]any{"scope": "desktop"})
	err1 := h1.peer.waitError(t, id1)
	if err1 == nil || err1.OcuCode != "protocol/invalid_params" || err1.Details["field"] != "params.scope" {
		t.Fatalf("v0.1 scope error = %#v", err1)
	}
	// desktop scope cannot be combined with windowId.
	badID := h.send("observe", map[string]any{"scope": "desktop", "windowId": 100})
	badErr := h.peer.waitError(t, badID)
	if badErr == nil || badErr.OcuCode != "protocol/invalid_params" || badErr.Details["field"] != "params.windowId" {
		t.Fatalf("desktop + windowId error = %#v", badErr)
	}

	// Fresh v0.2 session: auto scope without a binding returns the desktop snapshot.
	h2 := startV2WithFakeDesktop(t, fake)
	autoID := h2.send("observe", map[string]any{"scope": "auto"})
	autoObs, ok := h2.peer.waitResult(t, autoID).(map[string]any)
	if !ok {
		t.Fatalf("auto observe result missing")
	}
	snapID, _ := autoObs["snapshotId"].(string)
	if autoObs["scope"] != "desktop" || snapID == "" {
		t.Fatalf("initial auto observe = %#v", autoObs)
	}

	click := map[string]any{
		"type": "click",
		"target": map[string]any{
			"kind": "desktopPoint", "snapshotId": snapID, "x": 20, "y": 1060,
		},
		"params": map[string]any{
			"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": 200,
		},
	}
	actionID, result := submitActionLine(t, h2, "desk1", click)
	if result["actionId"] != actionID || result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("desktop click result = %#v", result)
	}
	if result["boundWindowId"] != int64(200) {
		t.Fatalf("desktop click boundWindowId = %#v", result["boundWindowId"])
	}
	discovery, _ := result["windowDiscovery"].(map[string]any)
	if discovery == nil || discovery["status"] != "window_found" || discovery["windowId"] != int64(200) || discovery["windowFound"] != true {
		t.Fatalf("windowDiscovery = %#v", result["windowDiscovery"])
	}
	fake.mu.Lock()
	if fake.actionCalls != 1 || len(fake.actionRequests) != 1 {
		t.Fatalf("desktop action calls = %d", fake.actionCalls)
	}
	actionReq := fake.actionRequests[0]
	if actionReq["x"] != int64(20) || actionReq["y"] != int64(1060) || actionReq["mouse_button"] != "left" || actionReq["wait_for_window_ms"] != int64(200) {
		t.Fatalf("desktop action request = %#v", actionReq)
	}
	expected, _ := actionReq["expected"].(map[string]any)
	if expected == nil || expected["hit"] == nil {
		t.Fatalf("desktop action expected identity = %#v", expected)
	}
	fake.mu.Unlock()

	// Next auto observation follows the discovered window binding.
	nextID := h2.send("observe", map[string]any{"scope": "auto"})
	nextObs, ok := h2.peer.waitResult(t, nextID).(map[string]any)
	if !ok {
		t.Fatalf("post-click auto observe failed")
	}
	if nextObs["windowId"] != int64(200) || nextObs["scope"] != "window" {
		t.Fatalf("post-click auto observe = %#v", nextObs)
	}
	binding, _ := nextObs["binding"].(map[string]any)
	if binding == nil || binding["windowId"] != int64(200) || binding["source"] != "desktop_discovery" {
		t.Fatalf("post-click binding = %#v", nextObs["binding"])
	}
	nextText, _ := nextObs["text"].(string)
	if !strings.Contains(nextText, "Open") {
		t.Fatalf("post-click window text = %q", nextText)
	}
	fake.mu.Lock()
	lastObserved := fake.windowObserveCalls[len(fake.windowObserveCalls)-1]
	fake.mu.Unlock()
	if lastObserved != 200 {
		t.Fatalf("last window observed = %d, want 200", lastObserved)
	}

	// Bound window disappears; auto observe rebinds to the newly active normal window.
	secondWin := map[string]any{
		"windowId": 300, "pid": 5353, "processName": "second",
		"windowTitle": "Second Window", "windowClass": "FixtureWindow",
		"bounds":  map[string]any{"x": 320, "y": 220, "width": 640, "height": 480},
		"enabled": true, "hosted": false, "foreground": false, "hasTaskbar": false, "shellRole": "window",
	}
	fake.mu.Lock()
	delete(fake.windowObs, 200)
	fake.mu.Unlock()
	fake.addWindow(secondWin)
	fake.setForeground(300)
	rebindID := h2.send("observe", map[string]any{"scope": "auto"})
	rebind, ok := h2.peer.waitResult(t, rebindID).(map[string]any)
	if !ok {
		t.Fatalf("rebind auto observe failed")
	}
	if rebind["windowId"] != int64(300) || rebind["scope"] != "window" {
		t.Fatalf("rebind observation = %#v", rebind)
	}
	rebindBinding, _ := rebind["binding"].(map[string]any)
	if rebindBinding == nil || rebindBinding["windowId"] != int64(300) || rebindBinding["source"] != "desktop_discovery" {
		t.Fatalf("rebind binding = %#v", rebind["binding"])
	}
	rebindText, _ := rebind["text"].(string)
	if !strings.Contains(rebindText, "Continue") {
		t.Fatalf("rebind text = %q", rebindText)
	}
}

func TestV2DesktopClickReusesForegroundWindowBinding(t *testing.T) {
	fake := newFakeDesktopEngine()
	fake.mu.Lock()
	fake.discovery = map[string]any{
		"status": "window_found", "windowFound": true, "windowId": 100, "pid": 4242,
		"processName": "notepad", "windowTitle": "Test Window", "windowClass": "Notepad",
		"bounds": map[string]any{"x": 100, "y": 100, "width": 800, "height": 600},
		"reused": true, "newWindow": false, "foregroundChanged": false,
		"waitedMs": 1, "pollIntervalMs": 150, "previousForegroundWindowId": 100,
	}
	fake.windowObs[100] = fakeWindowObservation(100, 4242, "notepad", "Test Window", "Open")
	fake.mu.Unlock()
	h := startV2WithFakeDesktop(t, fake)
	obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snapID := obs["snapshotId"].(string)

	// Click inside an already-foreground normal window (not the taskbar strip).
	click := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snapID, "x": 50, "y": 300},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": 0},
	}
	_, result := submitActionLine(t, h, "reuse1", click)
	if result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("desktop reuse click result = %#v", result)
	}
	if result["boundWindowId"] != int64(100) {
		t.Fatalf("desktop reuse boundWindowId = %#v", result["boundWindowId"])
	}
	discovery, _ := result["windowDiscovery"].(map[string]any)
	if discovery == nil || discovery["status"] != "window_found" || discovery["windowFound"] != true ||
		discovery["reused"] != true || discovery["newWindow"] != false || discovery["foregroundChanged"] != false ||
		discovery["windowId"] != int64(100) || discovery["pid"] != int64(4242) ||
		discovery["processName"] != "notepad" || discovery["windowClass"] != "Notepad" || discovery["waitedMs"] != int64(1) {
		t.Fatalf("reuse windowDiscovery = %#v", result["windowDiscovery"])
	}
	fake.mu.Lock()
	if fake.actionCalls != 1 || fake.actionRequests[0]["wait_for_window_ms"] != int64(0) {
		t.Fatalf("desktop reuse action request = %#v", fake.actionRequests)
	}
	fake.mu.Unlock()

	nextID := h.send("observe", map[string]any{"scope": "auto"})
	nextObs, ok := h.peer.waitResult(t, nextID).(map[string]any)
	if !ok {
		t.Fatalf("post-reuse auto observe failed")
	}
	if nextObs["windowId"] != int64(100) || nextObs["scope"] != "window" {
		t.Fatalf("post-reuse auto observe = %#v", nextObs)
	}
	binding, _ := nextObs["binding"].(map[string]any)
	if binding == nil || binding["windowId"] != int64(100) || binding["source"] != "desktop_discovery" {
		t.Fatalf("post-reuse binding = %#v", nextObs["binding"])
	}
}

func TestV2DesktopClickValidationAndRefusals(t *testing.T) {
	fake := newFakeDesktopEngine()
	h := startV2WithFakeDesktop(t, fake)
	obsID := h.send("observe", map[string]any{"scope": "desktop"})
	obs := h.peer.waitResult(t, obsID).(map[string]any)
	snapID := obs["snapshotId"].(string)

	// Outside virtual screen -> stale before any injection.
	click := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snapID, "x": 5000, "y": 100},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	_, result := submitActionLine(t, h, "oob", click)
	if result["status"] != "error" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "action/stale_target" {
		t.Fatalf("out-of-bounds click result = %#v", result)
	}
	fake.mu.Lock()
	if fake.actionCalls != 0 {
		t.Fatalf("out-of-bounds click reached dispatch: %d", fake.actionCalls)
	}
	fake.mu.Unlock()

	// Desktop snapshot with a window-scope target is stale.
	h2 := startV2WithFakeDesktop(t, fake)
	obs2 := h2.peer.waitResult(t, h2.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snap2 := obs2["snapshotId"].(string)
	_, result2 := submitActionLine(t, h2, "elemOnDesktop", map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "element", "snapshotId": snap2, "elementIndex": 0},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	})
	if result2["status"] != "error" || result2["delivery"] != "not_started" || actionResultErrorCode(result2) != "action/stale_target" {
		t.Fatalf("element on desktop snapshot result = %#v", result2)
	}

	// Foreground change after the snapshot -> stale_target, no injection.
	h3 := startV2WithFakeDesktop(t, fake)
	obs3 := h3.peer.waitResult(t, h3.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snap3 := obs3["snapshotId"].(string)
	fake.addWindow(map[string]any{
		"windowId": 200, "pid": 5252, "processName": "fixture",
		"windowTitle": "Fixture Opened", "windowClass": "FixtureWindow",
		"bounds":  map[string]any{"x": 300, "y": 200, "width": 640, "height": 480},
		"enabled": true, "hosted": false, "foreground": false, "hasTaskbar": false, "shellRole": "window",
	})
	fake.setForeground(200)
	_, result3 := submitActionLine(t, h3, "fgChanged", map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snap3, "x": 20, "y": 1060},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	})
	if result3["status"] != "error" || result3["delivery"] != "not_started" || actionResultErrorCode(result3) != "action/stale_target" {
		t.Fatalf("foreground-change click result = %#v", result3)
	}
	fake.mu.Lock()
	if fake.actionCalls != 0 {
		t.Fatalf("foreground-change click reached dispatch: %d", fake.actionCalls)
	}
	fake.mu.Unlock()

	// Elevated/UIPI preflight refusal maps to denied/not_started with no dispatch.
	fake.setForeground(100)
	fake.mu.Lock()
	fake.preflightE = map[string]any{
		"ok": false, "phase": "preflight",
		"errorCode": "safety/elevated_target", "error": "The window under the desktop point runs at a higher integrity level.",
	}
	fake.mu.Unlock()
	h4 := startV2WithFakeDesktop(t, fake)
	obs4 := h4.peer.waitResult(t, h4.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snap4 := obs4["snapshotId"].(string)
	_, result4 := submitActionLine(t, h4, "elevated", map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snap4, "x": 20, "y": 1060},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	})
	if result4["status"] != "denied" || result4["delivery"] != "not_started" || actionResultErrorCode(result4) != "safety/elevated_target" {
		t.Fatalf("elevated refusal result = %#v", result4)
	}
	fake.mu.Lock()
	if fake.actionCalls != 0 {
		t.Fatalf("elevated click reached dispatch: %d", fake.actionCalls)
	}
	fake.mu.Unlock()
}

func TestV2DesktopElementClickOwnerValidation(t *testing.T) {
	fake := newFakeDesktopEngine()
	h := startV2WithFakeDesktop(t, fake)
	obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snapID := obs["snapshotId"].(string)
	// Element 0 belongs to the taskbar window 900; fake preflight hit at its
	// center is also window 900, so the click is allowed.
	click := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopElement", "snapshotId": snapID, "elementIndex": 0},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": 100},
	}
	_, result := submitActionLine(t, h, "elemOk", click)
	if result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("desktopElement click result = %#v", result)
	}
	fake.mu.Lock()
	if fake.actionCalls != 1 {
		t.Fatalf("desktopElement action calls = %d, want 1", fake.actionCalls)
	}
	if fake.actionRequests[0]["x"] != int64(25) || fake.actionRequests[0]["y"] != int64(1060) {
		t.Fatalf("desktopElement resolved point = %#v", fake.actionRequests[0])
	}
	fake.mu.Unlock()

	// Element 1 belongs to the desktop shell window 910, while the fake
	// preflight hit at its center is the foreground app window 100 -> stale.
	fake2 := newFakeDesktopEngine()
	h2 := startV2WithFakeDesktop(t, fake2)
	obs2 := h2.peer.waitResult(t, h2.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	click2 := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopElement", "snapshotId": obs2["snapshotId"], "elementIndex": 1},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	_, result2 := submitActionLine(t, h2, "elemMismatch", click2)
	if result2["status"] != "error" || result2["delivery"] != "not_started" || actionResultErrorCode(result2) != "action/stale_target" {
		t.Fatalf("desktopElement owner mismatch result = %#v", result2)
	}
	fake2.mu.Lock()
	if fake2.actionCalls != 0 {
		t.Fatalf("desktopElement owner mismatch reached dispatch: %d", fake2.actionCalls)
	}
	fake2.mu.Unlock()
}

func TestV2DesktopClickProtectedTargetConfirmation(t *testing.T) {
	fake := newFakeDesktopEngine()
	protected := map[string]any{
		"windowId": 500, "pid": 7000, "processName": "1password",
		"windowTitle": "1Password", "windowClass": "1Password",
		"bounds":  map[string]any{"x": 0, "y": 100, "width": 900, "height": 700},
		"enabled": true, "hosted": false, "foreground": true, "hasTaskbar": false, "shellRole": "window",
	}
	fake.mu.Lock()
	fake.desktop["foregroundWindow"] = protected
	fake.desktop["windows"] = append(fake.desktop["windows"].([]any), protected)
	fake.mu.Unlock()

	// No native UI -> denied before injection.
	h := startV2WithFakeDesktop(t, fake)
	obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snapID := obs["snapshotId"].(string)
	click := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snapID, "x": 100, "y": 200},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	_, denied := submitActionLine(t, h, "protNoUI", click)
	if denied["status"] != "denied" || denied["delivery"] != "not_started" || actionResultErrorCode(denied) != "safety/consent_unavailable" {
		t.Fatalf("protected no-UI result = %#v", denied)
	}
	fake.mu.Lock()
	if fake.actionCalls != 0 {
		t.Fatalf("protected click dispatched without UI: %d", fake.actionCalls)
	}
	fake.mu.Unlock()

	// With UI: allow -> second preflight validation then dispatch.
	h2 := startV2WithFakeDesktop(t, fake)
	uiPC, uiConn := h2.addUI()
	obs2 := h2.peer.waitResult(t, h2.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snap2 := obs2["snapshotId"].(string)
	click2 := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snap2, "x": 100, "y": 200},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	// Submit asynchronously because the scheduler awaits consent.
	raw, _ := json.Marshal(click2)
	appendID := h2.send("actions.append", map[string]any{"streamId": "protUI", "appendSeq": 0, "delta": string(raw) + "\n"})
	if _, ok := h2.peer.waitResult(t, appendID).(map[string]any); !ok {
		t.Fatalf("protected append failed")
	}
	consent := waitConsentNotification(t, h2)
	if target, _ := consent["target"].(map[string]any); target == nil || target["app"] != "1password" {
		t.Fatalf("consent target = %#v", consent["target"])
	}
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	confirmParams, _ := confirmFrame["params"].(map[string]any)
	reqID, _ := confirmParams["requestId"].(string)
	if reqID == "" {
		t.Fatalf("consent requestId missing: %#v", confirmFrame)
	}
	finishID := h2.send("actions.finish", map[string]any{"streamId": "protUI", "finalAppendSeq": 0})
	h2.peer.waitResult(t, finishID)
	decParams, _ := json.Marshal(map[string]any{"requestId": reqID, "decision": "allow"})
	h2.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("900"), Params: decParams})
	result := waitActionResults(t, h2, "protUI:0")
	if result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("protected allow result = %#v", result)
	}
	fake.mu.Lock()
	if fake.actionCalls != 1 {
		t.Fatalf("protected allow action calls = %d, want 1", fake.actionCalls)
	}
	if fake.preflightCalls < 3 { // observe preflight + allow revalidation preflight(s)
		t.Fatalf("protected preflight calls = %d", fake.preflightCalls)
	}
	fake.mu.Unlock()
}

func waitConsentNotification(t *testing.T, h *rtTestHarness) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.peer.mu.Lock()
		for _, n := range h.peer.notifications {
			if n.method == "notifications/consent.required" {
				h.peer.mu.Unlock()
				return n.params
			}
		}
		h.peer.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for consent.required")
	return nil
}

func TestV2DesktopObserveBudgetBound(t *testing.T) {
	fake := newFakeDesktopEngine()
	bigElements := make([]any, 0, 160)
	for i := 0; i < 160; i++ {
		bigElements = append(bigElements, map[string]any{
			"index": i, "windowId": 900, "runtimeId": []string{"900", fmt.Sprintf("%d", i)},
			"controlType": "ControlType.Button", "automationId": strings.Repeat("a", 100),
			"nameDigest": "sha256:" + strings.Repeat("b", 64), "name": strings.Repeat("N", 120),
			"actions": []string{"Invoke"},
			"frame":   map[string]any{"x": i, "y": 10, "width": 30, "height": 30},
		})
	}
	bigWindows := make([]any, 0, 40)
	for i := 0; i < 40; i++ {
		bigWindows = append(bigWindows, map[string]any{
			"windowId": 1000 + i, "pid": 8000 + i, "processName": "process" + strings.Repeat("x", 60),
			"windowTitle": strings.Repeat("T", 190), "windowClass": strings.Repeat("C", 100),
			"bounds":  map[string]any{"x": i, "y": i, "width": 300, "height": 200},
			"enabled": true, "hosted": false, "foreground": i == 0, "hasTaskbar": false, "shellRole": "window",
		})
	}
	fake.mu.Lock()
	fake.desktop["windows"] = bigWindows
	fake.desktop["foregroundWindow"] = bigWindows[0]
	fake.desktop["elements"] = bigElements
	fake.mu.Unlock()
	h := startV2WithFakeDesktop(t, fake)
	obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "desktop"})).(map[string]any)
	raw, err := json.Marshal(obs)
	if err != nil {
		t.Fatalf("marshal desktop observe: %v", err)
	}
	if len(raw) > MaxControlMessageBytes {
		t.Fatalf("desktop observe response = %d bytes, exceeds %d", len(raw), MaxControlMessageBytes)
	}
}

func TestDesktopCapabilityHonesty(t *testing.T) {
	t.Setenv("OPEN_COMPUTER_USE_DESKTOP_MOUSE", "")
	caps := buildRuntimeCapabilities(rtCapabilityFacts{observeAvailable: true})
	actions := caps["actions"].(map[string]any)
	global := actions["globalInput"].(map[string]any)
	if global["status"] != "unavailable" || global["reason"] != "global_input_disabled" {
		t.Fatalf("globalInput changed = %#v", global)
	}
	if _, ok := actions["keyboard"]; !ok {
		t.Fatalf("keyboard capability lost: %#v", actions)
	}
	desktop := caps["desktop"].(map[string]any)
	if desktop["status"] != "available" {
		t.Fatalf("desktop capability = %#v", desktop)
	}
	mouse := desktop["mouse"].(map[string]any)
	if mouse["pointerPath"] != "SendInput" || mouse["status"] != "available" ||
		mouse["globalMethodAllowed"] != false || mouse["launchApp"] != false ||
		mouse["hover"] != true || mouse["drag"] != true || mouse["move"] != true ||
		mouse["minMoveSpeedPxPerSec"] != int64(rtproto.MinDesktopPointerSpeedPxPerSec) ||
		mouse["maxMoveSpeedPxPerSec"] != int64(rtproto.MaxDesktopPointerSpeedPxPerSec) ||
		mouse["defaultMoveSpeedPxPerSec"] != int64(rtproto.DefaultDesktopPointerSpeedPxPerSec) ||
		mouse["protectedTargetConfirmation"] != true || mouse["refusesElevatedTarget"] != true ||
		mouse["refusesSecureDesktop"] != true || mouse["requiresUIPICompatibleIntegrity"] != true ||
		mouse["requiresStableForeground"] != true || mouse["requiresHitTestMatch"] != true ||
		mouse["requiresForegroundTarget"] != false {
		t.Fatalf("desktop mouse capability dishonest = %#v", mouse)
	}
	obs := desktop["observation"].(map[string]any)
	if obs["status"] != "available" || obs["passwordValuesWithheld"] != true {
		t.Fatalf("desktop observation capability = %#v", obs)
	}
	scopes, _ := obs["scopes"].([]string)
	if len(scopes) != 3 || scopes[1] != "desktop" {
		t.Fatalf("desktop observation scopes = %#v", obs["scopes"])
	}

	t.Setenv("OPEN_COMPUTER_USE_DESKTOP_MOUSE", "0")
	disabled := buildRuntimeCapabilities(rtCapabilityFacts{observeAvailable: true})
	dm := disabled["desktop"].(map[string]any)
	if dm["status"] == "available" || dm["mouse"].(map[string]any)["status"] != "unavailable" ||
		dm["mouse"].(map[string]any)["reason"] != "desktop_mouse_disabled" {
		t.Fatalf("disabled desktop capability = %#v", dm)
	}

	unavailable := buildRuntimeCapabilities(rtCapabilityFacts{observeAvailable: false})
	du := unavailable["desktop"].(map[string]any)
	if du["status"] != "unavailable" || du["observation"].(map[string]any)["status"] != "unavailable" ||
		du["mouse"].(map[string]any)["status"] != "unavailable" {
		t.Fatalf("unavailable desktop capability = %#v", du)
	}
}

func TestDispatchDesktopMoveAndSpeedRequests(t *testing.T) {
	vs := rtcore.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}
	hit := rtDesktopWindow{WindowID: 100, PID: 42, ProcessName: "notepad", Bounds: vs, Enabled: true}
	snap := &rtSnapshot{id: "snap_1", desktop: &rtDesktopObservation{VirtualScreen: vs}}
	preflight := &rtDesktopPreflight{VirtualScreen: vs, ForegroundWindowID: 100, Hit: hit}
	endpoint := &rtDesktopPreflight{VirtualScreen: vs, ForegroundWindowID: 100, Hit: rtDesktopWindow{WindowID: 200, PID: 43, ProcessName: "notepad", Bounds: rtcore.Rect{X: 200, Y: 200, Width: 300, Height: 200}, Enabled: true}}

	var last map[string]any
	prev := psEngine
	psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
		last = request
		return json.Marshal(map[string]any{"ok": true, "phase": "dispatch", "delivered": "delivered"})
	}
	t.Cleanup(func() { psEngine = prev })

	run := func(actionType string, params map[string]any) map[string]any {
		last = nil
		parsed := rtcore.ParsedAction{Type: actionType, Params: params}
		resp, err := dispatchRealtimeDesktopAction(context.Background(), snap, parsed, preflight, endpoint, 320, 240, 0)
		if err != nil || resp == nil || !resp.OK || resp.Delivered != "delivered" {
			t.Fatalf("%s dispatch = %#v, %v", actionType, resp, err)
		}
		return last
	}

	move := run("move", map[string]any{"method": "auto", "speedPxPerSec": int64(900)})
	if move["action_type"] != "move" || move["speed_px_per_sec"] != int64(900) || move["x"] != int64(320) || move["y"] != int64(240) {
		t.Fatalf("move request = %#v", move)
	}
	if _, has := move["mouse_button"]; has {
		t.Fatalf("move must not carry a mouse button: %#v", move)
	}
	moveDefault := run("move", map[string]any{"method": "auto"})
	if moveDefault["speed_px_per_sec"] != int64(rtcore.DefaultDesktopMoveSpeedPxPerSec) {
		t.Fatalf("move default speed request = %#v", moveDefault)
	}

	click := run("click", map[string]any{"method": "auto", "button": "left", "clickCount": int64(1), "speedPxPerSec": int64(600)})
	if click["speed_px_per_sec"] != int64(600) || click["mouse_button"] != "left" || click["click_count"] != int64(1) {
		t.Fatalf("click speed request = %#v", click)
	}
	hover := run("hover", map[string]any{"method": "auto", "durationMs": int64(300), "speedPxPerSec": int64(700)})
	if hover["speed_px_per_sec"] != int64(700) || hover["duration_ms"] != int64(300) {
		t.Fatalf("hover speed request = %#v", hover)
	}
	hoverNoSpeed := run("hover", map[string]any{"method": "auto", "durationMs": int64(250)})
	if _, has := hoverNoSpeed["speed_px_per_sec"]; has {
		t.Fatalf("hover without speed must not send speed_px_per_sec: %#v", hoverNoSpeed)
	}

	dragSpeed := run("drag", map[string]any{"method": "auto", "button": "left", "toX": int64(400), "toY": int64(300), "speedPxPerSec": int64(500)})
	if dragSpeed["speed_px_per_sec"] != int64(500) || dragSpeed["to_x"] != int64(400) || dragSpeed["to_y"] != int64(300) {
		t.Fatalf("drag speed request = %#v", dragSpeed)
	}
	if _, has := dragSpeed["duration_ms"]; has {
		t.Fatalf("drag with speed must not also send duration_ms: %#v", dragSpeed)
	}
	dragDuration := run("drag", map[string]any{"method": "auto", "button": "left", "toX": int64(400), "toY": int64(300), "durationMs": int64(450)})
	if dragDuration["duration_ms"] != int64(450) {
		t.Fatalf("drag duration request = %#v", dragDuration)
	}
	if _, has := dragDuration["speed_px_per_sec"]; has {
		t.Fatalf("drag duration request must not send speed_px_per_sec: %#v", dragDuration)
	}
}
