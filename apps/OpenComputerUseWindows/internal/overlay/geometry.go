package overlay

import (
	"math"
	"sync"
)

// WindowState describes the tracked state of an anchored window.
type WindowState string

const (
	WindowNormal    WindowState = "normal"
	WindowMinimized WindowState = "minimized"
	WindowHidden    WindowState = "hidden"
	WindowCloaked   WindowState = "cloaked"
	WindowClosed    WindowState = "closed"
)

// AnchorLostReason is the machine-readable reason an anchor is no longer
// drawable.
type AnchorLostReason string

const (
	AnchorLostClosed          AnchorLostReason = "closed"
	AnchorLostMinimized       AnchorLostReason = "minimized"
	AnchorLostHidden          AnchorLostReason = "hidden"
	AnchorLostCloaked         AnchorLostReason = "cloaked"
	AnchorLostDesktopSwitch   AnchorLostReason = "desktop_switch"
	AnchorLostInvalidGeometry AnchorLostReason = "invalid_geometry"
)

// WindowGeometry is a tracked window rectangle in desktop physical pixels.
// The zero State value is treated as WindowNormal.
type WindowGeometry struct {
	WindowID int64       `json:"windowId"`
	X        float64     `json:"x"`
	Y        float64     `json:"y"`
	Width    float64     `json:"width"`
	Height   float64     `json:"height"`
	State    WindowState `json:"state,omitempty"`
}

func (g WindowGeometry) state() WindowState {
	if g.State == "" {
		return WindowNormal
	}
	return g.State
}

// Valid reports whether the geometry has a positive window id, finite
// coordinates and positive dimensions.
func (g WindowGeometry) Valid() bool {
	return g.WindowID > 0 && isFinite(g.X) && isFinite(g.Y) && isFinite(g.Width) && isFinite(g.Height) &&
		g.Width > 0 && g.Height > 0
}

// Usable reports whether the window is normally visible with valid geometry.
func (g WindowGeometry) Usable() bool {
	return g.Valid() && g.state() == WindowNormal
}

// Rect returns the window bounds in desktop physical pixels.
func (g WindowGeometry) Rect() Rect {
	return Rect{X: g.X, Y: g.Y, Width: g.Width, Height: g.Height}
}

// LocalRect returns the window bounds in window-relative coordinates.
func (g WindowGeometry) LocalRect() Rect {
	return Rect{X: 0, Y: 0, Width: g.Width, Height: g.Height}
}

// ClampDesktop clamps a desktop point into the window rectangle.
func (g WindowGeometry) ClampDesktop(p Point) Point {
	return g.Rect().ClampPoint(p)
}

// ClampLocal clamps a window-relative point into [0,Width]x[0,Height].
func (g WindowGeometry) ClampLocal(p Point) Point {
	return g.LocalRect().ClampPoint(p)
}

func windowLossReason(g WindowGeometry) AnchorLostReason {
	// Closed is checked before Valid() because Close on an untracked window
	// records WindowClosed with zero dimensions.
	if g.state() == WindowClosed {
		return AnchorLostClosed
	}
	if !g.Valid() {
		return AnchorLostInvalidGeometry
	}
	switch g.state() {
	case WindowNormal:
		return ""
	case WindowMinimized:
		return AnchorLostMinimized
	case WindowHidden:
		return AnchorLostHidden
	case WindowCloaked:
		return AnchorLostCloaked
	default:
		return AnchorLostInvalidGeometry
	}
}

func anchorLostError(windowID int64, reason AnchorLostReason) *Error {
	return &Error{
		Code:     CodeAnchorLost,
		Field:    "anchor",
		Detail:   "anchor window is not drawable",
		WindowID: windowID,
		Reason:   string(reason),
	}
}

// WindowLookup supplies current window geometry. The OverlayService does not
// own window tracking; callers inject a tracker/registry implementation.
type WindowLookup interface {
	Window(windowID int64) (WindowGeometry, bool)
}

// WindowChange describes the result of a tracked window update.
type WindowChange struct {
	WindowID        int64
	Previous        WindowGeometry
	Current         WindowGeometry
	Existed         bool
	GeometryChanged bool
	LostReason      AnchorLostReason
}

// WindowRegistry is a small concurrency-safe in-memory WindowLookup used to
// feed geometry updates and detect anchor loss.
type WindowRegistry struct {
	mu      sync.RWMutex
	windows map[int64]WindowGeometry
}

// NewWindowRegistry creates an empty registry.
func NewWindowRegistry() *WindowRegistry {
	return &WindowRegistry{windows: make(map[int64]WindowGeometry)}
}

// Window implements WindowLookup.
func (r *WindowRegistry) Window(windowID int64) (WindowGeometry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.windows[windowID]
	return g, ok
}

// Update records the latest geometry/state for a window and reports whether
// its rectangle changed and whether it became unusable (anchor lost).
func (r *WindowRegistry) Update(g WindowGeometry) WindowChange {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev, existed := r.windows[g.WindowID]
	change := WindowChange{
		WindowID:   g.WindowID,
		Previous:   prev,
		Current:    g,
		Existed:    existed,
		LostReason: windowLossReason(g),
	}
	if existed {
		change.GeometryChanged = prev.X != g.X || prev.Y != g.Y || prev.Width != g.Width || prev.Height != g.Height
	}
	if r.windows == nil {
		r.windows = make(map[int64]WindowGeometry)
	}
	r.windows[g.WindowID] = g
	return change
}

// Close marks a tracked window closed while retaining its last rectangle for
// diagnostics.
func (r *WindowRegistry) Close(windowID int64) WindowChange {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev, existed := r.windows[windowID]
	g := prev
	g.WindowID = windowID
	g.State = WindowClosed
	if !existed {
		g = WindowGeometry{WindowID: windowID, State: WindowClosed}
	}
	change := WindowChange{
		WindowID:   windowID,
		Previous:   prev,
		Current:    g,
		Existed:    existed,
		LostReason: AnchorLostClosed,
	}
	if r.windows == nil {
		r.windows = make(map[int64]WindowGeometry)
	}
	r.windows[windowID] = g
	return change
}

// Remove forgets a tracked window. Subsequent anchor resolution reports
// overlay/anchor_lost with reason "closed".
func (r *WindowRegistry) Remove(windowID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.windows, windowID)
}

// Snapshot returns a copy of all tracked windows.
func (r *WindowRegistry) Snapshot() map[int64]WindowGeometry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[int64]WindowGeometry, len(r.windows))
	for id, g := range r.windows {
		out[id] = g
	}
	return out
}

// WindowPointToDesktop converts a window-relative physical point to desktop
// physical pixels, clamping the window-relative point into the window bounds.
// The window must be usable, otherwise overlay/anchor_lost is returned.
func WindowPointToDesktop(g WindowGeometry, local Point) (Point, error) {
	if reason := windowLossReason(g); reason != "" {
		return Point{}, anchorLostError(g.WindowID, reason)
	}
	if !isFinite(local.X) || !isFinite(local.Y) {
		return Point{}, newError(CodeInvalidGeometry, "point", "coordinates must be finite")
	}
	clamped := g.ClampLocal(local)
	return Point{X: g.X + clamped.X, Y: g.Y + clamped.Y}, nil
}

// DesktopPointToWindow converts a desktop physical point to window-relative
// physical pixels, clamping the desktop point into the window bounds. The
// window must be usable, otherwise overlay/anchor_lost is returned.
func DesktopPointToWindow(g WindowGeometry, desktop Point) (Point, error) {
	if reason := windowLossReason(g); reason != "" {
		return Point{}, anchorLostError(g.WindowID, reason)
	}
	if !isFinite(desktop.X) || !isFinite(desktop.Y) {
		return Point{}, newError(CodeInvalidGeometry, "point", "coordinates must be finite")
	}
	clamped := g.ClampDesktop(desktop)
	return Point{X: clamped.X - g.X, Y: clamped.Y - g.Y}, nil
}

// AnchorTransform is a resolved anchor: either desktop identity or a window
// anchor with a concrete origin. Document/canvas-local coordinates are
// converted to desktop physical pixels once at the boundary through this
// transform.
type AnchorTransform struct {
	Anchor  Anchor
	Window  WindowGeometry
	Desktop bool
}

// Resolve resolves an anchor against the current window lookup. Window anchors
// whose target is missing, minimized, hidden, cloaked, closed or has invalid
// geometry return overlay/anchor_lost with the windowId and reason attached.
func (a Anchor) Resolve(windows WindowLookup) (AnchorTransform, error) {
	switch a.Kind {
	case AnchorKindDesktop:
		if a.WindowID != 0 || a.OffsetX != 0 || a.OffsetY != 0 {
			return AnchorTransform{}, newError(CodeInvalidDocument, "anchor", "desktop anchor must not carry windowId or offsets")
		}
		return AnchorTransform{Anchor: a, Desktop: true}, nil
	case AnchorKindWindow:
		if a.WindowID <= 0 {
			return AnchorTransform{}, newError(CodeInvalidDocument, "anchor.windowId", "window anchor requires a positive windowId")
		}
		if !isFinite(a.OffsetX) || !isFinite(a.OffsetY) {
			return AnchorTransform{}, newError(CodeInvalidGeometry, "anchor", "anchor offsets must be finite")
		}
		if windows == nil {
			return AnchorTransform{}, anchorLostError(a.WindowID, AnchorLostClosed)
		}
		g, ok := windows.Window(a.WindowID)
		if !ok {
			return AnchorTransform{}, anchorLostError(a.WindowID, AnchorLostClosed)
		}
		if reason := windowLossReason(g); reason != "" {
			return AnchorTransform{}, anchorLostError(a.WindowID, reason)
		}
		return AnchorTransform{Anchor: a, Window: g}, nil
	default:
		return AnchorTransform{}, newError(CodeInvalidDocument, "anchor.kind", "anchor kind must be desktop or window")
	}
}

func (t AnchorTransform) canvasOrigin() Point {
	return Point{X: t.Window.X + t.Anchor.OffsetX, Y: t.Window.Y + t.Anchor.OffsetY}
}

// LocalToDesktop converts a canvas-local point to desktop physical pixels.
// Window anchors translate by window origin plus anchor offset; desktop
// anchors are the identity.
func (t AnchorTransform) LocalToDesktop(p Point) Point {
	if t.Anchor.Kind != AnchorKindWindow {
		return p
	}
	origin := t.canvasOrigin()
	return Point{X: origin.X + p.X, Y: origin.Y + p.Y}
}

// DesktopToLocal converts a desktop point to canvas-local coordinates. For
// window anchors the desktop point is first clamped into the tracked window
// bounds, so the result never points outside the visible window.
func (t AnchorTransform) DesktopToLocal(p Point) Point {
	if t.Anchor.Kind != AnchorKindWindow {
		return p
	}
	clamped := t.Window.ClampDesktop(p)
	origin := t.canvasOrigin()
	return Point{X: clamped.X - origin.X, Y: clamped.Y - origin.Y}
}

// LocalBounds returns the drawable canvas-local rectangle implied by the
// anchored window bounds (taking the anchor offset into account). Desktop
// transforms have no window bounds.
func (t AnchorTransform) LocalBounds() (Rect, bool) {
	if t.Anchor.Kind != AnchorKindWindow {
		return Rect{}, false
	}
	return Rect{
		X:      -t.Anchor.OffsetX,
		Y:      -t.Anchor.OffsetY,
		Width:  t.Window.Width,
		Height: t.Window.Height,
	}, true
}

// MapShapeCoordinates returns a deep-copied shape with every geometric point
// transformed by fn. Rect corners are mapped and normalized, segments map both
// endpoints, circles/ellipses map their center (radii are unchanged) and
// points/positions map directly. fn should be a translation/clamp transform as
// used by anchor conversion.
func MapShapeCoordinates(shape Shape, fn func(Point) Point) Shape {
	out := shape.Clone()
	if fn == nil {
		return out
	}
	if out.Rect != nil {
		p1 := fn(Point{X: out.Rect.X, Y: out.Rect.Y})
		p2 := fn(Point{X: out.Rect.X + out.Rect.Width, Y: out.Rect.Y + out.Rect.Height})
		minX, maxX := math.Min(p1.X, p2.X), math.Max(p1.X, p2.X)
		minY, maxY := math.Min(p1.Y, p2.Y), math.Max(p1.Y, p2.Y)
		out.Rect = &Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
	}
	if out.Line != nil {
		p1 := fn(Point{X: out.Line.X1, Y: out.Line.Y1})
		p2 := fn(Point{X: out.Line.X2, Y: out.Line.Y2})
		out.Line = &Segment{X1: p1.X, Y1: p1.Y, X2: p2.X, Y2: p2.Y}
	}
	if out.Circle != nil {
		p := fn(Point{X: out.Circle.X, Y: out.Circle.Y})
		out.Circle = &Circle{X: p.X, Y: p.Y, R: out.Circle.R}
	}
	if out.Ellipse != nil {
		p := fn(Point{X: out.Ellipse.X, Y: out.Ellipse.Y})
		out.Ellipse = &Ellipse{X: p.X, Y: p.Y, RX: out.Ellipse.RX, RY: out.Ellipse.RY}
	}
	if out.Position != nil {
		p := fn(*out.Position)
		out.Position = &p
	}
	if out.Leader != nil {
		p1 := fn(Point{X: out.Leader.X1, Y: out.Leader.Y1})
		p2 := fn(Point{X: out.Leader.X2, Y: out.Leader.Y2})
		out.Leader = &Segment{X1: p1.X, Y1: p1.Y, X2: p2.X, Y2: p2.Y}
	}
	if out.Points != nil {
		points := make([]Point, len(out.Points))
		for i, p := range out.Points {
			points[i] = fn(p)
		}
		out.Points = points
	}
	return out
}

// ShapeToDesktop transforms a canvas-local shape into desktop space.
func (t AnchorTransform) ShapeToDesktop(shape Shape) Shape {
	return MapShapeCoordinates(shape, t.LocalToDesktop)
}

// ShapeFromDesktop transforms a desktop-space shape into canvas-local space,
// clamping desktop coordinates into the anchored window bounds.
func (t AnchorTransform) ShapeFromDesktop(shape Shape) Shape {
	return MapShapeCoordinates(shape, t.DesktopToLocal)
}
