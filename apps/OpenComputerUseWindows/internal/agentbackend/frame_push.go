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
	DefaultFramePushMaxBytes  = 2 << 20
	MinFramePushMaxBytes      = 64 << 10
	MaxFramePushMaxBytes      = 16 << 20
)

// FramePushBudgetDegradedReason is reported when the per-step byte budget
// omitted one or more frames from the automatic push.
const FramePushBudgetDegradedReason = "frames_omitted_for_frame_push_budget"

// FramePushNewestOverBudgetReason is reported in addition to the budget reason
// when the newest frame alone exceeds the byte budget, so no frame (and never
// an older frame) can be delivered.
const FramePushNewestOverBudgetReason = "newest_frame_over_budget"

// FramePushPolicy is the bounded automatic frame-push configuration for a
// half-duplex turn loop. It never enables streaming input or full-duplex
// provider sessions.
type FramePushPolicy struct {
	Mode      FramePushMode `json:"mode"`
	WindowMs  int           `json:"windowMs,omitempty"`
	MaxFrames int           `json:"maxFrames,omitempty"`
	MaxBytes  int           `json:"maxBytes,omitempty"`
}

// FramePushMeta is bounded metadata attached to an automatic frame-push
// context item. It is model context only and never carries image bytes.
type FramePushMeta struct {
	Mode              FramePushMode `json:"mode"`
	WindowMs          int           `json:"windowMs,omitempty"`
	MaxFrames         int           `json:"maxFrames,omitempty"`
	MaxBytes          int           `json:"maxBytes,omitempty"`
	Returned          int           `json:"returned"`
	Delivered         int           `json:"delivered"`
	SkippedDuplicates int           `json:"skippedDuplicates,omitempty"`
	OmittedFrames     int           `json:"omittedFrames,omitempty"`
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
	maxBytes := policy.MaxBytes
	if maxBytes == 0 {
		maxBytes = DefaultFramePushMaxBytes
	}
	if maxBytes < MinFramePushMaxBytes || maxBytes > MaxFramePushMaxBytes {
		return FramePushPolicy{}, fmt.Errorf("%w: frame push maxBytes %d out of range %d..%d", ErrInvalidOptions, maxBytes, MinFramePushMaxBytes, MaxFramePushMaxBytes)
	}
	return FramePushPolicy{Mode: mode, WindowMs: windowMs, MaxFrames: maxFrames, MaxBytes: maxBytes}, nil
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
	maxBytes := policy.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultFramePushMaxBytes
	}
	maxFrames := policy.MaxFrames
	if maxFrames <= 0 {
		maxFrames = DefaultFramePushMaxFrames
	}

	// In latest mode a non-empty observation frame is already the newest
	// frame, so it is used directly and the redundant RequestImages(latest)
	// pull is skipped. Zero-byte refs are never delivered.
	var obsImage *ImageRef
	if policy.Mode == FramePushLatest && obs != nil && obs.Image != nil && len(obs.Image.Data) > 0 {
		obsImage = obs.Image
	}
	skipPull := policy.Mode == FramePushLatest && obsImage != nil

	var (
		frames []ImageRef
		meta   *ImagePullMeta
		err    error
	)
	if !skipPull {
		req := ImageRequest{Kind: ImageLatest}
		if policy.Mode == FramePushWindow {
			req = ImageRequest{
				Kind:      ImageWindow,
				WindowMs:  policy.WindowMs,
				MaxFrames: policy.MaxFrames,
			}
		}
		start := time.Now()
		if policy.Mode == FramePushWindow || b.opts.NativeInput {
			if resultRuntime, ok := b.opts.Adapter.(ImageResultRuntime); ok {
				var result ImageResult
				result, err = retryReadOnly(b, turn, &metrics.ImageRetries, turn.ctx, func() (ImageResult, error) {
					return resultRuntime.RequestImagesResult(turn.ctx, req)
				})
				frames = result.Images
				meta = result.Meta
				if b.opts.NativeInput && err == nil {
					guard := result.InputGuard
					if guard == nil || guard.Scope != "desktop" || guard.Desktop == nil || guard.SnapshotID == "" {
						err = fmt.Errorf("automatic frame is missing its input guard")
					} else {
						*obs = *guard
					}
				}
			} else {
				frames, err = retryReadOnly(b, turn, &metrics.ImageRetries, turn.ctx, func() ([]ImageRef, error) {
					return b.opts.Adapter.RequestImages(turn.ctx, req)
				})
			}
		} else {
			frames, err = retryReadOnly(b, turn, &metrics.ImageRetries, turn.ctx, func() ([]ImageRef, error) {
				return b.opts.Adapter.RequestImages(turn.ctx, req)
			})
		}
		elapsed := time.Since(start)
		recordLatency(&metrics.ImageRequests, &metrics.ImageTotalMs, &metrics.ImageMaxMs, elapsed)
		metrics.FramePushTotalMs = roundMillis(metrics.FramePushTotalMs + durationMillis(elapsed))
	}
	metrics.FramePushes++
	if err != nil {
		return nil, stats, err, false
	}
	if skipPull {
		if !b.addTurnUsage(turn, func(*Usage) {}) {
			return nil, stats, nil, true
		}
	} else if !b.addTurnUsage(turn, func(u *Usage) {
		u.ImagesRequested++
		u.ImagesReceived += uint64(len(frames))
	}) {
		return nil, stats, nil, true
	}

	frameMeta := &FramePushMeta{
		Mode:      policy.Mode,
		WindowMs:  policy.WindowMs,
		MaxFrames: policy.MaxFrames,
		MaxBytes:  maxBytes,
		Returned:  len(frames),
	}
	if obsImage != nil {
		frameMeta.Returned++
	}
	if meta != nil {
		frameMeta.Truncated = meta.Truncated
		frameMeta.Degraded = meta.Degraded
		frameMeta.DegradedReasons = append([]string(nil), meta.DegradedReasons...)
		frameMeta.StaleGeometry = meta.StaleGeometry
		frameMeta.WindowAvailableMs = meta.AvailableWindowMs
	}

	maxFramesLimit := 0
	if policy.Mode == FramePushWindow {
		maxFramesLimit = maxFrames
	}
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget := selectFramePushFrames(obsImage, frames, maxFramesLimit, maxBytes)
	if truncated {
		frameMeta.Truncated = true
	}
	if omitted > 0 {
		frameMeta.OmittedFrames = omitted
	}
	if budgetOmitted {
		frameMeta.Truncated = true
		frameMeta.Degraded = true
		frameMeta.DegradedReasons = appendFramePushReason(frameMeta.DegradedReasons, FramePushBudgetDegradedReason)
	}
	if newestOverBudget {
		frameMeta.Degraded = true
		frameMeta.DegradedReasons = appendFramePushReason(frameMeta.DegradedReasons, FramePushNewestOverBudgetReason)
		metrics.FramePushNewestOverBudget++
	}
	frameMeta.Delivered = len(delivered)
	frameMeta.SkippedDuplicates = skipped
	if len(delivered) > 0 {
		for _, ref := range delivered {
			stats.frames++
			stats.bytes += int64(len(ref.Data))
		}
		metrics.FramePushFrames += stats.frames
		metrics.FramePushBytes += stats.bytes
	}
	metrics.FramePushSkippedDuplicates += skipped
	metrics.FramePushOmittedFrames += omitted
	if frameMeta.Degraded || len(frameMeta.DegradedReasons) > 0 {
		metrics.FramePushDegraded++
	}

	if len(delivered) == 0 {
		if frameMeta.Degraded || len(frameMeta.DegradedReasons) > 0 || frameMeta.Truncated || frameMeta.OmittedFrames > 0 {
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

// selectFramePushFrames filters empty refs, bounds the frame count (window
// mode), removes duplicate FrameIDs (seeding the seen set with obsImage so a
// pulled copy of the observation frame is never delivered twice), and keeps
// the newest contiguous frames that fit within maxBytes. Frames are ordered
// oldest to newest. If the newest frame alone exceeds maxBytes, no frames are
// delivered, budgetOmitted and newestOverBudget are true so the caller can
// report degraded metadata; older frames never displace the newest frame.
func selectFramePushFrames(obsImage *ImageRef, pulled []ImageRef, maxFrames int, maxBytes int) (delivered []ImageRef, skippedDuplicates int, omittedFrames int, truncated bool, budgetOmitted bool, newestOverBudget bool) {
	if maxBytes <= 0 {
		maxBytes = DefaultFramePushMaxBytes
	}
	valid := make([]ImageRef, 0, len(pulled)+1)
	if obsImage != nil {
		if len(obsImage.Data) == 0 {
			omittedFrames++
			truncated = true
		} else {
			valid = append(valid, *obsImage)
		}
	}
	for _, ref := range pulled {
		if len(ref.Data) == 0 {
			omittedFrames++
			truncated = true
			continue
		}
		valid = append(valid, ref)
	}
	if maxFrames > 0 && len(valid) > maxFrames {
		dropped := len(valid) - maxFrames
		valid = valid[dropped:]
		omittedFrames += dropped
		truncated = true
	}
	deduped := make([]ImageRef, 0, len(valid))
	seen := make(map[uint64]struct{}, len(valid))
	for _, ref := range valid {
		if ref.FrameID != 0 {
			if _, duplicate := seen[ref.FrameID]; duplicate {
				skippedDuplicates++
				continue
			}
			seen[ref.FrameID] = struct{}{}
		}
		deduped = append(deduped, ref)
	}
	cut := len(deduped)
	used := 0
	for i := len(deduped) - 1; i >= 0; i-- {
		size := len(deduped[i].Data)
		if used+size > maxBytes {
			if i == len(deduped)-1 {
				newestOverBudget = true
			}
			break
		}
		used += size
		cut = i
	}
	if cut > 0 {
		omittedFrames += cut
		truncated = true
		budgetOmitted = true
		deduped = deduped[cut:]
	}
	return deduped, skippedDuplicates, omittedFrames, truncated, budgetOmitted, newestOverBudget
}

func appendFramePushReason(reasons []string, reason string) []string {
	for _, existing := range reasons {
		if existing == reason {
			return reasons
		}
	}
	return append(reasons, reason)
}
