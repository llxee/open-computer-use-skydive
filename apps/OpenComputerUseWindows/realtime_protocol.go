package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"unicode/utf8"
)

const (
	RealtimeProfile                     = "io.opencomputeruse/realtime/v1"
	RealtimeSpecVersion                 = "0.1"
	JSONRPCVersion                      = "2.0"
	DefaultMaxControlMessageBytes       = 65536
	MaxSafeJSONInteger            int64 = 9007199254740991 // 2^53 - 1

	JSONRPCCodeParseError     = -32700
	JSONRPCCodeInvalidRequest = -32600
	JSONRPCCodeMethodNotFound = -32601
	JSONRPCCodeInvalidParams  = -32602
	JSONRPCCodeInternalError  = -32603
	JSONRPCCodeDomainError    = -32000
)

var (
	ErrEmptyFrame      = errors.New("protocol: empty control frame")
	ErrInvalidFrame    = errors.New("protocol: invalid control frame")
	ErrMessageTooLarge = errors.New("protocol: control message too large")
)

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

var nullJSON = []byte("null")

// EffectiveMaxControlMessageBytes returns min(sdpMaxMessageSize, 65536).
// A non-positive SDP value means the attribute was omitted or unusable, so
// the protocol default applies.
func EffectiveMaxControlMessageBytes(sdpMaxMessageSize int) int {
	if sdpMaxMessageSize <= 0 || sdpMaxMessageSize > DefaultMaxControlMessageBytes {
		return DefaultMaxControlMessageBytes
	}
	return sdpMaxMessageSize
}

func boundedControlMessageLimit(maxBytes int) int {
	return EffectiveMaxControlMessageBytes(maxBytes)
}

// RequestID is a validated JSON-RPC id: either an opaque string or a JSON
// integer in [0, 2^53-1]. The zero value and NullRequestID encode as null and
// are only valid in error responses.
type RequestID struct {
	raw json.RawMessage
}

func NullRequestID() RequestID {
	return RequestID{raw: append(json.RawMessage(nil), nullJSON...)}
}

func NewStringRequestID(value string) (RequestID, error) {
	if !utf8.ValidString(value) {
		return RequestID{}, fmt.Errorf("%w: request id is not valid UTF-8", ErrInvalidFrame)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return RequestID{}, fmt.Errorf("%w: encode request id: %v", ErrInvalidFrame, err)
	}
	return RequestID{raw: raw}, nil
}

func NewIntegerRequestID(value int64) (RequestID, error) {
	if value < 0 || value > MaxSafeJSONInteger {
		return RequestID{}, fmt.Errorf("%w: integer request id out of range", ErrInvalidFrame)
	}
	return RequestID{raw: json.RawMessage(strconv.FormatInt(value, 10))}, nil
}

func parseRequestID(raw []byte) (RequestID, error) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, nullJSON) {
		return RequestID{}, fmt.Errorf("%w: request id must be a string or safe integer", ErrInvalidFrame)
	}
	if b[0] == '"' {
		if !utf8.Valid(b) {
			return RequestID{}, fmt.Errorf("%w: request id is not valid UTF-8", ErrInvalidFrame)
		}
		if err := scanJSONStrings(b); err != nil {
			return RequestID{}, fmt.Errorf("%w: invalid string request id", ErrInvalidFrame)
		}
		// Decoding verifies the JSON string envelope after strict escape,
		// surrogate and control-character validation.
		var value string
		if err := json.Unmarshal(b, &value); err != nil {
			return RequestID{}, fmt.Errorf("%w: invalid string request id", ErrInvalidFrame)
		}
		return RequestID{raw: append(json.RawMessage(nil), b...)}, nil
	}
	if b[0] < '0' || b[0] > '9' {
		return RequestID{}, fmt.Errorf("%w: request id must be a string or safe integer", ErrInvalidFrame)
	}
	if b[0] == '0' && len(b) > 1 {
		return RequestID{}, fmt.Errorf("%w: request id has leading zero", ErrInvalidFrame)
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return RequestID{}, fmt.Errorf("%w: request id must be a JSON integer", ErrInvalidFrame)
		}
	}
	value, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || value < 0 || value > MaxSafeJSONInteger {
		return RequestID{}, fmt.Errorf("%w: integer request id out of range", ErrInvalidFrame)
	}
	return RequestID{raw: append(json.RawMessage(nil), b...)}, nil
}

func (id RequestID) MarshalJSON() ([]byte, error) {
	b := bytes.TrimSpace(id.raw)
	if len(b) == 0 {
		return append([]byte(nil), nullJSON...), nil
	}
	if bytes.Equal(b, nullJSON) {
		return append([]byte(nil), nullJSON...), nil
	}
	if _, err := parseRequestID(b); err != nil {
		return nil, err
	}
	return append([]byte(nil), b...), nil
}

func (id RequestID) RawJSON() json.RawMessage {
	b := bytes.TrimSpace(id.raw)
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return append(json.RawMessage(nil), b...)
}

func (id RequestID) IsNull() bool {
	b := bytes.TrimSpace(id.raw)
	return len(b) == 0 || bytes.Equal(b, nullJSON)
}

func (id RequestID) StringValue() (string, bool) {
	b := bytes.TrimSpace(id.raw)
	if len(b) == 0 || b[0] != '"' {
		return "", false
	}
	var value string
	if err := json.Unmarshal(b, &value); err != nil {
		return "", false
	}
	return value, true
}

func (id RequestID) IntValue() (int64, bool) {
	b := bytes.TrimSpace(id.raw)
	if len(b) == 0 || b[0] < '0' || b[0] > '9' {
		return 0, false
	}
	value, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || value < 0 || value > MaxSafeJSONInteger {
		return 0, false
	}
	return value, true
}

// ParamsShape identifies the JSON shape of a request or notification "params"
// member. Non-object params are still valid JSON-RPC framing; the raw value is
// preserved so method handlers can reject it with -32602
// protocol/invalid_params and details.field="params" (or deeper paths).
type ParamsShape string

const (
	ParamsShapeAbsent  ParamsShape = "absent"
	ParamsShapeNull    ParamsShape = "null"
	ParamsShapeObject  ParamsShape = "object"
	ParamsShapeArray   ParamsShape = "array"
	ParamsShapeString  ParamsShape = "string"
	ParamsShapeNumber  ParamsShape = "number"
	ParamsShapeBoolean ParamsShape = "boolean"
	ParamsShapeInvalid ParamsShape = "invalid"
)

func (shape ParamsShape) Present() bool {
	return shape != ParamsShapeAbsent && shape != ParamsShapeInvalid
}

func (shape ParamsShape) IsObject() bool {
	return shape == ParamsShapeObject
}

// ClassifyParams returns the JSON shape of a params member. An omitted params
// member (empty or whitespace-only raw value) is ParamsShapeAbsent; a present
// JSON null is ParamsShapeNull.
func ClassifyParams(raw json.RawMessage) ParamsShape {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ParamsShapeAbsent
	}
	switch trimmed[0] {
	case '{':
		return ParamsShapeObject
	case '[':
		return ParamsShapeArray
	case '"':
		return ParamsShapeString
	case 't', 'f':
		return ParamsShapeBoolean
	case 'n':
		if bytes.Equal(trimmed, nullJSON) {
			return ParamsShapeNull
		}
	default:
		if (trimmed[0] >= '0' && trimmed[0] <= '9') || trimmed[0] == '-' {
			return ParamsShapeNumber
		}
	}
	return ParamsShapeInvalid
}

type RPCRequest struct {
	JSONRPC     string          `json:"jsonrpc"`
	ID          RequestID       `json:"id"`
	Method      string          `json:"method"`
	Params      json.RawMessage `json:"params,omitempty"`
	ParamsShape ParamsShape     `json:"-"`
}

type RPCNotification struct {
	JSONRPC     string          `json:"jsonrpc"`
	Method      string          `json:"method"`
	Params      json.RawMessage `json:"params,omitempty"`
	ParamsShape ParamsShape     `json:"-"`
}

type RPCErrorData struct {
	OcuCode   string         `json:"ocuCode"`
	Retryable bool           `json:"retryable"`
	Outcome   string         `json:"outcome,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

type RPCError struct {
	Code    int          `json:"code"`
	Message string       `json:"message"`
	Data    RPCErrorData `json:"data"`
}

type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      RequestID `json:"id"`
	Result  any       `json:"result"`
	Error   *RPCError `json:"error,omitempty"`
	// ResultPresent explicitly marks a result even when Result is nil or a
	// typed nil, which encodes as JSON null (a valid JSON-RPC result value).
	ResultPresent bool `json:"-"`
}

func (response RPCResponse) resultPresent() (bool, error) {
	hasExplicitResult := response.ResultPresent || response.Result != nil
	if response.Error != nil {
		if hasExplicitResult {
			return false, fmt.Errorf("%w: response cannot contain both result and error", ErrInvalidFrame)
		}
		return false, nil
	}
	if response.ResultPresent {
		return true, nil
	}
	if response.Result == nil {
		return false, fmt.Errorf("%w: response must contain result or error", ErrInvalidFrame)
	}
	if isTypedNilResult(response.Result) {
		return false, fmt.Errorf("%w: typed-nil result requires ResultPresent to encode JSON null", ErrInvalidFrame)
	}
	return true, nil
}

func isTypedNilResult(result any) bool {
	value := reflect.ValueOf(result)
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func (response RPCResponse) MarshalJSON() ([]byte, error) {
	hasResult, err := response.resultPresent()
	if err != nil {
		return nil, err
	}
	if hasResult {
		return json.Marshal(struct {
			JSONRPC string    `json:"jsonrpc"`
			ID      RequestID `json:"id"`
			Result  any       `json:"result"`
		}{
			JSONRPC: response.JSONRPC,
			ID:      response.ID,
			Result:  response.Result,
		})
	}
	return json.Marshal(struct {
		JSONRPC string    `json:"jsonrpc"`
		ID      RequestID `json:"id"`
		Error   *RPCError `json:"error"`
	}{
		JSONRPC: response.JSONRPC,
		ID:      response.ID,
		Error:   response.Error,
	})
}

// ControlFrame is exactly one decoded JSON-RPC 2.0 request or notification.
type ControlFrame struct {
	Request      *RPCRequest
	Notification *RPCNotification
}

func NewErrorResponse(id RequestID, code int, message, ocuCode string, retryable bool, details map[string]any) RPCResponse {
	if id.IsNull() {
		id = NullRequestID()
	}
	return RPCResponse{
		JSONRPC: JSONRPCVersion,
		ID:      id,
		Error: &RPCError{
			Code:    code,
			Message: message,
			Data: RPCErrorData{
				OcuCode:   ocuCode,
				Retryable: retryable,
				Details:   details,
			},
		},
	}
}

func InvalidFrameErrorResponse() RPCResponse {
	return NewErrorResponse(NullRequestID(), JSONRPCCodeParseError, "Invalid frame", "protocol/invalid_frame", false, nil)
}

func MessageTooLargeErrorResponse() RPCResponse {
	return NewErrorResponse(NullRequestID(), JSONRPCCodeInvalidRequest, "Message too large", "protocol/message_too_large", false, nil)
}

// ParseControlFrame validates one bounded, LF-terminated line frame (CRLF is
// also allowed). All protocol frames, including DataChannel payloads, must
// retain their line terminator; callers must not strip it. The terminator bytes
// are included in the budget check, and every other raw LF/CR, BOM, invalid
// UTF-8, unterminated frame and non-single-object JSON is rejected. Any valid
// JSON value in "params" is preserved as frame-valid JSON-RPC (including null,
// array and scalar shapes); method handlers own schema validation and must
// return protocol/invalid_params with field paths for non-object params.
func ParseControlFrame(data []byte, maxBytes int) (ControlFrame, error) {
	limit := boundedControlMessageLimit(maxBytes)
	if len(data) > limit {
		return ControlFrame{}, ErrMessageTooLarge
	}
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return ControlFrame{}, fmt.Errorf("%w: UTF-8 BOM is not allowed", ErrInvalidFrame)
	}
	if len(data) == 0 || data[len(data)-1] != '\n' {
		return ControlFrame{}, fmt.Errorf("%w: frame must be terminated by LF or CRLF", ErrInvalidFrame)
	}

	payload := data[:len(data)-1]
	if len(payload) > 0 && payload[len(payload)-1] == '\r' {
		payload = payload[:len(payload)-1]
	}
	if bytes.IndexByte(payload, '\n') >= 0 || bytes.IndexByte(payload, '\r') >= 0 {
		return ControlFrame{}, fmt.Errorf("%w: frame must be a single line", ErrInvalidFrame)
	}
	if len(bytes.Trim(payload, " \t")) == 0 {
		return ControlFrame{}, ErrEmptyFrame
	}

	obj, err := decodeJSONObject(payload)
	if err != nil {
		return ControlFrame{}, err
	}
	for key := range obj {
		switch key {
		case "jsonrpc", "id", "method", "params":
		default:
			return ControlFrame{}, fmt.Errorf("%w: unexpected envelope field %q", ErrInvalidFrame, key)
		}
	}

	rawVersion, ok := obj["jsonrpc"]
	if !ok {
		return ControlFrame{}, fmt.Errorf("%w: missing jsonrpc", ErrInvalidFrame)
	}
	var version string
	if err := json.Unmarshal(rawVersion, &version); err != nil || version != JSONRPCVersion {
		return ControlFrame{}, fmt.Errorf("%w: jsonrpc must be %q", ErrInvalidFrame, JSONRPCVersion)
	}

	rawMethod, ok := obj["method"]
	if !ok {
		return ControlFrame{}, fmt.Errorf("%w: missing method", ErrInvalidFrame)
	}
	var method string
	if err := json.Unmarshal(rawMethod, &method); err != nil || method == "" || !utf8.ValidString(method) {
		return ControlFrame{}, fmt.Errorf("%w: method must be a non-empty string", ErrInvalidFrame)
	}

	var params json.RawMessage
	paramsShape := ParamsShapeAbsent
	if rawParams, ok := obj["params"]; ok {
		trimmed := bytes.TrimSpace(rawParams)
		if len(trimmed) == 0 {
			return ControlFrame{}, fmt.Errorf("%w: empty params value", ErrInvalidFrame)
		}
		paramsShape = ClassifyParams(trimmed)
		if paramsShape == ParamsShapeInvalid {
			return ControlFrame{}, fmt.Errorf("%w: malformed params value", ErrInvalidFrame)
		}
		params = append(json.RawMessage(nil), trimmed...)
	}

	if rawID, ok := obj["id"]; ok {
		id, err := parseRequestID(rawID)
		if err != nil {
			return ControlFrame{}, err
		}
		return ControlFrame{Request: &RPCRequest{
			JSONRPC:     JSONRPCVersion,
			ID:          id,
			Method:      method,
			Params:      params,
			ParamsShape: paramsShape,
		}}, nil
	}
	return ControlFrame{Notification: &RPCNotification{
		JSONRPC:     JSONRPCVersion,
		Method:      method,
		Params:      params,
		ParamsShape: paramsShape,
	}}, nil
}

// EncodeControlFrame serializes one JSON object as a single LF-terminated line
// and rejects the frame if the line terminator pushes it over maxBytes.
func EncodeControlFrame(value any, maxBytes int) ([]byte, error) {
	limit := boundedControlMessageLimit(maxBytes)
	if err := validateOutboundValue(reflect.ValueOf(value), 0); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("%w: encode JSON: %v", ErrInvalidFrame, err)
	}
	if _, err := decodeJSONObject(raw); err != nil {
		return nil, err
	}
	if len(raw)+1 > limit {
		return nil, ErrMessageTooLarge
	}
	frame := make([]byte, 0, len(raw)+1)
	frame = append(frame, raw...)
	frame = append(frame, '\n')
	return frame, nil
}

func EncodeRPCRequest(request RPCRequest, maxBytes int) ([]byte, error) {
	if request.JSONRPC != JSONRPCVersion {
		return nil, fmt.Errorf("%w: jsonrpc must be %q", ErrInvalidFrame, JSONRPCVersion)
	}
	if request.Method == "" || !utf8.ValidString(request.Method) {
		return nil, fmt.Errorf("%w: method must be a non-empty UTF-8 string", ErrInvalidFrame)
	}
	if _, err := parseRequestID(request.ID.raw); err != nil {
		return nil, err
	}
	if err := validateParamsObject(request.Params); err != nil {
		return nil, err
	}
	return EncodeControlFrame(request, maxBytes)
}

func EncodeRPCNotification(notification RPCNotification, maxBytes int) ([]byte, error) {
	if notification.JSONRPC != JSONRPCVersion {
		return nil, fmt.Errorf("%w: jsonrpc must be %q", ErrInvalidFrame, JSONRPCVersion)
	}
	if notification.Method == "" || !utf8.ValidString(notification.Method) {
		return nil, fmt.Errorf("%w: method must be a non-empty UTF-8 string", ErrInvalidFrame)
	}
	if err := validateParamsObject(notification.Params); err != nil {
		return nil, err
	}
	return EncodeControlFrame(notification, maxBytes)
}

func EncodeRPCResponse(response RPCResponse, maxBytes int) ([]byte, error) {
	if response.JSONRPC != JSONRPCVersion {
		return nil, fmt.Errorf("%w: jsonrpc must be %q", ErrInvalidFrame, JSONRPCVersion)
	}
	hasResult, err := response.resultPresent()
	if err != nil {
		return nil, err
	}
	if hasResult {
		if _, err := parseRequestID(response.ID.raw); err != nil {
			return nil, err
		}
	} else {
		if !response.ID.IsNull() {
			if _, err := parseRequestID(response.ID.raw); err != nil {
				return nil, err
			}
		}
		if response.Error.Data.OcuCode == "" {
			return nil, fmt.Errorf("%w: error response requires data.ocuCode", ErrInvalidFrame)
		}
		switch response.Error.Data.Outcome {
		case "", "not_started", "delivered", "partial", "unknown":
		default:
			return nil, fmt.Errorf("%w: invalid error outcome", ErrInvalidFrame)
		}
	}
	return EncodeControlFrame(response, maxBytes)
}

func validateParamsObject(params json.RawMessage) error {
	if len(params) == 0 {
		return nil
	}
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("%w: params must be a JSON object", ErrInvalidFrame)
	}
	return validateRawJSONValue(trimmed)
}

// ControlFrameReader reads LF/CRLF frames with a strict byte budget. Oversized
// lines are drained through their terminator without buffering them, so the
// stream can continue at the next frame.
type ControlFrameReader struct {
	reader   *bufio.Reader
	maxBytes int
}

func NewControlFrameReader(reader io.Reader, maxBytes int) *ControlFrameReader {
	return &ControlFrameReader{
		reader:   bufio.NewReader(reader),
		maxBytes: boundedControlMessageLimit(maxBytes),
	}
}

func (r *ControlFrameReader) ReadFrame() ([]byte, error) {
	for {
		line, err := r.readLineBounded()
		if err != nil {
			return nil, err
		}
		if isBlankControlLine(line) {
			continue
		}
		return line, nil
	}
}

func (r *ControlFrameReader) readLineBounded() ([]byte, error) {
	var line []byte
	for {
		fragment, err := r.reader.ReadSlice('\n')
		if len(line)+len(fragment) > r.maxBytes {
			for err == bufio.ErrBufferFull {
				_, err = r.reader.ReadSlice('\n')
			}
			if err != nil && err != io.EOF {
				return nil, err
			}
			return nil, ErrMessageTooLarge
		}
		line = append(line, fragment...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == nil {
			return line, nil
		}
		if err == io.EOF {
			if len(line) == 0 {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("%w: incomplete frame at EOF", ErrInvalidFrame)
		}
		return nil, err
	}
}

func isBlankControlLine(line []byte) bool {
	b := line
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
		if len(b) > 0 && b[len(b)-1] == '\r' {
			b = b[:len(b)-1]
		}
	}
	return len(bytes.Trim(b, " \t")) == 0
}

func decodeJSONObject(data []byte) (map[string]json.RawMessage, error) {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return nil, fmt.Errorf("%w: UTF-8 BOM is not allowed", ErrInvalidFrame)
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%w: invalid UTF-8", ErrInvalidFrame)
	}
	if err := scanJSONStrings(data); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidFrame, err)
	}
	trimmed := bytes.Trim(data, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: frame must be a single JSON object", ErrInvalidFrame)
	}
	if err := validateUniqueJSONKeys(trimmed); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidFrame, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var object map[string]json.RawMessage
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, fmt.Errorf("%w: malformed JSON object", ErrInvalidFrame)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing content after JSON object", ErrInvalidFrame)
	}
	return object, nil
}

func validateRawJSONValue(data []byte) error {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return fmt.Errorf("%w: UTF-8 BOM is not allowed", ErrInvalidFrame)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("%w: invalid UTF-8", ErrInvalidFrame)
	}
	if err := scanJSONStrings(data); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidFrame, err)
	}
	if err := validateUniqueJSONKeys(data); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidFrame, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return fmt.Errorf("%w: malformed JSON value", ErrInvalidFrame)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("%w: trailing content after JSON value", ErrInvalidFrame)
	}
	return nil
}

const maxJSONNestingDepth = 256

// validateUniqueJSONKeys walks every object and array value recursively and
// rejects duplicate object keys based on their decoded JSON string values.
// This prevents duplicate fields from smuggling or overriding parameters.
func validateUniqueJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := validateUniqueJSONValueTokens(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing content after JSON value")
	}
	return nil
}

func validateUniqueJSONValueTokens(decoder *json.Decoder, depth int) error {
	if depth > maxJSONNestingDepth {
		return errors.New("JSON nesting is too deep")
	}
	token, err := decoder.Token()
	if err != nil {
		return errors.New("malformed JSON value")
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return errors.New("malformed JSON object")
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("malformed JSON object key")
			}
			if _, exists := seen[key]; exists {
				return errors.New("duplicate JSON object key")
			}
			seen[key] = struct{}{}
			if err := validateUniqueJSONValueTokens(decoder, depth+1); err != nil {
				return err
			}
		}
		endToken, err := decoder.Token()
		if err != nil {
			return errors.New("malformed JSON object")
		}
		if endDelimiter, ok := endToken.(json.Delim); !ok || endDelimiter != '}' {
			return errors.New("malformed JSON object")
		}
	case '[':
		for decoder.More() {
			if err := validateUniqueJSONValueTokens(decoder, depth+1); err != nil {
				return err
			}
		}
		endToken, err := decoder.Token()
		if err != nil {
			return errors.New("malformed JSON array")
		}
		if endDelimiter, ok := endToken.(json.Delim); !ok || endDelimiter != ']' {
			return errors.New("malformed JSON array")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}

func validateOutboundValue(value reflect.Value, depth int) error {
	if depth > 64 {
		return fmt.Errorf("%w: outbound value is nested too deeply", ErrInvalidFrame)
	}
	if !value.IsValid() {
		return nil
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if value.IsNil() {
			return nil
		}
		return validateOutboundValue(value.Elem(), depth+1)
	case reflect.String:
		if !utf8.ValidString(value.String()) {
			return fmt.Errorf("%w: outbound string is not valid UTF-8", ErrInvalidFrame)
		}
		return nil
	case reflect.Map:
		if value.IsNil() {
			return nil
		}
		iter := value.MapRange()
		for iter.Next() {
			key := iter.Key()
			if key.Kind() == reflect.String && !utf8.ValidString(key.String()) {
				return fmt.Errorf("%w: outbound map key is not valid UTF-8", ErrInvalidFrame)
			}
			if err := validateOutboundValue(iter.Value(), depth+1); err != nil {
				return err
			}
		}
		return nil
	case reflect.Slice, reflect.Array:
		if value.Kind() == reflect.Slice && value.IsNil() {
			return nil
		}
		if value.Type() == rawMessageType {
			raw := value.Bytes()
			if len(raw) > 0 {
				if err := validateRawJSONValue(raw); err != nil {
					return err
				}
			}
			return nil
		}
		for i := 0; i < value.Len(); i++ {
			if err := validateOutboundValue(value.Index(i), depth+1); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
		typ := value.Type()
		for i := 0; i < value.NumField(); i++ {
			if typ.Field(i).PkgPath != "" {
				continue
			}
			if err := validateOutboundValue(value.Field(i), depth+1); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

// scanJSONStrings rejects invalid string escapes, lone UTF-16 surrogates and
// unescaped C0 controls. The surrounding byte slice must already be valid UTF-8.
func scanJSONStrings(data []byte) error {
	for i := 0; i < len(data); {
		if data[i] != '"' {
			i++
			continue
		}
		next, err := scanJSONString(data, i)
		if err != nil {
			return err
		}
		i = next
	}
	return nil
}

func scanJSONString(data []byte, start int) (int, error) {
	i := start + 1
	for i < len(data) {
		c := data[i]
		if c == '"' {
			return i + 1, nil
		}
		if c < 0x20 {
			return 0, errors.New("unescaped C0 control character in string")
		}
		if c != '\\' {
			i++
			continue
		}
		i++
		if i >= len(data) {
			return 0, errors.New("unterminated escape in string")
		}
		switch data[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			value, next, err := parseHex4(data, i+1)
			if err != nil {
				return 0, err
			}
			i = next
			if value >= 0xD800 && value <= 0xDBFF {
				if i+2 > len(data) || data[i] != '\\' || data[i+1] != 'u' {
					return 0, errors.New("unpaired high surrogate in string")
				}
				low, nextLow, err := parseHex4(data, i+2)
				if err != nil {
					return 0, err
				}
				if low < 0xDC00 || low > 0xDFFF {
					return 0, errors.New("unpaired high surrogate in string")
				}
				i = nextLow
			} else if value >= 0xDC00 && value <= 0xDFFF {
				return 0, errors.New("unpaired low surrogate in string")
			}
		default:
			return 0, errors.New("invalid escape in string")
		}
	}
	return 0, errors.New("unterminated string")
}

func parseHex4(data []byte, start int) (uint16, int, error) {
	if start+4 > len(data) {
		return 0, 0, errors.New("short unicode escape in string")
	}
	var value uint16
	for i := 0; i < 4; i++ {
		c := data[start+i]
		var digit uint16
		switch {
		case c >= '0' && c <= '9':
			digit = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			digit = uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			digit = uint16(c-'A') + 10
		default:
			return 0, 0, errors.New("invalid unicode escape in string")
		}
		value = value<<4 | digit
	}
	return value, start + 4, nil
}
