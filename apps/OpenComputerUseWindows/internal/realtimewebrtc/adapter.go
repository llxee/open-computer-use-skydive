package realtimewebrtc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// DefaultOfferTTL is the default offer validity window from
	// docs/design-docs/skydive-realtime/13-protocol-v0.1.md §2.2.
	DefaultOfferTTL = 30 * time.Second
	// ControlChannelLabel is the single ordered/reliable DataChannel label
	// allowed for the v0.1 control protocol.
	ControlChannelLabel = "ocu.control"
)

// CloseReason describes why a connection was closed.
type CloseReason string

const (
	CloseReasonRequested     CloseReason = "requested"
	CloseReasonExpired       CloseReason = "expired"
	CloseReasonDisconnected  CloseReason = "disconnected"
	CloseReasonFailed        CloseReason = "failed"
	CloseReasonProtocolError CloseReason = "protocol_error"
)

var (
	// ErrAlreadyActive is returned when a second PeerConnection is requested
	// while one is still active (open or negotiating).
	ErrAlreadyActive = errors.New("realtimewebrtc: an active connection already exists")
	// ErrUnknownConnection is returned for an unknown connectionId.
	ErrUnknownConnection = errors.New("realtimewebrtc: unknown connection id")
	// ErrInvalidOffer is returned when the remote offer SDP is missing,
	// malformed, or does not negotiate the required H264/DataChannel shape.
	ErrInvalidOffer = errors.New("realtimewebrtc: invalid offer")
	// ErrOfferExpired is returned when an offer/answer exchange does not
	// finish before the offer TTL.
	ErrOfferExpired = errors.New("realtimewebrtc: offer expired before answer completed")
)

// Config configures an Adapter. The zero value is usable: it uses the default
// 30s offer TTL, denies all ICE candidates pending S1, and has no callbacks.
type Config struct {
	// OfferTTL bounds how long an offer may remain unestablished. Defaults to
	// DefaultOfferTTL (30s) when <= 0. Once the PeerConnection reaches the
	// connected state the expiry timer is stopped; an established session is
	// not closed by this offer TTL.
	OfferTTL time.Duration

	// CandidateFilter gates both local ICE host candidates gathered into the
	// answer SDP and remote candidates accepted through AddICECandidate.
	//
	// Candidate policy is explicitly unresolved pending S1 evidence. A nil
	// filter denies all candidates (no local candidates are published in the
	// answer). Supplying a filter is an explicit S1/experiment decision and is
	// not a claim that the allowlist has been frozen or that external traffic
	// is impossible.
	CandidateFilter func(net.IP) bool

	// OnControlChannel is invoked once after the remote peer opens the single
	// ordered/reliable ocu.control channel. Pion invokes this while the
	// channel is still opening, so register OnOpen/OnMessage inside the
	// callback. Any other label, duplicate channel, unordered or partially
	// reliable channel closes the connection with CloseReasonProtocolError.
	OnControlChannel func(connectionID string, channel *webrtc.DataChannel)

	// OnClosed is invoked at most once when a created connection closes due to
	// request, expiry, disconnect/failure or protocol error. It is not invoked
	// for a CreateOffer call that fails before a connection is returned.
	OnClosed func(connectionID string, reason CloseReason)

	// OnKeyframeRequested is invoked when the remote peer sends PLI or FIR
	// feedback on the video track. The capture side should request a keyframe
	// from the encoder; no frames are synthesized locally.
	OnKeyframeRequested func()
}

// Offer is the result of a successful CreateOffer call.
type Offer struct {
	ConnectionID string    `json:"connectionId"`
	AnswerSDP    string    `json:"answerSdp"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// ICECandidate mirrors the v0.1 webrtc.ice candidate shape. Candidate == ""
// represents end-of-candidates.
type ICECandidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}

type mediaSection struct {
	kind  string
	lines []string
}

// Adapter owns at most one active PeerConnection.
type Adapter struct {
	mu           sync.Mutex
	cfg          Config
	active       *connection
	lastClosedID string
}

type connection struct {
	id      string
	adapter *Adapter
	pc      *webrtc.PeerConnection

	mu          sync.Mutex
	closed      bool
	established bool
	expiry      *time.Timer
	control     *webrtc.DataChannel
	track       *H264Track
}

// New constructs an Adapter. The Config is copied; callbacks may be invoked
// from Pion callback goroutines and must not block for long.
func New(cfg Config) *Adapter {
	if cfg.OfferTTL <= 0 {
		cfg.OfferTTL = DefaultOfferTTL
	}
	return &Adapter{cfg: cfg}
}

// CreateOffer creates the single active PeerConnection from the remote offer
// SDP and returns the answer SDP, a new connectionId and expiresAt.
//
// No STUN/TURN servers are configured. The answer must contain exactly one
// sendonly H264 video section (for the client recvonly offer) and exactly one
// application section; the ocu.control DataChannel itself is validated when
// the remote peer opens it.
func (a *Adapter) CreateOffer(offerSDP string) (Offer, error) {
	if strings.TrimSpace(offerSDP) == "" {
		return Offer{}, fmt.Errorf("%w: empty offer SDP", ErrInvalidOffer)
	}
	startedAt := time.Now()
	expiresAt := startedAt.Add(a.cfg.OfferTTL)

	connectionID, err := newConnectionID()
	if err != nil {
		return Offer{}, err
	}

	mediaEngine, err := newH264OnlyMediaEngine()
	if err != nil {
		return Offer{}, fmt.Errorf("realtimewebrtc: create H264 media engine: %w", err)
	}
	settingEngine := newSettingEngine(a.cfg.CandidateFilter)
	api := webrtc.NewAPI(
		webrtc.WithMediaEngine(mediaEngine),
		webrtc.WithSettingEngine(settingEngine),
	)
	// Configuration.ICEServers is nil: no STUN/TURN is configured.
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return Offer{}, fmt.Errorf("realtimewebrtc: create peer connection: %w", err)
	}

	conn := &connection{id: connectionID, adapter: a, pc: pc}
	a.mu.Lock()
	if a.active != nil {
		a.mu.Unlock()
		_ = pc.Close()
		return Offer{}, ErrAlreadyActive
	}
	a.active = conn
	a.mu.Unlock()

	pc.OnDataChannel(conn.handleDataChannel)
	pc.OnConnectionStateChange(conn.handleConnectionState)

	fail := func(cause error) (Offer, error) {
		conn.abort()
		return Offer{}, cause
	}

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  offerSDP,
	}); err != nil {
		return fail(fmt.Errorf("%w: set remote offer: %v", ErrInvalidOffer, err))
	}

	track := newH264Track(realVideoTrackID, realVideoStreamID, a.cfg.OnKeyframeRequested)
	conn.mu.Lock()
	conn.track = track
	conn.mu.Unlock()
	if _, err := pc.AddTrack(track); err != nil {
		return fail(fmt.Errorf("%w: add H264 video track: %v", ErrInvalidOffer, err))
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return fail(fmt.Errorf("%w: create answer: %v", ErrInvalidOffer, err))
	}

	gatheringComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return fail(fmt.Errorf("%w: set local answer: %v", ErrInvalidOffer, err))
	}

	remaining := time.Until(expiresAt)
	if remaining <= 0 {
		return fail(ErrOfferExpired)
	}
	gatherTimer := time.NewTimer(remaining)
	select {
	case <-gatheringComplete:
		gatherTimer.Stop()
	case <-gatherTimer.C:
		return fail(ErrOfferExpired)
	}

	localDescription := pc.LocalDescription()
	if localDescription == nil {
		return fail(fmt.Errorf("%w: peer connection produced no local answer", ErrInvalidOffer))
	}
	if err := validateAnswerSDP(localDescription.SDP); err != nil {
		return fail(err)
	}

	remaining = time.Until(expiresAt)
	if remaining <= 0 {
		return fail(ErrOfferExpired)
	}
	conn.mu.Lock()
	if conn.closed {
		conn.mu.Unlock()
		return Offer{}, ErrOfferExpired
	}
	if !conn.established {
		conn.expiry = time.AfterFunc(remaining, conn.expire)
	}
	conn.mu.Unlock()

	return Offer{
		ConnectionID: connectionID,
		AnswerSDP:    localDescription.SDP,
		ExpiresAt:    expiresAt,
	}, nil
}

// AddICECandidate adds a remote ICE candidate for the active connection.
// Candidates rejected by the candidate filter are discarded and return nil;
// they are never added to the PeerConnection. End-of-candidates (empty
// Candidate) is forwarded. An unknown connectionId returns
// ErrUnknownConnection.
func (a *Adapter) AddICECandidate(connectionID string, candidate ICECandidate) error {
	if connectionID == "" {
		return ErrUnknownConnection
	}
	a.mu.Lock()
	conn := a.active
	filter := a.cfg.CandidateFilter
	a.mu.Unlock()
	if conn == nil || conn.id != connectionID {
		return ErrUnknownConnection
	}
	if !remoteCandidateAllowed(candidate.Candidate, filter) {
		return nil
	}

	conn.mu.Lock()
	if conn.closed {
		conn.mu.Unlock()
		return ErrUnknownConnection
	}
	pc := conn.pc
	conn.mu.Unlock()

	if err := pc.AddICECandidate(webrtc.ICECandidateInit{
		Candidate:        candidate.Candidate,
		SDPMid:           candidate.SDPMid,
		SDPMLineIndex:    candidate.SDPMLineIndex,
		UsernameFragment: candidate.UsernameFragment,
	}); err != nil {
		return fmt.Errorf("realtimewebrtc: add remote candidate: %w", err)
	}
	return nil
}

// Close closes the active connection for connectionID. It is idempotent for
// the most recently closed connectionId; any other unknown connectionId
// returns ErrUnknownConnection.
func (a *Adapter) Close(connectionID string) error {
	if connectionID == "" {
		return ErrUnknownConnection
	}
	a.mu.Lock()
	if a.active != nil && a.active.id == connectionID {
		conn := a.active
		a.mu.Unlock()
		conn.shutdown(CloseReasonRequested, true)
		return nil
	}
	alreadyClosed := a.lastClosedID == connectionID
	a.mu.Unlock()
	if alreadyClosed {
		return nil
	}
	return ErrUnknownConnection
}

// WriteVideoSample sends one real Annex-B H.264 access unit on the active
// connection's video track using ptsUs for the 90 kHz RTP timestamp. It is a
// no-op when no connection is active or the track is not yet bound.
func (a *Adapter) WriteVideoSample(annexB []byte, ptsUs uint64) error {
	a.mu.Lock()
	conn := a.active
	a.mu.Unlock()
	if conn == nil {
		return nil
	}
	conn.mu.Lock()
	closed := conn.closed
	track := conn.track
	conn.mu.Unlock()
	if closed || track == nil {
		return nil
	}
	return track.WriteSample(annexB, ptsUs)
}

func (a *Adapter) detach(conn *connection, rememberClosed bool) {
	a.mu.Lock()
	if a.active == conn {
		a.active = nil
		if rememberClosed {
			a.lastClosedID = conn.id
		}
	}
	a.mu.Unlock()
}

func (c *connection) handleDataChannel(channel *webrtc.DataChannel) {
	if channel == nil {
		return
	}
	if channel.Label() != ControlChannelLabel ||
		!channel.Ordered() ||
		channel.MaxRetransmits() != nil ||
		channel.MaxPacketLifeTime() != nil {
		_ = channel.Close()
		c.shutdown(CloseReasonProtocolError, true)
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = channel.Close()
		return
	}
	if c.control != nil {
		c.mu.Unlock()
		_ = channel.Close()
		c.shutdown(CloseReasonProtocolError, true)
		return
	}
	c.control = channel
	c.mu.Unlock()

	if callback := c.adapter.cfg.OnControlChannel; callback != nil {
		callback(c.id, channel)
	}
}

func (c *connection) handleConnectionState(state webrtc.PeerConnectionState) {
	switch state {
	case webrtc.PeerConnectionStateConnected:
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.established = true
		if c.expiry != nil {
			c.expiry.Stop()
			c.expiry = nil
		}
		c.mu.Unlock()
	case webrtc.PeerConnectionStateDisconnected:
		c.shutdown(CloseReasonDisconnected, true)
	case webrtc.PeerConnectionStateFailed:
		c.shutdown(CloseReasonFailed, true)
	case webrtc.PeerConnectionStateClosed:
		c.shutdown(CloseReasonDisconnected, true)
	}
}

func (c *connection) expire() {
	c.mu.Lock()
	if c.closed || c.established {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.shutdown(CloseReasonExpired, true)
}

func (c *connection) shutdown(reason CloseReason, notify bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	timer := c.expiry
	c.expiry = nil
	c.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if c.track != nil {
		c.track.Close()
	}
	if c.pc != nil {
		_ = c.pc.Close()
	}
	c.adapter.detach(c, true)
	if notify {
		if callback := c.adapter.cfg.OnClosed; callback != nil {
			callback(c.id, reason)
		}
	}
}

// abort tears down a connection whose CreateOffer failed before it was
// returned to the caller. No OnClosed callback is sent.
func (c *connection) abort() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	timer := c.expiry
	c.expiry = nil
	c.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if c.track != nil {
		c.track.Close()
	}
	if c.pc != nil {
		_ = c.pc.Close()
	}
	c.adapter.detach(c, false)
}

func newConnectionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("realtimewebrtc: generate connection id: %w", err)
	}
	return "conn_" + hex.EncodeToString(raw[:]), nil
}

func validateAnswerSDP(sdp string) error {
	sections := splitMediaSections(sdp)
	var videoSections, applicationSections []mediaSection
	for _, section := range sections {
		switch section.kind {
		case "video":
			videoSections = append(videoSections, section)
		case "application":
			applicationSections = append(applicationSections, section)
		}
	}
	if len(videoSections) != 1 {
		return fmt.Errorf("%w: answer must contain exactly one video section, got %d", ErrInvalidOffer, len(videoSections))
	}
	if len(applicationSections) != 1 {
		return fmt.Errorf("%w: answer must contain exactly one application section, got %d", ErrInvalidOffer, len(applicationSections))
	}

	video := videoSections[0]
	sendOnly := false
	h264 := false
	for _, line := range video.lines {
		if line == "a=sendonly" {
			sendOnly = true
		}
		if strings.HasPrefix(line, "a=rtpmap:") && strings.Contains(line, " H264/90000") {
			h264 = true
		}
	}
	if !sendOnly {
		return fmt.Errorf("%w: answer video section is not sendonly for a recvonly H264 offer", ErrInvalidOffer)
	}
	if !h264 {
		return fmt.Errorf("%w: answer video section did not negotiate H264/90000", ErrInvalidOffer)
	}
	return nil
}

func splitMediaSections(sdp string) []mediaSection {
	normalized := strings.ReplaceAll(sdp, "\r\n", "\n")
	var sections []mediaSection
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if strings.HasPrefix(line, "m=") {
			fields := strings.Fields(strings.TrimPrefix(line, "m="))
			kind := ""
			if len(fields) > 0 {
				kind = fields[0]
			}
			sections = append(sections, mediaSection{kind: kind})
			continue
		}
		if len(sections) == 0 {
			continue
		}
		sections[len(sections)-1].lines = append(sections[len(sections)-1].lines, line)
	}
	return sections
}
