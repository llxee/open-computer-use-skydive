package overlay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// OpType enumerates overlay.annotate operations.
type OpType string

const (
	OpPut    OpType = "put"
	OpRemove OpType = "remove"
	OpClear  OpType = "clear"
)

// Op is one annotation mutation.
//
//   - put with Canvas: upsert the full canvas (including its shapes) by
//     CanvasID; replaces an existing canvas in place or appends a new one.
//   - put with CanvasID+Shape: upsert the shape by Shape.ID inside an existing
//     canvas; replaces in place or appends.
//   - remove with CanvasID (+ optional ShapeID): remove one shape, or remove
//     the canvas when ShapeID is empty. Missing targets are a no-op.
//   - clear: remove all canvases when CanvasID is empty, or clear all shapes of
//     the named canvas while keeping the canvas metadata.
type Op struct {
	Op       OpType  `json:"op"`
	CanvasID string  `json:"canvasId,omitempty"`
	Canvas   *Canvas `json:"canvas,omitempty"`
	Shape    *Shape  `json:"shape,omitempty"`
	ShapeID  string  `json:"shapeId,omitempty"`
}

func validateOpStructure(op Op, index int) *Error {
	field := fmt.Sprintf("ops[%d]", index)
	switch op.Op {
	case OpPut:
		if (op.Canvas == nil) == (op.Shape == nil) {
			return newError(CodeInvalidOperation, field, "put requires exactly one of canvas or shape")
		}
		if op.ShapeID != "" {
			return newError(CodeInvalidOperation, field+".shapeId", "put must not set shapeId")
		}
		if op.Canvas != nil {
			if op.CanvasID != "" && op.CanvasID != op.Canvas.CanvasID {
				return newError(CodeInvalidOperation, field+".canvasId", "canvasId does not match canvas.canvasId")
			}
			return nil
		}
		if op.CanvasID == "" {
			return newError(CodeInvalidOperation, field+".canvasId", "put shape requires canvasId")
		}
		return nil
	case OpRemove:
		if op.Canvas != nil || op.Shape != nil {
			return newError(CodeInvalidOperation, field, "remove must not include canvas or shape payloads")
		}
		if op.CanvasID == "" {
			return newError(CodeInvalidOperation, field+".canvasId", "remove requires canvasId")
		}
		return nil
	case OpClear:
		if op.Canvas != nil || op.Shape != nil || op.ShapeID != "" {
			return newError(CodeInvalidOperation, field, "clear must not include canvas, shape or shapeId")
		}
		return nil
	default:
		return newError(CodeInvalidOperation, field+".op", "op must be put, remove or clear")
	}
}

func findCanvasIndex(doc *OverlayDocument, canvasID string) int {
	for i := range doc.Canvases {
		if doc.Canvases[i].CanvasID == canvasID {
			return i
		}
	}
	return -1
}

func applyOps(doc *OverlayDocument, ops []Op, limits Limits) *Error {
	for i, op := range ops {
		field := fmt.Sprintf("ops[%d]", i)
		if err := validateOpStructure(op, i); err != nil {
			return err
		}
		switch op.Op {
		case OpPut:
			if op.Canvas != nil {
				if err := validateCanvas(op.Canvas, limits, field+".canvas"); err != nil {
					return err
				}
				canvas := op.Canvas.Clone()
				if idx := findCanvasIndex(doc, canvas.CanvasID); idx >= 0 {
					doc.Canvases[idx] = canvas
				} else {
					if len(doc.Canvases) >= limits.MaxCanvases {
						return newErrorf(CodeLimitExceeded, field+".canvas", "canvas count exceeds %d", limits.MaxCanvases)
					}
					doc.Canvases = append(doc.Canvases, canvas)
				}
				continue
			}
			// put shape
			if err := validateShape(op.Shape, limits, field+".shape"); err != nil {
				return err
			}
			idx := findCanvasIndex(doc, op.CanvasID)
			if idx < 0 {
				return newError(CodeInvalidOperation, field+".canvasId", "canvas not found")
			}
			shape := op.Shape.Clone()
			canvas := &doc.Canvases[idx]
			replaced := false
			for si := range canvas.Shapes {
				if canvas.Shapes[si].ID == shape.ID {
					canvas.Shapes[si] = shape
					replaced = true
					break
				}
			}
			if !replaced {
				if len(canvas.Shapes) >= limits.MaxShapesPerCanvas {
					return newErrorf(CodeLimitExceeded, field+".shape", "shape count exceeds %d", limits.MaxShapesPerCanvas)
				}
				canvas.Shapes = append(canvas.Shapes, shape)
			}

		case OpRemove:
			idx := findCanvasIndex(doc, op.CanvasID)
			if idx < 0 {
				continue // idempotent no-op
			}
			if op.ShapeID == "" {
				doc.Canvases = append(doc.Canvases[:idx], doc.Canvases[idx+1:]...)
				continue
			}
			canvas := &doc.Canvases[idx]
			for si := range canvas.Shapes {
				if canvas.Shapes[si].ID == op.ShapeID {
					canvas.Shapes = append(canvas.Shapes[:si], canvas.Shapes[si+1:]...)
					break
				}
			}

		case OpClear:
			if op.CanvasID == "" {
				doc.Canvases = nil
				continue
			}
			if idx := findCanvasIndex(doc, op.CanvasID); idx >= 0 {
				doc.Canvases[idx].Shapes = nil
			}
		}
	}
	return nil
}

func hashOps(ops []Op) (string, *Error) {
	raw, err := json.Marshal(ops)
	if err != nil {
		return "", newError(CodeInvalidDocument, "ops", "operations cannot be serialized")
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
