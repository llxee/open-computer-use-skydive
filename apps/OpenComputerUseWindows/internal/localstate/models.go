package localstate

import (
	"strings"
	"unicode"
)

// Schema/format identifiers for the on-disk file store.
const (
	// CurrentSchemaVersion is the logical schema version written to meta.json
	// and snapshot.json. It corresponds to the v1 table model in
	// 07-state-and-observability.md §2.2.
	CurrentSchemaVersion = 1
	// SnapshotFormat is the snapshot envelope format identifier.
	SnapshotFormat = "ocu.localstate.v1"
)

// Session phases.
const (
	PhaseActive          = "active"
	PhaseAwaitingConsent = "awaiting_consent"
	PhasePaused          = "paused"
	PhaseRecovered       = "recovered"
	PhaseEnded           = "ended"
)

// Action statuses. Pending statuses never called the execution backend;
// executing may or may not have produced a side effect; final statuses are
// terminal audit results.
const (
	ActionAccepted        = "accepted"
	ActionQueued          = "queued"
	ActionResolving       = "resolving"
	ActionAwaitingConsent = "awaiting_consent"
	ActionExecuting       = "executing"
	ActionDelivered       = "delivered"
	ActionFailed          = "failed"
	ActionPartial         = "partial"
	ActionUnknown         = "unknown"
	ActionInterrupted     = "interrupted"
	ActionCancelled       = "cancelled"
	ActionTimeout         = "timeout"
	ActionDenied          = "denied"
)

// Action delivery outcomes.
const (
	DeliveryNotStarted = "not_started"
	DeliveryDelivered  = "delivered"
	DeliveryPartial    = "partial"
	DeliveryUnknown    = "unknown"
)

// Consent decisions.
const (
	ConsentPending  = "pending"
	ConsentApproved = "approved"
	ConsentDenied   = "denied"
	ConsentExpired  = "expired"
	ConsentInvalid  = "invalid"
	ConsentTimeout  = "timeout"
)

// Recovery error codes recorded on actions that were in flight at restart.
const (
	ErrCodeRecoveryCancelled   = "state/recovery_cancelled"
	ErrCodeRecoveryInterrupted = "state/recovery_interrupted"
	ErrCodeJournalUnavailable  = "state/journal_unavailable"
)

// Resource kinds.
const (
	ResourceKindTasks          = "tasks"
	ResourceKindTask           = "task"
	ResourceKindNote           = "note"
	ResourceKindSessionSummary = "session_summary"
	ResourceKindSessionJournal = "session_journal"
)

// Size limits (bytes unless noted).
const (
	DefaultJournalRetentionDays      = 30
	DefaultMaxActionsPerSession      = 20000
	DefaultMaxCheckpointsPerSession  = 5
	DefaultMaxCheckpointPayloadBytes = 64 * 1024
	DefaultMaxMetadataBytes          = 8 * 1024
	DefaultMaxResourceBytes          = 1 << 20  // 1 MiB single resource
	DefaultMaxTotalResourceBytes     = 32 << 20 // 32 MiB total
	DefaultMaxJournalBytes           = 4 << 20
	DefaultMaxJournalEntries         = 1000

	maxActionTypeBytes       = 64
	maxActionSummaryBytes    = 256
	maxTargetDigestBytes     = 256
	maxErrorCodeBytes        = 128
	maxErrorDetailBytes      = 512
	maxEndedReasonBytes      = 128
	maxMimeBytes             = 128
	maxBonusIDBytes          = 128
	maxResourceIDBytes       = 64
	maxSanitizeJSONDepth     = 16
	maxSanitizeArrayElements = 1024
	maxSanitizeStringBytes   = 64 * 1024
)

// Session is the lifecycle metadata row for one realtime session. MetadataJSON
// holds only a sanitized JSON object (scope/config summary), never frames,
// input events, or secrets.
type Session struct {
	ID           string `json:"id"`
	StartedAtUs  int64  `json:"startedAtUs"`
	EndedAtUs    int64  `json:"endedAtUs,omitempty"`
	Epoch        int64  `json:"epoch"`
	LastRevision int64  `json:"lastRevision"`
	Phase        string `json:"phase"`
	EndedReason  string `json:"endedReason,omitempty"`
	MetadataJSON string `json:"metadataJson"`
}

// SessionPatch describes mutable session fields. Revision increments on each
// successful update.
type SessionPatch struct {
	Phase        *string `json:"phase,omitempty"`
	MetadataJSON *string `json:"metadataJson,omitempty"`
}

// Action is a journal record. It deliberately has no fields for raw params,
// typed text, set_value contents, or target secrets; only the type, target
// digest, bounded/redacted target summary, and redacted error detail exist.
type Action struct {
	ID                  string `json:"id"`
	SessionID           string `json:"sessionId"`
	StreamID            string `json:"streamId,omitempty"`
	Seq                 int64  `json:"seq,omitempty"`
	CommandID           string `json:"commandId,omitempty"`
	Type                string `json:"type"`
	TargetDigest        string `json:"targetDigest,omitempty"`
	TargetSummary       string `json:"targetSummary,omitempty"`
	Status              string `json:"status"`
	Delivery            string `json:"delivery"`
	Revision            int64  `json:"revision"`
	CreatedAtUs         int64  `json:"createdAtUs"`
	StartedAtUs         int64  `json:"startedAtUs,omitempty"`
	FinishedAtUs        int64  `json:"finishedAtUs,omitempty"`
	ErrorCode           string `json:"errorCode,omitempty"`
	ErrorDetailRedacted string `json:"errorDetailRedacted,omitempty"`
	ConsentID           string `json:"consentId,omitempty"`
	MetadataJSON        string `json:"metadataJson,omitempty"`
}

// ActionResult is the input to FinishAction.
type ActionResult struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	Delivery     string `json:"delivery,omitempty"`
	ErrorCode    string `json:"errorCode,omitempty"`
	ErrorDetail  string `json:"errorDetail,omitempty"`
	MetadataJSON string `json:"metadataJson,omitempty"`
}

// Consent is a consent audit record. Nonces and approval artifacts are never
// stored here and must stay in memory only.
type Consent struct {
	ID           string `json:"id"`
	SessionID    string `json:"sessionId"`
	ActionID     string `json:"actionId,omitempty"`
	ActionDigest string `json:"actionDigest,omitempty"`
	Decision     string `json:"decision"`
	Channel      string `json:"channel,omitempty"`
	RuleID       string `json:"ruleId,omitempty"`
	Risk         string `json:"risk,omitempty"`
	CreatedAtUs  int64  `json:"createdAtUs"`
	DecidedAtUs  int64  `json:"decidedAtUs,omitempty"`
	ExpiresAtUs  int64  `json:"expiresAtUs,omitempty"`
}

// Checkpoint is a bounded state summary for one session. PayloadJSON is a
// sanitized JSON object; pending consent secrets (nonce/approval tokens) are
// redacted before persistence and can never be restored by recovery.
type Checkpoint struct {
	ID          int64  `json:"id"`
	SessionID   string `json:"sessionId"`
	Epoch       int64  `json:"epoch"`
	Revision    int64  `json:"revision"`
	Phase       string `json:"phase"`
	PayloadJSON string `json:"payloadJson"`
	CreatedAtUs int64  `json:"createdAtUs"`
}

// Resource is a stored local task/note resource or a derived session
// resource. Content is stored encrypted when Encrypted is true; callers
// provide an Encryptor through Options (the package itself never performs
// DPAPI and never falls back to plaintext when encryption is required).
type Resource struct {
	URI         string `json:"uri"`
	Kind        string `json:"kind"`
	Mime        string `json:"mime"`
	Content     []byte `json:"content,omitempty"`
	SizeBytes   int64  `json:"sizeBytes"`
	Version     int64  `json:"version"`
	CreatedAtUs int64  `json:"createdAtUs"`
	UpdatedAtUs int64  `json:"updatedAtUs"`
	Encrypted   bool   `json:"encrypted"`
}

// ResourceInput is the input to WriteResource.
type ResourceInput struct {
	URI     string `json:"uri"`
	Mime    string `json:"mime,omitempty"`
	Content []byte `json:"content"`
}

// Encryptor is an optional at-rest content transformer (for example a DPAPI
// wrapper on Windows). It is invoked for notes when Options.NotesEncrypted is
// true.
type Encryptor interface {
	Encrypt(plaintext []byte) ([]byte, error)
	Decrypt(ciphertext []byte) ([]byte, error)
}

func validResourceID(id string) bool {
	if id == "" || len(id) > maxResourceIDBytes {
		return false
	}
	if id == "." || id == ".." {
		return false
	}
	if id[0] == '.' || id[len(id)-1] == '.' {
		return false
	}
	if strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validOpaqueID(id string) bool {
	if id == "" || len(id) > maxBonusIDBytes {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '-', '_', '.', ':', '/', '@', '+':
			continue
		}
		return false
	}
	return id != "." && id != ".."
}

func validSessionPhase(p string) bool {
	switch p {
	case PhaseActive, PhaseAwaitingConsent, PhasePaused, PhaseRecovered, PhaseEnded:
		return true
	}
	return false
}

// validPublicSessionPhase excludes PhaseRecovered, which is assigned only by
// crash recovery and must never be supplied through public write APIs.
func validPublicSessionPhase(p string) bool {
	return p != PhaseRecovered && validSessionPhase(p)
}

func validActionStatus(s string) bool {
	switch s {
	case ActionAccepted, ActionQueued, ActionResolving, ActionAwaitingConsent,
		ActionExecuting, ActionDelivered, ActionFailed, ActionPartial,
		ActionUnknown, ActionInterrupted, ActionCancelled, ActionTimeout, ActionDenied:
		return true
	}
	return false
}

// IsFinalActionStatus reports whether s is a terminal action status.
func IsFinalActionStatus(s string) bool {
	switch s {
	case ActionDelivered, ActionFailed, ActionPartial, ActionUnknown,
		ActionInterrupted, ActionCancelled, ActionTimeout, ActionDenied:
		return true
	}
	return false
}

func isPendingActionStatus(s string) bool {
	switch s {
	case ActionAccepted, ActionQueued, ActionResolving, ActionAwaitingConsent:
		return true
	}
	return false
}

func validDelivery(d string) bool {
	switch d {
	case DeliveryNotStarted, DeliveryDelivered, DeliveryPartial, DeliveryUnknown:
		return true
	}
	return false
}

func validConsentDecision(d string) bool {
	switch d {
	case ConsentPending, ConsentApproved, ConsentDenied, ConsentExpired, ConsentInvalid, ConsentTimeout:
		return true
	}
	return false
}

func isFinalConsentDecision(d string) bool {
	return validConsentDecision(d) && d != ConsentPending
}

// cleanText strips control characters, collapses whitespace, applies secret
// pattern redaction, and truncates to maxBytes (UTF-8 safe).
func cleanText(s string, maxBytes int) string {
	s = redactPatterns(s)
	if maxBytes <= 0 {
		return s
	}
	var b strings.Builder
	lastSpace := false
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) {
			continue
		}
		if r == ' ' {
			if lastSpace {
				continue
			}
			lastSpace = true
		} else {
			lastSpace = false
		}
		if b.Len()+len(string(r)) > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// cleanToken validates a bounded, whitespace-free token-like field.
func cleanToken(s string, maxBytes int, field string) (string, error) {
	if s == "" {
		return "", nil
	}
	if len(s) > maxBytes {
		return "", invalidf("%s exceeds %d bytes", field, maxBytes)
	}
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return "", invalidf("%s contains whitespace or control characters", field)
	}
	return s, nil
}
