//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const (
	overlayShowSchemaVersion  = 1
	overlayMaxTextRunes       = 500
	overlayMaxLabelRunes      = 120
	overlayMaxGraphics        = 8
	overlayMinTTLMs           = 500
	overlayMaxTTLMs           = 60000
	overlayDefaultTTLMs       = 8000
	overlayCoordMin           = 0
	overlayCoordMax           = 32767
	overlayMaxElementIndex    = 1000000
	overlayMaxSnapshotIDBytes = 128
	// Element frames are screen physical pixels, so x/y may be negative on a
	// multi-monitor virtual desktop. These bounds are shared with the Electron
	// overlay model: a frame outside them would make the renderer reject the
	// whole message, so the runtime forwards no frame instead.
	overlayFrameCoordAbsMax = 1000000
	overlayFrameSizeMax     = 1000000
)

var overlayRPCSeq atomic.Uint64

var overlayGraphicKinds = map[string]struct{}{
	"arrow":     {},
	"rect":      {},
	"circle":    {},
	"line":      {},
	"highlight": {},
	"label":     {},
	"pointer":   {},
}

var overlaySeverities = map[string]struct{}{
	"info":   {},
	"notice": {},
	"warn":   {},
	"error":  {},
}

var overlayQuickReplies = map[string]struct{}{
	"ack":     {},
	"ignore":  {},
	"stop":    {},
	"clarify": {},
}

func overlaySanitizeText(raw string, maxRunes int) (string, *fieldError) {
	if !utf8.ValidString(raw) {
		return "", &fieldError{reason: "invalid_utf8"}
	}
	if utf8.RuneCountInString(raw) > maxRunes {
		return "", &fieldError{reason: "too_long"}
	}
	cleaned := localstate.RedactText(raw, 0)
	var b strings.Builder
	prevSpace := false
	for _, r := range cleaned {
		if unicode.IsControl(r) || r == 0x7f || isOverlayBidiControl(r) {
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
		return "", &fieldError{reason: "must_be_non_empty"}
	}
	if utf8.RuneCountInString(out) > maxRunes {
		return "", &fieldError{reason: "too_long"}
	}
	return out, nil
}

func isOverlayBidiControl(r rune) bool {
	switch r {
	case 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e,
		0x2066, 0x2067, 0x2068, 0x2069:
		return true
	default:
		return false
	}
}

func parseOverlayTTL(params map[string]json.RawMessage, path string) (int64, *fieldError) {
	raw, ok := params["ttlMs"]
	if !ok {
		return overlayDefaultTTLMs, nil
	}
	value, fe := parseJSONInt(raw, overlayMinTTLMs, overlayMaxTTLMs)
	if fe != nil {
		fe.field = joinFieldPath(path, "ttlMs")
		return 0, fe
	}
	return value, nil
}

func parseOverlayAnchorRPC(raw json.RawMessage, path string) (map[string]any, *fieldError) {
	anchor, fe := decodeClosedParams(raw, map[string]struct{}{
		"kind":         {},
		"snapshotId":   {},
		"elementIndex": {},
		"x":            {},
		"y":            {},
		"x2":           {},
		"y2":           {},
	}, path)
	if fe != nil {
		return nil, fe
	}
	kind, fe := requiredString(anchor, "kind", path)
	if fe != nil {
		return nil, fe
	}
	switch kind {
	case "element":
		for _, forbidden := range []string{"x", "y", "x2", "y2"} {
			if _, ok := anchor[forbidden]; ok {
				return nil, &fieldError{field: joinFieldPath(path, forbidden), reason: "unexpected_field"}
			}
		}
		snapshotID, fe := requiredString(anchor, "snapshotId", path)
		if fe != nil {
			return nil, fe
		}
		if snapshotID == "" || len(snapshotID) > overlayMaxSnapshotIDBytes || strings.IndexFunc(snapshotID, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
			return nil, &fieldError{field: joinFieldPath(path, "snapshotId"), reason: "invalid_value"}
		}
		rawIdx, ok := anchor["elementIndex"]
		if !ok {
			return nil, &fieldError{field: joinFieldPath(path, "elementIndex"), reason: "required"}
		}
		idx, fe := parseJSONInt(rawIdx, 0, overlayMaxElementIndex)
		if fe != nil {
			fe.field = joinFieldPath(path, "elementIndex")
			return nil, fe
		}
		return map[string]any{"kind": "element", "snapshotId": snapshotID, "elementIndex": idx}, nil
	case "windowPoint":
		for _, forbidden := range []string{"snapshotId", "elementIndex"} {
			if _, ok := anchor[forbidden]; ok {
				return nil, &fieldError{field: joinFieldPath(path, forbidden), reason: "unexpected_field"}
			}
		}
		rawX, okX := anchor["x"]
		rawY, okY := anchor["y"]
		if !okX {
			return nil, &fieldError{field: joinFieldPath(path, "x"), reason: "required"}
		}
		if !okY {
			return nil, &fieldError{field: joinFieldPath(path, "y"), reason: "required"}
		}
		x, fe := parseJSONInt(rawX, overlayCoordMin, overlayCoordMax)
		if fe != nil {
			fe.field = joinFieldPath(path, "x")
			return nil, fe
		}
		y, fe := parseJSONInt(rawY, overlayCoordMin, overlayCoordMax)
		if fe != nil {
			fe.field = joinFieldPath(path, "y")
			return nil, fe
		}
		out := map[string]any{"kind": "windowPoint", "x": x, "y": y}
		rawX2, okX2 := anchor["x2"]
		rawY2, okY2 := anchor["y2"]
		if okX2 != okY2 {
			missing := "y2"
			if okY2 {
				missing = "x2"
			}
			return nil, &fieldError{field: joinFieldPath(path, missing), reason: "required"}
		}
		if okX2 && okY2 {
			x2, fe := parseJSONInt(rawX2, overlayCoordMin, overlayCoordMax)
			if fe != nil {
				fe.field = joinFieldPath(path, "x2")
				return nil, fe
			}
			y2, fe := parseJSONInt(rawY2, overlayCoordMin, overlayCoordMax)
			if fe != nil {
				fe.field = joinFieldPath(path, "y2")
				return nil, fe
			}
			out["x2"] = x2
			out["y2"] = y2
		}
		return out, nil
	default:
		return nil, &fieldError{field: joinFieldPath(path, "kind"), reason: "unsupported_value"}
	}
}

func parseOverlayMessageRPC(raw json.RawMessage, path string) (map[string]any, *fieldError) {
	msg, fe := decodeClosedParams(raw, map[string]struct{}{
		"text":     {},
		"severity": {},
		"ttlMs":    {},
	}, path)
	if fe != nil {
		return nil, fe
	}
	textRaw, fe := requiredString(msg, "text", path)
	if fe != nil {
		return nil, fe
	}
	text, fe := overlaySanitizeText(textRaw, overlayMaxTextRunes)
	if fe != nil {
		fe.field = joinFieldPath(path, "text")
		return nil, fe
	}
	severity := "info"
	if rawSeverity, ok := msg["severity"]; ok {
		var value string
		if err := json.Unmarshal(rawSeverity, &value); err != nil {
			return nil, &fieldError{field: joinFieldPath(path, "severity"), reason: "must_be_string"}
		}
		if _, ok := overlaySeverities[value]; !ok {
			return nil, &fieldError{field: joinFieldPath(path, "severity"), reason: "unsupported_value"}
		}
		severity = value
	}
	ttl, fe := parseOverlayTTL(msg, path)
	if fe != nil {
		return nil, fe
	}
	return map[string]any{"text": text, "severity": severity, "ttlMs": ttl}, nil
}

func parseOverlayGraphicsRPC(raw json.RawMessage, path string) ([]any, *fieldError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] != '[' {
		return nil, &fieldError{field: path, reason: "must_be_array"}
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, &fieldError{field: path, reason: "must_be_array"}
	}
	if len(items) > overlayMaxGraphics {
		return nil, &fieldError{field: path, reason: "too_many"}
	}
	out := make([]any, 0, len(items))
	for i, itemRaw := range items {
		itemPath := fmt.Sprintf("%s[%d]", path, i)
		item, fe := decodeClosedParams(itemRaw, map[string]struct{}{
			"kind":   {},
			"anchor": {},
			"label":  {},
			"ttlMs":  {},
		}, itemPath)
		if fe != nil {
			return nil, fe
		}
		kind, fe := requiredString(item, "kind", itemPath)
		if fe != nil {
			return nil, fe
		}
		if _, ok := overlayGraphicKinds[kind]; !ok {
			return nil, &fieldError{field: joinFieldPath(itemPath, "kind"), reason: "unsupported_value"}
		}
		outItem := map[string]any{"kind": kind}
		if rawAnchor, ok := item["anchor"]; ok {
			if bytes.Equal(bytes.TrimSpace(rawAnchor), []byte("null")) {
				return nil, &fieldError{field: joinFieldPath(itemPath, "anchor"), reason: "must_be_object"}
			}
			anchor, fe := parseOverlayAnchorRPC(rawAnchor, joinFieldPath(itemPath, "anchor"))
			if fe != nil {
				return nil, fe
			}
			outItem["anchor"] = anchor
		}
		label := ""
		if rawLabel, ok := item["label"]; ok {
			var value string
			if err := json.Unmarshal(rawLabel, &value); err != nil {
				return nil, &fieldError{field: joinFieldPath(itemPath, "label"), reason: "must_be_string"}
			}
			cleaned, fe := overlaySanitizeText(value, overlayMaxLabelRunes)
			if fe != nil {
				fe.field = joinFieldPath(itemPath, "label")
				return nil, fe
			}
			label = cleaned
			outItem["label"] = label
		}
		if kind == "label" && label == "" {
			return nil, &fieldError{field: joinFieldPath(itemPath, "label"), reason: "required"}
		}
		ttl, fe := parseOverlayTTL(item, itemPath)
		if fe != nil {
			return nil, fe
		}
		outItem["ttlMs"] = ttl
		out = append(out, outItem)
	}
	return out, nil
}

// overlayFrameForwardable reports whether an observed element frame carries
// usable screen geometry within the bounds shared with the Electron overlay
// model. Zero-sized frames (elements without UIA geometry) are not forwarded.
func overlayFrameForwardable(r rtcore.Rect) bool {
	if r.Width <= 0 || r.Height <= 0 || r.Width > overlayFrameSizeMax || r.Height > overlayFrameSizeMax {
		return false
	}
	if r.X < -overlayFrameCoordAbsMax || r.X > overlayFrameCoordAbsMax {
		return false
	}
	if r.Y < -overlayFrameCoordAbsMax || r.Y > overlayFrameCoordAbsMax {
		return false
	}
	return true
}

// overlayElementFrame resolves an element anchor to the frame recorded in the
// current session snapshot. A stale/missing snapshot or an unknown element
// index yields no frame, so the renderer keeps its safe fallback position.
func (s *pipeServer) overlayElementFrame(snapshotID string, elementIndex int64) (rtcore.Rect, bool) {
	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt == nil {
		return rtcore.Rect{}, false
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	snap := rt.snapshot
	if rt.ended || snap == nil || snap.id != snapshotID || snap.sessionID != rt.sessionID || snap.epoch != rt.epoch {
		return rtcore.Rect{}, false
	}
	for _, el := range snap.elements {
		if int64(el.Index) == elementIndex {
			return el.Frame, true
		}
	}
	if snap.desktop != nil {
		for _, el := range snap.desktop.Elements {
			if int64(el.Index) == elementIndex {
				return el.Frame, true
			}
		}
	}
	return rtcore.Rect{}, false
}

// attachOverlayElementFrames adds the runtime-resolved element frame to
// already validated element anchors. It only ever enriches anchors produced by
// the closed request schema; client-supplied frames are rejected upstream.
func (s *pipeServer) attachOverlayElementFrames(graphics []any) {
	for _, raw := range graphics {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		anchor, ok := item["anchor"].(map[string]any)
		if !ok || anchor["kind"] != "element" {
			continue
		}
		snapshotID, _ := anchor["snapshotId"].(string)
		elementIndex, ok := anchor["elementIndex"].(int64)
		if !ok {
			continue
		}
		rect, ok := s.overlayElementFrame(snapshotID, elementIndex)
		if !ok || !overlayFrameForwardable(rect) {
			continue
		}
		anchor["frame"] = map[string]any{
			"x":      rect.X,
			"y":      rect.Y,
			"width":  rect.Width,
			"height": rect.Height,
		}
	}
}

func isOverlayMessageIDByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-'
}

func isOverlayIdempotencyKeyByte(b byte) bool {
	return isOverlayMessageIDByte(b) || b == ':'
}

func parseOverlayMessageIDRPC(params map[string]json.RawMessage) (string, bool, *fieldError) {
	raw, ok := params["id"]
	if !ok {
		return "", false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false, &fieldError{field: "params.id", reason: "must_be_string"}
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", false, &fieldError{field: "params.id", reason: "must_be_string"}
	}
	if value == "" {
		return "", false, &fieldError{field: "params.id", reason: "must_be_non_empty"}
	}
	if utf8.RuneCountInString(value) > overlayMessageMaxIDChars {
		return "", false, &fieldError{field: "params.id", reason: "too_long"}
	}
	for i := 0; i < len(value); i++ {
		if !isOverlayMessageIDByte(value[i]) {
			return "", false, &fieldError{field: "params.id", reason: "invalid_value"}
		}
	}
	if strings.HasPrefix(value, "ovl-") {
		return "", false, &fieldError{field: "params.id", reason: "invalid_value"}
	}
	return value, true, nil
}

func parseOverlayMessageIdempotencyKeyRPC(params map[string]json.RawMessage) (string, bool, *fieldError) {
	raw, ok := params["idempotencyKey"]
	if !ok {
		return "", false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false, &fieldError{field: "params.idempotencyKey", reason: "must_be_string"}
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", false, &fieldError{field: "params.idempotencyKey", reason: "must_be_string"}
	}
	if value == "" {
		return "", false, &fieldError{field: "params.idempotencyKey", reason: "must_be_non_empty"}
	}
	if utf8.RuneCountInString(value) > overlayMessageMaxIdempotencyKeyChars {
		return "", false, &fieldError{field: "params.idempotencyKey", reason: "too_long"}
	}
	for i := 0; i < len(value); i++ {
		if !isOverlayIdempotencyKeyByte(value[i]) {
			return "", false, &fieldError{field: "params.idempotencyKey", reason: "invalid_value"}
		}
	}
	return value, true, nil
}

func cloneOverlayGraphicsForSend(graphics []any) []any {
	out := make([]any, len(graphics))
	for i, item := range graphics {
		if object, ok := item.(map[string]any); ok {
			out[i] = cloneAnyMap(object)
		} else {
			out[i] = item
		}
	}
	return out
}

// overlayMessageRequestDigest hashes the normalized semantic request without
// idempotencyKey and before runtime element frames are attached.
func overlayMessageRequestDigest(hasID bool, id string, hasRevision bool, revision int64, hasMessage bool, message map[string]any, hasGraphics bool, graphics []any) (string, error) {
	params := map[string]any{"version": overlayShowSchemaVersion}
	if hasID {
		params["id"] = id
	}
	if hasRevision {
		params["revision"] = revision
	}
	if hasMessage {
		params["message"] = message
	}
	if hasGraphics {
		params["graphics"] = graphics
	}
	return computeCommandDigest("overlay.show", params)
}

// overlayMessageRevisionDigest hashes the effective semantic payload
// (effective id+revision and normalized message/graphics before frames).
func overlayMessageRevisionDigest(id string, revision int64, hasMessage bool, message map[string]any, hasGraphics bool, graphics []any) (string, error) {
	params := map[string]any{
		"version":  overlayShowSchemaVersion,
		"id":       id,
		"revision": revision,
	}
	if hasMessage {
		params["message"] = message
	}
	if hasGraphics {
		params["graphics"] = graphics
	}
	return computeCommandDigest("overlay.show", params)
}

// handleOverlayShow accepts the additive v0.2 overlay.show request, validates
// it against a strict closed schema and forwards a sanitized message to
// connected UI clients as the "ui.overlayMessage" notification. clear=true
// clears any currently displayed model overlay message. Additive v0.2
// id/revision/idempotencyKey fields are tracked per turn/session.
func (s *pipeServer) handleOverlayShow(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version":        {},
		"clear":          {},
		"message":        {},
		"graphics":       {},
		"id":             {},
		"revision":       {},
		"idempotencyKey": {},
	}, "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	rawVersion, ok := params["version"]
	if !ok {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.version", "required"))
		return
	}
	version, fe := parseJSONInt(rawVersion, 0, 1<<30)
	if fe != nil {
		fe.field = "params.version"
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	if version != overlayShowSchemaVersion {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.version", "unsupported_value"))
		return
	}
	clear := false
	if _, ok := params["clear"]; ok {
		value, cfe := decodeOptionalBool(params, "clear", "params")
		if cfe != nil {
			_ = peer.sendError(frame.ID, newFieldError(cfe))
			return
		}
		if value != nil && *value {
			clear = true
		}
	}
	if clear {
		if _, hasMsg := params["message"]; hasMsg {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.message", "unexpected_field"))
			return
		}
		if _, hasGraphics := params["graphics"]; hasGraphics {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.graphics", "unexpected_field"))
			return
		}
		for _, key := range []string{"id", "revision", "idempotencyKey"} {
			if _, has := params[key]; has {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params."+key, "unexpected_field"))
				return
			}
		}
		seq := overlayRPCSeq.Add(1)
		out := map[string]any{
			"version": overlayShowSchemaVersion,
			"seq":     seq,
			"sender":  "model",
			"sentAt":  time.Now().UTC().Format(time.RFC3339Nano),
			"clear":   true,
		}
		delivered := s.sendUIToUIs("ui.overlayMessage", out)
		_ = peer.sendResult(frame.ID, map[string]any{
			"ok":        true,
			"delivered": int64(delivered),
			"version":   overlayShowSchemaVersion,
		})
		return
	}

	clientID, hasID, fe := parseOverlayMessageIDRPC(params)
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	var explicitRevision int64
	hasRevision := false
	if rawRevision, ok := params["revision"]; ok {
		rev, rfe := parseJSONInt(rawRevision, overlayMessageMinRevision, overlayMessageMaxRevision)
		if rfe != nil {
			rfe.field = "params.revision"
			_ = peer.sendError(frame.ID, newFieldError(rfe))
			return
		}
		if !hasID {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.revision", "requires_id"))
			return
		}
		explicitRevision = rev
		hasRevision = true
	}
	idempotencyKey, hasIdempotencyKey, fe := parseOverlayMessageIdempotencyKeyRPC(params)
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}

	hasBody := false
	hasMessage := false
	var message map[string]any
	if rawMessage, ok := params["message"]; ok {
		if bytes.Equal(bytes.TrimSpace(rawMessage), []byte("null")) {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.message", "must_be_object"))
			return
		}
		parsed, mfe := parseOverlayMessageRPC(rawMessage, "params.message")
		if mfe != nil {
			_ = peer.sendError(frame.ID, newFieldError(mfe))
			return
		}
		message = parsed
		hasMessage = true
		hasBody = true
	}
	hasGraphics := false
	var graphics []any
	if rawGraphics, ok := params["graphics"]; ok {
		parsed, gfe := parseOverlayGraphicsRPC(rawGraphics, "params.graphics")
		if gfe != nil {
			_ = peer.sendError(frame.ID, newFieldError(gfe))
			return
		}
		if len(parsed) == 0 {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.graphics", "must_be_non_empty"))
			return
		}
		graphics = parsed
		hasGraphics = true
		hasBody = true
	}
	if !hasBody {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params", "requires_message_or_graphics"))
		return
	}

	var requestDigest string
	if hasIdempotencyKey {
		digest, err := overlayMessageRequestDigest(hasID, clientID, hasRevision, explicitRevision, hasMessage, message, hasGraphics, graphics)
		if err != nil {
			_ = peer.sendError(frame.ID, newInternalError("Internal error"))
			return
		}
		requestDigest = digest
	}

	s.mu.Lock()
	rt := s.rt
	// Snapshot UI connections before taking the overlay message state lock so
	// lock order is always server.mu -> state.mu, never state.mu -> server.mu.
	// Sending through sendUIToUIList uses only each pipeConn.writeMu.
	uiConns := s.uiConnsSnapshotLocked()
	s.mu.Unlock()
	if rt == nil || rt.overlayMsg == nil {
		_ = peer.sendError(frame.ID, newSimpleDomainError("session/invalid_state", "No active session"))
		return
	}
	state := rt.overlayMsg
	// Resolve frames on a send-only copy so canonical digests are computed
	// from the normalized content before frames are attached, and so the
	// session lock is never acquired while holding the overlay message lock.
	var sendGraphics []any
	if hasGraphics {
		sendGraphics = cloneOverlayGraphicsForSend(graphics)
		s.attachOverlayElementFrames(sendGraphics)
	}
	state.mu.Lock()
	defer state.mu.Unlock()

	now := state.currentTimeLocked()
	if hasIdempotencyKey {
		if entry := state.lookupIdempotencyLocked(idempotencyKey, now); entry != nil {
			if entry.digest != requestDigest {
				_ = peer.sendError(frame.ID, newDomainError("overlay/idempotency_conflict", "Overlay message idempotency key conflict", nil))
				return
			}
			replay := cloneResultMap(entry.result)
			replay["duplicate"] = true
			_ = peer.sendResult(frame.ID, replay)
			return
		}
	}

	effectiveRevision := int64(0)
	if hasID {
		existing := state.revisions[clientID]
		if existing == nil {
			if hasRevision && explicitRevision != overlayMessageMinRevision {
				_ = peer.sendError(frame.ID, newDomainError("overlay/revision_conflict", "Overlay message revision conflict", map[string]any{"currentRevision": int64(0)}))
				return
			}
			effectiveRevision = overlayMessageMinRevision
		} else {
			current := existing.revision
			switch {
			case !hasRevision:
				if current >= overlayMessageMaxRevision {
					_ = peer.sendError(frame.ID, newDomainError("overlay/revision_conflict", "Overlay message revision conflict", map[string]any{"currentRevision": current}))
					return
				}
				effectiveRevision = current + 1
			case explicitRevision == current+1:
				effectiveRevision = explicitRevision
			case explicitRevision == current:
				digest, err := overlayMessageRevisionDigest(clientID, current, hasMessage, message, hasGraphics, graphics)
				if err != nil {
					_ = peer.sendError(frame.ID, newInternalError("Internal error"))
					return
				}
				if digest != existing.digest {
					_ = peer.sendError(frame.ID, newDomainError("overlay/revision_conflict", "Overlay message revision conflict", map[string]any{"currentRevision": current}))
					return
				}
				_ = peer.sendResult(frame.ID, map[string]any{
					"ok":        true,
					"delivered": existing.delivered,
					"version":   overlayShowSchemaVersion,
					"id":        clientID,
					"revision":  current,
					"duplicate": true,
				})
				return
			default:
				_ = peer.sendError(frame.ID, newDomainError("overlay/revision_conflict", "Overlay message revision conflict", map[string]any{"currentRevision": current}))
				return
			}
		}
	}

	var revisionDigest string
	if hasID {
		digest, err := overlayMessageRevisionDigest(clientID, effectiveRevision, hasMessage, message, hasGraphics, graphics)
		if err != nil {
			_ = peer.sendError(frame.ID, newInternalError("Internal error"))
			return
		}
		revisionDigest = digest
	}

	seq := overlayRPCSeq.Add(1)
	effectiveID := clientID
	if !hasID {
		effectiveID = fmt.Sprintf("ovl-%d", seq)
	}
	out := map[string]any{
		"version": overlayShowSchemaVersion,
		"seq":     seq,
		"sender":  "model",
		"sentAt":  time.Now().UTC().Format(time.RFC3339Nano),
		"id":      effectiveID,
	}
	if hasMessage {
		out["message"] = message
	}
	if hasGraphics {
		out["graphics"] = sendGraphics
	}
	if hasID {
		out["revision"] = effectiveRevision
	}

	delivered := sendUIToUIList(uiConns, "ui.overlayMessage", out)
	result := map[string]any{
		"ok":        true,
		"delivered": int64(delivered),
		"version":   overlayShowSchemaVersion,
		"id":        effectiveID,
	}
	if hasID {
		result["revision"] = effectiveRevision
	}
	if delivered > 0 {
		if hasID {
			state.setRevisionLocked(clientID, &rtOverlayRevisionEntry{
				revision:  effectiveRevision,
				digest:    revisionDigest,
				delivered: int64(delivered),
			})
		}
		if hasIdempotencyKey {
			state.storeIdempotencyLocked(idempotencyKey, &rtOverlayIdempotencyEntry{
				digest:    requestDigest,
				result:    cloneResultMap(result),
				expiresAt: state.currentTimeLocked().Add(overlayMessageIdempotencyTTL),
			})
		}
	}
	_ = peer.sendResult(frame.ID, result)
}

// handleUIOverlayReplyRequest handles the additive UI-role ui.overlayReply RPC.
// It validates a bounded quick reply or short text message, verifies the
// active v0.2 session, and forwards the reply to the controller host as the
// "notifications/user_reply" notification. It never approves consent or
// protected actions.
func (s *pipeServer) handleUIOverlayReplyRequest(pc *pipeConn, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version":    {},
		"kind":       {},
		"quickReply": {},
		"text":       {},
	}, "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	rawVersion, ok := params["version"]
	if !ok {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.version", "required"))
		return
	}
	version, fe := parseJSONInt(rawVersion, 0, 1<<30)
	if fe != nil {
		fe.field = "params.version"
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if version != overlayShowSchemaVersion {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.version", "unsupported_value"))
		return
	}
	kind, fe := requiredString(params, "kind", "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	data := map[string]any{
		"version": overlayShowSchemaVersion,
		"source":  "overlay",
	}
	switch kind {
	case "quick":
		if _, hasText := params["text"]; hasText {
			_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.text", "unexpected_field"))
			return
		}
		quick, fe := requiredString(params, "quickReply", "params")
		if fe != nil {
			_ = pc.writeRTError(frame.ID, newFieldError(fe))
			return
		}
		if _, ok := overlayQuickReplies[quick]; !ok {
			_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.quickReply", "unsupported_value"))
			return
		}
		data["kind"] = "quick"
		data["quickReply"] = quick
	case "text":
		if _, hasQuick := params["quickReply"]; hasQuick {
			_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.quickReply", "unexpected_field"))
			return
		}
		rawText, fe := requiredString(params, "text", "params")
		if fe != nil {
			_ = pc.writeRTError(frame.ID, newFieldError(fe))
			return
		}
		text, fe := overlaySanitizeText(rawText, 500)
		if fe != nil {
			fe.field = "params.text"
			_ = pc.writeRTError(frame.ID, newFieldError(fe))
			return
		}
		data["kind"] = "text"
		data["text"] = text
	default:
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.kind", "unsupported_value"))
		return
	}

	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt == nil {
		_ = pc.writeRTError(frame.ID, newSimpleDomainError("session/invalid_state", "No active session"))
		return
	}
	rt.mu.Lock()
	ended := rt.ended
	specVersion := rt.specVersion
	peer := rt.peer
	rt.mu.Unlock()
	if ended {
		_ = pc.writeRTError(frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if specVersion != rtproto.SpecVersionV2 {
		_ = pc.writeRTError(frame.ID, newSimpleDomainError("protocol/unsupported_method", "Method not supported"))
		return
	}
	seq := overlayRPCSeq.Add(1)
	data["seq"] = seq
	data["at"] = time.Now().UTC().Format(time.RFC3339Nano)
	if peer == nil {
		_ = pc.writeRTError(frame.ID, newInternalError("No controller connected"))
		return
	}
	if err := peer.sendNotification("notifications/user_reply", data); err != nil {
		_ = pc.writeRTError(frame.ID, newInternalError("Failed to forward user reply"))
		return
	}
	_ = pc.writeRTResult(frame.ID, map[string]any{
		"ok":        true,
		"version":   overlayShowSchemaVersion,
		"forwarded": true,
		"seq":       seq,
	})
}
