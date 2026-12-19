package overlay

import (
	"errors"
	"fmt"
)

// Stable machine-readable overlay domain error codes.
const (
	CodeInvalidDocument  = "overlay/invalid_document"
	CodeInvalidOperation = "overlay/invalid_operation"
	CodeLimitExceeded    = "overlay/limit_exceeded"
	CodeRevisionConflict = "overlay/revision_conflict"
	CodeDocumentNotFound = "overlay/document_not_found"
	CodeAnchorLost       = "overlay/anchor_lost"
	CodeInvalidCursor    = "overlay/invalid_cursor"
	CodeInvalidGeometry  = "overlay/invalid_geometry"
)

// Error is a machine-readable overlay domain error. It carries only field
// paths, counts and reasons; it never echoes annotation text or document
// payloads.
type Error struct {
	Code            string `json:"code"`
	Field           string `json:"field,omitempty"`
	Detail          string `json:"detail,omitempty"`
	CurrentRevision int64  `json:"currentRevision,omitempty"`
	WindowID        int64  `json:"windowId,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	msg := e.Code
	if e.Field != "" {
		msg += ": field " + e.Field
	}
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.Code == CodeRevisionConflict && e.CurrentRevision > 0 {
		msg += fmt.Sprintf(" (current revision %d)", e.CurrentRevision)
	}
	if e.Code == CodeAnchorLost && e.Reason != "" {
		msg += " (reason " + e.Reason + ")"
	}
	return msg
}

func newError(code, field, detail string) *Error {
	return &Error{Code: code, Field: field, Detail: detail}
}

func newErrorf(code, field, format string, args ...any) *Error {
	return &Error{Code: code, Field: field, Detail: fmt.Sprintf(format, args...)}
}

// CodeOf extracts the machine-readable code from err, or "" when err is nil or
// not an overlay domain error.
func CodeOf(err error) string {
	var oe *Error
	if errors.As(err, &oe) && oe != nil {
		return oe.Code
	}
	return ""
}

// HasCode reports whether err is an overlay domain error with code.
func HasCode(err error, code string) bool {
	return CodeOf(err) == code
}
