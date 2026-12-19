package rtcore

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// DefaultMaxLineBytes is the default per-line / pending-buffer limit used when
// no positive maxBytes is supplied to NewLineBuffer.
const DefaultMaxLineBytes = 65536

// OcuCodeInvalidUTF8 is the ocuCode used when an actions.append delta contains
// invalid Unicode/UTF-8.
const OcuCodeInvalidUTF8 = "action/invalid_utf8"

// ErrInvalidUTF8 is returned by LineBuffer.Append when the delta is not a
// valid UTF-8 string (including UTF-8 encoded surrogate code points or a
// multi-byte scalar split across append calls).
var ErrInvalidUTF8 = errors.New(OcuCodeInvalidUTF8)

// LineBuffer incrementally splits NDJSON action stream deltas into lines.
//
// Rules:
//   - delta must be a valid UTF-8 Go string; otherwise Append returns an error
//     wrapping ErrInvalidUTF8 and leaves the buffer unchanged.
//   - Lines are split on LF. One trailing CR before LF is stripped (CRLF).
//   - Empty or whitespace-only lines (space, tab, CR after LF removal) are
//     ignored.
//   - The unfinished tail is retained across calls.
//   - maxBytes bounds a single raw line including its LF/CRLF terminator and
//     bounds the pending unfinished buffer. Exceeding it sets overflow, discards
//     the buffer without returning a truncated line, and makes subsequent
//     Append calls report overflow=true until the caller stops the stream.
//   - Lines completed before an overflowing line within the same Append call
//     are returned.
//
// Callers finish a stream with HasNonBlankRemainder (a non-blank remainder
// means an incomplete line) and TakeRemainder to retrieve/clear it.
type LineBuffer struct {
	maxBytes   int
	pending    []byte
	overflowed bool
}

// NewLineBuffer creates a LineBuffer with the given maxBytes limit. A
// non-positive limit selects DefaultMaxLineBytes.
func NewLineBuffer(maxBytes int) *LineBuffer {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxLineBytes
	}
	return &LineBuffer{maxBytes: maxBytes}
}

// Append adds delta to the pending buffer and returns all complete non-blank
// lines. overflow is true if a line or the pending tail exceeded maxBytes; the
// oversized line is never returned or truncated. err wraps ErrInvalidUTF8 if
// delta is not valid UTF-8.
func (b *LineBuffer) Append(delta string) (lines []string, overflow bool, err error) {
	if !ValidUTF8String(delta) {
		return nil, false, fmt.Errorf("%w: delta is not a valid UTF-8 string", ErrInvalidUTF8)
	}
	if b.maxBytes <= 0 {
		b.maxBytes = DefaultMaxLineBytes
	}
	if b.overflowed {
		return nil, true, nil
	}
	b.pending = append(b.pending, delta...)
	for {
		index := bytes.IndexByte(b.pending, '\n')
		if index < 0 {
			break
		}
		rawLen := index + 1
		if rawLen > b.maxBytes {
			b.pending = nil
			b.overflowed = true
			return lines, true, nil
		}
		line := string(b.pending[:index])
		b.pending = b.pending[rawLen:]
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		if isBlankLine(line) {
			continue
		}
		lines = append(lines, line)
	}
	if len(b.pending) > b.maxBytes {
		b.pending = nil
		b.overflowed = true
		return lines, true, nil
	}
	if len(b.pending) == 0 {
		b.pending = nil
	}
	return lines, false, nil
}

func isBlankLine(line string) bool {
	return len(strings.Trim(line, " \t\r")) == 0
}

// HasNonBlankRemainder reports whether the unfinished tail contains any
// non-whitespace (space, tab, CR) content. It does not clear the buffer.
func (b *LineBuffer) HasNonBlankRemainder() bool {
	return !isBlankLine(string(b.pending))
}

// TakeRemainder returns the raw unfinished tail (without trailing LF, as no LF
// is present) and clears the buffer.
func (b *LineBuffer) TakeRemainder() string {
	remainder := string(b.pending)
	b.pending = nil
	return remainder
}
