package agentopenai

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

// Opt-in sidecar logging bounds. The sidecar is disabled by default (empty
// path), only records provider-returned plaintext reasoning_content chunks,
// never logs reasoning_details or prompts, and is truncated/rotated when the
// local debug file reaches the cap.
//
//   - per chunk: at most 8 KiB after redaction
//   - per provider request (one decision step): at most 256 KiB
//   - sidecar file: reset to empty when the next entry would exceed 5 MiB
const (
	maxReasoningLogChunkBytes   = 8 << 10
	maxReasoningLogRequestBytes = 256 << 10
	maxReasoningLogFileBytes    = 5 << 20
)

// reasoningLog appends redacted provider-returned reasoning_content chunks to
// a separate local debug file. Writes are serialized and best-effort: any file
// error is ignored so diagnostic logging never affects model streaming.
type reasoningLog struct {
	path string
	now  func() time.Time

	mu               sync.Mutex
	credential       string
	stepOpen         bool
	requestBytes     int
	requestTruncated bool
	dirEnsured       bool
}

func newReasoningLog(path string) *reasoningLog {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	return &reasoningLog{path: path, now: time.Now}
}

// BeginStep starts a new provider request boundary and carries the per-request
// credential used to scrub known secret values. A header line is written only
// when the step actually emits a non-empty reasoning_content delta.
func (l *reasoningLog) BeginStep(credential string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.credential = credential
	l.stepOpen = false
	l.requestBytes = 0
	l.requestTruncated = false
}

// WriteDelta appends one non-empty provider delta.reasoning_content chunk.
// It redacts registered secrets and common credential patterns before writing.
func (l *reasoningLog) WriteDelta(delta string) {
	if l == nil || delta == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	redacted := agentbackend.RedactString(delta, l.credential)
	if redacted == "" {
		return
	}
	now := l.now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	if !l.stepOpen {
		l.stepOpen = true
		l.appendLocked(fmt.Sprintf("=== reasoning_content step %s (SENSITIVE local debug log: provider-returned plaintext may contain personal/task/UI info) ===", stamp), now)
	}
	if l.requestBytes >= maxReasoningLogRequestBytes {
		if !l.requestTruncated {
			l.requestTruncated = true
			l.appendLocked(fmt.Sprintf("[%s] ... [reasoning_content log truncated at %d bytes for this step] ...", stamp, maxReasoningLogRequestBytes), now)
		}
		return
	}
	limit := len(redacted)
	if limit > maxReasoningLogChunkBytes {
		limit = maxReasoningLogChunkBytes
	}
	if remaining := maxReasoningLogRequestBytes - l.requestBytes; limit > remaining {
		limit = remaining
	}
	text := sanitizeReasoningLogText(truncateReasoningLogText(redacted, limit))
	if text == "" {
		return
	}
	l.requestBytes += len(text)
	l.appendLocked(fmt.Sprintf("[%s] %s", stamp, text), now)
	if l.requestBytes >= maxReasoningLogRequestBytes && len(redacted) > len(text) && !l.requestTruncated {
		l.requestTruncated = true
		l.appendLocked(fmt.Sprintf("[%s] ... [reasoning_content log truncated at %d bytes for this step] ...", stamp, maxReasoningLogRequestBytes), now)
	}
}

func truncateReasoningLogText(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	out := s[:maxBytes]
	for len(out) > 0 && !utf8.ValidString(out) {
		out = out[:len(out)-1]
	}
	return out
}

// sanitizeReasoningLogText keeps readable whitespace but replaces NUL and other
// non-whitespace control bytes so the debug file remains plain text.
func sanitizeReasoningLogText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\n', '\r', '\t':
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7f {
				b.WriteByte(' ')
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func (l *reasoningLog) appendLocked(line string, now time.Time) {
	entry := line + "\n"
	if !l.dirEnsured {
		l.dirEnsured = true
		_ = os.MkdirAll(filepath.Dir(l.path), 0o700)
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	info, statErr := f.Stat()
	size := int64(0)
	if statErr == nil {
		size = info.Size()
	}
	if size+int64(len(entry)) > maxReasoningLogFileBytes {
		_ = f.Close()
		reset, rerr := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if rerr != nil {
			return
		}
		f = reset
		resetLine := fmt.Sprintf("=== reasoning_content log reset at %d-byte cap %s (SENSITIVE local debug log) ===\n", maxReasoningLogFileBytes, now.Format(time.RFC3339Nano))
		_, _ = f.WriteString(resetLine)
	}
	_, _ = f.WriteString(entry)
	_ = f.Close()
}
