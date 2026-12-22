package mosslive_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink/mosslive"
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

func (p *wsPeer) readBinary() ([]byte, error) {
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	typ, data, err := p.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if typ != websocket.MessageBinary {
		return nil, fmt.Errorf("expected binary message, got %v", typ)
	}
	return data, nil
}

func (p *wsPeer) writeBinary(data []byte) error {
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	return p.conn.Write(ctx, websocket.MessageBinary, data)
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

func TestMossLiveHandshakeToolsVideoAndClose(t *testing.T) {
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
	var serverURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("model") != "moss-live-1.1" {
			scriptErr <- fmt.Errorf("model query = %q", r.URL.Query().Get("model"))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+testSecret {
			scriptErr <- fmt.Errorf("authorization header mismatch")
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			scriptErr <- err
			return
		}
		scriptErr <- runMossScript(r.Context(), conn)
	}))
	defer srv.Close()
	serverURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime"

	provider := &mosslive.Provider{Endpoint: serverURL, HandshakeTimeout: 3 * time.Second, CloseWait: 2 * time.Second}
	caps := provider.Capabilities()
	if caps.Status != realtimelink.StatusDegraded || caps.Reason != "audio_unavailable" ||
		!caps.VideoInput || caps.AudioInput || caps.AudioOutput || !caps.Tools || caps.MaxSessionMinutes != 60 {
		t.Fatalf("capabilities = %+v", caps)
	}

	session, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Model:        "moss-live-1.1",
		Credential:   agentbackend.Secret(testSecret),
		Instructions: "You are Skydive.",
		Tools:        realtimelink.DefaultTools(),
		Video: realtimelink.RealtimeVideoConfig{
			Source:    realtimelink.SourceScreen,
			Codec:     realtimelink.VideoCodecH264AnnexB,
			MaxFps:    2,
			MaxWidth:  1280,
			MaxHeight: 720,
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = session.Close("test_cleanup") })
	if _, ok := session.(realtimelink.VideoFrameSender); !ok {
		t.Fatal("session does not implement VideoFrameSender")
	}
	if _, ok := session.(realtimelink.TaskResultDeliverer); !ok {
		t.Fatal("session does not implement TaskResultDeliverer")
	}
	if _, ok := session.(realtimelink.VideoStreamController); !ok {
		t.Fatal("session does not implement VideoStreamController")
	}

	events := session.Events()
	toolEv := waitEvent(t, events, "tool call", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventToolCall
	})
	if toolEv.CallID != "call-1" || toolEv.Name != realtimelink.ToolRunTask ||
		toolEv.Mode != realtimelink.ToolModeAsyncEffect || toolEv.ReadOnly {
		t.Fatalf("tool event = %+v", toolEv)
	}
	if string(toolEv.Args) != `{"objective":"open settings"}` {
		t.Fatalf("tool args = %s", toolEv.Args)
	}

	// Duplicate call_id in response.done must not produce a second event.
	waitEvent(t, events, "transcript marker", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventAssistantText && ev.Text == "marker"
	})
	select {
	case ev := <-events:
		t.Fatalf("unexpected event after duplicate response.done: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	if err := session.SendToolResult("call-1", realtimelink.RealtimeToolResult{CallID: "call-1", Output: `{"status":"accepted"}`}); err != nil {
		t.Fatalf("SendToolResult: %v", err)
	}
	waitEvent(t, events, "tool continuation marker", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventAssistantText && ev.Text == "tool-continued"
	})
	if err := session.SendUserText("hello screen"); err != nil {
		t.Fatalf("SendUserText: %v", err)
	}
	if err := session.CancelResponse("barge_in"); err != nil {
		t.Fatalf("CancelResponse: %v", err)
	}

	interrupted := waitEvent(t, events, "interrupted", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventResponseInterrupted
	})
	if interrupted.Text != "interrupted text" {
		t.Fatalf("interrupted text = %q", interrupted.Text)
	}

	frameSender := session.(realtimelink.VideoFrameSender)
	// First frame must be a keyframe after video.state enabled.
	assertCode(t, frameSender.SendVideoFrame(realtimelink.RealtimeVideoFrame{
		Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecH264AnnexB,
		Data: []byte{0x00, 0x00, 0x00, 0x01, 0x65}, KeyFrame: false, CaptureSamples: 16000,
	}), "realtime/moss_keyframe_required")
	if err := frameSender.SendVideoFrame(realtimelink.RealtimeVideoFrame{
		Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecH264AnnexB,
		Data: []byte{0x00, 0x00, 0x00, 0x01, 0x65}, KeyFrame: true, CaptureSamples: 16000,
	}); err != nil {
		t.Fatalf("SendVideoFrame keyframe: %v", err)
	}
	if err := frameSender.SendVideoFrame(realtimelink.RealtimeVideoFrame{
		Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecH264AnnexB,
		Data: []byte{0x00, 0x00, 0x00, 0x01, 0x41}, KeyFrame: false, CaptureSamples: 24000,
	}); err != nil {
		t.Fatalf("SendVideoFrame delta: %v", err)
	}

	controller := session.(realtimelink.VideoStreamController)
	if err := controller.SetVideoEnabled(false); err != nil {
		t.Fatalf("SetVideoEnabled(false): %v", err)
	}
	assertCode(t, frameSender.SendVideoFrame(realtimelink.RealtimeVideoFrame{
		Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecH264AnnexB,
		Data: []byte{0x00, 0x00, 0x00, 0x01, 0x65}, KeyFrame: true,
	}), "realtime/moss_video_disabled")

	deliverer := session.(realtimelink.TaskResultDeliverer)
	if err := deliverer.DeliverTaskResult("task-7", realtimelink.TaskResult{
		Status:      realtimelink.TaskStatusCompleted,
		FinalAnswer: strings.Repeat("answer ", 500),
	}); err != nil {
		t.Fatalf("DeliverTaskResult: %v", err)
	}

	errEv := waitEvent(t, events, "server error", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventError
	})
	if errEv.ErrorCode != "realtime/moss_invalid_public_request" {
		t.Fatalf("error code = %q", errEv.ErrorCode)
	}

	usageEv := waitEvent(t, events, "usage", func(ev realtimelink.RealtimeEvent) bool {
		return ev.Kind == realtimelink.EventUsage
	})
	if usageEv.Usage == nil || usageEv.Usage.TotalMs != 360000 || usageEv.Usage.AudioMs != 120000 ||
		usageEv.Usage.VideoMs != 180000 || usageEv.Usage.StandbyAudioMs != 60000 ||
		usageEv.Usage.StandbyVideoMs != 5000 || usageEv.Usage.WebSearchCount != 1 {
		t.Fatalf("usage = %+v", usageEv.Usage)
	}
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

func runMossScript(parent context.Context, conn *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "script_done")
	p := &wsPeer{conn: conn, ctx: ctx}

	// attach_session
	msg, err := p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "attach_session" {
		return fmt.Errorf("first action = %v", msg["action"])
	}
	if del := asMap(msg["delegation"]); del["type"] != "none" {
		return fmt.Errorf("delegation = %v", msg["delegation"])
	}
	if err := p.write(map[string]any{
		"action": "session_attached",
		"data":   map[string]any{"session_id": "sess_1", "memory_scope": "session", "delegation": "none"},
	}); err != nil {
		return err
	}

	// session.update
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "session.update" {
		return fmt.Errorf("second action = %v", msg["action"])
	}
	sessionCfg := asMap(msg["session"])
	if sessionCfg["instructions"] != "You are Skydive." {
		return fmt.Errorf("instructions = %v", sessionCfg["instructions"])
	}
	tools := asSlice(sessionCfg["tools"])
	if len(tools) != 3 {
		return fmt.Errorf("tools len = %d", len(tools))
	}
	wantNames := []string{realtimelink.ToolRunTask, realtimelink.ToolGetStatus, realtimelink.ToolStop}
	wantModes := []string{realtimelink.ToolModeAsyncEffect, realtimelink.ToolModeAsyncQuery, realtimelink.ToolModeSync}
	wantReadOnly := []bool{false, true, false}
	for i, toolAny := range tools {
		tool := asMap(toolAny)
		if tool["name"] != wantNames[i] || tool["execution_mode"] != wantModes[i] || tool["read_only"] != wantReadOnly[i] || tool["type"] != "function" {
			return fmt.Errorf("tool[%d] = %v", i, tool)
		}
	}
	if err := p.write(map[string]any{
		"action": "session.updated",
		"data":   map[string]any{"error": "", "tools": wantNames},
	}); err != nil {
		return err
	}

	// media.mode + media.configure
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "media.mode" || msg["binary_protocol"] != "tagged-v1" {
		return fmt.Errorf("media.mode = %v", msg)
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "media.configure" {
		return fmt.Errorf("media.configure = %v", msg)
	}
	stream := asMap(asMap(msg["video"])["stream"])
	codecs := asSlice(stream["codecs"])
	if len(codecs) != 1 || codecs[0] != "h264" || stream["fps"] != float64(2) || stream["max_long_side"] != float64(1280) {
		return fmt.Errorf("video stream = %v", stream)
	}
	if err := p.write(map[string]any{
		"action": "media.configured",
		"data": map[string]any{
			"error": "",
			"video": map[string]any{"stream": map[string]any{
				"codec": "h264", "fps": 2, "bitrate_kbps": 1200, "keyframe_interval_ms": 2000, "max_long_side": 1280,
			}},
		},
	}); err != nil {
		return err
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "video.state" || msg["source"] != "screen" || msg["enabled"] != true {
		return fmt.Errorf("video.state = %v", msg)
	}

	// Tool call + duplicate in response.done + transcript marker.
	if err := p.write(map[string]any{
		"action": "response.function_call_arguments.done",
		"data": map[string]any{
			"call_id": "call-1", "name": realtimelink.ToolRunTask,
			"arguments": `{"objective":"open settings"}`, "execution_mode": "async_effect",
		},
	}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"action": "response.done",
		"data": map[string]any{"response": map[string]any{"output": []map[string]any{{
			"type": "function_call", "call_id": "call-1", "name": realtimelink.ToolRunTask,
			"arguments": `{"objective":"open settings"}`,
		}}}},
	}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"action": "output.transcript.done",
		"data":   map[string]any{"text": "marker"},
	}); err != nil {
		return err
	}

	// Tool result -> conversation.item.create -> created -> response.create call_ids.
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "conversation.item.create" {
		return fmt.Errorf("tool result action = %v", msg["action"])
	}
	item := asMap(msg["item"])
	if item["type"] != "function_call_output" || item["call_id"] != "call-1" || item["output"] != `{"status":"accepted"}` {
		return fmt.Errorf("tool result item = %v", item)
	}
	if err := p.write(map[string]any{
		"action": "conversation.item.created",
		"data": map[string]any{"item": map[string]any{
			"id": "item_1", "type": "function_call_output", "call_id": "call-1",
		}},
	}); err != nil {
		return err
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "response.create" {
		return fmt.Errorf("tool continue action = %v", msg["action"])
	}
	callIDs := asSlice(asMap(msg["response"])["call_ids"])
	if len(callIDs) != 1 || callIDs[0] != "call-1" {
		return fmt.Errorf("tool continue response = %v", msg["response"])
	}
	if err := p.write(map[string]any{
		"action": "output.transcript.done",
		"data":   map[string]any{"text": "tool-continued"},
	}); err != nil {
		return err
	}

	// User text -> message + response.create instructions.
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "conversation.item.create" {
		return fmt.Errorf("user text action = %v", msg["action"])
	}
	item = asMap(msg["item"])
	if item["type"] != "message" || item["role"] != "user" || item["content"] != "hello screen" {
		return fmt.Errorf("user text item = %v", item)
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "response.create" || asMap(msg["response"])["instructions"] == "" {
		return fmt.Errorf("user text response.create = %v", msg)
	}

	// CancelResponse -> response.cancel.
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "response.cancel" {
		return fmt.Errorf("cancel action = %v", msg["action"])
	}
	if err := p.write(map[string]any{
		"action": "response.interrupted",
		"data":   map[string]any{"text": "interrupted text", "reason": "user"},
	}); err != nil {
		return err
	}

	// Video frames: keyframe then delta.
	first, err := p.readBinary()
	if err != nil {
		return err
	}
	if len(first) < 10 || first[0] != 0x06 || binary.LittleEndian.Uint64(first[1:9]) != 16000 || first[9] != 1 {
		return fmt.Errorf("first video packet header = %v", first[:min(10, len(first))])
	}
	if string(first[10:]) != string([]byte{0x00, 0x00, 0x00, 0x01, 0x65}) {
		return fmt.Errorf("first video payload = %x", first[10:])
	}
	second, err := p.readBinary()
	if err != nil {
		return err
	}
	if len(second) < 10 || second[0] != 0x06 || binary.LittleEndian.Uint64(second[1:9]) != 24000 || second[9] != 0 {
		return fmt.Errorf("second video packet header = %v", second[:min(10, len(second))])
	}

	// video.state disabled
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "video.state" || msg["source"] != "screen" || msg["enabled"] != false {
		return fmt.Errorf("disable video.state = %v", msg)
	}

	// commentary.append bounded to 2000 runes.
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "session.commentary.append" || msg["status"] != "completed" {
		return fmt.Errorf("commentary = %v", msg)
	}
	content, _ := msg["content"].(string)
	if !strings.HasPrefix(content, "[background task task-7 completed]") || utf8.RuneCountInString(content) > 2000 {
		return fmt.Errorf("commentary content len=%d prefix=%q", utf8.RuneCountInString(content), content[:min(60, len(content))])
	}

	if err := p.write(map[string]any{
		"action": "error",
		"data":   map[string]any{"error": map[string]any{"code": "invalid_public_request", "message": "bad"}},
	}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"action": "session.closed",
		"data": map[string]any{
			"session_id": "sess_1",
			"usage": map[string]any{
				"total_duration_ms": 360000, "audio_duration_ms": 120000, "video_duration_ms": 180000,
				"standby_audio_duration_ms": 60000, "standby_audio_and_video_duration_ms": 5000, "web_search_count": 1,
			},
		},
	}); err != nil {
		return err
	}
	return nil
}

func TestMossLiveOpenErrorsDoNotLeakSecret(t *testing.T) {
	provider := &mosslive.Provider{HandshakeTimeout: 2 * time.Second}

	_, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{})
	assertCode(t, err, "realtime/moss_credential_missing")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Audio: realtimelink.RealtimeAudioConfig{Enabled: true},
	})
	assertCode(t, err, "realtime/audio_unavailable")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Endpoint: "http://not-a-ws",
	})
	assertCode(t, err, "realtime/moss_invalid_endpoint")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Endpoint: "ws://127.0.0.1:1/realtime",
		Video: realtimelink.RealtimeVideoConfig{Codec: "vp8"},
	})
	assertCode(t, err, "realtime/moss_unsupported_video_codec")

	_, err = provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret), Endpoint: "ws://127.0.0.1:1/realtime",
	})
	if err == nil {
		t.Fatal("expected dial error")
	}
	if strings.Contains(err.Error(), testSecret) {
		t.Fatalf("dial error leaked secret: %v", err)
	}
}

func TestMossLiveCloseSendsSessionCloseAndWaitsForReceipt(t *testing.T) {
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
		msg, err := p.read()
		if err != nil {
			errCh <- err
			return
		}
		if msg["action"] != "attach_session" {
			errCh <- fmt.Errorf("first action = %v", msg["action"])
			return
		}
		if err := p.write(map[string]any{
			"action": "session_attached",
			"data":   map[string]any{"session_id": "sess_close", "memory_scope": "session", "delegation": "none"},
		}); err != nil {
			errCh <- err
			return
		}
		msg, err = p.read()
		if err != nil {
			errCh <- err
			return
		}
		if msg["action"] != "session.close" {
			errCh <- fmt.Errorf("expected session.close, got %v", msg["action"])
			return
		}
		errCh <- p.write(map[string]any{
			"action": "session.closed",
			"data": map[string]any{
				"session_id": "sess_close",
				"usage":      map[string]any{"total_duration_ms": 1234, "audio_duration_ms": 1000},
			},
		})
	}))
	defer srv.Close()
	provider := &mosslive.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime", HandshakeTimeout: 2 * time.Second, CloseWait: 2 * time.Second}
	session, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := session.Close("normal_close"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	var sawUsage bool
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case ev, ok := <-session.Events():
			if !ok {
				if !sawUsage {
					t.Fatal("did not observe usage receipt before events closed")
				}
				if err := <-errCh; err != nil {
					t.Fatalf("server: %v", err)
				}
				return
			}
			if ev.Kind == realtimelink.EventUsage && ev.Usage != nil && ev.Usage.TotalMs == 1234 {
				sawUsage = true
			}
		case <-timeout.C:
			t.Fatal("timed out draining events")
		}
	}
}

type fakeOperator struct {
	mu        sync.Mutex
	submitted []string
	results   chan realtimelink.TaskResult
}

func newFakeOperator() *fakeOperator {
	return &fakeOperator{results: make(chan realtimelink.TaskResult, 4)}
}
func (o *fakeOperator) SubmitTask(ctx context.Context, objective string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.submitted = append(o.submitted, objective)
	return nil
}
func (o *fakeOperator) CancelTask(ctx context.Context) error { return nil }
func (o *fakeOperator) Status() realtimelink.TaskStatus {
	return realtimelink.TaskStatus{State: "running", TurnStatus: "running"}
}
func (o *fakeOperator) Results() <-chan realtimelink.TaskResult { return o.results }
func (o *fakeOperator) submittedCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.submitted)
}

func TestMossLiveWithBridgeEndToEnd(t *testing.T) {
	scriptErr := make(chan error, 1)
	toolContinued := make(chan struct{})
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
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			scriptErr <- err
			return
		}
		scriptErr <- runBridgeScript(r.Context(), conn, toolContinued)
	}))
	defer srv.Close()
	provider := &mosslive.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime", HandshakeTimeout: 3 * time.Second, CloseWait: 2 * time.Second}
	operator := newFakeOperator()
	bridge, err := realtimelink.NewBridge(realtimelink.BridgeConfig{
		Provider: provider,
		Operator: operator,
		Session: realtimelink.RealtimeSessionConfig{
			Model:      "moss-live-1.1",
			Credential: agentbackend.Secret(testSecret),
		},
	})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if err := bridge.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-toolContinued:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tool continuation")
	}
	operator.results <- realtimelink.TaskResult{Status: realtimelink.TaskStatusCompleted, FinalAnswer: "notepad opened"}
	deadline := time.Now().Add(3 * time.Second)
	for bridge.Status().State != "closed" {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for bridge closed, status=%+v", bridge.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := bridge.Close(context.Background(), "test_done"); err != nil {
		t.Fatalf("bridge.Close: %v", err)
	}
	if err := <-scriptErr; err != nil {
		t.Fatalf("server script: %v", err)
	}
}

func runBridgeScript(parent context.Context, conn *websocket.Conn, toolContinued chan<- struct{}) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "script_done")
	p := &wsPeer{conn: conn, ctx: ctx}
	msg, err := p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "attach_session" {
		return fmt.Errorf("attach action = %v", msg["action"])
	}
	if err := p.write(map[string]any{
		"action": "session_attached",
		"data":   map[string]any{"session_id": "sess_bridge", "memory_scope": "session", "delegation": "none"},
	}); err != nil {
		return err
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "session.update" {
		return fmt.Errorf("session.update action = %v", msg["action"])
	}
	if err := p.write(map[string]any{
		"action": "session.updated",
		"data":   map[string]any{"error": "", "tools": []string{realtimelink.ToolRunTask, realtimelink.ToolGetStatus, realtimelink.ToolStop}},
	}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"action": "response.function_call_arguments.done",
		"data": map[string]any{
			"call_id": "bridge-call-1", "name": realtimelink.ToolRunTask,
			"arguments": `{"objective":"open notepad"}`, "execution_mode": "async_effect",
		},
	}); err != nil {
		return err
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "conversation.item.create" {
		return fmt.Errorf("tool result action = %v", msg["action"])
	}
	item := asMap(msg["item"])
	output, _ := item["output"].(string)
	if item["type"] != "function_call_output" || item["call_id"] != "bridge-call-1" ||
		!strings.Contains(output, `"status":"accepted"`) || !strings.Contains(output, `"taskId":"task-1"`) {
		return fmt.Errorf("tool result item = %v", item)
	}
	if err := p.write(map[string]any{
		"action": "conversation.item.created",
		"data": map[string]any{"item": map[string]any{
			"id": "item_bridge_1", "type": "function_call_output", "call_id": "bridge-call-1",
		}},
	}); err != nil {
		return err
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "response.create" {
		return fmt.Errorf("continue action = %v", msg["action"])
	}
	close(toolContinued)
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "session.commentary.append" {
		return fmt.Errorf("commentary action = %v", msg["action"])
	}
	content, _ := msg["content"].(string)
	if !strings.Contains(content, "notepad opened") || msg["status"] != "completed" {
		return fmt.Errorf("commentary = %v", msg)
	}
	if err := p.write(map[string]any{
		"action": "session.closed",
		"data": map[string]any{
			"session_id": "sess_bridge",
			"usage":      map[string]any{"total_duration_ms": 2000, "video_duration_ms": 1500},
		},
	}); err != nil {
		return err
	}
	return nil
}

func TestMossLiveConfigureRejections(t *testing.T) {
	t.Run("session_update_rejected", func(t *testing.T) {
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
			if err := p.write(map[string]any{
				"action": "session_attached",
				"data":   map[string]any{"session_id": "sess_reject", "memory_scope": "session", "delegation": "none"},
			}); err != nil {
				errCh <- err
				return
			}
			if _, err := p.read(); err != nil {
				errCh <- err
				return
			}
			errCh <- p.write(map[string]any{
				"action": "session.updated",
				"data":   map[string]any{"error": "invalid_tools"},
			})
		}))
		defer srv.Close()
		provider := &mosslive.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime", HandshakeTimeout: 2 * time.Second}
		_, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
			Credential: agentbackend.Secret(testSecret),
			Tools:      realtimelink.DefaultTools(),
		})
		assertCode(t, err, "realtime/moss_session_update_rejected")
		if err := <-errCh; err != nil {
			t.Fatalf("server: %v", err)
		}
	})

	t.Run("media_negotiation_failed", func(t *testing.T) {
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
			if err := p.write(map[string]any{
				"action": "session_attached",
				"data":   map[string]any{"session_id": "sess_media", "memory_scope": "session", "delegation": "none"},
			}); err != nil {
				errCh <- err
				return
			}
			// No instructions/tools in this request, so session.update is skipped.
			for _, want := range []string{"media.mode", "media.configure"} {
				msg, err := p.read()
				if err != nil {
					errCh <- err
					return
				}
				if msg["action"] != want {
					errCh <- fmt.Errorf("expected %s, got %v", want, msg["action"])
					return
				}
			}
			errCh <- p.write(map[string]any{
				"action": "media.configured",
				"data":   map[string]any{"error": "", "video": map[string]any{"stream": map[string]any{}}},
			})
		}))
		defer srv.Close()
		provider := &mosslive.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime", HandshakeTimeout: 2 * time.Second}
		_, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
			Credential: agentbackend.Secret(testSecret),
			Video:      realtimelink.RealtimeVideoConfig{Source: realtimelink.SourceScreen, Codec: realtimelink.VideoCodecH264AnnexB},
		})
		assertCode(t, err, "realtime/moss_video_negotiation_failed")
		if err := <-errCh; err != nil {
			t.Fatalf("server: %v", err)
		}
	})
}

func TestMossLiveAudioProtocol(t *testing.T) {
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
		errCh <- runMossAudioScript(r.Context(), conn)
	}))
	defer srv.Close()

	provider := &mosslive.Provider{
		Endpoint:         "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime",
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

	sender, ok := session.(realtimelink.AudioFrameSender)
	if !ok {
		t.Fatal("session does not implement AudioFrameSender")
	}
	if err := sender.SendAudioFrame(realtimelink.RealtimeAudioFrame{
		Data:         []byte{0x01, 0x02, 0x03, 0x04},
		SampleRateHz: realtimelink.AudioSampleRateInput16K,
		Channels:     1,
		Format:       realtimelink.AudioFormatPCM16,
	}); err != nil {
		t.Fatalf("SendAudioFrame: %v", err)
	}
	chunks := session.(realtimelink.AudioChunkSource).AudioChunks()
	select {
	case chunk := <-chunks:
		if chunk.RunID != "run_1" || chunk.TurnID != "turn_1" || chunk.ChunkID != "chunk_1" ||
			chunk.SampleRateHz != realtimelink.AudioSampleRateOutput48K || string(chunk.Data) != string([]byte{0x09, 0x08, 0x07}) {
			t.Fatalf("audio chunk = %+v", chunk)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for audio chunk")
	}
	stops := session.(realtimelink.AudioStopSource).AudioStops()
	select {
	case stop := <-stops:
		if stop.RunID != "run_1" || stop.TurnID != "turn_1" || stop.Reason != "audio_stop" {
			t.Fatalf("audio stop = %+v", stop)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for audio stop")
	}
	reporter := session.(realtimelink.AudioPlaybackReporter)
	if err := reporter.ReportPlaybackChunk("run_1", "turn_1", "chunk_1"); err != nil {
		t.Fatalf("ReportPlaybackChunk: %v", err)
	}
	if err := reporter.ReportPlaybackCompleted("run_1", "turn_1"); err != nil {
		t.Fatalf("ReportPlaybackCompleted: %v", err)
	}
	if err := reporter.ReportPlaybackStopped("run_1", "turn_1", 250); err != nil {
		t.Fatalf("ReportPlaybackStopped: %v", err)
	}
	if err := session.Close("test_done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("server script: %v", err)
	}
}

func runMossAudioScript(parent context.Context, conn *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "script_done")
	p := &wsPeer{conn: conn, ctx: ctx}

	if _, err := p.read(); err != nil { // attach_session
		return err
	}
	if err := p.write(map[string]any{
		"action": "session_attached",
		"data":   map[string]any{"session_id": "sess_audio", "memory_scope": "session", "delegation": "none"},
	}); err != nil {
		return err
	}
	msg, err := p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "media.mode" || msg["binary_protocol"] != "tagged-v1" {
		return fmt.Errorf("media.mode = %v", msg)
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "mic_state" || msg["enabled"] != true {
		return fmt.Errorf("mic_state = %v", msg)
	}
	audioPacket, err := p.readBinary()
	if err != nil {
		return err
	}
	if len(audioPacket) != 5 || audioPacket[0] != 0x00 || string(audioPacket[1:]) != string([]byte{0x01, 0x02, 0x03, 0x04}) {
		return fmt.Errorf("audio packet = %x", audioPacket)
	}
	if err := p.write(map[string]any{
		"action": "response.audio.context",
		"data":   map[string]any{"run_id": "run_1", "turn_id": "turn_1", "chunk_id": "chunk_1", "duration_ms": 20},
	}); err != nil {
		return err
	}
	if err := p.writeBinary([]byte{0x09, 0x08, 0x07}); err != nil {
		return err
	}
	if err := p.write(map[string]any{
		"action": "response.audio.stop",
		"data":   map[string]any{"run_id": "run_1", "turn_id": "turn_1", "reason": "audio_stop"},
	}); err != nil {
		return err
	}
	for _, want := range []string{"playback.chunk.completed", "playback.completed", "playback.stopped"} {
		msg, err := p.read()
		if err != nil {
			return err
		}
		if msg["action"] != want {
			return fmt.Errorf("expected %s, got %v", want, msg["action"])
		}
		if want == "playback.chunk.completed" && msg["chunk_id"] != "chunk_1" {
			return fmt.Errorf("playback chunk = %v", msg)
		}
		if want == "playback.stopped" && msg["played_audio_ms"] != float64(250) {
			return fmt.Errorf("playback stopped = %v", msg)
		}
	}
	msg, err = p.read()
	if err != nil {
		return err
	}
	if msg["action"] != "session.close" {
		return fmt.Errorf("expected session.close, got %v", msg["action"])
	}
	return p.write(map[string]any{
		"action": "session.closed",
		"data":   map[string]any{"session_id": "sess_audio", "usage": map[string]any{"total_duration_ms": 500}},
	})
}

func TestMossLiveHandshakeRejection(t *testing.T) {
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
			"action": "error",
			"data":   map[string]any{"error": map[string]any{"code": "invalid_public_request", "message": "bad"}},
		})
	}))
	defer srv.Close()
	provider := &mosslive.Provider{Endpoint: "ws" + strings.TrimPrefix(srv.URL, "http") + "/realtime", HandshakeTimeout: 2 * time.Second}
	_, err := provider.Open(context.Background(), realtimelink.RealtimeSessionConfig{
		Credential: agentbackend.Secret(testSecret),
	})
	assertCode(t, err, "realtime/moss_invalid_public_request")
	if err := <-errCh; err != nil {
		t.Fatalf("server: %v", err)
	}
}
