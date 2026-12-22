package gemini_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink/gemini"
)

const testSecret = "test-secret-value"

type wsPeer struct {
	conn *websocket.Conn
	ctx  context.Context
}

func (p *wsPeer) read() (map[string]any, error) {
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	typ, data, err := p.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if typ != websocket.MessageText {
		return nil, fmt.Errorf("expected text message, got %v", typ)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *wsPeer) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	return p.conn.Write(ctx, websocket.MessageText, data)
}

func waitEvent(t *testing.T, ch <-chan realtimelink.RealtimeEvent, desc string, pred func(realtimelink.RealtimeEvent) bool) realtimelink.RealtimeEvent {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("events channel closed while waiting for %s", desc)
			}
			if pred(ev) {
				return ev
			}
		case <-timeout.C:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	var rtErr *realtimelink.Error
	if !errors.As(err, &rtErr) {
		t.Fatalf("error %v is not *realtimelink.Error", err)
	}
	if rtErr.Code != code {
		t.Fatalf("error code = %q, want %q", rtErr.Code, code)
	}
}

func TestGeminiHandshakeTextToolsVideoAndClose(t *testing.T) {
	scriptErr := make(chan error, 1)
	defer func() {
		select {
		case err := <-scriptErr:
			if err != nil {
				t.Errorf("server script error: %v", err)
			}
		default:
		}
	}()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != testSecret {
			scriptErr <- fmt.Errorf("key query mismatch")
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			scriptErr <- err
			return
		}
		scriptErr <- runGeminiScript(r.Context(), conn)
	}))
	defer srv.Close()

	provider := &gemini.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", HandshakeTimeout: 3 * time.Second, CloseWait: 2 * time.Second}
	caps := provider.Capabilities()
	if caps.Status != realtimelink.StatusDegraded || caps.Reason != "audio_unavailable" ||
		!caps.VideoInput || caps.MaxVideoFps != 1 || caps.AudioInput || caps.AudioOutput || !caps.Tools {
		t.Fatalf("capabilities = %+v", caps)
	}

	session, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Model:        "gemini-live-1",
		Credential:   agentbackend.Secret(testSecret),
		Instructions: "You are Skydive.",
		Tools:        realtimelink.DefaultTools(),
		Video:        realtimelink.RealtimeVideoConfig{Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecJPEG},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = session.Close("test_cleanup") })
	if _, ok := session.(realtimelink.VideoFrameSender); !ok {
		t.Fatal("session does not implement VideoFrameSender")
	}
	if _, ok := session.(realtimelink.VideoStreamController); !ok {
		t.Fatal("session does not implement VideoStreamController")
	}

	events := session.Events()
	waitEvent(t, events, "session ready", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventSessionReady
	})
	userEv := waitEvent(t, events, "user transcript", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventUserTranscript
	})
	if userEv.Text != "user hi" {
		t.Fatalf("user transcript = %q", userEv.Text)
	}
	waitEvent(t, events, "output transcript", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventAssistantText && ev.Text == "model hi"
	})
	waitEvent(t, events, "model turn text", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventAssistantText && ev.Text == "part hi"
	})
	waitEvent(t, events, "interrupted", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventResponseInterrupted
	})

	toolEv := waitEvent(t, events, "tool call", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventToolCall
	})
	if toolEv.CallID != "call-1" || toolEv.Name != realtimelink.ToolRunTask || toolEv.ReadOnly {
		t.Fatalf("tool event = %+v", toolEv)
	}
	var args map[string]any
	if err := json.Unmarshal(toolEv.Args, &args); err != nil || args["objective"] != "do it" {
		t.Fatalf("tool args = %s err=%v", toolEv.Args, err)
	}

	if err := session.SendToolResult("call-1", realtimelink.RealtimeToolResult{CallID: "call-1", Output: `{"status":"accepted"}`}); err != nil {
		t.Fatalf("SendToolResult: %v", err)
	}
	if err := session.SendUserText("hi gemini"); err != nil {
		t.Fatalf("SendUserText: %v", err)
	}
	frameSender := session.(realtimelink.VideoFrameSender)
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0xff, 0xd9}
	if err := frameSender.SendVideoFrame(realtimelink.RealtimeVideoFrame{
		Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecJPEG, Data: jpeg,
	}); err != nil {
		t.Fatalf("SendVideoFrame: %v", err)
	}
	controller := session.(realtimelink.VideoStreamController)
	if err := controller.SetVideoEnabled(false); err != nil {
		t.Fatalf("SetVideoEnabled(false): %v", err)
	}
	assertCode(t, frameSender.SendVideoFrame(realtimelink.RealtimeVideoFrame{
		Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecJPEG, Data: jpeg,
	}), "realtime/gemini_video_disabled")
	if err := session.CancelResponse("barge_in"); err != nil {
		t.Fatalf("CancelResponse: %v", err)
	}

	cancelEv := waitEvent(t, events, "tool cancel", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventToolCancel
	})
	if cancelEv.CallID != "call-1" {
		t.Fatalf("tool cancel callID = %q", cancelEv.CallID)
	}
	usageEv := waitEvent(t, events, "usage", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventUsage
	})
	if usageEv.Usage == nil || usageEv.Usage.InputTokens != 12 || usageEv.Usage.OutputTokens != 7 {
		t.Fatalf("usage = %+v", usageEv.Usage)
	}
	goAwayEv := waitEvent(t, events, "goaway error", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventError && ev.ErrorCode == "realtime/gemini_goaway"
	})
	_ = goAwayEv
	errEv := waitEvent(t, events, "server error", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventError && ev.ErrorCode == "realtime/gemini_resource_exhausted"
	})
	_ = errEv
	waitEvent(t, events, "session closed", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventSessionClosed
	})
	waitClosedChannel(t, events)

	if err := session.Close("test_done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := session.Close("again"); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := <-scriptErr; err != nil {
		t.Fatalf("server script: %v", err)
	}
}

func waitClosedChannel(t *testing.T, ch <-chan realtimelink.RealtimeEvent) {
	t.Helper()
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-timeout.C:
			t.Fatal("timed out waiting for events channel close")
		}
	}
}

func runGeminiScript(parent context.Context, conn *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "script_done")
	p := &wsPeer{conn: conn, ctx: ctx}

	msg, err := p.read()
	if err != nil {
		return err
	}
	setup := asMap(msg["setup"])
	if setup == nil {
		return fmt.Errorf("missing setup: %v", msg)
	}
	if setup["model"] != "models/gemini-live-1" {
		return fmt.Errorf("setup model = %v", setup["model"])
	}
	gen := asMap(setup["generationConfig"])
	modalities := asSlice(gen["responseModalities"])
	if len(modalities) != 1 || modalities[0] != "TEXT" {
		return fmt.Errorf("responseModalities = %v", gen["responseModalities"])
	}
	parts := asSlice(asMap(setup["systemInstruction"])["parts"])
	if len(parts) != 1 || asMap(parts[0])["text"] != "You are Skydive." {
		return fmt.Errorf("systemInstruction = %v", setup["systemInstruction"])
	}
	tools := asSlice(setup["tools"])
	if len(tools) != 1 {
		return fmt.Errorf("tools = %v", setup["tools"])
	}
	decls := asSlice(asMap(tools[0])["functionDeclarations"])
	if len(decls) != 3 {
		return fmt.Errorf("functionDeclarations len = %d", len(decls))
	}
	wantNames := []string{realtimelink.ToolRunTask, realtimelink.ToolGetStatus, realtimelink.ToolStop}
	for i, declAny := range decls {
		decl := asMap(declAny)
		if decl["name"] != wantNames[i] || decl["description"] == "" || decl["parameters"] == nil {
			return fmt.Errorf("declaration[%d] = %v", i, decl)
		}
	}
	if err := p.write(map[string]any{"setupComplete": map[string]any{}}); err != nil {
		return err
	}

	// Server content events.
	if err := p.write(map[string]any{
		"serverContent": map[string]any{
			"inputTranscription":  map[string]any{"text": "user hi"},
			"outputTranscription": map[string]any{"text": "model hi"},
			"modelTurn": map[string]any{"parts": []map[string]any{
				{"text": "part hi"},
				{"inlineData": map[string]any{"mimeType": "audio/pcm", "data": "AAAA"}},
			}},
			"interrupted": true,
		},
	}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"toolCall": map[string]any{"functionCalls": []map[string]any{{
			"id": "call-1", "name": realtimelink.ToolRunTask, "args": map[string]any{"objective": "do it"},
		}}},
	}); err != nil {
		return err
	}

	// Tool response.
	msg, err = p.read()
	if err != nil {
		return err
	}
	responses := asSlice(asMap(msg["toolResponse"])["functionResponses"])
	if len(responses) != 1 {
		return fmt.Errorf("functionResponses = %v", msg["toolResponse"])
	}
	resp := asMap(responses[0])
	if resp["id"] != "call-1" || resp["name"] != realtimelink.ToolRunTask {
		return fmt.Errorf("tool response = %v", resp)
	}
	if asMap(resp["response"])["status"] != "accepted" {
		return fmt.Errorf("tool response payload = %v", resp["response"])
	}

	// User text.
	msg, err = p.read()
	if err != nil {
		return err
	}
	if asMap(msg["realtimeInput"])["text"] != "hi gemini" {
		return fmt.Errorf("realtimeInput text = %v", msg)
	}

	// JPEG frame.
	msg, err = p.read()
	if err != nil {
		return err
	}
	video := asMap(asMap(msg["realtimeInput"])["video"])
	if video["mimeType"] != "image/jpeg" {
		return fmt.Errorf("video mimeType = %v", video["mimeType"])
	}
	decoded, err := base64.StdEncoding.DecodeString(video["data"].(string))
	if err != nil {
		return err
	}
	if string(decoded) != string([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0xff, 0xd9}) {
		return fmt.Errorf("video bytes = %x", decoded)
	}

	// Cancel.
	msg, err = p.read()
	if err != nil {
		return err
	}
	if asMap(msg["clientContent"])["turnComplete"] != true {
		return fmt.Errorf("clientContent = %v", msg)
	}

	// Cancellation + usage + goaway + error, then close.
	if err := p.write(map[string]any{"toolCallCancellation": map[string]any{"ids": []string{"call-1"}}}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"usageMetadata": map[string]any{"promptTokenCount": 12, "responseTokenCount": 7, "totalTokenCount": 19},
	}); err != nil {
		return err
	}
	if err := p.write(map[string]any{"goAway": map[string]any{"timeLeft": "10s"}}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"error": map[string]any{"code": 429, "status": "RESOURCE_EXHAUSTED", "message": "quota"},
	}); err != nil {
		return err
	}
	return nil
}

func TestGeminiOpenErrorsDoNotLeakSecret(t *testing.T) {
	provider := &gemini.Provider{HandshakeTimeout: 2 * time.Second}

	_, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{})
	assertCode(t, err, "realtime/gemini_credential_missing")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Audio: realtimelink.RealtimeAudioConfig{Enabled: true},
	})
	assertCode(t, err, "realtime/audio_unavailable")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Endpoint: "http://not-ws",
	})
	assertCode(t, err, "realtime/gemini_invalid_endpoint")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Endpoint: "ws://127.0.0.1:1/ws",
		Video: realtimelink.RealtimeVideoConfig{Codec: realtimelink.VideoCodecH264AnnexB},
	})
	assertCode(t, err, "realtime/gemini_unsupported_video_codec")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Endpoint: "ws://127.0.0.1:1/ws",
	})
	if err == nil {
		t.Fatal("expected dial error")
	}
	if strings.Contains(err.Error(), testSecret) {
		t.Fatalf("dial error leaked secret: %v", err)
	}
}

func TestGeminiAudioProtocol(t *testing.T) {
	errCh := make(chan error, 1)
	defer func() {
		select {
		case err := <-errCh:
			if err != nil {
				t.Errorf("server script error: %v", err)
			}
		default:
		}
	}()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			errCh <- err
			return
		}
		errCh <- runGeminiAudioScript(r.Context(), conn)
	}))
	defer srv.Close()

	provider := &gemini.Provider{
		Endpoint:         "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws",
		HandshakeTimeout: 2 * time.Second,
		CloseWait:        2 * time.Second,
		EnableAudio:      true,
	}
	caps := provider.Capabilities()
	if caps.Status != realtimelink.StatusDegraded || caps.Reason != "audio_pipeline_not_implemented" ||
		!caps.AudioInput || !caps.AudioOutput {
		t.Fatalf("capabilities = %+v", caps)
	}
	session, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret),
		Audio:      realtimelink.RealtimeAudioConfig{Enabled: true},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = session.Close("test_cleanup") })
	events := session.Events()
	waitEvent(t, events, "session ready", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventSessionReady
	})
	if err := session.(realtimelink.AudioFrameSender).SendAudioFrame(realtimelink.RealtimeAudioFrame{
		Data: []byte{0x01, 0x02, 0x03, 0x04}, SampleRateHz: 16000, Channels: 1, Format: realtimelink.AudioFormatPCM16,
	}); err != nil {
		t.Fatalf("SendAudioFrame: %v", err)
	}
	chunks := session.(realtimelink.AudioChunkSource).AudioChunks()
	select {
	case chunk := <-chunks:
		if chunk.SampleRateHz != 24000 || string(chunk.Data) != string([]byte{0x0a, 0x0b}) {
			t.Fatalf("audio chunk = %+v", chunk)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for audio chunk")
	}
	stops := session.(realtimelink.AudioStopSource).AudioStops()
	select {
	case stop := <-stops:
		if stop.Reason != "interrupted" {
			t.Fatalf("audio stop = %+v", stop)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for audio stop")
	}
	if err := session.Close("test_done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitEvent(t, events, "session closed", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventSessionClosed
	})
	if err := <-errCh; err != nil {
		t.Fatalf("server script: %v", err)
	}
}

func runGeminiAudioScript(parent context.Context, conn *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "script_done")
	p := &wsPeer{conn: conn, ctx: ctx}

	msg, err := p.read()
	if err != nil {
		return err
	}
	setup := asMap(msg["setup"])
	gen := asMap(setup["generationConfig"])
	modalities := asSlice(gen["responseModalities"])
	if len(modalities) != 1 || modalities[0] != "AUDIO" {
		return fmt.Errorf("responseModalities = %v", gen["responseModalities"])
	}
	if asMap(setup["outputAudioTranscription"]) == nil || asMap(setup["inputAudioTranscription"]) == nil {
		return fmt.Errorf("missing audio transcription config: %v", setup)
	}
	if err := p.write(map[string]any{"setupComplete": map[string]any{}}); err != nil {
		return err
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	audio := asMap(asMap(msg["realtimeInput"])["audio"])
	if audio["mimeType"] != "audio/pcm;rate=16000" {
		return fmt.Errorf("audio mimeType = %v", audio["mimeType"])
	}
	decoded, err := base64.StdEncoding.DecodeString(audio["data"].(string))
	if err != nil || string(decoded) != string([]byte{0x01, 0x02, 0x03, 0x04}) {
		return fmt.Errorf("audio data = %x err=%v", decoded, err)
	}
	if err := p.write(map[string]any{
		"serverContent": map[string]any{
			"modelTurn": map[string]any{"parts": []map[string]any{{
				"inlineData": map[string]any{"mimeType": "audio/pcm;rate=24000", "data": base64.StdEncoding.EncodeToString([]byte{0x0a, 0x0b})},
			}}},
			"interrupted": true,
		},
	}); err != nil {
		return err
	}
	// Wait for client Close to close the connection; the server just reads.
	_, _, _ = conn.Read(ctx)
	return nil
}

func TestGeminiSetupRejected(t *testing.T) {
	errCh := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		p := &wsPeer{conn: conn, ctx: ctx}
		if _, err := p.read(); err != nil {
			errCh <- err
			return
		}
		errCh <- p.write(map[string]any{
			"error": map[string]any{"code": 403, "status": "PERMISSION_DENIED", "message": "bad key"},
		})
	}))
	defer srv.Close()
	provider := &gemini.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", HandshakeTimeout: 2 * time.Second}
	_, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret),
	})
	assertCode(t, err, "realtime/gemini_permission_denied")
	if err := <-errCh; err != nil {
		t.Fatalf("server: %v", err)
	}
}
