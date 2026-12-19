package agentbackend

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

var (
	reAuthScheme = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
	reSKKey      = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
	reKeyValue   = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|authorization)\b(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;]+)`)
)

// RedactString replaces known secret values and common credential-looking
// substrings (bearer tokens, sk-* keys, key=value credentials) in s with
// "[REDACTED]". Empty secrets are ignored.
func RedactString(s string, secrets ...string) string {
	if s == "" {
		return ""
	}
	unique := make([]string, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		if _, ok := seen[sec]; ok {
			continue
		}
		seen[sec] = struct{}{}
		unique = append(unique, sec)
	}
	// Replace longer secrets first so overlapping shorter secrets do not leave
	// fragments of the longer value behind.
	sort.Slice(unique, func(i, j int) bool { return len(unique[i]) > len(unique[j]) })
	for _, sec := range unique {
		s = strings.ReplaceAll(s, sec, "[REDACTED]")
	}
	s = reAuthScheme.ReplaceAllString(s, "$1 [REDACTED]")
	s = reSKKey.ReplaceAllString(s, "[REDACTED]")
	s = reKeyValue.ReplaceAllString(s, "${1}${2}[REDACTED]")
	return s
}

// RedactError returns a redacted error string, or "" for a nil error.
func RedactError(err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	return RedactString(err.Error(), secrets...)
}

// BoundText normalizes control characters and bounds s to at most maxRunes
// Unicode scalar values. A non-positive maxRunes yields "".
func BoundText(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	runes := make([]rune, 0, len(s))
	for _, r := range s {
		switch r {
		case '\n', '\r', '\t':
			r = ' '
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		runes = append(runes, r)
	}
	if len(runes) <= maxRunes {
		return string(runes)
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

// RedactAndBound redacts secrets and bounds the result to maxRunes scalars.
func RedactAndBound(s string, maxRunes int, secrets ...string) string {
	return BoundText(RedactString(s, secrets...), maxRunes)
}

// Redactor is a concurrency-safe registry of secret values used to scrub
// status, logs and error text.
type Redactor struct {
	mu      sync.RWMutex
	secrets []string
}

// NewRedactor creates a Redactor preloaded with secrets.
func NewRedactor(secrets ...string) *Redactor {
	r := &Redactor{}
	for _, s := range secrets {
		r.Add(s)
	}
	return r
}

// Add registers a secret value. Empty values are ignored.
func (r *Redactor) Add(secret string) {
	if r == nil || secret == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.secrets {
		if existing == secret {
			return
		}
	}
	r.secrets = append(r.secrets, secret)
}

func (r *Redactor) snapshot() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.secrets))
	copy(out, r.secrets)
	return out
}

// Redact scrubs s using all registered secrets and generic credential patterns.
func (r *Redactor) Redact(s string) string {
	return RedactString(s, r.snapshot()...)
}

// RedactError scrubs err using all registered secrets.
func (r *Redactor) RedactError(err error) string {
	if err == nil {
		return ""
	}
	return r.Redact(err.Error())
}

// RedactAndBound scrubs s and bounds it to maxRunes scalars.
func (r *Redactor) RedactAndBound(s string, maxRunes int) string {
	return BoundText(r.Redact(s), maxRunes)
}
