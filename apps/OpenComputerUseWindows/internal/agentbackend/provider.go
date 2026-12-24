package agentbackend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// DefaultCredentialEnv is the fallback environment variable checked when a
// model config does not name one and the provider has no specific default.
const DefaultCredentialEnv = "OCU_MODEL_API_KEY"

// Secret wraps a credential value. Its String, GoString and JSON marshaling
// methods always redact the value; call Reveal only at the point of use.
type Secret string

// IsEmpty reports whether the secret is unset.
func (s Secret) IsEmpty() bool { return s == "" }

// Reveal returns the raw secret value. Callers must never log or persist it.
func (s Secret) Reveal() string { return string(s) }

// String redacts the secret.
func (s Secret) String() string {
	if s == "" {
		return ""
	}
	return "[REDACTED]"
}

// GoString redacts the secret for %#v formatting.
func (s Secret) GoString() string {
	return `agentbackend.Secret("[REDACTED]")`
}

// MarshalJSON always emits a redacted placeholder.
func (s Secret) MarshalJSON() ([]byte, error) {
	if s == "" {
		return []byte("null"), nil
	}
	return []byte(`"[REDACTED]"`), nil
}

// UnmarshalJSON reads a local-config credential value. The redacted
// placeholder is treated as unset.
func (s *Secret) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*s = ""
		return nil
	}
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v == "[REDACTED]" {
		*s = ""
		return nil
	}
	*s = Secret(v)
	return nil
}

// ModelConfig is the local model provider configuration. Status surfaces show
// only EffectiveDisplayName; credentials are read from local config or an
// environment variable and are never emitted in status/events/errors.
type ModelConfig struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	DisplayName   string `json:"displayName,omitempty"`
	Endpoint      string `json:"endpoint,omitempty"`
	CredentialEnv string `json:"credentialEnv,omitempty"`
	Credential    Secret `json:"credential,omitempty"`
}

// IsConfigured reports whether the minimum provider/model fields are present.
func (c ModelConfig) IsConfigured() bool {
	return strings.TrimSpace(c.Provider) != "" && strings.TrimSpace(c.Model) != ""
}

// EffectiveDisplayName returns the human-facing model name shown in status.
func (c ModelConfig) EffectiveDisplayName() string {
	if name := strings.TrimSpace(c.DisplayName); name != "" {
		return name
	}
	provider := strings.TrimSpace(c.Provider)
	model := strings.TrimSpace(c.Model)
	switch {
	case provider != "" && model != "":
		return provider + "/" + model
	case model != "":
		return model
	default:
		return provider
	}
}

// DefaultCredentialEnvName returns the provider-specific default environment
// variable used when ModelConfig.CredentialEnv is empty.
func DefaultCredentialEnvName(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return "OPENAI_API_KEY"
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "google", "gemini":
		return "GEMINI_API_KEY"
	default:
		return DefaultCredentialEnv
	}
}

// ResolveCredential resolves a credential from local config first, then from
// the configured (or provider-default) environment variable via getenv. getenv
// nil uses os.LookupEnv.
func (c ModelConfig) ResolveCredential(getenv func(string) (string, bool)) (Secret, error) {
	if !c.Credential.IsEmpty() {
		return c.Credential, nil
	}
	envName := strings.TrimSpace(c.CredentialEnv)
	if envName == "" {
		envName = DefaultCredentialEnvName(c.Provider)
	}
	if getenv == nil {
		getenv = os.LookupEnv
	}
	if value, ok := getenv(envName); ok {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return Secret(trimmed), nil
		}
	}
	return "", fmt.Errorf("%w: environment variable %s is not set and local config has no credential", ErrCredentialMissing, envName)
}

// ModelProvider performs one step of model inference. Implementations may be
// step-based or streaming internally, but each Generate call returns one
// structured ProviderTurn. Generate must honor ctx cancellation where possible;
// if it returns after cancellation, the backend discards the late response.
type ModelProvider interface {
	Generate(ctx context.Context, req ProviderRequest) (ProviderTurn, error)
}

// ContextItemKind identifies a model context item.
type ContextItemKind string

const (
	ContextObservation        ContextItemKind = "observation"
	ContextObservationHistory ContextItemKind = "observation_history"
	ContextImages             ContextItemKind = "images"
	ContextAction             ContextItemKind = "action"
	ContextActionResult       ContextItemKind = "action_result"
	ContextOverlayResult      ContextItemKind = "overlay_result"
	ContextBatchResult        ContextItemKind = "batch_result"
	ContextToolError          ContextItemKind = "tool_error"
)

// ContextItem is a single turn-local context entry. Items are never copied
// across turns and never appear in status snapshots/events.
type ContextItem struct {
	Kind          ContextItemKind `json:"kind"`
	Observation   *Observation    `json:"-"`
	Images        []ImageRef      `json:"-"`
	ImageMeta     *ImagePullMeta  `json:"-"`
	FramePush     *FramePushMeta  `json:"-"`
	Action        *Action         `json:"-"`
	ActionResult  *ActionResult   `json:"-"`
	OverlayResult *OverlayResult  `json:"-"`
	BatchResult   *BatchResult    `json:"-"`
	ToolError     *ToolError      `json:"-"`
}

// BatchStepResult is the per-step outcome of one action in a batch. Index is
// 1-based. Status is the ActionResult status or "not_started" for steps that
// were never submitted. Error messages are model context only and never
// include typed text or credentials.
type BatchStepResult struct {
	Index        int            `json:"index"`
	ActionID     string         `json:"actionId"`
	Type         ActionType     `json:"type"`
	Status       string         `json:"status"`
	Delivery     DeliveryStatus `json:"delivery"`
	ErrorCode    string         `json:"errorCode,omitempty"`
	ErrorMessage string         `json:"errorMessage,omitempty"`
}

// BatchResult aggregates one ordered action batch. Status is "completed" when
// every step was delivered, "partial" when some steps were delivered before a
// stop, and "failed" when no step was delivered. StoppedAt is the 1-based step
// that stopped the batch and is 0 when all steps were delivered.
type BatchResult struct {
	Status       string            `json:"status"`
	Total        int               `json:"total"`
	Delivered    int               `json:"delivered"`
	StoppedAt    int               `json:"stoppedAt,omitempty"`
	ErrorCode    string            `json:"errorCode,omitempty"`
	ErrorMessage string            `json:"errorMessage,omitempty"`
	Steps        []BatchStepResult `json:"steps"`
}

// ProviderUsage is optional token usage reported by a provider step.
type ProviderUsage struct {
	InputTokens  int64 `json:"inputTokens,omitempty"`
	OutputTokens int64 `json:"outputTokens,omitempty"`
}

// ProviderRequest is the context for one model step. Input, Context and
// Credential are sensitive and must not be logged by providers.
type ProviderRequest struct {
	TurnID       uint64        `json:"turnId"`
	Input        string        `json:"-"`
	Instructions string        `json:"-"`
	Model        string        `json:"model"`
	Endpoint     string        `json:"endpoint,omitempty"`
	Credential   Secret        `json:"-"`
	Context      []ContextItem `json:"-"`
	// OnPhase optionally receives streaming phase observations (waiting_ft
	// before/at request submission, thinking on reasoning/content delta,
	// designing_action on tool-call/action deltas). The zero value is nil and
	// providers must treat it as optional.
	OnPhase PhaseObserver `json:"-"`
}

// ToolError reports a model tool call that could not be parsed or validated.
// It is fed back to the model as context so it can retry with corrected
// arguments instead of aborting the turn as a provider failure.
type ToolError struct {
	Tool    string `json:"tool,omitempty"`
	Message string `json:"message"`
}

// ProviderTurn is the structured output of one model step. Exactly one of
// Action, Actions, ObserveWindow, RequestImages, Overlay, ToolError or a non-empty FinalAnswer
// must be set. Actions is an ordered batch of actions executed sequentially in
// one step.
type ProviderTurn struct {
	ObserveWindow *ObserveWindowRequest `json:"observeWindow,omitempty"`
	Action        *Action               `json:"action,omitempty"`
	Actions       []Action              `json:"actions,omitempty"`
	RequestImages *ImageRequest         `json:"requestImages,omitempty"`
	Overlay       *OverlayMessage       `json:"overlay,omitempty"`
	ToolError     *ToolError            `json:"toolError,omitempty"`
	FinalAnswer   string                `json:"finalAnswer,omitempty"`
	// ScreenSummary is a bounded model-generated description of the latest
	// screenshot (current observation). The backend stores it on that
	// observation before sealing it into history.
	ScreenSummary string          `json:"-"`
	Usage         *ProviderUsage  `json:"usage,omitempty"`
	Timing        *ProviderTiming `json:"timing,omitempty"`
}

// ObserveWindowRequest selects an application listed by the current desktop observation.
type ObserveWindowRequest struct {
	SnapshotID string `json:"snapshotId"`
	WindowID   int64  `json:"windowId"`
}

// TurnResult is delivered to the trusted host callback (Options.OnTurnResult).
// FinalAnswer can contain model/user text and must not be forwarded to status
// surfaces or logs unredacted.
type TurnResult struct {
	TurnID      uint64       `json:"turnId"`
	Status      TurnStatus   `json:"status"`
	FinalAnswer string       `json:"finalAnswer,omitempty"`
	Error       *AgentError  `json:"error,omitempty"`
	Metrics     *TurnMetrics `json:"metrics,omitempty"`
}
