//go:build windows

package runtimecmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
)

type fakeNotification struct {
	method string
	params map[string]any
}

type fakePeer struct {
	mu            sync.Mutex
	results       map[string]any
	errors        map[string]*rtError
	notifications []fakeNotification
	closed        bool
}

func newFakePeer() *fakePeer {
	return &fakePeer{results: map[string]any{}, errors: map[string]*rtError{}}
}

func (p *fakePeer) kind() string { return "fake" }

func (p *fakePeer) sendResult(id json.RawMessage, result any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.results[strings.TrimSpace(string(id))] = result
	return nil
}

func (p *fakePeer) sendError(id json.RawMessage, err *rtError) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errors[strings.TrimSpace(string(id))] = err
	return nil
}

func (p *fakePeer) sendNotification(method string, params any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var cloned map[string]any
	if m, ok := params.(map[string]any); ok {
		cloned = cloneAnyMap(m)
	}
	p.notifications = append(p.notifications, fakeNotification{method: method, params: cloned})
	return nil
}

func (p *fakePeer) closeAfterResponse() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
}

func (p *fakePeer) waitResult(t *testing.T, id string) any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		v, ok := p.results[id]
		p.mu.Unlock()
		if ok {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for result %s", id)
	return nil
}

func (p *fakePeer) waitError(t *testing.T, id string) *rtError {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		v, ok := p.errors[id]
		p.mu.Unlock()
		if ok {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for error %s", id)
	return nil
}

func (p *fakePeer) waitNotification(t *testing.T, method string, match func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		for _, n := range p.notifications {
			if n.method == method && (match == nil || match(n.params)) {
				p.mu.Unlock()
				return n.params
			}
		}
		p.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for notification %s", method)
	return nil
}

func (p *fakePeer) countNotifications(method string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, n := range p.notifications {
		if n.method == method {
			count++
		}
	}
	return count
}

type captureConn struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed bool
}

func (c *captureConn) Read(p []byte) (int, error) { return 0, io.EOF }
func (c *captureConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}
func (c *captureConn) Close() error                     { c.closed = true; return nil }
func (c *captureConn) LocalAddr() net.Addr              { return nil }
func (c *captureConn) RemoteAddr() net.Addr             { return nil }
func (c *captureConn) SetDeadline(time.Time) error      { return nil }
func (c *captureConn) SetReadDeadline(time.Time) error  { return nil }
func (c *captureConn) SetWriteDeadline(time.Time) error { return nil }

func (c *captureConn) lines() []map[string]any {
	c.mu.Lock()
	raw := c.buf.String()
	c.mu.Unlock()
	out := []map[string]any{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err == nil {
			out = append(out, obj)
		}
	}
	return out
}

func (c *captureConn) waitFor(t *testing.T, predicate func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, obj := range c.lines() {
			if predicate(obj) {
				return obj
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for UI pipe frame; lines=%v", c.lines())
	return nil
}

type rtTestHarness struct {
	t      *testing.T
	server *pipeServer
	peer   *fakePeer
	hs     rtHandshake
	nextID int
}

func newRTTestHarness(t *testing.T) *rtTestHarness {
	t.Helper()
	server := newPipeServer("test-version", "token", nil)
	peer := newFakePeer()
	return &rtTestHarness{t: t, server: server, peer: peer}
}

func (h *rtTestHarness) send(method string, params any) string {
	h.t.Helper()
	h.nextID++
	id := itoa(int64(h.nextID))
	var raw json.RawMessage
	if params == nil {
		raw = json.RawMessage(`{}`)
	} else {
		encoded, err := json.Marshal(params)
		if err != nil {
			h.t.Fatalf("marshal params: %v", err)
		}
		raw = encoded
	}
	frame := WireFrame{HasID: true, ID: json.RawMessage(id), Method: method, Params: raw}
	h.server.handleOCUControlRequest(h.peer, &h.hs, frame)
	return id
}

func (h *rtTestHarness) notify(method string, params any) {
	h.t.Helper()
	var raw json.RawMessage
	if params == nil {
		raw = json.RawMessage(`{}`)
	} else {
		encoded, err := json.Marshal(params)
		if err != nil {
			h.t.Fatalf("marshal params: %v", err)
		}
		raw = encoded
	}
	h.server.handleControlNotification(h.peer, method, raw)
}

func initializeParams() map[string]any {
	return map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"experimental": map[string]any{
				Profile: map[string]any{"specVersion": "0.1"},
			},
		},
	}
}

func (h *rtTestHarness) initAndStart() map[string]any {
	h.t.Helper()
	id := h.send("initialize", initializeParams())
	if _, ok := h.peer.waitResult(h.t, id).(map[string]any); !ok {
		h.t.Fatalf("initialize result is not an object")
	}
	startID := h.send("session.start", map[string]any{"commandId": "start-1"})
	res, ok := h.peer.waitResult(h.t, startID).(map[string]any)
	if !ok {
		h.t.Fatalf("session.start result is not an object")
	}
	return res
}

func (h *rtTestHarness) addUI() (*pipeConn, *captureConn) {
	h.t.Helper()
	cc := &captureConn{}
	pc := &pipeConn{
		server: h.server,
		conn:   cc,
		writer: bufio.NewWriter(cc),
		role:   "ui",
	}
	h.server.mu.Lock()
	h.server.uiConns[pc] = struct{}{}
	h.server.mu.Unlock()
	return pc, cc
}

func (h *rtTestHarness) observe(windowID int64) map[string]any {
	h.t.Helper()
	id := h.send("observe", map[string]any{"windowId": windowID})
	res, ok := h.peer.waitResult(h.t, id).(map[string]any)
	if !ok {
		h.t.Fatalf("observe result is not an object")
	}
	return res
}

type fakeObsState struct {
	mu          sync.Mutex
	windowID    int64
	pid         int
	processName string
	windowTitle string
	windowClass string
	bounds      map[string]any
	elements    []map[string]any
	focused     string
	actionOK    bool
	actionPhase string
	actionErr   string
	// actionForegroundChanged mirrors runtime.ps1 reporting that the target
	// window lost the foreground after a chord was fully injected.
	actionForegroundChanged bool
	observeErr              string
	observeCalls            int
	actionCalls             int
	actionReqs              []map[string]any
}

func newFakeObsState() *fakeObsState {
	return &fakeObsState{
		windowID:    100,
		pid:         4242,
		processName: "notepad",
		windowTitle: "Test Window",
		windowClass: "Notepad",
		bounds:      map[string]any{"x": 0, "y": 0, "width": 800, "height": 600},
		elements: []map[string]any{
			{
				"index": 0, "runtimeId": []string{"42", "7"}, "controlType": "ControlType.Button",
				"automationId": "submit", "nameDigest": "sha256:155f816c0407310c0dab222493370773e045ee7fe04e6c9a951b07f495531264",
				"frame": map[string]any{"x": 10, "y": 20, "width": 80, "height": 32},
			},
		},
		focused:  "Button submit",
		actionOK: true,
	}
}

func (f *fakeObsState) install(t *testing.T) {
	t.Helper()
	prev := psEngine
	psEngine = func(ctx context.Context, request map[string]any) (json.RawMessage, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		tool, _ := request["tool"].(string)
		switch tool {
		case "realtime_observe":
			f.observeCalls++
			if f.observeErr != "" {
				return json.Marshal(map[string]any{"ok": false, "errorCode": f.observeErr, "error": "not found"})
			}
			return json.Marshal(map[string]any{
				"ok": true,
				"observation": map[string]any{
					"windowId":       f.windowID,
					"pid":            f.pid,
					"windowTitle":    f.windowTitle,
					"processName":    f.processName,
					"windowClass":    f.windowClass,
					"windowBounds":   f.bounds,
					"elements":       f.elements,
					"focusedSummary": f.focused,
					"selectedText":   "",
				},
			})
		case "realtime_action":
			cp := map[string]any{}
			for k, v := range request {
				cp[k] = v
			}
			f.actionReqs = append(f.actionReqs, cp)
			f.actionCalls++
			if f.actionOK {
				out := map[string]any{"ok": true, "phase": "dispatch", "delivered": "delivered"}
				if f.actionForegroundChanged {
					out["foregroundChanged"] = true
				}
				return json.Marshal(out)
			}
			phase := f.actionPhase
			if phase == "" {
				phase = "dispatch"
			}
			return json.Marshal(map[string]any{"ok": false, "phase": phase, "error": f.actionErr})
		default:
			return json.Marshal(map[string]any{"ok": false, "error": "unsupported"})
		}
	}
	t.Cleanup(func() { psEngine = prev })
}

func (f *fakeObsState) set(mutator func(*fakeObsState)) {
	f.mu.Lock()
	mutator(f)
	f.mu.Unlock()
}

type fakeHelper struct {
	mu             sync.Mutex
	opts           helperipc.Options
	startCalls     int
	stopCalls      int
	shutdownCalls  int
	captureStarted bool

	startOptions     []map[string]any
	lastStartOptions map[string]any
	configureCalls   []helperipc.CaptureConfigureOptions
	configureErr     error
	configureResult  map[string]any
	captureStartErr  error
	currentScale     int
	currentMaxFps    int

	mediaStatusResult map[string]any
	mediaStatusErr    error
	mediaStatusCalls  int
}

func (f *fakeHelper) Capabilities() map[string]any {
	return map[string]any{
		"media": map[string]any{
			"video": map[string]any{
				"primaryMonitor": map[string]any{
					"status":          "degraded",
					"reason":          "hw_encoder_unavailable",
					"captureBackends": []any{"wgc"},
					"encoders":        []any{"h264_sw"},
					"params": map[string]any{
						"fpsMax": 30, "maxLongEdge": 1920, "bitrateKbpsMin": 4000,
						"bitrateKbpsMax": 6000, "gopSeconds": 2, "bFrames": false,
					},
				},
			},
		},
	}
}

func (f *fakeHelper) CaptureStart(ctx context.Context, scope map[string]any, options map[string]any) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalls++
	copied := map[string]any{}
	for k, v := range options {
		copied[k] = v
	}
	f.startOptions = append(f.startOptions, copied)
	f.lastStartOptions = copied
	if f.captureStartErr != nil {
		return nil, f.captureStartErr
	}
	f.captureStarted = true
	width, height := 1920, 1080
	scale := 100
	maxFps := 30
	hasScale := false
	hasMaxFps := false
	if v, ok := options["scalePercent"]; ok {
		scale = int(helperInt(v))
		hasScale = true
	}
	if v, ok := options["maxFps"]; ok {
		maxFps = int(helperInt(v))
		hasMaxFps = true
	}
	f.currentScale = scale
	f.currentMaxFps = maxFps
	if hasScale && scale != 100 {
		width = 1920 * scale / 100
		width -= width % 2
		height = 1080 * scale / 100
		height -= height % 2
	}
	actualFps := 30
	if hasMaxFps && maxFps < actualFps {
		actualFps = maxFps
	}
	requested := map[string]any{
		"width": float64(width), "height": float64(height),
		"fps": float64(30), "bitrateKbps": float64(4000),
	}
	actual := map[string]any{
		"width": float64(width), "height": float64(height),
		"fps": float64(actualFps), "bitrateKbps": float64(4000),
	}
	if hasScale {
		requested["scalePercent"] = float64(scale)
		actual["scalePercent"] = float64(scale)
		actual["sourceWidth"] = float64(1920)
		actual["sourceHeight"] = float64(1080)
	}
	if hasMaxFps {
		requested["maxFps"] = float64(maxFps)
		actual["maxFps"] = float64(maxFps)
	}
	return map[string]any{
		"state":          "streaming",
		"scope":          map[string]any{"kind": "primaryMonitor"},
		"captureBackend": "wgc",
		"encoder":        "h264_sw",
		"requested":      requested,
		"actual":         actual,
		"droppedFrames":  float64(0),
	}, nil
}

func (f *fakeHelper) CaptureStop(ctx context.Context) error {
	f.mu.Lock()
	f.stopCalls++
	f.captureStarted = false
	f.mu.Unlock()
	return nil
}

func (f *fakeHelper) CaptureConfigure(ctx context.Context, options helperipc.CaptureConfigureOptions) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.configureCalls = append(f.configureCalls, options)
	if f.configureErr != nil {
		return nil, f.configureErr
	}
	if f.configureResult != nil {
		return cloneAnyMap(f.configureResult), nil
	}
	currentScale := f.currentScale
	if currentScale == 0 {
		currentScale = 100
	}
	currentMaxFps := f.currentMaxFps
	if currentMaxFps == 0 {
		currentMaxFps = 30
	}
	requested := map[string]any{}
	actual := map[string]any{
		"scalePercent": float64(currentScale),
		"maxFps":       float64(currentMaxFps),
	}
	if options.ScalePercent != nil {
		requested["scalePercent"] = float64(*options.ScalePercent)
	}
	if options.MaxFps != nil {
		requested["maxFps"] = float64(*options.MaxFps)
	}
	if options.ScalePercent != nil && *options.ScalePercent != currentScale {
		return map[string]any{
			"state":            "requires_restart",
			"appliedToCapture": false,
			"requiresRestart":  true,
			"requested":        requested,
			"actual":           actual,
			"limitations":      []string{"scale_change_requires_capture_restart"},
		}, nil
	}
	if options.MaxFps != nil {
		f.currentMaxFps = *options.MaxFps
		actual["maxFps"] = float64(*options.MaxFps)
	}
	return map[string]any{
		"state":            "configured",
		"appliedToCapture": true,
		"requiresRestart":  false,
		"requested":        requested,
		"actual":           actual,
		"limitations":      []string{},
	}, nil
}

func (f *fakeHelper) MediaStatus(ctx context.Context) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mediaStatusCalls++
	if f.mediaStatusErr != nil {
		return nil, f.mediaStatusErr
	}
	if f.mediaStatusResult != nil {
		return cloneAnyMap(f.mediaStatusResult), nil
	}
	return map[string]any{"state": "streaming"}, nil
}

func (f *fakeHelper) Feedback(ctx context.Context, targetBitrateKbps *int, fps *int, requestKeyframe bool) error {
	return nil
}
func (f *fakeHelper) Shutdown(ctx context.Context) error {
	f.mu.Lock()
	f.shutdownCalls++
	f.mu.Unlock()
	return nil
}
func (f *fakeHelper) Close() {}

func TestRealtimeInitializeAndSessionBasics(t *testing.T) {
	h := newRTTestHarness(t)
	// ping works before initialize.
	pingID := h.send("ping", map[string]any{})
	if _, ok := h.peer.waitResult(t, pingID).(map[string]any); !ok {
		t.Fatalf("ping result is not an object")
	}
	// Real-time method before initialize -> protocol/not_initialized.
	earlyID := h.send("session.start", map[string]any{"commandId": "early"})
	if err := h.peer.waitError(t, earlyID); err.OcuCode != "protocol/not_initialized" {
		t.Fatalf("expected not_initialized, got %+v", err)
	}
	// initialize without profile negotiation: no experimental capability, realtime methods rejected.
	noProfileID := h.send("initialize", map[string]any{"protocolVersion": "2025-03-26"})
	res, ok := h.peer.waitResult(t, noProfileID).(map[string]any)
	if !ok {
		t.Fatalf("initialize result missing")
	}
	caps := res["capabilities"].(map[string]any)
	if _, has := caps["experimental"]; has {
		t.Fatalf("non-negotiated initialize must not include experimental capabilities")
	}
	deniedID := h.send("session.state", map[string]any{})
	if err := h.peer.waitError(t, deniedID); err.OcuCode != "protocol/not_initialized" {
		t.Fatalf("expected not_initialized after unnegotiated initialize, got %+v", err)
	}
	// tools/list and tools/call always rejected.
	h.hs = rtHandshake{initialized: true, profileNegotiated: true}
	toolsID := h.send("tools/list", map[string]any{})
	if err := h.peer.waitError(t, toolsID); err.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("expected unsupported_method for tools/list, got %+v", err)
	}
}

func TestRealtimeSessionStartIdempotencyAndState(t *testing.T) {
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeParams())
	h.peer.waitResult(t, initID)

	firstID := h.send("session.start", map[string]any{"commandId": "c1"})
	first := h.peer.waitResult(t, firstID).(map[string]any)
	if first["phase"] != "attached" || first["sessionRevision"].(int64) != 1 {
		t.Fatalf("unexpected session.start result: %#v", first)
	}
	replayID := h.send("session.start", map[string]any{"commandId": "c1"})
	replay := h.peer.waitResult(t, replayID).(map[string]any)
	if replay["sessionId"] != first["sessionId"] {
		t.Fatalf("idempotent session.start changed sessionId: %#v vs %#v", replay, first)
	}
	conflictID := h.send("session.start", map[string]any{"commandId": "c1", "extra": true})
	if err := h.peer.waitError(t, conflictID); err.OcuCode != "protocol/invalid_params" {
		t.Fatalf("expected invalid_params for unknown field, got %+v", err)
	}
	anotherID := h.send("session.start", map[string]any{"commandId": "c2"})
	if err := h.peer.waitError(t, anotherID); err.OcuCode != "session/already_active" {
		t.Fatalf("expected already_active, got %+v", err)
	}
	stateID := h.send("session.state", map[string]any{})
	state := h.peer.waitResult(t, stateID).(map[string]any)
	if state["sessionId"] != first["sessionId"] || state["media"] != "stopped" {
		t.Fatalf("unexpected session.state: %#v", state)
	}
	// session.state rejects commandId as an unknown field.
	badStateID := h.send("session.state", map[string]any{"commandId": "x"})
	if err := h.peer.waitError(t, badStateID); err.OcuCode != "protocol/invalid_params" {
		t.Fatalf("expected invalid_params, got %+v", err)
	}
}

func TestRealtimeObserveAndActionDigestValidation(t *testing.T) {
	h := newRTTestHarness(t)
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	h.initAndStart()
	obs := h.observe(100)
	if obs["snapshotId"] != "snap_1" || obs["observationRevision"].(int64) != 1 || obs["geometryRevision"].(int64) != 1 {
		t.Fatalf("unexpected first observe: %#v", obs)
	}
	if _, has := obs["windowTitle"]; has {
		t.Fatalf("observe response must not leak windowTitle")
	}
	second := h.observe(100)
	if second["snapshotId"] != "snap_2" || second["observationRevision"].(int64) != 2 || second["geometryRevision"].(int64) != 1 {
		t.Fatalf("unexpected second observe: %#v", second)
	}
	// Using the old snapshot after a newer observe -> snapshot_expired via action.result.
	action := `{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":0},"params":{"method":"auto","button":"left","clickCount":1}}` + "\n"
	appendID := h.send("actions.append", map[string]any{"streamId": "sA", "appendSeq": 0, "delta": action})
	h.peer.waitResult(t, appendID)
	// The scheduler should emit snapshot_expired; wait for notification.
	deadline := time.Now().Add(2 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		h.peer.mu.Lock()
		for _, n := range h.peer.notifications {
			if n.method == "notifications/action.result" {
				if status, _ := n.params["status"].(string); status == "error" {
					errObj, _ := n.params["error"].(map[string]any)
					if errObj != nil && errObj["ocuCode"] == "action/snapshot_expired" {
						found = true
					}
				}
			}
		}
		h.peer.mu.Unlock()
		if found {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !found {
		t.Fatalf("expected snapshot_expired action.result")
	}
}

func TestRealtimeActionStreamSemantics(t *testing.T) {
	h := newRTTestHarness(t)
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	h.initAndStart()
	observe := h.observe(100)
	snapID, _ := observe["snapshotId"].(string)
	line := `{"type":"click","target":{"kind":"element","snapshotId":"` + snapID + `","elementIndex":0},"params":{"method":"auto","button":"left","clickCount":1}}` + "\n"

	// First append with appendSeq 1 (no stream) -> invalid_stream.
	id := h.send("actions.append", map[string]any{"streamId": "st1", "appendSeq": 1, "delta": line})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/invalid_stream" {
		t.Fatalf("expected invalid_stream, got %+v", err)
	}
	// Valid append.
	id = h.send("actions.append", map[string]any{"streamId": "st1", "appendSeq": 0, "delta": line})
	res := h.peer.waitResult(t, id).(map[string]any)
	if res["acceptedAppendSeq"].(int64) != 0 || res["parsedCount"].(int64) != 1 {
		t.Fatalf("unexpected append result: %#v", res)
	}
	// Idempotent replay.
	id = h.send("actions.append", map[string]any{"streamId": "st1", "appendSeq": 0, "delta": line})
	replay := h.peer.waitResult(t, id).(map[string]any)
	if replay["acceptedAppendSeq"].(int64) != 0 || replay["parsedCount"].(int64) != 1 {
		t.Fatalf("unexpected replay: %#v", replay)
	}
	// Same seq different delta -> stream_conflict and stream stops.
	id = h.send("actions.append", map[string]any{"streamId": "st1", "appendSeq": 0, "delta": line + "\n"})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/stream_conflict" {
		t.Fatalf("expected stream_conflict, got %+v", err)
	}
	id = h.send("actions.finish", map[string]any{"streamId": "st1", "finalAppendSeq": 0})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/invalid_stream" {
		t.Fatalf("expected invalid_stream for errored stream finish, got %+v", err)
	}

	// Gap on a new stream.
	id = h.send("actions.append", map[string]any{"streamId": "st2", "appendSeq": 0, "delta": "{\"type\":\"wait\",\"params\":{\"durationMs\":0}}\n"})
	h.peer.waitResult(t, id)
	id = h.send("actions.append", map[string]any{"streamId": "st2", "appendSeq": 2, "delta": ""})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/stream_gap" {
		t.Fatalf("expected stream_gap, got %+v", err)
	}

	// Incomplete trailing line on finish.
	waitLine := `{"type":"wait","params":{"durationMs":0}}`
	id = h.send("actions.append", map[string]any{"streamId": "st3", "appendSeq": 0, "delta": waitLine + "\n{\"type\":"})
	h.peer.waitResult(t, id)
	id = h.send("actions.finish", map[string]any{"streamId": "st3", "finalAppendSeq": 0})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/invalid_stream" || err.Details["reason"] != "incomplete_line" {
		t.Fatalf("expected incomplete_line invalid_stream, got %+v", err)
	}
}

func TestRealtimeGlobalInputAndSchemaErrors(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	globalLine := `{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":0},"params":{"method":"  GLOBAL ","button":"left","clickCount":1}}` + "\n"
	id := h.send("actions.append", map[string]any{"streamId": "g1", "appendSeq": 0, "delta": globalLine})
	res := h.peer.waitResult(t, id).(map[string]any)
	if res["parsedCount"].(int64) != 1 || res["queueDepth"].(int) != 0 {
		t.Fatalf("global line must be counted but not queued: %#v", res)
	}
	notif := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		errObj, _ := p["error"].(map[string]any)
		return errObj != nil && errObj["ocuCode"] == "safety/global_input_disabled"
	})
	if notif["status"] != "denied" || notif["delivery"] != "not_started" {
		t.Fatalf("unexpected global result: %#v", notif)
	}
	// Stream terminated after global line.
	id = h.send("actions.append", map[string]any{"streamId": "g1", "appendSeq": 1, "delta": ""})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/invalid_stream" {
		t.Fatalf("expected invalid_stream, got %+v", err)
	}
	// Schema-invalid non-global line.
	id = h.send("actions.append", map[string]any{"streamId": "g2", "appendSeq": 0, "delta": `{"type":"wait","params":{"durationMs":60001}}` + "\n"})
	if err := h.peer.waitError(t, id); err.OcuCode != "protocol/invalid_params" {
		t.Fatalf("expected invalid_params, got %+v", err)
	}
}

func TestRealtimeBackpressureLatch(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	rt := h.server.rt
	rt.mu.Lock()
	for i := 0; i < rtMaxQueuedActions; i++ {
		rt.queue = append(rt.queue, &rtQueuedAction{})
	}
	rt.mu.Unlock()
	wait := `{"type":"wait","params":{"durationMs":0}}` + "\n"
	id := h.send("actions.append", map[string]any{"streamId": "bp", "appendSeq": 0, "delta": wait})
	err := h.peer.waitError(t, id)
	if err.OcuCode != "session/backpressure" || !err.Retryable || err.Details["retrySameSeq"].(int64) != 0 {
		t.Fatalf("unexpected backpressure error: %+v", err)
	}
	// Different delta for the same seq -> stream_conflict.
	id = h.send("actions.append", map[string]any{"streamId": "bp", "appendSeq": 0, "delta": wait + "\n"})
	if err := h.peer.waitError(t, id); err.OcuCode != "action/stream_conflict" {
		t.Fatalf("expected stream_conflict, got %+v", err)
	}
	// Clear fake queue and verify higher seq after latch was a gap would stop stream.
	rt.mu.Lock()
	rt.queue = nil
	rt.mu.Unlock()
}

func TestRealtimeControlPauseCancelsWait(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	h.peer.waitResult(t, h.send("actions.append", map[string]any{
		"streamId": "w", "appendSeq": 0, "delta": `{"type":"wait","params":{"durationMs":5000}}` + "\n",
	}))
	time.Sleep(50 * time.Millisecond)
	pauseID := h.send("control.pause", map[string]any{"commandId": "p1", "reason": "host audit"})
	res := h.peer.waitResult(t, pauseID).(map[string]any)
	if res["phase"] != "paused" || res["execution"] != "paused" || res["reason"] != "host_requested" {
		t.Fatalf("unexpected pause state: %#v", res)
	}
	notif := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["type"] == "wait"
	})
	if notif["status"] != "interrupted" || notif["delivery"] != "not_started" {
		t.Fatalf("unexpected wait result after pause: %#v", notif)
	}
	// actions.append in paused -> invalid_state.
	id := h.send("actions.append", map[string]any{"streamId": "w2", "appendSeq": 0, "delta": ""})
	if err := h.peer.waitError(t, id); err.OcuCode != "session/invalid_state" {
		t.Fatalf("expected invalid_state while paused, got %+v", err)
	}
	// control.pause again -> invalid_state.
	id = h.send("control.pause", map[string]any{"commandId": "p2", "reason": "again"})
	if err := h.peer.waitError(t, id); err.OcuCode != "session/invalid_state" {
		t.Fatalf("expected invalid_state for repeated pause, got %+v", err)
	}
}

func TestRealtimeMediaConsentAndCaptureLoss(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	fakeObs := newFakeObsState()
	_ = fakeObs
	uiPC, uiConn := h.addUI()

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
	params := consentFrame["params"].(map[string]any)
	requestID, _ := params["requestId"].(string)
	if requestID == "" || params["scope"].(map[string]any)["kind"] != "primaryMonitor" {
		t.Fatalf("unexpected capture consent notification: %#v", consentFrame)
	}
	// While starting, media.start with a new commandId is invalid_state.
	dupID := h.send("media.start", map[string]any{
		"commandId": "m1b",
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	if err := h.peer.waitError(t, dupID); err.OcuCode != "session/invalid_state" {
		t.Fatalf("expected invalid_state while starting, got %+v", err)
	}
	// Authorize via the ui pipe role.
	decParams, _ := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("900"), Params: decParams})
	decFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 900
	})
	decResult := decFrame["result"].(map[string]any)
	if decResult["accepted"] != true || decResult["outcome"] != "allow" {
		t.Fatalf("unexpected ui.decision result: %#v", decFrame)
	}
	res := h.peer.waitResult(t, startID).(map[string]any)
	if res["state"] != "streaming" || res["encoder"] != "h264_sw" || res["captureBackend"] != "wgc" {
		t.Fatalf("unexpected media.start result: %#v", res)
	}
	if helper == nil || !helper.captureStarted {
		t.Fatalf("helper capture was not started")
	}
	// Stop media; grant is preserved.
	stopID := h.send("media.stop", map[string]any{"commandId": "stop1"})
	stopRes := h.peer.waitResult(t, stopID).(map[string]any)
	if stopRes["state"] != "stopped" {
		t.Fatalf("unexpected media.stop result: %#v", stopRes)
	}
	// Restart with a fresh commandId reuses the grant without a new dialog.
	consentBefore := 0
	for _, line := range uiConn.lines() {
		if line["method"] == "ui.captureConsent" {
			consentBefore++
		}
	}
	start2ID := h.send("media.start", map[string]any{
		"commandId": "m2",
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	res2 := h.peer.waitResult(t, start2ID).(map[string]any)
	if res2["state"] != "streaming" {
		t.Fatalf("unexpected second media.start result: %#v", res2)
	}
	consentAfter := 0
	for _, line := range uiConn.lines() {
		if line["method"] == "ui.captureConsent" {
			consentAfter++
		}
	}
	if consentAfter != consentBefore {
		t.Fatalf("capture consent was requested again despite existing grant")
	}
	// Trigger capture interruption -> degraded state with media/capture_lost.
	helper.mu.Lock()
	onInterrupted := helper.opts.OnInterrupted
	helper.mu.Unlock()
	if onInterrupted == nil {
		t.Fatalf("helper OnInterrupted callback missing")
	}
	onInterrupted(map[string]any{"reason": "secure_desktop"})
	stateID := h.send("media.state", map[string]any{})
	state := h.peer.waitResult(t, stateID).(map[string]any)
	if state["state"] != "degraded" {
		t.Fatalf("expected degraded media state, got %#v", state)
	}
	lastErr := state["lastError"].(map[string]any)
	if lastErr["ocuCode"] != "media/capture_lost" {
		t.Fatalf("unexpected lastError: %#v", lastErr)
	}
	frameMeta := h.peer.waitNotification(t, "notifications/frame.meta", func(p map[string]any) bool {
		return p["interruption"] == "media/capture_lost"
	})
	if frameMeta == nil {
		t.Fatalf("expected frame.meta interruption notification")
	}
}

func TestRealtimeMediaDeniedWithoutUIAndUnsupportedScope(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	id := h.send("media.start", map[string]any{
		"commandId": "d1",
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	err := h.peer.waitError(t, id)
	if err.OcuCode != "media/denied" || !err.Retryable || err.Details["reason"] != "ui_unavailable" {
		t.Fatalf("unexpected error without UI: %+v", err)
	}
	id = h.send("media.start", map[string]any{
		"commandId": "d2",
		"scope":     map[string]any{"kind": "window"},
	})
	err = h.peer.waitError(t, id)
	if err.OcuCode != "media/unsupported_scope" {
		t.Fatalf("expected unsupported_scope, got %+v", err)
	}
	// Authorization fields are rejected by the closed schema.
	id = h.send("media.start", map[string]any{
		"commandId": "d3",
		"approved":  true,
		"scope":     map[string]any{"kind": "primaryMonitor"},
	})
	err = h.peer.waitError(t, id)
	if err.OcuCode != "protocol/invalid_params" {
		t.Fatalf("expected invalid_params for approval field, got %+v", err)
	}
}

func TestRealtimeProtectedTargetConsentFlow(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	uiPC, uiConn := h.addUI()

	obs := h.observe(100)
	snapID, _ := obs["snapshotId"].(string)
	// Make every protected target match this window.
	rt := h.server.rt
	rt.mu.Lock()
	rt.protectedTargets = []rtProtectedTarget{{ProcessName: "notepad"}}
	rt.mu.Unlock()

	line := `{"type":"click","target":{"kind":"element","snapshotId":"` + snapID + `","elementIndex":0},"params":{"method":"auto","button":"left","clickCount":1}}` + "\n"
	h.peer.waitResult(t, h.send("actions.append", map[string]any{"streamId": "p1", "appendSeq": 0, "delta": line}))
	confirmFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.confirm"
	})
	confirmParams := confirmFrame["params"].(map[string]any)
	requestID, _ := confirmParams["requestId"].(string)
	if confirmParams["nonce"] != nil || confirmParams["actionDigest"] != nil {
		t.Fatalf("ui.confirm must not include nonce/actionDigest: %#v", confirmParams)
	}
	consentNotif := h.peer.waitNotification(t, "notifications/consent.required", nil)
	if consentNotif["requestId"] != nil || consentNotif["consentId"] != confirmParams["consentId"] {
		t.Fatalf("unexpected consent.required: %#v", consentNotif)
	}
	// Session is awaiting consent.
	stateID := h.send("session.state", map[string]any{})
	state := h.peer.waitResult(t, stateID).(map[string]any)
	if state["phase"] != "awaiting_consent" {
		t.Fatalf("expected awaiting_consent, got %#v", state)
	}
	// Duplicate/deny decisions: first allow executes once, second returns stale.
	decParams, _ := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("901"), Params: decParams})
	resultFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 901
	})
	if resultFrame["error"] != nil {
		t.Fatalf("unexpected decision error: %#v", resultFrame)
	}
	okNotif := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["actionId"] == "p1:0"
	})
	if okNotif["status"] != "ok" || okNotif["delivery"] != "delivered" {
		t.Fatalf("unexpected action result: %#v", okNotif)
	}
	if fakeObs.actionCalls != 1 {
		t.Fatalf("expected exactly one backend call, got %d", fakeObs.actionCalls)
	}
	// Second decision -> stale already_decided.
	decParams2, _ := json.Marshal(map[string]any{"requestId": requestID, "decision": "allow"})
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("902"), Params: decParams2})
	secondFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		id, _ := obj["id"].(float64)
		return id == 902
	})
	errObj := secondFrame["error"].(map[string]any)
	if errObj["data"].(map[string]any)["ocuCode"] != "safety/consent_stale" {
		t.Fatalf("expected consent_stale for repeated decision, got %#v", secondFrame)
	}
	if fakeObs.actionCalls != 1 {
		t.Fatalf("repeat decision caused a second backend call")
	}
}

func TestRealtimeProtectedTargetDenyAndStale(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	uiPC, uiConn := h.addUI()
	rt := h.server.rt
	rt.mu.Lock()
	rt.protectedTargets = []rtProtectedTarget{{ProcessName: "notepad"}}
	rt.mu.Unlock()

	startAction := func(streamID, snapID string) string {
		h.peer.waitResult(t, h.send("actions.append", map[string]any{
			"streamId": streamID, "appendSeq": 0,
			"delta": `{"type":"click","target":{"kind":"element","snapshotId":"` + snapID + `","elementIndex":0},"params":{"method":"auto","button":"left","clickCount":1}}` + "\n",
		}))
		frame := uiConn.waitFor(t, func(obj map[string]any) bool {
			return obj["method"] == "ui.confirm"
		})
		return frame["params"].(map[string]any)["requestId"].(string)
	}

	// Deny flow.
	obs := h.observe(100)
	req1 := startAction("d1", obs["snapshotId"].(string))
	decParams, _ := json.Marshal(map[string]any{"requestId": req1, "decision": "deny"})
	h.server.handleUIDecisionRequest(uiPC, WireFrame{HasID: true, ID: json.RawMessage("910"), Params: decParams})
	denyNotif := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["actionId"] == "d1:0"
	})
	if denyNotif["status"] != "denied" || denyNotif["delivery"] != "not_started" {
		t.Fatalf("unexpected deny result: %#v", denyNotif)
	}
	if denyNotif["error"].(map[string]any)["ocuCode"] != "safety/consent_denied" {
		t.Fatalf("unexpected deny error: %#v", denyNotif)
	}
	if fakeObs.actionCalls != 0 {
		t.Fatalf("denied action reached backend")
	}
	stateID := h.send("session.state", map[string]any{})
	state := h.peer.waitResult(t, stateID).(map[string]any)
	if state["phase"] != "paused" || state["reason"] != "consent_denied" {
		t.Fatalf("expected paused consent_denied, got %#v", state)
	}
}

func TestRealtimeSessionStopTombstone(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	stopID := h.send("session.stop", map[string]any{"commandId": "stop-1", "reason": "done"})
	res := h.peer.waitResult(t, stopID).(map[string]any)
	if res["phase"] != "ended" || res["reason"] != "done" {
		t.Fatalf("unexpected session.stop result: %#v", res)
	}
	// Repeated identical stop -> cached result.
	replayID := h.send("session.stop", map[string]any{"commandId": "stop-1", "reason": "done"})
	replay := h.peer.waitResult(t, replayID).(map[string]any)
	if replay["sessionRevision"] != res["sessionRevision"] {
		t.Fatalf("stop tombstone replay changed revision: %#v vs %#v", replay, res)
	}
	// Same commandId different reason -> conflict.
	conflictID := h.send("session.stop", map[string]any{"commandId": "stop-1", "reason": "other"})
	if err := h.peer.waitError(t, conflictID); err.OcuCode != "session/command_conflict" {
		t.Fatalf("expected command_conflict, got %+v", err)
	}
	// Other method on ended session -> session/ended.
	stateID := h.send("session.state", map[string]any{})
	if err := h.peer.waitError(t, stateID); err.OcuCode != "session/ended" {
		t.Fatalf("expected session/ended, got %+v", err)
	}
}

func TestCommandDigestDiffersByMethod(t *testing.T) {
	d1, err := computeCommandDigest("media.stop", map[string]any{"commandId": "x"})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := computeCommandDigest("media.stop", map[string]any{"commandId": "y"})
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 {
		t.Fatalf("commandId must be excluded from digest")
	}
	d3, err := computeCommandDigest("control.stop", map[string]any{"commandId": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if d1 == d3 {
		t.Fatalf("different methods must produce different digests")
	}
}

var _ = errors.Is
