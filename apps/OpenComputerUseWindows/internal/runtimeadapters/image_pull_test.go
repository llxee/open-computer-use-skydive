package runtimeadapters

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func testFrameJSON(frameID uint64, data []byte, dataField string) map[string]any {
	return map[string]any{
		"frameId":          frameID,
		"ptsUs":            int64(frameID) * 1000,
		"geometryRevision": 3,
		"sourceWidth":      100,
		"sourceHeight":     50,
		"imageWidth":       50,
		"imageHeight":      25,
		"scalePercent":     50,
		"format":           "jpeg",
		"byteSize":         len(data),
		dataField:          base64.StdEncoding.EncodeToString(data),
	}
}

func testEncodedImage(frameID uint64, data []byte) rtmedia.EncodedImage {
	return rtmedia.EncodedImage{
		FrameMeta: rtmedia.FrameMeta{
			FrameID:          frameID,
			PtsUs:            int64(frameID) * 1000,
			GeometryRevision: 4,
			SourceWidth:      100,
			SourceHeight:     50,
			ImageWidth:       50,
			ImageHeight:      25,
			ScalePercent:     50,
			Format:           rtmedia.FormatJPEG,
			ByteSize:         len(data),
		},
		Data: data,
	}
}

func chunkResponseFor(t *testing.T, frames []rtmedia.EncodedImage, chunkBytes int) ([]rtproto.ImageManifestEntry, []map[string]any) {
	t.Helper()
	transfer, err := rtproto.PlanImageTransfer(frames, chunkBytes)
	if err != nil {
		t.Fatalf("PlanImageTransfer: %v", err)
	}
	// Copy the manifest so subtests can mutate it safely.
	manifest := append([]rtproto.ImageManifestEntry(nil), transfer.Manifest...)
	chunks := make([]map[string]any, len(transfer.Chunks))
	for i, c := range transfer.Chunks {
		entry := map[string]any{
			"transferId": c.TransferID,
			"frameId":    c.FrameID,
			"chunkIndex": c.ChunkIndex,
			"offset":     c.Offset,
			"totalBytes": c.TotalBytes,
		}
		encoded := base64.StdEncoding.EncodeToString(c.Bytes)
		if i%2 == 0 {
			entry["data"] = encoded
		} else {
			entry["dataBase64"] = encoded
		}
		chunks[i] = entry
	}
	return manifest, chunks
}

func TestRequestImagesDirectFramesAndParams(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	var response any
	var responseErr error
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		if responseErr != nil {
			return nil, responseErr
		}
		return response, nil
	})

	data1 := []byte("frame-one-bytes")
	response = map[string]any{
		"frames": []any{testFrameJSON(11, data1, "data")},
	}
	refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
	if err != nil {
		t.Fatalf("RequestImages latest: %v", err)
	}
	if len(refs) != 1 {
		t.Fatalf("refs = %d, want 1", len(refs))
	}
	ref := refs[0]
	if ref.FrameID != 11 || ref.PTSus != 11000 || ref.GeometryRevision != 3 ||
		ref.SourceWidth != 100 || ref.SourceHeight != 50 || ref.ImageWidth != 50 || ref.ImageHeight != 25 ||
		ref.ScalePercent != 50 || ref.Format != "jpeg" {
		t.Fatalf("unexpected mapped ref: %+v", ref)
	}
	if string(ref.Data) != string(data1) {
		t.Fatalf("ref data = %q, want %q", ref.Data, data1)
	}
	pullCalls := fake.callsFor("images.pull")
	if len(pullCalls) != 1 {
		t.Fatalf("images.pull calls = %d, want 1", len(pullCalls))
	}
	params := decodeRawObject(t, pullCalls[0].Params)
	if params["kind"] != "latest" {
		t.Fatalf("latest params kind = %v", params["kind"])
	}
	if _, present := params["count"]; present {
		t.Fatalf("latest params must omit count: %s", pullCalls[0].Params)
	}

	// last_n with dataBase64 alias, preserving order.
	data2 := []byte("frame-two-bytes-longer")
	data3 := []byte("frame-three")
	response = map[string]any{
		"frames": []any{
			testFrameJSON(12, data2, "dataBase64"),
			testFrameJSON(13, data3, "data"),
		},
	}
	refs, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2})
	if err != nil {
		t.Fatalf("RequestImages last_n: %v", err)
	}
	if len(refs) != 2 || refs[0].FrameID != 12 || refs[1].FrameID != 13 {
		t.Fatalf("unexpected last_n refs: %+v", refs)
	}
	if string(refs[0].Data) != string(data2) || string(refs[1].Data) != string(data3) {
		t.Fatalf("last_n data mismatch: %q %q", refs[0].Data, refs[1].Data)
	}
	pullCalls = fake.callsFor("images.pull")
	params = decodeRawObject(t, pullCalls[1].Params)
	if params["kind"] != "lastN" || jsonNumberString(t, params["count"]) != "2" {
		t.Fatalf("last_n params = %s", pullCalls[1].Params)
	}

	// Empty frames array is a valid empty result.
	response = map[string]any{"frames": []any{}}
	refs, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2})
	if err != nil {
		t.Fatalf("RequestImages empty: %v", err)
	}
	if refs == nil || len(refs) != 0 {
		t.Fatalf("empty frames result = %#v, want non-nil empty slice", refs)
	}
}

func TestRequestImagesExactPerFrameBound(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageBytes: 1, MaxImageTotalBytes: 1})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"frames": []any{testFrameJSON(1, []byte("a"), "data")}}, nil
	})
	refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
	if err != nil {
		t.Fatalf("RequestImages exact bound: %v", err)
	}
	if len(refs) != 1 || string(refs[0].Data) != "a" {
		t.Fatalf("exact-bound refs = %+v", refs)
	}
}

func TestRequestImagesInvalidRequests(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageFrames: 2})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		t.Fatalf("transport must not be called for invalid requests")
		return nil, nil
	})

	cases := []struct {
		name string
		req  agentbackend.ImageRequest
		code string
	}{
		{"latest count 2", agentbackend.ImageRequest{Kind: agentbackend.ImageLatest, Count: 2}, CodeInvalidParams},
		{"latest negative count", agentbackend.ImageRequest{Kind: agentbackend.ImageLatest, Count: -1}, CodeInvalidParams},
		{"last_n missing count", agentbackend.ImageRequest{Kind: agentbackend.ImageLastN}, CodeInvalidParams},
		{"last_n negative count", agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: -3}, CodeInvalidParams},
		{"last_n above local frame limit", agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 3}, CodePayloadTooLarge},
		{"unknown kind", agentbackend.ImageRequest{Kind: agentbackend.ImageRequestKind("first"), Count: 1}, CodeInvalidParams},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := adapter.RequestImages(context.Background(), tc.req)
			if err == nil {
				t.Fatal("expected error")
			}
			if got := ErrorCode(err); got != tc.code {
				t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, tc.code, err)
			}
		})
	}
	if got := len(fake.callsSnapshot()); got != 0 {
		t.Fatalf("transport calls = %d, want 0", got)
	}
}

func TestRequestImagesMalformedAndOversizedResponses(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{
		MaxImageBytes:      64,
		MaxImageTotalBytes: 96,
	})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	var response any
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return response, nil
	})

	data := []byte("0123456789abcdef")
	big := make([]byte, 80)
	for i := range big {
		big[i] = byte('a' + i%26)
	}
	malformed := []struct {
		name     string
		response any
		code     string
	}{
		{"missing frames and manifest", map[string]any{"truncated": false}, CodeMalformedResponse},
		{"both frames and manifest", map[string]any{
			"frames":   []any{testFrameJSON(1, data, "data")},
			"manifest": []any{},
			"chunks":   []any{},
		}, CodeMalformedResponse},
		{"too many frames for latest", map[string]any{
			"frames": []any{testFrameJSON(1, data, "data"), testFrameJSON(2, data, "data")},
		}, CodeMalformedResponse},
		{"data and dataBase64 both set", map[string]any{
			"frames": []any{func() map[string]any {
				f := testFrameJSON(1, data, "data")
				f["dataBase64"] = base64.StdEncoding.EncodeToString(data)
				return f
			}()},
		}, CodeMalformedResponse},
		{"invalid base64", map[string]any{
			"frames": []any{func() map[string]any {
				f := testFrameJSON(1, data, "data")
				f["data"] = "!!!not-base64!!!"
				return f
			}()},
		}, CodeMalformedResponse},
		{"byteSize mismatch", map[string]any{
			"frames": []any{func() map[string]any {
				f := testFrameJSON(1, data, "data")
				f["byteSize"] = len(data) + 1
				return f
			}()},
		}, CodeMalformedResponse},
		{"invalid metadata", map[string]any{
			"frames": []any{func() map[string]any {
				f := testFrameJSON(1, data, "data")
				f["scalePercent"] = 13
				return f
			}()},
		}, CodeMalformedResponse},
		{"frame exceeds per-frame bound", map[string]any{
			"frames": []any{testFrameJSON(1, big, "data")},
		}, CodePayloadTooLarge},
	}
	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			response = tc.response
			refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
			if err == nil {
				t.Fatalf("expected error, got refs %+v", refs)
			}
			if got := ErrorCode(err); got != tc.code {
				t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, tc.code, err)
			}
		})
	}

	// Total decoded bytes across frames are bounded too.
	totalFake := newFakeTransport()
	totalAdapter, err := NewAgentRuntimeAdapter(totalFake, AgentRuntimeOptions{
		MaxImageBytes:      16,
		MaxImageTotalBytes: 20,
	})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = totalAdapter.Close() })
	totalFake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"frames": []any{
				testFrameJSON(1, []byte("abcdefgh1234"), "data"),
				testFrameJSON(2, []byte("ijklmnop5678"), "data"),
			},
		}, nil
	})
	if _, err := totalAdapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2}); ErrorCode(err) != CodePayloadTooLarge {
		t.Fatalf("total bytes error = %v, want CodePayloadTooLarge", err)
	}
}

func TestRequestImagesChunkedManifest(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	frames := []rtmedia.EncodedImage{
		testEncodedImage(21, []byte("0123456789")),
		testEncodedImage(22, []byte("ABCDEFGHIJKL")),
	}
	manifest, chunks := chunkResponseFor(t, frames, 4)
	// Reverse chunk order to verify deterministic reassembly by chunkIndex.
	for i, j := 0, len(chunks)-1; i < j; i, j = i+1, j-1 {
		chunks[i], chunks[j] = chunks[j], chunks[i]
	}
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"manifest": manifest, "chunks": chunks}, nil
	})

	refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2})
	if err != nil {
		t.Fatalf("RequestImages chunked: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %d, want 2", len(refs))
	}
	for i, want := range frames {
		ref := refs[i]
		if ref.FrameID != want.FrameID || ref.GeometryRevision != int64(want.GeometryRevision) ||
			ref.PTSus != want.PtsUs || ref.ScalePercent != want.ScalePercent || ref.Format != string(want.Format) {
			t.Fatalf("ref[%d] metadata = %+v, want frame %+v", i, ref, want.FrameMeta)
		}
		if string(ref.Data) != string(want.Data) {
			t.Fatalf("ref[%d] data = %q, want %q", i, ref.Data, want.Data)
		}
	}
}

func TestRequestImagesChunkedResourceFetch(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	frames := []rtmedia.EncodedImage{
		testEncodedImage(21, []byte("0123456789")),
		testEncodedImage(22, []byte("ABCDEFGHIJKL")),
	}
	manifest, chunks := chunkResponseFor(t, frames, 4)
	// chunkResponseFor alternates data/dataBase64 and returns every chunk in
	// deterministic order. Index them by transferId/chunkIndex for the fake
	// images.chunk endpoint.
	chunkByKey := make(map[string]map[string]any, len(chunks))
	for _, chunk := range chunks {
		key := fmt.Sprintf("%v#%v", chunk["transferId"], chunk["chunkIndex"])
		chunkByKey[key] = chunk
	}
	resource := map[string]any{
		"resourceId":     "imgres_9",
		"transport":      "chunked",
		"chunkSizeBytes": 4,
		"chunkCount":     len(chunks),
		"totalBytes":     22,
	}
	fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"manifest": manifest,
			"chunks":   []any{},
			"resource": resource,
		}, nil
	})
	var chunkCalls int
	fake.handle("images.chunk", func(ctx context.Context, params json.RawMessage) (any, error) {
		chunkCalls++
		got := decodeRawObject(t, params)
		if got["resourceId"] != "imgres_9" {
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
			"resourceId": "imgres_9",
			"chunk":      chunk,
		}, nil
	})

	refs, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLastN, Count: 2})
	if err != nil {
		t.Fatalf("RequestImages chunked resource: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %d, want 2", len(refs))
	}
	for i, want := range frames {
		if refs[i].FrameID != want.FrameID || string(refs[i].Data) != string(want.Data) {
			t.Fatalf("ref[%d] = id=%d data=%q, want id=%d data=%q", i, refs[i].FrameID, refs[i].Data, want.FrameID, want.Data)
		}
	}
	if chunkCalls != len(chunks) {
		t.Fatalf("images.chunk calls = %d, want %d", chunkCalls, len(chunks))
	}
	if got := len(fake.callsFor("images.pull")); got != 1 {
		t.Fatalf("images.pull calls = %d, want 1", got)
	}
	if got := len(fake.callsFor("images.chunk")); got != len(chunks) {
		t.Fatalf("images.chunk recorded calls = %d, want %d", got, len(chunks))
	}
}

func TestRequestImagesChunkedResourceMalformedAndErrors(t *testing.T) {
	frames := []rtmedia.EncodedImage{testEncodedImage(21, []byte("0123456789"))}
	manifest, chunks := chunkResponseFor(t, frames, 4)
	baseResource := map[string]any{
		"resourceId":     "imgres_9",
		"transport":      "chunked",
		"chunkSizeBytes": 4,
		"chunkCount":     len(chunks),
		"totalBytes":     10,
	}
	cases := []struct {
		name     string
		resource map[string]any
		chunk    func(map[string]any) map[string]any
		errFn    func(error) bool
	}{
		{
			name: "resource count mismatch",
			resource: map[string]any{
				"resourceId": "imgres_9", "transport": "chunked", "chunkCount": 99, "totalBytes": 10,
			},
			errFn: func(err error) bool { return ErrorCode(err) == CodeMalformedResponse },
		},
		{
			name: "resource too many chunks",
			resource: map[string]any{
				"resourceId": "imgres_9", "transport": "chunked", "chunkCount": 4097, "totalBytes": 10,
			},
			errFn: func(err error) bool { return ErrorCode(err) == CodePayloadTooLarge },
		},
		{
			name: "inline chunks mixed with resource",
			resource: map[string]any{
				"resourceId": "imgres_9", "transport": "chunked", "chunkCount": len(chunks), "totalBytes": 10,
			},
			errFn: func(err error) bool { return ErrorCode(err) == CodeMalformedResponse },
		},
		{
			name: "chunk index mismatch",
			chunk: func(chunk map[string]any) map[string]any {
				chunk["chunkIndex"] = 99
				return chunk
			},
			errFn: func(err error) bool { return ErrorCode(err) == CodeMalformedResponse },
		},
		{
			name: "chunk response wrong resource",
			chunk: func(chunk map[string]any) map[string]any {
				return map[string]any{"state": "ok", "resourceId": "imgres_other", "chunk": chunk}
			},
			errFn: func(err error) bool { return ErrorCode(err) == CodeMalformedResponse },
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
			resource := baseResource
			if tc.resource != nil {
				resource = tc.resource
			}
			inlineChunks := []any{}
			if tc.name == "inline chunks mixed with resource" {
				inlineChunks = []any{chunks[0]}
			}
			fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
				return map[string]any{"manifest": manifest, "chunks": inlineChunks, "resource": resource}, nil
			})
			fake.handle("images.chunk", func(ctx context.Context, params json.RawMessage) (any, error) {
				chunk := chunks[0]
				if tc.chunk != nil {
					return tc.chunk(chunk), nil
				}
				return map[string]any{"state": "ok", "resourceId": "imgres_9", "chunk": chunk}, nil
			})
			_, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
			if err == nil || !tc.errFn(err) {
				t.Fatalf("error = %v (code=%q)", err, ErrorCode(err))
			}
		})
	}
}

func TestRequestImagesChunkedMalformed(t *testing.T) {
	frames := []rtmedia.EncodedImage{
		testEncodedImage(21, []byte("0123456789")),
	}
	cases := []struct {
		name   string
		mutate func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any)
		code   string
	}{
		{
			name: "missing chunk",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				return manifest, chunks[:len(chunks)-1]
			},
			code: CodeMalformedResponse,
		},
		{
			name: "duplicate chunk index",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				chunks[1] = chunks[0]
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "non-contiguous offset",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				chunks[1]["offset"] = 999
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "chunk frameId mismatch",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				chunks[0]["frameId"] = 999
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "chunk totalBytes mismatch",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				chunks[0]["totalBytes"] = 1
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "unknown transferId",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				chunks[0]["transferId"] = "img_9"
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "invalid base64",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				chunks[0]["data"] = "!!!"
				delete(chunks[0], "dataBase64")
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "manifest byteSize mismatch",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				manifest[0].ByteSize = 999
				return manifest, chunks
			},
			code: CodeMalformedResponse,
		},
		{
			name: "missing chunks field",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				return manifest, nil
			},
			code: CodeMalformedResponse,
		},
		{
			name: "chunks without manifest",
			mutate: func(manifest []rtproto.ImageManifestEntry, chunks []map[string]any) (any, any) {
				return nil, chunks
			},
			code: CodeMalformedResponse,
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
			manifest, chunks := chunkResponseFor(t, frames, 4)
			manifestVal, chunksVal := tc.mutate(manifest, chunks)
			response := map[string]any{}
			if manifestVal != nil {
				response["manifest"] = manifestVal
			}
			if chunksVal != nil {
				response["chunks"] = chunksVal
			}
			fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
				return response, nil
			})
			_, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
			if err == nil {
				t.Fatal("expected error")
			}
			if got := ErrorCode(err); got != tc.code {
				t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, tc.code, err)
			}
		})
	}

	// Manifest totalBytes above the configured frame bound is rejected before
	// any chunk decoding.
	t.Run("manifest exceeds per-frame bound", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageBytes: 4, MaxImageTotalBytes: 8})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		manifest, chunks := chunkResponseFor(t, frames, 4)
		fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
			return map[string]any{"manifest": manifest, "chunks": chunks}, nil
		})
		_, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
		if got := ErrorCode(err); got != CodePayloadTooLarge {
			t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, CodePayloadTooLarge, err)
		}
	})
}

func TestRequestImagesUnavailable(t *testing.T) {
	t.Run("coded transport error", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		serverErr := &codedTestError{code: "images/unavailable", msg: "no buffered frames"}
		fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, serverErr
		})
		_, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
		if err == nil {
			t.Fatal("expected error")
		}
		if !errors.Is(err, ErrImagesUnavailable) {
			t.Fatalf("error = %v, want ErrImagesUnavailable", err)
		}
		if got := ErrorCode(err); got != CodeImagesUnavailable {
			t.Fatalf("ErrorCode = %q, want %q", got, CodeImagesUnavailable)
		}
		if !errors.Is(err, serverErr) {
			t.Fatalf("original server error not preserved: %v", err)
		}
		if strings.Contains(err.Error(), "no buffered frames") {
			t.Fatalf("error leaked server message: %v", err)
		}
	})

	t.Run("plain error text", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		serverErr := errors.New("images/unavailable: still warming up")
		fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, serverErr
		})
		_, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
		if !errors.Is(err, ErrImagesUnavailable) || ErrorCode(err) != CodeImagesUnavailable {
			t.Fatalf("unavailable error = %v", err)
		}
		if !errors.Is(err, serverErr) {
			t.Fatalf("original server error not preserved: %v", err)
		}
	})

	t.Run("unknown request error", func(t *testing.T) {
		fake := newFakeTransport()
		adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
		if err != nil {
			t.Fatalf("NewAgentRuntimeAdapter: %v", err)
		}
		t.Cleanup(func() { _ = adapter.Close() })
		serverErr := &codedTestError{code: "media/degraded", msg: "capture degraded"}
		fake.handle("images.pull", func(ctx context.Context, params json.RawMessage) (any, error) {
			return nil, serverErr
		})
		_, err = adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest})
		if got := ErrorCode(err); got != CodeTransport {
			t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, CodeTransport, err)
		}
		if !errors.Is(err, ErrTransport) || !errors.Is(err, serverErr) {
			t.Fatalf("error = %v", err)
		}
	})
}
