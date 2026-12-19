package helperipc

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCaptureConfigureOptionsValidateAndParams(t *testing.T) {
	scale := 50
	fps := 5
	bitrate := 4500
	key := true
	bufferMinFps := 2
	opts := CaptureConfigureOptions{
		ScalePercent:    &scale,
		MaxFps:          &fps,
		BitrateKbps:     &bitrate,
		RequestKeyframe: &key,
		BufferMinFps:    &bufferMinFps,
	}
	if err := opts.Validate(); err != nil {
		t.Fatalf("Validate valid options: %v", err)
	}
	params := opts.Params()
	if params["scalePercent"] != 50 || params["maxFps"] != 5 || params["bitrateKbps"] != 4500 || params["requestKeyframe"] != true || params["bufferMinFps"] != 2 {
		t.Fatalf("Params() = %#v", params)
	}
	data, err := MarshalRequest(9, "capture.configure", params)
	if err != nil {
		t.Fatalf("MarshalRequest capture.configure: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if decoded["method"] != "capture.configure" {
		t.Fatalf("method = %v", decoded["method"])
	}
	sent, _ := decoded["params"].(map[string]any)
	if sent["scalePercent"] != float64(50) || sent["maxFps"] != float64(5) {
		t.Fatalf("wire params = %#v", sent)
	}

	// Omitted fields are not serialized.
	empty := CaptureConfigureOptions{}
	if len(empty.Params()) != 0 {
		t.Fatalf("empty Params() = %#v", empty.Params())
	}
	if err := empty.Validate(); err != nil {
		t.Fatalf("empty options Validate: %v", err)
	}

	invalid := []CaptureConfigureOptions{
		{ScalePercent: intPtrHelper(0)},
		{ScalePercent: intPtrHelper(105)},
		{ScalePercent: intPtrHelper(12)},
		{MaxFps: intPtrHelper(0)},
		{MaxFps: intPtrHelper(31)},
		{BitrateKbps: intPtrHelper(3999)},
		{BitrateKbps: intPtrHelper(6001)},
		{BufferMinFps: intPtrHelper(0)},
		{BufferMinFps: intPtrHelper(31)},
	}
	for i, tc := range invalid {
		err := tc.Validate()
		if err == nil {
			t.Fatalf("case %d: Validate accepted invalid options", i)
		}
		var herr *HelperError
		if !errors.As(err, &herr) || herr.OcuCode != CodeProtocolInvalidParams || herr.Retryable {
			t.Fatalf("case %d: error = %#v, want protocol/invalid_params non-retryable", i, err)
		}
	}
}

func intPtrHelper(v int) *int { return &v }

func TestValidateCaptureStartOptions(t *testing.T) {
	valid := []map[string]any{
		{},
		{"fps": 30, "bitrateKbps": 5000, "maxLongEdge": 1920},
		{"scalePercent": 50, "maxFps": 5},
		// JSON-decoded numeric values are accepted when integral.
		{"scalePercent": float64(100), "maxFps": float64(30)},
		{"scalePercent": int64(10), "maxFps": int64(1)},
		{"imageTap": true, "bufferMinFps": 5, "imageTapQuality": 85, "imageTapMaxBytes": 524288},
		{"imageTap": false, "maxFps": 1, "bufferMinFps": 1, "imageTapQuality": 1, "imageTapMaxBytes": MinImageMaxBytes},
	}
	for i, opts := range valid {
		if err := ValidateCaptureStartOptions(opts); err != nil {
			t.Fatalf("valid case %d rejected: %v", i, err)
		}
	}

	invalid := []map[string]any{
		{"scalePercent": 11},
		{"scalePercent": 105},
		{"scalePercent": "50"},
		{"scalePercent": 50.5},
		{"maxFps": 0},
		{"maxFps": 31},
		{"maxFps": true},
		{"fps": 0},
		{"fps": 31},
		{"bitrateKbps": 1000},
		{"maxLongEdge": 1},
		{"unknown": 1},
		{"imageTap": "yes"},
		{"imageTap": 1},
		{"bufferMinFps": 0},
		{"bufferMinFps": 31},
		{"maxFps": 5, "bufferMinFps": 6},
		{"imageTapQuality": 0},
		{"imageTapQuality": 101},
		{"imageTapMaxBytes": MinImageMaxBytes - 1},
		{"imageTapMaxBytes": MaxImageMaxBytes + 1},
	}
	for i, opts := range invalid {
		err := ValidateCaptureStartOptions(opts)
		if err == nil {
			t.Fatalf("invalid case %d accepted: %#v", i, opts)
		}
		var herr *HelperError
		if !errors.As(err, &herr) || herr.OcuCode != CodeProtocolInvalidParams {
			t.Fatalf("invalid case %d error = %#v", i, err)
		}
	}
}
