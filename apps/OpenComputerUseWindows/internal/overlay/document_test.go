package overlay

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

func ptrString(s string) *string { return &s }

func testStyle() *Style {
	return &Style{Stroke: "#FF3B30", Fill: nil, StrokeWidth: 3, Opacity: 1}
}

func rectShape(id string) Shape {
	return Shape{
		ID:    id,
		Type:  ShapeRect,
		Rect:  &Rect{X: 100, Y: 120, Width: 240, Height: 80},
		Style: testStyle(),
	}
}

func desktopCanvas(id string) Canvas {
	return Canvas{
		CanvasID:  id,
		MonitorID: "display-0",
		Anchor:    Anchor{Kind: AnchorKindDesktop},
	}
}

func documentWithShapes(id string, shapes ...Shape) OverlayDocument {
	canvas := desktopCanvas("c1")
	canvas.Shapes = shapes
	return OverlayDocument{DocumentID: id, Revision: 1, Canvases: []Canvas{canvas}}
}

func TestDocumentJSONMatchesDesignExample(t *testing.T) {
	doc := documentWithShapes("doc_1", rectShape("s1"))
	doc.Revision = 7
	if err := ValidateDocument(doc, DefaultLimits()); err != nil {
		t.Fatalf("ValidateDocument: %v", err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"documentId":"doc_1","revision":7,"canvases":[{"canvasId":"c1","monitorId":"display-0","anchor":{"kind":"desktop"},"shapes":[{"id":"s1","type":"rect","rect":{"x":100,"y":120,"width":240,"height":80},"style":{"stroke":"#FF3B30","fill":null,"strokeWidth":3,"opacity":1}}]}]}`
	if string(raw) != want {
		t.Fatalf("json = %s\nwant = %s", raw, want)
	}
	parsed, err := ParseDocument(raw, DefaultLimits())
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if !reflect.DeepEqual(parsed, doc) {
		t.Fatalf("parsed = %+v\nwant = %+v", parsed, doc)
	}

	windowDoc := OverlayDocument{
		DocumentID: "doc_2",
		Revision:   1,
		Canvases: []Canvas{{
			CanvasID:  "c1",
			MonitorID: "display-0",
			Anchor:    Anchor{Kind: AnchorKindWindow, WindowID: 1234, OffsetX: 10, OffsetY: 20},
		}},
	}
	if err := ValidateDocument(windowDoc, DefaultLimits()); err != nil {
		t.Fatalf("window anchor doc: %v", err)
	}
	raw, err = json.Marshal(windowDoc)
	if err != nil {
		t.Fatalf("marshal window doc: %v", err)
	}
	if !strings.Contains(string(raw), `"anchor":{"kind":"window","windowId":1234,"offsetX":10,"offsetY":20}`) {
		t.Fatalf("window anchor json = %s", raw)
	}
	if _, err := ParseDocument([]byte(`{"documentId":"d","revision":1,"canvases":[],"extra":true}`), DefaultLimits()); !HasCode(err, CodeInvalidDocument) {
		t.Fatalf("unknown field err = %v, want invalid_document", err)
	}
	if _, err := ParseDocument([]byte(`{`), DefaultLimits()); !HasCode(err, CodeInvalidDocument) {
		t.Fatalf("bad json err = %v, want invalid_document", err)
	}
}

func TestParseDocumentRejectsTrailingTokensAndDuplicateKeys(t *testing.T) {
	doc := documentWithShapes("doc_1", rectShape("s1"))
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := ParseDocument(raw, DefaultLimits()); err != nil {
		t.Fatalf("ParseDocument valid: %v", err)
	}
	if _, err := ParseDocument(append(append([]byte{}, raw...), []byte(" \n\t")...), DefaultLimits()); err != nil {
		t.Fatalf("ParseDocument trailing whitespace: %v", err)
	}

	trailing := []struct {
		name string
		raw  string
	}{
		{"trailing object", string(raw) + ` {}`},
		{"trailing number", string(raw) + ` 1`},
		{"trailing string", string(raw) + ` "x"`},
		{"trailing array", string(raw) + ` []`},
		{"trailing garbage", string(raw) + ` garbage`},
	}
	for _, tc := range trailing {
		if _, err := ParseDocument([]byte(tc.raw), DefaultLimits()); !HasCode(err, CodeInvalidDocument) {
			t.Errorf("%s: err = %v, want invalid_document", tc.name, err)
		}
	}

	duplicates := []struct {
		name string
		raw  string
	}{
		{"duplicate top-level key", `{"documentId":"d","documentId":"d","revision":1,"canvases":[]}`},
		{"duplicate nested key", `{"documentId":"d","revision":1,"canvases":[{"canvasId":"c1","monitorId":"m","monitorId":"m","anchor":{"kind":"desktop"}}]}`},
		{"duplicate anchor key", `{"documentId":"d","revision":1,"canvases":[{"canvasId":"c1","monitorId":"m","anchor":{"kind":"desktop","kind":"desktop"}}]}`},
	}
	for _, tc := range duplicates {
		if _, err := ParseDocument([]byte(tc.raw), DefaultLimits()); !HasCode(err, CodeInvalidDocument) {
			t.Errorf("%s: err = %v, want invalid_document", tc.name, err)
		}
	}
}

func TestAllShapeTypesValidateAndBounds(t *testing.T) {
	shapes := []Shape{
		{ID: "rect", Type: ShapeRect, Rect: &Rect{X: 10, Y: 20, Width: 30, Height: 40}, Style: testStyle()},
		{ID: "line", Type: ShapeLine, Line: &Segment{X1: 0, Y1: 0, X2: 10, Y2: 20}, Style: testStyle()},
		{ID: "arrow", Type: ShapeArrow, Line: &Segment{X1: -5, Y1: 3, X2: 5, Y2: 3}, Style: testStyle()},
		{ID: "circle", Type: ShapeCircle, Circle: &Circle{X: 100, Y: 100, R: 10}, Style: testStyle()},
		{ID: "ellipse", Type: ShapeEllipse, Ellipse: &Ellipse{X: 50, Y: 60, RX: 20, RY: 10}, Style: testStyle()},
		{ID: "text", Type: ShapeText, Position: &Point{X: 5, Y: 6}, Text: "hello", FontSize: 12, MaxWidth: 100, Style: testStyle()},
		{ID: "label", Type: ShapeLabel, Position: &Point{X: 1, Y: 2}, Text: "note", FontSize: 10, MaxWidth: 50,
			Leader: &Segment{X1: 0, Y1: 0, X2: -10, Y2: -20},
			Style:  &Style{Stroke: "#000000", Fill: ptrString("#80FFFFFF"), StrokeWidth: 1, Opacity: 0.75}},
		{ID: "polyline", Type: ShapePolyline, Points: []Point{{X: 0, Y: 0}, {X: 10, Y: 10}, {X: -5, Y: 4}}, Style: testStyle()},
		{ID: "brush", Type: ShapeBrush, Points: []Point{{X: 5, Y: 5}, {X: 7, Y: 8}}, Style: testStyle()},
	}
	doc := documentWithShapes("doc_shapes", shapes...)
	if err := ValidateDocument(doc, DefaultLimits()); err != nil {
		t.Fatalf("ValidateDocument: %v", err)
	}
	wantBounds := map[string]Rect{
		"rect":     {X: 10, Y: 20, Width: 30, Height: 40},
		"line":     {X: 0, Y: 0, Width: 10, Height: 20},
		"arrow":    {X: -5, Y: 3, Width: 10, Height: 0},
		"circle":   {X: 90, Y: 90, Width: 20, Height: 20},
		"ellipse":  {X: 30, Y: 50, Width: 40, Height: 20},
		"text":     {X: 5, Y: 6, Width: 100, Height: 12},
		"label":    {X: -10, Y: -20, Width: 61, Height: 32},
		"polyline": {X: -5, Y: 0, Width: 15, Height: 10},
		"brush":    {X: 5, Y: 5, Width: 2, Height: 3},
	}
	for _, s := range shapes {
		got := s.Bounds()
		want := wantBounds[s.ID]
		if got != want {
			t.Errorf("%s bounds = %+v, want %+v", s.ID, got, want)
		}
	}

	for _, color := range []string{"#FF3B30", "#ff3b30", "#80FF3B30", "#00000000"} {
		if !IsValidColor(color) {
			t.Errorf("IsValidColor(%q) = false, want true", color)
		}
	}
	for _, color := range []string{"", "#FFF", "FF3B30", "#GGGGGG", "#12345678X", "red"} {
		if IsValidColor(color) {
			t.Errorf("IsValidColor(%q) = true, want false", color)
		}
	}
}

func TestValidationErrorCodes(t *testing.T) {
	withCanvas := func(mut func(*Canvas)) OverlayDocument {
		doc := OverlayDocument{DocumentID: "doc", Revision: 1, Canvases: []Canvas{desktopCanvas("c1")}}
		mut(&doc.Canvases[0])
		return doc
	}
	base := documentWithShapes("doc", rectShape("s1"))
	badStyle := rectShape("s1")
	badStyle.Style = nil
	badStroke := rectShape("s1")
	badStroke.Style = &Style{Stroke: "#GGGGGG", StrokeWidth: 1, Opacity: 1}
	badFill := rectShape("s1")
	badFill.Style = &Style{Stroke: "#FFFFFF", Fill: ptrString("blue"), StrokeWidth: 1, Opacity: 1}
	badStrokeWidth := rectShape("s1")
	badStrokeWidth.Style = &Style{Stroke: "#FFFFFF", StrokeWidth: -1, Opacity: 1}
	badOpacity := rectShape("s1")
	badOpacity.Style = &Style{Stroke: "#FFFFFF", StrokeWidth: 1, Opacity: 1.5}
	badCorner := rectShape("s1")
	badCorner.Style = &Style{Stroke: "#FFFFFF", StrokeWidth: 1, Opacity: 1, CornerRadius: -1}
	badRectW := rectShape("s1")
	badRectW.Rect.Width = 0
	badRectH := rectShape("s1")
	badRectH.Rect.Height = -1
	badRectCoord := rectShape("s1")
	badRectCoord.Rect.X = math.NaN()
	badType := rectShape("s1")
	badType.Type = ShapeType("hexagon")
	zeroLine := Shape{ID: "s1", Type: ShapeLine, Line: &Segment{X1: 1, Y1: 1, X2: 1, Y2: 1}, Style: testStyle()}
	zeroCircle := Shape{ID: "s1", Type: ShapeCircle, Circle: &Circle{X: 1, Y: 1, R: 0}, Style: testStyle()}
	badEllipse := Shape{ID: "s1", Type: ShapeEllipse, Ellipse: &Ellipse{X: 1, Y: 1, RX: -1, RY: 2}, Style: testStyle()}
	emptyText := Shape{ID: "s1", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: "", FontSize: 10, Style: testStyle()}
	zeroFont := Shape{ID: "s1", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: "x", FontSize: 0, Style: testStyle()}
	badFont := Shape{ID: "s1", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: "x", FontSize: math.Inf(1), Style: testStyle()}
	negMaxWidth := Shape{ID: "s1", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: "x", FontSize: 10, MaxWidth: -1, Style: testStyle()}
	textLeader := Shape{ID: "s1", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: "x", FontSize: 10, Leader: &Segment{X1: 0, Y1: 0, X2: 1, Y2: 1}, Style: testStyle()}
	shortPolyline := Shape{ID: "s1", Type: ShapePolyline, Points: []Point{{X: 0, Y: 0}}, Style: testStyle()}
	emptyBrush := Shape{ID: "s1", Type: ShapeBrush, Points: nil, Style: testStyle()}
	strayText := rectShape("s1")
	strayText.Text = "oops"
	strayPosition := rectShape("s1")
	strayPosition.Position = &Point{X: 1, Y: 1}
	strayRect := Shape{ID: "s1", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: "x", FontSize: 10, Rect: &Rect{Width: 1, Height: 1}, Style: testStyle()}
	labelBadLeader := Shape{ID: "s1", Type: ShapeLabel, Position: &Point{X: 1, Y: 1}, Text: "x", FontSize: 10, Leader: &Segment{X1: 0, Y1: 0, X2: math.NaN(), Y2: 1}, Style: testStyle()}

	cases := []struct {
		name string
		doc  OverlayDocument
	}{
		{"empty document id", OverlayDocument{DocumentID: "  ", Revision: 1}},
		{"revision zero", OverlayDocument{DocumentID: "doc", Revision: 0}},
		{"revision negative", OverlayDocument{DocumentID: "doc", Revision: -3}},
		{"nil style", documentWithShapes("doc", badStyle)},
		{"invalid stroke color", documentWithShapes("doc", badStroke)},
		{"invalid fill color", documentWithShapes("doc", badFill)},
		{"negative stroke width", documentWithShapes("doc", badStrokeWidth)},
		{"opacity out of range", documentWithShapes("doc", badOpacity)},
		{"negative corner radius", documentWithShapes("doc", badCorner)},
		{"zero rect width", documentWithShapes("doc", badRectW)},
		{"negative rect height", documentWithShapes("doc", badRectH)},
		{"non-finite rect coord", documentWithShapes("doc", badRectCoord)},
		{"unsupported type", documentWithShapes("doc", badType)},
		{"zero length line", documentWithShapes("doc", zeroLine)},
		{"zero radius circle", documentWithShapes("doc", zeroCircle)},
		{"negative ellipse radius", documentWithShapes("doc", badEllipse)},
		{"empty text", documentWithShapes("doc", emptyText)},
		{"zero font size", documentWithShapes("doc", zeroFont)},
		{"infinite font size", documentWithShapes("doc", badFont)},
		{"negative max width", documentWithShapes("doc", negMaxWidth)},
		{"leader on text", documentWithShapes("doc", textLeader)},
		{"short polyline", documentWithShapes("doc", shortPolyline)},
		{"empty brush", documentWithShapes("doc", emptyBrush)},
		{"text on rect", documentWithShapes("doc", strayText)},
		{"position on rect", documentWithShapes("doc", strayPosition)},
		{"rect on text", documentWithShapes("doc", strayRect)},
		{"bad label leader", documentWithShapes("doc", labelBadLeader)},
		{"duplicate shape id", documentWithShapes("doc", rectShape("dup"), rectShape("dup"))},
		{"duplicate canvas id", OverlayDocument{DocumentID: "doc", Revision: 1, Canvases: []Canvas{desktopCanvas("c1"), desktopCanvas("c1")}}},
		{"empty canvas id", withCanvas(func(c *Canvas) { c.CanvasID = "" })},
		{"empty monitor id", withCanvas(func(c *Canvas) { c.MonitorID = "" })},
		{"bad anchor kind", withCanvas(func(c *Canvas) { c.Anchor = Anchor{Kind: "screen"} })},
		{"desktop anchor with windowId", withCanvas(func(c *Canvas) { c.Anchor = Anchor{Kind: AnchorKindDesktop, WindowID: 9} })},
		{"desktop anchor with offset", withCanvas(func(c *Canvas) { c.Anchor = Anchor{Kind: AnchorKindDesktop, OffsetX: 1} })},
		{"window anchor without windowId", withCanvas(func(c *Canvas) { c.Anchor = Anchor{Kind: AnchorKindWindow} })},
		{"window anchor negative offset NaN", withCanvas(func(c *Canvas) {
			c.Anchor = Anchor{Kind: AnchorKindWindow, WindowID: 7, OffsetX: math.NaN()}
		})},
	}
	if err := ValidateDocument(base, DefaultLimits()); err != nil {
		t.Fatalf("base document invalid: %v", err)
	}
	for _, tc := range cases {
		err := ValidateDocument(tc.doc, DefaultLimits())
		if err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
			continue
		}
		if !HasCode(err, CodeInvalidDocument) {
			t.Errorf("%s: err = %v (code %q), want %s", tc.name, err, CodeOf(err), CodeInvalidDocument)
		}
	}
}

func TestDefaultLimitsAndEnforcement(t *testing.T) {
	def := DefaultLimits()
	if def.MaxCanvases != 8 || def.MaxShapesPerCanvas != 500 || def.MaxTextBytes != 2048 || def.MaxDocumentBytes != 1<<20 {
		t.Fatalf("unexpected default limits: %+v", def)
	}

	// 9 canvases.
	doc := OverlayDocument{DocumentID: "doc", Revision: 1}
	for i := 0; i < 9; i++ {
		doc.Canvases = append(doc.Canvases, desktopCanvas("c"+strings.Repeat("x", i+1)))
	}
	if err := ValidateDocument(doc, def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("9 canvases err = %v, want limit_exceeded", err)
	}

	// 501 shapes.
	doc = OverlayDocument{DocumentID: "doc", Revision: 1, Canvases: []Canvas{desktopCanvas("c1")}}
	for i := 0; i < 501; i++ {
		doc.Canvases[0].Shapes = append(doc.Canvases[0].Shapes, rectShape(fmt.Sprintf("s%d", i)))
	}
	if err := ValidateDocument(doc, def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("501 shapes err = %v, want limit_exceeded", err)
	}
	// 500 shapes are accepted.
	doc.Canvases[0].Shapes = doc.Canvases[0].Shapes[:500]
	if err := ValidateDocument(doc, def); err != nil {
		t.Errorf("500 shapes rejected: %v", err)
	}

	// Text <= 2 KiB accepted, 2 KiB + 1 rejected.
	textShape := func(text string) Shape {
		return Shape{ID: "t", Type: ShapeText, Position: &Point{X: 1, Y: 2}, Text: text, FontSize: 12, Style: testStyle()}
	}
	if err := ValidateDocument(documentWithShapes("doc", textShape(strings.Repeat("a", 2048))), def); err != nil {
		t.Errorf("2048-byte text rejected: %v", err)
	}
	if err := ValidateDocument(documentWithShapes("doc", textShape(strings.Repeat("a", 2049))), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("2049-byte text err = %v, want limit_exceeded", err)
	}
	if err := ValidateDocument(documentWithShapes("doc", textShape(strings.Repeat("é", 1025))), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("2050-byte multibyte text err = %v, want limit_exceeded", err)
	}

	// Point count limit.
	points := make([]Point, 4097)
	for i := range points {
		points[i] = Point{X: float64(i), Y: 1}
	}
	brush := Shape{ID: "b", Type: ShapeBrush, Points: points, Style: testStyle()}
	if err := ValidateDocument(documentWithShapes("doc", brush), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("4097 brush points err = %v, want limit_exceeded", err)
	}
	poly := Shape{ID: "p", Type: ShapePolyline, Points: points[:4097], Style: testStyle()}
	if err := ValidateDocument(documentWithShapes("doc", poly), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("4097 polyline points err = %v, want limit_exceeded", err)
	}

	// Value limits.
	wide := rectShape("s1")
	wide.Style.StrokeWidth = def.MaxStrokeWidth + 1
	if err := ValidateDocument(documentWithShapes("doc", wide), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("stroke width limit err = %v, want limit_exceeded", err)
	}
	bigFont := textShape("hello")
	bigFont.FontSize = def.MaxFontSize + 1
	if err := ValidateDocument(documentWithShapes("doc", bigFont), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("font size limit err = %v, want limit_exceeded", err)
	}
	far := rectShape("s1")
	far.Rect.X = def.MaxCoordinate + 1
	if err := ValidateDocument(documentWithShapes("doc", far), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("coordinate limit err = %v, want limit_exceeded", err)
	}
	huge := rectShape("s1")
	huge.Rect.Width = def.MaxShapeSize + 1
	if err := ValidateDocument(documentWithShapes("doc", huge), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("shape size limit err = %v, want limit_exceeded", err)
	}
	round := rectShape("s1")
	round.Style.CornerRadius = def.MaxShapeSize + 1
	if err := ValidateDocument(documentWithShapes("doc", round), def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("corner radius limit err = %v, want limit_exceeded", err)
	}

	// Serialized document size limit (default 1 MiB).
	sizeDoc := OverlayDocument{DocumentID: "doc", Revision: 1, Canvases: []Canvas{desktopCanvas("c1")}}
	brushPoints := make([]Point, 4096)
	for i := range brushPoints {
		brushPoints[i] = Point{X: 1, Y: 2}
	}
	for i := 0; i < 20; i++ {
		sizeDoc.Canvases[0].Shapes = append(sizeDoc.Canvases[0].Shapes, Shape{
			ID:     "b" + strings.Repeat("x", i+1),
			Type:   ShapeBrush,
			Points: brushPoints,
			Style:  testStyle(),
		})
	}
	if err := ValidateDocument(sizeDoc, def); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("oversize document err = %v, want limit_exceeded", err)
	}
	small := def
	small.MaxDocumentBytes = 150
	if err := ValidateDocument(documentWithShapes("doc", rectShape("s1")), small); !HasCode(err, CodeLimitExceeded) {
		t.Errorf("small document limit err = %v, want limit_exceeded", err)
	}
}
