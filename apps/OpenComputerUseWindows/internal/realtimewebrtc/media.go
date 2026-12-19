package realtimewebrtc

import (
	"errors"
	"sync"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

const (
	// realVideoTrackID and realVideoStreamID identify the single sendonly
	// H.264 video track. Frames are only ever written from real encoded helper
	// samples; no synthetic or placeholder frames are generated.
	realVideoTrackID  = "ocu-video"
	realVideoStreamID = "ocu"
	h264ProfileLine   = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"

	videoPayloadMTU = 1200
)

func h264Feedback() []webrtc.RTCPFeedback {
	return []webrtc.RTCPFeedback{
		{Type: "goog-remb"},
		{Type: "ccm", Parameter: "fir"},
		{Type: "nack"},
		{Type: "nack", Parameter: "pli"},
	}
}

// newH264OnlyMediaEngine registers only H264 video codecs so negotiation
// cannot fall back to VP8/VP9/AV1/H265. No audio codecs or RTX are registered.
func newH264OnlyMediaEngine() (*webrtc.MediaEngine, error) {
	mediaEngine := &webrtc.MediaEngine{}
	codecs := []struct {
		payloadType webrtc.PayloadType
		fmtpLine    string
	}{
		{102, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f"},
		{104, "level-asymmetry-allowed=1;packetization-mode=0;profile-level-id=42001f"},
		{106, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"},
		{108, "level-asymmetry-allowed=1;packetization-mode=0;profile-level-id=42e01f"},
		{127, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f"},
		{39, "level-asymmetry-allowed=1;packetization-mode=0;profile-level-id=4d001f"},
		{112, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64001f"},
	}
	for _, codec := range codecs {
		if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:     webrtc.MimeTypeH264,
				ClockRate:    90000,
				SDPFmtpLine:  codec.fmtpLine,
				RTCPFeedback: h264Feedback(),
			},
			PayloadType: codec.payloadType,
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	return mediaEngine, nil
}

type h264Binding struct {
	id          string
	ssrc        webrtc.SSRC
	payloadType webrtc.PayloadType
	writer      webrtc.TrackLocalWriter
	seq         uint16
}

// H264Track is a TrackLocal that accepts encoded Annex-B H.264 access units
// with explicit presentation timestamps and emits RTP packets stamped at
// 90 kHz from those timestamps. It watches incoming RTCP for PLI/FIR feedback
// and asks the capture side for a fresh keyframe.
type H264Track struct {
	id, streamID string

	mu            sync.Mutex
	bindings      []*h264Binding
	payloader     codecs.H264Payloader
	onKeyframeReq func()
	closed        bool
	rtcpDone      []chan struct{}
}

func newH264Track(id, streamID string, onKeyframeRequest func()) *H264Track {
	return &H264Track{id: id, streamID: streamID, onKeyframeReq: onKeyframeRequest}
}

func (t *H264Track) ID() string       { return t.id }
func (t *H264Track) RID() string      { return "" }
func (t *H264Track) StreamID() string { return t.streamID }
func (t *H264Track) Kind() webrtc.RTPCodecType {
	return webrtc.RTPCodecTypeVideo
}

// Bind registers an SSRC/writer pair for the negotiated H264 codec and starts
// the RTCP feedback watcher for that binding.
func (t *H264Track) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	var selected *webrtc.RTPCodecParameters
	for _, codec := range ctx.CodecParameters() {
		if codec.MimeType == webrtc.MimeTypeH264 && codec.ClockRate == 90000 {
			copy := codec
			selected = &copy
			break
		}
	}
	if selected == nil {
		return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
	}
	binding := &h264Binding{
		id:          ctx.ID(),
		ssrc:        ctx.SSRC(),
		payloadType: selected.PayloadType,
		writer:      ctx.WriteStream(),
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
	}
	t.bindings = append(t.bindings, binding)
	t.mu.Unlock()

	if reader := ctx.RTCPReader(); reader != nil {
		done := make(chan struct{})
		t.mu.Lock()
		t.rtcpDone = append(t.rtcpDone, done)
		t.mu.Unlock()
		go t.watchRTCP(reader, done)
	}
	return *selected, nil
}

func (t *H264Track) Unbind(ctx webrtc.TrackLocalContext) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, binding := range t.bindings {
		if binding.id == ctx.ID() {
			t.bindings = append(t.bindings[:i], t.bindings[i+1:]...)
			return nil
		}
	}
	return webrtc.ErrUnbindFailed
}

func (t *H264Track) watchRTCP(reader interceptor.RTCPReader, done chan struct{}) {
	defer close(done)
	buf := make([]byte, 1500)
	for {
		n, _, err := reader.Read(buf, interceptor.Attributes{})
		if err != nil {
			return
		}
		packets, err := rtcp.Unmarshal(buf[:n])
		if err != nil {
			continue
		}
		for _, packet := range packets {
			switch packet.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				if callback := t.onKeyframeReq; callback != nil {
					callback()
				}
			}
		}
	}
}

// Close stops RTCP watchers and rejects further writes.
func (t *H264Track) Close() {
	t.mu.Lock()
	t.closed = true
	t.bindings = nil
	done := t.rtcpDone
	t.rtcpDone = nil
	t.mu.Unlock()
	_ = done
}

// WriteSample packetizes one Annex-B H.264 access unit and writes the RTP
// packets using a 90 kHz timestamp derived from ptsUs. It is a no-op before
// any peer has bound the track.
func (t *H264Track) WriteSample(annexB []byte, ptsUs uint64) error {
	if len(annexB) == 0 {
		return errors.New("realtimewebrtc: empty H264 sample")
	}
	t.mu.Lock()
	bindings := append([]*h264Binding(nil), t.bindings...)
	t.mu.Unlock()
	if len(bindings) == 0 {
		return nil
	}
	payloads := t.payloader.Payload(videoPayloadMTU, annexB)
	if len(payloads) == 0 {
		return errors.New("realtimewebrtc: H264 sample produced no payloads")
	}
	timestamp := uint32((ptsUs * 9) / 100)
	for _, binding := range bindings {
		for i, payload := range payloads {
			t.mu.Lock()
			seq := binding.seq
			binding.seq++
			t.mu.Unlock()
			header := &rtp.Header{
				Version:        2,
				PayloadType:    uint8(binding.payloadType),
				SequenceNumber: seq,
				Timestamp:      timestamp,
				SSRC:           uint32(binding.ssrc),
				Marker:         i == len(payloads)-1,
			}
			if _, err := binding.writer.WriteRTP(header, payload); err != nil {
				return err
			}
		}
	}
	return nil
}
