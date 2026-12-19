package rtcore

import (
	"encoding/json"
	"strings"
	"testing"
)

type actionVectorFile struct {
	Version string `json:"version"`
	Cases   []struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		Input struct {
			Raw string `json:"raw"`
		} `json:"input"`
		Expected struct {
			OK         bool   `json:"ok"`
			Type       string `json:"type"`
			Normalized any    `json:"normalized"`
			OcuCode    string `json:"ocuCode"`
			Field      string `json:"field"`
		} `json:"expected"`
	} `json:"cases"`
}

func TestActionSchemaVectors(t *testing.T) {
	var vectors actionVectorFile
	decodeVectorFile(t, "action-schema.json", &vectors)
	if vectors.Version != "0.1" {
		t.Fatalf("vector version = %q, want 0.1", vectors.Version)
	}
	if len(vectors.Cases) == 0 {
		t.Fatal("no action schema vectors")
	}
	for _, tc := range vectors.Cases {
		if tc.Kind != "action_schema" {
			t.Fatalf("%s: kind = %q", tc.ID, tc.Kind)
		}
		parsed, perr := ParseActionObject([]byte(tc.Input.Raw))
		if tc.Expected.OK {
			if perr != nil {
				t.Errorf("%s: unexpected error: %v", tc.ID, perr)
				continue
			}
			if tc.Expected.Type != "" && parsed.Type != tc.Expected.Type {
				t.Errorf("%s: type = %q, want %q", tc.ID, parsed.Type, tc.Expected.Type)
			}
			if tc.Expected.Normalized != nil {
				got, err := CanonicalJSON(parsed.CanonicalAction)
				if err != nil {
					t.Errorf("%s: canonicalize parsed action: %v", tc.ID, err)
					continue
				}
				want, err := CanonicalJSON(tc.Expected.Normalized)
				if err != nil {
					t.Errorf("%s: canonicalize expected normalized: %v", tc.ID, err)
					continue
				}
				if string(got) != string(want) {
					t.Errorf("%s: normalized = %s, want %s", tc.ID, got, want)
				}
			}
			continue
		}
		if perr == nil {
			t.Errorf("%s: expected error %s, got success %+v", tc.ID, tc.Expected.OcuCode, parsed)
			continue
		}
		if perr.OcuCode != tc.Expected.OcuCode {
			t.Errorf("%s: ocuCode = %q, want %q (error: %v)", tc.ID, perr.OcuCode, tc.Expected.OcuCode, perr)
		}
		if tc.Expected.Field != "" && perr.Field != tc.Expected.Field {
			t.Errorf("%s: field = %q, want %q", tc.ID, perr.Field, tc.Expected.Field)
		}
		if strings.Contains(tc.Input.Raw, "SECRET_") {
			if strings.Contains(perr.Error(), "SECRET_") || strings.Contains(perr.Reason, "SECRET_") {
				t.Errorf("%s: error echoed sensitive action content: %v", tc.ID, perr)
			}
		}
	}
}

func mustActionJSON(t *testing.T, obj map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal action: %v", err)
	}
	return raw
}

func TestActionSchemaLengthBoundaries(t *testing.T) {
	elementTarget := map[string]any{
		"kind":         "element",
		"snapshotId":   "snap_7",
		"elementIndex": 0,
	}

	// type_text: 102400 UTF-8 bytes after NFC is accepted; one more byte is not.
	okText := strings.Repeat("a", 102400)
	parsed, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "type_text",
		"target": elementTarget,
		"params": map[string]any{"text": okText},
	}))
	if perr != nil {
		t.Fatalf("type_text 102400 bytes rejected: %v", perr)
	}
	if len(parsed.Params["text"].(string)) != 102400 {
		t.Fatalf("type_text normalized length = %d", len(parsed.Params["text"].(string)))
	}
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "type_text",
		"target": elementTarget,
		"params": map[string]any{"text": okText + "a"},
	})); perr == nil || perr.OcuCode != OcuCodeInvalidParams || perr.Field != "params.text" {
		t.Fatalf("type_text 102401 bytes: got %v, want invalid params.text", perr)
	}

	// NFC happens before byte-length validation: 51200 NFD "e\u0301" are
	// 153600 bytes raw but 102400 bytes after NFC.
	nfdBoundary := strings.Repeat("e\u0301", 51200)
	parsed, perr = ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "type_text",
		"target": elementTarget,
		"params": map[string]any{"text": nfdBoundary},
	}))
	if perr != nil {
		t.Fatalf("type_text NFD boundary rejected: %v", perr)
	}
	if got := parsed.Params["text"].(string); len(got) != 102400 || strings.Contains(got, "e\u0301") {
		t.Fatalf("type_text NFD boundary not NFC normalized: len=%d", len(got))
	}
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "type_text",
		"target": elementTarget,
		"params": map[string]any{"text": nfdBoundary + "e\u0301"},
	})); perr == nil || perr.Field != "params.text" {
		t.Fatalf("type_text NFD over boundary: got %v, want invalid params.text", perr)
	}

	// set_value allows empty through 102400 bytes.
	parsed, perr = ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "set_value",
		"target": elementTarget,
		"params": map[string]any{"value": okText},
	}))
	if perr != nil {
		t.Fatalf("set_value 102400 bytes rejected: %v", perr)
	}
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "set_value",
		"target": elementTarget,
		"params": map[string]any{"value": okText + "a"},
	})); perr == nil || perr.Field != "params.value" {
		t.Fatalf("set_value 102401 bytes: got %v, want invalid params.value", perr)
	}

	// press_key: 1..128 UTF-8 bytes after NFC.
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "press_key",
		"target": elementTarget,
		"params": map[string]any{"key": strings.Repeat("k", 128)},
	})); perr != nil {
		t.Fatalf("press_key 128 bytes rejected: %v", perr)
	}
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "press_key",
		"target": elementTarget,
		"params": map[string]any{"key": strings.Repeat("k", 129)},
	})); perr == nil || perr.Field != "params.key" {
		t.Fatalf("press_key 129 bytes: got %v, want invalid params.key", perr)
	}
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "press_key",
		"target": elementTarget,
		"params": map[string]any{"key": strings.Repeat("e\u0301", 64)},
	})); perr != nil {
		t.Fatalf("press_key NFC 128-byte boundary rejected: %v", perr)
	}

	// snapshotId: non-empty string up to 128 scalars.
	okSnapshot := strings.Repeat("s", 128)
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type": "click",
		"target": map[string]any{
			"kind":         "element",
			"snapshotId":   okSnapshot,
			"elementIndex": 0,
		},
		"params": map[string]any{},
	})); perr != nil {
		t.Fatalf("snapshotId 128 chars rejected: %v", perr)
	}
	if _, perr := ParseActionObject(mustActionJSON(t, map[string]any{
		"type": "click",
		"target": map[string]any{
			"kind":         "element",
			"snapshotId":   okSnapshot + "s",
			"elementIndex": 0,
		},
		"params": map[string]any{},
	})); perr == nil || perr.Field != "target.snapshotId" {
		t.Fatalf("snapshotId 129 chars: got %v, want invalid target.snapshotId", perr)
	}
}

func TestStreamIDValid(t *testing.T) {
	valid := []string{"a", "A-Z_09", "stream_123", "abc-DEF_09", strings.Repeat("a", 64)}
	for _, s := range valid {
		if !StreamIDValid(s) {
			t.Errorf("StreamIDValid(%q) = false, want true", s)
		}
	}
	invalid := []string{
		"",
		strings.Repeat("a", 65),
		"a.b",
		"a b",
		"a\n",
		"a/b",
		"é",
		"a:b",
	}
	for _, s := range invalid {
		if StreamIDValid(s) {
			t.Errorf("StreamIDValid(%q) = true, want false", s)
		}
	}
}
