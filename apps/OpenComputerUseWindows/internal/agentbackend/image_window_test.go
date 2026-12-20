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
