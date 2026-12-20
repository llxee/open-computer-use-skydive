package rtmedia

import (
	"fmt"
	"sync"
	"time"
)

// BufferStats is a JSON-friendly snapshot of the visual frame buffer.
// Cumulative counters (Pushed*, Evicted*, RejectedFrames, ClearedFrames) are
// preserved across Clear/Stop for observability; Images/Bytes describe the
// current occupancy.
type BufferStats struct {
	BufferMinFps          int    `json:"bufferMinFps"`
	MaxBufferImages       int    `json:"maxBufferImages"`
	MaxBufferBytes        int    `json:"maxBufferBytes"`
	MaxFrameAgeMs         int    `json:"maxFrameAgeMs"`
	HistoryWindowMs       int    `json:"historyWindowMs"`
	Images                int    `json:"images"`
	Bytes                 int    `json:"bytes"`
	OldestFrameID         uint64 `json:"oldestFrameId,omitempty"`
	LatestFrameID         uint64 `json:"latestFrameId,omitempty"`
	OldestAgeMs           int64  `json:"oldestAgeMs"`
	PushedFrames          uint64 `json:"pushedFrames"`
	PushedBytes           uint64 `json:"pushedBytes"`
	EvictedByCount        uint64 `json:"evictedByCount"`
	EvictedByBytes        uint64 `json:"evictedByBytes"`
	EvictedByAge          uint64 `json:"evictedByAge"`
	RejectedFrames        uint64 `json:"rejectedFrames"`
	ClearedFrames         uint64 `json:"clearedFrames"`
	HistoryPulls          uint64 `json:"historyPulls"`
	HistoryFramesReturned uint64 `json:"historyFramesReturned"`
	HistoryBytesReturned  uint64 `json:"historyBytesReturned"`
	HistoryDegradedPulls  uint64 `json:"historyDegradedPulls"`
	HistoryTruncatedPulls uint64 `json:"historyTruncatedPulls"`
	Stopped               bool   `json:"stopped"`
}

// ImageBuffer is a bounded, in-memory, concurrency-safe visual frame buffer.
//
// Properties:
//   - Never writes to disk (no filesystem imports or persistence).
//   - Retains frames in arrival order (oldest first) in memory.
//   - Push() rejects invalid frames and single frames larger than
//     maxBufferBytes; otherwise evicts the oldest frames until both
//     maxBufferImages and maxBufferBytes constraints hold.
//   - Age eviction (when maxFrameAgeMs > 0) removes frames whose
//     nowMegas - CapturedAtUs exceeds maxFrameAgeMs on Push/read/Stats.
//   - Eviction/rejection counters are tracked for media.state/metrics.
//   - Clear() empties the buffer and is idempotent; Stop() clears and rejects
//     further pushes.
//
// Returned EncodedImage values share immutable encoded payload slices with the
// buffer; callers must not mutate Data.
type ImageBuffer struct {
	mu        sync.Mutex
	cfg       BufferConfig
	nowUs     func() int64
	frames    []EncodedImage
	total     int
	stopped   bool
	pushed    uint64
	pushBytes uint64
	evictCnt  uint64
	evictByt  uint64
	evictAge  uint64
	rejected  uint64
	cleared   uint64

	historyPulls          uint64
	historyFramesReturned uint64
	historyBytesReturned  uint64
	historyDegradedPulls  uint64
	historyTruncatedPulls uint64
}

// NewImageBuffer creates a buffer with the real microsecond wall clock.
func NewImageBuffer(cfg BufferConfig) (*ImageBuffer, error) {
	return NewImageBufferWithClock(cfg, nil)
}

// NewImageBufferWithClock creates a buffer with an injected microsecond clock.
// A nil clock uses time.Now().UnixMicro(). The injected clock makes age
// eviction deterministic in tests.
func NewImageBufferWithClock(cfg BufferConfig, nowUs func() int64) (*ImageBuffer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if nowUs == nil {
		nowUs = func() int64 { return time.Now().UnixMicro() }
	}
	return &ImageBuffer{
		cfg:   cfg,
		nowUs: nowUs,
	}, nil
}

// Config returns a copy of the current buffer configuration.
func (b *ImageBuffer) Config() BufferConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Reconfigure applies new buffer limits (validated first), immediately
// evicting oldest frames if the new limits are tighter. Age eviction runs on
// the next Push/read/Stats. Configuration changes are intended to be
// accompanied by a new geometryRevision on subsequent frames.
func (b *ImageBuffer) Reconfigure(cfg BufferConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = cfg
	b.expireLocked(b.nowUs())
	for len(b.frames) > cfg.MaxBufferImages {
		b.evictOldestLocked(&b.evictCnt)
	}
	for b.total > cfg.MaxBufferBytes && len(b.frames) > 0 {
		b.evictOldestLocked(&b.evictByt)
	}
	return nil
}

// Push validates and inserts frame into the buffer, evicting expired and/or
// oldest frames as needed. It never emits or delivers frames anywhere.
func (b *ImageBuffer) Push(frame EncodedImage) error {
	if err := frame.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		b.rejected++
		return newError(CodeBufferStopped, "buffer", "image buffer is stopped", nil)
	}
	now := b.nowUs()
	b.expireLocked(now)
	size := len(frame.Data)
	if size > b.cfg.MaxBufferBytes {
		b.rejected++
		return newError(
			CodeFrameTooLarge,
			"maxBufferBytes",
			fmt.Sprintf("frame of %d bytes exceeds maxBufferBytes %d", size, b.cfg.MaxBufferBytes),
			map[string]any{"frameBytes": size, "maxBufferBytes": b.cfg.MaxBufferBytes},
		)
	}
	for len(b.frames) > 0 && len(b.frames) >= b.cfg.MaxBufferImages {
		b.evictOldestLocked(&b.evictCnt)
	}
	for len(b.frames) > 0 && b.total+size > b.cfg.MaxBufferBytes {
		b.evictOldestLocked(&b.evictByt)
	}
	b.frames = append(b.frames, frame)
	b.total += size
	b.pushed++
	b.pushBytes += uint64(size)
	return nil
}

// Latest returns the newest buffered frame (after age eviction), if any.
func (b *ImageBuffer) Latest() (EncodedImage, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked(b.nowUs())
	if len(b.frames) == 0 {
		return EncodedImage{}, false
	}
	return b.frames[len(b.frames)-1], true
}

// LastN returns the most recent n frames in chronological order (oldest to
// newest). n <= 0 returns nil; n larger than the buffer returns all frames.
func (b *ImageBuffer) LastN(n int) []EncodedImage {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked(b.nowUs())
	if n <= 0 || len(b.frames) == 0 {
		return nil
	}
	if n > len(b.frames) {
		n = len(b.frames)
	}
	start := len(b.frames) - n
	out := make([]EncodedImage, n)
	copy(out, b.frames[start:])
	return out
}

// Since returns frames with FrameID > frameID in chronological order, capped
// to the most recent max matching frames. max <= 0 returns nil.
func (b *ImageBuffer) Since(frameID uint64, max int) []EncodedImage {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked(b.nowUs())
	if max <= 0 || len(b.frames) == 0 {
		return nil
	}
	matched := make([]EncodedImage, 0, len(b.frames))
	for _, f := range b.frames {
		if f.FrameID > frameID {
			matched = append(matched, f)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	if len(matched) > max {
		matched = matched[len(matched)-max:]
	}
	return matched
}

// WindowResult is the result of an ImageBuffer.Window query. Time bounds are
// relative to the newest buffered frame's CapturedAtUs (not wall clock).
type WindowResult struct {
	Frames             []EncodedImage
	RequestedWindowMs  int
	EndMs              int
	AvailableWindowMs  int64
	OldestCapturedAtUs int64
	NewestCapturedAtUs int64
	Truncated          bool
	Degraded           bool
	Reasons            []string
}

// Window selects buffered frames in [newestCaptured - windowMs, newestCaptured -
// endMs] inclusive, where newestCaptured is the newest buffered frame's
// CapturedAtUs. The selection is capped to the configured history window and
// maxFrames (keeping the newest frames). It returns empty frames and a degraded
// result with a reason when history is disabled/empty or the request is invalid.
func (b *ImageBuffer) Window(windowMs, endMs, maxFrames int) (res WindowResult) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked(b.nowUs())

	res = WindowResult{
		Frames:            []EncodedImage{},
		RequestedWindowMs: windowMs,
		EndMs:             endMs,
	}
	b.historyPulls++
	defer func() {
		if res.Frames == nil {
			res.Frames = []EncodedImage{}
		}
		res.Degraded = len(res.Reasons) > 0
		b.historyFramesReturned += uint64(len(res.Frames))
		bytesReturned := 0
		for i := range res.Frames {
			bytesReturned += len(res.Frames[i].Data)
		}
		b.historyBytesReturned += uint64(bytesReturned)
		if res.Degraded {
			b.historyDegradedPulls++
		}
		if res.Truncated {
			b.historyTruncatedPulls++
		}
	}()

	if windowMs < MinHistoryWindowMs || windowMs > MaxHistoryWindowMs ||
		endMs < 0 || endMs >= windowMs ||
		maxFrames < 1 || maxFrames > MaxWindowFrames {
		res.Reasons = appendReasonUnique(res.Reasons, "invalid_window_request")
		return res
	}
	if b.cfg.HistoryWindowMs == 0 {
		res.Reasons = appendReasonUnique(res.Reasons, "history_disabled")
		return res
	}
	if len(b.frames) == 0 {
		res.Reasons = appendReasonUnique(res.Reasons, "history_empty")
		return res
	}

	newestCaptured := b.frames[0].CapturedAtUs
	oldestBuffered := b.frames[0].CapturedAtUs
	for _, f := range b.frames[1:] {
		if f.CapturedAtUs > newestCaptured {
			newestCaptured = f.CapturedAtUs
		}
		if f.CapturedAtUs < oldestBuffered {
			oldestBuffered = f.CapturedAtUs
		}
	}

	ordered := make([]EncodedImage, len(b.frames))
	copy(ordered, b.frames)
	sortFramesChronological(ordered)
	deduped := ordered[:0]
	seen := make(map[uint64]struct{}, len(ordered))
	for _, f := range ordered {
		if _, dup := seen[f.FrameID]; dup {
			continue
		}
		seen[f.FrameID] = struct{}{}
		deduped = append(deduped, f)
	}

	effectiveLookbackMs := windowMs
	if b.cfg.HistoryWindowMs > 0 && effectiveLookbackMs > b.cfg.HistoryWindowMs {
		effectiveLookbackMs = b.cfg.HistoryWindowMs
	}
	lowerUs := newestCaptured - int64(effectiveLookbackMs)*1000
	upperUs := newestCaptured - int64(endMs)*1000
	selected := make([]EncodedImage, 0, len(deduped))
	for _, f := range deduped {
		if f.CapturedAtUs >= lowerUs && f.CapturedAtUs <= upperUs {
			selected = append(selected, f)
		}
	}

	spanMs := (newestCaptured - oldestBuffered) / 1000
	available := int64(windowMs)
	if b.cfg.HistoryWindowMs > 0 && int64(b.cfg.HistoryWindowMs) < available {
		available = int64(b.cfg.HistoryWindowMs)
	}
	if spanMs < available {
		available = spanMs
	}
	if available < 0 {
		available = 0
	}
	res.AvailableWindowMs = available

	if b.cfg.HistoryWindowMs > 0 && b.cfg.HistoryWindowMs < windowMs || spanMs < int64(windowMs) {
		res.Reasons = appendReasonUnique(res.Reasons, "history_shorter_than_requested")
	}
	if len(selected) == 0 {
		res.Reasons = appendReasonUnique(res.Reasons, "no_frames_in_window")
	}
	if len(selected) > maxFrames {
		selected = selected[len(selected)-maxFrames:]
		res.Truncated = true
		res.Reasons = appendReasonUnique(res.Reasons, "frames_omitted_for_max_frames")
	}
	if len(selected) > 0 {
		res.OldestCapturedAtUs = selected[0].CapturedAtUs
		res.NewestCapturedAtUs = selected[len(selected)-1].CapturedAtUs
	}
	res.Frames = selected
	return res
}

func sortFramesChronological(frames []EncodedImage) {
	// Insertion sort keeps the implementation dependency-free and is stable;
	// buffered windows are small and bounded.
	for i := 1; i < len(frames); i++ {
		cur := frames[i]
		j := i - 1
		for j >= 0 && (frames[j].CapturedAtUs > cur.CapturedAtUs ||
			(frames[j].CapturedAtUs == cur.CapturedAtUs && frames[j].FrameID > cur.FrameID)) {
			frames[j+1] = frames[j]
			j--
		}
		frames[j+1] = cur
	}
}

func appendReasonUnique(reasons []string, reason string) []string {
	for _, existing := range reasons {
		if existing == reason {
			return reasons
		}
	}
	return append(reasons, reason)
}

// Stats returns a snapshot including config, occupancy, ages and counters.
func (b *ImageBuffer) Stats() BufferStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.nowUs()
	b.expireLocked(now)
	st := BufferStats{
		BufferMinFps:          b.cfg.BufferMinFps,
		MaxBufferImages:       b.cfg.MaxBufferImages,
		MaxBufferBytes:        b.cfg.MaxBufferBytes,
		MaxFrameAgeMs:         b.cfg.MaxFrameAgeMs,
		HistoryWindowMs:       b.cfg.HistoryWindowMs,
		Images:                len(b.frames),
		Bytes:                 b.total,
		PushedFrames:          b.pushed,
		PushedBytes:           b.pushBytes,
		EvictedByCount:        b.evictCnt,
		EvictedByBytes:        b.evictByt,
		EvictedByAge:          b.evictAge,
		RejectedFrames:        b.rejected,
		ClearedFrames:         b.cleared,
		HistoryPulls:          b.historyPulls,
		HistoryFramesReturned: b.historyFramesReturned,
		HistoryBytesReturned:  b.historyBytesReturned,
		HistoryDegradedPulls:  b.historyDegradedPulls,
		HistoryTruncatedPulls: b.historyTruncatedPulls,
		Stopped:               b.stopped,
	}
	if len(b.frames) > 0 {
		st.OldestFrameID = b.frames[0].FrameID
		st.LatestFrameID = b.frames[len(b.frames)-1].FrameID
		st.OldestAgeMs = ageMs(now, b.frames[0].CapturedAtUs)
	}
	return st
}

// Clear removes all buffered frames and resets occupancy. Cumulative
// counters are preserved except ClearedFrames, which increases by the number
// of removed frames. Clear is idempotent: calling it again changes nothing.
func (b *ImageBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clearLocked()
}

// clearWithCount removes all frames and returns how many were removed.
func (b *ImageBuffer) clearWithCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.frames)
	b.clearLocked()
	return n
}

// Stop clears the buffer and marks it stopped; subsequent Push calls fail
// with CodeBufferStopped. Stop is idempotent.
func (b *ImageBuffer) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopped = true
	b.clearLocked()
}

// Stopped reports whether Stop has been called.
func (b *ImageBuffer) Stopped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopped
}

func (b *ImageBuffer) clearLocked() {
	removed := len(b.frames)
	b.total = 0
	if removed == 0 {
		return
	}
	for i := range b.frames {
		b.frames[i] = EncodedImage{}
	}
	b.frames = nil
	b.cleared += uint64(removed)
}

func (b *ImageBuffer) expireLocked(nowUs int64) {
	if b.cfg.MaxFrameAgeMs <= 0 || len(b.frames) == 0 {
		return
	}
	maxAgeUs := int64(b.cfg.MaxFrameAgeMs) * 1000
	n := 0
	for _, f := range b.frames {
		if nowUs-f.CapturedAtUs > maxAgeUs {
			b.total -= len(f.Data)
			b.evictAge++
			continue
		}
		b.frames[n] = f
		n++
	}
	for i := n; i < len(b.frames); i++ {
		b.frames[i] = EncodedImage{}
	}
	b.frames = b.frames[:n]
	if b.total < 0 {
		b.total = 0
	}
}

func (b *ImageBuffer) evictOldestLocked(counter *uint64) {
	if len(b.frames) == 0 {
		return
	}
	oldest := b.frames[0]
	b.total -= len(oldest.Data)
	if b.total < 0 {
		b.total = 0
	}
	copy(b.frames, b.frames[1:])
	b.frames[len(b.frames)-1] = EncodedImage{}
	b.frames = b.frames[:len(b.frames)-1]
	(*counter)++
}

func ageMs(nowUs, capturedUs int64) int64 {
	if nowUs <= capturedUs {
		return 0
	}
	return (nowUs - capturedUs) / 1000
}
