package agentbackend

import (
	"fmt"
	"strings"
	"time"
)

// FramePushMode controls whether the backend automatically pulls sampled
// screen frames into the model context before each provider step (half-duplex
// L1 push), and which bounded request it uses.
type FramePushMode string

const (
	FramePushOff    FramePushMode = "off"
	FramePushLatest FramePushMode = "latest"
	FramePushWindow FramePushMode = "window"
)

const (
	DefaultFramePushMode      = FramePushLatest
	DefaultFramePushWindowMs  = 3000
	MinFramePushWindowMs      = 100
	MaxFramePushWindowMs      = 30000
	DefaultFramePushMaxFrames = 3
	MinFramePushMaxFrames     = 1
	MaxFramePushMaxFrames     = 8
)

// FramePushPolicy is the bounded automatic frame-push configuration for a
// half-duplex turn loop. It never enables streaming input or full-duplex
// provider sessions.
type FramePushPolicy struct {
	Mode      FramePushMode `json:"mode"`
	WindowMs  int           `json:"windowMs,omitempty"`
	MaxFrames int           `json:"maxFrames,omitempty"`
}

// FramePushMeta is bounded metadata attached to an automatic frame-push
// context item. It is model context only and never carries image bytes.
type FramePushMeta struct {
	Mode              FramePushMode `json:"mode"`
	WindowMs          int           `json:"windowMs,omitempty"`
	MaxFrames         int           `json:"maxFrames,omitempty"`
	Returned          int           `json:"returned"`
	Delivered         int           `json:"delivered"`
	SkippedDuplicates int           `json:"skippedDuplicates,omitempty"`
	Truncated         bool          `json:"truncated,omitempty"`
	Degraded          bool          `json:"degraded,omitempty"`
	DegradedReasons   []string      `json:"degradedReasons,omitempty"`
	StaleGeometry     bool          `json:"staleGeometry,omitempty"`
	WindowAvailableMs int64         `json:"windowAvailableMs,omitempty"`
}

type framePushStats struct {
	frames int
	bytes  int64
}

// NormalizeFramePushPolicy applies defaults and validates the bounded push
// policy. The zero value preserves the existing latest-frame behavior.
func NormalizeFramePushPolicy(policy FramePushPolicy) (FramePushPolicy, error) {
	mode := FramePushMode(strings.ToLower(strings.TrimSpace(string(policy.Mode))))
	if mode == "" {
		mode = DefaultFramePushMode
	}
	switch mode {
	case FramePushOff, FramePushLatest, FramePushWindow:
	default:
		return FramePushPolicy{}, fmt.Errorf("%w: unsupported frame push mode %q", ErrInvalidOptions, policy.Mode)
	}
	windowMs := policy.WindowMs
	if windowMs == 0 {
		windowMs = DefaultFramePushWindowMs
	}
	if windowMs < MinFramePushWindowMs || windowMs > MaxFramePushWindowMs {
		return FramePushPolicy{}, fmt.Errorf("%w: frame push windowMs %d out of range %d..%d", ErrInvalidOptions, windowMs, MinFramePushWindowMs, MaxFramePushWindowMs)
	}
	maxFrames := policy.MaxFrames
	if maxFrames == 0 {
		maxFrames = DefaultFramePushMaxFrames
	}
	if maxFrames < MinFramePushMaxFrames || maxFrames > MaxFramePushMaxFrames {
		return FramePushPolicy{}, fmt.Errorf("%w: frame push maxFrames %d out of range %d..%d", ErrInvalidOptions, maxFrames, MinFramePushMaxFrames, MaxFramePushMaxFrames)
	}
	return FramePushPolicy{Mode: mode, WindowMs: windowMs, MaxFrames: maxFrames}, nil
}

// pushContextFrames performs one bounded automatic frame pull for a context
// rebuild. Duplicate frame IDs are skipped within the response; automatic
// pushed frames are transient per-step context and are not accumulated across
// steps. It returns (nil, zero, nil, false) when the policy is off or no
// frames should be added.
func (b *Backend) pushContextFrames(turn *activeTurn, metrics *TurnMetrics, obs *Observation) (*ContextItem, framePushStats, error, bool) {
	policy := b.opts.FramePush
	var stats framePushStats
	if policy.Mode == FramePushOff {
		return nil, stats, nil, false
	}

	req := ImageRequest{Kind: ImageLatest}
	if policy.Mode == FramePushWindow {
		req = ImageRequest{
			Kind:      ImageWindow,
			WindowMs:  policy.WindowMs,
			MaxFrames: policy.MaxFrames,
		}
	}

	start := time.Now()
	var (
		frames []ImageRef
		meta   *ImagePullMeta
		err    error
	)
	if policy.Mode == FramePushWindow {
		if resultRuntime, ok := b.opts.Adapter.(ImageResultRuntime); ok {
			var result ImageResult
			result, err = resultRuntime.RequestImagesResult(turn.ctx, req)
			frames = result.Images
			meta = result.Meta
		} else {
			frames, err = b.opts.Adapter.RequestImages(turn.ctx, req)
		}
	} else {
		frames, err = b.opts.Adapter.RequestImages(turn.ctx, req)
	}
	elapsed := time.Since(start)
	recordLatency(&metrics.ImageRequests, &metrics.ImageTotalMs, &metrics.ImageMaxMs, elapsed)
	metrics.FramePushes++
	metrics.FramePushTotalMs = roundMillis(metrics.FramePushTotalMs + durationMillis(elapsed))
	if err != nil {
		return nil, stats, err, false
	}
	if !b.addTurnUsage(turn, func(u *Usage) {
		u.ImagesRequested++
		u.ImagesReceived += uint64(len(frames))
	}) {
		return nil, stats, nil, true
	}

	frameMeta := &FramePushMeta{
		Mode:      policy.Mode,
		WindowMs:  policy.WindowMs,
		MaxFrames: policy.MaxFrames,
		Returned:  len(frames),
	}
	if policy.Mode == FramePushLatest && obs != nil && obs.Image != nil {
		frameMeta.Returned++
	}
	if meta != nil {
		frameMeta.Truncated = meta.Truncated
		frameMeta.Degraded = meta.Degraded
		frameMeta.DegradedReasons = append([]string(nil), meta.DegradedReasons...)
		frameMeta.StaleGeometry = meta.StaleGeometry
		frameMeta.WindowAvailableMs = meta.AvailableWindowMs
	}

	// The runtime honors maxFrames, but keep the backend bounded even if a
	// custom adapter returns more frames. Keep the newest frames.
	if policy.Mode == FramePushWindow && policy.MaxFrames > 0 && len(frames) > policy.MaxFrames {
		frames = frames[len(frames)-policy.MaxFrames:]
		frameMeta.Truncated = true
	}

	delivered := make([]ImageRef, 0, len(frames)+1)
	if policy.Mode == FramePushLatest && obs != nil && obs.Image != nil {
		delivered = append(delivered, *obs.Image)
	}
	skipped := 0
	seen := make(map[uint64]struct{}, len(frames))
	for _, ref := range frames {
		if ref.FrameID != 0 {
			if _, duplicate := seen[ref.FrameID]; duplicate {
				skipped++
				continue
			}
			seen[ref.FrameID] = struct{}{}
		}
		delivered = append(delivered, ref)
	}
	frameMeta.Delivered = len(delivered)
	frameMeta.SkippedDuplicates = skipped
	if frameMeta.Delivered > 0 {
		for _, ref := range delivered {
			stats.frames++
			stats.bytes += int64(len(ref.Data))
		}
		metrics.FramePushFrames += stats.frames
		metrics.FramePushBytes += stats.bytes
	}
	metrics.FramePushSkippedDuplicates += skipped
	if frameMeta.Degraded || len(frameMeta.DegradedReasons) > 0 {
		metrics.FramePushDegraded++
	}

	if len(delivered) == 0 {
		if frameMeta.Degraded || len(frameMeta.DegradedReasons) > 0 {
			return &ContextItem{
				Kind:      ContextImages,
				Images:    []ImageRef{},
				FramePush: frameMeta,
			}, stats, nil, false
		}
		return nil, stats, nil, false
	}
	return &ContextItem{
		Kind:      ContextImages,
		Images:    delivered,
		FramePush: frameMeta,
	}, stats, nil, false
}
