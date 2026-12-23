package agentbackend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func mixedToolErrors(req ProviderRequest) []ToolError {
	var out []ToolError
	for _, item := range req.Context {
		if item.Kind == ContextToolError && item.ToolError != nil {
			out = append(out, *item.ToolError)
		}
	}
	return out
}

func mixedHasCorrectiveFeedback(req ProviderRequest) bool {
	for _, item := range req.Context {
		if item.Kind == ContextToolError && item.ToolError != nil &&
			item.ToolError.Tool == mixedNoProgressFeedbackTool &&
			strings.Contains(item.ToolError.Message, "current observation") &&
			strings.Contains(item.ToolError.Message, "blocker") {
			return true
		}
	}
	return false
}

func mixedElementClick(snapshotID string, index int, waitMs int) *Action {
	return &Action{
		Type: ActionClick,
		Target: map[string]any{
			"kind": "element", "snapshotId": snapshotID, "elementIndex": index,
		},
		Params: map[string]any{
			"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": waitMs,
		},
	}
}

func mixedFailedResult(action Action) ActionResult {
	return ActionResult{
		ActionID: action.ID, Status: ActionStatusFailed, Delivery: DeliveryNotStarted,
		ErrorCode: "action/stale_target", ErrorMessage: "Target identity changed",
	}
}

func mixedDeliveredResult(action Action) ActionResult {
	return ActionResult{
		ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered,
	}
}

func TestMixedNoProgressFeedbackAtThreeAndStopAtSix(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return mixedFailedResult(action), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad target"}}, nil
			case 1, 3:
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			case 2:
				return ProviderTurn{Action: mixedElementClick("snap_1", 0, 1000)}, nil
			case 4:
				return ProviderTurn{Action: mixedElementClick("snap_2", 1, 2000)}, nil
			case 5:
				return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad target"}}, nil
			default:
				t.Errorf("unexpected provider call %d after mixed no-progress guard", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "finish the task"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "mixed no-progress failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if !strings.Contains(res.Error.Message, "no-progress") || !strings.Contains(res.Error.Message, "stopping loop") {
		t.Fatalf("loop guard message is not clear: %q", res.Error.Message)
	}
	if provider.callCount() != 6 {
		t.Fatalf("provider calls = %d, want 6", provider.callCount())
	}
	if got := len(adapter.snapshotCalls().actions); got != 2 {
		t.Fatalf("submitted actions = %d, want 2", got)
	}
	if got := len(adapter.snapshotCalls().images); got != 2 {
		t.Fatalf("explicit image requests = %d, want 2", got)
	}
	_, reqs := provider.snapshot()
	if len(reqs) != 6 {
		t.Fatalf("provider requests = %d, want 6", len(reqs))
	}
	if mixedHasCorrectiveFeedback(reqs[2]) {
		t.Fatalf("corrective feedback appeared before the third no-progress decision")
	}
	if !mixedHasCorrectiveFeedback(reqs[3]) {
		t.Fatalf("provider request after third no-progress decision missing corrective feedback: %+v", mixedToolErrors(reqs[3]))
	}
}

func TestMixedNoProgressWaitNeutralAndRecovery(t *testing.T) {
	t.Run("wait does not erase accumulated failures", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0, 1, 2, 3, 4, 6:
					return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: fmt.Sprintf("bad %d", call)}}, nil
				case 5:
					return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": 1}}}, nil
				default:
					t.Errorf("unexpected provider call %d", call)
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "wait then fail"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "mixed guard failure", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if res.Error == nil || res.Error.Code != CodeLoopGuard {
			t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
		}
		if provider.callCount() != 7 || len(adapter.snapshotCalls().actions) != 1 {
			t.Fatalf("provider calls=%d actions=%d, want 7/1", provider.callCount(), len(adapter.snapshotCalls().actions))
		}
	})

	t.Run("standalone wait does not count or reset", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0, 1:
					return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad"}}, nil
				case 2:
					return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": 1}}}, nil
				case 3:
					return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad"}}, nil
				default:
					if !mixedHasCorrectiveFeedback(req) {
						t.Errorf("final request after third no-progress decision missing corrective feedback: %+v", mixedToolErrors(req))
					}
					return ProviderTurn{FinalAnswer: "finished honestly"}, nil
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "wait and finish"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "finished honestly" {
			t.Fatalf("final answer = %q", res.FinalAnswer)
		}
		if len(adapter.snapshotCalls().actions) != 1 {
			t.Fatalf("submitted actions = %d, want 1 wait", len(adapter.snapshotCalls().actions))
		}
	})

	t.Run("valid delivered action resets accumulated failures", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
				if call == 5 {
					return mixedDeliveredResult(action), nil
				}
				return mixedFailedResult(action), nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch {
				case call <= 6:
					return ProviderTurn{Action: mixedElementClick(fmt.Sprintf("snap_%d", call+1), call, 1000+call)}, nil
				case call == 7:
					return ProviderTurn{FinalAnswer: "recovered"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "recover with action"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "recovered" || provider.callCount() != 8 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 7 {
			t.Fatalf("submitted actions = %d, want 7", got)
		}
	})

	t.Run("finish allowed after feedback", func(t *testing.T) {
		b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				if call < 3 {
					return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad"}}, nil
				}
				if !mixedHasCorrectiveFeedback(req) {
					t.Errorf("final request missing corrective feedback")
				}
				return ProviderTurn{FinalAnswer: "blocked by permissions"}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "report blocker"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "blocked by permissions" || provider.callCount() != 4 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
	})
}

func TestMixedNoProgressBatchPath(t *testing.T) {
	t.Run("failed not_started batches count and stop", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
				return mixedFailedResult(action), nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				if !strings.Contains(req.Input, "batch") {
					t.Errorf("unexpected input %q", req.Input)
				}
				return ProviderTurn{Actions: []Action{
					*mixedElementClick(fmt.Sprintf("snap_%d", call+1), call, 1000+call),
				}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "batch failures"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "mixed batch guard failure", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if res.Error == nil || res.Error.Code != CodeLoopGuard {
			t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
		}
		if provider.callCount() != 6 || len(adapter.snapshotCalls().actions) != 6 {
			t.Fatalf("provider calls=%d actions=%d, want 6/6", provider.callCount(), len(adapter.snapshotCalls().actions))
		}
		_, reqs := provider.snapshot()
		if !mixedHasCorrectiveFeedback(reqs[3]) {
			t.Fatalf("batch request after third no-progress decision missing corrective feedback")
		}
	})

	t.Run("delivered batch action resets failures", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
				if call == 5 {
					return mixedDeliveredResult(action), nil
				}
				return mixedFailedResult(action), nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch {
				case call <= 6:
					return ProviderTurn{Actions: []Action{
						*mixedElementClick(fmt.Sprintf("snap_%d", call+1), call, 1000+call),
						{Type: ActionWait, Params: map[string]any{"durationMs": 1}},
					}}, nil
				case call == 7:
					return ProviderTurn{FinalAnswer: "batch recovered"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "batch recover"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "batch recovered" || provider.callCount() != 8 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
		// Batch call 5 delivers a click and a wait; calls 0-4 and 6 fail at the
		// first step, so one useful batch action resets the failure accumulation.
		if got := len(adapter.snapshotCalls().actions); got != 8 {
			t.Fatalf("submitted actions = %d, want 8", got)
		}
	})

	t.Run("wait-only batches remain neutral", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				if call < 7 {
					return ProviderTurn{Actions: []Action{
						{Type: ActionWait, Params: map[string]any{"durationMs": call + 1}},
						{Type: ActionWait, Params: map[string]any{"durationMs": call + 2}},
					}}, nil
				}
				return ProviderTurn{FinalAnswer: "waited"}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "batch waits"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "waited" || provider.callCount() != 8 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 14 {
			t.Fatalf("submitted actions = %d, want 14 waits", got)
		}
	})
}
