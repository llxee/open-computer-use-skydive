//go:build windows

package runtimecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

// rtHelper is the subset of helperipc.Helper used by the runtime media
// controller. It exists so unit tests can inject a fake helper.
type rtHelper interface {
	Capabilities() map[string]any
	CaptureStart(ctx context.Context, scope map[string]any, options map[string]any) (map[string]any, error)
	CaptureStop(ctx context.Context) error
	CaptureConfigure(ctx context.Context, options helperipc.CaptureConfigureOptions) (map[string]any, error)
	Feedback(ctx context.Context, targetBitrateKbps *int, fps *int, requestKeyframe bool) error
	Shutdown(ctx context.Context) error
	Close()
}

var realtimeStartHelper = func(opts helperipc.Options) (rtHelper, error) {
	return helperipc.Start(opts)
}

// rtMediaTelemetryTTL bounds how long a helper media.feedback snapshot may be
// reused by low-frequency metadata paths (notifications/frame.meta and
// images.pull). Those paths never perform blocking helper RPCs; only streaming
// media.state queries refresh the cache (500ms context timeout). Unknown,
// unrefreshed, reset (start/stop/configure/lost) or older snapshots report 0
// for measuredFps/skippedFrames/image-tap counters instead of stale values.
const rtMediaTelemetryTTL = 5 * time.Second

type rtMediaTelemetry struct {
	known           bool
	updatedAt       time.Time
	measuredFps     int64
	skippedFrames   int64
	imageTapEncoded int64
	imageTapDropped int64
}

// resetMediaTelemetryLocked invalidates the cached helper feedback snapshot.
// Callers must hold s.mu.
func (s *rtSession) resetMediaTelemetryLocked() {
	s.mediaTelemetry = rtMediaTelemetry{}
}

func mediaStatusInt(actual, top map[string]any, key string) (int64, bool) {
	if actual != nil {
		if value, ok := actual[key]; ok {
			return helperInt(value), true
		}
	}
	if top != nil {
		if value, ok := top[key]; ok {
			return helperInt(value), true
		}
	}
	return 0, false
}

// recordMediaTelemetryLocked stores a fresh helper status/result snapshot.
// Values absent from the payload are recorded as 0 (unknown), never invented.
// Callers must hold s.mu.
func (s *rtSession) recordMediaTelemetryLocked(payload map[string]any, now time.Time) {
	if payload == nil {
		return
	}
	actual, _ := payload["actual"].(map[string]any)
	measured, _ := mediaStatusInt(actual, payload, "measuredFps")
	skipped, _ := mediaStatusInt(actual, payload, "skippedFrames")
	encoded, _ := mediaStatusInt(actual, payload, "imageTapEncoded")
	tapDropped, _ := mediaStatusInt(actual, payload, "imageTapDropped")
	s.mediaTelemetry = rtMediaTelemetry{
		known:           true,
		updatedAt:       now,
		measuredFps:     measured,
		skippedFrames:   skipped,
		imageTapEncoded: encoded,
		imageTapDropped: tapDropped,
	}
}

// mediaTelemetryFieldsLocked returns additive, honest media metric fields for
// frame.meta and image metadata. droppedFrames is maintained live from helper
// sample headers/status and reset at lifecycle boundaries; the helper feedback
// counters are only exposed while the cached snapshot is fresh. Callers must
// hold s.mu.
func (s *rtSession) mediaTelemetryFieldsLocked(now time.Time) map[string]any {
	fields := map[string]any{
		"measuredFps":     int64(0),
		"skippedFrames":   int64(0),
		"droppedFrames":   s.droppedFrames,
		"imageTapEncoded": int64(0),
		"imageTapDropped": int64(0),
	}
	t := s.mediaTelemetry
	if !t.known || t.updatedAt.IsZero() {
		return fields
	}
	age := now.Sub(t.updatedAt)
	if age < 0 {
		age = 0
	}
	if age > rtMediaTelemetryTTL {
		return fields
	}
	fields["measuredFps"] = t.measuredFps
	fields["skippedFrames"] = t.skippedFrames
	fields["imageTapEncoded"] = t.imageTapEncoded
	fields["imageTapDropped"] = t.imageTapDropped
	return fields
}

func requestIDKey(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err == nil {
			return "s:" + value
		}
	}
	var num int64
	if err := json.Unmarshal(trimmed, &num); err == nil {
		return "i:" + strconv.FormatInt(num, 10)
	}
	return string(trimmed)
}

func helperInt(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case uint64:
		return int64(n)
	case uint:
		return int64(n)
	case json.Number:
		parsed, _ := n.Int64()
		return parsed
	default:
		return 0
	}
}

func mediaParamsFromAny(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	out := map[string]any{
		"width":       helperInt(m["width"]),
		"height":      helperInt(m["height"]),
		"fps":         helperInt(m["fps"]),
		"bitrateKbps": helperInt(m["bitrateKbps"]),
	}
	// Additive v0.2 cost-control and image-tap fields: only surfaced when the
	// helper/gateway reported them so legacy helper result shapes stay unchanged.
	for _, key := range []string{"scalePercent", "maxFps", "sourceWidth", "sourceHeight",
		"measuredFps", "skippedFrames", "droppedFrames", "bufferMinFps",
		"imageTapEncoded", "imageTapDropped"} {
		if value, ok := m[key]; ok {
			out[key] = helperInt(value)
		}
	}
	return out
}

func captureStartOptionsForConfig(cfg rtmedia.Config) map[string]any {
	return map[string]any{
		"scalePercent":     cfg.ScalePercent,
		"maxFps":           cfg.MaxFps,
		"imageTap":         true,
		"bufferMinFps":     cfg.Buffer.BufferMinFps,
		"imageTapQuality":  rtmedia.DefaultJPEGQuality,
		"imageTapMaxBytes": imageTapStartMaxBytes,
	}
}

// captureStartOptionsLocked returns helper CaptureStart options for the
// session's negotiated protocol version. v0.1 keeps the legacy empty options
// object; v0.2 passes the effective stored cost-control configuration.
// Callers must hold s.mu.
func (s *rtSession) captureStartOptionsLocked() map[string]any {
	if s.specVersion == rtproto.SpecVersionV2 {
		cfg := rtmedia.DefaultConfig()
		if s.v2 != nil {
			cfg = s.v2.config
		}
		return captureStartOptionsForConfig(cfg)
	}
	return map[string]any{}
}

func (s *rtSession) mediaStateLocked() map[string]any {
	var scope any
	if s.mediaScope != nil {
		scope = cloneAnyMap(s.mediaScope)
	}
	captureBackend := any(nil)
	if s.captureBackend != "" {
		captureBackend = s.captureBackend
	}
	encoder := any(nil)
	if s.encoder != "" {
		encoder = s.encoder
	}
	var requested any
	if s.requested != nil {
		requested = cloneAnyMap(s.requested)
	}
	var actual any
	if s.actual != nil {
		actual = cloneAnyMap(s.actual)
	}
	out := map[string]any{
		"state":          s.media,
		"scope":          scope,
		"captureBackend": captureBackend,
		"encoder":        encoder,
		"requested":      requested,
		"actual":         actual,
		"droppedFrames":  s.droppedFrames,
	}
	if s.lastError != nil {
		out["lastError"] = cloneAnyMap(s.lastError)
	}
	return out
}

func (s *rtSession) handleMediaState(peer rtPeer, frame WireFrame) {
	if fe := parseEmptyParams(frame.Params); fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	helper := s.helper
	streaming := s.media == "streaming"
	s.mu.Unlock()
	if helper != nil && streaming {
		if provider, ok := helper.(interface {
			MediaStatus(context.Context) (map[string]any, error)
		}); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			status, err := provider.MediaStatus(ctx)
			cancel()
			if err == nil {
				s.mu.Lock()
				if !s.ended && s.media == "streaming" && s.helper == helper {
					if actual := mediaParamsFromAny(status["actual"]); actual != nil {
						s.actual = actual
					}
					if dropped, ok := status["droppedFrames"]; ok {
						s.droppedFrames = helperInt(dropped)
					} else if actual, ok := status["actual"].(map[string]any); ok {
						if dropped, ok := actual["droppedFrames"]; ok {
							s.droppedFrames = helperInt(dropped)
						}
					}
					s.recordMediaTelemetryLocked(status, time.Now())
				}
				s.mu.Unlock()
			}
		}
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	result := s.mediaStateLocked()
	if s.specVersion == rtproto.SpecVersionV2 {
		historyWindowMs := rtmedia.DefaultHistoryWindowMs
		if s.v2 != nil {
			historyWindowMs = s.v2.buffer.Stats().HistoryWindowMs
		}
		result["historyWindowMs"] = historyWindowMs
	}
	s.mu.Unlock()
	s.sendResult(peer, frame.ID, result)
}

func mediaDeniedError(reason string) *rtError {
	retryable := reason == "timeout" || reason == "ui_unavailable"
	return &rtError{
		OcuCode:   "media/denied",
		Message:   "Capture consent was not granted",
		Retryable: retryable,
		Details:   map[string]any{"reason": reason},
	}
}

func mapHelperError(err error) *rtError {
	var herr *helperipc.HelperError
	if errors.As(err, &herr) {
		switch herr.OcuCode {
		case helperipc.CodeHelperVersionMismatch:
			return newSimpleDomainError("helper/version_mismatch", "Native helper version does not match the runtime")
		case "media/unavailable":
			return newSimpleDomainError("media/unavailable", "Screen capture or H.264 encoding is unavailable")
		default:
			return newRetryableDomainError("helper/unavailable", "Native helper is unavailable", nil)
		}
	}
	return newRetryableDomainError("helper/unavailable", "Native helper is unavailable", nil)
}

func (s *rtSession) handleMediaStart(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"commandId": {},
		"scope":     {},
	}, "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	commandID, fe := parseCommandID(params)
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	rawScope, ok := params["scope"]
	if !ok {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.scope", "required"))
		return
	}
	scopeObj, fe := decodeClosedParams(rawScope, map[string]struct{}{
		"kind":    {},
		"options": {},
	}, "params.scope")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	kind, fe := requiredString(scopeObj, "kind", "params.scope")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	if rawOptions, ok := scopeObj["options"]; ok {
		options, fe := decodeObjectRaw(rawOptions, "params.scope.options")
		if fe != nil {
			s.sendError(peer, frame.ID, newFieldError(fe))
			return
		}
		for key := range options {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.scope.options."+key, "unexpected_field"))
			return
		}
	}
	normalizedKind := rtcore.NormalizeNFC(kind)
	scopeNorm := map[string]any{"kind": normalizedKind, "options": map[string]any{}}
	digest, err := computeCommandDigest("media.start", map[string]any{"scope": scopeNorm})
	if err != nil {
		s.sendError(peer, frame.ID, newInternalError("Internal error"))
		return
	}
	requestKey := requestIDKey(frame.ID)

	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if s.lookupCommandLocked(peer, frame.ID, "media.start", commandID, digest) {
		s.mu.Unlock()
		return
	}
	if s.media == "starting" || s.media == "streaming" {
		rtErr := newReasonError("session/invalid_state", "Media is already active", "media_"+s.media)
		s.storeCommandErrorLocked("media.start", commandID, digest, rtErr)
		s.mu.Unlock()
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	if normalizedKind != "primaryMonitor" {
		rtErr := newReasonError("media/unsupported_scope", "Only primaryMonitor capture is supported", "unsupported_scope")
		s.storeCommandErrorLocked("media.start", commandID, digest, rtErr)
		s.mu.Unlock()
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	grantOK := s.grant != nil && s.grant.sessionID == s.sessionID && s.grant.epoch == s.epoch && s.grant.scopeKind == "primaryMonitor"
	guardsEnabled := s.safetyGuardsEnabled()
	if !grantOK && !guardsEnabled {
		s.grant = &rtCaptureGrant{sessionID: s.sessionID, epoch: s.epoch, scopeKind: "primaryMonitor"}
		grantOK = true
	}
	uiAvailable := s.server != nil && s.server.hasUI()
	if !grantOK && !uiAvailable {
		rtErr := mediaDeniedError("ui_unavailable")
		s.storeCommandErrorLocked("media.start", commandID, digest, rtErr)
		s.mu.Unlock()
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	s.commands[commandID] = &rtCommandEntry{method: "media.start", digest: digest, inFlight: true}
	s.mediaOp = true
	s.media = "starting"
	s.mediaScope = map[string]any{"kind": "primaryMonitor"}
	s.captureBackend = ""
	s.encoder = ""
	s.requested = nil
	s.actual = nil
	s.droppedFrames = 0
	s.resetMediaTelemetryLocked()
	s.lastError = nil
	s.mediaReason = ""
	s.bumpStateLocked()

	var captureReq *rtUIRequest
	if !grantOK {
		req, err := s.newUIRequestLocked("captureConsent", rtCaptureTTL)
		if err != nil {
			s.media = "stopped"
			s.mediaOp = false
			s.clearMediaFieldsLocked()
			rtErr := newInternalError("Internal error")
			s.storeCommandErrorLocked("media.start", commandID, digest, rtErr)
			s.bumpStateLocked()
			s.mu.Unlock()
			s.sendError(peer, frame.ID, rtErr)
			return
		}
		req.scope = map[string]any{"kind": "primaryMonitor"}
		req.message = "Open Computer Use will capture the primary monitor. A visible capture indicator will be shown. Capture can be stopped at any time."
		captureReq = req
	}
	sessionID := s.sessionID
	epoch := s.epoch
	s.mu.Unlock()

	if captureReq != nil && s.server != nil {
		sent := s.server.sendUIToUIs("ui.captureConsent", map[string]any{
			"requestId": captureReq.requestID,
			"sessionId": sessionID,
			"epoch":     epoch,
			"scope":     map[string]any{"kind": "primaryMonitor"},
			"message":   captureReq.message,
		})
		if sent == 0 {
			s.resolveUIRequest(captureReq.requestID, "ui_unavailable")
		}
	}
	go s.finishMediaStart(peer, frame.ID, requestKey, commandID, digest, captureReq)
}

func (s *rtSession) finishMediaStartFailure(peer rtPeer, id json.RawMessage, requestKey, commandID, digest string, rtErr *rtError) {
	s.mu.Lock()
	s.mediaOp = false
	ended := s.ended
	if !s.ended {
		if s.media == "starting" {
			s.media = "stopped"
			s.clearMediaFieldsLocked()
			s.mediaReason = ""
			helper := s.helper
			s.helper = nil
			s.mediaGen++
			s.bumpStateLocked()
			s.mu.Unlock()
			s.stopHelper(helper)
			s.mu.Lock()
		}
		s.storeCommandErrorLocked("media.start", commandID, digest, rtErr)
	}
	s.mu.Unlock()
	if !ended && !s.isRequestCancelled(requestKey) {
		s.sendError(peer, id, rtErr)
	}
}

func (s *rtSession) finishMediaStart(peer rtPeer, id json.RawMessage, requestKey, commandID, digest string, captureReq *rtUIRequest) {
	if captureReq != nil {
		var outcome string
		timer := time.NewTimer(time.Until(captureReq.expiresAt))
		select {
		case outcome = <-captureReq.decisionCh:
		case <-timer.C:
			s.resolveUIRequest(captureReq.requestID, "timeout")
			outcome = "timeout"
		case <-s.done:
			outcome = "invalidated"
		}
		timer.Stop()
		if outcome != "allow" {
			reason := outcome
			switch outcome {
			case "ui_unavailable":
				reason = "ui_unavailable"
			case "timeout":
				reason = "timeout"
			case "deny":
				reason = "denied"
			case "cancel", "cancelled", "invalidated", "turn_ended":
				reason = "cancelled"
			default:
				reason = "cancelled"
			}
			s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mediaDeniedError(reason))
			return
		}
		s.mu.Lock()
		if s.ended || s.media != "starting" {
			s.mu.Unlock()
			s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mediaDeniedError("cancelled"))
			return
		}
		s.grant = &rtCaptureGrant{sessionID: s.sessionID, epoch: s.epoch, scopeKind: "primaryMonitor"}
		s.mu.Unlock()
	}

	s.mu.Lock()
	if s.ended || s.media != "starting" {
		ended := s.ended
		s.mu.Unlock()
		if ended {
			s.mu.Lock()
			s.storeCommandErrorLocked("media.start", commandID, digest, mediaDeniedError("cancelled"))
			s.mu.Unlock()
			return
		}
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mediaDeniedError("cancelled"))
		return
	}
	s.mediaGen++
	gen := s.mediaGen
	s.mu.Unlock()

	exePath, err := helperExecutablePath()
	if err != nil {
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, newRetryableDomainError("helper/unavailable", "Native helper is unavailable", nil))
		return
	}
	identity, err := currentUserIdentity()
	if err != nil {
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, newRetryableDomainError("helper/unavailable", "Native helper is unavailable", nil))
		return
	}
	controlPipe, mediaPipe, err := helperipc.GeneratePipeNames(os.Getpid())
	if err != nil {
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, newRetryableDomainError("helper/unavailable", "Native helper is unavailable", nil))
		return
	}
	version := ""
	if s.server != nil {
		version = s.server.version
	}
	opts := helperipc.Options{
		ExecutablePath:     exePath,
		RuntimeVersion:     version,
		ControlPipe:        controlPipe,
		MediaPipe:          mediaPipe,
		SecurityDescriptor: currentUserAndSystemSDDL(identity),
		RuntimePID:         os.Getpid(),
		OnSample: func(sample helperipc.Sample) {
			s.onHelperSample(gen, sample)
		},
		OnImage: func(sample helperipc.ImageSample) {
			s.onHelperImageSample(gen, sample)
		},
		OnInterrupted: func(params map[string]any) {
			s.onHelperInterrupted(gen, params)
		},
		OnMediaClosed: func(err error) {
			s.onHelperMediaClosed(gen, err)
		},
		OnNotification: func(method string, params map[string]any) {
			s.onHelperNotification(gen, method, params)
		},
	}
	helper, err := realtimeStartHelper(opts)
	if err != nil {
		if mapped := mapHelperError(err); mapped.OcuCode == "helper/version_mismatch" && s.server != nil {
			s.server.setHelperFailure("helper/version_mismatch")
		}
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mapHelperError(err))
		return
	}
	if s.server != nil {
		s.server.setHelperCapabilities(helper.Capabilities())
	}
	s.mu.Lock()
	if s.ended || s.mediaGen != gen || s.media != "starting" {
		ended := s.ended
		s.mu.Unlock()
		helper.Close()
		if ended {
			s.mu.Lock()
			s.storeCommandErrorLocked("media.start", commandID, digest, mediaDeniedError("cancelled"))
			s.mu.Unlock()
			return
		}
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mediaDeniedError("cancelled"))
		return
	}
	s.helper = helper
	captureOptions := s.captureStartOptionsLocked()
	s.mu.Unlock()

	startCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	result, err := helper.CaptureStart(startCtx, map[string]any{"kind": "primaryMonitor"}, captureOptions)
	cancel()
	if err != nil {
		s.mu.Lock()
		if s.helper == helper {
			s.helper = nil
		}
		s.mu.Unlock()
		helper.Close()
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mapHelperError(err))
		return
	}
	s.metrics.setBaseQpcUs(rtHelperBaseQpcUs(result))

	s.mu.Lock()
	if s.ended || s.mediaGen != gen || s.media != "starting" || s.helper != helper {
		ended := s.ended
		s.mu.Unlock()
		s.stopHelper(helper)
		if ended {
			s.mu.Lock()
			s.storeCommandErrorLocked("media.start", commandID, digest, mediaDeniedError("cancelled"))
			s.mu.Unlock()
			return
		}
		s.finishMediaStartFailure(peer, id, requestKey, commandID, digest, mediaDeniedError("cancelled"))
		return
	}
	s.media = "streaming"
	s.mediaOp = false
	s.mediaScope = map[string]any{"kind": "primaryMonitor"}
	s.captureBackend, _ = result["captureBackend"].(string)
	if s.captureBackend == "" {
		s.captureBackend = "wgc"
	}
	s.encoder, _ = result["encoder"].(string)
	s.requested = mediaParamsFromAny(result["requested"])
	s.actual = mediaParamsFromAny(result["actual"])
	s.droppedFrames = helperInt(result["droppedFrames"])
	s.recordMediaTelemetryLocked(result, time.Now())
	s.lastError = nil
	s.mediaReason = ""
	s.resetImageBufferLocked(true)
	s.bumpStateLocked()
	chrome := s.stopChromeNotificationLocked(true)
	mediaState := s.mediaStateLocked()
	s.storeCommandResultLocked("media.start", commandID, digest, mediaState)
	s.mu.Unlock()

	s.sendStopChrome(chrome)
	if !s.isRequestCancelled(requestKey) {
		s.sendResult(peer, id, mediaState)
	}
}

func (s *rtSession) handleMediaStop(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"commandId": {},
	}, "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	commandID, fe := parseCommandID(params)
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	digest, err := computeCommandDigest("media.stop", map[string]any{})
	if err != nil {
		s.sendError(peer, frame.ID, newInternalError("Internal error"))
		return
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if s.lookupCommandLocked(peer, frame.ID, "media.stop", commandID, digest) {
		s.mu.Unlock()
		return
	}
	changed, helper, chrome := s.stopMediaLocked()
	if changed {
		s.bumpStateLocked()
	}
	result := s.mediaStateLocked()
	s.storeCommandResultLocked("media.stop", commandID, digest, result)
	s.mu.Unlock()
	s.stopHelper(helper)
	s.sendStopChrome(chrome)
	s.sendResult(peer, frame.ID, result)
}

// stopMediaLocked stops any active capture or in-flight start attempt. It is
// the shared internal path for controller media.stop and UI ui.stop: it
// cancels pending capture consent (never approving it), invalidates helper
// callbacks and returns the helper that must be shut down outside the lock.
// Caller holds s.mu.
func (s *rtSession) stopMediaLocked() (changed bool, helper rtHelper, chrome map[string]any) {
	changed = s.media != "stopped"
	// Cancel pending capture consent requests and start attempts.
	for requestID, req := range s.pendingUI {
		if req.kind == "captureConsent" {
			s.resolveUIRequestLocked(requestID, "cancelled")
			changed = true
		}
	}
	if s.v2 != nil {
		s.v2.imageResource = nil
	}
	s.mediaGen++
	s.mediaOp = false
	helper = s.helper
	s.helper = nil
	s.media = "stopped"
	s.clearMediaFieldsLocked()
	s.mediaReason = ""
	chrome = s.stopChromeNotificationLocked(false)
	return changed, helper, chrome
}

func (s *rtSession) onHelperSample(gen int64, sample helperipc.Sample) {
	if len(sample.AnnexB) == 0 {
		return
	}
	recvQpcUs := qpcNowUs()
	var meta map[string]any
	s.mu.Lock()
	if s.ended || s.mediaGen != gen || s.media != "streaming" {
		s.mu.Unlock()
		return
	}
	if s.captureReconfigInFlight {
		// Drop in-flight samples from the previous capture/geometry while a
		// media.configure restart is in progress.
		s.mu.Unlock()
		return
	}
	if s.videoSuppressed {
		s.metrics.framesSuppressed.Add(1)
		s.mu.Unlock()
		return
	}
	if int64(sample.DroppedFrames) > s.droppedFrames {
		s.droppedFrames = int64(sample.DroppedFrames)
	}
	w := int(sample.Width)
	h := int(sample.Height)
	needMeta := sample.IsKeyframe || !s.lastFrameMetaSet || w != s.lastFrameWidth || h != s.lastFrameHeight
	if needMeta {
		s.lastFrameMetaSet = true
		s.lastFrameWidth = w
		s.lastFrameHeight = h
		s.lastFramePTS = int64(sample.PtsUs)
		s.lastFrameKey = sample.IsKeyframe
		meta = map[string]any{
			"frameId":  sample.FrameSeq,
			"ptsUs":    sample.PtsUs,
			"keyframe": sample.IsKeyframe,
			"geometry": map[string]any{
				"width":  sample.Width,
				"height": sample.Height,
			},
			"scope": map[string]any{"kind": "primaryMonitor"},
		}
		for key, value := range s.mediaTelemetryFieldsLocked(time.Now()) {
			meta[key] = value
		}
	}
	s.mu.Unlock()
	s.metrics.observeMediaSample(sample.CaptureStartUs, sample.EncodeDoneUs, recvQpcUs)

	if s.server != nil && s.server.webrtc != nil {
		_ = s.server.webrtc.WriteVideoSample(sample.AnnexB, sample.PtsUs)
	}
	if meta != nil {
		s.enqueueFrameMeta(meta)
	}
}

func (s *rtSession) onHelperInterrupted(gen int64, params map[string]any) {
	s.handleMediaLost(gen, "media/capture_lost", "Screen capture was interrupted", "media/capture_lost")
}

func (s *rtSession) onHelperMediaClosed(gen int64, err error) {
	s.handleMediaLost(gen, "helper/unavailable", "Native media helper disconnected", "media/capture_lost")
}

func (s *rtSession) onHelperNotification(gen int64, method string, params map[string]any) {
	if method == "helper.closed" {
		s.handleMediaLost(gen, "helper/unavailable", "Native media helper disconnected", "media/capture_lost")
	}
}

func (s *rtSession) handleMediaLost(gen int64, ocuCode, message, interruption string) {
	s.mu.Lock()
	if s.ended || s.mediaGen != gen || s.media != "streaming" {
		s.mu.Unlock()
		return
	}
	s.media = "degraded"
	s.mediaReason = ocuCode
	s.lastError = map[string]any{"ocuCode": ocuCode, "message": message}
	s.videoSuppressed = false
	s.capturePausedForConfirm = false
	s.captureResumeInFlight = false
	s.captureReconfigInFlight = false
	s.resetMediaTelemetryLocked()
	if s.v2 != nil {
		s.v2.buffer.Clear()
		s.v2.limiter.Reset()
		s.v2.imageResource = nil
	}
	helper := s.helper
	s.helper = nil
	s.mediaGen++
	s.mediaOp = false
	chrome := s.stopChromeNotificationLocked(false)
	meta := map[string]any{
		"frameId":      0,
		"ptsUs":        s.lastFramePTS,
		"keyframe":     false,
		"geometry":     map[string]any{"width": s.lastFrameWidth, "height": s.lastFrameHeight},
		"scope":        map[string]any{"kind": "primaryMonitor"},
		"interruption": interruption,
	}
	for key, value := range s.mediaTelemetryFieldsLocked(time.Now()) {
		meta[key] = value
	}
	s.bumpStateLocked()
	s.mu.Unlock()
	s.stopHelper(helper)
	s.sendStopChrome(chrome)
	s.enqueueFrameMeta(meta)
}

func (s *rtSession) onKeyframeRequested() {
	s.mu.Lock()
	if s.ended || s.media != "streaming" || s.helper == nil {
		s.mu.Unlock()
		return
	}
	helper := s.helper
	gen := s.mediaGen
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = helper.Feedback(ctx, nil, nil, true)
		cancel()
		_ = gen
	}()
}

// pauseCaptureForConfirm stops the native capture before a confirmation dialog
// is shown, so dialog pixels can never enter the captured video stream. Frame
// forwarding is suppressed immediately and remains paused until the UI
// decision resolves and capture restarts.
func (s *rtSession) pauseCaptureForConfirm() {
	s.mu.Lock()
	s.videoSuppressed = true
	s.resetMediaTelemetryLocked()
	if s.v2 != nil {
		s.v2.buffer.Clear()
		s.v2.limiter.Reset()
		s.v2.imageResource = nil
	}
	s.mu.Unlock()

	s.captureOpMu.Lock()
	defer s.captureOpMu.Unlock()

	s.mu.Lock()
	if s.ended || s.media != "streaming" || s.helper == nil {
		s.mu.Unlock()
		return
	}
	helper := s.helper
	gen := s.mediaGen
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	err := helper.CaptureStop(ctx)
	cancel()

	s.mu.Lock()
	if err != nil {
		s.mu.Unlock()
		s.handleMediaLost(gen, "media/capture_lost", "Screen capture could not be paused for confirmation", "media/capture_lost")
		return
	}
	if s.ended || s.media != "streaming" || s.helper != helper || s.mediaGen != gen {
		s.mu.Unlock()
		return
	}
	s.videoSuppressed = true
	s.capturePausedForConfirm = true
	s.mu.Unlock()
}

// releaseConfirmCaptureLocked restores frame forwarding after a confirmation
// flow ends (resolved, failed before display, or cancelled). Caller holds s.mu.
func (s *rtSession) releaseConfirmCaptureLocked() {
	if s.capturePausedForConfirm {
		s.resumeConfirmCaptureLocked()
		return
	}
	s.videoSuppressed = false
}

// resumeConfirmCaptureLocked schedules capture restart after a confirmation
// request resolves. Caller holds s.mu.
func (s *rtSession) resumeConfirmCaptureLocked() {
	if !s.capturePausedForConfirm {
		return
	}
	s.capturePausedForConfirm = false
	if s.ended || s.media != "streaming" || s.helper == nil {
		s.videoSuppressed = false
		return
	}
	if s.captureResumeInFlight {
		return
	}
	s.captureResumeInFlight = true
	helper := s.helper
	gen := s.mediaGen
	go s.resumeCaptureAfterConfirm(helper, gen)
}

func (s *rtSession) resumeCaptureAfterConfirm(helper rtHelper, gen int64) {
	s.captureOpMu.Lock()
	defer s.captureOpMu.Unlock()

	s.mu.Lock()
	if s.ended || s.media != "streaming" || s.helper != helper || s.mediaGen != gen {
		s.captureResumeInFlight = false
		s.mu.Unlock()
		return
	}
	// The native dialog is already closed when the decision is delivered.
	s.videoSuppressed = false
	captureOptions := s.captureStartOptionsLocked()
	s.mu.Unlock()

	s.metrics.setBaseQpcUs(0)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	result, err := helper.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, captureOptions)
	cancel()

	s.mu.Lock()
	s.captureResumeInFlight = false
	if err != nil {
		s.mu.Unlock()
		s.handleMediaLost(gen, "media/capture_lost", "Screen capture did not resume after confirmation", "media/capture_lost")
		return
	}
	s.metrics.setBaseQpcUs(rtHelperBaseQpcUs(result))
	if s.ended || s.media != "streaming" || s.helper != helper || s.mediaGen != gen {
		s.mu.Unlock()
		return
	}
	s.captureBackend, _ = result["captureBackend"].(string)
	if s.captureBackend == "" {
		s.captureBackend = "wgc"
	}
	s.encoder, _ = result["encoder"].(string)
	s.requested = mediaParamsFromAny(result["requested"])
	s.actual = mediaParamsFromAny(result["actual"])
	if dropped := helperInt(result["droppedFrames"]); dropped > s.droppedFrames {
		s.droppedFrames = dropped
	}
	s.recordMediaTelemetryLocked(result, time.Now())
	s.lastError = nil
	s.mediaReason = ""
	s.videoSuppressed = false
	s.resetImageBufferLocked(true)
	s.mu.Unlock()
}
