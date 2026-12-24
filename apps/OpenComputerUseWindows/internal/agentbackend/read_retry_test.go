package agentbackend

import (
	"context"
	"errors"
	"testing"
	"time"
)

type transientTestError struct {
	message string
}

func (e transientTestError) Error() string   { return e.message }
func (e transientTestError) Temporary() bool { return true }

type permanentTestError struct{}

func (permanentTestError) Error() string   { return "permanent failure" }
func (permanentTestError) Temporary() bool { return false }

func TestObserveRetriesTransientErrorAndCountsMetrics(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return Observation{}, transientTestError{message: "transient observe"}
			}
			return Observation{
				SnapshotID:          "snap_retry",
				ObservationRevision: 2,
				GeometryRevision:    1,
				ObservedAt:          time.Now().UTC(),
				Text:                "retried observation",
			}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "retry observe"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "observe retry completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if calls := adapter.snapshotCalls(); len(calls.observes) != 2 {
		t.Fatalf("observe calls = %d, want 2", len(calls.observes))
	}
	if res.Metrics == nil || res.Metrics.ObserveRetries != 1 || res.Metrics.Observations != 1 {
		t.Fatalf("observe retry metrics = %+v", res.Metrics)
	}
}

func TestObservePersistentTransientErrorIsBounded(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{}, transientTestError{message: "still transient"}
		}
	})
	if err := b.SubmitInput(context.Background(), "persistent observe failure"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "persistent observe failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeObservationFailed {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeObservationFailed)
	}
	if calls := adapter.snapshotCalls(); len(calls.observes) != readRetryMaxAttempts {
		t.Fatalf("observe calls = %d, want %d", len(calls.observes), readRetryMaxAttempts)
	}
	if res.Metrics == nil || res.Metrics.ObserveRetries != readRetryMaxAttempts-1 || res.Metrics.Observations != 1 {
		t.Fatalf("persistent observe metrics = %+v", res.Metrics)
	}
}

func TestObservePermanentErrorIsNotRetried(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{}, permanentTestError{}
		}
	})
	if err := b.SubmitInput(context.Background(), "permanent observe failure"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "permanent observe failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if calls := adapter.snapshotCalls(); len(calls.observes) != 1 {
		t.Fatalf("observe calls = %d, want 1 (permanent errors not retried)", len(calls.observes))
	}
	if res.Metrics == nil || res.Metrics.ObserveRetries != 0 {
		t.Fatalf("permanent observe metrics = %+v", res.Metrics)
	}
}

func TestObserveRetryStopsOnCancel(t *testing.T) {
	called := make(chan struct{}, 1)
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			select {
			case called <- struct{}{}:
			default:
			}
			return Observation{}, transientTestError{message: "transient before cancel"}
		}
	})
	if err := b.SubmitInput(context.Background(), "cancel during retry"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitSignal(t, called, "first observe attempt")
	start := time.Now()
	if err := b.Cancel(context.Background()); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	res := waitResult(t, results, "cancelled observe retry", func(res TurnResult) bool {
		return res.Status == TurnStatusCancelled
	})
	if elapsed := time.Since(start); elapsed >= readRetryInitialDelay {
		t.Fatalf("cancelled retry waited %v, want immediate stop before %v backoff", elapsed, readRetryInitialDelay)
	}
	if calls := adapter.snapshotCalls(); len(calls.observes) != 1 {
		t.Fatalf("observe calls = %d, want 1 after cancellation", len(calls.observes))
	}
	if res.Metrics != nil && res.Metrics.ObserveRetries != 0 {
		t.Fatalf("cancelled observe metrics = %+v", res.Metrics)
	}
}

func TestAutomaticFramePullRetriesTransientError(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			if call == 0 {
				return nil, transientTestError{message: "transient image pull"}
			}
			return []ImageRef{{
				FrameID: 9, PTSus: 9000, GeometryRevision: 1, Format: "jpeg",
				Data: []byte("retried-frame"),
			}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "retry automatic frame"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "automatic frame retry completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if calls := adapter.snapshotCalls(); len(calls.images) != 2 {
		t.Fatalf("image calls = %d, want 2", len(calls.images))
	}
	if res.Metrics == nil || res.Metrics.ImageRetries != 1 || res.Metrics.FramePushFrames != 1 {
		t.Fatalf("automatic frame retry metrics = %+v", res.Metrics)
	}
}

func TestExplicitImageRequestRetriesTransientError(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			if call == 0 {
				return nil, transientTestError{message: "transient explicit pull"}
			}
			return []ImageRef{{
				FrameID: 10, PTSus: 10000, GeometryRevision: 1, Format: "jpeg",
				Data: []byte("explicit-frame"),
			}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			}
			return ProviderTurn{FinalAnswer: "explicit retry done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "retry explicit images"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "explicit image retry completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "explicit retry done"
	})
	if calls := adapter.snapshotCalls(); len(calls.images) != 2 {
		t.Fatalf("image calls = %d, want 2", len(calls.images))
	}
	if calls, _ := provider.snapshot(); calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
	if res.Metrics == nil || res.Metrics.ImageRetries != 1 || res.Metrics.ImageRequests != 1 {
		t.Fatalf("explicit image retry metrics = %+v", res.Metrics)
	}
}

func TestActionsAreNeverRetriedForTransientErrors(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{}, transientTestError{message: "transient action submit"}
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{Action: &Action{
				Type:   ActionWait,
				Params: map[string]any{"durationMs": float64(1)},
			}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "action transient error"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "action transient failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeActionError {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeActionError)
	}
	if calls := adapter.snapshotCalls(); len(calls.actions) != 1 {
		t.Fatalf("action submissions = %d, want 1 (actions never retried)", len(calls.actions))
	}
}

func TestIsTransientReadError(t *testing.T) {
	if isTransientReadError(nil) {
		t.Fatal("nil error must not be transient")
	}
	if !isTransientReadError(transientTestError{message: "temp"}) {
		t.Fatal("Temporary()==true error must be transient")
	}
	if isTransientReadError(permanentTestError{}) {
		t.Fatal("Temporary()==false error must not be transient")
	}
	if isTransientReadError(errors.New("plain")) {
		t.Fatal("plain error must not be transient")
	}
	if isTransientReadError(context.Canceled) || isTransientReadError(context.DeadlineExceeded) {
		t.Fatal("context errors must not be transient")
	}
}
