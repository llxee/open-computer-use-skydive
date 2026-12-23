package runtimeadapters

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func appendOKResponse() map[string]any {
	return map[string]any{"acceptedAppendSeq": 0, "parsedCount": 1, "queueDepth": 1}
}

func finishOKResponse(streamID string) map[string]any {
	return map[string]any{
		"streamId":          streamID,
		"state":             "finished",
		"acceptedAppendSeq": 0,
		"finalAppendSeq":    0,
		"parsedCount":       1,
		"queueDepth":        0,
	}
}

func installAppendFinishOK(fake *fakeTransport) {
	fake.handle("actions.append", func(ctx context.Context, params json.RawMessage) (any, error) {
		return appendOKResponse(), nil
	})
}

func TestSubmitActionSuccessUnicodeAndStreamSequencing(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	installAppendFinishOK(fake)
	fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
		p := decodeRawObject(t, params)
		streamID, _ := p["streamId"].(string)
		result, err := json.Marshal(map[string]any{
			"actionId":  streamID + ":0",
			"streamId":  streamID,
			"actionSeq": 0,
			"status":    "ok",
			"delivery":  "delivered",
		})
		if err != nil {
			return nil, err
		}
		fake.emit(Notification{Method: "notifications/action.result", Params: result})
		return finishOKResponse(streamID), nil
	})

	text := "é 你好 😀\nline2 \"quote\" {\"type\":\"click\"}\n"
	action := agentbackend.Action{
		ID:     "turn-1-step-0",
		TurnID: 1,
		Step:   0,
		Type:   agentbackend.ActionTypeText,
		Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 2},
		Params: map[string]any{"text": text},
	}
	result, err := adapter.SubmitAction(context.Background(), action)
	if err != nil {
		t.Fatalf("SubmitAction: %v", err)
	}
	if result.ActionID != action.ID || result.Status != agentbackend.ActionStatusDelivered || result.Delivery != agentbackend.DeliveryDelivered {
		t.Fatalf("unexpected result: %+v", result)
	}

	appendCalls := fake.callsFor("actions.append")
	finishCalls := fake.callsFor("actions.finish")
	if len(appendCalls) != 1 || len(finishCalls) != 1 {
		t.Fatalf("append calls = %d, finish calls = %d, want 1 each", len(appendCalls), len(finishCalls))
	}
	appendParams := decodeRawObject(t, appendCalls[0].Params)
	if appendParams["streamId"] != "agent-1" {
		t.Fatalf("streamId = %v, want agent-1", appendParams["streamId"])
	}
	if got := jsonNumberString(t, appendParams["appendSeq"]); got != "0" {
		t.Fatalf("appendSeq = %s, want 0", got)
	}
	delta, ok := appendParams["delta"].(string)
	if !ok {
		t.Fatalf("delta is not a string: %T", appendParams["delta"])
	}
	if !utf8.ValidString(delta) {
		t.Fatal("delta is not valid UTF-8")
	}
	// Only the NDJSON line terminator may be a raw newline; the embedded text
	// newline and injected JSON must be escaped by JSON serialization.
	if strings.Count(delta, "\n") != 1 || !strings.HasSuffix(delta, "\n") {
		t.Fatalf("delta must be one line plus a single terminator: %q", delta)
	}
	line := strings.TrimSuffix(delta, "\n")
	if strings.ContainsAny(line, "\r\n") {
		t.Fatalf("serialized action line contains a raw newline: %q", line)
	}
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("delta line is not valid JSON: %v", err)
	}
	if len(wire) != 3 {
		t.Fatalf("wire action keys = %v, want exactly type/target/params", wire)
	}
	if wire["type"] != "type_text" {
		t.Fatalf("wire type = %v", wire["type"])
	}
	for _, forbidden := range []string{"id", "turnId", "step"} {
		if _, present := wire[forbidden]; present {
			t.Fatalf("wire action must not include %q", forbidden)
		}
	}
	params, _ := wire["params"].(map[string]any)
	if params["text"] != text {
		t.Fatalf("wire text = %q, want %q", params["text"], text)
	}

	finishParams := decodeRawObject(t, finishCalls[0].Params)
	if finishParams["streamId"] != "agent-1" {
		t.Fatalf("finish streamId = %v", finishParams["streamId"])
	}
	if got := jsonNumberString(t, finishParams["finalAppendSeq"]); got != "0" {
		t.Fatalf("finalAppendSeq = %s, want 0", got)
	}

	// A second action gets a fresh stream and does not reuse the first.
	second := agentbackend.Action{
		ID:     "turn-1-step-1",
		Type:   agentbackend.ActionClick,
		Target: map[string]any{"kind": "element", "snapshotId": "snap_2", "elementIndex": 0},
		Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	result, err = adapter.SubmitAction(context.Background(), second)
	if err != nil {
		t.Fatalf("SubmitAction second: %v", err)
	}
	if result.ActionID != second.ID || result.Status != agentbackend.ActionStatusDelivered {
		t.Fatalf("second result = %+v", result)
	}
	appendCalls = fake.callsFor("actions.append")
	if len(appendCalls) != 2 {
		t.Fatalf("append calls = %d, want 2", len(appendCalls))
	}
	secondParams := decodeRawObject(t, appendCalls[1].Params)
	if secondParams["streamId"] != "agent-2" {
		t.Fatalf("second streamId = %v, want agent-2", secondParams["streamId"])
	}
	if got := jsonNumberString(t, secondParams["appendSeq"]); got != "0" {
		t.Fatalf("second appendSeq = %s, want 0", got)
	}
	finishCalls = fake.callsFor("actions.finish")
	if len(finishCalls) != 2 || decodeRawObject(t, finishCalls[1].Params)["streamId"] != "agent-2" {
		t.Fatalf("second finish call mismatch")
	}
}

func TestSubmitActionConsentRequiredAndEventMapping(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := adapter.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}

	expiresAt := time.Date(2026, 12, 20, 12, 1, 0, 0, time.UTC)
	installAppendFinishOK(fake)
	fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
		p := decodeRawObject(t, params)
		streamID, _ := p["streamId"].(string)
		rawParams, err := json.Marshal(map[string]any{
			"sessionId":     "sess-1",
			"epoch":         1,
			"consentId":     "consent-1",
			"actionId":      streamID + ":0",
			"summary":       "SECRET consent summary value",
			"target":        map[string]any{"name": "SECRET target label"},
			"impactPreview": "SECRET impact preview",
			"risk":          "write_click",
			"expiresAt":     expiresAt.Format(time.RFC3339),
		})
		if err != nil {
			return nil, err
		}
		fake.emit(Notification{Method: "notifications/consent.required", Params: rawParams})
		return finishOKResponse(streamID), nil
	})

	action := agentbackend.Action{
		ID:     "turn-1-step-0",
		Type:   agentbackend.ActionClick,
		Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 1},
		Params: map[string]any{"method": "auto", "button": "left"},
	}
	result, err := adapter.SubmitAction(context.Background(), action)
	if err != nil {
		t.Fatalf("SubmitAction: %v", err)
	}
	if result.ActionID != action.ID || result.Status != agentbackend.ActionStatusAwaitingConsent || result.Delivery != agentbackend.DeliveryNotStarted {
		t.Fatalf("awaiting consent result = %+v", result)
	}
	if result.Consent == nil || result.Consent.ID != "consent-1" || result.Consent.ActionID != action.ID ||
		result.Consent.Risk != "write_click" || !result.Consent.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("consent request = %+v", result.Consent)
	}
	assertJSONDoesNotContain(t, "consent result", result, "SECRET consent summary", "SECRET target label", "SECRET impact preview")

	consentEvent := waitRuntimeEvent(t, events, 2*time.Second, nil)
	if consentEvent.Kind != RuntimeEventConsentRequired || consentEvent.ConsentID != "consent-1" || consentEvent.ActionID != action.ID {
		t.Fatalf("consent event = %+v", consentEvent)
	}
	assertJSONDoesNotContain(t, "consent event", consentEvent, "SECRET consent summary", "SECRET target label", "SECRET impact preview")

	// The final runtime result resolves the pending consent and maps the
	// runtime actionId back to the agent action id.
	fake.emit(Notification{
		Method: "notifications/action.result",
		Params: json.RawMessage(`{"actionId":"agent-1:0","streamId":"agent-1","actionSeq":0,"type":"click","status":"ok","delivery":"delivered","summary":"SECRET result summary","error":{"ocuCode":"safety/example","retryable":false,"message":"redacted-safe message token=SECRETTOKEN"}}`),
	})
	resultEvent := waitRuntimeEvent(t, events, 2*time.Second, func(ev agentbackend.RuntimeEvent) bool {
		return ev.Kind == agentbackend.RuntimeEventActionResult
	})
	if resultEvent.ActionID != action.ID || resultEvent.Result == nil {
		t.Fatalf("action result event = %+v", resultEvent)
	}
	if resultEvent.Result.Status != agentbackend.ActionStatusDelivered || resultEvent.Result.Delivery != agentbackend.DeliveryDelivered {
		t.Fatalf("mapped action result = %+v", resultEvent.Result)
	}
	if resultEvent.Result.ErrorCode != "safety/example" {
		t.Fatalf("mapped error code = %q", resultEvent.Result.ErrorCode)
	}
	if !strings.Contains(resultEvent.Result.ErrorMessage, "[redacted]") {
		t.Fatalf("error message was not redacted: %q", resultEvent.Result.ErrorMessage)
	}
	assertJSONDoesNotContain(t, "result event", resultEvent, "SECRET result summary", "SECRETTOKEN")

	// The final result marks the action done; cancelling it is a no-op.
	if err := adapter.CancelAction(context.Background(), action.ID, "late_cancel"); err != nil {
		t.Fatalf("CancelAction after result: %v", err)
	}
	if calls := fake.callsFor("actions.cancel"); len(calls) != 0 {
		t.Fatalf("unexpected cancel calls after final result: %d", len(calls))
	}
}

func TestSubmitActionPreDispatchFailures(t *testing.T) {
	t.Run("invalid unicode", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		action := agentbackend.Action{ID: "a-1", Type: agentbackend.ActionTypeText, Params: map[string]any{"text": "bad \xff utf8"}}
		result, err := adapter.SubmitAction(context.Background(), action)
		if err != nil {
			t.Fatalf("pre-dispatch failure must not return an error: %v", err)
		}
		if result.Status != agentbackend.ActionStatusFailed || result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != CodeInvalidUnicode || result.ActionID != action.ID {
			t.Fatalf("result = %+v", result)
		}
		if len(fake.callsSnapshot()) != 0 || fake.subscribeCount() != 0 {
			t.Fatalf("invalid action must not touch the transport")
		}
	})

	t.Run("missing type and id", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-1"})
		if err != nil || result.Status != agentbackend.ActionStatusFailed || result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != CodeInvalidParams {
			t.Fatalf("missing type result = %+v err=%v", result, err)
		}
		result, err = adapter.SubmitAction(context.Background(), agentbackend.Action{Type: agentbackend.ActionClick})
		if err != nil || result.Status != agentbackend.ActionStatusFailed || result.ErrorCode != CodeInvalidParams {
			t.Fatalf("missing id result = %+v err=%v", result, err)
		}
		if len(fake.callsSnapshot()) != 0 {
			t.Fatalf("pre-dispatch failures must not call the transport")
		}
	})

	t.Run("subscribe failure", func(t *testing.T) {
		fake := newFakeTransport()
		fake.subscribeErr = errors.New("subscribe failed with secret-token")
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-1", Type: agentbackend.ActionClick})
		if err != nil {
			t.Fatalf("pre-dispatch failure must not return error: %v", err)
		}
		if result.Status != agentbackend.ActionStatusFailed || result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != CodeTransport {
			t.Fatalf("subscribe failure result = %+v", result)
		}
		if len(fake.callsFor("actions.append")) != 0 {
			t.Fatal("append must not be called when subscription fails")
		}
		if strings.Contains(result.ErrorMessage, "secret-token") {
			t.Fatalf("result leaked subscription error text: %q", result.ErrorMessage)
		}
	})

	t.Run("duplicate action id", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		installAppendFinishOK(fake)
		fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
			p := decodeRawObject(t, params)
			streamID, _ := p["streamId"].(string)
			fake.emit(Notification{Method: "notifications/action.result", Params: json.RawMessage(`{"actionId":"` + streamID + `:0","status":"ok","delivery":"delivered"}`)})
			return finishOKResponse(streamID), nil
		})
		action := agentbackend.Action{ID: "dup-1", Type: agentbackend.ActionClick}
		if res, err := adapter.SubmitAction(context.Background(), action); err != nil || res.Status != agentbackend.ActionStatusDelivered {
			t.Fatalf("first submit = %+v err=%v", res, err)
		}
		result, err := adapter.SubmitAction(context.Background(), action)
		if err != nil || result.Status != agentbackend.ActionStatusFailed || result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != CodeInvalidParams {
			t.Fatalf("duplicate submit = %+v err=%v", result, err)
		}
		if got := len(fake.callsFor("actions.append")); got != 1 {
			t.Fatalf("append calls = %d, want 1", got)
		}
	})
}

func TestSubmitActionTransportAndResponseErrors(t *testing.T) {
	t.Run("append transport error", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		appendErr := errors.New("append failed token=appendsecret")
		fake.handle("actions.append", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, appendErr
		})
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{"cancelledActionIds": []string{}, "releasedHeldInputs": []any{}}, nil
		})
		result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-err", Type: agentbackend.ActionClick})
		if err == nil {
			t.Fatalf("expected error, got result %+v", result)
		}
		if !errors.Is(err, ErrTransport) || !errors.Is(err, appendErr) || ErrorCode(err) != CodeTransport {
			t.Fatalf("append error = %v", err)
		}
		if strings.Contains(err.Error(), "appendsecret") || strings.Contains(err.Error(), "append failed") {
			t.Fatalf("append error leaked cause: %v", err)
		}
		if got := len(fake.callsFor("actions.finish")); got != 0 {
			t.Fatalf("finish calls = %d, want 0 after append error", got)
		}
		// After an uncertain append the action may exist on the runtime, so a
		// later cancel is still forwarded.
		if err := adapter.CancelAction(context.Background(), "a-err", "cleanup"); err != nil {
			t.Fatalf("CancelAction after append error: %v", err)
		}
		cancelCalls := fake.callsFor("actions.cancel")
		if len(cancelCalls) != 1 || decodeRawObject(t, cancelCalls[0].Params)["actionId"] != "agent-1:0" {
			t.Fatalf("unexpected cancel calls after append error: %+v", cancelCalls)
		}
	})

	t.Run("append invalid action line is a known not_started rejection", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		fake.handle("actions.append", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, &pipeRPCError{
				Code:    -32602,
				Message: "Invalid action line",
				Data: &pipeRPCErrorData{
					OcuCode: "protocol/invalid_params",
					Details: map[string]any{"field": "params.direction", "reason": "invalid_value", "secret": "do-not-leak"},
				},
			}
		})
		result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-invalid-line", Type: agentbackend.ActionScroll})
		if err != nil {
			t.Fatalf("invalid action line returned uncertain error: %v", err)
		}
		if result.ActionID != "a-invalid-line" || result.Status != agentbackend.ActionStatusFailed ||
			result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != "protocol/invalid_params" {
			t.Fatalf("invalid action line result = %+v", result)
		}
		if !strings.Contains(result.ErrorMessage, "params.direction") || !strings.Contains(result.ErrorMessage, "invalid_value") ||
			strings.Contains(result.ErrorMessage, "do-not-leak") {
			t.Fatalf("invalid action line message = %q", result.ErrorMessage)
		}
		if got := len(fake.callsFor("actions.finish")); got != 0 {
			t.Fatalf("finish calls = %d, want 0 after rejected append", got)
		}
		if err := adapter.CancelAction(context.Background(), "a-invalid-line", "cleanup"); err != nil {
			t.Fatalf("CancelAction after rejected append: %v", err)
		}
		if got := len(fake.callsFor("actions.cancel")); got != 0 {
			t.Fatalf("cancel calls = %d, want 0 for rejected action line", got)
		}
	})

	t.Run("append malformed response", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		fake.handle("actions.append", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{"acceptedAppendSeq": 1, "parsedCount": 1}, nil
		})
		_, err = adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-bad-append", Type: agentbackend.ActionClick})
		if ErrorCode(err) != CodeMalformedResponse || !errors.Is(err, ErrMalformedResponse) {
			t.Fatalf("append malformed error = %v", err)
		}
		if got := len(fake.callsFor("actions.finish")); got != 0 {
			t.Fatalf("finish calls = %d, want 0", got)
		}
	})

	t.Run("finish transport error", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		installAppendFinishOK(fake)
		finishErr := errors.New("finish failed secret")
		fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, finishErr
		})
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{}, nil
		})
		result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-finish-err", Type: agentbackend.ActionClick})
		if err == nil {
			t.Fatalf("expected error, got result %+v", result)
		}
		if !errors.Is(err, ErrTransport) || !errors.Is(err, finishErr) || ErrorCode(err) != CodeTransport {
			t.Fatalf("finish error = %v", err)
		}
		if got := len(fake.callsFor("actions.append")); got != 1 {
			t.Fatalf("append calls = %d, want 1", got)
		}
		if err := adapter.CancelAction(context.Background(), "a-finish-err", "cleanup"); err != nil {
			t.Fatalf("CancelAction after finish error: %v", err)
		}
		if got := len(fake.callsFor("actions.cancel")); got != 1 {
			t.Fatalf("cancel calls = %d, want 1", got)
		}
	})

	t.Run("finish malformed response", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		installAppendFinishOK(fake)
		fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{"streamId": "wrong-stream", "state": "finished"}, nil
		})
		_, err = adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "a-bad-finish", Type: agentbackend.ActionClick})
		if ErrorCode(err) != CodeMalformedResponse || !errors.Is(err, ErrMalformedResponse) {
			t.Fatalf("finish malformed error = %v", err)
		}
	})

	t.Run("wait cancelled by context", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		installAppendFinishOK(fake)
		fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
			p := decodeRawObject(t, params)
			streamID, _ := p["streamId"].(string)
			return finishOKResponse(streamID), nil
		})
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{}, nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		result, err := adapter.SubmitAction(ctx, agentbackend.Action{ID: "a-wait-cancel", Type: agentbackend.ActionClick})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("wait error = %v (result=%+v), want DeadlineExceeded", err, result)
		}
		if err := adapter.CancelAction(context.Background(), "a-wait-cancel", "ctx_done"); err != nil {
			t.Fatalf("CancelAction after wait cancellation: %v", err)
		}
		if got := len(fake.callsFor("actions.cancel")); got != 1 {
			t.Fatalf("cancel calls = %d, want 1", got)
		}
	})
}

func submitAwaitingConsent(t *testing.T, fake *fakeTransport, adapter *AgentRuntimeAdapter, actionID string) {
	t.Helper()
	installAppendFinishOK(fake)
	fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
		p := decodeRawObject(t, params)
		streamID, _ := p["streamId"].(string)
		fake.emit(Notification{
			Method: "notifications/consent.required",
			Params: json.RawMessage(`{"consentId":"consent-1","actionId":"` + streamID + `:0","risk":"write_click"}`),
		})
		return finishOKResponse(streamID), nil
	})
	result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: actionID, Type: agentbackend.ActionClick})
	if err != nil {
		t.Fatalf("SubmitAction awaiting consent: %v", err)
	}
	if result.Status != agentbackend.ActionStatusAwaitingConsent || result.Consent == nil {
		t.Fatalf("expected awaiting consent result, got %+v", result)
	}
}

func TestCancelActionCases(t *testing.T) {
	t.Run("unknown action is a no-op", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		if err := adapter.CancelAction(context.Background(), "missing", "reason"); err != nil {
			t.Fatalf("CancelAction unknown: %v", err)
		}
		if len(fake.callsSnapshot()) != 0 {
			t.Fatalf("unknown cancel must not call the transport")
		}
	})

	t.Run("success redacts reason and is idempotent", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		submitAwaitingConsent(t, fake, adapter, "turn-1-step-0")
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{
				"cancelledActionIds": []string{},
				"inFlightActionId":   "agent-1:0",
				"releasedHeldInputs": []any{},
			}, nil
		})
		reason := "user_cancel token=supersecretvalue"
		for i := 0; i < 2; i++ {
			if err := adapter.CancelAction(context.Background(), "turn-1-step-0", reason); err != nil {
				t.Fatalf("CancelAction #%d: %v", i, err)
			}
		}
		calls := fake.callsFor("actions.cancel")
		if len(calls) != 2 {
			t.Fatalf("cancel calls = %d, want 2", len(calls))
		}
		for _, call := range calls {
			params := decodeRawObject(t, call.Params)
			if params["actionId"] != "agent-1:0" {
				t.Fatalf("cancel actionId = %v, want agent-1:0", params["actionId"])
			}
			if params["commandId"] != "cancel-agent-1:0" {
				t.Fatalf("cancel commandId = %v", params["commandId"])
			}
			gotReason, _ := params["reason"].(string)
			if gotReason != "user_cancel token=[redacted]" {
				t.Fatalf("cancel reason = %q, want redacted reason", gotReason)
			}
		}
	})

	t.Run("transport error is surfaced", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		submitAwaitingConsent(t, fake, adapter, "turn-1-step-0")
		cancelErr := errors.New("cancel failed secret")
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, cancelErr
		})
		err = adapter.CancelAction(context.Background(), "turn-1-step-0", "user_cancel")
		if !errors.Is(err, ErrTransport) || !errors.Is(err, cancelErr) || ErrorCode(err) != CodeTransport {
			t.Fatalf("cancel transport error = %v", err)
		}
	})

	t.Run("unknown action server error is a no-op", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		submitAwaitingConsent(t, fake, adapter, "turn-1-step-0")
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, &codedTestError{code: "protocol/invalid_params", msg: "unknown_action"}
		})
		if err := adapter.CancelAction(context.Background(), "turn-1-step-0", "user_cancel"); err != nil {
			t.Fatalf("unknown_action cancel error = %v, want nil", err)
		}
	})

	t.Run("malformed cancel response", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		submitAwaitingConsent(t, fake, adapter, "turn-1-step-0")
		fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
			return []any{1, 2}, nil
		})
		err = adapter.CancelAction(context.Background(), "turn-1-step-0", "user_cancel")
		if ErrorCode(err) != CodeMalformedResponse || !errors.Is(err, ErrMalformedResponse) {
			t.Fatalf("malformed cancel response error = %v", err)
		}
	})
}

func TestCancelActionWaitsForDispatch(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	installAppendFinishOK(fake)
	finishEntered := make(chan struct{})
	releaseFinish := make(chan struct{})
	fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
		p := decodeRawObject(t, params)
		streamID, _ := p["streamId"].(string)
		close(finishEntered)
		<-releaseFinish
		return finishOKResponse(streamID), nil
	})
	cancelCalled := make(chan struct{})
	fake.handle("actions.cancel", func(ctx context.Context, params json.RawMessage) (any, error) {
		close(cancelCalled)
		fake.emit(Notification{
			Method: "notifications/action.result",
			Params: json.RawMessage(`{"actionId":"agent-1:0","status":"cancelled","delivery":"not_started"}`),
		})
		return map[string]any{
			"cancelledActionIds": []string{"agent-1:0"},
			"releasedHeldInputs": []any{},
		}, nil
	})

	type submitOutcome struct {
		result agentbackend.ActionResult
		err    error
	}
	submitDone := make(chan submitOutcome, 1)
	go func() {
		result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{ID: "turn-1-step-0", Type: agentbackend.ActionClick})
		submitDone <- submitOutcome{result: result, err: err}
	}()
	select {
	case <-finishEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("finish was not called")
	}

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- adapter.CancelAction(context.Background(), "turn-1-step-0", "turn_interrupted")
	}()

	select {
	case err := <-cancelDone:
		t.Fatalf("CancelAction returned before dispatch completed: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	select {
	case <-cancelCalled:
		t.Fatal("actions.cancel was sent before actions.finish returned")
	default:
	}

	close(releaseFinish)

	select {
	case out := <-submitDone:
		if out.err != nil {
			t.Fatalf("SubmitAction: %v", out.err)
		}
		if out.result.Status != agentbackend.ActionStatusCancelled || out.result.Delivery != agentbackend.DeliveryNotStarted || out.result.ActionID != "turn-1-step-0" {
			t.Fatalf("submit result after cancel = %+v", out.result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SubmitAction did not finish")
	}
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("CancelAction: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CancelAction did not finish")
	}
}

func TestSubscribeEventsTranslationAndRedaction(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	events, err := adapter.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}

	// session.state: sanitized and retained in SessionState; event carries no
	// raw params.
	fake.emit(Notification{
		Method: "notifications/session.state",
		Params: json.RawMessage(`{"sessionId":"sess-1","epoch":2,"sessionRevision":7,"phase":"paused","media":"stopped","execution":"paused","control":"agent","reason":"paused token=topsecret","summary":"SECRET-state-summary"}`),
	})
	ev := waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != RuntimeEventSessionState {
		t.Fatalf("session state event kind = %q", ev.Kind)
	}
	if state, ok := adapter.SessionState(); !ok {
		t.Fatal("SessionState not recorded")
	} else if state.SessionID != "sess-1" || state.Epoch != 2 || state.SessionRevision != 7 || state.Phase != "paused" || state.Control != "agent" {
		t.Fatalf("SessionState = %+v", state)
	} else if state.Reason != "paused token=[redacted]" {
		t.Fatalf("SessionState reason = %q, want redacted", state.Reason)
	}
	assertJSONDoesNotContain(t, "session state event", ev, "topsecret", "SECRET-state-summary")

	// Unknown notification methods are ignored; the next event must be the
	// action.accepted notification following it.
	fake.emit(Notification{Method: "notifications/frame.meta", Params: json.RawMessage(`{"secret":"SECRET-frame-meta"}`)})
	fake.emit(Notification{
		Method: "notifications/action.accepted",
		Params: json.RawMessage(`{"actionId":"rt-9","streamId":"s","actionSeq":0,"type":"click","summary":"SECRET-accepted-summary"}`),
	})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != RuntimeEventActionAccepted || ev.ActionID != "rt-9" {
		t.Fatalf("action accepted event = %+v", ev)
	}
	assertJSONDoesNotContain(t, "action accepted event", ev, "SECRET-accepted-summary", "SECRET-frame-meta")

	// Malformed action.accepted produces an error event with a stable code and
	// no raw payload.
	fake.emit(Notification{Method: "notifications/action.accepted", Params: json.RawMessage(`{"streamId":"s"}`)})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != agentbackend.RuntimeEventError || ev.ErrorCode != CodeMalformedResponse {
		t.Fatalf("malformed accepted event = %+v", ev)
	}

	// action.result status/delivery mapping and error redaction.
	fake.emit(Notification{
		Method: "notifications/action.result",
		Params: json.RawMessage(`{"actionId":"rt-77","status":"ok","delivery":"delivered","summary":"SECRET-result-summary","error":{"ocuCode":"some/code","retryable":false,"message":"failed bearer secret-token-123 password=hunter2"}}`),
	})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != agentbackend.RuntimeEventActionResult || ev.ActionID != "rt-77" || ev.Result == nil {
		t.Fatalf("action result event = %+v", ev)
	}
	if ev.Result.Status != agentbackend.ActionStatusDelivered || ev.Result.Delivery != agentbackend.DeliveryDelivered || ev.Result.ErrorCode != "some/code" {
		t.Fatalf("mapped action result = %+v", ev.Result)
	}
	if !strings.Contains(ev.Result.ErrorMessage, "[redacted]") {
		t.Fatalf("error message not redacted: %q", ev.Result.ErrorMessage)
	}
	assertJSONDoesNotContain(t, "action result event", ev, "SECRET-result-summary", "secret-token-123", "hunter2")

	fake.emit(Notification{
		Method: "notifications/action.result",
		Params: json.RawMessage(`{"actionId":"rt-78","status":"error","error":{"ocuCode":"internal/error"}}`),
	})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != agentbackend.RuntimeEventActionResult || ev.Result == nil ||
		ev.Result.Status != agentbackend.ActionStatusFailed || ev.Result.Delivery != agentbackend.DeliveryUnknown ||
		ev.Result.ErrorCode != "internal/error" {
		t.Fatalf("error status mapping = %+v", ev)
	}

	fake.emit(Notification{
		Method: "notifications/action.result",
		Params: json.RawMessage(`{"actionId":"rt-79","status":"denied"}`),
	})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != agentbackend.RuntimeEventActionResult || ev.Result == nil ||
		ev.Result.Status != agentbackend.ActionStatusDenied || ev.Result.Delivery != agentbackend.DeliveryNotStarted {
		t.Fatalf("denied status mapping = %+v", ev)
	}

	// malformed action.result yields a stable error event.
	fake.emit(Notification{Method: "notifications/action.result", Params: json.RawMessage(`{"actionId":"rt-80"}`)})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != agentbackend.RuntimeEventError || ev.ErrorCode != CodeMalformedResponse {
		t.Fatalf("malformed result event = %+v", ev)
	}

	// consent.required exposes only identifiers; display-only summary, target
	// and impact preview (which can summarize sensitive content) are dropped.
	expiresAt := time.Date(2026, 12, 20, 12, 1, 0, 0, time.UTC)
	fake.emit(Notification{
		Method: "notifications/consent.required",
		Params: json.RawMessage(`{"consentId":"c-9","actionId":"rt-88","risk":"write token=risktok","expiresAt":"` + expiresAt.Format(time.RFC3339) + `","summary":"SECRET-consent-summary","target":{"name":"SECRET-target"},"impactPreview":"SECRET-preview"}`),
	})
	ev = waitRuntimeEvent(t, events, 2*time.Second, nil)
	if ev.Kind != RuntimeEventConsentRequired || ev.ConsentID != "c-9" || ev.ActionID != "rt-88" {
		t.Fatalf("consent required event = %+v", ev)
	}
	assertJSONDoesNotContain(t, "consent required event", ev, "SECRET-consent-summary", "SECRET-target", "SECRET-preview", "risktok")

	cancel()
	waitClosedEventChannel(t, events, 2*time.Second)
}

func TestSubscribeEventsErrorsAndClose(t *testing.T) {
	t.Run("subscribe error", func(t *testing.T) {
		fake := newFakeTransport()
		subscribeErr := errors.New("subscribe failed")
		fake.subscribeErr = subscribeErr
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		events, err := adapter.SubscribeEvents(context.Background())
		if err == nil || events != nil {
			t.Fatalf("SubscribeEvents error = %v, events=%v", err, events)
		}
		if !errors.Is(err, ErrTransport) || !errors.Is(err, subscribeErr) || ErrorCode(err) != CodeTransport {
			t.Fatalf("subscribe error = %v", err)
		}
	})

	t.Run("nil notification channel", func(t *testing.T) {
		fake := newFakeTransport()
		fake.subscribeNil = true
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		if _, err := adapter.SubscribeEvents(context.Background()); ErrorCode(err) != CodeTransport {
			t.Fatalf("nil channel error = %v, want CodeTransport", err)
		}
	})

	t.Run("adapter close closes subscriber channel", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		events, err := adapter.SubscribeEvents(context.Background())
		if err != nil {
			t.Fatalf("SubscribeEvents: %v", err)
		}
		if err := adapter.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		waitClosedEventChannel(t, events, 2*time.Second)
	})

	t.Run("single subscription is shared", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		events1, err := adapter.SubscribeEvents(context.Background())
		if err != nil {
			t.Fatalf("SubscribeEvents 1: %v", err)
		}
		events2, err := adapter.SubscribeEvents(context.Background())
		if err != nil {
			t.Fatalf("SubscribeEvents 2: %v", err)
		}
		if got := fake.subscribeCount(); got != 1 {
			t.Fatalf("SubscribeNotifications calls = %d, want 1", got)
		}
		fake.emit(Notification{Method: "notifications/session.state", Params: json.RawMessage(`{"sessionId":"sess-2","phase":"active"}`)})
		ev1 := waitRuntimeEvent(t, events1, 2*time.Second, nil)
		ev2 := waitRuntimeEvent(t, events2, 2*time.Second, nil)
		if ev1.Kind != RuntimeEventSessionState || ev2.Kind != RuntimeEventSessionState {
			t.Fatalf("fanout events = %+v / %+v", ev1, ev2)
		}
	})
}

func TestSubmitActionPrefersActionResultWhenFinishRacesFastPreflightFailure(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	installAppendFinishOK(fake)
	finishErr := errors.New("runtime rpc error (action/invalid_stream): Stream is not open")
	fake.handle("actions.finish", func(ctx context.Context, params json.RawMessage) (any, error) {
		p := decodeRawObject(t, params)
		streamID, _ := p["streamId"].(string)
		raw, marshalErr := json.Marshal(map[string]any{
			"actionId":  streamID + ":0",
			"streamId":  streamID,
			"actionSeq": 0,
			"status":    "error",
			"delivery":  "not_started",
			"error": map[string]any{
				"ocuCode":   "action/snapshot_expired",
				"retryable": false,
				"message":   "Snapshot is expired",
			},
		})
		if marshalErr != nil {
			return nil, marshalErr
		}
		fake.emit(Notification{Method: "notifications/action.result", Params: raw})
		return nil, finishErr
	})
	result, err := adapter.SubmitAction(context.Background(), agentbackend.Action{
		ID:     "a-fast-preflight",
		Type:   agentbackend.ActionClick,
		Target: map[string]any{"kind": "element", "snapshotId": "snap_old", "elementIndex": 0},
		Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	})
	if err != nil {
		t.Fatalf("SubmitAction returned error instead of action.result: %v", err)
	}
	if result.ActionID != "a-fast-preflight" || result.Status != agentbackend.ActionStatusFailed ||
		result.Delivery != agentbackend.DeliveryNotStarted || result.ErrorCode != "action/snapshot_expired" {
		t.Fatalf("unexpected result: %+v", result)
	}
}
