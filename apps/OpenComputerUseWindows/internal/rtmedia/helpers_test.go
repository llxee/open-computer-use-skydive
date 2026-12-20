package rtmedia_test

import (
	"errors"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

type fakeClock struct {
	nowUs int64
}

func (c *fakeClock) NowUs() int64 {
	return c.nowUs
}

func assertErrorCode(t *testing.T, err error, want string) *rtmedia.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", want)
	}
	var rtErr *rtmedia.Error
	if !errors.As(err, &rtErr) {
		t.Fatalf("expected *rtmedia.Error, got %T: %v", err, err)
	}
	if rtErr.Code != want {
		t.Fatalf("expected error code %s, got %s (%v)", want, rtErr.Code, err)
	}
	if got := rtmedia.ErrorCode(err); got != want {
		t.Fatalf("ErrorCode() = %q, want %q", got, want)
	}
	if !errors.Is(err, &rtmedia.Error{Code: want}) {
		t.Fatalf("errors.Is should match code %s", want)
	}
	return rtErr
}

func testBufferConfig(minFps, maxImages, maxBytes, maxAgeMs int) rtmedia.BufferConfig {
	return rtmedia.BufferConfig{
		BufferMinFps:    minFps,
		MaxBufferImages: maxImages,
		MaxBufferBytes:  maxBytes,
		MaxFrameAgeMs:   maxAgeMs,
	}
}

func testWindowBufferConfig(minFps, maxImages, maxBytes, maxAgeMs, historyWindowMs int) rtmedia.BufferConfig {
	cfg := testBufferConfig(minFps, maxImages, maxBytes, maxAgeMs)
	cfg.HistoryWindowMs = historyWindowMs
	return cfg
}

func testFrame(id uint64, capturedAtUs int64, size int) rtmedia.EncodedImage {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(id + uint64(i))
	}
	return rtmedia.EncodedImage{
		FrameMeta: rtmedia.FrameMeta{
			FrameID:          id,
			PtsUs:            capturedAtUs,
			CapturedAtUs:     capturedAtUs,
			GeometryRevision: 1,
			SourceWidth:      1920,
			SourceHeight:     1200,
			ImageWidth:       960,
			ImageHeight:      600,
			ScalePercent:     50,
			Format:           rtmedia.FormatJPEG,
			ByteSize:         size,
			Quality:          85,
		},
		Data: data,
	}
}

func frameIDs(frames []rtmedia.EncodedImage) []uint64 {
	out := make([]uint64, len(frames))
	for i, f := range frames {
		out[i] = f.FrameID
	}
	return out
}

func equalIDs(got []rtmedia.EncodedImage, want ...uint64) bool {
	gotIDs := frameIDs(got)
	if len(gotIDs) != len(want) {
		return false
	}
	for i := range want {
		if gotIDs[i] != want[i] {
			return false
		}
	}
	return true
}
