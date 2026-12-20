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

// handleOverlayShow accepts the additive v0.2 overlay.show request, validates
// it against a strict closed schema and forwards a sanitized message to
// connected UI clients as the "ui.overlayMessage" notification. clear=true
// clears any currently displayed model overlay message.
func (s *pipeServer) handleOverlayShow(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version":  {},
		"clear":    {},
		"message":  {},
		"graphics": {},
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
	seq := overlayRPCSeq.Add(1)
	out := map[string]any{
		"version": overlayShowSchemaVersion,
		"seq":     seq,
		"sender":  "model",
		"sentAt":  time.Now().UTC().Format(time.RFC3339Nano),
	}
	clear := false
	if rawClear, ok := params["clear"]; ok {
		value, cfe := decodeOptionalBool(params, "clear", "params")
		if cfe != nil {
			_ = peer.sendError(frame.ID, newFieldError(cfe))
			return
		}
		if value != nil && *value {
			clear = true
		}
		_ = rawClear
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
		out["clear"] = true
	} else {
		hasBody := false
		if rawMessage, ok := params["message"]; ok {
			if bytes.Equal(bytes.TrimSpace(rawMessage), []byte("null")) {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.message", "must_be_object"))
				return
			}
			message, mfe := parseOverlayMessageRPC(rawMessage, "params.message")
			if mfe != nil {
				_ = peer.sendError(frame.ID, newFieldError(mfe))
				return
			}
			out["message"] = message
			hasBody = true
		}
		if rawGraphics, ok := params["graphics"]; ok {
			graphics, gfe := parseOverlayGraphicsRPC(rawGraphics, "params.graphics")
			if gfe != nil {
				_ = peer.sendError(frame.ID, newFieldError(gfe))
				return
			}
			if len(graphics) == 0 {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.graphics", "must_be_non_empty"))
				return
			}
			s.attachOverlayElementFrames(graphics)
			out["graphics"] = graphics
			hasBody = true
		}
		if !hasBody {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params", "requires_message_or_graphics"))
			return
		}
		out["id"] = fmt.Sprintf("ovl-%d", seq)
	}

	delivered := s.sendUIToUIs("ui.overlayMessage", out)
	result := map[string]any{
		"ok":        true,
		"delivered": int64(delivered),
		"version":   overlayShowSchemaVersion,
	}
	if id, ok := out["id"].(string); ok {
		result["id"] = id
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
