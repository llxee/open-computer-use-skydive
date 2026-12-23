package agentbackend

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestActionSummaryAllowlistsStructuralFieldsOnly(t *testing.T) {
	target := map[string]any{
		"kind":         "desktopElement",
		"snapshotId":   "snap_7",
		"elementIndex": float64(4),
		"x":            float64(120),
		"y":            float64(240),
		"name":         "Secret button label",
	}
	gotTarget := summarizeActionTarget(target)
	for _, want := range []string{"kind:desktopElement", "snapshot:snap_7", "elementIndex:4", "x:120", "y:240"} {
		if !strings.Contains(gotTarget, want) {
			t.Fatalf("target summary %q missing %q", gotTarget, want)
		}
	}
	if strings.Contains(gotTarget, "Secret button label") {
		t.Fatalf("target summary leaked arbitrary field: %q", gotTarget)
	}

	params := map[string]any{
		"method":          "auto",
		"button":          "left",
		"clickCount":      float64(1),
		"waitForWindowMs": float64(5000),
		"text":            "hunter2-secret-text",
		"key":             "x",
		"value":           "secret value",
		"custom":          "raw model text",
	}
	gotParams := summarizeActionParams(params)
	for _, want := range []string{"method:auto", "button:left", "clickCount:1", "waitForWindowMs:5000", "text_len:19", "value_len:12", "key_len:1"} {
		if !strings.Contains(gotParams, want) {
			t.Fatalf("params summary %q missing %q", gotParams, want)
		}
	}
	for _, forbidden := range []string{"hunter2-secret-text", "secret value", "raw model text", "key:x"} {
		if strings.Contains(gotParams, forbidden) {
			t.Fatalf("params summary leaked %q: %q", forbidden, gotParams)
		}
	}

	named := summarizeActionParams(map[string]any{"key": "Enter"})
	if named != "key:enter" {
		t.Fatalf("named key summary = %q, want key:enter", named)
	}
	chord := summarizeActionParams(map[string]any{"key": "Ctrl+C"})
	if chord != "key:ctrl+c" {
		t.Fatalf("chord summary = %q, want key:ctrl+c", chord)
	}
	unsafeKey := summarizeActionParams(map[string]any{"key": "secret-password!"})
	if strings.Contains(unsafeKey, "secret-password") || !strings.Contains(unsafeKey, "key_len:") {
		t.Fatalf("unsafe key summary = %q, want only key_len", unsafeKey)
	}
}

func TestValidateActionAcceptsHoverAndMove(t *testing.T) {
	for _, typ := range []ActionType{ActionHover, ActionMove} {
		if err := validateAction(Action{Type: typ}); err != nil {
			t.Fatalf("validateAction(%q) = %v, want nil", typ, err)
		}
	}
}

func TestActionResultWindowDiscoveryContextAndMetrics(t *testing.T) {
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered,
				WindowDiscovery: &WindowDiscovery{Status: "timed_out", WaitedMs: 5000},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				return ProviderTurn{Action: &Action{
					Type:   ActionClick,
					Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_1", "x": 10, "y": 20},
					Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
				}}, nil
			}
			result := lastActionResult(req)
			if result == nil || result.WindowDiscovery == nil || result.WindowDiscovery.Status != "timed_out" || result.WindowDiscovery.WaitedMs != 5000 {
				t.Errorf("context action result missing windowDiscovery: %+v", result)
			}
			return ProviderTurn{FinalAnswer: "done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "click"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
	if res.Metrics == nil || len(res.Metrics.Actions) != 1 {
		t.Fatalf("metrics = %+v", res.Metrics)
	}
	if got := res.Metrics.Actions[0].WindowDiscovery; !strings.Contains(got, "status:timed_out") || !strings.Contains(got, "waitedMs:5000") {
		t.Fatalf("action metrics windowDiscovery = %q", got)
	}
}

func TestActionLifecycleEventsAreSanitized(t *testing.T) {
	const secretText = "hunter2-secret-text"
	var mu sync.Mutex
	var events []ActionEvent
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.OnAction = func(ev ActionEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				return ProviderTurn{Action: &Action{
					Type:   ActionTypeText,
					Target: map[string]any{"kind": "element", "snapshotId": "snap_7", "elementIndex": 4},
					Params: map[string]any{"method": "auto", "text": secretText},
				}}, nil
			}
			return ProviderTurn{FinalAnswer: "done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "type the secret"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
	mu.Lock()
	captured := append([]ActionEvent(nil), events...)
	mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("action events = %d, want 2: %+v", len(captured), captured)
	}
	started, finished := captured[0], captured[1]
	if started.Phase != "started" || finished.Phase != "finished" {
		t.Fatalf("phases = %q/%q", started.Phase, finished.Phase)
	}
	if started.ActionID != "turn-1-step-1" || started.Step != 1 || started.Type != "type_text" {
		t.Fatalf("started metadata = %+v", started.ActionMetrics)
	}
	for _, want := range []string{"kind:element", "snapshot:snap_7", "elementIndex:4"} {
		if !strings.Contains(started.TargetSummary, want) {
			t.Fatalf("started target summary %q missing %q", started.TargetSummary, want)
		}
	}
	if !strings.Contains(started.ParamsSummary, "text_len:19") || strings.Contains(started.ParamsSummary, secretText) {
		t.Fatalf("started params summary = %q", started.ParamsSummary)
	}
	if finished.Status != "delivered" || finished.Delivery != "delivered" {
		t.Fatalf("finished status = %+v", finished.ActionMetrics)
	}
	if finished.TotalMs < 0 || finished.SubmitMs < 0 {
		t.Fatalf("finished timing = %+v", finished.ActionMetrics)
	}
	raw, err := json.Marshal(res.Metrics)
	if err != nil {
		t.Fatalf("marshal metrics: %v", err)
	}
	if strings.Contains(string(raw), secretText) {
		t.Fatalf("metrics leaked typed text: %s", raw)
	}
}

func TestRepeatedActionErrorMessagesNotSelfRedacted(t *testing.T) {
	const message = "Desktop element identity or geometry changed; observe the desktop again"
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID:     action.ID,
				Status:       ActionStatusFailed,
				Delivery:     DeliveryNotStarted,
				ErrorCode:    "action/stale_target",
				ErrorMessage: message,
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call < 2 {
				return ProviderTurn{Action: &Action{
					Type:   ActionClick,
					Target: map[string]any{"kind": "desktopElement", "snapshotId": "snap_1", "elementIndex": call},
					Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
				}}, nil
			}
			return ProviderTurn{FinalAnswer: "stopped"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "click something"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if provider.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", provider.callCount())
	}
	if res.Metrics == nil || len(res.Metrics.Actions) != 2 {
		t.Fatalf("action metrics = %+v", res.Metrics)
	}
	for i, action := range res.Metrics.Actions {
		if action.ErrorMessage != message {
			t.Fatalf("action %d error message = %q, want %q", i, action.ErrorMessage, message)
		}
	}
}

func TestActionErrorMessageStillRedactsTypedText(t *testing.T) {
	const secretText = "hunter2-typed-secret"
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID:     action.ID,
				Status:       ActionStatusFailed,
				Delivery:     DeliveryNotStarted,
				ErrorCode:    "action/failed",
				ErrorMessage: "failed to type " + secretText,
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				return ProviderTurn{Action: &Action{
					Type:   ActionTypeText,
					Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 1},
					Params: map[string]any{"method": "auto", "text": secretText},
				}}, nil
			}
			return ProviderTurn{FinalAnswer: "done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "type it"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
	if res.Metrics == nil || len(res.Metrics.Actions) != 1 {
		t.Fatalf("action metrics = %+v", res.Metrics)
	}
	got := res.Metrics.Actions[0].ErrorMessage
	if strings.Contains(got, secretText) || !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("action error message was not redacted: %q", got)
	}
}
