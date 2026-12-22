package mosslive

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
)

const (
	maxToolOutputBytes = 16 << 10
	maxUserTextRunes   = 8000
	maxCommentaryRunes = 2000
	maxTrackedCallIDs  = 256
	maxAudioFrameBytes = 64 << 10
)

type pendingAudioContext struct {
	runID      string
	turnID     string
	chunkID    string
	durationMs int
}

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

	mu              sync.Mutex
	closing         bool
	closed          bool
	video           *videoPlan
	videoNegotiated bool
	videoEnabled    bool
	needKeyFrame    bool
	audioEnabled    bool
	taggedV1        bool
	pendingAudio    *pendingAudioContext
	sessionID       string
	closeWait       time.Duration

	emittedCalls   map[string]struct{}
	emittedOrder   []string
	continued      map[string]struct{}
	continuedOrder []string
}

var (
	_ realtimelink.RealtimeSession       = (*session)(nil)
	_ realtimelink.TaskResultDeliverer   = (*session)(nil)
	_ realtimelink.VideoFrameSender      = (*session)(nil)
	_ realtimelink.VideoStreamController = (*session)(nil)
	_ realtimelink.AudioFrameSender      = (*session)(nil)
	_ realtimelink.AudioChunkSource      = (*session)(nil)
	_ realtimelink.AudioStopSource       = (*session)(nil)
	_ realtimelink.AudioPlaybackReporter = (*session)(nil)
)

func (s *session) Events() <-chan realtimelink.RealtimeEvent { return s.events }

func (s *session) SendUserText(text string) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return &realtimelink.Error{Code: "realtime/moss_invalid_text"}
	}
	if utf8.RuneCountInString(text) > maxUserTextRunes {
		return &realtimelink.Error{Code: "realtime/moss_text_too_long"}
	}
	// MOSS writes a message without triggering a reply; response.create starts
	// the turn explicitly. instructions is the documented one-of form for an
	// app-initiated reply when no call_ids are being continued.
	err := s.writeJSONSequence(s.ctx,
		map[string]any{
			"action": "conversation.item.create",
			"item": map[string]any{
				"type":    "message",
				"role":    "user",
				"content": text,
			},
		},
		map[string]any{
			"action": "response.create",
			"response": map[string]any{
				"instructions": "Respond to the user's latest message.",
			},
		},
	)
	if err != nil {
		return wrapWriteError("realtime/moss_send_text_failed", err)
	}
	return nil
}

func (s *session) SendToolResult(callID string, result realtimelink.RealtimeToolResult) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	callID = strings.TrimSpace(callID)
	if callID == "" {
		return &realtimelink.Error{Code: "realtime/moss_invalid_call_id"}
	}
	output := result.Output
	if output == "" {
		output = "{}"
	}
	if len(output) > maxToolOutputBytes {
		return &realtimelink.Error{Code: "realtime/moss_tool_output_too_large"}
	}
	err := s.writeJSON(s.ctx, map[string]any{
		"action": "conversation.item.create",
		"item": map[string]any{
			"type":    "function_call_output",
			"call_id": callID,
			"output":  output,
		},
	})
	if err != nil {
		return wrapWriteError("realtime/moss_send_tool_result_failed", err)
	}
	return nil
}

func (s *session) CancelResponse(reason string) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	if err := s.writeJSON(s.ctx, map[string]any{"action": "response.cancel"}); err != nil {
		return wrapWriteError("realtime/moss_cancel_failed", err)
	}
	return nil
}

// SendAudioFrame uploads one 16 kHz mono PCM16 S16LE frame. With tagged-v1
// enabled (video or audio), audio binary frames carry the 0x00 type prefix.
func (s *session) SendAudioFrame(frame realtimelink.RealtimeAudioFrame) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	s.mu.Lock()
	enabled := s.audioEnabled
	tagged := s.taggedV1
	s.mu.Unlock()
	if !enabled {
		return &realtimelink.Error{Code: "realtime/moss_audio_disabled"}
	}
	format := strings.ToLower(strings.TrimSpace(frame.Format))
	if format == "" {
		format = realtimelink.AudioFormatPCM16
	}
	if format != realtimelink.AudioFormatPCM16 {
		return &realtimelink.Error{Code: "realtime/moss_unsupported_audio_format"}
	}
	if frame.SampleRateHz != 0 && frame.SampleRateHz != realtimelink.AudioSampleRateInput16K {
		return &realtimelink.Error{Code: "realtime/moss_unsupported_audio_rate"}
	}
	if frame.Channels != 0 && frame.Channels != 1 {
		return &realtimelink.Error{Code: "realtime/moss_unsupported_audio_channels"}
	}
	if len(frame.Data) == 0 {
		return &realtimelink.Error{Code: "realtime/moss_invalid_audio_frame"}
	}
	if len(frame.Data) > maxAudioFrameBytes {
		return &realtimelink.Error{Code: "realtime/moss_audio_frame_too_large"}
	}
	packet := frame.Data
	if tagged {
		packet = make([]byte, 1+len(frame.Data))
		packet[0] = 0x00
		copy(packet[1:], frame.Data)
	}
	if err := s.writeBinary(s.ctx, packet); err != nil {
		return wrapWriteError("realtime/moss_send_audio_failed", err)
	}
	return nil
}

func (s *session) AudioChunks() <-chan realtimelink.RealtimeAudioChunk { return s.audioChunks }

func (s *session) AudioStops() <-chan realtimelink.RealtimeAudioStop { return s.audioStops }

func (s *session) ReportPlaybackChunk(runID, turnID, chunkID string) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	runID = strings.TrimSpace(runID)
	turnID = strings.TrimSpace(turnID)
	chunkID = strings.TrimSpace(chunkID)
	if runID == "" || turnID == "" || chunkID == "" {
		return &realtimelink.Error{Code: "realtime/moss_invalid_playback_report"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"action":   "playback.chunk.completed",
		"run_id":   runID,
		"turn_id":  turnID,
		"chunk_id": chunkID,
	}); err != nil {
		return wrapWriteError("realtime/moss_playback_report_failed", err)
	}
	return nil
}

func (s *session) ReportPlaybackCompleted(runID, turnID string) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	runID = strings.TrimSpace(runID)
	turnID = strings.TrimSpace(turnID)
	if runID == "" || turnID == "" {
		return &realtimelink.Error{Code: "realtime/moss_invalid_playback_report"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"action":  "playback.completed",
		"run_id":  runID,
		"turn_id": turnID,
	}); err != nil {
		return wrapWriteError("realtime/moss_playback_report_failed", err)
	}
	return nil
}

func (s *session) ReportPlaybackStopped(runID, turnID string, playedAudioMs int) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	runID = strings.TrimSpace(runID)
	turnID = strings.TrimSpace(turnID)
	if runID == "" || turnID == "" || playedAudioMs < 0 {
		return &realtimelink.Error{Code: "realtime/moss_invalid_playback_report"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"action":          "playback.stopped",
		"run_id":          runID,
		"turn_id":         turnID,
		"played_audio_ms": playedAudioMs,
		"reason":          "client_stopped",
	}); err != nil {
		return wrapWriteError("realtime/moss_playback_report_failed", err)
	}
	return nil
}

// DeliverTaskResult sends a bounded background-task summary through
// session.commentary.append so the foreground model can speak it. MOSS
// commentary content is capped at 2000 Unicode characters.
func (s *session) DeliverTaskResult(taskID string, result realtimelink.TaskResult) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	status := "failed"
	if strings.EqualFold(strings.TrimSpace(result.Status), realtimelink.TaskStatusCompleted) {
		status = "completed"
	}
	taskID = boundText(taskID, 64)
	if taskID == "" {
		taskID = "task"
	}
	body := result.FinalAnswer
	if body == "" {
		body = result.ErrorCode
		if result.ErrorMessage != "" {
			if body != "" {
				body += ": "
			}
			body += result.ErrorMessage
		}
	}
	content := "[background task " + taskID + " " + status + "]"
	if body != "" {
		content += "\n" + body
	}
	content = boundText(content, maxCommentaryRunes)
	if content == "" {
		return &realtimelink.Error{Code: "realtime/moss_invalid_commentary"}
	}
	err := s.writeJSON(s.ctx, map[string]any{
		"action":  "session.commentary.append",
		"content": content,
		"status":  status,
	})
	if err != nil {
		return wrapWriteError("realtime/moss_deliver_result_failed", err)
	}
	return nil
}

func (s *session) SetVideoEnabled(enabled bool) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	s.mu.Lock()
	negotiated := s.videoNegotiated
	source := ""
	if s.video != nil {
		source = s.video.source
	}
	s.mu.Unlock()
	if !negotiated {
		if !enabled {
			return nil
		}
		return &realtimelink.Error{Code: "realtime/moss_video_not_negotiated"}
	}
	if err := s.writeJSON(s.ctx, map[string]any{
		"action":  "video.state",
		"source":  source,
		"enabled": enabled,
	}); err != nil {
		return wrapWriteError("realtime/moss_video_state_failed", err)
	}
	s.mu.Lock()
	s.videoEnabled = enabled
	if enabled {
		s.needKeyFrame = true
	}
	s.mu.Unlock()
	return nil
}

func (s *session) SendVideoFrame(frame realtimelink.RealtimeVideoFrame) error {
	if err := s.ensureActive(); err != nil {
		return err
	}
	codec := strings.ToLower(strings.TrimSpace(frame.Codec))
	if codec == "" {
		codec = realtimelink.VideoCodecH264AnnexB
	}
	if codec != realtimelink.VideoCodecH264AnnexB && codec != "h264" && codec != "h264-annexb" {
		return &realtimelink.Error{Code: "realtime/moss_unsupported_video_codec"}
	}
	if len(frame.Data) == 0 {
		return &realtimelink.Error{Code: "realtime/moss_invalid_video_frame"}
	}
	if len(frame.Data) > maxVideoFrameBytes {
		return &realtimelink.Error{Code: "realtime/moss_video_frame_too_large"}
	}
	source := strings.ToLower(strings.TrimSpace(frame.Source))
	if source == "" {
		source = realtimelink.SourceScreen
	}
	var tag byte
	switch source {
	case realtimelink.SourceScreen:
		tag = 0x06
	case realtimelink.SourceCamera:
		tag = 0x05
	default:
		return &realtimelink.Error{Code: "realtime/moss_invalid_video_source"}
	}

	s.mu.Lock()
	negotiated := s.videoNegotiated
	enabled := s.videoEnabled
	needKey := s.needKeyFrame
	expectedSource := ""
	if s.video != nil {
		expectedSource = s.video.source
	}
	s.mu.Unlock()
	if !negotiated {
		return &realtimelink.Error{Code: "realtime/moss_video_not_negotiated"}
	}
	if !enabled {
		return &realtimelink.Error{Code: "realtime/moss_video_disabled"}
	}
	if expectedSource != "" && expectedSource != source {
		return &realtimelink.Error{Code: "realtime/moss_video_source_mismatch"}
	}
	if needKey && !frame.KeyFrame {
		return &realtimelink.Error{Code: "realtime/moss_keyframe_required"}
	}

	packet := make([]byte, 10+len(frame.Data))
	packet[0] = tag
	binary.LittleEndian.PutUint64(packet[1:9], frame.CaptureSamples)
	if frame.KeyFrame {
		packet[9] |= 1
	}
	copy(packet[10:], frame.Data)
	if err := s.writeBinary(s.ctx, packet); err != nil {
		return wrapWriteError("realtime/moss_send_video_failed", err)
	}
	if frame.KeyFrame {
		s.mu.Lock()
		s.needKeyFrame = false
		s.mu.Unlock()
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
	alreadyClosed := s.closed
	wait := s.closeWait
	if wait <= 0 {
		wait = DefaultCloseWait
	}
	s.mu.Unlock()

	if !alreadyClosed {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.writeJSON(ctx, map[string]any{"action": "session.close"})
		cancel()
		timer := time.NewTimer(wait)
		select {
		case <-s.done:
		case <-timer.C:
		}
		timer.Stop()
	}
	s.closeConn(websocket.StatusNormalClosure, sanitizeReason(reason))
	select {
	case <-s.done:
	case <-time.After(time.Second):
	}
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

func (s *session) readLoop() {
	defer func() {
		s.emitClosed(nil)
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
				s.recordError("realtime/moss_connection_closed")
			}
			return
		}
		if typ == websocket.MessageBinary {
			s.handleBinary(raw)
			continue
		}
		if typ != websocket.MessageText {
			continue
		}
		if done := s.handleMessage(raw); done {
			return
		}
	}
}

// handleBinary pairs a downstream 48 kHz mono PCM16 binary audio chunk with
// the preceding response.audio.context event.
func (s *session) handleBinary(raw []byte) {
	if len(raw) == 0 {
		return
	}
	s.mu.Lock()
	pending := s.pendingAudio
	s.pendingAudio = nil
	s.mu.Unlock()
	if pending == nil {
		return
	}
	chunk := realtimelink.RealtimeAudioChunk{
		RunID:        pending.runID,
		TurnID:       pending.turnID,
		ChunkID:      pending.chunkID,
		SampleRateHz: realtimelink.AudioSampleRateOutput48K,
		Channels:     1,
		Format:       realtimelink.AudioFormatPCM16,
		DurationMs:   pending.durationMs,
		Data:         append([]byte(nil), raw...),
	}
	select {
	case s.audioChunks <- chunk:
	default:
	}
}

func (s *session) emitAudioStop(stop realtimelink.RealtimeAudioStop) {
	select {
	case s.audioStops <- stop:
	default:
	}
}

func (s *session) handleMessage(raw []byte) bool {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		s.recordError("realtime/moss_invalid_message")
		return false
	}
	switch env.Action {
	case "response.function_call_arguments.done":
		var data struct {
			CallID        string `json:"call_id"`
			Name          string `json:"name"`
			Arguments     string `json:"arguments"`
			ExecutionMode string `json:"execution_mode"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			s.recordError("realtime/moss_invalid_message")
			return false
		}
		s.emitToolCall(data.CallID, data.Name, data.Arguments, data.ExecutionMode)
	case "response.done":
		var data struct {
			Response struct {
				Output []struct {
					CallID        string `json:"call_id"`
					Name          string `json:"name"`
					Arguments     string `json:"arguments"`
					ExecutionMode string `json:"execution_mode"`
				} `json:"output"`
			} `json:"response"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			s.recordError("realtime/moss_invalid_message")
			return false
		}
		for _, item := range data.Response.Output {
			s.emitToolCall(item.CallID, item.Name, item.Arguments, item.ExecutionMode)
		}
	case "conversation.item.created":
		var data struct {
			Item struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
			} `json:"item"`
		}
		if err := json.Unmarshal(env.Data, &data); err == nil && data.Item.Type == "function_call_output" && data.Item.CallID != "" {
			s.continueAfterTool(data.Item.CallID)
		}
	case "output.transcript.done":
		var data struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(env.Data, &data); err == nil && strings.TrimSpace(data.Text) != "" {
			s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventAssistantText, Text: boundText(data.Text, maxEventTextRunes)})
		}
	case "input.transcript.done":
		var data struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(env.Data, &data); err == nil && strings.TrimSpace(data.Text) != "" {
			s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventUserTranscript, Text: boundText(data.Text, maxEventTextRunes)})
		}
	case "response.audio.context":
		var data struct {
			RunID      string `json:"run_id"`
			TurnID     string `json:"turn_id"`
			ChunkID    string `json:"chunk_id"`
			DurationMs int    `json:"duration_ms"`
		}
		if err := json.Unmarshal(env.Data, &data); err == nil {
			s.mu.Lock()
			s.pendingAudio = &pendingAudioContext{
				runID:      strings.TrimSpace(data.RunID),
				turnID:     strings.TrimSpace(data.TurnID),
				chunkID:    strings.TrimSpace(data.ChunkID),
				durationMs: data.DurationMs,
			}
			s.mu.Unlock()
		}
	case "response.audio.stop":
		var data struct {
			RunID  string `json:"run_id"`
			TurnID string `json:"turn_id"`
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(env.Data, &data)
		s.mu.Lock()
		s.pendingAudio = nil
		s.mu.Unlock()
		reason := strings.TrimSpace(data.Reason)
		if reason == "" {
			reason = "audio_stop"
		}
		s.emitAudioStop(realtimelink.RealtimeAudioStop{
			RunID:  strings.TrimSpace(data.RunID),
			TurnID: strings.TrimSpace(data.TurnID),
			Reason: reason,
		})
	case "response.audio.done":
		s.mu.Lock()
		s.pendingAudio = nil
		s.mu.Unlock()
	case "response.interrupted":
		var data struct {
			Text   string `json:"text"`
			Reason string `json:"reason"`
			RunID  string `json:"run_id"`
			TurnID string `json:"turn_id"`
		}
		_ = json.Unmarshal(env.Data, &data)
		s.mu.Lock()
		s.pendingAudio = nil
		s.mu.Unlock()
		s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventResponseInterrupted, Text: boundText(data.Text, maxEventTextRunes)})
		s.emitAudioStop(realtimelink.RealtimeAudioStop{
			RunID:  strings.TrimSpace(data.RunID),
			TurnID: strings.TrimSpace(data.TurnID),
			Reason: "interrupted",
		})
	case "error":
		var data struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(env.Data, &data)
		s.recordError("realtime/moss_" + sanitizeToken(data.Error.Code, 64, "error"))
	case "session.closed":
		var data struct {
			Usage struct {
				TotalDurationMs                int64 `json:"total_duration_ms"`
				AudioDurationMs                int64 `json:"audio_duration_ms"`
				VideoDurationMs                int64 `json:"video_duration_ms"`
				StandbyAudioDurationMs         int64 `json:"standby_audio_duration_ms"`
				StandbyAudioAndVideoDurationMs int64 `json:"standby_audio_and_video_duration_ms"`
				WebSearchCount                 int64 `json:"web_search_count"`
			} `json:"usage"`
		}
		_ = json.Unmarshal(env.Data, &data)
		usage := &realtimelink.RealtimeUsage{
			TotalMs:        nonNegative(data.Usage.TotalDurationMs),
			AudioMs:        nonNegative(data.Usage.AudioDurationMs),
			VideoMs:        nonNegative(data.Usage.VideoDurationMs),
			StandbyAudioMs: nonNegative(data.Usage.StandbyAudioDurationMs),
			StandbyVideoMs: nonNegative(data.Usage.StandbyAudioAndVideoDurationMs),
			WebSearchCount: nonNegative(data.Usage.WebSearchCount),
		}
		s.emitClosed(usage)
		return true
	}
	return false
}

func (s *session) emitToolCall(callID, name, arguments, mode string) {
	callID = strings.TrimSpace(callID)
	name = strings.TrimSpace(name)
	if callID == "" || name == "" {
		s.recordError("realtime/moss_invalid_tool_call")
		return
	}
	if !s.markCall(callID) {
		return
	}
	args := strings.TrimSpace(arguments)
	if args == "" {
		args = "{}"
	}
	if mode == "" {
		mode = realtimelink.ToolModeSync
	}
	s.emit(realtimelink.RealtimeEvent{
		Kind:     realtimelink.EventToolCall,
		CallID:   callID,
		Name:     name,
		Args:     json.RawMessage(args),
		Mode:     mode,
		ReadOnly: mode == realtimelink.ToolModeAsyncQuery,
	})
}

func (s *session) markCall(callID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.emittedCalls[callID]; ok {
		return false
	}
	s.emittedCalls[callID] = struct{}{}
	s.emittedOrder = append(s.emittedOrder, callID)
	if len(s.emittedOrder) > maxTrackedCallIDs {
		oldest := s.emittedOrder[0]
		s.emittedOrder = s.emittedOrder[1:]
		delete(s.emittedCalls, oldest)
	}
	return true
}

func (s *session) continueAfterTool(callID string) {
	s.mu.Lock()
	if _, ok := s.continued[callID]; ok {
		s.mu.Unlock()
		return
	}
	s.continued[callID] = struct{}{}
	s.continuedOrder = append(s.continuedOrder, callID)
	if len(s.continuedOrder) > maxTrackedCallIDs {
		oldest := s.continuedOrder[0]
		s.continuedOrder = s.continuedOrder[1:]
		delete(s.continued, oldest)
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
	defer cancel()
	if err := s.writeJSON(ctx, map[string]any{
		"action":   "response.create",
		"response": map[string]any{"call_ids": []string{callID}},
	}); err != nil {
		s.recordError("realtime/moss_continue_failed")
	}
}

func (s *session) ensureActive() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.closed {
		return &realtimelink.Error{Code: "realtime/moss_session_closed"}
	}
	return nil
}

func (s *session) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing || s.closed
}

func (s *session) writeJSON(ctx context.Context, v any) error {
	return s.writeJSONSequence(ctx, v)
}

func (s *session) writeJSONSequence(ctx context.Context, msgs ...any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for _, msg := range msgs {
		data, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		if err := s.conn.Write(ctx, websocket.MessageText, data); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) writeBinary(ctx context.Context, data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.Write(ctx, websocket.MessageBinary, data)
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

func (s *session) emitClosed(usage *realtimelink.RealtimeUsage) {
	s.closedOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		if usage != nil {
			s.emitBlocking(realtimelink.RealtimeEvent{Kind: realtimelink.EventUsage, Usage: usage})
		}
		s.emitBlocking(realtimelink.RealtimeEvent{Kind: realtimelink.EventSessionClosed})
	})
}

func (s *session) recordError(code string) {
	s.emit(realtimelink.RealtimeEvent{
		Kind:      realtimelink.EventError,
		ErrorCode: sanitizeToken(code, 64, "realtime/moss_error"),
	})
}

func nonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}
