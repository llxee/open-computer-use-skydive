package runtimecmd

import (
	"net"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimewebrtc"
	"github.com/pion/webrtc/v4"
)

// Type aliases align runtimecmd with internal/realtimewebrtc without exposing
// Pion types directly to the pipe protocol layer.
type WebRTCOffer = realtimewebrtc.Offer
type WebRTCICECandidate = realtimewebrtc.ICECandidate
type WebRTCCloseReason = realtimewebrtc.CloseReason

// WebRTCAdapter is the minimal signaling surface used by the controller pipe.
type WebRTCAdapter interface {
	CreateOffer(offerSDP string) (WebRTCOffer, error)
	AddICECandidate(connectionID string, candidate WebRTCICECandidate) error
	Close(connectionID string) error
	WriteVideoSample(annexB []byte, ptsUs uint64) error
}

// WebRTCDataChannel is the small, Pion-free surface used by the M0
// DataChannel control loop in datachannel_windows.go.
type WebRTCDataChannel interface {
	OnOpen(func())
	OnMessage(func([]byte))
	OnClose(func())
	OnError(func(error))
	SendText(string) error
}

type pionDataChannel struct {
	channel *webrtc.DataChannel
}

func (c pionDataChannel) OnOpen(handler func()) {
	c.channel.OnOpen(handler)
}

func (c pionDataChannel) OnMessage(handler func([]byte)) {
	c.channel.OnMessage(func(message webrtc.DataChannelMessage) {
		handler(message.Data)
	})
}

func (c pionDataChannel) OnClose(handler func()) {
	c.channel.OnClose(handler)
}

func (c pionDataChannel) OnError(handler func(error)) {
	c.channel.OnError(handler)
}

func (c pionDataChannel) SendText(text string) error {
	return c.channel.SendText(text)
}

var (
	errWebRTCAlreadyActive     = realtimewebrtc.ErrAlreadyActive
	errWebRTCUnknownConnection = realtimewebrtc.ErrUnknownConnection
	errWebRTCInvalidOffer      = realtimewebrtc.ErrInvalidOffer
	errWebRTCOfferExpired      = realtimewebrtc.ErrOfferExpired
)

// provisionalLoopbackOnlyCandidateFilter is TEMPORARY, PROVISIONAL and NOT
// ADR-0001/S1-approved. It permits only loopback addresses via
// net.IP.IsLoopback; no STUN/TURN servers are configured. This is a local
// M0 signaling experiment filter, not a frozen candidate policy, and makes no
// claim that external traffic has been ruled out by S1 packet capture.
func provisionalLoopbackOnlyCandidateFilter(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}

// newRuntimeWebRTCAdapter instantiates the Pion adapter with the explicit
// provisional loopback-only filter and the shared callbacks. The DataChannel
// callback wires the full ocu.control JSON-RPC protocol; the video track is
// fed only from real helper H.264 samples.
func newRuntimeWebRTCAdapter(
	onClosed func(connectionID string, reason WebRTCCloseReason),
	onControlChannel func(connectionID string, channel WebRTCDataChannel),
	onKeyframeRequested func(),
) WebRTCAdapter {
	var controlCallback func(connectionID string, channel *webrtc.DataChannel)
	if onControlChannel != nil {
		controlCallback = func(connectionID string, channel *webrtc.DataChannel) {
			if channel == nil {
				return
			}
			onControlChannel(connectionID, pionDataChannel{channel: channel})
		}
	}
	return realtimewebrtc.New(realtimewebrtc.Config{
		CandidateFilter:     provisionalLoopbackOnlyCandidateFilter,
		OnControlChannel:    controlCallback,
		OnClosed:            onClosed,
		OnKeyframeRequested: onKeyframeRequested,
	})
}
