package runtimeadapters

import (
	"context"
	"encoding/json"
	"strings"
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

func TestShowOverlayClearMapsExactParamsAndClearedResult(t *testing.T) {
	ft := newFakeTransport()
	ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 2, "version": 1}, nil
	})
	adapter, err := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{StreamPrefix: "ovlclear"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Clear: true})
	if err != nil {
		t.Fatalf("ShowOverlay(clear): %v", err)
	}
	if result.Status != agentbackend.OverlayResultStatusCleared || result.Delivery != agentbackend.DeliveryDelivered || result.Delivered != 2 || result.OverlayID != "" {
		t.Fatalf("cleared result = %+v", result)
	}
	if result.Note != agentbackend.OverlayClearedResultNote || result.ErrorCode != "" {
		t.Fatalf("cleared result note/error = %+v", result)
	}
	calls := ft.callsFor("overlay.show")
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	params := decodeRawObject(t, calls[0].Params)
	if len(params) != 2 || jsonNumberString(t, params["version"]) != "1" || params["clear"] != true {
		t.Fatalf("clear params = %+v", params)
	}
	if _, ok := params["message"]; ok {
		t.Fatalf("clear params must not carry message: %+v", params)
	}
	if _, ok := params["graphics"]; ok {
		t.Fatalf("clear params must not carry graphics: %+v", params)
	}
	assertJSONDoesNotContain(t, "clear params", params, "acknowledged", "user_read")
}

func TestShowOverlayParamsIncludeOptionalIdentityFieldsOnlyWhenSet(t *testing.T) {
	ft := newFakeTransport()
	ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 1, "version": 1, "id": "msg-1", "revision": 3}, nil
	})
	adapter, err := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	msg := agentbackend.OverlayMessage{
		Message:        &agentbackend.OverlayMessageBody{Text: "Update"},
		ID:             "msg-1",
		Revision:       intPtrOverlay(3),
		IdempotencyKey: "retry:1",
	}
	result, err := adapter.ShowOverlay(context.Background(), msg)
	if err != nil {
		t.Fatalf("ShowOverlay: %v", err)
	}
	if result.Status != agentbackend.OverlayResultStatusShown || result.Revision != 3 || result.Duplicate || result.OverlayID != "msg-1" {
		t.Fatalf("result = %+v", result)
	}
	calls := ft.callsFor("overlay.show")
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	params := decodeRawObject(t, calls[0].Params)
	if params["id"] != "msg-1" || jsonNumberString(t, params["revision"]) != "3" || params["idempotencyKey"] != "retry:1" {
		t.Fatalf("identity params = %+v", params)
	}
	if len(params) != 5 {
		t.Fatalf("expected version,id,revision,idempotencyKey,message keys only, got %+v", params)
	}

	// Legacy shape without identity fields must stay unchanged.
	ftOld := newFakeTransport()
	ftOld.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 1, "version": 1, "id": "ovl-2"}, nil
	})
	adapterOld, _ := NewAgentRuntimeAdapter(ftOld, AgentRuntimeOptions{})
	if _, err := adapterOld.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "Old"}}); err != nil {
		t.Fatalf("ShowOverlay(old): %v", err)
	}
	oldCalls := ftOld.callsFor("overlay.show")
	if len(oldCalls) != 1 {
		t.Fatalf("old calls = %d", len(oldCalls))
	}
	oldParams := decodeRawObject(t, oldCalls[0].Params)
	if len(oldParams) != 2 || jsonNumberString(t, oldParams["version"]) != "1" || oldParams["message"] == nil {
		t.Fatalf("old params shape changed = %+v", oldParams)
	}
	for _, key := range []string{"id", "revision", "idempotencyKey"} {
		if _, ok := oldParams[key]; ok {
			t.Fatalf("old params unexpectedly include %s: %+v", key, oldParams)
		}
	}
}

func TestShowOverlayDecodesRevisionAndDuplicate(t *testing.T) {
	cases := []struct {
		name     string
		payload  map[string]any
		wantRev  int
		wantDup  bool
		wantNote string
	}{
		{
			name:     "revision only",
			payload:  map[string]any{"ok": true, "delivered": 2, "version": 1, "id": "msg-1", "revision": 4},
			wantRev:  4,
			wantNote: agentbackend.OverlayRenderedResultNote,
		},
		{
			name:     "duplicate false",
			payload:  map[string]any{"ok": true, "delivered": 2, "version": 1, "id": "msg-1", "revision": 4, "duplicate": false},
			wantRev:  4,
			wantNote: agentbackend.OverlayRenderedResultNote,
		},
		{
			name:     "duplicate true",
			payload:  map[string]any{"ok": true, "delivered": 2, "version": 1, "id": "msg-1", "revision": 4, "duplicate": true},
			wantRev:  4,
			wantDup:  true,
			wantNote: agentbackend.OverlayDuplicateResultNote,
		},
		{
			name:     "duplicate true without revision",
			payload:  map[string]any{"ok": true, "delivered": 2, "version": 1, "id": "msg-1", "duplicate": true},
			wantRev:  0,
			wantDup:  true,
			wantNote: agentbackend.OverlayDuplicateResultNote,
		},
	}
	for _, tc := range cases {
		ft := newFakeTransport()
		payload := tc.payload
		ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
			return payload, nil
		})
		adapter, err := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		result, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}})
		if err != nil {
			t.Fatalf("%s: ShowOverlay: %v", tc.name, err)
		}
		if result.Status != agentbackend.OverlayResultStatusShown || result.Delivery != agentbackend.DeliveryDelivered ||
			result.Delivered != 2 || result.OverlayID != "msg-1" || result.Revision != tc.wantRev ||
			result.Duplicate != tc.wantDup || result.Note != tc.wantNote {
			t.Fatalf("%s: result = %+v", tc.name, result)
		}
		if tc.wantDup {
			if !strings.Contains(result.Note, "idempotent") || !strings.Contains(result.Note, "no new overlay notification") ||
				!strings.Contains(result.Note, "does not confirm") {
				t.Fatalf("%s: duplicate note = %q", tc.name, result.Note)
			}
		}
	}

	// Zero delivered keeps the UI-unavailable result even when duplicate is set.
	ftZero := newFakeTransport()
	ftZero.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 0, "version": 1, "id": "msg-1", "revision": 4, "duplicate": true}, nil
	})
	adapterZero, _ := NewAgentRuntimeAdapter(ftZero, AgentRuntimeOptions{})
	zeroResult, err := adapterZero.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}})
	if err != nil {
		t.Fatalf("ShowOverlay(zero): %v", err)
	}
	if zeroResult.Status != agentbackend.OverlayResultStatusRejected || zeroResult.Delivery != agentbackend.DeliveryNotStarted ||
		zeroResult.ErrorCode != agentbackend.OverlayErrorUIUnavailable {
		t.Fatalf("zero delivered result changed = %+v", zeroResult)
	}
}

func TestShowOverlayRejectsMalformedRevisionAndDuplicateResults(t *testing.T) {
	nonClearMalformed := []struct {
		name string
		raw  string
	}{
		{"unknown field", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","extra":true}`},
		{"duplicate top-level field", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":2,"revision":3}`},
		{"duplicate delivered field", `{"ok":true,"delivered":1,"delivered":1,"version":1,"id":"ovl-1"}`},
		{"revision zero", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":0}`},
		{"revision negative", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":-1}`},
		{"revision too large", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":1000001}`},
		{"revision string", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":"2"}`},
		{"revision float", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":1.5}`},
		{"revision bool", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":true}`},
		{"revision null", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","revision":null}`},
		{"revision without id", `{"ok":true,"delivered":1,"version":1,"revision":2}`},
		{"revision with empty id", `{"ok":true,"delivered":1,"version":1,"id":"","revision":2}`},
		{"revision with null id", `{"ok":true,"delivered":1,"version":1,"id":null,"revision":2}`},
		{"null id", `{"ok":true,"delivered":1,"version":1,"id":null}`},
		{"duplicate wrong type number", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","duplicate":1}`},
		{"duplicate wrong type string", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","duplicate":"true"}`},
		{"duplicate null", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1","duplicate":null}`},
	}
	for _, tc := range nonClearMalformed {
		ft := newFakeTransport()
		raw := json.RawMessage(tc.raw)
		ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
			return raw, nil
		})
		adapter, _ := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
		if _, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}}); err == nil {
			t.Fatalf("%s: expected malformed result error", tc.name)
		}
	}

	clearMalformed := []struct {
		name string
		raw  string
	}{
		{"clear id", `{"ok":true,"delivered":1,"version":1,"id":"ovl-1"}`},
		{"clear empty id", `{"ok":true,"delivered":1,"version":1,"id":""}`},
		{"clear revision", `{"ok":true,"delivered":1,"version":1,"revision":2}`},
		{"clear duplicate", `{"ok":true,"delivered":1,"version":1,"duplicate":true}`},
		{"clear unknown field", `{"ok":true,"delivered":1,"version":1,"extra":true}`},
	}
	for _, tc := range clearMalformed {
		ft := newFakeTransport()
		raw := json.RawMessage(tc.raw)
		ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
			return raw, nil
		})
		adapter, _ := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
		if _, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Clear: true}); err == nil {
			t.Fatalf("%s: expected malformed clear result error", tc.name)
		}
	}
}

func TestShowOverlayMapsDomainConflictsWithoutLeakingRawText(t *testing.T) {
	conflictCases := []struct {
		name        string
		err         error
		wantCode    string
		wantCurrent int
	}{
		{
			name: "revision conflict with current revision",
			err: &pipeRPCError{
				Code:    -32000,
				Message: "raw server text do-not-echo",
				Data: &pipeRPCErrorData{
					OcuCode: "overlay/revision_conflict",
					Details: map[string]any{
						"currentRevision": float64(4),
						"text":            "raw-detail-text",
						"idempotencyKey":  "secret-key",
					},
				},
			},
			wantCode:    agentbackend.OverlayErrorRevisionConflict,
			wantCurrent: 4,
		},
		{
			name: "revision conflict new id current revision zero",
			err: &pipeRPCError{
				Code:    -32000,
				Message: "raw server text do-not-echo",
				Data: &pipeRPCErrorData{
					OcuCode: "overlay/revision_conflict",
					Details: map[string]any{"currentRevision": float64(0)},
				},
			},
			wantCode:    agentbackend.OverlayErrorRevisionConflict,
			wantCurrent: 0,
		},
		{
			name: "revision conflict integer detail",
			err: &pipeRPCError{
				Code: -32000,
				Data: &pipeRPCErrorData{
					OcuCode: "overlay/revision_conflict",
					Details: map[string]any{"currentRevision": 6},
				},
			},
			wantCode:    agentbackend.OverlayErrorRevisionConflict,
			wantCurrent: 6,
		},
		{
			name: "revision conflict missing current revision",
			err: &pipeRPCError{
				Code: -32000,
				Data: &pipeRPCErrorData{OcuCode: "overlay/revision_conflict"},
			},
			wantCode:    agentbackend.OverlayErrorRevisionConflict,
			wantCurrent: 0,
		},
		{
			name: "revision conflict malformed current revision",
			err: &pipeRPCError{
				Code: -32000,
				Data: &pipeRPCErrorData{
					OcuCode: "overlay/revision_conflict",
					Details: map[string]any{"currentRevision": "raw-string-detail"},
				},
			},
			wantCode:    agentbackend.OverlayErrorRevisionConflict,
			wantCurrent: 0,
		},
		{
			name: "idempotency conflict",
			err: &pipeRPCError{
				Code:    -32000,
				Message: "raw server text do-not-echo",
				Data: &pipeRPCErrorData{
					OcuCode: "overlay/idempotency_conflict",
					Details: map[string]any{
						"idempotencyKey": "secret-key",
						"digest":         "sha256-deadbeef",
						"text":           "raw-detail-text",
					},
				},
			},
			wantCode:    agentbackend.OverlayErrorIdempotencyConflict,
			wantCurrent: 0,
		},
	}
	for _, tc := range conflictCases {
		ft := newFakeTransport()
		rpcErr := tc.err
		ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, rpcErr
		})
		adapter, _ := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
		result, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{
			Message: &agentbackend.OverlayMessageBody{Text: "hi"},
			ID:      "msg-1", Revision: intPtrOverlay(2), IdempotencyKey: "retry:1",
		})
		if err != nil {
			t.Fatalf("%s: expected nil Go error, got %v", tc.name, err)
		}
		if result.Status != agentbackend.OverlayResultStatusRejected || result.Delivery != agentbackend.DeliveryNotStarted ||
			result.ErrorCode != tc.wantCode || result.CurrentRevision != tc.wantCurrent ||
			result.ErrorMessage == "" || result.Note == "" {
			t.Fatalf("%s: conflict result = %+v", tc.name, result)
		}
		if strings.Contains(result.ErrorMessage, "do-not-echo") || strings.Contains(result.ErrorMessage, "raw") ||
			strings.Contains(result.ErrorMessage, "secret") || strings.Contains(result.String(), "do-not-echo") ||
			strings.Contains(result.String(), "secret-key") {
			t.Fatalf("%s: conflict result leaked raw text: %+v", tc.name, result)
		}
		encoded, _ := json.Marshal(result)
		for _, forbidden := range []string{"do-not-echo", "raw-detail-text", "raw-string-detail", "secret-key", "sha256-deadbeef"} {
			if strings.Contains(string(encoded), forbidden) {
				t.Fatalf("%s: conflict result JSON leaked %q: %s", tc.name, forbidden, string(encoded))
			}
		}
		if len(result.ErrorMessage) > 256 {
			t.Fatalf("%s: conflict message not bounded: %d", tc.name, len(result.ErrorMessage))
		}
	}

	// Other RPC errors keep their existing error behavior.
	otherCases := []struct {
		name string
		err  error
	}{
		{
			name: "other domain error",
			err: &pipeRPCError{
				Code: -32000,
				Data: &pipeRPCErrorData{
					OcuCode: "overlay/runtime_error",
					Details: map[string]any{"currentRevision": float64(4)},
				},
			},
		},
		{
			name: "coded transport error",
			err:  &codedTestError{code: "action/denied", msg: "boom"},
		},
		{
			name: "plain transport error",
			err:  errFakeBoom,
		},
	}
	for _, tc := range otherCases {
		ft := newFakeTransport()
		rpcErr := tc.err
		ft.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, rpcErr
		})
		adapter, _ := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
		result, err := adapter.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Message: &agentbackend.OverlayMessageBody{Text: "hi"}})
		if err == nil {
			t.Fatalf("%s: expected non-nil error, got result %+v", tc.name, result)
		}
		if ErrorCode(err) != CodeTransport {
			t.Fatalf("%s: ErrorCode = %q, want %q", tc.name, ErrorCode(err), CodeTransport)
		}
		if result.Status != "" || result.ErrorCode != "" || result.CurrentRevision != 0 {
			t.Fatalf("%s: unexpected result for non-conflict error: %+v", tc.name, result)
		}
	}
}

func TestShowOverlayClearRejectsMixedBeforeRPCAndMalformedResults(t *testing.T) {
	ft := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(ft, AgentRuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Mixed clear/body is rejected by local normalization before any RPC.
	mixed := []agentbackend.OverlayMessage{
		{Clear: true, Message: &agentbackend.OverlayMessageBody{Text: "hi"}},
		{Clear: true, Graphics: []agentbackend.OverlayGraphic{{Kind: agentbackend.OverlayGraphicRect, Anchor: &agentbackend.OverlayAnchor{Kind: agentbackend.OverlayAnchorWindowPoint, X: intPtrOverlay(1), Y: intPtrOverlay(1)}}}},
	}
	for _, msg := range mixed {
		if _, err := adapter.ShowOverlay(context.Background(), msg); err == nil {
			t.Fatalf("expected mixed clear rejection for %+v", msg)
		}
	}
	if calls := len(ft.callsFor("overlay.show")); calls != 0 {
		t.Fatalf("mixed clear must not call runtime, calls = %d", calls)
	}

	// Clear with zero delivered reports UI unavailable.
	ftZero := newFakeTransport()
	ftZero.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "delivered": 0, "version": 1}, nil
	})
	adapterZero, _ := NewAgentRuntimeAdapter(ftZero, AgentRuntimeOptions{})
	zeroResult, err := adapterZero.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Clear: true})
	if err != nil {
		t.Fatalf("ShowOverlay(clear zero): %v", err)
	}
	if zeroResult.Status != agentbackend.OverlayResultStatusRejected || zeroResult.Delivery != agentbackend.DeliveryNotStarted || zeroResult.ErrorCode != agentbackend.OverlayErrorUIUnavailable {
		t.Fatalf("clear zero delivered result = %+v", zeroResult)
	}

	// Clear result with unexpected non-empty id or unknown field is malformed.
	malformedResults := []map[string]any{
		{"ok": true, "delivered": 1, "version": 1, "id": "ovl-1"},
		{"ok": true, "delivered": 1, "version": 1, "extra": true},
	}
	for _, payload := range malformedResults {
		ftBad := newFakeTransport()
		ftBad.handle("overlay.show", func(ctx context.Context, params json.RawMessage) (any, error) {
			return payload, nil
		})
		adapterBad, _ := NewAgentRuntimeAdapter(ftBad, AgentRuntimeOptions{})
		if _, err := adapterBad.ShowOverlay(context.Background(), agentbackend.OverlayMessage{Clear: true}); err == nil {
			t.Fatalf("expected malformed clear result error for %+v", payload)
		}
	}
}
