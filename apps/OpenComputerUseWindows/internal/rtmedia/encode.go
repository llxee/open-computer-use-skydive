package rtmedia

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
)

// ImageFormat identifies the encoded still-image payload format.
type ImageFormat string

const (
	// FormatJPEG is the default image format.
	FormatJPEG ImageFormat = "jpeg"
	// FormatPNG is the optional lossless image format.
	FormatPNG ImageFormat = "png"
)

// Valid reports whether f is a supported image format.
func (f ImageFormat) Valid() bool {
	return f == FormatJPEG || f == FormatPNG
}

// FrameMeta is the per-frame metadata carried alongside an encoded image. All
// fields are JSON-serializable with camelCase tags; image bytes are never
// included in the JSON representation of EncodedImage/FrameMeta.
type FrameMeta struct {
	FrameID          uint64      `json:"frameId"`
	PtsUs            int64       `json:"ptsUs"`
	CapturedAtUs     int64       `json:"capturedAtUs"`
	GeometryRevision uint64      `json:"geometryRevision"`
	SourceWidth      int         `json:"sourceWidth"`
	SourceHeight     int         `json:"sourceHeight"`
	ImageWidth       int         `json:"imageWidth"`
	ImageHeight      int         `json:"imageHeight"`
	ScalePercent     int         `json:"scalePercent"`
	Format           ImageFormat `json:"format"`
	ByteSize         int         `json:"byteSize"`
	Key              bool        `json:"key"`
	Quality          int         `json:"quality,omitempty"`
	// Additive display-capture geometry: primary-monitor bounds in physical
	// pixels and DPI when supplied by the capture source.
	MonitorLeft   int32 `json:"monitorLeft,omitempty"`
	MonitorTop    int32 `json:"monitorTop,omitempty"`
	MonitorRight  int32 `json:"monitorRight,omitempty"`
	MonitorBottom int32 `json:"monitorBottom,omitempty"`
	DPI           int   `json:"dpi,omitempty"`
}

// EncodedImage is an in-memory encoded frame with metadata. Data is excluded
// from JSON marshaling so image bytes are never accidentally embedded in
// control-plane JSON; dedicated resource/blob transport is expected.
//
// Data may be shared between buffer snapshots and must be treated as immutable
// by callers.
type EncodedImage struct {
	FrameMeta
	Data []byte `json:"-"`
}

// Validate checks that frame metadata and payload are internally consistent.
func (f EncodedImage) Validate() error {
	if f.SourceWidth <= 0 || f.SourceHeight <= 0 {
		return newError(
			CodeInvalidFrame,
			"sourceWidth",
			fmt.Sprintf("source dimensions must be positive, got %dx%d", f.SourceWidth, f.SourceHeight),
			map[string]any{"sourceWidth": f.SourceWidth, "sourceHeight": f.SourceHeight},
		)
	}
	if f.ImageWidth <= 0 || f.ImageHeight <= 0 {
		return newError(
			CodeInvalidFrame,
			"imageWidth",
			fmt.Sprintf("image dimensions must be positive, got %dx%d", f.ImageWidth, f.ImageHeight),
			map[string]any{"imageWidth": f.ImageWidth, "imageHeight": f.ImageHeight},
		)
	}
	if err := ValidateScalePercent(f.ScalePercent); err != nil {
		return err
	}
	if !f.Format.Valid() {
		return newError(
			CodeInvalidFrame,
			"format",
			fmt.Sprintf("unsupported image format %q", f.Format),
			map[string]any{"format": string(f.Format)},
		)
	}
	if f.Quality < 0 || f.Quality > MaxJPEGQuality {
		return newError(
			CodeInvalidFrame,
			"quality",
			fmt.Sprintf("quality %d is outside 0..%d", f.Quality, MaxJPEGQuality),
			map[string]any{"quality": f.Quality},
		)
	}
	if len(f.Data) == 0 {
		return newError(CodeInvalidFrame, "data", "encoded image data is empty", nil)
	}
	if f.ByteSize != len(f.Data) {
		return newError(
			CodeInvalidFrame,
			"byteSize",
			fmt.Sprintf("byteSize %d does not match encoded payload length %d", f.ByteSize, len(f.Data)),
			map[string]any{"byteSize": f.ByteSize, "dataLength": len(f.Data)},
		)
	}
	return nil
}

// EncodeOptions configures EncodeImage/EncodeFrame. The zero value is
// normalized to: JPEG, quality 85, scalePercent 100, no max-dimension cap.
type EncodeOptions struct {
	Format       ImageFormat `json:"format,omitempty"`
	JPEGQuality  int         `json:"jpegQuality,omitempty"`
	ScalePercent int         `json:"scalePercent,omitempty"`
	MaxWidth     int         `json:"maxWidth,omitempty"`
	MaxHeight    int         `json:"maxHeight,omitempty"`
}

// DefaultEncodeOptions returns the default still-image encoding options:
// JPEG quality 85 at scalePercent 100 with no additional dimension cap.
func DefaultEncodeOptions() EncodeOptions {
	return EncodeOptions{
		Format:       FormatJPEG,
		JPEGQuality:  DefaultJPEGQuality,
		ScalePercent: DefaultScalePercent,
	}
}

func (o EncodeOptions) normalized() (EncodeOptions, error) {
	if o.Format == "" {
		o.Format = FormatJPEG
	}
	if !o.Format.Valid() {
		return EncodeOptions{}, newError(
			CodeInvalidEncodeOptions,
			"format",
			fmt.Sprintf("unsupported image format %q", o.Format),
			map[string]any{"format": string(o.Format)},
		)
	}
	if o.JPEGQuality == 0 {
		o.JPEGQuality = DefaultJPEGQuality
	}
	if o.JPEGQuality < MinJPEGQuality || o.JPEGQuality > MaxJPEGQuality {
		return EncodeOptions{}, newError(
			CodeInvalidEncodeOptions,
			"jpegQuality",
			fmt.Sprintf("jpegQuality %d is outside %d..%d", o.JPEGQuality, MinJPEGQuality, MaxJPEGQuality),
			map[string]any{"requested": o.JPEGQuality, "min": MinJPEGQuality, "max": MaxJPEGQuality},
		)
	}
	if o.ScalePercent == 0 {
		o.ScalePercent = DefaultScalePercent
	}
	if err := ValidateScalePercent(o.ScalePercent); err != nil {
		return EncodeOptions{}, err
	}
	if o.MaxWidth < 0 || (o.MaxWidth > 0 && o.MaxWidth < MinDimension) {
		return EncodeOptions{}, newError(
			CodeInvalidEncodeOptions,
			"maxWidth",
			fmt.Sprintf("maxWidth must be 0 or >= %d, got %d", MinDimension, o.MaxWidth),
			map[string]any{"requested": o.MaxWidth},
		)
	}
	if o.MaxHeight < 0 || (o.MaxHeight > 0 && o.MaxHeight < MinDimension) {
		return EncodeOptions{}, newError(
			CodeInvalidEncodeOptions,
			"maxHeight",
			fmt.Sprintf("maxHeight must be 0 or >= %d, got %d", MinDimension, o.MaxHeight),
			map[string]any{"requested": o.MaxHeight},
		)
	}
	return o, nil
}

// EncodeImage scales and encodes img according to opts and returns the encoded
// payload with geometry/format metadata populated. Identity fields (FrameID,
// PtsUs, CapturedAtUs, GeometryRevision, Key) are left zero/false; use
// EncodeFrame to supply them.
func EncodeImage(img image.Image, opts EncodeOptions) (EncodedImage, error) {
	return EncodeFrame(img, FrameMeta{}, opts)
}

// ApplyFrameInvalidation applies a config-change invalidation to frame
// metadata before EncodeFrame/EncodeImage. When invalidation is required (or
// explicitly flags keyframe/geometry bump), Key is set true and
// GeometryRevision is incremented by one so the next encoded/sent frame starts
// a fresh keyframe/geometry epoch.
func ApplyFrameInvalidation(meta FrameMeta, inv FrameInvalidation) FrameMeta {
	if !inv.Required && !inv.Keyframe && !inv.BumpGeometryRevision {
		return meta
	}
	if inv.Required || inv.Keyframe {
		meta.Key = true
	}
	if inv.Required || inv.BumpGeometryRevision {
		meta.GeometryRevision++
	}
	return meta
}

// EncodeFrame scales and encodes img, preserving the identity fields of meta
// (FrameID, PtsUs, CapturedAtUs, GeometryRevision, Key) while overwriting the
// derived fields (SourceWidth/Height, ImageWidth/Height, ScalePercent, Format,
// ByteSize, Quality).
func EncodeFrame(img image.Image, meta FrameMeta, opts EncodeOptions) (EncodedImage, error) {
	if img == nil {
		return EncodedImage{}, newError(CodeInvalidFrame, "image", "image is nil", nil)
	}
	norm, err := opts.normalized()
	if err != nil {
		return EncodedImage{}, err
	}
	bounds := img.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return EncodedImage{}, newError(
			CodeInvalidFrame,
			"image",
			fmt.Sprintf("source image has non-positive dimensions %dx%d", srcW, srcH),
			map[string]any{"sourceWidth": srcW, "sourceHeight": srcH},
		)
	}

	targetW, targetH := ScaleDimensions(srcW, srcH, norm.ScalePercent)
	targetW, targetH = constrainDimensions(targetW, targetH, norm.MaxWidth, norm.MaxHeight)
	scaled := resizeImage(img, targetW, targetH)

	var buf bytes.Buffer
	switch norm.Format {
	case FormatJPEG:
		if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: norm.JPEGQuality}); err != nil {
			return EncodedImage{}, newError(
				CodeEncodeFailed,
				"format",
				fmt.Sprintf("jpeg encode failed: %v", err),
				map[string]any{"format": string(norm.Format)},
			)
		}
	case FormatPNG:
		encoder := png.Encoder{CompressionLevel: png.DefaultCompression}
		if err := encoder.Encode(&buf, scaled); err != nil {
			return EncodedImage{}, newError(
				CodeEncodeFailed,
				"format",
				fmt.Sprintf("png encode failed: %v", err),
				map[string]any{"format": string(norm.Format)},
			)
		}
	default:
		// normalized() already rejects unsupported formats.
		return EncodedImage{}, newError(
			CodeInvalidEncodeOptions,
			"format",
			fmt.Sprintf("unsupported image format %q", norm.Format),
			map[string]any{"format": string(norm.Format)},
		)
	}

	data := buf.Bytes()
	meta.SourceWidth = srcW
	meta.SourceHeight = srcH
	meta.ImageWidth = targetW
	meta.ImageHeight = targetH
	meta.ScalePercent = norm.ScalePercent
	meta.Format = norm.Format
	meta.ByteSize = len(data)
	if norm.Format == FormatJPEG {
		meta.Quality = norm.JPEGQuality
	} else {
		meta.Quality = 0
	}
	return EncodedImage{FrameMeta: meta, Data: data}, nil
}

// constrainDimensions applies optional maximum width/height caps after
// scalePercent, preserving aspect ratio, never upscaling, rounding to even
// dimensions >= 2 and clamping to the caps.
func constrainDimensions(w, h, maxW, maxH int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if maxW <= 0 && maxH <= 0 {
		return w, h
	}
	if (maxW <= 0 || w <= maxW) && (maxH <= 0 || h <= maxH) {
		return w, h
	}
	scale := 1.0
	if maxW > 0 && w > maxW {
		scale = math.Min(scale, float64(maxW)/float64(w))
	}
	if maxH > 0 && h > maxH {
		scale = math.Min(scale, float64(maxH)/float64(h))
	}
	outW := roundEvenFloat(float64(w) * scale)
	outH := roundEvenFloat(float64(h) * scale)
	outW = clampEvenMax(outW, maxW)
	outH = clampEvenMax(outH, maxH)
	return outW, outH
}

func roundEvenFloat(x float64) int {
	out := int(math.RoundToEven(x/2.0)) * 2
	if out < MinDimension {
		out = MinDimension
	}
	return out
}

func clampEvenMax(v, max int) int {
	if max <= 0 || v <= max {
		return v
	}
	v = max
	if v%2 != 0 {
		v--
	}
	if v < MinDimension {
		v = MinDimension
	}
	return v
}

// resizeImage produces an image of exactly dstW x dstH using bilinear
// resampling. It is deterministic, pure stdlib and only used for downscaling.
func resizeImage(src image.Image, dstW, dstH int) image.Image {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW == dstW && srcH == dstH {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*scaleY - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(math.Floor(sy))
		if y0 >= srcH {
			y0 = srcH - 1
		}
		fy := sy - float64(y0)
		y1 := y0 + 1
		if y1 >= srcH {
			y1 = srcH - 1
		}
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*scaleX - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(math.Floor(sx))
			if x0 >= srcW {
				x0 = srcW - 1
			}
			fx := sx - float64(x0)
			x1 := x0 + 1
			if x1 >= srcW {
				x1 = srcW - 1
			}
			c00 := toNRGBA(src.At(b.Min.X+x0, b.Min.Y+y0))
			c10 := toNRGBA(src.At(b.Min.X+x1, b.Min.Y+y0))
			c01 := toNRGBA(src.At(b.Min.X+x0, b.Min.Y+y1))
			c11 := toNRGBA(src.At(b.Min.X+x1, b.Min.Y+y1))
			topR := blendChannel(c00.R, c10.R, fx)
			topG := blendChannel(c00.G, c10.G, fx)
			topB := blendChannel(c00.B, c10.B, fx)
			topA := blendChannel(c00.A, c10.A, fx)
			botR := blendChannel(c01.R, c11.R, fx)
			botG := blendChannel(c01.G, c11.G, fx)
			botB := blendChannel(c01.B, c11.B, fx)
			botA := blendChannel(c01.A, c11.A, fx)
			dst.SetNRGBA(x, y, color.NRGBA{
				R: blendChannel(topR, botR, fy),
				G: blendChannel(topG, botG, fy),
				B: blendChannel(topB, botB, fy),
				A: blendChannel(topA, botA, fy),
			})
		}
	}
	return dst
}

func toNRGBA(c color.Color) color.NRGBA {
	return color.NRGBAModel.Convert(c).(color.NRGBA)
}

func blendChannel(a, b uint8, t float64) uint8 {
	v := float64(a)*(1-t) + float64(b)*t
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
