package rtmedia_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func TestNewFrameLimiterValidation(t *testing.T) {
	for _, fps := range []int{1, 5, 30} {
		l, err := rtmedia.NewFrameLimiter(fps)
		if err != nil {
			t.Fatalf("NewFrameLimiter(%d): %v", fps, err)
		}
		if l.MaxFps() != fps {
			t.Fatalf("MaxFps() = %d, want %d", l.MaxFps(), fps)
		}
	}
	for _, fps := range []int{-2, 0, 31, 120} {
		_, err := rtmedia.NewFrameLimiter(fps)
		assertErrorCode(t, err, rtmedia.CodeInvalidMaxFps)
	}
}

func TestFrameLimiterBasicDecimation(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(5)
	if err != nil {
		t.Fatalf("NewFrameLimiter: %v", err)
	}
	if got := l.Interval(); got != 200*time.Millisecond {
		t.Fatalf("Interval() = %v, want 200ms", got)
	}
	base := time.Unix(1_700_000_000, 0)
	if !l.Allow(base) {
		t.Fatal("first frame should be emitted")
	}
	for _, offset := range []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 199 * time.Millisecond} {
		if l.Allow(base.Add(offset)) {
			t.Fatalf("frame at %v should be dropped", offset)
		}
	}
	if !l.Allow(base.Add(200 * time.Millisecond)) {
		t.Fatal("frame at 200ms should be emitted")
	}
	if l.Allow(base.Add(399 * time.Millisecond)) {
		t.Fatal("frame at 399ms should be dropped")
	}
	if !l.Allow(base.Add(400 * time.Millisecond)) {
		t.Fatal("frame at 400ms should be emitted")
	}

	st := l.Stats()
	if st.Emitted != 3 || st.Dropped != 4 {
		t.Fatalf("stats emitted=%d dropped=%d, want 3/4", st.Emitted, st.Dropped)
	}
	if st.Emitted+st.Dropped != 7 {
		t.Fatalf("emitted+dropped = %d, want 7 attempts", st.Emitted+st.Dropped)
	}
	if st.MaxFps != 5 || st.IntervalUs != 200_000 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	if !st.HasEmitted || st.LastEmitUs != base.Add(400*time.Millisecond).UnixMicro() {
		t.Fatalf("unexpected last emit: %+v", st)
	}
	if st.NextAllowedUs != base.Add(600*time.Millisecond).UnixMicro() {
		t.Fatalf("NextAllowedUs = %d, want %d", st.NextAllowedUs, base.Add(600*time.Millisecond).UnixMicro())
	}

	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal stats: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	for _, key := range []string{"maxFps", "intervalUs", "configVersion", "emitted", "dropped", "lastEmitUs", "nextAllowedUs"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("stats JSON missing %q: %s", key, raw)
		}
	}
}

func TestFrameLimiterNoBurstAfterIdleGap(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(5)
	if err != nil {
		t.Fatalf("NewFrameLimiter: %v", err)
	}
	base := time.Unix(1_700_000_000, 0)
	if !l.Allow(base) {
		t.Fatal("first frame should be emitted")
	}
	// A long idle gap must not accumulate credit.
	gapStart := base.Add(10 * time.Second)
	if !l.Allow(gapStart) {
		t.Fatal("frame after idle gap should be emitted")
	}

	var burstEmits []time.Time
	for i := 1; i <= 500; i++ {
		now := gapStart.Add(time.Duration(i) * time.Millisecond)
		if l.Allow(now) {
			burstEmits = append(burstEmits, now)
		}
	}
	// 500ms at 5fps allows at most 2 further frames (at ~200ms and ~400ms).
	if len(burstEmits) > 2 {
		t.Fatalf("burst emitted %d frames in 500ms, want <= 2: %v", len(burstEmits), burstEmits)
	}
	prev := gapStart
	for _, ts := range burstEmits {
		if gap := ts.Sub(prev); gap < 200*time.Millisecond {
			t.Fatalf("burst gap %v < 200ms", gap)
		}
		prev = ts
	}
}

func TestFrameLimiterMaxFps5TenSecondWindow(t *testing.T) {
	const maxFps = 5
	for _, srcFps := range []int{30, 60} {
		l, err := rtmedia.NewFrameLimiter(maxFps)
		if err != nil {
			t.Fatalf("NewFrameLimiter: %v", err)
		}
		base := time.Unix(1_700_000_000, 0)
		total := srcFps * 10
		var emits []time.Time
		for i := 0; i < total; i++ {
			now := base.Add(time.Duration(i) * time.Second / time.Duration(srcFps))
			if l.Allow(now) {
				emits = append(emits, now)
			}
		}
		// 10s window at 5fps: <= maxFps*10 + 1 start-frame margin.
		if len(emits) > maxFps*10+1 {
			t.Fatalf("source %dfps: emitted %d frames in 10s, want <= %d", srcFps, len(emits), maxFps*10+1)
		}
		if len(emits) == 0 {
			t.Fatalf("source %dfps: emitted no frames", srcFps)
		}
		for i := 1; i < len(emits); i++ {
			if gap := emits[i].Sub(emits[i-1]); gap < 200*time.Millisecond {
				t.Fatalf("source %dfps: emit gap %v < 200ms at %d", srcFps, gap, i)
			}
		}
		// Any 1s closed window allows maxFps frames plus one start-frame margin.
		for i := range emits {
			count := 0
			for j := i; j < len(emits) && emits[j].Sub(emits[i]) <= time.Second; j++ {
				count++
			}
			if count > maxFps+1 {
				t.Fatalf("source %dfps: %d frames in a 1s window starting at %v, want <= %d",
					srcFps, count, emits[i], maxFps+1)
			}
		}
		// Slightly over 5fps average over the full 10s window.
		if float64(len(emits))/10.0 > float64(maxFps)+0.1 {
			t.Fatalf("source %dfps: effective rate %.2ffps exceeds limit %d", srcFps, float64(len(emits))/10.0, maxFps)
		}
		st := l.Stats()
		if st.Emitted != uint64(len(emits)) {
			t.Fatalf("stats emitted %d, recorded %d", st.Emitted, len(emits))
		}
		if st.Emitted+st.Dropped != uint64(total) {
			t.Fatalf("stats emitted+dropped = %d, want %d", st.Emitted+st.Dropped, total)
		}
	}
}

func TestFrameLimiterOutOfOrderTimestamp(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(5)
	if err != nil {
		t.Fatalf("NewFrameLimiter: %v", err)
	}
	base := time.Unix(1_700_000_000, 0)
	if !l.Allow(base.Add(time.Second)) {
		t.Fatal("first frame should be emitted")
	}
	if l.Allow(base) {
		t.Fatal("backward timestamp frame must be dropped")
	}
	if !l.Allow(base.Add(1200 * time.Millisecond)) {
		t.Fatal("frame at next allowed time should be emitted")
	}
	st := l.Stats()
	if st.Emitted != 2 || st.Dropped != 1 {
		t.Fatalf("stats emitted=%d dropped=%d, want 2/1", st.Emitted, st.Dropped)
	}
}

func TestFrameLimiterConfigChange(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(1)
	if err != nil {
		t.Fatalf("NewFrameLimiter: %v", err)
	}
	base := time.Unix(1_700_000_000, 0)
	if !l.Allow(base) {
		t.Fatal("first frame should be emitted")
	}
	if err := l.SetMaxFps(30); err != nil {
		t.Fatalf("SetMaxFps(30): %v", err)
	}
	if l.MaxFps() != 30 || l.Interval() != time.Duration((int64(time.Second)+29)/30) {
		t.Fatalf("unexpected interval after change: %v", l.Interval())
	}
	if l.Allow(base.Add(1 * time.Millisecond)) {
		t.Fatal("raising maxFps must not emit before the new interval elapses")
	}
	if !l.Allow(base.Add(34 * time.Millisecond)) {
		t.Fatal("frame after new interval should be emitted")
	}
	emitAt := base.Add(34 * time.Millisecond)

	if err := l.SetMaxFps(2); err != nil {
		t.Fatalf("SetMaxFps(2): %v", err)
	}
	if l.Allow(emitAt.Add(499 * time.Millisecond)) {
		t.Fatal("frame before lowered fps interval should be dropped")
	}
	if !l.Allow(emitAt.Add(500 * time.Millisecond)) {
		t.Fatal("frame at lowered fps interval should be emitted")
	}

	st := l.Stats()
	if st.ConfigVersion != 3 {
		t.Fatalf("ConfigVersion = %d, want 3", st.ConfigVersion)
	}
	if err := l.SetMaxFps(2); err != nil {
		t.Fatalf("SetMaxFps(2) same value: %v", err)
	}
	if l.Stats().ConfigVersion != 3 {
		t.Fatalf("same value should not bump ConfigVersion: %d", l.Stats().ConfigVersion)
	}
	err = l.SetMaxFps(31)
	assertErrorCode(t, err, rtmedia.CodeInvalidMaxFps)
	if l.MaxFps() != 2 {
		t.Fatalf("invalid SetMaxFps changed maxFps to %d", l.MaxFps())
	}
}

func TestFrameLimiterReset(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(5)
	if err != nil {
		t.Fatalf("NewFrameLimiter: %v", err)
	}
	base := time.Unix(1_700_000_000, 0)
	l.Allow(base)
	l.Allow(base.Add(10 * time.Millisecond))

	l.Reset()
	st := l.Stats()
	if st.Emitted != 0 || st.Dropped != 0 || st.HasEmitted {
		t.Fatalf("Reset did not clear state: %+v", st)
	}
	if st.MaxFps != 5 {
		t.Fatalf("Reset changed MaxFps: %d", st.MaxFps)
	}
	// Earlier timestamp is allowed immediately after reset.
	if !l.Allow(base.Add(5 * time.Millisecond)) {
		t.Fatal("first frame after Reset should be emitted")
	}
}

func TestFrameLimiterIntervalUsCeiling(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(30)
	if err != nil {
		t.Fatalf("NewFrameLimiter(30): %v", err)
	}
	st := l.Stats()
	if st.IntervalUs != 33334 {
		t.Fatalf("30fps IntervalUs = %d, want 33334 (ceiling)", st.IntervalUs)
	}
	if got := l.Interval(); got != 33333334*time.Nanosecond {
		t.Fatalf("30fps Interval() = %v, want 33333334ns", got)
	}
	if err := l.SetMaxFps(7); err != nil {
		t.Fatalf("SetMaxFps(7): %v", err)
	}
	if st := l.Stats(); st.IntervalUs != 142858 {
		t.Fatalf("7fps IntervalUs = %d, want 142858 (ceiling)", st.IntervalUs)
	}
}

func TestFrameLimiterConfigInvalidationAndReport(t *testing.T) {
	l, err := rtmedia.NewFrameLimiter(5)
	if err != nil {
		t.Fatalf("NewFrameLimiter: %v", err)
	}
	if inv := l.NextFrameInvalidation(); inv.Required || inv.Keyframe || inv.BumpGeometryRevision {
		t.Fatalf("fresh limiter should have no pending invalidation: %+v", inv)
	}
	if _, ok := l.ConsumeFrameInvalidation(); ok {
		t.Fatal("fresh limiter should not consume an invalidation")
	}
	rep := l.Report()
	if rep.RequestedMaxFps != 5 || rep.ActualMaxFps != 5 || rep.Degraded || rep.DegradedReason != "" || rep.ConfigVersion != 1 {
		t.Fatalf("unexpected fresh report: %+v", rep)
	}

	if err := l.SetMaxFps(30); err != nil {
		t.Fatalf("SetMaxFps(30): %v", err)
	}
	inv := l.NextFrameInvalidation()
	if !inv.Required || !inv.Keyframe || !inv.BumpGeometryRevision || inv.Token == 0 || inv.ConfigVersion != 2 {
		t.Fatalf("SetMaxFps did not schedule invalidation: %+v", inv)
	}
	// Peek is non-consuming.
	if inv2 := l.NextFrameInvalidation(); inv2 != inv {
		t.Fatalf("NextFrameInvalidation changed on peek: %+v vs %+v", inv2, inv)
	}
	meta := rtmedia.FrameMeta{Key: false, GeometryRevision: 4}
	updated := rtmedia.ApplyFrameInvalidation(meta, inv)
	if !updated.Key || updated.GeometryRevision != 5 {
		t.Fatalf("ApplyFrameInvalidation = %+v, want key=true geometryRevision=5", updated)
	}
	if meta.Key || meta.GeometryRevision != 4 {
		t.Fatalf("ApplyFrameInvalidation mutated input: %+v", meta)
	}

	// A newer change keeps the old token stale and retains pending state.
	if err := l.SetMaxFps(15); err != nil {
		t.Fatalf("SetMaxFps(15): %v", err)
	}
	if l.AcknowledgeFrameInvalidation(inv.Token) {
		t.Fatal("stale token should not acknowledge newer invalidation")
	}
	invNew := l.NextFrameInvalidation()
	if !invNew.Required || invNew.Token <= inv.Token || invNew.ConfigVersion != 3 {
		t.Fatalf("new invalidation = %+v, want newer token and configVersion 3", invNew)
	}
	consumed, ok := l.ConsumeFrameInvalidation()
	if !ok || consumed.Token != invNew.Token || !consumed.Keyframe || !consumed.BumpGeometryRevision {
		t.Fatalf("ConsumeFrameInvalidation = %+v, %v", consumed, ok)
	}
	if again, ok := l.ConsumeFrameInvalidation(); ok || again.Required {
		t.Fatalf("ConsumeFrameInvalidation should be one-shot: %+v, %v", again, ok)
	}

	// Explicit geometry/config invalidation works without a maxFps change.
	manual := l.InvalidateNextFrame()
	if !manual.Required || !manual.Keyframe || !manual.BumpGeometryRevision || manual.Token <= invNew.Token {
		t.Fatalf("InvalidateNextFrame = %+v", manual)
	}
	if !l.AcknowledgeFrameInvalidation(manual.Token) {
		t.Fatal("current token should acknowledge invalidation")
	}
	if l.NextFrameInvalidation().Required {
		t.Fatal("acknowledged invalidation still required")
	}

	// Requested vs actual/degraded reporting when the requested rate is capped.
	rep, err = l.ConfigureMaxFps(30, 10)
	if err != nil {
		t.Fatalf("ConfigureMaxFps(30,10): %v", err)
	}
	if rep.RequestedMaxFps != 30 || rep.ActualMaxFps != 10 || !rep.Degraded || rep.DegradedReason == "" {
		t.Fatalf("unexpected degraded report: %+v", rep)
	}
	if rep.RequestedIntervalUs != 33334 || rep.ActualIntervalUs != 100000 {
		t.Fatalf("report intervals = %d/%d, want 33334/100000", rep.RequestedIntervalUs, rep.ActualIntervalUs)
	}
	if rep.ConfigVersion != 4 {
		t.Fatalf("degraded change ConfigVersion = %d, want 4", rep.ConfigVersion)
	}
	if inv := l.NextFrameInvalidation(); !inv.Required || inv.ConfigVersion != 4 || inv.Token != manual.Token+1 {
		t.Fatalf("degraded change did not trigger invalidation: %+v", inv)
	}
	if l.MaxFps() != 10 || l.Interval() != 100*time.Millisecond {
		t.Fatalf("actual limiter config = %d/%v, want 10/100ms", l.MaxFps(), l.Interval())
	}

	// Same actual rate with supported cap clears degraded state (no extra version bump).
	rep, err = l.ConfigureMaxFps(10, 15)
	if err != nil {
		t.Fatalf("ConfigureMaxFps(10,15): %v", err)
	}
	if rep.RequestedMaxFps != 10 || rep.ActualMaxFps != 10 || rep.Degraded || rep.DegradedReason != "" {
		t.Fatalf("unexpected recovered report: %+v", rep)
	}
	if rep.ConfigVersion != 4 {
		t.Fatalf("unchanged actual config bumped ConfigVersion to %d", rep.ConfigVersion)
	}

	if _, err := l.ConfigureMaxFps(30, 0); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidMaxFps {
		t.Fatalf("ConfigureMaxFps invalid support cap error = %v", err)
	}
	if _, err := l.ConfigureMaxFps(0, 15); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidMaxFps {
		t.Fatalf("ConfigureMaxFps invalid request error = %v", err)
	}
}
