//go:build windows

package runtimecmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
)

// rtPeer is the transport-neutral sink/source for one realtime control
// session. Both the ocu.control DataChannel and a controller named pipe
// connection implement it so the session state machine never depends on the
// transport type.
type rtPeer interface {
	kind() string
	sendResult(id json.RawMessage, result any) error
	sendError(id json.RawMessage, err *rtError) error
	sendNotification(method string, params any) error
	closeAfterResponse()
}

func encodeRTErrorResponse(id json.RawMessage, rtErr *rtError, maxBytes int) ([]byte, error) {
	if rtErr == nil {
		rtErr = newInternalError("Internal error")
	}
	wireErr := &WireError{
		Code:      jsonRPCCodeForOcuCode(rtErr.OcuCode),
		Message:   rtErr.Message,
		OcuCode:   rtErr.OcuCode,
		Retryable: rtErr.Retryable,
		Outcome:   rtErr.Outcome,
		Details:   rtErr.Details,
	}
	encoded, err := encodeWireResponse(WireResponse{ID: id, Error: wireErr}, maxBytes)
	if err == nil {
		return encoded, nil
	}
	if errors.Is(err, ErrWireMessageTooLarge) {
		fallback := &WireError{
			Code:    jsonRPCCodeInvalidRequest,
			Message: "Message too large",
			OcuCode: "protocol/message_too_large",
		}
		return encodeWireResponse(WireResponse{ID: id, Error: fallback}, maxBytes)
	}
	return nil, err
}

func encodeRTResultResponse(id json.RawMessage, result any, maxBytes int) ([]byte, error) {
	if result == nil {
		result = map[string]any{}
	}
	encoded, err := encodeWireResponse(WireResponse{ID: id, Result: result}, maxBytes)
	if err == nil {
		return encoded, nil
	}
	if errors.Is(err, ErrWireMessageTooLarge) {
		fallback := &WireError{
			Code:    jsonRPCCodeInvalidRequest,
			Message: "Message too large",
			OcuCode: "protocol/message_too_large",
		}
		return encodeWireResponse(WireResponse{ID: id, Error: fallback}, maxBytes)
	}
	return nil, err
}

// dcPeer adapts a dataChannelControl to rtPeer.
type dcPeer struct {
	c *dataChannelControl
}

func (p *dcPeer) kind() string { return "ocu.control" }

func (p *dcPeer) sendResult(id json.RawMessage, result any) error {
	encoded, err := encodeRTResultResponse(id, result, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return p.c.sendEncoded(encoded)
}

func (p *dcPeer) sendError(id json.RawMessage, rtErr *rtError) error {
	encoded, err := encodeRTErrorResponse(id, rtErr, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return p.c.sendEncoded(encoded)
}

func (p *dcPeer) sendNotification(method string, params any) error {
	encoded, err := encodeWireNotification(WireNotification{Method: method, Params: params}, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return p.c.sendEncoded(encoded)
}

func (p *dcPeer) closeAfterResponse() {
	if p.c == nil {
		return
	}
	p.c.server.closePeerConnectionAfterDelay(p.c.connectionID)
}

// pipePeer adapts a controller pipe connection to rtPeer.
type pipePeer struct {
	pc *pipeConn
}

func (p pipePeer) kind() string { return "controller-pipe" }

func (p pipePeer) sendResult(id json.RawMessage, result any) error {
	encoded, err := encodeRTResultResponse(id, result, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return p.pc.writeFrame(encoded)
}

func (p pipePeer) sendError(id json.RawMessage, rtErr *rtError) error {
	encoded, err := encodeRTErrorResponse(id, rtErr, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return p.pc.writeFrame(encoded)
}

func (p pipePeer) sendNotification(method string, params any) error {
	frame, err := encodeWireNotification(WireNotification{Method: method, Params: params}, MaxControlMessageBytes)
	if err != nil {
		return err
	}
	return p.pc.writeFrame(frame)
}

func (p pipePeer) closeAfterResponse() {
	if p.pc == nil {
		return
	}
	pc := p.pc
	go func() {
		// Give the successful session.stop response a chance to flush before
		// closing the connection.
		time.Sleep(50 * time.Millisecond)
		_ = pc.conn.Close()
	}()
}

// rtHandshake tracks per-connection initialize/profile negotiation state.
type rtHandshake struct {
	nativeInput       bool
	initialized       bool
	profileNegotiated bool
	negotiatedVersion string
}

func (h *rtHandshake) negotiatedSpecVersion() string {
	if h != nil && h.negotiatedVersion != "" {
		return h.negotiatedVersion
	}
	return "0.1"
}

// rtCommandEntry is one terminal or in-flight commandId cache entry scoped to
// (sessionId, epoch, commandId).
type rtCommandEntry struct {
	method   string
	digest   string
	inFlight bool
	result   map[string]any
	err      *rtError
}

func (e *rtCommandEntry) cloneErr() *rtError {
	if e == nil || e.err == nil {
		return nil
	}
	return &rtError{
		OcuCode:   e.err.OcuCode,
		Message:   e.err.Message,
		Retryable: e.err.Retryable,
		Outcome:   e.err.Outcome,
		Details:   cloneAnyMap(e.err.Details),
	}
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch value := v.(type) {
		case map[string]any:
			out[k] = cloneAnyMap(value)
		case []any:
			copied := make([]any, len(value))
			for i, item := range value {
				if m, ok := item.(map[string]any); ok {
					copied[i] = cloneAnyMap(m)
				} else {
					copied[i] = item
				}
			}
			out[k] = copied
		case []string:
			copied := make([]string, len(value))
			copy(copied, value)
			out[k] = copied
		default:
			out[k] = v
		}
	}
	return out
}

func cloneResultMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	return cloneAnyMap(in)
}

// normalizeCanonicalValue recursively normalizes protocol request parameters
// for command digest computation: strings are Unicode NFC, integers are kept,
// maps/slices are copied. It never mutates the input.
func normalizeCanonicalValue(value any) any {
	switch v := value.(type) {
	case string:
		return rtcore.NormalizeNFC(v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = normalizeCanonicalValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = normalizeCanonicalValue(item)
		}
		return out
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = rtcore.NormalizeNFC(item)
		}
		return out
	case int:
		return int64(v)
	case int32:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	default:
		return value
	}
}

// computeCommandDigest computes the §7 normalized request digest: canonical
// JSON of {"method": method, "params": normalizedParamsWithoutCommandId} then
// SHA-256.
func computeCommandDigest(method string, normalizedParams map[string]any) (string, error) {
	params := map[string]any{}
	if normalizedParams != nil {
		for k, v := range normalizedParams {
			if k == "commandId" {
				continue
			}
			params[k] = normalizeCanonicalValue(v)
		}
	}
	raw, err := rtcore.CanonicalJSON(map[string]any{
		"method": method,
		"params": params,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func normalizeReasonText(reason string) string {
	return rtcore.NormalizeNFC(strings.TrimSpace(reason))
}
