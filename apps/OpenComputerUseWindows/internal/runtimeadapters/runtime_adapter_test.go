package runtimeadapters

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestObserveMapping(t *testing.T) {
	fake := newFakeTransport()
	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{
		Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	var response any
	var responseErr error
	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		if responseErr != nil {
			return nil, responseErr
		}
		return response, nil
	})

	// Direct snapshot/observation fields with an inline image.
	imageBytes := []byte("12345678")
	response = map[string]any{
		"snapshotId":          "snap_7",
		"observationRevision": 3,
		"geometryRevision":    2,
		"observedAt":          "2026-12-20T11:59:00Z",
		"text":                "page text",
		"focusedSummary":      "ignored when text is present",
		"image": map[string]any{
			"frameId":          9,
			"ptsUs":            100,
			"geometryRevision": 1,
			"sourceWidth":      100,
			"sourceHeight":     50,
			"imageWidth":       50,
			"imageHeight":      25,
			"scalePercent":     50,
			"format":           "jpeg",
			"byteSize":         len(imageBytes),
			"data":             base64.StdEncoding.EncodeToString(imageBytes),
		},
	}
	obs, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{IncludeImage: true})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.SnapshotID != "snap_7" || obs.ObservationRevision != 3 || obs.GeometryRevision != 2 {
		t.Fatalf("unexpected observation identifiers: %+v", obs)
	}
	wantAt := time.Date(2026, 12, 20, 11, 59, 0, 0, time.UTC)
	if !obs.ObservedAt.Equal(wantAt) {
		t.Fatalf("ObservedAt = %v, want %v", obs.ObservedAt, wantAt)
	}
	if obs.Text != "page text" {
		t.Fatalf("Text = %q, want page text", obs.Text)
	}
	if obs.Image == nil || string(obs.Image.Data) != string(imageBytes) {
		t.Fatalf("inline image was not mapped: %+v", obs.Image)
	}
	if obs.Image.Format != "jpeg" || obs.Image.ScalePercent != 50 || obs.Image.FrameID != 9 {
		t.Fatalf("unexpected inline image metadata: %+v", obs.Image)
	}
	observeCalls := fake.callsFor("observe")
	if len(observeCalls) != 1 {
		t.Fatalf("observe calls = %d, want 1", len(observeCalls))
	}
	firstParams := decodeRawObject(t, observeCalls[0].Params)
	if firstParams["includeImage"] != true {
		t.Fatalf("observe params includeImage = %v, want true", firstParams["includeImage"])
	}

	// Nested observation object and observedAtUs; includeImage must be omitted.
	response = map[string]any{
		"snapshotId":          "snap_8",
		"observationRevision": 4,
		"geometryRevision":    2,
		"observedAtUs":        int64(1700000000000000),
		"observation": map[string]any{
			"text": "nested text",
		},
	}
	obs, err = adapter.Observe(context.Background(), agentbackend.ObserveRequest{})
	if err != nil {
		t.Fatalf("Observe nested: %v", err)
	}
	if obs.SnapshotID != "snap_8" || obs.Text != "nested text" {
		t.Fatalf("nested observation = %+v", obs)
	}
	if !obs.ObservedAt.Equal(time.UnixMicro(1700000000000000).UTC()) {
		t.Fatalf("observedAtUs not mapped: %v", obs.ObservedAt)
	}
	if obs.Image != nil {
		t.Fatalf("unexpected image: %+v", obs.Image)
	}
	observeCalls = fake.callsFor("observe")
	secondParams := decodeRawObject(t, observeCalls[1].Params)
	if _, present := secondParams["includeImage"]; present {
		t.Fatalf("includeImage should be omitted when false: %s", observeCalls[1].Params)
	}

	// Nested snapshot object and fallback clock plus focusedSummary.
	response = map[string]any{
		"snapshot": map[string]any{
			"snapshotId":          "snap_9",
			"observationRevision": 5,
			"geometryRevision":    3,
			"focusedSummary":      "focused summary",
		},
	}
	obs, err = adapter.Observe(context.Background(), agentbackend.ObserveRequest{})
	if err != nil {
		t.Fatalf("Observe snapshot: %v", err)
	}
	if obs.SnapshotID != "snap_9" || obs.ObservationRevision != 5 || obs.GeometryRevision != 3 {
		t.Fatalf("nested snapshot = %+v", obs)
	}
	if obs.Text != "focused summary" {
		t.Fatalf("focusedSummary fallback = %q", obs.Text)
	}
	if !obs.ObservedAt.Equal(fixedNow) {
		t.Fatalf("fallback ObservedAt = %v, want %v", obs.ObservedAt, fixedNow)
	}
}

func TestObserveMalformedAndTransportErrors(t *testing.T) {
	fake := newFakeTransport()
	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	t.Cleanup(func() { _ = adapter.Close() })

	var response any
	var responseErr error
	fake.handle("observe", func(ctx context.Context, params json.RawMessage) (any, error) {
		if responseErr != nil {
			return nil, responseErr
		}
		return response, nil
	})

	malformed := []struct {
		name     string
		response any
	}{
		{"missing snapshotId", map[string]any{"observationRevision": 1, "geometryRevision": 1}},
		{"missing observationRevision", map[string]any{"snapshotId": "snap_1", "geometryRevision": 1}},
		{"missing geometryRevision", map[string]any{"snapshotId": "snap_1", "observationRevision": 1}},
		{"negative observationRevision", map[string]any{"snapshotId": "snap_1", "observationRevision": -1, "geometryRevision": 1}},
		{"negative geometryRevision", map[string]any{"snapshotId": "snap_1", "observationRevision": 1, "geometryRevision": -2}},
		{"invalid observedAt", map[string]any{"snapshotId": "snap_1", "observationRevision": 1, "geometryRevision": 1, "observedAt": "not-a-time"}},
		{"wrong field type", map[string]any{"snapshotId": 7, "observationRevision": 1, "geometryRevision": 1}},
		{"invalid inline image", map[string]any{
			"snapshotId": "snap_1", "observationRevision": 1, "geometryRevision": 1,
			"image": map[string]any{"data": "!!!not-base64!!!"},
		}},
	}
	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			response = tc.response
			_, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{})
			if err == nil {
				t.Fatal("expected error")
			}
			if !errors.Is(err, ErrMalformedResponse) {
				t.Fatalf("error = %v, want ErrMalformedResponse", err)
			}
			if got := ErrorCode(err); got != CodeMalformedResponse {
				t.Fatalf("ErrorCode = %q, want %q", got, CodeMalformedResponse)
			}
		})
	}

	// Non-object response.
	response = []any{1, 2, 3}
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{}); !errors.Is(err, ErrMalformedResponse) {
		t.Fatalf("non-object response error = %v", err)
	}

	// Transport error keeps a stable, redacted message and preserves cause.
	sentinel := errors.New("server failure with secret-action-text")
	responseErr = sentinel
	_, err = adapter.Observe(context.Background(), agentbackend.ObserveRequest{})
	if err == nil {
		t.Fatal("expected transport error")
	}
	if !errors.Is(err, ErrTransport) || !errors.Is(err, sentinel) {
		t.Fatalf("transport error does not preserve cause: %v", err)
	}
	if got := ErrorCode(err); got != CodeTransport {
		t.Fatalf("ErrorCode = %q, want %q", got, CodeTransport)
	}
	if strings.Contains(err.Error(), "secret-action-text") || strings.Contains(err.Error(), "server failure") {
		t.Fatalf("transport error leaked cause text: %v", err)
	}
}

func TestAdapterConstructorAndClosed(t *testing.T) {
	if _, err := NewAgentRuntimeAdapter(nil, AgentRuntimeOptions{}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("nil transport error = %v", err)
	}
	fake := newFakeTransport()
	if _, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{StreamPrefix: "bad prefix"}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("invalid prefix error = %v", err)
	}
	if _, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageBytes: -1}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("negative image bound error = %v", err)
	}
	if _, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{MaxImageBytes: 10, MaxImageTotalBytes: 5}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("total < per-frame error = %v", err)
	}

	adapter, err := NewAgentRuntimeAdapter(fake, AgentRuntimeOptions{})
	if err != nil {
		t.Fatalf("NewAgentRuntimeAdapter: %v", err)
	}
	if err := adapter.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := adapter.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := adapter.Observe(context.Background(), agentbackend.ObserveRequest{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Observe after close error = %v", err)
	}
	if _, err := adapter.RequestImages(context.Background(), agentbackend.ImageRequest{Kind: agentbackend.ImageLatest}); !errors.Is(err, ErrClosed) {
		t.Fatalf("RequestImages after close error = %v", err)
	}
}
