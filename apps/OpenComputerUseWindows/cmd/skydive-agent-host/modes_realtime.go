package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink/gemini"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink/mosslive"
)

const (
	realtimeProviderMossLive = "moss-live"
	realtimeProviderGemini   = "gemini"

	maxRealtimeAudioDecodedBytes = 64 * 1024
	realtimeEventTextMax         = 2000
	realtimeEventTokenMax        = 128
)

// realtimeModeOptions carries the realtime foreground configuration for
// --interactive mode.
type realtimeModeOptions struct {
	provider      string
	model         string
	endpoint      string
	credentialEnv string
	audio         bool
	instructions  string
	initialTask   string
}

// realtimeEventLine is the sanitized JSON payload emitted on REALTIME_EVENT
// lines. Raw tool arguments are intentionally never included.
type realtimeEventLine struct {
	Kind      string                      `json:"kind"`
	CallID    string                      `json:"callId"`
	Name      string                      `json:"name"`
	Text      string                      `json:"text"`
	ErrorCode string                      `json:"errorCode"`
	Usage     *realtimelink.RealtimeUsage `json:"usage,omitempty"`
	Mode      string                      `json:"mode"`
	ReadOnly  bool                        `json:"readOnly"`
}

// realtimeAudioLine is the JSON payload emitted on AUDIO lines.
type realtimeAudioLine struct {
	DataBase64   string `json:"dataBase64"`
	SampleRateHz int    `json:"sampleRateHz"`
	Channels     int    `json:"channels"`
	Format       string `json:"format"`
	RunID        string `json:"runId"`
	TurnID       string `json:"turnId"`
	ChunkID      string `json:"chunkId"`
	DurationMs   int    `json:"durationMs"`
}

// realtimeAudioStopLine is the JSON payload emitted on AUDIO_STOP lines.
type realtimeAudioStopLine struct {
	RunID  string `json:"runId"`
	TurnID string `json:"turnId"`
	Reason string `json:"reason"`
}

type realtimePlaybackCommand struct {
	Kind          string
	RunID         string
	TurnID        string
	ChunkID       string
	PlayedAudioMs int
}

// validateRealtimeFlags validates --realtime-provider/--realtime-audio/--interactive
// combinations and returns the normalized provider name (empty when realtime is
// not selected).
func validateRealtimeFlags(interactive bool, providerRaw string, audio bool) (string, error) {
	raw := strings.TrimSpace(providerRaw)
	if raw == "" {
		if audio {
			return "", fmt.Errorf("--realtime-audio requires --realtime-provider")
		}
		return "", nil
	}
	provider, err := parseRealtimeProvider(raw)
	if err != nil {
		return "", err
	}
	if !interactive {
		return "", fmt.Errorf("--realtime-provider requires --interactive")
	}
	return provider, nil
}

func parseRealtimeProvider(raw string) (string, error) {
	switch provider := strings.ToLower(strings.TrimSpace(raw)); provider {
	case realtimeProviderMossLive, realtimeProviderGemini:
		return provider, nil
	default:
		return "", fmt.Errorf("--realtime-provider must be %q or %q, got %q", realtimeProviderMossLive, realtimeProviderGemini, raw)
	}
}

func realtimeResolvedModel(provider, model string) string {
	if trimmed := strings.TrimSpace(model); trimmed != "" {
		return trimmed
	}
	switch provider {
	case realtimeProviderMossLive:
		return mosslive.DefaultModel
	case realtimeProviderGemini:
		return gemini.DefaultModel
	default:
		return ""
	}
}

func newRealtimeProvider(provider, endpoint string, enableAudio bool) (realtimelink.RealtimeProvider, error) {
	switch provider {
	case realtimeProviderMossLive:
		return &mosslive.Provider{Endpoint: endpoint, EnableAudio: enableAudio}, nil
	case realtimeProviderGemini:
		return &gemini.Provider{Endpoint: endpoint, EnableAudio: enableAudio}, nil
	default:
		return nil, fmt.Errorf("unsupported realtime provider %q", provider)
	}
}

func newRealtimeCapabilitiesLine(provider, model string, caps realtimelink.RealtimeCapabilities) realtimeCapabilitiesLine {
	return realtimeCapabilitiesLine{
		TextInput:   true,
		AudioInput:  caps.AudioInput,
		AudioOutput: caps.AudioOutput,
		Transport:   "realtime",
		Provider:    provider,
		Model:       model,
		Realtime:    true,
		Status:      caps.Status,
		Reason:      caps.Reason,
	}
}

func emitRealtimeCapabilities(provider, model string, caps realtimelink.RealtimeCapabilities) {
	emitJSONLine("CAPABILITIES", newRealtimeCapabilitiesLine(provider, model, caps))
}

func newRealtimeEventLine(ev realtimelink.RealtimeEvent) realtimeEventLine {
	line := realtimeEventLine{
		Kind:      safeText(ev.Kind, 64),
		CallID:    safeText(ev.CallID, realtimeEventTokenMax),
		Name:      safeText(ev.Name, realtimeEventTokenMax),
		Text:      safeText(ev.Text, realtimeEventTextMax),
		ErrorCode: safeText(ev.ErrorCode, realtimeEventTokenMax),
		Mode:      safeText(ev.Mode, 32),
		ReadOnly:  ev.ReadOnly,
	}
	if ev.Usage != nil {
		usage := *ev.Usage
		line.Usage = &usage
	}
	return line
}

func emitRealtimeEvent(ev realtimelink.RealtimeEvent) {
	emitJSONLine("REALTIME_EVENT", newRealtimeEventLine(ev))
}

func newRealtimeAudioLine(chunk realtimelink.RealtimeAudioChunk) realtimeAudioLine {
	format := strings.ToLower(strings.TrimSpace(chunk.Format))
	if format == "" {
		format = realtimelink.AudioFormatPCM16
	}
	return realtimeAudioLine{
		DataBase64:   base64.StdEncoding.EncodeToString(chunk.Data),
		SampleRateHz: chunk.SampleRateHz,
		Channels:     chunk.Channels,
		Format:       safeText(format, 32),
		RunID:        safeText(chunk.RunID, realtimeEventTokenMax),
		TurnID:       safeText(chunk.TurnID, realtimeEventTokenMax),
		ChunkID:      safeText(chunk.ChunkID, realtimeEventTokenMax),
		DurationMs:   chunk.DurationMs,
	}
}

func emitRealtimeAudioChunk(chunk realtimelink.RealtimeAudioChunk) {
	emitJSONLine("AUDIO", newRealtimeAudioLine(chunk))
}

func newRealtimeAudioStopLine(stop realtimelink.RealtimeAudioStop) realtimeAudioStopLine {
	return realtimeAudioStopLine{
		RunID:  safeText(stop.RunID, realtimeEventTokenMax),
		TurnID: safeText(stop.TurnID, realtimeEventTokenMax),
		Reason: safeText(stop.Reason, 64),
	}
}

func emitRealtimeAudioStop(stop realtimelink.RealtimeAudioStop) {
	emitJSONLine("AUDIO_STOP", newRealtimeAudioStopLine(stop))
}

// parseRealtimeAudioCommand validates and decodes a pcmBase64 audio command.
// The decoded payload is capped at 64 KiB.
func parseRealtimeAudioCommand(cmd stdinCommand) (data []byte, errorCode string, errorMessage string) {
	raw := strings.TrimSpace(cmd.PCMBase64)
	if raw == "" {
		return nil, "host/invalid_input", "pcmBase64 is required"
	}
	if len(raw) > base64.StdEncoding.EncodedLen(maxRealtimeAudioDecodedBytes) {
		return nil, "host/invalid_input", fmt.Sprintf("audio frame exceeds %d decoded bytes", maxRealtimeAudioDecodedBytes)
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, "host/invalid_input", "pcmBase64 is not valid base64"
	}
	if len(decoded) == 0 {
		return nil, "host/invalid_input", "audio frame is empty"
	}
	if len(decoded) > maxRealtimeAudioDecodedBytes {
		return nil, "host/invalid_input", fmt.Sprintf("audio frame exceeds %d decoded bytes", maxRealtimeAudioDecodedBytes)
	}
	return decoded, "", ""
}

// parseRealtimePlaybackCommand validates a playback acknowledgement command.
func parseRealtimePlaybackCommand(cmd stdinCommand) (parsed realtimePlaybackCommand, errorCode string, errorMessage string) {
	parsed = realtimePlaybackCommand{
		Kind:          strings.ToLower(strings.TrimSpace(cmd.Kind)),
		RunID:         strings.TrimSpace(cmd.RunID),
		TurnID:        strings.TrimSpace(cmd.TurnID),
		ChunkID:       strings.TrimSpace(cmd.ChunkID),
		PlayedAudioMs: cmd.PlayedAudioMs,
	}
	switch parsed.Kind {
	case "chunk":
		if parsed.RunID == "" || parsed.TurnID == "" || parsed.ChunkID == "" {
			return realtimePlaybackCommand{}, "host/invalid_input", "runId, turnId and chunkId are required for playback chunk"
		}
	case "completed":
		if parsed.RunID == "" || parsed.TurnID == "" {
			return realtimePlaybackCommand{}, "host/invalid_input", "runId and turnId are required for playback completed"
		}
	case "stopped":
		if parsed.RunID == "" || parsed.TurnID == "" {
			return realtimePlaybackCommand{}, "host/invalid_input", "runId and turnId are required for playback stopped"
		}
		if parsed.PlayedAudioMs < 0 {
			return realtimePlaybackCommand{}, "host/invalid_input", "playedAudioMs must not be negative"
		}
	default:
		return realtimePlaybackCommand{}, "host/invalid_input", "playback kind must be chunk, completed or stopped"
	}
	return parsed, "", ""
}

func realtimeErrorReason(err error) string {
	if err == nil {
		return ""
	}
	var rtErr *realtimelink.Error
	if errors.As(err, &rtErr) && strings.TrimSpace(rtErr.Code) != "" {
		return safeText(rtErr.Code, 80)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "unavailable"
	}
}

func realtimeSetupErrorCode(err error) string {
	if err == nil {
		return "host/realtime_failed"
	}
	if errors.Is(err, agentbackend.ErrCredentialMissing) {
		return "realtime/credential_missing"
	}
	var rtErr *realtimelink.Error
	if errors.As(err, &rtErr) && strings.TrimSpace(rtErr.Code) != "" {
		return safeText(rtErr.Code, 80)
	}
	return "host/realtime_failed"
}

// runInteractiveRealtimeMode runs the full-duplex foreground + audio-track I/O
// loop on top of realtimelink.Bridge while the existing agentbackend remains
// the background TaskOperator for ocu_run_task/ocu_get_status/ocu_stop.
func runInteractiveRealtimeMode(env *hostModeEnv, stdin io.Reader, opts realtimeModeOptions) int {
	var (
		bridge      *realtimelink.Bridge
		operator    *realtimelink.BackendTaskOperator
		audioCancel context.CancelFunc
		audioWG     sync.WaitGroup
		cleanupOnce sync.Once
	)
	cleanup := func(reason string) {
		cleanupOnce.Do(func() {
			if bridge != nil {
				closeCtx, cancel := context.WithTimeout(context.Background(), interactiveCleanupTimeout)
				_ = bridge.Close(closeCtx, reason)
				cancel()
			}
			if operator != nil {
				operator.Close()
			}
			if audioCancel != nil {
				audioCancel()
			}
			audioWG.Wait()
			if env != nil {
				env.cleanup()
			}
		})
	}
	fail := func(code, message string) int {
		cleanup("host_error")
		if env != nil && env.fail != nil {
			return env.fail(code, message)
		}
		emit("error code=%s", safeText(code, 80))
		return 1
	}

	model := realtimeResolvedModel(opts.provider, opts.model)
	baseResult := env.baseResult
	baseResult.Provider = opts.provider
	baseResult.Model = model
	emitResult := func(res hostResult) {
		res = env.finalizeResult(res)
		env.writeResult(res)
		if line, err := hostResultLine(res); err == nil {
			emitRawLine("RESULT " + line)
		}
	}
	errorResult := func(code, message string) hostResult {
		res := baseResult
		res.ErrorCode = code
		res.ErrorMessage = safeText(message, 400)
		return res
	}

	operator, err := realtimelink.NewBackendTaskOperator(env.backend, env.turnResults)
	if err != nil {
		return fail("host/realtime_failed", err.Error())
	}
	credential, err := agentbackend.ModelConfig{
		Provider:      opts.provider,
		Model:         opts.model,
		Endpoint:      opts.endpoint,
		CredentialEnv: opts.credentialEnv,
	}.ResolveCredential(os.LookupEnv)
	if err != nil {
		return fail("realtime/credential_missing", err.Error())
	}
	provider, err := newRealtimeProvider(opts.provider, opts.endpoint, opts.audio)
	if err != nil {
		return fail("host/realtime_failed", err.Error())
	}

	// Hold provider events until CAPABILITIES/ready have been emitted so the
	// initial output order is deterministic.
	var eventGate sync.Mutex
	eventGate.Lock()
	bridge, err = realtimelink.NewBridge(realtimelink.BridgeConfig{
		Provider: provider,
		Operator: operator,
		Session: realtimelink.RealtimeSessionConfig{
			Model:        model,
			Endpoint:     opts.endpoint,
			Credential:   credential,
			Instructions: opts.instructions,
			Audio: realtimelink.RealtimeAudioConfig{
				Enabled:            opts.audio,
				InputSampleRateHz:  realtimelink.AudioSampleRateInput16K,
				OutputSampleRateHz: realtimelink.AudioSampleRateOutput48K,
			},
		},
		OnEvent: func(ev realtimelink.RealtimeEvent) {
			eventGate.Lock()
			defer eventGate.Unlock()
			emitRealtimeEvent(ev)
		},
	})
	if err == nil {
		err = bridge.Start(env.ctx)
	}
	if err != nil {
		eventGate.Unlock()
		return fail(realtimeSetupErrorCode(err), err.Error())
	}
	caps := bridge.Capabilities()
	emitRealtimeCapabilities(opts.provider, model, caps)
	emit("ready")
	eventGate.Unlock()

	audioCtx, cancelAudio := context.WithCancel(env.ctx)
	audioCancel = cancelAudio
	if chunks := bridge.AudioChunks(); chunks != nil {
		audioWG.Add(1)
		go func(ctx context.Context, source <-chan realtimelink.RealtimeAudioChunk) {
			defer audioWG.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case chunk, ok := <-source:
					if !ok {
						return
					}
					emitRealtimeAudioChunk(chunk)
				}
			}
		}(audioCtx, chunks)
	}
	if stops := bridge.AudioStops(); stops != nil {
		audioWG.Add(1)
		go func(ctx context.Context, source <-chan realtimelink.RealtimeAudioStop) {
			defer audioWG.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case stop, ok := <-source:
					if !ok {
						return
					}
					emitRealtimeAudioStop(stop)
				}
			}
		}(audioCtx, stops)
	}

	if strings.TrimSpace(opts.initialTask) != "" {
		text, code, message := parseInteractiveTaskCommand(stdinCommand{Type: "task", Task: opts.initialTask})
		if code != "" {
			emitResult(errorResult(code, message))
		} else if err := bridge.SendUserText(text); err != nil {
			emitResult(errorResult("host/submit_failed", realtimeErrorReason(err)))
		} else {
			emit("submitted")
		}
	}

	lines := readStdinLines(stdin, maxStdinLineBytes)
	for {
		select {
		case <-env.ctx.Done():
			cleanup("host_cancelled")
			return 0
		case line, ok := <-lines:
			if !ok {
				cleanup("user_quit")
				return 0
			}
			if line.err != nil {
				emitResult(errorResult("host/invalid_input", line.err.Error()))
				cleanup("user_quit")
				return 1
			}
			raw := strings.TrimSpace(line.text)
			if raw == "" {
				continue
			}
			var cmd stdinCommand
			if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
				emitResult(errorResult("host/invalid_input", "invalid JSON command"))
				continue
			}
			switch strings.ToLower(strings.TrimSpace(cmd.Type)) {
			case "task", "text":
				text, code, message := parseInteractiveTaskCommand(cmd)
				if code != "" {
					emitResult(errorResult(code, message))
					continue
				}
				if err := bridge.SendUserText(text); err != nil {
					emitResult(errorResult("host/submit_failed", realtimeErrorReason(err)))
					continue
				}
				emit("submitted")
			case "audio":
				if !opts.audio || !caps.AudioInput {
					emit("audio_rejected reason=audio_disabled")
					continue
				}
				data, code, message := parseRealtimeAudioCommand(cmd)
				if code != "" {
					emitResult(errorResult(code, message))
					continue
				}
				if err := bridge.SendAudioFrame(realtimelink.RealtimeAudioFrame{
					Data:         data,
					SampleRateHz: realtimelink.AudioSampleRateInput16K,
					Channels:     1,
					Format:       realtimelink.AudioFormatPCM16,
				}); err != nil {
					emit("audio_rejected reason=%s", realtimeErrorReason(err))
				}
			case "cancel":
				err := bridge.CancelResponse("user_cancel")
				cancelCtx, cancel := context.WithTimeout(context.Background(), interactiveCancelTimeout)
				_ = operator.CancelTask(cancelCtx)
				cancel()
				if err != nil {
					emit("cancel_rejected reason=%s", realtimeErrorReason(err))
				} else {
					emit("cancel_requested")
				}
			case "playback":
				parsed, code, message := parseRealtimePlaybackCommand(cmd)
				if code != "" {
					emitResult(errorResult(code, message))
					continue
				}
				var err error
				switch parsed.Kind {
				case "chunk":
					err = bridge.ReportPlaybackChunk(parsed.RunID, parsed.TurnID, parsed.ChunkID)
				case "completed":
					err = bridge.ReportPlaybackCompleted(parsed.RunID, parsed.TurnID)
				case "stopped":
					err = bridge.ReportPlaybackStopped(parsed.RunID, parsed.TurnID, parsed.PlayedAudioMs)
				}
				if err != nil {
					emit("playback_rejected reason=%s", realtimeErrorReason(err))
				}
			case "quit":
				cleanup("user_quit")
				return 0
			default:
				emitResult(errorResult("host/invalid_command", "unsupported command type"))
			}
		}
	}
}
