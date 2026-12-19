//go:build windows

package runtimecmd

import (
	"encoding/json"
	"errors"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const imageTransferChunkBytes = 32 * 1024

// rtV2State is the runtime-side state introduced by the negotiated 0.2
// profile extension. It holds validated configuration and the bounded
// in-memory image buffer. Actual capture/helper application and Image Tap
// wiring remain explicitly unavailable until those paths exist.
type rtV2State struct {
	config  rtmedia.Config
	limiter *rtmedia.FrameLimiter
	buffer  *rtmedia.ImageBuffer
}

func newRTV2State() (*rtV2State, error) {
	cfg := rtmedia.DefaultConfig()
	limiter, err := rtmedia.NewFrameLimiter(cfg.MaxFps)
	if err != nil {
		return nil, err
	}
	buffer, err := rtmedia.NewImageBuffer(cfg.Buffer)
	if err != nil {
		return nil, err
	}
	return &rtV2State{config: cfg, limiter: limiter, buffer: buffer}, nil
}

// ensureV2Locked lazily initializes the 0.2 state. Callers must hold s.mu.
func (s *rtSession) ensureV2Locked() (*rtV2State, error) {
	if s.v2 != nil {
		return s.v2, nil
	}
	v2, err := newRTV2State()
	if err != nil {
		return nil, err
	}
	s.v2 = v2
	return v2, nil
}

func sendV2Error(peer rtPeer, id json.RawMessage, err error) {
	var protoErr *rtproto.Error
	if errors.As(err, &protoErr) {
		code := protoErr.Code
		if code == "" {
			code = rtproto.CodeInvalidParams
		}
		var details map[string]any
		if protoErr.Field != "" || len(protoErr.Details) > 0 {
			details = map[string]any{}
			if protoErr.Field != "" {
				details["field"] = protoErr.Field
			}
			for key, value := range protoErr.Details {
				details[key] = value
			}
		}
		_ = peer.sendError(id, &rtError{
			OcuCode:   code,
			Message:   protoErr.Message,
			Retryable: false,
			Details:   details,
		})
		return
	}
	if code := rtmedia.ErrorCode(err); code != "" {
		_ = peer.sendError(id, newSimpleDomainError(code, err.Error()))
		return
	}
	_ = peer.sendError(id, newSimpleDomainError(rtproto.CodeInvalidParams, "Invalid params"))
}

func (s *rtSession) handleMediaConfigure(peer rtPeer, frame WireFrame) {
	params, err := rtproto.DecodeMediaConfigureParams(frame.Params)
	if err != nil {
		sendV2Error(peer, frame.ID, err)
		return
	}

	s.mu.Lock()
	v2, err := s.ensureV2Locked()
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	base := v2.config
	effective, err := params.Effective(base)
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	newConfig, err := params.Apply(base)
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	// Rebuild the limiter and buffer so a configuration/scale change cannot
	// leave old geometry or pacing state available to later image pulls.
	newLimiter, err := rtmedia.NewFrameLimiter(newConfig.MaxFps)
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	newBuffer, err := rtmedia.NewImageBuffer(newConfig.Buffer)
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	v2.config = newConfig
	v2.limiter = newLimiter
	v2.buffer = newBuffer
	stats := v2.buffer.Stats()
	s.mu.Unlock()

	effective["state"] = "configured"
	effective["appliedToCapture"] = false
	effective["limitations"] = []string{"media_configure_not_applied_to_helper"}
	effective["stats"] = stats
	_ = peer.sendResult(frame.ID, effective)
}

func (s *rtSession) handleImagesPull(peer rtPeer, frame WireFrame) {
	params, err := rtproto.DecodeImagePullParams(frame.Params)
	if err != nil {
		sendV2Error(peer, frame.ID, err)
		return
	}
	req, err := params.ToPullRequest()
	if err != nil {
		sendV2Error(peer, frame.ID, err)
		return
	}

	s.mu.Lock()
	v2, err := s.ensureV2Locked()
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	var frames []rtmedia.EncodedImage
	switch req.Kind {
	case rtmedia.PullKindLatest:
		if image, ok := v2.buffer.Latest(); ok {
			frames = append(frames, image)
		}
	case rtmedia.PullKindLastN:
		frames = v2.buffer.LastN(req.Count)
	case rtmedia.PullKindSince:
		frames = v2.buffer.Since(req.SinceFrameID, req.Max)
	default:
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, newSimpleDomainError(rtproto.CodeInvalidParams, "Invalid image pull kind"))
		return
	}
	stats := v2.buffer.Stats()
	s.mu.Unlock()

	var transfer rtproto.ImageTransfer
	if len(frames) > 0 {
		transfer, err = rtproto.PlanImageTransfer(frames, imageTransferChunkBytes)
		if err != nil {
			sendV2Error(peer, frame.ID, err)
			return
		}
	}
	manifest := jsonSafeValue(transfer.Manifest)
	chunks := jsonSafeValue(transfer.Chunks)
	result := map[string]any{
		"state":       "ok",
		"count":       len(frames),
		"manifest":    manifest,
		"chunks":      chunks,
		"totalBytes":  transfer.TotalBytes,
		"stats":       jsonSafeValue(stats),
		"limitations": []string{"image_tap_not_wired", "chunked_resource_not_wired"},
	}
	_ = peer.sendResult(frame.ID, result)
}

// jsonSafeValue normalizes typed domain values through JSON without exposing
// raw image bytes (EncodedImage/ImageChunk marshal payload bytes as "-").
func jsonSafeValue(value any) any {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}
