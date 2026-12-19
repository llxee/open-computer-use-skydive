package localstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidateResourceURI(t *testing.T) {
	valid := []string{
		"ocu://tasks",
		"ocu://tasks/t1",
		"ocu://tasks/task-1.2",
		"ocu://notes/n-1",
		"ocu://notes/note_1.v2",
		"ocu://sessions/sess-1/summary",
		"ocu://sessions/sess-1/journal",
	}
	for _, uri := range valid {
		if err := ValidateResourceURI(uri); err != nil {
			t.Errorf("ValidateResourceURI(%q) = %v, want nil", uri, err)
		}
	}
	invalid := []string{
		"",
		"ocu://",
		"ocu://other",
		"file:///etc/passwd",
		"C:\\Windows\\win.ini",
		"http://example.com",
		"OCU://notes/a",
		"ocu://notes/",
		"ocu://notes/.",
		"ocu://notes/..",
		"ocu://notes/.hidden",
		"ocu://notes/a..b",
		"ocu://notes/../secret",
		"ocu://notes/a/../b",
		"ocu://notes/a/b",
		"ocu://notes/%2e%2e",
		"ocu://notes/a?x=1",
		"ocu://notes/a#frag",
		"ocu://notes/a\\b",
		"ocu://notes/a b",
		"ocu://notes/" + strings.Repeat("a", 65),
		"ocu://tasks/",
		"ocu://tasks/../x",
		"ocu://tasks/a/b",
		"ocu://sessions/../summary",
		"ocu://sessions/s1/other",
		"ocu://sessions/s1",
		"ocu://sessions/s1/summary/extra",
		"ocu://sessions//summary",
	}
	for _, uri := range invalid {
		if err := ValidateResourceURI(uri); !errors.Is(err, ErrInvalidURI) {
			t.Errorf("ValidateResourceURI(%q) = %v, want ErrInvalidURI", uri, err)
		}
	}
}

func TestResourceCRUDAndDerivedViews(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	dir := t.TempDir()
	opts := DefaultOptions(dir)
	opts.Now = clock.Now
	st := openTestStore(t, opts)

	if _, err := st.StartSession(ctx, Session{ID: "sess-r"}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := st.AcceptAction(ctx, Action{
		ID: "act-r", SessionID: "sess-r", Type: "click", TargetDigest: "sha256:aaaa", TargetSummary: "Save",
		MetadataJSON: `{"password":"` + "SENTINEL" + `"}`,
	}); err != nil {
		t.Fatalf("AcceptAction: %v", err)
	}

	// Invalid URIs are rejected across all resource methods.
	for _, uri := range []string{"file:///etc/passwd", "ocu://notes/../x", "ocu://notes/a/../b", "ocu://notes/%2e%2e", "ocu://sessions/../summary", "OCU://notes/a"} {
		if _, err := st.ReadResource(ctx, uri); !errors.Is(err, ErrInvalidURI) {
			t.Fatalf("ReadResource(%q) error = %v, want ErrInvalidURI", uri, err)
		}
		if _, err := st.WriteResource(ctx, ResourceInput{URI: uri, Content: []byte("x")}); !errors.Is(err, ErrInvalidURI) {
			t.Fatalf("WriteResource(%q) error = %v, want ErrInvalidURI", uri, err)
		}
		if err := st.DeleteResource(ctx, uri); !errors.Is(err, ErrInvalidURI) {
			t.Fatalf("DeleteResource(%q) error = %v, want ErrInvalidURI", uri, err)
		}
	}

	// Write/read/version note.
	note, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/note-1", Content: []byte("hello")})
	if err != nil {
		t.Fatalf("WriteResource note: %v", err)
	}
	if note.Version != 1 || note.Kind != ResourceKindNote || note.Mime != defaultNoteMime || note.Encrypted {
		t.Fatalf("unexpected note: %+v", note)
	}
	clock.Advance(1000_000_000)
	note2, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/note-1", Mime: "text/plain", Content: []byte("hello again")})
	if err != nil {
		t.Fatalf("WriteResource note update: %v", err)
	}
	if note2.Version != 2 || note2.CreatedAtUs != note.CreatedAtUs || note2.UpdatedAtUs <= note.UpdatedAtUs || note2.Mime != "text/plain" {
		t.Fatalf("unexpected updated note: %+v", note2)
	}
	got, err := st.ReadResource(ctx, "ocu://notes/note-1")
	if err != nil || string(got.Content) != "hello again" || got.Version != 2 {
		t.Fatalf("ReadResource note = %+v, %v", got, err)
	}

	// Task resource and derived tasks list.
	task, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://tasks/task-1", Content: []byte(`{"title":"T1","status":"open"}`)})
	if err != nil {
		t.Fatalf("WriteResource task: %v", err)
	}
	if task.Kind != ResourceKindTask || task.Mime != defaultTasksMime {
		t.Fatalf("unexpected task resource: %+v", task)
	}
	derivedTasks, err := st.ReadResource(ctx, "ocu://tasks")
	if err != nil {
		t.Fatalf("ReadResource tasks list: %v", err)
	}
	if derivedTasks.Kind != ResourceKindTasks || !strings.Contains(string(derivedTasks.Content), "ocu://tasks/task-1") {
		t.Fatalf("derived tasks list = %s", derivedTasks.Content)
	}
	// Explicit tasks collection can be written and read back.
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://tasks", Content: []byte(`{"items":["task-1"]}`)}); err != nil {
		t.Fatalf("WriteResource tasks collection: %v", err)
	}
	explicitTasks, err := st.ReadResource(ctx, "ocu://tasks")
	if err != nil || string(explicitTasks.Content) != `{"items":["task-1"]}` {
		t.Fatalf("explicit tasks collection = %+v, %v", explicitTasks, err)
	}
	if err := st.DeleteResource(ctx, "ocu://tasks"); err != nil {
		t.Fatalf("DeleteResource tasks collection: %v", err)
	}
	derivedAgain, err := st.ReadResource(ctx, "ocu://tasks")
	if err != nil || strings.Contains(string(derivedAgain.Content), `"items"`) || !strings.Contains(string(derivedAgain.Content), "task-1") {
		t.Fatalf("tasks collection after delete = %s, %v", derivedAgain.Content, err)
	}

	// Listing returns metadata without content, sorted by URI.
	list, err := st.ListResources(ctx, "")
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if len(list) != 2 || list[0].URI != "ocu://notes/note-1" || list[1].URI != "ocu://tasks/task-1" {
		t.Fatalf("ListResources = %+v", list)
	}
	for _, r := range list {
		if r.Content != nil {
			t.Fatalf("ListResources leaked content for %s", r.URI)
		}
	}
	notesOnly, err := st.ListResources(ctx, "ocu://notes/")
	if err != nil || len(notesOnly) != 1 || notesOnly[0].URI != "ocu://notes/note-1" {
		t.Fatalf("ListResources notes prefix = %+v, %v", notesOnly, err)
	}
	if _, err := st.ListResources(ctx, "not-a-prefix"); !errors.Is(err, ErrInvalidURI) {
		t.Fatalf("invalid prefix error = %v", err)
	}

	// Derived session summary and journal.
	summary, err := st.ReadResource(ctx, "ocu://sessions/sess-r/summary")
	if err != nil {
		t.Fatalf("ReadResource summary: %v", err)
	}
	if summary.Kind != ResourceKindSessionSummary || summary.Mime != defaultTasksMime || summary.Encrypted {
		t.Fatalf("unexpected summary resource: %+v", summary)
	}
	var summaryObj map[string]any
	if err := json.Unmarshal(summary.Content, &summaryObj); err != nil {
		t.Fatalf("summary JSON: %v", err)
	}
	if summaryObj["id"] != "sess-r" || summaryObj["phase"] != PhaseActive {
		t.Fatalf("summary content = %s", summary.Content)
	}
	if bytes.Contains(summary.Content, []byte("SENTINEL")) {
		t.Fatalf("summary leaked action metadata secret")
	}
	counts, ok := summaryObj["actionCounts"].(map[string]any)
	if !ok || counts[ActionAccepted] != float64(1) {
		t.Fatalf("summary actionCounts = %#v", summaryObj["actionCounts"])
	}

	journal, err := st.ReadResource(ctx, "ocu://sessions/sess-r/journal")
	if err != nil {
		t.Fatalf("ReadResource journal: %v", err)
	}
	if journal.Kind != ResourceKindSessionJournal {
		t.Fatalf("unexpected journal kind %q", journal.Kind)
	}
	var journalObj struct {
		SessionID string `json:"sessionId"`
		Actions   []struct {
			ID            string `json:"id"`
			Type          string `json:"type"`
			Status        string `json:"status"`
			Delivery      string `json:"delivery"`
			TargetSummary string `json:"targetSummary"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(journal.Content, &journalObj); err != nil {
		t.Fatalf("journal JSON: %v", err)
	}
	if journalObj.SessionID != "sess-r" || len(journalObj.Actions) != 1 || journalObj.Actions[0].ID != "act-r" {
		t.Fatalf("journal content = %s", journal.Content)
	}
	if bytes.Contains(journal.Content, []byte("SENTINEL")) {
		t.Fatalf("journal leaked secret")
	}
	if _, err := st.ReadResource(ctx, "ocu://sessions/missing/summary"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session summary error = %v", err)
	}
	// Session resources are read-only.
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://sessions/sess-r/summary", Content: []byte("x")}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("write session resource error = %v", err)
	}
	if err := st.DeleteResource(ctx, "ocu://sessions/sess-r/journal"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete session resource error = %v", err)
	}

	// Delete stored resource.
	if err := st.DeleteResource(ctx, "ocu://notes/note-1"); err != nil {
		t.Fatalf("DeleteResource note: %v", err)
	}
	if _, err := st.ReadResource(ctx, "ocu://notes/note-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted note read error = %v", err)
	}
	if err := st.DeleteResource(ctx, "ocu://notes/note-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing error = %v", err)
	}
}

func TestResourceSizeLimitsAndQuota(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	opts := DefaultOptions(t.TempDir())
	opts.Now = clock.Now
	opts.MaxResourceBytes = 60
	opts.MaxTotalResourceBytes = 100
	st := openTestStore(t, opts)

	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/too-big", Content: bytes.Repeat([]byte("a"), 61)}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized single resource error = %v, want ErrTooLarge", err)
	}
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/max-ok", Content: bytes.Repeat([]byte("a"), 60)}); err != nil {
		t.Fatalf("max-size resource: %v", err)
	}
	// Total quota: 60 used, adding 40 fits exactly.
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/fill", Content: bytes.Repeat([]byte("b"), 40)}); err != nil {
		t.Fatalf("fill quota: %v", err)
	}
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/over", Content: []byte("c")}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("quota exceeded error = %v, want ErrQuotaExceeded", err)
	}
	// Replacing an existing resource counts only the delta.
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/max-ok", Content: bytes.Repeat([]byte("a"), 50)}); err != nil {
		t.Fatalf("replace smaller: %v", err)
	}
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/fill", Content: bytes.Repeat([]byte("b"), 51)}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("replace beyond quota error = %v, want ErrQuotaExceeded", err)
	}
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/fill", Content: bytes.Repeat([]byte("b"), 50)}); err != nil {
		t.Fatalf("replace to exact quota: %v", err)
	}
	if err := st.DeleteResource(ctx, "ocu://notes/max-ok"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/new", Content: bytes.Repeat([]byte("c"), 50)}); err != nil {
		t.Fatalf("write after freeing quota: %v", err)
	}
}

type xorEncryptor struct {
	key byte
}

func (e xorEncryptor) Encrypt(plaintext []byte) ([]byte, error) {
	out := make([]byte, len(plaintext))
	for i, b := range plaintext {
		out[i] = b ^ e.key
	}
	return out, nil
}

func (e xorEncryptor) Decrypt(ciphertext []byte) ([]byte, error) {
	return e.Encrypt(ciphertext)
}

func TestEncryptionFlagSemantics(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	const plaintext = "NOTE_SENTINEL_PLAINTEXT_77"

	// Notes encryption enabled without an encryptor: notes cannot be written
	// (no silent plaintext fallback), tasks still work.
	dirNoEnc := t.TempDir()
	opts := DefaultOptions(dirNoEnc)
	opts.Now = clock.Now
	opts.NotesEncrypted = true
	st := openTestStore(t, opts)
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://notes/n1", Content: []byte(plaintext)}); !errors.Is(err, ErrEncryptionUnavailable) {
		t.Fatalf("note write without encryptor error = %v, want ErrEncryptionUnavailable", err)
	}
	if _, err := st.WriteResource(ctx, ResourceInput{URI: "ocu://tasks/t1", Content: []byte(`{"ok":true}`)}); err != nil {
		t.Fatalf("task write should not require note encryption: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertBytesAbsentInDir(t, dirNoEnc, []byte(plaintext))

	// With an encryptor, notes are stored encrypted and transparently
	// decrypted on read; files on disk never contain plaintext.
	dirEnc := t.TempDir()
	encOpts := DefaultOptions(dirEnc)
	encOpts.Now = clock.Now
	encOpts.NotesEncrypted = true
	encOpts.Encryptor = xorEncryptor{key: 0x5A}
	st2, err := Open(encOpts)
	if err != nil {
		t.Fatalf("Open encrypted: %v", err)
	}
	written, err := st2.WriteResource(ctx, ResourceInput{URI: "ocu://notes/n1", Content: []byte(plaintext)})
	if err != nil {
		t.Fatalf("WriteResource encrypted note: %v", err)
	}
	if !written.Encrypted || bytes.Contains(written.Content, []byte(plaintext)) {
		t.Fatalf("note should be stored encrypted: %+v", written)
	}
	read, err := st2.ReadResource(ctx, "ocu://notes/n1")
	if err != nil {
		t.Fatalf("ReadResource encrypted note: %v", err)
	}
	if string(read.Content) != plaintext || !read.Encrypted {
		t.Fatalf("decrypted read = %q encrypted=%v", read.Content, read.Encrypted)
	}
	if err := st2.Close(); err != nil {
		t.Fatalf("Close encrypted: %v", err)
	}
	assertBytesAbsentInDir(t, dirEnc, []byte(plaintext))

	// Reopen with encryptor works; reopen without encryptor errors honestly.
	st3, err := Open(encOpts)
	if err != nil {
		t.Fatalf("reopen encrypted: %v", err)
	}
	read, err = st3.ReadResource(ctx, "ocu://notes/n1")
	if err != nil || string(read.Content) != plaintext {
		t.Fatalf("reopen decrypted read = %q, %v", read.Content, err)
	}
	if err := st3.Close(); err != nil {
		t.Fatalf("Close encrypted reopen: %v", err)
	}

	noEncOpts := encOpts
	noEncOpts.Encryptor = nil
	st4, err := Open(noEncOpts)
	if err != nil {
		t.Fatalf("Open without encryptor: %v", err)
	}
	defer func() { _ = st4.Close() }()
	if _, err := st4.ReadResource(ctx, "ocu://notes/n1"); !errors.Is(err, ErrEncryptionUnavailable) {
		t.Fatalf("encrypted read without encryptor error = %v, want ErrEncryptionUnavailable", err)
	}
}
