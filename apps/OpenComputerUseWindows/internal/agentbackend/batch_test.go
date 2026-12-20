package agentbackend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func batchTestAction(typ ActionType, snapshotID string, params map[string]any) Action {
	action := Action{Type: typ, Params: params}
	if snapshotID != "" {
		action.Target = map[string]any{"kind": "element", "snapshotId": snapshotID, "elementIndex": 1}
	}
	return action
}

func lastBatchResult(req ProviderRequest) *BatchResult {
	var out *BatchResult
	for _, item := range req.Context {
		if item.Kind == ContextBatchResult && item.BatchResult != nil {
			out = item.BatchResult
		}
	}
	return out
}

func countContextKind(req ProviderRequest, kind ContextItemKind) int {
	n := 0
	for _, item := range req.Context {
		if item.Kind == kind {
			n++
		}
	}
	return n
}

func TestBatchExecutesStepsSequentiallyInOneProviderStep(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Actions: []Action{
					batchTestAction(ActionClick, "snap_1", map[string]any{"method": "auto"}),
					batchTestAction(ActionTypeText, "snap_1", map[string]any{"method": "auto", "text": "hello"}),
					batchTestAction(ActionPressKey, "snap_1", map[string]any{"method": "auto", "key": "enter"}),
				}}, nil
			case 1:
				batch := lastBatchResult(req)
				if batch == nil {
					t.Errorf("second provider call missing batch_result: %+v", req.Context)
					return ProviderTurn{FinalAnswer: "missing"}, nil
				}
				if batch.Status != "completed" || batch.Total != 3 || batch.Delivered != 3 || batch.StoppedAt != 0 {
					t.Errorf("batch aggregate = %+v", batch)
				}
				if len(batch.Steps) != 3 {
					t.Errorf("batch steps = %+v", batch.Steps)
				}
				for i, step := range batch.Steps {
					if step.Index != i+1 || step.ActionID == "" || step.Status != string(ActionStatusDelivered) || step.Delivery != DeliveryDelivered {
						t.Errorf("batch step %d = %+v", i, step)
					}
				}
				if got := countContextKind(req, ContextActionResult); got != 0 {
					t.Errorf("batch mode appended %d per-step action_result items", got)
				}
				if got := countContextKind(req, ContextAction); got != 3 {
					t.Errorf("context action items = %d, want 3", got)
				}
				if got := countContextKind(req, ContextBatchResult); got != 1 {
					t.Errorf("batch result items = %d, want 1", got)
				}
				return ProviderTurn{FinalAnswer: "batch done"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "fill and submit"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "batch done" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}

	calls := adapter.snapshotCalls()
	if len(calls.actions) != 3 {
		t.Fatalf("submitted actions = %d, want 3", len(calls.actions))
	}
	wantIDs := []string{"turn-1-step-1-1", "turn-1-step-1-2", "turn-1-step-1-3"}
	wantTypes := []ActionType{ActionClick, ActionTypeText, ActionPressKey}
	for i, action := range calls.actions {
		if action.ID != wantIDs[i] {
			t.Errorf("action %d id = %q, want %q", i, action.ID, wantIDs[i])
		}
		if action.TurnID != 1 || action.Step != 1 || action.Type != wantTypes[i] {
			t.Errorf("action %d metadata = %+v", i, action)
		}
	}
	if len(calls.observes) != 2 || len(calls.images) != 2 {
		t.Fatalf("observe/image calls = %d/%d, want 2/2 (fresh context after batch)", len(calls.observes), len(calls.images))
	}
	if usage := b.Status().Usage; usage.ActionsSubmitted != 3 {
		t.Fatalf("actions submitted usage = %d, want 3", usage.ActionsSubmitted)
	}
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}

	if res.Metrics == nil {
		t.Fatal("turn metrics missing")
	}
	if len(res.Metrics.ProviderSteps) == 0 || res.Metrics.ProviderSteps[0].Kind != "batch_actions" {
		t.Fatalf("provider step metrics = %+v", res.Metrics.ProviderSteps)
	}
	if len(res.Metrics.Actions) != 3 {
		t.Fatalf("action metrics = %+v", res.Metrics.Actions)
	}
	for i, am := range res.Metrics.Actions {
		if am.BatchIndex != i+1 || am.BatchSize != 3 {
			t.Errorf("action metric %d batch fields = %+v", i, am)
		}
		if am.Step != 1 || am.Status != string(ActionStatusDelivered) {
			t.Errorf("action metric %d = %+v", i, am)
		}
	}
}

func TestBatchStopsAtFirstNonDeliveredStep(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			if call == 1 {
				return ActionResult{
					ActionID:     action.ID,
					Status:       ActionStatusFailed,
					Delivery:     DeliveryNotStarted,
					ErrorCode:    "runtime/target_stale",
					ErrorMessage: "target is stale",
				}, nil
			}
			return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Actions: []Action{
					batchTestAction(ActionClick, "snap_1", nil),
					batchTestAction(ActionTypeText, "snap_1", map[string]any{"text": "private text"}),
					batchTestAction(ActionPressKey, "snap_1", map[string]any{"key": "enter"}),
				}}, nil
			case 1:
				batch := lastBatchResult(req)
				if batch == nil {
					t.Errorf("missing batch_result")
					return ProviderTurn{FinalAnswer: "missing"}, nil
				}
				if batch.Status != "partial" || batch.Delivered != 1 || batch.StoppedAt != 2 {
					t.Errorf("batch aggregate = %+v", batch)
				}
				if batch.ErrorCode != "runtime/target_stale" || batch.ErrorMessage != "target is stale" {
					t.Errorf("batch error = %q/%q", batch.ErrorCode, batch.ErrorMessage)
				}
				if len(batch.Steps) != 3 {
					t.Fatalf("batch steps = %+v", batch.Steps)
				}
				if batch.Steps[0].Status != string(ActionStatusDelivered) || batch.Steps[0].Delivery != DeliveryDelivered {
					t.Errorf("step 1 = %+v", batch.Steps[0])
				}
				if batch.Steps[1].Status != string(ActionStatusFailed) || batch.Steps[1].ErrorCode != "runtime/target_stale" {
					t.Errorf("step 2 = %+v", batch.Steps[1])
				}
				if batch.Steps[2].Status != "not_started" || batch.Steps[2].Delivery != DeliveryNotStarted {
					t.Errorf("step 3 = %+v", batch.Steps[2])
				}
				return ProviderTurn{FinalAnswer: "stopped at step 2"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "batch with a stale target"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	calls := adapter.snapshotCalls()
	if len(calls.actions) != 2 {
		t.Fatalf("submitted actions = %d, want 2 (step 3 never submitted)", len(calls.actions))
	}
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
}

func TestBatchFirstStepFails(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID:  action.ID,
				Status:    ActionStatusDenied,
				Delivery:  DeliveryNotStarted,
				ErrorCode: "safety/consent_denied",
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Actions: []Action{
					batchTestAction(ActionClick, "snap_1", nil),
					batchTestAction(ActionTypeText, "snap_1", map[string]any{"text": "x"}),
				}}, nil
			case 1:
				batch := lastBatchResult(req)
				if batch == nil {
					t.Errorf("missing batch_result")
					return ProviderTurn{FinalAnswer: "missing"}, nil
				}
				if batch.Status != "failed" || batch.Delivered != 0 || batch.StoppedAt != 1 {
					t.Errorf("batch aggregate = %+v", batch)
				}
				if batch.ErrorCode != "safety/consent_denied" {
					t.Errorf("batch error code = %q", batch.ErrorCode)
				}
				for i, step := range batch.Steps {
					if i == 0 {
						if step.Status != string(ActionStatusDenied) {
							t.Errorf("step 1 = %+v", step)
						}
						continue
					}
					if step.Status != "not_started" || step.Delivery != DeliveryNotStarted {
						t.Errorf("step %d = %+v", i+1, step)
					}
				}
				return ProviderTurn{FinalAnswer: "denied"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "batch denied at step 1"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if got := len(adapter.snapshotCalls().actions); got != 1 {
		t.Fatalf("submitted actions = %d, want 1", got)
	}
}

func TestBatchPreExecutionValidation(t *testing.T) {
	click := func(snapshotID string) Action {
		return Action{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": snapshotID, "elementIndex": 1}}
	}
	waits := func(n int, durationMs int) []Action {
		out := make([]Action, n)
		for i := range out {
			out[i] = Action{Type: ActionWait, Params: map[string]any{"durationMs": durationMs}}
		}
		return out
	}
	longText := strings.Repeat("s", 9000)
	cases := []struct {
		name     string
		turn     ProviderTurn
		wantCode ErrorCode
	}{
		{
			name:     "too many steps",
			turn:     ProviderTurn{Actions: waits(MaxBatchSteps+1, 1)},
			wantCode: CodeInvalidAction,
		},
		{
			name:     "mismatched snapshot ids",
			turn:     ProviderTurn{Actions: []Action{click("snap_1"), click("snap_2")}},
			wantCode: CodeInvalidAction,
		},
		{
			name:     "missing target snapshot id",
			turn:     ProviderTurn{Actions: []Action{{Type: ActionClick, Target: map[string]any{"kind": "element", "elementIndex": 1}}}},
			wantCode: CodeInvalidAction,
		},
		{
			name: "text budget",
			turn: ProviderTurn{Actions: []Action{
				{Type: ActionTypeText, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 1}, Params: map[string]any{"text": longText}},
				{Type: ActionTypeText, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 1}, Params: map[string]any{"text": longText}},
			}},
			wantCode: CodeInvalidAction,
		},
		{
			name:     "wait budget",
			turn:     ProviderTurn{Actions: waits(3, 30000)},
			wantCode: CodeInvalidAction,
		},
		{
			name:     "empty type in batch",
			turn:     ProviderTurn{Actions: []Action{{Type: ""}}},
			wantCode: CodeInvalidAction,
		},
		{
			name:     "actions plus final answer",
			turn:     ProviderTurn{Actions: []Action{click("snap_1")}, FinalAnswer: "both"},
			wantCode: CodeInvalidResponse,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
				turn := tc.turn
				p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
					if call != 0 {
						return ProviderTurn{}, errors.New("unexpected provider call")
					}
					return turn, nil
				}
			})
			if err := b.SubmitInput(context.Background(), "invalid batch"); err != nil {
				t.Fatalf("SubmitInput: %v", err)
			}
			res := waitResult(t, results, "failed", func(res TurnResult) bool {
				return res.Status == TurnStatusFailed
			})
			snap := b.Status()
			if snap.LastError == nil || snap.LastError.Code != string(tc.wantCode) {
				t.Fatalf("last error = %+v, want %s", snap.LastError, tc.wantCode)
			}
			if res.Error == nil || res.Error.Code != tc.wantCode {
				t.Fatalf("result error = %+v, want %s", res.Error, tc.wantCode)
			}
			if calls := adapter.snapshotCalls(); len(calls.actions) != 0 {
				t.Fatalf("adapter submitted %d actions for an invalid batch", len(calls.actions))
			}
			checkNoLeak(t, "invalid batch snapshot", snap, []string{longText})
			checkNoLeak(t, "invalid batch result", res, []string{longText})
		})
	}
}

func TestBatchProtectedStepConsentDeniedStopsBatch(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			if call == 1 {
				return ActionResult{
					ActionID: action.ID,
					Status:   ActionStatusAwaitingConsent,
					Delivery: DeliveryNotStarted,
					Consent:  &ConsentRequest{ID: "batch-consent-1", ActionID: action.ID},
				}, nil
			}
			return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Actions: []Action{
					batchTestAction(ActionClick, "snap_1", nil),
					batchTestAction(ActionTypeText, "snap_1", map[string]any{"text": "protected"}),
					batchTestAction(ActionPressKey, "snap_1", map[string]any{"key": "enter"}),
				}}, nil
			case 1:
				batch := lastBatchResult(req)
				if batch == nil {
					t.Errorf("missing batch_result")
					return ProviderTurn{FinalAnswer: "missing"}, nil
				}
				if batch.Status != "partial" || batch.Delivered != 1 || batch.StoppedAt != 2 {
					t.Errorf("batch aggregate = %+v", batch)
				}
				if batch.Steps[1].Status != string(ActionStatusDenied) || batch.Steps[1].Delivery != DeliveryNotStarted {
					t.Errorf("denied step = %+v", batch.Steps[1])
				}
				if batch.Steps[2].Status != "not_started" || batch.Steps[2].Delivery != DeliveryNotStarted {
					t.Errorf("post-denial step = %+v", batch.Steps[2])
				}
				return ProviderTurn{FinalAnswer: "consent denied"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()
	if err := b.SubmitInput(context.Background(), "batch with a protected step"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitEvent(t, events, "awaiting batch consent", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateAwaitingConsent
	})
	calls := adapter.snapshotCalls()
	if len(calls.actions) != 2 {
		t.Fatalf("actions before consent decision = %d, want 2", len(calls.actions))
	}
	actionID := calls.actions[1].ID
	adapter.emit(RuntimeEvent{
		Kind:      RuntimeEventConsentDecided,
		ActionID:  actionID,
		ConsentID: "batch-consent-1",
		Decision:  ConsentDenied,
	})
	waitResult(t, results, "completed after batch consent denial", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if got := len(adapter.snapshotCalls().actions); got != 2 {
		t.Fatalf("submitted actions = %d, want 2 (step 3 never submitted)", got)
	}
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
}

func TestBatchWallClockTimeoutStopsAtStepBoundary(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			if call == 0 {
				time.Sleep(25 * time.Millisecond)
			}
			return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Actions: []Action{
					batchTestAction(ActionClick, "snap_1", nil),
					batchTestAction(ActionTypeText, "snap_1", map[string]any{"text": "x"}),
					batchTestAction(ActionPressKey, "snap_1", map[string]any{"key": "enter"}),
				}}, nil
			case 1:
				batch := lastBatchResult(req)
				if batch == nil {
					t.Errorf("missing batch_result")
					return ProviderTurn{FinalAnswer: "missing"}, nil
				}
				if batch.Status != "partial" || batch.Delivered != 1 || batch.StoppedAt != 2 {
					t.Errorf("batch aggregate = %+v", batch)
				}
				if batch.ErrorCode != "batch_timeout" || !strings.Contains(batch.ErrorMessage, "before step 2") {
					t.Errorf("batch timeout error = %q/%q", batch.ErrorCode, batch.ErrorMessage)
				}
				if batch.Steps[1].Status != "not_started" || batch.Steps[2].Status != "not_started" {
					t.Errorf("timed-out steps = %+v", batch.Steps)
				}
				return ProviderTurn{FinalAnswer: "timed out"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	b.batchTimeoutOverride = 5 * time.Millisecond
	if err := b.SubmitInput(context.Background(), "slow batch"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitResult(t, results, "completed after batch timeout", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if got := len(adapter.snapshotCalls().actions); got != 1 {
		t.Fatalf("submitted actions = %d, want 1 (later steps never submitted)", got)
	}
}

func TestBatchLoopGuard(t *testing.T) {
	t.Run("repeated batch across decisions", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxRepeatedActions = 1
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				return ProviderTurn{Actions: []Action{{Type: ActionWait, Params: map[string]any{"durationMs": 1}}}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "loop"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		waitResult(t, results, "loop guard failed", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if snap := b.Status(); snap.LastError == nil || snap.LastError.Code != string(CodeLoopGuard) {
			t.Fatalf("last error = %+v, want %s", snap.LastError, CodeLoopGuard)
		}
		if provider.callCount() != 2 {
			t.Fatalf("provider calls = %d, want 2", provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 1 {
			t.Fatalf("submitted actions = %d, want 1", got)
		}
	})

	t.Run("repeated step within one batch", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxRepeatedActions = 1
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				return ProviderTurn{Actions: []Action{
					{Type: ActionWait, Params: map[string]any{"durationMs": 1}},
					{Type: ActionWait, Params: map[string]any{"durationMs": 1}},
				}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "loop inside batch"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		waitResult(t, results, "loop guard failed", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if snap := b.Status(); snap.LastError == nil || snap.LastError.Code != string(CodeLoopGuard) {
			t.Fatalf("last error = %+v, want %s", snap.LastError, CodeLoopGuard)
		}
		if got := len(adapter.snapshotCalls().actions); got != 0 {
			t.Fatalf("submitted actions = %d, want 0 (rejected before side effects)", got)
		}
	})
}
