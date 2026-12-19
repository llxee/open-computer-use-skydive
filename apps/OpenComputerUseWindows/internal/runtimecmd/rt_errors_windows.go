//go:build windows

package runtimecmd

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

// rtError is the sanitized realtime protocol error carried to the peer. It
// never contains action text, values, tokens, nonces, or raw payloads.
type rtError struct {
	OcuCode   string
	Message   string
	Retryable bool
	Outcome   string
	Details   map[string]any
}

func (e *rtError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return e.OcuCode + ": " + e.Message
}

func jsonRPCCodeForOcuCode(ocuCode string) int {
	switch ocuCode {
	case "protocol/invalid_params", "action/invalid_utf8":
		return jsonRPCCodeInvalidParams
	case "protocol/message_too_large":
		return jsonRPCCodeInvalidRequest
	case "protocol/invalid_frame":
		return jsonRPCCodeParseError
	case "protocol/unsupported_method":
		return jsonRPCCodeMethodNotFound
	case "protocol/internal_error":
		return jsonRPCCodeInternalError
	default:
		return jsonRPCCodeDomainError
	}
}

func newProtocolInvalidParams(field, reason string) *rtError {
	details := map[string]any{}
	if field != "" {
		details["field"] = field
	}
	if reason != "" {
		details["reason"] = reason
	}
	if len(details) == 0 {
		details = nil
	}
	return &rtError{
		OcuCode: "protocol/invalid_params",
		Message: "Invalid params",
		Details: details,
	}
}

func newFieldError(fe *fieldError) *rtError {
	if fe == nil {
		return newProtocolInvalidParams("", "")
	}
	return newProtocolInvalidParams(fe.field, fe.reason)
}

func newDomainError(ocuCode, message string, details map[string]any) *rtError {
	return &rtError{OcuCode: ocuCode, Message: message, Details: details}
}

func newRetryableDomainError(ocuCode, message string, details map[string]any) *rtError {
	return &rtError{OcuCode: ocuCode, Message: message, Retryable: true, Details: details}
}

func newSimpleDomainError(ocuCode, message string) *rtError {
	return &rtError{OcuCode: ocuCode, Message: message}
}

func newReasonError(ocuCode, message, reason string) *rtError {
	var details map[string]any
	if reason != "" {
		details = map[string]any{"reason": reason}
	}
	return &rtError{OcuCode: ocuCode, Message: message, Details: details}
}

func newInternalError(message string) *rtError {
	return &rtError{OcuCode: "protocol/internal_error", Message: message}
}

func newInvalidUTF8ActionError() *rtError {
	return &rtError{
		OcuCode: "action/invalid_utf8",
		Message: "Action stream delta is not valid Unicode",
		Details: map[string]any{"reason": "invalid_utf8"},
	}
}

// parseJSONInt validates that raw is a JSON integer literal within [min,max].
// Floats, exponents, strings, booleans, and out-of-range values are rejected.
func parseJSONInt(raw json.RawMessage, min, max int64) (int64, *fieldError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, &fieldError{reason: "must_be_integer"}
	}
	if trimmed[0] == '"' || trimmed[0] == '{' || trimmed[0] == '[' || bytes.Equal(trimmed, []byte("true")) || bytes.Equal(trimmed, []byte("false")) || bytes.Equal(trimmed, []byte("null")) {
		return 0, &fieldError{reason: "must_be_integer"}
	}
	text := string(trimmed)
	if strings.ContainsAny(text, ".eE+") {
		return 0, &fieldError{reason: "must_be_integer"}
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, &fieldError{reason: "must_be_integer"}
	}
	if value < min || value > max {
		return 0, &fieldError{reason: "out_of_range"}
	}
	return value, nil
}

func decodeOptionalInt(object map[string]json.RawMessage, key, path string, min, max int64) (*int64, *fieldError) {
	raw, ok := object[key]
	if !ok {
		return nil, nil
	}
	value, fe := parseJSONInt(raw, min, max)
	if fe != nil {
		fe.field = joinFieldPath(path, key)
		return nil, fe
	}
	return &value, nil
}

func decodeOptionalString(object map[string]json.RawMessage, key, path string) (*string, *fieldError) {
	raw, ok := object[key]
	if !ok {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, &fieldError{field: joinFieldPath(path, key), reason: "must_be_string"}
	}
	return &value, nil
}

func decodeOptionalBool(object map[string]json.RawMessage, key, path string) (*bool, *fieldError) {
	raw, ok := object[key]
	if !ok {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("true")) {
		v := true
		return &v, nil
	}
	if bytes.Equal(trimmed, []byte("false")) {
		v := false
		return &v, nil
	}
	return nil, &fieldError{field: joinFieldPath(path, key), reason: "must_be_boolean"}
}

func decodeOptionalObject(object map[string]json.RawMessage, key, path string) (map[string]json.RawMessage, *fieldError) {
	raw, ok := object[key]
	if !ok {
		return nil, nil
	}
	return decodeObjectRaw(raw, joinFieldPath(path, key))
}

func randomHexID(prefix string, numBytes int) (string, error) {
	raw := make([]byte, numBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}
