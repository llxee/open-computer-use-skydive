package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
)

type recorderFixture struct {
	rec   *LocalStateRecorder
	store *localstate.FileStore
	dir   string
	now   time.Time
}

func newRecorderFixture(t *testing.T) *recorderFixture {
	t.Helper()
	dir := t.TempDir()
	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	opts := localstate.DefaultOptions(dir)
	opts.Now = func() time.Time { return fixedNow }
	store, err := localstate.Open(opts)
	if err != nil {
		t.Fatalf("localstate.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	rec, err := NewLocalStateRecorder(store)
	if err != nil {
		t.Fatalf("NewLocalStateRecorder: %v", err)
	}
	return &recorderFixture{rec: rec, store: store, dir: dir, now: fixedNow}
}

func assertFileTreeExcludes(t *testing.T, root string, secrets ...string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, secret := range secrets {
			if secret != "" && bytes.Contains(data, []byte(secret)) {
				t.Fatalf("file %s contains forbidden secret %q", path, secret)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func TestNewLocalStateRecorderRejectsNilStore(t *testing.T) {
	if _, err := NewLocalStateRecorder(nil); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("nil store error = %v", err)
	}
}

func TestRecorderSessionLifecycleAndRedaction(t *testing.T) {
	f := newRecorderFixture(t)
	ctx := context.Background()

	session, err := f.rec.RecordSessionStart(ctx, "sess-1", map[string]any{
		"password": "hunter2-secret",
		"note":     "token=abc123-secret",
		"safe":     "ok",
	})
	if err != nil {
		t.Fatalf("RecordSessionStart: %v", err)
	}
	if session.ID != "sess-1" || session.Phase != localstate.PhaseActive || session.Epoch != 1 {
		t.Fatalf("started session = %+v", session)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(session.MetadataJSON), &meta); err != nil {
		t.Fatalf("metadata JSON: %v", err)
	}
	if meta["password"] != "[redacted]" {
		t.Fatalf("password metadata = %v, want [redacted]", meta["password"])
	}
	if meta["note"] != "token=[redacted]" {
		t.Fatalf("note metadata = %v, want token=[redacted]", meta["note"])
	}
	if meta["safe"] != "ok" {
		t.Fatalf("safe metadata = %v, want ok", meta["safe"])
	}
	assertFileTreeExcludes(t, f.dir, "hunter2-secret", "abc123-secret")

	updated, err := f.rec.RecordSessionUpdate(ctx, "sess-1", SessionUpdate{
		Phase:    localstate.PhaseAwaitingConsent,
		Metadata: map[string]any{"body": "secret body value", "safe": "updated"},
	})
	if err != nil {
		t.Fatalf("RecordSessionUpdate: %v", err)
	}
	if updated.Phase != localstate.PhaseAwaitingConsent || updated.LastRevision <= session.LastRevision {
		t.Fatalf("updated session = %+v", updated)
	}
	if strings.Contains(updated.MetadataJSON, "secret body value") || !strings.Contains(updated.MetadataJSON, `"safe":"updated"`) {
		t.Fatalf("updated metadata = %s", updated.MetadataJSON)
	}
	assertFileTreeExcludes(t, f.dir, "hunter2-secret", "abc123-secret", "secret body value")

	same, err := f.rec.RecordSessionUpdate(ctx, "sess-1", SessionUpdate{})
	if err != nil {
		t.Fatalf("RecordSessionUpdate empty: %v", err)
	}
	if same.LastRevision != updated.LastRevision {
		t.Fatalf("empty update changed revision: %d -> %d", updated.LastRevision, same.LastRevision)
	}

	finished, err := f.rec.RecordSessionFinish(ctx, "sess-1", "stopped token=leak-me-secret")
	if err != nil {
		t.Fatalf("RecordSessionFinish: %v", err)
	}
	if finished.Phase != localstate.PhaseEnded || finished.EndedAtUs == 0 {
		t.Fatalf("finished session = %+v", finished)
	}
	if finished.EndedReason != "stopped token=[redacted]" {
		t.Fatalf("ended reason = %q, want redacted", finished.EndedReason)
	}
	assertFileTreeExcludes(t, f.dir, "hunter2-secret", "abc123-secret", "secret body value", "leak-me-secret")

	if _, err := f.rec.RecordSessionStart(ctx, "sess-1", nil); !errors.Is(err, localstate.ErrAlreadyExists) {
		t.Fatalf("duplicate session error = %v, want ErrAlreadyExists", err)
	}
	if _, err := f.rec.RecordSessionUpdate(ctx, "missing", SessionUpdate{Phase: localstate.PhasePaused}); !errors.Is(err, localstate.ErrNotFound) {
		t.Fatalf("update missing session error = %v, want ErrNotFound", err)
	}
	if _, err := f.rec.RecordSessionUpdate(ctx, "sess-1", SessionUpdate{Phase: localstate.PhasePaused}); !errors.Is(err, localstate.ErrInvalidState) {
		t.Fatalf("update ended session error = %v, want ErrInvalidState", err)
	}
	if _, err := f.rec.RecordSessionUpdate(ctx, "sess-1", SessionUpdate{Phase: "bogus"}); !errors.Is(err, localstate.ErrInvalidState) {
		t.Fatalf("update ended session invalid phase error = %v, want ErrInvalidState", err)
	}
	if _, err := f.rec.RecordSessionFinish(ctx, "missing", "done"); !errors.Is(err, localstate.ErrNotFound) {
		t.Fatalf("finish missing session error = %v, want ErrNotFound", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.rec.RecordSessionStart(cancelled, "sess-ctx", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context error = %v, want context.Canceled", err)
	}

	// Invalid phase on an active session is rejected by the store.
	if _, err := f.rec.RecordSessionStart(ctx, "sess-invalid", nil); err != nil {
		t.Fatalf("start sess-invalid: %v", err)
	}
	if _, err := f.rec.RecordSessionUpdate(ctx, "sess-invalid", SessionUpdate{Phase: "bogus"}); !errors.Is(err, localstate.ErrInvalid) {
		t.Fatalf("invalid phase error = %v, want ErrInvalid", err)
	}
}

func TestRecorderActionsLifecycleAndRedaction(t *testing.T) {
	f := newRecorderFixture(t)
	ctx := context.Background()
	if _, err := f.rec.RecordSessionStart(ctx, "sess-actions", nil); err != nil {
		t.Fatalf("RecordSessionStart: %v", err)
	}

	action := agentbackend.Action{
		ID:     "act-1",
		TurnID: 1,
		Step:   0,
		Type:   agentbackend.ActionTypeText,
		Target: map[string]any{
			"kind":            "element",
			"snapshotId":      "snap_1",
			"elementIndex":    2,
			"windowId":        100,
			"secretKey":       "target-secret-value",
			"text":            "target-text-secret",
			"unknownSafeKey":  "should-not-persist",
			"anotherRawField": "another-secret",
		},
		Params: map[string]any{
			"text":  "typed-secret-value",
			"value": "value-secret",
		},
	}
	accepted, err := f.rec.RecordActionAccepted(ctx, ActionRecord{
		ID:           "act-1",
		SessionID:    "sess-actions",
		StreamID:     "agent-1",
		Seq:          0,
		CommandID:    "cmd-1",
		Action:       action,
		TargetDigest: "sha256:abcd",
		Metadata: map[string]any{
			"password": "meta-secret",
			"note":     "token=meta-token-secret",
		},
	})
	if err != nil {
		t.Fatalf("RecordActionAccepted: %v", err)
	}
	if accepted.Status != localstate.ActionAccepted || accepted.Delivery != localstate.DeliveryNotStarted {
		t.Fatalf("accepted action = %+v", accepted)
	}
	if accepted.Type != "type_text" || accepted.TargetDigest != "sha256:abcd" {
		t.Fatalf("accepted action type/digest = %+v", accepted)
	}
	wantSummary := "kind=element snapshotId=snap_1 elementIndex=2 windowId=100"
	if accepted.TargetSummary != wantSummary {
		t.Fatalf("TargetSummary = %q, want %q", accepted.TargetSummary, wantSummary)
	}
	if strings.Contains(accepted.TargetSummary, "should-not-persist") ||
		strings.Contains(accepted.MetadataJSON, "meta-secret") ||
		strings.Contains(accepted.MetadataJSON, "meta-token-secret") {
		t.Fatalf("accepted action leaked data: summary=%q meta=%q", accepted.TargetSummary, accepted.MetadataJSON)
	}
	if !strings.Contains(accepted.MetadataJSON, `"actionType":"type_text"`) {
		t.Fatalf("metadata missing derived actionType: %s", accepted.MetadataJSON)
	}
	if !strings.Contains(accepted.MetadataJSON, `"password":"[redacted]"`) ||
		!strings.Contains(accepted.MetadataJSON, `"note":"token=[redacted]"`) {
		t.Fatalf("metadata was not redacted: %s", accepted.MetadataJSON)
	}
	secrets := []string{
		"target-secret-value", "target-text-secret", "should-not-persist", "another-secret",
		"typed-secret-value", "value-secret", "meta-secret", "meta-token-secret",
	}
	assertFileTreeExcludes(t, f.dir, secrets...)
	assertJSONDoesNotContain(t, "accepted action", accepted, secrets...)

	pending, err := f.rec.RecordActionPending(ctx, "act-1", localstate.ActionAwaitingConsent)
	if err != nil {
		t.Fatalf("RecordActionPending: %v", err)
	}
	if pending.Status != localstate.ActionAwaitingConsent || pending.Delivery != localstate.DeliveryNotStarted {
		t.Fatalf("pending action = %+v", pending)
	}
	if _, err := f.rec.RecordActionPending(ctx, "act-1", localstate.ActionDelivered); !errors.Is(err, localstate.ErrInvalid) {
		t.Fatalf("invalid pending status error = %v, want ErrInvalid", err)
	}
	executing, err := f.rec.RecordActionExecuting(ctx, "act-1")
	if err != nil {
		t.Fatalf("RecordActionExecuting: %v", err)
	}
	if executing.Status != localstate.ActionExecuting || executing.Delivery != localstate.DeliveryUnknown || executing.StartedAtUs == 0 {
		t.Fatalf("executing action = %+v", executing)
	}
	finished, err := f.rec.RecordAgentActionResult(ctx, "act-1", agentbackend.ActionResult{
		ActionID: "ignored-in-favor-of-argument",
		Status:   agentbackend.ActionStatusDelivered,
		Delivery: agentbackend.DeliveryDelivered,
	})
	if err != nil {
		t.Fatalf("RecordAgentActionResult: %v", err)
	}
	if finished.Status != localstate.ActionDelivered || finished.Delivery != localstate.DeliveryDelivered || finished.FinishedAtUs == 0 {
		t.Fatalf("finished action = %+v", finished)
	}
	if _, err := f.rec.RecordAgentActionResult(ctx, "act-1", agentbackend.ActionResult{
		Status: agentbackend.ActionStatusDelivered, Delivery: agentbackend.DeliveryDelivered,
	}); !errors.Is(err, localstate.ErrInvalidState) {
		t.Fatalf("finish twice error = %v, want ErrInvalidState", err)
	}
	if _, err := f.rec.RecordActionExecuting(ctx, "missing-action"); !errors.Is(err, localstate.ErrNotFound) {
		t.Fatalf("missing action error = %v, want ErrNotFound", err)
	}

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.rec.RecordActionPending(cancelledCtx, "act-1", localstate.ActionQueued); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx action error = %v, want context.Canceled", err)
	}

	// Failed action with error detail redaction.
	if _, err := f.rec.RecordActionAccepted(ctx, ActionRecord{
		ID: "act-2", SessionID: "sess-actions", Action: agentbackend.Action{ID: "act-2", Type: agentbackend.ActionClick},
	}); err != nil {
		t.Fatalf("accept act-2: %v", err)
	}
	if _, err := f.rec.RecordActionExecuting(ctx, "act-2"); err != nil {
		t.Fatalf("executing act-2: %v", err)
	}
	failed, err := f.rec.RecordActionResult(ctx, ActionResultRecord{
		ActionID:     "act-2",
		Status:       localstate.ActionFailed,
		Delivery:     localstate.DeliveryUnknown,
		ErrorCode:    "action/backend_error",
		ErrorMessage: "failed bearer detail-secret-token password=detail-secret-pw",
		Metadata:     map[string]any{"token": "detail-meta-secret"},
	})
	if err != nil {
		t.Fatalf("RecordActionResult: %v", err)
	}
	if failed.Status != localstate.ActionFailed || failed.Delivery != localstate.DeliveryUnknown || failed.ErrorCode != "action/backend_error" {
		t.Fatalf("failed action = %+v", failed)
	}
	if !strings.Contains(failed.ErrorDetailRedacted, "[redacted]") ||
		strings.Contains(failed.ErrorDetailRedacted, "detail-secret-token") ||
		strings.Contains(failed.ErrorDetailRedacted, "detail-secret-pw") ||
		strings.Contains(failed.MetadataJSON, "detail-meta-secret") {
		t.Fatalf("failed action details not redacted: detail=%q meta=%q", failed.ErrorDetailRedacted, failed.MetadataJSON)
	}
	assertFileTreeExcludes(t, f.dir, "detail-secret-token", "detail-secret-pw", "detail-meta-secret")

	if _, err := f.rec.RecordAgentActionResult(ctx, "act-2", agentbackend.ActionResult{Status: "bogus"}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("invalid action status error = %v, want ErrInvalidParams", err)
	}
	if _, err := f.rec.RecordAgentActionResult(ctx, "act-2", agentbackend.ActionResult{Status: agentbackend.ActionStatusFailed, Delivery: "bogus"}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("invalid delivery error = %v, want ErrInvalidParams", err)
	}
	if _, err := f.rec.RecordActionResult(ctx, ActionResultRecord{ActionID: "missing", Status: localstate.ActionFailed, Delivery: localstate.DeliveryUnknown}); !errors.Is(err, localstate.ErrNotFound) {
		t.Fatalf("missing action result error = %v, want ErrNotFound", err)
	}
	if _, err := f.rec.RecordActionResult(ctx, ActionResultRecord{}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("missing actionID error = %v, want ErrInvalidParams", err)
	}

	// Invalid status/delivery combination is rejected by the store.
	if _, err := f.rec.RecordActionAccepted(ctx, ActionRecord{
		ID: "act-3", SessionID: "sess-actions", Action: agentbackend.Action{ID: "act-3", Type: agentbackend.ActionClick},
	}); err != nil {
		t.Fatalf("accept act-3: %v", err)
	}
	if _, err := f.rec.RecordActionResult(ctx, ActionResultRecord{
		ActionID: "act-3", Status: localstate.ActionDelivered, Delivery: localstate.DeliveryNotStarted,
	}); !errors.Is(err, localstate.ErrInvalid) {
		t.Fatalf("invalid status/delivery pair error = %v, want ErrInvalid", err)
	}

	// Invalid UTF-8 metadata is rejected before reaching the store.
	if _, err := f.rec.RecordActionAccepted(ctx, ActionRecord{
		ID: "act-4", SessionID: "sess-actions",
		Action:   agentbackend.Action{ID: "act-4", Type: agentbackend.ActionClick},
		Metadata: map[string]any{"bad": "value \xff"},
	}); !errors.Is(err, ErrInvalidUnicode) {
		t.Fatalf("invalid unicode metadata error = %v, want ErrInvalidUnicode", err)
	}
	if _, err := f.store.GetAction(ctx, "act-4"); !errors.Is(err, localstate.ErrNotFound) {
		t.Fatalf("rejected action was persisted: %v", err)
	}

	// Nil metadata on one record still produces sanitized metadataJSON.
	if _, err := f.rec.RecordActionAccepted(ctx, ActionRecord{
		ID: "act-5", SessionID: "sess-actions", Action: agentbackend.Action{ID: "act-5", Type: agentbackend.ActionWait},
	}); err != nil {
		t.Fatalf("accept act-5: %v", err)
	}
	if _, err := f.rec.RecordAgentActionResult(ctx, "act-5", agentbackend.ActionResult{Status: agentbackend.ActionStatusFailed, Delivery: agentbackend.DeliveryNotStarted}); err != nil {
		t.Fatalf("wait action failed result: %v", err)
	}
}

func TestRecorderConsentsAndDecisionMapping(t *testing.T) {
	f := newRecorderFixture(t)
	ctx := context.Background()
	if _, err := f.rec.RecordSessionStart(ctx, "sess-consent", nil); err != nil {
		t.Fatalf("RecordSessionStart: %v", err)
	}

	expiresAt := f.now.Add(60 * time.Second)
	requested, err := f.rec.RecordConsentRequested(ctx, ConsentRequestRecord{
		ID:           "consent-1",
		SessionID:    "sess-consent",
		ActionID:     "act-1",
		ActionDigest: "sha256:abcd",
		Risk:         "write token=risk-secret",
		RuleID:       "rule-1",
		ExpiresAt:    expiresAt,
	})
	if err != nil {
		t.Fatalf("RecordConsentRequested: %v", err)
	}
	if requested.Decision != localstate.ConsentPending || requested.ID != "consent-1" || requested.ActionID != "act-1" {
		t.Fatalf("requested consent = %+v", requested)
	}
	if requested.ExpiresAtUs != expiresAt.UnixMicro() || requested.ActionDigest != "sha256:abcd" || requested.RuleID != "rule-1" {
		t.Fatalf("requested consent fields = %+v", requested)
	}
	if strings.Contains(requested.Risk, "risk-secret") || requested.Risk != "write token=[redacted]" {
		t.Fatalf("requested risk = %q, want redacted", requested.Risk)
	}
	assertFileTreeExcludes(t, f.dir, "risk-secret")

	approved, err := f.rec.RecordConsentDecided(ctx, "consent-1", agentbackend.ConsentApproved, "native-ui token=chan-secret")
	if err != nil {
		t.Fatalf("RecordConsentDecided approve: %v", err)
	}
	if approved.Decision != localstate.ConsentApproved || approved.DecidedAtUs == 0 {
		t.Fatalf("approved consent = %+v", approved)
	}
	if strings.Contains(approved.Channel, "chan-secret") || approved.Channel != "native-ui token=[redacted]" {
		t.Fatalf("approved channel = %q, want redacted", approved.Channel)
	}
	assertFileTreeExcludes(t, f.dir, "risk-secret", "chan-secret")

	again, err := f.rec.RecordConsentDecided(ctx, "consent-1", agentbackend.ConsentApproved, "native-ui")
	if err != nil {
		t.Fatalf("repeat approve: %v", err)
	}
	if again.Decision != localstate.ConsentApproved {
		t.Fatalf("repeat approved consent = %+v", again)
	}
	if _, err := f.rec.RecordConsentDecided(ctx, "consent-1", agentbackend.ConsentDenied, "native-ui"); !errors.Is(err, localstate.ErrInvalidState) {
		t.Fatalf("conflicting decision error = %v, want ErrInvalidState", err)
	}

	makePending := func(id string) {
		t.Helper()
		if _, err := f.rec.RecordConsentRequested(ctx, ConsentRequestRecord{
			ID: id, SessionID: "sess-consent", ActionID: "act-1",
		}); err != nil {
			t.Fatalf("request consent %s: %v", id, err)
		}
	}
	makePending("consent-2")
	denied, err := f.rec.RecordConsentDecided(ctx, "consent-2", agentbackend.ConsentDenied, "ui")
	if err != nil || denied.Decision != localstate.ConsentDenied {
		t.Fatalf("denied consent = %+v err=%v", denied, err)
	}
	makePending("consent-3")
	timedOut, err := f.rec.RecordConsentDecided(ctx, "consent-3", agentbackend.ConsentTimedOut, "timer")
	if err != nil || timedOut.Decision != localstate.ConsentTimeout {
		t.Fatalf("timed out consent = %+v err=%v", timedOut, err)
	}
	makePending("consent-4")
	cancelled, err := f.rec.RecordConsentDecided(ctx, "consent-4", agentbackend.ConsentCancelled, "ui")
	if err != nil || cancelled.Decision != localstate.ConsentInvalid {
		t.Fatalf("cancelled consent = %+v err=%v", cancelled, err)
	}
	makePending("consent-5")
	errored, err := f.rec.RecordConsentDecided(ctx, "consent-5", agentbackend.ConsentError, "ui")
	if err != nil || errored.Decision != localstate.ConsentInvalid {
		t.Fatalf("error consent = %+v err=%v", errored, err)
	}

	if _, err := MapConsentDecision("bogus"); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("unsupported consent decision error = %v, want ErrInvalidParams", err)
	}
	if _, err := f.rec.RecordConsentDecided(ctx, "consent-1", "bogus", "ui"); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("record bogus decision error = %v, want ErrInvalidParams", err)
	}
	if _, err := f.rec.RecordConsentDecided(ctx, "missing", agentbackend.ConsentApproved, "ui"); !errors.Is(err, localstate.ErrNotFound) {
		t.Fatalf("missing consent error = %v, want ErrNotFound", err)
	}
	if _, err := f.rec.RecordConsentRequested(ctx, ConsentRequestRecord{
		ID: "consent-old", SessionID: "sess-consent", ExpiresAt: time.Unix(-1, 0),
	}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("pre-epoch expiry error = %v, want ErrInvalidParams", err)
	}
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.rec.RecordConsentDecided(cancelledCtx, "consent-2", agentbackend.ConsentDenied, "ui"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx consent error = %v, want context.Canceled", err)
	}
}

func TestRecoverySummaryMappingAndRecover(t *testing.T) {
	result := localstate.RecoveryResult{
		RecoveredAtUs:          123456,
		HadCorruption:          true,
		SnapshotStatus:         "quarantined",
		JournalStatus:          "loaded",
		ReplayedJournalEntries: 3,
		RecoveredSessions: []localstate.RecoveredSession{
			{SessionID: "s1", PreviousEpoch: 1, NewEpoch: 2},
			{SessionID: "s2", PreviousEpoch: 3, NewEpoch: 4},
		},
		RecoveredActions: []localstate.RecoveredAction{
			{ActionID: "a1", SessionID: "s1"},
		},
		InvalidatedConsents: []string{"c1", "c2"},
		RetainedCheckpoints: 4,
		Quarantined: []localstate.QuarantineRecord{
			{Kind: "snapshot", OriginalPath: "/secret/path/snapshot.json", BackupPath: "/secret/path/backup", Reason: "secret warning reason"},
		},
		Warnings:         []string{"warning mentions /secret/path and token=warn-secret"},
		MediaAutoResumed: false,
		Pruned: localstate.PruneResult{
			PrunedActions:     5,
			PrunedSessions:    1,
			PrunedConsents:    2,
			PrunedCheckpoints: 3,
		},
	}
	summary := SummarizeRecovery(result)
	if summary.RecoveredAtUs != 123456 || !summary.HadCorruption || summary.SnapshotStatus != "quarantined" ||
		summary.JournalStatus != "loaded" || summary.ReplayedJournalEntries != 3 {
		t.Fatalf("summary header = %+v", summary)
	}
	if summary.RecoveredSessions != 2 || summary.RecoveredActions != 1 || summary.InvalidatedConsents != 2 ||
		summary.RetainedCheckpoints != 4 || summary.QuarantinedFiles != 1 || summary.Warnings != 1 {
		t.Fatalf("summary counts = %+v", summary)
	}
	if summary.PrunedActions != 5 || summary.PrunedSessions != 1 || summary.PrunedConsents != 2 || summary.PrunedCheckpoints != 3 {
		t.Fatalf("summary prune counts = %+v", summary)
	}
	if summary.MediaAutoResumed || !summary.NeedsAttention {
		t.Fatalf("summary flags = %+v", summary)
	}
	assertJSONDoesNotContain(t, "recovery summary", summary, "/secret/path", "secret warning reason", "warn-secret")

	clean := SummarizeRecovery(localstate.RecoveryResult{SnapshotStatus: "loaded", JournalStatus: "loaded"})
	if clean.NeedsAttention || clean.MediaAutoResumed || clean.RecoveredSessions != 0 {
		t.Fatalf("clean summary = %+v", clean)
	}
	mediaResumed := SummarizeRecovery(localstate.RecoveryResult{MediaAutoResumed: true})
	if !mediaResumed.NeedsAttention || !mediaResumed.MediaAutoResumed {
		t.Fatalf("media resumed summary = %+v", mediaResumed)
	}

	// Exercise the recorder against a real temp-dir FileStore recovery pass.
	f := newRecorderFixture(t)
	ctx := context.Background()
	if _, err := f.rec.RecordSessionStart(ctx, "sess-recover", nil); err != nil {
		t.Fatalf("RecordSessionStart: %v", err)
	}
	if _, err := f.rec.RecordActionAccepted(ctx, ActionRecord{
		ID: "act-recover", SessionID: "sess-recover",
		Action: agentbackend.Action{ID: "act-recover", Type: agentbackend.ActionClick},
	}); err != nil {
		t.Fatalf("RecordActionAccepted: %v", err)
	}
	if _, err := f.rec.RecordConsentRequested(ctx, ConsentRequestRecord{
		ID: "consent-recover", SessionID: "sess-recover", ActionID: "act-recover",
	}); err != nil {
		t.Fatalf("RecordConsentRequested: %v", err)
	}

	recovered, err := f.rec.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if recovered.RecoveredSessions != 1 || recovered.RecoveredActions != 1 || recovered.InvalidatedConsents != 1 ||
		!recovered.NeedsAttention || recovered.MediaAutoResumed || recovered.RecoveredAtUs == 0 {
		t.Fatalf("recovered summary = %+v", recovered)
	}
	session, err := f.store.GetSession(ctx, "sess-recover")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if session.Phase != localstate.PhaseRecovered || session.Epoch != 2 {
		t.Fatalf("recovered session = %+v", session)
	}
	action, err := f.store.GetAction(ctx, "act-recover")
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if action.Status != localstate.ActionCancelled || action.Delivery != localstate.DeliveryNotStarted {
		t.Fatalf("recovered action = %+v", action)
	}
	consent, err := f.store.GetConsent(ctx, "consent-recover")
	if err != nil {
		t.Fatalf("GetConsent: %v", err)
	}
	if consent.Decision != localstate.ConsentInvalid {
		t.Fatalf("recovered consent = %+v", consent)
	}

	second, err := f.rec.Recover(ctx)
	if err != nil {
		t.Fatalf("second Recover: %v", err)
	}
	if second.RecoveredSessions != 0 || second.RecoveredActions != 0 || second.InvalidatedConsents != 0 || second.NeedsAttention {
		t.Fatalf("idempotent recovery summary = %+v", second)
	}

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.rec.Recover(cancelledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Recover error = %v, want context.Canceled", err)
	}
}
