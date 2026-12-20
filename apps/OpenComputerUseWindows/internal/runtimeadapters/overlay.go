package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const (
	overlayShowSchemaVersion          = 1
	overlayRevisionConflictMessage    = "overlay revision conflict; use the reported currentRevision before retrying"
	overlayIdempotencyConflictMessage = "overlay idempotencyKey conflict; the key was already used with different content"
)

var _ agentbackend.OverlayRuntime = (*AgentRuntimeAdapter)(nil)

// ShowOverlay sends a validated overlay message to the runtime overlay.show
// v0.2 RPC. It is additive and never maps to OS input. A zero delivered count
// means no UI overlay client is connected, so the result honestly reports that
// the message was not displayed (never fabricated as delivered).
func (a *AgentRuntimeAdapter) ShowOverlay(ctx context.Context, msg agentbackend.OverlayMessage) (agentbackend.OverlayResult, error) {
	if a.isClosed() {
		return agentbackend.OverlayResult{}, closedf("adapter is closed")
	}
	normalized, aerr := agentbackend.NormalizeOverlayMessage(msg)
	if aerr != nil {
		return agentbackend.OverlayResult{}, invalidParamsf("invalid overlay message: %s", aerr.Message)
	}
	params := overlayShowParams(normalized)
	raw, err := a.callRaw(ctx, "overlay.show", params)
	if err != nil {
		if conflictResult, ok := overlayConflictResult(err); ok {
			return conflictResult, nil
		}
		return agentbackend.OverlayResult{}, err
	}
	obj, err := decodeOverlayResultObject(raw)
	if err != nil {
		return agentbackend.OverlayResult{}, err
	}
	for key := range obj {
		switch key {
		case "ok", "delivered", "version", "id", "revision", "duplicate":
		default:
			return agentbackend.OverlayResult{}, malformedf("overlay.show result has an unexpected field")
		}
	}
	ok, present, err := jsonBool(obj, "ok")
	if err != nil || !present || !ok {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result is not ok")
	}
	version, present, err := jsonInt64(obj, "version")
	if err != nil || !present || version != overlayShowSchemaVersion {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an unsupported version")
	}
	delivered, present, err := jsonInt64(obj, "delivered")
	if err != nil || !present || delivered < 0 || delivered > 64 {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid delivered count")
	}
	id, idPresent, err := jsonString(obj, "id")
	if err != nil || len(id) > 128 {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid id")
	}
	if _, hasID := obj["id"]; hasID && !idPresent {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid id")
	}
	if normalized.Clear {
		// Runtime omits id/revision/duplicate for clear; reject any unexpected field.
		if _, hasID := obj["id"]; hasID {
			return agentbackend.OverlayResult{}, malformedf("overlay.show clear result has an unexpected id")
		}
		if _, hasRevision := obj["revision"]; hasRevision {
			return agentbackend.OverlayResult{}, malformedf("overlay.show clear result has an unexpected revision")
		}
		if _, hasDuplicate := obj["duplicate"]; hasDuplicate {
			return agentbackend.OverlayResult{}, malformedf("overlay.show clear result has an unexpected duplicate field")
		}
		if delivered == 0 {
			return agentbackend.OverlayFailedResult(agentbackend.OverlayErrorUIUnavailable, "no overlay UI client is connected"), nil
		}
		return agentbackend.OverlayClearedResult(int(delivered)), nil
	}
	revision := 0
	if _, hasRevision := obj["revision"]; hasRevision {
		value, present, err := jsonInt64(obj, "revision")
		if err != nil || !present || value <= 0 || value > agentbackend.OverlayMaxRevision {
			return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid revision")
		}
		if id == "" {
			return agentbackend.OverlayResult{}, malformedf("overlay.show result has a revision without an id")
		}
		revision = int(value)
	}
	duplicate := false
	if _, hasDuplicate := obj["duplicate"]; hasDuplicate {
		value, present, err := jsonBool(obj, "duplicate")
		if err != nil || !present {
			return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid duplicate field")
		}
		duplicate = value
	}
	if delivered == 0 {
		return agentbackend.OverlayFailedResult(agentbackend.OverlayErrorUIUnavailable, "no overlay UI client is connected"), nil
	}
	return agentbackend.OverlayDeliveredResult(id, int(delivered), revision, duplicate), nil
}

func decodeOverlayResultObject(raw []byte) (map[string]json.RawMessage, error) {
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return nil, err
	}
	if err := rejectOverlayResultDuplicateKeys(raw); err != nil {
		return nil, err
	}
	return obj, nil
}

func rejectOverlayResultDuplicateKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(raw)))
	tok, err := dec.Token()
	if err != nil {
		return malformedf("overlay.show result is not a valid object")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return malformedf("overlay.show result must be an object")
	}
	seen := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return malformedf("overlay.show result is not a valid object")
		}
		key, ok := keyTok.(string)
		if !ok {
			return malformedf("overlay.show result is not a valid object")
		}
		if _, duplicate := seen[key]; duplicate {
			return malformedf("overlay.show result has a duplicate field")
		}
		seen[key] = struct{}{}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return malformedf("overlay.show result is not a valid object")
		}
	}
	if _, err := dec.Token(); err != nil {
		return malformedf("overlay.show result is not a valid object")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return malformedf("overlay.show result has trailing data")
	}
	return nil
}

func isOverlayConflictCode(code string) bool {
	return code == agentbackend.OverlayErrorRevisionConflict || code == agentbackend.OverlayErrorIdempotencyConflict
}

type overlayDetailsError interface {
	Details() map[string]any
}

// findOverlayConflict walks the wrapped error chain for a runtime overlay
// conflict code and its non-sensitive details without using the wrapper text.
func findOverlayConflict(err error) (string, map[string]any, bool) {
	if err == nil {
		return "", nil, false
	}
	switch e := err.(type) {
	case *pipeRPCError:
		if e == nil {
			return "", nil, false
		}
		code := e.ErrorCode()
		if isOverlayConflictCode(code) {
			var details map[string]any
			if e.Data != nil {
				details = e.Data.Details
			}
			return code, details, true
		}
		return "", nil, false
	case *Error:
		if e == nil {
			return "", nil, false
		}
		if isOverlayConflictCode(e.Code) {
			_, details, _ := findOverlayConflict(e.Err)
			return e.Code, details, true
		}
		return findOverlayConflict(e.Err)
	case *rtproto.Error:
		if e == nil {
			return "", nil, false
		}
		if isOverlayConflictCode(e.Code) {
			return e.Code, e.Details, true
		}
		return "", nil, false
	}
	if withCode, ok := err.(interface{ ErrorCode() string }); ok {
		if code := withCode.ErrorCode(); isOverlayConflictCode(code) {
			var details map[string]any
			if withDetails, ok := err.(overlayDetailsError); ok {
				details = withDetails.Details()
			}
			return code, details, true
		}
	}
	if withCode, ok := err.(interface{ Code() string }); ok {
		if code := withCode.Code(); isOverlayConflictCode(code) {
			var details map[string]any
			if withDetails, ok := err.(overlayDetailsError); ok {
				details = withDetails.Details()
			}
			return code, details, true
		}
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range multi.Unwrap() {
			if code, details, ok := findOverlayConflict(child); ok {
				return code, details, true
			}
		}
		return "", nil, false
	}
	if single := errors.Unwrap(err); single != nil {
		return findOverlayConflict(single)
	}
	return "", nil, false
}

func overlayConflictResult(err error) (agentbackend.OverlayResult, bool) {
	code, details, ok := findOverlayConflict(err)
	if !ok {
		return agentbackend.OverlayResult{}, false
	}
	switch code {
	case agentbackend.OverlayErrorRevisionConflict:
		return agentbackend.OverlayConflictResult(code, overlayRevisionConflictMessage, overlayCurrentRevision(details)), true
	case agentbackend.OverlayErrorIdempotencyConflict:
		return agentbackend.OverlayConflictResult(code, overlayIdempotencyConflictMessage, overlayCurrentRevision(details)), true
	default:
		return agentbackend.OverlayResult{}, false
	}
}

func overlayCurrentRevision(details map[string]any) int {
	if details == nil {
		return 0
	}
	value, ok := details["currentRevision"]
	if !ok {
		return 0
	}
	const maxRevision = agentbackend.OverlayMaxRevision
	switch n := value.(type) {
	case int:
		if n >= 0 && n <= maxRevision {
			return n
		}
	case int8:
		if n >= 0 {
			return int(n)
		}
	case int16:
		if n >= 0 && int(n) <= maxRevision {
			return int(n)
		}
	case int32:
		if n >= 0 && int(n) <= maxRevision {
			return int(n)
		}
	case int64:
		if n >= 0 && n <= int64(maxRevision) {
			return int(n)
		}
	case uint:
		if n <= maxRevision {
			return int(n)
		}
	case uint8:
		return int(n)
	case uint16:
		if int(n) <= maxRevision {
			return int(n)
		}
	case uint32:
		if n <= maxRevision {
			return int(n)
		}
	case uint64:
		if n <= uint64(maxRevision) {
			return int(n)
		}
	case float32:
		f := float64(n)
		if !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f <= float64(maxRevision) && f == math.Trunc(f) {
			return int(f)
		}
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 && n <= float64(maxRevision) && n == math.Trunc(n) {
			return int(n)
		}
	case json.Number:
		i, err := strconv.ParseInt(n.String(), 10, 64)
		if err == nil && i >= 0 && i <= int64(maxRevision) {
			return int(i)
		}
	}
	return 0
}

func overlayShowParams(msg agentbackend.OverlayMessage) map[string]any {
	if msg.Clear {
		return map[string]any{
			"version": overlayShowSchemaVersion,
			"clear":   true,
		}
	}
	params := map[string]any{
		"version": overlayShowSchemaVersion,
	}
	if msg.ID != "" {
		params["id"] = msg.ID
	}
	if msg.Revision != nil {
		params["revision"] = *msg.Revision
	}
	if msg.IdempotencyKey != "" {
		params["idempotencyKey"] = msg.IdempotencyKey
	}
	if msg.Message != nil {
		params["message"] = map[string]any{
			"text":     msg.Message.Text,
			"severity": string(msg.Message.Severity),
			"ttlMs":    msg.Message.TTLMs,
		}
	}
	if len(msg.Graphics) > 0 {
		graphics := make([]any, 0, len(msg.Graphics))
		for _, g := range msg.Graphics {
			item := map[string]any{
				"kind":  string(g.Kind),
				"ttlMs": g.TTLMs,
			}
			if g.Label != "" {
				item["label"] = g.Label
			}
			if g.Anchor != nil {
				anchor := map[string]any{"kind": string(g.Anchor.Kind)}
				if g.Anchor.Kind == agentbackend.OverlayAnchorElement {
					anchor["snapshotId"] = g.Anchor.SnapshotID
					if g.Anchor.ElementIndex != nil {
						anchor["elementIndex"] = *g.Anchor.ElementIndex
					}
				} else {
					if g.Anchor.X != nil {
						anchor["x"] = *g.Anchor.X
					}
					if g.Anchor.Y != nil {
						anchor["y"] = *g.Anchor.Y
					}
					if g.Anchor.X2 != nil && g.Anchor.Y2 != nil {
						anchor["x2"] = *g.Anchor.X2
						anchor["y2"] = *g.Anchor.Y2
					}
				}
				item["anchor"] = anchor
			}
			graphics = append(graphics, item)
		}
		params["graphics"] = graphics
	}
	return params
}
