//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func newV2OverlayHarness(t *testing.T) *rtTestHarness {
	t.Helper()
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("v0.2 initialize result is not an object")
	}
	startV2Session(t, h)
	return h
}

func waitUIParams(t *testing.T, conn *captureConn, method string, match func(map[string]any) bool) map[string]any {
	t.Helper()
	frame := conn.waitFor(t, func(obj map[string]any) bool {
		if obj["method"] != method {
			return false
		}
		params, ok := obj["params"].(map[string]any)
		return ok && (match == nil || match(params))
	})
	params, _ := frame["params"].(map[string]any)
	return params
}

func paramsSeq(params map[string]any) int64 {
	switch v := params["seq"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	default:
		return 0
	}
}

func sendUIStopRequest(t *testing.T, pc *pipeConn, id string, params map[string]any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal ui.stop request: %v", err)
	}
	pc.handleUIRequest(WireFrame{
		HasID:  true,
		ID:     json.RawMessage(id),
		Method: "ui.stop",
		Params: raw,
	})
}

func TestOverlayAgentSurfacesRequireV2(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	cases := []struct {
		method string
		params map[string]any
	}{
		{"cursor.move", map[string]any{"version": 1, "x": 1, "y": 2}},
		{"cursor.stop", map[string]any{"version": 1}},
		{"overlay.annotate", map[string]any{"version": 1, "graphics": []any{map[string]any{"kind": "rect"}}}},
	}
	for _, tc := range cases {
		id := h.send(tc.method, tc.params)
		rtErr := h.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
			t.Fatalf("v0.1 %s error = %#v", tc.method, rtErr)
		}
	}
}

func TestOverlayAgentRequestsValidateClosedSchemas(t *testing.T) {
	h := newV2OverlayHarness(t)
	tooMany := make([]any, 9)
	for i := range tooMany {
		tooMany[i] = map[string]any{"kind": "rect"}
	}
	invalid := []struct {
		method string
		params map[string]any
	}{
		{"cursor.move", map[string]any{"x": 1, "y": 2}},
		{"cursor.move", map[string]any{"version": 2, "x": 1, "y": 2}},
		{"cursor.move", map[string]any{"version": "1", "x": 1, "y": 2}},
		{"cursor.move", map[string]any{"version": 1, "y": 2}},
		{"cursor.move", map[string]any{"version": 1, "x": 1}},
		{"cursor.move", map[string]any{"version": 1, "x": 100001, "y": 2}},
		{"cursor.move", map[string]any{"version": 1, "x": -100001, "y": 2}},
		{"cursor.move", map[string]any{"version": 1, "x": 1, "y": 100001}},
		{"cursor.move", map[string]any{"version": 1, "x": 1, "y": -100001}},
		{"cursor.move", map[string]any{"version": 1, "x": 1.5, "y": 2}},
		{"cursor.move", map[string]any{"version": 1, "x": 1, "y": 2, "durationMs": 5001}},
		{"cursor.move", map[string]any{"version": 1, "x": 1, "y": 2, "durationMs": -1}},
		{"cursor.move", map[string]any{"version": 1, "x": 1, "y": 2, "extra": true}},
		{"cursor.stop", map[string]any{}},
		{"cursor.stop", map[string]any{"version": 2}},
		{"cursor.stop", map[string]any{"version": 1, "x": 1}},
		{"overlay.annotate", map[string]any{"version": 1}},
		{"overlay.annotate", map[string]any{"version": 1, "graphics": []any{}}},
		{"overlay.annotate", map[string]any{"version": 1, "clear": "yes"}},
		{"overlay.annotate", map[string]any{"version": 1, "clear": true, "graphics": []any{map[string]any{"kind": "rect"}}}},
		{"overlay.annotate", map[string]any{"version": 1, "graphics": []any{map[string]any{"kind": "html"}}}},
		{"overlay.annotate", map[string]any{"version": 1, "graphics": []any{map[string]any{"kind": "label"}}}},
		{"overlay.annotate", map[string]any{"version": 1, "graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}}}}},
		{"overlay.annotate", map[string]any{"version": 1, "graphics": tooMany}},
	}
	for _, tc := range invalid {
		id := h.send(tc.method, tc.params)
		rtErr := h.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" {
			t.Fatalf("%s %#v error = %#v", tc.method, tc.params, rtErr)
		}
	}
}

func TestOverlayAgentNotificationsDeliverToUI(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()

	// Boundary coordinates are accepted and forwarded verbatim.
	id := h.send("cursor.move", map[string]any{"version": 1, "x": -100000, "y": 100000, "durationMs": 400})
	res, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatal("cursor.move result is not an object")
	}
	if res["ok"] != true || res["delivered"] != int64(1) ||
		res["x"] != int64(-100000) || res["y"] != int64(100000) {
		t.Fatalf("cursor.move result = %#v", res)
	}
	moveID, _ := res["moveId"].(int64)
	if moveID <= 0 {
		t.Fatalf("cursor.move moveId = %#v", res["moveId"])
	}
	cursor := waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return fmt.Sprint(p["moveId"]) == fmt.Sprint(moveID)
	})
	if cursor["visible"] != true || cursor["state"] != "moving" ||
		fmt.Sprint(cursor["x"]) != "-100000" || fmt.Sprint(cursor["y"]) != "100000" ||
		fmt.Sprint(cursor["durationMs"]) != "400" || fmt.Sprint(cursor["version"]) != "1" {
		t.Fatalf("ui.agentCursor = %#v", cursor)
	}
	seq1 := paramsSeq(cursor)
	if seq1 <= 0 {
		t.Fatalf("ui.agentCursor seq = %#v", cursor["seq"])
	}

	// durationMs defaults to 300 and the cursor keeps the moving state.
	id = h.send("cursor.move", map[string]any{"version": 1, "x": 0, "y": 0})
	res = h.peer.waitResult(t, id).(map[string]any)
	cursor = waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return paramsSeq(p) > seq1
	})
	if fmt.Sprint(cursor["durationMs"]) != "300" || cursor["state"] != "moving" {
		t.Fatalf("default duration cursor = %#v", cursor)
	}
	seq2 := paramsSeq(cursor)

	// durationMs 0 keeps the cursor visible without motion.
	id = h.send("cursor.move", map[string]any{"version": 1, "x": 1, "y": 1, "durationMs": 0})
	res = h.peer.waitResult(t, id).(map[string]any)
	cursor = waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return paramsSeq(p) > seq2
	})
	if cursor["state"] != "visible" || fmt.Sprint(cursor["durationMs"]) != "0" {
		t.Fatalf("zero duration cursor = %#v", cursor)
	}
	seq3 := paramsSeq(cursor)

	// cursor.stop hides the cursor with the pinned zeroed payload.
	id = h.send("cursor.stop", map[string]any{"version": 1})
	res = h.peer.waitResult(t, id).(map[string]any)
	if res["ok"] != true || res["delivered"] != int64(1) {
		t.Fatalf("cursor.stop result = %#v", res)
	}
	cursor = waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return paramsSeq(p) > seq3
	})
	if cursor["visible"] != false || cursor["state"] != "hidden" ||
		fmt.Sprint(cursor["x"]) != "0" || fmt.Sprint(cursor["y"]) != "0" ||
		fmt.Sprint(cursor["durationMs"]) != "0" || fmt.Sprint(cursor["moveId"]) != "0" {
		t.Fatalf("hidden cursor = %#v", cursor)
	}
	seq4 := paramsSeq(cursor)

	// A repeated stop is harmless and still acknowledges.
	id = h.send("cursor.stop", map[string]any{"version": 1})
	res = h.peer.waitResult(t, id).(map[string]any)
	if res["ok"] != true || res["delivered"] != int64(1) {
		t.Fatalf("repeated cursor.stop result = %#v", res)
	}
	waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return paramsSeq(p) > seq4
	})

	// Annotations forward validated absolute-anchor graphics.
	id = h.send("overlay.annotate", map[string]any{
		"version": 1,
		"graphics": []any{
			map[string]any{
				"kind":   "rect",
				"anchor": map[string]any{"kind": "windowPoint", "x": 10, "y": 20},
				"label":  "here",
				"ttlMs":  2000,
			},
		},
	})
	res = h.peer.waitResult(t, id).(map[string]any)
	annotationSeq := res["seq"].(int64)
	if res["ok"] != true || res["delivered"] != int64(1) || annotationSeq <= 0 {
		t.Fatalf("overlay.annotate result = %#v", res)
	}
	annotation := waitUIParams(t, uiConn, "ui.overlayAnnotation", func(p map[string]any) bool {
		return paramsSeq(p) == annotationSeq
	})
	if annotation["clear"] != false || fmt.Sprint(annotation["version"]) != "1" {
		t.Fatalf("ui.overlayAnnotation = %#v", annotation)
	}
	graphics, _ := annotation["graphics"].([]any)
	if len(graphics) != 1 {
		t.Fatalf("annotation graphics = %#v", annotation["graphics"])
	}
	anchor, _ := graphics[0].(map[string]any)["anchor"].(map[string]any)
	if anchor["kind"] != "windowPoint" || fmt.Sprint(anchor["x"]) != "10" || fmt.Sprint(anchor["y"]) != "20" {
		t.Fatalf("annotation anchor = %#v", anchor)
	}

	// clear:true forwards an empty annotation list.
	id = h.send("overlay.annotate", map[string]any{"version": 1, "clear": true})
	res = h.peer.waitResult(t, id).(map[string]any)
	clearSeq := res["seq"].(int64)
	if res["ok"] != true || res["delivered"] != int64(1) || clearSeq <= annotationSeq {
		t.Fatalf("overlay.annotate clear result = %#v", res)
	}
	cleared := waitUIParams(t, uiConn, "ui.overlayAnnotation", func(p map[string]any) bool {
		return paramsSeq(p) == clearSeq
	})
	if cleared["clear"] != true {
		t.Fatalf("cleared annotation = %#v", cleared)
	}
	if clearedGraphics, _ := cleared["graphics"].([]any); len(clearedGraphics) != 0 {
		t.Fatalf("cleared annotation graphics = %#v", cleared["graphics"])
	}
}

func TestOverlayAgentWithoutUISucceedsWithZeroDelivery(t *testing.T) {
	h := newV2OverlayHarness(t)
	id := h.send("cursor.move", map[string]any{"version": 1, "x": 5, "y": 6})
	res := h.peer.waitResult(t, id).(map[string]any)
	if res["ok"] != true || res["delivered"] != int64(0) || res["moveId"].(int64) <= 0 {
		t.Fatalf("cursor.move without UI = %#v", res)
	}
	id = h.send("overlay.annotate", map[string]any{
		"version":  1,
		"graphics": []any{map[string]any{"kind": "circle", "anchor": map[string]any{"kind": "windowPoint", "x": 1, "y": 2}}},
	})
	res = h.peer.waitResult(t, id).(map[string]any)
	if res["ok"] != true || res["delivered"] != int64(0) || res["seq"].(int64) <= 0 {
		t.Fatalf("overlay.annotate without UI = %#v", res)
	}
	id = h.send("cursor.stop", map[string]any{"version": 1})
	res = h.peer.waitResult(t, id).(map[string]any)
	if res["ok"] != true || res["delivered"] != int64(0) {
		t.Fatalf("cursor.stop without UI = %#v", res)
	}
}

func TestUIStopRequiresV2Session(t *testing.T) {
	// No active session.
	hNo := newRTTestHarness(t)
	initID := hNo.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	hNo.peer.waitResult(t, initID)
	uiPCNo, uiConnNo := hNo.addUI()
	sendUIStopRequest(t, uiPCNo, "800", map[string]any{"version": 1})
	if code := uiFrameOcuCode(waitUIFrameByID(t, uiConnNo, "800")); code != "session/invalid_state" {
		t.Fatalf("no-session ui.stop code = %s", code)
	}

	// v0.1 session.
	h1 := newRTTestHarness(t)
	h1.initAndStart()
	uiPC1, uiConn1 := h1.addUI()
	sendUIStopRequest(t, uiPC1, "801", map[string]any{"version": 1})
	if code := uiFrameOcuCode(waitUIFrameByID(t, uiConn1, "801")); code != "protocol/unsupported_method" {
		t.Fatalf("v0.1 ui.stop code = %s", code)
	}
}

func TestUIStopStopsMediaAndIsIdempotent(t *testing.T) {
	h := newV2OverlayHarness(t)
	uiPC, uiConn, helper, _ := startRealtimeMediaForTest(t, h)

	// Capture start shows the stop pill exactly once.
	chrome := waitUIParams(t, uiConn, "ui.chrome", func(p map[string]any) bool {
		stop, _ := p["stop"].(map[string]any)
		return stop != nil && stop["visible"] == true
	})
	if fmt.Sprint(chrome["version"]) != "1" {
		t.Fatalf("ui.chrome = %#v", chrome)
	}

	sendUIStopRequest(t, uiPC, "950", map[string]any{"version": 1})
	resFrame := waitUIFrameByID(t, uiConn, "950")
	resObj, _ := resFrame["result"].(map[string]any)
	if resObj["ok"] != true || fmt.Sprint(resObj["version"]) != "1" {
		t.Fatalf("ui.stop result = %#v", resFrame)
	}
	helper.mu.Lock()
	shutdownCalls := helper.shutdownCalls
	helper.mu.Unlock()
	if shutdownCalls != 1 {
		t.Fatalf("ui.stop helper shutdown calls = %d, want 1", shutdownCalls)
	}
	stateID := h.send("media.state", map[string]any{})
	stateRes := h.peer.waitResult(t, stateID).(map[string]any)
	if stateRes["state"] != "stopped" {
		t.Fatalf("media.state after ui.stop = %#v", stateRes["state"])
	}
	waitUIParams(t, uiConn, "ui.chrome", func(p map[string]any) bool {
		stop, _ := p["stop"].(map[string]any)
		return stop != nil && stop["visible"] == false
	})

	// Repeating ui.stop is harmless: acknowledged, no second helper shutdown.
	sendUIStopRequest(t, uiPC, "951", map[string]any{"version": 1})
	resFrame = waitUIFrameByID(t, uiConn, "951")
	resObj, _ = resFrame["result"].(map[string]any)
	if resObj["ok"] != true {
		t.Fatalf("repeated ui.stop result = %#v", resFrame)
	}
	helper.mu.Lock()
	shutdownCalls = helper.shutdownCalls
	helper.mu.Unlock()
	if shutdownCalls != 1 {
		t.Fatalf("repeated ui.stop shut the helper down again: %d", shutdownCalls)
	}

	// Closed schema validation.
	sendUIStopRequest(t, uiPC, "952", map[string]any{"version": 2})
	if code := uiFrameOcuCode(waitUIFrameByID(t, uiConn, "952")); code != "protocol/invalid_params" {
		t.Fatalf("ui.stop version 2 code = %s", code)
	}
	sendUIStopRequest(t, uiPC, "953", map[string]any{"version": 1, "extra": true})
	if code := uiFrameOcuCode(waitUIFrameByID(t, uiConn, "953")); code != "protocol/invalid_params" {
		t.Fatalf("ui.stop unknown field code = %s", code)
	}
}

func TestOverlayAgentStateClearedAtTurnAndSessionEnd(t *testing.T) {
	h := newV2OverlayHarness(t)
	_, uiConn := h.addUI()

	show := func() {
		moveID := h.send("cursor.move", map[string]any{"version": 1, "x": 5, "y": 6})
		h.peer.waitResult(t, moveID)
		annID := h.send("overlay.annotate", map[string]any{
			"version":  1,
			"graphics": []any{map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "windowPoint", "x": 1, "y": 2}}},
		})
		h.peer.waitResult(t, annID)
	}

	show()
	h.notify("notifications/turn-ended", nil)
	hide := waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return p["visible"] == false
	})
	if hide["state"] != "hidden" {
		t.Fatalf("turn-end cursor = %#v", hide)
	}
	clear := waitUIParams(t, uiConn, "ui.overlayAnnotation", func(p map[string]any) bool {
		return p["clear"] == true
	})
	if graphics, _ := clear["graphics"].([]any); len(graphics) != 0 {
		t.Fatalf("turn-end annotation = %#v", clear)
	}
	minCursorSeq := paramsSeq(hide)
	minAnnotationSeq := paramsSeq(clear)

	// Session stop clears the surfaces again and never leaks them past end.
	show()
	stopID := h.send("session.stop", map[string]any{"commandId": "stop-overlay"})
	if _, ok := h.peer.waitResult(t, stopID).(map[string]any); !ok {
		t.Fatal("session.stop result is not an object")
	}
	hide = waitUIParams(t, uiConn, "ui.agentCursor", func(p map[string]any) bool {
		return p["visible"] == false && paramsSeq(p) > minCursorSeq
	})
	if hide["state"] != "hidden" {
		t.Fatalf("session-end cursor = %#v", hide)
	}
	clear = waitUIParams(t, uiConn, "ui.overlayAnnotation", func(p map[string]any) bool {
		return p["clear"] == true && paramsSeq(p) > minAnnotationSeq
	})
	if graphics, _ := clear["graphics"].([]any); len(graphics) != 0 {
		t.Fatalf("session-end annotation = %#v", clear)
	}
}
