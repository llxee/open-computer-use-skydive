package agentopenai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestGenerateToolCallRequestShapeAndParsing(t *testing.T) {
	var gotPath, gotAuth, gotSession, gotUA string
	var gotBody struct {
		Model         string             `json:"model"`
		Messages      []chatMessage      `json:"messages"`
		Tools         []chatTool         `json:"tools"`
		ToolChoice    string             `json:"tool_choice"`
		MaxTokens     int                `json:"max_tokens"`
		Stream        bool               `json:"stream"`
		StreamOptions *chatStreamOptions `json:"stream_options"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotSession = r.Header.Get("x-opencode-session")
		gotUA = r.Header.Get("User-Agent")
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &gotBody); err != nil {
			t.Errorf("request body not JSON: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"role":"assistant","reasoning_content":"thinking"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"perform_action","arguments":"{\"type\":\"click\","}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"target\":{\"kind\":\"element\",\"snapshotId\":\"snap_1\",\"elementIndex\":2},\"params\":{\"method\":\"auto\",\"button\":\"left\",\"clickCount\":1}}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":120,"completion_tokens":14,"total_tokens":134}}`,
		}
		for i, chunk := range chunks {
			_, _ = w.Write([]byte("data: " + chunk + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			if i == 0 {
				time.Sleep(15 * time.Millisecond)
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()

	prov, err := New(Config{Endpoint: server.URL + "/v1", Model: DefaultModel, SessionID: "session-123"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	img := agentbackend.ImageRef{FrameID: 3, PTSus: 9, GeometryRevision: 1, SourceWidth: 100, SourceHeight: 50, ImageWidth: 50, ImageHeight: 25, ScalePercent: 50, Format: "png", Data: []byte("fakepng")}
	req := agentbackend.ProviderRequest{
		TurnID:       1,
		Input:        "click verifyButton",
		Instructions: "fixture instructions",
		Model:        DefaultModel,
		Credential:   agentbackend.Secret("sk-test-secret-123"),
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextObservation, Observation: &agentbackend.Observation{
				SnapshotID: "snap_1", ObservationRevision: 2, GeometryRevision: 1, ObservedAt: now, WindowID: 42,
				Text: "fixture text",
				Elements: []agentbackend.ObservationElement{
					{Index: 0, ControlType: "ControlType.Edit", AutomationID: "editTarget", Frame: &agentbackend.ObservationRect{X: 1, Y: 2, Width: 100, Height: 20}},
					{Index: 2, ControlType: "ControlType.Button", AutomationID: "verifyButton", Frame: &agentbackend.ObservationRect{X: 1, Y: 30, Width: 100, Height: 30}},
				},
			}},
			{Kind: agentbackend.ContextImages, Images: []agentbackend.ImageRef{img}},
		},
	}
	turn, err := prov.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer sk-test-secret-123" {
		t.Fatalf("Authorization header was not the bearer credential")
	}
	if gotSession != "session-123" {
		t.Fatalf("session header = %q", gotSession)
	}
	if gotUA != DefaultUserAgent {
		t.Fatalf("user agent = %q", gotUA)
	}
	if gotBody.Model != DefaultModel || gotBody.ToolChoice != "required" || len(gotBody.Tools) != 5 || !gotBody.Stream {
		t.Fatalf("unexpected request body model/tools/stream: model=%q tool_choice=%q tools=%d stream=%v", gotBody.Model, gotBody.ToolChoice, len(gotBody.Tools), gotBody.Stream)
	}
	if gotBody.MaxTokens != DefaultMaxTokens || DefaultMaxTokens != 32768 {
		t.Fatalf("max_tokens = %d (default %d), want 32768", gotBody.MaxTokens, DefaultMaxTokens)
	}
	if gotBody.StreamOptions == nil || !gotBody.StreamOptions.IncludeUsage {
		t.Fatalf("stream_options.include_usage was not requested: %+v", gotBody.StreamOptions)
	}
	if len(gotBody.Messages) != 2 || gotBody.Messages[0].Role != "system" {
		t.Fatalf("unexpected messages: %+v", gotBody.Messages)
	}
	sys, _ := gotBody.Messages[0].Content.(string)
	if !strings.Contains(sys, "Trusted task instructions:\nfixture instructions") {
		t.Fatalf("system prompt missing instructions: %q", sys)
	}
	userParts, ok := gotBody.Messages[1].Content.([]any)
	if !ok || len(userParts) != 2 {
		t.Fatalf("user content should carry text + image parts, got %T", gotBody.Messages[1].Content)
	}
	firstPart := userParts[0].(map[string]any)
	text := firstPart["text"].(string)
	for _, want := range []string{"click verifyButton", "snapshotId=snap_1", "windowId=42", `"automationId":"verifyButton"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("user prompt missing %q: %s", want, text)
		}
	}
	imgPart := userParts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("fakepng"))
	if imgPart != wantURL {
		t.Fatalf("image data URL mismatch")
	}

	if turn.Action == nil || turn.FinalAnswer != "" || turn.RequestImages != nil {
		t.Fatalf("unexpected turn: %+v", turn)
	}
	if turn.Action.Type != agentbackend.ActionClick || turn.Action.Target["kind"] != "element" || turn.Action.Target["snapshotId"] != "snap_1" {
		t.Fatalf("unexpected parsed action: %+v target=%#v", turn.Action, turn.Action.Target)
	}
	if turn.Usage == nil || turn.Usage.InputTokens != 120 || turn.Usage.OutputTokens != 14 {
		t.Fatalf("usage = %+v", turn.Usage)
	}
	if turn.Timing == nil || !turn.Timing.Streamed {
		t.Fatalf("streaming timing missing: %+v", turn.Timing)
	}
	if turn.Timing.TTFTMs <= 0 || turn.Timing.FirstContentMs <= 0 {
		t.Fatalf("expected positive ttft/firstContent timing: %+v", turn.Timing)
	}
	if turn.Timing.FirstContentMs < turn.Timing.TTFTMs {
		t.Fatalf("firstContentMs %.3f < ttftMs %.3f", turn.Timing.FirstContentMs, turn.Timing.TTFTMs)
	}
	if turn.Timing.TotalMs < turn.Timing.FirstContentMs {
		t.Fatalf("totalMs %.3f < firstContentMs %.3f", turn.Timing.TotalMs, turn.Timing.FirstContentMs)
	}
}

func TestGenerateFinishFallbackAndErrorsRedactCredential(t *testing.T) {
	responses := []string{
		`{"choices":[{"message":{"role":"assistant","content":"{\"tool\":\"finish\",\"arguments\":{\"finalAnswer\":\"done\"}}"}}]}`,
		`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"request_images","arguments":"{\"kind\":\"last_n\",\"count\":2}"}}]}}]}`,
	}
	index := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if index == 0 {
			_, _ = w.Write([]byte(responses[0]))
			index++
			return
		}
		if index == 1 {
			_, _ = w.Write([]byte(responses[1]))
			index++
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key sk-super-secret-abc from upstream"}}`))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, SessionID: "s"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	req := agentbackend.ProviderRequest{Input: "task", Model: DefaultModel, Credential: agentbackend.Secret("sk-super-secret-abc")}
	turn, err := prov.Generate(context.Background(), req)
	if err != nil || turn.FinalAnswer != "done" {
		t.Fatalf("fallback finish = %+v err=%v", turn, err)
	}
	turn, err = prov.Generate(context.Background(), req)
	if err != nil || turn.RequestImages == nil || turn.RequestImages.Kind != agentbackend.ImageLastN || turn.RequestImages.Count != 2 {
		t.Fatalf("request_images = %+v err=%v", turn, err)
	}
	_, err = prov.Generate(context.Background(), req)
	if err == nil {
		t.Fatal("expected HTTP error")
	}
	if strings.Contains(err.Error(), "sk-super-secret-abc") {
		t.Fatalf("error leaked credential: %v", err)
	}
	if !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("error missing status: %v", err)
	}
}

func TestNewValidationAndSingleToolCall(t *testing.T) {
	if _, err := New(Config{Endpoint: "ftp://example.com"}); err == nil {
		t.Fatal("expected invalid endpoint error")
	}
	if _, err := New(Config{Endpoint: "https://user:pass@example.com/v1"}); err == nil {
		t.Fatal("expected embedded credentials rejection")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":null,"tool_calls":[{"type":"function","function":{"name":"finish","arguments":"{\"finalAnswer\":\"a\"}"}},{"type":"function","function":{"name":"finish","arguments":"{\"finalAnswer\":\"b\"}"}}]}}]}`))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = prov.Generate(context.Background(), agentbackend.ProviderRequest{Input: "x", Model: DefaultModel, Credential: agentbackend.Secret("sk-x")})
	if err == nil || !strings.Contains(err.Error(), "multiple tool calls") {
		t.Fatalf("multiple calls error = %v", err)
	}
}

func TestGenerateHonorsCustomMaxTokens(t *testing.T) {
	var gotMaxTokens int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotMaxTokens = body.MaxTokens
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"finish\",\"arguments\":\"{\\\"finalAnswer\\\":\\\"ok\\\"}\"}}]}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, MaxTokens: 12345})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{Input: "x", Model: DefaultModel, Credential: agentbackend.Secret("sk-x")}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gotMaxTokens != 12345 {
		t.Fatalf("max_tokens = %d, want 12345", gotMaxTokens)
	}
}

func TestStreamingReadTimeoutReportsTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	prov, err := New(Config{
		Endpoint:   server.URL,
		HTTPClient: &http.Client{Timeout: 60 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "x",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret"),
	})
	if err == nil || !strings.Contains(err.Error(), "read response timed out") {
		t.Fatalf("timeout error = %v, want read response timed out", err)
	}
	if strings.Contains(err.Error(), "sk-test-secret") {
		t.Fatalf("timeout error leaked credential: %v", err)
	}
}

func TestStreamingEmptyResponseIncludesDiagnostics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.encrypted","data":"opaque"}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"length"}],"usage":{"prompt_tokens":900,"completion_tokens":4096,"total_tokens":4996,"completion_tokens_details":{"reasoning_tokens":4096}}}`,
		}
		for _, chunk := range chunks {
			_, _ = w.Write([]byte("data: " + chunk + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "x",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret"),
	})
	if err == nil {
		t.Fatal("expected empty-response error")
	}
	msg := err.Error()
	for _, want := range []string{
		"model returned no tool call",
		"finish_reason=length",
		"stream_done=true",
		"content_chars=0",
		"reasoning_details_chunks=1",
		"completion_tokens=4096",
		"reasoning_tokens=4096",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("empty-response error missing %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "opaque") || strings.Contains(msg, "sk-test-secret") {
		t.Fatalf("empty-response diagnostics leaked sensitive/raw data: %s", msg)
	}
}
