package rtproto

import (
	"errors"
	"strings"
)

// Structured protocol-boundary error codes produced by this package.
const (
	// CodeInvalidParams indicates a malformed request parameter object, such as
	// an unknown field, a trailing JSON value, or a non-integer number.
	CodeInvalidParams = "protocol/invalid_params"
	// CodeInvalidTransferPlan indicates an invalid chunked image transfer plan
	// request, such as a non-positive maxChunkBytes.
	CodeInvalidTransferPlan = "media/invalid_transfer_plan"
)

// Error is the structured error type returned by this package for contract
// validation failures. Domain validation errors from rtmedia are returned
// unchanged (or wrapped) so callers can use errors.Is / rtmedia.ErrorCode.
type Error struct {
	Code    string         `json:"code"`
	Field   string         `json:"field,omitempty"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "rtproto: error"
	}
	var b strings.Builder
	if e.Code != "" {
		b.WriteString(e.Code)
	} else {
		b.WriteString("rtproto/error")
	}
	if e.Field != "" {
		b.WriteString(" [")
		b.WriteString(e.Field)
		b.WriteString("]")
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	return b.String()
}

// Is matches errors with the same structured Code.
func (e *Error) Is(target error) bool {
	if e == nil || target == nil {
		return false
	}
	t, ok := target.(*Error)
	if !ok || t == nil {
		return false
	}
	return t.Code != "" && e.Code == t.Code
}

// ErrorCode extracts the structured code from err, or "" when err is not an
// *Error. Domain rtmedia errors are not inspected here.
func ErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e.Code
	}
	return ""
}

func newError(code, field, message string, details map[string]any) *Error {
	return &Error{
		Code:    code,
		Field:   field,
		Message: message,
		Details: details,
	}
}
