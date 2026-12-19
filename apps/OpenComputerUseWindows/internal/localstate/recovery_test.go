package localstate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoveryActionSemanticsAndIdempotency(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now

	st := openTestStore(t, opts)
	sess, err := st.StartSession(ctx, Session{ID: "sess-r", Epoch: 1})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	mk := func(id, status string) {
		t.Helper()
		if _, err := st.AcceptAction(ctx, Action{
			ID: id, SessionID: sess.ID, Type: "click", TargetDigest: "sha256:abcd", TargetSummary: "target",
		}); err != nil {
			t.Fatalf("AcceptAction %s: %v", id, err)
		}
		if status == ActionAccepted {
			return
		}
		if status == ActionExecuting || status == ActionDelivered {
			if _, err := st.MarkActionExecuting(ctx, id); err != nil {
				t.Fatalf("MarkActionExecuting %s: %v", id, err)
			}
			if status == ActionDelivered {
				if _, err := st.FinishAction(ctx, ActionResult{ID: id, Status: ActionDelivered}); err != nil {
					t.Fatalf("FinishAction %s: %v", id, err)
				}
			}
			return
		}
		if _, err := st.MarkActionPending(ctx, id, status); err != nil {
			t.Fatalf("MarkActionPending %s %s: %v", id, status, err)
		}
	}
	mk("a-accepted", ActionAccepted)
	mk("a-queued", ActionQueued)
	mk("a-resolving", ActionResolving)
	mk("a-awaiting", ActionAwaitingConsent)
	mk("a-exec", ActionExecuting)
	mk("a-done", ActionDelivered)

	if _, err := st.RecordConsent(ctx, Consent{
		ID: "c-pending", SessionID: sess.ID, ActionID: "a-awaiting", ActionDigest: "sha256:abcd", RuleID: "protected", Risk: "high",
	}); err != nil {
		t.Fatalf("RecordConsent pending: %v", err)
	}
	if _, err := st.RecordConsent(ctx, Consent{
		ID: "c-approved", SessionID: sess.ID, ActionID: "a-done", ActionDigest: "sha256:abcd", Decision: ConsentApproved, Channel: "ui",
	}); err != nil {
		t.Fatalf("RecordConsent approved: %v", err)
	}
	if _, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID: sess.ID, Epoch: 1, Revision: 0, Phase: PhaseActive, PayloadJSON: `{"scope":"monitor"}`,
	}); err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}

	// Simulate an abrupt process kill: copy the live data directory (journal
	// contains the mutations; snapshot is still the initial empty snapshot).
	crashDir := filepath.Join(t.TempDir(), "crash")
	copyTree(t, dir, crashDir)

	crashOpts := DefaultOptions(crashDir)
	crashOpts.Now = clock.Now
	st2, err := Open(crashOpts)
	if err != nil {
		t.Fatalf("Open crashed store: %v", err)
	}
	defer func() { _ = st2.Close() }()

	rec := st2.Recovery()
	if rec.HadCorruption {
		t.Fatalf("unexpected corruption: %+v", rec)
	}
	if rec.MediaAutoResumed {
		t.Fatalf("media must not auto-resume")
	}
	if rec.ReplayedJournalEntries == 0 {
		t.Fatalf("expected journal replay entries")
	}
	if len(rec.RecoveredSessions) != 1 {
		t.Fatalf("recovered sessions = %+v", rec.RecoveredSessions)
	}
	rs := rec.RecoveredSessions[0]
	if rs.SessionID != "sess-r" || rs.PreviousEpoch != 1 || rs.NewEpoch != 2 || rs.NewPhase != PhaseRecovered || rs.MediaState != "stopped" {
		t.Fatalf("unexpected recovered session: %+v", rs)
	}
	if len(rec.RecoveredActions) != 5 {
		t.Fatalf("recovered actions count = %d, want 5: %+v", len(rec.RecoveredActions), rec.RecoveredActions)
	}
	byID := map[string]RecoveredAction{}
	for _, ra := range rec.RecoveredActions {
		byID[ra.ActionID] = ra
	}
	for _, id := range []string{"a-accepted", "a-queued", "a-resolving", "a-awaiting"} {
		ra, ok := byID[id]
		if !ok {
			t.Fatalf("action %s not in recovery result", id)
		}
		if ra.NewStatus != ActionCancelled || ra.Delivery != DeliveryNotStarted || ra.ErrorCode != ErrCodeRecoveryCancelled {
			t.Fatalf("action %s recovered as %+v", id, ra)
		}
	}
	ra := byID["a-exec"]
	if ra.NewStatus != ActionInterrupted || ra.Delivery != DeliveryUnknown || ra.ErrorCode != ErrCodeRecoveryInterrupted {
		t.Fatalf("executing action recovered as %+v", ra)
	}
	if _, ok := byID["a-done"]; ok {
		t.Fatalf("final action should not be recovered")
	}
	if len(rec.InvalidatedConsents) != 1 || rec.InvalidatedConsents[0] != "c-pending" {
		t.Fatalf("invalidated consents = %+v", rec.InvalidatedConsents)
	}
	if rec.RetainedCheckpoints != 1 {
		t.Fatalf("retained checkpoints = %d, want 1", rec.RetainedCheckpoints)
	}

	gotSess, err := st2.GetSession(ctx, "sess-r")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if gotSess.Epoch != 2 || gotSess.Phase != PhaseRecovered || gotSess.LastRevision != 1 {
		t.Fatalf("recovered session state = %+v", gotSess)
	}
	for _, id := range []string{"a-accepted", "a-queued", "a-resolving", "a-awaiting"} {
		act, err := st2.GetAction(ctx, id)
		if err != nil {
			t.Fatalf("GetAction %s: %v", id, err)
		}
		if act.Status != ActionCancelled || act.Delivery != DeliveryNotStarted || act.FinishedAtUs == 0 || act.ErrorCode != ErrCodeRecoveryCancelled {
			t.Fatalf("action %s state = %+v", id, act)
		}
	}
	execAct, err := st2.GetAction(ctx, "a-exec")
	if err != nil {
		t.Fatalf("GetAction a-exec: %v", err)
	}
	if execAct.Status != ActionInterrupted || execAct.Delivery != DeliveryUnknown || execAct.ErrorCode != ErrCodeRecoveryInterrupted || execAct.FinishedAtUs == 0 {
		t.Fatalf("executing action state = %+v", execAct)
	}
	doneAct, err := st2.GetAction(ctx, "a-done")
	if err != nil {
		t.Fatalf("GetAction a-done: %v", err)
	}
	if doneAct.Status != ActionDelivered || doneAct.Delivery != DeliveryDelivered {
		t.Fatalf("final action was modified: %+v", doneAct)
	}
	conP, err := st2.GetConsent(ctx, "c-pending")
	if err != nil {
		t.Fatalf("GetConsent c-pending: %v", err)
	}
	if conP.Decision != ConsentInvalid || conP.DecidedAtUs == 0 {
		t.Fatalf("pending consent state = %+v", conP)
	}
	conA, err := st2.GetConsent(ctx, "c-approved")
	if err != nil {
		t.Fatalf("GetConsent c-approved: %v", err)
	}
	if conA.Decision != ConsentApproved || conA.Channel != "ui" {
		t.Fatalf("approved consent was modified: %+v", conA)
	}
	cps, err := st2.ListCheckpoints(ctx, "sess-r")
	if err != nil || len(cps) != 1 {
		t.Fatalf("checkpoints after recovery = %+v, %v", cps, err)
	}

	// Idempotent in-place Recover.
	rec2, err := st2.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if len(rec2.RecoveredSessions) != 0 || len(rec2.RecoveredActions) != 0 || len(rec2.InvalidatedConsents) != 0 {
		t.Fatalf("second Recover was not idempotent: %+v", rec2)
	}
	if rec2.RetainedCheckpoints != 1 {
		t.Fatalf("second Recover retained checkpoints = %d", rec2.RetainedCheckpoints)
	}
	gotSess, _ = st2.GetSession(ctx, "sess-r")
	if gotSess.Epoch != 2 {
		t.Fatalf("epoch changed on idempotent Recover: %d", gotSess.Epoch)
	}

	// Idempotent across reopen.
	if err := st2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st3, err := Open(crashOpts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = st3.Close() }()
	rec3 := st3.Recovery()
	if len(rec3.RecoveredSessions) != 0 || len(rec3.RecoveredActions) != 0 || len(rec3.InvalidatedConsents) != 0 {
		t.Fatalf("reopen recovery not idempotent: %+v", rec3)
	}
	gotSess, _ = st3.GetSession(ctx, "sess-r")
	if gotSess.Epoch != 2 {
		t.Fatalf("epoch after reopen = %d, want 2", gotSess.Epoch)
	}

	// Resuming the recovered session and crashing again yields the next epoch.
	active := PhaseActive
	if _, err := st3.UpdateSession(ctx, "sess-r", SessionPatch{Phase: &active}); err != nil {
		t.Fatalf("UpdateSession active: %v", err)
	}
	if err := st3.Close(); err != nil {
		t.Fatalf("Close after update: %v", err)
	}
	st4, err := Open(crashOpts)
	if err != nil {
		t.Fatalf("reopen after update: %v", err)
	}
	defer func() { _ = st4.Close() }()
	rec4 := st4.Recovery()
	if len(rec4.RecoveredSessions) != 1 || rec4.RecoveredSessions[0].PreviousEpoch != 2 || rec4.RecoveredSessions[0].NewEpoch != 3 {
		t.Fatalf("epoch progression wrong: %+v", rec4.RecoveredSessions)
	}
	gotSess, _ = st4.GetSession(ctx, "sess-r")
	if gotSess.Epoch != 3 || gotSess.Phase != PhaseRecovered {
		t.Fatalf("session after second recovery = %+v", gotSess)
	}
}

func TestCorruptJournalQuarantinePreservesBackupAndPrefix(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now

	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "sess-j", MetadataJSON: `{"scope":"monitor"}`}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := st.AcceptAction(ctx, Action{
		ID: "act-j", SessionID: "sess-j", Type: "click", TargetDigest: "sha256:aaaa", TargetSummary: "button",
	}); err != nil {
		t.Fatalf("AcceptAction: %v", err)
	}

	crashDir := filepath.Join(t.TempDir(), "crash")
	copyTree(t, dir, crashDir)
	journalPath := filepath.Join(crashDir, journalFileName)
	original, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("read copied journal: %v", err)
	}
	garbage := []byte("{\"seq\":999,\"op\":\"action.put\",\"data\":{\"id\":\"bad\"},\"crc\":1}\n")
	corruptJournal := append(append([]byte(nil), original...), garbage...)
	if err := os.WriteFile(journalPath, corruptJournal, 0o600); err != nil {
		t.Fatalf("corrupt journal: %v", err)
	}

	crashOpts := DefaultOptions(crashDir)
	crashOpts.Now = clock.Now
	st2, err := Open(crashOpts)
	if err != nil {
		t.Fatalf("Open corrupt journal: %v", err)
	}
	defer func() { _ = st2.Close() }()
	rec := st2.Recovery()
	if !rec.HadCorruption || rec.JournalStatus != "quarantined" || rec.SnapshotStatus != "loaded" {
		t.Fatalf("unexpected recovery status: %+v", rec)
	}
	if rec.ReplayedJournalEntries != 2 {
		t.Fatalf("replayed entries = %d, want 2", rec.ReplayedJournalEntries)
	}
	if len(rec.Quarantined) != 1 || rec.Quarantined[0].Kind != "journal" {
		t.Fatalf("quarantine records = %+v", rec.Quarantined)
	}
	backupPath := rec.Quarantined[0].BackupPath
	backup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read journal backup %s: %v", backupPath, err)
	}
	if !bytes.Equal(backup, corruptJournal) {
		t.Fatalf("journal backup bytes differ from corrupt original")
	}
	if len(rec.Warnings) == 0 {
		t.Fatalf("expected recovery warning for corrupt journal")
	}
	if _, err := os.Stat(journalPath); err != nil {
		t.Fatalf("fresh journal should exist after Open: %v", err)
	}
	// Valid prefix was applied and recovery ran on it.
	sess, err := st2.GetSession(ctx, "sess-j")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if sess.Epoch != 2 || sess.Phase != PhaseRecovered {
		t.Fatalf("session from prefix = %+v", sess)
	}
	act, err := st2.GetAction(ctx, "act-j")
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if act.Status != ActionCancelled || act.Delivery != DeliveryNotStarted {
		t.Fatalf("action from prefix = %+v", act)
	}
	if err := st2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st3, err := Open(crashOpts)
	if err != nil {
		t.Fatalf("reopen after quarantine: %v", err)
	}
	defer func() { _ = st3.Close() }()
	if st3.Recovery().HadCorruption {
		t.Fatalf("reopen should be clean after compaction: %+v", st3.Recovery())
	}
}

func TestCorruptSnapshotQuarantineAndJournalRecovery(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now

	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "sess-s"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	crashDir := filepath.Join(t.TempDir(), "crash")
	copyTree(t, dir, crashDir)
	snapshotPath := filepath.Join(crashDir, snapshotFileName)
	corruptSnapshot := []byte("{not valid json")
	if err := os.WriteFile(snapshotPath, corruptSnapshot, 0o600); err != nil {
		t.Fatalf("corrupt snapshot: %v", err)
	}

	crashOpts := DefaultOptions(crashDir)
	crashOpts.Now = clock.Now
	st2, err := Open(crashOpts)
	if err != nil {
		t.Fatalf("Open corrupt snapshot: %v", err)
	}
	defer func() { _ = st2.Close() }()
	rec := st2.Recovery()
	if !rec.HadCorruption || rec.SnapshotStatus != "quarantined" || rec.JournalStatus != "loaded" {
		t.Fatalf("unexpected recovery status: %+v", rec)
	}
	if len(rec.Quarantined) != 1 || rec.Quarantined[0].Kind != "snapshot" {
		t.Fatalf("quarantine records = %+v", rec.Quarantined)
	}
	backup, err := os.ReadFile(rec.Quarantined[0].BackupPath)
	if err != nil {
		t.Fatalf("read snapshot backup: %v", err)
	}
	if !bytes.Equal(backup, corruptSnapshot) {
		t.Fatalf("snapshot backup bytes differ from corrupt original")
	}
	if rec.ReplayedJournalEntries != 1 {
		t.Fatalf("replayed entries = %d, want 1", rec.ReplayedJournalEntries)
	}
	sess, err := st2.GetSession(ctx, "sess-s")
	if err != nil {
		t.Fatalf("GetSession after snapshot fallback: %v", err)
	}
	if sess.Epoch != 2 || sess.Phase != PhaseRecovered {
		t.Fatalf("session recovered from journal = %+v", sess)
	}
}

func TestSnapshotChecksumMismatchQuarantined(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now

	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "sess-ck"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Reopen/close so the active session gets recovered and ended? We only
	// need a valid snapshot on disk; mutate its state bytes without updating
	// the checksum.
	snapshotPath := filepath.Join(dir, snapshotFileName)
	data, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	tampered := bytes.Replace(data, []byte(`"schemaVersion":1`), []byte(`"schemaVersion": 1`), 1)
	if bytes.Equal(tampered, data) {
		t.Fatalf("failed to tamper snapshot state bytes")
	}
	if err := os.WriteFile(snapshotPath, tampered, 0o600); err != nil {
		t.Fatalf("write tampered snapshot: %v", err)
	}
	st2, err := Open(opts)
	if err != nil {
		t.Fatalf("Open tampered snapshot: %v", err)
	}
	defer func() { _ = st2.Close() }()
	rec := st2.Recovery()
	if !rec.HadCorruption || rec.SnapshotStatus != "quarantined" || len(rec.Quarantined) != 1 {
		t.Fatalf("tampered snapshot not quarantined: %+v", rec)
	}
	backup, err := os.ReadFile(rec.Quarantined[0].BackupPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if !bytes.Equal(backup, tampered) {
		t.Fatalf("backup bytes differ from tampered snapshot")
	}
	if _, err := st2.GetSession(ctx, "sess-ck"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("state should be empty after unrecoverable snapshot corruption, err=%v", err)
	}
}

func TestSchemaTooNewAndCorruptMeta(t *testing.T) {
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	st := openTestStore(t, opts)
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	metaPath := filepath.Join(dir, metaFileName)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read meta: %v", err)
	}
	newer := bytes.Replace(data, []byte(`"schemaVersion": 1`), []byte(`"schemaVersion": 99`), 1)
	if bytes.Equal(newer, data) {
		t.Fatalf("failed to rewrite meta schema version")
	}
	if err := os.WriteFile(metaPath, newer, 0o600); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	if _, err := Open(opts); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("newer schema Open error = %v, want ErrSchemaTooNew", err)
	}
	// Newer data must not be moved or quarantined.
	after, err := os.ReadFile(metaPath)
	if err != nil || !bytes.Equal(after, newer) {
		t.Fatalf("newer meta was modified: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, quarantineDir)); err == nil {
		entries, _ := os.ReadDir(filepath.Join(dir, quarantineDir))
		if len(entries) != 0 {
			t.Fatalf("newer data must not be quarantined: %d entries", len(entries))
		}
	}

	// Corrupt meta is quarantined and Open fails with ErrCorrupt + backup path.
	garbage := []byte("not-json-meta")
	if err := os.WriteFile(metaPath, garbage, 0o600); err != nil {
		t.Fatalf("write corrupt meta: %v", err)
	}
	_, err = Open(opts)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt meta error = %v, want ErrCorrupt", err)
	}
	if !strings.Contains(err.Error(), filepath.Join(dir, quarantineDir)) {
		t.Fatalf("corrupt meta error should mention backup path: %v", err)
	}
	foundBackup := false
	_ = filepath.WalkDir(filepath.Join(dir, quarantineDir), func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr == nil && bytes.Equal(b, garbage) {
			foundBackup = true
		}
		return nil
	})
	if !foundBackup {
		t.Fatalf("corrupt meta backup was not preserved")
	}
}
