package localstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type testClock struct {
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
}

func (c *testClock) Now() time.Time          { return c.now }
func (c *testClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatalf("copyTree: %v", err)
	}
}

func assertBytesAbsentInDir(t *testing.T, root string, needle []byte) {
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
		if bytes.Contains(data, needle) {
			t.Fatalf("file %s contains forbidden bytes %q", path, needle)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func openTestStore(t *testing.T, opts Options) *FileStore {
	t.Helper()
	st, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestPersistenceRoundtripReopen(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now

	st := openTestStore(t, opts)
	if st.Recovery().HadCorruption {
		t.Fatalf("fresh store reported corruption: %+v", st.Recovery())
	}
	if _, err := os.Stat(filepath.Join(dir, ownerFileName)); err != nil {
		t.Fatalf("owner file missing while open: %v", err)
	}

	sess, err := st.StartSession(ctx, Session{
		ID:           "sess-1",
		MetadataJSON: `{"scope":"monitor","config":{"scalePercent":50}}`,
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if sess.Epoch != 1 || sess.Phase != PhaseActive || sess.StartedAtUs == 0 || sess.MetadataJSON == "" {
		t.Fatalf("unexpected started session: %+v", sess)
	}
	active := PhaseActive
	sess, err = st.UpdateSession(ctx, sess.ID, SessionPatch{Phase: &active, MetadataJSON: strPtr(`{"scope":"window"}`)})
	if err != nil {
		t.Fatalf("UpdateSession: %v", err)
	}
	if sess.LastRevision != 1 {
		t.Fatalf("revision = %d, want 1", sess.LastRevision)
	}
	sess, err = st.FinishSession(ctx, sess.ID, "user_stopped")
	if err != nil {
		t.Fatalf("FinishSession: %v", err)
	}
	if sess.Phase != PhaseEnded || sess.EndedAtUs == 0 || sess.EndedReason != "user_stopped" || sess.LastRevision != 2 {
		t.Fatalf("unexpected finished session: %+v", sess)
	}
	// FinishSession is idempotent.
	again, err := st.FinishSession(ctx, sess.ID, "different")
	if err != nil {
		t.Fatalf("FinishSession idempotent: %v", err)
	}
	if again.EndedReason != "user_stopped" || again.LastRevision != sess.LastRevision {
		t.Fatalf("idempotent finish changed session: %+v", again)
	}

	sess2, err := st.StartSession(ctx, Session{ID: "sess-2", Epoch: 3})
	if err != nil {
		t.Fatalf("StartSession 2: %v", err)
	}
	if sess2.Epoch != 3 {
		t.Fatalf("explicit epoch = %d, want 3", sess2.Epoch)
	}

	act, err := st.AcceptAction(ctx, Action{
		ID:            "act-1",
		SessionID:     "sess-2",
		StreamID:      "main",
		Seq:           7,
		CommandID:     "cmd-1",
		Type:          "click",
		TargetDigest:  "sha256:abcdef",
		TargetSummary: "Save button",
		MetadataJSON:  `{"scalePercent":100}`,
	})
	if err != nil {
		t.Fatalf("AcceptAction: %v", err)
	}
	if act.Status != ActionAccepted || act.Delivery != DeliveryNotStarted || act.Revision != 1 {
		t.Fatalf("unexpected accepted action: %+v", act)
	}
	act, err = st.MarkActionPending(ctx, act.ID, ActionQueued)
	if err != nil {
		t.Fatalf("MarkActionPending: %v", err)
	}
	if act.Status != ActionQueued || act.Revision != 2 {
		t.Fatalf("unexpected queued action: %+v", act)
	}
	act, err = st.MarkActionExecuting(ctx, act.ID)
	if err != nil {
		t.Fatalf("MarkActionExecuting: %v", err)
	}
	if act.Status != ActionExecuting || act.Delivery != DeliveryUnknown || act.StartedAtUs == 0 {
		t.Fatalf("unexpected executing action: %+v", act)
	}
	act, err = st.FinishAction(ctx, ActionResult{
		ID:           act.ID,
		Status:       ActionDelivered,
		ErrorCode:    "",
		ErrorDetail:  "",
		MetadataJSON: `{"result":"ok"}`,
	})
	if err != nil {
		t.Fatalf("FinishAction: %v", err)
	}
	if act.Status != ActionDelivered || act.Delivery != DeliveryDelivered || act.FinishedAtUs == 0 {
		t.Fatalf("unexpected finished action: %+v", act)
	}

	con, err := st.RecordConsent(ctx, Consent{
		ID:           "con-1",
		SessionID:    "sess-2",
		ActionID:     "act-1",
		ActionDigest: "sha256:abcdef",
		RuleID:       "protected_target",
		Risk:         "high",
	})
	if err != nil {
		t.Fatalf("RecordConsent: %v", err)
	}
	if con.Decision != ConsentPending {
		t.Fatalf("consent decision = %q, want pending", con.Decision)
	}
	con, err = st.DecideConsent(ctx, con.ID, ConsentApproved, "ui")
	if err != nil {
		t.Fatalf("DecideConsent: %v", err)
	}
	if con.Decision != ConsentApproved || con.Channel != "ui" || con.DecidedAtUs == 0 {
		t.Fatalf("unexpected decided consent: %+v", con)
	}

	cp, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID:   "sess-2",
		Epoch:       3,
		Revision:    1,
		Phase:       PhaseActive,
		PayloadJSON: `{"overlay":{"canvases":[]},"queue":["act-1"]}`,
	})
	if err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}
	if cp.ID <= 0 {
		t.Fatalf("checkpoint id = %d", cp.ID)
	}

	res, err := st.WriteResource(ctx, ResourceInput{
		URI:     "ocu://notes/note-1",
		Content: []byte("# hello\nworld"),
	})
	if err != nil {
		t.Fatalf("WriteResource: %v", err)
	}
	if res.Version != 1 || res.Kind != ResourceKindNote || res.Mime != defaultNoteMime {
		t.Fatalf("unexpected resource: %+v", res)
	}

	// End sess-2 so reopening is a pure roundtrip without recovery changes.
	if _, err := st.FinishSession(ctx, "sess-2", "done"); err != nil {
		t.Fatalf("FinishSession 2: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ownerFileName)); !os.IsNotExist(err) {
		t.Fatalf("owner file should be removed after Close, err=%v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close should be idempotent: %v", err)
	}
	if _, err := st.GetSession(ctx, "sess-1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed store error = %v, want ErrClosed", err)
	}

	st2 := openTestStore(t, opts)
	rec := st2.Recovery()
	if rec.HadCorruption || len(rec.RecoveredSessions) != 0 || len(rec.RecoveredActions) != 0 {
		t.Fatalf("clean reopen unexpectedly recovered: %+v", rec)
	}
	sessions, err := st2.ListSessions(ctx)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("ListSessions = %d, %v", len(sessions), err)
	}
	gotAct, err := st2.GetAction(ctx, "act-1")
	if err != nil {
		t.Fatalf("GetAction after reopen: %v", err)
	}
	if gotAct.Status != ActionDelivered || gotAct.Delivery != DeliveryDelivered || gotAct.TargetSummary != "Save button" {
		t.Fatalf("action mismatch after reopen: %+v", gotAct)
	}
	gotCon, err := st2.GetConsent(ctx, "con-1")
	if err != nil || gotCon.Decision != ConsentApproved || gotCon.Channel != "ui" {
		t.Fatalf("consent mismatch after reopen: %+v, %v", gotCon, err)
	}
	cps, err := st2.ListCheckpoints(ctx, "sess-2")
	if err != nil || len(cps) != 1 || cps[0].ID != cp.ID || cps[0].PayloadJSON != cp.PayloadJSON {
		t.Fatalf("checkpoint mismatch after reopen: %+v, %v", cps, err)
	}
	gotRes, err := st2.ReadResource(ctx, "ocu://notes/note-1")
	if err != nil {
		t.Fatalf("ReadResource after reopen: %v", err)
	}
	if string(gotRes.Content) != "# hello\nworld" || gotRes.Version != 1 || gotRes.Encrypted {
		t.Fatalf("resource mismatch after reopen: %+v", gotRes)
	}
}

func strPtr(s string) *string { return &s }

func TestNoRawSecretContentInFiles(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now

	const sentinel = "SENTINEL_RAW_SECRET_9f3a7c"
	st := openTestStore(t, opts)

	sess, err := st.StartSession(ctx, Session{
		ID: "sess-secret",
		MetadataJSON: `{
			"scope":"monitor",
			"password":"` + sentinel + `",
			"nested":{"type_text":"` + sentinel + `","setValue":"` + sentinel + `"},
			"pendingNonces":["` + sentinel + `"],
			"approvalToken":"` + sentinel + `",
			"prompt":"` + sentinel + `",
			"body":"` + sentinel + `",
			"content":"` + sentinel + `"
		}`,
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if bytes.Contains([]byte(sess.MetadataJSON), []byte(sentinel)) {
		t.Fatalf("session metadata leaked sentinel: %s", sess.MetadataJSON)
	}

	act, err := st.AcceptAction(ctx, Action{
		ID:            "act-secret",
		SessionID:     sess.ID,
		Type:          "type_text",
		TargetDigest:  "sha256:deadbeef",
		TargetSummary: "Password field",
		MetadataJSON:  `{"params":{"type_text":"` + sentinel + `","set_value":"` + sentinel + `"},"nonce":"` + sentinel + `"}`,
	})
	if err != nil {
		t.Fatalf("AcceptAction: %v", err)
	}
	if bytes.Contains([]byte(act.MetadataJSON), []byte(sentinel)) {
		t.Fatalf("action metadata leaked sentinel: %s", act.MetadataJSON)
	}
	if _, err := st.MarkActionExecuting(ctx, act.ID); err != nil {
		t.Fatalf("MarkActionExecuting: %v", err)
	}
	act, err = st.FinishAction(ctx, ActionResult{
		ID:          act.ID,
		Status:      ActionFailed,
		Delivery:    DeliveryNotStarted,
		ErrorCode:   "backend/failed",
		ErrorDetail: "backend rejected password=" + sentinel + " type_text=" + sentinel + " set_value=" + sentinel + " Bearer " + sentinel,
	})
	if err != nil {
		t.Fatalf("FinishAction: %v", err)
	}
	if bytes.Contains([]byte(act.ErrorDetailRedacted), []byte(sentinel)) {
		t.Fatalf("error detail leaked sentinel: %s", act.ErrorDetailRedacted)
	}
	if act.ErrorDetailRedacted == "" {
		t.Fatalf("expected redacted error detail to be recorded")
	}

	cp, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID: sess.ID,
		PayloadJSON: `{
			"overlay":{"canvases":[]},
			"pendingConsents":[{"id":"con-1","nonce":"` + sentinel + `","approvalToken":"` + sentinel + `"}],
			"nonce":"` + sentinel + `"
		}`,
	})
	if err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}
	if bytes.Contains([]byte(cp.PayloadJSON), []byte(sentinel)) {
		t.Fatalf("checkpoint payload leaked sentinel: %s", cp.PayloadJSON)
	}
	if !bytes.Contains([]byte(cp.PayloadJSON), []byte("con-1")) {
		t.Fatalf("checkpoint payload should keep non-secret ids: %s", cp.PayloadJSON)
	}

	if _, err := st.RecordConsent(ctx, Consent{
		ID:           "con-1",
		SessionID:    sess.ID,
		ActionID:     act.ID,
		ActionDigest: "sha256:deadbeef",
		RuleID:       "sensitive_action",
		Risk:         "high",
	}); err != nil {
		t.Fatalf("RecordConsent: %v", err)
	}

	// Exercise journal, snapshot, resource, and owner writes on disk.
	if _, err := st.WriteResource(ctx, ResourceInput{
		URI:     "ocu://tasks/task-1",
		Content: []byte(`{"title":"review checklist","status":"open"}`),
	}); err != nil {
		t.Fatalf("WriteResource: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	assertBytesAbsentInDir(t, dir, []byte(sentinel))
}

func TestCheckpointRetentionAndLimits(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	opts.MaxCheckpointsPerSession = 3
	opts.MaxCheckpointPayloadBytes = 128

	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "sess-cp"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	var ids []int64
	for i := 0; i < 5; i++ {
		cp, err := st.SaveCheckpoint(ctx, Checkpoint{
			SessionID:   "sess-cp",
			PayloadJSON: `{"step":` + string(rune('0'+i)) + `}`,
		})
		if err != nil {
			t.Fatalf("SaveCheckpoint %d: %v", i, err)
		}
		ids = append(ids, cp.ID)
	}
	cps, err := st.ListCheckpoints(ctx, "sess-cp")
	if err != nil {
		t.Fatalf("ListCheckpoints: %v", err)
	}
	if len(cps) != 3 {
		t.Fatalf("retained checkpoints = %d, want 3", len(cps))
	}
	for i, cp := range cps {
		want := ids[len(ids)-3+i]
		if cp.ID != want {
			t.Fatalf("retained checkpoint[%d] id = %d, want %d", i, cp.ID, want)
		}
	}
	if cps[len(cps)-1].PayloadJSON != `{"step":4}` {
		t.Fatalf("latest payload = %s", cps[len(cps)-1].PayloadJSON)
	}

	if _, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID:   "sess-cp",
		PayloadJSON: `{"blob":"` + string(bytes.Repeat([]byte("x"), 200)) + `"}`,
	}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized checkpoint error = %v, want ErrTooLarge", err)
	}
	if _, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID:   "sess-cp",
		PayloadJSON: `["not","an","object"]`,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-object checkpoint error = %v, want ErrInvalid", err)
	}
	if _, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID: "missing-session", PayloadJSON: `{}`,
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session checkpoint error = %v, want ErrNotFound", err)
	}

	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2 := openTestStore(t, opts)
	cps2, err := st2.ListCheckpoints(ctx, "sess-cp")
	if err != nil || len(cps2) != 3 {
		t.Fatalf("reopened checkpoints = %d, %v", len(cps2), err)
	}
	// Recovered active session retains checkpoints untouched.
	if cps2[2].PayloadJSON != `{"step":4}` {
		t.Fatalf("reopened latest payload = %s", cps2[2].PayloadJSON)
	}
}

func TestJournalCompactionAndBoundedGrowth(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	opts.MaxJournalEntries = 8
	opts.MaxActionsPerSession = 1000

	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "sess-journal"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	const totalActions = 40
	for i := 0; i < totalActions; i++ {
		id := "act-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		if _, err := st.AcceptAction(ctx, Action{
			ID:            id,
			SessionID:     "sess-journal",
			Type:          "click",
			TargetDigest:  "sha256:0123",
			TargetSummary: "button",
		}); err != nil {
			t.Fatalf("AcceptAction %d: %v", i, err)
		}
	}
	// Journal must never grow unbounded; each line is bounded and compaction
	// triggers every MaxJournalEntries entries.
	journalData, err := os.ReadFile(filepath.Join(dir, journalFileName))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	journalLines := bytes.Count(journalData, []byte{'\n'})
	if journalLines >= opts.MaxJournalEntries+1 {
		t.Fatalf("journal has %d lines, want < %d", journalLines, opts.MaxJournalEntries+1)
	}
	if len(journalData) > 64*1024 {
		t.Fatalf("journal unexpectedly large: %d bytes", len(journalData))
	}
	// Force a final compaction and verify the snapshot contains all actions.
	if err := st.Compact(ctx); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if journalData, err := os.ReadFile(filepath.Join(dir, journalFileName)); err != nil || len(journalData) != 0 {
		t.Fatalf("journal should be reset after Compact: len=%d err=%v", len(journalData), err)
	}
	snapData, err := os.ReadFile(filepath.Join(dir, snapshotFileName))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var env snapshotEnvelope
	if err := json.Unmarshal(snapData, &env); err != nil {
		t.Fatalf("snapshot envelope: %v", err)
	}
	var stSnap storeState
	if err := json.Unmarshal(env.State, &stSnap); err != nil {
		t.Fatalf("snapshot state: %v", err)
	}
	if len(stSnap.Actions) != totalActions {
		t.Fatalf("snapshot actions = %d, want %d", len(stSnap.Actions), totalActions)
	}

	// Close/reopen keeps every action.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2 := openTestStore(t, opts)
	actions, err := st2.ListActions(ctx, "sess-journal")
	if err != nil || len(actions) != totalActions {
		t.Fatalf("reopened actions = %d, %v", len(actions), err)
	}
}

func TestPruneRetention(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	opts.MaxActionsPerSession = 5
	opts.JournalRetentionDays = 30

	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "sess-prune"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8"} {
		if _, err := st.AcceptAction(ctx, Action{
			ID: id, SessionID: "sess-prune", Type: "click", TargetDigest: "sha256:aa", TargetSummary: "x",
		}); err != nil {
			t.Fatalf("AcceptAction %s: %v", id, err)
		}
		if _, err := st.FinishAction(ctx, ActionResult{ID: id, Status: ActionFailed, Delivery: DeliveryNotStarted}); err != nil {
			t.Fatalf("FinishAction %s: %v", id, err)
		}
	}
	pr, err := st.Prune(ctx, clock.Now())
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if pr.PrunedActions != 3 {
		t.Fatalf("pruned actions = %d, want 3", pr.PrunedActions)
	}
	actions, err := st.ListActions(ctx, "sess-prune")
	if err != nil || len(actions) != 5 {
		t.Fatalf("remaining actions = %d, %v", len(actions), err)
	}
	for _, act := range actions {
		if act.ID == "a1" || act.ID == "a2" || act.ID == "a3" {
			t.Fatalf("oldest action %s should have been pruned", act.ID)
		}
	}

	// Age out everything after 31 days; also prune ended sessions with no
	// remaining actions together with their consents and checkpoints.
	if _, err := st.StartSession(ctx, Session{ID: "sess-old"}); err != nil {
		t.Fatalf("StartSession old: %v", err)
	}
	if _, err := st.RecordConsent(ctx, Consent{ID: "con-old", SessionID: "sess-old", ActionDigest: "sha256:aa"}); err != nil {
		t.Fatalf("RecordConsent: %v", err)
	}
	if _, err := st.SaveCheckpoint(ctx, Checkpoint{SessionID: "sess-old", PayloadJSON: `{"x":1}`}); err != nil {
		t.Fatalf("SaveCheckpoint old: %v", err)
	}
	if _, err := st.FinishSession(ctx, "sess-old", "done"); err != nil {
		t.Fatalf("FinishSession old: %v", err)
	}

	clock.Advance(31 * 24 * time.Hour)
	pr, err = st.Prune(ctx, clock.Now())
	if err != nil {
		t.Fatalf("Prune after advance: %v", err)
	}
	if pr.PrunedActions != 5 {
		t.Fatalf("aged-out actions = %d, want 5", pr.PrunedActions)
	}
	if pr.PrunedSessions != 1 || pr.PrunedConsents != 1 || pr.PrunedCheckpoints != 1 {
		t.Fatalf("unexpected prune counts: %+v", pr)
	}
	if _, err := st.GetSession(ctx, "sess-old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old session error = %v, want ErrNotFound", err)
	}
	if _, err := st.GetSession(ctx, "sess-prune"); err != nil {
		t.Fatalf("active session should remain: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2 := openTestStore(t, opts)
	sessions, err := st2.ListSessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].ID != "sess-prune" {
		t.Fatalf("reopened sessions = %+v, %v", sessions, err)
	}
}

func TestActionValidationAndRejects(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	opts := DefaultOptions(t.TempDir())
	opts.Now = clock.Now
	st := openTestStore(t, opts)
	if _, err := st.StartSession(ctx, Session{ID: "s"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := st.AcceptAction(ctx, Action{ID: "bad", SessionID: "missing", Type: "click"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session accept error = %v", err)
	}
	if _, err := st.AcceptAction(ctx, Action{ID: "a", SessionID: "s", Type: "click"}); err != nil {
		t.Fatalf("AcceptAction: %v", err)
	}
	if _, err := st.AcceptAction(ctx, Action{ID: "a", SessionID: "s", Type: "click"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate accept error = %v", err)
	}
	if _, err := st.FinishAction(ctx, ActionResult{ID: "a", Status: ActionExecuting}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-final FinishAction error = %v", err)
	}
	if _, err := st.FinishAction(ctx, ActionResult{ID: "a", Status: ActionDelivered, Delivery: DeliveryUnknown}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched status/delivery error = %v", err)
	}
	if _, err := st.MarkActionExecuting(ctx, "a"); err != nil {
		t.Fatalf("MarkActionExecuting: %v", err)
	}
	if _, err := st.MarkActionPending(ctx, "a", ActionQueued); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("executing->pending error = %v", err)
	}
	if _, err := st.FinishAction(ctx, ActionResult{ID: "a", Status: ActionCancelled}); err != nil {
		t.Fatalf("FinishAction cancelled: %v", err)
	}
	if _, err := st.FinishAction(ctx, ActionResult{ID: "a", Status: ActionFailed}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("final->final error = %v", err)
	}
	// Invalid metadata (non-object JSON) is rejected.
	if _, err := st.StartSession(ctx, Session{ID: "s2", MetadataJSON: `[1,2,3]`}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-object metadata error = %v", err)
	}
	// Invalid session ID path traversal rejected.
	if _, err := st.StartSession(ctx, Session{ID: "../evil"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("path traversal session id error = %v", err)
	}
}
