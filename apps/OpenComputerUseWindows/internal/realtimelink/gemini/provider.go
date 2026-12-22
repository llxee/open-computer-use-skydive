// Package gemini implements the Gemini Live BidiGenerateContent WebSocket
// adapter for the normalized realtimelink bridge.
//
// Phase 2 scope: text turns, 1 FPS JPEG screen frames and function tools, with
// no audio. The full-duplex gemini-live-duplex-1 model is served by the Live
// Interactions API rather than BidiGenerateContent; this adapter therefore
// targets BidiGenerateContent models such as gemini-live-1 and reports that
// limitation honestly. Audio remains unavailable until phase 6.
package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
)

const (
	ProviderName = "gemini"
	DefaultModel = "gemini-live-1"

	// DefaultEndpoint is the documented BidiGenerateContent WebSocket endpoint.
	DefaultEndpoint = "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"

	DefaultHandshakeTimeout = 15 * time.Second
	DefaultCloseWait        = 1 * time.Second

	maxServerMessageBytes = 16 << 20
	maxVideoFrameBytes    = 4 << 20
	maxEventTextRunes     = 4000
)

// Provider opens Gemini Live BidiGenerateContent sessions. The zero value is
// usable.
type Provider struct {
	// Endpoint overrides the default WebSocket endpoint (for example a local
	// test server). It is never logged and must not contain the API key.
	Endpoint string
	// HandshakeTimeout bounds connect + setup negotiation.
	HandshakeTimeout time.Duration
	// CloseWait bounds waiting for the read loop to finish after closing.
	CloseWait time.Duration
	// EnableAudio enables the Gemini audio protocol path (16 kHz PCM uplink,
	// downstream audio chunks, interruption stops). The host WASAPI
	// capture/playback pipeline (phase 6) is still not implemented, so
	// capabilities remain degraded even when this is true.
	EnableAudio bool
}

func NewProvider() *Provider { return &Provider{} }

func (p *Provider) Name() string { return ProviderName }

func (p *Provider) Capabilities() realtimelink.RealtimeCapabilities {
	caps := realtimelink.RealtimeCapabilities{
		Status:      realtimelink.StatusDegraded,
		Reason:      "audio_unavailable",
		Transport:   realtimelink.TransportWS,
		VideoInput:  true,
		VideoCodecs: []string{realtimelink.VideoCodecJPEG},
		MaxVideoFps: 1,
		AudioInput:  false,
		AudioOutput: false,
		Tools:       true,
		AsyncTools:  true,
		Delegation:  false,
		Limitations: []string{
			"audio_unavailable",
			"screen_upload_cloud",
			"duplex_model_requires_live_interactions",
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
			"duplex_model_requires_live_interactions",
			"real_provider_unverified",
		}
	}
	return caps
}

type videoPlan struct {
	source string
	codec  string
}

// Open dials the Gemini endpoint, sends the BidiGenerateContent setup message,
// waits for setupComplete and returns an active session.
func (p *Provider) Open(ctx context.Context, cfg realtimelink.RealtimeSessionConfig) (realtimelink.RealtimeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Credential.IsEmpty() {
		return nil, &realtimelink.Error{Code: "realtime/gemini_credential_missing", Message: "Gemini API key is required"}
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
		return nil, &realtimelink.Error{Code: "realtime/gemini_invalid_endpoint", Message: "endpoint must be a ws or wss URL"}
	}
	q := u.Query()
	q.Set("key", cfg.Credential.Reveal())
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

	conn, resp, err := websocket.Dial(dialCtx, u.String(), nil)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, &realtimelink.Error{
			Code:    "realtime/gemini_connect_failed",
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
		pendingCalls: make(map[string]string),
		toolSpecs:    make(map[string]realtimelink.RealtimeToolSpec),
	}
	for _, tool := range cfg.Tools {
		s.toolSpecs[tool.Name] = tool
	}
	if video != nil {
		s.videoEnabled = true
	}
	if err := s.handshake(dialCtx, cfg, model); err != nil {
		s.closeConn(websocket.StatusNormalClosure, "handshake_failed")
		return nil, err
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	go s.readLoop()
	s.emit(realtimelink.RealtimeEvent{Kind: realtimelink.EventSessionReady})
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
		return nil, &realtimelink.Error{Code: "realtime/gemini_invalid_video_source"}
	}
	switch codec {
	case "", realtimelink.VideoCodecJPEG, "image/jpeg":
		codec = realtimelink.VideoCodecJPEG
	default:
		return nil, &realtimelink.Error{Code: "realtime/gemini_unsupported_video_codec"}
	}
	return &videoPlan{source: source, codec: codec}, nil
}

func (s *session) handshake(ctx context.Context, cfg realtimelink.RealtimeSessionConfig, model string) error {
	setup := map[string]any{
		"model": "models/" + model,
		"generationConfig": map[string]any{
			"responseModalities": []string{"TEXT"},
		},
	}
	if cfg.Audio.Enabled {
		gen := setup["generationConfig"].(map[string]any)
		gen["responseModalities"] = []string{"AUDIO"}
		setup["inputAudioTranscription"] = map[string]any{}
		setup["outputAudioTranscription"] = map[string]any{}
	}
	if instructions := strings.TrimSpace(cfg.Instructions); instructions != "" {
		setup["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": instructions}},
		}
	}
	if len(cfg.Tools) > 0 {
		declarations := make([]map[string]any, 0, len(cfg.Tools))
		for _, tool := range cfg.Tools {
			decl := map[string]any{
				"name":        tool.Name,
				"description": tool.Description,
			}
			if len(tool.Parameters) > 0 {
				decl["parameters"] = tool.Parameters
			}
			declarations = append(declarations, decl)
		}
		setup["tools"] = []map[string]any{{"functionDeclarations": declarations}}
	}
	if err := s.writeJSON(ctx, map[string]any{"setup": setup}); err != nil {
		return wrapWriteError("realtime/gemini_setup_failed", err)
	}
	for {
		typ, raw, err := s.conn.Read(ctx)
		if err != nil {
			return wrapWriteError("realtime/gemini_setup_failed", err)
		}
		if typ != websocket.MessageText {
			return &realtimelink.Error{Code: "realtime/gemini_unexpected_binary"}
		}
		var msg struct {
			SetupComplete json.RawMessage `json:"setupComplete"`
			Error         *struct {
				Code    int    `json:"code"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			return &realtimelink.Error{Code: "realtime/gemini_invalid_message"}
		}
		if msg.Error != nil {
			return &realtimelink.Error{Code: "realtime/gemini_" + sanitizeToken(msg.Error.Status, 64, "setup_failed")}
		}
		if len(msg.SetupComplete) > 0 && string(msg.SetupComplete) != "null" {
			return nil
		}
	}
}

func sanitizeTransportError(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
	}
	if idx := strings.Index(msg, "?"); idx >= 0 {
		msg = msg[:idx]
	}
	msg = boundText(msg, 200)
	if msg == "" {
		return "connect failed"
	}
	return msg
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
