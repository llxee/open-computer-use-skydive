package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	ocurt "github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/runtimecmd"
)

// This file wires the shared realtime protocol implementation in
// realtime_protocol.go into the internal runtime named-pipe server. It is a
// registration-only bridge; the protocol rules themselves stay in
// realtime_protocol.go.

type mainWireFrameReader struct {
	inner *ControlFrameReader
}

func (r mainWireFrameReader) ReadFrame() ([]byte, error) {
	frame, err := r.inner.ReadFrame()
	if err == nil {
		return frame, nil
	}
	switch {
	case errors.Is(err, ErrMessageTooLarge):
		return nil, fmt.Errorf("%w: %v", ocurt.ErrWireMessageTooLarge, err)
	case errors.Is(err, ErrInvalidFrame):
		return nil, fmt.Errorf("%w: %v", ocurt.ErrWireInvalidFrame, err)
	case errors.Is(err, ErrEmptyFrame):
		return nil, fmt.Errorf("%w: %v", ocurt.ErrWireEmptyFrame, err)
	default:
		return nil, err
	}
}

func mainParseWireFrame(frame []byte, maxBytes int) (ocurt.WireFrame, error) {
	parsed, err := ParseControlFrame(frame, maxBytes)
	if err != nil {
		switch {
		case errors.Is(err, ErrMessageTooLarge):
			return ocurt.WireFrame{}, fmt.Errorf("%w: %v", ocurt.ErrWireMessageTooLarge, err)
		case errors.Is(err, ErrEmptyFrame):
			return ocurt.WireFrame{}, fmt.Errorf("%w: %v", ocurt.ErrWireEmptyFrame, err)
		default:
			return ocurt.WireFrame{}, fmt.Errorf("%w: %v", ocurt.ErrWireInvalidFrame, err)
		}
	}
	if parsed.Request != nil {
		return ocurt.WireFrame{
			HasID:  true,
			ID:     append(json.RawMessage(nil), parsed.Request.ID.RawJSON()...),
			Method: parsed.Request.Method,
			Params: append(json.RawMessage(nil), parsed.Request.Params...),
		}, nil
	}
	if parsed.Notification != nil {
		return ocurt.WireFrame{
			Method: parsed.Notification.Method,
			Params: append(json.RawMessage(nil), parsed.Notification.Params...),
		}, nil
	}
	return ocurt.WireFrame{}, fmt.Errorf("%w: frame has neither request nor notification", ocurt.ErrWireInvalidFrame)
}

func mainWireRequestID(raw json.RawMessage) (RequestID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return NullRequestID(), nil
	}
	id, err := parseRequestID(trimmed)
	if err != nil {
		return RequestID{}, err
	}
	return id, nil
}

func mainEncodeWireResponse(response ocurt.WireResponse, maxBytes int) ([]byte, error) {
	id, err := mainWireRequestID(response.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ocurt.ErrWireInvalidFrame, err)
	}
	wire := RPCResponse{
		JSONRPC: JSONRPCVersion,
		ID:      id,
	}
	if response.Error != nil {
		wire.Error = &RPCError{
			Code:    response.Error.Code,
			Message: response.Error.Message,
			Data: RPCErrorData{
				OcuCode:   response.Error.OcuCode,
				Retryable: response.Error.Retryable,
				Outcome:   response.Error.Outcome,
				Details:   response.Error.Details,
			},
		}
	} else {
		wire.Result = response.Result
		wire.ResultPresent = true
	}
	encoded, err := EncodeRPCResponse(wire, maxBytes)
	if err != nil {
		switch {
		case errors.Is(err, ErrMessageTooLarge):
			return nil, fmt.Errorf("%w: %v", ocurt.ErrWireMessageTooLarge, err)
		default:
			return nil, fmt.Errorf("%w: %v", ocurt.ErrWireInvalidFrame, err)
		}
	}
	return encoded, nil
}

func mainEncodeWireNotification(notification ocurt.WireNotification, maxBytes int) ([]byte, error) {
	var params json.RawMessage
	if notification.Params != nil {
		raw, err := json.Marshal(notification.Params)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ocurt.ErrWireInvalidFrame, err)
		}
		params = raw
	}
	encoded, err := EncodeRPCNotification(RPCNotification{
		JSONRPC: JSONRPCVersion,
		Method:  notification.Method,
		Params:  params,
	}, maxBytes)
	if err != nil {
		switch {
		case errors.Is(err, ErrMessageTooLarge):
			return nil, fmt.Errorf("%w: %v", ocurt.ErrWireMessageTooLarge, err)
		default:
			return nil, fmt.Errorf("%w: %v", ocurt.ErrWireInvalidFrame, err)
		}
	}
	return encoded, nil
}

func init() {
	ocurt.RegisterProtocolHooks(ocurt.ProtocolHooks{
		NewFrameReader: func(reader io.Reader, maxBytes int) ocurt.WireFrameReader {
			return mainWireFrameReader{inner: NewControlFrameReader(reader, maxBytes)}
		},
		ParseFrame:         mainParseWireFrame,
		EncodeResponse:     mainEncodeWireResponse,
		EncodeNotification: mainEncodeWireNotification,
	})
}
