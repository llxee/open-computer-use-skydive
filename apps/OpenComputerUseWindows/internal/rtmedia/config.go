package rtmedia

import "fmt"

// Cost-control and buffer configuration constants.
const (
	// MinScalePercent is the smallest accepted linear scale percentage.
	MinScalePercent = 10
	// MaxScalePercent is the largest accepted linear scale percentage
	// (identity; default for v0.1 compatibility).
	MaxScalePercent = 100
	// ScalePercentStep is the required step between accepted percentages.
	ScalePercentStep = 5
	// DefaultScalePercent is the default linear scale percentage.
	DefaultScalePercent = 100

	// MinFPS is the smallest accepted maxFps value.
	MinFPS = 1
	// MaxFPS is the largest accepted maxFps value.
	MaxFPS = 30
	// DefaultMaxFPS is the default maxFps value.
	DefaultMaxFPS = 30

	// MinDimension is the minimum output dimension produced by scaling.
	MinDimension = 2
)

// Buffer configuration defaults. These are provisional defaults to be
// finalized by the v0.2 protocol/ADR review; they are exported so callers can
// report and override them explicitly.
const (
	DefaultBufferMinFps    = 5
	DefaultMaxBufferImages = 160
	DefaultMaxBufferBytes  = 16 << 20 // 16 MiB
	DefaultMaxFrameAgeMs   = 35000
	DefaultJPEGQuality     = 85
	MinJPEGQuality         = 1
	MaxJPEGQuality         = 100

	// Bounded historical display-frame window defaults/limits.
	DefaultHistoryWindowMs = 30000
	MinHistoryWindowMs     = 100
	MaxHistoryWindowMs     = 30000
	DefaultWindowFrames    = 8
	MaxWindowFrames        = 16
)

// ValidateScalePercent checks that pct is an integer in [10,100] on the
// 5-percent step grid.
func ValidateScalePercent(pct int) error {
	if pct < MinScalePercent || pct > MaxScalePercent {
		return newError(
			CodeInvalidScalePercent,
			"scalePercent",
			fmt.Sprintf("scalePercent %d is outside %d..%d", pct, MinScalePercent, MaxScalePercent),
			map[string]any{
				"requested": pct,
				"min":       MinScalePercent,
				"max":       MaxScalePercent,
			},
		)
	}
	if (pct-MinScalePercent)%ScalePercentStep != 0 {
		return newError(
			CodeInvalidScalePercent,
			"scalePercent",
			fmt.Sprintf("scalePercent %d is not on the %d-percent step grid starting at %d", pct, ScalePercentStep, MinScalePercent),
			map[string]any{
				"requested": pct,
				"step":      ScalePercentStep,
				"min":       MinScalePercent,
				"max":       MaxScalePercent,
			},
		)
	}
	return nil
}

// ValidateMaxFps checks that fps is an integer in [1,30].
func ValidateMaxFps(fps int) error {
	if fps < MinFPS || fps > MaxFPS {
		return newError(
			CodeInvalidMaxFps,
			"maxFps",
			fmt.Sprintf("maxFps %d is outside %d..%d", fps, MinFPS, MaxFPS),
			map[string]any{
				"requested": fps,
				"min":       MinFPS,
				"max":       MaxFPS,
			},
		)
	}
	return nil
}

// ScaleDimensions applies a linear scale percentage to source dimensions.
//
// Semantics:
//
//   - scalePercent is a linear width/height percentage, not an area
//     percentage: 50% of 1920x1200 is 960x600 (25% of the pixels).
//
//   - pct is clamped into [10,100] defensively. Invalid pct values should be
//     rejected by ValidateScalePercent / Config.Validate before calling this.
//
//   - pct == 100 is an identity transform (it preserves odd source dimensions
//     exactly for backward compatibility).
//
//   - For pct < 100 each axis is computed independently as:
//
//     out = max(2, 2 * roundHalfToEven(src * pct / 200))
//
//     where roundHalfToEven rounds to the nearest integer with ties resolved
//     to the even integer (matching math.RoundToEven). The result is always an
//     even integer >= 2, which avoids odd-dimension video/image encoder
//     problems. Example: 1366x768 at 50% -> 684x384; 102x102 at 50% -> 52x52.
//
//   - Non-positive source dimensions yield (0, 0).
//
// The formula is deterministic and independent of floating point rounding.
func ScaleDimensions(srcW, srcH, pct int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 0, 0
	}
	if pct < MinScalePercent {
		pct = MinScalePercent
	}
	if pct > MaxScalePercent {
		pct = MaxScalePercent
	}
	if pct == MaxScalePercent {
		return srcW, srcH
	}
	return scaleEven(srcW, pct), scaleEven(srcH, pct)
}

func scaleEven(src, pct int) int {
	// roundHalfToEven(src*pct/200) * 2 using exact integer arithmetic.
	num := int64(src) * int64(pct)
	q := num / 200
	r := num % 200
	var units int64
	switch {
	case r < 100:
		units = q
	case r > 100:
		units = q + 1
	default: // exact tie: round to even integer
		if q%2 == 0 {
			units = q
		} else {
			units = q + 1
		}
	}
	out := units * 2
	if out < MinDimension {
		out = MinDimension
	}
	return int(out)
}

// BufferConfig configures the bounded visual frame buffer.
type BufferConfig struct {
	// BufferMinFps is the minimum capture rate into the image buffer. It must
	// be >= 1 and <= maxFps (enforced by Config.Validate / ValidateAgainstMaxFps).
	BufferMinFps int `json:"bufferMinFps"`
	// MaxBufferImages is the maximum number of retained frames (> 0).
	MaxBufferImages int `json:"maxBufferImages"`
	// MaxBufferBytes is the maximum total encoded payload bytes (> 0).
	MaxBufferBytes int `json:"maxBufferBytes"`
	// MaxFrameAgeMs evicts frames older than this age. Zero disables age
	// eviction; negative values are invalid.
	MaxFrameAgeMs int `json:"maxFrameAgeMs"`
	// HistoryWindowMs is the maximum historical window retained/queryable for
	// display frames. Zero disables window history; otherwise it must be in
	// [MinHistoryWindowMs, MaxHistoryWindowMs].
	HistoryWindowMs int `json:"historyWindowMs"`
}

// DefaultBufferConfig returns the provisional default buffer limits.
func DefaultBufferConfig() BufferConfig {
	return BufferConfig{
		BufferMinFps:    DefaultBufferMinFps,
		MaxBufferImages: DefaultMaxBufferImages,
		MaxBufferBytes:  DefaultMaxBufferBytes,
		MaxFrameAgeMs:   DefaultMaxFrameAgeMs,
		HistoryWindowMs: DefaultHistoryWindowMs,
	}
}

// Validate checks the buffer limits without a maxFps cross-check.
func (b BufferConfig) Validate() error {
	if b.BufferMinFps < MinFPS || b.BufferMinFps > MaxFPS {
		return newError(
			CodeInvalidBufferConfig,
			"buffer.bufferMinFps",
			fmt.Sprintf("bufferMinFps %d is outside %d..%d", b.BufferMinFps, MinFPS, MaxFPS),
			map[string]any{
				"requested": b.BufferMinFps,
				"min":       MinFPS,
				"max":       MaxFPS,
			},
		)
	}
	if b.MaxBufferImages <= 0 {
		return newError(
			CodeInvalidBufferConfig,
			"buffer.maxBufferImages",
			fmt.Sprintf("maxBufferImages must be positive, got %d", b.MaxBufferImages),
			map[string]any{"requested": b.MaxBufferImages},
		)
	}
	if b.MaxBufferBytes <= 0 {
		return newError(
			CodeInvalidBufferConfig,
			"buffer.maxBufferBytes",
			fmt.Sprintf("maxBufferBytes must be positive, got %d", b.MaxBufferBytes),
			map[string]any{"requested": b.MaxBufferBytes},
		)
	}
	if b.MaxFrameAgeMs < 0 {
		return newError(
			CodeInvalidBufferConfig,
			"buffer.maxFrameAgeMs",
			fmt.Sprintf("maxFrameAgeMs must be >= 0, got %d", b.MaxFrameAgeMs),
			map[string]any{"requested": b.MaxFrameAgeMs},
		)
	}
	if b.HistoryWindowMs < 0 || b.HistoryWindowMs > MaxHistoryWindowMs ||
		(b.HistoryWindowMs > 0 && b.HistoryWindowMs < MinHistoryWindowMs) {
		return newError(
			CodeInvalidBufferConfig,
			"buffer.historyWindowMs",
			fmt.Sprintf("historyWindowMs must be 0 or in %d..%d, got %d", MinHistoryWindowMs, MaxHistoryWindowMs, b.HistoryWindowMs),
			map[string]any{
				"requested": b.HistoryWindowMs,
				"min":       MinHistoryWindowMs,
				"max":       MaxHistoryWindowMs,
			},
		)
	}
	return nil
}

// ValidateAgainstMaxFps validates the buffer limits and rejects the conflict
// bufferMinFps > maxFps with CodeConfigConflict (no silent clamping).
func (b BufferConfig) ValidateAgainstMaxFps(maxFps int) error {
	if err := ValidateMaxFps(maxFps); err != nil {
		return err
	}
	if err := b.Validate(); err != nil {
		return err
	}
	if b.BufferMinFps > maxFps {
		return newError(
			CodeConfigConflict,
			"buffer.bufferMinFps",
			fmt.Sprintf("bufferMinFps %d exceeds maxFps %d", b.BufferMinFps, maxFps),
			map[string]any{
				"bufferMinFps": b.BufferMinFps,
				"maxFps":       maxFps,
			},
		)
	}
	return nil
}

// Config is the session-level sampling/cost + image-buffer configuration.
type Config struct {
	ScalePercent int          `json:"scalePercent"`
	MaxFps       int          `json:"maxFps"`
	Buffer       BufferConfig `json:"buffer"`
}

// DefaultConfig returns the compatible defaults: 100% scale, 30 fps max, and
// the provisional bounded buffer configuration.
func DefaultConfig() Config {
	return Config{
		ScalePercent: DefaultScalePercent,
		MaxFps:       DefaultMaxFPS,
		Buffer:       DefaultBufferConfig(),
	}
}

// Validate validates every field and cross-field constraint. Conflicts such as
// bufferMinFps > maxFps return a structured *Error with CodeConfigConflict.
func (c Config) Validate() error {
	if err := ValidateScalePercent(c.ScalePercent); err != nil {
		return err
	}
	if err := c.Buffer.ValidateAgainstMaxFps(c.MaxFps); err != nil {
		return err
	}
	return nil
}

// ScaledDimensions returns the output dimensions for a source size under this
// configuration.
func (c Config) ScaledDimensions(srcW, srcH int) (int, int) {
	return ScaleDimensions(srcW, srcH, c.ScalePercent)
}
