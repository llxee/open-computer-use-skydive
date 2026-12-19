package rtmedia

import (
	"fmt"
	"sync"
	"time"
)

// FrameLimiterStats is a JSON-friendly snapshot of limiter state and counters.
type FrameLimiterStats struct {
	MaxFps        int    `json:"maxFps"`
	IntervalUs    int64  `json:"intervalUs"`
	ConfigVersion uint64 `json:"configVersion"`
	Emitted       uint64 `json:"emitted"`
	Dropped       uint64 `json:"dropped"`
	HasEmitted    bool   `json:"hasEmitted"`
	LastEmitUs    int64  `json:"lastEmitUs"`
	NextAllowedUs int64  `json:"nextAllowedUs"`
}

// FrameInvalidation describes the one-shot invalidation requirement for the
// next emitted frame after a configuration change. Required is true until the
// consumer acknowledges or consumes the current Token. When required, the next
// frame must be encoded/sent as a keyframe and carry a bumped GeometryRevision.
type FrameInvalidation struct {
	Required             bool   `json:"required"`
	Token                uint64 `json:"token,omitempty"`
	ConfigVersion        uint64 `json:"configVersion"`
	Keyframe             bool   `json:"keyframe"`
	BumpGeometryRevision bool   `json:"bumpGeometryRevision"`
}

// FrameLimiterReport reports requested vs actual limiter settings plus an
// honest degraded marker/reason when the requested maxFps could not be applied.
type FrameLimiterReport struct {
	RequestedMaxFps     int    `json:"requestedMaxFps"`
	ActualMaxFps        int    `json:"actualMaxFps"`
	RequestedIntervalUs int64  `json:"requestedIntervalUs"`
	ActualIntervalUs    int64  `json:"actualIntervalUs"`
	ConfigVersion       uint64 `json:"configVersion"`
	Degraded            bool   `json:"degraded"`
	DegradedReason      string `json:"degradedReason,omitempty"`
}

// FrameLimiter enforces a maximum output frame rate without bursts or backlog.
//
// Algorithm: strict minimum-spacing decimation. The first arrival is emitted
// immediately (the single allowed start frame). Every subsequent arrival is
// emitted only when its timestamp is at or after nextAllowed; after an emit,
// nextAllowed is set to now + interval (never to previousNextAllowed +
// interval), so delayed/late arrivals can never accumulate credit or trigger a
// catch-up burst. Arrivals before nextAllowed are dropped immediately (new
// arrival dropped, nothing queued), so a slow consumer or stalled pipeline
// never builds a backlog. Out-of-order/backward timestamps are clamped to the
// last observed timestamp so clock rollback cannot create a burst.
//
// FrameLimiter is safe for concurrent use. All methods take an explicit
// timestamp, making unit tests deterministic without sleeping.
type FrameLimiter struct {
	mu                  sync.Mutex
	maxFps              int
	requestedMaxFps     int
	degradedReason      string
	interval            time.Duration
	configVersion       uint64
	invalidationToken   uint64
	pendingInvalidation bool

	emitted     uint64
	dropped     uint64
	hasEmitted  bool
	lastEmit    time.Time
	nextAllowed time.Time
	hasLastTs   bool
	lastTs      time.Time
}

// NewFrameLimiter creates a limiter for maxFps in [1,30].
func NewFrameLimiter(maxFps int) (*FrameLimiter, error) {
	if err := ValidateMaxFps(maxFps); err != nil {
		return nil, err
	}
	return &FrameLimiter{
		maxFps:          maxFps,
		requestedMaxFps: maxFps,
		interval:        intervalForFPS(maxFps),
		configVersion:   1,
	}, nil
}

// intervalForFPS returns ceil(1s / maxFps) as a duration so the limiter never
// emits faster than the requested rate due to nanosecond truncation.
func intervalForFPS(maxFps int) time.Duration {
	return time.Duration((int64(time.Second) + int64(maxFps) - 1) / int64(maxFps))
}

func durationUsCeil(d time.Duration) int64 {
	return int64((d + time.Microsecond - 1) / time.Microsecond)
}

// MaxFps returns the configured maximum frame rate.
func (l *FrameLimiter) MaxFps() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.maxFps
}

// Interval returns the minimum spacing between emitted frames.
func (l *FrameLimiter) Interval() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.interval
}

// Allow decides whether an arriving frame at timestamp now should be emitted.
// It returns true when emitted and false when dropped. Dropping is immediate:
// the limiter never stores or queues arrivals.
func (l *FrameLimiter) Allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.hasLastTs && now.Before(l.lastTs) {
		// Clamp backward timestamps so wall-clock jumps cannot cause bursts.
		now = l.lastTs
	}
	l.lastTs = now
	l.hasLastTs = true

	if !l.hasEmitted {
		l.emitLocked(now)
		return true
	}
	if now.Before(l.nextAllowed) {
		l.dropped++
		return false
	}
	l.emitLocked(now)
	return true
}

func (l *FrameLimiter) emitLocked(now time.Time) {
	l.emitted++
	l.hasEmitted = true
	l.lastEmit = now
	l.nextAllowed = now.Add(l.interval)
}

// SetMaxFps changes the maximum frame rate at runtime. The pacing anchor is
// recomputed from the last emitted frame and the new interval so raising the
// rate cannot produce an immediate catch-up burst; the next frame is still
// limited to one emission per new interval. Changing the value increments
// ConfigVersion in Stats, bumps the ConfigVersion/invalidation Token, and
// marks the next emitted frame as requiring Key=true + a bumped
// GeometryRevision (see NextFrameInvalidation).
func (l *FrameLimiter) SetMaxFps(maxFps int) error {
	if err := ValidateMaxFps(maxFps); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requestedMaxFps = maxFps
	l.degradedReason = ""
	if maxFps == l.maxFps {
		return nil
	}
	l.applyMaxFpsLocked(maxFps)
	return nil
}

func (l *FrameLimiter) applyMaxFpsLocked(maxFps int) {
	l.maxFps = maxFps
	l.interval = intervalForFPS(maxFps)
	l.configVersion++
	l.markInvalidationLocked()
	if l.hasEmitted {
		l.nextAllowed = l.lastEmit.Add(l.interval)
	}
}

// ConfigureMaxFps applies requestedMaxFps capped by maxSupportedFps and reports
// requested vs actual settings plus whether the request was degraded. When the
// cap lowers the requested rate, Degraded is true and DegradedReason explains
// why. An actual change bumps ConfigVersion and marks the next frame for
// keyframe/geometry invalidation just like SetMaxFps.
func (l *FrameLimiter) ConfigureMaxFps(requestedMaxFps, maxSupportedFps int) (FrameLimiterReport, error) {
	if err := ValidateMaxFps(requestedMaxFps); err != nil {
		return FrameLimiterReport{}, err
	}
	if maxSupportedFps < MinFPS {
		return FrameLimiterReport{}, newError(
			CodeInvalidMaxFps,
			"maxSupportedFps",
			fmt.Sprintf("maxSupportedFps %d must be >= %d", maxSupportedFps, MinFPS),
			map[string]any{"requested": maxSupportedFps, "min": MinFPS},
		)
	}
	actual := requestedMaxFps
	reason := ""
	if maxSupportedFps < requestedMaxFps {
		actual = maxSupportedFps
		reason = fmt.Sprintf("requested maxFps %d exceeds supported maxFps %d", requestedMaxFps, maxSupportedFps)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requestedMaxFps = requestedMaxFps
	l.degradedReason = reason
	if actual != l.maxFps {
		l.applyMaxFpsLocked(actual)
	}
	return l.reportLocked(), nil
}

func (l *FrameLimiter) reportLocked() FrameLimiterReport {
	degraded := l.degradedReason != "" || l.maxFps < l.requestedMaxFps
	reason := l.degradedReason
	if !degraded {
		reason = ""
	}
	return FrameLimiterReport{
		RequestedMaxFps:     l.requestedMaxFps,
		ActualMaxFps:        l.maxFps,
		RequestedIntervalUs: durationUsCeil(intervalForFPS(l.requestedMaxFps)),
		ActualIntervalUs:    durationUsCeil(l.interval),
		ConfigVersion:       l.configVersion,
		Degraded:            degraded,
		DegradedReason:      reason,
	}
}

// Report returns the requested/actual/degraded maxFps reporting snapshot.
func (l *FrameLimiter) Report() FrameLimiterReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reportLocked()
}

// InvalidateNextFrame marks the next emitted frame as requiring a keyframe and
// a bumped GeometryRevision. Use it for config/geometry changes not tracked by
// SetMaxFps (for example scalePercent or capture geometry changes). It
// returns the new invalidation token.
func (l *FrameLimiter) InvalidateNextFrame() FrameInvalidation {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.markInvalidationLocked()
	return l.invalidationLocked()
}

func (l *FrameLimiter) markInvalidationLocked() {
	l.invalidationToken++
	l.pendingInvalidation = true
}

func (l *FrameLimiter) invalidationLocked() FrameInvalidation {
	inv := FrameInvalidation{
		Required:      l.pendingInvalidation,
		Token:         l.invalidationToken,
		ConfigVersion: l.configVersion,
	}
	if l.pendingInvalidation {
		inv.Keyframe = true
		inv.BumpGeometryRevision = true
	}
	return inv
}

// NextFrameInvalidation reports the pending invalidation state without
// consuming it.
func (l *FrameLimiter) NextFrameInvalidation() FrameInvalidation {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.invalidationLocked()
}

// ConsumeFrameInvalidation returns and clears the pending invalidation for the
// next emitted frame. The bool is false when no invalidation is pending.
func (l *FrameLimiter) ConsumeFrameInvalidation() (FrameInvalidation, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	inv := l.invalidationLocked()
	if !inv.Required {
		return inv, false
	}
	l.pendingInvalidation = false
	return inv, true
}

// AcknowledgeFrameInvalidation clears the pending invalidation when token is
// the current token. A stale token does not clear a newer pending invalidation
// and returns false.
func (l *FrameLimiter) AcknowledgeFrameInvalidation(token uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.pendingInvalidation || token == 0 || token != l.invalidationToken {
		return false
	}
	l.pendingInvalidation = false
	return true
}

// Reset clears pacing state and counters while keeping the configured maxFps.
// Use it for stop/pause/new-session boundaries so stale timing cannot leak.
func (l *FrameLimiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.emitted = 0
	l.dropped = 0
	l.hasEmitted = false
	l.lastEmit = time.Time{}
	l.nextAllowed = time.Time{}
	l.hasLastTs = false
	l.lastTs = time.Time{}
}

// Stats returns a snapshot of the limiter state and counters.
func (l *FrameLimiter) Stats() FrameLimiterStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := FrameLimiterStats{
		MaxFps:        l.maxFps,
		IntervalUs:    durationUsCeil(l.interval),
		ConfigVersion: l.configVersion,
		Emitted:       l.emitted,
		Dropped:       l.dropped,
		HasEmitted:    l.hasEmitted,
	}
	if l.hasEmitted {
		st.LastEmitUs = l.lastEmit.UnixMicro()
		st.NextAllowedUs = l.nextAllowed.UnixMicro()
	}
	return st
}

// String implements fmt.Stringer for diagnostics.
func (l *FrameLimiter) String() string {
	st := l.Stats()
	return fmt.Sprintf("FrameLimiter{maxFps:%d emitted:%d dropped:%d}", st.MaxFps, st.Emitted, st.Dropped)
}
