//go:build windows

package runtimecmd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func initV2AndStartSession(t *testing.T, h *rtTestHarness) {
	t.Helper()
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatalf("v0.2 initialize result is not an object")
	}
	startV2Session(t, h)
}

func startV2MediaForTest(t *testing.T, h *rtTestHarness) (*pipeConn, *captureConn, *fakeHelper) {
	t.Helper()
	uiPC, uiConn := h.addUI()
	h.server.webrtc = &recordingWebRTCAdapter{}
	var helper *fakeHelper
	prevStart := realtimeStartHelper
	realtimeStartHelper = func(opts helperipc.Options) (rtHelper, error) {
		helper = &fakeHelper{opts: opts}
		return helper, nil
	}
	t.Cleanup(func() { realtimeStartHelper = prevStart })

	startID := h.send("media.start", map[string]any{
		"commandId": "m1",
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	consentFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.captureConsent"
	})
	params, _ := consentFrame["params"].(map[string]any)
	requestID, _ := params["requestId"].(string)
	if requestID == "" {
		t.Fatalf("captureConsent missing requestId: %#v", consentFrame)
	}
	decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	if err != nil {
		t.Fatal(err)
	}
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("950"), Params: decParams})
	uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 950
	})
	res, _ := h.peer.waitResult(t, startID).(map[string]any)
	if res["state"] != "streaming" {
		t.Fatalf("media.start state = %#v, want streaming", res["state"])
	}
	waitUntilRT(t, 3*time.Second, "initial v0.2 CaptureStart", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		return helper.startCalls >= 1 && helper.captureStarted
	})
	return uiPC, uiConn, helper
}

func TestV02MediaStartPassesEffectiveConfigToHelper(t *testing.T) {
	// Configure before media.start: the stored effective config must be passed
	// to helper CaptureStart and surfaced in media.state/result.
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	cfgID := h.send("media.configure", map[string]any{"scalePercent": 50, "maxFps": 5})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); applied {
		t.Fatalf("inactive media.configure reported appliedToCapture=true: %#v", cfgRes)
	}

	_, _, helper := startV2MediaForTest(t, h)
	helper.mu.Lock()
	opts := helper.lastStartOptions
	helper.mu.Unlock()
	if helperInt(opts["scalePercent"]) != 50 || helperInt(opts["maxFps"]) != 5 {
		t.Fatalf("v0.2 CaptureStart options = %#v, want scalePercent=50 maxFps=5", opts)
	}

	stateID := h.send("media.state", map[string]any{})
	state, _ := h.peer.waitResult(t, stateID).(map[string]any)
	actual, ok := state["actual"].(map[string]any)
	if !ok {
		t.Fatalf("media.state actual missing: %#v", state)
	}
	if actual["scalePercent"] != int64(50) || actual["maxFps"] != int64(5) || actual["width"] != int64(960) || actual["height"] != int64(540) {
		t.Fatalf("media.state actual = %#v", actual)
	}
	requested, ok := state["requested"].(map[string]any)
	if !ok || requested["scalePercent"] != int64(50) || requested["maxFps"] != int64(5) {
		t.Fatalf("media.state requested = %#v", state["requested"])
	}
}

func TestV01MediaStartOptionsUnchanged(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	_, _, helper, _ := startRealtimeMediaForTest(t, h)
	helper.mu.Lock()
	opts := helper.lastStartOptions
	helper.mu.Unlock()
	if len(opts) != 0 {
		t.Fatalf("v0.1 CaptureStart options = %#v, want empty legacy options", opts)
	}
}

func TestV02MediaConfigureAppliesMaxFpsLive(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	cfgID := h.send("media.configure", map[string]any{"maxFps": 5})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); !applied {
		t.Fatalf("appliedToCapture = %v, want true: %#v", cfgRes["appliedToCapture"], cfgRes)
	}
	if cfgRes["state"] != "configured" {
		t.Fatalf("state = %v, want configured", cfgRes["state"])
	}
	limitations, _ := cfgRes["limitations"].([]string)
	if len(limitations) != 0 {
		t.Fatalf("unexpected limitations: %#v", limitations)
	}
	actual, _ := cfgRes["actual"].(map[string]any)
	if actual["maxFps"] != int64(5) {
		t.Fatalf("actual maxFps = %#v, want 5", actual)
	}
	helper.mu.Lock()
	configureCalls := len(helper.configureCalls)
	var lastCall helperipc.CaptureConfigureOptions
	if configureCalls > 0 {
		lastCall = helper.configureCalls[configureCalls-1]
	}
	startCalls := helper.startCalls
	helper.mu.Unlock()
	if configureCalls != 1 {
		t.Fatalf("helper CaptureConfigure calls = %d, want 1", configureCalls)
	}
	if lastCall.MaxFps == nil || *lastCall.MaxFps != 5 || lastCall.ScalePercent != nil {
		t.Fatalf("CaptureConfigure options = %#v", lastCall)
	}
	if startCalls != 1 {
		t.Fatalf("maxFps-only configure restarted capture unexpectedly: startCalls=%d", startCalls)
	}

	stateID := h.send("media.state", map[string]any{})
	state, _ := h.peer.waitResult(t, stateID).(map[string]any)
	stateActual, _ := state["actual"].(map[string]any)
	if stateActual["maxFps"] != int64(5) {
		t.Fatalf("media.state actual maxFps = %#v, want 5", stateActual)
	}
}

func TestV02MediaConfigureScaleChangeRestartsCapture(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	cfgID := h.send("media.configure", map[string]any{"scalePercent": 50, "maxFps": 10})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); !applied {
		t.Fatalf("appliedToCapture = %v, want true after restart: %#v", cfgRes["appliedToCapture"], cfgRes)
	}
	if cfgRes["state"] != "configured" {
		t.Fatalf("state = %v, want configured", cfgRes["state"])
	}
	actual, _ := cfgRes["actual"].(map[string]any)
	if actual["scalePercent"] != int64(50) || actual["maxFps"] != int64(10) || actual["width"] != int64(960) || actual["height"] != int64(540) {
		t.Fatalf("actual after scale restart = %#v", actual)
	}

	helper.mu.Lock()
	startCalls := helper.startCalls
	stopCalls := helper.stopCalls
	lastStart := helper.lastStartOptions
	helper.mu.Unlock()
	if startCalls != 2 || stopCalls != 1 {
		t.Fatalf("scale change restart counts: startCalls=%d stopCalls=%d, want 2/1", startCalls, stopCalls)
	}
	if helperInt(lastStart["scalePercent"]) != 50 || helperInt(lastStart["maxFps"]) != 10 {
		t.Fatalf("restart CaptureStart options = %#v, want scalePercent=50 maxFps=10", lastStart)
	}

	// A subsequent scale change to the same value is a no-op (no restart).
	sameID := h.send("media.configure", map[string]any{"scalePercent": 50, "maxFps": 10})
	sameRes, ok := h.peer.waitResult(t, sameID).(map[string]any)
	if !ok {
		t.Fatalf("same-value media.configure result is not an object")
	}
	if applied, _ := sameRes["appliedToCapture"].(bool); !applied {
		t.Fatalf("same-value appliedToCapture = %v, want true", sameRes["appliedToCapture"])
	}
	helper.mu.Lock()
	if helper.startCalls != 2 {
		helper.mu.Unlock()
		t.Fatalf("same-value media.configure restarted capture: startCalls=%d", helper.startCalls)
	}
	helper.mu.Unlock()
}

func TestV02MediaConfigureHelperFailureIsHonest(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)
	helper.mu.Lock()
	helper.configureErr = &helperipc.HelperError{
		OcuCode:   helperipc.CodeHelperUnavailable,
		Message:   "helper gone",
		Retryable: true,
	}
	helper.mu.Unlock()

	cfgID := h.send("media.configure", map[string]any{"maxFps": 5})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); applied {
		t.Fatalf("helper failure reported appliedToCapture=true: %#v", cfgRes)
	}
	if cfgRes["state"] != "degraded" {
		t.Fatalf("state = %v, want degraded", cfgRes["state"])
	}
	limitations, _ := cfgRes["limitations"].([]string)
	if len(limitations) == 0 || limitations[0] != "media_configure_helper_apply_failed" {
		t.Fatalf("limitations = %#v", limitations)
	}
	if _, ok := cfgRes["error"].(map[string]any); !ok {
		t.Fatalf("missing error object: %#v", cfgRes)
	}
	stateID := h.send("media.state", map[string]any{})
	state, _ := h.peer.waitResult(t, stateID).(map[string]any)
	if state["state"] != "degraded" {
		t.Fatalf("media.state after helper failure = %#v, want degraded", state["state"])
	}
}

func TestV02MediaConfigureUnsupportedHelperReportsDegraded(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)
	helper.mu.Lock()
	helper.configureErr = &helperipc.HelperError{
		OcuCode:   helperipc.CodeHelperUnsupported,
		Message:   "unsupported command",
		Retryable: false,
	}
	helper.mu.Unlock()

	cfgID := h.send("media.configure", map[string]any{"maxFps": 5})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); applied {
		t.Fatalf("unsupported helper reported appliedToCapture=true: %#v", cfgRes)
	}
	limitations, _ := cfgRes["limitations"].([]string)
	if len(limitations) == 0 || limitations[0] != "helper_configure_unsupported" {
		t.Fatalf("limitations = %#v", limitations)
	}
	// Helper is still alive, so the media session stays streaming at old values.
	stateID := h.send("media.state", map[string]any{})
	state, _ := h.peer.waitResult(t, stateID).(map[string]any)
	if state["state"] != "streaming" {
		t.Fatalf("media.state = %#v, want streaming after unsupported configure", state["state"])
	}
}

func TestV02ConfigPersistsAcrossConfirmPauseResume(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	cfgID := h.send("media.configure", map[string]any{"scalePercent": 50, "maxFps": 5})
	if _, ok := h.peer.waitResult(t, cfgID).(map[string]any); !ok {
		t.Fatalf("media.configure result is not an object")
	}
	rt := h.server.rt
	// Simulate confirmation-driven capture pause and resume.
	rt.pauseCaptureForConfirm()
	helper.mu.Lock()
	helper.configureErr = nil
	helper.mu.Unlock()

	rt.mu.Lock()
	if !rt.capturePausedForConfirm {
		rt.mu.Unlock()
		t.Fatalf("capturePausedForConfirm was not set by pauseCaptureForConfirm")
	}
	rt.releaseConfirmCaptureLocked()
	rt.mu.Unlock()

	waitUntilRT(t, 3*time.Second, "CaptureStart after confirmation resume", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		return helper.startCalls >= 2
	})
	helper.mu.Lock()
	lastStart := helper.lastStartOptions
	helper.mu.Unlock()
	if helperInt(lastStart["scalePercent"]) != 50 || helperInt(lastStart["maxFps"]) != 5 {
		t.Fatalf("resume CaptureStart options = %#v, want scalePercent=50 maxFps=5", lastStart)
	}
}
