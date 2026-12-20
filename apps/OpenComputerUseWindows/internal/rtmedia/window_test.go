package rtmedia_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func windowReasonIndex(reasons []string, want string) int {
	for i, r := range reasons {
		if r == want {
			return i
		}
	}
	return -1
}

func TestImageBufferWindowEndpointsInclusiveAndEndOffset(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)
	for i := uint64(1); i <= 5; i++ {
		if err := b.Push(testFrame(i, int64(i)*1_000_000, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}

	// Window [newest-3000ms, newest] inclusive selects frames at both endpoints.
	res := b.Window(3000, 0, 16)
	if res.Frames == nil || !equalIDs(res.Frames, 2, 3, 4, 5) {
		t.Fatalf("Window(3000,0,16) frames = %v, want [2 3 4 5]", frameIDs(res.Frames))
	}
	if res.RequestedWindowMs != 3000 || res.EndMs != 0 || res.AvailableWindowMs != 3000 {
		t.Fatalf("window metadata = %+v", res)
	}
	if res.OldestCapturedAtUs != 2_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("window captured bounds = %d..%d", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}
	if res.Truncated || res.Degraded || len(res.Reasons) != 0 {
		t.Fatalf("expected clean window result, got %+v", res)
	}

	// endMs shifts the inclusion end backward from the newest buffered frame.
	res = b.Window(3000, 1000, 16)
	if !equalIDs(res.Frames, 2, 3, 4) {
		t.Fatalf("Window(3000,1000,16) frames = %v, want [2 3 4]", frameIDs(res.Frames))
	}
	if res.OldestCapturedAtUs != 2_000_000 || res.NewestCapturedAtUs != 4_000_000 {
		t.Fatalf("end-offset bounds = %d..%d", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}
	if res.Degraded {
		t.Fatalf("end-offset window should not be degraded: %+v", res)
	}

	// A gap interval inside the retained span is degraded with no_frames_in_window.
	res = b.Window(1500, 1200, 16)
	if res.Frames == nil || len(res.Frames) != 0 {
		t.Fatalf("gap window frames = %#v, want non-nil empty", res.Frames)
	}
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"no_frames_in_window"}) {
		t.Fatalf("gap window degraded/reasons = %v/%v", res.Degraded, res.Reasons)
	}
	if res.AvailableWindowMs != 1500 {
		t.Fatalf("gap window available = %d, want 1500", res.AvailableWindowMs)
	}
	if res.OldestCapturedAtUs != 0 || res.NewestCapturedAtUs != 0 {
		t.Fatalf("empty window captured bounds = %d..%d, want 0..0", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}
}

func TestImageBufferWindowOrderAndFrameIDDedup(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)
	// Push out of chronological order with a duplicate FrameID whose first
	// sorted occurrence has an earlier CapturedAtUs.
	push := []rtmedia.EncodedImage{
		testFrame(2, 2_000_000, 10),
		testFrame(1, 1_000_000, 10),
		testFrame(3, 3_000_000, 10),
		testFrame(2, 1_500_000, 10),
	}
	for i, f := range push {
		if err := b.Push(f); err != nil {
			t.Fatalf("Push[%d]: %v", i, err)
		}
	}
	if got := b.LastN(10); !equalIDs(got, 2, 1, 3, 2) {
		t.Fatalf("arrival order before Window = %v, want [2 1 3 2]", frameIDs(got))
	}

	res := b.Window(2000, 0, 16)
	if !equalIDs(res.Frames, 1, 2, 3) {
		t.Fatalf("Window dedup order = %v, want [1 2 3]", frameIDs(res.Frames))
	}
	if res.Frames[1].CapturedAtUs != 1_500_000 {
		t.Fatalf("dedup kept frame 2 capturedAtUs = %d, want 1500000", res.Frames[1].CapturedAtUs)
	}
	if res.OldestCapturedAtUs != 1_000_000 || res.NewestCapturedAtUs != 3_000_000 {
		t.Fatalf("dedup bounds = %d..%d", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}
	if res.Degraded || res.Truncated {
		t.Fatalf("dedup window unexpectedly degraded/truncated: %+v", res)
	}
	// Window must sort a copy, not reorder the buffer's arrival-order storage.
	if got := b.LastN(10); !equalIDs(got, 2, 1, 3, 2) {
		t.Fatalf("Window mutated buffer order: %v", frameIDs(got))
	}
	// Deterministic across repeated calls.
	again := b.Window(2000, 0, 16)
	if !equalIDs(again.Frames, 1, 2, 3) || again.Frames[1].CapturedAtUs != 1_500_000 {
		t.Fatalf("repeat Window = %v cap=%d", frameIDs(again.Frames), again.Frames[1].CapturedAtUs)
	}
	// Mutating the returned slice must not mutate buffer contents.
	res.Frames[0] = rtmedia.EncodedImage{}
	if got := b.Window(2000, 0, 16); !equalIDs(got.Frames, 1, 2, 3) {
		t.Fatalf("buffer mutated through returned window slice: %v", frameIDs(got.Frames))
	}
}

func TestImageBufferWindowMaxFramesNewestWins(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)
	for i := uint64(1); i <= 5; i++ {
		if err := b.Push(testFrame(i, int64(i)*1_000_000, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}

	res := b.Window(3000, 0, 2)
	if !equalIDs(res.Frames, 4, 5) {
		t.Fatalf("Window maxFrames=2 frames = %v, want [4 5]", frameIDs(res.Frames))
	}
	if !res.Truncated || !res.Degraded {
		t.Fatalf("maxFrames truncation flags = truncated:%v degraded:%v", res.Truncated, res.Degraded)
	}
	if !reflect.DeepEqual(res.Reasons, []string{"frames_omitted_for_max_frames"}) {
		t.Fatalf("maxFrames reasons = %v", res.Reasons)
	}
	if res.OldestCapturedAtUs != 4_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("maxFrames bounds = %d..%d", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}
	if res.AvailableWindowMs != 3000 {
		t.Fatalf("maxFrames available = %d, want 3000", res.AvailableWindowMs)
	}
}

func TestImageBufferWindowEmptyDisabledAndInvalid(t *testing.T) {
	clock := &fakeClock{}

	// Empty buffer with history enabled.
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)
	res := b.Window(1000, 0, 4)
	if res.Frames == nil || len(res.Frames) != 0 {
		t.Fatalf("empty window frames = %#v, want non-nil empty", res.Frames)
	}
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_empty"}) {
		t.Fatalf("empty window degraded/reasons = %v/%v", res.Degraded, res.Reasons)
	}
	if res.RequestedWindowMs != 1000 || res.EndMs != 0 {
		t.Fatalf("empty window request echo = %+v", res)
	}

	// history_window=0 disables window history even when frames exist.
	disabled := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 0), clock)
	if err := disabled.Push(testFrame(1, 1_000_000, 10)); err != nil {
		t.Fatalf("Push disabled: %v", err)
	}
	res = disabled.Window(1000, 0, 4)
	if res.Frames == nil || len(res.Frames) != 0 {
		t.Fatalf("disabled window frames = %#v, want non-nil empty", res.Frames)
	}
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_disabled"}) {
		t.Fatalf("disabled window degraded/reasons = %v/%v", res.Degraded, res.Reasons)
	}
	if st := disabled.Stats(); st.HistoryWindowMs != 0 || st.HistoryPulls != 1 || st.HistoryDegradedPulls != 1 {
		t.Fatalf("disabled window stats = %+v", st)
	}

	// Defensive invalid arguments on an enabled non-empty buffer.
	if err := b.Push(testFrame(1, 1_000_000, 10)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	invalid := []struct {
		windowMs, endMs, maxFrames int
	}{
		{0, 0, 4},
		{-100, 0, 4},
		{1000, -1, 4},
		{1000, 1000, 4},
		{1000, 1500, 4},
		{1000, 0, 0},
		{1000, 0, -1},
		{99, 0, 4},
		{30001, 0, 4},
		{1000, 0, rtmedia.MaxWindowFrames + 1},
	}
	for _, tc := range invalid {
		res := b.Window(tc.windowMs, tc.endMs, tc.maxFrames)
		if res.Frames == nil || len(res.Frames) != 0 {
			t.Fatalf("invalid %+v frames = %#v, want non-nil empty", tc, res.Frames)
		}
		if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"invalid_window_request"}) {
			t.Fatalf("invalid %+v degraded/reasons = %v/%v", tc, res.Degraded, res.Reasons)
		}
		if res.RequestedWindowMs != tc.windowMs || res.EndMs != tc.endMs {
			t.Fatalf("invalid %+v echo = %+v", tc, res)
		}
	}
}

func TestImageBufferWindowShorterRequestedAndConfigCap(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)
	for i := uint64(1); i <= 5; i++ {
		if err := b.Push(testFrame(i, int64(i)*1_000_000, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}

	// Requested window larger than the retained span.
	res := b.Window(10000, 0, 8)
	if !equalIDs(res.Frames, 1, 2, 3, 4, 5) {
		t.Fatalf("shorter window frames = %v, want [1 2 3 4 5]", frameIDs(res.Frames))
	}
	if res.AvailableWindowMs != 4000 {
		t.Fatalf("shorter available = %d, want 4000", res.AvailableWindowMs)
	}
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_shorter_than_requested"}) {
		t.Fatalf("shorter degraded/reasons = %v/%v", res.Degraded, res.Reasons)
	}

	// Config history window caps effective lookback and available window.
	capped := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 2000), clock)
	for i := uint64(1); i <= 5; i++ {
		if err := capped.Push(testFrame(i, int64(i)*1_000_000, 10)); err != nil {
			t.Fatalf("Push capped %d: %v", i, err)
		}
	}
	res = capped.Window(5000, 0, 8)
	if !equalIDs(res.Frames, 3, 4, 5) {
		t.Fatalf("config cap frames = %v, want [3 4 5]", frameIDs(res.Frames))
	}
	if res.AvailableWindowMs != 2000 || res.OldestCapturedAtUs != 3_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("config cap metadata = %+v", res)
	}
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_shorter_than_requested"}) {
		t.Fatalf("config cap degraded/reasons = %v/%v", res.Degraded, res.Reasons)
	}

	// Combined shorter + maxFrames reasons keep deterministic order and dedup.
	res = capped.Window(5000, 0, 2)
	if !equalIDs(res.Frames, 4, 5) || !res.Truncated {
		t.Fatalf("combined truncation = %v truncated=%v", frameIDs(res.Frames), res.Truncated)
	}
	wantReasons := []string{"history_shorter_than_requested", "frames_omitted_for_max_frames"}
	if !reflect.DeepEqual(res.Reasons, wantReasons) {
		t.Fatalf("combined reasons = %v, want %v", res.Reasons, wantReasons)
	}
}

func TestImageBufferWindowReconfigureClearStop(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)
	for i := uint64(1); i <= 5; i++ {
		if err := b.Push(testFrame(i, int64(i)*1_000_000, 10)); err != nil {
			t.Fatalf("Push(%d): %v", i, err)
		}
	}
	if res := b.Window(5000, 0, 16); !equalIDs(res.Frames, 1, 2, 3, 4, 5) {
		t.Fatalf("initial window frames = %v", frameIDs(res.Frames))
	}

	// Shrink configured history window.
	if err := b.Reconfigure(testWindowBufferConfig(5, 20, 1_000_000, 0, 1000)); err != nil {
		t.Fatalf("Reconfigure history: %v", err)
	}
	if st := b.Stats(); st.HistoryWindowMs != 1000 {
		t.Fatalf("reconfigured stats historyWindowMs = %d, want 1000", st.HistoryWindowMs)
	}
	res := b.Window(3000, 0, 16)
	if !equalIDs(res.Frames, 4, 5) {
		t.Fatalf("shrunk history window frames = %v, want [4 5]", frameIDs(res.Frames))
	}
	if res.AvailableWindowMs != 1000 ||
		!reflect.DeepEqual(res.Reasons, []string{"history_shorter_than_requested"}) {
		t.Fatalf("shrunk history result = %+v", res)
	}

	// Tightening count limits evicts older frames, shrinking the retained span.
	if err := b.Reconfigure(testWindowBufferConfig(5, 1, 1_000_000, 0, 1000)); err != nil {
		t.Fatalf("Reconfigure count: %v", err)
	}
	res = b.Window(1000, 0, 16)
	if !equalIDs(res.Frames, 5) {
		t.Fatalf("post-evict window frames = %v, want [5]", frameIDs(res.Frames))
	}
	if res.AvailableWindowMs != 0 {
		t.Fatalf("post-evict available = %d, want 0", res.AvailableWindowMs)
	}

	// Disabling history via Reconfigure.
	if err := b.Reconfigure(testWindowBufferConfig(5, 20, 1_000_000, 0, 0)); err != nil {
		t.Fatalf("Reconfigure disable history: %v", err)
	}
	res = b.Window(1000, 0, 16)
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_disabled"}) {
		t.Fatalf("reconfigured disabled result = %+v", res)
	}

	// Re-enable, then Clear and Stop both yield history_empty while preserving
	// cumulative history counters.
	if err := b.Reconfigure(testWindowBufferConfig(5, 20, 1_000_000, 0, 30000)); err != nil {
		t.Fatalf("Reconfigure re-enable: %v", err)
	}
	before := b.Stats()
	b.Clear()
	res = b.Window(1000, 0, 16)
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_empty"}) {
		t.Fatalf("after Clear result = %+v", res)
	}
	if err := b.Push(testFrame(6, 6_000_000, 10)); err != nil {
		t.Fatalf("Push after Clear: %v", err)
	}
	b.Stop()
	res = b.Window(1000, 0, 16)
	if !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"history_empty"}) {
		t.Fatalf("after Stop result = %+v", res)
	}
	after := b.Stats()
	if !after.Stopped {
		t.Fatalf("buffer should be stopped: %+v", after)
	}
	if after.HistoryPulls != before.HistoryPulls+2 {
		t.Fatalf("history pulls not cumulative across Clear/Stop: before=%d after=%d", before.HistoryPulls, after.HistoryPulls)
	}
}

func TestWindowStatsCountersAndJSON(t *testing.T) {
	clock := &fakeClock{}
	b := newTestBuffer(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock)

	// Degraded empty pull.
	_ = b.Window(1000, 0, 4)
	st := b.Stats()
	if st.HistoryWindowMs != 30000 || st.HistoryPulls != 1 || st.HistoryFramesReturned != 0 ||
		st.HistoryBytesReturned != 0 || st.HistoryDegradedPulls != 1 || st.HistoryTruncatedPulls != 0 {
		t.Fatalf("stats after empty window = %+v", st)
	}

	if err := b.Push(testFrame(1, 1_000_000, 10)); err != nil {
		t.Fatalf("Push(1): %v", err)
	}
	if err := b.Push(testFrame(2, 2_000_000, 20)); err != nil {
		t.Fatalf("Push(2): %v", err)
	}
	if err := b.Push(testFrame(3, 3_000_000, 30)); err != nil {
		t.Fatalf("Push(3): %v", err)
	}

	// Clean pull.
	_ = b.Window(2000, 0, 16)
	// Truncated pull (newest 2 frames: 20+30 bytes).
	res := b.Window(2000, 0, 2)
	if !res.Truncated || !res.Degraded || !reflect.DeepEqual(res.Reasons, []string{"frames_omitted_for_max_frames"}) {
		t.Fatalf("truncated window result = %+v", res)
	}
	// Shorter pull (all 3 frames: 60 bytes).
	_ = b.Window(10000, 0, 16)

	st = b.Stats()
	if st.HistoryPulls != 4 || st.HistoryFramesReturned != 8 ||
		st.HistoryBytesReturned != 170 || st.HistoryDegradedPulls != 3 ||
		st.HistoryTruncatedPulls != 1 {
		t.Fatalf("cumulative window stats = %+v", st)
	}

	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal stats: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	for _, key := range []string{
		"historyWindowMs", "historyPulls", "historyFramesReturned",
		"historyBytesReturned", "historyDegradedPulls", "historyTruncatedPulls",
	} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("stats JSON missing %q: %s", key, raw)
		}
	}
	if decoded["historyWindowMs"] != float64(30000) ||
		decoded["historyPulls"] != float64(4) ||
		decoded["historyFramesReturned"] != float64(8) ||
		decoded["historyBytesReturned"] != float64(170) ||
		decoded["historyDegradedPulls"] != float64(3) ||
		decoded["historyTruncatedPulls"] != float64(1) {
		t.Fatalf("unexpected history counters JSON: %s", raw)
	}
}
