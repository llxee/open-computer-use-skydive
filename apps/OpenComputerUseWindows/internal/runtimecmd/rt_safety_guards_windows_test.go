//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func sendUISetSafetyGuardsRequest(t *testing.T, pc *pipeConn, id string, params map[string]any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal ui.setSafetyGuards request: %v", err)
	}
	pc.handleUIRequest(WireFrame{
		HasID:  true,
		ID:     json.RawMessage(id),
		Method: "ui.setSafetyGuards",
		Params: raw,
	})
}

func expectUISetSafetyGuardsResult(t *testing.T, conn *captureConn, id string, enabled, applied bool) map[string]any {
	t.Helper()
	frame := waitUIFrameByID(t, conn, id)
	if code := uiFrameOcuCode(frame); code != "" {
		t.Fatalf("ui.setSafetyGuards %s returned error %s: %#v", id, code, frame)
	}
	res, ok := frame["result"].(map[string]any)
	if !ok {
		t.Fatalf("ui.setSafetyGuards %s result is not an object: %#v", id, frame)
	}
	if res["ok"] != true || fmt.Sprint(res["version"]) != "1" {
		t.Fatalf("ui.setSafetyGuards %s envelope = %#v", id, res)
	}
	gotEnabled, ok := res["enabled"].(bool)
	if !ok || gotEnabled != enabled {
		t.Fatalf("ui.setSafetyGuards %s enabled = %#v, want %v", id, res["enabled"], enabled)
	}
	gotApplied, ok := res["applied"].(bool)
	if !ok || gotApplied != applied {
		t.Fatalf("ui.setSafetyGuards %s applied = %#v, want %v", id, res["applied"], applied)
	}
	if len(res) != 4 {
		t.Fatalf("ui.setSafetyGuards %s result fields = %#v, want closed 4 fields", id, res)
	}
	return res
}

func TestSafetyGuardsPolicyEnvAndSessionInheritance(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	if !newPipeServer("v", "t", nil).safetyGuardsEnabled() {
		t.Fatalf("default newPipeServer must keep safety guards enabled")
	}
	if !newRTSession(nil, "ses", 1, rtproto.SpecVersionV2, nil, nil, "", nil).safetyGuardsEnabled() {
		t.Fatalf("default session without server must keep safety guards enabled")
	}
	for _, value := range []string{"", "1", "true", "yes", "on", "enabled"} {
		t.Setenv("OCU_SAFETY_GUARDS", value)
		if !newPipeServer("v", "t", nil).safetyGuardsEnabled() {
			t.Fatalf("OCU_SAFETY_GUARDS=%q disabled guards, want enabled", value)
		}
	}
	for _, value := range []string{"0", "false", "FALSE", "no", "off", " Off ", "disabled"} {
		t.Setenv("OCU_SAFETY_GUARDS", value)
		server := newPipeServer("v", "t", nil)
		if server.safetyGuardsEnabled() {
			t.Fatalf("OCU_SAFETY_GUARDS=%q kept server guards enabled", value)
		}
		session := newRTSession(server, "ses", 1, rtproto.SpecVersionV2, nil, nil, "", nil)
		if session.safetyGuardsEnabled() {
			t.Fatalf("OCU_SAFETY_GUARDS=%q kept session guards enabled", value)
		}
		noServer := newRTSession(nil, "ses", 1, rtproto.SpecVersionV2, nil, nil, "", nil)
		if noServer.safetyGuardsEnabled() {
			t.Fatalf("OCU_SAFETY_GUARDS=%q kept serverless session guards enabled", value)
		}
	}

	// A session inherits the server switch (not a later env mutation).
	t.Setenv("OCU_SAFETY_GUARDS", "")
	server := newPipeServer("v", "t", nil)
	server.safetyGuardsDisabled.Store(true)
	session := newRTSession(server, "ses", 1, rtproto.SpecVersionV2, nil, nil, "", nil)
	if session.safetyGuardsEnabled() {
		t.Fatalf("session did not inherit server's disabled safety guards")
	}
	var nilServer *pipeServer
	if !nilServer.safetyGuardsEnabled() {
		t.Fatalf("nil server must report guards enabled")
	}
	var nilSession *rtSession
	if !nilSession.safetyGuardsEnabled() {
		t.Fatalf("nil session must report guards enabled")
	}
}

func TestUISetSafetyGuardsToggleAndActiveSession(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	uiPC, uiConn := h.addUI()

	if !h.server.safetyGuardsEnabled() || !h.server.rt.safetyGuardsEnabled() {
		t.Fatalf("default server/session guards must be enabled")
	}

	// Disabling applies once to server + active session.
	sendUISetSafetyGuardsRequest(t, uiPC, "960", map[string]any{"version": 1, "enabled": false})
	expectUISetSafetyGuardsResult(t, uiConn, "960", false, true)
	if h.server.safetyGuardsEnabled() || h.server.rt.safetyGuardsEnabled() {
		t.Fatalf("server/session guards stayed enabled after disable")
	}
	// A newly created session inherits the current server switch.
	if next := newRTSession(h.server, "ses_next", 2, rtproto.SpecVersionV2, nil, nil, "", nil); next.safetyGuardsEnabled() {
		t.Fatalf("new session did not inherit disabled server switch")
	}

	// Repeating the same value is an idempotent no-op.
	sendUISetSafetyGuardsRequest(t, uiPC, "961", map[string]any{"version": 1, "enabled": false})
	expectUISetSafetyGuardsResult(t, uiConn, "961", false, false)

	// Explicitly enabling turns guards back on for server + active session.
	sendUISetSafetyGuardsRequest(t, uiPC, "962", map[string]any{"version": 1, "enabled": true})
	expectUISetSafetyGuardsResult(t, uiConn, "962", true, true)
	if !h.server.safetyGuardsEnabled() || !h.server.rt.safetyGuardsEnabled() {
		t.Fatalf("server/session guards stayed disabled after enable")
	}
}

func TestUISetSafetyGuardsValidationRoleAndLegacy(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	h := newRTTestHarness(t)
	uiPC, uiConn := h.addUI()

	invalid := []struct {
		name   string
		params map[string]any
	}{
		{"missing version", map[string]any{"enabled": false}},
		{"version 2", map[string]any{"version": 2, "enabled": false}},
		{"version 0", map[string]any{"version": 0, "enabled": false}},
		{"version string", map[string]any{"version": "1", "enabled": false}},
		{"version null", map[string]any{"version": nil, "enabled": false}},
		{"version fraction", map[string]any{"version": 1.5, "enabled": false}},
		{"missing enabled", map[string]any{"version": 1}},
		{"enabled null", map[string]any{"version": 1, "enabled": nil}},
		{"enabled number", map[string]any{"version": 1, "enabled": 1}},
		{"enabled string", map[string]any{"version": 1, "enabled": "false"}},
		{"unknown field", map[string]any{"version": 1, "enabled": false, "extra": true}},
	}
	for i, tc := range invalid {
		id := fmt.Sprintf("97%02d", i)
		sendUISetSafetyGuardsRequest(t, uiPC, id, tc.params)
		frame := waitUIFrameByID(t, uiConn, id)
		if code := uiFrameOcuCode(frame); code != "protocol/invalid_params" {
			t.Fatalf("invalid %s error = %q (%#v), want protocol/invalid_params", tc.name, code, frame)
		}
		if _, hasResult := frame["result"]; hasResult {
			t.Fatalf("invalid %s error frame carried result: %#v", tc.name, frame)
		}
		if !h.server.safetyGuardsEnabled() {
			t.Fatalf("invalid %s changed server guards", tc.name)
		}
	}

	// Controller role rejects the UI RPC as unsupported.
	hV2 := newRTTestHarness(t)
	initV2AndStartSession(t, hV2)
	v2ID := hV2.send("ui.setSafetyGuards", map[string]any{"version": 1, "enabled": false})
	if rtErr := hV2.peer.waitError(t, v2ID); rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.2 controller ui.setSafetyGuards error = %#v, want protocol/unsupported_method", rtErr)
	}
	if !hV2.server.safetyGuardsEnabled() || !hV2.server.rt.safetyGuardsEnabled() {
		t.Fatalf("controller request changed v0.2 server/session guards")
	}

	// v0.1 sessions reject the additive v0.2 setting from UI and controller.
	hV1 := newRTTestHarness(t)
	hV1.initAndStart()
	uiV1PC, uiV1Conn := hV1.addUI()
	sendUISetSafetyGuardsRequest(t, uiV1PC, "980", map[string]any{"version": 1, "enabled": false})
	frameV1 := waitUIFrameByID(t, uiV1Conn, "980")
	if code := uiFrameOcuCode(frameV1); code != "protocol/unsupported_method" {
		t.Fatalf("v0.1 UI ui.setSafetyGuards error = %q (%#v), want protocol/unsupported_method", code, frameV1)
	}
	if !hV1.server.safetyGuardsEnabled() || !hV1.server.rt.safetyGuardsEnabled() {
		t.Fatalf("v0.1 UI request changed server/session guards")
	}
	v1ID := hV1.send("ui.setSafetyGuards", map[string]any{"version": 1, "enabled": false})
	if rtErr := hV1.peer.waitError(t, v1ID); rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.1 controller ui.setSafetyGuards error = %#v, want protocol/unsupported_method", rtErr)
	}

	// A UI RPC without an active session is accepted and stored on the server.
	hIdle := newRTTestHarness(t)
	uiIdlePC, uiIdleConn := hIdle.addUI()
	sendUISetSafetyGuardsRequest(t, uiIdlePC, "990", map[string]any{"version": 1, "enabled": false})
	expectUISetSafetyGuardsResult(t, uiIdleConn, "990", false, true)
	if hIdle.server.safetyGuardsEnabled() {
		t.Fatalf("idle server did not store disabled guards")
	}
}

func disableSafetyGuardsForTest(h *rtTestHarness) {
	h.server.safetyGuardsDisabled.Store(true)
	if h.server.rt != nil {
		h.server.rt.safetyGuardsDisabled.Store(true)
	}
}

func TestSafetyGuardsOffCaptureConsentAutoGrantsWithoutUI(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	disableSafetyGuardsForTest(h)

	uiPC, uiConn := h.addUI()
	// Also verify the UI RPC path toggles the active session.
	sendUISetSafetyGuardsRequest(t, uiPC, "995", map[string]any{"version": 1, "enabled": false})
	expectUISetSafetyGuardsResult(t, uiConn, "995", false, false)

	var helper *fakeHelper
	prevStart := realtimeStartHelper
	realtimeStartHelper = func(opts helperipc.Options) (rtHelper, error) {
		helper = &fakeHelper{opts: opts}
		return helper, nil
	}
	t.Cleanup(func() { realtimeStartHelper = prevStart })

	startID := h.send("media.start", map[string]any{
		"commandId": "sg-m1",
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	res, ok := h.peer.waitResult(t, startID).(map[string]any)
	if !ok {
		t.Fatalf("media.start result is not an object")
	}
	if res["state"] != "streaming" {
		t.Fatalf("media.start state = %#v, want streaming", res["state"])
	}
	waitUntilRT(t, 3*time.Second, "safety-off CaptureStart", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		return helper.startCalls >= 1 && helper.captureStarted
	})
	for _, frame := range uiConn.lines() {
		if frame["method"] == "ui.captureConsent" {
			t.Fatalf("capture consent was requested with safety guards off: %#v", frame)
		}
	}
	h.server.rt.mu.Lock()
	grant := h.server.rt.grant
	h.server.rt.mu.Unlock()
	if grant == nil || grant.scopeKind != "primaryMonitor" {
		t.Fatalf("capture grant = %#v, want auto primaryMonitor grant", grant)
	}
}

func TestSafetyGuardsOffFocusedBypassesProtectedAndRiskyConfirmation(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")

	t.Run("protected target without UI dispatches", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		fake.mutate(func(desktop map[string]any) {
			fg := fake.foreground(desktop)
			fg["processName"] = "1password"
			fg["windowTitle"] = "1Password"
			fg["windowClass"] = "1Password"
		})
		snapID := observeFocusedDesktop(t, h)
		guardBefore := fake.guardCount()
		desktopObsBefore := fake.desktopObserveCount()
		disableSafetyGuardsForTest(h)

		_, result := submitActionLine(t, h, "sg-f1", focusedTypeAction(snapID, "secret"))
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("protected focused safety-off result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 1 {
			t.Fatalf("protected focused safety-off PS calls = preflight %d dispatch %d, want 0/1", pre, dispatch)
		}
		if fake.guardCount() != guardBefore || fake.desktopObserveCount() != desktopObsBefore {
			t.Fatalf("protected focused safety-off ran a fresh observation: guard %d->%d desktopObserve %d->%d",
				guardBefore, fake.guardCount(), desktopObsBefore, fake.desktopObserveCount())
		}
		if h.server.rt.safetyGuardsEnabled() {
			t.Fatalf("guards unexpectedly enabled")
		}
	})

	t.Run("risky chord without UI dispatches", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		guardBefore := fake.guardCount()
		desktopObsBefore := fake.desktopObserveCount()
		disableSafetyGuardsForTest(h)

		_, result := submitActionLine(t, h, "sg-f2", focusedPressAction(snapID, "ctrl+w"))
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("risky chord safety-off result = %#v", result)
		}
		if pre, dispatch := fake.counts(); pre != 0 || dispatch != 1 {
			t.Fatalf("risky chord safety-off PS calls = preflight %d dispatch %d, want 0/1", pre, dispatch)
		}
		if fake.guardCount() != guardBefore || fake.desktopObserveCount() != desktopObsBefore {
			t.Fatalf("risky chord safety-off ran a fresh observation: guard %d->%d desktopObserve %d->%d",
				guardBefore, fake.guardCount(), desktopObsBefore, fake.desktopObserveCount())
		}
	})

	t.Run("foreground and focus drift bypassed with disable flag", func(t *testing.T) {
		h, fake := startFocusedInputHarness(t, true)
		snapID := observeFocusedDesktop(t, h)
		fake.mutate(func(desktop map[string]any) {
			fg := fake.foreground(desktop)
			fg["windowId"] = 200
			fg["processName"] = "other"
			fg["windowClass"] = "Other"
		})
		fake.setDesktopFocus("999", "2")
		guardBefore := fake.guardCount()
		desktopObsBefore := fake.desktopObserveCount()
		disableSafetyGuardsForTest(h)

		_, result := submitActionLine(t, h, "sg-f3", focusedPressAction(snapID, "enter"))
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("focused drift safety-off result = %#v", result)
		}
		fake.mu.Lock()
		preflightReqs := append([]map[string]any(nil), fake.preflightRequests...)
		dispatchReqs := append([]map[string]any(nil), fake.dispatchRequests...)
		fake.mu.Unlock()
		if len(preflightReqs) != 0 {
			t.Fatalf("focused preflight requests = %#v, want none when guards are off", preflightReqs)
		}
		if len(dispatchReqs) != 1 || dispatchReqs[0]["disable_safety_guards"] != true {
			t.Fatalf("focused dispatch requests = %#v, want one with disable_safety_guards", dispatchReqs)
		}
		if fake.guardCount() != guardBefore || fake.desktopObserveCount() != desktopObsBefore {
			t.Fatalf("focused drift safety-off ran a fresh observation: guard %d->%d desktopObserve %d->%d",
				guardBefore, fake.guardCount(), desktopObsBefore, fake.desktopObserveCount())
		}
	})
}

func TestSafetyGuardsOffFocusedStillDeniedWhenEnabled(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	h, fake := startFocusedInputHarness(t, true)
	snapID := observeFocusedDesktop(t, h)
	_, result := submitActionLine(t, h, "sg-f-default", focusedPressAction(snapID, "ctrl+w"))
	if result["status"] != "denied" || result["delivery"] != "not_started" || actionResultErrorCode(result) != "safety/consent_unavailable" {
		t.Fatalf("default guarded risky chord result = %#v", result)
	}
	if pre, dispatch := fake.counts(); pre != 1 || dispatch != 0 {
		t.Fatalf("default guarded PS calls = preflight %d dispatch %d, want 1/0", pre, dispatch)
	}
}

func TestSafetyGuardsOffDesktopBypassesStaleAndProtectedValidation(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	fake := newFakeDesktopEngine()
	h := startV2WithFakeDesktop(t, fake)
	obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snapID := obs["snapshotId"].(string)

	// Change foreground after snapshot (normally action/stale_target).
	fake.addWindow(map[string]any{
		"windowId": 200, "pid": 5252, "processName": "fixture",
		"windowTitle": "Fixture Opened", "windowClass": "FixtureWindow",
		"bounds":  map[string]any{"x": 300, "y": 200, "width": 640, "height": 480},
		"enabled": true, "hosted": false, "foreground": false, "hasTaskbar": false, "shellRole": "window",
	})
	fake.setForeground(200)
	fake.mu.Lock()
	desktopObsBefore := fake.desktopObserveCalls
	preflightBefore := fake.preflightCalls
	actionBefore := fake.actionCalls
	fake.mu.Unlock()
	disableSafetyGuardsForTest(h)

	click := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snapID, "x": 20, "y": 1060},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	_, result := submitActionLine(t, h, "sg-d1", click)
	if result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("desktop stale safety-off result = %#v", result)
	}
	fake.mu.Lock()
	if fake.actionCalls != actionBefore+1 || len(fake.actionRequests) != actionBefore+1 {
		fake.mu.Unlock()
		t.Fatalf("desktop action calls = %d, want %d", fake.actionCalls, actionBefore+1)
	}
	if fake.desktopObserveCalls != desktopObsBefore || fake.preflightCalls != preflightBefore {
		fake.mu.Unlock()
		t.Fatalf("desktop safety-off ran observation/preflight: observe %d->%d preflight %d->%d",
			desktopObsBefore, fake.desktopObserveCalls, preflightBefore, fake.preflightCalls)
	}
	req := fake.actionRequests[len(fake.actionRequests)-1]
	fake.mu.Unlock()
	if req["disable_safety_guards"] != true {
		t.Fatalf("desktop action request missing disable_safety_guards: %#v", req)
	}
	expected, _ := req["expected"].(map[string]any)
	if expected == nil || expected["disable_safety_guards"] != true {
		t.Fatalf("desktop expected missing disable_safety_guards: %#v", expected)
	}

	// Protected desktop target (password manager process) with no UI would be
	// denied when guards are enabled; with guards off it dispatches directly.
	fake2 := newFakeDesktopEngine()
	fake2.mu.Lock()
	fg := fake2.desktop["foregroundWindow"].(map[string]any)
	fg["processName"] = "1password"
	fg["windowTitle"] = "1Password"
	fg["windowClass"] = "1Password"
	fake2.mu.Unlock()
	h2 := startV2WithFakeDesktop(t, fake2)
	obs2 := h2.peer.waitResult(t, h2.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
	snap2 := obs2["snapshotId"].(string)
	fake2.mu.Lock()
	desktopObs2Before := fake2.desktopObserveCalls
	preflight2Before := fake2.preflightCalls
	action2Before := fake2.actionCalls
	fake2.mu.Unlock()
	disableSafetyGuardsForTest(h2)
	_, result2 := submitActionLine(t, h2, "sg-d2", map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": snap2, "x": 20, "y": 1060},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	})
	if result2["status"] != "ok" || result2["delivery"] != "delivered" {
		t.Fatalf("protected desktop safety-off result = %#v", result2)
	}
	fake2.mu.Lock()
	calls := fake2.actionCalls
	obs2After := fake2.desktopObserveCalls
	preflight2After := fake2.preflightCalls
	fake2.mu.Unlock()
	if calls != action2Before+1 {
		t.Fatalf("protected desktop action calls = %d, want %d", calls, action2Before+1)
	}
	if obs2After != desktopObs2Before || preflight2After != preflight2Before {
		t.Fatalf("protected desktop safety-off ran observation/preflight: observe %d->%d preflight %d->%d",
			desktopObs2Before, obs2After, preflight2Before, preflight2After)
	}
}

func TestSafetyGuardsOffWindowActionBypassesStaleAndPasswordRefusal(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	fake := newFakeObsState()
	fake.install(t)
	h := newRTTestHarness(t)
	h.initAndStart()
	obs := h.observe(100)
	snapID, _ := obs["snapshotId"].(string)
	// Change the observed element after the snapshot; normally validation
	// fails with action/stale_target. Guards off must still dispatch.
	fake.set(func(f *fakeObsState) {
		el := f.elements[0]
		el["automationId"] = "changed"
		el["frame"] = map[string]any{"x": 999, "y": 999, "width": 10, "height": 10}
	})
	fake.mu.Lock()
	obsBefore := fake.observeCalls
	actionBefore := fake.actionCalls
	fake.mu.Unlock()
	disableSafetyGuardsForTest(h)
	action := map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "element", "snapshotId": snapID, "elementIndex": 0},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	_, result := submitActionLine(t, h, "sg-w1", action)
	if result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("window safety-off result = %#v", result)
	}
	fake.mu.Lock()
	calls := fake.actionCalls
	obsAfter := fake.observeCalls
	fake.mu.Unlock()
	if calls != actionBefore+1 {
		t.Fatalf("window action calls = %d, want %d", calls, actionBefore+1)
	}
	if obsAfter != obsBefore {
		t.Fatalf("window safety-off ran fresh observation: observe %d->%d", obsBefore, obsAfter)
	}
}

func TestSafetyGuardsOffWindowDispatchIncludesFlag(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	fake := newFakeObsState()
	fake.install(t)
	h := newRTTestHarness(t)
	h.initAndStart()
	obs := h.observe(100)
	snapID, _ := obs["snapshotId"].(string)
	fake.mu.Lock()
	obsBefore := fake.observeCalls
	actionBefore := fake.actionCalls
	fake.mu.Unlock()
	disableSafetyGuardsForTest(h)
	_, result := submitActionLine(t, h, "sg-w2", map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "element", "snapshotId": snapID, "elementIndex": 0},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	})
	if result["status"] != "ok" || result["delivery"] != "delivered" {
		t.Fatalf("window dispatch safety-off result = %#v", result)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.actionCalls != actionBefore+1 {
		t.Fatalf("window action calls = %d, want %d", fake.actionCalls, actionBefore+1)
	}
	if fake.observeCalls != obsBefore {
		t.Fatalf("window safety-off ran fresh observation: observe %d->%d", obsBefore, fake.observeCalls)
	}
	if len(fake.actionReqs) == 0 {
		t.Fatalf("no window action request captured")
	}
	if fake.actionReqs[len(fake.actionReqs)-1]["disable_safety_guards"] != true {
		t.Fatalf("window action request missing disable_safety_guards: %#v", fake.actionReqs)
	}
}

func TestSafetyGuardsOffDesktopDragAndElementSkipObservationAndPreflight(t *testing.T) {
	t.Setenv("OCU_SAFETY_GUARDS", "")
	t.Run("drag skips endpoint preflight", func(t *testing.T) {
		fake := newFakeDesktopEngine()
		h := startV2WithFakeDesktop(t, fake)
		obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
		snapID := obs["snapshotId"].(string)
		fake.mu.Lock()
		obsBefore, preBefore, actBefore := fake.desktopObserveCalls, fake.preflightCalls, fake.actionCalls
		fake.mu.Unlock()
		disableSafetyGuardsForTest(h)
		_, result := submitActionLine(t, h, "sg-drag", map[string]any{
			"type":   "drag",
			"target": map[string]any{"kind": "desktopPoint", "snapshotId": snapID, "x": 20, "y": 1060},
			"params": map[string]any{"method": "auto", "button": "left", "toX": 200, "toY": 300, "durationMs": 100},
		})
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("desktop drag safety-off result = %#v", result)
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.actionCalls != actBefore+1 {
			t.Fatalf("desktop drag action calls = %d, want %d", fake.actionCalls, actBefore+1)
		}
		if fake.desktopObserveCalls != obsBefore || fake.preflightCalls != preBefore {
			t.Fatalf("desktop drag safety-off ran observation/preflight: observe %d->%d preflight %d->%d",
				obsBefore, fake.desktopObserveCalls, preBefore, fake.preflightCalls)
		}
		req := fake.actionRequests[len(fake.actionRequests)-1]
		if req["disable_safety_guards"] != true || req["to_x"] != int64(200) || req["to_y"] != int64(300) {
			t.Fatalf("desktop drag request = %#v", req)
		}
		expected, _ := req["expected"].(map[string]any)
		if expected == nil || expected["disable_safety_guards"] != true {
			t.Fatalf("desktop drag expected = %#v", expected)
		}
		endpoint, _ := req["expected_endpoint"].(map[string]any)
		if endpoint == nil || endpoint["disable_safety_guards"] != true {
			t.Fatalf("desktop drag expected_endpoint = %#v", endpoint)
		}
	})

	t.Run("element uses snapshot center without fresh observation", func(t *testing.T) {
		fake := newFakeDesktopEngine()
		h := startV2WithFakeDesktop(t, fake)
		obs := h.peer.waitResult(t, h.send("observe", map[string]any{"scope": "auto"})).(map[string]any)
		snapID := obs["snapshotId"].(string)
		fake.mu.Lock()
		obsBefore, preBefore, actBefore := fake.desktopObserveCalls, fake.preflightCalls, fake.actionCalls
		fake.mu.Unlock()
		disableSafetyGuardsForTest(h)
		_, result := submitActionLine(t, h, "sg-delem", map[string]any{
			"type":   "click",
			"target": map[string]any{"kind": "desktopElement", "snapshotId": snapID, "elementIndex": 1},
			"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1},
		})
		if result["status"] != "ok" || result["delivery"] != "delivered" {
			t.Fatalf("desktop element safety-off result = %#v", result)
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.actionCalls != actBefore+1 {
			t.Fatalf("desktop element action calls = %d, want %d", fake.actionCalls, actBefore+1)
		}
		if fake.desktopObserveCalls != obsBefore || fake.preflightCalls != preBefore {
			t.Fatalf("desktop element safety-off ran observation/preflight: observe %d->%d preflight %d->%d",
				obsBefore, fake.desktopObserveCalls, preBefore, fake.preflightCalls)
		}
		req := fake.actionRequests[len(fake.actionRequests)-1]
		if req["x"] != int64(85) || req["y"] != int64(85) || req["disable_safety_guards"] != true {
			t.Fatalf("desktop element request = %#v", req)
		}
	})
}
