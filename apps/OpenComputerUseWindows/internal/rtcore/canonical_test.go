package rtcore

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

type vectorElementIdentity struct {
	Index        int      `json:"index"`
	RuntimeID    []string `json:"runtimeId"`
	ControlType  string   `json:"controlType"`
	AutomationID string   `json:"automationId"`
	NameDigest   string   `json:"nameDigest"`
	Frame        Rect     `json:"frame"`
	WindowHandle *int64   `json:"windowHandle"`
}

type vectorTargetIdentity struct {
	Kind         string                 `json:"kind"`
	WindowID     int64                  `json:"windowId"`
	PID          int                    `json:"pid"`
	WindowBounds Rect                   `json:"windowBounds"`
	Element      *vectorElementIdentity `json:"element"`
}

type canonicalVectorFile struct {
	Version string `json:"version"`
	Cases   []struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		Input struct {
			SessionID           string               `json:"sessionId"`
			Epoch               int64                `json:"epoch"`
			SnapshotID          string               `json:"snapshotId"`
			ObservationRevision int64                `json:"observationRevision"`
			GeometryRevision    int64                `json:"geometryRevision"`
			ActionSeq           int64                `json:"actionSeq"`
			ActionID            string               `json:"actionId"`
			Type                string               `json:"type"`
			NormalizedTarget    map[string]any       `json:"normalizedTarget"`
			NormalizedParams    map[string]any       `json:"normalizedParams"`
			TargetIdentity      vectorTargetIdentity `json:"targetIdentity"`
		} `json:"input"`
		Expected struct {
			CanonicalBytesLength int    `json:"canonicalBytesLength"`
			CanonicalSha256      string `json:"canonicalSha256"`
			HmacSha256           string `json:"hmacSha256"`
		} `json:"expected"`
	} `json:"cases"`
}

const specCanonicalV1 = `{"actionId":"st_ab12:0","actionSeq":0,"epoch":3,"geometryRevision":9,"normalizedParams":{"button":"left","clickCount":1,"method":"auto"},"normalizedTarget":{"elementIndex":2,"kind":"element","snapshotId":"snap_7"},"observationRevision":42,"sessionId":"ses_0123456789abcdef","snapshotId":"snap_7","targetIdentity":{"element":{"automationId":"submit","controlType":"ControlType.Button","frame":{"height":32,"width":80,"x":10,"y":20},"index":2,"nameDigest":"sha256:155f816c0407310c0dab222493370773e045ee7fe04e6c9a951b07f495531264","runtimeId":["42","7"]},"kind":"element","pid":4242,"windowBounds":{"height":600,"width":800,"x":0,"y":0},"windowId":100},"type":"click"}`

const specCanonicalV2 = `{"actionId":"st_ab12:1","actionSeq":1,"epoch":3,"geometryRevision":9,"normalizedParams":{"method":"auto","text":"é 你好 😀\n"},"normalizedTarget":{"elementIndex":4,"kind":"element","snapshotId":"snap_7"},"observationRevision":42,"sessionId":"ses_0123456789abcdef","snapshotId":"snap_7","targetIdentity":{"element":{"automationId":"editor","controlType":"ControlType.Edit","frame":{"height":24,"width":300,"x":10,"y":80},"index":4,"nameDigest":"sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","runtimeId":["42","9"]},"kind":"element","pid":4242,"windowBounds":{"height":600,"width":800,"x":0,"y":0},"windowId":100},"type":"type_text"}`

func TestCanonicalDigestVectors(t *testing.T) {
	var vectors canonicalVectorFile
	decodeVectorFile(t, "canonical-digest.json", &vectors)
	if vectors.Version != "0.1" {
		t.Fatalf("vector version = %q, want 0.1", vectors.Version)
	}
	if len(vectors.Cases) < 2 {
		t.Fatalf("expected at least 2 canonical digest vectors, got %d", len(vectors.Cases))
	}
	key := FixedTestDigestKey()
	if hex.EncodeToString(key) != TestDigestKeyHex || len(key) != 32 {
		t.Fatalf("FixedTestDigestKey mismatch: %x", key)
	}
	seen := map[string]bool{}
	for _, tc := range vectors.Cases {
		if tc.Kind != "canonical_digest" {
			t.Fatalf("%s: kind = %q", tc.ID, tc.Kind)
		}
		seen[tc.ID] = true
		var element *ElementIdentity
		if tc.Input.TargetIdentity.Element != nil {
			src := tc.Input.TargetIdentity.Element
			element = &ElementIdentity{
				Index:        src.Index,
				RuntimeID:    append([]string(nil), src.RuntimeID...),
				ControlType:  src.ControlType,
				AutomationID: src.AutomationID,
				NameDigest:   src.NameDigest,
				Frame:        src.Frame,
				WindowHandle: src.WindowHandle,
			}
		}
		input := ActionDigestInput{
			SessionID:           tc.Input.SessionID,
			Epoch:               tc.Input.Epoch,
			SnapshotID:          tc.Input.SnapshotID,
			ObservationRevision: tc.Input.ObservationRevision,
			GeometryRevision:    tc.Input.GeometryRevision,
			ActionSeq:           tc.Input.ActionSeq,
			ActionID:            tc.Input.ActionID,
			Type:                tc.Input.Type,
			NormalizedTarget:    tc.Input.NormalizedTarget,
			NormalizedParams:    tc.Input.NormalizedParams,
			TargetIdentity: TargetIdentity{
				Kind:         tc.Input.TargetIdentity.Kind,
				WindowID:     tc.Input.TargetIdentity.WindowID,
				PID:          tc.Input.TargetIdentity.PID,
				WindowBounds: tc.Input.TargetIdentity.WindowBounds,
				Element:      element,
			},
		}
		canonical, err := ActionDigestCanonicalJSON(input)
		if err != nil {
			t.Fatalf("%s: ActionDigestCanonicalJSON: %v", tc.ID, err)
		}
		if len(canonical) != tc.Expected.CanonicalBytesLength {
			t.Errorf("%s: canonical length = %d, want %d", tc.ID, len(canonical), tc.Expected.CanonicalBytesLength)
		}
		sum := sha256.Sum256(canonical)
		gotSHA := hex.EncodeToString(sum[:])
		if gotSHA != tc.Expected.CanonicalSha256 {
			t.Errorf("%s: canonical sha256 = %s, want %s", tc.ID, gotSHA, tc.Expected.CanonicalSha256)
		}
		digest, err := ComputeActionDigest(key, input)
		if err != nil {
			t.Fatalf("%s: ComputeActionDigest: %v", tc.ID, err)
		}
		wantDigest := "hmac-sha256:" + tc.Expected.HmacSha256
		if digest != wantDigest {
			t.Errorf("%s: digest = %s, want %s", tc.ID, digest, wantDigest)
		}
		// Recompute the HMAC independently from the spec vector bytes.
		mac := hmac.New(sha256.New, key)
		mac.Write(canonical)
		if got := hex.EncodeToString(mac.Sum(nil)); got != tc.Expected.HmacSha256 {
			t.Errorf("%s: raw hmac = %s, want %s", tc.ID, got, tc.Expected.HmacSha256)
		}

		switch tc.ID {
		case "V1_click":
			if string(canonical) != specCanonicalV1 {
				t.Errorf("V1 canonical bytes differ from spec line 275:\n got: %s\nwant: %s", canonical, specCanonicalV1)
			}
			if len(specCanonicalV1) != 665 {
				t.Errorf("spec V1 length = %d, want 665", len(specCanonicalV1))
			}
		case "V2_type_text":
			if string(canonical) != specCanonicalV2 {
				t.Errorf("V2 canonical bytes differ from spec line 277:\n got: %s\nwant: %s", canonical, specCanonicalV2)
			}
			if len(specCanonicalV2) != 663 {
				t.Errorf("spec V2 length = %d, want 663", len(specCanonicalV2))
			}
		}
	}
	for _, id := range []string{"V1_click", "V2_type_text"} {
		if !seen[id] {
			t.Errorf("missing canonical digest vector %q", id)
		}
	}
}

func TestCanonicalJSONStringsAndOrdering(t *testing.T) {
	got, err := CanonicalJSON(map[string]any{
		"b": "e\u0301",
		"a": "<>&/ \u2028\u2029 \" \\ \b\f\n\r\t \x00\x1f 你好 😀",
	})
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	want := "{\"a\":\"<>&/ \u2028\u2029 \\\" \\\\ \\b\\f\\n\\r\\t \\u0000\\u001f 你好 😀\",\"b\":\"é\"}"
	if string(got) != want {
		t.Errorf("canonical string escaping:\n got: %s\nwant: %s", got, want)
	}

	// Object keys are sorted by UTF-8 bytes and are not NFC normalized.
	got, err = CanonicalJSON(map[string]any{
		"é":       1,
		"e\u0301": 2,
		"a":       3,
		"z":       4,
		"中":       5,
	})
	if err != nil {
		t.Fatalf("CanonicalJSON keys: %v", err)
	}
	want = "{\"a\":3,\"e\u0301\":2,\"z\":4,\"é\":1,\"中\":5}"
	if string(got) != want {
		t.Errorf("canonical key ordering/raw keys:\n got: %s\nwant: %s", got, want)
	}
}

func TestCanonicalJSONValues(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"nil", nil, "null"},
		{"nil_map", map[string]any(nil), "null"},
		{"nil_slice", []any(nil), "null"},
		{"empty_map", map[string]any{}, "{}"},
		{"empty_array", []any{}, "[]"},
		{"bool", true, "true"},
		{"array_order", []any{3, 1, 2}, "[3,1,2]"},
		{"json_number", json.Number("42"), "42"},
		{"json_number_neg_zero", json.Number("-0"), "0"},
		{"json_number_neg", json.Number("-7"), "-7"},
		{"json_number_max_safe", json.Number("9007199254740991"), "9007199254740991"},
		{"json_number_min_safe", json.Number("-9007199254740991"), "-9007199254740991"},
		{"int", int(-5), "-5"},
		{"int64_max_safe", int64(MaxSafeJSONInteger), "9007199254740991"},
		{"uint64", uint64(7), "7"},
		{"string_slice", []string{"a", "e\u0301"}, "[\"a\",\"é\"]"},
	}
	for _, tc := range cases {
		got, err := CanonicalJSON(tc.value)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
			continue
		}
		if string(got) != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	invalidValues := []any{
		float64(1),
		float32(1),
		json.Number("1.0"),
		json.Number("1e2"),
		json.Number("+1"),
		json.Number("01"),
		json.Number("9007199254740992"),
		json.Number("-9007199254740992"),
		json.Number(""),
		int64(MinSafeJSONInteger - 1),
		int64(MaxSafeJSONInteger + 1),
		uint64(MaxSafeJSONInteger + 1),
		string([]byte{0xff}),
		map[string]any{string([]byte{0xff}): 1},
		struct{}{},
	}
	for _, value := range invalidValues {
		if got, err := CanonicalJSON(value); err == nil {
			t.Errorf("CanonicalJSON(%#v) = %q, want error", value, got)
		}
	}
}

func TestCanonicalJSONDepthLimit(t *testing.T) {
	var v any = 1
	for i := 0; i < 64; i++ {
		v = []any{v}
	}
	if _, err := CanonicalJSON(v); err != nil {
		t.Fatalf("64 levels should be allowed: %v", err)
	}
	v = []any{v}
	if _, err := CanonicalJSON(v); err == nil {
		t.Fatalf("65 levels should be rejected")
	}
}

func TestActionDigestTargetIdentityShape(t *testing.T) {
	handle := int64(200)
	input := ActionDigestInput{
		SessionID:           "ses_1",
		Epoch:               1,
		SnapshotID:          "snap_1",
		ObservationRevision: 2,
		GeometryRevision:    3,
		ActionSeq:           0,
		ActionID:            "s:0",
		Type:                "click",
		NormalizedTarget:    map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0},
		NormalizedParams:    map[string]any{"method": "auto", "button": "left", "clickCount": 1},
		TargetIdentity: TargetIdentity{
			Kind:         "element",
			WindowID:     100,
			PID:          4242,
			WindowBounds: Rect{X: 0, Y: 0, Width: 800, Height: 600},
			Element: &ElementIdentity{
				Index:        0,
				RuntimeID:    []string{"42", "7"},
				ControlType:  "ControlType.Button",
				AutomationID: "submit",
				NameDigest:   "sha256:abc",
				Frame:        Rect{X: 10, Y: 20, Width: 80, Height: 32},
				WindowHandle: &handle,
			},
		},
	}
	canonical, err := ActionDigestCanonicalJSON(input)
	if err != nil {
		t.Fatalf("ActionDigestCanonicalJSON: %v", err)
	}
	if !strings.Contains(string(canonical), `"windowHandle":200`) {
		t.Errorf("expected windowHandle in canonical output: %s", canonical)
	}

	input.TargetIdentity = TargetIdentity{
		Kind:         "windowPoint",
		WindowID:     100,
		PID:          4242,
		WindowBounds: Rect{X: 0, Y: 0, Width: 800, Height: 600},
		Element: &ElementIdentity{
			Index:        0,
			RuntimeID:    []string{"42", "7"},
			ControlType:  "ControlType.Button",
			AutomationID: "submit",
			NameDigest:   "sha256:abc",
			Frame:        Rect{X: 10, Y: 20, Width: 80, Height: 32},
		},
	}
	input.Type = "click"
	input.NormalizedTarget = map[string]any{"kind": "windowPoint", "snapshotId": "snap_1", "x": 5, "y": 6}
	canonical, err = ActionDigestCanonicalJSON(input)
	if err != nil {
		t.Fatalf("ActionDigestCanonicalJSON windowPoint: %v", err)
	}
	if strings.Contains(string(canonical), `"element"`) {
		t.Errorf("windowPoint targetIdentity must not include element: %s", canonical)
	}

	input.TargetIdentity.Kind = "element"
	input.TargetIdentity.Element = nil
	if _, err := ActionDigestCanonicalJSON(input); err == nil {
		t.Errorf("element targetIdentity with nil element should error")
	}
}

func TestDigestKeys(t *testing.T) {
	key1, err := RandomDigestKey()
	if err != nil {
		t.Fatalf("RandomDigestKey: %v", err)
	}
	key2, err := RandomDigestKey()
	if err != nil {
		t.Fatalf("RandomDigestKey second: %v", err)
	}
	if len(key1) != 32 || len(key2) != 32 {
		t.Fatalf("RandomDigestKey lengths = %d, %d", len(key1), len(key2))
	}
	if key1 == key2 {
		t.Errorf("two random keys should differ")
	}
	if key1 == [32]byte{} {
		t.Errorf("random key is all zero")
	}
	fixed := FixedTestDigestKey()
	if len(fixed) != 32 {
		t.Fatalf("FixedTestDigestKey length = %d", len(fixed))
	}
	decoded, _ := hex.DecodeString(TestDigestKeyHex)
	if string(fixed) != string(decoded) {
		t.Errorf("FixedTestDigestKey = %x, want %x", fixed, decoded)
	}
	// Returned slice must be a fresh copy.
	fixed[0] ^= 0xFF
	if FixedTestDigestKey()[0] != 0x00 {
		t.Errorf("FixedTestDigestKey did not return a fresh copy")
	}
}
