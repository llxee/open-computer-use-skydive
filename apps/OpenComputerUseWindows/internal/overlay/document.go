// Package overlay implements the pure-Go domain model for the Windows
// OverlayService: annotation documents and operations, revision/CAS semantics,
// limits, anchor geometry conversion and the deterministic agent cursor motion
// model. It performs no Win32, rendering, helper IPC or OS input calls.
package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// CoordinateSpace identifies the coordinate space of a cursor target or input.
type CoordinateSpace string

const (
	SpaceDesktop CoordinateSpace = "desktop"
	SpaceWindow  CoordinateSpace = "window"
)

// AnchorKind identifies how a canvas is anchored.
type AnchorKind string

const (
	AnchorKindDesktop AnchorKind = "desktop"
	AnchorKindWindow  AnchorKind = "window"
)

// ShapeType enumerates the annotation shape kinds.
type ShapeType string

const (
	ShapeRect     ShapeType = "rect"
	ShapeLine     ShapeType = "line"
	ShapeArrow    ShapeType = "arrow"
	ShapeCircle   ShapeType = "circle"
	ShapeEllipse  ShapeType = "ellipse"
	ShapeText     ShapeType = "text"
	ShapeLabel    ShapeType = "label"
	ShapePolyline ShapeType = "polyline"
	ShapeBrush    ShapeType = "brush"
)

// Point is a physical-pixel coordinate pair in the enclosing space.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Rect is an axis-aligned rectangle. Width and Height are non-negative in a
// validated document.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Segment is a line segment (used by line, arrow and label leader fields).
type Segment struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// Circle is a circle centered at (X, Y) with radius R.
type Circle struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	R float64 `json:"r"`
}

// Ellipse is an ellipse centered at (X, Y) with radii RX and RY.
type Ellipse struct {
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	RX float64 `json:"rx"`
	RY float64 `json:"ry"`
}

// Style describes shape paint attributes. Colors are "#RRGGBB" or
// "#AARRGGBB"; Fill is nil (JSON null) when the shape has no fill.
type Style struct {
	Stroke       string  `json:"stroke"`
	Fill         *string `json:"fill"`
	StrokeWidth  float64 `json:"strokeWidth"`
	Opacity      float64 `json:"opacity"`
	CornerRadius float64 `json:"cornerRadius,omitempty"`
}

// Shape is a single annotation. Only the geometry fields relevant to Type are
// populated; validation rejects mismatched payloads.
type Shape struct {
	ID       string    `json:"id"`
	Type     ShapeType `json:"type"`
	Rect     *Rect     `json:"rect,omitempty"`
	Line     *Segment  `json:"line,omitempty"`
	Circle   *Circle   `json:"circle,omitempty"`
	Ellipse  *Ellipse  `json:"ellipse,omitempty"`
	Position *Point    `json:"position,omitempty"`
	Text     string    `json:"text,omitempty"`
	FontSize float64   `json:"fontSize,omitempty"`
	MaxWidth float64   `json:"maxWidth,omitempty"`
	Leader   *Segment  `json:"leader,omitempty"`
	Points   []Point   `json:"points,omitempty"`
	Style    *Style    `json:"style"`
}

// Anchor places a canvas in desktop space or relative to a tracked window.
// For window anchors OffsetX/OffsetY translate the canvas origin relative to
// the window origin; canvas-local points are window-relative physical pixels.
type Anchor struct {
	Kind     AnchorKind `json:"kind"`
	WindowID int64      `json:"windowId,omitempty"`
	OffsetX  float64    `json:"offsetX,omitempty"`
	OffsetY  float64    `json:"offsetY,omitempty"`
}

// Canvas groups shapes on one monitor under one anchor.
type Canvas struct {
	CanvasID  string  `json:"canvasId"`
	MonitorID string  `json:"monitorId"`
	Anchor    Anchor  `json:"anchor"`
	Shapes    []Shape `json:"shapes"`
}

// OverlayDocument is the revisioned annotation document for one session
// document id.
type OverlayDocument struct {
	DocumentID string   `json:"documentId"`
	Revision   int64    `json:"revision"`
	Canvases   []Canvas `json:"canvases"`
}

// Limits bounds document size and shape values. Zero-valued fields are
// replaced by DefaultLimits in NewService and Validate.
type Limits struct {
	MaxCanvases        int     `json:"maxCanvases"`
	MaxShapesPerCanvas int     `json:"maxShapesPerCanvas"`
	MaxPointsPerShape  int     `json:"maxPointsPerShape"`
	MaxTextBytes       int     `json:"maxTextBytes"`
	MaxDocumentBytes   int     `json:"maxDocumentBytes"`
	MaxIDBytes         int     `json:"maxIdBytes"`
	MaxStrokeWidth     float64 `json:"maxStrokeWidth"`
	MaxFontSize        float64 `json:"maxFontSize"`
	MaxCoordinate      float64 `json:"maxCoordinate"`
	MaxShapeSize       float64 `json:"maxShapeSize"`
}

// DefaultLimits returns the protocol defaults from design doc 05.
func DefaultLimits() Limits {
	return Limits{
		MaxCanvases:        8,
		MaxShapesPerCanvas: 500,
		MaxPointsPerShape:  4096,
		MaxTextBytes:       2048,
		MaxDocumentBytes:   1 << 20,
		MaxIDBytes:         128,
		MaxStrokeWidth:     64,
		MaxFontSize:        512,
		MaxCoordinate:      1e6,
		MaxShapeSize:       1e6,
	}
}

func (l Limits) normalized() Limits {
	def := DefaultLimits()
	if l.MaxCanvases <= 0 {
		l.MaxCanvases = def.MaxCanvases
	}
	if l.MaxShapesPerCanvas <= 0 {
		l.MaxShapesPerCanvas = def.MaxShapesPerCanvas
	}
	if l.MaxPointsPerShape <= 0 {
		l.MaxPointsPerShape = def.MaxPointsPerShape
	}
	if l.MaxTextBytes <= 0 {
		l.MaxTextBytes = def.MaxTextBytes
	}
	if l.MaxDocumentBytes <= 0 {
		l.MaxDocumentBytes = def.MaxDocumentBytes
	}
	if l.MaxIDBytes <= 0 {
		l.MaxIDBytes = def.MaxIDBytes
	}
	if l.MaxStrokeWidth <= 0 || math.IsNaN(l.MaxStrokeWidth) || math.IsInf(l.MaxStrokeWidth, 0) {
		l.MaxStrokeWidth = def.MaxStrokeWidth
	}
	if l.MaxFontSize <= 0 || math.IsNaN(l.MaxFontSize) || math.IsInf(l.MaxFontSize, 0) {
		l.MaxFontSize = def.MaxFontSize
	}
	if l.MaxCoordinate <= 0 || math.IsNaN(l.MaxCoordinate) || math.IsInf(l.MaxCoordinate, 0) {
		l.MaxCoordinate = def.MaxCoordinate
	}
	if l.MaxShapeSize <= 0 || math.IsNaN(l.MaxShapeSize) || math.IsInf(l.MaxShapeSize, 0) {
		l.MaxShapeSize = def.MaxShapeSize
	}
	return l
}

// IsValidColor reports whether s is "#RRGGBB" or "#AARRGGBB" with hex digits.
func IsValidColor(s string) bool {
	if len(s) != 7 && len(s) != 9 {
		return false
	}
	if s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Valid reports whether r has finite coordinates and non-negative dimensions.
func (r Rect) Valid() bool {
	return isFinite(r.X) && isFinite(r.Y) && isFinite(r.Width) && isFinite(r.Height) &&
		r.Width >= 0 && r.Height >= 0
}

// HasArea reports whether r has a positive width and height.
func (r Rect) HasArea() bool {
	return r.Valid() && r.Width > 0 && r.Height > 0
}

// Right returns the right edge x coordinate.
func (r Rect) Right() float64 { return r.X + r.Width }

// Bottom returns the bottom edge y coordinate.
func (r Rect) Bottom() float64 { return r.Y + r.Height }

// Contains reports whether p lies inside or on the boundary of r.
func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.X <= r.Right() && p.Y >= r.Y && p.Y <= r.Bottom()
}

// ClampPoint projects p into r (inclusive bounds).
func (r Rect) ClampPoint(p Point) Point {
	x := p.X
	if x < r.X {
		x = r.X
	}
	if maxX := r.Right(); x > maxX {
		x = maxX
	}
	y := p.Y
	if y < r.Y {
		y = r.Y
	}
	if maxY := r.Bottom(); y > maxY {
		y = maxY
	}
	return Point{X: x, Y: y}
}

// Union returns the smallest rectangle covering both r and o.
func (r Rect) Union(o Rect) Rect {
	minX := math.Min(r.X, o.X)
	minY := math.Min(r.Y, o.Y)
	maxX := math.Max(r.Right(), o.Right())
	maxY := math.Max(r.Bottom(), o.Bottom())
	return Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
}

func (s *Style) clone() *Style {
	if s == nil {
		return nil
	}
	out := *s
	if s.Fill != nil {
		fill := *s.Fill
		out.Fill = &fill
	}
	return &out
}

func clonePointPtr(p *Point) *Point {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneRectPtr(p *Rect) *Rect {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneSegmentPtr(p *Segment) *Segment {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneCirclePtr(p *Circle) *Circle {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneEllipsePtr(p *Ellipse) *Ellipse {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Clone returns a deep copy of the shape.
func (s Shape) Clone() Shape {
	out := s
	out.Rect = cloneRectPtr(s.Rect)
	out.Line = cloneSegmentPtr(s.Line)
	out.Circle = cloneCirclePtr(s.Circle)
	out.Ellipse = cloneEllipsePtr(s.Ellipse)
	out.Position = clonePointPtr(s.Position)
	out.Leader = cloneSegmentPtr(s.Leader)
	if s.Points != nil {
		out.Points = append([]Point(nil), s.Points...)
	}
	out.Style = s.Style.clone()
	return out
}

// Clone returns a deep copy of the canvas.
func (c Canvas) Clone() Canvas {
	out := c
	out.Anchor = c.Anchor
	if c.Shapes != nil {
		out.Shapes = make([]Shape, len(c.Shapes))
		for i := range c.Shapes {
			out.Shapes[i] = c.Shapes[i].Clone()
		}
	}
	return out
}

// Clone returns a deep copy of the document.
func (d OverlayDocument) Clone() OverlayDocument {
	out := OverlayDocument{DocumentID: d.DocumentID, Revision: d.Revision}
	if d.Canvases != nil {
		out.Canvases = make([]Canvas, len(d.Canvases))
		for i := range d.Canvases {
			out.Canvases[i] = d.Canvases[i].Clone()
		}
	}
	return out
}

// Bounds returns the geometric axis-aligned bounds of the shape in its own
// coordinate space. Text/label bounds are layout approximations based on
// fontSize and maxWidth because glyph metrics are renderer-owned. Stroke width
// is not included in the bounds.
func (s Shape) Bounds() Rect {
	switch s.Type {
	case ShapeRect:
		if s.Rect == nil {
			return Rect{}
		}
		return *s.Rect
	case ShapeLine, ShapeArrow:
		if s.Line == nil {
			return Rect{}
		}
		return segmentBounds(*s.Line)
	case ShapeCircle:
		if s.Circle == nil {
			return Rect{}
		}
		return Rect{X: s.Circle.X - s.Circle.R, Y: s.Circle.Y - s.Circle.R, Width: 2 * s.Circle.R, Height: 2 * s.Circle.R}
	case ShapeEllipse:
		if s.Ellipse == nil {
			return Rect{}
		}
		return Rect{X: s.Ellipse.X - s.Ellipse.RX, Y: s.Ellipse.Y - s.Ellipse.RY, Width: 2 * s.Ellipse.RX, Height: 2 * s.Ellipse.RY}
	case ShapeText:
		if s.Position == nil {
			return Rect{}
		}
		return Rect{X: s.Position.X, Y: s.Position.Y, Width: math.Max(0, s.MaxWidth), Height: s.FontSize}
	case ShapeLabel:
		if s.Position == nil {
			return Rect{}
		}
		box := Rect{X: s.Position.X, Y: s.Position.Y, Width: math.Max(0, s.MaxWidth), Height: s.FontSize}
		if s.Leader != nil {
			box = box.Union(segmentBounds(*s.Leader))
		}
		return box
	case ShapePolyline, ShapeBrush:
		if len(s.Points) == 0 {
			return Rect{}
		}
		minX, maxX := s.Points[0].X, s.Points[0].X
		minY, maxY := s.Points[0].Y, s.Points[0].Y
		for _, p := range s.Points[1:] {
			minX = math.Min(minX, p.X)
			maxX = math.Max(maxX, p.X)
			minY = math.Min(minY, p.Y)
			maxY = math.Max(maxY, p.Y)
		}
		return Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
	default:
		return Rect{}
	}
}

func segmentBounds(seg Segment) Rect {
	minX := math.Min(seg.X1, seg.X2)
	maxX := math.Max(seg.X1, seg.X2)
	minY := math.Min(seg.Y1, seg.Y2)
	maxY := math.Max(seg.Y1, seg.Y2)
	return Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
}

func checkID(id string, limits Limits, field string) *Error {
	if strings.TrimSpace(id) == "" {
		return newError(CodeInvalidDocument, field, "identifier must not be empty")
	}
	if len(id) > limits.MaxIDBytes {
		return newErrorf(CodeLimitExceeded, field, "identifier exceeds %d bytes", limits.MaxIDBytes)
	}
	if !utf8.ValidString(id) {
		return newError(CodeInvalidDocument, field, "identifier must be valid UTF-8")
	}
	return nil
}

func checkCoord(v float64, limits Limits, field string) *Error {
	if !isFinite(v) {
		return newError(CodeInvalidDocument, field, "coordinate must be finite")
	}
	if math.Abs(v) > limits.MaxCoordinate {
		return newErrorf(CodeLimitExceeded, field, "coordinate magnitude exceeds %g", limits.MaxCoordinate)
	}
	return nil
}

func checkPoint(p Point, limits Limits, field string) *Error {
	if err := checkCoord(p.X, limits, field+".x"); err != nil {
		return err
	}
	return checkCoord(p.Y, limits, field+".y")
}

func checkPositiveSize(v float64, limits Limits, field, name string) *Error {
	if !isFinite(v) || v <= 0 {
		return newErrorf(CodeInvalidDocument, field, "%s must be a positive finite number", name)
	}
	if v > limits.MaxShapeSize {
		return newErrorf(CodeLimitExceeded, field, "%s exceeds %g", name, limits.MaxShapeSize)
	}
	return nil
}

func checkSegment(seg Segment, limits Limits, field string, requireLength bool) *Error {
	if err := checkCoord(seg.X1, limits, field+".x1"); err != nil {
		return err
	}
	if err := checkCoord(seg.Y1, limits, field+".y1"); err != nil {
		return err
	}
	if err := checkCoord(seg.X2, limits, field+".x2"); err != nil {
		return err
	}
	if err := checkCoord(seg.Y2, limits, field+".y2"); err != nil {
		return err
	}
	if requireLength && seg.X1 == seg.X2 && seg.Y1 == seg.Y2 {
		return newError(CodeInvalidDocument, field, "segment must have non-zero length")
	}
	return nil
}

func validateAnchor(a Anchor, limits Limits, field string) *Error {
	switch a.Kind {
	case AnchorKindDesktop:
		if a.WindowID != 0 || a.OffsetX != 0 || a.OffsetY != 0 {
			return newError(CodeInvalidDocument, field, "desktop anchor must not carry windowId or offsets")
		}
		return nil
	case AnchorKindWindow:
		if a.WindowID <= 0 {
			return newError(CodeInvalidDocument, field+".windowId", "window anchor requires a positive windowId")
		}
		if err := checkCoord(a.OffsetX, limits, field+".offsetX"); err != nil {
			return err
		}
		return checkCoord(a.OffsetY, limits, field+".offsetY")
	default:
		return newError(CodeInvalidDocument, field+".kind", "anchor kind must be desktop or window")
	}
}

func validateStyle(st *Style, limits Limits, field string) *Error {
	if st == nil {
		return newError(CodeInvalidDocument, field, "style is required")
	}
	if st.Stroke != "" && !IsValidColor(st.Stroke) {
		return newError(CodeInvalidDocument, field+".stroke", "color must be #RRGGBB or #AARRGGBB")
	}
	if st.Fill != nil && !IsValidColor(*st.Fill) {
		return newError(CodeInvalidDocument, field+".fill", "color must be #RRGGBB or #AARRGGBB")
	}
	if !isFinite(st.StrokeWidth) || st.StrokeWidth < 0 {
		return newError(CodeInvalidDocument, field+".strokeWidth", "strokeWidth must be a non-negative finite number")
	}
	if st.StrokeWidth > limits.MaxStrokeWidth {
		return newErrorf(CodeLimitExceeded, field+".strokeWidth", "strokeWidth exceeds %g", limits.MaxStrokeWidth)
	}
	if !isFinite(st.Opacity) || st.Opacity < 0 || st.Opacity > 1 {
		return newError(CodeInvalidDocument, field+".opacity", "opacity must be within [0, 1]")
	}
	if !isFinite(st.CornerRadius) || st.CornerRadius < 0 {
		return newError(CodeInvalidDocument, field+".cornerRadius", "cornerRadius must be a non-negative finite number")
	}
	if st.CornerRadius > limits.MaxShapeSize {
		return newErrorf(CodeLimitExceeded, field+".cornerRadius", "cornerRadius exceeds %g", limits.MaxShapeSize)
	}
	return nil
}

type shapeFieldMask struct {
	rect, line, circle, ellipse, position, leader, points bool
}

func checkStrayShapeFields(s *Shape, field string, allow shapeFieldMask) *Error {
	if !allow.rect && s.Rect != nil {
		return newError(CodeInvalidDocument, field+".rect", "rect is not valid for this shape type")
	}
	if !allow.line && s.Line != nil {
		return newError(CodeInvalidDocument, field+".line", "line is not valid for this shape type")
	}
	if !allow.circle && s.Circle != nil {
		return newError(CodeInvalidDocument, field+".circle", "circle is not valid for this shape type")
	}
	if !allow.ellipse && s.Ellipse != nil {
		return newError(CodeInvalidDocument, field+".ellipse", "ellipse is not valid for this shape type")
	}
	if !allow.position && s.Position != nil {
		return newError(CodeInvalidDocument, field+".position", "position is not valid for this shape type")
	}
	if !allow.leader && s.Leader != nil {
		return newError(CodeInvalidDocument, field+".leader", "leader is only valid for label shapes")
	}
	if !allow.points && len(s.Points) > 0 {
		return newError(CodeInvalidDocument, field+".points", "points are not valid for this shape type")
	}
	return nil
}

func checkNoTextFields(s *Shape, field string) *Error {
	if s.Text != "" || s.FontSize != 0 || s.MaxWidth != 0 {
		return newError(CodeInvalidDocument, field, "text fields are not valid for this shape type")
	}
	return nil
}

func validateShape(s *Shape, limits Limits, field string) *Error {
	if s == nil {
		return newError(CodeInvalidDocument, field, "shape must not be null")
	}
	if err := checkID(s.ID, limits, field+".id"); err != nil {
		return err
	}
	if err := validateStyle(s.Style, limits, field+".style"); err != nil {
		return err
	}

	switch s.Type {
	case ShapeRect:
		if s.Rect == nil {
			return newError(CodeInvalidDocument, field+".rect", "rect shape requires rect")
		}
		if err := checkStrayShapeFields(s, field, shapeFieldMask{rect: true}); err != nil {
			return err
		}
		if err := checkNoTextFields(s, field); err != nil {
			return err
		}
		if err := checkCoord(s.Rect.X, limits, field+".rect.x"); err != nil {
			return err
		}
		if err := checkCoord(s.Rect.Y, limits, field+".rect.y"); err != nil {
			return err
		}
		if err := checkPositiveSize(s.Rect.Width, limits, field+".rect.width", "width"); err != nil {
			return err
		}
		return checkPositiveSize(s.Rect.Height, limits, field+".rect.height", "height")

	case ShapeLine, ShapeArrow:
		if s.Line == nil {
			return newError(CodeInvalidDocument, field+".line", "line/arrow shape requires line")
		}
		if err := checkStrayShapeFields(s, field, shapeFieldMask{line: true}); err != nil {
			return err
		}
		if err := checkNoTextFields(s, field); err != nil {
			return err
		}
		return checkSegment(*s.Line, limits, field+".line", true)

	case ShapeCircle:
		if s.Circle == nil {
			return newError(CodeInvalidDocument, field+".circle", "circle shape requires circle")
		}
		if err := checkStrayShapeFields(s, field, shapeFieldMask{circle: true}); err != nil {
			return err
		}
		if err := checkNoTextFields(s, field); err != nil {
			return err
		}
		if err := checkCoord(s.Circle.X, limits, field+".circle.x"); err != nil {
			return err
		}
		if err := checkCoord(s.Circle.Y, limits, field+".circle.y"); err != nil {
			return err
		}
		return checkPositiveSize(s.Circle.R, limits, field+".circle.r", "r")

	case ShapeEllipse:
		if s.Ellipse == nil {
			return newError(CodeInvalidDocument, field+".ellipse", "ellipse shape requires ellipse")
		}
		if err := checkStrayShapeFields(s, field, shapeFieldMask{ellipse: true}); err != nil {
			return err
		}
		if err := checkNoTextFields(s, field); err != nil {
			return err
		}
		if err := checkCoord(s.Ellipse.X, limits, field+".ellipse.x"); err != nil {
			return err
		}
		if err := checkCoord(s.Ellipse.Y, limits, field+".ellipse.y"); err != nil {
			return err
		}
		if err := checkPositiveSize(s.Ellipse.RX, limits, field+".ellipse.rx", "rx"); err != nil {
			return err
		}
		return checkPositiveSize(s.Ellipse.RY, limits, field+".ellipse.ry", "ry")

	case ShapeText, ShapeLabel:
		if s.Position == nil {
			return newError(CodeInvalidDocument, field+".position", "text/label shape requires position")
		}
		if err := checkStrayShapeFields(s, field, shapeFieldMask{position: true, leader: s.Type == ShapeLabel}); err != nil {
			return err
		}
		if err := checkPoint(*s.Position, limits, field+".position"); err != nil {
			return err
		}
		if s.Text == "" {
			return newError(CodeInvalidDocument, field+".text", "text must not be empty")
		}
		if !utf8.ValidString(s.Text) {
			return newError(CodeInvalidDocument, field+".text", "text must be valid UTF-8")
		}
		if len(s.Text) > limits.MaxTextBytes {
			return newErrorf(CodeLimitExceeded, field+".text", "text exceeds %d bytes", limits.MaxTextBytes)
		}
		if !isFinite(s.FontSize) || s.FontSize <= 0 {
			return newError(CodeInvalidDocument, field+".fontSize", "fontSize must be positive and finite")
		}
		if s.FontSize > limits.MaxFontSize {
			return newErrorf(CodeLimitExceeded, field+".fontSize", "fontSize exceeds %g", limits.MaxFontSize)
		}
		if !isFinite(s.MaxWidth) || s.MaxWidth < 0 {
			return newError(CodeInvalidDocument, field+".maxWidth", "maxWidth must be non-negative and finite")
		}
		if s.MaxWidth > limits.MaxShapeSize {
			return newErrorf(CodeLimitExceeded, field+".maxWidth", "maxWidth exceeds %g", limits.MaxShapeSize)
		}
		if s.Leader != nil {
			return checkSegment(*s.Leader, limits, field+".leader", false)
		}
		return nil

	case ShapePolyline:
		if err := checkStrayShapeFields(s, field, shapeFieldMask{points: true}); err != nil {
			return err
		}
		if err := checkNoTextFields(s, field); err != nil {
			return err
		}
		if len(s.Points) < 2 {
			return newError(CodeInvalidDocument, field+".points", "polyline requires at least 2 points")
		}
		if len(s.Points) > limits.MaxPointsPerShape {
			return newErrorf(CodeLimitExceeded, field+".points", "point count exceeds %d", limits.MaxPointsPerShape)
		}
		for i, p := range s.Points {
			if err := checkPoint(p, limits, fmt.Sprintf("%s.points[%d]", field, i)); err != nil {
				return err
			}
		}
		return nil

	case ShapeBrush:
		if err := checkStrayShapeFields(s, field, shapeFieldMask{points: true}); err != nil {
			return err
		}
		if err := checkNoTextFields(s, field); err != nil {
			return err
		}
		if len(s.Points) < 1 {
			return newError(CodeInvalidDocument, field+".points", "brush requires at least 1 point")
		}
		if len(s.Points) > limits.MaxPointsPerShape {
			return newErrorf(CodeLimitExceeded, field+".points", "point count exceeds %d", limits.MaxPointsPerShape)
		}
		for i, p := range s.Points {
			if err := checkPoint(p, limits, fmt.Sprintf("%s.points[%d]", field, i)); err != nil {
				return err
			}
		}
		return nil

	default:
		return newError(CodeInvalidDocument, field+".type", "unsupported shape type")
	}
}

func validateCanvas(c *Canvas, limits Limits, field string) *Error {
	if c == nil {
		return newError(CodeInvalidDocument, field, "canvas must not be null")
	}
	if err := checkID(c.CanvasID, limits, field+".canvasId"); err != nil {
		return err
	}
	if strings.TrimSpace(c.MonitorID) == "" {
		return newError(CodeInvalidDocument, field+".monitorId", "monitorId must not be empty")
	}
	if len(c.MonitorID) > limits.MaxIDBytes {
		return newErrorf(CodeLimitExceeded, field+".monitorId", "monitorId exceeds %d bytes", limits.MaxIDBytes)
	}
	if err := validateAnchor(c.Anchor, limits, field+".anchor"); err != nil {
		return err
	}
	if len(c.Shapes) > limits.MaxShapesPerCanvas {
		return newErrorf(CodeLimitExceeded, field+".shapes", "shape count exceeds %d", limits.MaxShapesPerCanvas)
	}
	seen := make(map[string]int, len(c.Shapes))
	for i := range c.Shapes {
		sf := fmt.Sprintf("%s.shapes[%d]", field, i)
		if err := validateShape(&c.Shapes[i], limits, sf); err != nil {
			return err
		}
		id := c.Shapes[i].ID
		if prev, ok := seen[id]; ok {
			return newErrorf(CodeInvalidDocument, sf+".id", "duplicate shape id (also at index %d)", prev)
		}
		seen[id] = i
	}
	return nil
}

func validateDocument(doc *OverlayDocument, limits Limits) *Error {
	if doc == nil {
		return newError(CodeInvalidDocument, "document", "document must not be null")
	}
	if err := checkID(doc.DocumentID, limits, "documentId"); err != nil {
		return err
	}
	if doc.Revision < 1 {
		return newError(CodeInvalidDocument, "revision", "revision must be >= 1")
	}
	if len(doc.Canvases) > limits.MaxCanvases {
		return newErrorf(CodeLimitExceeded, "canvases", "canvas count exceeds %d", limits.MaxCanvases)
	}
	seen := make(map[string]int, len(doc.Canvases))
	for i := range doc.Canvases {
		cf := fmt.Sprintf("canvases[%d]", i)
		if err := validateCanvas(&doc.Canvases[i], limits, cf); err != nil {
			return err
		}
		id := doc.Canvases[i].CanvasID
		if prev, ok := seen[id]; ok {
			return newErrorf(CodeInvalidDocument, cf+".canvasId", "duplicate canvas id (also at index %d)", prev)
		}
		seen[id] = i
	}
	return nil
}

func checkDocumentSize(doc *OverlayDocument, limits Limits) *Error {
	raw, err := json.Marshal(doc)
	if err != nil {
		return newError(CodeInvalidDocument, "document", "document cannot be serialized")
	}
	if len(raw) > limits.MaxDocumentBytes {
		return newErrorf(CodeLimitExceeded, "document", "serialized document exceeds %d bytes", limits.MaxDocumentBytes)
	}
	return nil
}

// Validate checks the document model and its serialized size against limits.
// Zero-valued limits fields fall back to DefaultLimits.
func ValidateDocument(doc OverlayDocument, limits Limits) error {
	l := limits.normalized()
	if err := validateDocument(&doc, l); err != nil {
		return err
	}
	if err := checkDocumentSize(&doc, l); err != nil {
		return err
	}
	return nil
}

// ParseDocument decodes a document with strict field checking and validates it.
func ParseDocument(raw []byte, limits Limits) (OverlayDocument, error) {
	var doc OverlayDocument
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return OverlayDocument{}, newError(CodeInvalidDocument, "document", "invalid JSON document")
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); err != io.EOF {
		return OverlayDocument{}, newError(CodeInvalidDocument, "document", "invalid JSON document")
	}
	if !checkDuplicateJSONKeys(raw) {
		return OverlayDocument{}, newError(CodeInvalidDocument, "document", "duplicate object keys in JSON document")
	}
	if err := ValidateDocument(doc, limits); err != nil {
		return OverlayDocument{}, err
	}
	return doc, nil
}

// checkDuplicateJSONKeys reports whether raw contains exactly one JSON value
// with no duplicate object keys at any nesting level.
func checkDuplicateJSONKeys(raw []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := scanJSONValue(dec); err != nil {
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		return false
	}
	return true
}

func scanJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := keyTok.(string)
			if !ok {
				return fmt.Errorf("object key is not a string")
			}
			if _, dup := seen[key]; dup {
				return fmt.Errorf("duplicate key %q", key)
			}
			seen[key] = struct{}{}
			if err := scanJSONValue(dec); err != nil {
				return err
			}
		}
		closing, err := dec.Token()
		if err != nil {
			return err
		}
		if closing != json.Delim('}') {
			return fmt.Errorf("unterminated object")
		}
		return nil
	case '[':
		for dec.More() {
			if err := scanJSONValue(dec); err != nil {
				return err
			}
		}
		closing, err := dec.Token()
		if err != nil {
			return err
		}
		if closing != json.Delim(']') {
			return fmt.Errorf("unterminated array")
		}
		return nil
	default:
		return fmt.Errorf("unexpected delimiter %q", delim)
	}
}
