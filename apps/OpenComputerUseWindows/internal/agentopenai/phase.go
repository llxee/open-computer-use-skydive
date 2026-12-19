package agentopenai

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

const (
	maxReasoningSummaryBufferBytes = 1024
	thinkingSummaryEmitInterval    = 250 * time.Millisecond
)

// phaseReporter turns streaming provider deltas into bounded phase observer
// events. It never fabricates reasoning text and only exposes a sanitized
// excerpt when the provider supplies reasoning_content and summary is allowed.
type phaseReporter struct {
	observer     agentbackend.PhaseObserver
	allowSummary bool
	credential   string
	now          func() time.Time

	reasoning     string
	lastPhase     agentbackend.ProviderPhase
	lastSummary   string
	lastSummaryAt time.Time
}

func newPhaseReporter(observer agentbackend.PhaseObserver, allowSummary bool, credential string) *phaseReporter {
	return &phaseReporter{
		observer:     observer,
		allowSummary: allowSummary,
		credential:   credential,
		now:          time.Now,
	}
}

func (r *phaseReporter) emit(phase agentbackend.ProviderPhase, summary string) {
	if r == nil || r.observer == nil {
		return
	}
	now := r.now().UTC()
	r.lastPhase = phase
	r.lastSummary = summary
	r.observer(agentbackend.PhaseEvent{
		Phase:           phase,
		ThinkingSummary: summary,
		At:              now,
	})
}

func (r *phaseReporter) WaitingFT() {
	if r == nil {
		return
	}
	if r.lastPhase == agentbackend.PhaseWaitingFT {
		return
	}
	r.emit(agentbackend.PhaseWaitingFT, "")
}

func (r *phaseReporter) currentSummary() string {
	if r == nil || !r.allowSummary || r.reasoning == "" {
		return ""
	}
	return agentbackend.SanitizeThinkingSummary(r.reasoning, agentbackend.DefaultThinkingSummaryMaxRunes, r.credential)
}

func (r *phaseReporter) appendReasoning(delta string) {
	if r == nil || !r.allowSummary || delta == "" {
		return
	}
	if len(r.reasoning) >= maxReasoningSummaryBufferBytes {
		return
	}
	combined := r.reasoning + delta
	if len(combined) > maxReasoningSummaryBufferBytes {
		combined = combined[:maxReasoningSummaryBufferBytes]
		for len(combined) > 0 && !utf8.ValidString(combined) {
			combined = combined[:len(combined)-1]
		}
	}
	r.reasoning = combined
}

func (r *phaseReporter) emitThinking(now time.Time, allowSummaryRefresh bool) {
	if r == nil {
		return
	}
	summary := r.currentSummary()
	if r.lastPhase != agentbackend.PhaseThinking {
		r.lastSummaryAt = now
		r.emit(agentbackend.PhaseThinking, summary)
		return
	}
	if !allowSummaryRefresh || summary == r.lastSummary {
		return
	}
	if !r.lastSummaryAt.IsZero() && now.Sub(r.lastSummaryAt) < thinkingSummaryEmitInterval {
		return
	}
	r.lastSummaryAt = now
	r.emit(agentbackend.PhaseThinking, summary)
}

func (r *phaseReporter) ReasoningDelta(delta string) {
	if r == nil {
		return
	}
	r.appendReasoning(delta)
	r.emitThinking(r.now().UTC(), true)
}

func (r *phaseReporter) ContentDelta() {
	if r == nil {
		return
	}
	r.emitThinking(r.now().UTC(), true)
}

func (r *phaseReporter) ToolCallDelta() {
	if r == nil {
		return
	}
	if r.lastPhase == agentbackend.PhaseDesigningAction {
		return
	}
	r.emit(agentbackend.PhaseDesigningAction, "")
}

// ContentFallbackAction is called when non-tool-call content parsed into an
// action (content fallback) so the UI enters designing_action before dispatch.
func (r *phaseReporter) ContentFallbackAction() {
	r.ToolCallDelta()
}

// helper for tests/config: summaryAllowed reports whether reasoning excerpt is
// allowed by provider configuration.
func summaryAllowed(reasoningEffort string) bool {
	return strings.ToLower(strings.TrimSpace(reasoningEffort)) != "none"
}
