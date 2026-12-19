package helperipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func buildRawFrame(magic []byte, version, frameType, flags uint16, seq uint64, declaredLen uint32, payload []byte) []byte {
	frame := make([]byte, OuterHeaderSize+len(payload))
	copy(frame[0:4], magic)
	binary.LittleEndian.PutUint16(frame[4:6], version)
	binary.LittleEndian.PutUint16(frame[6:8], frameType)
	binary.LittleEndian.PutUint16(frame[8:10], flags)
	binary.LittleEndian.PutUint64(frame[10:18], seq)
	binary.LittleEndian.PutUint32(frame[18:22], declaredLen)
	copy(frame[OuterHeaderSize:], payload)
	return frame
}

func TestEncodeDecodeFrameRoundTrip(t *testing.T) {
	payload := []byte(`{"hello":"world"}`)
	frame, err := EncodeFrame(FrameTypeControl, 7, payload)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	if len(frame) != OuterHeaderSize+len(payload) {
		t.Fatalf("frame length = %d, want %d", len(frame), OuterHeaderSize+len(payload))
	}
	if string(frame[0:4]) != ControlMagic {
		t.Fatalf("magic = %q, want %q", frame[0:4], ControlMagic)
	}
	if got := binary.LittleEndian.Uint16(frame[4:6]); got != 1 {
		t.Fatalf("version = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint16(frame[6:8]); got != FrameTypeControl {
		t.Fatalf("type = %d, want %d", got, FrameTypeControl)
	}
	if got := binary.LittleEndian.Uint16(frame[8:10]); got != 0 {
		t.Fatalf("flags = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint64(frame[10:18]); got != 7 {
		t.Fatalf("seq = %d, want 7", got)
	}
	if got := binary.LittleEndian.Uint32(frame[18:22]); got != uint32(len(payload)) {
		t.Fatalf("len = %d, want %d", got, len(payload))
	}

	gotType, gotSeq, gotPayload, err := DecodeFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if gotType != FrameTypeControl || gotSeq != 7 || !bytes.Equal(gotPayload, payload) {
		t.Fatalf("decoded = (%d, %d, %q), want (%d, 7, %q)", gotType, gotSeq, gotPayload, FrameTypeControl, payload)
	}
}

func TestEncodeFrameControlMaxPayloadBoundary(t *testing.T) {
	payload := bytes.Repeat([]byte{'a'}, MaxControlPayloadBytes)
	frame, err := EncodeFrame(FrameTypeControl, 1, payload)
	if err != nil {
		t.Fatalf("EncodeFrame max control payload: %v", err)
	}
	gotType, gotSeq, gotPayload, err := DecodeFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("DecodeFrame max control payload: %v", err)
	}
	if gotType != FrameTypeControl || gotSeq != 1 || len(gotPayload) != MaxControlPayloadBytes {
		t.Fatalf("unexpected decode result: type=%d seq=%d len=%d", gotType, gotSeq, len(gotPayload))
	}
}

func TestEncodeFrameErrors(t *testing.T) {
	if _, err := EncodeFrame(99, 1, nil); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrBadFrameType) {
		t.Fatalf("bad type error = %v", err)
	}
	if _, err := EncodeFrame(FrameTypeControl, 0, nil); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrSequence) {
		t.Fatalf("zero seq error = %v", err)
	}
	if _, err := EncodeFrame(FrameTypeControl, 1, make([]byte, MaxControlPayloadBytes+1)); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized control error = %v", err)
	}
	if _, err := EncodeFrame(FrameTypeMedia, 1, make([]byte, MaxMediaPayloadBytes+1)); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized media error = %v", err)
	}
}

func TestDecodeFrameErrors(t *testing.T) {
	validPayload := []byte("payload")

	// Clean EOF on an empty stream is reported as io.EOF, not a protocol error.
	if _, _, _, err := DecodeFrame(bytes.NewReader(nil)); !errors.Is(err, io.EOF) {
		t.Fatalf("empty stream err = %v, want io.EOF", err)
	}
	if _, _, _, err := DecodeFrame(bytes.NewReader(nil)); errors.Is(err, ErrProtocol) {
		t.Fatalf("clean EOF must not be ErrProtocol")
	}

	tests := []struct {
		name     string
		frame    []byte
		wantErr  error
		exactEOF bool
	}{
		{
			name:     "bad magic",
			frame:    buildRawFrame([]byte("OCUX"), 1, FrameTypeControl, 0, 1, uint32(len(validPayload)), validPayload),
			wantErr:  ErrBadMagic,
			exactEOF: false,
		},
		{
			name:     "bad version",
			frame:    buildRawFrame([]byte(ControlMagic), 2, FrameTypeControl, 0, 1, uint32(len(validPayload)), validPayload),
			wantErr:  ErrUnsupportedVersion,
			exactEOF: false,
		},
		{
			name:     "bad type zero",
			frame:    buildRawFrame([]byte(ControlMagic), 1, 0, 0, 1, uint32(len(validPayload)), validPayload),
			wantErr:  ErrBadFrameType,
			exactEOF: false,
		},
		{
			name:     "bad type four",
			frame:    buildRawFrame([]byte(ControlMagic), 1, 4, 0, 1, uint32(len(validPayload)), validPayload),
			wantErr:  ErrBadFrameType,
			exactEOF: false,
		},
		{
			name:     "bad flags",
			frame:    buildRawFrame([]byte(ControlMagic), 1, FrameTypeControl, 1, 1, uint32(len(validPayload)), validPayload),
			wantErr:  ErrBadFlags,
			exactEOF: false,
		},
		{
			name:     "zero seq",
			frame:    buildRawFrame([]byte(ControlMagic), 1, FrameTypeControl, 0, 0, uint32(len(validPayload)), validPayload),
			wantErr:  ErrSequence,
			exactEOF: false,
		},
		{
			name:     "control length over limit",
			frame:    buildRawFrame([]byte(ControlMagic), 1, FrameTypeControl, 0, 1, MaxControlPayloadBytes+1, nil),
			wantErr:  ErrFrameTooLarge,
			exactEOF: false,
		},
		{
			name:     "media length over limit",
			frame:    buildRawFrame([]byte(ControlMagic), 1, FrameTypeMedia, 0, 1, MaxMediaPayloadBytes+1, nil),
			wantErr:  ErrFrameTooLarge,
			exactEOF: false,
		},
		{
			name:     "truncated header",
			frame:    buildRawFrame([]byte(ControlMagic), 1, FrameTypeControl, 0, 1, uint32(len(validPayload)), validPayload)[:10],
			wantErr:  ErrTruncated,
			exactEOF: false,
		},
		{
			name:     "truncated payload",
			frame:    buildRawFrame([]byte(ControlMagic), 1, FrameTypeControl, 0, 1, 100, validPayload[:3]),
			wantErr:  ErrTruncated,
			exactEOF: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, err := DecodeFrame(bytes.NewReader(tc.frame))
			if err == nil {
				t.Fatalf("DecodeFrame succeeded, want error")
			}
			if !errors.Is(err, ErrProtocol) {
				t.Fatalf("error %v does not wrap ErrProtocol", err)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error %v does not match %v", err, tc.wantErr)
			}
		})
	}
}

func TestDecodeFrameSequentialStream(t *testing.T) {
	f1, err := EncodeFrame(FrameTypeControl, 1, []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	f2, err := EncodeFrame(FrameTypeControl, 2, []byte("two"))
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(append(f1, f2...))
	_, seq, payload, err := DecodeFrame(r)
	if err != nil || seq != 1 || string(payload) != "one" {
		t.Fatalf("first frame = (%d, %q, %v)", seq, payload, err)
	}
	_, seq, payload, err = DecodeFrame(r)
	if err != nil || seq != 2 || string(payload) != "two" {
		t.Fatalf("second frame = (%d, %q, %v)", seq, payload, err)
	}
	if _, _, _, err := DecodeFrame(r); !errors.Is(err, io.EOF) {
		t.Fatalf("end err = %v, want io.EOF", err)
	}
}

func TestSampleRoundTripAndHeaderLayout(t *testing.T) {
	annexB := []byte{0, 0, 0, 1, 0x65, 0x88, 0x99}
	in := Sample{
		FrameSeq:       42,
		PtsUs:          123456,
		CaptureStartUs: 100000,
		EncodeDoneUs:   110000,
		Width:          1920,
		Height:         1080,
		IsKeyframe:     true,
		Flags:          1,
		SizeBytes:      uint32(len(annexB)),
		DroppedFrames:  3,
		AnnexB:         annexB,
	}
	payload, err := EncodeSample(in)
	if err != nil {
		t.Fatalf("EncodeSample: %v", err)
	}
	if len(payload) != MediaHeaderSize+len(annexB) {
		t.Fatalf("payload len = %d, want %d", len(payload), MediaHeaderSize+len(annexB))
	}
	if got := binary.LittleEndian.Uint64(payload[0:8]); got != in.FrameSeq {
		t.Fatalf("offset 0 frameSeq = %d", got)
	}
	if got := binary.LittleEndian.Uint64(payload[8:16]); got != in.PtsUs {
		t.Fatalf("offset 8 ptsUs = %d", got)
	}
	if got := binary.LittleEndian.Uint64(payload[16:24]); got != in.CaptureStartUs {
		t.Fatalf("offset 16 captureStartUs = %d", got)
	}
	if got := binary.LittleEndian.Uint64(payload[24:32]); got != in.EncodeDoneUs {
		t.Fatalf("offset 24 encodeDoneUs = %d", got)
	}
	if got := binary.LittleEndian.Uint32(payload[32:36]); got != in.Width {
		t.Fatalf("offset 32 width = %d", got)
	}
	if got := binary.LittleEndian.Uint32(payload[36:40]); got != in.Height {
		t.Fatalf("offset 36 height = %d", got)
	}
	if payload[40] != 1 {
		t.Fatalf("offset 40 isKeyframe = %d, want 1", payload[40])
	}
	if payload[41] != 1 {
		t.Fatalf("offset 41 flags = %d, want 1", payload[41])
	}
	if got := binary.LittleEndian.Uint16(payload[42:44]); got != 0 {
		t.Fatalf("offset 42 reserved = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(payload[44:48]); got != uint32(len(annexB)) {
		t.Fatalf("offset 44 sizeBytes = %d, want %d", got, len(annexB))
	}
	if got := binary.LittleEndian.Uint64(payload[48:56]); got != in.DroppedFrames {
		t.Fatalf("offset 48 droppedFrames = %d", got)
	}
	if !bytes.Equal(payload[56:], annexB) {
		t.Fatalf("annex-b tail = %x, want %x", payload[56:], annexB)
	}

	out, err := DecodeSample(payload)
	if err != nil {
		t.Fatalf("DecodeSample: %v", err)
	}
	if out.FrameSeq != in.FrameSeq || out.PtsUs != in.PtsUs ||
		out.CaptureStartUs != in.CaptureStartUs || out.EncodeDoneUs != in.EncodeDoneUs ||
		out.Width != in.Width || out.Height != in.Height ||
		out.IsKeyframe != in.IsKeyframe || out.Flags != 1 || out.SizeBytes != uint32(len(annexB)) ||
		out.DroppedFrames != in.DroppedFrames || !bytes.Equal(out.AnnexB, annexB) {
		t.Fatalf("round trip mismatch: %+v", out)
	}
}

func TestDecodeSampleManualLayout(t *testing.T) {
	au := []byte{0x00, 0x00, 0x00, 0x01, 0x41}
	payload := make([]byte, MediaHeaderSize+len(au))
	binary.LittleEndian.PutUint64(payload[0:8], 11)
	binary.LittleEndian.PutUint64(payload[8:16], 22)
	binary.LittleEndian.PutUint64(payload[16:24], 33)
	binary.LittleEndian.PutUint64(payload[24:32], 44)
	binary.LittleEndian.PutUint32(payload[32:36], 640)
	binary.LittleEndian.PutUint32(payload[36:40], 480)
	payload[40] = 0
	payload[41] = 0
	copy(payload[44:48], []byte{byte(len(au)), 0, 0, 0})
	binary.LittleEndian.PutUint64(payload[48:56], 55)
	copy(payload[56:], au)

	s, err := DecodeSample(payload)
	if err != nil {
		t.Fatalf("DecodeSample: %v", err)
	}
	if s.FrameSeq != 11 || s.PtsUs != 22 || s.CaptureStartUs != 33 || s.EncodeDoneUs != 44 ||
		s.Width != 640 || s.Height != 480 || s.IsKeyframe || s.Flags != 0 ||
		s.SizeBytes != uint32(len(au)) || s.DroppedFrames != 55 || !bytes.Equal(s.AnnexB, au) {
		t.Fatalf("manual sample mismatch: %+v", s)
	}
}

func TestSampleEncodeConsistencyAndDefaults(t *testing.T) {
	// SizeBytes == 0 is derived from len(AnnexB).
	out, err := EncodeSample(Sample{AnnexB: []byte{1, 2, 3}})
	if err != nil {
		t.Fatalf("EncodeSample auto size: %v", err)
	}
	s, err := DecodeSample(out)
	if err != nil {
		t.Fatalf("DecodeSample: %v", err)
	}
	if s.SizeBytes != 3 {
		t.Fatalf("sizeBytes = %d, want 3", s.SizeBytes)
	}

	// Encode forces wire flags bit0 to IsKeyframe.
	out, err = EncodeSample(Sample{IsKeyframe: true, Flags: 0, AnnexB: []byte{1}})
	if err != nil {
		t.Fatalf("EncodeSample keyframe: %v", err)
	}
	s, err = DecodeSample(out)
	if err != nil || !s.IsKeyframe || s.Flags != 1 {
		t.Fatalf("keyframe flags = %+v, err=%v", s, err)
	}
	out, err = EncodeSample(Sample{IsKeyframe: false, Flags: 1, AnnexB: []byte{1}})
	if err != nil {
		t.Fatalf("EncodeSample non-keyframe: %v", err)
	}
	s, err = DecodeSample(out)
	if err != nil || s.IsKeyframe || s.Flags != 0 {
		t.Fatalf("non-keyframe flags = %+v, err=%v", s, err)
	}
}

func TestSampleErrors(t *testing.T) {
	valid := make([]byte, MediaHeaderSize+2)
	valid[0] = 1
	binary.LittleEndian.PutUint32(valid[44:48], 2)

	checkDecode := func(name string, payload []byte, want error) {
		t.Helper()
		_, err := DecodeSample(payload)
		if err == nil {
			t.Fatalf("%s: DecodeSample succeeded, want error", name)
		}
		if !errors.Is(err, ErrProtocol) {
			t.Fatalf("%s: error %v does not wrap ErrProtocol", name, err)
		}
		if want != nil && !errors.Is(err, want) {
			t.Fatalf("%s: error %v does not match %v", name, err, want)
		}
	}

	checkDecode("short header", make([]byte, MediaHeaderSize-1), ErrBadSample)

	// Truncated annex-b vs declared size.
	truncated := append([]byte(nil), valid[:MediaHeaderSize+1]...)
	checkDecode("payload length mismatch", truncated, ErrBadSample)

	// Extra trailing bytes.
	extra := append(append([]byte(nil), valid...), 0x00)
	checkDecode("extra trailing bytes", extra, ErrBadSample)

	// Huge sizeBytes.
	huge := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(huge[44:48], 0xFFFFFFFF)
	checkDecode("huge sizeBytes", huge, ErrFrameTooLarge)

	// Reserved non-zero.
	reserved := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint16(reserved[42:44], 1)
	checkDecode("reserved non-zero", reserved, ErrBadSample)

	// isKeyframe byte 1 but flags bit0 clear.
	disagree1 := append([]byte(nil), valid...)
	disagree1[40] = 1
	disagree1[41] = 0
	checkDecode("keyframe byte without flag", disagree1, ErrBadSample)

	// isKeyframe byte 0 but flags bit0 set.
	disagree2 := append([]byte(nil), valid...)
	disagree2[40] = 0
	disagree2[41] = 1
	checkDecode("keyframe flag without byte", disagree2, ErrBadSample)

	// Invalid isKeyframe byte and unknown flag bits.
	badByte := append([]byte(nil), valid...)
	badByte[40] = 2
	badByte[41] = 1
	checkDecode("isKeyframe value 2", badByte, ErrBadSample)

	badFlags := append([]byte(nil), valid...)
	badFlags[40] = 0
	badFlags[41] = 0x02
	checkDecode("unknown flag bit", badFlags, ErrBadSample)

	// Encode errors.
	if _, err := EncodeSample(Sample{SizeBytes: 5, AnnexB: []byte{1, 2}}); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrBadSample) {
		t.Fatalf("EncodeSample size mismatch error = %v", err)
	}
	if _, err := EncodeSample(Sample{Flags: 0x02, AnnexB: []byte{1}}); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrBadSample) {
		t.Fatalf("EncodeSample unknown flags error = %v", err)
	}
	if _, err := EncodeSample(Sample{AnnexB: make([]byte, MaxMediaPayloadBytes-MediaHeaderSize+1)}); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("EncodeSample oversized annex-b error = %v", err)
	}
}

func TestGeneratePipeNames(t *testing.T) {
	control, media, err := GeneratePipeNames(1234)
	if err != nil {
		t.Fatalf("GeneratePipeNames: %v", err)
	}
	if control == media {
		t.Fatal("control and media pipe names must differ")
	}
	if !strings.HasPrefix(control, `\\.\pipe\ocu-helper-1234-`) || !strings.HasSuffix(control, "-control") {
		t.Fatalf("unexpected control pipe name %q", control)
	}
	if !strings.HasPrefix(media, `\\.\pipe\ocu-helper-1234-`) || !strings.HasSuffix(media, "-media") {
		t.Fatalf("unexpected media pipe name %q", media)
	}
	control2, media2, err := GeneratePipeNames(1234)
	if err != nil {
		t.Fatal(err)
	}
	if control2 == control || media2 == media {
		t.Fatal("pipe names should be randomized per call")
	}
}

func validTestImageSample() ImageSample {
	return ImageSample{
		FrameID:          42,
		PtsUs:            1000,
		CapturedAtUs:     1100,
		GeometryRevision: 3,
		SourceWidth:      1920,
		SourceHeight:     1200,
		ImageWidth:       960,
		ImageHeight:      600,
		MonitorLeft:      -10,
		MonitorTop:       20,
		MonitorRight:     1910,
		MonitorBottom:    1220,
		DPI:              120,
		ScalePercent:     50,
		Format:           ImageFormatJPEG,
		Quality:          85,
		DroppedImages:    7,
		Data:             []byte{0xFF, 0xD8, 0xFF, 0xD9},
	}
}

func TestImageSampleRoundTripAndHeaderLayout(t *testing.T) {
	sample := validTestImageSample()
	payload, err := EncodeImageSample(sample)
	if err != nil {
		t.Fatalf("EncodeImageSample: %v", err)
	}
	if len(payload) != ImageHeaderSize+len(sample.Data) {
		t.Fatalf("payload len = %d, want %d", len(payload), ImageHeaderSize+len(sample.Data))
	}
	if binary.LittleEndian.Uint64(payload[0:8]) != 42 ||
		binary.LittleEndian.Uint64(payload[8:16]) != 1000 ||
		binary.LittleEndian.Uint64(payload[16:24]) != 1100 ||
		binary.LittleEndian.Uint64(payload[24:32]) != 3 ||
		binary.LittleEndian.Uint32(payload[32:36]) != 1920 ||
		binary.LittleEndian.Uint32(payload[36:40]) != 1200 ||
		binary.LittleEndian.Uint32(payload[40:44]) != 960 ||
		binary.LittleEndian.Uint32(payload[44:48]) != 600 {
		t.Fatalf("image header integer fields do not match layout")
	}
	if int32(binary.LittleEndian.Uint32(payload[48:52])) != -10 ||
		int32(binary.LittleEndian.Uint32(payload[52:56])) != 20 ||
		int32(binary.LittleEndian.Uint32(payload[56:60])) != 1910 ||
		int32(binary.LittleEndian.Uint32(payload[60:64])) != 1220 ||
		binary.LittleEndian.Uint32(payload[64:68]) != 120 {
		t.Fatalf("image header monitor/dpi fields do not match layout")
	}
	if binary.LittleEndian.Uint16(payload[68:70]) != 50 || payload[70] != ImageFormatJPEG || payload[71] != 85 {
		t.Fatalf("image header scale/format/quality mismatch")
	}
	if binary.LittleEndian.Uint32(payload[72:76]) != 7 ||
		binary.LittleEndian.Uint32(payload[76:80]) != uint32(len(sample.Data)) ||
		binary.LittleEndian.Uint32(payload[80:84]) != 0 ||
		binary.LittleEndian.Uint32(payload[84:88]) != 0 {
		t.Fatalf("image header counts/flags/reserved mismatch")
	}
	decoded, err := DecodeImageSample(payload)
	if err != nil {
		t.Fatalf("DecodeImageSample: %v", err)
	}
	if decoded.FrameID != sample.FrameID || decoded.PtsUs != sample.PtsUs ||
		decoded.CapturedAtUs != sample.CapturedAtUs || decoded.GeometryRevision != sample.GeometryRevision ||
		decoded.SourceWidth != sample.SourceWidth || decoded.SourceHeight != sample.SourceHeight ||
		decoded.ImageWidth != sample.ImageWidth || decoded.ImageHeight != sample.ImageHeight ||
		decoded.MonitorLeft != sample.MonitorLeft || decoded.MonitorTop != sample.MonitorTop ||
		decoded.MonitorRight != sample.MonitorRight || decoded.MonitorBottom != sample.MonitorBottom ||
		decoded.DPI != sample.DPI || decoded.ScalePercent != sample.ScalePercent ||
		decoded.Format != sample.Format || decoded.Quality != sample.Quality ||
		decoded.DroppedImages != sample.DroppedImages || !bytes.Equal(decoded.Data, sample.Data) {
		t.Fatalf("decoded image sample mismatch: %+v", decoded)
	}

	// Outer frame type 3 is valid up to MaxImagePayloadBytes.
	frame, err := EncodeFrame(FrameTypeImage, 9, payload)
	if err != nil {
		t.Fatalf("EncodeFrame image: %v", err)
	}
	ft, seq, got, err := DecodeFrame(bytes.NewReader(frame))
	if err != nil || ft != FrameTypeImage || seq != 9 || !bytes.Equal(got, payload) {
		t.Fatalf("DecodeFrame image = (%d,%d,%v), err=%v", ft, seq, len(got), err)
	}
	if _, err := EncodeFrame(FrameTypeImage, 1, make([]byte, MaxImagePayloadBytes+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized image frame error = %v, want ErrFrameTooLarge", err)
	}

	// Encode normalizes default format/quality/scale.
	norm := sample
	norm.Format = 0
	norm.Quality = 0
	norm.ScalePercent = 0
	normPayload, err := EncodeImageSample(norm)
	if err != nil {
		t.Fatalf("EncodeImageSample defaults: %v", err)
	}
	decodedNorm, err := DecodeImageSample(normPayload)
	if err != nil {
		t.Fatalf("DecodeImageSample defaults: %v", err)
	}
	if decodedNorm.Format != ImageFormatJPEG || decodedNorm.Quality != 85 || decodedNorm.ScalePercent != 100 {
		t.Fatalf("normalized defaults = %+v", decodedNorm)
	}
}

func TestDecodeImageSampleRejectsMalformed(t *testing.T) {
	base, err := EncodeImageSample(validTestImageSample())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"short header", func(b []byte) []byte { return b[:ImageHeaderSize-1] }},
		{"short payload", func(b []byte) []byte { return b[:ImageHeaderSize] }},
		{"payload bytes mismatch", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			binary.LittleEndian.PutUint32(out[76:80], uint32(len(out)-ImageHeaderSize+1))
			return out
		}},
		{"zero payload bytes", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			binary.LittleEndian.PutUint32(out[76:80], 0)
			return out
		}},
		{"bad format", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			out[70] = 2
			return out
		}},
		{"quality zero", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			out[71] = 0
			return out
		}},
		{"quality too high", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			out[71] = 101
			return out
		}},
		{"bad scale", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			binary.LittleEndian.PutUint16(out[68:70], 12)
			return out
		}},
		{"zero dimensions", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			binary.LittleEndian.PutUint32(out[32:36], 0)
			return out
		}},
		{"nonzero flags", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			binary.LittleEndian.PutUint32(out[80:84], 1)
			return out
		}},
		{"nonzero reserved", func(b []byte) []byte {
			out := append([]byte(nil), b...)
			binary.LittleEndian.PutUint32(out[84:88], 1)
			return out
		}},
		{"trailing bytes", func(b []byte) []byte { return append(append([]byte(nil), b...), 0) }},
	}
	for _, tc := range cases {
		if _, err := DecodeImageSample(tc.mutate(base)); err == nil {
			t.Fatalf("%s: DecodeImageSample accepted malformed payload", tc.name)
		}
	}
	// Encode rejects empty/oversized/unsupported inputs.
	bad := validTestImageSample()
	bad.Data = nil
	if _, err := EncodeImageSample(bad); err == nil {
		t.Fatal("EncodeImageSample accepted empty data")
	}
	bad = validTestImageSample()
	bad.Data = make([]byte, MaxImagePayloadBytes-ImageHeaderSize+1)
	if _, err := EncodeImageSample(bad); err == nil {
		t.Fatal("EncodeImageSample accepted oversized data")
	}
	bad = validTestImageSample()
	bad.Format = 9
	if _, err := EncodeImageSample(bad); err == nil {
		t.Fatal("EncodeImageSample accepted unsupported format")
	}
}
