package rtmedia_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func newTestTurnController(t *testing.T, cfg rtmedia.BufferConfig, clock *fakeClock, opts rtmedia.TurnControllerOptions) (*rtmedia.TurnController, *rtmedia.ImageBuffer) {
	t.Helper()
	buf := newTestBuffer(t, cfg, clock)
	ctrl, err := rtmedia.NewTurnController(buf, opts)
	if err != nil {
		t.Fatalf("NewTurnController: %v", err)
	}
	if ctrl.Buffer() != buf {
		t.Fatal("Buffer() did not return attached buffer")
	}
	return ctrl, buf
}

func TestTurnControllerNoUnrequestedDeliveryWhileBusy(t *testing.T) {
	clock := &fakeClock{}
	ctrl, buf := newTestTurnController(t, testBufferConfig(10, 10, 10_000, 0), clock, rtmedia.TurnControllerOptions{})

	decision := ctrl.BeginTurn()
	if decision.Action != rtmedia.TurnActionStartTurn || decision.TurnID != 1 || decision.PreviousTurnID != 0 {
		t.Fatalf("unexpected BeginTurn decision: %+v", decision)
	}
	if !decision.BufferCleared || decision.ClearedFrames != 0 {
		t.Fatalf("unexpected boundary clear on empty buffer: %+v", decision)
	}
	if ctrl.State() != rtmedia.TurnStateBusy {
		t.Fatalf("state = %q, want busy", ctrl.State())
	}

	// Model busy: frames only enter the buffer; nothing is delivered.
	for i := uint64(1); i <= 5; i++ {
		if err := ctrl.PushFrame(testFrame(i, int64(i), 10)); err != nil {
			t.Fatalf("PushFrame(%d): %v", i, err)
		}
	}
	if st := buf.Stats(); st.Images != 5 {
		t.Fatalf("buffer images = %d, want 5", st.Images)
	}
	st := ctrl.Stats()
	if st.DeliveredFrames != 0 || st.DeliveredBytes != 0 || st.Pulls != 0 {
		t.Fatalf("frames were delivered without a Pull: %+v", st)
	}

	// Explicit Pull is the only delivery path.
	res, err := ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLatest})
	if err != nil {
		t.Fatalf("Pull latest: %v", err)
	}
	if res.Kind != rtmedia.PullKindLatest || res.FrameCount != 1 || len(res.Frames) != 1 {
		t.Fatalf("unexpected pull result: %+v", res)
	}
	if res.Frames[0].FrameID != 5 || res.ByteCount != 10 || res.Truncated {
		t.Fatalf("unexpected latest frame result: %+v", res)
	}
	if res.Buffer.Images != 5 {
		t.Fatalf("Pull should not consume buffer frames: %+v", res.Buffer)
	}
	st = ctrl.Stats()
	if st.Pulls != 1 || st.DeliveredFrames != 1 || st.DeliveredBytes != 10 {
		t.Fatalf("unexpected delivery stats after Pull: %+v", st)
	}
}

func TestPullRequestValidation(t *testing.T) {
	clock := &fakeClock{}
	ctrl, _ := newTestTurnController(t, testBufferConfig(5, 4, 10_000, 0), clock, rtmedia.TurnControllerOptions{})

	invalid := []struct {
		name string
		req  rtmedia.PullRequest
	}{
		{"unknown kind", rtmedia.PullRequest{Kind: "oldest"}},
		{"empty kind", rtmedia.PullRequest{}},
		{"latest with count", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, Count: 1}},
		{"latest with max", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, Max: 1}},
		{"latest with since", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, SinceFrameID: 1}},
		{"latest negative maxBytes", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, MaxBytes: -1}},
		{"lastN zero count", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN}},
		{"lastN negative count", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: -2}},
		{"lastN with max", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2, Max: 1}},
		{"lastN with since", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2, SinceFrameID: 1}},
		{"since zero max", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 1}},
		{"since negative max", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 1, Max: -1}},
		{"since with count", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, Max: 2, Count: 1}},
		{"since negative maxBytes", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, Max: 2, MaxBytes: -5}},
		{"latest with windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, WindowMs: 1000}},
		{"latest with endMs", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, EndMs: 1}},
		{"latest with maxFrames", rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, MaxFrames: 1}},
		{"lastN with windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2, WindowMs: 1000}},
		{"lastN with endMs", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2, EndMs: 1}},
		{"lastN with maxFrames", rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2, MaxFrames: 1}},
		{"since with windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 1, Max: 2, WindowMs: 1000}},
		{"since with endMs", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 1, Max: 2, EndMs: 1}},
		{"since with maxFrames", rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 1, Max: 2, MaxFrames: 1}},
		{"window with count", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, Count: 1, WindowMs: 1000, MaxFrames: 4}},
		{"window with since", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, SinceFrameID: 1, WindowMs: 1000, MaxFrames: 4}},
		{"window with max", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, Max: 1, WindowMs: 1000, MaxFrames: 4}},
		{"window zero windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, MaxFrames: 4}},
		{"window negative windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: -1, MaxFrames: 4}},
		{"window windowMs below min", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 99, MaxFrames: 4}},
		{"window windowMs above max", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 30001, MaxFrames: 4}},
		{"window negative endMs", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000, EndMs: -1, MaxFrames: 4}},
		{"window endMs equals windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000, EndMs: 1000, MaxFrames: 4}},
		{"window endMs above windowMs", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000, EndMs: 1500, MaxFrames: 4}},
		{"window zero maxFrames", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000}},
		{"window negative maxFrames", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000, MaxFrames: -1}},
		{"window maxFrames above max", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000, MaxFrames: 17}},
		{"window negative maxBytes", rtmedia.PullRequest{Kind: rtmedia.PullKindWindow, WindowMs: 1000, MaxFrames: 4, MaxBytes: -1}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidPullRequest {
				t.Fatalf("Validate() error = %v, want %s", err, rtmedia.CodeInvalidPullRequest)
			}
			_, err := ctrl.Pull(tc.req)
			assertErrorCode(t, err, rtmedia.CodeInvalidPullRequest)
		})
	}
	st := ctrl.Stats()
	if st.Pulls != 0 || st.DeliveredFrames != 0 || st.DeliveredBytes != 0 {
		t.Fatalf("invalid requests changed delivery counters: %+v", st)
	}

	// Valid pulls against an empty buffer return non-nil empty frame slices.
	for _, req := range []rtmedia.PullRequest{
		{Kind: rtmedia.PullKindLatest},
		{Kind: rtmedia.PullKindLastN, Count: 2},
		{Kind: rtmedia.PullKindSince, SinceFrameID: 1, Max: 2},
		{Kind: rtmedia.PullKindWindow, WindowMs: 1000, MaxFrames: 4},
	} {
		res, err := ctrl.Pull(req)
		if err != nil {
			t.Fatalf("Pull(%+v): %v", req, err)
		}
		if res.Frames == nil {
			t.Fatalf("Pull(%+v) returned nil Frames", req)
		}
		if res.FrameCount != 0 || len(res.Frames) != 0 || res.ByteCount != 0 || res.Truncated {
			t.Fatalf("unexpected empty pull result: %+v", res)
		}
	}

	raw, err := json.Marshal(resLatest(t, ctrl))
	if err != nil {
		t.Fatalf("marshal pull result: %v", err)
	}
	if !bytes.Contains(raw, []byte(`"frames":[]`)) {
		t.Fatalf("empty frames should marshal as []: %s", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal pull result: %v", err)
	}
	for _, key := range []string{"kind", "frames", "frameCount", "byteCount", "truncated", "buffer"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("pull result JSON missing %q: %s", key, raw)
		}
	}
}

func resLatest(t *testing.T, ctrl *rtmedia.TurnController) rtmedia.PullResult {
	t.Helper()
	res, err := ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLatest})
	if err != nil {
		t.Fatalf("Pull latest: %v", err)
	}
	return res
}

func TestPullLatestLastNSinceAndMaxBytes(t *testing.T) {
	clock := &fakeClock{}
	ctrl, _ := newTestTurnController(t, testBufferConfig(5, 10, 10_000, 0), clock, rtmedia.TurnControllerOptions{})
	if _, err := ctrl.HandleUserInput(rtmedia.TurnPolicyInterrupt); err != nil {
		t.Fatalf("HandleUserInput: %v", err)
	}
	for i := uint64(1); i <= 5; i++ {
		if err := ctrl.PushFrame(testFrame(i, int64(i), 20)); err != nil {
			t.Fatalf("PushFrame(%d): %v", i, err)
		}
	}

	res, err := ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2})
	if err != nil {
		t.Fatalf("Pull lastN: %v", err)
	}
	if !equalIDs(res.Frames, 4, 5) || res.ByteCount != 40 || res.Truncated {
		t.Fatalf("lastN(2) result: %v bytes=%d truncated=%v", frameIDs(res.Frames), res.ByteCount, res.Truncated)
	}

	res, err = ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 2, Max: 10})
	if err != nil {
		t.Fatalf("Pull since: %v", err)
	}
	if !equalIDs(res.Frames, 3, 4, 5) || res.ByteCount != 60 || res.Truncated {
		t.Fatalf("since(2,10) result: %v bytes=%d truncated=%v", frameIDs(res.Frames), res.ByteCount, res.Truncated)
	}

	res, err = ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 2, Max: 1})
	if err != nil {
		t.Fatalf("Pull since max1: %v", err)
	}
	if !equalIDs(res.Frames, 5) || res.ByteCount != 20 {
		t.Fatalf("since(2,1) result: %v bytes=%d", frameIDs(res.Frames), res.ByteCount)
	}

	// MaxBytes smaller than the newest frame returns no frames and flags truncation.
	res, err = ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, MaxBytes: 10})
	if err != nil {
		t.Fatalf("Pull latest budget: %v", err)
	}
	if len(res.Frames) != 0 || !res.Truncated || res.ByteCount != 0 {
		t.Fatalf("latest maxBytes=10 result: %v truncated=%v bytes=%d", frameIDs(res.Frames), res.Truncated, res.ByteCount)
	}

	// Budget keeps the most recent contiguous frames in chronological order.
	res, err = ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 3, MaxBytes: 45})
	if err != nil {
		t.Fatalf("Pull lastN budget: %v", err)
	}
	if !equalIDs(res.Frames, 4, 5) || !res.Truncated || res.ByteCount != 40 {
		t.Fatalf("lastN(3) maxBytes=45 result: %v truncated=%v bytes=%d", frameIDs(res.Frames), res.Truncated, res.ByteCount)
	}

	// Exact budget fits without truncation.
	res, err = ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 2, MaxBytes: 40})
	if err != nil {
		t.Fatalf("Pull lastN exact budget: %v", err)
	}
	if !equalIDs(res.Frames, 4, 5) || res.Truncated || res.ByteCount != 40 {
		t.Fatalf("lastN(2) maxBytes=40 result: %v truncated=%v bytes=%d", frameIDs(res.Frames), res.Truncated, res.ByteCount)
	}

	st := ctrl.Stats()
	if st.Pulls != 6 || st.DeliveredFrames != 10 || st.DeliveredBytes != 200 {
		t.Fatalf("unexpected cumulative delivery stats: %+v", st)
	}
	// Delivery must expose full metadata with each frame.
	res, err = ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLatest})
	if err != nil {
		t.Fatalf("Pull latest metadata: %v", err)
	}
	meta := res.Frames[0].FrameMeta
	if meta.FrameID != 5 || meta.SourceWidth != 1920 || meta.ImageWidth != 960 || meta.ScalePercent != 50 || meta.Format != rtmedia.FormatJPEG || meta.ByteSize != 20 {
		t.Fatalf("frame metadata incomplete: %+v", meta)
	}
}

func TestPullWindowContractAndMaxBytes(t *testing.T) {
	clock := &fakeClock{}
	ctrl, _ := newTestTurnController(t, testWindowBufferConfig(5, 20, 1_000_000, 0, 30000), clock, rtmedia.TurnControllerOptions{})
	if _, err := ctrl.HandleUserInput(rtmedia.TurnPolicyInterrupt); err != nil {
		t.Fatalf("HandleUserInput: %v", err)
	}
	for i := uint64(1); i <= 5; i++ {
		if err := ctrl.PushFrame(testFrame(i, int64(i)*1_000_000, 20)); err != nil {
			t.Fatalf("PushFrame(%d): %v", i, err)
		}
	}

	windowReq := func(windowMs, endMs, maxFrames, maxBytes int) rtmedia.PullRequest {
		return rtmedia.PullRequest{
			Kind:      rtmedia.PullKindWindow,
			WindowMs:  windowMs,
			EndMs:     endMs,
			MaxFrames: maxFrames,
			MaxBytes:  maxBytes,
		}
	}

	res, err := ctrl.Pull(windowReq(3000, 0, 16, 0))
	if err != nil {
		t.Fatalf("Pull window: %v", err)
	}
	if !equalIDs(res.Frames, 2, 3, 4, 5) || res.FrameCount != 4 || res.ByteCount != 80 {
		t.Fatalf("window pull frames = %v count=%d bytes=%d", frameIDs(res.Frames), res.FrameCount, res.ByteCount)
	}
	if res.RequestedWindowMs != 3000 || res.EndMs != 0 || res.AvailableWindowMs != 3000 ||
		res.OldestCapturedAtUs != 2_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("window pull metadata = %+v", res)
	}
	if res.Truncated || res.Degraded || len(res.DegradedReasons) != 0 {
		t.Fatalf("clean window pull flags = truncated:%v degraded:%v reasons:%v",
			res.Truncated, res.Degraded, res.DegradedReasons)
	}

	res, err = ctrl.Pull(windowReq(3000, 1000, 16, 0))
	if err != nil {
		t.Fatalf("Pull window end offset: %v", err)
	}
	if !equalIDs(res.Frames, 2, 3, 4) || res.OldestCapturedAtUs != 2_000_000 || res.NewestCapturedAtUs != 4_000_000 {
		t.Fatalf("end-offset pull = %v bounds=%d..%d", frameIDs(res.Frames), res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}
	if res.Degraded {
		t.Fatalf("end-offset pull degraded: %+v", res)
	}

	res, err = ctrl.Pull(windowReq(3000, 0, 2, 0))
	if err != nil {
		t.Fatalf("Pull window maxFrames: %v", err)
	}
	if !equalIDs(res.Frames, 4, 5) || !res.Truncated || !res.Degraded ||
		len(res.DegradedReasons) != 1 || res.DegradedReasons[0] != "frames_omitted_for_max_frames" {
		t.Fatalf("maxFrames pull = %v truncated=%v degraded=%v reasons=%v",
			frameIDs(res.Frames), res.Truncated, res.Degraded, res.DegradedReasons)
	}
	if res.OldestCapturedAtUs != 4_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("maxFrames bounds = %d..%d, want 4000000..5000000", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}

	// MaxBytes trimming keeps the newest frames and flags the window degraded.
	res, err = ctrl.Pull(windowReq(3000, 0, 16, 45))
	if err != nil {
		t.Fatalf("Pull window maxBytes: %v", err)
	}
	if !equalIDs(res.Frames, 4, 5) || res.ByteCount != 40 || !res.Truncated || !res.Degraded {
		t.Fatalf("maxBytes window pull = %v bytes=%d truncated=%v degraded=%v",
			frameIDs(res.Frames), res.ByteCount, res.Truncated, res.Degraded)
	}
	if len(res.DegradedReasons) != 1 || res.DegradedReasons[0] != "frames_omitted_for_max_bytes" {
		t.Fatalf("maxBytes reasons = %v", res.DegradedReasons)
	}
	if res.RequestedWindowMs != 3000 || res.EndMs != 0 || res.AvailableWindowMs != 3000 {
		t.Fatalf("maxBytes summary metadata = %+v", res)
	}
	if res.OldestCapturedAtUs != 4_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("maxBytes bounds = %d..%d, want 4000000..5000000", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}

	// Combined maxFrames + maxBytes trimming reports both reasons in stable order.
	res, err = ctrl.Pull(windowReq(3000, 0, 3, 45))
	if err != nil {
		t.Fatalf("Pull window combined trim: %v", err)
	}
	if !equalIDs(res.Frames, 4, 5) || !res.Truncated || !res.Degraded {
		t.Fatalf("combined trim pull = %v truncated=%v degraded=%v",
			frameIDs(res.Frames), res.Truncated, res.Degraded)
	}
	wantReasons := []string{"frames_omitted_for_max_frames", "frames_omitted_for_max_bytes"}
	if len(res.DegradedReasons) != len(wantReasons) ||
		res.DegradedReasons[0] != wantReasons[0] || res.DegradedReasons[1] != wantReasons[1] {
		t.Fatalf("combined reasons = %v, want %v", res.DegradedReasons, wantReasons)
	}
	if res.RequestedWindowMs != 3000 || res.EndMs != 0 || res.AvailableWindowMs != 3000 {
		t.Fatalf("combined summary metadata = %+v", res)
	}
	if res.OldestCapturedAtUs != 4_000_000 || res.NewestCapturedAtUs != 5_000_000 {
		t.Fatalf("combined bounds = %d..%d, want 4000000..5000000", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}

	// Trimming to an empty frame set resets additive captured bounds to 0/0
	// while keeping the available-window summary and degradation reason.
	res, err = ctrl.Pull(windowReq(3000, 0, 16, 10))
	if err != nil {
		t.Fatalf("Pull window maxBytes empty: %v", err)
	}
	if res.Frames == nil || len(res.Frames) != 0 || !res.Truncated || !res.Degraded {
		t.Fatalf("empty maxBytes pull = %#v truncated=%v degraded=%v", res.Frames, res.Truncated, res.Degraded)
	}
	if len(res.DegradedReasons) != 1 || res.DegradedReasons[0] != "frames_omitted_for_max_bytes" {
		t.Fatalf("empty maxBytes reasons = %v", res.DegradedReasons)
	}
	if res.RequestedWindowMs != 3000 || res.EndMs != 0 || res.AvailableWindowMs != 3000 {
		t.Fatalf("empty maxBytes summary metadata = %+v", res)
	}
	if res.OldestCapturedAtUs != 0 || res.NewestCapturedAtUs != 0 {
		t.Fatalf("empty maxBytes bounds = %d..%d, want 0..0", res.OldestCapturedAtUs, res.NewestCapturedAtUs)
	}

	// Buffer-level history counters reflect every window pull cumulatively.
	st := ctrl.Buffer().Stats()
	if st.HistoryPulls != 6 || st.HistoryFramesReturned != 20 ||
		st.HistoryBytesReturned != 400 || st.HistoryDegradedPulls != 2 ||
		st.HistoryTruncatedPulls != 2 {
		t.Fatalf("unexpected buffer history counters after pulls: %+v", st)
	}

	// Non-window pulls leave the additive window fields zero.
	latest, err := ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLatest})
	if err != nil {
		t.Fatalf("Pull latest: %v", err)
	}
	if latest.RequestedWindowMs != 0 || latest.EndMs != 0 || latest.AvailableWindowMs != 0 ||
		latest.OldestCapturedAtUs != 0 || latest.NewestCapturedAtUs != 0 ||
		latest.Degraded || latest.DegradedReasons != nil {
		t.Fatalf("latest pull populated window fields: %+v", latest)
	}
}

func TestTurnInterruptPolicy(t *testing.T) {
	clock := &fakeClock{}
	ctrl, buf := newTestTurnController(t, testBufferConfig(5, 10, 10_000, 0), clock, rtmedia.TurnControllerOptions{})
	ctrl.BeginTurn()
	if err := ctrl.PushFrame(testFrame(1, 1, 10)); err != nil {
		t.Fatalf("PushFrame(1): %v", err)
	}
	if err := ctrl.PushFrame(testFrame(2, 2, 10)); err != nil {
		t.Fatalf("PushFrame(2): %v", err)
	}

	decision, err := ctrl.HandleUserInput(rtmedia.TurnPolicyInterrupt)
	if err != nil {
		t.Fatalf("HandleUserInput: %v", err)
	}
	if decision.Action != rtmedia.TurnActionInterruptAndStart {
		t.Fatalf("action = %q, want %q", decision.Action, rtmedia.TurnActionInterruptAndStart)
	}
	if decision.TurnID != 2 || decision.PreviousTurnID != 1 {
		t.Fatalf("turn ids = %d/%d, want 2/1", decision.TurnID, decision.PreviousTurnID)
	}
	if !decision.Interrupted || !decision.CancelActiveTurn || !decision.InvalidatedChallenges {
		t.Fatalf("interrupt flags incomplete: %+v", decision)
	}
	if decision.AutoReplayActions {
		t.Fatal("interrupt must never auto-replay actions")
	}
	if decision.DropQueued || decision.QueuedInputs != 0 {
		t.Fatalf("unexpected queue state: %+v", decision)
	}
	if !decision.BufferCleared || decision.ClearedFrames != 2 {
		t.Fatalf("buffer clear info = %v/%d, want true/2", decision.BufferCleared, decision.ClearedFrames)
	}
	if st := buf.Stats(); st.Images != 0 || st.Bytes != 0 {
		t.Fatalf("buffer not cleared on interrupt: %+v", st)
	}
	st := ctrl.Stats()
	if st.State != rtmedia.TurnStateBusy || st.TurnID != 2 || st.Interrupts != 1 {
		t.Fatalf("unexpected turn stats: %+v", st)
	}
	if st.TurnsStarted != 2 || st.TurnsEnded != 1 || st.DeliveredFrames != 0 {
		t.Fatalf("unexpected turn counters: %+v", st)
	}
	// New turn starts fresh: new frames buffer and can be explicitly pulled.
	if err := ctrl.PushFrame(testFrame(3, 3, 10)); err != nil {
		t.Fatalf("PushFrame after interrupt: %v", err)
	}
	res, err := ctrl.Pull(rtmedia.PullRequest{Kind: rtmedia.PullKindLatest})
	if err != nil {
		t.Fatalf("Pull after interrupt: %v", err)
	}
	if !equalIDs(res.Frames, 3) {
		t.Fatalf("new turn latest = %v, want [3]", frameIDs(res.Frames))
	}
}

func TestTurnInterruptDropsQueuedInputs(t *testing.T) {
	clock := &fakeClock{}
	ctrl, _ := newTestTurnController(t, testBufferConfig(5, 10, 10_000, 0), clock, rtmedia.TurnControllerOptions{})
	ctrl.BeginTurn()
	queued, err := ctrl.HandleUserInput(rtmedia.TurnPolicyQueue)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if queued.Action != rtmedia.TurnActionQueued || queued.QueuedInputs != 1 {
		t.Fatalf("unexpected queue decision: %+v", queued)
	}
	decision, err := ctrl.HandleUserInput(rtmedia.TurnPolicyInterrupt)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if !decision.DropQueued || decision.QueuedInputs != 0 {
		t.Fatalf("interrupt should drop queued inputs: %+v", decision)
	}
	st := ctrl.Stats()
	if st.Interrupts != 1 || st.Queued != 1 || st.QueuedInputs != 0 {
		t.Fatalf("unexpected stats after interrupt drop: %+v", st)
	}
}

func TestTurnQueuePolicy(t *testing.T) {
	clock := &fakeClock{}
	ctrl, buf := newTestTurnController(t, testBufferConfig(5, 10, 10_000, 0), clock, rtmedia.TurnControllerOptions{
		DefaultPolicy: rtmedia.TurnPolicyQueue,
	})
	begin := ctrl.BeginTurn()
	if begin.Policy != rtmedia.TurnPolicyQueue || begin.TurnID != 1 {
		t.Fatalf("unexpected BeginTurn: %+v", begin)
	}
	for i := uint64(1); i <= 2; i++ {
		if err := ctrl.PushFrame(testFrame(i, int64(i), 10)); err != nil {
			t.Fatalf("PushFrame(%d): %v", i, err)
		}
	}

	q1, err := ctrl.HandleUserInput(rtmedia.TurnPolicyQueue)
	if err != nil {
		t.Fatalf("queue 1: %v", err)
	}
	if q1.Action != rtmedia.TurnActionQueued || q1.TurnID != 1 || q1.Interrupted || q1.BufferCleared || q1.QueuedInputs != 1 {
		t.Fatalf("unexpected first queue decision: %+v", q1)
	}
	if ctrl.State() != rtmedia.TurnStateBusy {
		t.Fatalf("queue must not interrupt busy turn: %q", ctrl.State())
	}
	if st := buf.Stats(); st.Images != 2 {
		t.Fatalf("queue must not clear current turn buffer: %+v", st)
	}
	q2, err := ctrl.HandleUserInput(rtmedia.TurnPolicyQueue)
	if err != nil {
		t.Fatalf("queue 2: %v", err)
	}
	if q2.QueuedInputs != 2 {
		t.Fatalf("QueuedInputs = %d, want 2", q2.QueuedInputs)
	}

	end1 := ctrl.EndTurn()
	if end1.Action != rtmedia.TurnActionStartQueuedTurn || end1.TurnID != 2 || end1.PreviousTurnID != 1 {
		t.Fatalf("unexpected first EndTurn: %+v", end1)
	}
	if end1.QueuedInputs != 1 || !end1.BufferCleared || end1.ClearedFrames != 2 {
		t.Fatalf("queued turn should start at safe boundary and clear buffer: %+v", end1)
	}
	if ctrl.State() != rtmedia.TurnStateBusy {
		t.Fatalf("state after queued turn start = %q, want busy", ctrl.State())
	}
	if st := buf.Stats(); st.Images != 0 {
		t.Fatalf("buffer not cleared at queued turn boundary: %+v", st)
	}

	if err := ctrl.PushFrame(testFrame(3, 3, 10)); err != nil {
		t.Fatalf("PushFrame in queued turn: %v", err)
	}
	end2 := ctrl.EndTurn()
	if end2.Action != rtmedia.TurnActionStartQueuedTurn || end2.TurnID != 3 || end2.PreviousTurnID != 2 || end2.QueuedInputs != 0 {
		t.Fatalf("unexpected second EndTurn: %+v", end2)
	}
	if !end2.BufferCleared || end2.ClearedFrames != 1 {
		t.Fatalf("unexpected second boundary clear: %+v", end2)
	}

	end3 := ctrl.EndTurn()
	if end3.Action != rtmedia.TurnActionEndTurn || end3.TurnID != 3 {
		t.Fatalf("unexpected final EndTurn: %+v", end3)
	}
	if ctrl.State() != rtmedia.TurnStateIdle {
		t.Fatalf("final state = %q, want idle", ctrl.State())
	}
	st := ctrl.Stats()
	if st.TurnsStarted != 3 || st.TurnsEnded != 3 || st.Queued != 2 || st.Interrupts != 0 {
		t.Fatalf("unexpected queue stats: %+v", st)
	}
	if st.DeliveredFrames != 0 || st.DeliveredBytes != 0 || st.Pulls != 0 {
		t.Fatalf("queue path delivered unrequested frames: %+v", st)
	}
}

func TestTurnIdleUserInputAndDefaults(t *testing.T) {
	clock := &fakeClock{}
	buf := newTestBuffer(t, testBufferConfig(5, 4, 10_000, 0), clock)

	if _, err := rtmedia.NewTurnController(nil, rtmedia.TurnControllerOptions{}); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidArgument {
		t.Fatalf("nil buffer error = %v", err)
	}
	if _, err := rtmedia.NewTurnController(buf, rtmedia.TurnControllerOptions{DefaultPolicy: "cancel"}); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidTurnPolicy {
		t.Fatalf("invalid default policy error = %v", err)
	}

	ctrl, err := rtmedia.NewTurnController(buf, rtmedia.TurnControllerOptions{})
	if err != nil {
		t.Fatalf("NewTurnController: %v", err)
	}
	if st := ctrl.Stats(); st.DefaultPolicy != rtmedia.TurnPolicyInterrupt || st.State != rtmedia.TurnStateIdle {
		t.Fatalf("unexpected initial stats: %+v", st)
	}
	start, err := ctrl.HandleUserInput("")
	if err != nil {
		t.Fatalf("HandleUserInput empty: %v", err)
	}
	if start.Action != rtmedia.TurnActionStartTurn || start.TurnID != 1 || start.Policy != rtmedia.TurnPolicyInterrupt {
		t.Fatalf("unexpected idle user input decision: %+v", start)
	}
	if ctrl.State() != rtmedia.TurnStateBusy {
		t.Fatalf("state = %q, want busy", ctrl.State())
	}
	if _, err := ctrl.HandleUserInput("cancel"); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidTurnPolicy {
		t.Fatalf("invalid policy error = %v", err)
	}
	if ctrl.State() != rtmedia.TurnStateBusy {
		t.Fatalf("invalid policy changed state: %q", ctrl.State())
	}
	interrupted, err := ctrl.HandleUserInput("")
	if err != nil {
		t.Fatalf("HandleUserInput default while busy: %v", err)
	}
	if interrupted.Action != rtmedia.TurnActionInterruptAndStart || interrupted.TurnID != 2 {
		t.Fatalf("empty policy while busy should use default interrupt: %+v", interrupted)
	}

	raw, err := json.Marshal(interrupted)
	if err != nil {
		t.Fatalf("marshal decision: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal decision: %v", err)
	}
	for _, key := range []string{"action", "turnId", "policy", "interrupted", "bufferCleared", "queuedInputs", "autoReplayActions"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("decision JSON missing %q: %s", key, raw)
		}
	}

	// Default policy queue applies when no policy is passed.
	queueCtrl, _ := newTestTurnController(t, testBufferConfig(5, 4, 10_000, 0), clock, rtmedia.TurnControllerOptions{DefaultPolicy: rtmedia.TurnPolicyQueue})
	if _, err := queueCtrl.HandleUserInput(""); err != nil {
		t.Fatalf("queue ctrl start: %v", err)
	}
	queued, err := queueCtrl.HandleUserInput("")
	if err != nil {
		t.Fatalf("queue ctrl queue: %v", err)
	}
	if queued.Action != rtmedia.TurnActionQueued || queued.Policy != rtmedia.TurnPolicyQueue {
		t.Fatalf("default queue policy not applied: %+v", queued)
	}
}

func TestTurnEndTurnClearsBufferCrossTurnInvariant(t *testing.T) {
	clock := &fakeClock{}
	ctrl, buf := newTestTurnController(t, testBufferConfig(5, 4, 10_000, 0), clock, rtmedia.TurnControllerOptions{})
	ctrl.BeginTurn()
	if err := ctrl.PushFrame(testFrame(1, 1, 10)); err != nil {
		t.Fatalf("PushFrame: %v", err)
	}
	end := ctrl.EndTurn()
	if end.Action != rtmedia.TurnActionEndTurn || end.TurnID != 1 || !end.BufferCleared || end.ClearedFrames != 1 {
		t.Fatalf("unexpected EndTurn: %+v", end)
	}
	if ctrl.State() != rtmedia.TurnStateIdle {
		t.Fatalf("state = %q, want idle", ctrl.State())
	}
	if st := buf.Stats(); st.Images != 0 || st.Bytes != 0 {
		t.Fatalf("buffer not cleared at turn end: %+v", st)
	}
	again := ctrl.EndTurn()
	if again.Action != rtmedia.TurnActionEndTurn || again.BufferCleared || again.ClearedFrames != 0 {
		t.Fatalf("EndTurn on idle should be a no-op: %+v", again)
	}

	// Cross-turn discard invariant: every boundary transition (BeginTurn,
	// EndTurn, queued boundary, and interrupt) clears old-turn images.
	ctrl.BeginTurn()
	if err := ctrl.PushFrame(testFrame(2, 2, 10)); err != nil {
		t.Fatalf("PushFrame turn 2: %v", err)
	}
	interrupted, err := ctrl.HandleUserInput(rtmedia.TurnPolicyInterrupt)
	if err != nil {
		t.Fatalf("HandleUserInput interrupt: %v", err)
	}
	if !interrupted.BufferCleared || interrupted.ClearedFrames != 1 {
		t.Fatalf("interrupt did not clear cross-turn buffer: %+v", interrupted)
	}
	if st := buf.Stats(); st.Images != 0 || st.Bytes != 0 {
		t.Fatalf("old-turn images retained after interrupt: %+v", st)
	}

	// A new BeginTurn also clears any stale buffered images.
	if err := ctrl.PushFrame(testFrame(3, 3, 10)); err != nil {
		t.Fatalf("PushFrame turn 3: %v", err)
	}
	begin := ctrl.BeginTurn()
	if !begin.BufferCleared || begin.ClearedFrames != 1 {
		t.Fatalf("BeginTurn did not clear stale images: %+v", begin)
	}
	if st := buf.Stats(); st.Images != 0 || st.Bytes != 0 {
		t.Fatalf("old-turn images retained after BeginTurn: %+v", st)
	}
}

func TestBeginTurnWhileBusyAppliesInterruptSemantics(t *testing.T) {
	clock := &fakeClock{}
	ctrl, buf := newTestTurnController(t, testBufferConfig(5, 10, 10_000, 0), clock, rtmedia.TurnControllerOptions{})
	first := ctrl.BeginTurn()
	if first.Action != rtmedia.TurnActionStartTurn || first.TurnID != 1 {
		t.Fatalf("unexpected first BeginTurn: %+v", first)
	}
	if queued, err := ctrl.HandleUserInput(rtmedia.TurnPolicyQueue); err != nil {
		t.Fatalf("queue input: %v", err)
	} else if queued.QueuedInputs != 1 {
		t.Fatalf("unexpected queue decision: %+v", queued)
	}
	for i := uint64(1); i <= 3; i++ {
		if err := ctrl.PushFrame(testFrame(i, int64(i), 10)); err != nil {
			t.Fatalf("PushFrame(%d): %v", i, err)
		}
	}

	second := ctrl.BeginTurn()
	if second.Action != rtmedia.TurnActionInterruptAndStart {
		t.Fatalf("busy BeginTurn action = %q, want %q", second.Action, rtmedia.TurnActionInterruptAndStart)
	}
	if second.TurnID != 2 || second.PreviousTurnID != 1 {
		t.Fatalf("turn ids = %d/%d, want 2/1", second.TurnID, second.PreviousTurnID)
	}
	if !second.Interrupted || !second.CancelActiveTurn || !second.DropQueued || !second.InvalidatedChallenges {
		t.Fatalf("busy BeginTurn missing interrupt flags: %+v", second)
	}
	if second.AutoReplayActions {
		t.Fatal("busy BeginTurn must not auto-replay actions")
	}
	if second.QueuedInputs != 0 {
		t.Fatalf("queued inputs = %d, want 0", second.QueuedInputs)
	}
	if !second.BufferCleared || second.ClearedFrames != 3 {
		t.Fatalf("busy BeginTurn buffer clear = %v/%d, want true/3", second.BufferCleared, second.ClearedFrames)
	}
	if st := buf.Stats(); st.Images != 0 || st.Bytes != 0 {
		t.Fatalf("buffer not cleared on busy BeginTurn: %+v", st)
	}
	st := ctrl.Stats()
	if st.State != rtmedia.TurnStateBusy || st.TurnID != 2 || st.Interrupts != 1 || st.TurnsStarted != 2 || st.TurnsEnded != 1 || st.QueuedInputs != 0 {
		t.Fatalf("unexpected stats after busy BeginTurn: %+v", st)
	}
	// The dropped queued input must not start a turn at the next boundary.
	end := ctrl.EndTurn()
	if end.Action != rtmedia.TurnActionEndTurn || end.TurnID != 2 || ctrl.State() != rtmedia.TurnStateIdle {
		t.Fatalf("dropped queue input started an unexpected turn: %+v state=%q", end, ctrl.State())
	}
}
