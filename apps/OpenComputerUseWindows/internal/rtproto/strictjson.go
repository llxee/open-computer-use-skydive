package rtproto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

// decodeClosedObject parses data as exactly one JSON object with a closed set
// of fields. Unknown fields, duplicate fields, non-object values and trailing
// JSON values are rejected. The prefix is prepended to field paths for nested
// objects (for example "buffer.").
func decodeClosedObject(data []byte, prefix string, fields map[string]func(json.RawMessage) error) error {
	baseField := "params"
	if prefix != "" {
		baseField = prefix[:len(prefix)-1]
	}
	if !utf8.Valid(data) {
		return newError(CodeInvalidParams, baseField, "request body is not valid UTF-8", nil)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return newError(CodeInvalidParams, baseField, "request body is empty", nil)
	}
	if trimmed[0] != '{' {
		return newError(CodeInvalidParams, baseField, "request body must be a JSON object", nil)
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	// Numbers are read as raw tokens so every numeric field can enforce exact
	// integer syntax instead of relying on float64 coercion.
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return newError(CodeInvalidParams, baseField, fmt.Sprintf("invalid JSON object: %v", err), nil)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return newError(CodeInvalidParams, baseField, "request body must be a JSON object", nil)
	}

	seen := make(map[string]struct{}, len(fields))
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return newError(CodeInvalidParams, baseField, fmt.Sprintf("invalid JSON object key: %v", err), nil)
		}
		key, ok := keyTok.(string)
		if !ok {
			return newError(CodeInvalidParams, baseField, "JSON object key must be a string", nil)
		}
		field := prefix + key
		if _, duplicate := seen[key]; duplicate {
			return newError(CodeInvalidParams, field, fmt.Sprintf("duplicate field %q", key), nil)
		}
		seen[key] = struct{}{}

		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return newError(CodeInvalidParams, field, fmt.Sprintf("invalid value for %q: %v", key, err), nil)
		}
		handler, ok := fields[key]
		if !ok {
			return newError(CodeInvalidParams, field, fmt.Sprintf("unknown field %q", key), nil)
		}
		if err := handler(raw); err != nil {
			return err
		}
	}

	endTok, err := dec.Token()
	if err != nil {
		return newError(CodeInvalidParams, baseField, fmt.Sprintf("invalid JSON object terminator: %v", err), nil)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return newError(CodeInvalidParams, baseField, "request body must be a JSON object", nil)
	}

	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return newError(CodeInvalidParams, baseField, "trailing JSON value after object", nil)
		}
		return newError(CodeInvalidParams, baseField, fmt.Sprintf("trailing content after JSON object: %v", err), nil)
	}
	return nil
}

func parseIntField(raw json.RawMessage, field string) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return 0, newError(CodeInvalidParams, field, fmt.Sprintf("%s must be a JSON integer", field), nil)
	}
	v, err := strconv.Atoi(string(trimmed))
	if err != nil {
		return 0, newError(CodeInvalidParams, field, fmt.Sprintf("%s must be a JSON integer", field), nil)
	}
	return v, nil
}

func parseUint64Field(raw json.RawMessage, field string) (uint64, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' {
		return 0, newError(CodeInvalidParams, field, fmt.Sprintf("%s must be a non-negative JSON integer", field), nil)
	}
	v, err := strconv.ParseUint(string(trimmed), 10, 64)
	if err != nil {
		return 0, newError(CodeInvalidParams, field, fmt.Sprintf("%s must be a non-negative JSON integer", field), nil)
	}
	return v, nil
}

func parseStringField(raw json.RawMessage, field string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", newError(CodeInvalidParams, field, fmt.Sprintf("%s must be a JSON string", field), nil)
	}
	var v string
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return "", newError(CodeInvalidParams, field, fmt.Sprintf("%s must be a JSON string", field), nil)
	}
	return v, nil
}
