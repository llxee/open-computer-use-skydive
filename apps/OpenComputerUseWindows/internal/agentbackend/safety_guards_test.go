package agentbackend

import (
	"context"
	"testing"
)

func TestDisableSafetyGuardsSkipsActionLoopGuards(t *testing.T) {
	t.Run("repeated identical actions are not fatal", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 12
			o.MaxRepeatedActions = 2
			o.DisableSafetyGuards = true
			p.fn = func(_ context.Context, _ ProviderRequest, call int) (ProviderTurn, error) {
				if call < 5 {
					return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": 1}}}, nil
				}
				return ProviderTurn{FinalAnswer: "done"}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "repeat waits"); err != nil {
			t.Fatal(err)
		}
		res := waitResult(t, results, "completed despite repeated actions", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "done" {
			t.Fatalf("final answer = %q, want done", res.FinalAnswer)
		}
		if provider.callCount() != 6 {
			t.Fatalf("provider calls = %d, want 6", provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 5 {
			t.Fatalf("actions = %d, want 5", got)
		}
	})

	t.Run("repeated failed not_started actions are not fatal", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 12
			o.MaxRepeatedActions = 2
			o.DisableSafetyGuards = true
			a.submitFn = func(_ context.Context, action Action, call int) (ActionResult, error) {
				if call < maxFailedActionAttempts+2 {
					return ActionResult{
						ActionID:     action.ID,
						Status:       ActionStatusFailed,
						Delivery:     DeliveryNotStarted,
						ErrorCode:    "action/stale_target",
						ErrorMessage: "Target is stale",
					}, nil
				}
				return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
			}
			p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				if call < maxFailedActionAttempts+3 {
					return ProviderTurn{Action: &Action{
						Type:   ActionPressKey,
						Target: map[string]any{"kind": "focused", "snapshotId": loopTestLatestSnapshot(req)},
						Params: map[string]any{"method": "auto", "key": "enter"},
					}}, nil
				}
				return ProviderTurn{FinalAnswer: "eventually delivered"}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "retry failed action"); err != nil {
			t.Fatal(err)
		}
		res := waitResult(t, results, "completed despite failed action repeats", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "eventually delivered" {
			t.Fatalf("final answer = %q", res.FinalAnswer)
		}
		wantActions := maxFailedActionAttempts + 3
		if got := len(adapter.snapshotCalls().actions); got != wantActions {
			t.Fatalf("actions = %d, want %d", got, wantActions)
		}
		if got := provider.callCount(); got != wantActions+1 {
			t.Fatalf("provider calls = %d, want %d", got, wantActions+1)
		}
	})

	t.Run("tool error streak is not fatal", func(t *testing.T) {
		b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 12
			o.MaxRepeatedActions = 1
			o.DisableSafetyGuards = true
			p.fn = func(_ context.Context, _ ProviderRequest, call int) (ProviderTurn, error) {
				if call < 4 {
					return ProviderTurn{ToolError: &ToolError{Tool: "perform_action", Message: "bad args"}}, nil
				}
				return ProviderTurn{FinalAnswer: "recovered"}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "tool errors"); err != nil {
			t.Fatal(err)
		}
		res := waitResult(t, results, "completed despite tool error streak", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "recovered" {
			t.Fatalf("final answer = %q", res.FinalAnswer)
		}
		if provider.callCount() != 5 {
			t.Fatalf("provider calls = %d, want 5", provider.callCount())
		}
	})

	t.Run("functional validation still runs when guards are disabled", func(t *testing.T) {
		b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 4
			o.MaxRepeatedActions = 1
			o.DisableSafetyGuards = true
			p.fn = func(_ context.Context, _ ProviderRequest, _ int) (ProviderTurn, error) {
				return ProviderTurn{Action: &Action{Type: "not-a-real-action"}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "invalid action"); err != nil {
			t.Fatal(err)
		}
		res := waitResult(t, results, "invalid action still rejected", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if res.Error == nil || res.Error.Code != CodeInvalidAction {
			t.Fatalf("result error = %+v, want %s", res.Error, CodeInvalidAction)
		}
	})
}
