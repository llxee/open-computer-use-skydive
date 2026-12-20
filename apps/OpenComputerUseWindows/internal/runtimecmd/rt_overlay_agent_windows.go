//go:build windows

package runtimecmd

import (
	"encoding/json"
	"fmt"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

// Pinned v0 overlay agent surface: the runtime is a pure producer/forwarder.
// The renderer lives in the reference host (Electron); this file validates the
// closed request schemas, keeps per-session sequence/visibility bookkeeping and
// forwards notifications to every connected UI role.
const (
	overlayAgentSchemaVersion = 1

	agentCursorCoordAbsMax       = 100000
	agentCursorMinDurationMs     = 0
	agentCursorMaxDurationMs     = rtproto.MaxAgentCursorDurationMs
	agentCursorDefaultDurationMs = rtproto.DefaultAgentCursorDurationMs
)

// requireOverlayAgentVersion validates the mandatory pinned schema version.
func requireOverlayAgentVersion(params map[string]json.RawMessage) *fieldError {
	rawVersion, ok := params["version"]
	if !ok {
		return &fieldError{field: "params.version", reason: "required"}
	}
	version, fe := parseJSONInt(rawVersion, 0, 1<<30)
	if fe != nil {
		fe.field = "params.version"
		return fe
	}
	if version != overlayAgentSchemaVersion {
		return &fieldError{field: "params.version", reason: "unsupported_value"}
	}
	return nil
}

// activeRTSessionForRequest returns the session bound to peer after checking
// it is still active, or nil after sending the standard error.
func (s *pipeServer) activeRTSessionForRequest(peer rtPeer, id json.RawMessage) *rtSession {
	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt == nil || rt.peer != peer {
		_ = peer.sendError(id, newReasonError("session/invalid_state", "No active session", "no_active_session"))
		return nil
	}
	rt.mu.Lock()
	ended := rt.ended
	rt.mu.Unlock()
	if ended {
		_ = peer.sendError(id, newSimpleDomainError("session/ended", "Session has ended"))
		return nil
	}
	return rt
}

// handleAgentCursorMove accepts cursor.move and forwards ui.agentCursor. The
// cursor stays visible until cursor.stop, turn end or session end.
func (s *pipeServer) handleAgentCursorMove(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version":    {},
		"x":          {},
		"y":          {},
		"durationMs": {},
	}, "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	if fe := requireOverlayAgentVersion(params); fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	rawX, ok := params["x"]
	if !ok {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.x", "required"))
		return
	}
	x, fe := parseJSONInt(rawX, -agentCursorCoordAbsMax, agentCursorCoordAbsMax)
	if fe != nil {
		fe.field = "params.x"
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	rawY, ok := params["y"]
	if !ok {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.y", "required"))
		return
	}
	y, fe := parseJSONInt(rawY, -agentCursorCoordAbsMax, agentCursorCoordAbsMax)
	if fe != nil {
		fe.field = "params.y"
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	durationMs := int64(agentCursorDefaultDurationMs)
	if rawDuration, ok := params["durationMs"]; ok {
		durationMs, fe = parseJSONInt(rawDuration, agentCursorMinDurationMs, agentCursorMaxDurationMs)
		if fe != nil {
			fe.field = "params.durationMs"
			_ = peer.sendError(frame.ID, newFieldError(fe))
			return
		}
	}

	rt := s.activeRTSessionForRequest(peer, frame.ID)
	if rt == nil {
		return
	}
	rt.mu.Lock()
	v2, err := rt.ensureV2Locked()
	if err != nil {
		rt.mu.Unlock()
		_ = peer.sendError(frame.ID, newInternalError("Internal error"))
		return
	}
	v2.agentCursorSeq++
	seq := v2.agentCursorSeq
	v2.agentCursorShown = true
	rt.mu.Unlock()

	state := "visible"
	if durationMs > 0 {
		state = "moving"
	}
	moveID := seq
	out := map[string]any{
		"version":    overlayAgentSchemaVersion,
		"seq":        seq,
		"visible":    true,
		"state":      state,
		"x":          x,
		"y":          y,
		"durationMs": durationMs,
		"moveId":     moveID,
	}
	delivered := s.sendUIToUIs("ui.agentCursor", out)
	_ = peer.sendResult(frame.ID, map[string]any{
		"ok":        true,
		"version":   overlayAgentSchemaVersion,
		"moveId":    moveID,
		"x":         x,
		"y":         y,
		"delivered": int64(delivered),
	})
}

// handleAgentCursorStop accepts cursor.stop and forwards the hidden cursor
// notification. It is idempotent: stopping an already hidden cursor is a
// harmless no-op that still acknowledges.
func (s *pipeServer) handleAgentCursorStop(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version": {},
	}, "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	if fe := requireOverlayAgentVersion(params); fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	rt := s.activeRTSessionForRequest(peer, frame.ID)
	if rt == nil {
		return
	}
	rt.mu.Lock()
	v2, err := rt.ensureV2Locked()
	if err != nil {
		rt.mu.Unlock()
		_ = peer.sendError(frame.ID, newInternalError("Internal error"))
		return
	}
	v2.agentCursorSeq++
	seq := v2.agentCursorSeq
	v2.agentCursorShown = false
	rt.mu.Unlock()

	out := map[string]any{
		"version":    overlayAgentSchemaVersion,
		"seq":        seq,
		"visible":    false,
		"state":      "hidden",
		"x":          int64(0),
		"y":          int64(0),
		"durationMs": int64(0),
		"moveId":     int64(0),
	}
	delivered := s.sendUIToUIs("ui.agentCursor", out)
	_ = peer.sendResult(frame.ID, map[string]any{
		"ok":        true,
		"version":   overlayAgentSchemaVersion,
		"delivered": int64(delivered),
	})
}

// handleOverlayAnnotate accepts overlay.annotate, reuses the overlay.show
// graphics schema/limits, and forwards ui.overlayAnnotation. v0 accepts only
// absolute anchors: element anchors are rejected because resolving them would
// require the full observation-bound document service. ("screen" is not part
// of the shared closed anchor schema, so it is rejected exactly like
// overlay.show rejects it.) Annotations persist until cleared or session end.
func (s *pipeServer) handleOverlayAnnotate(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version":  {},
		"graphics": {},
		"clear":    {},
	}, "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	if fe := requireOverlayAgentVersion(params); fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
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
	var graphics []any
	if rawGraphics, ok := params["graphics"]; ok {
		graphics, fe = parseOverlayGraphicsRPC(rawGraphics, "params.graphics")
		if fe != nil {
			_ = peer.sendError(frame.ID, newFieldError(fe))
			return
		}
		for i, item := range graphics {
			m, _ := item.(map[string]any)
			anchor, _ := m["anchor"].(map[string]any)
			if anchor != nil && anchor["kind"] == "element" {
				field := fmt.Sprintf("params.graphics[%d].anchor.kind", i)
				_ = peer.sendError(frame.ID, newProtocolInvalidParams(field, "unsupported_value"))
				return
			}
		}
	}
	if clear {
		if len(graphics) > 0 {
			_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.graphics", "must_be_empty"))
			return
		}
	} else if len(graphics) == 0 {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.graphics", "must_be_non_empty"))
		return
	}

	rt := s.activeRTSessionForRequest(peer, frame.ID)
	if rt == nil {
		return
	}
	rt.mu.Lock()
	v2, err := rt.ensureV2Locked()
	if err != nil {
		rt.mu.Unlock()
		_ = peer.sendError(frame.ID, newInternalError("Internal error"))
		return
	}
	v2.annotationSeq++
	seq := v2.annotationSeq
	v2.annotationShown = !clear
	rt.mu.Unlock()

	if graphics == nil {
		graphics = []any{}
	}
	out := map[string]any{
		"version":  overlayAgentSchemaVersion,
		"seq":      seq,
		"clear":    clear,
		"graphics": graphics,
	}
	delivered := s.sendUIToUIs("ui.overlayAnnotation", out)
	_ = peer.sendResult(frame.ID, map[string]any{
		"ok":        true,
		"version":   overlayAgentSchemaVersion,
		"seq":       seq,
		"delivered": int64(delivered),
	})
}

// handleUIStopRequest handles the UI-role ui.stop request. It stops active
// media through the same internal path as controller media.stop (cancelling
// any in-flight start/consent, never approving it), is idempotent when
// repeated, and requires an active v0.2 session like ui.overlayReply.
func (s *pipeServer) handleUIStopRequest(pc *pipeConn, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version": {},
	}, "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if fe := requireOverlayAgentVersion(params); fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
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
	if rt.ended {
		rt.mu.Unlock()
		_ = pc.writeRTError(frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if rt.specVersion != rtproto.SpecVersionV2 {
		rt.mu.Unlock()
		_ = pc.writeRTError(frame.ID, newSimpleDomainError("protocol/unsupported_method", "Method not supported"))
		return
	}
	changed, helper, chrome := rt.stopMediaLocked()
	if changed {
		rt.bumpStateLocked()
	}
	rt.mu.Unlock()

	rt.stopHelper(helper)
	rt.sendStopChrome(chrome)
	_ = pc.writeRTResult(frame.ID, map[string]any{
		"ok":      true,
		"version": overlayAgentSchemaVersion,
	})
}

// stopChromeNotificationLocked records a stop-pill visibility transition and
// returns the ui.chrome payload to send (nil when nothing changed or when the
// session did not negotiate v0.2). Caller holds s.mu.
func (s *rtSession) stopChromeNotificationLocked(visible bool) map[string]any {
	if s.stopChromeVisible == visible {
		return nil
	}
	s.stopChromeVisible = visible
	if s.specVersion != rtproto.SpecVersionV2 || s.server == nil {
		return nil
	}
	return map[string]any{
		"version": overlayAgentSchemaVersion,
		"stop":    map[string]any{"visible": visible},
	}
}

// sendStopChrome forwards a prepared ui.chrome notification best-effort.
func (s *rtSession) sendStopChrome(payload map[string]any) {
	if payload == nil || s.server == nil {
		return
	}
	s.server.sendUIToUIs("ui.chrome", payload)
}

// resetAgentOverlayLocked hides the cursor and clears annotations at a
// lifecycle boundary (turn end, session stop, session cleanup). It returns the
// notifications that must be sent after s.mu is released. Caller holds s.mu.
func (s *rtSession) resetAgentOverlayLocked() (cursorOut, annotationOut map[string]any) {
	if s.v2 == nil {
		return nil, nil
	}
	if s.v2.agentCursorShown {
		s.v2.agentCursorSeq++
		cursorOut = map[string]any{
			"version":    overlayAgentSchemaVersion,
			"seq":        s.v2.agentCursorSeq,
			"visible":    false,
			"state":      "hidden",
			"x":          int64(0),
			"y":          int64(0),
			"durationMs": int64(0),
			"moveId":     int64(0),
		}
		s.v2.agentCursorShown = false
	}
	if s.v2.annotationShown {
		s.v2.annotationSeq++
		annotationOut = map[string]any{
			"version":  overlayAgentSchemaVersion,
			"seq":      s.v2.annotationSeq,
			"clear":    true,
			"graphics": []any{},
		}
		s.v2.annotationShown = false
	}
	return cursorOut, annotationOut
}

// sendAgentOverlayNotifications forwards cleanup notifications best-effort.
func (s *rtSession) sendAgentOverlayNotifications(cursorOut, annotationOut map[string]any) {
	if s.server == nil {
		return
	}
	if cursorOut != nil {
		s.server.sendUIToUIs("ui.agentCursor", cursorOut)
	}
	if annotationOut != nil {
		s.server.sendUIToUIs("ui.overlayAnnotation", annotationOut)
	}
}
