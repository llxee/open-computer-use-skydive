package overlay

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func ptrInt64(v int64) *int64 { return &v }

func putCanvasOp(c Canvas) Op {
	return Op{Op: OpPut, Canvas: &c}
}

func putShapeOp(canvasID string, s Shape) Op {
	return Op{Op: OpPut, CanvasID: canvasID, Shape: &s}
}

func removeShapeOp(canvasID, shapeID string) Op {
	return Op{Op: OpRemove, CanvasID: canvasID, ShapeID: shapeID}
}

func removeCanvasOp(canvasID string) Op {
	return Op{Op: OpRemove, CanvasID: canvasID}
}

func clearCanvasOp(canvasID string) Op {
	return Op{Op: OpClear, CanvasID: canvasID}
}

func TestServiceAnnotateLifecycle(t *testing.T) {
	svc := NewService()
	state := svc.State()
	if state.DocumentCount != 0 || state.CanvasCount != 0 || state.ShapeCount != 0 {
		t.Fatalf("initial state = %+v", state)
	}
	if state.Cursor.State != CursorIdle || state.Cursor.Visible {
		t.Fatalf("initial cursor = %+v", state.Cursor)
	}

	canvas := desktopCanvas("c1")
	canvasOp := putCanvasOp(canvas)
	ack1, err := svc.Annotate("doc_1", []Op{canvasOp}, ptrInt64(1))
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}
	if ack1.DocumentID != "doc_1" || ack1.Revision != 1 || ack1.CanvasCount != 1 || ack1.ShapeCount != 0 || ack1.OpsHash == "" {
		t.Fatalf("ack1 = %+v", ack1)
	}
	// Idempotent replay returns the exact same ack.
	replay, err := svc.Annotate("doc_1", []Op{canvasOp}, ptrInt64(1))
	if err != nil {
		t.Fatalf("replay create: %v", err)
	}
	if replay != ack1 {
		t.Fatalf("replay ack = %+v, want %+v", replay, ack1)
	}

	shape := rectShape("s1")
	ack2, err := svc.Annotate("doc_1", []Op{putShapeOp("c1", shape)}, ptrInt64(2))
	if err != nil {
		t.Fatalf("put shape: %v", err)
	}
	if ack2.Revision != 2 || ack2.CanvasCount != 1 || ack2.ShapeCount != 1 {
		t.Fatalf("ack2 = %+v", ack2)
	}
	doc, err := svc.Get("doc_1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if doc.Revision != 2 || len(doc.Canvases) != 1 || len(doc.Canvases[0].Shapes) != 1 {
		t.Fatalf("doc after put shape = %+v", doc)
	}
	if !equalShape(doc.Canvases[0].Shapes[0], shape) {
		t.Fatalf("stored shape = %+v, want %+v", doc.Canvases[0].Shapes[0], shape)
	}

	// Upsert same shape id replaces in place.
	updated := rectShape("s1")
	updated.Rect = &Rect{X: 1, Y: 2, Width: 3, Height: 4}
	ack3, err := svc.Annotate("doc_1", []Op{putShapeOp("c1", updated)}, ptrInt64(3))
	if err != nil {
		t.Fatalf("upsert shape: %v", err)
	}
	if ack3.ShapeCount != 1 {
		t.Fatalf("upsert shape count = %d", ack3.ShapeCount)
	}
	doc, _ = svc.Get("doc_1")
	if doc.Canvases[0].Shapes[0].Rect.X != 1 || doc.Canvases[0].Shapes[0].Rect.Width != 3 {
		t.Fatalf("upserted rect = %+v", doc.Canvases[0].Shapes[0].Rect)
	}

	ack4, err := svc.Annotate("doc_1", []Op{putShapeOp("c1", rectShape("s2"))}, ptrInt64(4))
	if err != nil || ack4.ShapeCount != 2 {
		t.Fatalf("second shape ack = %+v, err %v", ack4, err)
	}
	ack5, err := svc.Annotate("doc_1", []Op{removeShapeOp("c1", "s1")}, ptrInt64(5))
	if err != nil || ack5.ShapeCount != 1 {
		t.Fatalf("remove shape ack = %+v, err %v", ack5, err)
	}
	doc, _ = svc.Get("doc_1")
	if len(doc.Canvases[0].Shapes) != 1 || doc.Canvases[0].Shapes[0].ID != "s2" {
		t.Fatalf("shapes after remove = %+v", doc.Canvases[0].Shapes)
	}
	ack6, err := svc.Annotate("doc_1", []Op{removeCanvasOp("c1")}, ptrInt64(6))
	if err != nil || ack6.CanvasCount != 0 || ack6.ShapeCount != 0 {
		t.Fatalf("remove canvas ack = %+v, err %v", ack6, err)
	}
	// Removing a missing canvas is an idempotent no-op that still applies the revision.
	ack7, err := svc.Annotate("doc_1", []Op{removeCanvasOp("missing")}, ptrInt64(7))
	if err != nil || ack7.Revision != 7 {
		t.Fatalf("remove missing canvas ack = %+v, err %v", ack7, err)
	}

	// clear with canvasId keeps canvas metadata but clears shapes; clear
	// without canvasId removes all canvases.
	c2 := desktopCanvas("c2")
	c2.Shapes = []Shape{rectShape("s9")}
	ack8, err := svc.Annotate("doc_1", []Op{putCanvasOp(c2)}, ptrInt64(8))
	if err != nil || ack8.CanvasCount != 1 || ack8.ShapeCount != 1 {
		t.Fatalf("put canvas c2 ack = %+v, err %v", ack8, err)
	}
	ack9, err := svc.Annotate("doc_1", []Op{clearCanvasOp("c2")}, ptrInt64(9))
	if err != nil || ack9.CanvasCount != 1 || ack9.ShapeCount != 0 {
		t.Fatalf("clear canvas ack = %+v, err %v", ack9, err)
	}
	doc, _ = svc.Get("doc_1")
	if len(doc.Canvases) != 1 || doc.Canvases[0].CanvasID != "c2" || len(doc.Canvases[0].Shapes) != 0 {
		t.Fatalf("doc after clear canvas = %+v", doc)
	}
	ack10, err := svc.Annotate("doc_1", []Op{{Op: OpClear}}, ptrInt64(10))
	if err != nil || ack10.CanvasCount != 0 || ack10.ShapeCount != 0 {
		t.Fatalf("clear doc ack = %+v, err %v", ack10, err)
	}

	// Nil expectedRevision auto-allocates current+1.
	ackAuto1, err := svc.Annotate("doc_auto", []Op{canvasOp}, nil)
	if err != nil || ackAuto1.Revision != 1 {
		t.Fatalf("auto create ack = %+v, err %v", ackAuto1, err)
	}
	ackAuto2, err := svc.Annotate("doc_auto", []Op{putShapeOp("c1", rectShape("a1"))}, nil)
	if err != nil || ackAuto2.Revision != 2 || ackAuto2.ShapeCount != 1 {
		t.Fatalf("auto apply ack = %+v, err %v", ackAuto2, err)
	}

	state = svc.State()
	if state.DocumentCount != 2 || state.CanvasCount != 1 || state.ShapeCount != 1 {
		t.Fatalf("state = %+v", state)
	}
	if len(state.Documents) != 2 || state.Documents[0].DocumentID != "doc_1" || state.Documents[1].DocumentID != "doc_auto" {
		t.Fatalf("state document order = %+v", state.Documents)
	}
}

func TestServiceRevisionConflictsAndIdempotency(t *testing.T) {
	svc := NewService()
	canvasOp := putCanvasOp(desktopCanvas("c1"))
	ack1, err := svc.Annotate("doc", []Op{canvasOp}, ptrInt64(1))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if replay, err := svc.Annotate("doc", []Op{canvasOp}, ptrInt64(1)); err != nil || replay != ack1 {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	conflictCurrent := func(name string, err error, want int64) {
		t.Helper()
		if !HasCode(err, CodeRevisionConflict) {
			t.Errorf("%s: err = %v, want revision_conflict", name, err)
			return
		}
		oe, ok := err.(*Error)
		if !ok || oe.CurrentRevision != want {
			t.Errorf("%s: currentRevision = %v, want %d", name, oe, want)
		}
	}

	// Same revision, different ops.
	_, err = svc.Annotate("doc", []Op{putShapeOp("c1", rectShape("s1"))}, ptrInt64(1))
	conflictCurrent("same revision different ops", err, 1)
	// Skipped revision.
	_, err = svc.Annotate("doc", []Op{putShapeOp("c1", rectShape("s1"))}, ptrInt64(3))
	conflictCurrent("skipped revision", err, 1)
	// Zero revision.
	_, err = svc.Annotate("doc", []Op{putShapeOp("c1", rectShape("s1"))}, ptrInt64(0))
	conflictCurrent("zero revision", err, 1)
	// Negative revision.
	_, err = svc.Annotate("doc", []Op{putShapeOp("c1", rectShape("s1"))}, ptrInt64(-2))
	conflictCurrent("negative revision", err, 1)

	op2 := putShapeOp("c1", rectShape("s1"))
	ack2, err := svc.Annotate("doc", []Op{op2}, ptrInt64(2))
	if err != nil || ack2.Revision != 2 {
		t.Fatalf("apply rev2: %+v, %v", ack2, err)
	}
	// Stale revision after advancing.
	_, err = svc.Annotate("doc", []Op{canvasOp}, ptrInt64(1))
	conflictCurrent("stale revision", err, 2)
	// Replay of latest revision with same ops succeeds; different ops conflicts.
	if replay, err := svc.Annotate("doc", []Op{op2}, ptrInt64(2)); err != nil || replay != ack2 {
		t.Fatalf("replay rev2 = %+v, %v", replay, err)
	}
	_, err = svc.Annotate("doc", []Op{putShapeOp("c1", rectShape("s2"))}, ptrInt64(2))
	conflictCurrent("latest revision different ops", err, 2)

	// Unknown document must start at revision 1.
	_, err = svc.Annotate("doc_new", []Op{canvasOp}, ptrInt64(2))
	conflictCurrent("new doc rev2", err, 0)
	if _, err := svc.Get("doc_new"); !HasCode(err, CodeDocumentNotFound) {
		t.Fatalf("new doc should not exist: %v", err)
	}
	if _, err := svc.Annotate("doc_new", []Op{canvasOp}, nil); err != nil {
		t.Fatalf("nil auto-create: %v", err)
	}
	if _, err := svc.Annotate("doc_new", []Op{canvasOp}, ptrInt64(3)); !HasCode(err, CodeRevisionConflict) {
		t.Fatalf("auto-created update rev3 err = %v", err)
	}

	// Clear advances the revision and invalidates the old replay.
	clearRes, err := svc.Clear(ClearRequest{DocumentID: "doc", Revision: ptrInt64(3)})
	if err != nil || clearRes.Revision != 3 {
		t.Fatalf("clear: %+v, %v", clearRes, err)
	}
	_, err = svc.Annotate("doc", []Op{op2}, ptrInt64(2))
	conflictCurrent("stale after clear", err, 3)
}

func TestServiceValidationAndTransactionalErrors(t *testing.T) {
	svc := NewService()
	if _, err := svc.Annotate("doc", []Op{putCanvasOp(desktopCanvas("c1"))}, ptrInt64(1)); err != nil {
		t.Fatalf("setup: %v", err)
	}

	invalidShape := rectShape("bad")
	invalidShape.Rect.Width = 0
	both := Op{Op: OpPut, CanvasID: "c1", Canvas: ptrCanvas(desktopCanvas("c2")), Shape: ptrShape(rectShape("s"))}
	cases := []struct {
		name string
		ops  []Op
		rev  *int64
		code string
	}{
		{"invalid shape width", []Op{putShapeOp("c1", invalidShape)}, ptrInt64(2), CodeInvalidDocument},
		{"put shape unknown canvas", []Op{putShapeOp("nope", rectShape("s1"))}, ptrInt64(2), CodeInvalidOperation},
		{"put canvas and shape", []Op{both}, ptrInt64(2), CodeInvalidOperation},
		{"put neither canvas nor shape", []Op{{Op: OpPut, CanvasID: "c1"}}, ptrInt64(2), CodeInvalidOperation},
		{"put shape with shapeId", []Op{{Op: OpPut, CanvasID: "c1", Shape: ptrShape(rectShape("s1")), ShapeID: "s1"}}, ptrInt64(2), CodeInvalidOperation},
		{"put canvas id mismatch", []Op{{Op: OpPut, CanvasID: "x", Canvas: ptrCanvas(desktopCanvas("c1"))}}, ptrInt64(2), CodeInvalidOperation},
		{"remove without canvasId", []Op{{Op: OpRemove}}, ptrInt64(2), CodeInvalidOperation},
		{"remove with payload", []Op{{Op: OpRemove, CanvasID: "c1", Shape: ptrShape(rectShape("s1"))}}, ptrInt64(2), CodeInvalidOperation},
		{"clear with shapeId", []Op{{Op: OpClear, ShapeID: "s1"}}, ptrInt64(2), CodeInvalidOperation},
		{"clear with payload", []Op{{Op: OpClear, Canvas: ptrCanvas(desktopCanvas("c1"))}}, ptrInt64(2), CodeInvalidOperation},
		{"unknown op", []Op{{Op: "move", CanvasID: "c1"}}, ptrInt64(2), CodeInvalidOperation},
		{"empty ops", nil, ptrInt64(2), CodeInvalidOperation},
		{"empty document id", []Op{clearCanvasOp("c1")}, ptrInt64(2), CodeInvalidDocument},
	}
	for _, tc := range cases {
		docID := "doc"
		if tc.name == "empty document id" {
			docID = "  "
		}
		_, err := svc.Annotate(docID, tc.ops, tc.rev)
		if !HasCode(err, tc.code) {
			t.Errorf("%s: err = %v (code %q), want %s", tc.name, err, CodeOf(err), tc.code)
		}
		doc, gerr := svc.Get("doc")
		if gerr != nil || doc.Revision != 1 || len(doc.Canvases) != 1 || len(doc.Canvases[0].Shapes) != 0 {
			t.Fatalf("%s: document mutated on error: %+v (err %v)", tc.name, doc, gerr)
		}
	}

	// New document creation is transactional too.
	if _, err := svc.Annotate("bad_doc", []Op{putCanvasOp(desktopCanvas("c1")), putShapeOp("c1", invalidShape)}, ptrInt64(1)); !HasCode(err, CodeInvalidDocument) {
		t.Fatalf("new doc invalid err = %v", err)
	}
	if _, err := svc.Get("bad_doc"); !HasCode(err, CodeDocumentNotFound) {
		t.Fatalf("bad_doc should not exist: %v", err)
	}

	// Text limit through ops.
	longText := Shape{ID: "t", Type: ShapeText, Position: &Point{X: 1, Y: 1}, Text: strings.Repeat("x", 2049), FontSize: 12, Style: testStyle()}
	if _, err := svc.Annotate("doc", []Op{putShapeOp("c1", longText)}, ptrInt64(2)); !HasCode(err, CodeLimitExceeded) {
		t.Fatalf("long text err = %v, want limit_exceeded", err)
	}
	doc, _ := svc.Get("doc")
	if doc.Revision != 1 || len(doc.Canvases[0].Shapes) != 0 {
		t.Fatalf("doc mutated by limit error: %+v", doc)
	}

	// Shape count limit is enforced without clearing existing content.
	smallShapes := DefaultLimits()
	smallShapes.MaxShapesPerCanvas = 2
	svc2 := NewServiceWithConfig(ServiceConfig{Limits: &smallShapes})
	if _, err := svc2.Annotate("d", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("setup svc2: %v", err)
	}
	if _, err := svc2.Annotate("d", []Op{putShapeOp("c1", rectShape("s1")), putShapeOp("c1", rectShape("s2"))}, nil); err != nil {
		t.Fatalf("two shapes: %v", err)
	}
	if _, err := svc2.Annotate("d", []Op{putShapeOp("c1", rectShape("s3"))}, nil); !HasCode(err, CodeLimitExceeded) {
		t.Fatalf("third shape err = %v, want limit_exceeded", err)
	}
	// Upserting an existing shape still works at the limit.
	if _, err := svc2.Annotate("d", []Op{putShapeOp("c1", rectShape("s1"))}, nil); err != nil {
		t.Fatalf("upsert at limit: %v", err)
	}
	doc, _ = svc2.Get("d")
	if doc.Revision != 3 || len(doc.Canvases[0].Shapes) != 2 {
		t.Fatalf("svc2 doc after limit = rev %d shapes %d", doc.Revision, len(doc.Canvases[0].Shapes))
	}

	// Canvas limit.
	smallCanvas := DefaultLimits()
	smallCanvas.MaxCanvases = 1
	svc3 := NewServiceWithConfig(ServiceConfig{Limits: &smallCanvas})
	if _, err := svc3.Annotate("d", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("setup svc3: %v", err)
	}
	if _, err := svc3.Annotate("d", []Op{putCanvasOp(desktopCanvas("c2"))}, nil); !HasCode(err, CodeLimitExceeded) {
		t.Fatalf("second canvas err = %v, want limit_exceeded", err)
	}
	if doc, _ := svc3.Get("d"); doc.Revision != 1 || len(doc.Canvases) != 1 {
		t.Fatalf("svc3 doc mutated: %+v", doc)
	}

	// Serialized document limit.
	smallBytes := DefaultLimits()
	smallBytes.MaxDocumentBytes = 256
	svc4 := NewServiceWithConfig(ServiceConfig{Limits: &smallBytes})
	if _, err := svc4.Annotate("d", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("empty canvas should fit 256 bytes: %v", err)
	}
	if _, err := svc4.Annotate("d", []Op{putShapeOp("c1", rectShape("s1"))}, nil); !HasCode(err, CodeLimitExceeded) {
		t.Fatalf("doc size limit err = %v, want limit_exceeded", err)
	}
	if doc, _ := svc4.Get("d"); doc.Revision != 1 || len(doc.Canvases[0].Shapes) != 0 {
		t.Fatalf("svc4 doc mutated: %+v", doc)
	}
	// Oversized new document creation fails and is not stored.
	if _, err := svc4.Annotate("big", []Op{putCanvasOp(desktopCanvas("c1")), putShapeOp("c1", rectShape("s1"))}, nil); !HasCode(err, CodeLimitExceeded) {
		t.Fatalf("oversized new doc err = %v, want limit_exceeded", err)
	}
	if _, err := svc4.Get("big"); !HasCode(err, CodeDocumentNotFound) {
		t.Fatalf("oversized doc should not exist: %v", err)
	}
}

func ptrCanvas(c Canvas) *Canvas { return &c }
func ptrShape(s Shape) *Shape    { return &s }

func TestServiceClear(t *testing.T) {
	svc := NewService()
	c1 := desktopCanvas("c1")
	c1.Shapes = []Shape{rectShape("s1")}
	if _, err := svc.Annotate("doc_a", []Op{putCanvasOp(c1)}, nil); err != nil {
		t.Fatalf("setup doc_a: %v", err)
	}
	if _, err := svc.Annotate("doc_b", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("setup doc_b: %v", err)
	}

	if _, err := svc.Clear(ClearRequest{DocumentID: "missing"}); !HasCode(err, CodeDocumentNotFound) {
		t.Fatalf("clear missing err = %v", err)
	}
	if _, err := svc.Clear(ClearRequest{}); !HasCode(err, CodeInvalidOperation) {
		t.Fatalf("clear empty request err = %v", err)
	}
	if _, err := svc.Clear(ClearRequest{All: true, DocumentID: "doc_a"}); !HasCode(err, CodeInvalidOperation) {
		t.Fatalf("clear all+doc err = %v", err)
	}
	if _, err := svc.Clear(ClearRequest{All: true, Revision: ptrInt64(2)}); !HasCode(err, CodeInvalidOperation) {
		t.Fatalf("clear all+revision err = %v", err)
	}
	if _, err := svc.Clear(ClearRequest{DocumentID: "doc_a", Revision: ptrInt64(5)}); !HasCode(err, CodeRevisionConflict) || err.(*Error).CurrentRevision != 1 {
		t.Fatalf("clear wrong revision err = %v", err)
	}
	if doc, _ := svc.Get("doc_a"); doc.Revision != 1 || len(doc.Canvases) != 1 {
		t.Fatalf("doc_a mutated by failed clear: %+v", doc)
	}

	res, err := svc.Clear(ClearRequest{DocumentID: "doc_a", Revision: ptrInt64(2)})
	if err != nil || res.Revision != 2 || res.DocumentID != "doc_a" || res.DocumentsCleared != 1 {
		t.Fatalf("clear cas = %+v, %v", res, err)
	}
	if doc, _ := svc.Get("doc_a"); doc.Revision != 2 || len(doc.Canvases) != 0 {
		t.Fatalf("doc_a after clear = %+v", doc)
	}

	res, err = svc.Clear(ClearRequest{DocumentID: "doc_a"})
	if err != nil || res.Revision != 3 {
		t.Fatalf("clear auto revision = %+v, %v", res, err)
	}

	res, err = svc.Clear(ClearRequest{All: true})
	if err != nil {
		t.Fatalf("clear all: %v", err)
	}
	if !res.All || res.DocumentsCleared != 2 || res.DocumentRevisions["doc_a"] != 4 || res.DocumentRevisions["doc_b"] != 2 {
		t.Fatalf("clear all result = %+v", res)
	}
	docA, _ := svc.Get("doc_a")
	docB, _ := svc.Get("doc_b")
	if docA.Revision != 4 || len(docA.Canvases) != 0 || docB.Revision != 2 || len(docB.Canvases) != 0 {
		t.Fatalf("docs after clear all = %+v / %+v", docA, docB)
	}

	// commandId idempotency.
	req := ClearRequest{CommandID: "cmd-1", DocumentID: "doc_a"}
	first, err := svc.Clear(req)
	if err != nil || first.Revision != 5 {
		t.Fatalf("first clear cmd = %+v, %v", first, err)
	}
	second, err := svc.Clear(req)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("replayed clear cmd = %+v, %v; want %+v", second, err, first)
	}
	if doc, _ := svc.Get("doc_a"); doc.Revision != 5 {
		t.Fatalf("replayed clear bumped revision to %d", doc.Revision)
	}
	if _, err := svc.Clear(ClearRequest{CommandID: "cmd-1", DocumentID: "doc_b"}); !HasCode(err, CodeInvalidOperation) {
		t.Fatalf("commandId reuse err = %v, want invalid_operation", err)
	}

	// Cached map results are deep-copied.
	allReq := ClearRequest{CommandID: "cmd-all", All: true}
	allFirst, err := svc.Clear(allReq)
	if err != nil {
		t.Fatalf("clear all cmd: %v", err)
	}
	allFirst.DocumentRevisions["doc_a"] = 999
	allSecond, err := svc.Clear(allReq)
	if err != nil {
		t.Fatalf("clear all replay: %v", err)
	}
	if allSecond.DocumentRevisions["doc_a"] != 6 || allSecond.DocumentRevisions["doc_b"] != 3 {
		t.Fatalf("cached result mutated: %+v", allSecond)
	}

	// Clear all on an empty service.
	empty := NewService()
	emptyRes, err := empty.Clear(ClearRequest{All: true})
	if err != nil || emptyRes.DocumentsCleared != 0 || emptyRes.DocumentRevisions != nil {
		t.Fatalf("empty clear all = %+v, %v", emptyRes, err)
	}
}

func TestServiceStateSummaryAndDeepCopy(t *testing.T) {
	svc := NewService()
	fill := "#80FFEE00"
	brush := Shape{
		ID:     "secret-brush",
		Type:   ShapeBrush,
		Points: []Point{{X: 1, Y: 2}, {X: 3, Y: 4}},
		Style:  &Style{Stroke: "#FF3B30", Fill: &fill, StrokeWidth: 2, Opacity: 1},
	}
	text := Shape{ID: "t1", Type: ShapeText, Position: &Point{X: 5, Y: 6}, Text: "SECRET_TEXT_MARKER", FontSize: 12, Style: testStyle()}
	canvas := desktopCanvas("c1")
	canvas.Shapes = []Shape{brush, text}
	if _, err := svc.Annotate("doc_b", []Op{putCanvasOp(canvas)}, nil); err != nil {
		t.Fatalf("setup doc_b: %v", err)
	}
	if _, err := svc.Annotate("doc_a", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("setup doc_a: %v", err)
	}

	// Caller-side mutation after Annotate must not affect stored data.
	brush.Points[0].X = 999
	*brush.Style.Fill = "#000000"
	canvas.Shapes[0] = rectShape("mutated")

	doc, err := svc.Get("doc_b")
	if err != nil {
		t.Fatalf("get doc_b: %v", err)
	}
	stored := doc.Canvases[0].Shapes[0]
	if stored.Points[0].X != 1 || *stored.Style.Fill != "#80FFEE00" {
		t.Fatalf("stored shape aliased caller input: %+v", stored)
	}
	if doc.Canvases[0].Shapes[1].Text != "SECRET_TEXT_MARKER" {
		t.Fatalf("text shape lost: %+v", doc.Canvases[0].Shapes[1])
	}

	// Get returns a deep copy.
	doc.Canvases[0].Shapes[0].Points[0].X = 777
	doc.Canvases[0].Shapes[1].Text = "CHANGED"
	*doc.Canvases[0].Shapes[0].Style.Fill = "#111111"
	again, _ := svc.Get("doc_b")
	if again.Canvases[0].Shapes[0].Points[0].X != 1 || again.Canvases[0].Shapes[1].Text != "SECRET_TEXT_MARKER" || *again.Canvases[0].Shapes[0].Style.Fill != "#80FFEE00" {
		t.Fatalf("Get is not deep-copy safe: %+v", again)
	}

	state := svc.State()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	if strings.Contains(string(raw), "SECRET_TEXT_MARKER") || strings.Contains(string(raw), "secret-brush") {
		t.Fatalf("state leaked document content: %s", raw)
	}
	if state.DocumentCount != 2 || state.CanvasCount != 2 || state.ShapeCount != 2 {
		t.Fatalf("state counts = %+v", state)
	}
	if len(state.Documents) != 2 || state.Documents[0].DocumentID != "doc_a" || state.Documents[1].Revision != 1 {
		t.Fatalf("state documents = %+v", state.Documents)
	}
	if state.Limits.MaxCanvases != 8 || state.Limits.MaxShapesPerCanvas != 500 {
		t.Fatalf("state limits = %+v", state.Limits)
	}
	if _, err := svc.Get("nope"); !HasCode(err, CodeDocumentNotFound) {
		t.Fatalf("get missing err = %v", err)
	}
}

func TestServiceTurnEndedAndSessionCleanup(t *testing.T) {
	svc := NewServiceWithConfig(ServiceConfig{Cursor: CursorConfig{IdleTimeoutMs: 500}})
	c1 := desktopCanvas("c1")
	c1.Shapes = []Shape{rectShape("s1")}
	if _, err := svc.Annotate("doc_a", []Op{putCanvasOp(c1)}, nil); err != nil {
		t.Fatalf("setup doc_a: %v", err)
	}
	if _, err := svc.Annotate("doc_b", []Op{putCanvasOp(c1)}, nil); err != nil {
		t.Fatalf("setup doc_b: %v", err)
	}
	if _, err := svc.CursorMove(CursorMoveRequest{X: 1000, Y: 0, DurationMs: 1000}); err != nil {
		t.Fatalf("cursor move: %v", err)
	}
	svc.Cursor().Advance(300 * time.Millisecond)
	before := svc.Cursor().State()
	if before.State != CursorMoving || !before.Visible {
		t.Fatalf("cursor before turn ended = %+v", before)
	}

	turn := svc.TurnEnded()
	if turn.ClearedDocuments != 2 || turn.DocumentRevisions["doc_a"] != 2 || turn.DocumentRevisions["doc_b"] != 2 {
		t.Fatalf("turn ended result = %+v", turn)
	}
	if turn.Cursor.State != CursorIdle || turn.Cursor.Visible || turn.Cursor.Position != before.Position {
		t.Fatalf("turn ended cursor = %+v, before %+v", turn.Cursor, before)
	}
	if err := svc.Cursor().Wait(context.Background()); err != ErrCursorStopped {
		t.Fatalf("wait after turn ended = %v, want ErrCursorStopped", err)
	}
	for _, id := range []string{"doc_a", "doc_b"} {
		doc, err := svc.Get(id)
		if err != nil || doc.Revision != 2 || len(doc.Canvases) != 0 {
			t.Fatalf("doc %s after turn ended = %+v, %v", id, doc, err)
		}
	}
	// Session remains usable and next revision continues from the bumped revision.
	if _, err := svc.Annotate("doc_a", []Op{putCanvasOp(desktopCanvas("c1"))}, ptrInt64(3)); err != nil {
		t.Fatalf("annotate after turn ended: %v", err)
	}
	// Move to the stopped position: zero distance settles immediately.
	if _, err := svc.CursorMove(CursorMoveRequest{X: before.Position.X, Y: before.Position.Y}); err != nil {
		t.Fatalf("zero-distance move after turn ended: %v", err)
	}
	if snap := svc.Cursor().State(); snap.State != CursorIdle || !snap.Visible || snap.Position != before.Position {
		t.Fatalf("zero-distance move after turn ended = %+v", snap)
	}
	if _, err := svc.CursorMove(CursorMoveRequest{X: 500, Y: 0, DurationMs: 1000}); err != nil {
		t.Fatalf("second cursor move: %v", err)
	}
	svc.Cursor().Advance(200 * time.Millisecond)
	if snap := svc.Cursor().State(); !snap.Visible {
		t.Fatalf("cursor should be visible before cleanup: %+v", snap)
	}

	cleanup := svc.SessionCleanup()
	if cleanup.RemovedDocuments != 2 || cleanup.Cursor.State != CursorIdle || cleanup.Cursor.Visible ||
		cleanup.Cursor.Position != (Point{}) || cleanup.Cursor.MoveID != 0 {
		t.Fatalf("session cleanup = %+v", cleanup)
	}
	state := svc.State()
	if state.DocumentCount != 0 || state.CanvasCount != 0 || state.ShapeCount != 0 || state.Cursor.Position != (Point{}) {
		t.Fatalf("state after cleanup = %+v", state)
	}
	if _, err := svc.Get("doc_a"); !HasCode(err, CodeDocumentNotFound) {
		t.Fatalf("doc_a after cleanup err = %v", err)
	}
	// Event loop is reusable after cleanup.
	if _, err := svc.Annotate("fresh", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("annotate after cleanup: %v", err)
	}
	if err := svc.Cursor().Wait(context.Background()); err != nil {
		t.Fatalf("wait after cleanup = %v", err)
	}
}

func TestServiceTurnEndedInvalidatesClearCommandCache(t *testing.T) {
	svc := NewService()
	c1 := desktopCanvas("c1")
	c1.Shapes = []Shape{rectShape("s1")}
	if _, err := svc.Annotate("doc_a", []Op{putCanvasOp(c1)}, nil); err != nil {
		t.Fatalf("setup doc_a: %v", err)
	}
	if _, err := svc.Annotate("doc_b", []Op{putCanvasOp(desktopCanvas("c1"))}, nil); err != nil {
		t.Fatalf("setup doc_b: %v", err)
	}
	req := ClearRequest{CommandID: "cmd-turn", DocumentID: "doc_a"}
	first, err := svc.Clear(req)
	if err != nil || first.Revision != 2 {
		t.Fatalf("first clear = %+v, %v", first, err)
	}
	replay, err := svc.Clear(req)
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatalf("clear replay before TurnEnded = %+v, %v", replay, err)
	}
	reuseReq := ClearRequest{CommandID: "cmd-reuse", DocumentID: "doc_b"}
	if _, err := svc.Clear(reuseReq); err != nil {
		t.Fatalf("setup cmd-reuse: %v", err)
	}

	turn := svc.TurnEnded()
	if turn.DocumentRevisions["doc_a"] != 3 || turn.DocumentRevisions["doc_b"] != 3 {
		t.Fatalf("turn ended result = %+v", turn)
	}

	// The cached result refers to the old revision and must not be replayed
	// after TurnEnded; the command executes against the new revision instead.
	after, err := svc.Clear(req)
	if err != nil {
		t.Fatalf("clear after TurnEnded: %v", err)
	}
	if after.Revision != 4 || after.DocumentID != "doc_a" || after.CommandID != "cmd-turn" {
		t.Fatalf("clear after TurnEnded = %+v, want revision 4", after)
	}
	if doc, _ := svc.Get("doc_a"); doc.Revision != 4 {
		t.Fatalf("doc_a revision after clear = %d, want 4", doc.Revision)
	}
	// A command ID cached before TurnEnded is reusable with a different
	// request after the cache reset.
	reuse, err := svc.Clear(ClearRequest{CommandID: "cmd-reuse", DocumentID: "doc_a"})
	if err != nil {
		t.Fatalf("reuse commandId after TurnEnded: %v", err)
	}
	if reuse.Revision != 5 || reuse.DocumentID != "doc_a" {
		t.Fatalf("reused commandId result = %+v, want doc_a revision 5", reuse)
	}
}

func TestServiceConcurrentAccess(t *testing.T) {
	svc := NewService()
	if _, err := svc.Annotate("doc", []Op{putCanvasOp(desktopCanvas("c1"))}, ptrInt64(1)); err != nil {
		t.Fatalf("setup: %v", err)
	}

	// Exactly one writer wins a contested revision.
	const contenders = 8
	results := make(chan error, contenders)
	var wg sync.WaitGroup
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			shape := rectShape(fmt.Sprintf("race-%d", i))
			_, err := svc.Annotate("doc", []Op{putShapeOp("c1", shape)}, ptrInt64(2))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	successes := 0
	conflicts := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case HasCode(err, CodeRevisionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent annotate error: %v", err)
		}
	}
	if successes != 1 || conflicts != contenders-1 {
		t.Fatalf("contested revision successes=%d conflicts=%d", successes, conflicts)
	}

	// Concurrent readers while a writer applies sequential revisions.
	const updates = 40
	stop := make(chan struct{})
	readErr := make(chan error, 4)
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				state := svc.State()
				if state.DocumentCount != 1 {
					select {
					case readErr <- fmt.Errorf("unexpected document count %d", state.DocumentCount):
					default:
					}
					return
				}
				doc, err := svc.Get("doc")
				if err != nil {
					select {
					case readErr <- err:
					default:
					}
					return
				}
				if doc.Revision < 2 {
					select {
					case readErr <- fmt.Errorf("unexpected revision %d", doc.Revision):
					default:
					}
					return
				}
			}
		}()
	}
	for i := 0; i < updates; i++ {
		shape := rectShape(fmt.Sprintf("seq-%d", i))
		if _, err := svc.Annotate("doc", []Op{putShapeOp("c1", shape)}, nil); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("sequential annotate %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
	close(readErr)
	for err := range readErr {
		t.Fatalf("concurrent reader error: %v", err)
	}
	doc, err := svc.Get("doc")
	if err != nil {
		t.Fatalf("final get: %v", err)
	}
	if doc.Revision != 2+updates || len(doc.Canvases[0].Shapes) != updates+1 {
		t.Fatalf("final doc rev=%d shapes=%d", doc.Revision, len(doc.Canvases[0].Shapes))
	}
}
