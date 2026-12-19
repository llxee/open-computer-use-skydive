package localstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestConfigDefaultsMatchDocs(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Image.Format != "png" || cfg.Image.JpegQuality != 0.8 || cfg.Image.MaxLongEdgePixels == nil || *cfg.Image.MaxLongEdgePixels != 1280 ||
		!cfg.Image.ScaleDownAfterMaxSize || cfg.Image.DiscardBelowPixelCount != 64 || cfg.Image.CaptureTimeout != 5 {
		t.Fatalf("image defaults mismatch: %+v", cfg.Image)
	}
	if cfg.Realtime.Profile != "io.opencomputeruse/realtime/v1" || cfg.Realtime.MaxControlMessageBytes != 262144 || cfg.Realtime.IdleTimeoutSec != 0 {
		t.Fatalf("realtime defaults mismatch: %+v", cfg.Realtime)
	}
	if cfg.Media.ScopeDefault != "monitor" || cfg.Media.FpsMax != 30 || cfg.Media.MaxLongEdge != 1920 || cfg.Media.BitrateMaxKbps != 6000 ||
		!cfg.Media.PauseOnTakeover || !cfg.Media.IncludeSystemCursor || cfg.Media.Fingerprint.Enabled {
		t.Fatalf("media defaults mismatch: %+v", cfg.Media)
	}
	if cfg.Overlay.Cursor.SpeedPreset != "balanced" || cfg.Overlay.Cursor.IdleTimeoutMs != 3000 ||
		cfg.Overlay.Limits.Canvases != 8 || cfg.Overlay.Limits.ShapesPerCanvas != 500 {
		t.Fatalf("overlay defaults mismatch: %+v", cfg.Overlay)
	}
	if cfg.Takeover.MouseDistancePx != 4 || cfg.Takeover.MouseWindowMs != 150 || cfg.Takeover.DoubleEscWindowMs != 1000 ||
		cfg.Takeover.StopHotkey != "Ctrl+Alt+Shift+Esc" || !cfg.Takeover.StopPill {
		t.Fatalf("takeover defaults mismatch: %+v", cfg.Takeover)
	}
	if cfg.Input.MaxHoldMs != 10000 {
		t.Fatalf("input defaults mismatch: %+v", cfg.Input)
	}
	if cfg.Safety.Mode != "strict" || cfg.Safety.ConsentTtlMs != 60000 || cfg.Safety.HostPolicy.Mode != "off" ||
		cfg.Safety.HostPolicy.TimeoutMs != 500 || cfg.Safety.RequireUserPresence || cfg.Safety.RememberedScopes == nil {
		t.Fatalf("safety defaults mismatch: %+v", cfg.Safety)
	}
	if cfg.State.JournalRetentionDays != 30 || cfg.State.MaxActionsPerSession != 20000 || cfg.State.DPAPI.Notes {
		t.Fatalf("state defaults mismatch: %+v", cfg.State)
	}
	if cfg.Bridge.AutoStartRuntime || cfg.Bridge.RuntimePipeTimeoutMs != 5000 {
		t.Fatalf("bridge defaults mismatch: %+v", cfg.Bridge)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	// Round-trip through strict JSON load preserves defaults.
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal defaults: %v", err)
	}
	loaded, err := LoadConfigJSON(data)
	if err != nil {
		t.Fatalf("LoadConfigJSON defaults: %v", err)
	}
	if !reflect.DeepEqual(cfg, loaded) {
		t.Fatalf("round-trip defaults differ:\n got %+v\nwant %+v", loaded, cfg)
	}
}

func TestLoadConfigJSONStrictAndValidation(t *testing.T) {
	cfg, err := LoadConfigJSON([]byte(`{
		"image":{"format":"jpeg","maxLongEdgePixels":null},
		"media":{"fpsMax":15},
		"safety":{"rememberedScopes":["monitor"]}
	}`))
	if err != nil {
		t.Fatalf("partial config load: %v", err)
	}
	if cfg.Image.Format != "jpg" || cfg.Image.MaxLongEdgePixels != nil || cfg.Media.FpsMax != 15 {
		t.Fatalf("partial config values mismatch: %+v", cfg)
	}
	if cfg.Image.JpegQuality != 0.8 || cfg.Realtime.Profile != "io.opencomputeruse/realtime/v1" || cfg.State.JournalRetentionDays != 30 {
		t.Fatalf("defaults not preserved in partial config: %+v", cfg)
	}
	if len(cfg.Safety.RememberedScopes) != 1 || cfg.Safety.RememberedScopes[0] != "monitor" {
		t.Fatalf("rememberedScopes = %+v", cfg.Safety.RememberedScopes)
	}

	cases := []struct {
		name     string
		json     string
		wantPath string
	}{
		{"unknown top-level", `{"unknown":1}`, "unknown"},
		{"unknown nested", `{"media":{"bogus":1}}`, "bogus"},
		{"fps zero", `{"media":{"fpsMax":0}}`, "media.fpsMax"},
		{"fps too high", `{"media":{"fpsMax":10000}}`, "media.fpsMax"},
		{"jpeg quality", `{"image":{"jpegQuality":1.5}}`, "image.jpegQuality"},
		{"bad format", `{"image":{"format":"bmp"}}`, "image.format"},
		{"max edge", `{"image":{"maxLongEdgePixels":20000}}`, "image.maxLongEdgePixels"},
		{"stop hotkey empty", `{"takeover":{"stopHotkey":""}}`, "takeover.stopHotkey"},
		{"safety mode", `{"safety":{"mode":"loose"}}`, "safety.mode"},
		{"retention zero", `{"state":{"journalRetentionDays":0}}`, "state.journalRetentionDays"},
		{"scopes empty entry", `{"safety":{"rememberedScopes":[""]}}`, "safety.rememberedScopes"},
		{"not object", `[1,2,3]`, ""},
		{"empty", ``, ""},
		{"trailing", `{"media":{"fpsMax":15}} {"x":1}`, ""},
		{"malformed", `{"media":`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadConfigJSON([]byte(tc.json))
			if err == nil {
				t.Fatalf("expected error for %s", tc.json)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want ErrInvalid", err)
			}
			if tc.wantPath != "" && !strings.Contains(err.Error(), tc.wantPath) {
				t.Fatalf("error %q should mention field %q", err, tc.wantPath)
			}
		})
	}
}

func TestResolveConfigPrecedenceAndWarnings(t *testing.T) {
	fileJSON := []byte(`{
		"image":{"format":"jpg"},
		"media":{"fpsMax":24},
		"state":{"journalRetentionDays":45}
	}`)
	env := map[string]string{
		"OPEN_COMPUTER_USE_IMAGE_FORMAT":       "webp",
		"OPEN_COMPUTER_USE_IMAGE_JPEG_QUALITY": "0.5",
		"OCU_MEDIA_FPS_MAX":                    "15",
		"OCU_TAKEOVER_STOP_PILL":               "maybe",
		"OCU_MEDIA_MAX_LONG_EDGE":              "not-a-number",
		"OCU_STATE_MAX_ACTIONS_PER_SESSION":    "100000",
		"OPEN_COMPUTER_USE_IMAGE_MAX_RAW":      "ignored-unknown-env",
	}
	envFn := func(k string) string { return env[k] }
	overrides := []ConfigOverride{
		{Key: "media.fpsMax", Value: "5"},
		{Key: "realtime.maxControlMessageBytes", Value: "524288"},
		{Key: "image.maxLongEdgePixels", Value: "null"},
		{Key: "state.dpapi.notes", Value: "true"},
	}
	eff, err := ResolveConfig(fileJSON, envFn, overrides)
	if err != nil {
		t.Fatalf("ResolveConfig: %v", err)
	}
	cfg := eff.Config
	if cfg.Image.Format != "webp" {
		t.Fatalf("format = %q, want webp (env > file)", cfg.Image.Format)
	}
	if cfg.Image.JpegQuality != 0.5 {
		t.Fatalf("jpegQuality = %v, want 0.5", cfg.Image.JpegQuality)
	}
	if cfg.Image.MaxLongEdgePixels != nil {
		t.Fatalf("maxLongEdgePixels = %v, want nil from CLI null", *cfg.Image.MaxLongEdgePixels)
	}
	if cfg.Media.FpsMax != 5 {
		t.Fatalf("fpsMax = %d, want 5 (cli > env > file)", cfg.Media.FpsMax)
	}
	if cfg.Realtime.MaxControlMessageBytes != 524288 {
		t.Fatalf("maxControlMessageBytes = %d", cfg.Realtime.MaxControlMessageBytes)
	}
	if cfg.State.JournalRetentionDays != 45 {
		t.Fatalf("journalRetentionDays = %d, want 45 from file", cfg.State.JournalRetentionDays)
	}
	if cfg.State.MaxActionsPerSession != 100000 {
		t.Fatalf("maxActionsPerSession = %d, want 100000 from env", cfg.State.MaxActionsPerSession)
	}
	if !cfg.State.DPAPI.Notes {
		t.Fatalf("dpapi.notes should be true from CLI")
	}
	if cfg.Takeover.StopPill != true {
		t.Fatalf("invalid env bool should keep default true, got %v", cfg.Takeover.StopPill)
	}
	if cfg.Media.MaxLongEdge != 1920 {
		t.Fatalf("invalid env number should keep default 1920, got %d", cfg.Media.MaxLongEdge)
	}
	if len(eff.Warnings) != 2 {
		t.Fatalf("warnings = %v, want 2", eff.Warnings)
	}
	joined := strings.Join(eff.Warnings, "\n")
	if !strings.Contains(joined, "OCU_TAKEOVER_STOP_PILL") || !strings.Contains(joined, "OCU_MEDIA_MAX_LONG_EDGE") {
		t.Fatalf("warnings missing env names: %v", eff.Warnings)
	}
	if eff.Sources["image.format"] != "env" || eff.Sources["image.jpegQuality"] != "env" ||
		eff.Sources["media.fpsMax"] != "cli" || eff.Sources["state.journalRetentionDays"] != "file" ||
		eff.Sources["realtime.profile"] != "default" || eff.Sources["image.maxLongEdgePixels"] != "cli" {
		t.Fatalf("unexpected sources: %+v", eff.Sources)
	}

	// Empty file + nil env works with defaults.
	effDefaults, err := ResolveConfig(nil, nil, nil)
	if err != nil {
		t.Fatalf("ResolveConfig defaults: %v", err)
	}
	if !reflect.DeepEqual(effDefaults.Config, DefaultConfig()) {
		t.Fatalf("resolved defaults differ from DefaultConfig")
	}

	// Invalid override values and unknown override keys are hard errors.
	if _, err := ResolveConfig(nil, nil, []ConfigOverride{{Key: "media.fpsMax", Value: "abc"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid numeric override error = %v", err)
	}
	if _, err := ResolveConfig(nil, nil, []ConfigOverride{{Key: "takeover.stopPill", Value: "maybe"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid bool override error = %v", err)
	}
	if _, err := ResolveConfig(nil, nil, []ConfigOverride{{Key: "media.doesNotExist", Value: "1"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown override key error = %v", err)
	}
	if _, err := ResolveConfig(nil, nil, []ConfigOverride{{Key: "media.fpsMax", Value: "0"}}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "media.fpsMax") {
		t.Fatalf("override validation error = %v", err)
	}
}

func TestConfigRedaction(t *testing.T) {
	const sentinel = "SENTINEL_CONFIG_SECRET"
	in := map[string]any{
		"token":    sentinel,
		"password": sentinel,
		"nested": map[string]any{
			"prompt": sentinel,
			"body":   sentinel,
			"apiKey": sentinel,
			"nonce":  sentinel,
			"safe":   "ok",
		},
		"list":    []any{map[string]any{"nonce": sentinel, "id": "c1"}},
		"content": sentinel,
		"plain":   "Bearer " + sentinel,
	}
	red := RedactMap(in)
	data, err := json.Marshal(red)
	if err != nil {
		t.Fatalf("marshal redacted: %v", err)
	}
	if bytes.Contains(data, []byte(sentinel)) {
		t.Fatalf("RedactMap leaked sentinel: %s", data)
	}
	if !bytes.Contains(data, []byte(`"safe":"ok"`)) || !bytes.Contains(data, []byte(`"id":"c1"`)) {
		t.Fatalf("RedactMap dropped safe values: %s", data)
	}
	if red["token"] != redactedValue || red["password"] != redactedValue || red["content"] != redactedValue {
		t.Fatalf("sensitive keys not redacted: %+v", red)
	}

	effCfg := DefaultConfig()
	effCfg.Safety.RememberedScopes = []string{"token=" + sentinel}
	eff := EffectiveConfig{Config: effCfg, Sources: map[string]string{}}
	redMap := eff.Redacted()
	redJSON, err := json.Marshal(redMap)
	if err != nil {
		t.Fatalf("marshal effective redacted: %v", err)
	}
	if bytes.Contains(redJSON, []byte(sentinel)) {
		t.Fatalf("EffectiveConfig.Redacted leaked sentinel: %s", redJSON)
	}
	if _, ok := redMap["input"]; !ok {
		t.Fatalf("redacted config should retain input section: %s", redJSON)
	}
	if !bytes.Contains(redJSON, []byte(`"maxHoldMs":10000`)) {
		t.Fatalf("redacted config lost input.maxHoldMs: %s", redJSON)
	}
	if _, err := eff.RedactedJSON(); err != nil {
		t.Fatalf("RedactedJSON: %v", err)
	}
}

func TestOptionsFromConfig(t *testing.T) {
	cfg := DefaultConfig()
	opts, err := OptionsFromConfig(cfg, t.TempDir())
	if err != nil {
		t.Fatalf("OptionsFromConfig: %v", err)
	}
	if opts.JournalRetentionDays != 30 || opts.MaxActionsPerSession != 20000 || opts.NotesEncrypted ||
		opts.MaxCheckpointsPerSession != 5 || opts.MaxResourceBytes != 1<<20 || opts.MaxTotalResourceBytes != 32<<20 {
		t.Fatalf("unexpected options: %+v", opts)
	}
	cfg.State.DPAPI.Notes = true
	cfg.State.JournalRetentionDays = 7
	cfg.State.MaxActionsPerSession = 500
	opts, err = OptionsFromConfig(cfg, t.TempDir())
	if err != nil {
		t.Fatalf("OptionsFromConfig custom: %v", err)
	}
	if !opts.NotesEncrypted || opts.JournalRetentionDays != 7 || opts.MaxActionsPerSession != 500 {
		t.Fatalf("unexpected custom options: %+v", opts)
	}
	cfg.State.JournalRetentionDays = 0
	if _, err := OptionsFromConfig(cfg, t.TempDir()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid config OptionsFromConfig error = %v", err)
	}
}
