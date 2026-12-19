package agentbackend

import (
	"strings"
	"time"
	"unicode"
)

// ProviderPhase is the additive, session-local streaming phase of one model
// request. Values are stable, non-sensitive enum identifiers; display labels
// are owned by the UI layer (for example "等待FT", "思考中", "设计动作中").
type ProviderPhase string

const (
	// PhaseWaitingFT covers the interval after a provider request is
	// submitted until the first non-empty streamed delta (headers/TTFT wait).
	PhaseWaitingFT ProviderPhase = "waiting_ft"
	// PhaseThinking covers reasoning/content streaming before action planning.
	PhaseThinking ProviderPhase = "thinking"
	// PhaseDesigningAction covers tool-call/action planning deltas and action
	// construction/validation before dispatch.
	PhaseDesigningAction ProviderPhase = "designing_action"
)

// Valid reports whether p is one of the required streaming phases.
func (p ProviderPhase) Valid() bool {
	switch p {
	case PhaseWaitingFT, PhaseThinking, PhaseDesigningAction:
		return true
	default:
		return false
	}
}

// PhaseEvent is one streaming phase observation reported by a provider to the
// backend. ThinkingSummary is optional and only meaningful for PhaseThinking;
// callers must never populate it with prompts, observations, action text or
// secrets. The backend sanitizes and bounds it again before status exposure.
type PhaseEvent struct {
	Phase           ProviderPhase
	ThinkingSummary string
	At              time.Time
}

// PhaseObserver receives provider streaming phase events. It must be
// non-blocking and must not retain sensitive provider output. A nil observer is
// valid (backward-compatible zero value on ProviderRequest).
type PhaseObserver func(PhaseEvent)

// DefaultThinkingSummaryMaxRunes bounds the optional "思维缩略" excerpt.
const DefaultThinkingSummaryMaxRunes = 120

// ThinkingSummaryMinInterval rate-limits summary refreshes within one thinking
// phase (about 4 Hz) so streaming tokens cannot flood status surfaces.
const ThinkingSummaryMinInterval = 250 * time.Millisecond

// SanitizeThinkingSummary normalizes whitespace/control characters, redacts
// known secrets and credential-like patterns, and bounds the optional thinking
// summary excerpt to maxRunes Unicode scalars. It returns "" for empty input
// and never fabricates content.
func SanitizeThinkingSummary(raw string, maxRunes int, secrets ...string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = DefaultThinkingSummaryMaxRunes
	}
	s := RedactString(raw, secrets...)
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		switch r {
		case '\n', '\r', '\t':
			r = ' '
		}
		if r == 0x7f || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() == 0 || prevSpace {
				continue
			}
			prevSpace = true
			b.WriteByte(' ')
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return ""
	}
	return BoundText(RedactString(out, secrets...), maxRunes)
}
