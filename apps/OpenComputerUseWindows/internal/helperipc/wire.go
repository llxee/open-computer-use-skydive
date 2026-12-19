package helperipc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// ControlMagic is the fixed 4-byte outer frame magic ("OCUH").
	ControlMagic = "OCUH"
	// OuterHeaderSize is the fixed outer frame header size in bytes.
	OuterHeaderSize = 22
	// MaxControlPayloadBytes is the maximum control JSON payload size (1 MiB).
	MaxControlPayloadBytes = 1 << 20
	// MaxMediaPayloadBytes is the maximum media payload size (8 MiB).
	MaxMediaPayloadBytes = 8 << 20

	// FrameVersion is the only supported outer frame version.
	FrameVersion uint16 = 1
	// FrameTypeControl marks a UTF-8 JSON control payload.
	FrameTypeControl uint16 = 1
	// FrameTypeMedia marks a binary media sample payload.
	FrameTypeMedia uint16 = 2
)

// Protocol error categories. Every category wraps ErrProtocol so callers can
// use errors.Is(err, ErrProtocol) for any wire violation while still matching
// a more specific category when useful.
var (
	ErrProtocol           = errors.New("helperipc: protocol error")
	ErrBadMagic           = fmt.Errorf("%w: bad magic", ErrProtocol)
	ErrUnsupportedVersion = fmt.Errorf("%w: unsupported frame version", ErrProtocol)
	ErrBadFrameType       = fmt.Errorf("%w: bad frame type", ErrProtocol)
	ErrBadFlags           = fmt.Errorf("%w: unsupported frame flags", ErrProtocol)
	ErrSequence           = fmt.Errorf("%w: invalid frame sequence", ErrProtocol)
	ErrTruncated          = fmt.Errorf("%w: truncated frame", ErrProtocol)
	ErrFrameTooLarge      = fmt.Errorf("%w: frame too large", ErrProtocol)
	ErrBadControlJSON     = fmt.Errorf("%w: invalid control json", ErrProtocol)
	ErrInvalidRPC         = fmt.Errorf("%w: invalid rpc message", ErrProtocol)
	ErrBadSample          = fmt.Errorf("%w: invalid media sample", ErrProtocol)
)

func maxPayloadForType(frameType uint16) (int, error) {
	switch frameType {
	case FrameTypeControl:
		return MaxControlPayloadBytes, nil
	case FrameTypeMedia:
		return MaxMediaPayloadBytes, nil
	default:
		return 0, fmt.Errorf("%w: type %d", ErrBadFrameType, frameType)
	}
}

// EncodeFrame encodes an outer frame with the fixed 22-byte little-endian
// header:
//
//	magic[4]="OCUH" | version u16=1 | type u16 | flags u16=0 | seq u64 | len u32
//
// seq must be non-zero. The payload length must fit the limit for frameType.
func EncodeFrame(frameType uint16, seq uint64, payload []byte) ([]byte, error) {
	maxPayload, err := maxPayloadForType(frameType)
	if err != nil {
		return nil, err
	}
	if len(payload) > maxPayload {
		return nil, fmt.Errorf("%w: payload %d exceeds %d bytes", ErrFrameTooLarge, len(payload), maxPayload)
	}
	if seq == 0 {
		return nil, fmt.Errorf("%w: sequence must be non-zero", ErrSequence)
	}
	frame := make([]byte, OuterHeaderSize+len(payload))
	copy(frame[0:4], ControlMagic)
	binary.LittleEndian.PutUint16(frame[4:6], FrameVersion)
	binary.LittleEndian.PutUint16(frame[6:8], frameType)
	binary.LittleEndian.PutUint16(frame[8:10], 0)
	binary.LittleEndian.PutUint64(frame[10:18], seq)
	binary.LittleEndian.PutUint32(frame[18:22], uint32(len(payload)))
	copy(frame[OuterHeaderSize:], payload)
	return frame, nil
}

// DecodeFrame reads and validates one outer frame from r. It returns io.EOF
// unchanged only when no header byte could be read (clean stream end). Any
// truncation, bad field, or oversized length returns an error wrapping
// ErrProtocol (and a more specific category). Sequence continuity across
// frames is intentionally left to the caller/stream layer; only seq == 0 is
// rejected here.
func DecodeFrame(r io.Reader) (frameType uint16, seq uint64, payload []byte, err error) {
	var header [OuterHeaderSize]byte
	n, err := io.ReadFull(r, header[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return 0, 0, nil, io.EOF
		}
		return 0, 0, nil, fmt.Errorf("%w: header: %w", ErrTruncated, err)
	}
	if string(header[0:4]) != ControlMagic {
		return 0, 0, nil, fmt.Errorf("%w: got %x", ErrBadMagic, header[0:4])
	}
	version := binary.LittleEndian.Uint16(header[4:6])
	if version != FrameVersion {
		return 0, 0, nil, fmt.Errorf("%w: got %d", ErrUnsupportedVersion, version)
	}
	frameType = binary.LittleEndian.Uint16(header[6:8])
	maxPayload, err := maxPayloadForType(frameType)
	if err != nil {
		return 0, 0, nil, err
	}
	flags := binary.LittleEndian.Uint16(header[8:10])
	if flags != 0 {
		return 0, 0, nil, fmt.Errorf("%w: got 0x%04x", ErrBadFlags, flags)
	}
	seq = binary.LittleEndian.Uint64(header[10:18])
	if seq == 0 {
		return 0, 0, nil, fmt.Errorf("%w: sequence must be non-zero", ErrSequence)
	}
	length := binary.LittleEndian.Uint32(header[18:22])
	if uint64(length) > uint64(maxPayload) {
		return 0, 0, nil, fmt.Errorf("%w: payload %d exceeds %d bytes", ErrFrameTooLarge, length, maxPayload)
	}
	payload = make([]byte, int(length))
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, 0, nil, fmt.Errorf("%w: payload: %w", ErrTruncated, err)
		}
	}
	return frameType, seq, payload, nil
}

// MediaHeaderSize is the fixed little-endian media sample header size.
const MediaHeaderSize = 56

const sampleFlagKeyframe uint8 = 0x01

// Sample is the fixed media sample header plus the Annex-B access unit.
type Sample struct {
	FrameSeq       uint64
	PtsUs          uint64
	CaptureStartUs uint64
	EncodeDoneUs   uint64
	Width          uint32
	Height         uint32
	IsKeyframe     bool
	Flags          uint8
	SizeBytes      uint32
	DroppedFrames  uint64
	AnnexB         []byte
}

// DecodeSample parses and validates a media payload:
//
//	56-byte little-endian header followed by exactly sizeBytes of Annex-B AU.
//
// AnnexB aliases payload's tail; callers that retain it beyond the frame
// lifetime should copy it. Reserved must be 0, only flags bit0 (keyframe) is
// allowed, isKeyframe/byte and flags bit0 must agree, and the outer payload
// length must equal 56+sizeBytes.
func DecodeSample(payload []byte) (Sample, error) {
	if len(payload) < MediaHeaderSize {
		return Sample{}, fmt.Errorf("%w: payload %d shorter than header %d", ErrBadSample, len(payload), MediaHeaderSize)
	}
	isKeyframeRaw := payload[40]
	flags := payload[41]
	reserved := binary.LittleEndian.Uint16(payload[42:44])
	sizeBytes := binary.LittleEndian.Uint32(payload[44:48])
	if reserved != 0 {
		return Sample{}, fmt.Errorf("%w: reserved field is non-zero (0x%04x)", ErrBadSample, reserved)
	}
	if flags&^sampleFlagKeyframe != 0 {
		return Sample{}, fmt.Errorf("%w: unsupported flags 0x%02x", ErrBadSample, flags)
	}
	if isKeyframeRaw > 1 {
		return Sample{}, fmt.Errorf("%w: invalid isKeyframe value %d", ErrBadSample, isKeyframeRaw)
	}
	keyframe := isKeyframeRaw == 1
	keyframeFlag := flags&sampleFlagKeyframe != 0
	if keyframe != keyframeFlag {
		return Sample{}, fmt.Errorf("%w: isKeyframe and flags bit0 disagree", ErrBadSample)
	}
	maxAnnexB := MaxMediaPayloadBytes - MediaHeaderSize
	if uint64(sizeBytes) > uint64(maxAnnexB) {
		return Sample{}, fmt.Errorf("%w: sizeBytes %d exceeds maximum %d", ErrFrameTooLarge, sizeBytes, maxAnnexB)
	}
	if uint64(len(payload)) != uint64(MediaHeaderSize)+uint64(sizeBytes) {
		return Sample{}, fmt.Errorf("%w: payload length %d does not equal header+sizeBytes %d", ErrBadSample, len(payload), uint64(MediaHeaderSize)+uint64(sizeBytes))
	}
	return Sample{
		FrameSeq:       binary.LittleEndian.Uint64(payload[0:8]),
		PtsUs:          binary.LittleEndian.Uint64(payload[8:16]),
		CaptureStartUs: binary.LittleEndian.Uint64(payload[16:24]),
		EncodeDoneUs:   binary.LittleEndian.Uint64(payload[24:32]),
		Width:          binary.LittleEndian.Uint32(payload[32:36]),
		Height:         binary.LittleEndian.Uint32(payload[36:40]),
		IsKeyframe:     keyframe,
		Flags:          flags,
		SizeBytes:      sizeBytes,
		DroppedFrames:  binary.LittleEndian.Uint64(payload[48:56]),
		AnnexB:         payload[MediaHeaderSize:],
	}, nil
}

// EncodeSample encodes a media sample payload. If SizeBytes is non-zero it
// must equal len(AnnexB); otherwise the size is derived from len(AnnexB).
// Flags may only contain bit0; wire bit0 is always forced to IsKeyframe so the
// byte and flag representations cannot disagree on the wire. Reserved is
// always encoded as zero.
func EncodeSample(s Sample) ([]byte, error) {
	if s.Flags&^sampleFlagKeyframe != 0 {
		return nil, fmt.Errorf("%w: unsupported flags 0x%02x", ErrBadSample, s.Flags)
	}
	maxAnnexB := MaxMediaPayloadBytes - MediaHeaderSize
	if len(s.AnnexB) > maxAnnexB {
		return nil, fmt.Errorf("%w: annex-b AU %d exceeds maximum %d", ErrFrameTooLarge, len(s.AnnexB), maxAnnexB)
	}
	size := len(s.AnnexB)
	if s.SizeBytes != 0 && uint64(s.SizeBytes) != uint64(size) {
		return nil, fmt.Errorf("%w: sizeBytes %d does not match annex-b length %d", ErrBadSample, s.SizeBytes, size)
	}
	payload := make([]byte, MediaHeaderSize+size)
	binary.LittleEndian.PutUint64(payload[0:8], s.FrameSeq)
	binary.LittleEndian.PutUint64(payload[8:16], s.PtsUs)
	binary.LittleEndian.PutUint64(payload[16:24], s.CaptureStartUs)
	binary.LittleEndian.PutUint64(payload[24:32], s.EncodeDoneUs)
	binary.LittleEndian.PutUint32(payload[32:36], s.Width)
	binary.LittleEndian.PutUint32(payload[36:40], s.Height)
	if s.IsKeyframe {
		payload[40] = 1
		payload[41] = sampleFlagKeyframe
	}
	// payload[42:44] reserved remains zero.
	binary.LittleEndian.PutUint32(payload[44:48], uint32(size))
	binary.LittleEndian.PutUint64(payload[48:56], s.DroppedFrames)
	copy(payload[MediaHeaderSize:], s.AnnexB)
	return payload, nil
}
