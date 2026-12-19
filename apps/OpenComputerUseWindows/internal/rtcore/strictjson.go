package rtcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

const maxStrictJSONDepth = 64

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// decodeStrictJSONObject parses raw as a single JSON object using the
// protocol's strict encoding rules: valid UTF-8, no BOM, no duplicate object
// keys, no lone UTF-16 surrogates, no invalid escapes or unescaped C0 controls,
// and no trailing content. Numbers are returned as json.Number.
func decodeStrictJSONObject(raw []byte) (map[string]any, error) {
	if bytes.HasPrefix(raw, utf8BOM) {
		return nil, errors.New("UTF-8 BOM is not allowed")
	}
	if !ValidUTF8String(string(raw)) {
		return nil, errors.New("invalid UTF-8")
	}
	if err := scanJSONStrings(raw); err != nil {
		return nil, err
	}
	trimmed := bytes.Trim(raw, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("expected a single JSON object")
	}
	if err := validateUniqueJSONKeys(trimmed); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.New("malformed JSON")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("trailing content after JSON object")
	}
	object, ok := value.(map[string]any)
	if !ok || object == nil {
		return nil, errors.New("expected a single JSON object")
	}
	return object, nil
}

func validateUniqueJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := validateUniqueJSONValueTokens(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing content after JSON value")
	}
	return nil
}

func validateUniqueJSONValueTokens(decoder *json.Decoder, depth int) error {
	if depth > maxStrictJSONDepth {
		return errors.New("JSON nesting is too deep")
	}
	token, err := decoder.Token()
	if err != nil {
		return errors.New("malformed JSON value")
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return errors.New("malformed JSON object")
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("malformed JSON object key")
			}
			if _, exists := seen[key]; exists {
				return errors.New("duplicate JSON object key")
			}
			seen[key] = struct{}{}
			if err := validateUniqueJSONValueTokens(decoder, depth+1); err != nil {
				return err
			}
		}
		endToken, err := decoder.Token()
		if err != nil {
			return errors.New("malformed JSON object")
		}
		if endDelimiter, ok := endToken.(json.Delim); !ok || endDelimiter != '}' {
			return errors.New("malformed JSON object")
		}
	case '[':
		for decoder.More() {
			if err := validateUniqueJSONValueTokens(decoder, depth+1); err != nil {
				return err
			}
		}
		endToken, err := decoder.Token()
		if err != nil {
			return errors.New("malformed JSON array")
		}
		if endDelimiter, ok := endToken.(json.Delim); !ok || endDelimiter != ']' {
			return errors.New("malformed JSON array")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}

// scanJSONStrings rejects invalid string escapes, lone UTF-16 surrogates and
// unescaped C0 controls. The surrounding byte slice must already be valid
// UTF-8.
func scanJSONStrings(data []byte) error {
	for i := 0; i < len(data); {
		if data[i] != '"' {
			i++
			continue
		}
		next, err := scanJSONString(data, i)
		if err != nil {
			return err
		}
		i = next
	}
	return nil
}

func scanJSONString(data []byte, start int) (int, error) {
	i := start + 1
	for i < len(data) {
		c := data[i]
		if c == '"' {
			return i + 1, nil
		}
		if c < 0x20 {
			return 0, errors.New("unescaped C0 control character in string")
		}
		if c != '\\' {
			i++
			continue
		}
		i++
		if i >= len(data) {
			return 0, errors.New("unterminated escape in string")
		}
		switch data[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			value, next, err := parseJSONHex4(data, i+1)
			if err != nil {
				return 0, err
			}
			i = next
			if value >= 0xD800 && value <= 0xDBFF {
				if i+2 > len(data) || data[i] != '\\' || data[i+1] != 'u' {
					return 0, errors.New("unpaired high surrogate in string")
				}
				low, nextLow, err := parseJSONHex4(data, i+2)
				if err != nil {
					return 0, err
				}
				if low < 0xDC00 || low > 0xDFFF {
					return 0, errors.New("unpaired high surrogate in string")
				}
				i = nextLow
			} else if value >= 0xDC00 && value <= 0xDFFF {
				return 0, errors.New("unpaired low surrogate in string")
			}
		default:
			return 0, errors.New("invalid escape in string")
		}
	}
	return 0, errors.New("unterminated string")
}

func parseJSONHex4(data []byte, start int) (uint16, int, error) {
	if start+4 > len(data) {
		return 0, 0, errors.New("short unicode escape in string")
	}
	var value uint16
	for i := 0; i < 4; i++ {
		c := data[start+i]
		var digit uint16
		switch {
		case c >= '0' && c <= '9':
			digit = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			digit = uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			digit = uint16(c-'A') + 10
		default:
			return 0, 0, errors.New("invalid unicode escape in string")
		}
		value = value<<4 | digit
	}
	return value, start + 4, nil
}
