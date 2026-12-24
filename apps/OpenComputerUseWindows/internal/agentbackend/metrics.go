package agentbackend

import (
	"math"
	"time"
)

// ProviderTiming records non-sensitive latency measurements for one model
// request. TTFTMs is measured from just before the HTTP request is dispatched
// to the first non-empty streaming token delta (including reasoning_content or
// a tool_calls delta). FirstContentMs measures to the first non-reasoning
// output delta (content or tool_calls). A non-streaming fallback reports
// Streamed=false and leaves TTFTMs/FirstContentMs unset.
type ProviderTiming struct {
	HeadersMs      float64 `json:"headersMs,omitempty"`
	TTFTMs         float64 `json:"ttftMs,omitempty"`
	FirstContentMs float64 `json:"firstContentMs,omitempty"`
	TotalMs        float64 `json:"totalMs,omitempty"`
	Streamed       bool    `json:"streamed,omitempty"`
}

// ProviderStepMetrics records one model step. TotalMs is measured by the
// backend around Provider.Generate; TTFTMs/FirstContentMs come from the
// provider's timing report when available.
type ProviderStepMetrics struct {
	Step           int     `json:"step"`
	Kind           string  `json:"kind"`
	TTFTMs         float64 `json:"ttftMs,omitempty"`
	FirstContentMs float64 `json:"firstContentMs,omitempty"`
	HeadersMs      float64 `json:"headersMs,omitempty"`
	TotalMs        float64 `json:"totalMs"`
	Streamed       bool    `json:"streamed,omitempty"`
	InputTokens    int64   `json:"inputTokens,omitempty"`
	OutputTokens   int64   `json:"outputTokens,omitempty"`
	PushedFrames   int     `json:"pushedFrames,omitempty"`
	PushedBytes    int64   `json:"pushedBytes,omitempty"`
}

// ActionMetrics records operation latency and a sanitized lifecycle summary for
// one structured action. It never contains prompts, observations, typed text,
// raw key characters or raw action target/params maps; TargetSummary and
// ParamsSummary contain only allowlisted structural fields and lengths.
//
// SubmitMs measures the adapter's SubmitAction call (stream append/finish and
// waiting for either consent.required or an immediate result). ConsentWaitMs
// measures the subsequent time spent awaiting a human consent decision and
// final action result when consent was required; it includes human dialog
// time. TotalMs measures from just before SubmitAction until the final action
// result (including any consent wait). The runtime does not emit a separate
// post-approval timestamp, so post-approval input injection cannot be isolated
// from ConsentWaitMs.
type ActionMetrics struct {
	Step            int     `json:"step"`
	ActionID        string  `json:"actionId,omitempty"`
	Type            string  `json:"type"`
	BatchIndex      int     `json:"batchIndex,omitempty"`
	BatchSize       int     `json:"batchSize,omitempty"`
	Status          string  `json:"status,omitempty"`
	Delivery        string  `json:"delivery,omitempty"`
	TargetKind      string  `json:"targetKind,omitempty"`
	TargetSummary   string  `json:"targetSummary,omitempty"`
	ParamsSummary   string  `json:"paramsSummary,omitempty"`
	ErrorCode       string  `json:"errorCode,omitempty"`
	ErrorMessage    string  `json:"errorMessage,omitempty"`
	WindowDiscovery string  `json:"windowDiscovery,omitempty"`
	BoundWindowID   int64   `json:"boundWindowId,omitempty"`
	SubmitMs        float64 `json:"submitMs,omitempty"`
	ConsentRequired bool    `json:"consentRequired,omitempty"`
	ConsentWaitMs   float64 `json:"consentWaitMs,omitempty"`
	TotalMs         float64 `json:"totalMs"`
}

// ActionEvent is a sanitized action lifecycle record for diagnostics/logging.
// Phase is "started" (before SubmitAction) or "finished" (after the action
// resolved or failed). It carries the same allowlisted summary as ActionMetrics.
type ActionEvent struct {
	Phase string
	ActionMetrics
}

// TurnMetrics is the non-sensitive latency summary attached to trusted
// TurnResult values. It never contains prompts, observations, action params or
// model text.
type TurnMetrics struct {
	TurnDurationMs             float64               `json:"turnDurationMs"`
	Observations               int                   `json:"observations,omitempty"`
	ObservationTotalMs         float64               `json:"observationTotalMs,omitempty"`
	ObservationMaxMs           float64               `json:"observationMaxMs,omitempty"`
	ObserveRetries             int                   `json:"observeRetries,omitempty"`
	ImageRequests              int                   `json:"imageRequests,omitempty"`
	ImageTotalMs               float64               `json:"imageTotalMs,omitempty"`
	ImageMaxMs                 float64               `json:"imageMaxMs,omitempty"`
	ImageRetries               int                   `json:"imageRetries,omitempty"`
	FramePushMode              string                `json:"framePushMode,omitempty"`
	FramePushes                int                   `json:"framePushes,omitempty"`
	FramePushFrames            int                   `json:"framePushFrames,omitempty"`
	FramePushBytes             int64                 `json:"framePushBytes,omitempty"`
	FramePushSkippedDuplicates int                   `json:"framePushSkippedDuplicates,omitempty"`
	FramePushOmittedFrames     int                   `json:"framePushOmittedFrames,omitempty"`
	FramePushDegraded          int                   `json:"framePushDegraded,omitempty"`
	FramePushNewestOverBudget  int                   `json:"framePushNewestOverBudget,omitempty"`
	FramePushTotalMs           float64               `json:"framePushTotalMs,omitempty"`
	StaleObservationsDropped   int                   `json:"staleObservationsDropped,omitempty"`
	StaleFramesDropped         int                   `json:"staleFramesDropped,omitempty"`
	ObservationFreshMs         float64               `json:"observationFreshMs,omitempty"`
	ProviderSteps              []ProviderStepMetrics `json:"providerSteps,omitempty"`
	Actions                    []ActionMetrics       `json:"actions,omitempty"`
	ActionTotalMs              float64               `json:"actionTotalMs,omitempty"`
	ConsentWaitTotalMs         float64               `json:"consentWaitTotalMs,omitempty"`
}

func durationMillis(d time.Duration) float64 {
	if d < 0 {
		return 0
	}
	return math.Round(float64(d)/float64(time.Microsecond)) / 1000
}

func roundMillis(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func recordLatency(count *int, total *float64, max *float64, d time.Duration) {
	ms := roundMillis(durationMillis(d))
	*count = *count + 1
	*total = roundMillis(*total + ms)
	if ms > *max {
		*max = ms
	}
}

func cloneTurnMetrics(in *TurnMetrics) *TurnMetrics {
	if in == nil {
		return nil
	}
	out := *in
	if len(in.ProviderSteps) > 0 {
		out.ProviderSteps = append([]ProviderStepMetrics(nil), in.ProviderSteps...)
	}
	if len(in.Actions) > 0 {
		out.Actions = append([]ActionMetrics(nil), in.Actions...)
	}
	return &out
}
