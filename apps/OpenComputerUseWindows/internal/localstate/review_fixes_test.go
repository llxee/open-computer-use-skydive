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

func TestPublicWritesRejectRecoveredPhase(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	st := openTestStore(t, opts)

	if _, err := st.StartSession(ctx, Session{ID: "sess-recovered-public", Phase: PhaseRecovered}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("StartSession PhaseRecovered error = %v, want ErrInvalid", err)
	}
	if _, err := st.GetSession(ctx, "sess-recovered-public"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected StartSession created session: %v", err)
	}

	if _, err := st.StartSession(ctx, Session{ID: "sess-public", Phase: PhaseActive}); err != nil {
		t.Fatalf("StartSession active: %v", err)
	}
	recovered := PhaseRecovered
	if _, err := st.UpdateSession(ctx, "sess-public", SessionPatch{Phase: &recovered}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateSession PhaseRecovered error = %v, want ErrInvalid", err)
	}
	got, err := st.GetSession(ctx, "sess-public")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.Phase != PhaseActive || got.Epoch != 1 {
		t.Fatalf("rejected UpdateSession changed session: %+v", got)
	}

	if _, err := st.SaveCheckpoint(ctx, Checkpoint{
		SessionID:   "sess-public",
		Phase:       PhaseRecovered,
		PayloadJSON: `{"scope":"monitor"}`,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveCheckpoint PhaseRecovered error = %v, want ErrInvalid", err)
	}
	if cps, err := st.ListCheckpoints(ctx, "sess-public"); err != nil || len(cps) != 0 {
		t.Fatalf("rejected checkpoint persisted: %+v, %v", cps, err)
	}

	// Internal recovery is still allowed to assign PhaseRecovered.
	rec, err := st.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if len(rec.RecoveredSessions) != 1 || rec.RecoveredSessions[0].SessionID != "sess-public" || rec.RecoveredSessions[0].NewPhase != PhaseRecovered {
		t.Fatalf("unexpected recovery result: %+v", rec)
	}
	got, err = st.GetSession(ctx, "sess-public")
	if err != nil {
		t.Fatalf("GetSession after Recover: %v", err)
	}
	if got.Phase != PhaseRecovered || got.Epoch != 2 {
		t.Fatalf("internal Recover did not set PhaseRecovered: %+v", got)
	}
}

func TestRedactionCoversStandaloneTokenFormats(t *testing.T) {
	secrets := []string{
		"sk-standalone12345",
		"ghp_abcdefgh12345678",
		"github_pat_abcdefgh12345678",
		"xoxb-1234567890-abcdef",
		"AKIAABCDEFGHIJKLMNOP",
		"AIzaSyA1234567890abcdefghijk",
		"sk_live_abcdefgh123456",
		"rk_test_abcdefgh123456",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.signature12345",
		"bearer-secret-value",
		"basic-secret-value",
	}
	text := strings.Join([]string{
		"standalone " + secrets[0],
		"github " + secrets[1],
		"pat " + secrets[2],
		"slack " + secrets[3],
		"aws " + secrets[4],
		"google " + secrets[5],
		"stripe " + secrets[6],
		"stripe rk " + secrets[7],
		"jwt " + secrets[8],
		"Authorization: Bearer " + secrets[9],
		"Authorization: Basic " + secrets[10],
		"api_key=plainkey123 access_token=accesstoken123 refresh_token=refreshtoken123",
	}, "; ")
	out := RedactText(text, 0)
	if !strings.Contains(out, redactedValue) {
		t.Fatalf("RedactText did not insert redaction marker: %q", out)
	}
	for _, secret := range append(secrets, "plainkey123", "accesstoken123", "refreshtoken123") {
		if strings.Contains(out, secret) {
			t.Fatalf("RedactText leaked %q in %q", secret, out)
		}
	}
	// Non-secret words that merely contain "sk-" must not be mangled.
	if got := RedactText("task-abcdefgh is a normal word", 0); got != "task-abcdefgh is a normal word" {
		t.Fatalf("non-secret text was over-redacted: %q", got)
	}
}

func TestPersistedErrorDetailAndJournalRedactStandaloneTokens(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	st := openTestStore(t, opts)

	const (
		skSecret   = "sk-journalsecret12345"
		ghpSecret  = "ghp_journalsecret12345"
		jwtSecret  = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.journalsig12345"
		metaSecret = "sk-metasecret123456789"
	)
	sess, err := st.StartSession(ctx, Session{
		ID:           "sess-redact",
		MetadataJSON: `{"scope":"monitor","note":"` + metaSecret + `"}`,
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	act, err := st.AcceptAction(ctx, Action{
		ID:           "act-redact",
		SessionID:    sess.ID,
		Type:         "type_text",
		MetadataJSON: `{"note":"` + metaSecret + `"}`,
	})
	if err != nil {
		t.Fatalf("AcceptAction: %v", err)
	}
	if _, err := st.MarkActionExecuting(ctx, act.ID); err != nil {
		t.Fatalf("MarkActionExecuting: %v", err)
	}
	act, err = st.FinishAction(ctx, ActionResult{
		ID:          act.ID,
		Status:      ActionFailed,
		Delivery:    DeliveryNotStarted,
		ErrorCode:   "backend/failed",
		ErrorDetail: "backend rejected key=" + skSecret + " github=" + ghpSecret + " jwt=" + jwtSecret,
	})
	if err != nil {
		t.Fatalf("FinishAction: %v", err)
	}
	for _, secret := range []string{skSecret, ghpSecret, jwtSecret} {
		if strings.Contains(act.ErrorDetailRedacted, secret) {
			t.Fatalf("ErrorDetailRedacted leaked %q: %s", secret, act.ErrorDetailRedacted)
		}
	}
	if act.ErrorDetailRedacted == "" || !strings.Contains(act.ErrorDetailRedacted, redactedValue) {
		t.Fatalf("expected redacted error detail marker, got %q", act.ErrorDetailRedacted)
	}

	journalPath := filepath.Join(dir, journalFileName)
	journalData, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	for _, secret := range []string{skSecret, ghpSecret, jwtSecret, metaSecret} {
		if bytes.Contains(journalData, []byte(secret)) {
			t.Fatalf("journal on disk leaked %q: %s", secret, journalData)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, secret := range []string{skSecret, ghpSecret, jwtSecret, metaSecret} {
		assertBytesAbsentInDir(t, dir, []byte(secret))
	}
}

func TestFailedJournalApplyDoesNotOrphanLaterEntries(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	st := openTestStore(t, opts)

	if _, err := st.StartSession(ctx, Session{ID: "sess-valid"}); err != nil {
		t.Fatalf("StartSession valid: %v", err)
	}
	journalPath := filepath.Join(dir, journalFileName)
	before, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("read journal before: %v", err)
	}
	if len(before) == 0 {
		t.Fatal("expected journal entry for valid session")
	}

	// Directly force a payload that marshals but fails apply validation.
	if err := st.commitLocked(opSessionPut, Session{ID: "bad id with spaces", Phase: PhaseActive}); err == nil {
		t.Fatal("invalid journal payload unexpectedly committed")
	}
	after, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("read journal after failed apply: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("failed commit left journal bytes behind:\nbefore=%s\nafter=%s", before, after)
	}

	// The next valid commit must reuse the sequence cleanly and replay on Open.
	if _, err := st.StartSession(ctx, Session{ID: "sess-later"}); err != nil {
		t.Fatalf("StartSession later: %v", err)
	}
	journalData, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("read journal after later commit: %v", err)
	}
	if got := bytes.Count(journalData, []byte{'\n'}); got != 2 {
		t.Fatalf("journal lines after later commit = %d, want 2: %s", got, journalData)
	}

	// Simulate an abrupt kill before Close compaction and reopen the copy.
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
	if rec.HadCorruption || rec.JournalStatus != "loaded" {
		t.Fatalf("reopen after failed apply reported corruption: %+v", rec)
	}
	if rec.ReplayedJournalEntries != 2 {
		t.Fatalf("replayed journal entries = %d, want 2", rec.ReplayedJournalEntries)
	}
	// Recovery re-applies crash semantics to active sessions, but both must exist.
	if _, err := st2.GetSession(ctx, "sess-valid"); err != nil {
		t.Fatalf("GetSession sess-valid after reopen: %v", err)
	}
	later, err := st2.GetSession(ctx, "sess-later")
	if err != nil {
		t.Fatalf("GetSession sess-later after reopen: %v", err)
	}
	if later.Phase != PhaseRecovered {
		t.Fatalf("sess-later phase after crash recovery = %q, want %q", later.Phase, PhaseRecovered)
	}
}
