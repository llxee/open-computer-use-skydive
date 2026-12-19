package localstate

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Store is the persistence boundary for sessions, action journal records,
// consent audit records, checkpoints, and local resources. Implementations
// never auto-replay actions and never treat persisted records as an execution
// queue.
//
// FileStore is the stdlib-only file-backed implementation shipped today. A
// SQLite implementation can implement this same interface later using the
// logical tables from 07-state-and-observability.md §2.2.
type Store interface {
	Close() error

	// Recover re-applies the crash recovery semantics to the loaded state and
	// persists any changes. On-disk snapshot/journal validation and quarantine
	// happen in Open; Recover itself is idempotent and never replays actions.
	Recover(ctx context.Context) (RecoveryResult, error)

	// Sessions.
	StartSession(ctx context.Context, session Session) (Session, error)
	UpdateSession(ctx context.Context, id string, patch SessionPatch) (Session, error)
	FinishSession(ctx context.Context, id, reason string) (Session, error)
	GetSession(ctx context.Context, id string) (Session, error)
	ListSessions(ctx context.Context) ([]Session, error)

	// Actions.
	AcceptAction(ctx context.Context, action Action) (Action, error)
	MarkActionPending(ctx context.Context, id, status string) (Action, error)
	MarkActionExecuting(ctx context.Context, id string) (Action, error)
	FinishAction(ctx context.Context, result ActionResult) (Action, error)
	GetAction(ctx context.Context, id string) (Action, error)
	ListActions(ctx context.Context, sessionID string) ([]Action, error)

	// Consents.
	RecordConsent(ctx context.Context, consent Consent) (Consent, error)
	DecideConsent(ctx context.Context, id, decision, channel string) (Consent, error)
	GetConsent(ctx context.Context, id string) (Consent, error)
	ListConsents(ctx context.Context, sessionID string) ([]Consent, error)

	// Checkpoints.
	SaveCheckpoint(ctx context.Context, checkpoint Checkpoint) (Checkpoint, error)
	ListCheckpoints(ctx context.Context, sessionID string) ([]Checkpoint, error)

	// Resources.
	ReadResource(ctx context.Context, uri string) (Resource, error)
	WriteResource(ctx context.Context, input ResourceInput) (Resource, error)
	DeleteResource(ctx context.Context, uri string) error
	ListResources(ctx context.Context, prefix string) ([]Resource, error)

	// Maintenance.
	Prune(ctx context.Context, now time.Time) (PruneResult, error)
	Compact(ctx context.Context) error
}

// Options configures a FileStore. Zero values select documented defaults.
// DataDir is required; Open never writes to a default user-profile directory.
type Options struct {
	DataDir string
	// Now overrides the clock for deterministic tests. Defaults to time.Now.
	Now func() time.Time

	JournalRetentionDays      int
	MaxActionsPerSession      int
	MaxCheckpointsPerSession  int
	MaxCheckpointPayloadBytes int
	MaxMetadataBytes          int
	MaxResourceBytes          int
	MaxTotalResourceBytes     int
	MaxJournalBytes           int64
	MaxJournalEntries         int

	// DisableAutoPrune skips the retention pass performed during Open.
	DisableAutoPrune bool

	// Encryptor encrypts/decrypts note resources when NotesEncrypted is true.
	Encryptor Encryptor
	// NotesEncrypted mirrors config.state.dpapi.notes. When true, note writes
	// fail with ErrEncryptionUnavailable unless Encryptor is configured; the
	// store never silently falls back to plaintext for notes.
	NotesEncrypted bool
}

// DefaultOptions returns Options populated with documented defaults and the
// required data directory.
func DefaultOptions(dataDir string) Options {
	return Options{
		DataDir:                   dataDir,
		JournalRetentionDays:      DefaultJournalRetentionDays,
		MaxActionsPerSession:      DefaultMaxActionsPerSession,
		MaxCheckpointsPerSession:  DefaultMaxCheckpointsPerSession,
		MaxCheckpointPayloadBytes: DefaultMaxCheckpointPayloadBytes,
		MaxMetadataBytes:          DefaultMaxMetadataBytes,
		MaxResourceBytes:          DefaultMaxResourceBytes,
		MaxTotalResourceBytes:     DefaultMaxTotalResourceBytes,
		MaxJournalBytes:           DefaultMaxJournalBytes,
		MaxJournalEntries:         DefaultMaxJournalEntries,
	}
}

// OptionsFromConfig builds Options from the typed Config state section. The
// caller supplies Encryptor separately if DPAPI note encryption is available.
func OptionsFromConfig(cfg Config, dataDir string) (Options, error) {
	if err := cfg.Validate(); err != nil {
		return Options{}, err
	}
	opts := DefaultOptions(dataDir)
	opts.JournalRetentionDays = cfg.State.JournalRetentionDays
	opts.MaxActionsPerSession = cfg.State.MaxActionsPerSession
	opts.NotesEncrypted = cfg.State.DPAPI.Notes
	return opts, nil
}

func (o Options) normalized() (Options, error) {
	if o.DataDir == "" {
		return Options{}, invalidf("Options.DataDir is required")
	}
	if o.JournalRetentionDays < 0 || o.MaxActionsPerSession < 0 || o.MaxCheckpointsPerSession < 0 ||
		o.MaxCheckpointPayloadBytes < 0 || o.MaxMetadataBytes < 0 || o.MaxResourceBytes < 0 ||
		o.MaxTotalResourceBytes < 0 || o.MaxJournalBytes < 0 || o.MaxJournalEntries < 0 {
		return Options{}, invalidf("Options size/retention limits must not be negative")
	}
	if o.JournalRetentionDays == 0 {
		o.JournalRetentionDays = DefaultJournalRetentionDays
	}
	if o.MaxActionsPerSession == 0 {
		o.MaxActionsPerSession = DefaultMaxActionsPerSession
	}
	if o.MaxCheckpointsPerSession == 0 {
		o.MaxCheckpointsPerSession = DefaultMaxCheckpointsPerSession
	}
	if o.MaxCheckpointPayloadBytes == 0 {
		o.MaxCheckpointPayloadBytes = DefaultMaxCheckpointPayloadBytes
	}
	if o.MaxMetadataBytes == 0 {
		o.MaxMetadataBytes = DefaultMaxMetadataBytes
	}
	if o.MaxResourceBytes == 0 {
		o.MaxResourceBytes = DefaultMaxResourceBytes
	}
	if o.MaxTotalResourceBytes == 0 {
		o.MaxTotalResourceBytes = DefaultMaxTotalResourceBytes
	}
	if o.MaxJournalBytes == 0 {
		o.MaxJournalBytes = DefaultMaxJournalBytes
	}
	if o.MaxJournalEntries == 0 {
		o.MaxJournalEntries = DefaultMaxJournalEntries
	}
	if o.MaxTotalResourceBytes < o.MaxResourceBytes {
		return Options{}, invalidf("MaxTotalResourceBytes must be >= MaxResourceBytes")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o, nil
}

// DefaultDataDir returns the documented per-user runtime data directory
// without creating it. Callers must pass it explicitly to Open.
func DefaultDataDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			return "", invalidf("LOCALAPPDATA is not set")
		}
		return filepath.Join(base, "OpenComputerUse", "runtime"), nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "OpenComputerUse", "runtime"), nil
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "OpenComputerUse", "runtime"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "OpenComputerUse", "runtime"), nil
	}
}

// QuarantineRecord describes a corrupt file that was preserved (never
// deleted) before the store continued with a fresh/valid state.
type QuarantineRecord struct {
	Kind         string `json:"kind"`
	OriginalPath string `json:"originalPath"`
	BackupPath   string `json:"backupPath"`
	Reason       string `json:"reason"`
	Bytes        int64  `json:"bytes"`
	DetectedAtUs int64  `json:"detectedAtUs"`
}

// RecoveredSession describes a session whose epoch was advanced by recovery.
type RecoveredSession struct {
	SessionID     string `json:"sessionId"`
	PreviousEpoch int64  `json:"previousEpoch"`
	NewEpoch      int64  `json:"newEpoch"`
	PreviousPhase string `json:"previousPhase"`
	NewPhase      string `json:"newPhase"`
	NewRevision   int64  `json:"newRevision"`
	// MediaState is always "stopped": recovery never auto-resumes media.
	MediaState string `json:"mediaState"`
}

// RecoveredAction describes an in-flight action transitioned by recovery.
type RecoveredAction struct {
	ActionID       string `json:"actionId"`
	SessionID      string `json:"sessionId"`
	PreviousStatus string `json:"previousStatus"`
	NewStatus      string `json:"newStatus"`
	Delivery       string `json:"delivery"`
	ErrorCode      string `json:"errorCode"`
}

// RecoveryResult is produced by Open (accessible via FileStore.Recovery) and
// by Recover. It reports validation results, quarantined corruption, and
// every recovery transition.
type RecoveryResult struct {
	RecoveredAtUs          int64              `json:"recoveredAtUs"`
	HadCorruption          bool               `json:"hadCorruption"`
	SnapshotStatus         string             `json:"snapshotStatus"`
	JournalStatus          string             `json:"journalStatus"`
	ReplayedJournalEntries int                `json:"replayedJournalEntries"`
	Quarantined            []QuarantineRecord `json:"quarantined,omitempty"`
	Warnings               []string           `json:"warnings,omitempty"`
	RecoveredSessions      []RecoveredSession `json:"recoveredSessions,omitempty"`
	RecoveredActions       []RecoveredAction  `json:"recoveredActions,omitempty"`
	InvalidatedConsents    []string           `json:"invalidatedConsents,omitempty"`
	RetainedCheckpoints    int                `json:"retainedCheckpoints"`
	// MediaAutoResumed is always false; preserved in the result so callers
	// can assert the "media stays stopped" invariant.
	MediaAutoResumed bool        `json:"mediaAutoResumed"`
	Pruned           PruneResult `json:"pruned"`
}

// PruneResult summarizes a retention pass.
type PruneResult struct {
	PrunedAtUs        int64 `json:"prunedAtUs"`
	CutoffUs          int64 `json:"cutoffUs"`
	PrunedActions     int   `json:"prunedActions"`
	PrunedSessions    int   `json:"prunedSessions"`
	PrunedConsents    int   `json:"prunedConsents"`
	PrunedCheckpoints int   `json:"prunedCheckpoints"`
}
