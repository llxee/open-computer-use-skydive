package agentbackend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

func TestNormalizeFramePushPolicy(t *testing.T) {
	got, err := NormalizeFramePushPolicy(FramePushPolicy{})
	if err != nil {
		t.Fatalf("zero policy: %v", err)
	}
	want := FramePushPolicy{Mode: FramePushLatest, WindowMs: DefaultFramePushWindowMs, MaxFrames: DefaultFramePushMaxFrames, MaxBytes: DefaultFramePushMaxBytes}
	if got != want {
		t.Fatalf("zero policy = %+v, want %+v", got, want)
	}
	got, err = NormalizeFramePushPolicy(FramePushPolicy{Mode: " WINDOW ", WindowMs: 1500, MaxFrames: 2})
	if err != nil {
		t.Fatalf("window policy: %v", err)
	}
	if got.Mode != FramePushWindow || got.WindowMs != 1500 || got.MaxFrames != 2 || got.MaxBytes != DefaultFramePushMaxBytes {
		t.Fatalf("window policy = %+v", got)
	}
	got, err = NormalizeFramePushPolicy(FramePushPolicy{Mode: FramePushWindow, MaxBytes: 128 << 10})
	if err != nil {
		t.Fatalf("custom maxBytes policy: %v", err)
	}
	if got.MaxBytes != 128<<10 {
		t.Fatalf("custom maxBytes = %d, want %d", got.MaxBytes, 128<<10)
	}
	for _, bad := range []FramePushPolicy{
		{Mode: "stream"},
		{Mode: FramePushWindow, WindowMs: MinFramePushWindowMs - 1},
		{Mode: FramePushWindow, WindowMs: MaxFramePushWindowMs + 1},
		{Mode: FramePushWindow, MaxFrames: MaxFramePushMaxFrames + 1},
		{Mode: FramePushWindow, MaxBytes: MinFramePushMaxBytes - 1},
		{Mode: FramePushWindow, MaxBytes: MaxFramePushMaxBytes + 1},
	} {
		if _, err := NormalizeFramePushPolicy(bad); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("NormalizeFramePushPolicy(%+v) error = %v, want ErrInvalidOptions", bad, err)
		}
	}
}

func TestNewRejectsInvalidFramePushPolicy(t *testing.T) {
	_, err := New(context.Background(), Options{
		Model:     ModelConfig{Provider: "fake", Model: "fake"},
		FramePush: FramePushPolicy{Mode: "invalid"},
	})
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("New invalid policy error = %v, want ErrInvalidOptions", err)
	}
}

type framePushResultAdapter struct {
	*fakeAdapter
	mu           sync.Mutex
	resultCalls  []ImageRequest
	requestCalls []ImageRequest
	resultFn     func(ctx context.Context, req ImageRequest, call int) (ImageResult, error)
	requestFn    func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error)
}

func (a *framePushResultAdapter) RequestImages(ctx context.Context, req ImageRequest) ([]ImageRef, error) {
	a.mu.Lock()
	call := len(a.requestCalls)
	a.requestCalls = append(a.requestCalls, req)
	fn := a.requestFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return a.fakeAdapter.RequestImages(ctx, req)
}

func (a *framePushResultAdapter) RequestImagesResult(ctx context.Context, req ImageRequest) (ImageResult, error) {
	a.mu.Lock()
	call := len(a.resultCalls)
	a.resultCalls = append(a.resultCalls, req)
	fn := a.resultFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return ImageResult{}, nil
}

func (a *framePushResultAdapter) snapshotResultCalls() ([]ImageRequest, []ImageRequest) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]ImageRequest(nil), a.resultCalls...), append([]ImageRequest(nil), a.requestCalls...)
}

func lastFramePushItem(req ProviderRequest) *ContextItem {
	for i := len(req.Context) - 1; i >= 0; i-- {
		if req.Context[i].Kind == ContextImages && req.Context[i].FramePush != nil {
			item := req.Context[i]
			return &item
		}
	}
	return nil
}

func TestNativeInputNeverFallsBackToObserve(t *testing.T) {
	for _, tc := range []string{"automatic", "missing guard", "explicit pull"} {
		t.Run(tc, func(t *testing.T) {
			wrapper := &framePushResultAdapter{}
			b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
				wrapper.fakeAdapter = a
				o.Adapter, o.NativeInput = wrapper, true
				o.FramePush = FramePushPolicy{Mode: FramePushLatest}
				wrapper.resultFn = func(context.Context, ImageRequest, int) (ImageResult, error) {
					result := ImageResult{Images: []ImageRef{{FrameID: 1, Data: []byte("image")}}}
					if tc != "missing guard" {
						result.InputGuard = &Observation{Scope: "desktop", SnapshotID: "guard1", Desktop: &ObservationDesktop{}}
					}
					return result, nil
				}
				p.fn = func(_ context.Context, req ProviderRequest, _ int) (ProviderTurn, error) {
					if tc == "missing guard" || !contextContainsObservation(req, "guard1") || lastFramePushItem(req) == nil {
						t.Error("provider called without guarded frame")
					}
					if tc == "explicit pull" {
						return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
					}
					return ProviderTurn{FinalAnswer: "done"}, nil
				}
			})
			if err := b.SubmitInput(context.Background(), "native"); err != nil {
				t.Fatal(err)
			}
			res := waitResult(t, results, "native", func(TurnResult) bool { return true })
			pulls, explicit := wrapper.snapshotResultCalls()
			if len(adapter.snapshotCalls().observes) != 0 || len(pulls) != 1 || len(explicit) != 0 || res.Metrics == nil || res.Metrics.Observations != 0 {
				t.Fatal("unexpected Observe or frame pull")
			}
			if tc == "automatic" {
				if res.Status != TurnStatusCompleted {
					t.Fatalf("native turn: %v", res.Error)
				}
			} else if res.Status != TurnStatusFailed || res.Error == nil || (tc == "missing guard" && res.Error.Code != CodeImageRequestFailed) || (tc == "explicit pull" && res.Error.Code != CodeInvalidResponse) {
				t.Fatalf("expected rejection for %s, got %v", tc, res.Error)
			}
		})
	}
}

func TestFramePushOffSkipsAutomaticPullButExplicitRequestStillWorks(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				if lastFramePushItem(req) != nil {
					t.Errorf("off mode pushed automatic frames: %+v", req.Context)
				}
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			}
			return ProviderTurn{FinalAnswer: "explicit pull done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "look only when asked"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "explicit pull done"
	})
	calls := adapter.snapshotCalls()
	if len(calls.images) != 1 || calls.images[0].Kind != ImageLatest {
		t.Fatalf("image calls = %+v, want only explicit latest pull", calls.images)
	}
	if b.Status().Usage.ImagesRequested != 1 || b.Status().Usage.ImagesReceived != 1 {
		t.Fatalf("usage = %+v, want 1 explicit image request/received", b.Status().Usage)
	}
	if res.Metrics == nil || res.Metrics.FramePushMode != string(FramePushOff) || res.Metrics.FramePushes != 0 {
		t.Fatalf("frame push metrics = %+v", res.Metrics)
	}
	if calls, _ := provider.snapshot(); calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
}

func TestFramePushLatestAnnotatesContextAndMetrics(t *testing.T) {
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			item := lastFramePushItem(req)
			if item == nil || item.FramePush == nil {
				t.Errorf("latest push missing metadata item: %+v", req.Context)
			} else {
				meta := item.FramePush
				if meta.Mode != FramePushLatest || meta.Returned != 1 || meta.Delivered != 1 || meta.Degraded {
					t.Errorf("latest push metadata = %+v", meta)
				}
				if len(item.Images) != 1 || item.Images[0].FrameID != 1 {
					t.Errorf("latest push images = %+v", item.Images)
				}
			}
			return ProviderTurn{FinalAnswer: "ok"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.Metrics == nil {
		t.Fatal("missing metrics")
	}
	if res.Metrics.FramePushMode != string(FramePushLatest) || res.Metrics.FramePushes != 1 ||
		res.Metrics.FramePushFrames != 1 || res.Metrics.FramePushBytes != int64(len("fake-image-bytes")) {
		t.Fatalf("frame push metrics = %+v", res.Metrics)
	}
	if len(res.Metrics.ProviderSteps) != 1 || res.Metrics.ProviderSteps[0].PushedFrames != 1 ||
		res.Metrics.ProviderSteps[0].PushedBytes != int64(len("fake-image-bytes")) {
		t.Fatalf("provider step metrics = %+v", res.Metrics.ProviderSteps)
	}
	if calls, _ := provider.snapshot(); calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
}

func TestFramePushWindowDedupBoundedAndMetadata(t *testing.T) {
	wrapper := &framePushResultAdapter{}
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		wrapper.fakeAdapter = a
		o.Adapter = wrapper
		o.FramePush = FramePushPolicy{Mode: FramePushWindow, WindowMs: 1500, MaxFrames: 2}
		wrapper.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
			mk := func(id uint64, data string) ImageRef {
				return ImageRef{FrameID: id, PTSus: int64(id) * 1000, GeometryRevision: 1, Format: "jpeg", Data: []byte(data)}
			}
			if call == 0 {
				return ImageResult{Images: []ImageRef{mk(10, "a"), mk(11, "bb"), mk(11, "bbb")}}, nil
			}
			return ImageResult{Images: []ImageRef{mk(11, "bb"), mk(12, "ccc"), mk(13, "dddd")}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			var pushItems []ContextItem
			for _, item := range req.Context {
				if item.Kind == ContextImages && item.FramePush != nil {
					pushItems = append(pushItems, item)
				}
			}
			if len(pushItems) != 1 {
				t.Errorf("call %d push context items = %d, want exactly 1 transient item", call, len(pushItems))
				return ProviderTurn{FinalAnswer: "done"}, nil
			}
			item := pushItems[0]
			meta := item.FramePush
			switch call {
			case 0:
				if meta.Returned != 3 || meta.Delivered != 1 || !meta.Truncated || meta.SkippedDuplicates != 1 {
					t.Errorf("call 0 push metadata = %+v", meta)
				}
				if len(item.Images) != 1 || item.Images[0].FrameID != 11 {
					t.Errorf("call 0 images = %+v", item.Images)
				}
				return ProviderTurn{Action: &Action{
					Type:   ActionClick,
					Target: map[string]any{"kind": "element", "snapshotId": "snap_1"},
					Params: map[string]any{"method": "auto"},
				}}, nil
			default:
				if meta.Returned != 3 || meta.Delivered != 2 || meta.SkippedDuplicates != 0 || !meta.Truncated {
					t.Errorf("call 1 push metadata = %+v", meta)
				}
				if len(item.Images) != 2 || item.Images[0].FrameID != 12 || item.Images[1].FrameID != 13 {
					t.Errorf("call 1 images = %+v", item.Images)
				}
				return ProviderTurn{FinalAnswer: "window push done"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "check window"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "window push done"
	})
	resultCalls, requestCalls := wrapper.snapshotResultCalls()
	if len(requestCalls) != 0 {
		t.Fatalf("unexpected RequestImages calls for window adapter: %+v", requestCalls)
	}
	if len(resultCalls) != 2 {
		t.Fatalf("RequestImagesResult calls = %+v, want 2", resultCalls)
	}
	for _, req := range resultCalls {
		if req.Kind != ImageWindow || req.WindowMs != 1500 || req.MaxFrames != 2 {
			t.Fatalf("window push request = %+v", req)
		}
	}
	if b.Status().Usage.ImagesRequested != 2 || b.Status().Usage.ImagesReceived != 6 {
		t.Fatalf("usage = %+v, want 2 requests / 6 returned frames", b.Status().Usage)
	}
	if res.Metrics == nil || res.Metrics.FramePushMode != string(FramePushWindow) ||
		res.Metrics.FramePushes != 2 || res.Metrics.FramePushFrames != 3 ||
		res.Metrics.FramePushSkippedDuplicates != 1 ||
		res.Metrics.FramePushBytes != int64(len("bb")+len("cccdddd")) {
		t.Fatalf("frame push metrics = %+v", res.Metrics)
	}
	if len(res.Metrics.ProviderSteps) != 2 ||
		res.Metrics.ProviderSteps[0].PushedFrames != 1 ||
		res.Metrics.ProviderSteps[1].PushedFrames != 2 {
		t.Fatalf("provider step push metrics = %+v", res.Metrics.ProviderSteps)
	}
	if calls, _ := provider.snapshot(); calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
}

func TestFramePushWindowZeroFrameDegradedMetadata(t *testing.T) {
	wrapper := &framePushResultAdapter{}
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		wrapper.fakeAdapter = a
		o.Adapter = wrapper
		o.FramePush = FramePushPolicy{Mode: FramePushWindow, WindowMs: 1500, MaxFrames: 2}
		reasons := []string{"no_frames_in_window"}
		wrapper.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
			return ImageResult{
				Images: nil,
				Meta: &ImagePullMeta{
					Kind:              ImageWindow,
					RequestedWindowMs: 1500,
					Degraded:          true,
					DegradedReasons:   reasons,
				},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			item := lastFramePushItem(req)
			if item == nil || item.FramePush == nil {
				t.Errorf("missing degraded zero-frame push metadata: %+v", req.Context)
				return ProviderTurn{FinalAnswer: "done"}, nil
			}
			meta := item.FramePush
			if len(item.Images) != 0 || meta.Delivered != 0 || meta.Returned != 0 || !meta.Degraded ||
				!reflect.DeepEqual(meta.DegradedReasons, []string{"no_frames_in_window"}) {
				t.Errorf("zero-frame push metadata = %+v images=%d", meta, len(item.Images))
			}
			reasons[0] = "mutated"
			return ProviderTurn{FinalAnswer: "degraded handled"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check empty window"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "degraded handled"
	})
	if b.Status().Usage.ImagesRequested != 1 || b.Status().Usage.ImagesReceived != 0 {
		t.Fatalf("usage = %+v", b.Status().Usage)
	}
	if res.Metrics == nil || res.Metrics.FramePushDegraded != 1 || res.Metrics.FramePushFrames != 0 {
		t.Fatalf("metrics = %+v", res.Metrics)
	}
}

func TestFramePushWindowFallsBackToRequestImagesWithoutResultRuntime(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushWindow, WindowMs: 1200, MaxFrames: 2}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			if req.Kind != ImageWindow || req.WindowMs != 1200 || req.MaxFrames != 2 {
				return nil, fmt.Errorf("unexpected window request: %+v", req)
			}
			return []ImageRef{{FrameID: 77, PTSus: 77000, GeometryRevision: 1, Format: "jpeg", Data: []byte("window-bytes")}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check fallback"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool { return res.Status == TurnStatusCompleted })
	calls := adapter.snapshotCalls()
	if len(calls.images) != 1 || calls.images[0].Kind != ImageWindow || calls.images[0].WindowMs != 1200 || calls.images[0].MaxFrames != 2 {
		t.Fatalf("image calls = %+v", calls.images)
	}
}

func TestFramePushLatestUsesObservationImageWithoutRedundantPull(t *testing.T) {
	const obsData = "obs-image-bytes"
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          "snap_1",
				ObservationRevision: 1,
				GeometryRevision:    1,
				Text:                "fake page content",
				Image: &ImageRef{
					FrameID: 42, PTSus: 42000, GeometryRevision: 1, Format: "jpeg",
					Data: []byte(obsData),
				},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			item := lastFramePushItem(req)
			if item == nil || item.FramePush == nil {
				t.Errorf("latest push missing metadata item: %+v", req.Context)
				return ProviderTurn{FinalAnswer: "ok"}, nil
			}
			meta := item.FramePush
			if meta.Mode != FramePushLatest || meta.Returned != 1 || meta.Delivered != 1 ||
				meta.OmittedFrames != 0 || meta.Degraded || meta.Truncated {
				t.Errorf("latest obs image metadata = %+v", meta)
			}
			if len(item.Images) != 1 || item.Images[0].FrameID != 42 {
				t.Errorf("latest obs image delivery = %+v", item.Images)
			}
			return ProviderTurn{FinalAnswer: "obs image done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check obs image"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "obs image done"
	})
	calls := adapter.snapshotCalls()
	if len(calls.images) != 0 {
		t.Fatalf("latest push pulled images despite non-empty obs.Image: %+v", calls.images)
	}
	if b.Status().Usage.ImagesRequested != 0 || b.Status().Usage.ImagesReceived != 0 {
		t.Fatalf("usage = %+v, want no image requests when obs.Image is used", b.Status().Usage)
	}
	if res.Metrics == nil || res.Metrics.FramePushes != 1 ||
		res.Metrics.FramePushFrames != 1 || res.Metrics.FramePushBytes != int64(len(obsData)) ||
		res.Metrics.ImageRequests != 0 {
		t.Fatalf("frame push metrics = %+v", res.Metrics)
	}
	if len(res.Metrics.ProviderSteps) != 1 || res.Metrics.ProviderSteps[0].PushedFrames != 1 ||
		res.Metrics.ProviderSteps[0].PushedBytes != int64(len(obsData)) {
		t.Fatalf("provider step metrics = %+v", res.Metrics.ProviderSteps)
	}
}

func TestSelectFramePushFramesLatestDedupIncludesObservationImage(t *testing.T) {
	obs := ImageRef{FrameID: 7, Format: "jpeg", Data: []byte("obs-frame")}
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget := selectFramePushFrames(
		&obs,
		[]ImageRef{{FrameID: 7, Format: "jpeg", Data: []byte("pulled-duplicate")}},
		0,
		DefaultFramePushMaxBytes,
	)
	if skipped != 1 || omitted != 0 || truncated || budgetOmitted || newestOverBudget {
		t.Fatalf("duplicate selection metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}
	if len(delivered) != 1 || delivered[0].FrameID != 7 || string(delivered[0].Data) != "obs-frame" {
		t.Fatalf("duplicate delivered = %+v, want only observation frame", delivered)
	}

	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget = selectFramePushFrames(
		&obs,
		[]ImageRef{
			{FrameID: 7, Format: "jpeg", Data: []byte("pulled-duplicate")},
			{FrameID: 8, Format: "jpeg", Data: []byte("newer-frame")},
		},
		0,
		DefaultFramePushMaxBytes,
	)
	if skipped != 1 || omitted != 0 || truncated || budgetOmitted || newestOverBudget {
		t.Fatalf("mixed selection metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}
	if len(delivered) != 2 || delivered[0].FrameID != 7 || delivered[1].FrameID != 8 {
		t.Fatalf("mixed delivered = %+v, want frames 7 and 8", delivered)
	}
}

func TestSelectFramePushFramesSkipsZeroByteRefs(t *testing.T) {
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget := selectFramePushFrames(
		nil,
		[]ImageRef{
			{FrameID: 1, Format: "jpeg", Data: nil},
			{FrameID: 2, Format: "jpeg", Data: []byte("ok")},
		},
		0,
		DefaultFramePushMaxBytes,
	)
	if skipped != 0 || omitted != 1 || !truncated || budgetOmitted || newestOverBudget {
		t.Fatalf("zero-byte selection metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}
	if len(delivered) != 1 || delivered[0].FrameID != 2 {
		t.Fatalf("zero-byte delivered = %+v, want only frame 2", delivered)
	}
}

func TestFramePushWindowByteBudgetTrimsOldestAndDegrades(t *testing.T) {
	wrapper := &framePushResultAdapter{}
	const frameSize = 40 << 10
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		wrapper.fakeAdapter = a
		o.Adapter = wrapper
		o.FramePush = FramePushPolicy{
			Mode:      FramePushWindow,
			WindowMs:  1500,
			MaxFrames: 3,
			MaxBytes:  MinFramePushMaxBytes,
		}
		wrapper.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
			mk := func(id uint64) ImageRef {
				return ImageRef{FrameID: id, PTSus: int64(id) * 1000, GeometryRevision: 1, Format: "jpeg", Data: make([]byte, frameSize)}
			}
			return ImageResult{Images: []ImageRef{mk(1), mk(2), mk(3)}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			item := lastFramePushItem(req)
			if item == nil || item.FramePush == nil {
				t.Errorf("missing budget push metadata: %+v", req.Context)
				return ProviderTurn{FinalAnswer: "done"}, nil
			}
			meta := item.FramePush
			if meta.Returned != 3 || meta.Delivered != 1 || meta.OmittedFrames != 2 ||
				meta.MaxBytes != MinFramePushMaxBytes || !meta.Truncated || !meta.Degraded ||
				!reflect.DeepEqual(meta.DegradedReasons, []string{FramePushBudgetDegradedReason}) {
				t.Errorf("budget push metadata = %+v", meta)
			}
			if len(item.Images) != 1 || item.Images[0].FrameID != 3 {
				t.Errorf("budget push images = %+v, want newest frame 3", item.Images)
			}
			return ProviderTurn{FinalAnswer: "budget done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check budget"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "budget done"
	})
	if res.Metrics == nil || res.Metrics.FramePushFrames != 1 ||
		res.Metrics.FramePushBytes != int64(frameSize) ||
		res.Metrics.FramePushOmittedFrames != 2 || res.Metrics.FramePushDegraded != 1 ||
		res.Metrics.FramePushNewestOverBudget != 0 {
		t.Fatalf("budget metrics = %+v", res.Metrics)
	}
}

func TestFramePushLatestOverBudgetReturnsZeroFrameDegradedMetadata(t *testing.T) {
	const frameSize = MinFramePushMaxBytes + 1
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushLatest, MaxBytes: MinFramePushMaxBytes}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			return []ImageRef{{
				FrameID: 5, PTSus: 5000, GeometryRevision: 1, Format: "jpeg",
				Data: make([]byte, frameSize),
			}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			item := lastFramePushItem(req)
			if item == nil || item.FramePush == nil {
				t.Errorf("missing zero-frame budget metadata: %+v", req.Context)
				return ProviderTurn{FinalAnswer: "done"}, nil
			}
			meta := item.FramePush
			if len(item.Images) != 0 || meta.Returned != 1 || meta.Delivered != 0 ||
				meta.OmittedFrames != 1 || !meta.Truncated || !meta.Degraded ||
				!reflect.DeepEqual(meta.DegradedReasons, []string{FramePushBudgetDegradedReason, FramePushNewestOverBudgetReason}) {
				t.Errorf("zero-frame budget metadata = %+v images=%d", meta, len(item.Images))
			}
			return ProviderTurn{FinalAnswer: "over budget handled"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check over budget"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "over budget handled"
	})
	calls := adapter.snapshotCalls()
	if len(calls.images) != 1 {
		t.Fatalf("image calls = %+v, want 1 latest pull", calls.images)
	}
	if b.Status().Usage.ImagesRequested != 1 || b.Status().Usage.ImagesReceived != 1 {
		t.Fatalf("usage = %+v", b.Status().Usage)
	}
	if res.Metrics == nil || res.Metrics.FramePushFrames != 0 || res.Metrics.FramePushBytes != 0 ||
		res.Metrics.FramePushOmittedFrames != 1 || res.Metrics.FramePushDegraded != 1 ||
		res.Metrics.FramePushNewestOverBudget != 1 {
		t.Fatalf("metrics = %+v", res.Metrics)
	}
}
