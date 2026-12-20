//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func cancelObserveWindowJSON(windowID int64) json.RawMessage {
	return json.RawMessage(`{"ok":true,"observation":{"windowId":` + strconv.FormatInt(windowID, 10) + `,"pid":4242,"windowTitle":"Cancel Test","processName":"notepad","windowClass":"Notepad","windowBounds":{"x":0,"y":0,"width":800,"height":600},"elements":[{"index":0,"runtimeId":["42","7"],"controlType":"ControlType.Button","automationId":"ok","nameDigest":"sha256:x","frame":{"x":10,"y":20,"width":80,"height":32}}],"focusedSummary":"Button","selectedText":""}}`)
}

func cancelObserveDesktopJSON(t *testing.T) json.RawMessage {
	t.Helper()
	fake := newFakeDesktopEngine()
	raw, err := json.Marshal(map[string]any{"ok": true, "desktop": fake.desktop})
	if err != nil {
		t.Fatalf("marshal desktop observation: %v", err)
	}
	return raw
}

func notifyRequestCancelled(t *testing.T, h *rtTestHarness, wireID string) {
	t.Helper()
	var requestID any = wireID
	if n, err := strconv.Atoi(wireID); err == nil {
		requestID = n
	}
	h.notify("notifications/cancelled", map[string]any{"requestId": requestID})
}

func peerOutcomePresent(h *rtTestHarness, id string) (bool, bool) {
	h.peer.mu.Lock()
	defer h.peer.mu.Unlock()
	_, hasResult := h.peer.results[id]
	_, hasError := h.peer.errors[id]
	return hasResult, hasError
}

func waitObserveClean(t *testing.T, h *rtTestHarness) {
	t.Helper()
	rt := h.server.rt
	if rt == nil {
		t.Fatalf("session is not active")
	}
	waitUntilRT(t, 3*time.Second, "observe goroutine completion", func() bool {
		if !rt.observeMu.TryLock() {
			return false
		}
		rt.observeMu.Unlock()
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return len(rt.requestCancels) == 0
	})
}

func waitUIRequestClosed(t *testing.T, uiConn *captureConn, requestID string) map[string]any {
	t.Helper()
	return uiConn.waitFor(t, func(obj map[string]any) bool {
		if obj["method"] != "ui.requestClosed" {
			return false
		}
		params, _ := obj["params"].(map[string]any)
		return params != nil && params["requestId"] == requestID
	})
}

func newV2CancelHarness(t *testing.T) *rtTestHarness {
	t.Helper()
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatalf("v0.2 initialize result missing")
	}
	startV2Session(t, h)
	return h
}

func TestObserveInFlightCancelSuppressesResponse(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()

	started := make(chan struct{})
	var startedOnce sync.Once
	var mu sync.Mutex
	windowCalls := 0
	prev := psEngine
	psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
		mu.Lock()
		windowCalls++
		call := windowCalls
		mu.Unlock()
		if call == 1 {
			startedOnce.Do(func() { close(started) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return cancelObserveWindowJSON(100), nil
	}
	t.Cleanup(func() { psEngine = prev })

	obsID := h.send("observe", map[string]any{"windowId": 100})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("observe did not reach the PS engine")
	}

	// While observe is in flight the connection read loop must stay
	// responsive for other requests.
	stateID := h.send("session.state", map[string]any{})
	state := h.peer.waitResult(t, stateID).(map[string]any)
	if state["phase"] != "attached" || state["media"] != "stopped" {
		t.Fatalf("unexpected session.state during observe: %#v", state)
	}

	notifyRequestCancelled(t, h, obsID)
	waitObserveClean(t, h)

	if hasRes, hasErr := peerOutcomePresent(h, obsID); hasRes || hasErr {
		t.Fatalf("cancelled observe produced a response: result=%v error=%v", hasRes, hasErr)
	}
	rt := h.server.rt
	rt.mu.Lock()
	snapshotNil := rt.snapshot == nil
	obsRevision := rt.observationRevision
	nextSeq := rt.nextSnapshotSeq
	rt.mu.Unlock()
	if !snapshotNil || obsRevision != 0 || nextSeq != 0 {
		t.Fatalf("cancelled observe mutated session state: snapshotNil=%v obsRevision=%d nextSeq=%d", snapshotNil, obsRevision, nextSeq)
	}

	followUp := h.observe(100)
	if followUp["snapshotId"] != "snap_1" || followUp["observationRevision"].(int64) != 1 {
		t.Fatalf("follow-up observe after cancel = %#v", followUp)
	}
	mu.Lock()
	calls := windowCalls
	mu.Unlock()
	if calls != 2 {
		t.Fatalf("PS observe calls = %d, want 2", calls)
	}
}

func TestObserveQueuedAndPreDispatchCancel(t *testing.T) {
	t.Run("queued_while_observe_mu_held", func(t *testing.T) {
		h := newRTTestHarness(t)
		h.initAndStart()

		started := make(chan struct{})
		release := make(chan struct{})
		var startOnce sync.Once
		var mu sync.Mutex
		windowCalls := 0
		prev := psEngine
		psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
			mu.Lock()
			windowCalls++
			call := windowCalls
			mu.Unlock()
			if call == 1 {
				startOnce.Do(func() { close(started) })
				select {
				case <-release:
					return cancelObserveWindowJSON(100), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return cancelObserveWindowJSON(100), nil
		}
		t.Cleanup(func() { psEngine = prev })

		firstID := h.send("observe", map[string]any{"windowId": 100})
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("first observe did not reach the PS engine")
		}
		secondID := h.send("observe", map[string]any{"windowId": 100})
		// Let the second runObserve goroutine block on observeMu before
		// cancelling it; either way its beginRequest context is cancelled.
		time.Sleep(20 * time.Millisecond)
		notifyRequestCancelled(t, h, secondID)
		close(release)

		first := h.peer.waitResult(t, firstID).(map[string]any)
		if first["snapshotId"] != "snap_1" {
			t.Fatalf("first observe result = %#v", first)
		}
		// A follow-up observe queues behind the cancelled second request and
		// proves no backend call was made for the cancelled request.
		third := h.observe(100)
		if third["snapshotId"] != "snap_2" {
			t.Fatalf("third observe result = %#v", third)
		}
		waitObserveClean(t, h)
		if hasRes, hasErr := peerOutcomePresent(h, secondID); hasRes || hasErr {
			t.Fatalf("queued cancelled observe produced a response: result=%v error=%v", hasRes, hasErr)
		}
		mu.Lock()
		calls := windowCalls
		mu.Unlock()
		if calls != 2 {
			t.Fatalf("PS observe calls = %d, want 2 (first + third only)", calls)
		}
	})

	t.Run("cancelled_key_before_run", func(t *testing.T) {
		h := newRTTestHarness(t)
		h.initAndStart()

		var mu sync.Mutex
		calls := 0
		prev := psEngine
		psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			return cancelObserveWindowJSON(100), nil
		}
		t.Cleanup(func() { psEngine = prev })

		nextID := h.nextID + 1
		h.notify("notifications/cancelled", map[string]any{"requestId": nextID})
		obsID := h.send("observe", map[string]any{"windowId": 100})
		if obsID != strconv.Itoa(nextID) {
			t.Fatalf("predicted request id %d, got %s", nextID, obsID)
		}
		waitObserveClean(t, h)
		if hasRes, hasErr := peerOutcomePresent(h, obsID); hasRes || hasErr {
			t.Fatalf("pre-cancelled observe produced a response: result=%v error=%v", hasRes, hasErr)
		}
		mu.Lock()
		gotCalls := calls
		mu.Unlock()
		if gotCalls != 0 {
			t.Fatalf("pre-cancelled observe called the PS engine %d times", gotCalls)
		}
	})
}

func TestObserveDesktopAndAutoCancel(t *testing.T) {
	t.Run("auto_bound_window_fetch_no_desktop_fallback", func(t *testing.T) {
		h := newV2CancelHarness(t)
		rt := h.server.rt
		rt.mu.Lock()
		rt.boundWindowID = 100
		rt.bindingSource = "explicit"
		rt.mu.Unlock()

		started := make(chan struct{})
		var startOnce sync.Once
		var mu sync.Mutex
		windowCalls, desktopCalls := 0, 0
		prev := psEngine
		psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
			tool, _ := request["tool"].(string)
			switch tool {
			case "realtime_observe":
				mu.Lock()
				windowCalls++
				mu.Unlock()
				startOnce.Do(func() { close(started) })
				<-ctx.Done()
				return nil, ctx.Err()
			case "realtime_desktop_observe":
				mu.Lock()
				desktopCalls++
				mu.Unlock()
				return cancelObserveDesktopJSON(t), nil
			default:
				return json.RawMessage(`{"ok":false,"error":"unsupported"}`), nil
			}
		}
		t.Cleanup(func() { psEngine = prev })

		obsID := h.send("observe", map[string]any{"scope": "auto"})
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("auto observe did not reach the PS engine")
		}
		notifyRequestCancelled(t, h, obsID)
		waitObserveClean(t, h)

		if hasRes, hasErr := peerOutcomePresent(h, obsID); hasRes || hasErr {
			t.Fatalf("cancelled auto observe produced a response: result=%v error=%v", hasRes, hasErr)
		}
		mu.Lock()
		gotWindow, gotDesktop := windowCalls, desktopCalls
		mu.Unlock()
		if gotWindow != 1 || gotDesktop != 0 {
			t.Fatalf("auto observe PS calls: window=%d desktop=%d, want 1/0", gotWindow, gotDesktop)
		}
		rt.mu.Lock()
		snapshotNil := rt.snapshot == nil
		obsRevision := rt.observationRevision
		nextSeq := rt.nextSnapshotSeq
		boundWindowID := rt.boundWindowID
		bindingSource := rt.bindingSource
		prevScope := rt.prevScope
		hasPrevDesktop := rt.hasPrevDesktop
		rt.mu.Unlock()
		if !snapshotNil || obsRevision != 0 || nextSeq != 0 {
			t.Fatalf("cancelled auto observe mutated snapshot state: snapshotNil=%v obsRevision=%d nextSeq=%d", snapshotNil, obsRevision, nextSeq)
		}
		if boundWindowID != 100 || bindingSource != "explicit" || prevScope != "" || hasPrevDesktop {
			t.Fatalf("cancelled auto observe mutated binding/scope state: bound=%d source=%q prevScope=%q hasPrevDesktop=%v",
				boundWindowID, bindingSource, prevScope, hasPrevDesktop)
		}
	})

	t.Run("desktop_scope_fetch_uses_cancellable_ctx", func(t *testing.T) {
		h := newV2CancelHarness(t)
		started := make(chan struct{})
		var startOnce sync.Once
		var mu sync.Mutex
		desktopCalls := 0
		prev := psEngine
		psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
			tool, _ := request["tool"].(string)
			if tool != "realtime_desktop_observe" {
				return json.RawMessage(`{"ok":false,"error":"unsupported"}`), nil
			}
			mu.Lock()
			desktopCalls++
			mu.Unlock()
			startOnce.Do(func() { close(started) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
		t.Cleanup(func() { psEngine = prev })

		obsID := h.send("observe", map[string]any{"scope": "desktop"})
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("desktop observe did not reach the PS engine")
		}
		notifyRequestCancelled(t, h, obsID)
		waitObserveClean(t, h)
		if hasRes, hasErr := peerOutcomePresent(h, obsID); hasRes || hasErr {
			t.Fatalf("cancelled desktop observe produced a response: result=%v error=%v", hasRes, hasErr)
		}
		mu.Lock()
		gotDesktop := desktopCalls
		mu.Unlock()
		if gotDesktop != 1 {
			t.Fatalf("desktop observe PS calls = %d, want 1", gotDesktop)
		}
		rt := h.server.rt
		rt.mu.Lock()
		snapshotNil := rt.snapshot == nil
		obsRevision := rt.observationRevision
		nextSeq := rt.nextSnapshotSeq
		rt.mu.Unlock()
		if !snapshotNil || obsRevision != 0 || nextSeq != 0 {
			t.Fatalf("cancelled desktop observe mutated state: snapshotNil=%v obsRevision=%d nextSeq=%d", snapshotNil, obsRevision, nextSeq)
		}
	})
}

func TestUIRequestClosedOnActionCancelV2(t *testing.T) {
	h := newV2CancelHarness(t)
	uiPC, uiConn := h.addUI()
	prepareProtectedClick(t, h, uiPC, uiConn, "ac1")
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	confirmParams := confirmFrame["params"].(map[string]any)
	requestID, _ := confirmParams["requestId"].(string)
	if requestID == "" {
		t.Fatalf("ui.confirm missing requestId: %#v", confirmFrame)
	}

	cancelID := h.send("actions.cancel", map[string]any{"commandId": "cancel-1", "streamId": "ac1"})
	cancelRes := h.peer.waitResult(t, cancelID).(map[string]any)
	if cancelRes["inFlightActionId"] != "ac1:0" {
		t.Fatalf("actions.cancel result = %#v", cancelRes)
	}
	actRes := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["actionId"] == "ac1:0"
	})
	if actRes["status"] != "cancelled" || actRes["delivery"] != "not_started" {
		t.Fatalf("action result after cancel = %#v", actRes)
	}

	closedFrame := waitUIRequestClosed(t, uiConn, requestID)
	closedParams := closedFrame["params"].(map[string]any)
	if closedParams["reason"] != "cancelled" {
		t.Fatalf("ui.requestClosed reason = %#v, want cancelled", closedParams["reason"])
	}

	decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	if err != nil {
		t.Fatal(err)
	}
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("4101"), Params: decParams})
	errFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 4101
	})
	errObj, _ := errFrame["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("late ui decision unexpectedly succeeded: %#v", errFrame)
	}
	errData, _ := errObj["data"].(map[string]any)
	if errData == nil || errData["ocuCode"] != "safety/consent_stale" {
		t.Fatalf("late ui decision error = %#v, want safety/consent_stale", errFrame)
	}
}

func TestUIRequestClosedV2Reasons(t *testing.T) {
	t.Run("media_stop_cancelled", func(t *testing.T) {
		h := newV2CancelHarness(t)
		_, uiConn := h.addUI()
		startID := h.send("media.start", map[string]any{
			"commandId": "m1",
			"scope":     map[string]any{"kind": "primaryMonitor"},
		})
		consentFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.captureConsent"
		})
		requestID, _ := consentFrame["params"].(map[string]any)["requestId"].(string)
		if requestID == "" {
			t.Fatalf("ui.captureConsent missing requestId: %#v", consentFrame)
		}

		stopID := h.send("media.stop", map[string]any{"commandId": "stop-1"})
		stopRes := h.peer.waitResult(t, stopID).(map[string]any)
		if stopRes["state"] != "stopped" {
			t.Fatalf("media.stop result = %#v", stopRes)
		}
		closedFrame := waitUIRequestClosed(t, uiConn, requestID)
		if reason := closedFrame["params"].(map[string]any)["reason"]; reason != "cancelled" {
			t.Fatalf("media.stop ui.requestClosed reason = %#v, want cancelled", reason)
		}
		startErr := h.peer.waitError(t, startID)
		if startErr.OcuCode != "media/denied" || startErr.Details["reason"] != "cancelled" {
			t.Fatalf("media.start after stop error = %#v", startErr)
		}
	})

	t.Run("timeout_expired", func(t *testing.T) {
		h := newV2CancelHarness(t)
		uiPC, uiConn := h.addUI()
		startID := h.send("media.start", map[string]any{
			"commandId": "m1",
			"scope":     map[string]any{"kind": "primaryMonitor"},
		})
		consentFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.captureConsent"
		})
		requestID, _ := consentFrame["params"].(map[string]any)["requestId"].(string)
		if requestID == "" {
			t.Fatalf("ui.captureConsent missing requestId: %#v", consentFrame)
		}

		rt := h.server.rt
		rt.mu.Lock()
		req := rt.pendingUI[requestID]
		if req == nil {
			rt.mu.Unlock()
			t.Fatalf("pending UI request %s missing", requestID)
		}
		req.expiresAt = time.Now().Add(-time.Second)
		rt.mu.Unlock()

		decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
		if err != nil {
			t.Fatal(err)
		}
		h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("4201"), Params: decParams})
		decFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			id, _ := obj["id"].(float64)
			return id == 4201
		})
		errData, _ := decFrame["error"].(map[string]any)["data"].(map[string]any)
		if errData == nil || errData["ocuCode"] != "safety/consent_stale" {
			t.Fatalf("expired ui decision result = %#v", decFrame)
		}

		closedFrame := waitUIRequestClosed(t, uiConn, requestID)
		if reason := closedFrame["params"].(map[string]any)["reason"]; reason != "expired" {
			t.Fatalf("timeout ui.requestClosed reason = %#v, want expired", reason)
		}
		startErr := h.peer.waitError(t, startID)
		if startErr.OcuCode != "media/denied" || startErr.Details["reason"] != "timeout" {
			t.Fatalf("media.start after timeout error = %#v", startErr)
		}
	})

	t.Run("session_stop_session_ended", func(t *testing.T) {
		h := newV2CancelHarness(t)
		_, uiConn := h.addUI()
		h.send("media.start", map[string]any{
			"commandId": "m1",
			"scope":     map[string]any{"kind": "primaryMonitor"},
		})
		consentFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.captureConsent"
		})
		requestID, _ := consentFrame["params"].(map[string]any)["requestId"].(string)
		if requestID == "" {
			t.Fatalf("ui.captureConsent missing requestId: %#v", consentFrame)
		}

		stopID := h.send("session.stop", map[string]any{"commandId": "stop-1", "reason": "done"})
		stopRes := h.peer.waitResult(t, stopID).(map[string]any)
		if stopRes["phase"] != "ended" {
			t.Fatalf("session.stop result = %#v", stopRes)
		}
		closedFrame := waitUIRequestClosed(t, uiConn, requestID)
		if reason := closedFrame["params"].(map[string]any)["reason"]; reason != "session_ended" {
			t.Fatalf("session.stop ui.requestClosed reason = %#v, want session_ended", reason)
		}
	})

	t.Run("turn_ended", func(t *testing.T) {
		h := newV2CancelHarness(t)
		uiPC, uiConn := h.addUI()
		prepareProtectedClick(t, h, uiPC, uiConn, "te1")
		confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.confirm"
		})
		requestID, _ := confirmFrame["params"].(map[string]any)["requestId"].(string)
		if requestID == "" {
			t.Fatalf("ui.confirm missing requestId: %#v", confirmFrame)
		}
		h.notify("notifications/turn-ended", map[string]any{})
		closedFrame := waitUIRequestClosed(t, uiConn, requestID)
		if reason := closedFrame["params"].(map[string]any)["reason"]; reason != "turn_ended" {
			t.Fatalf("turn-ended ui.requestClosed reason = %#v, want turn_ended", reason)
		}
		actRes := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
			return p["actionId"] == "te1:0"
		})
		if actRes["status"] != "cancelled" || actRes["delivery"] != "not_started" {
			t.Fatalf("action result after turn end = %#v", actRes)
		}
	})

	t.Run("explicit_ui_decision_no_close_event", func(t *testing.T) {
		h := newV2CancelHarness(t)
		uiPC, uiConn := h.addUI()
		prepareProtectedClick(t, h, uiPC, uiConn, "dn1")
		confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.confirm"
		})
		requestID, _ := confirmFrame["params"].(map[string]any)["requestId"].(string)
		if requestID == "" {
			t.Fatalf("ui.confirm missing requestId: %#v", confirmFrame)
		}
		decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
		if err != nil {
			t.Fatal(err)
		}
		h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("4301"), Params: decParams})
		decFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
			id, _ := obj["id"].(float64)
			return id == 4301
		})
		if decFrame["error"] != nil {
			t.Fatalf("allow decision failed: %#v", decFrame)
		}
		actRes := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
			return p["actionId"] == "dn1:0"
		})
		if actRes["status"] != "ok" {
			t.Fatalf("allowed action result = %#v", actRes)
		}
		time.Sleep(50 * time.Millisecond)
		for _, line := range uiConn.lines() {
			if line["method"] == "ui.requestClosed" {
				t.Fatalf("explicit UI decision emitted ui.requestClosed: %#v", line)
			}
		}
	})
}

func TestUIRequestClosedGatedV01(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	_, uiConn := h.addUI()

	startID := h.send("media.start", map[string]any{
		"commandId": "m1",
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	consentFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.captureConsent"
	})
	if requestID, _ := consentFrame["params"].(map[string]any)["requestId"].(string); requestID == "" {
		t.Fatalf("ui.captureConsent missing requestId: %#v", consentFrame)
	}
	stopID := h.send("media.stop", map[string]any{"commandId": "stop-1"})
	stopRes := h.peer.waitResult(t, stopID).(map[string]any)
	if stopRes["state"] != "stopped" {
		t.Fatalf("media.stop result = %#v", stopRes)
	}
	startErr := h.peer.waitError(t, startID)
	if startErr.OcuCode != "media/denied" {
		t.Fatalf("media.start after stop error = %#v", startErr)
	}
	time.Sleep(50 * time.Millisecond)
	for _, line := range uiConn.lines() {
		if line["method"] == "ui.requestClosed" {
			t.Fatalf("v0.1 session emitted ui.requestClosed: %#v", line)
		}
	}
}
