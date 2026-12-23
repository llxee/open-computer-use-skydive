package agentbackend

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// summarizeActionTarget renders an allowlisted, log-safe target summary. It
// never includes arbitrary model strings: kind/snapshotId must look like safe
// tokens, coordinates/indices are numbers, and unknown fields are omitted.
func summarizeActionTarget(target map[string]any) string {
	if len(target) == 0 {
		return ""
	}
	parts := make([]string, 0, 5)
	if kind, ok := target["kind"].(string); ok {
		if tok := safeLogToken(kind, 32); tok != "" {
			parts = append(parts, "kind:"+tok)
		}
	}
	if sid, ok := target["snapshotId"].(string); ok {
		if tok := safeLogToken(sid, 64); tok != "" {
			parts = append(parts, "snapshot:"+tok)
		} else if strings.TrimSpace(sid) != "" {
			parts = append(parts, "snapshot:redacted")
		}
	}
	for _, key := range []string{"elementIndex", "x", "y", "windowId"} {
		if value, ok := target[key]; ok {
			if formatted, ok := logNumber(value); ok {
				parts = append(parts, key+":"+formatted)
			}
		}
	}
	return strings.Join(parts, ",")
}

// summarizeActionParams renders an allowlisted, log-safe params summary. Typed
// text/value and raw single-key characters are reduced to lengths; only
// structural enums/numbers and named keys or modifier chords are included.
func summarizeActionParams(params map[string]any) string {
	if len(params) == 0 {
		return ""
	}
	parts := make([]string, 0, 8)
	for _, key := range []string{"method", "button", "direction"} {
		if value, ok := params[key].(string); ok {
			if tok := safeLogToken(value, 24); tok != "" {
				parts = append(parts, key+":"+tok)
			}
		}
	}
	for _, key := range []string{"clickCount", "waitForWindowMs", "durationMs", "speedPxPerSec", "toX", "toY", "pages"} {
		if value, ok := params[key]; ok {
			if formatted, ok := logNumber(value); ok {
				parts = append(parts, key+":"+formatted)
			}
		}
	}
	if value, ok := params["text"].(string); ok {
		parts = append(parts, fmt.Sprintf("text_len:%d", utf8.RuneCountInString(value)))
	}
	if value, ok := params["value"].(string); ok {
		parts = append(parts, fmt.Sprintf("value_len:%d", utf8.RuneCountInString(value)))
	}
	if value, ok := params["key"].(string); ok {
		if summary := safeKeySummary(value); summary != "" {
			parts = append(parts, "key:"+summary)
		} else {
			parts = append(parts, fmt.Sprintf("key_len:%d", utf8.RuneCountInString(value)))
		}
	}
	return strings.Join(parts, ",")
}

// safeLogToken returns s only when it is a short ASCII identifier-like token.
// Anything containing whitespace, punctuation beyond . _ - : or non-ASCII is
// rejected so arbitrary model text cannot enter logs through structural fields.
func summarizeWindowDiscovery(discovery *WindowDiscovery) string {
	if discovery == nil {
		return ""
	}
	parts := make([]string, 0, 7)
	if status := safeLogToken(discovery.Status, 32); status != "" {
		parts = append(parts, "status:"+status)
	}
	parts = append(parts, fmt.Sprintf("windowFound:%t", discovery.WindowFound))
	parts = append(parts, fmt.Sprintf("reused:%t", discovery.Reused))
	parts = append(parts, fmt.Sprintf("newWindow:%t", discovery.NewWindow))
	parts = append(parts, fmt.Sprintf("foregroundChanged:%t", discovery.ForegroundChanged))
	if discovery.WaitedMs > 0 {
		parts = append(parts, fmt.Sprintf("waitedMs:%d", discovery.WaitedMs))
	}
	if discovery.WindowID > 0 {
		parts = append(parts, fmt.Sprintf("windowId:%d", discovery.WindowID))
	}
	return strings.Join(parts, ",")
}

func safeLogToken(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxLen {
		return ""
	}
	for _, r := range s {
		if r > unicode.MaxASCII {
			return ""
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '.' || r == ':' {
			continue
		}
		return ""
	}
	return s
}

func logNumber(value any) (string, bool) {
	switch v := value.(type) {
	case int:
		return strconv.FormatInt(int64(v), 10), true
	case int32:
		return strconv.FormatInt(int64(v), 10), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case uint:
		return strconv.FormatUint(uint64(v), 10), true
	case uint64:
		return strconv.FormatUint(v, 10), true
	case float32:
		return formatFloat(float64(v))
	case float64:
		return formatFloat(v)
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return strconv.FormatInt(i, 10), true
		}
		if f, err := v.Float64(); err == nil {
			return formatFloat(f)
		}
	}
	return "", false
}

func formatFloat(v float64) (string, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "", false
	}
	if v == math.Trunc(v) && v >= math.MinInt64 && v <= math.MaxInt64 {
		return strconv.FormatInt(int64(v), 10), true
	}
	return strconv.FormatFloat(v, 'f', 3, 64), true
}

var safeNamedKeys = map[string]struct{}{
	"enter": {}, "return": {}, "tab": {}, "escape": {}, "esc": {},
	"backspace": {}, "back_space": {}, "delete": {}, "del": {},
	"space": {}, "left": {}, "up": {}, "right": {}, "down": {},
	"home": {}, "end": {}, "page_up": {}, "prior": {}, "page_down": {}, "next": {},
	"f1": {}, "f2": {}, "f3": {}, "f4": {}, "f5": {}, "f6": {},
	"f7": {}, "f8": {}, "f9": {}, "f10": {}, "f11": {}, "f12": {},
}

var safeKeyModifiers = map[string]struct{}{
	"ctrl": {}, "control": {}, "alt": {}, "shift": {},
	"win": {}, "super": {}, "cmd": {}, "meta": {},
}

func safeKeySummary(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" || len(k) > 64 {
		return ""
	}
	if strings.Contains(k, "+") {
		segments := strings.Split(k, "+")
		if len(segments) < 2 {
			return ""
		}
		for i, segment := range segments {
			if i < len(segments)-1 {
				if _, ok := safeKeyModifiers[segment]; !ok {
					return ""
				}
				continue
			}
			if !isSafeKeyBase(segment) {
				return ""
			}
		}
		return k
	}
	if _, ok := safeNamedKeys[k]; ok {
		return k
	}
	return ""
}

func isSafeKeyBase(segment string) bool {
	if _, ok := safeNamedKeys[segment]; ok {
		return true
	}
	if len(segment) == 1 {
		c := segment[0]
		return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
	}
	return false
}
