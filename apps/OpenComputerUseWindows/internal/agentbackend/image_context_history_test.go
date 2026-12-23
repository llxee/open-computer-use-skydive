package agentbackend

import (
	"context"
	"errors"
	"testing"
)

func imageContextItems(req ProviderRequest) []ContextItem {
	var out []ContextItem
	for _, item := range req.Context {
		if item.Kind == ContextImages {
			out = append(out, item)
		}
	}
	return out
}

func TestExplicitImageHistoryKeepsOnlyLatestBatch(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			id := uint64(10 + call*10)
			return []ImageRef{{FrameID: id, Format: "jpeg", Data: []byte("frame")}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			case 1:
				items := imageContextItems(req)
				if len(items) != 1 || len(items[0].Images) != 1 || items[0].Images[0].FrameID != 10 || items[0].FramePush != nil {
					t.Errorf("first explicit image context = %+v", items)
				}
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			case 2:
				items := imageContextItems(req)
				if len(items) != 1 || len(items[0].Images) != 1 || items[0].Images[0].FrameID != 20 || items[0].FramePush != nil {
					t.Errorf("replaced explicit image context = %+v", items)
				}
				return ProviderTurn{FinalAnswer: "latest images seen"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "inspect latest images"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "latest images seen" || provider.callCount() != 3 || len(adapter.snapshotCalls().images) != 2 {
		t.Fatalf("final=%q providerCalls=%d imageCalls=%d", res.FinalAnswer, provider.callCount(), len(adapter.snapshotCalls().images))
	}
}

func TestExplicitEmptyLatestImageContextAndMissingMeta(t *testing.T) {
	t.Run("plain adapter empty latest", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
				return nil, nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
				case 1:
					items := imageContextItems(req)
					if len(items) != 1 || len(items[0].Images) != 0 ||
						items[0].FramePush != nil || items[0].ImageMeta != nil {
						t.Errorf("empty explicit latest context = %+v", items)
					}
					return ProviderTurn{FinalAnswer: "no frames"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "look now"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "no frames" || provider.callCount() != 2 || len(adapter.snapshotCalls().images) != 1 {
			t.Fatalf("final=%q providerCalls=%d imageCalls=%d", res.FinalAnswer, provider.callCount(), len(adapter.snapshotCalls().images))
		}
	})

	t.Run("result runtime empty without metadata", func(t *testing.T) {
		wrapper := &framePushResultAdapter{}
		b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			wrapper.fakeAdapter = a
			o.Adapter = wrapper
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			wrapper.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
				return ImageResult{}, nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
				case 1:
					items := imageContextItems(req)
					if len(items) != 1 || len(items[0].Images) != 0 ||
						items[0].FramePush != nil || items[0].ImageMeta != nil {
						t.Errorf("empty result runtime context = %+v", items)
					}
					return ProviderTurn{FinalAnswer: "no runtime frames"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "look now"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "no runtime frames" || provider.callCount() != 2 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
		resultCalls, _ := wrapper.snapshotResultCalls()
		if len(resultCalls) != 1 {
			t.Fatalf("result runtime calls = %+v, want 1 explicit request", resultCalls)
		}
	})
}

func TestExplicitImagesClearedAfterActionObservationRefresh(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			return []ImageRef{{FrameID: 55, Format: "jpeg", Data: []byte("frame")}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			case 1:
				if items := imageContextItems(req); len(items) != 1 {
					t.Errorf("pre-action image context = %+v, want 1", items)
				}
				return ProviderTurn{Action: mixedElementClick("snap_1", 0, 1000)}, nil
			case 2:
				if items := imageContextItems(req); len(items) != 0 {
					t.Errorf("post-action image context was not cleared: %+v", items)
				}
				if !contextContainsObservation(req, "snap_2") {
					t.Errorf("post-action request missing fresh observation: %+v", req.Context)
				}
				return ProviderTurn{FinalAnswer: "fresh observation used"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "request image then act"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "fresh observation used" || provider.callCount() != 3 {
		t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
	}
	calls := adapter.snapshotCalls()
	if len(calls.actions) != 1 || len(calls.images) != 1 || len(calls.observes) != 2 {
		t.Fatalf("actions=%d images=%d observes=%d, want 1/1/2", len(calls.actions), len(calls.images), len(calls.observes))
	}
}

func TestExplicitRequestSupersedesOlderAutoCurrentPush(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				auto := lastFramePushItem(req)
				if auto == nil || len(auto.Images) != 1 || auto.Images[0].FrameID != 1 {
					t.Errorf("initial automatic frame push = %+v", auto)
				}
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			case 1:
				if auto := lastFramePushItem(req); auto != nil {
					t.Errorf("older automatic push was resent after explicit request: %+v", auto)
				}
				items := imageContextItems(req)
				if len(items) != 1 || items[0].FramePush != nil ||
					len(items[0].Images) != 1 || items[0].Images[0].FrameID != 2 {
					t.Errorf("explicit image context = %+v", items)
				}
				return ProviderTurn{FinalAnswer: "explicit superseded auto"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "look explicitly"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "explicit superseded auto" || provider.callCount() != 2 {
		t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
	}
	if got := len(adapter.snapshotCalls().images); got != 2 {
		t.Fatalf("image calls = %d, want 2 (auto + explicit)", got)
	}
}
