package overlay

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// SpeedPreset selects the default cursor travel speed when durationMs is not
// supplied.
type SpeedPreset string

const (
	SpeedDeliberate SpeedPreset = "deliberate"
	SpeedBalanced   SpeedPreset = "balanced"
	SpeedFast       SpeedPreset = "fast"
)

// CursorState is the animation state of the agent cursor.
type CursorState string

const (
	CursorIdle     CursorState = "idle"
	CursorMoving   CursorState = "moving"
	CursorSettling CursorState = "settling"
)

// Cursor motion termination errors surfaced by Wait/AwaitSettled.
var (
	ErrCursorStopped    = errors.New("overlay: cursor stopped before settling")
	ErrCursorCancelled  = errors.New("overlay: cursor move cancelled")
	ErrCursorSuperseded = errors.New("overlay: cursor move superseded")
)

const (
	maxCursorDurationMs = 60000.0
	maxCursorCoordinate = 1e7
	cursorEpsilon       = 1e-9
	defaultSettleFrac   = 0.8
)

// Clock supplies the cursor controller's time base. Tests inject a ManualClock
// (or their own clock) instead of sleeping or polling wall time.
type Clock interface {
	Now() time.Duration
}

// ManualClock is a deterministic logical clock advanced explicitly.
type ManualClock struct {
	mu  sync.Mutex
	now time.Duration
}

// NewManualClock creates a logical clock starting at zero.
func NewManualClock() *ManualClock {
	return &ManualClock{}
}

// Now returns the current logical time.
func (c *ManualClock) Now() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward by d and returns the new time.
func (c *ManualClock) Advance(d time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.now += d
	}
	return c.now
}

// Set moves the clock to d (clamped to non-negative).
func (c *ManualClock) Set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d < 0 {
		d = 0
	}
	c.now = d
}

var _ Clock = (*ManualClock)(nil)

// CursorConfig configures the deterministic cursor controller. Zero values
// select defaults: idle timeout 3000 ms, balanced preset, SpringProgress
// easing, settle phase at 80% of the trajectory.
//
// IdleTimeoutMs: 0 uses the default; a negative value disables auto-hide.
// Clock: nil creates an internal ManualClock driven by Advance.
// Progress: nil uses SpringProgress.
type CursorConfig struct {
	IdleTimeoutMs  float64
	DefaultPreset  SpeedPreset
	Clock          Clock
	Progress       func(float64) float64
	DesktopBounds  *Rect
	SettleFraction float64
}

// CursorMoveRequest is a high-level cursor.move request. Space defaults to
// desktop. Window-space targets are resolved once at the boundary using
// windows and clamped into the window bounds. Bounds, when set, constrains the
// trajectory in desktop space (request bounds override DesktopBounds).
type CursorMoveRequest struct {
	Space        CoordinateSpace `json:"space,omitempty"`
	X            float64         `json:"x"`
	Y            float64         `json:"y"`
	WindowID     int64           `json:"windowId,omitempty"`
	DurationMs   float64         `json:"durationMs,omitempty"`
	SpeedPreset  SpeedPreset     `json:"speedPreset,omitempty"`
	AwaitSettled bool            `json:"awaitSettled,omitempty"`
	Bounds       *Rect           `json:"bounds,omitempty"`
}

// CursorMoveAck is returned immediately by Move; it never blocks on the
// animation. Callers that set AwaitSettled wait via Wait/AwaitSettled.
type CursorMoveAck struct {
	Accepted     bool        `json:"accepted"`
	MoveID       uint64      `json:"moveId"`
	State        CursorState `json:"state"`
	Target       Point       `json:"target"` // desktop physical pixels
	DurationMs   float64     `json:"durationMs"`
	SpeedPreset  SpeedPreset `json:"speedPreset,omitempty"`
	AwaitSettled bool        `json:"awaitSettled,omitempty"`
}

// CursorSnapshot is the externally observable cursor state. Position and
// Target are always desktop physical pixels.
type CursorSnapshot struct {
	State      CursorState `json:"state"`
	Position   Point       `json:"position"`
	Target     Point       `json:"target"`
	Progress   float64     `json:"progress"`
	Visible    bool        `json:"visible"`
	MoveID     uint64      `json:"moveId"`
	DurationMs float64     `json:"durationMs"`
	Settled    bool        `json:"settled"`
}

type presetSpec struct {
	speedPxPerSec float64
	minMs         float64
	maxMs         float64
}

var speedPresetSpecs = map[SpeedPreset]presetSpec{
	SpeedDeliberate: {speedPxPerSec: 480, minMs: 350, maxMs: 2000},
	SpeedBalanced:   {speedPxPerSec: 960, minMs: 200, maxMs: 1200},
	SpeedFast:       {speedPxPerSec: 2200, minMs: 100, maxMs: 700},
}

func validPreset(p SpeedPreset) bool {
	_, ok := speedPresetSpecs[p]
	return ok
}

// PresetDurationMs computes the deterministic travel duration for a preset
// and desktop distance in physical pixels. Unknown presets return 0.
func PresetDurationMs(preset SpeedPreset, distancePx float64) float64 {
	spec, ok := speedPresetSpecs[preset]
	if !ok {
		return 0
	}
	if math.IsNaN(distancePx) || math.IsInf(distancePx, 0) {
		return 0
	}
	if distancePx < 0 {
		distancePx = -distancePx
	}
	ms := distancePx / spec.speedPxPerSec * 1000
	if ms < spec.minMs {
		ms = spec.minMs
	}
	if ms > spec.maxMs {
		ms = spec.maxMs
	}
	return math.Round(ms)
}

const springDamping = 8.0

// SpringProgress maps normalized move time t in [0,1] to eased progress in
// [0,1] using a normalized critically damped spring step response. It is
// deterministic, strictly increasing on (0,1], has exact endpoints
// SpringProgress(0)==0 and SpringProgress(1)==1 and never overshoots.
func SpringProgress(t float64) float64 {
	if math.IsNaN(t) || t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	raw := func(x float64) float64 {
		return 1 - (1+springDamping*x)*math.Exp(-springDamping*x)
	}
	return raw(t) / raw(1)
}

func clamp01(v float64) float64 {
	if !isFinite(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func validateCursorBounds(r *Rect) *Error {
	if r == nil {
		return nil
	}
	if !isFinite(r.X) || !isFinite(r.Y) || !isFinite(r.Width) || !isFinite(r.Height) {
		return newError(CodeInvalidCursor, "bounds", "bounds must be finite")
	}
	if r.Width < 0 || r.Height < 0 {
		return newError(CodeInvalidCursor, "bounds", "bounds width and height must be non-negative")
	}
	if math.Abs(r.X) > maxCursorCoordinate || math.Abs(r.Y) > maxCursorCoordinate ||
		r.Width > maxCursorCoordinate*2 || r.Height > maxCursorCoordinate*2 {
		return newError(CodeInvalidCursor, "bounds", "bounds exceed coordinate limits")
	}
	return nil
}

// ResolveCursorTarget validates a cursor move request and resolves its target
// to desktop physical pixels once at the boundary.
func ResolveCursorTarget(req CursorMoveRequest, windows WindowLookup) (Point, error) {
	if !isFinite(req.X) || !isFinite(req.Y) {
		return Point{}, newError(CodeInvalidCursor, "x,y", "target coordinates must be finite")
	}
	if math.Abs(req.X) > maxCursorCoordinate || math.Abs(req.Y) > maxCursorCoordinate {
		return Point{}, newError(CodeInvalidCursor, "x,y", "target coordinates exceed limits")
	}
	space := req.Space
	if space == "" {
		space = SpaceDesktop
	}
	switch space {
	case SpaceDesktop:
		return Point{X: req.X, Y: req.Y}, nil
	case SpaceWindow:
		if req.WindowID <= 0 {
			return Point{}, newError(CodeInvalidCursor, "windowId", "window-space target requires a positive windowId")
		}
		if windows == nil {
			return Point{}, anchorLostError(req.WindowID, AnchorLostClosed)
		}
		g, ok := windows.Window(req.WindowID)
		if !ok {
			return Point{}, anchorLostError(req.WindowID, AnchorLostClosed)
		}
		if reason := windowLossReason(g); reason != "" {
			return Point{}, anchorLostError(req.WindowID, reason)
		}
		return WindowPointToDesktop(g, Point{X: req.X, Y: req.Y})
	default:
		return Point{}, newError(CodeInvalidCursor, "space", "space must be desktop or window")
	}
}

// CursorController is a pure, deterministic, concurrency-safe cursor motion
// model. It never touches the OS cursor or calls a helper.
type CursorController struct {
	mu sync.Mutex

	clock          Clock
	idleTimeout    time.Duration
	defaultPreset  SpeedPreset
	progressFn     func(float64) float64
	desktopBounds  *Rect
	settleFraction float64

	position   Point
	start      Point
	target     Point
	bounds     *Rect
	state      CursorState
	visible    bool
	progress   float64
	duration   time.Duration
	durationMs float64
	startAt    time.Duration
	idleSince  time.Duration
	hasIdle    bool
	active     bool
	moveID     uint64
	settleErr  error
	waiters    []chan error
}

// NewCursorController creates a controller using cfg defaults where fields are
// zero-valued.
func NewCursorController(cfg CursorConfig) *CursorController {
	idle := cfg.IdleTimeoutMs
	var idleDur time.Duration
	switch {
	case math.IsNaN(idle) || idle == 0:
		idleDur = 3000 * time.Millisecond
	case idle < 0:
		idleDur = 0
	default:
		idleDur = time.Duration(math.Round(idle * float64(time.Millisecond)))
	}
	preset := cfg.DefaultPreset
	if preset == "" {
		preset = SpeedBalanced
	}
	clock := cfg.Clock
	if clock == nil {
		clock = NewManualClock()
	}
	progress := cfg.Progress
	if progress == nil {
		progress = SpringProgress
	}
	sf := cfg.SettleFraction
	if !isFinite(sf) || sf <= 0 || sf >= 1 {
		sf = defaultSettleFrac
	}
	var bounds *Rect
	if cfg.DesktopBounds != nil {
		b := *cfg.DesktopBounds
		bounds = &b
	}
	return &CursorController{
		clock:          clock,
		idleTimeout:    idleDur,
		defaultPreset:  preset,
		progressFn:     progress,
		desktopBounds:  bounds,
		settleFraction: sf,
		state:          CursorIdle,
	}
}

// Move accepts a cursor move immediately without blocking on the animation.
// A new move supersedes any active trajectory, starting from the current
// sampled position; pending waiters of the superseded move receive
// ErrCursorSuperseded. Zero-distance targets settle immediately.
func (c *CursorController) Move(req CursorMoveRequest, windows WindowLookup) (CursorMoveAck, error) {
	target, err := ResolveCursorTarget(req, windows)
	if err != nil {
		return CursorMoveAck{}, err
	}
	preset := req.SpeedPreset
	if preset == "" {
		preset = c.defaultPreset
	}
	if !validPreset(preset) {
		return CursorMoveAck{}, newError(CodeInvalidCursor, "speedPreset", "speed preset must be deliberate, balanced or fast")
	}
	if req.DurationMs != 0 {
		if !isFinite(req.DurationMs) || req.DurationMs < 1 || req.DurationMs > maxCursorDurationMs {
			return CursorMoveAck{}, newErrorf(CodeInvalidCursor, "durationMs", "durationMs must be within [1, %g]", maxCursorDurationMs)
		}
	}
	bounds := req.Bounds
	if bounds == nil {
		bounds = c.desktopBounds
	}
	if verr := validateCursorBounds(bounds); verr != nil {
		return CursorMoveAck{}, verr
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.clock.Now()
	c.syncLocked(now)
	if c.active {
		c.resolveWaitersLocked(ErrCursorSuperseded)
		c.active = false
	}

	start := c.position
	var bcopy *Rect
	if bounds != nil {
		b := *bounds
		bcopy = &b
		start = bcopy.ClampPoint(start)
		target = bcopy.ClampPoint(target)
	}
	c.position = start
	c.start = start
	c.target = target
	c.bounds = bcopy
	c.visible = true
	c.moveID++
	moveID := c.moveID
	c.settleErr = nil

	distance := math.Hypot(target.X-start.X, target.Y-start.Y)
	durationMs := req.DurationMs
	if distance <= cursorEpsilon {
		durationMs = 0
	} else if durationMs == 0 {
		durationMs = PresetDurationMs(preset, distance)
	}
	if durationMs > 0 {
		durationMs = math.Round(durationMs)
	}

	if durationMs <= 0 || distance <= cursorEpsilon {
		c.position = target
		c.progress = 1
		c.duration = 0
		c.durationMs = 0
		c.startAt = now
		c.state = CursorIdle
		c.active = false
		c.visible = true
		c.idleSince = now
		c.hasIdle = true
		c.settleErr = nil
		return CursorMoveAck{
			Accepted:     true,
			MoveID:       moveID,
			State:        CursorIdle,
			Target:       target,
			DurationMs:   0,
			SpeedPreset:  preset,
			AwaitSettled: req.AwaitSettled,
		}, nil
	}

	c.duration = time.Duration(durationMs * float64(time.Millisecond))
	c.durationMs = durationMs
	c.startAt = now
	c.state = CursorMoving
	c.active = true
	c.progress = 0
	c.hasIdle = false
	return CursorMoveAck{
		Accepted:     true,
		MoveID:       moveID,
		State:        CursorMoving,
		Target:       target,
		DurationMs:   durationMs,
		SpeedPreset:  preset,
		AwaitSettled: req.AwaitSettled,
	}, nil
}

func (c *CursorController) resolveWaitersLocked(err error) {
	if len(c.waiters) == 0 {
		return
	}
	for _, ch := range c.waiters {
		ch <- err
		close(ch)
	}
	c.waiters = nil
}

func (c *CursorController) snapshotLocked() CursorSnapshot {
	return CursorSnapshot{
		State:      c.state,
		Position:   c.position,
		Target:     c.target,
		Progress:   c.progress,
		Visible:    c.visible,
		MoveID:     c.moveID,
		DurationMs: c.durationMs,
		Settled:    c.state == CursorIdle && !c.active,
	}
}

func (c *CursorController) syncLocked(now time.Duration) CursorSnapshot {
	if c.active {
		elapsed := now - c.startAt
		if elapsed < 0 {
			elapsed = 0
		}
		if elapsed >= c.duration {
			c.position = c.target
			c.progress = 1
			c.state = CursorIdle
			c.active = false
			c.visible = true
			c.settleErr = nil
			c.idleSince = now
			c.hasIdle = true
			c.resolveWaitersLocked(nil)
		} else {
			t := float64(elapsed) / float64(c.duration)
			t = clamp01(t)
			eased := c.progressFn(t)
			if !isFinite(eased) {
				eased = t
			}
			p := Point{
				X: c.start.X + (c.target.X-c.start.X)*eased,
				Y: c.start.Y + (c.target.Y-c.start.Y)*eased,
			}
			if c.bounds != nil {
				p = c.bounds.ClampPoint(p)
			}
			c.position = p
			c.progress = clamp01(eased)
			if t < c.settleFraction {
				c.state = CursorMoving
			} else {
				c.state = CursorSettling
			}
		}
	} else {
		c.state = CursorIdle
		if c.visible && c.hasIdle && c.idleTimeout > 0 && now-c.idleSince >= c.idleTimeout {
			c.visible = false
			c.hasIdle = false
		}
	}
	return c.snapshotLocked()
}

// Advance advances the controller's logical clock by dt when the configured
// clock supports explicit advancement (ManualClock does), then synchronizes
// and returns the cursor snapshot.
func (c *CursorController) Advance(dt time.Duration) CursorSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if dt > 0 {
		if adv, ok := c.clock.(interface {
			Advance(time.Duration) time.Duration
		}); ok {
			adv.Advance(dt)
		}
	}
	return c.syncLocked(c.clock.Now())
}

// Tick synchronizes the controller with its injected clock without advancing
// it manually, and returns the snapshot.
func (c *CursorController) Tick() CursorSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.syncLocked(c.clock.Now())
}

// State returns the current cursor snapshot after synchronizing with the
// injected clock. It is safe to poll for settled state.
func (c *CursorController) State() CursorSnapshot {
	return c.Tick()
}

func (c *CursorController) stopLocked(now time.Duration, reason error, hide bool) CursorSnapshot {
	c.syncLocked(now)
	if c.active {
		c.active = false
		c.state = CursorIdle
		c.target = c.position
		if hide {
			c.visible = false
		}
		c.hasIdle = false
		c.settleErr = reason
		c.resolveWaitersLocked(reason)
	} else if hide {
		c.visible = false
		c.hasIdle = false
	}
	return c.snapshotLocked()
}

// Stop freezes the cursor at its current sampled position, hides it, marks it
// idle and unblocks pending waiters with ErrCursorStopped. It never waits for
// the remaining trajectory.
func (c *CursorController) Stop() CursorSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopLocked(c.clock.Now(), ErrCursorStopped, true)
}

// Cancel freezes the cursor at its current sampled position, hides it, marks
// it idle and unblocks pending waiters with ErrCursorCancelled. It never waits
// for the remaining trajectory.
func (c *CursorController) Cancel() CursorSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopLocked(c.clock.Now(), ErrCursorCancelled, true)
}

// TurnEnded implements notifications/turn-ended cleanup for the cursor:
// animation stops at the current position, the cursor hides and pending
// awaitSettled waiters receive ErrCursorStopped. The session remains usable.
func (c *CursorController) TurnEnded() CursorSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopLocked(c.clock.Now(), ErrCursorStopped, true)
}

// CleanupSession cancels any active motion/waiters, resets the cursor to its
// hidden origin state and clears session-scoped trajectory state.
func (c *CursorController) CleanupSession() CursorSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resolveWaitersLocked(ErrCursorStopped)
	c.active = false
	c.state = CursorIdle
	c.position = Point{}
	c.start = Point{}
	c.target = Point{}
	c.progress = 0
	c.duration = 0
	c.durationMs = 0
	c.startAt = 0
	c.bounds = nil
	c.visible = false
	c.hasIdle = false
	c.idleSince = 0
	c.settleErr = nil
	c.moveID = 0
	return c.snapshotLocked()
}

// Wait blocks until the current move settles (returns nil), is stopped,
// cancelled or superseded (returns the corresponding error), or ctx is done.
// When no move is active it returns the outcome of the last move: nil for a
// settled or fresh cursor, or the termination error when the last move was
// stopped/cancelled/superseded.
func (c *CursorController) Wait(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	c.syncLocked(c.clock.Now())
	if !c.active {
		err := c.settleErr
		c.mu.Unlock()
		return err
	}
	ch := make(chan error, 1)
	c.waiters = append(c.waiters, ch)
	c.mu.Unlock()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AwaitSettled is an alias for Wait, matching cursor.move.awaitSettled.
func (c *CursorController) AwaitSettled(ctx context.Context) error {
	return c.Wait(ctx)
}
