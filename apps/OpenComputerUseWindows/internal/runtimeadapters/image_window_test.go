package runtimeadapters

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func TestBuildImagePullParamsWindow(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	params, maxFrames, err := adapter.buildImagePullParams(agentbackend.ImageRequest{Kind: agentbackend.ImageWindow})
	if err != nil {
		t.Fatalf("buildImagePullParams defaults: %v", err)
	}
	if params.Kind != "window" || params.WindowMs != agentbackend.DefaultImageWindowMs || params.EndMs != 0 || params.MaxFrames != agentbackend.DefaultImageWindowFrames {
		t.Fatalf("default window params = %+v", params)
	}
	if maxFrames != agentbackend.DefaultImageWindowFrames {
		t.Fatalf("default window maxFrames = %d, want %d", maxFrames, agentbackend.DefaultImageWindowFrames)
	}

	params, maxFrames, err = adapter.buildImagePullParams(agentbackend.ImageRequest{
		Kind:      agentbackend.ImageWindow,
		WindowMs:  1500,
		EndMs:     200,
		MaxFrames: 4,
	})
	if err != nil {
		t.Fatalf("buildImagePullParams explicit: %v", err)
	}
	if params.Kind != "window" || params.WindowMs != 1500 || params.EndMs != 200 || params.MaxFrames != 4 {
		t.Fatalf("explicit window params = %+v", params)
	}
	if maxFrames != 4 {
		t.Fatalf("explicit window maxFrames = %d, want 4", maxFrames)
	}
}

func TestBuildImagePullParamsDefaultAdapterWindowFramesLimit(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	params, maxFrames, err := adapter.buildImagePullParams(agentbackend.ImageRequest{
		Kind:      agentbackend.ImageWindow,
		MaxFrames: agentbackend.MaxImageWindowFrames,
	})
	if err != nil {
		t.Fatalf("default adapter window maxFrames=16: %v", err)
	}
	if params.MaxFrames != 16 || maxFrames != 16 {
		t.Fatalf("default adapter window maxFrames=16 params=%+v maxFrames=%d", params, maxFrames)
	}

	_, _, err = adapter.buildImagePullParams(agentbackend.ImageRequest{
		Kind:      agentbackend.ImageWindow,
		MaxFrames: agentbackend.MaxImageWindowFrames + 1,
	})
	if err == nil {
		t.Fatal("expected error for window maxFrames=17 on default adapter")
	}
	if got := ErrorCode(err); got != CodePayloadTooLarge {
		t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, CodePayloadTooLarge, err)
	}
}

func TestBuildImagePullParamsWindowRejections(t *testing.T) {
	newAdapter := func(t *testing.T, maxFrames int) *AgentRuntimeAdapter {
		t.Helper()
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageFrames: maxFrames})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		return adapter
	}

	cases := []struct {
		name     string
		adapter  func(*testing.T) *AgentRuntimeAdapter
		req      agentbackend.ImageRequest
		wantCode string
	}{
		{"window count set", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, Count: 1}, CodeInvalidParams},
		{"window windowMs below min", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, WindowMs: agentbackend.MinImageWindowMs - 1}, CodeInvalidParams},
		{"window windowMs above max", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, WindowMs: agentbackend.MaxImageWindowMs + 1}, CodeInvalidParams},
		{"window negative windowMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, WindowMs: -1}, CodeInvalidParams},
		{"window negative endMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, EndMs: -1}, CodeInvalidParams},
		{"window endMs equals default windowMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, EndMs: agentbackend.DefaultImageWindowMs}, CodeInvalidParams},
		{"window endMs equals explicit windowMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, WindowMs: 500, EndMs: 500}, CodeInvalidParams},
		{"window negative maxFrames", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, MaxFrames: -1}, CodeInvalidParams},
		{"window maxFrames above window max", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 20) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, MaxFrames: agentbackend.MaxImageWindowFrames + 1}, CodeInvalidParams},
		{"window maxFrames above local limit", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 8) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, MaxFrames: 9}, CodePayloadTooLarge},
		{"window default maxFrames above local limit", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 2) }, agentbackend.ImageRequest{Kind: agentbackend.ImageWindow}, CodePayloadTooLarge},
		{"latest with windowMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageLatest, WindowMs: 1000}, CodeInvalidParams},
		{"latest with endMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageLatest, EndMs: 10}, CodeInvalidParams},
		{"latest with maxFrames", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageLatest, MaxFrames: 1}, CodeInvalidParams},
		{"last_n with windowMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 1, WindowMs: 1000}, CodeInvalidParams},
		{"last_n with endMs", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 1, EndMs: 10}, CodeInvalidParams},
		{"last_n with maxFrames", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 1, MaxFrames: 1}, CodeInvalidParams},
		{"unknown kind", func(t *testing.T) *AgentRuntimeAdapter { return newAdapter(t, 0) }, agentbackend.ImageRequest{Kind: agentbackend.ImageRequestKind("first")}, CodeInvalidParams},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := tc.adapter(t).buildImagePullParams(tc.req)
			if err == nil {
				t.Fatal("expected error")
			}
			if got := ErrorCode(err); got != tc.wantCode {
				t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, tc.wantCode, err)
			}
		})
	}

	params, maxFrames, err := newAdapter(t, 2).buildImagePullParams(agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, MaxFrames: 2})
	if err != nil {
		t.Fatalf("window maxFrames at local limit: %v", err)
	}
	if params.MaxFrames != 2 || maxFrames != 2 {
		t.Fatalf("window at local limit params=%+v maxFrames=%d", params, maxFrames)
	}
}

func TestRequestImagesWindowDirectResponseMetadata(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	data := []byte("window-frame")
	frame := testFrameJSON(41, data, "data")
	frame["capturedAtUs"] = int64(123456)
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"frames":            []any{frame},
			"requestedWindowMs": 1500,
			"endMs":             200,
			"availableWindowMs": int64(1400),
			"degraded":          true,
			"degradedReasons":   []string{"low_fps", "gap"},
			"staleGeometry":     true,
		}, nil
	})

	refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{
		Kind:      agentbackend.ImageWindow,
		WindowMs:  1500,
		EndMs:     200,
		MaxFrames: 1,
	})
	if err != nil {
		t.Fatalf("RequestImages window: %v", err)
	}
	if len(refs) != 1 {
		t.Fatalf("refs = %d, want 1", len(refs))
	}
	ref := refs[0]
	if ref.FrameID != 41 || ref.CapturedAtUs != 123456 || string(ref.Data) != string(data) {
		t.Fatalf("unexpected window ref: %+v", ref)
	}
	if !ref.StaleGeometry || !ref.HistoryDegraded || ref.WindowRequestedMs != 1500 || ref.WindowAvailableMs != 1400 {
		t.Fatalf("window/geometry metadata not propagated: %+v", ref)
	}
	if !reflect.DeepEqual(ref.HistoryDegradedReasons, []string{"low_fps", "gap"}) {
		t.Fatalf("degraded reasons = %#v", ref.HistoryDegradedReasons)
	}

	pullCalls := fake.callsFor("images.pull")
	if len(pullCalls) != 1 {
		t.Fatalf("images.pull calls = %d, want 1", len(pullCalls))
	}
	params := decodeRawObject(t, pullCalls[0].Params)
	if params["kind"] != "window" ||
		jsonNumberString(t, params["windowMs"]) != "1500" ||
		jsonNumberString(t, params["endMs"]) != "200" ||
		jsonNumberString(t, params["maxFrames"]) != "1" {
		t.Fatalf("window pull params = %s", pullCalls[0].Params)
	}
}

func TestRequestImagesWindowChunkedResourceMultiFrame(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageFrames: 4})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	frames := []rtmedia.EncodedImage{
		testEncodedImage(31, []byte("0123456789")),
		testEncodedImage(32, []byte("ABCDEFGHIJKL")),
	}
	frames[0].CapturedAtUs = 111000
	frames[1].CapturedAtUs = 222000
	manifest, chunks := chunkResponseFor(t, frames, 4)
	chunkByKey := make(map[string]map[string]any, len(chunks))
	for _, chunk := range chunks {
		key := fmt.Sprintf("%v#%v", chunk["transferId"], chunk["chunkIndex"])
		chunkByKey[key] = chunk
	}
	resource := map[string]any{
		"resourceId":     "imgres_window",
		"transport":      "chunked",
		"chunkSizeBytes": 4,
		"chunkCount":     len(chunks),
		"totalBytes":     22,
	}
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"manifest":          manifest,
			"chunks":            []any{},
			"resource":          resource,
			"requestedWindowMs": 30000,
			"endMs":             0,
			"availableWindowMs": int64(25000),
			"degraded":          true,
			"degradedReasons":   []string{"low_buffer", "truncated"},
			"staleGeometry":     true,
		}, nil
	})
	var chunkCalls int
	fake.handle("images.chunk", func(ctx context.Context, params json.RawMessage) (any, error) {
		chunkCalls++
		got := decodeRawObject(t, params)
		if got["resourceId"] != "imgres_window" {
			t.Fatalf("images.chunk resourceId = %v", got["resourceId"])
		}
		transferID, _ := got["transferId"].(string)
		var index int
		switch n := got["chunkIndex"].(type) {
		case json.Number:
			v, err := n.Int64()
			if err != nil {
				t.Fatalf("images.chunk chunkIndex = %#v", got["chunkIndex"])
			}
			index = int(v)
		case float64:
			index = int(n)
		default:
			t.Fatalf("images.chunk chunkIndex = %#v", got["chunkIndex"])
		}
		chunk := chunkByKey[fmt.Sprintf("%s#%d", transferID, index)]
		if chunk == nil {
			t.Fatalf("unexpected images.chunk params = %#v", got)
		}
		return map[string]any{
			"state":      "ok",
			"resourceId": "imgres_window",
			"chunk":      chunk,
		}, nil
	})

	refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{
		Kind:      agentbackend.ImageWindow,
		MaxFrames: 2,
	})
	if err != nil {
		t.Fatalf("RequestImages window chunked resource: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %d, want 2", len(refs))
	}
	for i, want := range frames {
		ref := refs[i]
		if ref.FrameID != want.FrameID || ref.CapturedAtUs != want.CapturedAtUs || string(ref.Data) != string(want.Data) {
			t.Fatalf("ref[%d] = id=%d capturedAtUs=%d data=%q, want id=%d capturedAtUs=%d data=%q",
				i, ref.FrameID, ref.CapturedAtUs, ref.Data, want.FrameID, want.CapturedAtUs, want.Data)
		}
		if !ref.StaleGeometry || !ref.HistoryDegraded || ref.WindowRequestedMs != 30000 || ref.WindowAvailableMs != 25000 {
			t.Fatalf("ref[%d] metadata not propagated: %+v", i, ref)
		}
		if !reflect.DeepEqual(ref.HistoryDegradedReasons, []string{"low_buffer", "truncated"}) {
			t.Fatalf("ref[%d] degraded reasons = %#v", i, ref.HistoryDegradedReasons)
		}
	}
	// Each ref owns its reasons slice.
	refs[0].HistoryDegradedReasons[0] = "changed"
	if refs[1].HistoryDegradedReasons[0] != "low_buffer" {
		t.Fatalf("degraded reasons slice aliased between refs: %#v", refs[1].HistoryDegradedReasons)
	}

	if chunkCalls != len(chunks) {
		t.Fatalf("images.chunk calls = %d, want %d", chunkCalls, len(chunks))
	}
	chunkRecords := fake.callsFor("images.chunk")
	seenTransfers := map[string]bool{}
	for _, call := range chunkRecords {
		got := decodeRawObject(t, call.Params)
		transferID, _ := got["transferId"].(string)
		seenTransfers[transferID] = true
	}
	if !seenTransfers["img_0"] || !seenTransfers["img_1"] {
		t.Fatalf("images.chunk transfers = %v, want img_0 and img_1", seenTransfers)
	}

	pullCalls := fake.callsFor("images.pull")
	if len(pullCalls) != 1 {
		t.Fatalf("images.pull calls = %d, want 1", len(pullCalls))
	}
	params := decodeRawObject(t, pullCalls[0].Params)
	if params["kind"] != "window" ||
		jsonNumberString(t, params["windowMs"]) != "30000" ||
		jsonNumberString(t, params["maxFrames"]) != "2" {
		t.Fatalf("window pull params = %s", pullCalls[0].Params)
	}
}

func TestRequestImagesResultZeroFrameWindowDegradedMetadata(t *testing.T) {
	baseMeta := func() map[string]any {
		return map[string]any{
			"requestedWindowMs":  1500,
			"endMs":              200,
			"availableWindowMs":  int64(1400),
			"oldestCapturedAtUs": int64(111000),
			"newestCapturedAtUs": int64(222000),
			"truncated":          true,
			"degraded":           true,
			"degradedReasons":    []string{"history_empty", "no_frames_in_window", "history_empty"},
			"staleGeometry":      true,
		}
	}
	resourceEmpty := map[string]any{
		"resourceId":     "imgres_empty",
		"transport":      "chunked",
		"chunkSizeBytes": 4,
		"chunkCount":     0,
		"totalBytes":     0,
	}
	cases := []struct {
		name     string
		response func() map[string]any
	}{
		{
			name: "direct empty frames",
			response: func() map[string]any {
				resp := baseMeta()
				resp["frames"] = []any{}
				return resp
			},
		},
		{
			name: "empty manifest and chunks",
			response: func() map[string]any {
				resp := baseMeta()
				resp["manifest"] = []any{}
				resp["chunks"] = []any{}
				return resp
			},
		},
		{
			name: "empty resource manifest",
			response: func() map[string]any {
				resp := baseMeta()
				resp["manifest"] = []any{}
				resp["chunks"] = []any{}
				resp["resource"] = resourceEmpty
				return resp
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeTransport()
			adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
			if err != nil {
				t.Fatalf("NewAgentRuntimeAdapter: %v", err)
			}
			t.Cleanup(func() { _ = adapter.Close() })
			fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
				return tc.response(), nil
			})

			req := agentbackend.ImageRequest{Kind: agentbackend.ImageWindow, WindowMs: 1500, EndMs: 200, MaxFrames: 4}
			result, err := adapter.RequestImagesResult(context.Background(), req)
			if err != nil {
				t.Fatalf("RequestImagesResult: %v", err)
			}
			if result.Images == nil || len(result.Images) != 0 {
				t.Fatalf("images = %#v, want empty non-nil slice", result.Images)
			}
			if result.Meta == nil {
				t.Fatal("meta = nil, want window metadata")
			}
			meta := result.Meta
			if meta.Kind != agentbackend.ImageWindow ||
				meta.RequestedWindowMs != 1500 ||
				meta.EndMs != 200 ||
				meta.AvailableWindowMs != 1400 ||
				meta.OldestCapturedAtUs != 111000 ||
				meta.NewestCapturedAtUs != 222000 ||
				!meta.Truncated ||
				!meta.Degraded ||
				!meta.StaleGeometry {
				t.Fatalf("unexpected meta: %+v", *meta)
			}
			if !reflect.DeepEqual(meta.DegradedReasons, []string{"history_empty", "no_frames_in_window"}) {
				t.Fatalf("degraded reasons = %#v", meta.DegradedReasons)
			}

			// RequestImages remains compatible and returns the empty slice.
			refs, err := adapter.RequestImages(context.Background(), req)
			if err != nil {
				t.Fatalf("RequestImages: %v", err)
			}
			if refs == nil || len(refs) != 0 {
				t.Fatalf("RequestImages = %#v, want empty non-nil slice", refs)
			}

			// Metadata returned to callers is an independent copy.
			meta.DegradedReasons[0] = "changed"
			again, err := adapter.RequestImagesResult(context.Background(), req)
			if err != nil {
				t.Fatalf("second RequestImagesResult: %v", err)
			}
			if again.Meta == nil || !reflect.DeepEqual(again.Meta.DegradedReasons, []string{"history_empty", "no_frames_in_window"}) {
				t.Fatalf("metadata aliased across calls: %+v", again.Meta)
			}
		})
	}
}

func TestRequestImagesResultWindowMetaFallsBackToRequestWindow(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"frames":          []any{},
			"degraded":        true,
			"degradedReasons": []string{"history_empty"},
		}, nil
	})
	result, err := adapter.RequestImagesResult(context.Background(), agentbackend.ImageRequest{
		Kind:      agentbackend.ImageWindow,
		WindowMs:  1500,
		EndMs:     200,
		MaxFrames: 4,
	})
	if err != nil {
		t.Fatalf("RequestImagesResult: %v", err)
	}
	if result.Meta == nil || result.Meta.RequestedWindowMs != 1500 || result.Meta.EndMs != 200 {
		t.Fatalf("meta fallback = %+v, want requestedWindowMs=1500 endMs=200", result.Meta)
	}
}

func TestRequestImagesResultNonWindowEmptyMetaNil(t *testing.T) {
	cases := []struct {
		name string
		req  agentbackend.ImageRequest
	}{
		{"latest", agentbackend.ImageRequest{Kind: agentbackend.ImageLatest}},
		{"last_n", agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeTransport()
			adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
			if err != nil {
				t.Fatalf("NewAgentRuntimeAdapter: %v", err)
			}
			t.Cleanup(func() { _ = adapter.Close() })
			fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
				return map[string]any{
					"frames":            []any{},
					"requestedWindowMs": 1500,
					"availableWindowMs": int64(1400),
					"degraded":          true,
					"degradedReasons":   []string{"history_empty"},
					"staleGeometry":     true,
				}, nil
			})
			result, err := adapter.RequestImagesResult(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("RequestImagesResult: %v", err)
			}
			if len(result.Images) != 0 || result.Meta != nil {
				t.Fatalf("result = %+v, want zero images and nil meta", result)
			}
		})
	}
}

func TestSanitizeDegradedReasons(t *testing.T) {
	long64 := strings.Repeat("b", 64)
	input := []string{
		"",
		"  Low_FPS  ",
		"low_fps",
		"bad-reason",
		"has space",
		strings.Repeat("a", 65),
		long64,
		"history_empty",
		"123",
	}
	got := sanitizeDegradedReasons(input)
	want := []string{"low_fps", long64, "history_empty", "123"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sanitizeDegradedReasons = %#v, want %#v", got, want)
	}
	// Sanitized slice does not alias the input slice.
	input[1] = "mutated"
	if got[0] != "low_fps" {
		t.Fatalf("sanitized output aliased input: %#v", got)
	}

	many := make([]string, 0, 20)
	for i := 0; i < 20; i++ {
		many = append(many, fmt.Sprintf("reason_%d", i))
	}
	bounded := sanitizeDegradedReasons(many)
	if len(bounded) != 16 || bounded[0] != "reason_0" || bounded[15] != "reason_15" {
		t.Fatalf("bounded reasons = %#v", bounded)
	}
	if sanitizeDegradedReasons([]string{"", "bad!", strings.Repeat("x", 65)}) != nil {
		t.Fatal("expected nil when all tokens are invalid")
	}
}
