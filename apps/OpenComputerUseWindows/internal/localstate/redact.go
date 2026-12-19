package localstate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

const redactedValue = "[redacted]"

// sensitiveKeySubstrings are matched after lowercasing and removing '_' and
// '-' from a JSON key name. Matching is substring-based so variants like
// "authToken", "approval_token", "pendingNonces", "type_text", and
// "setValue" are all covered.
var sensitiveKeySubstrings = []string{
	"password",
	"passwd",
	"passphrase",
	"secret",
	"token",
	"nonce",
	"authorization",
	"cookie",
	"credential",
	"apikey",
	"privatekey",
	"approval",
	"typetext",
	"setvalue",
	"prompt",
	"body",
	"content",
	"params",
	"value",
	"rawinput",
	"inputtext",
	"userinput",
	"bearer",
	"sessionkey",
	"auth",
}

var sensitiveKeyExact = map[string]struct{}{
	"text":    {},
	"key":     {},
	"keys":    {},
	"data":    {},
	"payload": {},
	"file":    {},
}

func normalizeKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(k) {
		if r == '_' || r == '-' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// IsSensitiveKey reports whether a key name looks like it carries secrets,
// raw input, prompts, or bodies and must not be persisted/logged verbatim.
func IsSensitiveKey(k string) bool {
	if _, ok := sensitiveKeyExact[normalizeKey(k)]; ok {
		return true
	}
	norm := normalizeKey(k)
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(norm, sub) {
			return true
		}
	}
	return false
}

var (
	reBearer      = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]+`)
	reSKKey       = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
	reTokenPrefix = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|xox[abprs]-[A-Za-z0-9-]{8,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{16,}|(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{8,})\b`)
	reJWT         = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	reSecretKV    = regexp.MustCompile(`(?i)\b(password|passwd|passphrase|secret|token|nonce|authorization|api[_-]?key|access[_-]?token|refresh[_-]?token|private[_-]?key|client[_-]?secret|approval(?:[_-]?token)?|type[_-]?text|set[_-]?value|credential)\b\s*[:=]\s*("[^"]*"|'[^']*'|[^\s,;]+)`)
)

// redactPatterns masks common inline secret patterns (bearer/basic auth,
// standalone sk-* and common provider token prefixes, JWTs and key=value /
// key: value assignments for sensitive names) without truncating.
func redactPatterns(s string) string {
	if s == "" {
		return s
	}
	s = reBearer.ReplaceAllString(s, "${1} "+redactedValue)
	s = reSKKey.ReplaceAllString(s, redactedValue)
	s = reTokenPrefix.ReplaceAllString(s, redactedValue)
	s = reJWT.ReplaceAllString(s, redactedValue)
	s = reSecretKV.ReplaceAllString(s, "${1}="+redactedValue)
	return s
}

// RedactText strips control characters, masks common inline secret patterns,
// and truncates to maxBytes runes/bytes bounded. It is exported for callers
// that build diagnostic or error strings.
func RedactText(s string, maxBytes int) string {
	if s == "" {
		return ""
	}
	s = redactPatterns(s)
	var b strings.Builder
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) {
			continue
		}
		if maxBytes > 0 && b.Len()+len(string(r)) > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func decodeJSONValue(data []byte) (any, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, invalidf("empty JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, invalidf("malformed JSON: %v", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, invalidf("trailing content after JSON value")
	}
	return v, nil
}

func sanitizeValue(v any, depth int) any {
	if depth > maxSanitizeJSONDepth {
		return redactedValue
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if IsSensitiveKey(k) {
				out[k] = redactedValue
				continue
			}
			out[k] = sanitizeValue(val, depth+1)
		}
		return out
	case []any:
		n := len(t)
		if n > maxSanitizeArrayElements {
			n = maxSanitizeArrayElements
		}
		out := make([]any, n)
		for i := 0; i < n; i++ {
			out[i] = sanitizeValue(t[i], depth+1)
		}
		return out
	case string:
		if len(t) > maxSanitizeStringBytes {
			t = t[:maxSanitizeStringBytes]
		}
		return redactPatterns(t)
	default:
		return v
	}
}

// SanitizeJSONObject validates that raw is a single JSON object, recursively
// redacts sensitive keys and secret-like values, and enforces maxBytes on the
// compact serialized result. An empty raw string is treated as "{}".
func SanitizeJSONObject(raw string, maxBytes int) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		trimmed = "{}"
	}
	v, err := decodeJSONValue([]byte(trimmed))
	if err != nil {
		return "", err
	}
	obj, ok := v.(map[string]any)
	if !ok || obj == nil {
		return "", invalidf("JSON value must be an object")
	}
	sanitized := sanitizeValue(obj, 0)
	out, err := json.Marshal(sanitized)
	if err != nil {
		return "", invalidf("cannot serialize sanitized JSON: %v", err)
	}
	if maxBytes > 0 && len(out) > maxBytes {
		return "", tooLargef("sanitized JSON is %d bytes (limit %d)", len(out), maxBytes)
	}
	return string(out), nil
}

func tooLargef(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTooLarge, fmt.Sprintf(format, args...))
}
