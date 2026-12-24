//go:build windows

package runtimecmd

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
	"io"
	"net"
	"os"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	jsonRPCCodeParseError     = -32700
	jsonRPCCodeInvalidRequest = -32600
	jsonRPCCodeMethodNotFound = -32601
	jsonRPCCodeInvalidParams  = -32602
	jsonRPCCodeInternalError  = -32603
	jsonRPCCodeDomainError    = -32000

	maxCommandIDChars = 128
	maxReasonChars    = 128

	runtimeInstructions = "Open Computer Use local runtime control channel. WebRTC signaling is available on the controller pipe with provisional loopback-only ICE pending S1. The ocu.control DataChannel serves the io.opencomputeruse/realtime/v1 v0.1 protocol. media, observe, actions, and control methods are available subject to the session state matrix and reported capabilities."
)

type pipeConn struct {
	server  *pipeServer
	conn    net.Conn
	writer  *bufio.Writer
	writeMu sync.Mutex
	role    string
	hs      rtHandshake
	// overlayProtection tracks per-connection ui.overlayProtection seq/dedupe
	// and rate-limit state. Guarded by server.mu.
	overlayProtection *overlayProtectionConnState
}

type rpcErrInfo struct {
	code      int
	ocuCode   string
	retryable bool
	message   string
	details   map[string]any
}

type fieldError struct {
	field  string
	reason string
}

func (e *fieldError) Error() string {
	if e.field == "" {
		return e.reason
	}
	return e.field + ": " + e.reason
}

func (pc *pipeConn) serve() {
	reader, err := newWireFrameReader(pc.conn, MaxControlMessageBytes)
	if err != nil {
		return
	}
	helloDone := false
	for {
		frameBytes, err := reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			if errors.Is(err, ErrWireMessageTooLarge) {
				_ = pc.writeError(nil, jsonRPCCodeInvalidRequest, "Message too large", "protocol/message_too_large", false, nil)
				if !helloDone {
					return
				}
				continue
			}
			if errors.Is(err, ErrWireInvalidFrame) || errors.Is(err, ErrWireEmptyFrame) {
				_ = pc.writeError(nil, jsonRPCCodeParseError, "Invalid frame", "protocol/invalid_frame", false, nil)
				if !helloDone {
					return
				}
				continue
			}
			return
		}
		frame, err := parseWireFrame(frameBytes, MaxControlMessageBytes)
		if err != nil {
			if errors.Is(err, ErrWireMessageTooLarge) {
				_ = pc.writeError(nil, jsonRPCCodeInvalidRequest, "Message too large", "protocol/message_too_large", false, nil)
			} else {
				_ = pc.writeError(nil, jsonRPCCodeParseError, "Invalid frame", "protocol/invalid_frame", false, nil)
			}
			if !helloDone {
				return
			}
			continue
		}
		if !frame.HasID {
			if !helloDone {
				return
			}
			pc.handleNotification(frame.Method, frame.Params)
			continue
		}
		if !helloDone {
			if frame.Method != "hello" {
				_ = pc.writeError(frame.ID, jsonRPCCodeInvalidParams, "hello must be the first request", "protocol/invalid_params", false, map[string]any{
					"field":  "method",
					"reason": "hello_required",
				})
				return
			}
			role, errInfo := pc.handleHello(frame.Params)
			if errInfo != nil {
				_ = pc.writeError(frame.ID, errInfo.code, errInfo.message, errInfo.ocuCode, errInfo.retryable, errInfo.details)
				return
			}
			helloDone = true
			if err := pc.writeResult(frame.ID, map[string]any{
				"protocolVersion": ProtocolVersion,
				"runtimePid":      os.Getpid(),
				"role":            role,
			}); err != nil {
				return
			}
			continue
		}
		if frame.Method == "hello" {
			pc.sendUnsupported(frame.ID, "hello is only valid as the first request")
			continue
		}
		if pc.handleRequest(frame) {
			return
		}
	}
}

func (pc *pipeConn) writeFrame(frame []byte) error {
	pc.writeMu.Lock()
	defer pc.writeMu.Unlock()
	if _, err := pc.writer.Write(frame); err != nil {
		return err
	}
	return pc.writer.Flush()
}

func (pc *pipeConn) sendNotification(method string, params any) error {
	frame, err := encodeWireNotification(WireNotification{Method: method, Params: params}, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return pc.writeFrame(frame)
}

func (pc *pipeConn) writeResult(id json.RawMessage, result any) error {
	if result == nil {
		result = map[string]any{}
	}
	frame, err := encodeWireResponse(WireResponse{ID: id, Result: result}, MaxControlMessageBytes)
	if err != nil {
		if errors.Is(err, ErrWireMessageTooLarge) {
			return pc.writeError(id, jsonRPCCodeInvalidRequest, "Message too large", "protocol/message_too_large", false, nil)
		}
		return err
	}
	return pc.writeFrame(frame)
}

func (pc *pipeConn) writeError(id json.RawMessage, code int, message, ocuCode string, retryable bool, details map[string]any) error {
	frame, err := encodeWireResponse(WireResponse{
		ID: id,
		Error: &WireError{
			Code:      code,
			Message:   message,
			OcuCode:   ocuCode,
			Retryable: retryable,
			Details:   details,
		},
	}, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return pc.writeFrame(frame)
}

func (pc *pipeConn) sendUnsupported(id json.RawMessage, message string) {
	_ = pc.writeError(id, jsonRPCCodeMethodNotFound, message, "protocol/unsupported_method", false, nil)
}

func fieldErrorDetails(fe *fieldError) map[string]any {
	if fe == nil {
		return nil
	}
	details := map[string]any{}
	if fe.field != "" {
		details["field"] = fe.field
	}
	if fe.reason != "" {
		details["reason"] = fe.reason
	}
	if len(details) == 0 {
		return nil
	}
	return details
}

func (pc *pipeConn) sendInvalidParams(id json.RawMessage, fe *fieldError) {
	_ = pc.writeError(id, jsonRPCCodeInvalidParams, "Invalid params", "protocol/invalid_params", false, fieldErrorDetails(fe))
}

func (pc *pipeConn) sendSessionInvalidState(id json.RawMessage, reason string) {
	_ = pc.writeError(id, jsonRPCCodeDomainError, "Session is not in a valid state", "session/invalid_state", false, map[string]any{"reason": reason})
}

func (pc *pipeConn) sendNotInitialized(id json.RawMessage) {
	_ = pc.writeError(id, jsonRPCCodeDomainError, "Realtime profile is not initialized", "protocol/not_initialized", false, nil)
}

func (pc *pipeConn) handleHello(raw json.RawMessage) (string, *rpcErrInfo) {
	invalidField := func(fe *fieldError) (string, *rpcErrInfo) {
		return "", &rpcErrInfo{
			code:      jsonRPCCodeInvalidParams,
			ocuCode:   "protocol/invalid_params",
			message:   "invalid hello params",
			details:   fieldErrorDetails(fe),
			retryable: false,
		}
	}
	params, fe := decodeClosedParams(raw, map[string]struct{}{
		"token":           {},
		"role":            {},
		"clientName":      {},
		"protocolVersion": {},
	}, "params")
	if fe != nil {
		return invalidField(fe)
	}
	token, fe := requiredString(params, "token", "params")
	if fe != nil {
		return invalidField(fe)
	}
	role, fe := requiredString(params, "role", "params")
	if fe != nil {
		return invalidField(fe)
	}
	clientName, fe := requiredString(params, "clientName", "params")
	if fe != nil {
		return invalidField(fe)
	}
	protocolVersion, fe := requiredString(params, "protocolVersion", "params")
	if fe != nil {
		return invalidField(fe)
	}
	if !constantTimeTokenEqual(token, pc.server.token) {
		return invalidField(&fieldError{field: "params.token", reason: "authentication_failed"})
	}
	if protocolVersion != ProtocolVersion {
		return "", &rpcErrInfo{code: jsonRPCCodeDomainError, ocuCode: "protocol/unsupported_version", message: "unsupported protocolVersion"}
	}
	if role != "controller" && role != "ui" {
		return invalidField(&fieldError{field: "params.role", reason: "must_be_controller_or_ui"})
	}
	if clientName == "" {
		return invalidField(&fieldError{field: "params.clientName", reason: "must_be_non_empty"})
	}
	if !pc.server.bindRole(pc, role) {
		return invalidField(&fieldError{field: "params.role", reason: "controller_already_connected"})
	}
	pc.role = role
	return role, nil
}

func (pc *pipeConn) handleNotification(method string, params json.RawMessage) {
	if pc.role == "controller" && method == "webrtc.ice" {
		connectionID, candidate, fe := decodeICECandidateParams(params)
		if fe == nil && pc.server.webrtc != nil {
			_ = pc.server.webrtc.AddICECandidate(connectionID, candidate)
		}
		return
	}
	if pc.role == "controller" && (method == "notifications/cancelled" || method == "notifications/turn-ended") {
		pc.server.handleControlNotification(pipePeer{pc: pc}, method, params)
		return
	}
}

func (pc *pipeConn) handleRequest(frame WireFrame) (closeConn bool) {
	switch pc.role {
	case "controller":
		return pc.handleControllerRequest(frame)
	case "ui":
		return pc.handleUIRequest(frame)
	default:
		pc.sendUnsupported(frame.ID, "method not supported")
		return false
	}
}

func (pc *pipeConn) handleControllerRequest(frame WireFrame) bool {
	switch frame.Method {
	case "runtime.state":
		pc.handleRuntimeState(frame)
	case "webrtc.createOffer":
		pc.handleWebRTCCreateOffer(frame)
	case "webrtc.ice":
		pc.handleWebRTCICE(frame)
	case "webrtc.close":
		pc.handleWebRTCClose(frame)
	default:
		pc.server.handleOCUControlRequest(pipePeer{pc: pc}, &pc.hs, frame)
	}
	return false
}

func (pc *pipeConn) handleRuntimeState(frame WireFrame) {
	if fe := parseEmptyParams(frame.Params); fe != nil {
		pc.sendInvalidParams(frame.ID, fe)
		return
	}
	_ = pc.writeResult(frame.ID, pc.server.runtimeStateResult())
}

func decodeInitializeParams(raw json.RawMessage) (string, bool, *rpcErrInfo) {
	invalidField := func(fe *fieldError) *rpcErrInfo {
		return &rpcErrInfo{
			code:    jsonRPCCodeInvalidParams,
			ocuCode: "protocol/invalid_params",
			message: "Invalid params",
			details: fieldErrorDetails(fe),
		}
	}
	params, fe := decodeClosedParams(raw, map[string]struct{}{
		"protocolVersion": {},
		"capabilities":    {},
		"clientInfo":      {},
	}, "params")
	if fe != nil {
		return "", false, invalidField(fe)
	}
	if rawVersion, ok := params["protocolVersion"]; ok {
		var version string
		if err := json.Unmarshal(rawVersion, &version); err != nil || version == "" {
			return "", false, invalidField(&fieldError{field: "params.protocolVersion", reason: "must_be_non_empty_string"})
		}
	}
	if rawClientInfo, ok := params["clientInfo"]; ok {
		if _, fe := decodeObjectRaw(rawClientInfo, "params.clientInfo"); fe != nil {
			return "", false, invalidField(fe)
		}
	}
	negotiated := false
	var negotiatedVersionOut string
	if rawCapabilities, ok := params["capabilities"]; ok {
		capabilities, fe := decodeClosedParams(rawCapabilities, map[string]struct{}{
			"experimental": {},
			"roots":        {},
			"sampling":     {},
			"elicitation":  {},
		}, "params.capabilities")
		if fe != nil {
			return "", false, invalidField(fe)
		}
		if rawExperimental, ok := capabilities["experimental"]; ok {
			experimental, fe := decodeObjectRaw(rawExperimental, "params.capabilities.experimental")
			if fe != nil {
				return "", false, invalidField(fe)
			}
			if rawProfile, ok := experimental[Profile]; ok {
				profilePath := `params.capabilities.experimental["` + Profile + `"]`
				profile, fe := decodeClosedParams(rawProfile, map[string]struct{}{"specVersion": {}}, profilePath)
				if fe != nil {
					return "", false, invalidField(fe)
				}
				rawSpec, ok := profile["specVersion"]
				if !ok {
					return "", false, invalidField(&fieldError{field: profilePath + ".specVersion", reason: "required"})
				}
				var specVersion string
				if err := json.Unmarshal(rawSpec, &specVersion); err != nil {
					return "", false, invalidField(&fieldError{field: profilePath + ".specVersion", reason: "must_be_string"})
				}
				negotiatedVersion, ok := rtproto.NegotiateVersion(specVersion)
				if !ok {
					return "", false, &rpcErrInfo{
						code:    jsonRPCCodeDomainError,
						ocuCode: "protocol/unsupported_version",
						message: "Unsupported profile specVersion",
					}
				}
				negotiatedVersionOut = negotiatedVersion
				negotiated = true
			}
		}
	}
	return negotiatedVersionOut, negotiated, nil
}

func initializeResponse(version string, negotiated bool, caps map[string]any) map[string]any {
	capabilitiesResult := map[string]any{
		"tools": map[string]any{"listChanged": false},
	}
	if negotiated {
		capabilitiesResult["experimental"] = map[string]any{Profile: caps}
	}
	return map[string]any{
		"protocolVersion": "2025-03-26",
		"serverInfo": map[string]any{
			"name":    "open-computer-use",
			"version": version,
		},
		"instructions": runtimeInstructions,
		"capabilities": capabilitiesResult,
	}
}

func (pc *pipeConn) handleWebRTCCreateOffer(frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"offerSdp": {},
	}, "params")
	if fe != nil {
		pc.sendInvalidParams(frame.ID, fe)
		return
	}
	offerSDP, fe := requiredString(params, "offerSdp", "params")
	if fe != nil {
		pc.sendInvalidParams(frame.ID, fe)
		return
	}
	if pc.server.webrtc == nil {
		pc.sendUnsupported(frame.ID, "WebRTC signaling is not available")
		return
	}
	offer, err := pc.server.webrtc.CreateOffer(offerSDP)
	if err != nil {
		pc.sendWebRTCError(frame.ID, err)
		return
	}
	pc.server.mu.Lock()
	pc.server.activeConnectionID = offer.ConnectionID
	pc.server.mu.Unlock()
	_ = pc.writeResult(frame.ID, map[string]any{
		"connectionId": offer.ConnectionID,
		"answerSdp":    offer.AnswerSDP,
		"expiresAt":    offer.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (pc *pipeConn) handleWebRTCICE(frame WireFrame) {
	if pc.server.webrtc == nil {
		pc.sendUnsupported(frame.ID, "WebRTC signaling is not available")
		return
	}
	connectionID, candidate, fe := decodeICECandidateParams(frame.Params)
	if fe != nil {
		pc.sendInvalidParams(frame.ID, fe)
		return
	}
	if err := pc.server.webrtc.AddICECandidate(connectionID, candidate); err != nil {
		pc.sendWebRTCError(frame.ID, err)
		return
	}
	_ = pc.writeResult(frame.ID, map[string]any{})
}

func (pc *pipeConn) handleWebRTCClose(frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"connectionId": {},
	}, "params")
	if fe != nil {
		pc.sendInvalidParams(frame.ID, fe)
		return
	}
	connectionID, fe := requiredString(params, "connectionId", "params")
	if fe != nil {
		pc.sendInvalidParams(frame.ID, fe)
		return
	}
	if connectionID == "" {
		pc.sendInvalidParams(frame.ID, &fieldError{field: "params.connectionId", reason: "must_be_non_empty"})
		return
	}
	if pc.server.webrtc == nil {
		pc.sendUnsupported(frame.ID, "WebRTC signaling is not available")
		return
	}
	if err := pc.server.webrtc.Close(connectionID); err != nil {
		pc.sendWebRTCError(frame.ID, err)
		return
	}
	pc.server.mu.Lock()
	if pc.server.activeConnectionID == connectionID {
		pc.server.activeConnectionID = ""
	}
	pc.server.mu.Unlock()
	_ = pc.writeResult(frame.ID, map[string]any{})
}

func (pc *pipeConn) sendWebRTCError(id json.RawMessage, err error) {
	switch {
	case errors.Is(err, errWebRTCAlreadyActive):
		pc.server.mu.Lock()
		active := pc.server.activeConnectionID
		pc.server.mu.Unlock()
		var details map[string]any
		if active != "" {
			details = map[string]any{"activeConnectionId": active}
		}
		_ = pc.writeError(id, jsonRPCCodeDomainError, "A WebRTC connection is already active", "session/already_active", false, details)
	case errors.Is(err, errWebRTCUnknownConnection):
		_ = pc.writeError(id, jsonRPCCodeInvalidParams, "Unknown connectionId", "protocol/invalid_params", false, map[string]any{
			"field":  "params.connectionId",
			"reason": "unknown_connection",
		})
	case errors.Is(err, errWebRTCInvalidOffer):
		_ = pc.writeError(id, jsonRPCCodeInvalidParams, "Invalid offer SDP", "protocol/invalid_params", false, map[string]any{
			"field":  "params.offerSdp",
			"reason": "invalid_offer",
		})
	case errors.Is(err, errWebRTCOfferExpired):
		_ = pc.writeError(id, jsonRPCCodeDomainError, "Offer expired", "session/invalid_state", false, map[string]any{
			"reason": "offer_expired",
		})
	default:
		_ = pc.writeError(id, jsonRPCCodeInternalError, "WebRTC signaling failed", "protocol/internal_error", false, nil)
	}
}

func decodeICECandidateParams(raw json.RawMessage) (string, WebRTCICECandidate, *fieldError) {
	params, fe := decodeClosedParams(raw, map[string]struct{}{
		"connectionId": {},
		"candidate":    {},
	}, "params")
	if fe != nil {
		return "", WebRTCICECandidate{}, fe
	}
	connectionID, fe := requiredString(params, "connectionId", "params")
	if fe != nil {
		return "", WebRTCICECandidate{}, fe
	}
	if connectionID == "" {
		return "", WebRTCICECandidate{}, &fieldError{field: "params.connectionId", reason: "must_be_non_empty"}
	}
	rawCandidate, ok := params["candidate"]
	if !ok {
		return "", WebRTCICECandidate{}, &fieldError{field: "params.candidate", reason: "required"}
	}
	candidateObject, fe := decodeClosedParams(rawCandidate, map[string]struct{}{
		"candidate":        {},
		"sdpMid":           {},
		"sdpMLineIndex":    {},
		"usernameFragment": {},
	}, "params.candidate")
	if fe != nil {
		return "", WebRTCICECandidate{}, fe
	}
	candidateString, fe := requiredString(candidateObject, "candidate", "params.candidate")
	if fe != nil {
		return "", WebRTCICECandidate{}, fe
	}
	candidate := WebRTCICECandidate{Candidate: candidateString}
	if rawMid, ok := candidateObject["sdpMid"]; ok {
		trimmed := bytes.TrimSpace(rawMid)
		if !bytes.Equal(trimmed, []byte("null")) {
			var value string
			if err := json.Unmarshal(trimmed, &value); err != nil {
				return "", WebRTCICECandidate{}, &fieldError{field: "params.candidate.sdpMid", reason: "must_be_string_or_null"}
			}
			candidate.SDPMid = &value
		}
	}
	if rawIndex, ok := candidateObject["sdpMLineIndex"]; ok {
		trimmed := bytes.TrimSpace(rawIndex)
		if !bytes.Equal(trimmed, []byte("null")) {
			var value int64
			if err := json.Unmarshal(trimmed, &value); err != nil || value < 0 || value > 65535 {
				return "", WebRTCICECandidate{}, &fieldError{field: "params.candidate.sdpMLineIndex", reason: "must_be_uint16_or_null"}
			}
			index := uint16(value)
			candidate.SDPMLineIndex = &index
		}
	}
	if rawFragment, ok := candidateObject["usernameFragment"]; ok {
		trimmed := bytes.TrimSpace(rawFragment)
		if !bytes.Equal(trimmed, []byte("null")) {
			var value string
			if err := json.Unmarshal(trimmed, &value); err != nil {
				return "", WebRTCICECandidate{}, &fieldError{field: "params.candidate.usernameFragment", reason: "must_be_string_or_null"}
			}
			candidate.UsernameFragment = &value
		}
	}
	return connectionID, candidate, nil
}

func (pc *pipeConn) handleUIRequest(frame WireFrame) bool {
	switch frame.Method {
	case "ui.decision":
		pc.server.handleUIDecisionRequest(pc, frame)
	case "ui.overlayReply":
		pc.server.handleUIOverlayReplyRequest(pc, frame)
	case "ui.stop":
		pc.server.handleUIStopRequest(pc, frame)
	case "ui.overlayProtection":
		pc.server.handleUIOverlayProtectionRequest(pc, frame)
	case "ui.setThinkingSummary":
		pc.server.handleUISetThinkingSummaryRequest(pc, frame)
	case "ui.setSafetyGuards":
		pc.server.handleUISetSafetyGuardsRequest(pc, frame)
	default:
		pc.sendUnsupported(frame.ID, "method not supported for ui role")
	}
	return false
}

func parseCommandID(params map[string]json.RawMessage) (string, *fieldError) {
	value, fe := requiredString(params, "commandId", "params")
	if fe != nil {
		return "", fe
	}
	if value == "" {
		return "", &fieldError{field: "params.commandId", reason: "must_be_non_empty"}
	}
	if utf8.RuneCountInString(value) > maxCommandIDChars {
		return "", &fieldError{field: "params.commandId", reason: "too_long"}
	}
	return value, nil
}

func newSessionID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "ses_" + hex.EncodeToString(raw[:]), nil
}

func decodeObjectRaw(raw json.RawMessage, path string) (map[string]json.RawMessage, *fieldError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	if trimmed[0] != '{' {
		return nil, &fieldError{field: path, reason: "must_be_object"}
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &object); err != nil || object == nil {
		return nil, &fieldError{field: path, reason: "must_be_object"}
	}
	return object, nil
}

func decodeClosedParams(raw json.RawMessage, allowed map[string]struct{}, path string) (map[string]json.RawMessage, *fieldError) {
	object, fe := decodeObjectRaw(raw, path)
	if fe != nil {
		return nil, fe
	}
	for key := range object {
		if _, ok := allowed[key]; !ok {
			return nil, &fieldError{field: joinFieldPath(path, key), reason: "unexpected_field"}
		}
	}
	return object, nil
}

func parseEmptyParams(raw json.RawMessage) *fieldError {
	object, fe := decodeObjectRaw(raw, "params")
	if fe != nil {
		return fe
	}
	for key := range object {
		return &fieldError{field: joinFieldPath("params", key), reason: "unexpected_field"}
	}
	return nil
}

func joinFieldPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func requiredString(object map[string]json.RawMessage, key, path string) (string, *fieldError) {
	raw, ok := object[key]
	if !ok {
		return "", &fieldError{field: joinFieldPath(path, key), reason: "required"}
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", &fieldError{field: joinFieldPath(path, key), reason: "must_be_string"}
	}
	return value, nil
}
