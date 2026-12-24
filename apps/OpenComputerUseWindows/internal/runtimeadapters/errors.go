package runtimeadapters

import (
	"errors"
	"fmt"
	"strings"
)

// Stable, non-sensitive error codes produced by this package. Server-side
// codes that are surfaced unchanged keep their protocol spelling.
const (
	// CodeInvalidParams indicates a request or input object that cannot be
	// mapped onto the runtime protocol or localstate model.
	CodeInvalidParams = "runtimeadapters/invalid_params"
	// CodeMalformedResponse indicates a runtime response or notification that
	// does not match the expected schema.
	CodeMalformedResponse = "runtimeadapters/malformed_response"
	// CodeInvalidUnicode indicates a string containing invalid UTF-8 that would
	// otherwise be silently replaced during JSON serialization.
	CodeInvalidUnicode = "runtimeadapters/invalid_unicode"
	// CodeUnsupported indicates an operation this adapter cannot perform.
	CodeUnsupported = "runtimeadapters/unsupported"
	// CodeTransport indicates a transport-level RPC failure whose server code
	// is not one of the known protocol codes.
	CodeTransport = "runtimeadapters/transport_error"
	// CodeClosed indicates the adapter or its notification stream is closed.
	CodeClosed = "runtimeadapters/closed"
	// CodeImagesUnavailable mirrors the runtime's images/unavailable error.
	CodeImagesUnavailable = "images/unavailable"
	// CodePayloadTooLarge indicates image or payload data exceeding a local
	// bound. It is rejected before or during decoding and never truncated.
	CodePayloadTooLarge = "media/payload_too_large"
)

// Sentinel errors wrapped by Error values so callers can use errors.Is.
var (
	ErrInvalidParams      = errors.New("runtimeadapters: invalid params")
	ErrMalformedResponse  = errors.New("runtimeadapters: malformed response")
	ErrInvalidUnicode     = errors.New("runtimeadapters: invalid unicode")
	ErrUnsupported        = errors.New("runtimeadapters: unsupported")
	ErrTransport          = errors.New("runtimeadapters: transport error")
	ErrClosed             = errors.New("runtimeadapters: adapter closed")
	ErrImagesUnavailable  = errors.New("runtimeadapters: images unavailable")
	ErrPayloadTooLarge    = errors.New("runtimeadapters: payload too large")
	ErrConsentUnavailable = errors.New("runtimeadapters: consent unavailable")
)

// Error is a structured, redacted adapter error. Message never contains raw
// action payloads, image bytes or server response bodies; the wrapped Err may
// carry the original cause for errors.Is/errors.As inspections.
type Error struct {
	Code    string
	Message string
	Err     error
}

// Error implements the error interface without printing the wrapped cause.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	code := e.Code
	if code == "" {
		code = "runtimeadapters/error"
	}
	if e.Message == "" {
		return code
	}
	return code + ": " + e.Message
}

// Unwrap exposes the wrapped sentinel/cause to errors.Is and errors.As.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Temporary reports whether the failure is safe for a bounded read-only retry
// (Observe or image pulls). Only CodeTransport is treated as transient; invalid
// params, malformed/unicode/unsupported responses, closed adapters, unavailable
// images and oversized payloads are deterministic and are never retried.
func (e *Error) Temporary() bool {
	if e == nil {
		return false
	}
	return e.Code == CodeTransport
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

// ErrorCode extracts the structured code from err. It understands this
// package's *Error as well as transport errors exposing ErrorCode() string or
// Code() string.
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e.Code
	}
	return serverErrorCode(err)
}

func serverErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e.Code
	}
	var withErrorCode interface{ ErrorCode() string }
	if errors.As(err, &withErrorCode) {
		if code := withErrorCode.ErrorCode(); code != "" {
			return code
		}
	}
	var withCode interface{ Code() string }
	if errors.As(err, &withCode) {
		return withCode.Code()
	}
	return ""
}

func joinCause(sentinel, cause error) error {
	switch {
	case sentinel != nil && cause != nil:
		return errors.Join(sentinel, cause)
	case sentinel != nil:
		return sentinel
	default:
		return cause
	}
}

func invalidParamsf(format string, args ...any) *Error {
	return &Error{
		Code:    CodeInvalidParams,
		Message: fmt.Sprintf(format, args...),
		Err:     ErrInvalidParams,
	}
}

func malformedf(format string, args ...any) *Error {
	return &Error{
		Code:    CodeMalformedResponse,
		Message: fmt.Sprintf(format, args...),
		Err:     ErrMalformedResponse,
	}
}

func invalidUnicodef(format string, args ...any) *Error {
	return &Error{
		Code:    CodeInvalidUnicode,
		Message: fmt.Sprintf(format, args...),
		Err:     ErrInvalidUnicode,
	}
}

func payloadTooLargef(format string, args ...any) *Error {
	return &Error{
		Code:    CodePayloadTooLarge,
		Message: fmt.Sprintf(format, args...),
		Err:     ErrPayloadTooLarge,
	}
}

func closedf(format string, args ...any) *Error {
	return &Error{
		Code:    CodeClosed,
		Message: fmt.Sprintf(format, args...),
		Err:     ErrClosed,
	}
}

// wrapCallError converts a transport Call error into a redacted adapter error.
// The original error stays reachable through errors.Is/errors.As; its message
// is not included in Error.Message.
func wrapCallError(method string, err error) error {
	if err == nil {
		return nil
	}
	var existing *Error
	if errors.As(err, &existing) && existing != nil {
		return existing
	}
	code := serverErrorCode(err)
	message := err.Error()
	if code == CodeImagesUnavailable || code == "images/unavailable" ||
		strings.Contains(strings.ToLower(message), "images/unavailable") {
		return &Error{
			Code:    CodeImagesUnavailable,
			Message: "image pull unavailable",
			Err:     joinCause(ErrImagesUnavailable, err),
		}
	}
	if code == CodePayloadTooLarge {
		return &Error{
			Code:    CodePayloadTooLarge,
			Message: "payload exceeds local bound",
			Err:     joinCause(ErrPayloadTooLarge, err),
		}
	}
	label := "transport call failed"
	if method != "" {
		label = method + " call failed"
	}
	return &Error{
		Code:    CodeTransport,
		Message: label,
		Err:     joinCause(ErrTransport, err),
	}
}

func wrapStoreError(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("runtimeadapters: %s: %w", op, err)
}
