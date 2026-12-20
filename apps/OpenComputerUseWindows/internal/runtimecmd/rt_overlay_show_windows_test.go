//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func sendOverlayShowUIRequest(t *testing.T, uiPC *pipeConn, id string, params map[string]any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal ui overlay request: %v", err)
	}
	uiPC.handleUIRequest(WireFrame{
		HasID:  true,
		ID:     json.RawMessage(id),
		Method: "ui.overlayReply",
		Params: raw,
	})
}

func waitUIFrameByID(t *testing.T, conn *captureConn, id string) map[string]any {
	t.Helper()
	return conn.waitFor(t, func(obj map[string]any) bool {
		return fmt.Sprint(obj["id"]) == id
	})
}

func uiFrameOcuCode(obj map[string]any) string {
	errObj, ok := obj["error"].(map[string]any)
	if !ok {
		return ""
	}
	data, ok := errObj["data"].(map[string]any)
	if !ok {
		return ""
	}
	code, _ := data["ocuCode"].(string)
	return code
}

func TestOverlayShowRequiresV2AndValidates(t *testing.T) {
	h1 := newRTTestHarness(t)
	h1.initAndStart()
	errID := h1.send("overlay.show", map[string]any{
		"version": 1,
		"message": map[string]any{"text": "hello"},
	})
	rtErr := h1.peer.waitError(t, errID)
	if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.1 overlay.show error = %#v", rtErr)
	}

	h2 := newRTTestHarness(t)
	initID := h2.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h2.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("v0.2 initialize result is not an object")
	}
	startV2Session(t, h2)

	tooMany := make([]any, 9)
	for i := range tooMany {
		tooMany[i] = map[string]any{
			"kind":   "rect",
			"anchor": map[string]any{"kind": "windowPoint", "x": 1, "y": 1},
		}
	}
	invalidPayloads := []map[string]any{
		{"message": map[string]any{"text": "hello"}},
		{"version": 2, "message": map[string]any{"text": "hello"}},
		{"version": 1},
		{"version": 1, "message": map[string]any{"text": "hello"}, "extra": true},
		{"version": 1, "message": map[string]any{"text": ""}},
		{"version": 1, "message": map[string]any{"text": strings.Repeat("x", 501)}},
		{"version": 1, "message": map[string]any{"text": "hi", "severity": "critical"}},
		{"version": 1, "message": map[string]any{"text": "hi", "ttlMs": 10}},
		{"version": 1, "message": map[string]any{"text": "hi", "html": "<b>x</b>"}},
		{"version": 1, "graphics": []any{map[string]any{"kind": "html"}}},
		{"version": 1, "graphics": []any{map[string]any{"kind": "label"}}},
		{"version": 1, "graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "screen"}}}},
		{"version": 1, "graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "windowPoint", "x": 40000, "y": 1}}}},
		{"version": 1, "graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "element", "snapshotId": "snap_1"}}}},
		// The frame is runtime-resolved only; a client-supplied frame must be rejected.
		{"version": 1, "graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 1, "frame": map[string]any{"x": 1, "y": 2, "width": 3, "height": 4}}}}},
		{"version": 1, "graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "windowPoint", "x": 1, "y": 1, "frame": map[string]any{"x": 1, "y": 2, "width": 3, "height": 4}}}}},
		{"version": 1, "graphics": tooMany},
		{"version": 1, "clear": true, "message": map[string]any{"text": "hi"}},
		{"version": 1, "clear": "yes"},
	}
	for _, payload := range invalidPayloads {
		id := h2.send("overlay.show", payload)
		rtErr := h2.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" {
			t.Fatalf("payload %#v error = %#v", payload, rtErr)
		}
	}
}

func TestOverlayShowForwardsSanitizedNotificationAndClear(t *testing.T) {
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("v0.2 initialize result is not an object")
	}
	startV2Session(t, h)
	_, uiConn := h.addUI()

	id := h.send("overlay.show", map[string]any{
		"version": 1,
		"message": map[string]any{
			"text":     "点击搜索按钮 sk-secret-overlay-123 password=hunter2\n下一步",
			"severity": "warn",
			"ttlMs":    2500,
		},
		"graphics": []any{
			map[string]any{
				"kind":   "arrow",
				"anchor": map[string]any{"kind": "windowPoint", "x": 100, "y": 200, "x2": 300, "y2": 400},
				"label":  "这里",
				"ttlMs":  2000,
			},
			map[string]any{
				"kind":   "highlight",
				"anchor": map[string]any{"kind": "element", "snapshotId": "snap_obs", "elementIndex": 3},
			},
		},
	})
	result, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatal("overlay.show result is not an object")
	}
	if result["ok"] != true || fmt.Sprint(result["version"]) != "1" || fmt.Sprint(result["delivered"]) != "1" {
		t.Fatalf("unexpected overlay.show result: %#v", result)
	}
	if id, _ := result["id"].(string); !strings.HasPrefix(id, "ovl-") {
		t.Fatalf("overlay.show result id = %#v", result["id"])
	}

	frame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.overlayMessage"
	})
	params, ok := frame["params"].(map[string]any)
	if !ok {
		t.Fatalf("overlay notification params = %#v", frame["params"])
	}
	if params["sender"] != "model" || fmt.Sprint(params["version"]) != "1" {
		t.Fatalf("overlay notification metadata = %#v", params)
	}
	if seq, ok := params["seq"].(float64); !ok || seq <= 0 {
		t.Fatalf("overlay notification missing positive seq: %#v", params["seq"])
	}
	message := params["message"].(map[string]any)
	text, _ := message["text"].(string)
	if message["severity"] != "warn" || fmt.Sprint(message["ttlMs"]) != "2500" {
		t.Fatalf("overlay notification message = %#v", message)
	}
	for _, leak := range []string{"sk-secret-overlay-123", "hunter2", "\n"} {
		if strings.Contains(text, leak) {
			t.Fatalf("overlay text leaked %q: %q", leak, text)
		}
	}
	graphics := params["graphics"].([]any)
	if len(graphics) != 2 {
		t.Fatalf("overlay notification graphics = %#v", graphics)
	}
	g0 := graphics[0].(map[string]any)
	a0 := g0["anchor"].(map[string]any)
	if g0["kind"] != "arrow" || g0["label"] != "这里" || a0["kind"] != "windowPoint" ||
		fmt.Sprint(a0["x"]) != "100" || fmt.Sprint(a0["x2"]) != "300" {
		t.Fatalf("graphic0 = %#v", g0)
	}
	g1 := graphics[1].(map[string]any)
	a1 := g1["anchor"].(map[string]any)
	if a1["kind"] != "element" || a1["snapshotId"] != "snap_obs" || fmt.Sprint(a1["elementIndex"]) != "3" {
		t.Fatalf("graphic1 = %#v", g1)
	}

	clearID := h.send("overlay.show", map[string]any{"version": 1, "clear": true})
	clearRes, ok := h.peer.waitResult(t, clearID).(map[string]any)
	if !ok || clearRes["ok"] != true {
		t.Fatalf("overlay.show clear result = %#v", clearRes)
	}
	uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayMessage" && ok && params["clear"] == true
	})
}

func TestOverlayShowElementAnchorFrameComesFromLatestSnapshot(t *testing.T) {
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("v0.2 initialize result is not an object")
	}
	startV2Session(t, h)
	fake := newFakeObsState()
	fake.install(t)

	first := h.observe(100)
	staleID, _ := first["snapshotId"].(string)
	if staleID == "" {
		t.Fatalf("first observe missing snapshotId: %#v", first)
	}
	second := h.observe(100)
	latestID, _ := second["snapshotId"].(string)
	if latestID == "" || latestID == staleID {
		t.Fatalf("second observe snapshotId = %q (first %q)", latestID, staleID)
	}

	_, uiConn := h.addUI()
	id := h.send("overlay.show", map[string]any{
		"version": 1,
		"graphics": []any{
			map[string]any{"kind": "highlight", "anchor": map[string]any{"kind": "element", "snapshotId": latestID, "elementIndex": 0}},
			map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "element", "snapshotId": latestID, "elementIndex": 99}},
			map[string]any{"kind": "circle", "anchor": map[string]any{"kind": "element", "snapshotId": staleID, "elementIndex": 0}},
			map[string]any{"kind": "arrow", "anchor": map[string]any{"kind": "windowPoint", "x": 10, "y": 20}},
		},
	})
	if _, ok := h.peer.waitResult(t, id).(map[string]any); !ok {
		t.Fatal("overlay.show result is not an object")
	}
	frame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.overlayMessage"
	})
	params := frame["params"].(map[string]any)
	graphics := params["graphics"].([]any)
	if len(graphics) != 4 {
		t.Fatalf("overlay notification graphics = %#v", graphics)
	}
	anchor0 := graphics[0].(map[string]any)["anchor"].(map[string]any)
	frame0, ok := anchor0["frame"].(map[string]any)
	if !ok {
		t.Fatalf("matching element anchor has no frame: %#v", anchor0)
	}
	if fmt.Sprint(frame0["x"]) != "10" || fmt.Sprint(frame0["y"]) != "20" ||
		fmt.Sprint(frame0["width"]) != "80" || fmt.Sprint(frame0["height"]) != "32" {
		t.Fatalf("resolved element frame = %#v", frame0)
	}
	for i, why := range map[int]string{1: "unknown element index", 2: "stale snapshotId"} {
		anchor := graphics[i].(map[string]any)["anchor"].(map[string]any)
		if _, has := anchor["frame"]; has {
			t.Fatalf("%s must not gain a frame: %#v", why, anchor)
		}
	}
	windowAnchor := graphics[3].(map[string]any)["anchor"].(map[string]any)
	if _, has := windowAnchor["frame"]; has {
		t.Fatalf("windowPoint anchor must not carry a frame: %#v", windowAnchor)
	}

	// Elements without UIA geometry (zero-sized frame) keep the fallback too.
	fake.set(func(f *fakeObsState) {
		f.elements[0]["frame"] = map[string]any{"x": 0, "y": 0, "width": 0, "height": 0}
	})
	empty := h.observe(100)
	emptyID, _ := empty["snapshotId"].(string)
	emptyOverlayID := h.send("overlay.show", map[string]any{
		"version":  1,
		"graphics": []any{map[string]any{"kind": "highlight", "anchor": map[string]any{"kind": "element", "snapshotId": emptyID, "elementIndex": 0}}},
	})
	if _, ok := h.peer.waitResult(t, emptyOverlayID).(map[string]any); !ok {
		t.Fatal("second overlay.show result is not an object")
	}
	emptyFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		if obj["method"] != "ui.overlayMessage" || !ok {
			return false
		}
		graphics, ok := params["graphics"].([]any)
		if !ok || len(graphics) != 1 {
			return false
		}
		anchor, ok := graphics[0].(map[string]any)["anchor"].(map[string]any)
		return ok && anchor["snapshotId"] == emptyID
	})
	emptyAnchor := emptyFrame["params"].(map[string]any)["graphics"].([]any)[0].(map[string]any)["anchor"].(map[string]any)
	if _, has := emptyAnchor["frame"]; has {
		t.Fatalf("zero-sized element frame must not be forwarded: %#v", emptyAnchor)
	}
}

func countOverlayMessageFrames(conn *captureConn) int {
	count := 0
	for _, obj := range conn.lines() {
		if obj["method"] == "ui.overlayMessage" {
			count++
		}
	}
	return count
}

func overlayMessageStateOf(h *rtTestHarness) *rtOverlayMessageState {
	h.server.mu.Lock()
	rt := h.server.rt
	h.server.mu.Unlock()
	if rt == nil {
		return nil
	}
	return rt.overlayMsg
}

func overlayMessageStateCounts(state *rtOverlayMessageState) (int, int) {
	state.mu.Lock()
	defer state.mu.Unlock()
	return len(state.revisions), len(state.idempotency)
}

func TestOverlayShowMessageIDRevisionsAndDuplicates(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()

	before := overlayRPCSeq.Load()
	id := h.send("overlay.show", map[string]any{
		"version":  1,
		"id":       "msg-1",
		"revision": 1,
		"message":  map[string]any{"text": "first"},
	})
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatal("overlay.show result is not an object")
	}
	if res["ok"] != true || res["delivered"] != int64(1) || res["id"] != "msg-1" || res["revision"] != int64(1) {
		t.Fatalf("initial revision result = %#v", res)
	}
	if _, hasDuplicate := res["duplicate"]; hasDuplicate {
		t.Fatalf("initial revision result unexpectedly duplicate: %#v", res)
	}
	if got := overlayRPCSeq.Load(); got != before+1 {
		t.Fatalf("initial revision seq delta = %d, want 1", got-before)
	}
	notif := waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-1" && fmt.Sprint(p["revision"]) == "1"
	})
	if msg, _ := notif["message"].(map[string]any); msg["text"] != "first" {
		t.Fatalf("initial revision notification = %#v", notif)
	}
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("overlay message notification count = %d, want 1", count)
	}

	// Omitted revision on an existing id allocates current+1.
	id = h.send("overlay.show", map[string]any{
		"version": 1,
		"id":      "msg-1",
		"message": map[string]any{"text": "second"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["id"] != "msg-1" || res["revision"] != int64(2) {
		t.Fatalf("allocated revision result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-1" && fmt.Sprint(p["revision"]) == "2"
	})
	if count := countOverlayMessageFrames(uiConn); count != 2 {
		t.Fatalf("overlay message notification count = %d, want 2", count)
	}

	// Explicit current revision with the same effective digest is an idempotent duplicate.
	before = overlayRPCSeq.Load()
	id = h.send("overlay.show", map[string]any{
		"version":  1,
		"id":       "msg-1",
		"revision": 2,
		"message":  map[string]any{"text": "second"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["duplicate"] != true || res["delivered"] != int64(1) || res["id"] != "msg-1" || res["revision"] != int64(2) {
		t.Fatalf("duplicate revision result = %#v", res)
	}
	if got := overlayRPCSeq.Load(); got != before {
		t.Fatalf("duplicate revision incremented seq by %d", got-before)
	}
	if count := countOverlayMessageFrames(uiConn); count != 2 {
		t.Fatalf("duplicate revision sent notification: count=%d", count)
	}

	conflict := func(params map[string]any, wantCurrent int64) {
		t.Helper()
		before := overlayRPCSeq.Load()
		reqID := h.send("overlay.show", params)
		rtErr := h.peer.waitError(t, reqID)
		if rtErr == nil || rtErr.OcuCode != "overlay/revision_conflict" {
			t.Fatalf("revision conflict error = %#v", rtErr)
		}
		if got, ok := rtErr.Details["currentRevision"].(int64); !ok || got != wantCurrent {
			t.Fatalf("revision conflict details = %#v, want currentRevision=%d", rtErr.Details, wantCurrent)
		}
		if got := overlayRPCSeq.Load(); got != before {
			t.Fatalf("revision conflict incremented seq by %d", got-before)
		}
		if count := countOverlayMessageFrames(uiConn); count != 2 {
			t.Fatalf("revision conflict sent notification: count=%d", count)
		}
	}
	conflict(map[string]any{
		"version": 1, "id": "msg-1", "revision": 2, "message": map[string]any{"text": "changed"},
	}, 2)
	conflict(map[string]any{
		"version": 1, "id": "msg-1", "revision": 1, "message": map[string]any{"text": "second"},
	}, 2)
	conflict(map[string]any{
		"version": 1, "id": "msg-1", "revision": 4, "message": map[string]any{"text": "second"},
	}, 2)

	// Explicit current+1 updates the message and notifies.
	id = h.send("overlay.show", map[string]any{
		"version":  1,
		"id":       "msg-1",
		"revision": 3,
		"message":  map[string]any{"text": "third"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["id"] != "msg-1" || res["revision"] != int64(3) {
		t.Fatalf("explicit update result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-1" && fmt.Sprint(p["revision"]) == "3"
	})
	if count := countOverlayMessageFrames(uiConn); count != 3 {
		t.Fatalf("explicit update notification count = %d, want 3", count)
	}

	// A new id may only start at omitted/1; explicit >1 reports currentRevision 0.
	before = overlayRPCSeq.Load()
	id = h.send("overlay.show", map[string]any{
		"version":  1,
		"id":       "fresh-id",
		"revision": 2,
		"message":  map[string]any{"text": "too new"},
	})
	rtErr := h.peer.waitError(t, id)
	if rtErr == nil || rtErr.OcuCode != "overlay/revision_conflict" {
		t.Fatalf("new id revision conflict error = %#v", rtErr)
	}
	if got, ok := rtErr.Details["currentRevision"].(int64); !ok || got != 0 {
		t.Fatalf("new id revision conflict details = %#v", rtErr.Details)
	}
	if overlayRPCSeq.Load() != before || countOverlayMessageFrames(uiConn) != 3 {
		t.Fatal("new id revision conflict sent notification or incremented seq")
	}
	id = h.send("overlay.show", map[string]any{
		"version": 1,
		"id":      "fresh-id",
		"message": map[string]any{"text": "allocated"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["id"] != "fresh-id" || res["revision"] != int64(1) {
		t.Fatalf("new id allocated revision result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "fresh-id" && fmt.Sprint(p["revision"]) == "1"
	})
}

func TestOverlayShowMessageIdempotency(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()

	msgRequest := func(key, text string) map[string]any {
		return map[string]any{
			"version":        1,
			"idempotencyKey": key,
			"message":        map[string]any{"text": text},
		}
	}
	before := overlayRPCSeq.Load()
	id := h.send("overlay.show", msgRequest("key-1", "hello"))
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) {
		t.Fatalf("idempotent initial result = %#v", res)
	}
	generatedID, _ := res["id"].(string)
	if !strings.HasPrefix(generatedID, "ovl-") {
		t.Fatalf("idempotent initial generated id = %#v", res["id"])
	}
	if _, hasRevision := res["revision"]; hasRevision {
		t.Fatalf("id-only generated message must not report revision: %#v", res)
	}
	if _, hasDuplicate := res["duplicate"]; hasDuplicate {
		t.Fatalf("initial idempotent result unexpectedly duplicate: %#v", res)
	}
	if got := overlayRPCSeq.Load(); got != before+1 {
		t.Fatalf("initial idempotent seq delta = %d, want 1", got-before)
	}
	notif := waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == generatedID
	})
	if _, hasRevision := notif["revision"]; hasRevision {
		t.Fatalf("generated id notification must not include revision: %#v", notif)
	}
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("overlay message notification count = %d, want 1", count)
	}

	// Same key + same digest replays the cached result without notification or seq.
	before = overlayRPCSeq.Load()
	id = h.send("overlay.show", msgRequest("key-1", "hello"))
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["duplicate"] != true || res["delivered"] != int64(1) || res["id"] != generatedID {
		t.Fatalf("idempotent replay result = %#v", res)
	}
	if _, hasRevision := res["revision"]; hasRevision {
		t.Fatalf("generated id replay must not report revision: %#v", res)
	}
	if overlayRPCSeq.Load() != before || countOverlayMessageFrames(uiConn) != 1 {
		t.Fatal("idempotent replay incremented seq or sent notification")
	}

	// Same key + different digest is a conflict with no key/text echo.
	before = overlayRPCSeq.Load()
	id = h.send("overlay.show", msgRequest("key-1", "other"))
	rtErr := h.peer.waitError(t, id)
	if rtErr == nil || rtErr.OcuCode != "overlay/idempotency_conflict" {
		t.Fatalf("idempotency conflict error = %#v", rtErr)
	}
	if len(rtErr.Details) != 0 {
		t.Fatalf("idempotency conflict details = %#v, want empty", rtErr.Details)
	}
	if strings.Contains(rtErr.Message, "key-1") || strings.Contains(rtErr.Message, "other") {
		t.Fatalf("idempotency conflict message echoed request: %q", rtErr.Message)
	}
	if overlayRPCSeq.Load() != before || countOverlayMessageFrames(uiConn) != 1 {
		t.Fatal("idempotency conflict incremented seq or sent notification")
	}

	// Cached replay wins even after later revisions of the same id advanced.
	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-key", "revision": 1, "idempotencyKey": "key-2",
		"message": map[string]any{"text": "A"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["id"] != "msg-key" || res["revision"] != int64(1) {
		t.Fatalf("keyed revision result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-key" && fmt.Sprint(p["revision"]) == "1"
	})
	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-key", "revision": 2,
		"message": map[string]any{"text": "B"},
	})
	if _, ok := h.peer.waitResult(t, id).(map[string]any); !ok {
		t.Fatal("advancing update result is not an object")
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-key" && fmt.Sprint(p["revision"]) == "2"
	})
	if count := countOverlayMessageFrames(uiConn); count != 3 {
		t.Fatalf("overlay message notification count = %d, want 3", count)
	}

	before = overlayRPCSeq.Load()
	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-key", "revision": 1, "idempotencyKey": "key-2",
		"message": map[string]any{"text": "A"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["duplicate"] != true || res["delivered"] != int64(1) || res["id"] != "msg-key" || res["revision"] != int64(1) {
		t.Fatalf("cached replay after advance result = %#v", res)
	}
	if overlayRPCSeq.Load() != before || countOverlayMessageFrames(uiConn) != 3 {
		t.Fatal("cached replay after advance incremented seq or sent notification")
	}

	before = overlayRPCSeq.Load()
	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-key", "revision": 1, "idempotencyKey": "key-2",
		"message": map[string]any{"text": "A2"},
	})
	rtErr = h.peer.waitError(t, id)
	if rtErr == nil || rtErr.OcuCode != "overlay/idempotency_conflict" {
		t.Fatalf("advanced idempotency conflict error = %#v", rtErr)
	}
	if overlayRPCSeq.Load() != before || countOverlayMessageFrames(uiConn) != 3 {
		t.Fatal("advanced idempotency conflict incremented seq or sent notification")
	}
}

func TestOverlayShowMessageDeliveredZeroDoesNotCommit(t *testing.T) {
	h := newV2OverlayHarness(t)

	id := h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-zero", "message": map[string]any{"text": "zero"},
	})
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(0) || res["id"] != "msg-zero" || res["revision"] != int64(1) {
		t.Fatalf("delivered-zero revision result = %#v", res)
	}
	id = h.send("overlay.show", map[string]any{
		"version": 1, "idempotencyKey": "zero-key", "message": map[string]any{"text": "key zero"},
	})
	keyRes, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok || keyRes["delivered"] != int64(0) {
		t.Fatalf("delivered-zero keyed result = %#v", keyRes)
	}
	firstKeyID, _ := keyRes["id"].(string)
	if !strings.HasPrefix(firstKeyID, "ovl-") {
		t.Fatalf("delivered-zero keyed id = %#v", keyRes["id"])
	}

	_, uiConn := h.addUI()
	// Revisions and idempotency entries are committed only on delivery, so the
	// retry starts fresh at revision 1 and is not treated as a cached duplicate.
	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-zero", "message": map[string]any{"text": "zero"},
	})
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["revision"] != int64(1) || res["duplicate"] == true {
		t.Fatalf("retry after delivered-zero revision result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-zero" && fmt.Sprint(p["revision"]) == "1"
	})
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("overlay message notification count = %d, want 1", count)
	}

	id = h.send("overlay.show", map[string]any{
		"version": 1, "idempotencyKey": "zero-key", "message": map[string]any{"text": "key zero"},
	})
	keyRes, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || keyRes["delivered"] != int64(1) || keyRes["duplicate"] == true {
		t.Fatalf("retry after delivered-zero keyed result = %#v", keyRes)
	}
	retryID, _ := keyRes["id"].(string)
	if !strings.HasPrefix(retryID, "ovl-") || retryID == firstKeyID {
		t.Fatalf("retry after delivered-zero keyed id = %#v (first %q)", keyRes["id"], firstKeyID)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == retryID
	})
	if count := countOverlayMessageFrames(uiConn); count != 2 {
		t.Fatalf("overlay message notification count = %d, want 2", count)
	}
}

func TestOverlayShowMessageIdempotencyCacheTTL(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()
	state := overlayMessageStateOf(h)
	if state == nil {
		t.Fatal("overlay message state is nil")
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	state.mu.Lock()
	state.now = func() time.Time { return now }
	state.mu.Unlock()

	request := func() map[string]any {
		return map[string]any{
			"version": 1, "idempotencyKey": "ttl-key",
			"message": map[string]any{"text": "ttl"},
		}
	}
	id := h.send("overlay.show", request())
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatal("ttl initial result is not an object")
	}
	firstID, _ := res["id"].(string)
	if !strings.HasPrefix(firstID, "ovl-") {
		t.Fatalf("ttl initial id = %#v", res["id"])
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == firstID
	})

	// Within the TTL the same key/digest replays.
	id = h.send("overlay.show", request())
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["duplicate"] != true || res["id"] != firstID {
		t.Fatalf("ttl replay result = %#v", res)
	}
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("ttl replay notification count = %d, want 1", count)
	}

	state.mu.Lock()
	now = now.Add(10*time.Minute + time.Second)
	state.mu.Unlock()
	id = h.send("overlay.show", request())
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["duplicate"] == true || res["delivered"] != int64(1) {
		t.Fatalf("expired ttl result = %#v", res)
	}
	secondID, _ := res["id"].(string)
	if secondID == firstID || !strings.HasPrefix(secondID, "ovl-") {
		t.Fatalf("expired ttl id = %#v (first %q)", res["id"], firstID)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == secondID
	})
	if count := countOverlayMessageFrames(uiConn); count != 2 {
		t.Fatalf("expired ttl notification count = %d, want 2", count)
	}
}

func TestOverlayShowMessageStateResetsAtTurnAndSessionEnd(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()
	state := overlayMessageStateOf(h)
	if state == nil {
		t.Fatal("overlay message state is nil")
	}

	id := h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-reset", "idempotencyKey": "reset-key",
		"message": map[string]any{"text": "before turn end"},
	})
	if _, ok := h.peer.waitResult(t, id).(map[string]any); !ok {
		t.Fatal("turn reset initial result is not an object")
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-reset" && fmt.Sprint(p["revision"]) == "1"
	})
	if revisions, keys := overlayMessageStateCounts(state); revisions != 1 || keys != 1 {
		t.Fatalf("overlay message state before turn end = revisions:%d keys:%d", revisions, keys)
	}
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("overlay message notification count before turn end = %d, want 1", count)
	}

	h.notify("notifications/turn-ended", nil)
	if revisions, keys := overlayMessageStateCounts(state); revisions != 0 || keys != 0 {
		t.Fatalf("overlay message state after turn end = revisions:%d keys:%d", revisions, keys)
	}
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("turn end added an overlay message notification: count=%d", count)
	}

	// After turn-end reset the same id is new again and allocates revision 1.
	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-reset", "message": map[string]any{"text": "after turn end"},
	})
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["id"] != "msg-reset" || res["revision"] != int64(1) {
		t.Fatalf("post-turn-end result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		msg, _ := p["message"].(map[string]any)
		return p["id"] == "msg-reset" && msg["text"] == "after turn end"
	})
	if count := countOverlayMessageFrames(uiConn); count != 2 {
		t.Fatalf("overlay message notification count after turn end = %d, want 2", count)
	}

	id = h.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-stop", "idempotencyKey": "stop-key",
		"message": map[string]any{"text": "before stop"},
	})
	if _, ok := h.peer.waitResult(t, id).(map[string]any); !ok {
		t.Fatal("session stop initial result is not an object")
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-stop" && fmt.Sprint(p["revision"]) == "1"
	})
	beforeStopCount := countOverlayMessageFrames(uiConn)
	stopID := h.send("session.stop", map[string]any{"commandId": "stop-msg-state"})
	if _, ok := h.peer.waitResult(t, stopID).(map[string]any); !ok {
		t.Fatal("session.stop result is not an object")
	}
	if revisions, keys := overlayMessageStateCounts(state); revisions != 0 || keys != 0 {
		t.Fatalf("overlay message state after session stop = revisions:%d keys:%d", revisions, keys)
	}
	if count := countOverlayMessageFrames(uiConn); count != beforeStopCount {
		t.Fatalf("session stop added an overlay message notification: before=%d after=%d", beforeStopCount, count)
	}
}

func TestOverlayShowMessageFieldsValidateAndClearRejectsNewFields(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()
	tooLongID := strings.Repeat("a", 65)
	tooLongKey := strings.Repeat("k", 65)
	invalid := []map[string]any{
		{"version": 1, "id": "", "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "bad id", "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "bad/id", "message": map[string]any{"text": "x"}},
		{"version": 1, "id": tooLongID, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "ovl-1", "message": map[string]any{"text": "x"}},
		{"version": 1, "id": 1, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": nil, "message": map[string]any{"text": "x"}},
		{"version": 1, "revision": 1, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "msg-v", "revision": 0, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "msg-v", "revision": -1, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "msg-v", "revision": 1000001, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "msg-v", "revision": "1", "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "msg-v", "revision": 1.5, "message": map[string]any{"text": "x"}},
		{"version": 1, "id": "msg-v", "revision": nil, "message": map[string]any{"text": "x"}},
		{"version": 1, "idempotencyKey": "", "message": map[string]any{"text": "x"}},
		{"version": 1, "idempotencyKey": tooLongKey, "message": map[string]any{"text": "x"}},
		{"version": 1, "idempotencyKey": "bad key", "message": map[string]any{"text": "x"}},
		{"version": 1, "idempotencyKey": "bad/key", "message": map[string]any{"text": "x"}},
		{"version": 1, "idempotencyKey": 7, "message": map[string]any{"text": "x"}},
		{"version": 1, "idempotencyKey": nil, "message": map[string]any{"text": "x"}},
		{"version": 1, "clear": true, "id": "msg-v"},
		{"version": 1, "clear": true, "revision": 1},
		{"version": 1, "clear": true, "idempotencyKey": "key-1"},
		{"version": 1, "id": "msg-v", "message": map[string]any{"text": "x"}, "extra": true},
	}
	before := overlayRPCSeq.Load()
	for _, payload := range invalid {
		reqID := h.send("overlay.show", payload)
		rtErr := h.peer.waitError(t, reqID)
		if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" {
			t.Fatalf("payload %#v error = %#v", payload, rtErr)
		}
	}
	if got := overlayRPCSeq.Load(); got != before {
		t.Fatalf("invalid overlay.show payloads incremented seq by %d", got-before)
	}
	if count := countOverlayMessageFrames(uiConn); count != 0 {
		t.Fatalf("invalid overlay.show payloads sent notifications: count=%d", count)
	}

	// Boundary-valid id/key fields are accepted.
	id := h.send("overlay.show", map[string]any{
		"version":        1,
		"id":             strings.Repeat("a", 64),
		"revision":       1,
		"idempotencyKey": strings.Repeat("k", 64),
		"message":        map[string]any{"text": "bounds"},
	})
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["revision"] != int64(1) {
		t.Fatalf("boundary overlay.show result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == strings.Repeat("a", 64) && fmt.Sprint(p["revision"]) == "1"
	})
	// The upper revision bound is valid input (a new id rejects it as a
	// domain revision conflict rather than invalid_params).
	boundID := h.send("overlay.show", map[string]any{
		"version":  1,
		"id":       "max-rev-id",
		"revision": 1000000,
		"message":  map[string]any{"text": "max revision"},
	})
	if rtErr := h.peer.waitError(t, boundID); rtErr == nil || rtErr.OcuCode != "overlay/revision_conflict" {
		t.Fatalf("max revision bound error = %#v", rtErr)
	}

	// Valid clear keeps the exact old result/notification shape without id/revision.
	clearID := h.send("overlay.show", map[string]any{"version": 1, "clear": true})
	clearRes, ok := h.peer.waitResult(t, clearID).(map[string]any)
	if !ok || clearRes["ok"] != true || clearRes["delivered"] != int64(1) || fmt.Sprint(clearRes["version"]) != "1" {
		t.Fatalf("clear result = %#v", clearRes)
	}
	for _, key := range []string{"id", "revision", "duplicate"} {
		if _, has := clearRes[key]; has {
			t.Fatalf("clear result has unexpected %q: %#v", key, clearRes)
		}
	}
	clearParams := waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["clear"] == true
	})
	if clearParams["sender"] != "model" || fmt.Sprint(clearParams["version"]) != "1" {
		t.Fatalf("clear notification params = %#v", clearParams)
	}
	for _, key := range []string{"id", "revision"} {
		if _, has := clearParams[key]; has {
			t.Fatalf("clear notification has unexpected %q: %#v", key, clearParams)
		}
	}
	if seq, ok := clearParams["seq"].(float64); !ok || seq <= 0 {
		t.Fatalf("clear notification seq = %#v", clearParams["seq"])
	}

	// v0.1 negotiation still rejects overlay.show before any v0.2 fields apply.
	h1 := newRTTestHarness(t)
	h1.initAndStart()
	v1ID := h1.send("overlay.show", map[string]any{
		"version": 1, "id": "msg-1", "revision": 1, "message": map[string]any{"text": "x"},
	})
	if rtErr := h1.peer.waitError(t, v1ID); rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.1 overlay.show with additive fields error = %#v", rtErr)
	}
}

func TestOverlayShowMessageConcurrentTurnEndedDoesNotDeadlock(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, _ = h.addUI()
	requests := make([]struct {
		id     string
		params json.RawMessage
	}, 24)
	for i := range requests {
		raw, err := json.Marshal(map[string]any{
			"version": 1,
			"id":      fmt.Sprintf("concurrent-%d", i),
			"message": map[string]any{"text": "concurrent"},
		})
		if err != nil {
			t.Fatalf("marshal concurrent overlay.show: %v", err)
		}
		requests[i].id = fmt.Sprintf("90%02d", i)
		requests[i].params = raw
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := range requests {
			req := requests[i]
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.server.handleOCUControlRequest(h.peer, &h.hs, WireFrame{
					HasID:  true,
					ID:     json.RawMessage(req.id),
					Method: "overlay.show",
					Params: req.params,
				})
			}()
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.server.handleControlNotification(h.peer, "notifications/turn-ended", json.RawMessage(`{}`))
			}()
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent overlay.show and turn-ended deadlocked")
	}
}

func TestOverlayShowMessageRevisionDigestIgnoresAttachedFrames(t *testing.T) {
	h := newV2OverlayHarness(t)
	fake := newFakeObsState()
	fake.install(t)
	firstObs := h.observe(100)
	snapshotID, _ := firstObs["snapshotId"].(string)
	if snapshotID == "" {
		t.Fatalf("observe missing snapshotId: %#v", firstObs)
	}
	_, uiConn := h.addUI()
	request := func() map[string]any {
		return map[string]any{
			"version":  1,
			"id":       "msg-frame",
			"revision": 1,
			"graphics": []any{
				map[string]any{
					"kind":   "highlight",
					"anchor": map[string]any{"kind": "element", "snapshotId": snapshotID, "elementIndex": 0},
				},
			},
		}
	}

	id := h.send("overlay.show", request())
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["delivered"] != int64(1) || res["id"] != "msg-frame" || res["revision"] != int64(1) {
		t.Fatalf("frame digest initial result = %#v", res)
	}
	notif := waitUIParams(t, uiConn, "ui.overlayMessage", func(p map[string]any) bool {
		return p["id"] == "msg-frame" && fmt.Sprint(p["revision"]) == "1"
	})
	graphics, _ := notif["graphics"].([]any)
	if len(graphics) != 1 {
		t.Fatalf("frame digest notification graphics = %#v", notif["graphics"])
	}
	anchor, _ := graphics[0].(map[string]any)["anchor"].(map[string]any)
	if _, hasFrame := anchor["frame"].(map[string]any); !hasFrame {
		t.Fatalf("first notification missing resolved element frame: %#v", anchor)
	}

	// Make the original snapshot stale so a re-resolved frame would differ;
	// the duplicate digest must still come from normalized pre-frame content.
	fake.set(func(f *fakeObsState) {
		f.elements[0]["frame"] = map[string]any{"x": 50, "y": 60, "width": 70, "height": 80}
	})
	_ = h.observe(100)
	before := overlayRPCSeq.Load()
	id = h.send("overlay.show", request())
	res, ok = h.peer.waitResult(t, id).(map[string]any)
	if !ok || res["duplicate"] != true || res["delivered"] != int64(1) || res["id"] != "msg-frame" || res["revision"] != int64(1) {
		t.Fatalf("frame digest duplicate result = %#v", res)
	}
	if got := overlayRPCSeq.Load(); got != before {
		t.Fatalf("frame digest duplicate incremented seq by %d", got-before)
	}
	if count := countOverlayMessageFrames(uiConn); count != 1 {
		t.Fatalf("frame digest duplicate sent notification: count=%d", count)
	}
}

func TestUIOverlayReplyValidatesGatesAndForwards(t *testing.T) {
	// No active session: explicit error.
	hNo := newRTTestHarness(t)
	initID := hNo.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	hNo.peer.waitResult(t, initID)
	uiPCNo, uiConnNo := hNo.addUI()
	sendOverlayShowUIRequest(t, uiPCNo, "800", map[string]any{
		"version": 1, "kind": "quick", "quickReply": "ack",
	})
	errFrame := waitUIFrameByID(t, uiConnNo, "800")
	if code := uiFrameOcuCode(errFrame); code != "session/invalid_state" {
		t.Fatalf("no-session reply error = %#v code=%s", errFrame, code)
	}

	// v0.1 session: ui.overlayReply is rejected as unsupported.
	h1 := newRTTestHarness(t)
	h1.initAndStart()
	uiPC1, uiConn1 := h1.addUI()
	sendOverlayShowUIRequest(t, uiPC1, "801", map[string]any{
		"version": 1, "kind": "quick", "quickReply": "ack",
	})
	errFrame1 := waitUIFrameByID(t, uiConn1, "801")
	if code := uiFrameOcuCode(errFrame1); code != "protocol/unsupported_method" {
		t.Fatalf("v0.1 reply error = %#v code=%s", errFrame1, code)
	}
	if h1.peer.countNotifications("notifications/user_reply") != 0 {
		t.Fatal("v0.1 session must not forward user replies")
	}

	// v0.2 session: validates strict payloads and forwards user_reply.
	h2 := newRTTestHarness(t)
	initID2 := h2.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	h2.peer.waitResult(t, initID2)
	startV2Session(t, h2)
	uiPC, uiConn := h2.addUI()

	invalid := []map[string]any{
		{"kind": "quick", "quickReply": "ack"},
		{"version": 2, "kind": "quick", "quickReply": "ack"},
		{"version": 1},
		{"version": 1, "kind": "bogus"},
		{"version": 1, "kind": "quick"},
		{"version": 1, "kind": "quick", "quickReply": "approve"},
		{"version": 1, "kind": "quick", "quickReply": "ack", "text": "extra"},
		{"version": 1, "kind": "text"},
		{"version": 1, "kind": "text", "text": "   "},
		{"version": 1, "kind": "text", "text": strings.Repeat("x", 501)},
		{"version": 1, "kind": "text", "text": "hi", "quickReply": "ack"},
		{"version": 1, "kind": "text", "text": "hi", "extra": true},
	}
	for i, payload := range invalid {
		id := fmt.Sprintf("8%02d", i)
		sendOverlayShowUIRequest(t, uiPC, id, payload)
		frame := waitUIFrameByID(t, uiConn, id)
		if code := uiFrameOcuCode(frame); code != "protocol/invalid_params" {
			t.Fatalf("payload %#v error = %#v code=%s", payload, frame, code)
		}
	}

	sendOverlayShowUIRequest(t, uiPC, "910", map[string]any{
		"version": 1, "kind": "quick", "quickReply": "clarify",
	})
	resFrame := waitUIFrameByID(t, uiConn, "910")
	resObj, ok := resFrame["result"].(map[string]any)
	if !ok || resObj["ok"] != true || resObj["forwarded"] != true || fmt.Sprint(resObj["version"]) != "1" {
		t.Fatalf("ui.overlayReply result = %#v", resFrame)
	}
	notif := h2.peer.waitNotification(t, "notifications/user_reply", func(p map[string]any) bool {
		return p["kind"] == "quick" && p["quickReply"] == "clarify"
	})
	if notif["source"] != "overlay" || fmt.Sprint(notif["version"]) != "1" {
		t.Fatalf("user_reply notification = %#v", notif)
	}
	seqText := fmt.Sprint(notif["seq"])
	if seqText == "" || seqText == "0" || strings.HasPrefix(seqText, "-") {
		t.Fatalf("user_reply notification seq = %#v", notif["seq"])
	}

	sendOverlayShowUIRequest(t, uiPC, "911", map[string]any{
		"version": 1, "kind": "text", "text": "用搜索框，不是这个\n按钮 sk-secret-reply-999",
	})
	textFrame := waitUIFrameByID(t, uiConn, "911")
	textObj, ok := textFrame["result"].(map[string]any)
	if !ok || textObj["ok"] != true {
		t.Fatalf("text reply result = %#v", textFrame)
	}
	textNotif := h2.peer.waitNotification(t, "notifications/user_reply", func(p map[string]any) bool {
		return p["kind"] == "text"
	})
	text, _ := textNotif["text"].(string)
	if text == "" || strings.ContainsAny(text, "\n") || strings.Contains(text, "sk-secret-reply-999") {
		t.Fatalf("user_reply text not sanitized/redacted: %q", text)
	}
}
