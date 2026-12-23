//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/json"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
	"time"
)

func ownerForPeer(peer rtPeer) *pipeConn {
	if pp, ok := peer.(pipePeer); ok && pp.pc != nil {
		return pp.pc
	}
	return nil
}

func connectionIDForPeer(peer rtPeer) string {
	if dp, ok := peer.(*dcPeer); ok && dp != nil && dp.c != nil {
		return dp.c.connectionID
	}
	return ""
}

func (pc *pipeConn) writeRTResult(id json.RawMessage, result any) error {
	encoded, err := encodeRTResultResponse(id, result, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return pc.writeFrame(encoded)
}

func (pc *pipeConn) writeRTError(id json.RawMessage, rtErr *rtError) error {
	encoded, err := encodeRTErrorResponse(id, rtErr, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return pc.writeFrame(encoded)
}

// handleOCUControlRequest dispatches one request on ocu.control (or the
// controller pipe compatibility surface) through the shared v0.1 state
// machine. It never closes the transport itself.
func (s *pipeServer) handleOCUControlRequest(peer rtPeer, hs *rtHandshake, frame WireFrame) bool {
	switch frame.Method {
	case "initialize":
		s.handleInitializeRequest(peer, hs, frame)
		return false
	case "ping":
		if fe := parseEmptyParams(frame.Params); fe != nil {
			_ = peer.sendError(frame.ID, newFieldError(fe))
			return false
		}
		_ = peer.sendResult(frame.ID, map[string]any{})
		return false
	case "tools/list", "tools/call":
		_ = peer.sendError(frame.ID, newSimpleDomainError("protocol/unsupported_method", "Tools are not available on the realtime channel"))
		return false
	}

	if !hs.profileNegotiated {
		_ = peer.sendError(frame.ID, newSimpleDomainError("protocol/not_initialized", "Realtime profile is not initialized"))
		return false
	}

	switch frame.Method {
	case "session.start":
		s.handleSessionStart(peer, frame, hs.negotiatedSpecVersion(), hs.nativeInput)
		return false
	case "session.state", "session.stop",
		"media.start", "media.stop", "media.state",
		"observe",
		"actions.append", "actions.finish", "actions.cancel",
		"control.pause", "control.stop":
		// v0.2 extension methods are only negotiable under profile specVersion 0.2.
	case "media.configure", "images.pull", "images.chunk", "overlay.status", "overlay.show",
		"cursor.move", "cursor.stop", "overlay.annotate":
		if hs.negotiatedSpecVersion() != rtproto.SpecVersionV2 {
			_ = peer.sendError(frame.ID, newSimpleDomainError("protocol/unsupported_method", "Method not supported"))
			return false
		}
	default:
		_ = peer.sendError(frame.ID, newSimpleDomainError("protocol/unsupported_method", "Method not supported"))
		return false
	}

	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt == nil || rt.peer != peer {
		if frame.Method == "session.stop" && rt != nil && rt.peer == peer {
			rt.handleSessionStop(peer, frame)
			return false
		}
		_ = peer.sendError(frame.ID, newReasonError("session/invalid_state", "No active session", "no_active_session"))
		return false
	}
	if rt.ended {
		if frame.Method == "session.stop" {
			rt.handleSessionStop(peer, frame)
			return false
		}
		_ = peer.sendError(frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return false
	}

	switch frame.Method {
	case "media.configure":
		rt.handleMediaConfigure(peer, frame)
	case "images.pull":
		rt.handleImagesPull(peer, frame)
	case "images.chunk":
		rt.handleImagesChunk(peer, frame)
	case "overlay.status":
		s.handleOverlayStatus(peer, frame)
	case "overlay.show":
		s.handleOverlayShow(peer, frame)
	case "cursor.move":
		s.handleAgentCursorMove(peer, frame)
	case "cursor.stop":
		s.handleAgentCursorStop(peer, frame)
	case "overlay.annotate":
		s.handleOverlayAnnotate(peer, frame)
	case "session.state":
		rt.handleSessionState(peer, frame)
	case "session.stop":
		rt.handleSessionStop(peer, frame)
	case "media.start":
		rt.handleMediaStart(peer, frame)
	case "media.stop":
		rt.handleMediaStop(peer, frame)
	case "media.state":
		rt.handleMediaState(peer, frame)
	case "observe":
		rt.handleObserve(peer, frame)
	case "actions.append":
		rt.handleActionsAppend(peer, frame)
	case "actions.finish":
		rt.handleActionsFinish(peer, frame)
	case "actions.cancel":
		rt.handleActionsCancel(peer, frame)
	case "control.pause":
		rt.handleControl(peer, frame, "control.pause", "host_requested")
	case "control.stop":
		rt.handleControl(peer, frame, "control.stop", "stop")
	}
	return false
}

func (s *pipeServer) handleInitializeRequest(peer rtPeer, hs *rtHandshake, frame WireFrame) {
	if hs.initialized {
		reason := "already_initialized"
		s.mu.Lock()
		rt := s.rt
		s.mu.Unlock()
		if rt != nil && rt.peer == peer {
			reason = "session_active"
		}
		_ = peer.sendError(frame.ID, newReasonError("session/invalid_state", "Connection is already initialized", reason))
		return
	}
	specVersion, negotiated, errInfo := decodeInitializeParams(frame.Params)
	if errInfo != nil {
		_ = peer.sendError(frame.ID, &rtError{
			OcuCode:   errInfo.ocuCode,
			Message:   errInfo.message,
			Retryable: errInfo.retryable,
			Details:   errInfo.details,
		})
		return
	}
	hs.initialized = true
	hs.profileNegotiated = negotiated
	hs.negotiatedVersion = specVersion
	var caps map[string]any
	if negotiated {
		caps = s.runtimeCapabilitiesForVersion(specVersion)
	}
	result := initializeResponse(s.version, negotiated, caps)
	if negotiated && specVersion == rtproto.SpecVersionV2 && requestsNativeInput(frame.Params) {
		hs.nativeInput = true
		result["capabilities"].(map[string]any)["experimental"].(map[string]any)[rtproto.NativeInputProfile] = true
	}
	_ = peer.sendResult(frame.ID, result)
}

func requestsNativeInput(raw json.RawMessage) bool {
	var p struct {
		Capabilities struct {
			Experimental map[string]json.RawMessage `json:"experimental"`
		} `json:"capabilities"`
	}
	return json.Unmarshal(raw, &p) == nil && string(p.Capabilities.Experimental[rtproto.NativeInputProfile]) == "true"
}

func (s *pipeServer) handleSessionStart(peer rtPeer, frame WireFrame, specVersion string, nativeInput bool) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"commandId": {},
	}, "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	commandID, fe := parseCommandID(params)
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	digest, err := computeCommandDigest("session.start", map[string]any{})
	if err != nil {
		_ = peer.sendError(frame.ID, newInternalError("Internal error"))
		return
	}

	s.mu.Lock()
	existing := s.rt
	if existing != nil {
		s.mu.Unlock()
		existing.mu.Lock()
		if existing.ended {
			existing.mu.Unlock()
			_ = peer.sendError(frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
			return
		}
		if existing.peer != peer {
			existing.mu.Unlock()
			_ = peer.sendError(frame.ID, newSimpleDomainError("session/already_active", "Session is already active"))
			return
		}
		if entry := existing.commands[commandID]; entry != nil {
			if entry.method != "session.start" || entry.digest != digest {
				existing.mu.Unlock()
				_ = peer.sendError(frame.ID, newSimpleDomainError("session/command_conflict", "commandId was reused with different params"))
				return
			}
			if entry.inFlight {
				existing.mu.Unlock()
				_ = peer.sendError(frame.ID, newRetryableDomainError("session/command_in_flight", "Command is still in flight", nil))
				return
			}
			result := cloneResultMap(entry.result)
			existing.mu.Unlock()
			_ = peer.sendResult(frame.ID, result)
			return
		}
		existing.mu.Unlock()
		_ = peer.sendError(frame.ID, newSimpleDomainError("session/already_active", "Session is already active"))
		return
	}
	s.mu.Unlock()
	caps := s.runtimeCapabilitiesForVersion(specVersion)
	s.mu.Lock()
	if s.rt != nil {
		s.mu.Unlock()
		_ = peer.sendError(frame.ID, newSimpleDomainError("session/already_active", "Session is already active"))
		return
	}
	sessionID, err := newSessionID()
	if err != nil {
		s.mu.Unlock()
		_ = peer.sendError(frame.ID, newInternalError("Internal error"))
		return
	}
	s.nextEpoch++
	epoch := s.nextEpoch
	result := map[string]any{
		"sessionId":       sessionID,
		"epoch":           epoch,
		"sessionRevision": int64(1),
		"phase":           "attached",
		"capabilities":    caps,
	}
	rt := newRTSession(s, sessionID, epoch, specVersion, peer, ownerForPeer(peer), connectionIDForPeer(peer), result)
	rt.nativeInput = nativeInput
	rt.startCommandID = commandID
	rt.startDigest = digest
	rt.commands[commandID] = &rtCommandEntry{method: "session.start", digest: digest, result: result}
	s.rt = rt
	s.mu.Unlock()
	rt.start()
	_ = peer.sendResult(frame.ID, result)
}

func (s *pipeServer) handleUIDecisionRequest(pc *pipeConn, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"requestId": {},
		"decision":  {},
	}, "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	requestID, fe := requiredString(params, "requestId", "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if requestID == "" {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.requestId", "must_be_non_empty"))
		return
	}
	decision, fe := requiredString(params, "decision", "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if decision != "allow" && decision != "deny" && decision != "cancel" {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.decision", "unsupported_value"))
		return
	}
	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt == nil {
		_ = pc.writeRTError(frame.ID, newSimpleDomainError("safety/consent_stale", "Consent request is stale"))
		return
	}
	result, rtErr := rt.handleUIDecision(requestID, decision)
	if rtErr != nil {
		_ = pc.writeRTError(frame.ID, rtErr)
		return
	}
	_ = pc.writeRTResult(frame.ID, result)
}

func (s *pipeServer) handleControlNotification(peer rtPeer, method string, paramsRaw json.RawMessage) {
	switch method {
	case "notifications/cancelled":
		params, fe := decodeClosedParams(paramsRaw, map[string]struct{}{"requestId": {}}, "params")
		if fe != nil {
			return
		}
		raw, ok := params["requestId"]
		if !ok {
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			return
		}
		key := requestIDKey(trimmed)
		if key == "" {
			return
		}
		s.mu.Lock()
		rt := s.rt
		s.mu.Unlock()
		if rt != nil && rt.peer == peer {
			rt.handleRequestCancelled(peer, key)
		}
	case "notifications/turn-ended":
		if fe := parseEmptyParams(paramsRaw); fe != nil {
			return
		}
		s.mu.Lock()
		rt := s.rt
		s.mu.Unlock()
		if rt != nil && rt.peer == peer && !rt.ended {
			rt.handleTurnEnded(peer)
		}
	}
}

func (s *pipeServer) runtimeCapabilities() map[string]any {
	s.mu.Lock()
	helperCaps := cloneAnyMap(s.helperCaps)
	helperFailure := s.helperFailure
	uiAvailable := len(s.uiConns) > 0
	overlayProtectionDegraded := s.overlayDegraded
	s.mu.Unlock()
	missing := helperCaps == nil && !helperExecutablePresent()
	return buildRuntimeCapabilities(rtCapabilityFacts{
		helperCaps:                helperCaps,
		helperMissing:             missing,
		helperFailure:             helperFailure,
		uiAvailable:               uiAvailable,
		observeAvailable:          psEngine != nil,
		overlayProtectionDegraded: overlayProtectionDegraded,
	})
}

func (s *pipeServer) hasUI() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uiConns) > 0
}

func (s *pipeServer) setHelperCapabilities(caps map[string]any) {
	s.mu.Lock()
	s.helperCaps = cloneAnyMap(caps)
	s.helperFailure = ""
	s.mu.Unlock()
}

func (s *pipeServer) setHelperFailure(code string) {
	s.mu.Lock()
	s.helperFailure = code
	s.mu.Unlock()
}

// uiConnsSnapshotLocked returns the current UI-role connections. Callers
// must hold s.mu. The returned slice is safe to use without s.mu; each
// pipeConn serializes its own writes through writeMu and never reacquires
// s.mu.
func (s *pipeServer) uiConnsSnapshotLocked() []*pipeConn {
	conns := make([]*pipeConn, 0, len(s.uiConns))
	for pc := range s.uiConns {
		if pc.role == "ui" {
			conns = append(conns, pc)
		}
	}
	return conns
}

// sendUIToUIList forwards one notification to a pre-snapshotted UI connection
// list. It never acquires pipeServer.mu, so callers may hold other locks (for
// example the overlay message state lock) without a lock-order inversion.
func sendUIToUIList(conns []*pipeConn, method string, params any) int {
	sent := 0
	for _, pc := range conns {
		if err := pc.sendNotification(method, params); err == nil {
			sent++
		}
	}
	return sent
}

func (s *pipeServer) sendUIToUIs(method string, params any) int {
	s.mu.Lock()
	conns := s.uiConnsSnapshotLocked()
	s.mu.Unlock()
	return sendUIToUIList(conns, method, params)
}

func (s *pipeServer) handleKeyframeRequested() {
	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt != nil {
		rt.onKeyframeRequested()
	}
}

func (s *pipeServer) closePeerConnectionAfterDelay(connectionID string) {
	go func() {
		time.Sleep(50 * time.Millisecond)
		if s.webrtc != nil && connectionID != "" {
			_ = s.webrtc.Close(connectionID)
		}
	}()
}

func (s *pipeServer) handleWebRTCClosed(connectionID string, _ WebRTCCloseReason) {
	s.mu.Lock()
	rt := s.rt
	active := s.activeConnectionID
	s.mu.Unlock()
	match := active == connectionID
	if !match && rt != nil {
		rt.mu.Lock()
		match = rt.connectionID == connectionID
		rt.mu.Unlock()
	}
	if match {
		s.cleanupSession("peer_connection_closed", true)
	}
}

func (s *pipeServer) handleControlChannelClosed(connectionID string) {
	s.mu.Lock()
	rt := s.rt
	active := s.activeConnectionID
	s.mu.Unlock()
	match := active == connectionID
	if !match && rt != nil {
		rt.mu.Lock()
		match = rt.connectionID == connectionID
		rt.mu.Unlock()
	}
	if match {
		s.cleanupSession("data_channel_closed", true)
	}
}

// cleanupSession is the shared disconnect cleanup path. It removes the session
// pointer and ends media/queue/grants through rt.disconnect, then closes the
// associated PeerConnection.
func (s *pipeServer) cleanupSession(reason string, clear bool) {
	s.mu.Lock()
	rt := s.rt
	connID := s.activeConnectionID
	if clear {
		s.rt = nil
		s.activeConnectionID = ""
	} else if s.activeConnectionID != "" {
		s.activeConnectionID = ""
	}
	s.mu.Unlock()
	if rt != nil {
		rt.disconnect(reason)
	}
	if connID != "" && s.webrtc != nil {
		_ = s.webrtc.Close(connID)
	}
}
