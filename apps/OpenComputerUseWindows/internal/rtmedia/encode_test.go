package rtmedia_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func gradientImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / maxInt(w-1, 1)),
				G: uint8((y * 255) / maxInt(h-1, 1)),
				B: uint8((x + y) % 256),
				A: 255,
			})
		}
	}
	return img
}

func pseudoRandomImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(0x9e3779b9)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state = state*1664525 + 1013904223
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(state >> 24),
				G: uint8(state >> 16),
				B: uint8(state >> 8),
				A: 255,
			})
		}
	}
	return img
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func TestEncodeImageJPEGScale50(t *testing.T) {
	img := gradientImage(1920, 1200)
	opts := rtmedia.DefaultEncodeOptions()
	opts.ScalePercent = 50
	enc, err := rtmedia.EncodeImage(img, opts)
	if err != nil {
		t.Fatalf("EncodeImage: %v", err)
	}
	if enc.SourceWidth != 1920 || enc.SourceHeight != 1200 {
		t.Fatalf("source dims = %dx%d, want 1920x1200", enc.SourceWidth, enc.SourceHeight)
	}
	if enc.ImageWidth != 960 || enc.ImageHeight != 600 {
		t.Fatalf("image dims = %dx%d, want 960x600", enc.ImageWidth, enc.ImageHeight)
	}
	if enc.ScalePercent != 50 {
		t.Fatalf("scalePercent = %d, want 50", enc.ScalePercent)
	}
	if enc.Format != rtmedia.FormatJPEG {
		t.Fatalf("format = %q, want jpeg", enc.Format)
	}
	if enc.Quality != rtmedia.DefaultJPEGQuality {
		t.Fatalf("quality = %d, want %d", enc.Quality, rtmedia.DefaultJPEGQuality)
	}
	if enc.ByteSize != len(enc.Data) || len(enc.Data) == 0 {
		t.Fatalf("byteSize = %d, len(data) = %d", enc.ByteSize, len(enc.Data))
	}
	if enc.Key || enc.FrameID != 0 || enc.PtsUs != 0 || enc.CapturedAtUs != 0 || enc.GeometryRevision != 0 {
		t.Fatalf("EncodeImage should not invent identity fields: %+v", enc.FrameMeta)
	}
	if err := enc.Validate(); err != nil {
		t.Fatalf("encoded frame failed Validate: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(enc.Data))
	if err != nil {
		t.Fatalf("jpeg.DecodeConfig: %v", err)
	}
	if cfg.Width != 960 || cfg.Height != 600 {
		t.Fatalf("decoded JPEG dims = %dx%d, want 960x600", cfg.Width, cfg.Height)
	}
}

func TestEncodeFramePreservesIdentityAndPNG(t *testing.T) {
	img := gradientImage(640, 400)
	meta := rtmedia.FrameMeta{
		FrameID:          42,
		PtsUs:            123456,
		CapturedAtUs:     654321,
		GeometryRevision: 7,
		Key:              true,
	}
	opts := rtmedia.EncodeOptions{
		Format:       rtmedia.FormatPNG,
		ScalePercent: 25,
	}
	enc, err := rtmedia.EncodeFrame(img, meta, opts)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	if enc.FrameID != 42 || enc.PtsUs != 123456 || enc.CapturedAtUs != 654321 || enc.GeometryRevision != 7 || !enc.Key {
		t.Fatalf("identity fields not preserved: %+v", enc.FrameMeta)
	}
	if enc.ImageWidth != 160 || enc.ImageHeight != 100 {
		t.Fatalf("PNG dims = %dx%d, want 160x100", enc.ImageWidth, enc.ImageHeight)
	}
	if enc.Format != rtmedia.FormatPNG || enc.Quality != 0 {
		t.Fatalf("format/quality = %q/%d, want png/0", enc.Format, enc.Quality)
	}
	if enc.ByteSize != len(enc.Data) || len(enc.Data) == 0 {
		t.Fatalf("byteSize mismatch: %d vs %d", enc.ByteSize, len(enc.Data))
	}
	if err := enc.Validate(); err != nil {
		t.Fatalf("encoded PNG failed Validate: %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(enc.Data))
	if err != nil {
		t.Fatalf("png.DecodeConfig: %v", err)
	}
	if cfg.Width != 160 || cfg.Height != 100 {
		t.Fatalf("decoded PNG dims = %dx%d, want 160x100", cfg.Width, cfg.Height)
	}
}

func TestEncodeFrameWithConfigInvalidation(t *testing.T) {
	img := gradientImage(128, 96)
	meta := rtmedia.FrameMeta{
		FrameID:          11,
		PtsUs:            1000,
		CapturedAtUs:     2000,
		GeometryRevision: 3,
		Key:              false,
	}
	inv := rtmedia.FrameInvalidation{
		Required:             true,
		Token:                7,
		ConfigVersion:        2,
		Keyframe:             true,
		BumpGeometryRevision: true,
	}
	updated := rtmedia.ApplyFrameInvalidation(meta, inv)
	if !updated.Key || updated.GeometryRevision != 4 {
		t.Fatalf("updated meta = %+v, want key=true geometryRevision=4", updated)
	}
	enc, err := rtmedia.EncodeFrame(img, updated, rtmedia.DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	if !enc.Key || enc.GeometryRevision != 4 || enc.FrameID != 11 || enc.PtsUs != 1000 || enc.CapturedAtUs != 2000 {
		t.Fatalf("encoded invalidation metadata not preserved: %+v", enc.FrameMeta)
	}
	if err := enc.Validate(); err != nil {
		t.Fatalf("encoded frame invalid: %v", err)
	}
	if noop := rtmedia.ApplyFrameInvalidation(meta, rtmedia.FrameInvalidation{}); noop != meta {
		t.Fatalf("zero invalidation changed metadata: %+v", noop)
	}
}

func TestEncodeJPEGQualityAffectsSize(t *testing.T) {
	img := pseudoRandomImage(128, 128)
	lowOpts := rtmedia.DefaultEncodeOptions()
	lowOpts.JPEGQuality = 10
	low, err := rtmedia.EncodeImage(img, lowOpts)
	if err != nil {
		t.Fatalf("low quality encode: %v", err)
	}
	highOpts := rtmedia.DefaultEncodeOptions()
	highOpts.JPEGQuality = 95
	high, err := rtmedia.EncodeImage(img, highOpts)
	if err != nil {
		t.Fatalf("high quality encode: %v", err)
	}
	if low.Quality != 10 || high.Quality != 95 {
		t.Fatalf("quality metadata = %d/%d, want 10/95", low.Quality, high.Quality)
	}
	if high.ByteSize <= low.ByteSize {
		t.Fatalf("expected q95 (%d bytes) > q10 (%d bytes)", high.ByteSize, low.ByteSize)
	}
}

func TestEncodeMaxDimensions(t *testing.T) {
	img := gradientImage(1000, 500)
	cases := []struct {
		name  string
		img   image.Image
		maxW  int
		maxH  int
		wantW int
		wantH int
	}{
		{"both caps", img, 400, 400, 400, 200},
		{"height cap only", img, 0, 100, 200, 100},
		{"odd cap rounds to even", img, 301, 0, 300, 150},
		{"no upscale", gradientImage(200, 100), 400, 400, 200, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := rtmedia.DefaultEncodeOptions()
			opts.JPEGQuality = 40
			opts.MaxWidth = tc.maxW
			opts.MaxHeight = tc.maxH
			enc, err := rtmedia.EncodeImage(tc.img, opts)
			if err != nil {
				t.Fatalf("EncodeImage: %v", err)
			}
			if enc.ImageWidth != tc.wantW || enc.ImageHeight != tc.wantH {
				t.Fatalf("dims = %dx%d, want %dx%d", enc.ImageWidth, enc.ImageHeight, tc.wantW, tc.wantH)
			}
			if enc.ImageWidth%2 != 0 || enc.ImageHeight%2 != 0 {
				t.Fatalf("dims not even: %dx%d", enc.ImageWidth, enc.ImageHeight)
			}
			if tc.maxW > 0 && enc.ImageWidth > tc.maxW {
				t.Fatalf("width %d exceeds maxWidth %d", enc.ImageWidth, tc.maxW)
			}
			if tc.maxH > 0 && enc.ImageHeight > tc.maxH {
				t.Fatalf("height %d exceeds maxHeight %d", enc.ImageHeight, tc.maxH)
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(enc.Data))
			if err != nil {
				t.Fatalf("jpeg.DecodeConfig: %v", err)
			}
			if cfg.Width != tc.wantW || cfg.Height != tc.wantH {
				t.Fatalf("decoded dims = %dx%d, want %dx%d", cfg.Width, cfg.Height, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestEncodeOptionsValidation(t *testing.T) {
	img := gradientImage(16, 16)
	if _, err := rtmedia.EncodeImage(nil, rtmedia.DefaultEncodeOptions()); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidFrame {
		t.Fatalf("nil image error = %v, want %s", err, rtmedia.CodeInvalidFrame)
	}
	cases := []struct {
		name string
		opts rtmedia.EncodeOptions
		code string
	}{
		{"bad format", rtmedia.EncodeOptions{Format: "webp"}, rtmedia.CodeInvalidEncodeOptions},
		{"quality too high", rtmedia.EncodeOptions{Format: rtmedia.FormatJPEG, JPEGQuality: 101}, rtmedia.CodeInvalidEncodeOptions},
		{"quality negative", rtmedia.EncodeOptions{Format: rtmedia.FormatJPEG, JPEGQuality: -1}, rtmedia.CodeInvalidEncodeOptions},
		{"scale off grid", rtmedia.EncodeOptions{ScalePercent: 12}, rtmedia.CodeInvalidScalePercent},
		{"scale too low", rtmedia.EncodeOptions{ScalePercent: 5}, rtmedia.CodeInvalidScalePercent},
		{"max width too small", rtmedia.EncodeOptions{MaxWidth: 1}, rtmedia.CodeInvalidEncodeOptions},
		{"max height negative", rtmedia.EncodeOptions{MaxHeight: -2}, rtmedia.CodeInvalidEncodeOptions},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rtmedia.EncodeImage(img, tc.opts)
			assertErrorCode(t, err, tc.code)
		})
	}

	// Zero-value options normalize to JPEG q85 scale 100.
	enc, err := rtmedia.EncodeImage(img, rtmedia.EncodeOptions{})
	if err != nil {
		t.Fatalf("zero options encode: %v", err)
	}
	if enc.Format != rtmedia.FormatJPEG || enc.Quality != rtmedia.DefaultJPEGQuality || enc.ScalePercent != 100 {
		t.Fatalf("zero options normalized incorrectly: %+v", enc.FrameMeta)
	}
	if enc.ImageWidth != 16 || enc.ImageHeight != 16 {
		t.Fatalf("zero options dims = %dx%d, want 16x16", enc.ImageWidth, enc.ImageHeight)
	}
}

func TestFrameMetaJSONAndValidation(t *testing.T) {
	img := gradientImage(64, 48)
	meta := rtmedia.FrameMeta{
		FrameID:          9,
		PtsUs:            1000,
		CapturedAtUs:     2000,
		GeometryRevision: 3,
		Key:              true,
	}
	enc, err := rtmedia.EncodeFrame(img, meta, rtmedia.DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	raw, err := json.Marshal(enc)
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal frame: %v", err)
	}
	for _, key := range []string{
		"frameId", "ptsUs", "capturedAtUs", "geometryRevision",
		"sourceWidth", "sourceHeight", "imageWidth", "imageHeight",
		"scalePercent", "format", "byteSize", "key",
	} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("frame JSON missing %q: %s", key, raw)
		}
	}
	for _, bad := range []string{"data", "Data", "frame_id", "captured_at_us"} {
		if _, ok := decoded[bad]; ok {
			t.Fatalf("frame JSON must not contain %q: %s", bad, raw)
		}
	}

	valid := testFrame(1, 500, 32)

	cases := []struct {
		name   string
		mutate func(*rtmedia.EncodedImage)
		code   string
	}{
		{"zero source width", func(f *rtmedia.EncodedImage) { f.SourceWidth = 0 }, rtmedia.CodeInvalidFrame},
		{"zero image height", func(f *rtmedia.EncodedImage) { f.ImageHeight = 0 }, rtmedia.CodeInvalidFrame},
		{"invalid scale", func(f *rtmedia.EncodedImage) { f.ScalePercent = 12 }, rtmedia.CodeInvalidScalePercent},
		{"invalid format", func(f *rtmedia.EncodedImage) { f.Format = "webp" }, rtmedia.CodeInvalidFrame},
		{"invalid quality", func(f *rtmedia.EncodedImage) { f.Quality = 101 }, rtmedia.CodeInvalidFrame},
		{"empty data", func(f *rtmedia.EncodedImage) { f.Data = nil; f.ByteSize = 0 }, rtmedia.CodeInvalidFrame},
		{"byte size mismatch", func(f *rtmedia.EncodedImage) { f.ByteSize = 99 }, rtmedia.CodeInvalidFrame},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := valid
			tc.mutate(&f)
			assertErrorCode(t, f.Validate(), tc.code)
		})
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid test frame should pass Validate: %v", err)
	}
}
