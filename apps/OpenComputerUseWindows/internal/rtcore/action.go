package rtcore

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	OcuCodeInvalidParams       = "protocol/invalid_params"
	OcuCodeGlobalInputDisabled = "safety/global_input_disabled"
	maxActionTextBytes         = 102400
	maxActionKeyBytes          = 128
	maxActionSnapshotIDScalars = 128
	maxWaitDurationMs          = 60000
	maxScrollPages             = 100
	maxClickCount              = 3
	// Desktop point coordinates are bounded before the runtime validates them
	// against the live virtual screen. Negative values are valid for
	// multi-monitor layouts with monitors left of/above the primary.
	maxDesktopCoordAbs = 100000
	// MaxDesktopWaitForWindowMs bounds the additive desktopPoint click window
	// discovery wait. DefaultDesktopWaitForWindowMs applies when the caller
	// omits waitForWindowMs.
	MaxDesktopWaitForWindowMs     = 15000
	DefaultDesktopWaitForWindowMs = 5000
	// Additive desktop hover/drag bounds. Hover dwells for a bounded time
	// (default 300ms); drag interpolates the pointer for 1..5000ms (default
	// 400ms) while holding the selected button.
	maxDesktopMoveDurationMs = 5000
	DefaultDesktopHoverMs    = 300
	DefaultDesktopDragMs     = 400
	// Additive pointer movement speed bounds (physical pixels per second).
	// An optional speedPxPerSec makes click/hover/move approach or drag travel
	// the pointer at a bounded speed instead of teleporting; move defaults to
	// 1200 px/s.
	MinDesktopSpeedPxPerSec         = 50
	MaxDesktopSpeedPxPerSec         = 20000
	DefaultDesktopMoveSpeedPxPerSec = 1200
)

// KeyChord is a parsed, normalized modifier chord: one or more distinct
// modifiers in canonical order (ctrl, alt, shift, win) plus exactly one
// non-modifier base key. Canonical is the lowercase canonical spelling.
type KeyChord struct {
	Modifiers []string
	BaseKey   string
	Canonical string
}

var keyChordModifierAliases = map[string]string{
	"ctrl":    "ctrl",
	"control": "ctrl",
	"alt":     "alt",
	"shift":   "shift",
	"win":     "win",
	"super":   "win",
	"cmd":     "win",
	"meta":    "win",
}

var keyChordModifierOrder = []string{"ctrl", "alt", "shift", "win"}

var keyChordBaseKeyAliases = map[string]string{
	"return":     "enter",
	"enter":      "enter",
	"tab":        "tab",
	"escape":     "escape",
	"esc":        "escape",
	"backspace":  "backspace",
	"back_space": "backspace",
	"delete":     "delete",
	"del":        "delete",
	"space":      "space",
	"left":       "left",
	"up":         "up",
	"right":      "right",
	"down":       "down",
	"home":       "home",
	"end":        "end",
	"page_up":    "page_up",
	"prior":      "page_up",
	"page_down":  "page_down",
	"next":       "page_down",
}

func normalizeKeyChordBase(token string) (string, bool) {
	if canonical, ok := keyChordBaseKeyAliases[token]; ok {
		return canonical, true
	}
	if len(token) == 1 {
		c := token[0]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			return token, true
		}
	}
	if len(token) == 2 && token[0] == 'f' && token[1] >= '1' && token[1] <= '9' {
		return token, true
	}
	if len(token) == 3 && token[0] == 'f' && token[1] == '1' && token[2] >= '0' && token[2] <= '2' {
		return token, true
	}
	if len(token) == 4 && strings.HasPrefix(token, "kp_") && token[3] >= '0' && token[3] <= '9' {
		return token, true
	}
	return "", false
}

// ParseKeyChord validates a modifier chord of the form
// <modifier>+...+<baseKey>. Modifier names and base keys are ASCII
// case-insensitive; aliases are normalized. Duplicate modifiers, empty
// segments, multiple base keys, a missing base key, unsupported modifiers and
// unsupported base keys are rejected. Error messages never echo the key.
func ParseKeyChord(key string) (KeyChord, *ActionParseError) {
	parts := strings.Split(key, "+")
	if len(parts) < 2 {
		return KeyChord{}, invalidAction("params.key", "chord_syntax")
	}
	for _, part := range parts {
		if part == "" {
			return KeyChord{}, invalidAction("params.key", "chord_empty_segment")
		}
	}
	seen := map[string]bool{}
	for i := 0; i < len(parts)-1; i++ {
		part := strings.ToLower(parts[i])
		if part == "" {
			return KeyChord{}, invalidAction("params.key", "chord_empty_segment")
		}
		modifier, ok := keyChordModifierAliases[part]
		if !ok {
			if _, isBase := normalizeKeyChordBase(part); isBase {
				return KeyChord{}, invalidAction("params.key", "chord_multiple_base_keys")
			}
			return KeyChord{}, invalidAction("params.key", "chord_unsupported_modifier")
		}
		if seen[modifier] {
			return KeyChord{}, invalidAction("params.key", "chord_duplicate_modifier")
		}
		seen[modifier] = true
	}
	rawBase := strings.ToLower(parts[len(parts)-1])
	if rawBase == "" {
		return KeyChord{}, invalidAction("params.key", "chord_empty_segment")
	}
	if _, isModifier := keyChordModifierAliases[rawBase]; isModifier {
		return KeyChord{}, invalidAction("params.key", "chord_missing_base_key")
	}
	baseKey, ok := normalizeKeyChordBase(rawBase)
	if !ok {
		return KeyChord{}, invalidAction("params.key", "chord_unsupported_base_key")
	}
	if baseKey == "delete" && seen["ctrl"] && seen["alt"] {
		return KeyChord{}, invalidAction("params.key", "chord_secure_attention_sequence")
	}
	modifiers := make([]string, 0, len(keyChordModifierOrder))
	for _, name := range keyChordModifierOrder {
		if seen[name] {
			modifiers = append(modifiers, name)
		}
	}
	canonicalParts := make([]string, 0, len(modifiers)+1)
	canonicalParts = append(canonicalParts, modifiers...)
	canonicalParts = append(canonicalParts, baseKey)
	return KeyChord{
		Modifiers: modifiers,
		BaseKey:   baseKey,
		Canonical: strings.Join(canonicalParts, "+"),
	}, nil
}

// ParsedAction is a schema-validated, normalized action line. Target is nil
// for wait actions. CanonicalAction is the normalized object
// {"type": ..., "params": ...} with "target" included when present.
type ParsedAction struct {
	Type            string
	Target          map[string]any
	Params          map[string]any
	CanonicalAction map[string]any
}

// ActionParseError is a sanitized schema/parse error. It carries only the
// ocuCode, field path, and a generic reason; it never contains action text,
// value, or key contents.
type ActionParseError struct {
	OcuCode string
	Field   string
	Reason  string
}

func (e *ActionParseError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Field != "" {
		return fmt.Sprintf("%s: field %s: %s", e.OcuCode, e.Field, e.Reason)
	}
	return fmt.Sprintf("%s: %s", e.OcuCode, e.Reason)
}

func invalidAction(field, reason string) *ActionParseError {
	return &ActionParseError{
		OcuCode: OcuCodeInvalidParams,
		Field:   field,
		Reason:  reason,
	}
}

func joinField(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

var globalMethodFieldNames = map[string]struct{}{
	"method":       {},
	"keyMethod":    {},
	"clickMethod":  {},
	"click_method": {},
	"key_method":   {},
}

// findGlobalMethodField walks the whole parsed JSON value and reports the
// first field path whose name is a recognized method field and whose string
// value is "global" (case-insensitive, surrounding whitespace ignored).
func findGlobalMethodField(value any, path string) (string, bool) {
	switch v := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fieldPath := joinField(path, k)
			if _, isMethodField := globalMethodFieldNames[k]; isMethodField {
				if s, ok := v[k].(string); ok {
					if strings.EqualFold(strings.TrimSpace(s), "global") {
						return fieldPath, true
					}
				}
			}
			if found, ok := findGlobalMethodField(v[k], fieldPath); ok {
				return found, true
			}
		}
	case []any:
		for i, item := range v {
			fieldPath := fmt.Sprintf("%s[%d]", path, i)
			if found, ok := findGlobalMethodField(item, fieldPath); ok {
				return found, true
			}
		}
	}
	return "", false
}

// ParseActionObject parses and validates one action JSON object line per
// protocol v0.1 §6.2. raw must be one JSON object; line splitting and message
// size limits are handled by the caller.
//
// Global method detection runs before any schema validation, so any nested
// field named method/keyMethod/clickMethod/click_method/key_method with a
// string value equal to "global" (case-insensitive, surrounding whitespace
// ignored) returns OcuCode "safety/global_input_disabled" regardless of other
// schema errors.
func ParseActionObject(raw []byte) (ParsedAction, *ActionParseError) {
	obj, err := decodeStrictJSONObject(raw)
	if err != nil {
		return ParsedAction{}, invalidAction("", err.Error())
	}
	if field, found := findGlobalMethodField(obj, ""); found {
		return ParsedAction{}, &ActionParseError{
			OcuCode: OcuCodeGlobalInputDisabled,
			Field:   field,
			Reason:  "global_input_disabled",
		}
	}

	if perr := checkAllowedKeys(obj, map[string]struct{}{
		"type":   {},
		"target": {},
		"params": {},
	}, ""); perr != nil {
		return ParsedAction{}, perr
	}

	rawType, ok := obj["type"]
	if !ok {
		return ParsedAction{}, invalidAction("type", "missing_field")
	}
	actionType, ok := rawType.(string)
	if !ok {
		return ParsedAction{}, invalidAction("type", "expected_string")
	}
	switch actionType {
	case "click", "hover", "drag", "move", "type_text", "press_key", "set_value", "scroll", "wait":
	default:
		return ParsedAction{}, invalidAction("type", "unsupported_type")
	}

	var normalizedTarget map[string]any
	targetKind := ""
	if actionType == "wait" {
		if _, exists := obj["target"]; exists {
			return ParsedAction{}, invalidAction("target", "target_not_allowed")
		}
	} else {
		rawTarget, exists := obj["target"]
		if !exists {
			return ParsedAction{}, invalidAction("target", "missing_field")
		}
		var perr *ActionParseError
		normalizedTarget, targetKind, perr = parseActionTarget(rawTarget)
		if perr != nil {
			return ParsedAction{}, perr
		}
		if actionType == "hover" || actionType == "drag" || actionType == "move" {
			// Hover, drag and move are additive desktop-only pointer actions.
			if targetKind != "desktopPoint" && targetKind != "desktopElement" {
				return ParsedAction{}, invalidAction("target.kind", "unsupported_target_kind")
			}
		} else if actionType != "click" && targetKind != "element" {
			return ParsedAction{}, invalidAction("target.kind", "unsupported_target_kind")
		}
	}

	rawParams, exists := obj["params"]
	if !exists {
		return ParsedAction{}, invalidAction("params", "missing_field")
	}
	normalizedParams, perr := parseActionParams(actionType, rawParams, targetKind)
	if perr != nil {
		return ParsedAction{}, perr
	}

	canonical := map[string]any{
		"type":   actionType,
		"params": normalizedParams,
	}
	if normalizedTarget != nil {
		canonical["target"] = normalizedTarget
	}
	return ParsedAction{
		Type:            actionType,
		Target:          normalizedTarget,
		Params:          normalizedParams,
		CanonicalAction: canonical,
	}, nil
}

func checkAllowedKeys(m map[string]any, allowed map[string]struct{}, prefix string) *ActionParseError {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := allowed[k]; !ok {
			return invalidAction(joinField(prefix, k), "unexpected_field")
		}
	}
	return nil
}

func parseActionTarget(value any) (map[string]any, string, *ActionParseError) {
	m, ok := value.(map[string]any)
	if !ok {
		return nil, "", invalidAction("target", "expected_object")
	}
	rawKind, ok := m["kind"]
	if !ok {
		return nil, "", invalidAction("target.kind", "missing_field")
	}
	kind, ok := rawKind.(string)
	if !ok {
		return nil, "", invalidAction("target.kind", "expected_string")
	}
	switch kind {
	case "element":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"kind":         {},
			"snapshotId":   {},
			"elementIndex": {},
		}, "target"); perr != nil {
			return nil, "", perr
		}
		snapshotID, perr := parseSnapshotID(m)
		if perr != nil {
			return nil, "", perr
		}
		rawIndex, ok := m["elementIndex"]
		if !ok {
			return nil, "", invalidAction("target.elementIndex", "missing_field")
		}
		index, perr := parseActionInteger(rawIndex, "target.elementIndex", 0, MaxSafeJSONInteger)
		if perr != nil {
			return nil, "", perr
		}
		return map[string]any{
			"kind":         "element",
			"snapshotId":   snapshotID,
			"elementIndex": index,
		}, "element", nil
	case "windowPoint":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"kind":       {},
			"snapshotId": {},
			"x":          {},
			"y":          {},
		}, "target"); perr != nil {
			return nil, "", perr
		}
		snapshotID, perr := parseSnapshotID(m)
		if perr != nil {
			return nil, "", perr
		}
		rawX, ok := m["x"]
		if !ok {
			return nil, "", invalidAction("target.x", "missing_field")
		}
		x, perr := parseActionInteger(rawX, "target.x", 0, MaxSafeJSONInteger)
		if perr != nil {
			return nil, "", perr
		}
		rawY, ok := m["y"]
		if !ok {
			return nil, "", invalidAction("target.y", "missing_field")
		}
		y, perr := parseActionInteger(rawY, "target.y", 0, MaxSafeJSONInteger)
		if perr != nil {
			return nil, "", perr
		}
		return map[string]any{
			"kind":       "windowPoint",
			"snapshotId": snapshotID,
			"x":          x,
			"y":          y,
		}, "windowPoint", nil
	case "desktopPoint":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"kind":       {},
			"snapshotId": {},
			"x":          {},
			"y":          {},
		}, "target"); perr != nil {
			return nil, "", perr
		}
		snapshotID, perr := parseSnapshotID(m)
		if perr != nil {
			return nil, "", perr
		}
		rawX, ok := m["x"]
		if !ok {
			return nil, "", invalidAction("target.x", "missing_field")
		}
		x, perr := parseActionInteger(rawX, "target.x", -maxDesktopCoordAbs, maxDesktopCoordAbs)
		if perr != nil {
			return nil, "", perr
		}
		rawY, ok := m["y"]
		if !ok {
			return nil, "", invalidAction("target.y", "missing_field")
		}
		y, perr := parseActionInteger(rawY, "target.y", -maxDesktopCoordAbs, maxDesktopCoordAbs)
		if perr != nil {
			return nil, "", perr
		}
		return map[string]any{
			"kind":       "desktopPoint",
			"snapshotId": snapshotID,
			"x":          x,
			"y":          y,
		}, "desktopPoint", nil
	case "desktopElement":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"kind":         {},
			"snapshotId":   {},
			"elementIndex": {},
		}, "target"); perr != nil {
			return nil, "", perr
		}
		snapshotID, perr := parseSnapshotID(m)
		if perr != nil {
			return nil, "", perr
		}
		rawIndex, ok := m["elementIndex"]
		if !ok {
			return nil, "", invalidAction("target.elementIndex", "missing_field")
		}
		index, perr := parseActionInteger(rawIndex, "target.elementIndex", 0, MaxSafeJSONInteger)
		if perr != nil {
			return nil, "", perr
		}
		return map[string]any{
			"kind":         "desktopElement",
			"snapshotId":   snapshotID,
			"elementIndex": index,
		}, "desktopElement", nil
	default:
		return nil, "", invalidAction("target.kind", "unsupported_kind")
	}
}

func parseSnapshotID(m map[string]any) (string, *ActionParseError) {
	raw, ok := m["snapshotId"]
	if !ok {
		return "", invalidAction("target.snapshotId", "missing_field")
	}
	s, ok := raw.(string)
	if !ok {
		return "", invalidAction("target.snapshotId", "expected_string")
	}
	if s == "" {
		return "", invalidAction("target.snapshotId", "empty")
	}
	if ScalarLen(s) > maxActionSnapshotIDScalars {
		return "", invalidAction("target.snapshotId", "too_long")
	}
	return s, nil
}

// parseActionInteger accepts only JSON integer literals (no fraction, no
// exponent, no plus sign) whose exact value lies within [min, max].
func parseActionInteger(value any, field string, min, max int64) (int64, *ActionParseError) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, invalidAction(field, "expected_integer")
	}
	literal := string(number)
	if !isJSONIntegerLiteral(literal) {
		return 0, invalidAction(field, "expected_integer")
	}
	parsed, err := strconv.ParseInt(literal, 10, 64)
	if err != nil {
		return 0, invalidAction(field, "out_of_range")
	}
	if parsed < min || parsed > max {
		return 0, invalidAction(field, "out_of_range")
	}
	return parsed, nil
}

func isJSONIntegerLiteral(s string) bool {
	if s == "" {
		return false
	}
	digits := s
	if digits[0] == '-' {
		digits = digits[1:]
	}
	if digits == "" {
		return false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	if len(digits) > 1 && digits[0] == '0' {
		return false
	}
	return true
}

func parseActionParams(actionType string, value any, targetKind string) (map[string]any, *ActionParseError) {
	m, ok := value.(map[string]any)
	if !ok {
		return nil, invalidAction("params", "expected_object")
	}
	switch actionType {
	case "click":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"method":          {},
			"button":          {},
			"clickCount":      {},
			"waitForWindowMs": {},
			"speedPxPerSec":   {},
		}, "params"); perr != nil {
			return nil, perr
		}
		method := "auto"
		if rawMethod, exists := m["method"]; exists {
			s, ok := rawMethod.(string)
			if !ok {
				return nil, invalidAction("params.method", "expected_string")
			}
			switch s {
			case "auto", "accessibility", "app_post":
				method = s
			default:
				return nil, invalidAction("params.method", "unsupported_value")
			}
		}
		if (targetKind == "desktopPoint" || targetKind == "desktopElement") && method != "auto" {
			return nil, invalidAction("params.method", "method_not_allowed_for_desktop_point")
		}
		if method == "accessibility" && targetKind != "element" {
			return nil, invalidAction("params.method", "method_requires_element_target")
		}
		button := "left"
		if rawButton, exists := m["button"]; exists {
			s, ok := rawButton.(string)
			if !ok {
				return nil, invalidAction("params.button", "expected_string")
			}
			switch s {
			case "left", "right", "middle":
				button = s
			default:
				return nil, invalidAction("params.button", "unsupported_value")
			}
		}
		clickCount := int64(1)
		if rawCount, exists := m["clickCount"]; exists {
			v, perr := parseActionInteger(rawCount, "params.clickCount", 1, maxClickCount)
			if perr != nil {
				return nil, perr
			}
			clickCount = v
		}
		normalized := map[string]any{
			"method":     method,
			"button":     button,
			"clickCount": clickCount,
		}
		if rawWait, exists := m["waitForWindowMs"]; exists {
			if targetKind != "desktopPoint" && targetKind != "desktopElement" {
				return nil, invalidAction("params.waitForWindowMs", "requires_desktop_point")
			}
			v, perr := parseActionInteger(rawWait, "params.waitForWindowMs", 0, MaxDesktopWaitForWindowMs)
			if perr != nil {
				return nil, perr
			}
			normalized["waitForWindowMs"] = v
		}
		if rawSpeed, exists := m["speedPxPerSec"]; exists {
			if targetKind != "desktopPoint" && targetKind != "desktopElement" {
				return nil, invalidAction("params.speedPxPerSec", "requires_desktop_point")
			}
			v, perr := parseActionInteger(rawSpeed, "params.speedPxPerSec", MinDesktopSpeedPxPerSec, MaxDesktopSpeedPxPerSec)
			if perr != nil {
				return nil, perr
			}
			normalized["speedPxPerSec"] = v
		}
		return normalized, nil

	case "hover":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"method":        {},
			"durationMs":    {},
			"speedPxPerSec": {},
		}, "params"); perr != nil {
			return nil, perr
		}
		method := "auto"
		if rawMethod, exists := m["method"]; exists {
			s, ok := rawMethod.(string)
			if !ok {
				return nil, invalidAction("params.method", "expected_string")
			}
			if s != "auto" {
				return nil, invalidAction("params.method", "method_not_allowed_for_desktop_point")
			}
			method = s
		}
		durationMs := int64(DefaultDesktopHoverMs)
		if rawDuration, exists := m["durationMs"]; exists {
			v, perr := parseActionInteger(rawDuration, "params.durationMs", 0, maxDesktopMoveDurationMs)
			if perr != nil {
				return nil, perr
			}
			durationMs = v
		}
		normalized := map[string]any{
			"method":     method,
			"durationMs": durationMs,
		}
		if rawSpeed, exists := m["speedPxPerSec"]; exists {
			v, perr := parseActionInteger(rawSpeed, "params.speedPxPerSec", MinDesktopSpeedPxPerSec, MaxDesktopSpeedPxPerSec)
			if perr != nil {
				return nil, perr
			}
			normalized["speedPxPerSec"] = v
		}
		return normalized, nil

	case "move":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"method":        {},
			"speedPxPerSec": {},
		}, "params"); perr != nil {
			return nil, perr
		}
		method := "auto"
		if rawMethod, exists := m["method"]; exists {
			s, ok := rawMethod.(string)
			if !ok {
				return nil, invalidAction("params.method", "expected_string")
			}
			if s != "auto" {
				return nil, invalidAction("params.method", "method_not_allowed_for_desktop_point")
			}
			method = s
		}
		speed := int64(DefaultDesktopMoveSpeedPxPerSec)
		if rawSpeed, exists := m["speedPxPerSec"]; exists {
			v, perr := parseActionInteger(rawSpeed, "params.speedPxPerSec", MinDesktopSpeedPxPerSec, MaxDesktopSpeedPxPerSec)
			if perr != nil {
				return nil, perr
			}
			speed = v
		}
		return map[string]any{
			"method":        method,
			"speedPxPerSec": speed,
		}, nil

	case "drag":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"method":        {},
			"button":        {},
			"toX":           {},
			"toY":           {},
			"durationMs":    {},
			"speedPxPerSec": {},
		}, "params"); perr != nil {
			return nil, perr
		}
		method := "auto"
		if rawMethod, exists := m["method"]; exists {
			s, ok := rawMethod.(string)
			if !ok {
				return nil, invalidAction("params.method", "expected_string")
			}
			if s != "auto" {
				return nil, invalidAction("params.method", "method_not_allowed_for_desktop_point")
			}
			method = s
		}
		button := "left"
		if rawButton, exists := m["button"]; exists {
			s, ok := rawButton.(string)
			if !ok {
				return nil, invalidAction("params.button", "expected_string")
			}
			switch s {
			case "left", "right", "middle":
				button = s
			default:
				return nil, invalidAction("params.button", "unsupported_value")
			}
		}
		rawToX, exists := m["toX"]
		if !exists {
			return nil, invalidAction("params.toX", "missing_field")
		}
		toX, perr := parseActionInteger(rawToX, "params.toX", -maxDesktopCoordAbs, maxDesktopCoordAbs)
		if perr != nil {
			return nil, perr
		}
		rawToY, exists := m["toY"]
		if !exists {
			return nil, invalidAction("params.toY", "missing_field")
		}
		toY, perr := parseActionInteger(rawToY, "params.toY", -maxDesktopCoordAbs, maxDesktopCoordAbs)
		if perr != nil {
			return nil, perr
		}
		durationMs := int64(DefaultDesktopDragMs)
		_, hasDuration := m["durationMs"]
		if hasDuration {
			v, perr := parseActionInteger(m["durationMs"], "params.durationMs", 1, maxDesktopMoveDurationMs)
			if perr != nil {
				return nil, perr
			}
			durationMs = v
		}
		normalized := map[string]any{
			"method": method,
			"button": button,
			"toX":    toX,
			"toY":    toY,
		}
		if rawSpeed, exists := m["speedPxPerSec"]; exists {
			if hasDuration {
				return nil, invalidAction("params.speedPxPerSec", "conflicts_with_durationMs")
			}
			v, perr := parseActionInteger(rawSpeed, "params.speedPxPerSec", MinDesktopSpeedPxPerSec, MaxDesktopSpeedPxPerSec)
			if perr != nil {
				return nil, perr
			}
			normalized["speedPxPerSec"] = v
		} else {
			normalized["durationMs"] = durationMs
		}
		return normalized, nil

	case "type_text":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"method": {},
			"text":   {},
		}, "params"); perr != nil {
			return nil, perr
		}
		method := "auto"
		if rawMethod, exists := m["method"]; exists {
			s, ok := rawMethod.(string)
			if !ok {
				return nil, invalidAction("params.method", "expected_string")
			}
			if s != "auto" {
				return nil, invalidAction("params.method", "unsupported_value")
			}
			method = s
		}
		rawText, exists := m["text"]
		if !exists {
			return nil, invalidAction("params.text", "missing_field")
		}
		text, ok := rawText.(string)
		if !ok {
			return nil, invalidAction("params.text", "expected_string")
		}
		text = NormalizeNFC(text)
		if len(text) < 1 {
			return nil, invalidAction("params.text", "text_length")
		}
		if len(text) > maxActionTextBytes {
			return nil, invalidAction("params.text", "text_too_long")
		}
		return map[string]any{
			"method": method,
			"text":   text,
		}, nil

	case "press_key":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"method": {},
			"key":    {},
		}, "params"); perr != nil {
			return nil, perr
		}
		method := "auto"
		if rawMethod, exists := m["method"]; exists {
			s, ok := rawMethod.(string)
			if !ok {
				return nil, invalidAction("params.method", "expected_string")
			}
			if s != "auto" {
				return nil, invalidAction("params.method", "unsupported_value")
			}
			method = s
		}
		rawKey, exists := m["key"]
		if !exists {
			return nil, invalidAction("params.key", "missing_field")
		}
		key, ok := rawKey.(string)
		if !ok {
			return nil, invalidAction("params.key", "expected_string")
		}
		key = NormalizeNFC(key)
		if len(key) < 1 {
			return nil, invalidAction("params.key", "key_length")
		}
		if len(key) > maxActionKeyBytes {
			return nil, invalidAction("params.key", "key_too_long")
		}
		if strings.Contains(key, "+") {
			if _, perr := ParseKeyChord(key); perr != nil {
				return nil, perr
			}
		}
		return map[string]any{
			"method": method,
			"key":    key,
		}, nil

	case "set_value":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"value": {},
		}, "params"); perr != nil {
			return nil, perr
		}
		rawValue, exists := m["value"]
		if !exists {
			return nil, invalidAction("params.value", "missing_field")
		}
		val, ok := rawValue.(string)
		if !ok {
			return nil, invalidAction("params.value", "expected_string")
		}
		val = NormalizeNFC(val)
		if len(val) > maxActionTextBytes {
			return nil, invalidAction("params.value", "value_too_long")
		}
		return map[string]any{
			"value": val,
		}, nil

	case "scroll":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"direction": {},
			"pages":     {},
		}, "params"); perr != nil {
			return nil, perr
		}
		rawDirection, exists := m["direction"]
		if !exists {
			return nil, invalidAction("params.direction", "missing_field")
		}
		direction, ok := rawDirection.(string)
		if !ok {
			return nil, invalidAction("params.direction", "expected_string")
		}
		switch direction {
		case "up", "down", "left", "right":
		default:
			return nil, invalidAction("params.direction", "unsupported_value")
		}
		pages := int64(1)
		if rawPages, exists := m["pages"]; exists {
			v, perr := parseActionInteger(rawPages, "params.pages", 1, maxScrollPages)
			if perr != nil {
				return nil, perr
			}
			pages = v
		}
		return map[string]any{
			"direction": direction,
			"pages":     pages,
		}, nil

	case "wait":
		if perr := checkAllowedKeys(m, map[string]struct{}{
			"durationMs": {},
		}, "params"); perr != nil {
			return nil, perr
		}
		rawDuration, exists := m["durationMs"]
		if !exists {
			return nil, invalidAction("params.durationMs", "missing_field")
		}
		durationMs, perr := parseActionInteger(rawDuration, "params.durationMs", 0, maxWaitDurationMs)
		if perr != nil {
			return nil, perr
		}
		return map[string]any{
			"durationMs": durationMs,
		}, nil
	}
	return nil, invalidAction("type", "unsupported_type")
}

// StreamIDValid reports whether s matches ^[A-Za-z0-9_-]{1,64}$.
func StreamIDValid(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '_' || c == '-':
		default:
			return false
		}
	}
	return true
}
