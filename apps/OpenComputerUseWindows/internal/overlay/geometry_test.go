package overlay

import (
	"math"
	"testing"
)

func approx(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func approxPoint(a, b Point) bool {
	return approx(a.X, b.X) && approx(a.Y, b.Y)
}

func approxRect(a, b Rect) bool {
	return approx(a.X, b.X) && approx(a.Y, b.Y) && approx(a.Width, b.Width) && approx(a.Height, b.Height)
}

func TestAnchorResolveAndConversion(t *testing.T) {
	reg := NewWindowRegistry()
	win := WindowGeometry{WindowID: 42, X: 100, Y: 50, Width: 800, Height: 600}
	reg.Update(win)

	desktop, err := Anchor{Kind: AnchorKindDesktop}.Resolve(nil)
	if err != nil {
		t.Fatalf("desktop resolve: %v", err)
	}
	if !desktop.Desktop || desktop.LocalToDesktop(Point{X: -20, Y: 30}) != (Point{X: -20, Y: 30}) {
		t.Fatalf("desktop transform not identity: %+v", desktop)
	}
	if _, ok := desktop.LocalBounds(); ok {
		t.Fatal("desktop transform must not report window bounds")
	}

	anchor := Anchor{Kind: AnchorKindWindow, WindowID: 42, OffsetX: 10, OffsetY: 20}
	tr, err := anchor.Resolve(reg)
	if err != nil {
		t.Fatalf("window resolve: %v", err)
	}
	if tr.Desktop {
		t.Fatal("window transform marked desktop")
	}
	// canvas origin = window origin + offset = (110, 70)
	if got := tr.LocalToDesktop(Point{X: 5, Y: 6}); got != (Point{X: 115, Y: 76}) {
		t.Fatalf("LocalToDesktop = %+v, want (115,76)", got)
	}
	if got := tr.DesktopToLocal(Point{X: 115, Y: 76}); got != (Point{X: 5, Y: 6}) {
		t.Fatalf("DesktopToLocal = %+v, want (5,6)", got)
	}
	// Desktop points outside the window clamp into window bounds before
	// converting to local space.
	if got := tr.DesktopToLocal(Point{X: 0, Y: 0}); got != (Point{X: -10, Y: -20}) {
		t.Fatalf("clamped DesktopToLocal = %+v, want (-10,-20)", got)
	}
	if got := tr.DesktopToLocal(Point{X: 5000, Y: 5000}); got != (Point{X: 790, Y: 580}) {
		t.Fatalf("clamped high DesktopToLocal = %+v, want (790,580)", got)
	}
	lb, ok := tr.LocalBounds()
	if !ok {
		t.Fatal("window transform must report local bounds")
	}
	wantBounds := Rect{X: -10, Y: -20, Width: 800, Height: 600}
	if lb != wantBounds {
		t.Fatalf("LocalBounds = %+v, want %+v", lb, wantBounds)
	}
}

func TestResolveAnchorErrors(t *testing.T) {
	reg := NewWindowRegistry()
	reg.Update(WindowGeometry{WindowID: 7, X: 0, Y: 0, Width: 100, Height: 100, State: WindowMinimized})

	cases := []struct {
		name       string
		anchor     Anchor
		lookup     WindowLookup
		wantCode   string
		wantReason AnchorLostReason
		wantWindow int64
	}{
		{"missing lookup", Anchor{Kind: AnchorKindWindow, WindowID: 7}, nil, CodeAnchorLost, AnchorLostClosed, 7},
		{"unknown window", Anchor{Kind: AnchorKindWindow, WindowID: 99}, reg, CodeAnchorLost, AnchorLostClosed, 99},
		{"minimized window", Anchor{Kind: AnchorKindWindow, WindowID: 7}, reg, CodeAnchorLost, AnchorLostMinimized, 7},
		{"invalid anchor kind", Anchor{Kind: "screen"}, reg, CodeInvalidDocument, "", 0},
		{"window anchor no id", Anchor{Kind: AnchorKindWindow}, reg, CodeInvalidDocument, "", 0},
		{"desktop anchor offset", Anchor{Kind: AnchorKindDesktop, OffsetX: 1}, reg, CodeInvalidDocument, "", 0},
		{"non-finite window anchor offset", Anchor{Kind: AnchorKindWindow, WindowID: 7, OffsetY: math.NaN()}, reg, CodeInvalidGeometry, "", 0},
	}
	for _, tc := range cases {
		_, err := tc.anchor.Resolve(tc.lookup)
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		if CodeOf(err) != tc.wantCode {
			t.Errorf("%s: code = %q, want %q (err %v)", tc.name, CodeOf(err), tc.wantCode, err)
		}
		if tc.wantCode == CodeAnchorLost {
			oe, ok := err.(*Error)
			if !ok {
				t.Errorf("%s: not *Error: %T", tc.name, err)
				continue
			}
			if oe.Reason != string(tc.wantReason) || oe.WindowID != tc.wantWindow {
				t.Errorf("%s: windowId=%d reason=%q, want %d/%q", tc.name, oe.WindowID, oe.Reason, tc.wantWindow, tc.wantReason)
			}
		}
	}
}

func TestWindowPointConversionsClamp(t *testing.T) {
	win := WindowGeometry{WindowID: 1, X: 100, Y: 50, Width: 800, Height: 600}

	got, err := WindowPointToDesktop(win, Point{X: 10.5, Y: 20.25})
	if err != nil || !approxPoint(got, Point{X: 110.5, Y: 70.25}) {
		t.Fatalf("WindowPointToDesktop = %+v, %v", got, err)
	}
	got, err = WindowPointToDesktop(win, Point{X: -50, Y: 700})
	if err != nil || !approxPoint(got, Point{X: 100, Y: 650}) {
		t.Fatalf("clamped WindowPointToDesktop = %+v, %v", got, err)
	}
	got, err = DesktopPointToWindow(win, Point{X: 150, Y: 100})
	if err != nil || !approxPoint(got, Point{X: 50, Y: 50}) {
		t.Fatalf("DesktopPointToWindow = %+v, %v", got, err)
	}
	got, err = DesktopPointToWindow(win, Point{X: 0, Y: 0})
	if err != nil || !approxPoint(got, Point{X: 0, Y: 0}) {
		t.Fatalf("clamped low DesktopPointToWindow = %+v, %v", got, err)
	}
	got, err = DesktopPointToWindow(win, Point{X: 2000, Y: 2000})
	if err != nil || !approxPoint(got, Point{X: 800, Y: 600}) {
		t.Fatalf("clamped high DesktopPointToWindow = %+v, %v", got, err)
	}

	if _, err := WindowPointToDesktop(win, Point{X: math.NaN(), Y: 0}); !HasCode(err, CodeInvalidGeometry) {
		t.Fatalf("NaN point err = %v, want invalid_geometry", err)
	}
	if _, err := DesktopPointToWindow(win, Point{X: 0, Y: math.Inf(1)}); !HasCode(err, CodeInvalidGeometry) {
		t.Fatalf("Inf point err = %v, want invalid_geometry", err)
	}

	bad := WindowGeometry{WindowID: 2, X: 0, Y: 0, Width: 0, Height: 10}
	if _, err := WindowPointToDesktop(bad, Point{}); !HasCode(err, CodeAnchorLost) {
		t.Fatalf("invalid geometry err = %v, want anchor_lost", err)
	}
	minimized := win
	minimized.State = WindowMinimized
	if _, err := WindowPointToDesktop(minimized, Point{}); !HasCode(err, CodeAnchorLost) {
		t.Fatalf("minimized geometry err = %v, want anchor_lost", err)
	}
}

func TestWindowRegistryChangesAndAnchorLoss(t *testing.T) {
	reg := NewWindowRegistry()
	base := WindowGeometry{WindowID: 12, X: 100, Y: 50, Width: 800, Height: 600}

	ch := reg.Update(base)
	if ch.Existed || ch.GeometryChanged || ch.LostReason != "" {
		t.Fatalf("initial update change = %+v", ch)
	}
	ch = reg.Update(base)
	if !ch.Existed || ch.GeometryChanged || ch.LostReason != "" {
		t.Fatalf("same update change = %+v", ch)
	}
	if g, ok := reg.Window(12); !ok || g != base {
		t.Fatalf("Window = %+v, %v", g, ok)
	}

	anchor := Anchor{Kind: AnchorKindWindow, WindowID: 12}
	moved := base
	moved.X, moved.Y = 300, 200
	ch = reg.Update(moved)
	if !ch.GeometryChanged || ch.LostReason != "" {
		t.Fatalf("move change = %+v", ch)
	}
	tr, err := anchor.Resolve(reg)
	if err != nil {
		t.Fatalf("resolve after move: %v", err)
	}
	if got := tr.LocalToDesktop(Point{X: 1, Y: 2}); got != (Point{X: 301, Y: 202}) {
		t.Fatalf("shape origin after move = %+v, want (301,202)", got)
	}

	resized := moved
	resized.Width = 400
	ch = reg.Update(resized)
	if !ch.GeometryChanged || ch.LostReason != "" {
		t.Fatalf("resize change = %+v", ch)
	}

	for _, state := range []WindowState{WindowMinimized, WindowHidden, WindowCloaked, WindowClosed} {
		g := resized
		g.State = state
		ch = reg.Update(g)
		if ch.GeometryChanged || ch.LostReason == "" {
			t.Fatalf("state %s change = %+v, want unchanged rect and lost reason", state, ch)
		}
		_, rerr := anchor.Resolve(reg)
		if !HasCode(rerr, CodeAnchorLost) {
			t.Fatalf("state %s resolve err = %v, want anchor_lost", state, rerr)
		}
		oe := rerr.(*Error)
		if oe.WindowID != 12 || oe.Reason != string(state) {
			t.Fatalf("state %s error = %+v", state, oe)
		}
	}

	invalid := base
	invalid.Width = 0
	ch = reg.Update(invalid)
	if ch.LostReason != AnchorLostInvalidGeometry {
		t.Fatalf("invalid geometry lost reason = %q", ch.LostReason)
	}
	if _, err := anchor.Resolve(reg); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostInvalidGeometry) {
		t.Fatalf("invalid geometry resolve err = %v", err)
	}

	reg.Update(base)
	ch = reg.Close(12)
	if ch.LostReason != AnchorLostClosed {
		t.Fatalf("close lost reason = %q", ch.LostReason)
	}
	if _, err := anchor.Resolve(reg); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostClosed) {
		t.Fatalf("closed resolve err = %v", err)
	}

	reg.Remove(12)
	if _, ok := reg.Window(12); ok {
		t.Fatal("window still present after Remove")
	}
	if _, err := anchor.Resolve(reg); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostClosed) {
		t.Fatalf("removed resolve err = %v", err)
	}

	reg.Update(base)
	snap := reg.Snapshot()
	delete(snap, 12)
	if _, ok := reg.Window(12); !ok {
		t.Fatal("Snapshot mutation affected registry")
	}

	// Closing an untracked window records closed state with zero dimensions;
	// anchor resolution must still report reason "closed", not invalid_geometry.
	untracked := reg.Close(77)
	if untracked.Existed || untracked.LostReason != AnchorLostClosed || untracked.Current.State != WindowClosed {
		t.Fatalf("untracked close change = %+v", untracked)
	}
	untrackedAnchor := Anchor{Kind: AnchorKindWindow, WindowID: 77}
	if _, err := untrackedAnchor.Resolve(reg); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostClosed) {
		t.Fatalf("untracked closed resolve err = %v, want reason closed", err)
	}
	if _, err := WindowPointToDesktop(WindowGeometry{WindowID: 77, State: WindowClosed}, Point{}); !HasCode(err, CodeAnchorLost) || err.(*Error).Reason != string(AnchorLostClosed) {
		t.Fatalf("closed zero geometry conversion err = %v, want reason closed", err)
	}
}

func TestMapShapeCoordinatesAndShapeTransform(t *testing.T) {
	reg := NewWindowRegistry()
	reg.Update(WindowGeometry{WindowID: 5, X: 100, Y: 50, Width: 800, Height: 600})
	anchor := Anchor{Kind: AnchorKindWindow, WindowID: 5, OffsetX: 10, OffsetY: 20}
	tr, err := anchor.Resolve(reg)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	shapes := []Shape{
		rectShape("rect"),
		{ID: "line", Type: ShapeLine, Line: &Segment{X1: 0, Y1: 0, X2: 10, Y2: 20}, Style: testStyle()},
		{ID: "arrow", Type: ShapeArrow, Line: &Segment{X1: 5, Y1: 5, X2: 40, Y2: 30}, Style: testStyle()},
		{ID: "circle", Type: ShapeCircle, Circle: &Circle{X: 10, Y: 20, R: 5}, Style: testStyle()},
		{ID: "ellipse", Type: ShapeEllipse, Ellipse: &Ellipse{X: 10, Y: 20, RX: 8, RY: 4}, Style: testStyle()},
		{ID: "text", Type: ShapeText, Position: &Point{X: 10, Y: 20}, Text: "t", FontSize: 12, MaxWidth: 60, Style: testStyle()},
		{ID: "label", Type: ShapeLabel, Position: &Point{X: 10, Y: 20}, Text: "l", FontSize: 12,
			Leader: &Segment{X1: 10, Y1: 20, X2: 0, Y2: 0}, Style: testStyle()},
		{ID: "polyline", Type: ShapePolyline, Points: []Point{{X: 1, Y: 2}, {X: 3, Y: 4}}, Style: testStyle()},
		{ID: "brush", Type: ShapeBrush, Points: []Point{{X: 1, Y: 2}, {X: 3, Y: 4}, {X: 5, Y: 6}}, Style: testStyle()},
	}
	originals := make([]Shape, len(shapes))
	for i := range shapes {
		originals[i] = shapes[i].Clone()
	}
	for idx, shape := range shapes {
		desktop := tr.ShapeToDesktop(shape)
		// Source shape must not be mutated by the transform.
		if !equalShape(shapes[idx], originals[idx]) {
			t.Fatalf("%s: source shape mutated by transform", shape.ID)
		}
		switch shape.ID {
		case "rect":
			want := Rect{X: 210, Y: 190, Width: 240, Height: 80}
			if !approxRect(*desktop.Rect, want) {
				t.Errorf("rect desktop = %+v, want %+v", *desktop.Rect, want)
			}
		case "line":
			want := &Segment{X1: 110, Y1: 70, X2: 120, Y2: 90}
			if *desktop.Line != *want {
				t.Errorf("line desktop = %+v, want %+v", *desktop.Line, *want)
			}
		case "arrow":
			want := &Segment{X1: 115, Y1: 75, X2: 150, Y2: 100}
			if *desktop.Line != *want {
				t.Errorf("arrow desktop = %+v, want %+v", *desktop.Line, *want)
			}
		case "circle":
			want := &Circle{X: 120, Y: 90, R: 5}
			if *desktop.Circle != *want {
				t.Errorf("circle desktop = %+v, want %+v", *desktop.Circle, *want)
			}
		case "ellipse":
			want := &Ellipse{X: 120, Y: 90, RX: 8, RY: 4}
			if *desktop.Ellipse != *want {
				t.Errorf("ellipse desktop = %+v, want %+v", *desktop.Ellipse, *want)
			}
		case "text":
			if *desktop.Position != (Point{X: 120, Y: 90}) {
				t.Errorf("text desktop = %+v", *desktop.Position)
			}
		case "label":
			if *desktop.Position != (Point{X: 120, Y: 90}) {
				t.Errorf("label position desktop = %+v", *desktop.Position)
			}
			wantLeader := &Segment{X1: 120, Y1: 90, X2: 110, Y2: 70}
			if *desktop.Leader != *wantLeader {
				t.Errorf("label leader desktop = %+v, want %+v", *desktop.Leader, *wantLeader)
			}
		case "polyline":
			if len(desktop.Points) != 2 || desktop.Points[0] != (Point{X: 111, Y: 72}) || desktop.Points[1] != (Point{X: 113, Y: 74}) {
				t.Errorf("polyline desktop = %+v", desktop.Points)
			}
		case "brush":
			if len(desktop.Points) != 3 || desktop.Points[2] != (Point{X: 115, Y: 76}) {
				t.Errorf("brush desktop = %+v", desktop.Points)
			}
		}
		back := tr.ShapeFromDesktop(desktop)
		if !equalShape(shape, back) {
			t.Errorf("%s round trip mismatch:\n got %+v\nwant %+v", shape.ID, back, shape)
		}
	}

	// DesktopToLocal clamps into the window bounds, shrinking a rect that
	// extends past the window edge.
	outside := Shape{
		ID: "r", Type: ShapeRect,
		Rect:  &Rect{X: 780, Y: 10, Width: 100, Height: 20},
		Style: testStyle(),
	}
	clamped := tr.ShapeFromDesktop(tr.ShapeToDesktop(outside))
	want := Rect{X: 780, Y: 10, Width: 10, Height: 20}
	if !approxRect(*clamped.Rect, want) {
		t.Fatalf("clamped rect = %+v, want %+v", *clamped.Rect, want)
	}

	if MapShapeCoordinates(rectShape("x"), nil).ID != "x" {
		t.Fatal("nil fn should still return a clone")
	}
}

func equalShape(a, b Shape) bool {
	if a.ID != b.ID || a.Type != b.Type || a.Text != b.Text || a.FontSize != b.FontSize || a.MaxWidth != b.MaxWidth {
		return false
	}
	if (a.Rect == nil) != (b.Rect == nil) || (a.Rect != nil && !approxRect(*a.Rect, *b.Rect)) {
		return false
	}
	if (a.Line == nil) != (b.Line == nil) || (a.Line != nil && *a.Line != *b.Line) {
		return false
	}
	if (a.Circle == nil) != (b.Circle == nil) {
		return false
	}
	if a.Circle != nil {
		if !approx(a.Circle.X, b.Circle.X) || !approx(a.Circle.Y, b.Circle.Y) || !approx(a.Circle.R, b.Circle.R) {
			return false
		}
	}
	if (a.Ellipse == nil) != (b.Ellipse == nil) {
		return false
	}
	if a.Ellipse != nil {
		if !approx(a.Ellipse.X, b.Ellipse.X) || !approx(a.Ellipse.Y, b.Ellipse.Y) || !approx(a.Ellipse.RX, b.Ellipse.RX) || !approx(a.Ellipse.RY, b.Ellipse.RY) {
			return false
		}
	}
	if (a.Position == nil) != (b.Position == nil) || (a.Position != nil && !approxPoint(*a.Position, *b.Position)) {
		return false
	}
	if (a.Leader == nil) != (b.Leader == nil) || (a.Leader != nil && *a.Leader != *b.Leader) {
		return false
	}
	if len(a.Points) != len(b.Points) {
		return false
	}
	for i := range a.Points {
		if !approxPoint(a.Points[i], b.Points[i]) {
			return false
		}
	}
	if (a.Style == nil) != (b.Style == nil) {
		return false
	}
	if a.Style != nil {
		if a.Style.Stroke != b.Style.Stroke || a.Style.StrokeWidth != b.Style.StrokeWidth || a.Style.Opacity != b.Style.Opacity || a.Style.CornerRadius != b.Style.CornerRadius {
			return false
		}
		if (a.Style.Fill == nil) != (b.Style.Fill == nil) || (a.Style.Fill != nil && *a.Style.Fill != *b.Style.Fill) {
			return false
		}
	}
	return true
}
