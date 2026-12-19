//go:build windows

package runtimecmd

import (
	"encoding/json"
	"errors"
	"sync"
)

// dataChannelControl is the ocu.control DataChannel JSON-RPC endpoint. All
// realtime methods (initialize, ping, session.*, media.*, observe, actions.*,
// control.*) are dispatched through the shared session state machine.
type dataChannelControl struct {
	server       *pipeServer
	connectionID string
	version      string
	channel      WebRTCDataChannel

	mu      sync.Mutex
	writeMu sync.Mutex
	closed  bool
	hs      rtHandshake
	peer    *dcPeer
}

func newDataChannelControl(server *pipeServer, connectionID, version string, channel WebRTCDataChannel) *dataChannelControl {
	c := &dataChannelControl{
		server:       server,
		connectionID: connectionID,
		version:      version,
		channel:      channel,
	}
	c.peer = &dcPeer{c: c}
	return c
}

func (c *dataChannelControl) handleOpen() {
	c.mu.Lock()
	c.closed = false
	c.mu.Unlock()
}

func (c *dataChannelControl) handleClose() {
	c.mu.Lock()
	wasClosed := c.closed
	c.closed = true
	c.mu.Unlock()
	if !wasClosed && c.server != nil {
		c.server.handleControlChannelClosed(c.connectionID)
	}
}

func (c *dataChannelControl) handleError(error) {
	c.handleClose()
}

func (c *dataChannelControl) handleMessage(data []byte) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return
	}
	if len(data) > MaxControlMessageBytes {
		_ = c.peer.sendError(nil, &rtError{OcuCode: "protocol/message_too_large", Message: "Message too large"})
		return
	}
	frame, err := parseWireFrame(data, MaxControlMessageBytes)
	if err != nil {
		if errors.Is(err, ErrWireMessageTooLarge) {
			_ = c.peer.sendError(nil, &rtError{OcuCode: "protocol/message_too_large", Message: "Message too large"})
		} else {
			_ = c.peer.sendError(nil, &rtError{OcuCode: "protocol/invalid_frame", Message: "Invalid frame"})
		}
		return
	}
	if !frame.HasID {
		if c.server != nil {
			c.server.handleControlNotification(c.peer, frame.Method, frame.Params)
		}
		return
	}
	if c.server == nil {
		return
	}
	c.server.handleOCUControlRequest(c.peer, &c.hs, frame)
}

func (c *dataChannelControl) sendEncoded(encoded []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errors.New("data channel closed")
	}
	return c.channel.SendText(string(encoded))
}

func (s *pipeServer) handleWebRTCControlChannel(connectionID string, channel WebRTCDataChannel) {
	if channel == nil {
		return
	}
	control := newDataChannelControl(s, connectionID, s.version, channel)
	channel.OnOpen(control.handleOpen)
	channel.OnMessage(control.handleMessage)
	channel.OnClose(control.handleClose)
	channel.OnError(control.handleError)
}

var _ = json.RawMessage(nil)
