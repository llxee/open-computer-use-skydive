package rtmedia_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func newTestBuffer(t *testing.T, cfg rtmedia.BufferConfig, clock *fakeClock) *rtmedia.ImageBuffer {
	t.Helper()
	b, err := rtmedia.NewImageBufferWithClock(cfg, clock.NowUs)
	if err != nil {
		t.Fatalf("NewImageBufferWithClock: %v", err)
	}
	return b
}

func TestNewImageBufferValidation(t *testing.T) {
	clock := &fakeClock{}
	if _, err := rtmedia.NewImageBufferWithClock(testBufferConfig(0, 4, 1024, 0), clock.NowUs); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
		t.Fatalf("bufferMinFps=0 error = %v", err)
	}
	if _, err := rtmedia.NewImageBufferWithClock(testBufferConfig(5, 0, 1024, 0), clock.NowUs); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
		t.Fatalf("maxBufferImages=0 error = %v", err)
	}
	if _, err := rtmedia.NewImageBufferWithClock(testBufferConfig(5, 4, 0, 0), clock.NowUs); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
		t.Fatalf("maxBufferBytes=0 error = %v", err)
	}
	if _, err := rtmedia.NewImageBufferWithClock(testBufferConfig(5, 4, 1024, -1), clock.NowUs); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
		t.Fatalf("maxFrameAgeMs=-1 error = %v", err)
	}
	b, err := rtmedia.NewImageBuffer(testBufferConfig(5, 4, 1024, 0))
	if err != nil {
		t.Fatalf("NewImageBuffer default clock: %v", err)
	}
	if b.Stopped() {
		t.Fatal("new buffer should not be stopped")
	}
}

func TestImageBufferEvictsByCount(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testBufferConfig(5, 3, 10_000, 0), clock)
	for i := uint64(1); i <= 5; i++ {
		if err := b.Push(testFrame(i, int64(i)*1000, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}
	st := b.Stats()
	if st.Images != 3 || st.Bytes != 30 {
		t.Fatalf("occupancy = %d images/%d bytes, want 3/30", st.Images, st.Bytes)
	}
	if st.PushedFrames != 5 || st.PushedBytes != 50 {
		t.Fatalf("pushed = %d/%d, want 5/50", st.PushedFrames, st.PushedBytes)
	}
	if st.EvictedByCount != 2 || st.EvictedByBytes != 0 || st.EvictedByAge != 0 {
		t.Fatalf("unexpected evictions: %+v", st)
	}
	if st.OldestFrameID != 3 || st.LatestFrameID != 5 {
		t.Fatalf("ids = %d..%d, want 3..5", st.OldestFrameID, st.LatestFrameID)
	}
	latest, ok := b.Latest()
	if !ok || latest.FrameID != 5 {
		t.Fatalf("Latest() = %d/%v, want 5/true", latest.FrameID, ok)
	}
	if got := b.LastN(3); !equalIDs(got, 3, 4, 5) {
		t.Fatalf("LastN(3) ids = %v, want [3 4 5]", frameIDs(got))
	}
}

func TestImageBufferEvictsByBytes(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testBufferConfig(5, 10, 100, 0), clock)
	for i := uint64(1); i <= 2; i++ {
		if err := b.Push(testFrame(i, int64(i), 40)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}
	if err := b.Push(testFrame(3, 3, 40)); err != nil {
		t.Fatalf("Push(3): %v", err)
	}
	st := b.Stats()
	if st.Images != 2 || st.Bytes != 80 {
		t.Fatalf("occupancy = %d/%d, want 2/80", st.Images, st.Bytes)
	}
	if st.EvictedByBytes != 1 || st.EvictedByCount != 0 {
		t.Fatalf("unexpected evictions: %+v", st)
	}
	if got := b.LastN(10); !equalIDs(got, 2, 3) {
		t.Fatalf("frames = %v, want [2 3]", frameIDs(got))
	}

	// Oversized single frame is rejected and does not disturb existing frames.
	err := b.Push(testFrame(4, 4, 101))
	assertErrorCode(t, err, rtmedia.CodeFrameTooLarge)
	st = b.Stats()
	if st.Images != 2 || st.Bytes != 80 || st.RejectedFrames != 1 || st.LatestFrameID != 3 {
		t.Fatalf("oversized push mutated buffer: %+v", st)
	}

	// Invalid frame is rejected with no counter changes.
	bad := testFrame(5, 5, 10)
	bad.ByteSize = 999
	assertErrorCode(t, b.Push(bad), rtmedia.CodeInvalidFrame)
	if st := b.Stats(); st.RejectedFrames != 1 || st.Images != 2 {
		t.Fatalf("invalid frame mutated buffer: %+v", st)
	}

	if err := b.Push(testFrame(6, 6, 40)); err != nil {
		t.Fatalf("Push(6): %v", err)
	}
	st = b.Stats()
	if st.Images != 2 || st.Bytes != 80 || st.EvictedByBytes != 2 {
		t.Fatalf("after Push(6): %+v", st)
	}
	if got := b.LastN(10); !equalIDs(got, 3, 6) {
		t.Fatalf("frames = %v, want [3 6]", frameIDs(got))
	}
}

func TestImageBufferEvictsByAge(t *testing.T) {
	clock := &fakeClock{nowUs: 0}
	b := newTestBuffer(t, testBufferConfig(5, 10, 10_000, 1000), clock)
	if err := b.Push(testFrame(1, 0, 10)); err != nil {
		t.Fatalf("Push(1): %v", err)
	}
	clock.nowUs = 800_000
	if err := b.Push(testFrame(2, 800_000, 10)); err != nil {
		t.Fatalf("Push(2): %v", err)
	}
	st := b.Stats()
	if st.Images != 2 || st.OldestFrameID != 1 || st.OldestAgeMs != 800 {
		t.Fatalf("before expiry: %+v", st)
	}

	clock.nowUs = 1_000_001 // frame 1 age 1000.001ms > 1000ms; frame 2 age 200.001ms
	st = b.Stats()
	if st.Images != 1 || st.OldestFrameID != 2 || st.LatestFrameID != 2 {
		t.Fatalf("after frame 1 expiry: %+v", st)
	}
	if st.EvictedByAge != 1 || st.Bytes != 10 {
		t.Fatalf("unexpected age eviction stats: %+v", st)
	}
	if st.OldestAgeMs != 200 {
		t.Fatalf("oldestAgeMs = %d, want 200", st.OldestAgeMs)
	}
	if latest, ok := b.Latest(); !ok || latest.FrameID != 2 {
		t.Fatalf("Latest() = %d/%v, want 2/true", latest.FrameID, ok)
	}

	clock.nowUs = 1_800_001 // frame 2 age 1000.001ms > 1000ms
	if latest, ok := b.Latest(); ok {
		t.Fatalf("expected buffer empty after age expiry, got frame %d", latest.FrameID)
	}
	st = b.Stats()
	if st.Images != 0 || st.Bytes != 0 || st.EvictedByAge != 2 {
		t.Fatalf("after all expired: %+v", st)
	}
	if st.OldestFrameID != 0 || st.OldestAgeMs != 0 {
		t.Fatalf("empty stats should have zero oldest fields: %+v", st)
	}
}

func TestImageBufferLatestLastNSince(t *testing.T) {
	clock := &fakeClock{nowUs: 5_000_000}
	b := newTestBuffer(t, testBufferConfig(5, 10, 10_000, 0), clock)
	if _, ok := b.Latest(); ok {
		t.Fatal("empty buffer Latest() should return false")
	}
	if got := b.LastN(3); got != nil {
		t.Fatalf("empty buffer LastN(3) = %v, want nil", got)
	}
	if got := b.Since(0, 3); got != nil {
		t.Fatalf("empty buffer Since = %v, want nil", got)
	}
	for i := uint64(1); i <= 5; i++ {
		if err := b.Push(testFrame(i, 5_000_000, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}
	if latest, ok := b.Latest(); !ok || latest.FrameID != 5 {
		t.Fatalf("Latest() = %d/%v, want 5/true", latest.FrameID, ok)
	}
	if got := b.LastN(0); got != nil {
		t.Fatalf("LastN(0) = %v, want nil", got)
	}
	if got := b.LastN(-1); got != nil {
		t.Fatalf("LastN(-1) = %v, want nil", got)
	}
	if got := b.LastN(2); !equalIDs(got, 4, 5) {
		t.Fatalf("LastN(2) = %v, want [4 5]", frameIDs(got))
	}
	if got := b.LastN(100); !equalIDs(got, 1, 2, 3, 4, 5) {
		t.Fatalf("LastN(100) = %v, want [1..5]", frameIDs(got))
	}
	since := b.Since(2, 10)
	if !equalIDs(since, 3, 4, 5) {
		t.Fatalf("Since(2,10) = %v, want [3 4 5]", frameIDs(since))
	}
	// Mutating the returned slice must not mutate buffer contents.
	since[0] = rtmedia.EncodedImage{}
	if got := b.Since(2, 10); !equalIDs(got, 3, 4, 5) {
		t.Fatalf("buffer mutated through returned slice: %v", frameIDs(got))
	}
	if got := b.Since(2, 1); !equalIDs(got, 5) {
		t.Fatalf("Since(2,1) = %v, want [5]", frameIDs(got))
	}
	if got := b.Since(2, 0); got != nil {
		t.Fatalf("Since(2,0) = %v, want nil", got)
	}
	if got := b.Since(10, 5); len(got) != 0 {
		t.Fatalf("Since(10,5) = %v, want empty", frameIDs(got))
	}
	if got := b.Since(0, 2); !equalIDs(got, 4, 5) {
		t.Fatalf("Since(0,2) = %v, want [4 5]", frameIDs(got))
	}
}

func TestImageBufferClearAndStopIdempotent(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testBufferConfig(5, 5, 10_000, 0), clock)
	if err := b.Push(testFrame(1, 0, 10)); err != nil {
		t.Fatalf("Push(1): %v", err)
	}
	if err := b.Push(testFrame(2, 0, 10)); err != nil {
		t.Fatalf("Push(2): %v", err)
	}
	b.Clear()
	st1 := b.Stats()
	if st1.Images != 0 || st1.Bytes != 0 || st1.ClearedFrames != 2 {
		t.Fatalf("after Clear: %+v", st1)
	}
	if st1.PushedFrames != 2 {
		t.Fatalf("cumulative PushedFrames should be preserved: %+v", st1)
	}
	b.Clear()
	st2 := b.Stats()
	if st1 != st2 {
		t.Fatalf("second Clear changed stats:\nfirst:  %+v\nsecond: %+v", st1, st2)
	}
	if b.Stopped() {
		t.Fatal("Clear must not stop the buffer")
	}

	if err := b.Push(testFrame(3, 0, 10)); err != nil {
		t.Fatalf("Push after Clear: %v", err)
	}
	b.Stop()
	stStop1 := b.Stats()
	if !stStop1.Stopped || stStop1.Images != 0 || stStop1.Bytes != 0 || stStop1.ClearedFrames != 3 {
		t.Fatalf("after Stop: %+v", stStop1)
	}
	b.Stop()
	stStop2 := b.Stats()
	if stStop1 != stStop2 {
		t.Fatalf("second Stop changed stats:\nfirst:  %+v\nsecond: %+v", stStop1, stStop2)
	}
	if !b.Stopped() {
		t.Fatal("buffer should be stopped")
	}
	err := b.Push(testFrame(4, 0, 10))
	assertErrorCode(t, err, rtmedia.CodeBufferStopped)
	stAfter := b.Stats()
	if stAfter.Images != 0 || stAfter.RejectedFrames != 1 {
		t.Fatalf("push after Stop: %+v", stAfter)
	}
}

func TestImageBufferReconfigure(t *testing.T) {
	clock := &fakeClock{}
	cfg := testBufferConfig(5, 5, 1000, 0)
	b := newTestBuffer(t, cfg, clock)
	for i := uint64(1); i <= 4; i++ {
		if err := b.Push(testFrame(i, 0, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}
	if err := b.Reconfigure(testBufferConfig(5, 2, 1000, 0)); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	st := b.Stats()
	if st.Images != 2 || st.Bytes != 20 || st.EvictedByCount != 2 || st.LatestFrameID != 4 {
		t.Fatalf("after count reconfigure: %+v", st)
	}
	if st.MaxBufferImages != 2 {
		t.Fatalf("config not updated: %+v", st)
	}
	if err := b.Reconfigure(testBufferConfig(5, 0, 1000, 0)); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
		t.Fatalf("invalid Reconfigure error = %v", err)
	}
	if b.Config().MaxBufferImages != 2 {
		t.Fatalf("invalid Reconfigure mutated config: %+v", b.Config())
	}
	if err := b.Reconfigure(testBufferConfig(5, 10, 15, 0)); err != nil {
		t.Fatalf("Reconfigure bytes: %v", err)
	}
	st = b.Stats()
	if st.Images != 1 || st.Bytes != 10 || st.EvictedByBytes != 1 || st.LatestFrameID != 4 {
		t.Fatalf("after byte reconfigure: %+v", st)
	}
}

func TestBufferStatsJSON(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testBufferConfig(5, 5, 10_000, 500), clock)
	if err := b.Push(testFrame(1, 0, 10)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	raw, err := json.Marshal(b.Stats())
	if err != nil {
		t.Fatalf("marshal stats: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	for _, key := range []string{
		"bufferMinFps", "maxBufferImages", "maxBufferBytes", "maxFrameAgeMs",
		"historyWindowMs",
		"images", "bytes", "oldestFrameId", "latestFrameId", "oldestAgeMs",
		"pushedFrames", "pushedBytes", "evictedByCount", "evictedByBytes",
		"evictedByAge", "rejectedFrames", "clearedFrames",
		"historyPulls", "historyFramesReturned", "historyBytesReturned",
		"historyDegradedPulls", "historyTruncatedPulls", "stopped",
	} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("buffer stats JSON missing %q: %s", key, raw)
		}
	}
}

func TestImageBufferConcurrentAccess(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testBufferConfig(5, 8, 1000, 0), clock)

	done := make(chan struct{})
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-done:
				return
			default:
				_, _ = b.Latest()
				_ = b.LastN(3)
				_ = b.Since(0, 3)
				_ = b.Stats()
			}
		}
	}()

	var writersWG sync.WaitGroup
	for g := 0; g < 4; g++ {
		writersWG.Add(1)
		go func(group int) {
			defer writersWG.Done()
			for i := 0; i < 25; i++ {
				id := uint64(group*100 + i + 1)
				if err := b.Push(testFrame(id, 0, 8)); err != nil {
					t.Errorf("concurrent Push(%d): %v", id, err)
				}
			}
		}(g)
	}
	writersWG.Wait()
	close(done)
	readerWG.Wait()

	st := b.Stats()
	if st.PushedFrames != 100 {
		t.Fatalf("PushedFrames = %d, want 100", st.PushedFrames)
	}
	if st.Images > 8 || st.Bytes > 1000 {
		t.Fatalf("buffer exceeded limits: %+v", st)
	}
	if st.EvictedByCount != 92 {
		t.Fatalf("EvictedByCount = %d, want 92", st.EvictedByCount)
	}
}
