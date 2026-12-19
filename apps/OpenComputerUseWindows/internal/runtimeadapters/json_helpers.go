package runtimeadapters

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// decodeJSONObject parses raw as exactly one JSON object and returns its raw
// fields. Non-object values, empty input and invalid UTF-8 are rejected.
func decodeJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, malformedf("JSON payload is empty")
	}
	if !utf8.Valid(trimmed) {
		return nil, malformedf("JSON payload is not valid UTF-8")
	}
	if trimmed[0] != '{' {
		return nil, malformedf("JSON payload must be an object")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return nil, &Error{
			Code:    CodeMalformedResponse,
			Message: "JSON payload is not a valid object",
			Err:     joinCause(ErrMalformedResponse, err),
		}
	}
	return obj, nil
}

func decodeJSONInto(raw []byte, dst any, what string) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return malformedf("%s is empty", what)
	}
	if !utf8.Valid(trimmed) {
		return malformedf("%s is not valid UTF-8", what)
	}
	if trimmed[0] != '{' {
		return malformedf("%s must be a JSON object", what)
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return &Error{
			Code:    CodeMalformedResponse,
			Message: what + " does not match the expected schema",
			Err:     joinCause(ErrMalformedResponse, err),
		}
	}
	return nil
}

// jsonString returns a string field and whether it was present and non-null.
func jsonString(obj map[string]json.RawMessage, key string) (string, bool, error) {
	raw, ok := obj[key]
	if !ok {
		return "", false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", true, malformedf("field %q must be a string", key)
	}
	if !utf8.ValidString(s) {
		return "", true, malformedf("field %q is not valid UTF-8", key)
	}
	return s, true, nil
}

func jsonInt64(obj map[string]json.RawMessage, key string) (int64, bool, error) {
	raw, ok := obj[key]
	if !ok {
		return 0, false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return 0, false, nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return 0, true, malformedf("field %q must be a JSON integer", key)
	}
	return v, true, nil
}

func jsonBool(obj map[string]json.RawMessage, key string) (bool, bool, error) {
	raw, ok := obj[key]
	if !ok {
		return false, false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return false, false, nil
	}
	var v bool
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return false, true, malformedf("field %q must be a boolean", key)
	}
	return v, true, nil
}
