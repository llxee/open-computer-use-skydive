package runtimecmd

import (
	"encoding/json"
	"errors"
	"io"
)

// Wire frame errors are mapped from the shared realtime protocol helpers in
// package main (see realtime_protocol_bridge.go) so runtimecmd can preserve
// the exact bounded-frame semantics without duplicating the parser.
var (
	ErrWireMessageTooLarge = errors.New("runtime protocol: message too large")
	ErrWireInvalidFrame    = errors.New("runtime protocol: invalid frame")
	ErrWireEmptyFrame      = errors.New("runtime protocol: empty control frame")
)

type WireFrame struct {
	HasID  bool
	ID     json.RawMessage
	Method string
	Params json.RawMessage
}

type WireError struct {
	Code      int
	Message   string
	OcuCode   string
	Retryable bool
	Outcome   string
	Details   map[string]any
}

type WireResponse struct {
	ID     json.RawMessage
	Result any
	Error  *WireError
}

type WireNotification struct {
	Method string
	Params any
}

type WireFrameReader interface {
	ReadFrame() ([]byte, error)
}

// ProtocolHooks adapts the realtime_protocol.go APIs (which live in package
// main) to internal/runtimecmd without touching or duplicating that file.
type ProtocolHooks struct {
	NewFrameReader     func(reader io.Reader, maxBytes int) WireFrameReader
	ParseFrame         func(frame []byte, maxBytes int) (WireFrame, error)
	EncodeResponse     func(response WireResponse, maxBytes int) ([]byte, error)
	EncodeNotification func(notification WireNotification, maxBytes int) ([]byte, error)
}

var protocolHooks *ProtocolHooks

func RegisterProtocolHooks(hooks ProtocolHooks) {
	copied := hooks
	protocolHooks = &copied
}

func newWireFrameReader(reader io.Reader, maxBytes int) (WireFrameReader, error) {
	if protocolHooks == nil || protocolHooks.NewFrameReader == nil {
		return nil, errors.New("runtime protocol hooks are not registered")
	}
	return protocolHooks.NewFrameReader(reader, maxBytes), nil
}

func parseWireFrame(frame []byte, maxBytes int) (WireFrame, error) {
	if protocolHooks == nil || protocolHooks.ParseFrame == nil {
		return WireFrame{}, errors.New("runtime protocol hooks are not registered")
	}
	return protocolHooks.ParseFrame(frame, maxBytes)
}

func encodeWireResponse(response WireResponse, maxBytes int) ([]byte, error) {
	if protocolHooks == nil || protocolHooks.EncodeResponse == nil {
		return nil, errors.New("runtime protocol hooks are not registered")
	}
	return protocolHooks.EncodeResponse(response, maxBytes)
}

func encodeWireNotification(notification WireNotification, maxBytes int) ([]byte, error) {
	if protocolHooks == nil || protocolHooks.EncodeNotification == nil {
		return nil, errors.New("runtime protocol hooks are not registered")
	}
	return protocolHooks.EncodeNotification(notification, maxBytes)
}
