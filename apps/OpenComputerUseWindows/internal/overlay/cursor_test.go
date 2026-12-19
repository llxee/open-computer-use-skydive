package overlay

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"
)

func waitForWaiters(t *testing.T, c *CursorController, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.mu.Lock()
		got := len(c.waiters)
		c.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d cursor waiters (have %d)", n, got)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSpringProgressAndPresets(t *testing.T) {
	if SpringProgress(0) != 0 || SpringProgress(1) != 1 {
		t.Fatalf("endpoints: f(0)=%v f(1)=%v", SpringProgress(0), SpringProgress(1))
	}
	if SpringProgress(-1) != 0 || SpringProgress(2) != 1 || SpringProgress(math.NaN()) != 0 || SpringProgress(math.Inf(1)) != 1 {
		t.Fatalf("clamped values: %v %v %v %v", SpringProgress(-1), SpringProgress(2), SpringProgress(math.NaN()), SpringProgress(math.Inf(1)))
	}
	prev := 0.0
	for i := 1; i <= 1000; i++ {
		v := SpringProgress(float64(i) / 1000)
		if v < prev-1e-12 {
			t.Fatalf("SpringProgress not monotonic at t=%.3f: %v < %v", float64(i)/1000, v, prev)
		}
		if v < 0 || v > 1 {
			t.Fatalf("SpringProgress out of range at t=%.3f: %v", float64(i)/1000, v)
		}
		prev = v
	}
	if mid := SpringProgress(0.5); !(mid > 0.9 && mid < 0.93) {
		t.Fatalf("SpringProgress(0.5) = %v, expected normalized critically damped value ~0.911", mid)
	}

	if got := PresetDurationMs(SpeedBalanced, 960); got != 1000 {
		t.Fatalf("balanced 960px = %v, want 1000", got)
	}
	if got := PresetDurationMs(SpeedBalanced, -960); got != 1000 {
		t.Fatalf("balanced -960px = %v, want 1000", got)
	}
	if got := PresetDurationMs(SpeedFast, 960); got != 436 {
		t.Fatalf("fast 960px = %v, want 436", got)
	}
	if got := PresetDurationMs(SpeedDeliberate, 960); got != 2000 {
		t.Fatalf("deliberate 960px = %v, want 2000", got)
	}
	// Minimum and maximum clamps.
	if PresetDurationMs(SpeedDeliberate, 1) != 350 || PresetDurationMs(SpeedBalanced, 1) != 200 || PresetDurationMs(SpeedFast, 1) != 100 {
		t.Fatalf("min clamps: %v %v %v", PresetDurationMs(SpeedDeliberate, 1), PresetDurationMs(SpeedBalanced, 1), PresetDurationMs(SpeedFast, 1))
	}
	if PresetDurationMs(SpeedDeliberate, 1e6) != 2000 || PresetDurationMs(SpeedBalanced, 1e6) != 1200 || PresetDurationMs(SpeedFast, 1e6) != 700 {
		t.Fatalf("max clamps: %v %v %v", PresetDurationMs(SpeedDeliberate, 1e6), PresetDurationMs(SpeedBalanced, 1e6), PresetDurationMs(SpeedFast, 1e6))
	}
	if PresetDurationMs(SpeedPreset("warp"), 100) != 0 {
		t.Fatal("unknown preset should yield 0")
	}
	if PresetDurationMs(SpeedBalanced, math.NaN()) != 0 || PresetDurationMs(SpeedBalanced, math.Inf(1)) != 0 {
		t.Fatal("non-finite distance should yield 0")
	}
}

func TestCursorMoveDesktopTrajectoryAndPhases(t *testing.T) {
	ctl := NewCursorController(CursorConfig{})
	initial := ctl.State()
	if initial.State != CursorIdle || initial.Visible || initial.Position != (Point{}) || !initial.Settled {
		t.Fatalf("initial snapshot = %+v", initial)
	}
	if err := ctl.Wait(context.Background()); err != nil {
		t.Fatalf("initial wait: %v", err)
	}

	ack, err := ctl.Move(CursorMoveRequest{X: 1000, Y: 0, DurationMs: 1000}, nil)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if !ack.Accepted || ack.MoveID != 1 || ack.State != CursorMoving || ack.Target != (Point{X: 1000, Y: 0}) ||
		ack.DurationMs != 1000 || ack.SpeedPreset != SpeedBalanced || ack.AwaitSettled {
		t.Fatalf("move ack = %+v", ack)
	}

	snap := ctl.State()
	if snap.State != CursorMoving || !snap.Visible || snap.Position != (Point{}) || snap.Progress != 0 || snap.Settled {
		t.Fatalf("t=0 snapshot = %+v", snap)
	}

	snap = ctl.Advance(100 * time.Millisecond)
	wantX := 1000 * SpringProgress(0.1)
	if snap.State != CursorMoving || !approx(snap.Position.X, wantX) || snap.Position.Y != 0 || !approx(snap.Progress, SpringProgress(0.1)) {
		t.Fatalf("t=100ms snapshot = %+v, want x=%.6f", snap, wantX)
	}

	// Advance to 80% of duration: settling phase begins at or after 80%.
	snap = ctl.Advance(700 * time.Millisecond)
	if snap.State != CursorSettling {
		t.Fatalf("t=800ms state = %s, want settling", snap.State)
	}
	if !approx(snap.Position.X, 1000*SpringProgress(0.8)) {
		t.Fatalf("t=800ms position = %+v", snap.Position)
	}
	snap = ctl.Advance(100 * time.Millisecond)
	if snap.State != CursorSettling {
		t.Fatalf("t=900ms state = %s, want settling", snap.State)
	}
	snap = ctl.Advance(100 * time.Millisecond)
	if snap.State != CursorIdle || !snap.Settled || !snap.Visible || snap.Position != (Point{X: 1000, Y: 0}) || snap.Progress != 1 {
		t.Fatalf("t=1000ms snapshot = %+v", snap)
	}
	if err := ctl.Wait(context.Background()); err != nil {
		t.Fatalf("wait after settle: %v", err)
	}
	if err := ctl.AwaitSettled(context.Background()); err != nil {
		t.Fatalf("await alias after settle: %v", err)
	}

	// Zero-distance move settles immediately.
	ack, err = ctl.Move(CursorMoveRequest{X: 1000, Y: 0}, nil)
	if err != nil {
		t.Fatalf("zero move: %v", err)
	}
	if ack.State != CursorIdle || ack.DurationMs != 0 || ack.MoveID != 2 {
		t.Fatalf("zero move ack = %+v", ack)
	}
	snap = ctl.State()
	if snap.State != CursorIdle || !snap.Visible || snap.Position != (Point{X: 1000, Y: 0}) || snap.Progress != 1 {
		t.Fatalf("zero move snapshot = %+v", snap)
	}

	// Monotonic trajectory sampling and exact endpoints.
	ctl2 := NewCursorController(CursorConfig{})
	ack, err = ctl2.Move(CursorMoveRequest{X: 300, Y: 400, DurationMs: 500}, nil)
	if err != nil || ack.State != CursorMoving {
		t.Fatalf("move 2: %+v, %v", ack, err)
	}
	prev := Point{}
	for i := 1; i <= 20; i++ {
		s := ctl2.Advance(25 * time.Millisecond)
		if s.Position.X < prev.X-1e-9 || s.Position.Y < prev.Y-1e-9 {
			t.Fatalf("trajectory not monotonic at step %d: %+v -> %+v", i, prev, s.Position)
		}
		if s.Position.X < 0 || s.Position.X > 300 || s.Position.Y < 0 || s.Position.Y > 400 {
			t.Fatalf("trajectory out of segment bounds at step %d: %+v", i, s.Position)
		}
		if i < 20 && s.State == CursorIdle {
			t.Fatalf("settled early at step %d", i)
		}
		prev = s.Position
	}
	if prev != (Point{X: 300, Y: 400}) {
		t.Fatalf("final position = %+v, want (300,400)", prev)
	}
	if snap := ctl2.State(); snap.State != CursorIdle || snap.Position != (Point{X: 300, Y: 400}) {
		t.Fatalf("final snapshot = %+v", snap)
	}

	// Preset-driven duration: default balanced, 960 px -> 1000 ms.
	ctl3 := NewCursorController(CursorConfig{})
	ack, err = ctl3.Move(CursorMoveRequest{X: 960, Y: 0}, nil)
	if err != nil || ack.DurationMs != 1000 || ack.SpeedPreset != SpeedBalanced {
		t.Fatalf("preset move ack = %+v, %v", ack, err)
	}
	// Fast preset is faster than deliberate for the same distance.
	ctl4 := NewCursorController(CursorConfig{})
	ackDeliberate, err := ctl4.Move(CursorMoveRequest{X: 960, Y: 0, SpeedPreset: SpeedDeliberate}, nil)
	if err != nil {
		t.Fatalf("deliberate move: %v", err)
	}
	ackFast, err := ctl4.Move(CursorMoveRequest{X: 960, Y: 0, SpeedPreset: SpeedFast}, nil)
	if err != nil {
		t.Fatalf("fast move: %v", err)
	}
	if !(ackDeliberate.DurationMs > ackFast.DurationMs) || ackFast.DurationMs != 436 {
		t.Fatalf("preset durations deliberate=%v fast=%v", ackDeliberate.DurationMs, ackFast.DurationMs)
	}
}

func TestResolveCursorTargetMetricConversionAndBounds(t *testing.T) {
	reg := NewWindowRegistry()
	win := WindowGeometry{WindowID: 9, X: 200, Y: 100, Width: 800, Height: 600}
	reg.Update(win)

	got, err := ResolveCursorTarget(CursorMoveRequest{Space: SpaceDesktop, X: -10, Y: 5}, reg)
	if err != nil || got != (Point{X: -10, Y: 5}) {
		t.Fatalf("desktop target = %+v, %v", got, err)
	}
	got, err = ResolveCursorTarget(CursorMoveRequest{X: 3, Y: 4}, nil)
	if err != nil || got != (Point{X: 3, Y: 4}) {
		t.Fatalf("default desktop target = %+v, %v", got, err)
	}
	got, err = ResolveCursorTarget(CursorMoveRequest{Space: SpaceWindow, WindowID: 9, X: 10.5, Y: 20.25}, reg)
	if err != nil || !approxPoint(got, Point{X: 210.5, Y: 120.25}) {
		t.Fatalf("window target = %+v, %v", got, err)
	}
	got, err = ResolveCursorTarget(CursorMoveRequest{Space: SpaceWindow, WindowID: 9, X: -50, Y: 700}, reg)
	if err != nil || !approxPoint(got, Point{X: 200, Y: 700}) {
		t.Fatalf("clamped window target = %+v, %v", got, err)
	}

	if _, err := ResolveCursorTarget(CursorMoveRequest{Space: SpaceWindow, WindowID: 9, X: 1, Y: 1}, nil); !HasCode(err, CodeAnchorLost) {
		t.Fatalf("nil lookup err = %v", err)
	}
	if _, err := ResolveCursorTarget(CursorMoveRequest{Space: SpaceWindow, WindowID: 99, X: 1, Y: 1}, reg); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostClosed) {
		t.Fatalf("missing window err = %v", err)
	}
	minimized := win
	minimized.State = WindowMinimized
	reg.Update(minimized)
	if _, err := ResolveCursorTarget(CursorMoveRequest{Space: SpaceWindow, WindowID: 9, X: 1, Y: 1}, reg); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostMinimized) {
		t.Fatalf("minimized window err = %v", err)
	}
	reg.Update(win)

	if _, err := ResolveCursorTarget(CursorMoveRequest{Space: SpaceWindow, X: 1, Y: 1}, reg); !HasCode(err, CodeInvalidCursor) {
		t.Fatalf("missing windowId err = %v", err)
	}
	if _, err := ResolveCursorTarget(CursorMoveRequest{Space: "screen", X: 1, Y: 1}, reg); !HasCode(err, CodeInvalidCursor) {
		t.Fatalf("bad space err = %v", err)
	}
	if _, err := ResolveCursorTarget(CursorMoveRequest{X: math.NaN(), Y: 1}, reg); !HasCode(err, CodeInvalidCursor) {
		t.Fatalf("NaN target err = %v", err)
	}

	// Move to a window target resolves once and lands on the desktop point.
	ctl := NewCursorController(CursorConfig{})
	ack, err := ctl.Move(CursorMoveRequest{Space: SpaceWindow, WindowID: 9, X: 10, Y: 20, DurationMs: 100}, reg)
	if err != nil || ack.Target != (Point{X: 210, Y: 120}) {
		t.Fatalf("window move ack = %+v, %v", ack, err)
	}
	snap := ctl.Advance(100 * time.Millisecond)
	if snap.State != CursorIdle || snap.Position != (Point{X: 210, Y: 120}) {
		t.Fatalf("window move end = %+v", snap)
	}

	// Request bounds clamp the target and every sampled position.
	bounds := Rect{X: 0, Y: 0, Width: 100, Height: 100}
	ack, err = ctl.Move(CursorMoveRequest{X: 500, Y: 50, DurationMs: 100, Bounds: &bounds}, nil)
	if err != nil {
		t.Fatalf("bounded move: %v", err)
	}
	if ack.Target != (Point{X: 100, Y: 50}) {
		t.Fatalf("bounded target = %+v", ack.Target)
	}
	for i := 0; i < 10; i++ {
		s := ctl.Advance(10 * time.Millisecond)
		if !bounds.Contains(s.Position) {
			t.Fatalf("sample %d outside bounds: %+v", i, s.Position)
		}
	}
	if s := ctl.State(); s.State != CursorIdle || bounds.ClampPoint(s.Position) != s.Position || s.Position != (Point{X: 100, Y: 50}) {
		t.Fatalf("bounded end = %+v", s)
	}

	// Config DesktopBounds constrains moves when the request has none.
	wide := Rect{X: -100, Y: -100, Width: 1000, Height: 1000}
	ctl2 := NewCursorController(CursorConfig{DesktopBounds: &wide})
	ack, err = ctl2.Move(CursorMoveRequest{X: 5000, Y: 5000, DurationMs: 100}, nil)
	if err != nil || ack.Target != (Point{X: 900, Y: 900}) {
		t.Fatalf("desktop bounds target = %+v, %v", ack, err)
	}
	snap = ctl2.Advance(100 * time.Millisecond)
	if snap.State != CursorIdle || snap.Position != (Point{X: 900, Y: 900}) {
		t.Fatalf("desktop bounds end = %+v", snap)
	}
	// Request bounds override the configured desktop bounds.
	tight := Rect{X: 0, Y: 0, Width: 10, Height: 10}
	ack, err = ctl2.Move(CursorMoveRequest{X: 500, Y: 500, Bounds: &tight}, nil)
	if err != nil || ack.Target != (Point{X: 10, Y: 10}) {
		t.Fatalf("request bounds override = %+v, %v", ack, err)
	}
}

func TestCursorValidation(t *testing.T) {
	ctl := NewCursorController(CursorConfig{})
	bad := []CursorMoveRequest{
		{X: 1, Y: 1, SpeedPreset: "warp"},
		{X: 1, Y: 1, DurationMs: -1},
		{X: 1, Y: 1, DurationMs: 0.5},
		{X: 1, Y: 1, DurationMs: maxCursorDurationMs + 1},
		{X: 1, Y: 1, DurationMs: math.NaN()},
		{X: math.Inf(1), Y: 1},
		{Space: "world", X: 1, Y: 1},
		{X: 1, Y: 1, Bounds: &Rect{X: 0, Y: 0, Width: -1, Height: 10}},
		{X: 1, Y: 1, Bounds: &Rect{X: math.NaN(), Y: 0, Width: 10, Height: 10}},
	}
	for i, req := range bad {
		if _, err := ctl.Move(req, nil); !HasCode(err, CodeInvalidCursor) {
			t.Errorf("bad request %d (%+v): err = %v, want invalid_cursor", i, req, err)
		}
	}
	snap := ctl.State()
	if snap.State != CursorIdle || snap.Visible || snap.MoveID != 0 || snap.Position != (Point{}) {
		t.Fatalf("cursor mutated by invalid moves: %+v", snap)
	}
}

func TestCursorStopCancelSupersedeAndWait(t *testing.T) {
	ctl := NewCursorController(CursorConfig{})
	if _, err := ctl.Move(CursorMoveRequest{X: 1000, Y: 0, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move: %v", err)
	}
	before := ctl.Advance(250 * time.Millisecond)
	if before.State != CursorMoving || !before.Visible {
		t.Fatalf("before stop = %+v", before)
	}
	// Stop freezes at the current sampled position and hides immediately.
	stopped := ctl.Stop()
	if stopped.State != CursorIdle || stopped.Visible || stopped.Position != before.Position || stopped.Target != before.Position || !stopped.Settled {
		t.Fatalf("stop snapshot = %+v, before %+v", stopped, before)
	}
	if err := ctl.Wait(context.Background()); err != ErrCursorStopped {
		t.Fatalf("wait after stop = %v, want ErrCursorStopped", err)
	}
	if err := ctl.AwaitSettled(context.Background()); err != ErrCursorStopped {
		t.Fatalf("await after stop = %v, want ErrCursorStopped", err)
	}
	later := ctl.Advance(500 * time.Millisecond)
	if later.Position != stopped.Position || later.Visible || later.State != CursorIdle {
		t.Fatalf("position changed after stop: %+v", later)
	}

	// New move starts from the stopped position; Cancel freezes and reports ErrCursorCancelled.
	if _, err := ctl.Move(CursorMoveRequest{X: 500, Y: 500, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move after stop: %v", err)
	}
	mid := ctl.Advance(100 * time.Millisecond)
	if mid.State == CursorIdle || !mid.Visible {
		t.Fatalf("move after stop not active: %+v", mid)
	}
	cancelled := ctl.Cancel()
	if cancelled.State != CursorIdle || cancelled.Visible || cancelled.Position != mid.Position || cancelled.Target != mid.Position {
		t.Fatalf("cancel snapshot = %+v, mid %+v", cancelled, mid)
	}
	if err := ctl.Wait(context.Background()); err != ErrCursorCancelled {
		t.Fatalf("wait after cancel = %v, want ErrCursorCancelled", err)
	}

	// Pending Wait receives ErrCursorSuperseded when a new Move supersedes.
	if _, err := ctl.Move(CursorMoveRequest{X: 1000, Y: 0, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move A: %v", err)
	}
	firstCh := make(chan error, 1)
	go func() { firstCh <- ctl.Wait(context.Background()) }()
	waitForWaiters(t, ctl, 1)
	if _, err := ctl.Move(CursorMoveRequest{X: 0, Y: 1000, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move B: %v", err)
	}
	select {
	case err := <-firstCh:
		if err != ErrCursorSuperseded {
			t.Fatalf("superseded wait = %v, want ErrCursorSuperseded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for superseded waiter")
	}

	// Pending Wait resolves nil when the move settles via Advance.
	secondCh := make(chan error, 1)
	go func() { secondCh <- ctl.Wait(context.Background()) }()
	waitForWaiters(t, ctl, 1)
	ctl.Advance(1000 * time.Millisecond)
	select {
	case err := <-secondCh:
		if err != nil {
			t.Fatalf("settled wait = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for settled waiter")
	}

	// Pending Wait honors context cancellation promptly.
	if _, err := ctl.Move(CursorMoveRequest{X: 300, Y: 0, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move C: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	thirdCh := make(chan error, 1)
	go func() { thirdCh <- ctl.Wait(ctx) }()
	waitForWaiters(t, ctl, 1)
	cancel()
	select {
	case err := <-thirdCh:
		if err != context.Canceled {
			t.Fatalf("cancelled ctx wait = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for context cancel")
	}
	// Let the move settle so the orphaned waiter channel is drained.
	ctl.Advance(1000 * time.Millisecond)
}

func TestCursorIdleTimeoutHide(t *testing.T) {
	ctl := NewCursorController(CursorConfig{IdleTimeoutMs: 500})
	if _, err := ctl.Move(CursorMoveRequest{X: 100, Y: 0, DurationMs: 400}, nil); err != nil {
		t.Fatalf("move: %v", err)
	}
	snap := ctl.Advance(400 * time.Millisecond)
	if snap.State != CursorIdle || !snap.Visible || snap.Position != (Point{X: 100, Y: 0}) {
		t.Fatalf("settled snapshot = %+v", snap)
	}
	snap = ctl.Advance(400 * time.Millisecond)
	if !snap.Visible {
		t.Fatalf("hidden before idle timeout: %+v", snap)
	}
	snap = ctl.Advance(100 * time.Millisecond)
	if snap.Visible || snap.State != CursorIdle || snap.Position != (Point{X: 100, Y: 0}) {
		t.Fatalf("idle timeout did not hide cursor: %+v", snap)
	}
	snap = ctl.Advance(5 * time.Second)
	if snap.Visible {
		t.Fatalf("cursor became visible while idle: %+v", snap)
	}
	// A new move shows the cursor again.
	if _, err := ctl.Move(CursorMoveRequest{X: 200, Y: 0, DurationMs: 200}, nil); err != nil {
		t.Fatalf("second move: %v", err)
	}
	if snap := ctl.State(); snap.State != CursorMoving || !snap.Visible {
		t.Fatalf("cursor not visible on new move: %+v", snap)
	}

	// Negative timeout disables auto-hide.
	noHide := NewCursorController(CursorConfig{IdleTimeoutMs: -1})
	if _, err := noHide.Move(CursorMoveRequest{X: 10, Y: 0, DurationMs: 100}, nil); err != nil {
		t.Fatalf("no-hide move: %v", err)
	}
	noHide.Advance(100 * time.Millisecond)
	if snap := noHide.Advance(1 * time.Hour); !snap.Visible {
		t.Fatalf("auto-hide disabled but cursor hidden: %+v", snap)
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Duration
}

func (c *testClock) Now() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = d
}

func TestCursorInjectedClockAndProgress(t *testing.T) {
	clk := &testClock{}
	ctl := NewCursorController(CursorConfig{
		Clock:    clk,
		Progress: func(t float64) float64 { return t },
	})
	if _, err := ctl.Move(CursorMoveRequest{X: 1000, Y: 0, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move: %v", err)
	}
	clk.Set(250 * time.Millisecond)
	snap := ctl.State()
	if snap.State != CursorMoving || !approx(snap.Position.X, 250) || !approx(snap.Progress, 0.25) {
		t.Fatalf("t=250ms snapshot = %+v", snap)
	}
	clk.Set(900 * time.Millisecond)
	snap = ctl.State()
	if snap.State != CursorSettling || !approx(snap.Position.X, 900) || !approx(snap.Progress, 0.9) {
		t.Fatalf("t=900ms snapshot = %+v", snap)
	}
	clk.Set(1000 * time.Millisecond)
	snap = ctl.Tick()
	if snap.State != CursorIdle || snap.Position != (Point{X: 1000, Y: 0}) || snap.Progress != 1 {
		t.Fatalf("t=1000ms snapshot = %+v", snap)
	}
	if err := ctl.Wait(context.Background()); err != nil {
		t.Fatalf("wait with injected clock: %v", err)
	}
	// Advance on a non-advanceable clock only synchronizes with its current time.
	clk.Set(1500 * time.Millisecond)
	if snap := ctl.Advance(time.Second); snap.State != CursorIdle || snap.Position != (Point{X: 1000, Y: 0}) {
		t.Fatalf("advance with external clock = %+v", snap)
	}

	// Injected ManualClock is advanced by Advance.
	mc := NewManualClock()
	ctl2 := NewCursorController(CursorConfig{Clock: mc})
	if _, err := ctl2.Move(CursorMoveRequest{X: 100, Y: 0, DurationMs: 200}, nil); err != nil {
		t.Fatalf("manual clock move: %v", err)
	}
	ctl2.Advance(100 * time.Millisecond)
	if mc.Now() != 100*time.Millisecond {
		t.Fatalf("manual clock now = %v, want 100ms", mc.Now())
	}
	snap = ctl2.State()
	if snap.State != CursorMoving || !approx(snap.Position.X, 100*SpringProgress(0.5)) {
		t.Fatalf("manual clock midpoint = %+v", snap)
	}
	snap = ctl2.Advance(100 * time.Millisecond)
	if snap.State != CursorIdle || snap.Position != (Point{X: 100, Y: 0}) {
		t.Fatalf("manual clock end = %+v", snap)
	}
}

func TestCursorTurnEndedAndCleanupSession(t *testing.T) {
	ctl := NewCursorController(CursorConfig{})
	if _, err := ctl.Move(CursorMoveRequest{X: 1000, Y: 0, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move: %v", err)
	}
	before := ctl.Advance(400 * time.Millisecond)
	if before.State != CursorMoving || !before.Visible {
		t.Fatalf("before turn ended = %+v", before)
	}
	turn := ctl.TurnEnded()
	if turn.State != CursorIdle || turn.Visible || turn.Position != before.Position || turn.Target != before.Position {
		t.Fatalf("turn ended snapshot = %+v", turn)
	}
	if err := ctl.Wait(context.Background()); err != ErrCursorStopped {
		t.Fatalf("wait after turn ended = %v, want ErrCursorStopped", err)
	}
	// Session remains usable.
	if _, err := ctl.Move(CursorMoveRequest{X: 200, Y: 0, DurationMs: 200}, nil); err != nil {
		t.Fatalf("move after turn ended: %v", err)
	}
	snap := ctl.Advance(200 * time.Millisecond)
	if snap.State != CursorIdle || !snap.Visible || snap.Position != (Point{X: 200, Y: 0}) {
		t.Fatalf("after turn ended move = %+v", snap)
	}
	if err := ctl.Wait(context.Background()); err != nil {
		t.Fatalf("wait after settled move: %v", err)
	}

	// Session cleanup cancels pending waiters and resets everything.
	if _, err := ctl.Move(CursorMoveRequest{X: 500, Y: 500, DurationMs: 1000}, nil); err != nil {
		t.Fatalf("move before cleanup: %v", err)
	}
	ctl.Advance(100 * time.Millisecond)
	waitCh := make(chan error, 1)
	go func() { waitCh <- ctl.Wait(context.Background()) }()
	waitForWaiters(t, ctl, 1)
	cleanup := ctl.CleanupSession()
	if cleanup.State != CursorIdle || cleanup.Visible || cleanup.Position != (Point{}) ||
		cleanup.Target != (Point{}) || cleanup.Progress != 0 || cleanup.MoveID != 0 || cleanup.DurationMs != 0 {
		t.Fatalf("cleanup snapshot = %+v", cleanup)
	}
	select {
	case err := <-waitCh:
		if err != ErrCursorStopped {
			t.Fatalf("cleanup waiter err = %v, want ErrCursorStopped", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cleanup waiter")
	}
	if err := ctl.Wait(context.Background()); err != nil {
		t.Fatalf("wait after cleanup = %v", err)
	}
	// Event loop is reusable and MoveID restarts from 1.
	ack, err := ctl.Move(CursorMoveRequest{X: 10, Y: 0, DurationMs: 100}, nil)
	if err != nil || ack.MoveID != 1 || ack.State != CursorMoving || ack.Target != (Point{X: 10, Y: 0}) {
		t.Fatalf("move after cleanup = %+v, %v", ack, err)
	}
	snap = ctl.Advance(100 * time.Millisecond)
	if snap.State != CursorIdle || snap.Position != (Point{X: 10, Y: 0}) || !snap.Visible {
		t.Fatalf("state after cleanup move = %+v", snap)
	}
}

func TestCursorConcurrentAccess(t *testing.T) {
	ctl := NewCursorController(CursorConfig{IdleTimeoutMs: 1000})
	if _, err := ctl.Move(CursorMoveRequest{X: 100, Y: 100, DurationMs: 200}, nil); err != nil {
		t.Fatalf("setup move: %v", err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				switch (g + i) % 6 {
				case 0:
					_, _ = ctl.Move(CursorMoveRequest{X: float64((i % 10) * 100), Y: float64(g * 10), DurationMs: 100}, nil)
				case 1:
					ctl.Advance(10 * time.Millisecond)
				case 2:
					_ = ctl.State()
				case 3:
					ctl.Tick()
				case 4:
					if i%3 == 0 {
						ctl.Stop()
					} else {
						ctl.Cancel()
					}
				case 5:
					if i%25 == 0 {
						ctl.TurnEnded()
					} else {
						ctl.Advance(5 * time.Millisecond)
					}
				}
			}
		}(g)
	}
	wg.Wait()
	snap := ctl.State()
	if math.IsNaN(snap.Position.X) || math.IsNaN(snap.Position.Y) || math.IsInf(snap.Position.X, 0) || math.IsInf(snap.Position.Y, 0) {
		t.Fatalf("non-finite cursor position after concurrent use: %+v", snap)
	}
	if snap.State != CursorIdle && snap.State != CursorMoving && snap.State != CursorSettling {
		t.Fatalf("unexpected cursor state: %+v", snap)
	}
	// Controller remains usable after concurrent hammering.
	if _, err := ctl.Move(CursorMoveRequest{X: 50, Y: 50}, nil); err != nil {
		t.Fatalf("move after concurrent use: %v", err)
	}
}
