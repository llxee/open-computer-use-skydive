package agentbackend

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Overlay communication schema and limits (H-10). These values are mirrored by
// the agentopenai tool schema, the runtime overlay.show RPC and the Electron
// overlay model. Model-provided overlay content is untrusted display text/data
// and never confirms that the user read, understood or agreed to anything.
const (
	OverlaySchemaVersion            = 1
	OverlayMaxTextRunes             = 500
	OverlayMaxLabelRunes            = 120
	OverlayMaxGraphics              = 8
	OverlayMaxMessagesPerTurn       = 8
	OverlayMinTTLMs                 = 500
	OverlayMaxTTLMs                 = 60000
	OverlayDefaultTTLMs             = 8000
	OverlayCoordMin                 = 0
	OverlayCoordMax                 = 32767
	OverlayMaxElementIndex          = 1_000_000
	OverlayMaxSnapshotIDLength      = 128
	OverlayMaxMessageIDChars        = 64
	OverlayMaxRevision              = 1_000_000
	OverlayMaxIdempotencyKeyChars   = 64
	OverlayRenderedResultNote       = "rendered locally by the overlay; this does not confirm the user read, understood, agreed or replied"
	OverlayClearedResultNote        = "local model overlay cleared; this does not confirm the user read, understood, agreed or replied"
	OverlayDuplicateResultNote      = "idempotent replay caused no new overlay notification; this does not confirm the user read, understood, agreed or replied"
	OverlayErrorInvalid             = "overlay/invalid"
	OverlayErrorInvalidAnchor       = "overlay/invalid_anchor"
	OverlayErrorUIUnavailable       = "overlay/ui_unavailable"
	OverlayErrorRuntime             = "overlay/runtime_error"
	OverlayErrorRevisionConflict    = "overlay/revision_conflict"
	OverlayErrorIdempotencyConflict = "overlay/idempotency_conflict"
	OverlayResultStatusShown        = "delivered"
	OverlayResultStatusCleared      = "cleared"
	OverlayResultStatusRejected     = "rejected"
	OverlayResultStatusFailed       = "failed"
)

// OverlaySeverity is the safe display severity enum for overlay messages.
type OverlaySeverity string

const (
	OverlaySeverityInfo   OverlaySeverity = "info"
	OverlaySeverityNotice OverlaySeverity = "notice"
	OverlaySeverityWarn   OverlaySeverity = "warn"
	OverlaySeverityError  OverlaySeverity = "error"
)

// OverlayGraphicKind is the allow-listed simple vector graphic kind.
type OverlayGraphicKind string

const (
	OverlayGraphicArrow     OverlayGraphicKind = "arrow"
	OverlayGraphicRect      OverlayGraphicKind = "rect"
	OverlayGraphicCircle    OverlayGraphicKind = "circle"
	OverlayGraphicLine      OverlayGraphicKind = "line"
	OverlayGraphicHighlight OverlayGraphicKind = "highlight"
	OverlayGraphicLabel     OverlayGraphicKind = "label"
	OverlayGraphicPointer   OverlayGraphicKind = "pointer"
)

// OverlayAnchorKind identifies a safe anchor space.
type OverlayAnchorKind string

const (
	OverlayAnchorElement     OverlayAnchorKind = "element"
	OverlayAnchorWindowPoint OverlayAnchorKind = "windowPoint"
)

// OverlayAnchor references either the latest observation snapshot element
// (validated by the backend against the latest observation) or a bounded
// window-local point (normalized 0..32767). X2/Y2 optionally give the end
// point for line/arrow graphics.
type OverlayAnchor struct {
	Kind         OverlayAnchorKind `json:"kind"`
	SnapshotID   string            `json:"snapshotId,omitempty"`
	ElementIndex *int              `json:"elementIndex,omitempty"`
	X            *int              `json:"x,omitempty"`
	Y            *int              `json:"y,omitempty"`
	X2           *int              `json:"x2,omitempty"`
	Y2           *int              `json:"y2,omitempty"`
}

// OverlayMessageBody is the short text shown to the user by the overlay.
type OverlayMessageBody struct {
	Text     string          `json:"text"`
	Severity OverlaySeverity `json:"severity,omitempty"`
	TTLMs    int             `json:"ttlMs,omitempty"`
}

// OverlayGraphic is one bounded simple vector graphic in an overlay message.
type OverlayGraphic struct {
	Kind   OverlayGraphicKind `json:"kind"`
	Anchor *OverlayAnchor     `json:"anchor,omitempty"`
	Label  string             `json:"label,omitempty"`
	TTLMs  int                `json:"ttlMs,omitempty"`
}

// OverlayMessage is the model-facing additive output of one show_overlay tool
// call. Clear requests clearing the displayed model overlay and must not be
// combined with Message or Graphics; otherwise at least one of Message or
// Graphics must be present.
type OverlayMessage struct {
	Message  *OverlayMessageBody `json:"message,omitempty"`
	Graphics []OverlayGraphic    `json:"graphics,omitempty"`
	Clear    bool                `json:"clear,omitempty"`
	// ID is an optional model-chosen message identity (1..64 chars of
	// [A-Za-z0-9._-], never starting with the reserved runtime prefix "ovl-").
	// It is metadata only and never a path, URL or HTML.
	ID string `json:"id,omitempty"`
	// Revision is an optional positive revision (1..OverlayMaxRevision) for ID.
	// Omitted means the runtime allocates or advances the revision.
	Revision *int `json:"revision,omitempty"`
	// IdempotencyKey optionally makes retries with the same key idempotent.
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

// OverlayResult reports whether the local overlay accepted/rendered a message.
// Status delivered means the overlay UI accepted the message for local
// rendering, never that the user read, acknowledged or consented. Status
// cleared means the local model overlay was cleared and likewise confirms
// nothing about the user.
type OverlayResult struct {
	OverlayID       string         `json:"overlayId,omitempty"`
	Status          string         `json:"status"`
	Delivery        DeliveryStatus `json:"delivery"`
	ErrorCode       string         `json:"errorCode,omitempty"`
	ErrorMessage    string         `json:"errorMessage,omitempty"`
	Delivered       int            `json:"delivered,omitempty"`
	Revision        int            `json:"revision,omitempty"`
	Duplicate       bool           `json:"duplicate,omitempty"`
	CurrentRevision int            `json:"currentRevision,omitempty"`
	Note            string         `json:"note,omitempty"`
}

// String avoids printing message/label content.
func (r OverlayResult) String() string {
	return fmt.Sprintf("OverlayResult{id=%s,status=%s,delivery=%s,code=%s,delivered=%d,revision=%d,currentRevision=%d,duplicate=%t}",
		r.OverlayID, r.Status, r.Delivery, r.ErrorCode, r.Delivered, r.Revision, r.CurrentRevision, r.Duplicate)
}

// Valid reports whether s is a supported severity.
func (s OverlaySeverity) Valid() bool {
	switch s {
	case OverlaySeverityInfo, OverlaySeverityNotice, OverlaySeverityWarn, OverlaySeverityError:
		return true
	default:
		return false
	}
}

// Valid reports whether k is a supported simple graphic kind.
func (k OverlayGraphicKind) Valid() bool {
	switch k {
	case OverlayGraphicArrow, OverlayGraphicRect, OverlayGraphicCircle, OverlayGraphicLine,
		OverlayGraphicHighlight, OverlayGraphicLabel, OverlayGraphicPointer:
		return true
	default:
		return false
	}
}

// Valid reports whether k is a supported anchor kind.
func (k OverlayAnchorKind) Valid() bool {
	return k == OverlayAnchorElement || k == OverlayAnchorWindowPoint
}

func overlayInvalid(msg string) *AgentError {
	return newAgentError(CodeInvalidOverlay, msg)
}

func validOverlayMessageID(id string) bool {
	if id == "" || len(id) > OverlayMaxMessageIDChars || strings.HasPrefix(id, "ovl-") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func validOverlayIdempotencyKey(key string) bool {
	if key == "" || len(key) > OverlayMaxIdempotencyKeyChars {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == ':' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// NormalizeOverlayMessage validates the strict overlay schema and bounds,
// applies default severity/TTL, strips unsafe control/bidi characters, redacts
// secrets and returns a normalized copy. It never silently truncates: empty,
// over-limit, unknown enum or malformed anchor values are rejected with
// CodeInvalidOverlay.
func NormalizeOverlayMessage(in OverlayMessage, secrets ...string) (OverlayMessage, *AgentError) {
	var out OverlayMessage
	if in.Clear {
		if in.Message != nil || len(in.Graphics) != 0 {
			return out, overlayInvalid("overlay clear must not include a message or graphics")
		}
		if in.ID != "" || in.Revision != nil || in.IdempotencyKey != "" {
			return out, overlayInvalid("overlay clear must not include id, revision or idempotencyKey")
		}
		return OverlayMessage{Clear: true}, nil
	}
	if in.ID != "" {
		if !validOverlayMessageID(in.ID) {
			return out, overlayInvalid(fmt.Sprintf("overlay id must be 1..%d characters of [A-Za-z0-9._-] and must not start with ovl-", OverlayMaxMessageIDChars))
		}
		out.ID = in.ID
	}
	if in.Revision != nil {
		if in.ID == "" {
			return out, overlayInvalid("overlay revision requires id")
		}
		if *in.Revision < 1 || *in.Revision > OverlayMaxRevision {
			return out, overlayInvalid(fmt.Sprintf("overlay revision must be within [1,%d]", OverlayMaxRevision))
		}
		rev := *in.Revision
		out.Revision = &rev
	}
	if in.IdempotencyKey != "" {
		if !validOverlayIdempotencyKey(in.IdempotencyKey) {
			return out, overlayInvalid(fmt.Sprintf("overlay idempotencyKey must be 1..%d characters of [A-Za-z0-9._:-]", OverlayMaxIdempotencyKeyChars))
		}
		out.IdempotencyKey = in.IdempotencyKey
	}
	if in.Message != nil {
		rawText := in.Message.Text
		if strings.TrimSpace(rawText) == "" {
			return out, overlayInvalid("overlay message text must be non-empty")
		}
		if utf8.RuneCountInString(rawText) > OverlayMaxTextRunes {
			return out, overlayInvalid(fmt.Sprintf("overlay message text exceeds %d characters", OverlayMaxTextRunes))
		}
		text, err := sanitizeOverlayText(rawText, OverlayMaxTextRunes, true, secrets...)
		if err != nil {
			return out, overlayInvalid("overlay message text " + err.Error())
		}
		severity := in.Message.Severity
		if severity == "" {
			severity = OverlaySeverityInfo
		}
		if !severity.Valid() {
			return out, overlayInvalid("overlay message severity is not supported")
		}
		ttl, terr := normalizeOverlayTTL(in.Message.TTLMs)
		if terr != nil {
			return out, terr
		}
		out.Message = &OverlayMessageBody{Text: text, Severity: severity, TTLMs: ttl}
	}
	if len(in.Graphics) > OverlayMaxGraphics {
		return out, overlayInvalid(fmt.Sprintf("overlay graphics exceed %d entries", OverlayMaxGraphics))
	}
	if in.Message == nil && len(in.Graphics) == 0 {
		return out, overlayInvalid("overlay requires a message or at least one graphic")
	}
	if len(in.Graphics) > 0 {
		out.Graphics = make([]OverlayGraphic, 0, len(in.Graphics))
		for i, g := range in.Graphics {
			if !g.Kind.Valid() {
				return out, overlayInvalid(fmt.Sprintf("overlay graphic %d kind is not supported", i))
			}
			if utf8.RuneCountInString(g.Label) > OverlayMaxLabelRunes {
				return out, overlayInvalid(fmt.Sprintf("overlay graphic %d label exceeds %d characters", i, OverlayMaxLabelRunes))
			}
			label := ""
			if g.Label != "" {
				cleaned, err := sanitizeOverlayText(g.Label, OverlayMaxLabelRunes, false, secrets...)
				if err != nil {
					return out, overlayInvalid(fmt.Sprintf("overlay graphic %d label %s", i, err.Error()))
				}
				label = cleaned
			}
			if g.Kind == OverlayGraphicLabel && label == "" {
				return out, overlayInvalid(fmt.Sprintf("overlay graphic %d label graphic requires a label", i))
			}
			ttl, terr := normalizeOverlayTTL(g.TTLMs)
			if terr != nil {
				return out, terr
			}
			anchor, aerr := normalizeOverlayAnchor(g.Anchor, secrets...)
			if aerr != nil {
				return out, aerr
			}
			out.Graphics = append(out.Graphics, OverlayGraphic{
				Kind:   g.Kind,
				Anchor: anchor,
				Label:  label,
				TTLMs:  ttl,
			})
		}
	}
	return out, nil
}

func normalizeOverlayTTL(ttl int) (int, *AgentError) {
	if ttl == 0 {
		return OverlayDefaultTTLMs, nil
	}
	if ttl < OverlayMinTTLMs || ttl > OverlayMaxTTLMs {
		return 0, overlayInvalid(fmt.Sprintf("overlay ttlMs must be within [%d,%d]", OverlayMinTTLMs, OverlayMaxTTLMs))
	}
	return ttl, nil
}

func normalizeOverlayAnchor(in *OverlayAnchor, secrets ...string) (*OverlayAnchor, *AgentError) {
	if in == nil {
		return nil, nil
	}
	switch in.Kind {
	case OverlayAnchorElement:
		if in.X != nil || in.Y != nil || in.X2 != nil || in.Y2 != nil {
			return nil, overlayInvalid("element anchor must not carry coordinates")
		}
		if in.SnapshotID == "" || len(in.SnapshotID) > OverlayMaxSnapshotIDLength {
			return nil, overlayInvalid("element anchor requires a bounded snapshotId")
		}
		for _, r := range in.SnapshotID {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return nil, overlayInvalid("element anchor snapshotId is invalid")
			}
		}
		if in.ElementIndex == nil || *in.ElementIndex < 0 || *in.ElementIndex > OverlayMaxElementIndex {
			return nil, overlayInvalid("element anchor requires a valid elementIndex")
		}
		idx := *in.ElementIndex
		return &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: RedactString(in.SnapshotID, secrets...), ElementIndex: &idx}, nil
	case OverlayAnchorWindowPoint:
		if in.SnapshotID != "" || in.ElementIndex != nil {
			return nil, overlayInvalid("windowPoint anchor must not carry element fields")
		}
		if in.X == nil || in.Y == nil {
			return nil, overlayInvalid("windowPoint anchor requires x and y")
		}
		if !validOverlayCoord(*in.X) || !validOverlayCoord(*in.Y) {
			return nil, overlayInvalid(fmt.Sprintf("windowPoint anchor coordinates must be within [%d,%d]", OverlayCoordMin, OverlayCoordMax))
		}
		if (in.X2 == nil) != (in.Y2 == nil) {
			return nil, overlayInvalid("windowPoint anchor x2 and y2 must be provided together")
		}
		x, y := *in.X, *in.Y
		out := &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: &x, Y: &y}
		if in.X2 != nil && in.Y2 != nil {
			if !validOverlayCoord(*in.X2) || !validOverlayCoord(*in.Y2) {
				return nil, overlayInvalid(fmt.Sprintf("windowPoint anchor coordinates must be within [%d,%d]", OverlayCoordMin, OverlayCoordMax))
			}
			x2, y2 := *in.X2, *in.Y2
			out.X2, out.Y2 = &x2, &y2
		}
		return out, nil
	default:
		return nil, overlayInvalid("overlay anchor kind is not supported")
	}
}

func validOverlayCoord(v int) bool {
	return v >= OverlayCoordMin && v <= OverlayCoordMax
}

// sanitizeOverlayText redacts secrets, strips control/bidi characters and
// rejects empty/over-limit strings instead of truncating.
func sanitizeOverlayText(raw string, maxRunes int, allowNewlines bool, secrets ...string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("is not valid UTF-8")
	}
	s := RedactString(raw, secrets...)
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if !allowNewlines && (r == '\n' || r == '\r') {
			r = ' '
		}
		if r == '\r' {
			continue
		}
		if r == '\n' {
			if b.Len() > 0 {
				b.WriteRune('\n')
			}
			prevSpace = false
			continue
		}
		if unicode.IsControl(r) || isBidiControl(r) || r == 0x7f {
			r = ' '
		}
		if unicode.IsSpace(r) {
			if b.Len() == 0 || prevSpace {
				continue
			}
			prevSpace = true
			b.WriteByte(' ')
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", fmt.Errorf("is empty after sanitization")
	}
	if utf8.RuneCountInString(out) > maxRunes {
		return "", fmt.Errorf("exceeds %d characters after sanitization", maxRunes)
	}
	return out, nil
}

func isBidiControl(r rune) bool {
	switch r {
	case 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e,
		0x2066, 0x2067, 0x2068, 0x2069:
		return true
	default:
		return false
	}
}

// ValidateOverlayAnchors checks element anchors against the latest observation
// snapshot/element identities. It returns a non-nil AgentError when an anchor
// is stale or references a missing element.
func ValidateOverlayAnchors(msg OverlayMessage, latest *Observation) *AgentError {
	if msg.Clear {
		return nil
	}
	for i, g := range msg.Graphics {
		if g.Anchor == nil || g.Anchor.Kind != OverlayAnchorElement {
			continue
		}
		if latest == nil || latest.SnapshotID == "" {
			return newAgentError(CodeInvalidOverlay, fmt.Sprintf("overlay graphic %d anchor has no observation snapshot", i))
		}
		if g.Anchor.SnapshotID != latest.SnapshotID {
			return newAgentError(CodeInvalidOverlay, fmt.Sprintf("overlay graphic %d anchor snapshotId is stale", i))
		}
		if g.Anchor.ElementIndex == nil {
			return newAgentError(CodeInvalidOverlay, fmt.Sprintf("overlay graphic %d anchor is missing elementIndex", i))
		}
		found := false
		for _, el := range latest.Elements {
			if el.Index == *g.Anchor.ElementIndex {
				found = true
				break
			}
		}
		if !found {
			return newAgentError(CodeInvalidOverlay, fmt.Sprintf("overlay graphic %d anchor elementIndex was not observed", i))
		}
	}
	return nil
}

// OverlaySuccessResult builds the delivered result reported back to the model.
func OverlaySuccessResult(id string, delivered int) OverlayResult {
	return OverlayResult{
		OverlayID: id,
		Status:    OverlayResultStatusShown,
		Delivery:  DeliveryDelivered,
		Delivered: delivered,
		Note:      OverlayRenderedResultNote,
	}
}

// OverlayClearedResult builds the cleared result reported back to the model.
// It confirms only that the local model overlay was cleared, never that the
// user read, understood, agreed or replied.
func OverlayClearedResult(delivered int) OverlayResult {
	return OverlayResult{
		Status:    OverlayResultStatusCleared,
		Delivery:  DeliveryDelivered,
		Delivered: delivered,
		Note:      OverlayClearedResultNote,
	}
}

// OverlayDeliveredResult builds the delivered result reported back to the
// model with optional revision and idempotent replay metadata. An idempotent
// duplicate caused no new overlay notification and never means the user read,
// understood, agreed or replied.
func OverlayDeliveredResult(id string, delivered, revision int, duplicate bool) OverlayResult {
	result := OverlaySuccessResult(id, delivered)
	if revision > 0 {
		result.Revision = revision
	}
	if duplicate {
		result.Duplicate = true
		result.Note = OverlayDuplicateResultNote
	}
	return result
}

// OverlayFailedResult builds a rejected/failed result reported back to the model.
func OverlayFailedResult(code, message string) OverlayResult {
	return OverlayResult{
		Status:       OverlayResultStatusRejected,
		Delivery:     DeliveryNotStarted,
		ErrorCode:    code,
		ErrorMessage: message,
		Note:         "overlay message was not displayed",
	}
}

// OverlayConflictResult builds a rejected conflict result with the runtime's
// current revision when known.
func OverlayConflictResult(code, message string, currentRevision int) OverlayResult {
	result := OverlayFailedResult(code, message)
	if currentRevision > 0 {
		result.CurrentRevision = currentRevision
	}
	return result
}
