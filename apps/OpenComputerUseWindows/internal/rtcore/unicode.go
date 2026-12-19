// Package rtcore implements the pure-Go core of the skydive realtime
// protocol v0.1: Unicode normalization, canonical JSON and action digests,
// action schema validation/normalization, and NDJSON line buffering.
//
// It has no dependency on Windows, the runtime process, or any real input or
// media subsystem.
package rtcore

import (
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NormalizeNFC returns s normalized to Unicode NFC. Callers that must reject
// invalid UTF-8 should validate with ValidUTF8String or the schema/canonical
// encoders first.
func NormalizeNFC(s string) string {
	return norm.NFC.String(s)
}

// ValidUTF8String reports whether s is valid UTF-8. A Go string cannot contain
// lone surrogate code units, but it can contain invalid UTF-8 byte sequences
// (including UTF-8 encodings of surrogate code points), which this rejects.
func ValidUTF8String(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r >= 0xD800 && r <= 0xDFFF {
			return false
		}
	}
	return true
}

// ScalarLen returns the number of Unicode scalar values in s. Invalid UTF-8
// bytes are each counted as one replacement scalar, matching
// utf8.RuneCountInString.
func ScalarLen(s string) int {
	return utf8.RuneCountInString(s)
}

// TruncateScalars truncates s to at most max Unicode scalar values without
// splitting a UTF-8 encoding. The boolean result reports whether truncation
// occurred. A non-positive max yields an empty string (and truncated=true iff s
// is non-empty).
func TruncateScalars(s string, max int) (out string, truncated bool) {
	if s == "" {
		return "", false
	}
	if max <= 0 {
		return "", true
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i], true
		}
		count++
	}
	return s, false
}
