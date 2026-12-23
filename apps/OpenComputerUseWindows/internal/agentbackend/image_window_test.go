package agentbackend

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestImageWindowRequestValidation(t *testing.T) {
	newBackend := func(limit int) *Backend {
		if limit == 0 {
			limit = DefaultMaxImagesPerRequest
		}
		return &Backend{opts: Options{MaxImagesPerRequest: limit}}
	}

	valid := []struct {
		name  string
		limit int
		req   ImageRequest
	}{
		{"latest zero", 16, ImageRequest{Kind: ImageLatest}},
		{"latest count one", 16, ImageRequest{Kind: ImageLatest, Count: 1}},
		{"last_n default limit", 16, ImageRequest{Kind: ImageLastN, Count: 1}},
		{"last_n override limit", 2, ImageRequest{Kind: ImageLastN, Count: 2}},
		{"window defaults", 16, ImageRequest{Kind: ImageWindow}},
		{"window explicit min bounds", 16, ImageRequest{Kind: ImageWindow, WindowMs: MinImageWindowMs, EndMs: 0, MaxFrames: 1}},
		{"window explicit max bounds", 16, ImageRequest{Kind: ImageWindow, WindowMs: MaxImageWindowMs, EndMs: MaxImageWindowMs - 1, MaxFrames: MaxImageWindowFrames}},
		{"window endMs zero", 16, ImageRequest{Kind: ImageWindow, WindowMs: 1000, EndMs: 0, MaxFrames: 8}},
		{"window maxFrames one below windowMs", 16, ImageRequest{Kind: ImageWindow, WindowMs: 1000, EndMs: 999, MaxFrames: 2}},
		{"window respects per-request limit", 4, ImageRequest{Kind: ImageWindow, MaxFrames: 4}},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := newBackend(tc.limit).validateImageRequest(tc.req); err != nil {
				t.Fatalf("validateImageRequest(%+v) = %v, want nil", tc.req, err)
			}
		})
	}

	invalid := []struct {
		name  string
		limit int
		req   ImageRequest
	}{
		{"latest with windowMs", 16, ImageRequest{Kind: ImageLatest, WindowMs: 1000}},
		{"latest with endMs", 16, ImageRequest{Kind: ImageLatest, EndMs: 10}},
		{"latest with maxFrames", 16, ImageRequest{Kind: ImageLatest, MaxFrames: 2}},
		{"last_n with windowMs", 16, ImageRequest{Kind: ImageLastN, Count: 2, WindowMs: 1000}},
		{"last_n with endMs", 16, ImageRequest{Kind: ImageLastN, Count: 2, EndMs: 10}},
		{"last_n with maxFrames", 16, ImageRequest{Kind: ImageLastN, Count: 2, MaxFrames: 2}},
		{"window count set", 16, ImageRequest{Kind: ImageWindow, Count: 1}},
		{"window negative count", 16, ImageRequest{Kind: ImageWindow, Count: -1}},
		{"window windowMs below min", 16, ImageRequest{Kind: ImageWindow, WindowMs: MinImageWindowMs - 1}},
		{"window windowMs above max", 16, ImageRequest{Kind: ImageWindow, WindowMs: MaxImageWindowMs + 1}},
		{"window negative windowMs", 16, ImageRequest{Kind: ImageWindow, WindowMs: -100}},
		{"window negative endMs", 16, ImageRequest{Kind: ImageWindow, EndMs: -1}},
		{"window endMs equals default windowMs", 16, ImageRequest{Kind: ImageWindow, EndMs: DefaultImageWindowMs}},
		{"window endMs equals explicit windowMs", 16, ImageRequest{Kind: ImageWindow, WindowMs: 1000, EndMs: 1000}},
		{"window endMs above explicit windowMs", 16, ImageRequest{Kind: ImageWindow, WindowMs: 1000, EndMs: 1500}},
		{"window negative maxFrames", 16, ImageRequest{Kind: ImageWindow, MaxFrames: -1}},
		{"window maxFrames above window max", 16, ImageRequest{Kind: ImageWindow, MaxFrames: MaxImageWindowFrames + 1}},
		{"window explicit maxFrames above per-request limit", 4, ImageRequest{Kind: ImageWindow, MaxFrames: 5}},
		{"window default maxFrames above per-request limit", 4, ImageRequest{Kind: ImageWindow}},
		{"unsupported kind", 16, ImageRequest{Kind: ImageRequestKind("first"), Count: 1}},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := newBackend(tc.limit).validateImageRequest(tc.req)
			if err == nil {
				t.Fatalf("validateImageRequest(%+v) = nil, want error", tc.req)
			}
			if err.Code != CodeInvalidImageRequest {
				t.Fatalf("error code = %q, want %q (message=%q)", err.Code, CodeInvalidImageRequest, err.Message)
			}
		})
	}
}

func TestModelImageWindowRequestForwardsAndPreservesMetadata(t *testing.T) {
	wantReq := ImageRequest{Kind: ImageWindow, WindowMs: 1500, EndMs: 100, MaxFrames: 3}
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			if req.Kind == ImageWindow {
				if req != wantReq {
					t.Errorf("window request forwarded = %+v, want %+v", req, wantReq)
				}
				return []ImageRef{{
					FrameID:                50,
					PTSus:                  5000,
					CapturedAtUs:           123456,
					GeometryRevision:       2,
					SourceWidth:            100,
					SourceHeight:           50,
					ImageWidth:             50,
					ImageHeight:            25,
					ScalePercent:           50,
					Format:                 "jpeg",
					StaleGeometry:          true,
					HistoryDegraded:        true,
					HistoryDegradedReasons: []string{"low_fps", "truncated"},
					WindowRequestedMs:      1500,
					WindowAvailableMs:      1400,
					Data:                   []byte("window-frame-bytes"),
				}}, nil
			}
			return []ImageRef{{FrameID: 1, Format: "jpeg", Data: []byte("latest-frame-bytes")}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{RequestImages: &ImageRequest{
					Kind:      ImageWindow,
					WindowMs:  1500,
					EndMs:     100,
					MaxFrames: 3,
				}}, nil
			case 1:
				var got *ImageRef
				for _, item := range req.Context {
					if item.Kind != ContextImages {
						continue
					}
					for i := range item.Images {
						if item.Images[i].FrameID == 50 {
							ref := item.Images[i]
							got = &ref
						}
					}
				}
				if got == nil {
					t.Errorf("provider request missing window frame 50: %+v", req.Context)
					return ProviderTurn{FinalAnswer: "missing window"}, nil
				}
				if got.CapturedAtUs != 123456 || !got.StaleGeometry || !got.HistoryDegraded ||
					!reflect.DeepEqual(got.HistoryDegradedReasons, []string{"low_fps", "truncated"}) ||
					got.WindowRequestedMs != 1500 || got.WindowAvailableMs != 1400 {
					t.Errorf("window image metadata not preserved: %+v", *got)
				}
				return ProviderTurn{FinalAnswer: "saw window"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "review history"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	calls := adapter.snapshotCalls()
	if len(calls.images) != 2 {
		t.Fatalf("image requests = %d, want 2", len(calls.images))
	}
	if calls.images[0].Kind != ImageLatest {
		t.Fatalf("initial image request = %+v, want latest", calls.images[0])
	}
	if calls.images[1] != wantReq {
		t.Fatalf("adapter window request = %+v, want %+v", calls.images[1], wantReq)
	}
}

// imageResultFakeAdapter is a fakeAdapter that also implements the optional
// ImageResultRuntime capability so tests can return response-level metadata.
type imageResultFakeAdapter struct {
	*fakeAdapter
	resultFn func(ctx context.Context, req ImageRequest, call int) (ImageResult, error)
}

func (a *imageResultFakeAdapter) RequestImagesResult(ctx context.Context, req ImageRequest) (ImageResult, error) {
	a.mu.Lock()
	call := a.imagesN
	a.imagesN++
	a.images = append(a.images, req)
	fn := a.resultFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return ImageResult{Images: []ImageRef{{
		FrameID: uint64(call + 1),
		Format:  "jpeg",
		Data:    []byte("fake-image-bytes"),
	}}}, nil
}

func TestImageWindowZeroFrameDegradedMetadataContext(t *testing.T) {
	reasons := []string{"history_empty", "no_frames_in_window"}
	var captured *ImagePullMeta
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		wrapped := &imageResultFakeAdapter{fakeAdapter: a}
		wrapped.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
			return ImageResult{
				Images: []ImageRef{},
				Meta: &ImagePullMeta{
					Kind:               ImageWindow,
					RequestedWindowMs:  1500,
					EndMs:              100,
					AvailableWindowMs:  1400,
					OldestCapturedAtUs: 111000,
					NewestCapturedAtUs: 222000,
					Truncated:          true,
					Degraded:           true,
					DegradedReasons:    reasons,
					StaleGeometry:      true,
				},
			}, nil
		}
		o.Adapter = wrapped
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{RequestImages: &ImageRequest{
					Kind:      ImageWindow,
					WindowMs:  1500,
					EndMs:     100,
					MaxFrames: 3,
				}}, nil
			case 1:
				for _, item := range req.Context {
					if item.Kind == ContextImages && len(item.Images) == 0 && item.ImageMeta != nil {
						captured = item.ImageMeta
					}
				}
				// Mutate the adapter-owned reasons slice after the backend copied it.
				reasons[0] = "mutated"
				if captured == nil {
					t.Errorf("provider context missing zero-frame degraded window metadata: %+v", req.Context)
				}
				return ProviderTurn{FinalAnswer: "reported degraded window"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "review history"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "reported degraded window"
	})
	if captured == nil {
		t.Fatal("captured metadata is nil")
	}
	if captured.Kind != ImageWindow ||
		captured.RequestedWindowMs != 1500 ||
		captured.EndMs != 100 ||
		captured.AvailableWindowMs != 1400 ||
		captured.OldestCapturedAtUs != 111000 ||
		captured.NewestCapturedAtUs != 222000 ||
		!captured.Truncated ||
		!captured.Degraded ||
		!captured.StaleGeometry {
		t.Fatalf("captured metadata = %+v", *captured)
	}
	if !reflect.DeepEqual(captured.DegradedReasons, []string{"history_empty", "no_frames_in_window"}) {
		t.Fatalf("captured reasons = %#v", captured.DegradedReasons)
	}
	usage := b.Status().Usage
	if usage.ImagesRequested != 2 || usage.ImagesReceived != 1 {
		t.Fatalf("image usage = %+v, want requested=2 received=1", usage)
	}
	calls := adapter.snapshotCalls()
	if len(calls.images) != 2 || calls.images[1].Kind != ImageWindow {
		t.Fatalf("image requests = %+v", calls.images)
	}
}

func TestImageWindowEmptyResultFeedback(t *testing.T) {
	cases := []struct {
		name string
		req  ImageRequest
		meta *ImagePullMeta
	}{
		{
			name: "latest empty nil meta",
			req:  ImageRequest{Kind: ImageLatest, Count: 1},
			meta: nil,
		},
		{
			name: "last_n empty nil meta",
			req:  ImageRequest{Kind: ImageLastN, Count: 2},
		},
		{
			name: "window empty non-degraded meta",
			req:  ImageRequest{Kind: ImageWindow, WindowMs: 1500, EndMs: 100, MaxFrames: 3},
			meta: &ImagePullMeta{Kind: ImageWindow, RequestedWindowMs: 1500, EndMs: 100},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
				wrapped := &imageResultFakeAdapter{fakeAdapter: a}
				wrapped.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
					return ImageResult{Images: []ImageRef{}, Meta: tc.meta}, nil
				}
				o.Adapter = wrapped
				p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
					switch call {
					case 0:
						reqCopy := tc.req
						return ProviderTurn{RequestImages: &reqCopy}, nil
					case 1:
						foundZeroFrame := false
						for _, item := range req.Context {
							if item.Kind != ContextImages {
								continue
							}
							if len(item.Images) == 0 && (item.ImageMeta == nil) == (tc.meta == nil) && item.FramePush == nil {
								foundZeroFrame = true
								continue
							}
							if len(item.Images) == 0 || item.ImageMeta != nil {
								t.Errorf("unexpected empty/image-meta context item appended: %+v", item)
							}
						}
						if !foundZeroFrame {
							t.Error("missing explicit zero-frame context")
						}
						return ProviderTurn{FinalAnswer: "empty context handled"}, nil
					default:
						return ProviderTurn{}, errors.New("unexpected provider call")
					}
				}
			})
			if err := b.SubmitInput(context.Background(), "look"); err != nil {
				t.Fatal(err)
			}
			waitResult(t, results, "completed", func(res TurnResult) bool {
				return res.Status == TurnStatusCompleted && res.FinalAnswer == "empty context handled"
			})
			usage := b.Status().Usage
			if usage.ImagesRequested != 2 || usage.ImagesReceived != 1 {
				t.Fatalf("image usage = %+v, want requested=2 received=1", usage)
			}
			if calls := adapter.snapshotCalls(); len(calls.images) != 2 {
				t.Fatalf("image requests = %+v", calls.images)
			}
		})
	}
}

func TestImageWindowResultRuntimeFramesUnchanged(t *testing.T) {
	b, adapter, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		wrapped := &imageResultFakeAdapter{fakeAdapter: a}
		wrapped.resultFn = func(ctx context.Context, req ImageRequest, call int) (ImageResult, error) {
			return ImageResult{
				Images: []ImageRef{{
					FrameID:       77,
					PTSus:         77000,
					Format:        "jpeg",
					StaleGeometry: true,
					Data:          []byte("window-frame-bytes"),
				}},
				Meta: &ImagePullMeta{
					Kind:            ImageWindow,
					Degraded:        true,
					DegradedReasons: []string{"history_shorter_than_requested"},
				},
			}, nil
		}
		o.Adapter = wrapped
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageWindow, MaxFrames: 2}}, nil
			case 1:
				var sawFrame bool
				for _, item := range req.Context {
					if item.Kind != ContextImages {
						continue
					}
					if item.ImageMeta != nil {
						t.Errorf("non-empty image context item unexpectedly carries meta: %+v", item.ImageMeta)
					}
					if len(item.Images) == 1 && item.Images[0].FrameID == 77 && string(item.Images[0].Data) == "window-frame-bytes" {
						sawFrame = true
					}
				}
				if !sawFrame {
					t.Errorf("provider context missing window frame 77: %+v", req.Context)
				}
				return ProviderTurn{FinalAnswer: "saw frame"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "look"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "saw frame"
	})
	usage := b.Status().Usage
	if usage.ImagesRequested != 2 || usage.ImagesReceived != 2 {
		t.Fatalf("image usage = %+v, want requested=2 received=2", usage)
	}
	if calls := adapter.snapshotCalls(); len(calls.images) != 2 {
		t.Fatalf("image requests = %+v", calls.images)
	}
}
