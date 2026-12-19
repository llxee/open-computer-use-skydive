package agentbackend

import (
	"errors"
	"fmt"
)

// ErrorCode identifies a stable, non-sensitive agent backend error class.
type ErrorCode string

const (
	CodeUnconfigured          ErrorCode = "agent/unconfigured"
	CodeUnavailable           ErrorCode = "agent/unavailable"
	CodeClosed                ErrorCode = "agent/closed"
	CodeInvalidInput          ErrorCode = "agent/invalid_input"
	CodeQueueFull             ErrorCode = "agent/queue_full"
	CodeMaxSteps              ErrorCode = "agent/max_steps"
	CodeLoopGuard             ErrorCode = "agent/loop_guard"
	CodeProviderError         ErrorCode = "agent/provider_error"
	CodeInvalidResponse       ErrorCode = "agent/invalid_response"
	CodeInvalidAction         ErrorCode = "agent/invalid_action"
	CodeInvalidImageRequest   ErrorCode = "agent/invalid_image_request"
	CodeInvalidOverlay        ErrorCode = "agent/invalid_overlay"
	CodeOverlayUnavailable    ErrorCode = "agent/overlay_unavailable"
	CodeObservationFailed     ErrorCode = "agent/observation_failed"
	CodeImageRequestFailed    ErrorCode = "agent/image_request_failed"
	CodeActionError           ErrorCode = "agent/action_error"
	CodeActionDeliveryUnknown ErrorCode = "agent/action_delivery_unknown"
	CodeRuntimeEventError     ErrorCode = "agent/runtime_event_error"
	CodeCancelled             ErrorCode = "agent/cancelled"
)

// AgentError is a redacted, bounded error surfaced by the agent backend.
// Code is stable; Message never contains secrets, prompts, action text or page
// content.
type AgentError struct {
	Code    ErrorCode
	Message string
}

func (e *AgentError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func newAgentError(code ErrorCode, message string) *AgentError {
	return &AgentError{Code: code, Message: message}
}

// ErrCredentialMissing is returned by ModelConfig.ResolveCredential when no
// credential is present in local config or the selected environment variable.
var ErrCredentialMissing = errors.New("agent/credential_missing")

// ErrInvalidOptions is returned by New when Options are internally inconsistent.
var ErrInvalidOptions = errors.New("agentbackend/invalid_options")
