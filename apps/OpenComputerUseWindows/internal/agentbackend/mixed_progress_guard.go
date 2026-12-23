package agentbackend

const (
	mixedNoProgressFeedbackAt = 3
	mixedNoProgressStopAt     = 6

	mixedNoProgressFeedbackTool    = "no_progress_guard"
	mixedNoProgressFeedbackMessage = "no progress after repeated image requests, tool errors, or failed actions; act on the current observation or finish by explaining the blocker"
	mixedNoProgressLoopMessage     = "repeated no-progress provider decisions without a valid action; stopping loop"
)

type mixedProgressDecision int

const (
	mixedDecisionNeutral mixedProgressDecision = iota
	mixedDecisionUseful
	mixedDecisionNoProgress
)

// mixedProgressGuard is a per-turn bounded guard against mixed no-progress
// provider decisions. It stores only a count and never retains observations.
type mixedProgressGuard struct {
	noProgress int
}

func (g *mixedProgressGuard) record(decision mixedProgressDecision) (feedback bool, stop bool) {
	switch decision {
	case mixedDecisionUseful:
		g.noProgress = 0
	case mixedDecisionNoProgress:
		g.noProgress++
		if g.noProgress >= mixedNoProgressStopAt {
			return false, true
		}
		if g.noProgress == mixedNoProgressFeedbackAt {
			return true, false
		}
	}
	return false, false
}

func (g *mixedProgressGuard) track(decision mixedProgressDecision, history *[]ContextItem, maxContextItems int) bool {
	feedback, stop := g.record(decision)
	if stop {
		return true
	}
	if feedback {
		*history = appendContextItem(*history, ContextItem{
			Kind: ContextToolError,
			ToolError: &ToolError{
				Tool:    mixedNoProgressFeedbackTool,
				Message: mixedNoProgressFeedbackMessage,
			},
		}, maxContextItems)
	}
	return false
}

func mergeMixedProgressDecision(current, next mixedProgressDecision) mixedProgressDecision {
	if current == mixedDecisionUseful || next == mixedDecisionUseful {
		return mixedDecisionUseful
	}
	if current == mixedDecisionNoProgress || next == mixedDecisionNoProgress {
		return mixedDecisionNoProgress
	}
	return mixedDecisionNeutral
}

func actionProgressDecision(action Action, result ActionResult) mixedProgressDecision {
	if action.Type == ActionWait {
		return mixedDecisionNeutral
	}
	if result.Status == ActionStatusDelivered && result.Delivery == DeliveryDelivered {
		if result.WindowDiscovery != nil &&
			(result.WindowDiscovery.Status == "timed_out" || result.WindowDiscovery.Status == "no_window_observed") {
			return mixedDecisionNoProgress
		}
		return mixedDecisionUseful
	}
	if result.Status == ActionStatusFailed && result.Delivery == DeliveryNotStarted {
		return mixedDecisionNoProgress
	}
	return mixedDecisionNeutral
}
