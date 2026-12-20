//go:build windows

package runtimecmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func sendUISetThinkingSummaryRequest(t *testing.T, pc *pipeConn, id string, params map[string]any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal ui.setThinkingSummary request: %v", err)
	}
	pc.handleUIRequest(WireFrame{
		HasID:  true,
		ID:     json.RawMessage(id),
		Method: "ui.setThinkingSummary",
		Params: raw,
	})
}

func countUIThinkingSummaryNotifications(conn *captureConn) int {
	count := 0
	for _, frame := range conn.lines() {
		if frame["method"] == "ui.overlayThinkingSummary" {
			count++
		}
	}
	return count
}

func expectUIThinkingSummaryLimitations(t *testing.T, field any, policy string) {
	t.Helper()
	var items []string
	switch typed := field.(type) {
	case []string:
		items = typed
	case []any:
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				t.Fatalf("limitations item = %#v (%T), want string", item, item)
			}
			items = append(items, text)
		}
	default:
		t.Fatalf("limitations = %#v (%T), want array", field, field)
	}
	if policy == thinkingSummaryOff {
		if len(items) != 1 || items[0] != thinkingSummaryUnavailableCode {
			t.Fatalf("limitations = %#v, want [%s]", items, thinkingSummaryUnavailableCode)
		}
		return
	}
	if len(items) != 0 {
		t.Fatalf("limitations = %#v, want []", items)
	}
}

func expectUISetThinkingSummaryResult(t *testing.T, conn *captureConn, id, policy string, applied bool) map[string]any {
	t.Helper()
	frame := waitUIFrameByID(t, conn, id)
	if code := uiFrameOcuCode(frame); code != "" {
		t.Fatalf("ui.setThinkingSummary %s returned error %s: %#v", id, code, frame)
	}
	res, ok := frame["result"].(map[string]any)
	if !ok {
		t.Fatalf("ui.setThinkingSummary %s result is not an object: %#v", id, frame)
	}
	expectUISetThinkingSummaryResultMap(t, res, id, policy, applied)
	return res
}

func expectUISetThinkingSummaryResultMap(t *testing.T, res map[string]any, id, policy string, applied bool) {
	t.Helper()
	if res["ok"] != true || fmt.Sprint(res["version"]) != "1" {
		t.Fatalf("ui.setThinkingSummary %s result envelope = %#v", id, res)
	}
	if res["policy"] != policy {
		t.Fatalf("ui.setThinkingSummary %s policy = %#v, want %q (result=%#v)", id, res["policy"], policy, res)
	}
	gotApplied, ok := res["applied"].(bool)
	if !ok || gotApplied != applied {
		t.Fatalf("ui.setThinkingSummary %s applied = %#v, want %v (result=%#v)", id, res["applied"], applied, res)
	}
	expectUIThinkingSummaryLimitations(t, res["limitations"], policy)
	if len(res) != 5 {
		t.Fatalf("ui.setThinkingSummary %s result fields = %#v, want closed 5 fields", id, res)
	}
	for _, key := range []string{"ok", "version", "policy", "applied", "limitations"} {
		if _, ok := res[key]; !ok {
			t.Fatalf("ui.setThinkingSummary %s result missing %q: %#v", id, key, res)
		}
	}
}

func expectUIThinkingSummaryNotification(t *testing.T, conn *captureConn, policy string) {
	t.Helper()
	frame := conn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayThinkingSummary" && ok && params["policy"] == policy
	})
	params, ok := frame["params"].(map[string]any)
	if !ok {
		t.Fatalf("ui.overlayThinkingSummary params = %#v", frame["params"])
	}
	if fmt.Sprint(params["version"]) != "1" || params["policy"] != policy {
		t.Fatalf("ui.overlayThinkingSummary params = %#v", params)
	}
	expectUIThinkingSummaryLimitations(t, params["limitations"], policy)
	if len(params) != 3 {
		t.Fatalf("ui.overlayThinkingSummary params fields = %#v, want closed 3 fields", params)
	}
}

func TestUIThinkingSummaryDefaultToggleNotifications(t *testing.T) {
	h := newRTTestHarness(t)
	if got := h.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("new server policy = %q, want auto", got)
	}
	uiPC, uiConn := h.addUI()

	// Setting the default auto is an idempotent no-op with no notification.
	sendUISetThinkingSummaryRequest(t, uiPC, "900", map[string]any{"version": 1, "policy": "auto"})
	expectUISetThinkingSummaryResult(t, uiConn, "900", thinkingSummaryAuto, false)
	if count := countUIThinkingSummaryNotifications(uiConn); count != 0 {
		t.Fatalf("default auto emitted %d notification(s), want 0", count)
	}

	// off applies once and broadcasts the closed notification.
	sendUISetThinkingSummaryRequest(t, uiPC, "901", map[string]any{"version": 1, "policy": "off"})
	expectUISetThinkingSummaryResult(t, uiConn, "901", thinkingSummaryOff, true)
	expectUIThinkingSummaryNotification(t, uiConn, thinkingSummaryOff)
	if got := h.server.currentThinkingSummaryPolicy(); got != thinkingSummaryOff {
		t.Fatalf("server policy after off = %q, want off", got)
	}

	// Repeating off is idempotent and emits no second notification.
	sendUISetThinkingSummaryRequest(t, uiPC, "902", map[string]any{"version": 1, "policy": "off"})
	expectUISetThinkingSummaryResult(t, uiConn, "902", thinkingSummaryOff, false)
	if count := countUIThinkingSummaryNotifications(uiConn); count != 1 {
		t.Fatalf("repeated off notification count = %d, want 1", count)
	}

	// auto restores and notifies; repeating it is idempotent.
	sendUISetThinkingSummaryRequest(t, uiPC, "903", map[string]any{"version": 1, "policy": "auto"})
	expectUISetThinkingSummaryResult(t, uiConn, "903", thinkingSummaryAuto, true)
	expectUIThinkingSummaryNotification(t, uiConn, thinkingSummaryAuto)
	sendUISetThinkingSummaryRequest(t, uiPC, "904", map[string]any{"version": 1, "policy": "auto"})
	expectUISetThinkingSummaryResult(t, uiConn, "904", thinkingSummaryAuto, false)
	if count := countUIThinkingSummaryNotifications(uiConn); count != 2 {
		t.Fatalf("total toggle notifications = %d, want 2", count)
	}
}

func TestUISetThinkingSummaryValidationRoleAndLegacy(t *testing.T) {
	h := newRTTestHarness(t)
	uiPC, uiConn := h.addUI()

	invalid := []struct {
		name   string
		params map[string]any
	}{
		{"missing version", map[string]any{"policy": "off"}},
		{"version 2", map[string]any{"version": 2, "policy": "off"}},
		{"version 0", map[string]any{"version": 0, "policy": "off"}},
		{"version string", map[string]any{"version": "1", "policy": "off"}},
		{"version null", map[string]any{"version": nil, "policy": "off"}},
		{"version fraction", map[string]any{"version": 1.5, "policy": "off"}},
		{"missing policy", map[string]any{"version": 1}},
		{"policy null", map[string]any{"version": 1, "policy": nil}},
		{"policy number", map[string]any{"version": 1, "policy": 1}},
		{"policy bool", map[string]any{"version": 1, "policy": false}},
		{"policy empty", map[string]any{"version": 1, "policy": ""}},
		{"policy uppercase", map[string]any{"version": 1, "policy": "OFF"}},
		{"policy padded", map[string]any{"version": 1, "policy": " off "}},
		{"policy unknown", map[string]any{"version": 1, "policy": "on"}},
		{"unknown field", map[string]any{"version": 1, "policy": "off", "extra": true}},
	}
	for i, tc := range invalid {
		id := fmt.Sprintf("91%02d", i)
		sendUISetThinkingSummaryRequest(t, uiPC, id, tc.params)
		frame := waitUIFrameByID(t, uiConn, id)
		if code := uiFrameOcuCode(frame); code != "protocol/invalid_params" {
			t.Fatalf("invalid %s error = %q (%#v), want protocol/invalid_params", tc.name, code, frame)
		}
		if _, hasResult := frame["result"]; hasResult {
			t.Fatalf("invalid %s error frame carried result: %#v", tc.name, frame)
		}
		if got := h.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
			t.Fatalf("invalid %s changed policy to %q", tc.name, got)
		}
	}
	if count := countUIThinkingSummaryNotifications(uiConn); count != 0 {
		t.Fatalf("invalid requests emitted %d notification(s)", count)
	}

	// Controller role rejects ui.setThinkingSummary as unsupported on both
	// v0.2 and v0.1 without changing policy.
	hV2 := newRTTestHarness(t)
	initV2AndStartSession(t, hV2)
	v2ID := hV2.send("ui.setThinkingSummary", map[string]any{"version": 1, "policy": "off"})
	if rtErr := hV2.peer.waitError(t, v2ID); rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.2 controller ui.setThinkingSummary error = %#v, want protocol/unsupported_method", rtErr)
	}
	if got := hV2.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("controller request changed v0.2 server policy to %q", got)
	}

	hV1 := newRTTestHarness(t)
	hV1.initAndStart()
	v1ID := hV1.send("ui.setThinkingSummary", map[string]any{"version": 1, "policy": "off"})
	if rtErr := hV1.peer.waitError(t, v1ID); rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.1 controller ui.setThinkingSummary error = %#v, want protocol/unsupported_method", rtErr)
	}
	if got := hV1.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("controller request changed v0.1 server policy to %q", got)
	}

	// A UI connection attached to an active v0.1 session is also rejected as
	// unsupported (v0.1 does not support the additive setting).
	uiV1PC, uiV1Conn := hV1.addUI()
	sendUISetThinkingSummaryRequest(t, uiV1PC, "920", map[string]any{"version": 1, "policy": "off"})
	frame := waitUIFrameByID(t, uiV1Conn, "920")
	if code := uiFrameOcuCode(frame); code != "protocol/unsupported_method" {
		t.Fatalf("v0.1 UI ui.setThinkingSummary error = %q (%#v), want protocol/unsupported_method", code, frame)
	}
	if got := hV1.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("v0.1 UI request changed server policy to %q", got)
	}

	// Other roles are rejected by the existing dispatcher.
	cc := &captureConn{}
	otherPC := &pipeConn{server: h.server, conn: cc, writer: bufio.NewWriter(cc), role: "observer"}
	otherPC.handleRequest(WireFrame{
		HasID:  true,
		ID:     json.RawMessage("930"),
		Method: "ui.setThinkingSummary",
		Params: json.RawMessage(`{"version":1,"policy":"off"}`),
	})
	if code := uiFrameOcuCode(waitUIFrameByID(t, cc, "930")); code != "protocol/unsupported_method" {
		t.Fatalf("other-role ui.setThinkingSummary error = %q, want protocol/unsupported_method", code)
	}
	if got := h.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("other-role request changed server policy to %q", got)
	}
}

func TestOverlayStatusThinkingSummaryPolicy(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	uiPC, uiConn := h.addUI()

	// Default auto forwards the sanitized summary unchanged and reports the
	// additive policy/limitations on the result.
	id := h.send("overlay.status", map[string]any{
		"version":         1,
		"phase":           "thinking",
		"thinkingSummary": "planning next click",
		"turnId":          3,
		"step":            2,
		"seq":             7,
		"updatedAt":       "2026-12-20T12:00:00.1234567Z",
	})
	result, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatal("overlay.status result is not an object")
	}
	if result["ok"] != true || fmt.Sprint(result["version"]) != "1" || fmt.Sprint(result["delivered"]) != "1" ||
		result["thinkingSummaryPolicy"] != thinkingSummaryAuto {
		t.Fatalf("auto overlay.status result = %#v", result)
	}
	expectUIThinkingSummaryLimitations(t, result["limitations"], thinkingSummaryAuto)
	notification := uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayStatus" && ok && params["phase"] == "thinking"
	})
	params := notification["params"].(map[string]any)
	if params["thinkingSummary"] != "planning next click" {
		t.Fatalf("auto overlay status summary = %#v", params["thinkingSummary"])
	}
	if fmt.Sprint(params["turnId"]) != "3" || fmt.Sprint(params["step"]) != "2" || fmt.Sprint(params["seq"]) != "7" {
		t.Fatalf("auto overlay status metadata = %#v", params)
	}

	// Turn runtime policy off.
	sendUISetThinkingSummaryRequest(t, uiPC, "940", map[string]any{"version": 1, "policy": "off"})
	expectUISetThinkingSummaryResult(t, uiConn, "940", thinkingSummaryOff, true)
	expectUIThinkingSummaryNotification(t, uiConn, thinkingSummaryOff)

	// Off strips thinkingSummary from the notification while preserving phase
	// and metadata, and reports policy/limitations on the result.
	offID := h.send("overlay.status", map[string]any{
		"version":         1,
		"phase":           "thinking",
		"thinkingSummary": "must not be forwarded",
		"turnId":          4,
		"step":            5,
		"seq":             9,
		"updatedAt":       "2026-12-20T12:34:56.1234567Z",
	})
	offResult, ok := h.peer.waitResult(t, offID).(map[string]any)
	if !ok {
		t.Fatal("off overlay.status result is not an object")
	}
	if offResult["ok"] != true || fmt.Sprint(offResult["version"]) != "1" || fmt.Sprint(offResult["delivered"]) != "1" ||
		offResult["thinkingSummaryPolicy"] != thinkingSummaryOff {
		t.Fatalf("off overlay.status result = %#v", offResult)
	}
	expectUIThinkingSummaryLimitations(t, offResult["limitations"], thinkingSummaryOff)

	offNotification := uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayStatus" && ok && fmt.Sprint(params["turnId"]) == "4"
	})
	offParams := offNotification["params"].(map[string]any)
	if _, has := offParams["thinkingSummary"]; has {
		t.Fatalf("off overlay status leaked summary: %#v", offParams)
	}
	if offParams["phase"] != "thinking" || fmt.Sprint(offParams["version"]) != "1" ||
		fmt.Sprint(offParams["step"]) != "5" || fmt.Sprint(offParams["seq"]) != "9" ||
		offParams["updatedAt"] != "2026-12-20T12:34:56.1234567Z" {
		t.Fatalf("off overlay status metadata changed: %#v", offParams)
	}
	if _, hasPolicy := offParams["thinkingSummaryPolicy"]; hasPolicy {
		t.Fatalf("ui.overlayStatus notification schema changed: %#v", offParams)
	}
	if _, hasLimits := offParams["limitations"]; hasLimits {
		t.Fatalf("ui.overlayStatus notification schema changed: %#v", offParams)
	}

	// auto resumes forwarding on the next genuine event.
	sendUISetThinkingSummaryRequest(t, uiPC, "941", map[string]any{"version": 1, "policy": "auto"})
	expectUISetThinkingSummaryResult(t, uiConn, "941", thinkingSummaryAuto, true)
	expectUIThinkingSummaryNotification(t, uiConn, thinkingSummaryAuto)
	autoID := h.send("overlay.status", map[string]any{
		"version":         1,
		"phase":           "thinking",
		"thinkingSummary": "restored real summary",
		"turnId":          5,
		"seq":             10,
	})
	autoResult := h.peer.waitResult(t, autoID).(map[string]any)
	if autoResult["thinkingSummaryPolicy"] != thinkingSummaryAuto {
		t.Fatalf("restored overlay.status result = %#v", autoResult)
	}
	expectUIThinkingSummaryLimitations(t, autoResult["limitations"], thinkingSummaryAuto)
	restored := uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayStatus" && ok && fmt.Sprint(params["turnId"]) == "5"
	})
	if restored["params"].(map[string]any)["thinkingSummary"] != "restored real summary" {
		t.Fatalf("restored summary = %#v", restored["params"])
	}

	// Empty or absent summary never fabricates one.
	emptyID := h.send("overlay.status", map[string]any{
		"version": 1,
		"phase":   "thinking",
		"turnId":  6,
	})
	if res, ok := h.peer.waitResult(t, emptyID).(map[string]any); !ok || res["ok"] != true {
		t.Fatalf("empty-summary overlay.status result = %#v", res)
	}
	emptyFrame := uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayStatus" && ok && fmt.Sprint(params["turnId"]) == "6"
	})
	if _, has := emptyFrame["params"].(map[string]any)["thinkingSummary"]; has {
		t.Fatalf("empty summary fabricated a value: %#v", emptyFrame["params"])
	}
}

func TestThinkingSummaryRuntimeCapabilitiesDynamic(t *testing.T) {
	// Default v0.2 environment reports auto and no unavailable limitation.
	hDefault := newRTTestHarness(t)
	initDefault := hDefault.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	initRes, ok := hDefault.peer.waitResult(t, initDefault).(map[string]any)
	if !ok {
		t.Fatal("default v0.2 initialize result is not an object")
	}
	extDefault := initRes["capabilities"].(map[string]any)["experimental"].(map[string]any)[Profile].(map[string]any)["extensions"].(map[string]any)
	if policy := extDefault["overlay"].(map[string]any)["thinkingSummaryPolicy"]; policy != thinkingSummaryAuto {
		t.Fatalf("default v0.2 thinkingSummaryPolicy = %#v, want auto", policy)
	}
	if lim := findCapabilityLimitation(extDefault, thinkingSummaryUnavailableCode); lim != nil {
		t.Fatalf("default v0.2 unexpectedly includes thinking_summary_unavailable: %#v", lim)
	}

	// Off before any session is accepted and reflected in v0.2 capabilities.
	hOff := newRTTestHarness(t)
	uiPC, uiConn := hOff.addUI()
	sendUISetThinkingSummaryRequest(t, uiPC, "950", map[string]any{"version": 1, "policy": "off"})
	expectUISetThinkingSummaryResult(t, uiConn, "950", thinkingSummaryOff, true)

	initOff := hOff.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	initOffRes, ok := hOff.peer.waitResult(t, initOff).(map[string]any)
	if !ok {
		t.Fatal("off v0.2 initialize result is not an object")
	}
	extOff := initOffRes["capabilities"].(map[string]any)["experimental"].(map[string]any)[Profile].(map[string]any)["extensions"].(map[string]any)
	if policy := extOff["overlay"].(map[string]any)["thinkingSummaryPolicy"]; policy != thinkingSummaryOff {
		t.Fatalf("off v0.2 thinkingSummaryPolicy = %#v, want off", policy)
	}
	lim := findCapabilityLimitation(extOff, thinkingSummaryUnavailableCode)
	if lim == nil || lim["severity"] != "info" || lim["message"] != thinkingSummaryUnavailableMessage {
		t.Fatalf("off v0.2 limitation = %#v", lim)
	}
	startOff := startV2Session(t, hOff)
	startExt := startOff["capabilities"].(map[string]any)["extensions"].(map[string]any)
	if policy := startExt["overlay"].(map[string]any)["thinkingSummaryPolicy"]; policy != thinkingSummaryOff {
		t.Fatalf("session.start thinkingSummaryPolicy = %#v, want off", policy)
	}
	if lim := findCapabilityLimitation(startExt, thinkingSummaryUnavailableCode); lim == nil {
		t.Fatalf("session.start capabilities missing limitation: %#v", startExt["limitations"])
	}

	// Static capability template is never mutated by dynamic reporting.
	fresh := rtproto.ExtensionCapabilities()
	freshExt := fresh["overlay"].(map[string]any)
	if _, has := freshExt["thinkingSummaryPolicy"]; has {
		t.Fatalf("static rtproto extensions mutated with dynamic policy: %#v", freshExt)
	}
	if lim := findCapabilityLimitation(fresh, thinkingSummaryUnavailableCode); lim != nil {
		t.Fatalf("static rtproto extensions mutated with dynamic limitation: %#v", lim)
	}

	// v0.1 remains unchanged even while the runtime policy is off.
	hV1 := newRTTestHarness(t)
	uiV1PC, uiV1Conn := hV1.addUI()
	sendUISetThinkingSummaryRequest(t, uiV1PC, "951", map[string]any{"version": 1, "policy": "off"})
	expectUISetThinkingSummaryResult(t, uiV1Conn, "951", thinkingSummaryOff, true)
	initV1 := hV1.send("initialize", initializeParams())
	initV1Res := hV1.peer.waitResult(t, initV1).(map[string]any)
	profileV1 := initV1Res["capabilities"].(map[string]any)["experimental"].(map[string]any)[Profile].(map[string]any)
	if _, has := profileV1["extensions"]; has {
		t.Fatalf("v0.1 capabilities unexpectedly include extensions: %#v", profileV1)
	}
	stateV1 := hV1.server.runtimeCapabilitiesForVersion(rtproto.SpecVersionV1)
	if _, has := stateV1["extensions"]; has {
		t.Fatalf("v0.1 runtime capabilities unexpectedly include extensions: %#v", stateV1)
	}
	if lim := findCapabilityLimitation(stateV1, thinkingSummaryUnavailableCode); lim != nil {
		t.Fatalf("v0.1 capabilities unexpectedly include thinking_summary_unavailable: %#v", lim)
	}

	// Fresh pipeServer resets to auto (no disk persistence).
	if got := newPipeServer("v", "t", nil).currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("fresh pipeServer policy = %q, want auto", got)
	}
}

func TestThinkingSummaryPolicyPersistsAcrossSessionsOnSameServer(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	uiPC, uiConn := h.addUI()

	sendUISetThinkingSummaryRequest(t, uiPC, "960", map[string]any{"version": 1, "policy": "off"})
	expectUISetThinkingSummaryResult(t, uiConn, "960", thinkingSummaryOff, true)
	expectUIThinkingSummaryNotification(t, uiConn, thinkingSummaryOff)

	stopID := h.send("session.stop", map[string]any{"commandId": "stop-thinking-policy"})
	if _, ok := h.peer.waitResult(t, stopID).(map[string]any); !ok {
		t.Fatal("session.stop result is not an object")
	}
	h.server.cleanupSession("session_stopped", true)

	startID := h.send("session.start", map[string]any{"commandId": "start-thinking-policy-2"})
	startRes, ok := h.peer.waitResult(t, startID).(map[string]any)
	if !ok {
		t.Fatal("second session.start result is not an object")
	}
	caps := startRes["capabilities"].(map[string]any)
	ext := caps["extensions"].(map[string]any)
	if policy := ext["overlay"].(map[string]any)["thinkingSummaryPolicy"]; policy != thinkingSummaryOff {
		t.Fatalf("new session thinkingSummaryPolicy = %#v, want off", policy)
	}
	if lim := findCapabilityLimitation(ext, thinkingSummaryUnavailableCode); lim == nil {
		t.Fatalf("new session capabilities missing limitation: %#v", ext["limitations"])
	}
	if got := h.server.currentThinkingSummaryPolicy(); got != thinkingSummaryOff {
		t.Fatalf("policy after new session = %q, want off", got)
	}

	// No active session: UI can still restore auto and the new session keeps it.
	stopID2 := h.send("session.stop", map[string]any{"commandId": "stop-thinking-policy-2"})
	if _, ok := h.peer.waitResult(t, stopID2).(map[string]any); !ok {
		t.Fatal("second session.stop result is not an object")
	}
	h.server.cleanupSession("session_stopped", true)
	sendUISetThinkingSummaryRequest(t, uiPC, "961", map[string]any{"version": 1, "policy": "auto"})
	expectUISetThinkingSummaryResult(t, uiConn, "961", thinkingSummaryAuto, true)
	expectUIThinkingSummaryNotification(t, uiConn, thinkingSummaryAuto)
	if got := h.server.currentThinkingSummaryPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("policy after no-session auto = %q, want auto", got)
	}
}
