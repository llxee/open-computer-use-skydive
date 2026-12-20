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

func TestParseKeyChordValid(t *testing.T) {
	cases := []struct {
		key       string
		canonical string
		modifiers []string
		baseKey   string
	}{
		{"ctrl+alt+e", "ctrl+alt+e", []string{"ctrl", "alt"}, "e"},
		{"control+shift+s", "ctrl+shift+s", []string{"ctrl", "shift"}, "s"},
		{"SHIFT+DELETE", "shift+delete", []string{"shift"}, "delete"},
		{"super+c", "win+c", []string{"win"}, "c"},
		{"Cmd+Alt+F4", "alt+win+f4", []string{"alt", "win"}, "f4"},
		{"meta+tab", "win+tab", []string{"win"}, "tab"},
		{"win+r", "win+r", []string{"win"}, "r"},
		{"shift+del", "shift+delete", []string{"shift"}, "delete"},
		{"ctrl+f12", "ctrl+f12", []string{"ctrl"}, "f12"},
		{"ctrl+kp_0", "ctrl+kp_0", []string{"ctrl"}, "kp_0"},
		{"alt+enter", "alt+enter", []string{"alt"}, "enter"},
		{"ctrl+esc", "ctrl+escape", []string{"ctrl"}, "escape"},
		{"ctrl+page_down", "ctrl+page_down", []string{"ctrl"}, "page_down"},
		{"ctrl+prior", "ctrl+page_up", []string{"ctrl"}, "page_up"},
		{"win+space", "win+space", []string{"win"}, "space"},
	}
	for _, tc := range cases {
		chord, perr := ParseKeyChord(tc.key)
		if perr != nil {
			t.Errorf("ParseKeyChord(%q) error = %v", tc.key, perr)
			continue
		}
		if chord.Canonical != tc.canonical || chord.BaseKey != tc.baseKey {
			t.Errorf("ParseKeyChord(%q) = %q base %q, want %q base %q", tc.key, chord.Canonical, chord.BaseKey, tc.canonical, tc.baseKey)
		}
		if strings.Join(chord.Modifiers, "+") != strings.Join(tc.modifiers, "+") {
			t.Errorf("ParseKeyChord(%q) modifiers = %v, want %v", tc.key, chord.Modifiers, tc.modifiers)
		}
	}
}

func TestParseKeyChordInvalid(t *testing.T) {
	cases := []struct {
		key    string
		reason string
	}{
		{"ctrl+", "chord_empty_segment"},
		{"+a", "chord_empty_segment"},
		{"ctrl++a", "chord_empty_segment"},
		{"ctrl+a+", "chord_empty_segment"},
		{"ctrl+a+b", "chord_multiple_base_keys"},
		{"ctrl+a+delete", "chord_multiple_base_keys"},
		{"ctrl+ctrl+a", "chord_duplicate_modifier"},
		{"ctrl+control+a", "chord_duplicate_modifier"},
		{"ctrl+alt+win+super+a", "chord_duplicate_modifier"},
		{"hyper+a", "chord_unsupported_modifier"},
		{"ctrl+foo+a", "chord_unsupported_modifier"},
		{"ctrl+shift", "chord_missing_base_key"},
		{"ctrl+win", "chord_missing_base_key"},
		{"ctrl+ctrl", "chord_missing_base_key"},
		{"ctrl+alt+delete", "chord_secure_attention_sequence"},
		{"ctrl+alt+shift+delete", "chord_secure_attention_sequence"},
		{"ctrl+unknown", "chord_unsupported_base_key"},
		{"ctrl+f13", "chord_unsupported_base_key"},
		{"ctrl+kp_10", "chord_unsupported_base_key"},
		{"ctrl+ä", "chord_unsupported_base_key"},
		{"ctrl+ f", "chord_unsupported_base_key"},
		{" ctrl+a", "chord_unsupported_modifier"},
	}
	for _, tc := range cases {
		chord, perr := ParseKeyChord(tc.key)
		if perr == nil {
			t.Errorf("ParseKeyChord(%q) = %+v, want error %s", tc.key, chord, tc.reason)
			continue
		}
		if perr.OcuCode != OcuCodeInvalidParams || perr.Field != "params.key" || perr.Reason != tc.reason {
			t.Errorf("ParseKeyChord(%q) error = %+v, want invalid_params params.key %s", tc.key, perr, tc.reason)
		}
	}
	if _, perr := ParseKeyChord("a"); perr == nil || perr.Reason != "chord_syntax" {
		t.Errorf("ParseKeyChord single key error = %v, want chord_syntax", perr)
	}
}

func TestActionPressKeyChordValidation(t *testing.T) {
	elementTarget := map[string]any{
		"kind":         "element",
		"snapshotId":   "snap_7",
		"elementIndex": 0,
	}
	press := func(key string) (ParsedAction, *ActionParseError) {
		return ParseActionObject(mustActionJSON(t, map[string]any{
			"type":   "press_key",
			"target": elementTarget,
			"params": map[string]any{"key": key},
		}))
	}

	for _, key := range []string{"ctrl+alt+e", "ctrl+a", "ctrl+c", "ctrl+shift+s", "alt+f4", "shift+delete", "SHIFT+DEL", "super+c", "Control+Win+Space", "ctrl+f12", "ctrl+kp_9", "alt+enter"} {
		parsed, perr := press(key)
		if perr != nil {
			t.Errorf("press_key %q rejected: %v", key, perr)
			continue
		}
		if parsed.Params["key"] != key {
			t.Errorf("press_key %q normalized key to %v; legacy protocol form must be preserved", key, parsed.Params["key"])
		}
	}

	// Legacy single-key strings remain accepted unchanged (including keys the
	// Windows bridge validates later).
	for _, key := range []string{"enter", "Return", "a", "f12", "kp_0", "single_key_like_legacy"} {
		parsed, perr := press(key)
		if perr != nil {
			t.Errorf("legacy single press_key %q rejected: %v", key, perr)
			continue
		}
		if parsed.Params["key"] != key {
			t.Errorf("legacy single press_key %q normalized to %v", key, parsed.Params["key"])
		}
	}

	for _, tc := range []struct {
		key    string
		reason string
	}{
		{"ctrl+", "chord_empty_segment"},
		{"+", "chord_empty_segment"},
		{"ctrl++a", "chord_empty_segment"},
		{"ctrl+a+b", "chord_multiple_base_keys"},
		{"ctrl+ctrl+a", "chord_duplicate_modifier"},
		{"hyper+a", "chord_unsupported_modifier"},
		{"ctrl+shift", "chord_missing_base_key"},
		{"ctrl+notakey", "chord_unsupported_base_key"},
		{"ctrl+alt+delete", "chord_secure_attention_sequence"},
	} {
		_, perr := press(tc.key)
		if perr == nil {
			t.Errorf("press_key %q accepted, want invalid_params", tc.key)
			continue
		}
		if perr.OcuCode != OcuCodeInvalidParams || perr.Field != "params.key" || perr.Reason != tc.reason {
			t.Errorf("press_key %q error = %+v, want invalid_params params.key %s", tc.key, perr, tc.reason)
		}
	}

	// Rejected chord errors never echo the key text.
	_, perr := press("ctrl+SECRET_KEY_TOKEN")
	if perr == nil {
		t.Fatal("press_key with secret-like unsupported base accepted")
	}
	if strings.Contains(perr.Error(), "SECRET") || strings.Contains(perr.Reason, "SECRET") {
		t.Fatalf("press_key error echoed key content: %v", perr)
	}
}

func TestActionDesktopPointValidation(t *testing.T) {
	parse := func(value map[string]any) (ParsedAction, *ActionParseError) {
		return ParseActionObject(mustActionJSON(t, map[string]any{
			"type":   "click",
			"target": value["target"],
			"params": value["params"],
		}))
	}
	valid := map[string]any{
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": -120, "y": 400},
		"params": map[string]any{"button": "left", "clickCount": int64(2), "waitForWindowMs": int64(1000)},
	}
	parsed, perr := parse(valid)
	if perr != nil {
		t.Fatalf("valid desktopPoint rejected: %v", perr)
	}
	if parsed.Target["kind"] != "desktopPoint" || parsed.Target["x"] != int64(-120) || parsed.Target["y"] != int64(400) {
		t.Fatalf("desktopPoint target = %#v", parsed.Target)
	}
	if parsed.Params["method"] != "auto" || parsed.Params["waitForWindowMs"] != int64(1000) {
		t.Fatalf("desktopPoint params = %#v", parsed.Params)
	}
	// Omitting waitForWindowMs preserves the legacy click params shape.
	plain := map[string]any{
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 10, "y": 20},
		"params": map[string]any{},
	}
	parsed, perr = parse(plain)
	if perr != nil {
		t.Fatalf("plain desktopPoint rejected: %v", perr)
	}
	if _, exists := parsed.Params["waitForWindowMs"]; exists {
		t.Fatalf("omitted waitForWindowMs should stay omitted: %#v", parsed.Params)
	}

	reject := []struct {
		name   string
		target map[string]any
		params map[string]any
		field  string
		reason string
	}{
		{"missing x", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "y": 1}, map[string]any{}, "target.x", "missing_field"},
		{"x out of range high", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": int64(maxDesktopCoordAbs + 1), "y": 1}, map[string]any{}, "target.x", "out_of_range"},
		{"y out of range low", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": int64(-maxDesktopCoordAbs - 1)}, map[string]any{}, "target.y", "out_of_range"},
		{"fractional x", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1.5, "y": 1}, map[string]any{}, "target.x", "expected_integer"},
		{"empty snapshot", map[string]any{"kind": "desktopPoint", "snapshotId": "", "x": 1, "y": 1}, map[string]any{}, "target.snapshotId", "empty"},
		{"unknown target field", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1, "windowId": 5}, map[string]any{}, "target.windowId", "unexpected_field"},
		{"accessibility method", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"method": "accessibility"}, "params.method", "method_not_allowed_for_desktop_point"},
		{"app_post method", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"method": "app_post"}, "params.method", "method_not_allowed_for_desktop_point"},
		{"wait too large", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"waitForWindowMs": int64(MaxDesktopWaitForWindowMs + 1)}, "params.waitForWindowMs", "out_of_range"},
		{"wait negative", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"waitForWindowMs": int64(-1)}, "params.waitForWindowMs", "out_of_range"},
	}
	for _, tc := range reject {
		_, perr := parse(map[string]any{"target": tc.target, "params": tc.params})
		if perr == nil {
			t.Errorf("%s accepted, want error", tc.name)
			continue
		}
		if perr.OcuCode != OcuCodeInvalidParams || perr.Field != tc.field || perr.Reason != tc.reason {
			t.Errorf("%s error = %+v, want %s %s", tc.name, perr, tc.field, tc.reason)
		}
	}

	// waitForWindowMs is only meaningful for desktopPoint clicks.
	_, perr = parse(map[string]any{
		"target": map[string]any{"kind": "element", "snapshotId": "snap_3", "elementIndex": 0},
		"params": map[string]any{"waitForWindowMs": int64(500)},
	})
	if perr == nil || perr.Field != "params.waitForWindowMs" || perr.Reason != "requires_desktop_point" {
		t.Fatalf("element click with waitForWindowMs error = %v", perr)
	}

	// Generic global input stays rejected even on desktopPoint targets.
	_, perr = parse(map[string]any{
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1},
		"params": map[string]any{"method": "global"},
	})
	if perr == nil || perr.OcuCode != OcuCodeGlobalInputDisabled {
		t.Fatalf("desktopPoint method global error = %v, want global_input_disabled", perr)
	}

	// desktopPoint is click-only.
	_, perr = ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "scroll",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1},
		"params": map[string]any{"direction": "down", "pages": 1},
	}))
	if perr == nil || perr.OcuCode != OcuCodeInvalidParams {
		t.Fatalf("scroll desktopPoint error = %v, want invalid params", perr)
	}

	// desktopElement is the additive observed-shell-element target for click.
	parsed, perr = parse(map[string]any{
		"target": map[string]any{"kind": "desktopElement", "snapshotId": "snap_3", "elementIndex": 7},
		"params": map[string]any{"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": 2000},
	})
	if perr != nil {
		t.Fatalf("valid desktopElement rejected: %v", perr)
	}
	if parsed.Target["kind"] != "desktopElement" || parsed.Target["elementIndex"] != int64(7) || parsed.Params["waitForWindowMs"] != int64(2000) {
		t.Fatalf("desktopElement parsed = target %#v params %#v", parsed.Target, parsed.Params)
	}
	_, perr = parse(map[string]any{
		"target": map[string]any{"kind": "desktopElement", "snapshotId": "snap_3", "elementIndex": 7},
		"params": map[string]any{"method": "app_post"},
	})
	if perr == nil || perr.Field != "params.method" || perr.Reason != "method_not_allowed_for_desktop_point" {
		t.Fatalf("desktopElement app_post error = %v", perr)
	}
	_, perr = ParseActionObject(mustActionJSON(t, map[string]any{
		"type":   "type_text",
		"target": map[string]any{"kind": "desktopElement", "snapshotId": "snap_3", "elementIndex": 7},
		"params": map[string]any{"text": "x"},
	}))
	if perr == nil || perr.OcuCode != OcuCodeInvalidParams {
		t.Fatalf("type_text desktopElement error = %v, want invalid params", perr)
	}
}

func TestActionDesktopHoverDragValidation(t *testing.T) {
	parseAction := func(obj map[string]any) (ParsedAction, *ActionParseError) {
		return ParseActionObject(mustActionJSON(t, obj))
	}
	hover, perr := parseAction(map[string]any{
		"type":   "hover",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 5, "y": 6},
		"params": map[string]any{},
	})
	if perr != nil {
		t.Fatalf("valid hover rejected: %v", perr)
	}
	if hover.Params["method"] != "auto" || hover.Params["durationMs"] != int64(DefaultDesktopHoverMs) {
		t.Fatalf("hover defaults = %#v", hover.Params)
	}
	hover, perr = parseAction(map[string]any{
		"type":   "hover",
		"target": map[string]any{"kind": "desktopElement", "snapshotId": "snap_3", "elementIndex": 2},
		"params": map[string]any{"durationMs": 0},
	})
	if perr != nil || hover.Params["durationMs"] != int64(0) {
		t.Fatalf("hover explicit zero = %#v err=%v", hover.Params, perr)
	}

	drag, perr := parseAction(map[string]any{
		"type":   "drag",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 5, "y": 6},
		"params": map[string]any{"toX": 50, "toY": 60},
	})
	if perr != nil {
		t.Fatalf("valid drag rejected: %v", perr)
	}
	if drag.Params["method"] != "auto" || drag.Params["button"] != "left" ||
		drag.Params["toX"] != int64(50) || drag.Params["toY"] != int64(60) ||
		drag.Params["durationMs"] != int64(DefaultDesktopDragMs) {
		t.Fatalf("drag defaults = %#v", drag.Params)
	}
	drag, perr = parseAction(map[string]any{
		"type":   "drag",
		"target": map[string]any{"kind": "desktopElement", "snapshotId": "snap_3", "elementIndex": 2},
		"params": map[string]any{"method": "auto", "button": "right", "toX": -10, "toY": 20, "durationMs": 1},
	})
	if perr != nil || drag.Params["button"] != "right" || drag.Params["durationMs"] != int64(1) {
		t.Fatalf("drag explicit fields = %#v err=%v", drag.Params, perr)
	}

	move, perr := parseAction(map[string]any{
		"type":   "move",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 200, "y": 100},
		"params": map[string]any{},
	})
	if perr != nil {
		t.Fatalf("valid move rejected: %v", perr)
	}
	if move.Params["method"] != "auto" || move.Params["speedPxPerSec"] != int64(DefaultDesktopMoveSpeedPxPerSec) {
		t.Fatalf("move defaults = %#v", move.Params)
	}
	move, perr = parseAction(map[string]any{
		"type":   "move",
		"target": map[string]any{"kind": "desktopElement", "snapshotId": "snap_3", "elementIndex": 1},
		"params": map[string]any{"speedPxPerSec": int64(MaxDesktopSpeedPxPerSec)},
	})
	if perr != nil || move.Params["speedPxPerSec"] != int64(MaxDesktopSpeedPxPerSec) {
		t.Fatalf("move explicit speed = %#v err=%v", move.Params, perr)
	}
	hover, perr = parseAction(map[string]any{
		"type":   "hover",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 5, "y": 6},
		"params": map[string]any{"speedPxPerSec": 800, "durationMs": 200},
	})
	if perr != nil || hover.Params["speedPxPerSec"] != int64(800) || hover.Params["durationMs"] != int64(200) {
		t.Fatalf("hover speed = %#v err=%v", hover.Params, perr)
	}
	click, perr := parseAction(map[string]any{
		"type":   "click",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 5, "y": 6},
		"params": map[string]any{"speedPxPerSec": 600},
	})
	if perr != nil || click.Params["speedPxPerSec"] != int64(600) {
		t.Fatalf("click speed = %#v err=%v", click.Params, perr)
	}
	drag, perr = parseAction(map[string]any{
		"type":   "drag",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 5, "y": 6},
		"params": map[string]any{"toX": 50, "toY": 60, "speedPxPerSec": 900},
	})
	if perr != nil || drag.Params["speedPxPerSec"] != int64(900) {
		t.Fatalf("drag speed = %#v err=%v", drag.Params, perr)
	}
	if _, hasDuration := drag.Params["durationMs"]; hasDuration {
		t.Fatalf("drag speed should omit durationMs, got %#v", drag.Params)
	}

	reject := []struct {
		name   string
		typ    string
		target map[string]any
		params map[string]any
		field  string
		reason string
	}{
		{"move element target", "move", map[string]any{"kind": "element", "snapshotId": "snap_3", "elementIndex": 0}, map[string]any{}, "target.kind", "unsupported_target_kind"},
		{"move windowPoint target", "move", map[string]any{"kind": "windowPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{}, "target.kind", "unsupported_target_kind"},
		{"move speed below min", "move", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"speedPxPerSec": int64(MinDesktopSpeedPxPerSec - 1)}, "params.speedPxPerSec", "out_of_range"},
		{"move speed above max", "move", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"speedPxPerSec": int64(MaxDesktopSpeedPxPerSec + 1)}, "params.speedPxPerSec", "out_of_range"},
		{"move app_post method", "move", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"method": "app_post"}, "params.method", "method_not_allowed_for_desktop_point"},
		{"move durationMs rejected", "move", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"durationMs": 100}, "params.durationMs", "unexpected_field"},
		{"drag speed with duration conflicts", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "durationMs": 100, "speedPxPerSec": 500}, "params.speedPxPerSec", "conflicts_with_durationMs"},
		{"drag speed below min", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "speedPxPerSec": 1}, "params.speedPxPerSec", "out_of_range"},
		{"click element speed rejected", "click", map[string]any{"kind": "element", "snapshotId": "snap_3", "elementIndex": 0}, map[string]any{"speedPxPerSec": 500}, "params.speedPxPerSec", "requires_desktop_point"},
		{"hover speed below min", "hover", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"speedPxPerSec": int64(MinDesktopSpeedPxPerSec - 1)}, "params.speedPxPerSec", "out_of_range"},
		{"hover element target", "hover", map[string]any{"kind": "element", "snapshotId": "snap_3", "elementIndex": 0}, map[string]any{}, "target.kind", "unsupported_target_kind"},
		{"hover windowPoint target", "hover", map[string]any{"kind": "windowPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{}, "target.kind", "unsupported_target_kind"},
		{"drag missing toX", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toY": 2}, "params.toX", "missing_field"},
		{"drag missing toY", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2}, "params.toY", "missing_field"},
		{"drag toX out of range", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": int64(maxDesktopCoordAbs + 1), "toY": 2}, "params.toX", "out_of_range"},
		{"drag duration zero", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "durationMs": 0}, "params.durationMs", "out_of_range"},
		{"drag duration too large", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "durationMs": int64(maxDesktopMoveDurationMs + 1)}, "params.durationMs", "out_of_range"},
		{"drag bad button", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "button": "x"}, "params.button", "unsupported_value"},
		{"drag waitForWindowMs rejected", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "waitForWindowMs": 100}, "params.waitForWindowMs", "unexpected_field"},
		{"hover app_post method", "hover", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"method": "app_post"}, "params.method", "method_not_allowed_for_desktop_point"},
		{"drag clickCount rejected", "drag", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"toX": 2, "toY": 2, "clickCount": 2}, "params.clickCount", "unexpected_field"},
		{"hover duration too large", "hover", map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1}, map[string]any{"durationMs": int64(maxDesktopMoveDurationMs + 1)}, "params.durationMs", "out_of_range"},
	}
	for _, tc := range reject {
		_, perr := parseAction(map[string]any{"type": tc.typ, "target": tc.target, "params": tc.params})
		if perr == nil {
			t.Errorf("%s accepted, want error", tc.name)
			continue
		}
		if perr.OcuCode != OcuCodeInvalidParams || perr.Field != tc.field || perr.Reason != tc.reason {
			t.Errorf("%s error = %+v, want %s %s", tc.name, perr, tc.field, tc.reason)
		}
	}
	_, perr = parseAction(map[string]any{
		"type":   "hover",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1},
		"params": map[string]any{"method": "global"},
	})
	if perr == nil || perr.OcuCode != OcuCodeGlobalInputDisabled {
		t.Fatalf("hover global method error = %v, want global_input_disabled", perr)
	}
	_, perr = parseAction(map[string]any{
		"type":   "drag",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1},
		"params": map[string]any{"toX": 2, "toY": 2, "method": "global"},
	})
	if perr == nil || perr.OcuCode != OcuCodeGlobalInputDisabled {
		t.Fatalf("drag global method error = %v, want global_input_disabled", perr)
	}
	_, perr = parseAction(map[string]any{
		"type":   "move",
		"target": map[string]any{"kind": "desktopPoint", "snapshotId": "snap_3", "x": 1, "y": 1},
		"params": map[string]any{"method": "global"},
	})
	if perr == nil || perr.OcuCode != OcuCodeGlobalInputDisabled {
		t.Fatalf("move global method error = %v, want global_input_disabled", perr)
	}
}
