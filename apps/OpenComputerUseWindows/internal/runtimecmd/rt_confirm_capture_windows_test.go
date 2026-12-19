//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
)

type recordingWebRTCAdapter struct {
	mu      sync.Mutex
	samples [][]byte
	pts     []uint64
}

func (r *recordingWebRTCAdapter) CreateOffer(string) (WebRTCOffer, error) {
	return WebRTCOffer{}, nil
}

func (r *recordingWebRTCAdapter) AddICECandidate(string, WebRTCICECandidate) error {
	return nil
}

func (r *recordingWebRTCAdapter) Close(string) error {
	return nil
}

func (r *recordingWebRTCAdapter) WriteVideoSample(annexB []byte, ptsUs uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.samples = append(r.samples, append([]byte(nil), annexB...))
	r.pts = append(r.pts, ptsUs)
	return nil
}

func (r *recordingWebRTCAdapter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.samples)
}

func waitUntilRT(t *testing.T, timeout time.Duration, label string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", label)
}

func sendFakeSample(helper *fakeHelper, frameSeq uint64, ptsUs uint64) {
	helper.mu.Lock()
	onSample := helper.opts.OnSample
	helper.mu.Unlock()
	if onSample == nil {
		return
	}
	onSample(helperipc.Sample{
		FrameSeq:      frameSeq,
		PtsUs:         ptsUs,
		Width:         1920,
		Height:        1080,
		IsKeyframe:    true,
		SizeBytes:     6,
		DroppedFrames: 0,
		AnnexB:        []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88},
	})
}

func startRealtimeMediaForTest(t *testing.T, h *rtTestHarness) (*pipeConn, *captureConn, *fakeHelper, *recordingWebRTCAdapter) {
	t.Helper()
	uiPC, uiConn := h.addUI()
	rec := &recordingWebRTCAdapter{}
	h.server.webrtc = rec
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
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("900"), Params: decParams})
	uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 900
	})
	res, _ := h.peer.waitResult(t, startID).(map[string]any)
	if res["state"] != "streaming" {
		t.Fatalf("media.start state = %#v, want streaming", res["state"])
	}
	waitUntilRT(t, 3*time.Second, "initial CaptureStart", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		return helper.startCalls >= 1 && helper.captureStarted
	})
	return uiPC, uiConn, helper, rec
}

func prepareProtectedClick(t *testing.T, h *rtTestHarness, uiPC *pipeConn, uiConn *captureConn, streamID string) string {
	t.Helper()
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	obs := h.observe(100)
	snapID, _ := obs["snapshotId"].(string)
	if snapID == "" {
		t.Fatalf("observe returned no snapshotId: %#v", obs)
	}
	rt := h.server.rt
	rt.mu.Lock()
	rt.protectedTargets = []rtProtectedTarget{{ProcessName: "notepad"}}
	rt.mu.Unlock()
	line := fmt.Sprintf(
		`{"type":"click","target":{"kind":"element","snapshotId":%q,"elementIndex":0},"params":{"method":"auto","button":"left","clickCount":1}}`+"\n",
		snapID,
	)
	appendID := h.send("actions.append", map[string]any{
		"streamId":  streamID,
		"appendSeq": 0,
		"delta":     line,
	})
	h.peer.waitResult(t, appendID)
	return snapID
}

func TestRealtimeConfirmPausesAndResumesCapture(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	uiPC, uiConn, helper, rec := startRealtimeMediaForTest(t, h)

	sendFakeSample(helper, 1, 1000)
	waitUntilRT(t, 2*time.Second, "initial video sample", func() bool { return rec.count() == 1 })

	prepareProtectedClick(t, h, uiPC, uiConn, "c1")
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	helper.mu.Lock()
	stopCalls := helper.stopCalls
	helper.mu.Unlock()
	if stopCalls != 1 {
		t.Fatalf("CaptureStop must complete before ui.confirm: stopCalls=%d", stopCalls)
	}

	stateID := h.send("session.state", map[string]any{})
	stateRes, _ := h.peer.waitResult(t, stateID).(map[string]any)
	if stateRes["phase"] != "awaiting_consent" || stateRes["media"] != "streaming" {
		t.Fatalf("state during confirm = phase %#v media %#v", stateRes["phase"], stateRes["media"])
	}

	// While the dialog is pending, helper samples must not reach the WebRTC track.
	sendFakeSample(helper, 2, 2000)
	time.Sleep(60 * time.Millisecond)
	if got := rec.count(); got != 1 {
		t.Fatalf("sample during confirm reached WebRTC: got %d writes, want 1", got)
	}

	params, _ := confirmFrame["params"].(map[string]any)
	requestID, _ := params["requestId"].(string)
	decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	if err != nil {
		t.Fatal(err)
	}
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("901"), Params: decParams})
	uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 901
	})
	actRes := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["actionId"] == "c1:0"
	})
	if actRes["status"] != "ok" || actRes["delivery"] != "delivered" {
		t.Fatalf("action result after allow = %#v", actRes)
	}

	waitUntilRT(t, 3*time.Second, "CaptureStart after confirmation", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		return helper.startCalls >= 2
	})
	sendFakeSample(helper, 3, 3000)
	waitUntilRT(t, 2*time.Second, "video sample after resume", func() bool { return rec.count() == 2 })
}

func TestRealtimeConfirmDenyResumesCapture(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	uiPC, uiConn, helper, rec := startRealtimeMediaForTest(t, h)

	prepareProtectedClick(t, h, uiPC, uiConn, "d1")
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	params, _ := confirmFrame["params"].(map[string]any)
	requestID, _ := params["requestId"].(string)
	decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "deny"})
	if err != nil {
		t.Fatal(err)
	}
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("911"), Params: decParams})
	actRes := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["actionId"] == "d1:0"
	})
	if actRes["status"] != "denied" || actRes["delivery"] != "not_started" {
		t.Fatalf("action result after deny = %#v", actRes)
	}
	errObj, _ := actRes["error"].(map[string]any)
	if errObj["ocuCode"] != "safety/consent_denied" {
		t.Fatalf("deny error = %#v", errObj)
	}

	waitUntilRT(t, 3*time.Second, "CaptureStart after denied confirmation", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		return helper.startCalls >= 2
	})
	sendFakeSample(helper, 2, 2000)
	waitUntilRT(t, 2*time.Second, "video sample after denied resume", func() bool { return rec.count() == 1 })
}

func TestRealtimeConfirmMediaStopPreventsRestart(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	uiPC, uiConn, helper, _ := startRealtimeMediaForTest(t, h)

	prepareProtectedClick(t, h, uiPC, uiConn, "s1")
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	helper.mu.Lock()
	stopCalls := helper.stopCalls
	helper.mu.Unlock()
	if stopCalls != 1 {
		t.Fatalf("stopCalls before media.stop = %d, want 1", stopCalls)
	}

	stopID := h.send("media.stop", map[string]any{"commandId": "stop-confirm"})
	stopRes, _ := h.peer.waitResult(t, stopID).(map[string]any)
	if stopRes["state"] != "stopped" {
		t.Fatalf("media.stop state = %#v", stopRes["state"])
	}

	params, _ := confirmFrame["params"].(map[string]any)
	requestID, _ := params["requestId"].(string)
	decParams, err := json.Marshal(map[string]any{"requestId": requestID, "decision": "deny"})
	if err != nil {
		t.Fatal(err)
	}
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("921"), Params: decParams})
	h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["actionId"] == "s1:0"
	})
	time.Sleep(120 * time.Millisecond)
	helper.mu.Lock()
	startCalls := helper.startCalls
	helper.mu.Unlock()
	if startCalls != 1 {
		t.Fatalf("capture restarted after media.stop: startCalls=%d, want 1", startCalls)
	}
	stateID := h.send("media.state", map[string]any{})
	stateRes, _ := h.peer.waitResult(t, stateID).(map[string]any)
	if stateRes["state"] != "stopped" {
		t.Fatalf("media.state after stop = %#v", stateRes["state"])
	}
}
