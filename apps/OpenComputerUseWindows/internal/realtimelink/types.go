// Package realtimelink is the Phase 1 host-side bridge between a full-duplex
// realtime model provider and the existing half-duplex Skydive agentbackend.
// The realtime model only receives three narrow tools (ocu_run_task,
// ocu_get_status, ocu_stop); all OS side effects stay inside agentbackend's
// observe/action/consent path.
package realtimelink

import (
	"context"
	"encoding/json"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

const (
	StatusAvailable   = "available"
	StatusDegraded    = "degraded"
	StatusUnavailable = "unavailable"

	TransportWS     = "ws"
	TransportWebRTC = "webrtc"

	ToolModeSync        = "sync"
	ToolModeAsyncQuery  = "async_query"
	ToolModeAsyncEffect = "async_effect"

	EventSessionReady        = "session.ready"
	EventUserTranscript      = "user.transcript"
	EventAssistantText       = "assistant.text"
	EventToolCall            = "tool.call"
	EventToolCancel          = "tool.cancel"
	EventResponseInterrupted = "response.interrupted"
	EventUsage               = "usage"
	EventError               = "error"
	EventSessionClosed       = "session.closed"

	TaskStatusAccepted   = "accepted"
	TaskStatusRunning    = "running"
	TaskStatusCompleted  = "completed"
	TaskStatusFailed     = "failed"
	TaskStatusCancelled  = "cancelled"
	TaskStatusDenied     = "denied"
	TaskStatusAlreadyRun = "already_running"
	TaskStatusIdle       = "idle"
)

const (
	ToolRunTask   = "ocu_run_task"
	ToolGetStatus = "ocu_get_status"
	ToolStop      = "ocu_stop"

	VideoCodecH264AnnexB = "h264_annexb"
	VideoCodecJPEG       = "jpeg"

	AudioFormatPCM16         = "pcm16"
	AudioSampleRateInput16K  = 16000
	AudioSampleRateOutput48K = 48000

	SourceScreen = "screen"
	SourceCamera = "camera"

	DefaultMaxResultChars = 2000
	MinMaxResultChars     = 256
	MaxMaxResultChars     = 4096
	MaxObjectiveChars     = 4000
	MaxTrackedCallIDs     = 256
	MaxToolQueue          = 64
)

// Error is a provider/adapter error with a stable, sanitized error code.
// Message must never contain credentials, prompts, screen content or raw
// provider payloads; adapters keep it short and safe for diagnostics.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// RealtimeCapabilities is the honest provider capability declaration. The
// bridge never upgrades an unavailable/degraded provider to available.
type RealtimeCapabilities struct {
	Status            string   `json:"status"`
	Reason            string   `json:"reason,omitempty"`
	Transport         string   `json:"transport"`
	VideoInput        bool     `json:"videoInput"`
	VideoCodecs       []string `json:"videoCodecs,omitempty"`
	MaxVideoFps       int      `json:"maxVideoFps,omitempty"`
	AudioInput        bool     `json:"audioInput"`
	AudioOutput       bool     `json:"audioOutput"`
	Tools             bool     `json:"tools"`
	AsyncTools        bool     `json:"asyncTools,omitempty"`
	Delegation        bool     `json:"delegation,omitempty"`
	MaxSessionMinutes int      `json:"maxSessionMinutes,omitempty"`
	Region            string   `json:"region,omitempty"`
	Limitations       []string `json:"limitations,omitempty"`
}

// RealtimeVideoConfig describes the bounded uplink media configuration. The
// Phase 1 bridge does not itself encode or upload media; adapters use this
// config when they implement the realtime provider session.
type RealtimeVideoConfig struct {
	Source            string `json:"source,omitempty"`
	Codec             string `json:"codec,omitempty"`
	MaxFps            int    `json:"maxFps,omitempty"`
	MaxWidth          int    `json:"maxWidth,omitempty"`
	MaxHeight         int    `json:"maxHeight,omitempty"`
	MaxBytesPerSecond int    `json:"maxBytesPerSecond,omitempty"`
}

// RealtimeAudioConfig is reserved for audio phase 6. Phase 1 requires it to
// stay disabled.
type RealtimeAudioConfig struct {
	Enabled            bool `json:"enabled,omitempty"`
	InputSampleRateHz  int  `json:"inputSampleRateHz,omitempty"`
	OutputSampleRateHz int  `json:"outputSampleRateHz,omitempty"`
}

// RealtimeToolSpec is a provider-agnostic function tool definition.
type RealtimeToolSpec struct {
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Parameters    map[string]any `json:"parameters,omitempty"`
	ExecutionMode string         `json:"executionMode,omitempty"`
	ReadOnly      bool           `json:"readOnly,omitempty"`
}

// RealtimeSessionConfig is passed to RealtimeProvider.Open.
type RealtimeSessionConfig struct {
	Model        string
	Endpoint     string
	Credential   agentbackend.Secret
	Instructions string
	Tools        []RealtimeToolSpec
	Video        RealtimeVideoConfig
	Audio        RealtimeAudioConfig
	MaxDuration  time.Duration
}

// RealtimeToolResult is the bounded output sent back to the realtime model for
// one tool call.
type RealtimeToolResult struct {
	CallID string `json:"callId"`
	Output string `json:"output"`
}

// RealtimeUsage is a bounded, non-sensitive usage summary.
type RealtimeUsage struct {
	InputTokens    int64 `json:"inputTokens,omitempty"`
	OutputTokens   int64 `json:"outputTokens,omitempty"`
	TotalMs        int64 `json:"totalMs,omitempty"`
	AudioMs        int64 `json:"audioMs,omitempty"`
	VideoMs        int64 `json:"videoMs,omitempty"`
	StandbyAudioMs int64 `json:"standbyAudioMs,omitempty"`
	StandbyVideoMs int64 `json:"standbyVideoMs,omitempty"`
	WebSearchCount int64 `json:"webSearchCount,omitempty"`
}

// RealtimeVideoFrame is one encoded video frame ready for provider uplink.
// Data is memory-only and must never be logged or persisted by adapters.
type RealtimeVideoFrame struct {
	Source         string
	Codec          string
	Data           []byte
	KeyFrame       bool
	CaptureSamples uint64
}

// VideoFrameSender is an optional session interface implemented by adapters
// that can upload encoded video frames. The bridge and Phase 1 tests do not
// require it; media uplink/host wiring can type-assert for it.
type VideoFrameSender interface {
	SendVideoFrame(frame RealtimeVideoFrame) error
}

// VideoStreamController is an optional session interface for providers that
// have an explicit video on/off control (MOSS video.state). Turning video off
// must stop sending frames and, where the provider bills by switch state,
// leave the billable video tier.
type VideoStreamController interface {
	SetVideoEnabled(enabled bool) error
}

// RealtimeAudioFrame is one encoded/raw audio frame ready for provider uplink.
// Phase 6 host capture is not implemented yet; this type lets adapters and a
// future audio pipeline share one bounded, memory-only representation.
type RealtimeAudioFrame struct {
	Data         []byte
	SampleRateHz int
	Channels     int
	Format       string // pcm16 (s16le); default
}

// RealtimeAudioChunk is one downstream audio chunk paired with provider
// identifiers so a player can report actual playback progress.
type RealtimeAudioChunk struct {
	RunID        string
	TurnID       string
	ChunkID      string
	SampleRateHz int
	Channels     int
	Format       string
	DurationMs   int
	Data         []byte
}

// RealtimeAudioStop tells the audio player to stop and clear queued audio for
// one reply (or all replies when RunID/TurnID are empty).
type RealtimeAudioStop struct {
	RunID  string
	TurnID string
	Reason string
}

// AudioFrameSender is an optional session interface implemented by adapters
// that upload upstream audio frames.
type AudioFrameSender interface {
	SendAudioFrame(frame RealtimeAudioFrame) error
}

// AudioChunkSource is an optional session interface exposing bounded downstream
// audio chunks. It is separate from Events so the bridge event loop never
// consumes or blocks audio playback.
type AudioChunkSource interface {
	AudioChunks() <-chan RealtimeAudioChunk
}

// AudioStopSource is an optional session interface exposing playback stop
// notifications (provider response.audio.stop / interruption).
type AudioStopSource interface {
	AudioStops() <-chan RealtimeAudioStop
}

// AudioPlaybackReporter is an optional session interface for providers that
// require playback acknowledgements based on actual player progress.
type AudioPlaybackReporter interface {
	ReportPlaybackChunk(runID, turnID, chunkID string) error
	ReportPlaybackCompleted(runID, turnID string) error
	ReportPlaybackStopped(runID, turnID string, playedAudioMs int) error
}

// RealtimeEvent is one normalized provider event. Text fields must already be
// redacted/bounded by the adapter; the bridge never logs them.
type RealtimeEvent struct {
	Kind      string
	CallID    string
	Name      string
	Args      json.RawMessage
	Mode      string
	ReadOnly  bool
	Text      string
	Usage     *RealtimeUsage
	ErrorCode string
	At        time.Time
}

// RealtimeSession is one active provider session. Events must be delivered on
// a bounded channel; the bridge reads it without blocking on tool execution.
type RealtimeSession interface {
	SendUserText(text string) error
	SendToolResult(callID string, result RealtimeToolResult) error
	CancelResponse(reason string) error
	Close(reason string) error
	Events() <-chan RealtimeEvent
}

// TaskResultDeliverer is an optional interface a session can implement to
// receive bounded background-task results. If not implemented, the bridge
// falls back to SendUserText with a clearly marked, bounded summary.
type TaskResultDeliverer interface {
	DeliverTaskResult(taskID string, result TaskResult) error
}

// RealtimeProvider opens realtime model sessions.
type RealtimeProvider interface {
	Name() string
	Capabilities() RealtimeCapabilities
	Open(ctx context.Context, cfg RealtimeSessionConfig) (RealtimeSession, error)
}

// TaskStatus is a sanitized background-task status summary. It never includes
// prompts, screen content, action text or credentials.
type TaskStatus struct {
	TaskID          string `json:"taskId,omitempty"`
	State           string `json:"state,omitempty"`
	TurnStatus      string `json:"turnStatus,omitempty"`
	QueuedInputs    int    `json:"queuedInputs,omitempty"`
	AwaitingConsent bool   `json:"awaitingConsent,omitempty"`
	HasActiveAction bool   `json:"hasActiveAction,omitempty"`
}

// TaskResult is one completed background-task result. The bridge bounds
// FinalAnswer/ErrorMessage before forwarding them to the foreground model.
type TaskResult struct {
	Status       string `json:"status"`
	FinalAnswer  string `json:"finalAnswer,omitempty"`
	ErrorCode    string `json:"errorCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// TaskOperator is the narrow interface the bridge uses to delegate tasks to
// the existing agentbackend (or a test double). It cannot submit raw OS actions.
type TaskOperator interface {
	SubmitTask(ctx context.Context, objective string) error
	CancelTask(ctx context.Context) error
	Status() TaskStatus
	Results() <-chan TaskResult
}
