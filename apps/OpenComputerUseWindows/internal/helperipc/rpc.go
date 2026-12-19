package helperipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// RPCError is the error object carried in a control response:
//
//	{"ocuCode":"...","message":"...","details":{...}}
type RPCError struct {
	OcuCode string         `json:"ocuCode"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return "helperipc: rpc error"
	}
	if e.OcuCode != "" {
		if e.Message != "" {
			return e.OcuCode + ": " + e.Message
		}
		return e.OcuCode
	}
	if e.Message != "" {
		return e.Message
	}
	return "helperipc: rpc error"
}

// rpcResponse mirrors the response wire object. It is kept unexported because
// callers use UnmarshalResponse/UnmarshalMessage instead of decoding it
// directly.
type rpcResponse struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

func validateControlJSON(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadControlJSON)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("%w: payload is not valid utf-8", ErrBadControlJSON)
	}
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return fmt.Errorf("%w: utf-8 bom is not allowed", ErrBadControlJSON)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadControlJSON)
	}
	if trimmed[0] != '{' {
		return fmt.Errorf("%w: top-level value must be an object", ErrInvalidRPC)
	}
	return nil
}

func rawIsObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func rawIsNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// MarshalRequest encodes a control request:
//
//	{"id":<uint64>,"method":"...","params":{...}}
//
// A nil params value is encoded as an empty JSON object.
func MarshalRequest(id uint64, method string, params any) ([]byte, error) {
	if id == 0 {
		return nil, fmt.Errorf("%w: request id must be non-zero", ErrInvalidRPC)
	}
	if method == "" {
		return nil, fmt.Errorf("%w: request method is required", ErrInvalidRPC)
	}
	if params == nil {
		params = map[string]any{}
	}
	wire := struct {
		ID     uint64 `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params"`
	}{
		ID:     id,
		Method: method,
		Params: params,
	}
	data, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("%w: encode request: %w", ErrInvalidRPC, err)
	}
	if len(data) > MaxControlPayloadBytes {
		return nil, fmt.Errorf("%w: control payload %d exceeds %d bytes", ErrFrameTooLarge, len(data), MaxControlPayloadBytes)
	}
	return data, nil
}

// MarshalNotification encodes a control notification (a message without id):
//
//	{"method":"...","params":{...}}
func MarshalNotification(method string, params any) ([]byte, error) {
	if method == "" {
		return nil, fmt.Errorf("%w: notification method is required", ErrInvalidRPC)
	}
	if params == nil {
		params = map[string]any{}
	}
	wire := struct {
		Method string `json:"method"`
		Params any    `json:"params"`
	}{
		Method: method,
		Params: params,
	}
	data, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("%w: encode notification: %w", ErrInvalidRPC, err)
	}
	if len(data) > MaxControlPayloadBytes {
		return nil, fmt.Errorf("%w: control payload %d exceeds %d bytes", ErrFrameTooLarge, len(data), MaxControlPayloadBytes)
	}
	return data, nil
}

func parseRPCError(raw json.RawMessage) (*RPCError, error) {
	if !rawIsObject(raw) {
		return nil, fmt.Errorf("%w: error must be a non-null object", ErrInvalidRPC)
	}
	var rpcErr RPCError
	if err := json.Unmarshal(raw, &rpcErr); err != nil {
		return nil, fmt.Errorf("%w: invalid error object: %w", ErrInvalidRPC, err)
	}
	if rpcErr.OcuCode == "" {
		return nil, fmt.Errorf("%w: error.ocuCode is required", ErrInvalidRPC)
	}
	return &rpcErr, nil
}

type rawEnvelope struct {
	ID     *uint64         `json:"id"`
	Method *string         `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// UnmarshalMessage strictly parses a control JSON message and classifies it as
// "request", "response", or "notification".
//
// Request:      {"id":<uint64>,"method":"...","params":{...}}
// Response:     {"id":<uint64>,"result":{...}} or {"id":<uint64>,"error":{...}}
// Notification: {"method":"...","params":{...}}
//
// Payload must be valid UTF-8 (no BOM). id must be non-zero. params, when
// present, must be a JSON object. result must be a non-null JSON object and
// is mutually exclusive with error; exactly one of result/error must be
// present on responses. error.ocuCode is required.
func UnmarshalMessage(data []byte) (kind string, id uint64, method string, result json.RawMessage, params json.RawMessage, rpcErr *RPCError, err error) {
	if err := validateControlJSON(data); err != nil {
		return "", 0, "", nil, nil, nil, err
	}
	var env rawEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return "", 0, "", nil, nil, nil, fmt.Errorf("%w: decode message: %w", ErrBadControlJSON, err)
	}
	hasID := env.ID != nil
	hasMethod := env.Method != nil
	hasParams := len(env.Params) > 0
	hasResult := len(env.Result) > 0
	hasError := len(env.Error) > 0

	switch {
	case hasID && hasMethod:
		if hasResult || hasError {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: request must not contain result or error", ErrInvalidRPC)
		}
		if *env.ID == 0 {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: message id must be non-zero", ErrInvalidRPC)
		}
		if *env.Method == "" {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: message method is required", ErrInvalidRPC)
		}
		if hasParams && !rawIsObject(env.Params) {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: params must be an object", ErrInvalidRPC)
		}
		return "request", *env.ID, *env.Method, nil, env.Params, nil, nil

	case hasID:
		if hasParams {
			// Responses do not carry params; treat it as an unknown field is
			// allowed, so ignore it here rather than rejecting.
		}
		if hasResult && hasError {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: response must not contain both result and error", ErrInvalidRPC)
		}
		if !hasResult && !hasError {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: response must contain result or error", ErrInvalidRPC)
		}
		if *env.ID == 0 {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: message id must be non-zero", ErrInvalidRPC)
		}
		if hasResult {
			if rawIsNull(env.Result) || !rawIsObject(env.Result) {
				return "", 0, "", nil, nil, nil, fmt.Errorf("%w: result must be a non-null object", ErrInvalidRPC)
			}
			return "response", *env.ID, "", env.Result, nil, nil, nil
		}
		parsedErr, parseErr := parseRPCError(env.Error)
		if parseErr != nil {
			return "", 0, "", nil, nil, nil, parseErr
		}
		return "response", *env.ID, "", nil, nil, parsedErr, nil

	case hasMethod:
		if hasResult || hasError {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: notification must not contain result or error", ErrInvalidRPC)
		}
		if *env.Method == "" {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: message method is required", ErrInvalidRPC)
		}
		if hasParams && !rawIsObject(env.Params) {
			return "", 0, "", nil, nil, nil, fmt.Errorf("%w: params must be an object", ErrInvalidRPC)
		}
		return "notification", 0, *env.Method, nil, env.Params, nil, nil

	default:
		return "", 0, "", nil, nil, nil, fmt.Errorf("%w: message must contain id+method, id+result/error, or method", ErrInvalidRPC)
	}
}

// UnmarshalResponse strictly decodes a control response message.
// It returns result XOR rpcErr; when rpcErr is non-nil result is nil.
func UnmarshalResponse(data []byte) (id uint64, result json.RawMessage, rpcErr *RPCError, err error) {
	kind, msgID, _, msgResult, _, msgErr, err := UnmarshalMessage(data)
	if err != nil {
		return 0, nil, nil, err
	}
	if kind != "response" {
		return 0, nil, nil, fmt.Errorf("%w: expected response, got %s", ErrInvalidRPC, kind)
	}
	return msgID, msgResult, msgErr, nil
}

func cloneAny(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneStringMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = cloneAny(typed[i])
		}
		return out
	default:
		return v
	}
}

func cloneStringMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAny(v)
	}
	return out
}
