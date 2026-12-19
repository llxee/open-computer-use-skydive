package runtimeadapters

import (
	"context"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
)

// RecoverySummary is a concise, non-sensitive summary of a localstate
// recovery pass. It reports validation statuses, counts and whether operator
// attention is warranted without including file paths or arbitrary messages.
type RecoverySummary struct {
	RecoveredAtUs          int64  `json:"recoveredAtUs,omitempty"`
	HadCorruption          bool   `json:"hadCorruption"`
	SnapshotStatus         string `json:"snapshotStatus"`
	JournalStatus          string `json:"journalStatus"`
	ReplayedJournalEntries int    `json:"replayedJournalEntries"`
	RecoveredSessions      int    `json:"recoveredSessions"`
	RecoveredActions       int    `json:"recoveredActions"`
	InvalidatedConsents    int    `json:"invalidatedConsents"`
	RetainedCheckpoints    int    `json:"retainedCheckpoints"`
	QuarantinedFiles       int    `json:"quarantinedFiles"`
	Warnings               int    `json:"warnings"`
	MediaAutoResumed       bool   `json:"mediaAutoResumed"`
	PrunedActions          int    `json:"prunedActions"`
	PrunedSessions         int    `json:"prunedSessions"`
	PrunedConsents         int    `json:"prunedConsents"`
	PrunedCheckpoints      int    `json:"prunedCheckpoints"`
	NeedsAttention         bool   `json:"needsAttention"`
}

// SummarizeRecovery maps a localstate.RecoveryResult to a concise summary.
// It never copies quarantine paths or warning strings into the summary.
func SummarizeRecovery(result localstate.RecoveryResult) RecoverySummary {
	summary := RecoverySummary{
		RecoveredAtUs:          result.RecoveredAtUs,
		HadCorruption:          result.HadCorruption,
		SnapshotStatus:         result.SnapshotStatus,
		JournalStatus:          result.JournalStatus,
		ReplayedJournalEntries: result.ReplayedJournalEntries,
		RecoveredSessions:      len(result.RecoveredSessions),
		RecoveredActions:       len(result.RecoveredActions),
		InvalidatedConsents:    len(result.InvalidatedConsents),
		RetainedCheckpoints:    result.RetainedCheckpoints,
		QuarantinedFiles:       len(result.Quarantined),
		Warnings:               len(result.Warnings),
		MediaAutoResumed:       result.MediaAutoResumed,
		PrunedActions:          result.Pruned.PrunedActions,
		PrunedSessions:         result.Pruned.PrunedSessions,
		PrunedConsents:         result.Pruned.PrunedConsents,
		PrunedCheckpoints:      result.Pruned.PrunedCheckpoints,
	}
	summary.NeedsAttention = result.HadCorruption ||
		len(result.Quarantined) > 0 ||
		len(result.RecoveredSessions) > 0 ||
		len(result.RecoveredActions) > 0 ||
		len(result.InvalidatedConsents) > 0 ||
		len(result.Warnings) > 0 ||
		result.MediaAutoResumed
	return summary
}

// Recover runs store.Recover and returns the concise summary.
func (r *LocalStateRecorder) Recover(ctx context.Context) (RecoverySummary, error) {
	result, err := r.store.Recover(ctx)
	if err != nil {
		return RecoverySummary{}, wrapStoreError("recover", err)
	}
	return SummarizeRecovery(result), nil
}
