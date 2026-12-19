package agentbackend

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestInterruptPreemptsAndDiscardsLateProviderResponse(t *testing.T) {
	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	secondRelease := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce, secondOnce sync.Once

	var secondRequest ProviderRequest
	var secondRequestMu sync.Mutex

	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch req.Input {
			case "first":
				firstOnce.Do(func() { close(firstStarted) })
				// Deliberately ignore ctx to simulate a provider returning a late
				// response after the turn was preempted.
				<-releaseFirst
				return ProviderTurn{
					Action: &Action{Type: ActionClick, Params: map[string]any{"from": "late-first"}},
				}, nil
			case "second":
				secondRequestMu.Lock()
				secondRequest = req
				secondRequestMu.Unlock()
				secondOnce.Do(func() { close(secondStarted) })
				<-secondRelease
				return ProviderTurn{FinalAnswer: "second complete"}, nil
			default:
				t.Errorf("unexpected provider input %q", req.Input)
				return ProviderTurn{}, errors.New("unexpected")
			}
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()

	if err := b.SubmitInput(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, firstStarted, "first provider started")

	if err := b.SubmitInput(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, secondStarted, "second provider started")

	// Preemption decision must be reported in a status event.
	waitEvent(t, events, "preemption notice", func(ev StatusEvent) bool {
		return ev.Kind == EventTurnPreempted || ev.Snapshot.Notice == NoticeNewInputInterrupt || ev.Notice == NoticeNewInputInterrupt
	})
	snap := b.Status()
	if snap.TurnID != 2 {
		t.Fatalf("turn ID = %d, want 2", snap.TurnID)
	}
	if snap.Notice != NoticeNewInputInterrupt {
		t.Fatalf("notice = %q, want %q", snap.Notice, NoticeNewInputInterrupt)
	}

	secondRequestMu.Lock()
	req := secondRequest
	secondRequestMu.Unlock()
	if req.Input != "second" {
		t.Fatalf("second request input = %q", req.Input)
	}
	for _, item := range req.Context {
		if item.Kind == ContextObservation && item.Observation != nil && item.Observation.SnapshotID == "snap_1" {
			t.Fatalf("second turn carried stale first-turn observation: %+v", item.Observation)
		}
		if item.Kind == ContextAction || item.Kind == ContextActionResult || item.Kind == ContextImages {
			// The second turn built fresh images; it must not carry the first
			// turn's late action/result.
			if item.Action != nil {
				t.Fatalf("second turn carried stale action: %+v", item.Action)
			}
			if item.ActionResult != nil {
				t.Fatalf("second turn carried stale action result: %+v", item.ActionResult)
			}
		}
	}
	if !contextContainsObservation(req, "snap_2") {
		t.Fatalf("second turn did not observe fresh snapshot snap_2: %+v", req.Context)
	}

	waitResult(t, results, "superseded result", func(res TurnResult) bool {
		return res.TurnID == 1 && res.Status == TurnStatusSuperseded
	})

	close(secondRelease)
	waitResult(t, results, "second completed", func(res TurnResult) bool {
		return res.TurnID == 2 && res.Status == TurnStatusCompleted && res.FinalAnswer == "second complete"
	})
	if got := b.Status().State; got != StateDone {
		t.Fatalf("state after second = %s, want done", got)
	}

	// Now let the superseded provider return its stale action. It must be
	// discarded: no action submission, no state change.
	close(releaseFirst)
	waitTurnsDone(t, b)
	calls := adapter.snapshotCalls()
	if len(calls.actions) != 0 {
		t.Fatalf("stale late provider action was submitted: %+v", calls.actions)
	}
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}
	if got := b.Status().State; got != StateDone {
		t.Fatalf("state changed after late provider response: %s", got)
	}
}

func TestInterruptDuringActionCancelsActionAndDoesNotRetry(t *testing.T) {
	actionStarted := make(chan struct{})
	var actionOnce sync.Once

	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			actionOnce.Do(func() { close(actionStarted) })
			<-ctx.Done()
			return ActionResult{}, ctx.Err()
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch req.Input {
			case "first":
				return ProviderTurn{Action: &Action{Type: ActionClick, Params: map[string]any{"target": "safe"}}}, nil
			case "second":
				return ProviderTurn{FinalAnswer: "second done"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, actionStarted, "first action started")
	actionID := adapter.snapshotCalls().actions[0].ID

	if err := b.SubmitInput(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "first superseded", func(res TurnResult) bool {
		return res.TurnID == 1 && res.Status == TurnStatusSuperseded
	})
	waitResult(t, results, "second completed", func(res TurnResult) bool {
		return res.TurnID == 2 && res.Status == TurnStatusCompleted
	})
	waitCancelCall(t, adapter.cancelCh, "interrupted action cancel", func(c cancelCall) bool {
		return c.ActionID == actionID && c.Reason == "turn_interrupted"
	})
	waitTurnsDone(t, b)

	calls := adapter.snapshotCalls()
	if len(calls.actions) != 1 {
		t.Fatalf("actions submitted = %d, want 1 (interrupted write must not retry)", len(calls.actions))
	}
	if len(calls.cancels) != 1 || calls.cancels[0].ActionID != actionID {
		t.Fatalf("cancel calls = %+v, want one for %s", calls.cancels, actionID)
	}
	snap := b.Status()
	if snap.State != StateDone || snap.TurnID != 2 {
		t.Fatalf("final status = %+v", snap)
	}
	if snap.Usage.TurnsSuperseded != 1 || snap.Usage.TurnsCompleted != 1 || snap.Usage.ActionsSubmitted != 1 {
		t.Fatalf("usage = %+v", snap.Usage)
	}
}

func TestCancelDuringConsentIsIdempotentAndInvalidates(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID: action.ID,
				Status:   ActionStatusAwaitingConsent,
				Delivery: DeliveryNotStarted,
				Consent:  &ConsentRequest{ID: "cancel-consent", ActionID: action.ID},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call != 0 {
				return ProviderTurn{FinalAnswer: "should not be called"}, nil
			}
			return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()

	if err := b.SubmitInput(context.Background(), "click and wait"); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, events, "awaiting consent", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateAwaitingConsent
	})
	actionID := adapter.snapshotCalls().actions[0].ID

	if err := b.Cancel(context.Background()); err != nil {
		t.Fatalf("first Cancel: %v", err)
	}
	if err := b.Cancel(context.Background()); err != nil {
		t.Fatalf("second Cancel: %v", err)
	}
	waitEvent(t, events, "cancelled", func(ev StatusEvent) bool {
		return ev.Kind == EventTurnCancelled && ev.Snapshot.State == StatePaused
	})
	waitResult(t, results, "cancelled result", func(res TurnResult) bool {
		return res.Status == TurnStatusCancelled
	})
	waitCancelCall(t, adapter.cancelCh, "cancel action request", func(c cancelCall) bool {
		return c.ActionID == actionID && c.Reason == "user_cancel"
	})
	waitTurnsDone(t, b)

	// Late consent approval/result events must be ignored after cancel.
	adapter.emit(RuntimeEvent{
		Kind:      RuntimeEventConsentDecided,
		ActionID:  actionID,
		ConsentID: "cancel-consent",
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
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.callCount())
	}
	if got := len(adapter.snapshotCalls().cancels); got != 1 {
		t.Fatalf("cancel calls = %d, want 1 (idempotent)", got)
	}
	snap := b.Status()
	if snap.State != StatePaused || snap.TurnStatus != TurnStatusCancelled || snap.Notice != NoticeCancelled {
		t.Fatalf("status after cancel = %+v", snap)
	}
	if snap.Usage.TurnsCancelled != 1 {
		t.Fatalf("usage = %+v", snap.Usage)
	}
}

func TestQueueModeWaitsForSafeBoundaryAndFreshContext(t *testing.T) {
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once

	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.TurnPolicy = TurnPolicyQueue
		o.MaxQueuedInputs = 1
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch req.Input {
			case "first":
				firstOnce.Do(func() { close(firstStarted) })
				<-releaseFirst
				return ProviderTurn{FinalAnswer: "first done"}, nil
			case "second":
				return ProviderTurn{FinalAnswer: "second done"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected")
			}
		}
	})
	events, unsubscribe := b.Subscribe()
	defer unsubscribe()

	if err := b.SubmitInput(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, firstStarted, "first provider started")

	if err := b.SubmitInput(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, events, "queued notice", func(ev StatusEvent) bool {
		return ev.Kind == EventTurnQueued || ev.Snapshot.Notice == NoticeNewInputQueued
	})
	snap := b.Status()
	if snap.QueuedInputs != 1 || snap.Notice != NoticeNewInputQueued || snap.TurnStatus != TurnStatusRunning {
		t.Fatalf("queued status = %+v", snap)
	}
	if provider.callCount() != 1 {
		t.Fatalf("second input ran before first completed (calls=%d)", provider.callCount())
	}

	err := b.SubmitInput(context.Background(), "third")
	if code, ok := agentErrorCode(err); !ok || code != CodeQueueFull {
		t.Fatalf("third input error = %v, want %s", err, CodeQueueFull)
	}

	close(releaseFirst)
	firstRes := waitResult(t, results, "first completed", func(res TurnResult) bool {
		return res.TurnID == 1 && res.Status == TurnStatusCompleted
	})
	if firstRes.FinalAnswer != "first done" {
		t.Fatalf("first final answer = %q", firstRes.FinalAnswer)
	}
	secondRes := waitResult(t, results, "second completed", func(res TurnResult) bool {
		return res.TurnID == 2 && res.Status == TurnStatusCompleted
	})
	if secondRes.FinalAnswer != "second done" {
		t.Fatalf("second final answer = %q", secondRes.FinalAnswer)
	}

	calls, reqs := provider.snapshot()
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
	// Second turn must use fresh context, not stale images/observations.
	secondReq := reqs[1]
	if secondReq.Input != "second" {
		t.Fatalf("second provider input = %q", secondReq.Input)
	}
	if contextContainsObservation(secondReq, "snap_1") {
		t.Fatalf("second turn carried first-turn observation: %+v", secondReq.Context)
	}
	if !contextContainsObservation(secondReq, "snap_2") {
		t.Fatalf("second turn did not observe fresh snap_2: %+v", secondReq.Context)
	}
	for _, item := range secondReq.Context {
		if item.Kind == ContextActionResult || item.Kind == ContextAction {
			t.Fatalf("second turn carried stale action context: %+v", item)
		}
	}

	final := b.Status()
	if final.State != StateDone || final.TurnStatus != TurnStatusCompleted || final.QueuedInputs != 0 {
		t.Fatalf("final status = %+v", final)
	}
	if final.Usage.TurnsStarted != 2 || final.Usage.TurnsCompleted != 2 {
		t.Fatalf("usage = %+v", final.Usage)
	}
	if got := len(adapter.snapshotCalls().actions); got != 0 {
		t.Fatalf("unexpected actions: %d", got)
	}
}

func TestCloseCancelsActiveTurnAndRejectsNewInput(t *testing.T) {
	actionStarted := make(chan struct{})
	var actionOnce sync.Once
	ctxCanceled := make(chan struct{})
	var cancelOnce sync.Once

	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			actionOnce.Do(func() { close(actionStarted) })
			<-ctx.Done()
			cancelOnce.Do(func() { close(ctxCanceled) })
			return ActionResult{}, ctx.Err()
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "click"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, actionStarted, "action started")
	actionID := adapter.snapshotCalls().actions[0].ID

	closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.Close(closeCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitSignal(t, ctxCanceled, "action context canceled")
	waitCancelCall(t, adapter.cancelCh, "close cancel action", func(c cancelCall) bool {
		return c.ActionID == actionID && c.Reason == "backend_closed"
	})
	waitResult(t, results, "closed result", func(res TurnResult) bool {
		return res.Status == TurnStatusCancelled
	})
	err := b.SubmitInput(context.Background(), "after close")
	if code, ok := agentErrorCode(err); !ok || code != CodeClosed {
		t.Fatalf("SubmitInput after close = %v, want %s", err, CodeClosed)
	}
	if snap := b.Status(); snap.TurnStatus != TurnStatusCancelled || snap.State != StatePaused {
		t.Fatalf("status after close = %+v", snap)
	}
	if err := b.Cancel(context.Background()); err != nil {
		t.Fatalf("Cancel after close: %v", err)
	}
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestCloseWaitsForCancelGoroutines(t *testing.T) {
	actionStarted := make(chan struct{})
	cancelStarted := make(chan struct{})
	releaseCancel := make(chan struct{})
	var actionOnce, cancelOnce sync.Once

	b, adapter, _, _ := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			actionOnce.Do(func() { close(actionStarted) })
			<-ctx.Done()
			return ActionResult{}, ctx.Err()
		}
		a.cancelFn = func(ctx context.Context, actionID, reason string) error {
			cancelOnce.Do(func() { close(cancelStarted) })
			<-releaseCancel
			return nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{Action: &Action{Type: ActionClick}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "click"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, actionStarted, "action started")
	actionID := adapter.snapshotCalls().actions[0].ID

	closeDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		closeDone <- b.Close(ctx)
	}()
	waitSignal(t, cancelStarted, "cancel goroutine started")

	select {
	case err := <-closeDone:
		t.Fatalf("Close returned before tracked cancel goroutine finished: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	close(releaseCancel)
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return after cancel goroutine finished")
	}
	waitTurnsDone(t, b)
	calls := adapter.snapshotCalls()
	if len(calls.cancels) != 1 || calls.cancels[0].ActionID != actionID || calls.cancels[0].Reason != "backend_closed" {
		t.Fatalf("unexpected cancel calls: %+v", calls.cancels)
	}
}

func TestCloseBoundedWhenTurnHangs(t *testing.T) {
	providerStarted := make(chan struct{})
	releaseProvider := make(chan struct{})
	var providerOnce sync.Once

	b, _, _, _ := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			providerOnce.Do(func() { close(providerStarted) })
			<-releaseProvider // Deliberately ignore ctx to simulate a hung adapter.
			return ProviderTurn{FinalAnswer: "late"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "hang"); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, providerStarted, "provider started")

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	err := b.Close(ctx)
	elapsed := time.Since(start)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close bounded error = %v, want nil or DeadlineExceeded", err)
	}
	if elapsed < 40*time.Millisecond {
		t.Fatalf("Close returned after %v without waiting for in-flight turn", elapsed)
	}
	if elapsed > time.Second {
		t.Fatalf("Close elapsed %v, want bounded shutdown", elapsed)
	}
	close(releaseProvider)
	waitTurnsDone(t, b)
}
