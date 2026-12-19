package rtcore

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"unicode/utf8"
)

const (
	// MaxSafeJSONInteger is 2^53 - 1, the largest integer exactly
	// representable by an IEEE-754 double. Protocol integers are constrained to
	// this range.
	MaxSafeJSONInteger int64 = 9007199254740991
	// MinSafeJSONInteger is -(2^53 - 1), the inclusive lower bound for values
	// emitted by canonical JSON. Protocol schema integers are non-negative.
	MinSafeJSONInteger int64 = -9007199254740991

	maxCanonicalDepth = 64
)

// Rect is a rectangle in physical pixels.
type Rect struct {
	X      int64 `json:"x"`
	Y      int64 `json:"y"`
	Width  int64 `json:"width"`
	Height int64 `json:"height"`
}

// ElementIdentity is the server-side identity of an observed element included
// in an action digest.
type ElementIdentity struct {
	Index        int      `json:"index"`
	RuntimeID    []string `json:"runtimeId"`
	ControlType  string   `json:"controlType"`
	AutomationID string   `json:"automationId"`
	NameDigest   string   `json:"nameDigest"`
	Frame        Rect     `json:"frame"`
	WindowHandle *int64   `json:"windowHandle,omitempty"`
}

// TargetIdentity is the server-resolved target identity included in an action
// digest. Element is present only when Kind is "element".
type TargetIdentity struct {
	Kind         string           `json:"kind"`
	WindowID     int64            `json:"windowId"`
	PID          int              `json:"pid"`
	WindowBounds Rect             `json:"windowBounds"`
	Element      *ElementIdentity `json:"element,omitempty"`
}

// ActionDigestInput contains the exact fields bound by an action digest
// (protocol v0.1 §8.3).
type ActionDigestInput struct {
	SessionID           string
	Epoch               int64
	SnapshotID          string
	ObservationRevision int64
	GeometryRevision    int64
	ActionSeq           int64
	ActionID            string
	Type                string
	NormalizedTarget    map[string]any
	NormalizedParams    map[string]any
	TargetIdentity      TargetIdentity
}

// CanonicalJSON encodes value as deterministic canonical JSON per protocol
// v0.1 §8.3:
//   - UTF-8 without BOM, no insignificant whitespace;
//   - object keys sorted by UTF-8 byte lexicographic order (keys are not NFC
//     normalized);
//   - string values are Unicode NFC normalized, then only '"', '\\' and C0
//     control characters are escaped (\b \f \n \r \t short escapes, other C0 as
//     \u00xx lowercase hex); non-ASCII is emitted directly as UTF-8;
//   - numbers must be safe integers in [-(2^53-1), 2^53-1] and are emitted in
//     base 10 without leading zeros; -0 is normalized to 0; floats are rejected;
//   - null is emitted only for an explicit nil value (a nil map or nil slice
//     also encodes as null; empty non-nil containers encode as {} and []);
//   - arrays preserve order.
//
// Supported Go types are nil, bool, string, map[string]any, []any, []string,
// json.Number, and the integer types (int, int8, int16, int32, int64, uint,
// uint8, uint16, uint32, uint64). Nesting depth is capped at 64.
func CanonicalJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	if err := appendCanonical(&buf, value, 0); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func appendCanonical(buf *bytes.Buffer, value any, depth int) error {
	if depth > maxCanonicalDepth {
		return errors.New("canonical JSON: nesting depth exceeds 64")
	}
	switch v := value.(type) {
	case nil:
		buf.WriteString("null")
		return nil
	case bool:
		if v {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
		return nil
	case string:
		return appendCanonicalString(buf, v, true)
	case json.Number:
		return appendCanonicalJSONNumber(buf, string(v))
	case int:
		return appendCanonicalInt64(buf, int64(v))
	case int8:
		return appendCanonicalInt64(buf, int64(v))
	case int16:
		return appendCanonicalInt64(buf, int64(v))
	case int32:
		return appendCanonicalInt64(buf, int64(v))
	case int64:
		return appendCanonicalInt64(buf, v)
	case uint:
		return appendCanonicalUint64(buf, uint64(v))
	case uint8:
		return appendCanonicalUint64(buf, uint64(v))
	case uint16:
		return appendCanonicalUint64(buf, uint64(v))
	case uint32:
		return appendCanonicalUint64(buf, uint64(v))
	case uint64:
		return appendCanonicalUint64(buf, v)
	case float32, float64:
		return fmt.Errorf("canonical JSON: floating point values are not allowed (%T)", value)
	case map[string]any:
		if v == nil {
			buf.WriteString("null")
			return nil
		}
		return appendCanonicalMap(buf, v, depth)
	case []any:
		if v == nil {
			buf.WriteString("null")
			return nil
		}
		return appendCanonicalArray(buf, v, depth)
	case []string:
		if v == nil {
			buf.WriteString("null")
			return nil
		}
		buf.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := appendCanonicalString(buf, item, true); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	default:
		return fmt.Errorf("canonical JSON: unsupported value type %T", value)
	}
}

func appendCanonicalInt64(buf *bytes.Buffer, v int64) error {
	if v < MinSafeJSONInteger || v > MaxSafeJSONInteger {
		return errors.New("canonical JSON: integer out of safe range")
	}
	buf.WriteString(strconv.FormatInt(v, 10))
	return nil
}

func appendCanonicalUint64(buf *bytes.Buffer, v uint64) error {
	if v > uint64(MaxSafeJSONInteger) {
		return errors.New("canonical JSON: integer out of safe range")
	}
	buf.WriteString(strconv.FormatUint(v, 10))
	return nil
}

// appendCanonicalJSONNumber accepts only base-10 integer syntax without a
// fraction or exponent. -0 is normalized to 0.
func appendCanonicalJSONNumber(buf *bytes.Buffer, s string) error {
	if s == "" {
		return errors.New("canonical JSON: empty number")
	}
	digits := s
	if digits[0] == '-' {
		digits = digits[1:]
	}
	if digits == "" {
		return errors.New("canonical JSON: invalid number")
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return errors.New("canonical JSON: only safe integers are allowed")
		}
	}
	if len(digits) > 1 && digits[0] == '0' {
		return errors.New("canonical JSON: leading zero in number")
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return errors.New("canonical JSON: integer out of safe range")
	}
	if v < MinSafeJSONInteger || v > MaxSafeJSONInteger {
		return errors.New("canonical JSON: integer out of safe range")
	}
	if v == 0 {
		buf.WriteByte('0')
		return nil
	}
	buf.WriteString(strconv.FormatInt(v, 10))
	return nil
}

func appendCanonicalMap(buf *bytes.Buffer, m map[string]any, depth int) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		if !utf8.ValidString(k) {
			return errors.New("canonical JSON: object key is not valid UTF-8")
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		// Object keys are sorted and emitted as-is (no NFC normalization).
		if err := appendCanonicalString(buf, k, false); err != nil {
			return err
		}
		buf.WriteByte(':')
		if err := appendCanonical(buf, m[k], depth+1); err != nil {
			return err
		}
	}
	buf.WriteByte('}')
	return nil
}

func appendCanonicalArray(buf *bytes.Buffer, items []any, depth int) error {
	buf.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := appendCanonical(buf, item, depth+1); err != nil {
			return err
		}
	}
	buf.WriteByte(']')
	return nil
}

func appendCanonicalString(buf *bytes.Buffer, s string, normalize bool) error {
	if !utf8.ValidString(s) {
		return errors.New("canonical JSON: string is not valid UTF-8")
	}
	if !ValidUTF8String(s) {
		return errors.New("canonical JSON: string contains an invalid scalar")
	}
	if normalize {
		s = NormalizeNFC(s)
		if !ValidUTF8String(s) {
			return errors.New("canonical JSON: normalized string is not valid UTF-8")
		}
	}
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				const hexDigits = "0123456789abcdef"
				buf.WriteString(`\u00`)
				buf.WriteByte(hexDigits[(r>>4)&0xF])
				buf.WriteByte(hexDigits[r&0xF])
			} else {
				// Non-ASCII and all other Unicode scalars (including U+2028,
				// U+2029, '/', '<', '>', '&') are emitted directly as UTF-8.
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
	return nil
}

func rectCanonicalValue(r Rect) map[string]any {
	return map[string]any{
		"x":      r.X,
		"y":      r.Y,
		"width":  r.Width,
		"height": r.Height,
	}
}

func targetIdentityCanonicalValue(identity TargetIdentity) (map[string]any, error) {
	switch identity.Kind {
	case "element":
		if identity.Element == nil {
			return nil, errors.New("canonical JSON: element target identity is missing element")
		}
	case "windowPoint":
		// windowPoint never includes an element object, even if one was set.
	default:
		return nil, fmt.Errorf("canonical JSON: unsupported target identity kind %q", identity.Kind)
	}
	out := map[string]any{
		"kind":         identity.Kind,
		"windowId":     identity.WindowID,
		"pid":          identity.PID,
		"windowBounds": rectCanonicalValue(identity.WindowBounds),
	}
	if identity.Kind == "element" {
		el := identity.Element
		runtimeID := make([]any, len(el.RuntimeID))
		for i, item := range el.RuntimeID {
			runtimeID[i] = item
		}
		element := map[string]any{
			"index":        el.Index,
			"runtimeId":    runtimeID,
			"controlType":  el.ControlType,
			"automationId": el.AutomationID,
			"nameDigest":   el.NameDigest,
			"frame":        rectCanonicalValue(el.Frame),
		}
		if el.WindowHandle != nil {
			element["windowHandle"] = *el.WindowHandle
		}
		out["element"] = element
	}
	return out, nil
}

// ActionDigestCanonicalJSON returns the canonical JSON bytes of the action
// digest input object defined by protocol v0.1 §8.3, with exactly these
// fields: actionId, actionSeq, epoch, geometryRevision, normalizedParams,
// normalizedTarget, observationRevision, sessionId, snapshotId, targetIdentity,
// type.
//
// All string values (including IDs, type, params, and targetIdentity strings)
// are NFC normalized by CanonicalJSON; object keys are not normalized.
func ActionDigestCanonicalJSON(in ActionDigestInput) ([]byte, error) {
	identity, err := targetIdentityCanonicalValue(in.TargetIdentity)
	if err != nil {
		return nil, err
	}
	obj := map[string]any{
		"actionId":            in.ActionID,
		"actionSeq":           in.ActionSeq,
		"epoch":               in.Epoch,
		"geometryRevision":    in.GeometryRevision,
		"normalizedParams":    in.NormalizedParams,
		"normalizedTarget":    in.NormalizedTarget,
		"observationRevision": in.ObservationRevision,
		"sessionId":           in.SessionID,
		"snapshotId":          in.SnapshotID,
		"targetIdentity":      identity,
		"type":                in.Type,
	}
	return CanonicalJSON(obj)
}

// ComputeActionDigest returns
// "hmac-sha256:" + lowercaseHex(HMAC-SHA256(key, canonicalJSONBytes)).
func ComputeActionDigest(key []byte, in ActionDigestInput) (string, error) {
	canonical, err := ActionDigestCanonicalJSON(in)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(canonical)
	return "hmac-sha256:" + hex.EncodeToString(mac.Sum(nil)), nil
}

// RandomDigestKey returns a fresh 32-byte CSPRNG digest key. Production code
// must generate its process-lifetime digest key with this function; the fixed
// test key below must never be used in production.
func RandomDigestKey() ([32]byte, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return [32]byte{}, err
	}
	return key, nil
}

// TestDigestKeyHex is the fixed 32-byte test key from protocol v0.1 §8.3. It
// exists only for shared test vectors and unit tests; production runtimes must
// use RandomDigestKey and must never persist, log, or export the key.
const TestDigestKeyHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

// FixedTestDigestKey returns the fixed protocol-v0.1 test key bytes. It is for
// tests and shared vectors only; production code must use RandomDigestKey.
func FixedTestDigestKey() []byte {
	key, err := hex.DecodeString(TestDigestKeyHex)
	if err != nil || len(key) != 32 {
		panic("rtcore: invalid TestDigestKeyHex")
	}
	return key
}
