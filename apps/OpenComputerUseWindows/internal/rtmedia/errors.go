package rtmedia

import (
	"errors"
	"strings"
)

// Structured error codes exported by the rtmedia domain package. They are
// domain-local codes; protocol mapping to v0.2/extension error codes happens at
// the protocol boundary.
const (
	// CodeInvalidScalePercent indicates scalePercent is outside 10..100 or not
	// on the 5-percent step grid.
	CodeInvalidScalePercent = "media/invalid_scale_percent"
	// CodeInvalidMaxFps indicates maxFps is outside 1..30.
	CodeInvalidMaxFps = "media/invalid_max_fps"
	// CodeInvalidBufferConfig indicates a malformed buffer limit.
	CodeInvalidBufferConfig = "media/invalid_buffer_config"
	// CodeConfigConflict indicates a cross-field conflict, most notably
	// bufferMinFps > maxFps.
	CodeConfigConflict = "media/config_conflict"
	// CodeInvalidEncodeOptions indicates malformed encoding options.
	CodeInvalidEncodeOptions = "media/invalid_encode_options"
	// CodeEncodeFailed indicates the stdlib encoder rejected the target image.
	CodeEncodeFailed = "media/encode_failed"
	// CodeInvalidFrame indicates missing or inconsistent frame metadata/data.
	CodeInvalidFrame = "media/invalid_frame"
	// CodeFrameTooLarge indicates a single frame exceeds maxBufferBytes.
	CodeFrameTooLarge = "media/frame_too_large"
	// CodeBufferStopped indicates Push was called after Stop.
	CodeBufferStopped = "media/buffer_stopped"
	// CodeInvalidPullRequest indicates a malformed or unsupported PullRequest.
	CodeInvalidPullRequest = "media/invalid_pull_request"
	// CodeInvalidTurnPolicy indicates an unknown turn preemption policy.
	CodeInvalidTurnPolicy = "media/invalid_turn_policy"
	// CodeInvalidArgument indicates a nil or otherwise invalid constructor
	// argument.
	CodeInvalidArgument = "media/invalid_argument"
)

// Error is the structured error type returned by this package. It never
// carries image bytes, credentials, prompts, or other sensitive payloads.
type Error struct {
	Code    string         `json:"code"`
	Field   string         `json:"field,omitempty"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "rtmedia: error"
	}
	var b strings.Builder
	if e.Code != "" {
		b.WriteString(e.Code)
	} else {
		b.WriteString("rtmedia/error")
	}
	if e.Field != "" {
		b.WriteString(" [")
		b.WriteString(e.Field)
		b.WriteString("]")
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	return b.String()
}

// Is matches errors with the same structured Code, enabling
// errors.Is(err, &rtmedia.Error{Code: rtmedia.CodeConfigConflict}).
func (e *Error) Is(target error) bool {
	if e == nil || target == nil {
		return false
	}
	t, ok := target.(*Error)
	if !ok || t == nil {
		return false
	}
	return t.Code != "" && e.Code == t.Code
}

// ErrorCode extracts the structured code from err, or "" when err is not an
// *Error. It is convenient for protocol and log boundaries.
func ErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e.Code
	}
	return ""
}

func newError(code, field, message string, details map[string]any) *Error {
	return &Error{
		Code:    code,
		Field:   field,
		Message: message,
		Details: details,
	}
}
