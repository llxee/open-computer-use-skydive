//go:build windows

package runtimecmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func TestOverlayStatusRequiresV2AndValidates(t *testing.T) {
	// v0.1 is frozen: overlay.status must be rejected as unsupported.
	h1 := newRTTestHarness(t)
	h1.initAndStart()
	errID := h1.send("overlay.status", map[string]any{
		"version": 1,
		"phase":   "waiting_ft",
	})
	rtErr := h1.peer.waitError(t, errID)
	if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
		t.Fatalf("v0.1 overlay.status error = %#v", rtErr)
	}

	h2 := newRTTestHarness(t)
	initID := h2.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h2.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("v0.2 initialize result is not an object")
	}
	startV2Session(t, h2)

	invalidPayloads := []map[string]any{
		{"version": 2, "phase": "waiting_ft"},
		{"version": 1, "phase": "bogus"},
		{"version": 1},
		{"phase": "waiting_ft"},
		{"version": 1, "phase": "thinking", "extra": true},
		{"version": 1, "phase": "thinking", "thinkingSummary": 42},
		{"version": 1, "phase": "thinking", "turnId": -1},
		{"version": 1, "phase": "thinking", "step": 1.5},
		{"version": 1, "phase": "thinking", "seq": "1"},
		{"version": 1, "phase": "thinking", "thinkingSummary": strings.Repeat("x", 2000)},
		{"version": 1, "phase": "waiting_ft", "updatedAt": "not-a-time"},
	}
	for _, payload := range invalidPayloads {
		id := h2.send("overlay.status", payload)
		rtErr := h2.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" {
			t.Fatalf("payload %#v error = %#v", payload, rtErr)
		}
	}
}

func TestOverlayStatusForwardsSanitizedNotificationToUIs(t *testing.T) {
	h := newRTTestHarness(t)
	initID := h.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h.peer.waitResult(t, initID).(map[string]any); !ok {
		t.Fatal("v0.2 initialize result is not an object")
	}
	startV2Session(t, h)
	_, uiConn := h.addUI()

	id := h.send("overlay.status", map[string]any{
		"version":         1,
		"phase":           "thinking",
		"thinkingSummary": "checking sk-secret-overlay-123 password=hunter2\nnext",
		"turnId":          3,
		"step":            2,
		"seq":             7,
		"updatedAt":       "2026-12-20T12:00:00.1234567Z",
	})
	result, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatal("overlay.status result is not an object")
	}
	if result["ok"] != true || fmt.Sprint(result["version"]) != "1" || fmt.Sprint(result["delivered"]) != "1" {
		t.Fatalf("unexpected overlay.status result: %#v", result)
	}

	frame := uiConn.waitFor(t, func(obj map[string]any) bool {
		return obj["method"] == "ui.overlayStatus"
	})
	params, ok := frame["params"].(map[string]any)
	if !ok {
		t.Fatalf("overlay notification params = %#v", frame["params"])
	}
	if params["phase"] != "thinking" || fmt.Sprint(params["version"]) != "1" {
		t.Fatalf("overlay notification = %#v", params)
	}
	if fmt.Sprint(params["turnId"]) != "3" || fmt.Sprint(params["step"]) != "2" || fmt.Sprint(params["seq"]) != "7" {
		t.Fatalf("overlay notification metadata = %#v", params)
	}
	if _, ok := params["updatedAt"].(string); !ok {
		t.Fatalf("overlay notification missing updatedAt: %#v", params)
	}
	summary, _ := params["thinkingSummary"].(string)
	if summary == "" {
		t.Fatalf("thinking summary was dropped unexpectedly: %#v", params)
	}
	for _, leak := range []string{"sk-secret-overlay-123", "hunter2", "\n"} {
		if strings.Contains(summary, leak) {
			t.Fatalf("thinking summary leaked %q: %q", leak, summary)
		}
	}

	// Non-thinking phases never carry a summary.
	id2 := h.send("overlay.status", map[string]any{
		"version":         1,
		"phase":           "designing_action",
		"thinkingSummary": "must be dropped",
	})
	if res, ok := h.peer.waitResult(t, id2).(map[string]any); !ok || res["ok"] != true {
		t.Fatalf("designing_action result = %#v", res)
	}
	frameDesign := uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayStatus" && ok && params["phase"] == "designing_action"
	})
	paramsDesign := frameDesign["params"].(map[string]any)
	if _, has := paramsDesign["thinkingSummary"]; has {
		t.Fatalf("designing_action notification must not carry summary: %#v", paramsDesign)
	}

	// Closed notification hides promptly and needs no summary/metadata.
	id3 := h.send("overlay.status", map[string]any{
		"version": 1,
		"phase":   "closed",
	})
	if res, ok := h.peer.waitResult(t, id3).(map[string]any); !ok || res["ok"] != true {
		t.Fatalf("closed result = %#v", res)
	}
	uiConn.waitFor(t, func(obj map[string]any) bool {
		params, ok := obj["params"].(map[string]any)
		return obj["method"] == "ui.overlayStatus" && ok && params["phase"] == "closed"
	})
}
