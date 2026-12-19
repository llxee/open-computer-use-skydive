package runtimeadapters

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
)

// LocalStateRecorder persists sanitized runtime bookkeeping through a
// localstate.Store. It never stores raw action text, params, typed values,
// target secrets, consent nonces or media, and it never invokes OS, helper or
// capture APIs.
type LocalStateRecorder struct {
	store localstate.Store
}

// NewLocalStateRecorder wraps store. A nil store is rejected.
func NewLocalStateRecorder(store localstate.Store) (*LocalStateRecorder, error) {
	if store == nil {
		return nil, invalidParamsf("store is required")
	}
	return &LocalStateRecorder{store: store}, nil
}

// SessionUpdate describes mutable session fields. Empty Phase means unchanged;
// nil Metadata means unchanged, while a non-nil map replaces the metadata
// (and is sanitized before storage).
type SessionUpdate struct {
	Phase    string
	Metadata map[string]any
}

// ActionRecord is the safe input for recording an accepted action. Only
// Action.Type and a whitelisted summary of Action.Target are derived from the
// agentbackend.Action; Action.Params and all other target fields are never
// persisted.
type ActionRecord struct {
	ID           string
	SessionID    string
	StreamID     string
	Seq          int64
	CommandID    string
	Action       agentbackend.Action
	TargetDigest string
	ConsentID    string
	Metadata     map[string]any
}

// ActionResultRecord records the terminal result of an action. ErrorMessage is
// redacted and bounded before persistence.
type ActionResultRecord struct {
	ActionID     string
	Status       string
	Delivery     string
	ErrorCode    string
	ErrorMessage string
	Metadata     map[string]any
}

// ConsentRequestRecord records a pending consent prompt. Nonces and approval
// artifacts have no field here and cannot be stored.
type ConsentRequestRecord struct {
	ID           string
	SessionID    string
	ActionID     string
	ActionDigest string
	Risk         string
	RuleID       string
	ExpiresAt    time.Time
}

// RecordSessionStart creates a sanitized active session.
func (r *LocalStateRecorder) RecordSessionStart(ctx context.Context, sessionID string, metadata map[string]any) (localstate.Session, error) {
	metaJSON, err := sanitizeMetadataMap(metadata, true)
	if err != nil {
		return localstate.Session{}, err
	}
	session, err := r.store.StartSession(ctx, localstate.Session{
		ID:           sessionID,
		MetadataJSON: metaJSON,
	})
	if err != nil {
		return localstate.Session{}, wrapStoreError("start session", err)
	}
	return session, nil
}

// RecordSessionUpdate applies a sanitized phase/metadata patch.
func (r *LocalStateRecorder) RecordSessionUpdate(ctx context.Context, sessionID string, update SessionUpdate) (localstate.Session, error) {
	var patch localstate.SessionPatch
	if update.Phase != "" {
		phase := update.Phase
		patch.Phase = &phase
	}
	if update.Metadata != nil {
		metaJSON, err := sanitizeMetadataMap(update.Metadata, true)
		if err != nil {
			return localstate.Session{}, err
		}
		patch.MetadataJSON = &metaJSON
	}
	session, err := r.store.UpdateSession(ctx, sessionID, patch)
	if err != nil {
		return localstate.Session{}, wrapStoreError("update session", err)
	}
	return session, nil
}

// RecordSessionFinish marks a session ended with a redacted reason.
func (r *LocalStateRecorder) RecordSessionFinish(ctx context.Context, sessionID, reason string) (localstate.Session, error) {
	session, err := r.store.FinishSession(ctx, sessionID, localstate.RedactText(reason, 128))
	if err != nil {
		return localstate.Session{}, wrapStoreError("finish session", err)
	}
	return session, nil
}

// RecordActionAccepted records a newly accepted action using only safe,
// structured fields. Raw params and arbitrary target values are discarded.
func (r *LocalStateRecorder) RecordActionAccepted(ctx context.Context, record ActionRecord) (localstate.Action, error) {
	if record.Action.Type == "" {
		return localstate.Action{}, invalidParamsf("action.type is required")
	}
	id := record.ID
	if id == "" {
		id = record.Action.ID
	}
	metaMap := make(map[string]any, len(record.Metadata)+1)
	for k, v := range record.Metadata {
		metaMap[k] = v
	}
	if _, exists := metaMap["actionType"]; !exists {
		metaMap["actionType"] = string(record.Action.Type)
	}
	metaJSON, err := sanitizeMetadataMap(metaMap, false)
	if err != nil {
		return localstate.Action{}, err
	}
	action, err := r.store.AcceptAction(ctx, localstate.Action{
		ID:            id,
		SessionID:     record.SessionID,
		StreamID:      record.StreamID,
		Seq:           record.Seq,
		CommandID:     record.CommandID,
		Type:          string(record.Action.Type),
		TargetDigest:  record.TargetDigest,
		TargetSummary: summarizeActionTarget(record.Action.Target),
		Status:        localstate.ActionAccepted,
		Delivery:      localstate.DeliveryNotStarted,
		ConsentID:     record.ConsentID,
		MetadataJSON:  metaJSON,
	})
	if err != nil {
		return localstate.Action{}, wrapStoreError("accept action", err)
	}
	return action, nil
}

// RecordActionPending records a non-executing pending action status such as
// awaiting_consent or queued.
func (r *LocalStateRecorder) RecordActionPending(ctx context.Context, actionID, status string) (localstate.Action, error) {
	action, err := r.store.MarkActionPending(ctx, actionID, status)
	if err != nil {
		return localstate.Action{}, wrapStoreError("mark action pending", err)
	}
	return action, nil
}

// RecordActionExecuting transitions an action to executing (delivery unknown).
func (r *LocalStateRecorder) RecordActionExecuting(ctx context.Context, actionID string) (localstate.Action, error) {
	action, err := r.store.MarkActionExecuting(ctx, actionID)
	if err != nil {
		return localstate.Action{}, wrapStoreError("mark action executing", err)
	}
	return action, nil
}

// RecordActionResult records a terminal action result with redacted error
// detail and sanitized metadata.
func (r *LocalStateRecorder) RecordActionResult(ctx context.Context, record ActionResultRecord) (localstate.Action, error) {
	if record.ActionID == "" {
		return localstate.Action{}, invalidParamsf("actionID is required")
	}
	metaJSON, err := sanitizeMetadataMap(record.Metadata, false)
	if err != nil {
		return localstate.Action{}, err
	}
	action, err := r.store.FinishAction(ctx, localstate.ActionResult{
		ID:           record.ActionID,
		Status:       record.Status,
		Delivery:     record.Delivery,
		ErrorCode:    localstate.RedactText(strings.TrimSpace(record.ErrorCode), 128),
		ErrorDetail:  localstate.RedactText(record.ErrorMessage, 512),
		MetadataJSON: metaJSON,
	})
	if err != nil {
		return localstate.Action{}, wrapStoreError("finish action", err)
	}
	return action, nil
}

// RecordAgentActionResult maps an agentbackend ActionResult onto localstate
// terminal status/delivery values and records it. Observation text and other
// model context are ignored.
func (r *LocalStateRecorder) RecordAgentActionResult(ctx context.Context, actionID string, result agentbackend.ActionResult) (localstate.Action, error) {
	if actionID == "" {
		actionID = result.ActionID
	}
	status, err := LocalActionStatus(result.Status)
	if err != nil {
		return localstate.Action{}, err
	}
	delivery, err := LocalDeliveryStatus(result.Delivery)
	if err != nil {
		return localstate.Action{}, err
	}
	return r.RecordActionResult(ctx, ActionResultRecord{
		ActionID:     actionID,
		Status:       status,
		Delivery:     delivery,
		ErrorCode:    result.ErrorCode,
		ErrorMessage: result.ErrorMessage,
	})
}

// RecordConsentRequested records a pending consent prompt (never nonces).
func (r *LocalStateRecorder) RecordConsentRequested(ctx context.Context, record ConsentRequestRecord) (localstate.Consent, error) {
	var expiresAtUs int64
	if !record.ExpiresAt.IsZero() {
		expiresAtUs = record.ExpiresAt.UnixMicro()
		if expiresAtUs < 0 {
			return localstate.Consent{}, invalidParamsf("consent ExpiresAt must not be before the Unix epoch")
		}
	}
	consent, err := r.store.RecordConsent(ctx, localstate.Consent{
		ID:           record.ID,
		SessionID:    record.SessionID,
		ActionID:     record.ActionID,
		ActionDigest: record.ActionDigest,
		Decision:     localstate.ConsentPending,
		Risk:         localstate.RedactText(record.Risk, 32),
		RuleID:       localstate.RedactText(record.RuleID, 128),
		ExpiresAtUs:  expiresAtUs,
	})
	if err != nil {
		return localstate.Consent{}, wrapStoreError("record consent request", err)
	}
	return consent, nil
}

// RecordConsentDecided records a final consent decision. Cancellation and
// error decisions map to localstate's "invalid" terminal decision because
// localstate has no separate cancelled/error decision value.
func (r *LocalStateRecorder) RecordConsentDecided(ctx context.Context, consentID string, decision agentbackend.ConsentDecision, channel string) (localstate.Consent, error) {
	mapped, err := MapConsentDecision(decision)
	if err != nil {
		return localstate.Consent{}, err
	}
	consent, err := r.store.DecideConsent(ctx, consentID, mapped, localstate.RedactText(channel, 32))
	if err != nil {
		return localstate.Consent{}, wrapStoreError("record consent decision", err)
	}
	return consent, nil
}

// LocalActionStatus maps an agentbackend action status to the localstate
// journal status vocabulary.
func LocalActionStatus(status agentbackend.ActionStatus) (string, error) {
	switch status {
	case agentbackend.ActionStatusAwaitingConsent:
		return localstate.ActionAwaitingConsent, nil
	case agentbackend.ActionStatusDelivered:
		return localstate.ActionDelivered, nil
	case agentbackend.ActionStatusFailed:
		return localstate.ActionFailed, nil
	case agentbackend.ActionStatusDenied:
		return localstate.ActionDenied, nil
	case agentbackend.ActionStatusCancelled:
		return localstate.ActionCancelled, nil
	case agentbackend.ActionStatusInterrupted:
		return localstate.ActionInterrupted, nil
	case agentbackend.ActionStatusTimeout:
		return localstate.ActionTimeout, nil
	case agentbackend.ActionStatusUnknown:
		return localstate.ActionUnknown, nil
	default:
		return "", invalidParamsf("unsupported action status %q", status)
	}
}

// LocalDeliveryStatus maps an agentbackend delivery status to localstate.
func LocalDeliveryStatus(delivery agentbackend.DeliveryStatus) (string, error) {
	switch delivery {
	case "":
		return "", nil
	case agentbackend.DeliveryNotStarted:
		return localstate.DeliveryNotStarted, nil
	case agentbackend.DeliveryDelivered:
		return localstate.DeliveryDelivered, nil
	case agentbackend.DeliveryPartial:
		return localstate.DeliveryPartial, nil
	case agentbackend.DeliveryUnknown:
		return localstate.DeliveryUnknown, nil
	default:
		return "", invalidParamsf("unsupported delivery status %q", delivery)
	}
}

// MapConsentDecision maps an agentbackend consent decision to localstate's
// final consent decisions. localstate has no cancelled/error decision, so
// those two map to localstate.ConsentInvalid (non-approved, non-pending).
func MapConsentDecision(decision agentbackend.ConsentDecision) (string, error) {
	switch decision {
	case agentbackend.ConsentApproved:
		return localstate.ConsentApproved, nil
	case agentbackend.ConsentDenied:
		return localstate.ConsentDenied, nil
	case agentbackend.ConsentTimedOut:
		return localstate.ConsentTimeout, nil
	case agentbackend.ConsentCancelled, agentbackend.ConsentError:
		return localstate.ConsentInvalid, nil
	default:
		return "", invalidParamsf("unsupported consent decision %q", decision)
	}
}

func sanitizeMetadataMap(meta map[string]any, allowEmpty bool) (string, error) {
	if meta == nil {
		if allowEmpty {
			return "{}", nil
		}
		return "", nil
	}
	if err := validateUTF8Value(meta, 0); err != nil {
		return "", err
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return "", &Error{
			Code:    CodeInvalidParams,
			Message: "metadata cannot be serialized as JSON",
			Err:     joinCause(ErrInvalidParams, err),
		}
	}
	out, err := localstate.SanitizeJSONObject(string(raw), localstate.DefaultMaxMetadataBytes)
	if err != nil {
		return "", &Error{
			Code:    CodeInvalidParams,
			Message: "metadata must be a bounded JSON object",
			Err:     joinCause(ErrInvalidParams, err),
		}
	}
	return out, nil
}

// summarizeActionTarget builds a bounded, structured summary from only the
// whitelisted kind/snapshotId/elementIndex/windowId target fields. All free
// text, params and unknown target fields are intentionally ignored.
func summarizeActionTarget(target map[string]any) string {
	if len(target) == 0 {
		return ""
	}
	parts := make([]string, 0, 4)
	for _, key := range []string{"kind", "snapshotId"} {
		value, ok := target[key]
		if !ok {
			continue
		}
		s, ok := value.(string)
		if !ok {
			continue
		}
		if safe := safeIdentifierValue(s, 64); safe != "" {
			parts = append(parts, key+"="+safe)
		}
	}
	for _, key := range []string{"elementIndex", "windowId"} {
		value, ok := target[key]
		if !ok {
			continue
		}
		if n, ok := numericValueString(value); ok {
			parts = append(parts, key+"="+n)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return localstate.RedactText(strings.Join(parts, " "), 256)
}

func safeIdentifierValue(s string, maxBytes int) string {
	if s == "" || len(s) > maxBytes || !utf8.ValidString(s) {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '_', '-', '.', ':':
			continue
		}
		return ""
	}
	return s
}

func numericValueString(v any) (string, bool) {
	switch n := v.(type) {
	case int:
		return fmt.Sprintf("%d", n), true
	case int8:
		return fmt.Sprintf("%d", n), true
	case int16:
		return fmt.Sprintf("%d", n), true
	case int32:
		return fmt.Sprintf("%d", n), true
	case int64:
		return fmt.Sprintf("%d", n), true
	case uint:
		return fmt.Sprintf("%d", n), true
	case uint8:
		return fmt.Sprintf("%d", n), true
	case uint16:
		return fmt.Sprintf("%d", n), true
	case uint32:
		return fmt.Sprintf("%d", n), true
	case uint64:
		return fmt.Sprintf("%d", n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return "", false
		}
		return fmt.Sprintf("%.0f", n), true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return "", false
		}
		return fmt.Sprintf("%.0f", f), true
	case json.Number:
		if _, err := n.Int64(); err != nil {
			return "", false
		}
		return n.String(), true
	default:
		return "", false
	}
}
