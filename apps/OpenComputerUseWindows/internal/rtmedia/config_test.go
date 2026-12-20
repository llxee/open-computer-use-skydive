package rtmedia_test

import (
	"encoding/json"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func TestValidateScalePercent(t *testing.T) {
	for pct := 10; pct <= 100; pct += 5 {
		if err := rtmedia.ValidateScalePercent(pct); err != nil {
			t.Fatalf("ValidateScalePercent(%d) unexpected error: %v", pct, err)
		}
	}
	for _, pct := range []int{-10, 0, 5, 9, 11, 12, 13, 99, 101, 105, 200} {
		err := rtmedia.ValidateScalePercent(pct)
		rtErr := assertErrorCode(t, err, rtmedia.CodeInvalidScalePercent)
		if rtErr.Field != "scalePercent" {
			t.Fatalf("ValidateScalePercent(%d) field = %q", pct, rtErr.Field)
		}
	}
}

func TestValidateMaxFps(t *testing.T) {
	for _, fps := range []int{1, 2, 5, 15, 30} {
		if err := rtmedia.ValidateMaxFps(fps); err != nil {
			t.Fatalf("ValidateMaxFps(%d) unexpected error: %v", fps, err)
		}
	}
	for _, fps := range []int{-1, 0, 31, 60} {
		err := rtmedia.ValidateMaxFps(fps)
		rtErr := assertErrorCode(t, err, rtmedia.CodeInvalidMaxFps)
		if rtErr.Field != "maxFps" {
			t.Fatalf("ValidateMaxFps(%d) field = %q", fps, rtErr.Field)
		}
	}
}

func TestScaleDimensions(t *testing.T) {
	cases := []struct {
		name       string
		srcW, srcH int
		pct        int
		wantW      int
		wantH      int
	}{
		{"identity 1920x1200", 1920, 1200, 100, 1920, 1200},
		{"half linear 1920x1200", 1920, 1200, 50, 960, 600},
		{"quarter linear", 1920, 1200, 25, 480, 300},
		{"ten percent", 1920, 1200, 10, 192, 120},
		{"tie rounds half to even units", 1366, 768, 50, 684, 384},
		{"tie to even multiple of 4", 102, 102, 50, 52, 52},
		{"identity preserves odd dims", 101, 101, 100, 101, 101},
		{"minimum dimension clamp", 3, 1, 10, 2, 2},
		{"tiny source clamp", 1, 1, 50, 2, 2},
		{"invalid source zero", 0, 100, 50, 0, 0},
		{"invalid source negative", -1, 100, 50, 0, 0},
		{"pct below min clamps defensively", 100, 100, 1, 10, 10},
		{"pct above max clamps defensively", 101, 101, 150, 101, 101},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := rtmedia.ScaleDimensions(tc.srcW, tc.srcH, tc.pct)
			if w != tc.wantW || h != tc.wantH {
				t.Fatalf("ScaleDimensions(%d,%d,%d) = %dx%d, want %dx%d",
					tc.srcW, tc.srcH, tc.pct, w, h, tc.wantW, tc.wantH)
			}
		})
	}

	// Aspect ratio is preserved within round-to-even tolerance for 50%.
	w, h := rtmedia.ScaleDimensions(1920, 1200, 50)
	if w*1200 != h*1920 {
		t.Fatalf("50%% scale changed aspect ratio: %dx%d", w, h)
	}

	// Exhaustive invariants: even, >=2, <= source for all downscaling percentages;
	// 100% is exact identity (preserves odd sources).
	for src := 2; src <= 300; src++ {
		if w, h := rtmedia.ScaleDimensions(src, src, 100); w != src || h != src {
			t.Fatalf("ScaleDimensions(%d,%d,100) = %dx%d, want identity", src, src, w, h)
		}
		for pct := 10; pct < 100; pct += 5 {
			w, h := rtmedia.ScaleDimensions(src, src, pct)
			if w%2 != 0 || h%2 != 0 {
				t.Fatalf("ScaleDimensions(%d,%d) not even for pct %d", src, src, pct)
			}
			if w < rtmedia.MinDimension || h < rtmedia.MinDimension {
				t.Fatalf("ScaleDimensions(%d,%d) below min for pct %d", src, src, pct)
			}
			if w > src || h > src {
				t.Fatalf("ScaleDimensions(%d,%d) upscaled for pct %d", src, src, pct)
			}
		}
	}
}

func TestConfigValidationAndConflicts(t *testing.T) {
	def := rtmedia.DefaultConfig()
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultConfig should be valid: %v", err)
	}

	cases := []struct {
		name string
		cfg  rtmedia.Config
		code string
	}{
		{
			name: "scale out of range",
			cfg:  rtmedia.Config{ScalePercent: 105, MaxFps: 30, Buffer: rtmedia.DefaultBufferConfig()},
			code: rtmedia.CodeInvalidScalePercent,
		},
		{
			name: "scale off step",
			cfg:  rtmedia.Config{ScalePercent: 52, MaxFps: 30, Buffer: rtmedia.DefaultBufferConfig()},
			code: rtmedia.CodeInvalidScalePercent,
		},
		{
			name: "max fps out of range",
			cfg:  rtmedia.Config{ScalePercent: 100, MaxFps: 31, Buffer: rtmedia.DefaultBufferConfig()},
			code: rtmedia.CodeInvalidMaxFps,
		},
		{
			name: "buffer min fps exceeds max fps",
			cfg: rtmedia.Config{
				ScalePercent: 100,
				MaxFps:       5,
				Buffer:       rtmedia.BufferConfig{BufferMinFps: 6, MaxBufferImages: 4, MaxBufferBytes: 1024, MaxFrameAgeMs: 1000},
			},
			code: rtmedia.CodeConfigConflict,
		},
		{
			name: "buffer min fps zero",
			cfg: rtmedia.Config{
				ScalePercent: 100,
				MaxFps:       30,
				Buffer:       rtmedia.BufferConfig{BufferMinFps: 0, MaxBufferImages: 4, MaxBufferBytes: 1024},
			},
			code: rtmedia.CodeInvalidBufferConfig,
		},
		{
			name: "buffer images zero",
			cfg: rtmedia.Config{
				ScalePercent: 100,
				MaxFps:       30,
				Buffer:       rtmedia.BufferConfig{BufferMinFps: 5, MaxBufferImages: 0, MaxBufferBytes: 1024},
			},
			code: rtmedia.CodeInvalidBufferConfig,
		},
		{
			name: "buffer bytes negative",
			cfg: rtmedia.Config{
				ScalePercent: 100,
				MaxFps:       30,
				Buffer:       rtmedia.BufferConfig{BufferMinFps: 5, MaxBufferImages: 4, MaxBufferBytes: -1},
			},
			code: rtmedia.CodeInvalidBufferConfig,
		},
		{
			name: "buffer age negative",
			cfg: rtmedia.Config{
				ScalePercent: 100,
				MaxFps:       30,
				Buffer:       rtmedia.BufferConfig{BufferMinFps: 5, MaxBufferImages: 4, MaxBufferBytes: 1024, MaxFrameAgeMs: -1},
			},
			code: rtmedia.CodeInvalidBufferConfig,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			assertErrorCode(t, err, tc.code)
		})
	}

	// Boundary: bufferMinFps == maxFps is allowed.
	okCfg := rtmedia.Config{
		ScalePercent: 100,
		MaxFps:       5,
		Buffer:       rtmedia.BufferConfig{BufferMinFps: 5, MaxBufferImages: 4, MaxBufferBytes: 1024, MaxFrameAgeMs: 0},
	}
	if err := okCfg.Validate(); err != nil {
		t.Fatalf("bufferMinFps == maxFps should be valid: %v", err)
	}
	if err := okCfg.Buffer.ValidateAgainstMaxFps(4); rtmedia.ErrorCode(err) != rtmedia.CodeConfigConflict {
		t.Fatalf("ValidateAgainstMaxFps(4) = %v, want conflict", err)
	}
	if w, h := okCfg.ScaledDimensions(1920, 1200); w != 1920 || h != 1200 {
		t.Fatalf("ScaledDimensions = %dx%d, want 1920x1200", w, h)
	}
}

func TestConfigJSONCamelCase(t *testing.T) {
	raw, err := json.Marshal(rtmedia.DefaultConfig())
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	for _, key := range []string{"scalePercent", "maxFps", "buffer"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("config JSON missing %q: %s", key, raw)
		}
	}
	buf, ok := decoded["buffer"].(map[string]any)
	if !ok {
		t.Fatalf("buffer is not an object: %s", raw)
	}
	for _, key := range []string{"bufferMinFps", "maxBufferImages", "maxBufferBytes", "maxFrameAgeMs", "historyWindowMs"} {
		if _, ok := buf[key]; !ok {
			t.Fatalf("buffer JSON missing %q: %s", key, raw)
		}
	}
	for _, bad := range []string{"scale_percent", "max_fps", "buffer_min_fps", "history_window_ms"} {
		if _, ok := decoded[bad]; ok {
			t.Fatalf("unexpected snake_case key %q in %s", bad, raw)
		}
	}
}

func TestHistoryWindowDefaultsAndValidation(t *testing.T) {
	if rtmedia.DefaultHistoryWindowMs != 30000 ||
		rtmedia.MinHistoryWindowMs != 100 ||
		rtmedia.MaxHistoryWindowMs != 30000 ||
		rtmedia.DefaultWindowFrames != 8 ||
		rtmedia.MaxWindowFrames != 16 {
		t.Fatalf("history window constants drifted")
	}
	def := rtmedia.DefaultBufferConfig()
	if def.BufferMinFps != 5 || def.MaxBufferImages != 160 || def.MaxBufferBytes != 16<<20 ||
		def.MaxFrameAgeMs != 35000 || def.HistoryWindowMs != 30000 {
		t.Fatalf("default buffer config = %+v", def)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultBufferConfig should validate: %v", err)
	}
	if err := rtmedia.DefaultConfig().Validate(); err != nil {
		t.Fatalf("DefaultConfig should validate: %v", err)
	}

	for _, ms := range []int{0, rtmedia.MinHistoryWindowMs, 1000, rtmedia.DefaultHistoryWindowMs, rtmedia.MaxHistoryWindowMs} {
		cfg := def
		cfg.HistoryWindowMs = ms
		if err := cfg.Validate(); err != nil {
			t.Fatalf("historyWindowMs=%d should be valid: %v", ms, err)
		}
	}
	for _, ms := range []int{-1, -1000, 1, 99, rtmedia.MaxHistoryWindowMs + 1, 60000} {
		cfg := def
		cfg.HistoryWindowMs = ms
		err := cfg.Validate()
		rtErr := assertErrorCode(t, err, rtmedia.CodeInvalidBufferConfig)
		if rtErr.Field != "buffer.historyWindowMs" {
			t.Fatalf("historyWindowMs=%d validation field = %q, want buffer.historyWindowMs", ms, rtErr.Field)
		}
		full := rtmedia.Config{ScalePercent: 100, MaxFps: 30, Buffer: cfg}
		if err := full.Validate(); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
			t.Fatalf("Config.Validate historyWindowMs=%d error = %v", ms, err)
		}
	}
}
