package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
)

const (
	maxUserTextRunes   = 16000
	maxTrackedCallIDs  = 256
	maxAudioFrameBytes = 64 << 10
)

type session struct {
	conn        *websocket.Conn
	ctx         context.Context
	cancel      context.CancelFunc
	events      chan realtimelink.RealtimeEvent
	audioChunks chan realtimelink.RealtimeAudioChunk
	audioStops  chan realtimelink.RealtimeAudioStop
	done        chan struct{}
	eventsOnce  sync.Once
	audioOnce   sync.Once
	connOnce    sync.Once
	closedOnce  sync.Once
	writeMu     sync.Mutex

	mu           sync.Mutex
	closing      bool
	closed       bool
	video        *videoPlan
	videoEnabled bool
	audioEnabled bool
	closeWait    time.Duration
	pendingCalls map[string]string
	pendingOrder []string
	toolSpecs    map[string]realtimelink.RealtimeToolSpec
}

var (
	_ realtimelink.RealtimeSession       = (*session)(nil)
	_ realtimelink.VideoFrameSender      = (*session)(nil)
	_ realtimelink.VideoStreamController = (*session)(nil)
	_ realtimelink.AudioFrameSender      = (*session)(nil)
	_ realtimelink.AudioChunkSource      = (*session)(nil)
	_ realtimelink.AudioStopSource       = (*session)(nil)
)

func (s *session) Events() <-chan realtimelink.RealtimeEvent { return s.events }

func (s *session) SendUserText(text string) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return &realtimelink.Error{Code: "realtime/gemini_invalid_text"}
	}
	if utf8.RuneCountInString(text) > maxUserTextRunes {
		return &realtimelink.Error{Code: "realtime/gemini_text_too_long"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"realtimeInput": map[string]any{"text": text},
	}); err != nil {
		return wrapWriteError("realtime/gemini_send_text_failed", err)
	}
	return nil
}

func (s *session) SendToolResult(callID string, result realtimelink.RealtimeToolResult) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	callID = strings.TrimSpace(callID)
	if callID == "" {
		return &realtimelink.Error{Code: "realtime/gemini_invalid_call_id"}
	}
	s.mu.Lock()
	name, ok := s.pendingCalls[callID]
	s.mu.Unlock()
	if !ok || name == "" {
		return &realtimelink.Error{Code: "realtime/gemini_unknown_call_id"}
	}
	var parsed any
	if err := json.Unmarshal([]byte(result.Output), &parsed); err != nil {
		parsed = map[string]any{"output": result.Output}
	}
	response, ok := parsed.(map[string]any)
	if !ok {
		response = map[string]any{"output": parsed}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"toolResponse": map[string]any{
			"functionResponses": []map[string]any{
				{
					"id":       callID,
					"name":     name,
					"response": response,
				},
			},
		},
	}); err != nil {
		return wrapWriteError("realtime/gemini_send_tool_result_failed", err)
	}
	return nil
}

// CancelResponse asks the server to finish/interrupt the current turn. On
// BidiGenerateContent, clientContent.turnComplete=true unconditionally
// interrupts generation.
func (s *session) CancelResponse(reason string) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"clientContent": map[string]any{"turnComplete": true},
	}); err != nil {
		return wrapWriteError("realtime/gemini_cancel_failed", err)
	}
	return nil
}

// SendAudioFrame uploads one 16 kHz mono PCM16 S16LE audio frame via
// realtimeInput.audio.
func (s *session) SendAudioFrame(frame realtimelink.RealtimeAudioFrame) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	s.mu.Lock()
	enabled := s.audioEnabled
	s.mu.Unlock()
	if !enabled {
		return &realtimelink.Error{Code: "realtime/gemini_audio_disabled"}
	}
	format := strings.ToLower(strings.TrimSpace(frame.Format))
	if format == "" {
		format = realtimelink.AudioFormatPCM16
	}
	if format != realtimelink.AudioFormatPCM16 {
		return &realtimelink.Error{Code: "realtime/gemini_unsupported_audio_format"}
	}
	if frame.SampleRateHz != 0 && frame.SampleRateHz != realtimelink.AudioSampleRateInput16K {
		return &realtimelink.Error{Code: "realtime/gemini_unsupported_audio_rate"}
	}
	if frame.Channels != 0 && frame.Channels != 1 {
		return &realtimelink.Error{Code: "realtime/gemini_unsupported_audio_channels"}
	}
	if len(frame.Data) == 0 {
		return &realtimelink.Error{Code: "realtime/gemini_invalid_audio_frame"}
	}
	if len(frame.Data) > maxAudioFrameBytes {
		return &realtimelink.Error{Code: "realtime/gemini_audio_frame_too_large"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"realtimeInput": map[string]any{
			"audio": map[string]any{
				"data":     base64.StdEncoding.EncodeToString(frame.Data),
				"mimeType": "audio/pcm;rate=16000",
			},
		},
	}); err != nil {
		return wrapWriteError("realtime/gemini_send_audio_failed", err)
	}
	return nil
}

func (s *session) AudioChunks() <-chan realtimelink.RealtimeAudioChunk { return s.audioChunks }

func (s *session) AudioStops() <-chan realtimelink.RealtimeAudioStop { return s.audioStops }

func (s *session) SetVideoEnabled(enabled bool) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	s.mu.Lock()
	configured := s.video != nil
	s.mu.Unlock()
	if !configured && enabled {
		return &realtimelink.Error{Code: "realtime/gemini_video_not_configured"}
	}
	s.mu.Lock()
	s.videoEnabled = enabled
	s.mu.Unlock()
	return nil
}

func (s *session) SendVideoFrame(frame realtimelink.RealtimeVideoFrame) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	codec := strings.ToLower(strings.TrimSpace(frame.Codec))
	if codec == "" {
		codec = realtimelink.VideoCodecJPEG
	}
	if codec != realtimelink.VideoCodecJPEG && codec != "image/jpeg" {
		return &realtimelink.Error{Code: "realtime/gemini_unsupported_video_codec"}
	}
	if len(frame.Data) == 0 {
		return &realtimelink.Error{Code: "realtime/gemini_invalid_video_frame"}
	}
	if len(frame.Data) > maxVideoFrameBytes {
		return &realtimelink.Error{Code: "realtime/gemini_video_frame_too_large"}
	}
	source := strings.ToLower(strings.TrimSpace(frame.Source))
	if source == "" {
		source = realtimelink.SourceScreen
	}
	s.mu.Lock()
	configured := s.video != nil
	enabled := s.videoEnabled
	expectedSource := ""
	if s.video != nil {
		expectedSource = s.video.source
	}
	s.mu.Unlock()
	if !configured {
		return &realtimelink.Error{Code: "realtime/gemini_video_not_configured"}
	}
	if !enabled {
		return &realtimelink.Error{Code: "realtime/gemini_video_disabled"}
	}
	if source != realtimelink.SourceScreen && source != realtimelink.SourceCamera {
		return &realtimelink.Error{Code: "realtime/gemini_invalid_video_source"}
	}
	if expectedSource != "" && expectedSource != source {
		return &realtimelink.Error{Code: "realtime/gemini_video_source_mismatch"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"realtimeInput": map[string]any{
			"video": map[string]any{
				"data":     base64.StdEncoding.EncodeToString(frame.Data),
				"mimeType": "image/jpeg",
			},
		},
	}); err != nil {
		return wrapWriteError("realtime/gemini_send_video_failed", err)
	}
	return nil
}

func (s *session) Close(reason string) error {
	s.mu.Lock()
	if s.closing {
		wait := s.closeWait
		s.mu.Unlock()
		if wait <= 0 {
			wait = DefaultCloseWait
		}
		select {
		case <-s.done:
		case <-time.After(wait):
		}
		return nil
	}
	s.closing = true
	wait := s.closeWait
	if wait <= 0 {
		wait = DefaultCloseWait
	}
	s.mu.Unlock()

	s.closeConn(websocket.StatusNormalClosure, sanitizeReason(reason))
	select {
	case <-s.done:
	case <-time.After(wait):
	}
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

func (s *session) readLoop() {
	defer func() {
		s.emitClosed()
		s.eventsOnce.Do(func() { close(s.events) })
		s.audioOnce.Do(func() {
			close(s.audioChunks)
			close(s.audioStops)
		})
		s.closeConn(websocket.StatusNormalClosure, "")
		close(s.done)
	}()
	for {
		typ, raw, err := s.conn.Read(s.ctx)
		if err != nil {
			if !s.isClosing() {
				s.recordError("realtime/gemini_connection_closed")
			}
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		s.handleMessage(raw)
	}
}

type serverError struct {
	Code    int    `json:"code"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

func (s *session) handleMessage(raw []byte) {
	var msg struct {
		SetupComplete json.RawMessage `json:"setupComplete"`
		ServerContent *struct {
			ModelTurn *struct {
				Parts []struct {
					Text       string `json:"text"`
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"modelTurn"`
			InputTranscription *struct {
				Text string `json:"text"`
			} `json:"inputTranscription"`
			OutputTranscription *struct {
				Text string `json:"text"`
			} `json:"outputTranscription"`
			Interrupted  bool `json:"interrupted"`
			TurnComplete bool `json:"turnComplete"`
		} `json:"serverContent"`
		ToolCall *struct {
			FunctionCalls []struct {
				ID   string          `json:"id"`
				Name string          `json:"name"`
				Args json.RawMessage `json:"args"`
			} `json:"functionCalls"`
		} `json:"toolCall"`
		ToolCallCancellation *struct {
			IDs []string `json:"ids"`
		} `json:"toolCallCancellation"`
		UsageMetadata *struct {
			PromptTokenCount   int64 `json:"promptTokenCount"`
			ResponseTokenCount int64 `json:"responseTokenCount"`
			TotalTokenCount    int64 `json:"totalTokenCount"`
		} `json:"usageMetadata"`
		GoAway *json.RawMessage `json:"goAway"`
		Error  *serverError     `json:"error"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		s.recordError("realtime/gemini_invalid_message")
		return
	}
	if len(msg.SetupComplete) > 0 && string(msg.SetupComplete) != "null" {
		s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventSessionReady})
	}
	if msg.Error != nil {
		s.recordError("realtime/gemini_" + sanitizeToken(msg.Error.Status, 64, "error"))
	}
	if msg.GoAway != nil {
		s.recordError("realtime/gemini_goaway")
	}
	if msg.UsageMetadata != nil {
		s.emit(realtimelink.RealtimeEvent{
			Kind: realtimelink.EventUsage,
			Usage: &realtimelink.RealtimeUsage{
				InputTokens:  nonNegative(msg.UsageMetadata.PromptTokenCount),
				OutputTokens: nonNegative(msg.UsageMetadata.ResponseTokenCount),
			},
		})
	}
	if sc := msg.ServerContent; sc != nil {
		if sc.InputTranscription != nil && strings.TrimSpace(sc.InputTranscription.Text) != "" {
			s.emit(realtimelink.RealtimeEvent{
				Kind: realtimelink.EventUserTranscript,
				Text: boundText(sc.InputTranscription.Text, maxEventTextRunes),
			})
		}
		if sc.OutputTranscription != nil && strings.TrimSpace(sc.OutputTranscription.Text) != "" {
			s.emit(realtimelink.RealtimeEvent{
				Kind: realtimelink.EventAssistantText,
				Text: boundText(sc.OutputTranscription.Text, maxEventTextRunes),
			})
		}
		if sc.ModelTurn != nil {
			for _, part := range sc.ModelTurn.Parts {
				if part.InlineData != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(part.InlineData.MimeType)), "audio/") {
					if data, err := base64.StdEncoding.DecodeString(part.InlineData.Data); err == nil && len(data) > 0 {
						select {
						case s.audioChunks <- realtimelink.RealtimeAudioChunk{
							SampleRateHz: audioSampleRateFromMime(part.InlineData.MimeType),
							Channels:     1,
							Format:       realtimelink.AudioFormatPCM16,
							Data:         data,
						}:
						default:
						}
					}
					continue
				}
				if strings.TrimSpace(part.Text) != "" {
					s.emit(realtimelink.RealtimeEvent{
						Kind: realtimelink.EventAssistantText,
						Text: boundText(part.Text, maxEventTextRunes),
					})
				}
			}
		}
		if sc.Interrupted {
			s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventResponseInterrupted})
			select {
			case s.audioStops <- realtimelink.RealtimeAudioStop{Reason: "interrupted"}:
			default:
			}
		}
	}
	if tc := msg.ToolCall; tc != nil {
		for _, call := range tc.FunctionCalls {
			s.handleToolCall(call.ID, call.Name, call.Args)
		}
	}
	if cancel := msg.ToolCallCancellation; cancel != nil {
		for _, id := range cancel.IDs {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			s.removePendingCall(id)
			s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventToolCancel, CallID: id})
		}
	}
}

func (s *session) handleToolCall(callID, name string, args json.RawMessage) {
	callID = strings.TrimSpace(callID)
	name = strings.TrimSpace(name)
	if callID == "" || name == "" {
		s.recordError("realtime/gemini_invalid_tool_call")
		return
	}
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	s.mu.Lock()
	toolSpec := s.toolSpecs[name]
	s.pendingCalls[callID] = name
	s.pendingOrder = append(s.pendingOrder, callID)
	if len(s.pendingOrder) > maxTrackedCallIDs {
		oldest := s.pendingOrder[0]
		s.pendingOrder = s.pendingOrder[1:]
		delete(s.pendingCalls, oldest)
	}
	s.mu.Unlock()
	s.emit(realtimelink.RealtimeEvent{
		Kind:     realtimelink.EventToolCall,
		CallID:   callID,
		Name:     name,
		Args:     args,
		Mode:     realtimelink.ToolModeSync,
		ReadOnly: toolSpec.ReadOnly,
	})
}

func (s *session) removePendingCall(callID string) {
	s.mu.Lock()
	delete(s.pendingCalls, callID)
	s.mu.Unlock()
}

func (s *session) ensureActive() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.closed {
		return &realtimelink.Error{Code: "realtime/gemini_session_closed"}
	}
	return nil
}

func (s *session) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing || s.closed
}

func (s *session) writeJSON(ctx context.Context, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.Write(ctx, websocket.MessageText, data)
}

func (s *session) closeConn(code websocket.StatusCode, reason string) {
	s.connOnce.Do(func() {
		_ = s.conn.Close(code, sanitizeReason(reason))
	})
}

func (s *session) emit(ev realtimelink.RealtimeEvent) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	select {
	case s.events <- ev:
	default:
	}
}

func (s *session) emitBlocking(ev realtimelink.RealtimeEvent) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	select {
	case s.events <- ev:
	case <-time.After(100 * time.Millisecond):
	}
}

func (s *session) emitClosed() {
	s.closedOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.emitBlocking(realtimelink.RealtimeEvent{Kind: realtimelink.EventSessionClosed})
	})
}

func (s *session) recordError(code string) {
	s.emit(realtimelink.RealtimeEvent{
		Kind:      realtimelink.EventError,
		ErrorCode: sanitizeToken(code, 64, "realtime/gemini_error"),
	})
}

func nonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func audioSampleRateFromMime(mime string) int {
	for _, part := range strings.Split(strings.ToLower(mime), ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "rate=") {
			if rate, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(part, "rate="))); err == nil && rate > 0 && rate <= 192000 {
				return rate
			}
		}
	}
	return 24000
}

func sanitizeReason(reason string) string {
	reason = boundText(reason, 100)
	if reason == "" {
		return "closed"
	}
	return reason
}
