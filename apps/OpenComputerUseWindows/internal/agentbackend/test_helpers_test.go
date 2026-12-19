package agentbackend

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

type cancelCall struct {
	ActionID string
	Reason   string
}

type fakeAdapter struct {
	mu sync.Mutex

	observes  []ObserveRequest
	images    []ImageRequest
	actions   []Action
	cancels   []cancelCall
	subscribe int

	observeN int
	imagesN  int
	submitN  int

	eventsCh     chan RuntimeEvent
	cancelCh     chan cancelCall
	subscribeErr error
	subscribeNil bool
	observeFn    func(ctx context.Context, req ObserveRequest, call int) (Observation, error)
	imagesFn     func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error)
	submitFn     func(ctx context.Context, action Action, call int) (ActionResult, error)
	cancelFn     func(ctx context.Context, actionID, reason string) error
}

func newFakeAdapter() *fakeAdapter {
	return &fakeAdapter{
		eventsCh: make(chan RuntimeEvent, 64),
		cancelCh: make(chan cancelCall, 32),
	}
}

func (a *fakeAdapter) Observe(ctx context.Context, req ObserveRequest) (Observation, error) {
	a.mu.Lock()
	call := a.observeN
	a.observeN++
	a.observes = append(a.observes, req)
	fn := a.observeFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return Observation{
		SnapshotID:          fmt.Sprintf("snap_%d", call+1),
		ObservationRevision: int64(call + 1),
		GeometryRevision:    1,
		ObservedAt:          time.Now().UTC(),
		Text:                "fake page content",
	}, nil
}

func (a *fakeAdapter) RequestImages(ctx context.Context, req ImageRequest) ([]ImageRef, error) {
	a.mu.Lock()
	call := a.imagesN
	a.imagesN++
	a.images = append(a.images, req)
	fn := a.imagesFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return []ImageRef{{
		FrameID:          uint64(call + 1),
		PTSus:            int64(call+1) * 1000,
		GeometryRevision: 1,
		SourceWidth:      100,
		SourceHeight:     50,
		ImageWidth:       50,
		ImageHeight:      25,
		ScalePercent:     50,
		Format:           "jpeg",
		Data:             []byte("fake-image-bytes"),
	}}, nil
}

func (a *fakeAdapter) SubmitAction(ctx context.Context, action Action) (ActionResult, error) {
	a.mu.Lock()
	call := a.submitN
	a.submitN++
	a.actions = append(a.actions, action)
	fn := a.submitFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, action, call)
	}
	return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
}

func (a *fakeAdapter) CancelAction(ctx context.Context, actionID string, reason string) error {
	a.mu.Lock()
	a.cancels = append(a.cancels, cancelCall{ActionID: actionID, Reason: reason})
	fn := a.cancelFn
	a.mu.Unlock()
	select {
	case a.cancelCh <- cancelCall{ActionID: actionID, Reason: reason}:
	default:
	}
	if fn != nil {
		return fn(ctx, actionID, reason)
	}
	return nil
}

func (a *fakeAdapter) SubscribeEvents(ctx context.Context) (<-chan RuntimeEvent, error) {
	a.mu.Lock()
	a.subscribe++
	err := a.subscribeErr
	nilCh := a.subscribeNil
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if nilCh {
		return nil, nil
	}
	return a.eventsCh, nil
}

func (a *fakeAdapter) emit(ev RuntimeEvent) {
	a.eventsCh <- ev
}

func (a *fakeAdapter) closeEvents() {
	close(a.eventsCh)
}

type adapterCalls struct {
	observes  []ObserveRequest
	images    []ImageRequest
	actions   []Action
	cancels   []cancelCall
	subscribe int
}

func (a *fakeAdapter) snapshotCalls() adapterCalls {
	a.mu.Lock()
	defer a.mu.Unlock()
	return adapterCalls{
		observes:  append([]ObserveRequest(nil), a.observes...),
		images:    append([]ImageRequest(nil), a.images...),
		actions:   append([]Action(nil), a.actions...),
		cancels:   append([]cancelCall(nil), a.cancels...),
		subscribe: a.subscribe,
	}
}

type fakeProvider struct {
	mu    sync.Mutex
	calls int
	reqs  []ProviderRequest
	fn    func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error)
}

func (p *fakeProvider) Generate(ctx context.Context, req ProviderRequest) (ProviderTurn, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	reqCopy := req
	reqCopy.Context = append([]ContextItem(nil), req.Context...)
	p.reqs = append(p.reqs, reqCopy)
	fn := p.fn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return ProviderTurn{FinalAnswer: "ok"}, nil
}

func (p *fakeProvider) snapshot() (int, []ProviderRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reqs := make([]ProviderRequest, len(p.reqs))
	copy(reqs, p.reqs)
	return p.calls, reqs
}

func (p *fakeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func newTestBackend(t *testing.T, configure func(*Options, *fakeAdapter, *fakeProvider)) (*Backend, *fakeAdapter, *fakeProvider, <-chan TurnResult) {
	t.Helper()
	adapter := newFakeAdapter()
	provider := &fakeProvider{}
	results := make(chan TurnResult, 64)
	opts := Options{
		Model: ModelConfig{
			Provider:    "fake",
			Model:       "fake-model",
			DisplayName: "Fake Model",
		},
		Provider: provider,
		Adapter:  adapter,
		EventOptions: EventOptions{
			DisableCoalescing: true,
		},
		Getenv: func(string) (string, bool) { return "", false },
		OnTurnResult: func(result TurnResult) {
			results <- result
		},
	}
	if configure != nil {
		configure(&opts, adapter, provider)
	}
	b, err := New(context.Background(), opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = b.Close(ctx)
	})
	return b, adapter, provider, results
}

func waitEvent(t *testing.T, ch <-chan StatusEvent, desc string, pred func(StatusEvent) bool) StatusEvent {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed while waiting for %s", desc)
			}
			if pred == nil || pred(ev) {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for status event: %s", desc)
		}
	}
}

func waitResult(t *testing.T, ch <-chan TurnResult, desc string, pred func(TurnResult) bool) TurnResult {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case res := <-ch:
			if pred == nil || pred(res) {
				return res
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for turn result: %s", desc)
		}
	}
}

func waitSignal(t *testing.T, ch <-chan struct{}, desc string) {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", desc)
	}
}

func waitCancelCall(t *testing.T, ch <-chan cancelCall, desc string, pred func(cancelCall) bool) cancelCall {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case call := <-ch:
			if pred == nil || pred(call) {
				return call
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for cancel call: %s", desc)
		}
	}
}

func waitTurnsDone(t *testing.T, b *Backend) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		b.turnWG.Wait()
		close(done)
	}()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		t.Fatalf("timed out waiting for turn goroutines to finish")
	}
}

func agentErrorCode(err error) (ErrorCode, bool) {
	ae, ok := err.(*AgentError)
	if !ok || ae == nil {
		return "", false
	}
	return ae.Code, true
}
