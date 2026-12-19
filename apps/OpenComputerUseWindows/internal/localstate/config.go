package localstate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// Config is the unified OCU configuration with typed sections. It mirrors the
// schema in docs/design-docs/skydive-realtime/07-state-and-observability.md
// §2.5 and keeps the existing image.* defaults from docs/configuration.md.
// Configuration files never contain secrets.
type Config struct {
	Image    ImageConfig    `json:"image"`
	Realtime RealtimeConfig `json:"realtime"`
	Media    MediaConfig    `json:"media"`
	Overlay  OverlayConfig  `json:"overlay"`
	Takeover TakeoverConfig `json:"takeover"`
	Input    InputConfig    `json:"input"`
	Safety   SafetyConfig   `json:"safety"`
	State    StateConfig    `json:"state"`
	Bridge   BridgeConfig   `json:"bridge"`
}

// ImageConfig keeps the existing image.* defaults untouched.
type ImageConfig struct {
	Format                 string  `json:"format"`
	JpegQuality            float64 `json:"jpegQuality"`
	MaxLongEdgePixels      *int    `json:"maxLongEdgePixels"`
	ScaleDownAfterMaxSize  bool    `json:"scaleDownAfterMaxSize"`
	DiscardBelowPixelCount int     `json:"discardBelowPixelCount"`
	CaptureTimeout         float64 `json:"captureTimeout"`
}

// RealtimeConfig configures the realtime protocol surface.
type RealtimeConfig struct {
	Profile                string `json:"profile"`
	MaxControlMessageBytes int    `json:"maxControlMessageBytes"`
	IdleTimeoutSec         int    `json:"idleTimeoutSec"`
}

// MediaConfig configures media capture defaults.
type MediaConfig struct {
	ScopeDefault        string            `json:"scopeDefault"`
	FpsMax              int               `json:"fpsMax"`
	MaxLongEdge         int               `json:"maxLongEdge"`
	BitrateMaxKbps      int               `json:"bitrateMaxKbps"`
	PauseOnTakeover     bool              `json:"pauseOnTakeover"`
	IncludeSystemCursor bool              `json:"includeSystemCursor"`
	Fingerprint         FingerprintConfig `json:"fingerprint"`
}

// FingerprintConfig toggles media fingerprinting.
type FingerprintConfig struct {
	Enabled bool `json:"enabled"`
}

// OverlayConfig configures overlay cursor and limits.
type OverlayConfig struct {
	Cursor OverlayCursorConfig `json:"cursor"`
	Limits OverlayLimitsConfig `json:"limits"`
}

// OverlayCursorConfig configures overlay cursor motion.
type OverlayCursorConfig struct {
	SpeedPreset   string `json:"speedPreset"`
	IdleTimeoutMs int    `json:"idleTimeoutMs"`
}

// OverlayLimitsConfig bounds overlay document sizes.
type OverlayLimitsConfig struct {
	Canvases        int `json:"canvases"`
	ShapesPerCanvas int `json:"shapesPerCanvas"`
}

// TakeoverConfig configures physical input takeover detection.
type TakeoverConfig struct {
	MouseDistancePx   int    `json:"mouseDistancePx"`
	MouseWindowMs     int    `json:"mouseWindowMs"`
	DoubleEscWindowMs int    `json:"doubleEscWindowMs"`
	StopHotkey        string `json:"stopHotkey"`
	StopPill          bool   `json:"stopPill"`
}

// InputConfig configures input hold limits.
type InputConfig struct {
	MaxHoldMs int `json:"maxHoldMs"`
}

// SafetyConfig configures safety and consent behavior.
type SafetyConfig struct {
	Mode                string           `json:"mode"`
	ConsentTtlMs        int              `json:"consentTtlMs"`
	HostPolicy          HostPolicyConfig `json:"hostPolicy"`
	RequireUserPresence bool             `json:"requireUserPresence"`
	RememberedScopes    []string         `json:"rememberedScopes"`
}

// HostPolicyConfig configures optional host policy hooks.
type HostPolicyConfig struct {
	Mode      string `json:"mode"`
	TimeoutMs int    `json:"timeoutMs"`
}

// StateConfig configures local state retention and note encryption.
type StateConfig struct {
	JournalRetentionDays int         `json:"journalRetentionDays"`
	MaxActionsPerSession int         `json:"maxActionsPerSession"`
	DPAPI                DPAPIConfig `json:"dpapi"`
}

// DPAPIConfig configures optional note encryption.
type DPAPIConfig struct {
	Notes bool `json:"notes"`
}

// BridgeConfig configures the Electron/host bridge.
type BridgeConfig struct {
	AutoStartRuntime     bool `json:"autoStartRuntime"`
	RuntimePipeTimeoutMs int  `json:"runtimePipeTimeoutMs"`
}

func intPtr(v int) *int { return &v }

// DefaultConfig returns the documented defaults for all configuration
// sections.
func DefaultConfig() Config {
	return Config{
		Image: ImageConfig{
			Format:                 "png",
			JpegQuality:            0.8,
			MaxLongEdgePixels:      intPtr(1280),
			ScaleDownAfterMaxSize:  true,
			DiscardBelowPixelCount: 64,
			CaptureTimeout:         5,
		},
		Realtime: RealtimeConfig{
			Profile:                "io.opencomputeruse/realtime/v1",
			MaxControlMessageBytes: 262144,
			IdleTimeoutSec:         0,
		},
		Media: MediaConfig{
			ScopeDefault:        "monitor",
			FpsMax:              30,
			MaxLongEdge:         1920,
			BitrateMaxKbps:      6000,
			PauseOnTakeover:     true,
			IncludeSystemCursor: true,
			Fingerprint:         FingerprintConfig{Enabled: false},
		},
		Overlay: OverlayConfig{
			Cursor: OverlayCursorConfig{SpeedPreset: "balanced", IdleTimeoutMs: 3000},
			Limits: OverlayLimitsConfig{Canvases: 8, ShapesPerCanvas: 500},
		},
		Takeover: TakeoverConfig{
			MouseDistancePx:   4,
			MouseWindowMs:     150,
			DoubleEscWindowMs: 1000,
			StopHotkey:        "Ctrl+Alt+Shift+Esc",
			StopPill:          true,
		},
		Input: InputConfig{MaxHoldMs: 10000},
		Safety: SafetyConfig{
			Mode:                "strict",
			ConsentTtlMs:        60000,
			HostPolicy:          HostPolicyConfig{Mode: "off", TimeoutMs: 500},
			RequireUserPresence: false,
			RememberedScopes:    []string{},
		},
		State: StateConfig{
			JournalRetentionDays: 30,
			MaxActionsPerSession: 20000,
			DPAPI:                DPAPIConfig{Notes: false},
		},
		Bridge: BridgeConfig{
			AutoStartRuntime:     false,
			RuntimePipeTimeoutMs: 5000,
		},
	}
}

// LoadConfigJSON decodes a partial or full config JSON object on top of
// DefaultConfig with strict unknown-field rejection and validation. Invalid
// field values are reported with their dotted field path.
func LoadConfigJSON(data []byte) (Config, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return Config{}, invalidf("config: empty JSON")
	}
	if trimmed[0] != '{' {
		return Config{}, invalidf("config: top-level JSON value must be an object")
	}
	cfg := DefaultConfig()
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, invalidf("config: %v", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Config{}, invalidf("config: trailing content after JSON object")
	}
	if cfg.Image.Format == "jpeg" {
		cfg.Image.Format = "jpg"
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadConfigFile reads and strictly validates a config file.
func LoadConfigFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("localstate: read config file: %w", err)
	}
	return LoadConfigJSON(data)
}

func validateIntRange(field string, v, min, max int) error {
	if v < min || v > max {
		return invalidf("config.%s must be between %d and %d (got %d)", field, min, max, v)
	}
	return nil
}

func validateFloatRange(field string, v, min, max float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < min || v > max {
		return invalidf("config.%s must be between %g and %g", field, min, max)
	}
	return nil
}

func validateOneOf(field, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return invalidf("config.%s must be one of %s (got %q)", field, strings.Join(allowed, ", "), v)
}

// Validate validates all configuration fields and reports the dotted field
// path of the first invalid value.
func (c Config) Validate() error {
	if err := validateOneOf("image.format", c.Image.Format, "png", "jpg", "webp"); err != nil {
		return err
	}
	if err := validateFloatRange("image.jpegQuality", c.Image.JpegQuality, 0, 1); err != nil {
		return err
	}
	if c.Image.MaxLongEdgePixels != nil {
		if err := validateIntRange("image.maxLongEdgePixels", *c.Image.MaxLongEdgePixels, 1, 16384); err != nil {
			return err
		}
	}
	if err := validateIntRange("image.discardBelowPixelCount", c.Image.DiscardBelowPixelCount, 0, 268435456); err != nil {
		return err
	}
	if err := validateFloatRange("image.captureTimeout", c.Image.CaptureTimeout, 0.01, 300); err != nil {
		return err
	}

	if strings.TrimSpace(c.Realtime.Profile) == "" || len(c.Realtime.Profile) > 128 {
		return invalidf("config.realtime.profile must be a non-empty string of at most 128 bytes")
	}
	if err := validateIntRange("realtime.maxControlMessageBytes", c.Realtime.MaxControlMessageBytes, 1024, 16*1024*1024); err != nil {
		return err
	}
	if err := validateIntRange("realtime.idleTimeoutSec", c.Realtime.IdleTimeoutSec, 0, 86400); err != nil {
		return err
	}

	if err := validateOneOf("media.scopeDefault", c.Media.ScopeDefault, "monitor", "window", "region"); err != nil {
		return err
	}
	if err := validateIntRange("media.fpsMax", c.Media.FpsMax, 1, 240); err != nil {
		return err
	}
	if err := validateIntRange("media.maxLongEdge", c.Media.MaxLongEdge, 64, 16384); err != nil {
		return err
	}
	if err := validateIntRange("media.bitrateMaxKbps", c.Media.BitrateMaxKbps, 100, 200000); err != nil {
		return err
	}

	if err := validateOneOf("overlay.cursor.speedPreset", c.Overlay.Cursor.SpeedPreset, "slow", "balanced", "fast"); err != nil {
		return err
	}
	if err := validateIntRange("overlay.cursor.idleTimeoutMs", c.Overlay.Cursor.IdleTimeoutMs, 0, 600000); err != nil {
		return err
	}
	if err := validateIntRange("overlay.limits.canvases", c.Overlay.Limits.Canvases, 1, 64); err != nil {
		return err
	}
	if err := validateIntRange("overlay.limits.shapesPerCanvas", c.Overlay.Limits.ShapesPerCanvas, 1, 10000); err != nil {
		return err
	}

	if err := validateIntRange("takeover.mouseDistancePx", c.Takeover.MouseDistancePx, 1, 200); err != nil {
		return err
	}
	if err := validateIntRange("takeover.mouseWindowMs", c.Takeover.MouseWindowMs, 10, 10000); err != nil {
		return err
	}
	if err := validateIntRange("takeover.doubleEscWindowMs", c.Takeover.DoubleEscWindowMs, 100, 10000); err != nil {
		return err
	}
	if strings.TrimSpace(c.Takeover.StopHotkey) == "" || len(c.Takeover.StopHotkey) > 64 || strings.IndexFunc(c.Takeover.StopHotkey, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return invalidf("config.takeover.stopHotkey must be a non-empty single-line string of at most 64 bytes")
	}

	if err := validateIntRange("input.maxHoldMs", c.Input.MaxHoldMs, 100, 600000); err != nil {
		return err
	}

	if err := validateOneOf("safety.mode", c.Safety.Mode, "strict", "compat"); err != nil {
		return err
	}
	if err := validateIntRange("safety.consentTtlMs", c.Safety.ConsentTtlMs, 1000, 600000); err != nil {
		return err
	}
	if err := validateOneOf("safety.hostPolicy.mode", c.Safety.HostPolicy.Mode, "off", "enforce", "observe"); err != nil {
		return err
	}
	if err := validateIntRange("safety.hostPolicy.timeoutMs", c.Safety.HostPolicy.TimeoutMs, 10, 10000); err != nil {
		return err
	}
	if len(c.Safety.RememberedScopes) > 64 {
		return invalidf("config.safety.rememberedScopes must contain at most 64 entries")
	}
	for i, scope := range c.Safety.RememberedScopes {
		if strings.TrimSpace(scope) == "" || len(scope) > 512 || strings.IndexFunc(scope, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return invalidf("config.safety.rememberedScopes[%d] is invalid", i)
		}
	}

	if err := validateIntRange("state.journalRetentionDays", c.State.JournalRetentionDays, 1, 3650); err != nil {
		return err
	}
	if err := validateIntRange("state.maxActionsPerSession", c.State.MaxActionsPerSession, 100, 1000000); err != nil {
		return err
	}

	if err := validateIntRange("bridge.runtimePipeTimeoutMs", c.Bridge.RuntimePipeTimeoutMs, 100, 120000); err != nil {
		return err
	}
	return nil
}

func configToMap(cfg any) (map[string]any, error) {
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func getPath(m map[string]any, key string) (any, bool) {
	parts := strings.Split(key, ".")
	var cur any = m
	for _, part := range parts {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = mm[part]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func setPath(m map[string]any, key string, value any) error {
	if key == "" {
		return invalidf("config override key is empty")
	}
	parts := strings.Split(key, ".")
	cur := m
	for i, part := range parts {
		if part == "" {
			return invalidf("config override key %q is malformed", key)
		}
		if i == len(parts)-1 {
			cur[part] = value
			return nil
		}
		next, ok := cur[part]
		if !ok {
			nm := map[string]any{}
			cur[part] = nm
			cur = nm
			continue
		}
		nm, ok := next.(map[string]any)
		if !ok {
			return invalidf("config override key %q conflicts with a non-object field", key)
		}
		cur = nm
	}
	return nil
}

func collectLeafPaths(v any, prefix string, out map[string]struct{}) {
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 && prefix != "" {
			out[prefix] = struct{}{}
			return
		}
		for k, val := range t {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			collectLeafPaths(val, p, out)
		}
	default:
		if prefix != "" {
			out[prefix] = struct{}{}
		}
	}
}

// envBindings maps dotted config keys to environment variables. Existing
// image.* OPEN_COMPUTER_USE_* names are preserved; newer sections use OCU_*.
var envBindings = []struct {
	Key  string
	Envs []string
}{
	{"image.format", []string{"OPEN_COMPUTER_USE_IMAGE_FORMAT"}},
	{"image.jpegQuality", []string{"OPEN_COMPUTER_USE_IMAGE_JPEG_QUALITY"}},
	{"image.maxLongEdgePixels", []string{"OPEN_COMPUTER_USE_IMAGE_MAX_DIMENSION"}},
	{"image.scaleDownAfterMaxSize", []string{"OPEN_COMPUTER_USE_IMAGE_SCALE_DOWN_AFTER_MAX_SIZE"}},
	{"image.discardBelowPixelCount", []string{"OPEN_COMPUTER_USE_IMAGE_DISCARD_BELOW_PIXEL_COUNT"}},
	{"image.captureTimeout", []string{"OPEN_COMPUTER_USE_IMAGE_CAPTURE_TIMEOUT"}},
	{"realtime.profile", []string{"OCU_REALTIME_PROFILE"}},
	{"realtime.maxControlMessageBytes", []string{"OCU_REALTIME_MAX_CONTROL_MESSAGE_BYTES"}},
	{"realtime.idleTimeoutSec", []string{"OCU_REALTIME_IDLE_TIMEOUT_SEC"}},
	{"media.scopeDefault", []string{"OCU_MEDIA_SCOPE_DEFAULT"}},
	{"media.fpsMax", []string{"OCU_MEDIA_FPS_MAX"}},
	{"media.maxLongEdge", []string{"OCU_MEDIA_MAX_LONG_EDGE"}},
	{"media.bitrateMaxKbps", []string{"OCU_MEDIA_BITRATE_MAX_KBPS"}},
	{"media.pauseOnTakeover", []string{"OCU_MEDIA_PAUSE_ON_TAKEOVER"}},
	{"media.includeSystemCursor", []string{"OCU_MEDIA_INCLUDE_SYSTEM_CURSOR"}},
	{"media.fingerprint.enabled", []string{"OCU_MEDIA_FINGERPRINT_ENABLED"}},
	{"overlay.cursor.speedPreset", []string{"OCU_OVERLAY_CURSOR_SPEED_PRESET"}},
	{"overlay.cursor.idleTimeoutMs", []string{"OCU_OVERLAY_CURSOR_IDLE_TIMEOUT_MS"}},
	{"overlay.limits.canvases", []string{"OCU_OVERLAY_LIMITS_CANVASES"}},
	{"overlay.limits.shapesPerCanvas", []string{"OCU_OVERLAY_LIMITS_SHAPES_PER_CANVAS"}},
	{"takeover.mouseDistancePx", []string{"OCU_TAKEOVER_MOUSE_DISTANCE_PX"}},
	{"takeover.mouseWindowMs", []string{"OCU_TAKEOVER_MOUSE_WINDOW_MS"}},
	{"takeover.doubleEscWindowMs", []string{"OCU_TAKEOVER_DOUBLE_ESC_WINDOW_MS"}},
	{"takeover.stopHotkey", []string{"OCU_TAKEOVER_STOP_HOTKEY"}},
	{"takeover.stopPill", []string{"OCU_TAKEOVER_STOP_PILL"}},
	{"input.maxHoldMs", []string{"OCU_INPUT_MAX_HOLD_MS"}},
	{"safety.mode", []string{"OCU_SAFETY_MODE"}},
	{"safety.consentTtlMs", []string{"OCU_SAFETY_CONSENT_TTL_MS"}},
	{"safety.hostPolicy.mode", []string{"OCU_SAFETY_HOST_POLICY_MODE"}},
	{"safety.hostPolicy.timeoutMs", []string{"OCU_SAFETY_HOST_POLICY_TIMEOUT_MS"}},
	{"safety.requireUserPresence", []string{"OCU_SAFETY_REQUIRE_USER_PRESENCE"}},
	{"state.journalRetentionDays", []string{"OCU_STATE_JOURNAL_RETENTION_DAYS"}},
	{"state.maxActionsPerSession", []string{"OCU_STATE_MAX_ACTIONS_PER_SESSION"}},
	{"state.dpapi.notes", []string{"OCU_STATE_DPAPI_NOTES"}},
	{"bridge.autoStartRuntime", []string{"OCU_BRIDGE_AUTO_START_RUNTIME"}},
	{"bridge.runtimePipeTimeoutMs", []string{"OCU_BRIDGE_RUNTIME_PIPE_TIMEOUT_MS"}},
}

// ConfigOverride is one CLI-style dotted override (for example
// Key: "media.fpsMax", Value: "15").
type ConfigOverride struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// EffectiveConfig is the resolved configuration with source attribution
// ("default", "file", "env", "cli") and non-fatal env warnings.
type EffectiveConfig struct {
	Config   Config            `json:"config"`
	Sources  map[string]string `json:"sources"`
	Warnings []string          `json:"warnings,omitempty"`
}

func parseOverrideValue(key, raw string, current any, exists bool) (any, error) {
	trimmed := strings.TrimSpace(raw)
	if key == "image.maxLongEdgePixels" && strings.EqualFold(trimmed, "null") {
		return nil, nil
	}
	if !exists {
		// Unknown key: keep as string; strict decoding reports the unknown field.
		return trimmed, nil
	}
	switch cur := current.(type) {
	case nil:
		if strings.EqualFold(trimmed, "null") {
			return nil, nil
		}
		if err := validateNumberText(trimmed); err != nil {
			return nil, err
		}
		return json.Number(trimmed), nil
	case string:
		return trimmed, nil
	case bool:
		switch strings.ToLower(trimmed) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, fmt.Errorf("must be true or false")
		}
	case json.Number:
		if err := validateNumberText(trimmed); err != nil {
			return nil, err
		}
		return json.Number(trimmed), nil
	case []any:
		return nil, fmt.Errorf("structured array field cannot be overridden by string value")
	case map[string]any:
		return nil, fmt.Errorf("section field cannot be overridden by string value")
	default:
		_ = cur
		return nil, fmt.Errorf("unsupported field type")
	}
}

func validateNumberText(s string) error {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("must be a finite number")
	}
	return nil
}

// ResolveConfig computes the effective configuration with precedence
// CLI overrides > environment > config file > defaults. fileJSON may be nil
// or empty when no config file exists. env may be nil. Invalid config file
// content or unknown fields are hard errors; invalid environment values are
// skipped with a warning (matching scripts/node-repl/ocu-config.mjs); invalid
// CLI overrides are hard errors. The result is always validated.
func ResolveConfig(fileJSON []byte, env func(string) string, overrides []ConfigOverride) (EffectiveConfig, error) {
	eff := EffectiveConfig{Sources: map[string]string{}}

	baseCfg := DefaultConfig()
	baseMap, err := configToMap(baseCfg)
	if err != nil {
		return EffectiveConfig{}, fmt.Errorf("localstate: config: %w", err)
	}
	leaves := map[string]struct{}{}
	collectLeafPaths(baseMap, "", leaves)
	for k := range leaves {
		eff.Sources[k] = "default"
	}

	if len(bytes.TrimSpace(fileJSON)) > 0 {
		parsed, err := LoadConfigJSON(fileJSON)
		if err != nil {
			return EffectiveConfig{}, err
		}
		baseCfg = parsed
		baseMap, err = configToMap(baseCfg)
		if err != nil {
			return EffectiveConfig{}, fmt.Errorf("localstate: config: %w", err)
		}
		rawFile, err := decodeJSONValue(fileJSON)
		if err != nil {
			return EffectiveConfig{}, err
		}
		fileLeaves := map[string]struct{}{}
		collectLeafPaths(rawFile, "", fileLeaves)
		for k := range fileLeaves {
			if _, known := eff.Sources[k]; known {
				eff.Sources[k] = "file"
			}
		}
	}

	if env != nil {
		for _, binding := range envBindings {
			var value, envName string
			found := false
			for _, name := range binding.Envs {
				if v := env(name); v != "" {
					value, envName, found = v, name, true
					break
				}
			}
			if !found {
				continue
			}
			current, exists := getPath(baseMap, binding.Key)
			parsed, perr := parseOverrideValue(binding.Key, value, current, exists)
			if perr != nil {
				eff.Warnings = append(eff.Warnings, fmt.Sprintf("%s: %s: %v", envName, binding.Key, perr))
				continue
			}
			if err := setPath(baseMap, binding.Key, parsed); err != nil {
				eff.Warnings = append(eff.Warnings, fmt.Sprintf("%s: %s: %v", envName, binding.Key, err))
				continue
			}
			eff.Sources[binding.Key] = "env"
		}
	}

	for _, ov := range overrides {
		key := strings.TrimSpace(ov.Key)
		if key == "" {
			return EffectiveConfig{}, invalidf("config override key is empty")
		}
		current, exists := getPath(baseMap, key)
		parsed, perr := parseOverrideValue(key, ov.Value, current, exists)
		if perr != nil {
			return EffectiveConfig{}, invalidf("config override %s: %v", key, perr)
		}
		if err := setPath(baseMap, key, parsed); err != nil {
			return EffectiveConfig{}, err
		}
		eff.Sources[key] = "cli"
	}

	merged, err := json.Marshal(baseMap)
	if err != nil {
		return EffectiveConfig{}, fmt.Errorf("localstate: config: %w", err)
	}
	finalCfg, err := LoadConfigJSON(merged)
	if err != nil {
		return EffectiveConfig{}, err
	}
	eff.Config = finalCfg
	// Normalize alias like "jpeg" -> "jpg" in sources view as well.
	if _, ok := eff.Sources["image.format"]; ok && finalCfg.Image.Format == "jpg" {
		// keep source attribution as-is
	}
	return eff, nil
}

// Redacted returns a deep-copied map representation of the effective config
// with sensitive keys masked and long strings bounded. The typed Config has
// no secret fields by design; this is defense-in-depth for diagnostics and
// future schema additions.
func (e EffectiveConfig) Redacted() map[string]any {
	m, err := configToMap(e.Config)
	if err != nil {
		return map[string]any{}
	}
	return RedactMap(m)
}

// RedactedJSON renders Redacted as indented JSON.
func (e EffectiveConfig) RedactedJSON() ([]byte, error) {
	return json.MarshalIndent(e.Redacted(), "", "  ")
}

// Redacted returns a redacted map view of the config.
func (c Config) Redacted() map[string]any {
	m, err := configToMap(c)
	if err != nil {
		return map[string]any{}
	}
	return RedactMap(m)
}

// RedactMap recursively copies a JSON-like map, replacing sensitive keys with
// "[redacted]", masking secret patterns in strings, and bounding string
// length to 512 bytes.
func RedactMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if IsSensitiveKey(k) {
			out[k] = redactedValue
			continue
		}
		out[k] = redactMapValue(v, 0)
	}
	return out
}

func redactMapValue(v any, depth int) any {
	if depth > 32 {
		return redactedValue
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if IsSensitiveKey(k) {
				out[k] = redactedValue
				continue
			}
			out[k] = redactMapValue(val, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = redactMapValue(val, depth+1)
		}
		return out
	case []string:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = RedactText(val, 512)
		}
		return out
	case string:
		return RedactText(t, 512)
	default:
		return v
	}
}
