package localstate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	snapshotFileName = "snapshot.json"
	journalFileName  = "journal.ndjson"
	metaFileName     = "meta.json"
	ownerFileName    = "owner.json"
	quarantineDir    = "quarantine"
)

// Journal operation names.
const (
	opSessionPut       = "session.put"
	opSessionDelete    = "session.delete"
	opActionPut        = "action.put"
	opActionDelete     = "action.delete"
	opConsentPut       = "consent.put"
	opConsentDelete    = "consent.delete"
	opCheckpointPut    = "checkpoint.put"
	opCheckpointDelete = "checkpoint.delete"
	opResourcePut      = "resource.put"
	opResourceDelete   = "resource.delete"
)

// Meta is the schema/migrations metadata stored in meta.json.
type Meta struct {
	SchemaVersion int               `json:"schemaVersion"`
	Migrations    []MigrationRecord `json:"migrations"`
}

// MigrationRecord is one applied schema migration.
type MigrationRecord struct {
	Version     int   `json:"version"`
	AppliedAtUs int64 `json:"appliedAtUs"`
}

type storeState struct {
	SchemaVersion    int                     `json:"schemaVersion"`
	LastSeq          uint64                  `json:"lastSeq"`
	SavedAtUs        int64                   `json:"savedAtUs,omitempty"`
	Sessions         map[string]Session      `json:"sessions"`
	Actions          map[string]Action       `json:"actions"`
	Consents         map[string]Consent      `json:"consents"`
	Checkpoints      map[string][]Checkpoint `json:"checkpoints"`
	Resources        map[string]Resource     `json:"resources"`
	NextCheckpointID int64                   `json:"nextCheckpointId"`
}

func newStoreState() storeState {
	st := storeState{SchemaVersion: CurrentSchemaVersion}
	st.ensureMaps()
	return st
}

func (st *storeState) ensureMaps() {
	if st.Sessions == nil {
		st.Sessions = map[string]Session{}
	}
	if st.Actions == nil {
		st.Actions = map[string]Action{}
	}
	if st.Consents == nil {
		st.Consents = map[string]Consent{}
	}
	if st.Checkpoints == nil {
		st.Checkpoints = map[string][]Checkpoint{}
	}
	if st.Resources == nil {
		st.Resources = map[string]Resource{}
	}
	if st.SchemaVersion == 0 {
		st.SchemaVersion = CurrentSchemaVersion
	}
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type journalEntry struct {
	Seq  uint64          `json:"seq"`
	Op   string          `json:"op"`
	Data json.RawMessage `json:"data"`
	CRC  uint32          `json:"crc"`
}

type checkpointJournal struct {
	Checkpoint Checkpoint `json:"checkpoint"`
	RemovedIDs []int64    `json:"removedIds,omitempty"`
}

type idPayload struct {
	ID string `json:"id"`
}

type uriPayload struct {
	URI string `json:"uri"`
}

type checkpointDeletePayload struct {
	SessionID string  `json:"sessionId"`
	IDs       []int64 `json:"ids,omitempty"`
}

type ownerFile struct {
	PID           int   `json:"pid"`
	StartedAtUs   int64 `json:"startedAtUs"`
	SchemaVersion int   `json:"schemaVersion"`
}

// FileStore is the crash-safe, stdlib-only file-backed Store implementation.
type FileStore struct {
	mu sync.Mutex

	opts Options
	dir  string

	snapshotPath  string
	journalPath   string
	metaPath      string
	ownerPath     string
	quarantineDir string

	state        storeState
	meta         Meta
	recovery     RecoveryResult
	journalBytes int64
	journalEntry int
	closed       bool
	fatalErr     error
}

var _ Store = (*FileStore)(nil)

// Open opens (or initializes) a FileStore rooted at opts.DataDir. It loads
// schema metadata, validates the snapshot checksum, replays and validates the
// journal, quarantines corrupt state files (preserving backups), applies
// crash recovery and retention, and writes a clean compacted snapshot.
func Open(opts Options) (*FileStore, error) {
	normalized, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	dir := filepath.Clean(normalized.DataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("localstate: create data dir: %w", err)
	}
	_ = os.Chmod(dir, 0o700) // best-effort

	fs := &FileStore{
		opts:          normalized,
		dir:           dir,
		snapshotPath:  filepath.Join(dir, snapshotFileName),
		journalPath:   filepath.Join(dir, journalFileName),
		metaPath:      filepath.Join(dir, metaFileName),
		ownerPath:     filepath.Join(dir, ownerFileName),
		quarantineDir: filepath.Join(dir, quarantineDir),
	}
	now := fs.nowUs()
	res := RecoveryResult{RecoveredAtUs: now, MediaAutoResumed: false, SnapshotStatus: "missing", JournalStatus: "missing"}

	if err := fs.loadOrInitMetaLocked(now); err != nil {
		return nil, err
	}

	// Snapshot.
	st := newStoreState()
	if data, err := os.ReadFile(fs.snapshotPath); err == nil {
		parsed, perr := parseSnapshot(data)
		if perr != nil {
			if errors.Is(perr, ErrSchemaTooNew) {
				return nil, perr
			}
			rec, qerr := fs.quarantineLocked("snapshot", fs.snapshotPath, perr.Error(), now)
			if qerr != nil {
				return nil, fmt.Errorf("%w: snapshot is corrupt (%v) and quarantine failed: %v", ErrCorrupt, perr, qerr)
			}
			res.Quarantined = append(res.Quarantined, rec)
			res.HadCorruption = true
			res.SnapshotStatus = "quarantined"
			res.Warnings = append(res.Warnings, "snapshot was corrupt; preserved at "+rec.BackupPath)
		} else {
			st = parsed
			res.SnapshotStatus = "loaded"
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("localstate: read snapshot: %w", err)
	}

	// Journal.
	if data, err := os.ReadFile(fs.journalPath); err == nil {
		entries, corrupt, reason := parseJournal(data)
		applied := 0
		// Apply the valid prefix even when a later line is corrupt; the full
		// original journal is preserved in quarantine before continuing.
		for _, e := range entries {
			if e.Seq <= st.LastSeq {
				continue // stale entry already included in snapshot
			}
			if e.Seq != st.LastSeq+1 {
				if !corrupt {
					corrupt = true
					reason = fmt.Sprintf("journal sequence gap: got seq %d, want %d", e.Seq, st.LastSeq+1)
				}
				break
			}
			if err := applyEntryToState(&st, e); err != nil {
				if !corrupt {
					corrupt = true
					reason = fmt.Sprintf("journal seq %d: %v", e.Seq, err)
				}
				break
			}
			st.LastSeq = e.Seq
			applied++
		}
		if corrupt {
			rec, qerr := fs.quarantineLocked("journal", fs.journalPath, reason, now)
			if qerr != nil {
				return nil, fmt.Errorf("%w: journal is corrupt (%s) and quarantine failed: %v", ErrCorrupt, reason, qerr)
			}
			res.Quarantined = append(res.Quarantined, rec)
			res.HadCorruption = true
			res.JournalStatus = "quarantined"
			res.Warnings = append(res.Warnings, "journal was corrupt ("+reason+"); preserved at "+rec.BackupPath)
		} else {
			res.JournalStatus = "loaded"
		}
		res.ReplayedJournalEntries = applied
		fs.journalBytes = int64(len(data))
		fs.journalEntry = len(entries)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("localstate: read journal: %w", err)
	}

	st.ensureMaps()
	fs.state = st

	// Recovery semantics for state loaded from disk.
	recRes, _, err := fs.recoverStateLocked(now)
	if err != nil {
		return nil, err
	}
	mergeRecovery(&res, recRes)

	// Retention.
	if !normalized.DisableAutoPrune {
		pr, err := fs.pruneLocked(now)
		if err != nil {
			return nil, err
		}
		res.Pruned = pr
	}

	// Establish a clean, durable snapshot and reset the journal.
	if err := fs.compactLocked(); err != nil {
		return nil, err
	}

	// Best-effort owner marker; not a lock.
	if err := fs.writeOwnerLocked(now); err != nil {
		res.Warnings = append(res.Warnings, "owner file not written: "+err.Error())
	}

	fs.recovery = res
	return fs, nil
}

func mergeRecovery(dst *RecoveryResult, src RecoveryResult) {
	dst.RecoveredSessions = append(dst.RecoveredSessions, src.RecoveredSessions...)
	dst.RecoveredActions = append(dst.RecoveredActions, src.RecoveredActions...)
	dst.InvalidatedConsents = append(dst.InvalidatedConsents, src.InvalidatedConsents...)
	dst.RetainedCheckpoints = src.RetainedCheckpoints
	dst.MediaAutoResumed = src.MediaAutoResumed
}

func (s *FileStore) nowUs() int64 {
	return s.opts.Now().UnixMicro()
}

// Recovery returns the result captured when the store was opened.
func (s *FileStore) Recovery() RecoveryResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneRecoveryResult(s.recovery)
}

func cloneRecoveryResult(in RecoveryResult) RecoveryResult {
	out := in
	out.Quarantined = append([]QuarantineRecord(nil), in.Quarantined...)
	out.Warnings = append([]string(nil), in.Warnings...)
	out.RecoveredSessions = append([]RecoveredSession(nil), in.RecoveredSessions...)
	out.RecoveredActions = append([]RecoveredAction(nil), in.RecoveredActions...)
	out.InvalidatedConsents = append([]string(nil), in.InvalidatedConsents...)
	return out
}

// Close compacts the store into a snapshot and removes the best-effort owner
// marker. It is idempotent.
func (s *FileStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	err := s.compactLocked()
	s.closed = true
	_ = os.Remove(s.ownerPath)
	return err
}

// ---------------------------------------------------------------------------
// meta / snapshot / journal / quarantine helpers
// ---------------------------------------------------------------------------

func (s *FileStore) loadOrInitMetaLocked(nowUs int64) error {
	data, err := os.ReadFile(s.metaPath)
	if err != nil {
		if os.IsNotExist(err) {
			m := Meta{
				SchemaVersion: CurrentSchemaVersion,
				Migrations:    []MigrationRecord{{Version: CurrentSchemaVersion, AppliedAtUs: nowUs}},
			}
			if werr := s.saveMetaLocked(m); werr != nil {
				return werr
			}
			s.meta = m
			return nil
		}
		return fmt.Errorf("localstate: read meta: %w", err)
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		rec, qerr := s.quarantineLocked("meta", s.metaPath, "malformed meta.json", nowUs)
		if qerr != nil {
			return fmt.Errorf("%w: meta.json is corrupt and quarantine failed: %v", ErrCorrupt, qerr)
		}
		return fmt.Errorf("%w: meta.json is corrupt; preserved at %s", ErrCorrupt, rec.BackupPath)
	}
	if m.SchemaVersion > CurrentSchemaVersion {
		return fmt.Errorf("%w: data directory schema is %d, supported %d", ErrSchemaTooNew, m.SchemaVersion, CurrentSchemaVersion)
	}
	if m.SchemaVersion < 1 {
		rec, qerr := s.quarantineLocked("meta", s.metaPath, "invalid schema version", nowUs)
		if qerr != nil {
			return fmt.Errorf("%w: meta.json has invalid schema version and quarantine failed: %v", ErrCorrupt, qerr)
		}
		return fmt.Errorf("%w: meta.json has invalid schema version; preserved at %s", ErrCorrupt, rec.BackupPath)
	}
	changed := false
	if m.SchemaVersion < CurrentSchemaVersion {
		for v := m.SchemaVersion + 1; v <= CurrentSchemaVersion; v++ {
			m.Migrations = append(m.Migrations, MigrationRecord{Version: v, AppliedAtUs: nowUs})
			m.SchemaVersion = v
			changed = true
		}
	}
	if len(m.Migrations) == 0 {
		m.Migrations = append(m.Migrations, MigrationRecord{Version: m.SchemaVersion, AppliedAtUs: nowUs})
		changed = true
	}
	if changed {
		if err := s.saveMetaLocked(m); err != nil {
			return err
		}
	}
	s.meta = m
	return nil
}

func (s *FileStore) saveMetaLocked(m Meta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("localstate: marshal meta: %w", err)
	}
	data = append(data, '\n')
	if err := atomicWriteFile(s.metaPath, data, 0o600); err != nil {
		return fmt.Errorf("localstate: write meta: %w", err)
	}
	return nil
}

func (s *FileStore) writeOwnerLocked(nowUs int64) error {
	owner := ownerFile{PID: os.Getpid(), StartedAtUs: nowUs, SchemaVersion: CurrentSchemaVersion}
	data, err := json.Marshal(owner)
	if err != nil {
		return err
	}
	return atomicWriteFile(s.ownerPath, append(data, '\n'), 0o600)
}

func parseSnapshot(data []byte) (storeState, error) {
	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return storeState{}, fmt.Errorf("malformed snapshot envelope: %w", err)
	}
	if env.Format != SnapshotFormat {
		if strings.HasPrefix(env.Format, "ocu.localstate.v") {
			return storeState{}, fmt.Errorf("%w: unsupported snapshot format %q", ErrSchemaTooNew, env.Format)
		}
		return storeState{}, fmt.Errorf("unexpected snapshot format %q", env.Format)
	}
	if len(env.State) == 0 {
		return storeState{}, errors.New("snapshot has no state")
	}
	sum := sha256.Sum256(env.State)
	if !strings.EqualFold(env.Checksum, hex.EncodeToString(sum[:])) {
		return storeState{}, errors.New("snapshot checksum mismatch")
	}
	var st storeState
	if err := json.Unmarshal(env.State, &st); err != nil {
		return storeState{}, fmt.Errorf("malformed snapshot state: %w", err)
	}
	if st.SchemaVersion > CurrentSchemaVersion {
		return storeState{}, fmt.Errorf("%w: snapshot schema is %d, supported %d", ErrSchemaTooNew, st.SchemaVersion, CurrentSchemaVersion)
	}
	if st.SchemaVersion < 1 {
		return storeState{}, errors.New("snapshot has invalid schema version")
	}
	st.ensureMaps()
	return st, nil
}

func parseJournal(data []byte) ([]journalEntry, bool, string) {
	if len(data) == 0 {
		return nil, false, ""
	}
	var entries []journalEntry
	pos := 0
	lineNo := 0
	for pos < len(data) {
		idx := bytes.IndexByte(data[pos:], '\n')
		if idx < 0 {
			return entries, true, fmt.Sprintf("line %d: missing newline (truncated write)", lineNo+1)
		}
		line := data[pos : pos+idx]
		pos += idx + 1
		lineNo++
		if len(line) == 0 {
			return entries, true, fmt.Sprintf("line %d: empty line", lineNo)
		}
		var entry journalEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			return entries, true, fmt.Sprintf("line %d: malformed entry", lineNo)
		}
		if entry.Seq == 0 || entry.Op == "" || len(entry.Data) == 0 {
			return entries, true, fmt.Sprintf("line %d: incomplete entry", lineNo)
		}
		if entry.CRC != entryCRC(entry.Seq, entry.Op, entry.Data) {
			return entries, true, fmt.Sprintf("line %d: checksum mismatch", lineNo)
		}
		if !knownJournalOp(entry.Op) {
			return entries, true, fmt.Sprintf("line %d: unknown op %q", lineNo, entry.Op)
		}
		entries = append(entries, entry)
	}
	return entries, false, ""
}

func knownJournalOp(op string) bool {
	switch op {
	case opSessionPut, opSessionDelete, opActionPut, opActionDelete, opConsentPut,
		opConsentDelete, opCheckpointPut, opCheckpointDelete, opResourcePut, opResourceDelete:
		return true
	}
	return false
}

func entryCRC(seq uint64, op string, data []byte) uint32 {
	h := crc32.NewIEEE()
	fmt.Fprintf(h, "%d|%s|", seq, op)
	_, _ = h.Write(data)
	return h.Sum32()
}

func applyEntryToState(st *storeState, e journalEntry) error {
	switch e.Op {
	case opSessionPut:
		var rec Session
		if err := json.Unmarshal(e.Data, &rec); err != nil {
			return fmt.Errorf("decode session: %w", err)
		}
		if !validResourceID(rec.ID) {
			return fmt.Errorf("session record has invalid id")
		}
		st.Sessions[rec.ID] = rec
	case opSessionDelete:
		var p idPayload
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode session delete: %w", err)
		}
		delete(st.Sessions, p.ID)
	case opActionPut:
		var rec Action
		if err := json.Unmarshal(e.Data, &rec); err != nil {
			return fmt.Errorf("decode action: %w", err)
		}
		if rec.ID == "" || rec.SessionID == "" {
			return fmt.Errorf("action record missing id or sessionId")
		}
		st.Actions[rec.ID] = rec
	case opActionDelete:
		var p idPayload
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode action delete: %w", err)
		}
		delete(st.Actions, p.ID)
	case opConsentPut:
		var rec Consent
		if err := json.Unmarshal(e.Data, &rec); err != nil {
			return fmt.Errorf("decode consent: %w", err)
		}
		if rec.ID == "" || rec.SessionID == "" {
			return fmt.Errorf("consent record missing id or sessionId")
		}
		st.Consents[rec.ID] = rec
	case opConsentDelete:
		var p idPayload
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode consent delete: %w", err)
		}
		delete(st.Consents, p.ID)
	case opCheckpointPut:
		var p checkpointJournal
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode checkpoint: %w", err)
		}
		cp := p.Checkpoint
		if cp.ID <= 0 || !validResourceID(cp.SessionID) {
			return fmt.Errorf("checkpoint record has invalid id or sessionId")
		}
		list := append(st.Checkpoints[cp.SessionID], cp)
		if len(p.RemovedIDs) > 0 {
			remove := make(map[int64]struct{}, len(p.RemovedIDs))
			for _, id := range p.RemovedIDs {
				remove[id] = struct{}{}
			}
			filtered := list[:0]
			for _, existing := range list {
				if _, drop := remove[existing.ID]; drop {
					continue
				}
				filtered = append(filtered, existing)
			}
			list = filtered
		}
		sortCheckpoints(list)
		st.Checkpoints[cp.SessionID] = list
		if cp.ID >= st.NextCheckpointID {
			st.NextCheckpointID = cp.ID + 1
		}
	case opCheckpointDelete:
		var p checkpointDeletePayload
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode checkpoint delete: %w", err)
		}
		if p.SessionID == "" {
			return fmt.Errorf("checkpoint delete missing sessionId")
		}
		if len(p.IDs) == 0 {
			delete(st.Checkpoints, p.SessionID)
			break
		}
		remove := make(map[int64]struct{}, len(p.IDs))
		for _, id := range p.IDs {
			remove[id] = struct{}{}
		}
		list := st.Checkpoints[p.SessionID]
		filtered := list[:0]
		for _, existing := range list {
			if _, drop := remove[existing.ID]; drop {
				continue
			}
			filtered = append(filtered, existing)
		}
		if len(filtered) == 0 {
			delete(st.Checkpoints, p.SessionID)
		} else {
			st.Checkpoints[p.SessionID] = filtered
		}
	case opResourcePut:
		var rec Resource
		if err := json.Unmarshal(e.Data, &rec); err != nil {
			return fmt.Errorf("decode resource: %w", err)
		}
		if rec.URI == "" {
			return fmt.Errorf("resource record missing uri")
		}
		st.Resources[rec.URI] = rec
	case opResourceDelete:
		var p uriPayload
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode resource delete: %w", err)
		}
		delete(st.Resources, p.URI)
	default:
		return fmt.Errorf("unknown journal op %q", e.Op)
	}
	return nil
}

func sortCheckpoints(list []Checkpoint) {
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
}

// appendJournalBytes durably appends bytes to the journal file.
func (s *FileStore) appendJournalBytes(line []byte) error {
	f, err := os.OpenFile(s.journalPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	syncDirBestEffort(s.dir)
	return nil
}

// commitLocked validates one journal entry, appends its line (fsynced) and
// then applies it to the in-memory state. Invalid payloads are rejected before
// anything is written so a failed commit can never leave an orphan entry that
// breaks replay of later entries. The in-memory state is only updated after the
// durable write succeeds.
func (s *FileStore) commitLocked(op string, payload any) error {
	if s.fatalErr != nil {
		return fmt.Errorf("localstate: store is in fatal error state: %w", s.fatalErr)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("localstate: marshal journal payload: %w", err)
	}
	seq := s.state.LastSeq + 1
	entry := journalEntry{Seq: seq, Op: op, Data: raw, CRC: entryCRC(seq, op, raw)}
	probe := newStoreState()
	if err := applyEntryToState(&probe, entry); err != nil {
		return fmt.Errorf("localstate: validate journal entry: %w", err)
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("localstate: marshal journal entry: %w", err)
	}
	line = append(line, '\n')
	oldSeq := s.state.LastSeq
	oldJournalBytes := s.journalBytes
	oldJournalEntry := s.journalEntry
	if err := s.appendJournalBytes(line); err != nil {
		return fmt.Errorf("localstate: append journal: %w", err)
	}
	s.journalBytes += int64(len(line))
	s.journalEntry++
	s.state.LastSeq = seq
	if err := applyEntryToState(&s.state, entry); err != nil {
		s.state.LastSeq = oldSeq
		s.journalBytes = oldJournalBytes
		s.journalEntry = oldJournalEntry
		rollbackErr := truncateJournalFile(s.journalPath, oldJournalBytes)
		fatal := fmt.Errorf("localstate: apply journal entry after append: %w", err)
		if rollbackErr != nil {
			fatal = fmt.Errorf("%w (journal rollback failed: %v)", fatal, rollbackErr)
		}
		s.fatalErr = fatal
		return fatal
	}
	return nil
}

func truncateJournalFile(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *FileStore) maybeCompactLocked() error {
	if s.journalBytes > s.opts.MaxJournalBytes || s.journalEntry >= s.opts.MaxJournalEntries {
		return s.compactLocked()
	}
	return nil
}

func (s *FileStore) compactLocked() error {
	if s.closed {
		return ErrClosed
	}
	if s.fatalErr != nil {
		return fmt.Errorf("localstate: store is in fatal error state: %w", s.fatalErr)
	}
	now := s.nowUs()
	st := s.state
	st.SchemaVersion = CurrentSchemaVersion
	st.SavedAtUs = now
	st.ensureMaps()
	raw, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("localstate: marshal snapshot state: %w", err)
	}
	sum := sha256.Sum256(raw)
	env := snapshotEnvelope{
		Format:   SnapshotFormat,
		Checksum: hex.EncodeToString(sum[:]),
		State:    raw,
	}
	envBytes, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("localstate: marshal snapshot envelope: %w", err)
	}
	if err := atomicWriteFile(s.snapshotPath, envBytes, 0o600); err != nil {
		return fmt.Errorf("localstate: write snapshot: %w", err)
	}
	if err := atomicWriteFile(s.journalPath, nil, 0o600); err != nil {
		return fmt.Errorf("localstate: reset journal: %w", err)
	}
	s.journalBytes = 0
	s.journalEntry = 0
	s.state.SavedAtUs = now
	return nil
}

// Compact writes a fresh snapshot and resets the journal.
func (s *FileStore) Compact(ctx context.Context) error {
	if err := checkCtx(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.compactLocked()
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	_ = tmp.Chmod(perm) // best-effort on Windows
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncDirBestEffort(dir)
	return nil
}

func syncDirBestEffort(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	_ = f.Close()
}

func (s *FileStore) quarantineLocked(kind, path, reason string, nowUs int64) (QuarantineRecord, error) {
	if err := os.MkdirAll(s.quarantineDir, 0o700); err != nil {
		return QuarantineRecord{}, err
	}
	info, statErr := os.Stat(path)
	var size int64
	if statErr == nil {
		size = info.Size()
	}
	base := filepath.Base(path)
	stamp := time.UnixMicro(nowUs).UTC().Format("20060102T150405.000000000")
	dest := filepath.Join(s.quarantineDir, base+"."+stamp)
	for i := 1; ; i++ {
		if _, err := os.Stat(dest); os.IsNotExist(err) {
			break
		}
		dest = filepath.Join(s.quarantineDir, fmt.Sprintf("%s.%s.%d", base, stamp, i))
	}
	if err := os.Rename(path, dest); err != nil {
		return QuarantineRecord{}, err
	}
	syncDirBestEffort(s.quarantineDir)
	return QuarantineRecord{
		Kind:         kind,
		OriginalPath: path,
		BackupPath:   dest,
		Reason:       reason,
		Bytes:        size,
		DetectedAtUs: nowUs,
	}, nil
}

func checkCtx(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

// StartSession creates a new active session. Epoch defaults to 1, Phase to
// "active", and metadata is sanitized.
func (s *FileStore) StartSession(ctx context.Context, in Session) (Session, error) {
	if err := checkCtx(ctx); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Session{}, ErrClosed
	}
	if !validResourceID(in.ID) {
		return Session{}, invalidf("session.id must match [A-Za-z0-9_.-]{1,64} and must not contain path traversal")
	}
	if _, exists := s.state.Sessions[in.ID]; exists {
		return Session{}, fmt.Errorf("%w: session %q", ErrAlreadyExists, in.ID)
	}
	sess := in
	if sess.StartedAtUs < 0 || sess.Epoch < 0 || sess.LastRevision < 0 {
		return Session{}, invalidf("session timestamps, epoch, and revision must not be negative")
	}
	now := s.nowUs()
	if sess.StartedAtUs == 0 {
		sess.StartedAtUs = now
	}
	if sess.Epoch == 0 {
		sess.Epoch = 1
	}
	if sess.Phase == "" {
		sess.Phase = PhaseActive
	}
	if !validPublicSessionPhase(sess.Phase) {
		return Session{}, invalidf("session.phase %q is not valid", sess.Phase)
	}
	if sess.Phase == PhaseEnded {
		return Session{}, invalidStatef("StartSession cannot create an ended session")
	}
	sess.EndedAtUs = 0
	sess.EndedReason = ""
	meta, err := SanitizeJSONObject(sess.MetadataJSON, s.opts.MaxMetadataBytes)
	if err != nil {
		return Session{}, err
	}
	sess.MetadataJSON = meta
	if err := s.commitLocked(opSessionPut, sess); err != nil {
		return Session{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Session{}, err
	}
	return sess, nil
}

// UpdateSession updates mutable session fields and increments LastRevision.
func (s *FileStore) UpdateSession(ctx context.Context, id string, patch SessionPatch) (Session, error) {
	if err := checkCtx(ctx); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Session{}, ErrClosed
	}
	sess, ok := s.state.Sessions[id]
	if !ok {
		return Session{}, fmt.Errorf("%w: session %q", ErrNotFound, id)
	}
	if sess.EndedAtUs != 0 || sess.Phase == PhaseEnded {
		return Session{}, invalidStatef("session %q has ended", id)
	}
	if patch.Phase == nil && patch.MetadataJSON == nil {
		return sess, nil
	}
	if patch.Phase != nil {
		if !validPublicSessionPhase(*patch.Phase) {
			return Session{}, invalidf("session.phase %q is not valid", *patch.Phase)
		}
		if *patch.Phase == PhaseEnded {
			return Session{}, invalidStatef("use FinishSession to end a session")
		}
		sess.Phase = *patch.Phase
	}
	if patch.MetadataJSON != nil {
		meta, err := SanitizeJSONObject(*patch.MetadataJSON, s.opts.MaxMetadataBytes)
		if err != nil {
			return Session{}, err
		}
		sess.MetadataJSON = meta
	}
	sess.LastRevision++
	if err := s.commitLocked(opSessionPut, sess); err != nil {
		return Session{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Session{}, err
	}
	return sess, nil
}

// FinishSession marks a session ended. Calling it on an already ended session
// is idempotent and returns the stored session.
func (s *FileStore) FinishSession(ctx context.Context, id, reason string) (Session, error) {
	if err := checkCtx(ctx); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Session{}, ErrClosed
	}
	sess, ok := s.state.Sessions[id]
	if !ok {
		return Session{}, fmt.Errorf("%w: session %q", ErrNotFound, id)
	}
	if sess.EndedAtUs != 0 || sess.Phase == PhaseEnded {
		return sess, nil
	}
	sess.Phase = PhaseEnded
	sess.EndedAtUs = s.nowUs()
	sess.EndedReason = cleanText(reason, maxEndedReasonBytes)
	sess.LastRevision++
	if err := s.commitLocked(opSessionPut, sess); err != nil {
		return Session{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Session{}, err
	}
	return sess, nil
}

// GetSession returns one session.
func (s *FileStore) GetSession(ctx context.Context, id string) (Session, error) {
	if err := checkCtx(ctx); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Session{}, ErrClosed
	}
	sess, ok := s.state.Sessions[id]
	if !ok {
		return Session{}, fmt.Errorf("%w: session %q", ErrNotFound, id)
	}
	return sess, nil
}

// ListSessions returns all sessions sorted by id.
func (s *FileStore) ListSessions(ctx context.Context) ([]Session, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := make([]Session, 0, len(s.state.Sessions))
	for _, sess := range s.state.Sessions {
		out = append(out, sess)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

// AcceptAction records a new action in status accepted with delivery
// not_started. No raw parameter/text/value content exists in the model; only
// bounded type/target digest/sanitized summary and metadata are stored.
func (s *FileStore) AcceptAction(ctx context.Context, in Action) (Action, error) {
	if err := checkCtx(ctx); err != nil {
		return Action{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Action{}, ErrClosed
	}
	if !validOpaqueID(in.ID) {
		return Action{}, invalidf("action.id is invalid")
	}
	if !validResourceID(in.SessionID) {
		return Action{}, invalidf("action.sessionId is invalid")
	}
	if _, ok := s.state.Sessions[in.SessionID]; !ok {
		return Action{}, fmt.Errorf("%w: session %q", ErrNotFound, in.SessionID)
	}
	if _, exists := s.state.Actions[in.ID]; exists {
		return Action{}, fmt.Errorf("%w: action %q", ErrAlreadyExists, in.ID)
	}
	if in.Status != "" && in.Status != ActionAccepted {
		return Action{}, invalidf("AcceptAction requires status accepted (got %q)", in.Status)
	}
	if in.Delivery != "" && in.Delivery != DeliveryNotStarted {
		return Action{}, invalidf("AcceptAction requires delivery not_started (got %q)", in.Delivery)
	}
	if in.Type == "" {
		return Action{}, invalidf("action.type is required")
	}
	typ := cleanText(in.Type, maxActionTypeBytes)
	if typ == "" {
		return Action{}, invalidf("action.type is invalid")
	}
	streamID, err := cleanToken(in.StreamID, maxBonusIDBytes, "action.streamId")
	if err != nil {
		return Action{}, err
	}
	commandID, err := cleanToken(in.CommandID, maxBonusIDBytes, "action.commandId")
	if err != nil {
		return Action{}, err
	}
	consentID, err := cleanToken(in.ConsentID, maxBonusIDBytes, "action.consentId")
	if err != nil {
		return Action{}, err
	}
	digest, err := cleanToken(in.TargetDigest, maxTargetDigestBytes, "action.targetDigest")
	if err != nil {
		return Action{}, err
	}
	meta, err := SanitizeJSONObject(in.MetadataJSON, s.opts.MaxMetadataBytes)
	if err != nil {
		return Action{}, err
	}
	if in.Seq < 0 || in.Revision < 0 || in.CreatedAtUs < 0 {
		return Action{}, invalidf("action seq, revision, and timestamps must not be negative")
	}
	now := s.nowUs()
	act := Action{
		ID:            in.ID,
		SessionID:     in.SessionID,
		StreamID:      streamID,
		Seq:           in.Seq,
		CommandID:     commandID,
		Type:          typ,
		TargetDigest:  digest,
		TargetSummary: cleanText(in.TargetSummary, maxActionSummaryBytes),
		Status:        ActionAccepted,
		Delivery:      DeliveryNotStarted,
		Revision:      1,
		CreatedAtUs:   in.CreatedAtUs,
		ConsentID:     consentID,
		MetadataJSON:  meta,
	}
	if act.CreatedAtUs == 0 {
		act.CreatedAtUs = now
	}
	if err := s.commitLocked(opActionPut, act); err != nil {
		return Action{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Action{}, err
	}
	return act, nil
}

// MarkActionExecuting transitions an accepted/queued/resolving/
// awaiting_consent action to executing. Delivery becomes unknown because the
// execution backend may have produced a side effect. Calling it on an already
// executing action is idempotent.
func (s *FileStore) MarkActionExecuting(ctx context.Context, id string) (Action, error) {
	if err := checkCtx(ctx); err != nil {
		return Action{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Action{}, ErrClosed
	}
	act, ok := s.state.Actions[id]
	if !ok {
		return Action{}, fmt.Errorf("%w: action %q", ErrNotFound, id)
	}
	if act.Status == ActionExecuting {
		return act, nil
	}
	if !isPendingActionStatus(act.Status) {
		return Action{}, invalidStatef("action %q cannot start executing from status %q", id, act.Status)
	}
	act.Status = ActionExecuting
	act.Delivery = DeliveryUnknown
	if act.StartedAtUs == 0 {
		act.StartedAtUs = s.nowUs()
	}
	act.FinishedAtUs = 0
	act.Revision++
	if err := s.commitLocked(opActionPut, act); err != nil {
		return Action{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Action{}, err
	}
	return act, nil
}

// MarkActionPending records a non-executing lifecycle transition between
// pending statuses (accepted, queued, resolving, awaiting_consent). It cannot
// move an executing or final action back to a pending status.
func (s *FileStore) MarkActionPending(ctx context.Context, id, status string) (Action, error) {
	if err := checkCtx(ctx); err != nil {
		return Action{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Action{}, ErrClosed
	}
	act, ok := s.state.Actions[id]
	if !ok {
		return Action{}, fmt.Errorf("%w: action %q", ErrNotFound, id)
	}
	if !isPendingActionStatus(status) {
		return Action{}, invalidf("MarkActionPending requires accepted, queued, resolving, or awaiting_consent (got %q)", status)
	}
	if act.Status == status {
		return act, nil
	}
	if !isPendingActionStatus(act.Status) {
		return Action{}, invalidStatef("action %q cannot move from %q to pending status %q", id, act.Status, status)
	}
	act.Status = status
	act.Delivery = DeliveryNotStarted
	act.Revision++
	if err := s.commitLocked(opActionPut, act); err != nil {
		return Action{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Action{}, err
	}
	return act, nil
}

// FinishAction records a terminal action result with redacted error detail
// and sanitized metadata.
func (s *FileStore) FinishAction(ctx context.Context, result ActionResult) (Action, error) {
	if err := checkCtx(ctx); err != nil {
		return Action{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Action{}, ErrClosed
	}
	act, ok := s.state.Actions[result.ID]
	if !ok {
		return Action{}, fmt.Errorf("%w: action %q", ErrNotFound, result.ID)
	}
	if IsFinalActionStatus(act.Status) {
		return Action{}, invalidStatef("action %q is already final (%q)", result.ID, act.Status)
	}
	if !IsFinalActionStatus(result.Status) {
		return Action{}, invalidf("FinishAction requires a final status (got %q)", result.Status)
	}
	delivery := result.Delivery
	if delivery == "" {
		delivery = defaultDeliveryForStatus(result.Status)
	}
	if !validDelivery(delivery) {
		return Action{}, invalidf("action.delivery %q is not valid", result.Delivery)
	}
	if err := validateStatusDeliveryPair(result.Status, delivery); err != nil {
		return Action{}, err
	}
	code, err := cleanToken(result.ErrorCode, maxErrorCodeBytes, "action.errorCode")
	if err != nil {
		return Action{}, err
	}
	detail := RedactText(result.ErrorDetail, maxErrorDetailBytes)
	if result.MetadataJSON != "" {
		meta, err := SanitizeJSONObject(result.MetadataJSON, s.opts.MaxMetadataBytes)
		if err != nil {
			return Action{}, err
		}
		act.MetadataJSON = meta
	}
	act.Status = result.Status
	act.Delivery = delivery
	act.ErrorCode = code
	act.ErrorDetailRedacted = detail
	act.FinishedAtUs = s.nowUs()
	act.Revision++
	if err := s.commitLocked(opActionPut, act); err != nil {
		return Action{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Action{}, err
	}
	return act, nil
}

func defaultDeliveryForStatus(status string) string {
	switch status {
	case ActionDelivered:
		return DeliveryDelivered
	case ActionPartial:
		return DeliveryPartial
	case ActionInterrupted, ActionUnknown:
		return DeliveryUnknown
	default:
		return DeliveryNotStarted
	}
}

func validateStatusDeliveryPair(status, delivery string) error {
	switch status {
	case ActionDelivered:
		if delivery != DeliveryDelivered {
			return invalidf("status delivered requires delivery delivered")
		}
	case ActionPartial:
		if delivery != DeliveryPartial {
			return invalidf("status partial requires delivery partial")
		}
	case ActionInterrupted:
		if delivery != DeliveryUnknown {
			return invalidf("status interrupted requires delivery unknown")
		}
	case ActionCancelled, ActionDenied:
		if delivery != DeliveryNotStarted {
			return invalidf("status %s requires delivery not_started", status)
		}
	}
	return nil
}

// GetAction returns one action.
func (s *FileStore) GetAction(ctx context.Context, id string) (Action, error) {
	if err := checkCtx(ctx); err != nil {
		return Action{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Action{}, ErrClosed
	}
	act, ok := s.state.Actions[id]
	if !ok {
		return Action{}, fmt.Errorf("%w: action %q", ErrNotFound, id)
	}
	return act, nil
}

// ListActions returns actions sorted deterministically. If sessionID is
// empty all actions are returned.
func (s *FileStore) ListActions(ctx context.Context, sessionID string) ([]Action, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := make([]Action, 0, len(s.state.Actions))
	for _, act := range s.state.Actions {
		if sessionID != "" && act.SessionID != sessionID {
			continue
		}
		out = append(out, act)
	}
	sortActions(out)
	return out, nil
}

func sortActions(list []Action) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAtUs != list[j].CreatedAtUs {
			return list[i].CreatedAtUs < list[j].CreatedAtUs
		}
		if list[i].Seq != list[j].Seq {
			return list[i].Seq < list[j].Seq
		}
		return list[i].ID < list[j].ID
	})
}

// ---------------------------------------------------------------------------
// Consents
// ---------------------------------------------------------------------------

// RecordConsent stores a consent audit record. Nonce/approval artifacts are
// intentionally absent from Consent and cannot be passed in.
func (s *FileStore) RecordConsent(ctx context.Context, in Consent) (Consent, error) {
	if err := checkCtx(ctx); err != nil {
		return Consent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Consent{}, ErrClosed
	}
	if !validOpaqueID(in.ID) {
		return Consent{}, invalidf("consent.id is invalid")
	}
	if !validResourceID(in.SessionID) {
		return Consent{}, invalidf("consent.sessionId is invalid")
	}
	if _, ok := s.state.Sessions[in.SessionID]; !ok {
		return Consent{}, fmt.Errorf("%w: session %q", ErrNotFound, in.SessionID)
	}
	if _, exists := s.state.Consents[in.ID]; exists {
		return Consent{}, fmt.Errorf("%w: consent %q", ErrAlreadyExists, in.ID)
	}
	decision := in.Decision
	if decision == "" {
		decision = ConsentPending
	}
	if !validConsentDecision(decision) {
		return Consent{}, invalidf("consent.decision %q is not valid", in.Decision)
	}
	actionID, err := cleanToken(in.ActionID, maxBonusIDBytes, "consent.actionId")
	if err != nil {
		return Consent{}, err
	}
	digest, err := cleanToken(in.ActionDigest, maxTargetDigestBytes, "consent.actionDigest")
	if err != nil {
		return Consent{}, err
	}
	channel := cleanText(in.Channel, 32)
	ruleID := cleanText(in.RuleID, 128)
	risk := cleanText(in.Risk, 32)
	if in.CreatedAtUs < 0 || in.DecidedAtUs < 0 || in.ExpiresAtUs < 0 {
		return Consent{}, invalidf("consent timestamps must not be negative")
	}
	now := s.nowUs()
	created := in.CreatedAtUs
	if created == 0 {
		created = now
	}
	decided := in.DecidedAtUs
	if decision == ConsentPending {
		decided = 0
	} else if decided == 0 {
		decided = now
	}
	con := Consent{
		ID:           in.ID,
		SessionID:    in.SessionID,
		ActionID:     actionID,
		ActionDigest: digest,
		Decision:     decision,
		Channel:      channel,
		RuleID:       ruleID,
		Risk:         risk,
		CreatedAtUs:  created,
		DecidedAtUs:  decided,
		ExpiresAtUs:  in.ExpiresAtUs,
	}
	if err := s.commitLocked(opConsentPut, con); err != nil {
		return Consent{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Consent{}, err
	}
	return con, nil
}

// DecideConsent records a final decision on a pending consent. Repeating the
// same decision is idempotent.
func (s *FileStore) DecideConsent(ctx context.Context, id, decision, channel string) (Consent, error) {
	if err := checkCtx(ctx); err != nil {
		return Consent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Consent{}, ErrClosed
	}
	con, ok := s.state.Consents[id]
	if !ok {
		return Consent{}, fmt.Errorf("%w: consent %q", ErrNotFound, id)
	}
	if !isFinalConsentDecision(decision) {
		return Consent{}, invalidf("consent decision %q is not a final decision", decision)
	}
	if con.Decision != ConsentPending {
		if con.Decision == decision {
			return con, nil
		}
		return Consent{}, invalidStatef("consent %q already decided as %q", id, con.Decision)
	}
	con.Decision = decision
	con.DecidedAtUs = s.nowUs()
	if channel != "" {
		con.Channel = cleanText(channel, 32)
	}
	if err := s.commitLocked(opConsentPut, con); err != nil {
		return Consent{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Consent{}, err
	}
	return con, nil
}

// GetConsent returns one consent record.
func (s *FileStore) GetConsent(ctx context.Context, id string) (Consent, error) {
	if err := checkCtx(ctx); err != nil {
		return Consent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Consent{}, ErrClosed
	}
	con, ok := s.state.Consents[id]
	if !ok {
		return Consent{}, fmt.Errorf("%w: consent %q", ErrNotFound, id)
	}
	return con, nil
}

// ListConsents returns consents sorted deterministically; sessionID empty
// lists all.
func (s *FileStore) ListConsents(ctx context.Context, sessionID string) ([]Consent, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := make([]Consent, 0, len(s.state.Consents))
	for _, con := range s.state.Consents {
		if sessionID != "" && con.SessionID != sessionID {
			continue
		}
		out = append(out, con)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAtUs != out[j].CreatedAtUs {
			return out[i].CreatedAtUs < out[j].CreatedAtUs
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ---------------------------------------------------------------------------
// Checkpoints
// ---------------------------------------------------------------------------

// SaveCheckpoint stores a sanitized checkpoint and retains only the latest
// MaxCheckpointsPerSession (default 5) checkpoints per session.
func (s *FileStore) SaveCheckpoint(ctx context.Context, in Checkpoint) (Checkpoint, error) {
	if err := checkCtx(ctx); err != nil {
		return Checkpoint{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Checkpoint{}, ErrClosed
	}
	if in.ID < 0 {
		return Checkpoint{}, invalidf("checkpoint.id must not be negative")
	}
	if !validResourceID(in.SessionID) {
		return Checkpoint{}, invalidf("checkpoint.sessionId is invalid")
	}
	sess, ok := s.state.Sessions[in.SessionID]
	if !ok {
		return Checkpoint{}, fmt.Errorf("%w: session %q", ErrNotFound, in.SessionID)
	}
	cp := in
	if cp.ID == 0 {
		cp.ID = s.nextCheckpointIDLocked()
	} else if s.checkpointIDExistsLocked(cp.ID) {
		return Checkpoint{}, fmt.Errorf("%w: checkpoint id %d", ErrAlreadyExists, cp.ID)
	}
	if cp.Epoch == 0 {
		cp.Epoch = sess.Epoch
	}
	if cp.Epoch < 0 {
		return Checkpoint{}, invalidf("checkpoint.epoch must not be negative")
	}
	if cp.Phase == "" {
		cp.Phase = sess.Phase
	}
	if !validPublicSessionPhase(cp.Phase) {
		return Checkpoint{}, invalidf("checkpoint.phase %q is not valid", cp.Phase)
	}
	if cp.Revision < 0 || cp.CreatedAtUs < 0 {
		return Checkpoint{}, invalidf("checkpoint revision and timestamp must not be negative")
	}
	payload, err := SanitizeJSONObject(cp.PayloadJSON, s.opts.MaxCheckpointPayloadBytes)
	if err != nil {
		return Checkpoint{}, err
	}
	cp.PayloadJSON = payload
	if cp.CreatedAtUs == 0 {
		cp.CreatedAtUs = s.nowUs()
	}
	existing := s.state.Checkpoints[cp.SessionID]
	combined := append(append([]Checkpoint(nil), existing...), cp)
	sortCheckpoints(combined)
	var removed []int64
	if len(combined) > s.opts.MaxCheckpointsPerSession {
		drop := len(combined) - s.opts.MaxCheckpointsPerSession
		for i := 0; i < drop; i++ {
			removed = append(removed, combined[i].ID)
		}
		combined = combined[drop:]
	}
	if err := s.commitLocked(opCheckpointPut, checkpointJournal{Checkpoint: cp, RemovedIDs: removed}); err != nil {
		return Checkpoint{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Checkpoint{}, err
	}
	return cp, nil
}

func (s *FileStore) nextCheckpointIDLocked() int64 {
	next := s.state.NextCheckpointID
	for _, list := range s.state.Checkpoints {
		for _, cp := range list {
			if cp.ID >= next {
				next = cp.ID + 1
			}
		}
	}
	if next <= 0 {
		next = 1
	}
	return next
}

func (s *FileStore) checkpointIDExistsLocked(id int64) bool {
	for _, list := range s.state.Checkpoints {
		for _, cp := range list {
			if cp.ID == id {
				return true
			}
		}
	}
	return false
}

// ListCheckpoints returns checkpoints ordered by ID ascending. sessionID
// empty aggregates all sessions.
func (s *FileStore) ListCheckpoints(ctx context.Context, sessionID string) ([]Checkpoint, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	var out []Checkpoint
	if sessionID != "" {
		out = append(out, s.state.Checkpoints[sessionID]...)
	} else {
		for _, list := range s.state.Checkpoints {
			out = append(out, list...)
		}
	}
	sortCheckpoints(out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Recovery and retention
// ---------------------------------------------------------------------------

// Recover re-applies crash recovery transitions to any in-flight state and
// persists them. It is idempotent: a second call reports no transitions.
func (s *FileStore) Recover(ctx context.Context) (RecoveryResult, error) {
	if err := checkCtx(ctx); err != nil {
		return RecoveryResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return RecoveryResult{}, ErrClosed
	}
	res, changed, err := s.recoverStateLocked(s.nowUs())
	if err != nil {
		return RecoveryResult{}, err
	}
	if changed {
		if err := s.compactLocked(); err != nil {
			return RecoveryResult{}, err
		}
	}
	return res, nil
}

// recoverStateLocked applies recovery semantics:
//   - active (non-ended, non-recovered) sessions advance to a new epoch and
//     phase "recovered"; media is never auto-resumed;
//   - accepted/queued/resolving/awaiting_consent actions become cancelled with
//     delivery not_started;
//   - executing actions become interrupted with delivery unknown;
//   - pending consents become invalid;
//   - checkpoints are retained untouched;
//   - no action is ever re-run or re-queued for execution.
func (s *FileStore) recoverStateLocked(nowUs int64) (RecoveryResult, bool, error) {
	res := RecoveryResult{RecoveredAtUs: nowUs, MediaAutoResumed: false}
	changed := false

	sessionIDs := make([]string, 0, len(s.state.Sessions))
	for id := range s.state.Sessions {
		sessionIDs = append(sessionIDs, id)
	}
	sort.Strings(sessionIDs)
	for _, id := range sessionIDs {
		sess := s.state.Sessions[id]
		if sess.EndedAtUs != 0 || sess.Phase == PhaseEnded || sess.Phase == PhaseRecovered {
			continue
		}
		prevEpoch := sess.Epoch
		prevPhase := sess.Phase
		newEpoch := prevEpoch + 1
		if newEpoch <= 1 {
			newEpoch = 2
		}
		sess.Epoch = newEpoch
		sess.Phase = PhaseRecovered
		sess.LastRevision++
		if err := s.commitLocked(opSessionPut, sess); err != nil {
			return res, changed, err
		}
		changed = true
		res.RecoveredSessions = append(res.RecoveredSessions, RecoveredSession{
			SessionID:     id,
			PreviousEpoch: prevEpoch,
			NewEpoch:      newEpoch,
			PreviousPhase: prevPhase,
			NewPhase:      PhaseRecovered,
			NewRevision:   sess.LastRevision,
			MediaState:    "stopped",
		})
	}

	actionIDs := make([]string, 0, len(s.state.Actions))
	for id := range s.state.Actions {
		actionIDs = append(actionIDs, id)
	}
	sort.Strings(actionIDs)
	for _, id := range actionIDs {
		act := s.state.Actions[id]
		if IsFinalActionStatus(act.Status) {
			continue
		}
		prev := act.Status
		var newStatus, delivery, code, detail string
		switch {
		case act.Status == ActionExecuting:
			newStatus = ActionInterrupted
			delivery = DeliveryUnknown
			code = ErrCodeRecoveryInterrupted
			detail = "action was executing at recovery; side-effect delivery is unknown and it was not re-run"
		case isPendingActionStatus(act.Status):
			newStatus = ActionCancelled
			delivery = DeliveryNotStarted
			code = ErrCodeRecoveryCancelled
			detail = "action was not executing at recovery; cancelled without running"
		default:
			continue
		}
		act.Status = newStatus
		act.Delivery = delivery
		act.ErrorCode = code
		act.ErrorDetailRedacted = detail
		act.FinishedAtUs = nowUs
		act.Revision++
		if err := s.commitLocked(opActionPut, act); err != nil {
			return res, changed, err
		}
		changed = true
		res.RecoveredActions = append(res.RecoveredActions, RecoveredAction{
			ActionID:       id,
			SessionID:      act.SessionID,
			PreviousStatus: prev,
			NewStatus:      newStatus,
			Delivery:       delivery,
			ErrorCode:      code,
		})
	}

	consentIDs := make([]string, 0, len(s.state.Consents))
	for id := range s.state.Consents {
		consentIDs = append(consentIDs, id)
	}
	sort.Strings(consentIDs)
	for _, id := range consentIDs {
		con := s.state.Consents[id]
		if con.Decision != "" && con.Decision != ConsentPending {
			continue
		}
		con.Decision = ConsentInvalid
		if con.DecidedAtUs == 0 {
			con.DecidedAtUs = nowUs
		}
		if err := s.commitLocked(opConsentPut, con); err != nil {
			return res, changed, err
		}
		changed = true
		res.InvalidatedConsents = append(res.InvalidatedConsents, id)
	}

	for _, list := range s.state.Checkpoints {
		res.RetainedCheckpoints += len(list)
	}
	return res, changed, nil
}

// Prune applies action retention (JournalRetentionDays and
// MaxActionsPerSession) and removes ended sessions older than the retention
// window that have no remaining actions. It compacts the store afterwards.
// Open runs the same retention pass automatically unless DisableAutoPrune is
// set.
func (s *FileStore) Prune(ctx context.Context, now time.Time) (PruneResult, error) {
	if err := checkCtx(ctx); err != nil {
		return PruneResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PruneResult{}, ErrClosed
	}
	if now.IsZero() {
		now = s.opts.Now()
	}
	pr, err := s.pruneLocked(now.UnixMicro())
	if err != nil {
		return PruneResult{}, err
	}
	if err := s.compactLocked(); err != nil {
		return PruneResult{}, err
	}
	return pr, nil
}

func (s *FileStore) pruneLocked(nowUs int64) (PruneResult, error) {
	res := PruneResult{PrunedAtUs: nowUs}
	retentionUs := int64(s.opts.JournalRetentionDays) * 24 * int64(time.Hour/time.Microsecond)
	res.CutoffUs = nowUs - retentionUs

	// Step 1: expiry by age for terminal actions, plus per-session cap.
	toDelete := map[string]struct{}{}
	bySession := map[string][]Action{}
	for _, act := range s.state.Actions {
		bySession[act.SessionID] = append(bySession[act.SessionID], act)
	}
	sessionIDs := make([]string, 0, len(bySession))
	for id := range bySession {
		sessionIDs = append(sessionIDs, id)
	}
	sort.Strings(sessionIDs)
	for _, sid := range sessionIDs {
		list := bySession[sid]
		sortActions(list)
		for _, act := range list {
			if IsFinalActionStatus(act.Status) && act.CreatedAtUs < res.CutoffUs {
				toDelete[act.ID] = struct{}{}
			}
		}
		remaining := 0
		for _, act := range list {
			if _, drop := toDelete[act.ID]; !drop {
				remaining++
			}
		}
		if remaining > s.opts.MaxActionsPerSession {
			excess := remaining - s.opts.MaxActionsPerSession
			for _, act := range list {
				if excess <= 0 {
					break
				}
				if _, drop := toDelete[act.ID]; drop {
					continue
				}
				if !IsFinalActionStatus(act.Status) {
					continue
				}
				toDelete[act.ID] = struct{}{}
				excess--
			}
		}
	}
	actionIDs := make([]string, 0, len(toDelete))
	for id := range toDelete {
		actionIDs = append(actionIDs, id)
	}
	sort.Strings(actionIDs)
	for _, id := range actionIDs {
		if err := s.commitLocked(opActionDelete, idPayload{ID: id}); err != nil {
			return res, err
		}
		res.PrunedActions++
	}

	// Step 2: prune old ended sessions with no remaining actions, together
	// with their consents and checkpoints.
	remainingBySession := map[string]int{}
	for _, act := range s.state.Actions {
		remainingBySession[act.SessionID]++
	}
	sessionIDs = sessionIDs[:0]
	for id := range s.state.Sessions {
		sessionIDs = append(sessionIDs, id)
	}
	sort.Strings(sessionIDs)
	for _, sid := range sessionIDs {
		sess := s.state.Sessions[sid]
		if sess.EndedAtUs == 0 || sess.EndedAtUs >= res.CutoffUs {
			continue
		}
		if remainingBySession[sid] > 0 {
			continue
		}
		// Delete consents for this session.
		consentIDs := make([]string, 0)
		for cid, con := range s.state.Consents {
			if con.SessionID == sid {
				consentIDs = append(consentIDs, cid)
			}
		}
		sort.Strings(consentIDs)
		for _, cid := range consentIDs {
			if err := s.commitLocked(opConsentDelete, idPayload{ID: cid}); err != nil {
				return res, err
			}
			res.PrunedConsents++
		}
		if list, ok := s.state.Checkpoints[sid]; ok {
			ids := make([]int64, 0, len(list))
			for _, cp := range list {
				ids = append(ids, cp.ID)
			}
			if err := s.commitLocked(opCheckpointDelete, checkpointDeletePayload{SessionID: sid, IDs: ids}); err != nil {
				return res, err
			}
			res.PrunedCheckpoints += len(ids)
		}
		if err := s.commitLocked(opSessionDelete, idPayload{ID: sid}); err != nil {
			return res, err
		}
		res.PrunedSessions++
	}

	return res, nil
}
