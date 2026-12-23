package agentbackend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func contextContainsObservation(req ProviderRequest, snapshotID string) bool {
	for _, item := range req.Context {
		if item.Kind == ContextObservation && item.Observation != nil && item.Observation.SnapshotID == snapshotID {
			return true
		}
	}
	return false
}

func contextContainsImages(req ProviderRequest) bool {
	for _, item := range req.Context {
		if item.Kind == ContextImages && len(item.Images) > 0 {
			return true
		}
	}
	return false
}

func lastActionResult(req ProviderRequest) *ActionResult {
	var out *ActionResult
	for _, item := range req.Context {
		if item.Kind == ContextActionResult && item.ActionResult != nil {
			out = item.ActionResult
		}
	}
	return out
}

func TestHappyPathActionThenFinal(t *testing.T) {
	const secret = "test-secret-token-xyz"
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Getenv = func(key string) (string, bool) {
			if key == DefaultCredentialEnv {
				return secret, true
			}
			return "", false
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				if req.Input != "click the safe button" {
					t.Errorf("provider input = %q", req.Input)
				}
				if req.Credential.Reveal() != secret {
					t.Errorf("provider credential was not resolved from env")
				}
				if !contextContainsObservation(req, "snap_1") {
					t.Errorf("initial provider request missing observation snap_1: %+v", req.Context)
				}
				if !contextContainsImages(req) {
					t.Errorf("initial provider request missing images")
				}
				return ProviderTurn{
					Action: &Action{
						Type:   ActionClick,
						Target: map[string]any{"kind": "element", "snapshotId": "snap_1"},
						Params: map[string]any{"method": "auto", "text": "private action text"},
					},
					Usage: &ProviderUsage{InputTokens: 10, OutputTokens: 3},
				}, nil
			case 1:
				result := lastActionResult(req)
				if result == nil || result.Status != ActionStatusDelivered || result.Delivery != DeliveryDelivered {
					t.Errorf("second provider request missing delivered action result: %+v", result)
				}
				return ProviderTurn{
					FinalAnswer: "safe button clicked",
					Usage:       &ProviderUsage{InputTokens: 12, OutputTokens: 4},
				}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()

	if err := b.SubmitInput(context.Background(), "click the safe button"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	ev := waitEvent(t, events, "done", func(ev StatusEvent) bool {
		return ev.Kind == EventTurnCompleted && ev.Snapshot.State == StateDone
	})
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.TurnID == 1
	})
	if res.FinalAnswer != "safe button clicked" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if res.Error != nil {
		t.Fatalf("unexpected result error: %v", res.Error)
	}

	snap := b.Status()
	if snap.State != StateDone || snap.TurnStatus != TurnStatusCompleted {
		t.Fatalf("status = %s/%s, want done/completed", snap.State, snap.TurnStatus)
	}
	if snap.ModelDisplayName != "Fake Model" {
		t.Fatalf("model display name = %q", snap.ModelDisplayName)
	}
	if snap.LastError != nil {
		t.Fatalf("unexpected last error: %+v", snap.LastError)
	}
	if snap.QueuedInputs != 0 || snap.TurnPolicy != TurnPolicyInterrupt || snap.TurnID != 1 {
		t.Fatalf("unexpected snapshot fields: %+v", snap)
	}
	wantUsage := Usage{
		TurnsStarted:     1,
		TurnsCompleted:   1,
		ProviderSteps:    2,
		ImagesRequested:  2,
		ImagesReceived:   2,
		ActionsSubmitted: 1,
		InputTokens:      22,
		OutputTokens:     7,
	}
	if snap.Usage != wantUsage {
		t.Fatalf("usage = %+v, want %+v", snap.Usage, wantUsage)
	}

	calls := adapter.snapshotCalls()
	if calls.subscribe != 1 {
		t.Fatalf("SubscribeEvents calls = %d, want 1", calls.subscribe)
	}
	if len(calls.actions) != 1 {
		t.Fatalf("submitted actions = %d, want 1", len(calls.actions))
	}
	act := calls.actions[0]
	if act.ID != "turn-1-step-1" || act.TurnID != 1 || act.Step != 1 || act.Type != ActionClick {
		t.Fatalf("unexpected action metadata: %+v", act)
	}
	if len(calls.cancels) != 0 {
		t.Fatalf("unexpected cancel calls: %+v", calls.cancels)
	}
	if len(calls.observes) != 2 || len(calls.images) != 2 {
		t.Fatalf("observe/image calls = %d/%d, want 2/2", len(calls.observes), len(calls.images))
	}
	for _, req := range calls.images {
		if req.Kind != ImageLatest {
			t.Fatalf("image request kind = %q, want latest", req.Kind)
		}
	}

	// Status snapshots/events must never contain prompts, action text, page
	// content, final answer or credentials.
	forbidden := []string{
		"click the safe button",
		"private action text",
		"fake page content",
		"safe button clicked",
		secret,
	}
	checkNoLeak(t, "snapshot", snap, forbidden)
	checkNoLeak(t, "event", ev, forbidden)
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
}

func checkNoLeak(t *testing.T, label string, value any, forbidden []string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s: %v", label, err)
	}
	text := string(raw)
	for _, needle := range forbidden {
		if needle != "" && strings.Contains(text, needle) {
			t.Fatalf("%s leaked sensitive value %q: %s", label, needle, text)
		}
	}
}

func TestConsentApprovalWaitApprove(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID: action.ID,
				Status:   ActionStatusAwaitingConsent,
				Delivery: DeliveryNotStarted,
				Consent: &ConsentRequest{
					ID:       "consent-1",
					ActionID: action.ID,
					Risk:     "write_click",
				},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Action: &Action{Type: ActionClick, Params: map[string]any{"method": "auto"}}}, nil
			case 1:
				res := lastActionResult(req)
				if res == nil || res.Status != ActionStatusDelivered || res.Delivery != DeliveryDelivered {
					t.Errorf("post-approval action result = %+v", res)
				}
				return ProviderTurn{FinalAnswer: "approved and clicked"}, nil
			default:
				t.Errorf("unexpected call %d", call)
				return ProviderTurn{}, errors.New("unexpected")
			}
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()

	if err := b.SubmitInput(context.Background(), "click with consent"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitEvent(t, events, "awaiting consent", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateAwaitingConsent
	})
	// Backend must pause and wait: no auto-approval, no further provider call.
	if got := provider.callCount(); got != 1 {
		t.Fatalf("provider calls while awaiting consent = %d, want 1", got)
	}
	calls := adapter.snapshotCalls()
	if len(calls.actions) != 1 {
		t.Fatalf("submitted actions = %d, want 1", len(calls.actions))
	}
	actionID := calls.actions[0].ID
	if actionID == "" {
		t.Fatal("action ID was not assigned")
	}
	time.Sleep(10 * time.Millisecond)
	adapter.emit(RuntimeEvent{
		Kind:      RuntimeEventConsentDecided,
		ActionID:  actionID,
		ConsentID: "consent-1",
		Decision:  ConsentApproved,
	})
	adapter.emit(RuntimeEvent{
		Kind:     RuntimeEventActionResult,
		ActionID: actionID,
		Result: &ActionResult{
			ActionID: actionID,
			Status:   ActionStatusDelivered,
			Delivery: DeliveryDelivered,
		},
	})
	waitEvent(t, events, "done after approval", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateDone
	})
	res := waitResult(t, results, "completed after approval", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "approved and clicked"
	})
	if res.Metrics == nil || len(res.Metrics.Actions) != 1 {
		t.Fatalf("consent metrics missing: %+v", res.Metrics)
	}
	actionMetrics := res.Metrics.Actions[0]
	if !actionMetrics.ConsentRequired || actionMetrics.ConsentWaitMs <= 0 || actionMetrics.TotalMs < actionMetrics.ConsentWaitMs {
		t.Fatalf("unexpected consent action metrics: %+v", actionMetrics)
	}
	if res.Metrics.ConsentWaitTotalMs <= 0 || res.Metrics.ActionTotalMs <= 0 {
		t.Fatalf("unexpected aggregate action metrics: %+v", res.Metrics)
	}
	snap := b.Status()
	if snap.Usage.ConsentsRequested != 1 || snap.Usage.ActionsSubmitted != 1 {
		t.Fatalf("unexpected usage: %+v", snap.Usage)
	}
	if len(adapter.snapshotCalls().cancels) != 0 {
		t.Fatal("unexpected cancel after approval")
	}
}

func TestConsentApprovalStopsExpiryTimer(t *testing.T) {
	var expiresAt time.Time
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			expiresAt = time.Now().Add(120 * time.Millisecond)
			return ActionResult{
				ActionID: action.ID,
				Status:   ActionStatusAwaitingConsent,
				Delivery: DeliveryNotStarted,
				Consent: &ConsentRequest{
					ID:        "approve-timer-1",
					ActionID:  action.ID,
					Risk:      "write_click",
					ExpiresAt: expiresAt,
				},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
			case 1:
				res := lastActionResult(req)
				if res == nil || res.Status != ActionStatusDelivered || res.Delivery != DeliveryDelivered {
					t.Errorf("post-approval delayed action result = %+v, want delivered", res)
				}
				return ProviderTurn{FinalAnswer: "approved then delayed result"}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{}, errors.New("unexpected")
			}
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()

	if err := b.SubmitInput(context.Background(), "click with expiring consent"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitEvent(t, events, "awaiting consent", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateAwaitingConsent
	})
	actionID := adapter.snapshotCalls().actions[0].ID
	adapter.emit(RuntimeEvent{
		Kind:      RuntimeEventConsentDecided,
		ActionID:  actionID,
		ConsentID: "approve-timer-1",
		Decision:  ConsentApproved,
	})

	// Wait past the original consent ExpiresAt; the timer must have been
	// stopped on approval so the delayed result below still succeeds.
	if wait := time.Until(expiresAt.Add(30 * time.Millisecond)); wait > 0 {
		time.Sleep(wait)
	}
	adapter.emit(RuntimeEvent{
		Kind:     RuntimeEventActionResult,
		ActionID: actionID,
		Result: &ActionResult{
			ActionID: actionID,
			Status:   ActionStatusDelivered,
			Delivery: DeliveryDelivered,
		},
	})
	waitResult(t, results, "completed after delayed result", func(res TurnResult) bool {
		return res.TurnID == 1 && res.Status == TurnStatusCompleted && res.FinalAnswer == "approved then delayed result"
	})
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
	if calls := adapter.snapshotCalls(); len(calls.cancels) != 0 {
		t.Fatalf("approval expiry timer still fired: cancels=%+v", calls.cancels)
	}
}

func TestConsentDenyTimeoutAndLocalExpiry(t *testing.T) {
	t.Run("deny", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
				return ActionResult{
					ActionID: action.ID,
					Status:   ActionStatusAwaitingConsent,
					Delivery: DeliveryNotStarted,
					Consent:  &ConsentRequest{ID: "deny-1", ActionID: action.ID},
				}, nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
				case 1:
					res := lastActionResult(req)
					if res == nil || res.Status != ActionStatusDenied || res.Delivery != DeliveryNotStarted {
						t.Errorf("denied action result = %+v", res)
					}
					return ProviderTurn{FinalAnswer: "action denied"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected")
				}
			}
		})
		events, unsubscribe := b.Subscribe()
		defer unsubscribe()
		if err := b.SubmitInput(context.Background(), "click"); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, events, "awaiting consent", func(ev StatusEvent) bool {
			return ev.Snapshot.State == StateAwaitingConsent
		})
		actionID := adapter.snapshotCalls().actions[0].ID
		adapter.emit(RuntimeEvent{
			Kind:      RuntimeEventConsentDecided,
			ActionID:  actionID,
			ConsentID: "deny-1",
			Decision:  ConsentDenied,
		})
		waitEvent(t, events, "done after deny", func(ev StatusEvent) bool {
			return ev.Snapshot.State == StateDone
		})
		waitResult(t, results, "completed after deny", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if len(adapter.snapshotCalls().actions) != 1 {
			t.Fatal("denied action must not be resubmitted")
		}
	})

	t.Run("timeout event", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
				return ActionResult{
					ActionID: action.ID,
					Status:   ActionStatusAwaitingConsent,
					Delivery: DeliveryNotStarted,
					Consent:  &ConsentRequest{ID: "timeout-1", ActionID: action.ID},
				}, nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
				case 1:
					res := lastActionResult(req)
					if res == nil || res.Status != ActionStatusTimeout || res.Delivery != DeliveryNotStarted {
						t.Errorf("timed out action result = %+v", res)
					}
					return ProviderTurn{FinalAnswer: "consent timed out"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected")
				}
			}
		})
		events, unsubscribe := b.Subscribe()
		defer unsubscribe()
		if err := b.SubmitInput(context.Background(), "click"); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, events, "awaiting consent", func(ev StatusEvent) bool {
			return ev.Snapshot.State == StateAwaitingConsent
		})
		actionID := adapter.snapshotCalls().actions[0].ID
		adapter.emit(RuntimeEvent{
			Kind:      RuntimeEventConsentDecided,
			ActionID:  actionID,
			ConsentID: "timeout-1",
			Decision:  ConsentTimedOut,
		})
		waitEvent(t, events, "done after timeout", func(ev StatusEvent) bool {
			return ev.Snapshot.State == StateDone
		})
		waitResult(t, results, "completed after timeout", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
	})

	t.Run("local expiry", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
				return ActionResult{
					ActionID: action.ID,
					Status:   ActionStatusAwaitingConsent,
					Delivery: DeliveryNotStarted,
					Consent: &ConsentRequest{
						ID:        "expired-1",
						ActionID:  action.ID,
						ExpiresAt: time.Now().Add(-time.Second),
					},
				}, nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
				case 1:
					res := lastActionResult(req)
					if res == nil || res.Status != ActionStatusTimeout {
						t.Errorf("expired consent action result = %+v", res)
					}
					return ProviderTurn{FinalAnswer: "expired"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "click"); err != nil {
			t.Fatal(err)
		}
		waitResult(t, results, "completed after local expiry", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		cancelCall := waitCancelCall(t, adapter.cancelCh, "consent timeout cancel", func(c cancelCall) bool {
			return c.Reason == "consent_timeout"
		})
		if cancelCall.ActionID == "" {
			t.Fatal("consent timeout cancel missing action ID")
		}
		if got := b.Status().State; got != StateDone {
			t.Fatalf("state = %s, want done", got)
		}
	})
}

func TestWriteActionNoAutoRetry(t *testing.T) {
	cases := []struct {
		name         string
		submitResult func(action Action) (ActionResult, error)
	}{
		{
			name: "unknown delivery",
			submitResult: func(action Action) (ActionResult, error) {
				return ActionResult{ActionID: action.ID, Status: ActionStatusUnknown, Delivery: DeliveryUnknown}, nil
			},
		},
		{
			name: "partial delivery",
			submitResult: func(action Action) (ActionResult, error) {
				return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryPartial}, nil
			},
		},
		{
			name: "submission error after submit",
			submitResult: func(action Action) (ActionResult, error) {
				return ActionResult{}, errors.New("write timed out after dispatch")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
				a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
					return tc.submitResult(action)
				}
				p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
					if call != 0 {
						t.Errorf("provider retreated after unknown write result")
						return ProviderTurn{FinalAnswer: "should not happen"}, nil
					}
					return ProviderTurn{Action: &Action{Type: ActionTypeText, Params: map[string]any{"text": "secret typed text"}}}, nil
				}
			})
			events, unsubscribe := b.Subscribe()
			defer unsubscribe()
			if err := b.SubmitInput(context.Background(), "type something"); err != nil {
				t.Fatal(err)
			}
			ev := waitEvent(t, events, "write failure", func(ev StatusEvent) bool {
				return ev.Kind == EventTurnFailed && ev.Snapshot.State == StateError
			})
			res := waitResult(t, results, "failed result", func(res TurnResult) bool {
				return res.Status == TurnStatusFailed
			})
			snap := b.Status()
			if snap.LastError == nil || snap.LastError.Code != string(CodeActionDeliveryUnknown) {
				t.Fatalf("last error = %+v, want %s", snap.LastError, CodeActionDeliveryUnknown)
			}
			if res.Error == nil || res.Error.Code != CodeActionDeliveryUnknown {
				t.Fatalf("result error = %+v", res.Error)
			}
			if provider.callCount() != 1 {
				t.Fatalf("provider calls = %d, want 1", provider.callCount())
			}
			if got := len(adapter.snapshotCalls().actions); got != 1 {
				t.Fatalf("action submissions = %d, want 1 (no auto retry)", got)
			}
			checkNoLeak(t, "write failure snapshot", snap, []string{"secret typed text", "type something"})
			checkNoLeak(t, "write failure event", ev, []string{"secret typed text", "type something"})
		})
	}
}

func TestToolErrorIsFedBackAndTurnContinues(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{ToolError: &ToolError{Tool: "show_overlay", Message: "invalid show_overlay arguments: too many graphics"}}, nil
			case 1:
				found := false
				for _, item := range req.Context {
					if item.Kind == ContextToolError && item.ToolError != nil && item.ToolError.Tool == "show_overlay" {
						found = true
					}
				}
				if !found {
					t.Errorf("retry request missing tool error context: %+v", req.Context)
				}
				return ProviderTurn{FinalAnswer: "retried"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "show instructions"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "retried" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if got := len(adapter.snapshotCalls().actions); got != 0 {
		t.Fatalf("tool error must not submit actions, got %d", got)
	}
}

func TestUnconfiguredAndUnavailableHonestErrors(t *testing.T) {
	t.Run("unconfigured", func(t *testing.T) {
		b, adapter, provider, _ := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.Model = ModelConfig{}
		})
		events, unsubscribe := b.Subscribe()
		defer unsubscribe()
		if snap := b.Status(); snap.State != StateUnconfigured || snap.ModelDisplayName != "" {
			t.Fatalf("initial status = %+v", snap)
		}
		err := b.SubmitInput(context.Background(), "hello")
		code, ok := agentErrorCode(err)
		if !ok || code != CodeUnconfigured {
			t.Fatalf("SubmitInput error = %v, want code %s", err, CodeUnconfigured)
		}
		ev := waitEvent(t, events, "unconfigured error event", func(ev StatusEvent) bool {
			return ev.Kind == EventError && ev.Snapshot.LastError != nil && ev.Snapshot.LastError.Code == string(CodeUnconfigured)
		})
		if ev.Snapshot.State != StateUnconfigured {
			t.Fatalf("state = %s, want unconfigured", ev.Snapshot.State)
		}
		if provider.callCount() != 0 {
			t.Fatalf("provider called %d times", provider.callCount())
		}
		calls := adapter.snapshotCalls()
		if calls.subscribe != 0 || len(calls.observes) != 0 || len(calls.actions) != 0 {
			t.Fatalf("adapter touched for unconfigured model: %+v", calls)
		}
	})

	t.Run("unavailable", func(t *testing.T) {
		adapter := newFakeAdapter()
		provider := &fakeProvider{}
		b, err := New(context.Background(), Options{
			Model:    ModelConfig{Provider: "fake", Model: "m"},
			Provider: provider,
			Adapter:  nil,
			EventOptions: EventOptions{
				DisableCoalescing: true,
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = b.Close(ctx)
		}()
		if snap := b.Status(); snap.State != StateUnavailable {
			t.Fatalf("state = %s, want unavailable", snap.State)
		}
		err = b.SubmitInput(context.Background(), "hello")
		code, ok := agentErrorCode(err)
		if !ok || code != CodeUnavailable {
			t.Fatalf("SubmitInput error = %v, want code %s", err, CodeUnavailable)
		}
		if provider.callCount() != 0 || len(adapter.snapshotCalls().actions) != 0 {
			t.Fatal("dependencies called while unavailable")
		}
	})
}

func TestProviderErrorRedactionAndBound(t *testing.T) {
	const (
		secret  = "super-secret-token-123"
		prompt  = "my private prompt"
		pageTxt = "private page body"
	)
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Model.DisplayName = "Model " + secret
		o.MaxErrorChars = 120
		o.Getenv = func(key string) (string, bool) {
			if key == DefaultCredentialEnv {
				return secret, true
			}
			return "", false
		}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID: "snap_secret",
				Text:       pageTxt,
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{}, fmt.Errorf(
				"auth failed for %s; input=%s; page=%s; details=%s",
				req.Credential.Reveal(), req.Input, pageTxt, strings.Repeat("x", 400),
			)
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()
	if err := b.SubmitInput(context.Background(), prompt); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, events, "provider failure", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateError && ev.Kind == EventTurnFailed
	})
	res := waitResult(t, results, "failed result", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	snap := b.Status()
	if snap.LastError == nil || snap.LastError.Code != string(CodeProviderError) {
		t.Fatalf("last error = %+v", snap.LastError)
	}
	if !strings.Contains(snap.LastError.Message, "[REDACTED]") {
		t.Fatalf("last error message was not redacted: %q", snap.LastError.Message)
	}
	if got := utf8.RuneCountInString(snap.LastError.Message); got > 120 {
		t.Fatalf("last error message length = %d, want <= 120", got)
	}
	if strings.Contains(snap.ModelDisplayName, secret) || !strings.Contains(snap.ModelDisplayName, "[REDACTED]") {
		t.Fatalf("model display name not redacted: %q", snap.ModelDisplayName)
	}
	if res.Error == nil || res.Error.Code != CodeProviderError {
		t.Fatalf("result error = %+v", res.Error)
	}
	forbidden := []string{secret, prompt, pageTxt}
	checkNoLeak(t, "error snapshot", snap, forbidden)
	checkNoLeak(t, "error event", ev, forbidden)
	checkNoLeak(t, "error result", res, forbidden)
	if provider.callCount() != 1 || len(adapter.snapshotCalls().actions) != 0 {
		t.Fatalf("provider calls=%d actions=%d", provider.callCount(), len(adapter.snapshotCalls().actions))
	}
}

func TestMaxStepsAndLoopGuard(t *testing.T) {
	t.Run("max steps", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 2
			o.MaxRepeatedActions = -1
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"ms": call + 1}}}, nil
			}
		})
		events, unsubscribe := b.Subscribe()
		defer unsubscribe()
		if err := b.SubmitInput(context.Background(), "loop"); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, events, "max steps failure", func(ev StatusEvent) bool {
			return ev.Snapshot.State == StateError
		})
		waitResult(t, results, "max steps failed", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		snap := b.Status()
		if snap.LastError == nil || snap.LastError.Code != string(CodeMaxSteps) {
			t.Fatalf("last error = %+v, want %s", snap.LastError, CodeMaxSteps)
		}
		if provider.callCount() != 2 {
			t.Fatalf("provider calls = %d, want 2", provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 2 {
			t.Fatalf("actions = %d, want 2", got)
		}
	})

	t.Run("loop guard", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 10
			o.MaxRepeatedActions = 2
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"ms": 1}}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "loop"); err != nil {
			t.Fatal(err)
		}
		waitResult(t, results, "loop guard failed", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		snap := b.Status()
		if snap.LastError == nil || snap.LastError.Code != string(CodeLoopGuard) {
			t.Fatalf("last error = %+v, want %s", snap.LastError, CodeLoopGuard)
		}
		if provider.callCount() != 3 {
			t.Fatalf("provider calls = %d, want 3", provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 2 {
			t.Fatalf("actions submitted = %d, want 2", got)
		}
	})
}

func TestDefaultMaxStepsIsUnlimited(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.MaxRepeatedActions = -1
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call < 15 {
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": int64(call + 1)}}}, nil
			}
			return ProviderTurn{FinalAnswer: "long task done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "long task"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "long task done" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if provider.callCount() != 16 || len(adapter.snapshotCalls().actions) != 15 {
		t.Fatalf("provider calls=%d actions=%d, want 16/15", provider.callCount(), len(adapter.snapshotCalls().actions))
	}
}

func TestDefaultRepeatedActionsAllowsLongWaitSequence(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call < 8 {
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": 100}}}, nil
			}
			return ProviderTurn{FinalAnswer: "waited"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "wait for a long job"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "waited" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if provider.callCount() != 9 || len(adapter.snapshotCalls().actions) != 8 {
		t.Fatalf("provider calls=%d actions=%d, want 9/8", provider.callCount(), len(adapter.snapshotCalls().actions))
	}
}

func TestContextKeepsOnlyLatestObservation(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          fmt.Sprintf("snap_%d", call+1),
				ObservationRevision: int64(call + 1),
				GeometryRevision:    1,
				ObservedAt:          time.Now().UTC(),
				Text:                fmt.Sprintf("observation %d", call+1),
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				if !contextContainsObservation(req, "snap_1") {
					t.Errorf("initial request missing snap_1: %+v", req.Context)
				}
				return ProviderTurn{Action: &Action{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}}}, nil
			case 1:
				if contextContainsObservation(req, "snap_1") {
					t.Errorf("second request kept stale observation snap_1: %+v", req.Context)
				}
				if !contextContainsObservation(req, "snap_2") {
					t.Errorf("second request missing fresh observation snap_2: %+v", req.Context)
				}
				if lastActionResult(req) == nil {
					t.Errorf("second request missing action result history: %+v", req.Context)
				}
				if result := lastActionResult(req); result != nil && result.Observation != nil {
					t.Errorf("action result history retained an old observation pointer")
				}
				return ProviderTurn{FinalAnswer: "done"}, nil
			default:
				return ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "do a thing"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if len(adapter.snapshotCalls().observes) != 2 || provider.callCount() != 2 {
		t.Fatalf("observes=%d providerCalls=%d, want 2/2", len(adapter.snapshotCalls().observes), provider.callCount())
	}
}

func TestModelImageRequests(t *testing.T) {
	t.Run("last_n", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxImagesPerRequest = 4
			a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
				if req.Kind == ImageLastN {
					if req.Count != 2 {
						t.Errorf("last_n count = %d, want 2", req.Count)
					}
					return []ImageRef{
						{FrameID: 10, ImageWidth: 10, ImageHeight: 10, Format: "jpeg"},
						{FrameID: 11, ImageWidth: 10, ImageHeight: 10, Format: "jpeg"},
					}, nil
				}
				return []ImageRef{{FrameID: 1}}, nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLastN, Count: 2}}, nil
				case 1:
					var sawLastN bool
					for _, item := range req.Context {
						if item.Kind == ContextImages && len(item.Images) == 2 && item.Images[0].FrameID == 10 && item.Images[1].FrameID == 11 {
							sawLastN = true
						}
					}
					if !sawLastN {
						t.Errorf("provider request missing last_n images: %+v", req.Context)
					}
					return ProviderTurn{FinalAnswer: "saw images"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "look"); err != nil {
			t.Fatal(err)
		}
		waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		calls := adapter.snapshotCalls()
		if len(calls.images) != 2 || calls.images[0].Kind != ImageLatest || calls.images[1].Kind != ImageLastN {
			t.Fatalf("image requests = %+v", calls.images)
		}
		usage := b.Status().Usage
		if usage.ImagesRequested != 2 || usage.ImagesReceived != 3 {
			t.Fatalf("image usage = %+v", usage)
		}
	})

	t.Run("invalid latest count rejected", func(t *testing.T) {
		for _, count := range []int{-1, -5, 2} {
			t.Run(fmt.Sprintf("count_%d", count), func(t *testing.T) {
				b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
					p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
						return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest, Count: count}}, nil
					}
				})
				if err := b.SubmitInput(context.Background(), "look"); err != nil {
					t.Fatal(err)
				}
				waitResult(t, results, "failed", func(res TurnResult) bool {
					return res.Status == TurnStatusFailed
				})
				if snap := b.Status(); snap.LastError == nil || snap.LastError.Code != string(CodeInvalidImageRequest) {
					t.Fatalf("last error = %+v, want %s", snap.LastError, CodeInvalidImageRequest)
				}
				calls := adapter.snapshotCalls()
				// Only the initial context image request may hit the adapter.
				if len(calls.images) != 1 || len(calls.actions) != 0 {
					t.Fatalf("unexpected adapter calls for invalid latest count %d: images=%d actions=%d", count, len(calls.images), len(calls.actions))
				}
			})
		}
	})

	t.Run("latest count one accepted", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest, Count: 1}}, nil
				default:
					return ProviderTurn{FinalAnswer: "got latest"}, nil
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "look"); err != nil {
			t.Fatal(err)
		}
		waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted && res.FinalAnswer == "got latest"
		})
		calls := adapter.snapshotCalls()
		if len(calls.images) != 2 || calls.images[1].Kind != ImageLatest || calls.images[1].Count != 1 {
			t.Fatalf("latest count=1 requests = %+v", calls.images)
		}
	})

	t.Run("invalid request rejected", func(t *testing.T) {
		b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxImagesPerRequest = 2
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLastN, Count: 5}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "look"); err != nil {
			t.Fatal(err)
		}
		waitResult(t, results, "failed", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if snap := b.Status(); snap.LastError == nil || snap.LastError.Code != string(CodeInvalidImageRequest) {
			t.Fatalf("last error = %+v", snap.LastError)
		}
		if calls := adapter.snapshotCalls(); len(calls.actions) != 0 || len(calls.images) != 1 {
			t.Fatalf("unexpected adapter calls: images=%d actions=%d", len(calls.images), len(calls.actions))
		}
	})
}
