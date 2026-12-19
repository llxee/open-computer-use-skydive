package runtimeadapters

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func intPtrOverlay(v int) *int { return &v }

func TestShowOverlayMapsRPCParamsAndResult(t *testing.T) {
	ft := newFakeTransport()
	ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 2, "version": 1, "id": "ovl-7"}, nil
	})
	adapter, err := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{StreamPrefix: "ovl"})
	if err != nil {
		t.Fatal(err)
	}
	msg := agentbackend.OverlayMessage{
		Message: &agentbackend.OverlayMessageBody{Text: "Click here", Severity: agentbackend.OverlaySeverityWarn, TTLMs: 4000},
		Graphics: []agentbackend.OverlayGraphic{
			{
				Kind:   agentbackend.OverlayGraphicArrow,
				Anchor: &agentbackend.OverlayAnchor{Kind: agentbackend.OverlayAnchorWindowPoint, X: intPtrOverlay(100), Y: intPtrOverlay(200), X2: intPtrOverlay(300), Y2: intPtrOverlay(400)},
				Label:  "search",
				TTLMs:  3000,
			},
			{
				Kind:   agentbackend.OverlayGraphicHighlight,
				Anchor: &agentbackend.OverlayAnchor{Kind: agentbackend.OverlayAnchorElement, SnapshotID: "snap_1", ElementIndex: intPtrOverlay(2)},
			},
		},
	}
	result, err := adapter.ShowOverlay(context.Background(), msg)
	if err != nil {
		t.Fatalf("ShowOverlay: %v", err)
	}
	if result.Status != agentbackend.OverlayResultStatusShown || result.Delivery != agentbackend.DeliveryDelivered || result.Delivered != 2 || result.OverlayID != "ovl-7" {
		t.Fatalf("result = %+v", result)
	}
	calls := ft.callsFor("overlay.show")
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	params := decodeRawObject(t, calls[0].Params)
	if jsonNumberString(t, params["version"]) != "1" {
		t.Fatalf("version = %v", params["version"])
	}
	message := params["message"].(map[string]any)
	if message["text"] != "Click here" || message["severity"] != "warn" || jsonNumberString(t, message["ttlMs"]) != "4000" {
		t.Fatalf("message params = %+v", message)
	}
	graphics := params["graphics"].([]any)
	if len(graphics) != 2 {
		t.Fatalf("graphics params = %+v", graphics)
	}
	g0 := graphics[0].(map[string]any)
	anchor0 := g0["anchor"].(map[string]any)
	if g0["kind"] != "arrow" || g0["label"] != "search" || anchor0["kind"] != "windowPoint" ||
		jsonNumberString(t, anchor0["x"]) != "100" || jsonNumberString(t, anchor0["x2"]) != "300" {
		t.Fatalf("graphic0 params = %+v", g0)
	}
	g1 := graphics[1].(map[string]any)
	anchor1 := g1["anchor"].(map[string]any)
	if anchor1["kind"] != "element" || anchor1["snapshotId"] != "snap_1" || jsonNumberString(t, anchor1["elementIndex"]) != "2" {
		t.Fatalf("graphic1 params = %+v", g1)
	}
	assertJSONDoesNotContain(t, "overlay params", params, "acknowledged", "user_read")
}

func TestShowOverlayReportsUIUnavailableAndErrors(t *testing.T) {
	ft := newFakeTransport()
	ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 0, "version": 1, "id": "ovl-8"}, nil
	})
	adapter, _ := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
	result, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}})
	if err != nil {
		t.Fatalf("ShowOverlay: %v", err)
	}
	if result.Status != agentbackend.OverlayResultStatusRejected || result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != agentbackend.OverlayErrorUIUnavailable {
		t.Fatalf("zero delivered result = %+v", result)
	}

	// Invalid local message is rejected before any RPC call.
	before := len(ft.callsFor("overlay.show"))
	if _, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi", TTLMs: 1}}); err == nil {
		t.Fatal("expected invalid overlay error")
	}
	if after := len(ft.callsFor("overlay.show")); after != before {
		t.Fatalf("invalid overlay still called runtime: %d -> %d", before, after)
	}

	// Malformed runtime result is rejected.
	ft2 := newFakeTransport()
	ft2.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 1, "version": 9, "id": "ovl-9"}, nil
	})
	adapter2, _ := NewAgentRuntimeAdapter(ft2, AgentRuntimeOptions{})
	if _, err := adapter2.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}}); err == nil {
		t.Fatal("expected malformed overlay.show result error")
	}

	// Closed adapter fails closed without calling runtime.
	ft3 := newFakeTransport()
	adapter3, _ := NewAgentRuntimeAdapter(ft3, AgentRuntimeOptions{})
	_ = adapter3.Close()
	if _, err := adapter3.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}}); err == nil {
		t.Fatal("expected closed adapter error")
	}
	if len(ft3.callsFor("overlay.show")) != 0 {
		t.Fatal("closed adapter must not call runtime")
	}
}
