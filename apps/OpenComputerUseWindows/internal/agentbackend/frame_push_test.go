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
	want := FramePushPolicy{Mode: FramePushLatest, WindowMs: DefaultFramePushWindowMs, MaxFrames: DefaultFramePushMaxFrames}
	if got != want {
		t.Fatalf("zero policy = %+v, want %+v", got, want)
	}
	got, err = NormalizeFramePushPolicy(FramePushPolicy{Mode: " WINDOW ", WindowMs: 1500, MaxFrames: 2})
	if err != nil {
		t.Fatalf("window policy: %v", err)
	}
	if got.Mode != FramePushWindow || got.WindowMs != 1500 || got.MaxFrames != 2 {
		t.Fatalf("window policy = %+v", got)
	}
	for _, bad := range []FramePushPolicy{
		{Mode: "stream"},
		{Mode: FramePushWindow, WindowMs: MinFramePushWindowMs - 1},
		{Mode: FramePushWindow, WindowMs: MaxFramePushWindowMs + 1},
		{Mode: FramePushWindow, MaxFrames: MaxFramePushMaxFrames + 1},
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
