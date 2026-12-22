// Package mosslive implements the MOSS-Live 1.1 WebSocket realtime provider
// adapter for the normalized realtimelink bridge.
//
// Phase 2 scope: text + screen (H.264 Annex-B) + custom tool calls, with no
// audio. Audio remains unavailable until phase 6; capabilities therefore stay
// degraded and the adapter never claims audio support.
package mosslive

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
)

const (
	ProviderName = "moss-live"
	DefaultModel = "moss-live-1.1"

	// DefaultEndpoint is the documented MOSS-Live WebSocket endpoint. Callers
	// may override it with Provider.Endpoint or RealtimeSessionConfig.Endpoint.
	DefaultEndpoint = "wss://api.mosi.cn/v1/realtime"

	DefaultHandshakeTimeout = 15 * time.Second
	DefaultCloseWait        = 5 * time.Second

	maxServerMessageBytes = 16 << 20
	maxVideoFrameBytes    = 4 << 20
	maxEventTextRunes     = 4000
)

// Provider opens MOSS-Live realtime sessions. The zero value is usable.
type Provider struct {
	// Endpoint overrides the default WebSocket endpoint (for example a local
	// test server). It is never logged.
	Endpoint string
	// HandshakeTimeout bounds connect + attach/configure negotiation.
	HandshakeTimeout time.Duration
	// CloseWait bounds waiting for session.closed after session.close. Default 5s.
	CloseWait time.Duration
	// EnableAudio enables the MOSS audio protocol path (PCM16 uplink, paired
	// downstream chunks, playback acknowledgements). The host WASAPI capture /
	// playback pipeline (phase 6) is still not implemented, so capabilities
	// remain degraded even when this is true.
	EnableAudio bool
}

// NewProvider returns a provider with documented defaults.
func NewProvider() *Provider { return &Provider{} }

func (p *Provider) Name() string { return ProviderName }

func (p *Provider) Capabilities() realtimelink.RealtimeCapabilities {
	caps := realtimelink.RealtimeCapabilities{
		Status:            realtimelink.StatusDegraded,
		Reason:            "audio_unavailable",
		Transport:         realtimelink.TransportWS,
		VideoInput:        true,
		VideoCodecs:       []string{realtimelink.VideoCodecH264AnnexB},
		MaxVideoFps:       10,
		AudioInput:        false,
		AudioOutput:       false,
		Tools:             true,
		AsyncTools:        true,
		Delegation:        false,
		MaxSessionMinutes: 60,
		Limitations: []string{
			"audio_unavailable",
			"screen_upload_cloud",
			"no_vp8_vp9_encoder",
			"real_provider_unverified",
		},
	}
	if p.EnableAudio {
		caps.Reason = "audio_pipeline_not_implemented"
		caps.AudioInput = true
		caps.AudioOutput = true
		caps.Limitations = []string{
			"audio_pipeline_not_implemented",
			"screen_upload_cloud",
			"no_vp8_vp9_encoder",
			"real_provider_unverified",
		}
	}
	return caps
}

type videoPlan struct {
	source      string
	codec       string // always "h264" for MOSS negotiation
	fps         int
	bitrateKbps int
	maxLongSide int
}

// Open dials the MOSS endpoint, negotiates attach/session/media configuration
// and returns an active session. It does not send audio or frames until the
// caller explicitly sends them.
func (p *Provider) Open(ctx context.Context, cfg realtimelink.RealtimeSessionConfig) (realtimelink.RealtimeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Credential.IsEmpty() {
		return nil, &realtimelink.Error{Code: "realtime/moss_credential_missing", Message: "MOSS API key is required"}
	}
	if cfg.Audio.Enabled && !p.EnableAudio {
		return nil, &realtimelink.Error{Code: "realtime/audio_unavailable", Message: "phase6_not_implemented"}
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	endpoint := strings.TrimSpace(p.Endpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(cfg.Endpoint)
	}
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return nil, &realtimelink.Error{Code: "realtime/moss_invalid_endpoint", Message: "endpoint must be a ws or wss URL"}
	}
	q := u.Query()
	q.Set("model", model)
	u.RawQuery = q.Encode()

	video, err := normalizeVideoConfig(cfg.Video)
	if err != nil {
		return nil, err
	}

	handshakeTimeout := p.HandshakeTimeout
	if handshakeTimeout <= 0 {
		handshakeTimeout = DefaultHandshakeTimeout
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, handshakeTimeout)
	defer cancelDial()

	conn, resp, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + cfg.Credential.Reveal()},
		},
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, &realtimelink.Error{
			Code:    "realtime/moss_connect_failed",
			Message: sanitizeTransportError(err, cfg.Credential.Reveal()),
		}
	}
	conn.SetReadLimit(maxServerMessageBytes)

	closeWait := p.CloseWait
	if closeWait <= 0 {
		closeWait = DefaultCloseWait
	}
	s := &session{
		conn:         conn,
		events:       make(chan realtimelink.RealtimeEvent, 64),
		audioChunks:  make(chan realtimelink.RealtimeAudioChunk, 32),
		audioStops:   make(chan realtimelink.RealtimeAudioStop, 16),
		done:         make(chan struct{}),
		video:        video,
		closeWait:    closeWait,
		audioEnabled: cfg.Audio.Enabled,
		emittedCalls: make(map[string]struct{}),
		continued:    make(map[string]struct{}),
	}
	if err := s.handshake(dialCtx, cfg, model, video); err != nil {
		s.closeConn(websocket.StatusNormalClosure, "handshake_failed")
		return nil, err
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	go s.readLoop()
	return s, nil
}

func normalizeVideoConfig(cfg realtimelink.RealtimeVideoConfig) (*videoPlan, error) {
	source := strings.ToLower(strings.TrimSpace(cfg.Source))
	codec := strings.ToLower(strings.TrimSpace(cfg.Codec))
	if source == "" && codec == "" {
		return nil, nil
	}
	if source == "" {
		source = realtimelink.SourceScreen
	}
	if source != realtimelink.SourceScreen && source != realtimelink.SourceCamera {
		return nil, &realtimelink.Error{Code: "realtime/moss_invalid_video_source"}
	}
	switch codec {
	case "", realtimelink.VideoCodecH264AnnexB, "h264", "h264-annexb":
		codec = "h264"
	default:
		return nil, &realtimelink.Error{Code: "realtime/moss_unsupported_video_codec"}
	}
	plan := &videoPlan{source: source, codec: codec}
	if cfg.MaxFps > 0 {
		plan.fps = cfg.MaxFps
		if plan.fps < 1 {
			plan.fps = 1
		}
		if plan.fps > 30 {
			plan.fps = 30
		}
	}
	if cfg.MaxBytesPerSecond > 0 {
		kbps := cfg.MaxBytesPerSecond * 8 / 1000
		if kbps < 16 {
			kbps = 16
		}
		if kbps > 4000 {
			kbps = 4000
		}
		plan.bitrateKbps = kbps
	}
	longSide := cfg.MaxWidth
	if cfg.MaxHeight > longSide {
		longSide = cfg.MaxHeight
	}
	if longSide > 0 {
		if longSide < 128 {
			longSide = 128
		}
		if longSide > 1920 {
			longSide = 1920
		}
		plan.maxLongSide = longSide
	}
	return plan, nil
}

func (p *videoPlan) streamConfig() map[string]any {
	stream := map[string]any{"codecs": []string{p.codec}}
	if p.fps > 0 {
		stream["fps"] = p.fps
	}
	if p.bitrateKbps > 0 {
		stream["bitrate_kbps"] = p.bitrateKbps
	}
	if p.maxLongSide > 0 {
		stream["max_long_side"] = p.maxLongSide
	}
	return stream
}

func toMossTools(tools []realtimelink.RealtimeToolSpec) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		item := map[string]any{
			"type":        "function",
			"name":        tool.Name,
			"description": tool.Description,
			"read_only":   tool.ReadOnly,
		}
		if len(tool.Parameters) > 0 {
			item["parameters"] = tool.Parameters
		}
		if mode := strings.TrimSpace(tool.ExecutionMode); mode != "" {
			item["execution_mode"] = mode
		}
		out = append(out, item)
	}
	return out
}

// handshake runs the documented MOSS configure sequence in order:
// attach_session -> session_attached -> session.update -> session.updated ->
// media.mode/media.configure -> media.configured -> video.state.
func (s *session) handshake(ctx context.Context, cfg realtimelink.RealtimeSessionConfig, model string, video *videoPlan) error {
	if err := s.writeJSON(ctx, map[string]any{
		"action":     "attach_session",
		"session_id": nil,
		"delegation": map[string]any{"type": "none"},
	}); err != nil {
		return wrapWriteError("realtime/moss_attach_failed", err)
	}
	attached, err := s.readUntilAction(ctx, "session_attached")
	if err != nil {
		return err
	}
	var attachedData struct {
		SessionID  string `json:"session_id"`
		Delegation string `json:"delegation"`
		Memory     string `json:"memory_scope"`
	}
	if err := json.Unmarshal(attached.Data, &attachedData); err != nil {
		return &realtimelink.Error{Code: "realtime/moss_invalid_handshake", Message: "invalid session_attached payload"}
	}
	if attachedData.Delegation != "" && attachedData.Delegation != "none" {
		return &realtimelink.Error{Code: "realtime/moss_delegation_mismatch"}
	}
	s.sessionID = attachedData.SessionID

	sessionUpdate := map[string]any{}
	if instructions := strings.TrimSpace(cfg.Instructions); instructions != "" {
		if utf8.RuneCountInString(instructions) > 16000 {
			return &realtimelink.Error{Code: "realtime/moss_instructions_too_long"}
		}
		sessionUpdate["instructions"] = instructions
	}
	if len(cfg.Tools) > 0 {
		if len(cfg.Tools) > 128 {
			return &realtimelink.Error{Code: "realtime/moss_too_many_tools"}
		}
		sessionUpdate["tools"] = toMossTools(cfg.Tools)
	}
	if len(sessionUpdate) > 0 {
		if err := s.writeJSON(ctx, map[string]any{"action": "session.update", "session": sessionUpdate}); err != nil {
			return wrapWriteError("realtime/moss_session_update_failed", err)
		}
		updated, err := s.readUntilAction(ctx, "session.updated")
		if err != nil {
			return err
		}
		var updatedData struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(updated.Data, &updatedData); err != nil {
			return &realtimelink.Error{Code: "realtime/moss_invalid_handshake", Message: "invalid session.updated payload"}
		}
		if strings.TrimSpace(updatedData.Error) != "" {
			return &realtimelink.Error{Code: "realtime/moss_session_update_rejected"}
		}
	}

	if video != nil || s.audioEnabled {
		if err := s.writeJSON(ctx, map[string]any{
			"action":          "media.mode",
			"binary_protocol": "tagged-v1",
		}); err != nil {
			return wrapWriteError("realtime/moss_media_mode_failed", err)
		}
		s.mu.Lock()
		s.taggedV1 = true
		s.mu.Unlock()
	}
	if video != nil {
		if err := s.writeJSON(ctx, map[string]any{
			"action": "media.configure",
			"video":  map[string]any{"stream": video.streamConfig()},
		}); err != nil {
			return wrapWriteError("realtime/moss_media_configure_failed", err)
		}
		configured, err := s.readUntilAction(ctx, "media.configured")
		if err != nil {
			return err
		}
		var configuredData struct {
			Error string `json:"error"`
			Video struct {
				Stream struct {
					Codec string `json:"codec"`
				} `json:"stream"`
			} `json:"video"`
		}
		if err := json.Unmarshal(configured.Data, &configuredData); err != nil {
			return &realtimelink.Error{Code: "realtime/moss_invalid_handshake", Message: "invalid media.configured payload"}
		}
		if strings.TrimSpace(configuredData.Error) != "" {
			return &realtimelink.Error{Code: "realtime/moss_media_configure_rejected"}
		}
		if configuredData.Video.Stream.Codec == "" {
			return &realtimelink.Error{Code: "realtime/moss_video_negotiation_failed"}
		}
		if strings.ToLower(configuredData.Video.Stream.Codec) != "h264" {
			return &realtimelink.Error{Code: "realtime/moss_unsupported_negotiated_codec"}
		}
		s.mu.Lock()
		s.videoNegotiated = true
		s.videoEnabled = true
		s.needKeyFrame = true
		s.mu.Unlock()
		if err := s.writeJSON(ctx, map[string]any{
			"action":  "video.state",
			"source":  video.source,
			"enabled": true,
		}); err != nil {
			return wrapWriteError("realtime/moss_video_state_failed", err)
		}
	}
	if s.audioEnabled {
		if err := s.writeJSON(ctx, map[string]any{
			"action":  "mic_state",
			"enabled": true,
		}); err != nil {
			return wrapWriteError("realtime/moss_mic_state_failed", err)
		}
	}
	return nil
}

type envelope struct {
	Action string          `json:"action"`
	Data   json.RawMessage `json:"data"`
}

func (s *session) readUntilAction(ctx context.Context, wanted string) (envelope, error) {
	for {
		typ, raw, err := s.conn.Read(ctx)
		if err != nil {
			return envelope{}, wrapWriteError("realtime/moss_handshake_failed", err)
		}
		if typ != websocket.MessageText {
			return envelope{}, &realtimelink.Error{Code: "realtime/moss_unexpected_binary"}
		}
		var env envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return envelope{}, &realtimelink.Error{Code: "realtime/moss_invalid_message"}
		}
		if env.Action == "error" {
			return envelope{}, parseServerError(env.Data)
		}
		if env.Action == wanted {
			return env, nil
		}
	}
}

func parseServerError(data json.RawMessage) error {
	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &payload)
	code := sanitizeToken(payload.Error.Code, 64, "error")
	return &realtimelink.Error{Code: "realtime/moss_" + code}
}

func sanitizeTransportError(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
	}
	// Strip query strings that could contain credentials.
	if idx := strings.Index(msg, "?"); idx >= 0 {
		msg = msg[:idx]
	}
	msg = boundText(msg, 200)
	if msg == "" {
		return "connect failed"
	}
	return msg
}

func sanitizeReason(reason string) string {
	reason = boundText(reason, 100)
	if reason == "" {
		return "closed"
	}
	return reason
}

func boundText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 {
			return r
		}
		return ' '
	}, s)
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-3]) + "..."
}

func sanitizeToken(s string, max int, fallback string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var out strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-', r == '/', r == '.':
			out.WriteRune(r)
		}
	}
	result := out.String()
	if result == "" {
		return fallback
	}
	runes := []rune(result)
	if len(runes) > max {
		result = string(runes[:max])
	}
	return result
}

func wrapWriteError(code string, err error) error {
	if err == nil {
		return nil
	}
	var rtErr *realtimelink.Error
	if errors.As(err, &rtErr) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &realtimelink.Error{Code: code, Message: "context done"}
	}
	return &realtimelink.Error{Code: code, Message: sanitizeTransportError(err, "")}
}

var _ realtimelink.RealtimeProvider = (*Provider)(nil)
