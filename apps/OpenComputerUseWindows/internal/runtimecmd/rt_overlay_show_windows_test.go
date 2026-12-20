//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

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
