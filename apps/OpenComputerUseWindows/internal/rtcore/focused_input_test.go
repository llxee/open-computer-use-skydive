package rtcore

import (
	"strings"
	"testing"
)

func TestParseFocusedInputActionValid(t *testing.T) {
	raw := `{"type":"press_key","target":{"kind":"focused","snapshotId":"snap_9"},"params":{"key":"ctrl+shift+s"}}`
	parsed, perr := ParseFocusedInputAction([]byte(raw))
	if perr != nil {
		t.Fatalf("valid focused press_key rejected: %v", perr)
	}
	if parsed.Type != "press_key" {
		t.Fatalf("type = %q, want press_key", parsed.Type)
	}
	if len(parsed.Target) != 2 || parsed.Target["kind"] != "focused" || parsed.Target["snapshotId"] != "snap_9" {
		t.Fatalf("target = %#v", parsed.Target)
	}
	if parsed.Params["method"] != "auto" || parsed.Params["key"] != "ctrl+shift+s" {
		t.Fatalf("params = %#v", parsed.Params)
	}
	canonical, err := CanonicalJSON(parsed.CanonicalAction)
	if err != nil {
		t.Fatalf("canonicalize parsed action: %v", err)
	}
	want := `{"params":{"key":"ctrl+shift+s","method":"auto"},"target":{"kind":"focused","snapshotId":"snap_9"},"type":"press_key"}`
	if string(canonical) != want {
		t.Fatalf("canonical action = %s, want %s", canonical, want)
	}

	// type_text uses standard NFC normalization and accepts explicit method auto.
	parsed, perr = ParseFocusedInputAction([]byte(`{"type":"type_text","target":{"kind":"focused","snapshotId":"snap_10"},"params":{"method":"auto","text":"e\u0301"}}`))
	if perr != nil {
		t.Fatalf("valid focused type_text rejected: %v", perr)
	}
	if parsed.Type != "type_text" || parsed.Params["method"] != "auto" || parsed.Params["text"] != "é" {
		t.Fatalf("focused type_text parsed = %+v", parsed)
	}
	canonical, err = CanonicalJSON(parsed.CanonicalAction)
	if err != nil {
		t.Fatalf("canonicalize parsed type_text: %v", err)
	}
	want = `{"params":{"method":"auto","text":"é"},"target":{"kind":"focused","snapshotId":"snap_10"},"type":"type_text"}`
	if string(canonical) != want {
		t.Fatalf("canonical type_text = %s, want %s", canonical, want)
	}

	// Snapshot IDs allow 128 scalars, matching existing target parsing.
	parsed, perr = ParseFocusedInputAction(mustActionJSON(t, map[string]any{
		"type":   "press_key",
		"target": map[string]any{"kind": "focused", "snapshotId": strings.Repeat("s", 128)},
		"params": map[string]any{"key": "enter"},
	}))
	if perr != nil {
		t.Fatalf("focused press_key with 128-scalar snapshotId rejected: %v", perr)
	}
	if len(parsed.Target["snapshotId"].(string)) != 128 {
		t.Fatalf("snapshotId not preserved: %#v", parsed.Target)
	}
}

func TestParseFocusedInputActionInvalid(t *testing.T) {
	focusedTarget := map[string]any{"kind": "focused", "snapshotId": "snap_1"}
	press := func(params any) []byte {
		return mustActionJSON(t, map[string]any{
			"type":   "press_key",
			"target": focusedTarget,
			"params": params,
		})
	}
	text := func(params any) []byte {
		return mustActionJSON(t, map[string]any{
			"type":   "type_text",
			"target": focusedTarget,
			"params": params,
		})
	}

	cases := []struct {
		name   string
		raw    string
		field  string
		reason string
	}{
		{"missing type", `{"target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a"}}`, "type", "missing_field"},
		{"non-string type", `{"type":5,"target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a"}}`, "type", "expected_string"},
		{"unsupported click type", `{"type":"click","target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a"}}`, "type", "unsupported_type"},
		{"unsupported restore type", `{"type":"restore_window","target":{"kind":"focused","snapshotId":"s"},"params":{}}`, "type", "unsupported_type"},
		{"extra top-level field", `{"type":"press_key","target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a"},"extra":1}`, "extra", "unexpected_field"},
		{"missing target", `{"type":"press_key","params":{"key":"a"}}`, "target", "missing_field"},
		{"non-object target", `{"type":"press_key","target":null,"params":{"key":"a"}}`, "target", "expected_object"},
		{"missing target kind", `{"type":"press_key","target":{"snapshotId":"s"},"params":{"key":"a"}}`, "target.kind", "missing_field"},
		{"non-string target kind", `{"type":"press_key","target":{"kind":5,"snapshotId":"s"},"params":{"key":"a"}}`, "target.kind", "expected_string"},
		{"element target kind", `{"type":"press_key","target":{"kind":"element","snapshotId":"s","elementIndex":0},"params":{"key":"a"}}`, "target.kind", "unsupported_kind"},
		{"desktop target kind", `{"type":"type_text","target":{"kind":"desktopWindow","snapshotId":"s","windowId":1},"params":{"text":"a"}}`, "target.kind", "unsupported_kind"},
		{"extra target field", `{"type":"press_key","target":{"kind":"focused","snapshotId":"s","x":1},"params":{"key":"a"}}`, "target.x", "unexpected_field"},
		{"missing snapshotId", `{"type":"press_key","target":{"kind":"focused"},"params":{"key":"a"}}`, "target.snapshotId", "missing_field"},
		{"non-string snapshotId", `{"type":"press_key","target":{"kind":"focused","snapshotId":5},"params":{"key":"a"}}`, "target.snapshotId", "expected_string"},
		{"empty snapshotId", `{"type":"press_key","target":{"kind":"focused","snapshotId":""},"params":{"key":"a"}}`, "target.snapshotId", "empty"},
		{"too-long snapshotId", `{"type":"press_key","target":{"kind":"focused","snapshotId":"` + strings.Repeat("s", 129) + `"},"params":{"key":"a"}}`, "target.snapshotId", "too_long"},
		{"missing params", `{"type":"press_key","target":{"kind":"focused","snapshotId":"s"}}`, "params", "missing_field"},
		{"non-object params", `{"type":"press_key","target":{"kind":"focused","snapshotId":"s"},"params":[]}`, "params", "expected_object"},
		{"press_key extra params field", string(press(map[string]any{"key": "a", "text": "x"})), "params.text", "unexpected_field"},
		{"press_key missing key", string(press(map[string]any{})), "params.key", "missing_field"},
		{"press_key non-string key", string(press(map[string]any{"key": 5})), "params.key", "expected_string"},
		{"press_key empty key", string(press(map[string]any{"key": ""})), "params.key", "key_length"},
		{"press_key invalid chord", string(press(map[string]any{"key": "ctrl+a+b"})), "params.key", "chord_multiple_base_keys"},
		{"press_key bad method", string(press(map[string]any{"key": "a", "method": "app_post"})), "params.method", "unsupported_value"},
		{"press_key non-string method", string(press(map[string]any{"key": "a", "method": 1})), "params.method", "expected_string"},
		{"type_text extra params field", string(text(map[string]any{"text": "x", "key": "a"})), "params.key", "unexpected_field"},
		{"type_text missing text", string(text(map[string]any{})), "params.text", "missing_field"},
		{"type_text non-string text", string(text(map[string]any{"text": 5})), "params.text", "expected_string"},
		{"type_text empty text", string(text(map[string]any{"text": ""})), "params.text", "text_length"},
		{"type_text bad method", string(text(map[string]any{"text": "x", "method": "app_post"})), "params.method", "unsupported_value"},
		{"duplicate top-level key", `{"type":"press_key","type":"press_key","target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a"}}`, "", "duplicate JSON object key"},
		{"duplicate target key", `{"type":"press_key","target":{"kind":"focused","snapshotId":"s","snapshotId":"t"},"params":{"key":"a"}}`, "", "duplicate JSON object key"},
		{"duplicate params key", `{"type":"press_key","target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a","key":"b"}}`, "", "duplicate JSON object key"},
	}
	for _, tc := range cases {
		_, perr := ParseFocusedInputAction([]byte(tc.raw))
		if perr == nil {
			t.Errorf("%s accepted, want error", tc.name)
			continue
		}
		if perr.OcuCode != OcuCodeInvalidParams || perr.Field != tc.field || perr.Reason != tc.reason {
			t.Errorf("%s error = %+v, want invalid_params %s %s", tc.name, perr, tc.field, tc.reason)
		}
	}
}

func TestParseFocusedInputActionGlobalMethodSafety(t *testing.T) {
	// Global method detection precedes schema validation, matching ParseActionObject.
	_, perr := ParseFocusedInputAction([]byte(`{"type":"click","target":{"kind":"focused","snapshotId":"s"},"params":{"method":"global"}}`))
	if perr == nil || perr.OcuCode != OcuCodeGlobalInputDisabled || perr.Field != "params.method" {
		t.Fatalf("global method error = %v, want safety/global_input_disabled params.method", perr)
	}
	_, perr = ParseFocusedInputAction([]byte(`{"type":"press_key","target":{"kind":"focused","snapshotId":"s"},"params":{"key":"a"},"keyMethod":"global"}`))
	if perr == nil || perr.OcuCode != OcuCodeGlobalInputDisabled || perr.Field != "keyMethod" {
		t.Fatalf("top-level global method error = %v, want safety/global_input_disabled keyMethod", perr)
	}
}

func TestParseFocusedInputActionDoesNotExpandLegacyParser(t *testing.T) {
	lines := []string{
		`{"type":"press_key","target":{"kind":"focused","snapshotId":"snap_1"},"params":{"key":"ctrl+a"}}`,
		`{"type":"type_text","target":{"kind":"focused","snapshotId":"snap_1"},"params":{"text":"hello"}}`,
	}
	for _, line := range lines {
		_, perr := ParseActionObject([]byte(line))
		if perr == nil || perr.OcuCode != OcuCodeInvalidParams || perr.Field != "target.kind" || perr.Reason != "unsupported_kind" {
			t.Errorf("legacy ParseActionObject accepted/rejected focused line %s with %v, want invalid_params target.kind unsupported_kind", line, perr)
		}
	}
	// Legacy ParsedAction acceptance for element press_key is unchanged.
	legacy, perr := ParseActionObject([]byte(`{"type":"press_key","target":{"kind":"element","snapshotId":"snap_1","elementIndex":0},"params":{"key":"ctrl+a"}}`))
	if perr != nil {
		t.Fatalf("legacy element press_key rejected: %v", perr)
	}
	if legacy.Target["kind"] != "element" || legacy.Target["elementIndex"] != int64(0) {
		t.Fatalf("legacy element parse = %#v", legacy.Target)
	}
	// The opt-in parser rejects the legacy element target shape.
	if _, perr := ParseFocusedInputAction([]byte(`{"type":"press_key","target":{"kind":"element","snapshotId":"snap_1","elementIndex":0},"params":{"key":"ctrl+a"}}`)); perr == nil || perr.Field != "target.kind" || perr.Reason != "unsupported_kind" {
		t.Fatalf("focused parser element target error = %v, want target.kind unsupported_kind", perr)
	}
}
