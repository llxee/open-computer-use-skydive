//go:build windows

package runtimecmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"math"
	"sync/atomic"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const (
	imageTapStartMaxBytes   = 512 * 1024
	imagePullResponseBudget = MaxControlMessageBytes - 1024
	imagePullMaxEncodeTries = 40
	// imageResourceTTL bounds how long the single latest session-local
	// chunked image resource can be fetched. Multi-frame history window
	// transfers reuse the same resource with one manifest entry per frame
	// (at most MaxWindowFrames=16 frames at 16KiB ImageResourceChunkBytes,
	// bounded to <=4096 chunks), so 60s gives the client enough time to
	// fetch every chunk without unbounded retention.
	imageResourceTTL = 60 * time.Second
)

var imageResourceSeq atomic.Uint64

type rtImageResource struct {
	id        string
	createdAt time.Time
	plan      rtproto.ImageTransfer
}

// rtV2State is the runtime-side state introduced by the negotiated 0.2
// profile extension. It holds validated configuration, the bounded in-memory
// image buffer and the single latest session-local chunked image resource.
// Helper image-tap JPEG frames (negotiated media pipe FrameTypeImage) are
// ingested only while media is streaming and not paused/suppressed;
// images.pull serves direct bounded base64 frames and falls back to a
// manifest + images.chunk resource when the direct frame exceeds control budget.
type rtV2State struct {
	config           rtmedia.Config
	limiter          *rtmedia.FrameLimiter
	buffer           *rtmedia.ImageBuffer
	geometryRevision uint64
	imageResource    *rtImageResource

	tapAccepted       uint64
	tapInvalid        uint64
	tapSuppressed     uint64
	tapRateDropped    uint64
	tapBufferRejected uint64
	tapHelperDropped  uint64

	// Additive v0 overlay agent surfaces. The sequence counters are
	// monotonic per runtime session state and shared by every ui.agentCursor
	// and ui.overlayAnnotation notification; the shown flags let lifecycle
	// cleanup hide/clear exactly what is still visible. All fields are
	// guarded by rtSession.mu.
	agentCursorSeq   int64
	agentCursorShown bool
	annotationSeq    int64
	annotationShown  bool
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
	return &rtV2State{config: cfg, limiter: limiter, buffer: buffer, geometryRevision: 1}, nil
}

// resetImageBufferLocked clears buffered images at capture lifecycle
// boundaries so stale frames from a prior capture/config/turn cannot leak.
// Callers must hold s.mu.
func (s *rtSession) resetImageBufferLocked(bumpGeometry bool) {
	if s.v2 == nil {
		return
	}
	s.v2.buffer.Clear()
	s.v2.limiter.Reset()
	s.v2.imageResource = nil
	if bumpGeometry {
		s.v2.geometryRevision++
	}
}

func (v2 *rtV2State) tapStatsMapLocked() map[string]any {
	return map[string]any{
		"accepted":         v2.tapAccepted,
		"invalid":          v2.tapInvalid,
		"suppressed":       v2.tapSuppressed,
		"rateDropped":      v2.tapRateDropped,
		"bufferRejected":   v2.tapBufferRejected,
		"helperDropped":    v2.tapHelperDropped,
		"geometryRevision": v2.geometryRevision,
	}
}

// onHelperImageSample ingests one helper image-tap JPEG frame into the bounded
// v2 image buffer. Frames are accepted only while the session is streaming and
// capture is not paused/suppressed (confirmation pause, reconfigure or
// control.pause); they are never pushed to the model without an explicit
// images.pull request.
func (s *rtSession) onHelperImageSample(gen int64, sample helperipc.ImageSample) {
	if len(sample.Data) == 0 {
		return
	}
	s.mu.Lock()
	if s.ended || s.mediaGen != gen || s.media != "streaming" {
		s.mu.Unlock()
		return
	}
	if s.server != nil && s.server.overlayProtectionDegraded() {
		// Fail-closed overlay protection: suppress helper image-tap ingestion
		// while degraded so no frame from a potentially exposed overlay enters
		// the buffer. Media/video state itself stays streaming.
		if v2, err := s.ensureV2Locked(); err == nil {
			v2.tapSuppressed++
		}
		s.mu.Unlock()
		return
	}
	if s.videoSuppressed || s.capturePausedForConfirm || s.captureReconfigInFlight ||
		s.execution == "paused" {
		if s.v2 != nil {
			s.v2.tapSuppressed++
		}
		s.mu.Unlock()
		return
	}
	v2, err := s.ensureV2Locked()
	if err != nil {
		s.mu.Unlock()
		return
	}
	if sample.PtsUs > math.MaxInt64 || sample.CapturedAtUs > math.MaxInt64 {
		v2.tapInvalid++
		s.mu.Unlock()
		return
	}
	if uint64(sample.DroppedImages) > v2.tapHelperDropped {
		v2.tapHelperDropped = uint64(sample.DroppedImages)
	}
	if !v2.limiter.Allow(time.UnixMicro(int64(sample.PtsUs))) {
		v2.tapRateDropped++
		s.mu.Unlock()
		return
	}
	meta := rtmedia.FrameMeta{
		FrameID:          sample.FrameID,
		PtsUs:            int64(sample.PtsUs),
		CapturedAtUs:     time.Now().UnixMicro(),
		GeometryRevision: v2.geometryRevision,
		SourceWidth:      int(sample.SourceWidth),
		SourceHeight:     int(sample.SourceHeight),
		ImageWidth:       int(sample.ImageWidth),
		ImageHeight:      int(sample.ImageHeight),
		ScalePercent:     int(sample.ScalePercent),
		Format:           rtmedia.FormatJPEG,
		ByteSize:         len(sample.Data),
		Quality:          int(sample.Quality),
		MonitorLeft:      sample.MonitorLeft,
		MonitorTop:       sample.MonitorTop,
		MonitorRight:     sample.MonitorRight,
		MonitorBottom:    sample.MonitorBottom,
		DPI:              int(sample.DPI),
	}
	image := rtmedia.EncodedImage{FrameMeta: meta, Data: append([]byte(nil), sample.Data...)}
	if err := image.Validate(); err != nil {
		v2.tapInvalid++
		s.mu.Unlock()
		return
	}
	if err := v2.buffer.Push(image); err != nil {
		if rtmedia.ErrorCode(err) == rtmedia.CodeFrameTooLarge ||
			rtmedia.ErrorCode(err) == rtmedia.CodeBufferStopped {
			v2.tapBufferRejected++
		} else {
			v2.tapInvalid++
		}
		s.mu.Unlock()
		return
	}
	v2.tapAccepted++
	s.mu.Unlock()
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

func mediaConfigStringSlice(v any) []string {
	switch values := v.(type) {
	case []string:
		out := make([]string, len(values))
		copy(out, values)
		return out
	case []any:
		out := make([]string, 0, len(values))
		for _, item := range values {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return []string{}
	}
}

// mediaConfigSnapshotLocked returns the live capture parameter snapshot for
// media.configure results. Callers must hold s.mu.
func (s *rtSession) mediaConfigSnapshotLocked(cfg rtmedia.Config) map[string]any {
	if s.actual != nil {
		actual := cloneAnyMap(s.actual)
		if _, ok := actual["scalePercent"]; !ok {
			actual["scalePercent"] = cfg.ScalePercent
		}
		if _, ok := actual["maxFps"]; !ok {
			actual["maxFps"] = cfg.MaxFps
		}
		if _, ok := actual["bufferMinFps"]; !ok {
			actual["bufferMinFps"] = cfg.Buffer.BufferMinFps
		}
		return actual
	}
	return map[string]any{
		"scalePercent": cfg.ScalePercent,
		"maxFps":       cfg.MaxFps,
		"bufferMinFps": cfg.Buffer.BufferMinFps,
	}
}

func (s *rtSession) mediaConfigSnapshot(cfg rtmedia.Config) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mediaConfigSnapshotLocked(cfg)
}

type mediaConfigApplyOutcome struct {
	applied     bool
	state       string
	limitations []string
	actual      map[string]any
	errorObj    map[string]any
}

// applyMediaConfigToCapture applies a validated configuration change to an
// active helper capture. maxFps/bitrate changes apply live via
// capture.configure; scalePercent changes either apply live (if the helper
// supports it) or restart capture cleanly with the new geometry. Failures are
// reported truthfully (never faked as applied).
func (s *rtSession) applyMediaConfigToCapture(helper rtHelper, gen int64, newConfig rtmedia.Config, scaleChanged, maxFpsChanged, bufferMinFpsChanged bool) mediaConfigApplyOutcome {
	var opts helperipc.CaptureConfigureOptions
	if scaleChanged {
		scale := newConfig.ScalePercent
		opts.ScalePercent = &scale
	}
	if scaleChanged || maxFpsChanged {
		fps := newConfig.MaxFps
		opts.MaxFps = &fps
	}
	if scaleChanged || maxFpsChanged || bufferMinFpsChanged {
		bufferMinFps := newConfig.Buffer.BufferMinFps
		opts.BufferMinFps = &bufferMinFps
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	configureResult, err := helper.CaptureConfigure(ctx, opts)
	cancel()
	if err != nil {
		var herr *helperipc.HelperError
		if errors.As(err, &herr) && herr.OcuCode == helperipc.CodeHelperUnsupported {
			return mediaConfigApplyOutcome{
				applied:     false,
				state:       "degraded",
				limitations: []string{"helper_configure_unsupported"},
				actual:      s.mediaConfigSnapshot(newConfig),
				errorObj: map[string]any{
					"ocuCode": herr.OcuCode,
					"message": herr.Message,
				},
			}
		}
		message := "Native media helper configure failed"
		if mapped := mapHelperError(err); mapped != nil && mapped.Message != "" {
			message = mapped.Message
		}
		s.handleMediaLost(gen, "helper/unavailable", "Native media helper configure failed", "media/capture_lost")
		return mediaConfigApplyOutcome{
			applied:     false,
			state:       "degraded",
			limitations: []string{"media_configure_helper_apply_failed"},
			actual:      s.mediaConfigSnapshot(newConfig),
			errorObj: map[string]any{
				"ocuCode": "helper/unavailable",
				"message": message,
			},
		}
	}

	requiresRestart, _ := configureResult["requiresRestart"].(bool)
	applied := true
	if v, ok := configureResult["appliedToCapture"].(bool); ok {
		applied = v
	}
	if !requiresRestart && applied {
		actual := mediaParamsFromAny(configureResult["actual"])
		if actual == nil {
			actual = s.mediaConfigSnapshot(newConfig)
		} else {
			if _, ok := actual["scalePercent"]; !ok {
				actual["scalePercent"] = newConfig.ScalePercent
			}
			if _, ok := actual["maxFps"]; !ok {
				actual["maxFps"] = newConfig.MaxFps
			}
			if _, ok := actual["bufferMinFps"]; !ok {
				actual["bufferMinFps"] = newConfig.Buffer.BufferMinFps
			}
		}
		requested := mediaParamsFromAny(configureResult["requested"])
		s.mu.Lock()
		if !s.ended && s.mediaGen == gen && s.media == "streaming" && s.helper == helper {
			s.actual = cloneAnyMap(actual)
			if requested != nil {
				s.requested = cloneAnyMap(requested)
			}
			if scaleChanged && s.v2 != nil {
				s.v2.geometryRevision++
			}
		}
		s.mu.Unlock()
		return mediaConfigApplyOutcome{
			applied:     true,
			state:       "configured",
			limitations: mediaConfigStringSlice(configureResult["limitations"]),
			actual:      actual,
		}
	}

	if requiresRestart || scaleChanged {
		return s.restartCaptureForConfig(helper, gen, newConfig)
	}

	limitations := mediaConfigStringSlice(configureResult["limitations"])
	if len(limitations) == 0 {
		limitations = []string{"helper_configure_not_applied"}
	}
	return mediaConfigApplyOutcome{
		applied:     false,
		state:       "degraded",
		limitations: limitations,
		actual:      s.mediaConfigSnapshot(newConfig),
	}
}

// restartCaptureForConfig stops and restarts helper capture with the new
// StartOptions (scalePercent/maxFps) when a scale change cannot be applied
// live. It serializes with confirmation pause/resume via captureOpMu and drops
// stale in-flight samples from the old geometry while restarting.
func (s *rtSession) restartCaptureForConfig(helper rtHelper, gen int64, cfg rtmedia.Config) mediaConfigApplyOutcome {
	s.captureOpMu.Lock()
	defer s.captureOpMu.Unlock()

	s.mu.Lock()
	if s.ended || s.media != "streaming" || s.helper != helper || s.mediaGen != gen {
		s.mu.Unlock()
		return mediaConfigApplyOutcome{
			applied:     false,
			state:       "degraded",
			limitations: []string{"media_state_changed"},
			actual:      s.mediaConfigSnapshot(cfg),
		}
	}
	if s.capturePausedForConfirm {
		// Capture is intentionally stopped while a native confirmation dialog
		// is visible. The new config is stored and will be passed to
		// CaptureStart when the dialog resolves and capture resumes.
		actual := s.mediaConfigSnapshotLocked(cfg)
		s.mu.Unlock()
		return mediaConfigApplyOutcome{
			applied:     false,
			state:       "configured",
			limitations: []string{"capture_paused_config_applied_on_resume"},
			actual:      actual,
		}
	}
	s.captureReconfigInFlight = true
	s.mu.Unlock()

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 5*time.Second)
	stopErr := helper.CaptureStop(stopCtx)
	cancelStop()
	var startResult map[string]any
	var startErr error
	if stopErr == nil {
		startCtx, cancelStart := context.WithTimeout(context.Background(), 10*time.Second)
		startResult, startErr = helper.CaptureStart(startCtx, map[string]any{"kind": "primaryMonitor"}, captureStartOptionsForConfig(cfg))
		cancelStart()
	}

	if stopErr == nil && startErr == nil {
		s.metrics.setBaseQpcUs(rtHelperBaseQpcUs(startResult))
		s.mu.Lock()
		if s.ended || s.media != "streaming" || s.helper != helper || s.mediaGen != gen {
			s.captureReconfigInFlight = false
			actual := s.mediaConfigSnapshotLocked(cfg)
			s.mu.Unlock()
			return mediaConfigApplyOutcome{
				applied:     false,
				state:       "degraded",
				limitations: []string{"media_state_changed"},
				actual:      actual,
			}
		}
		s.captureReconfigInFlight = false
		s.captureBackend, _ = startResult["captureBackend"].(string)
		if s.captureBackend == "" {
			s.captureBackend = "wgc"
		}
		s.encoder, _ = startResult["encoder"].(string)
		s.requested = mediaParamsFromAny(startResult["requested"])
		s.actual = mediaParamsFromAny(startResult["actual"])
		if s.actual == nil {
			s.actual = map[string]any{
				"scalePercent": cfg.ScalePercent,
				"maxFps":       cfg.MaxFps,
			}
		}
		if _, ok := s.actual["scalePercent"]; !ok {
			s.actual["scalePercent"] = cfg.ScalePercent
		}
		if _, ok := s.actual["maxFps"]; !ok {
			s.actual["maxFps"] = cfg.MaxFps
		}
		if _, ok := s.actual["bufferMinFps"]; !ok {
			s.actual["bufferMinFps"] = cfg.Buffer.BufferMinFps
		}
		if dropped := helperInt(startResult["droppedFrames"]); dropped > s.droppedFrames {
			s.droppedFrames = dropped
		}
		s.lastError = nil
		s.mediaReason = ""
		if s.v2 != nil {
			s.v2.geometryRevision++
		}
		actual := cloneAnyMap(s.actual)
		s.mu.Unlock()
		return mediaConfigApplyOutcome{
			applied:     true,
			state:       "configured",
			limitations: []string{},
			actual:      actual,
		}
	}

	s.mu.Lock()
	s.captureReconfigInFlight = false
	s.mu.Unlock()
	message := "Screen capture restart for media.configure failed"
	s.handleMediaLost(gen, "helper/unavailable", message, "media/capture_lost")
	return mediaConfigApplyOutcome{
		applied:     false,
		state:       "degraded",
		limitations: []string{"media_configure_helper_apply_failed"},
		actual:      s.mediaConfigSnapshot(cfg),
		errorObj: map[string]any{
			"ocuCode": "helper/unavailable",
			"message": message,
		},
	}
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
	// Commit the validated config so it persists for later media.start/resume
	// even if applying it to the live capture fails.
	v2.config = newConfig
	v2.limiter = newLimiter
	v2.buffer = newBuffer
	v2.imageResource = nil
	// Invalidate cached helper telemetry so pre-configure measured FPS/drop
	// counters cannot be attributed to the new configuration. It stays 0 until
	// the next streaming media.state MediaStatus refresh (or live sample header
	// for droppedFrames) reports fresh values.
	s.resetMediaTelemetryLocked()
	s.droppedFrames = 0
	stats := v2.buffer.Stats()
	limiterReport := newLimiter.Report()

	active := !s.ended && s.media == "streaming" && s.helper != nil
	pausedForConfirm := s.capturePausedForConfirm
	helper := s.helper
	gen := s.mediaGen
	actualSnapshot := s.mediaConfigSnapshotLocked(newConfig)
	s.mu.Unlock()

	scaleChanged := newConfig.ScalePercent != base.ScalePercent
	maxFpsChanged := newConfig.MaxFps != base.MaxFps
	bufferMinFpsChanged := newConfig.Buffer.BufferMinFps != base.Buffer.BufferMinFps

	result := map[string]any{
		"state":       "configured",
		"requested":   effective["requested"],
		"effective":   effective["effective"],
		"defaults":    effective["defaults"],
		"actual":      actualSnapshot,
		"limiter":     jsonSafeValue(limiterReport),
		"stats":       stats,
		"limitations": []string{},
	}
	result["appliedToCapture"] = false

	if !active {
		result["limitations"] = []string{"config_stored_for_next_media_start"}
		_ = peer.sendResult(frame.ID, result)
		return
	}
	if pausedForConfirm {
		result["limitations"] = []string{"capture_paused_config_applied_on_resume"}
		_ = peer.sendResult(frame.ID, result)
		return
	}
	if !scaleChanged && !maxFpsChanged && !bufferMinFpsChanged {
		// Only buffer/image-config changes were requested; active capture
		// already uses the effective scalePercent/maxFps/bufferMinFps.
		result["appliedToCapture"] = true
		_ = peer.sendResult(frame.ID, result)
		return
	}

	outcome := s.applyMediaConfigToCapture(helper, gen, newConfig, scaleChanged, maxFpsChanged, bufferMinFpsChanged)
	result["state"] = outcome.state
	result["appliedToCapture"] = outcome.applied
	result["limitations"] = outcome.limitations
	if outcome.actual != nil {
		result["actual"] = outcome.actual
	}
	if outcome.errorObj != nil {
		result["error"] = outcome.errorObj
	}
	if outcome.limitations == nil {
		result["limitations"] = []string{}
	}
	_ = peer.sendResult(frame.ID, result)
}

type imageDirectEntry struct {
	meta rtmedia.FrameMeta
	data []byte
	b64  string
}

// imageWindowMeta carries the additive history window response summary for a
// PullKindWindow images.pull result. It is only attached to window results;
// latest/lastN/since responses keep their existing shape.
type imageWindowMeta struct {
	requestedWindowMs  int
	endMs              int
	availableWindowMs  int64
	oldestCapturedAtUs int64
	newestCapturedAtUs int64
	truncated          bool
	degraded           bool
	degradedReasons    []string
	staleGeometry      bool
}

func (m *imageWindowMeta) addReason(reason string) {
	if m == nil || reason == "" {
		return
	}
	if !containsString(m.degradedReasons, reason) {
		m.degradedReasons = append(m.degradedReasons, reason)
	}
	m.degraded = true
}

func applyImageWindowMeta(result map[string]any, meta *imageWindowMeta) {
	if result == nil || meta == nil {
		return
	}
	reasons := meta.degradedReasons
	if reasons == nil {
		reasons = []string{}
	}
	result["requestedWindowMs"] = meta.requestedWindowMs
	result["endMs"] = meta.endMs
	result["availableWindowMs"] = meta.availableWindowMs
	result["oldestCapturedAtUs"] = meta.oldestCapturedAtUs
	result["newestCapturedAtUs"] = meta.newestCapturedAtUs
	result["degraded"] = meta.degraded
	result["degradedReasons"] = reasons
	result["staleGeometry"] = meta.staleGeometry
}

// syncImageWindowBounds aligns the additive capturedAt bounds with the frames
// actually returned after MaxBytes trimming or control-budget frame omission.
func syncImageWindowBounds(meta *imageWindowMeta, entries []imageDirectEntry) {
	if meta == nil {
		return
	}
	if len(entries) == 0 {
		meta.oldestCapturedAtUs = 0
		meta.newestCapturedAtUs = 0
		return
	}
	meta.oldestCapturedAtUs = entries[0].meta.CapturedAtUs
	meta.newestCapturedAtUs = entries[len(entries)-1].meta.CapturedAtUs
}

func applyImageWindowMetaForEntries(result map[string]any, meta *imageWindowMeta, entries []imageDirectEntry) {
	syncImageWindowBounds(meta, entries)
	applyImageWindowMeta(result, meta)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func appendUniqueString(values []string, value string) []string {
	if value == "" || containsString(values, value) {
		return values
	}
	return append(values, value)
}

func imageDirectEntriesToEncoded(entries []imageDirectEntry) []rtmedia.EncodedImage {
	frames := make([]rtmedia.EncodedImage, len(entries))
	for i, entry := range entries {
		frames[i] = rtmedia.EncodedImage{FrameMeta: entry.meta, Data: entry.data}
	}
	return frames
}

func buildChunkedImagesResult(entries []imageDirectEntry, plan rtproto.ImageTransfer, resource *rtImageResource,
	truncated bool, stats rtmedia.BufferStats, tapStats map[string]any, mediaTelemetry map[string]any,
	limitations []string) map[string]any {
	chunkCount := 0
	for _, entry := range plan.Manifest {
		chunkCount += entry.ChunkCount
	}
	result := map[string]any{
		"state":       "ok",
		"count":       len(entries),
		"manifest":    plan.Manifest,
		"chunks":      []any{},
		"totalBytes":  plan.TotalBytes,
		"truncated":   truncated,
		"stats":       jsonSafeValue(stats),
		"tapStats":    jsonSafeValue(tapStats),
		"limitations": limitations,
		"resource": map[string]any{
			"resourceId":     resource.id,
			"transport":      "chunked",
			"chunkSizeBytes": rtproto.ImageResourceChunkBytes,
			"chunkCount":     chunkCount,
			"totalBytes":     plan.TotalBytes,
			"expiresAt":      resource.createdAt.Add(imageResourceTTL).Format(time.RFC3339Nano),
		},
	}
	return mergeMediaTelemetry(result, mediaTelemetry)
}

// installChunkedImageResource creates and stores the single latest
// session-local chunked image resource, replacing any previous resource.
func (s *rtSession) installChunkedImageResource(peer rtPeer, frameID json.RawMessage, plan rtproto.ImageTransfer) (*rtImageResource, bool) {
	resource := &rtImageResource{
		id:        fmt.Sprintf("imgres_%d", imageResourceSeq.Add(1)),
		createdAt: time.Now().UTC(),
		plan:      plan,
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frameID, newSimpleDomainError("session/ended", "Session has ended"))
		return nil, false
	}
	v2Now, ensureErr := s.ensureV2Locked()
	if ensureErr != nil {
		s.mu.Unlock()
		s.sendError(peer, frameID, newInternalError("Internal error"))
		return nil, false
	}
	v2Now.imageResource = resource
	s.mu.Unlock()
	return resource, true
}

func makeImageDirectEntry(meta rtmedia.FrameMeta, data []byte) imageDirectEntry {
	return imageDirectEntry{
		meta: meta,
		data: data,
		b64:  base64.StdEncoding.EncodeToString(data),
	}
}

func imagePullBaseLimitations() []string {
	return []string{"overlay_exclusion_unverified"}
}

func addImageLimitation(limitations []string, code string) []string {
	for _, existing := range limitations {
		if existing == code {
			return limitations
		}
	}
	return append(limitations, code)
}

func mergeMediaTelemetry(target map[string]any, telemetry map[string]any) map[string]any {
	for key, value := range telemetry {
		target[key] = value
	}
	return target
}

func imageFrameMap(entry imageDirectEntry, mediaTelemetry map[string]any) map[string]any {
	meta := entry.meta
	out := map[string]any{
		"frameId":          meta.FrameID,
		"ptsUs":            meta.PtsUs,
		"capturedAtUs":     meta.CapturedAtUs,
		"geometryRevision": meta.GeometryRevision,
		"sourceWidth":      meta.SourceWidth,
		"sourceHeight":     meta.SourceHeight,
		"imageWidth":       meta.ImageWidth,
		"imageHeight":      meta.ImageHeight,
		"scalePercent":     meta.ScalePercent,
		"format":           string(meta.Format),
		"byteSize":         meta.ByteSize,
		"key":              meta.Key,
		"quality":          meta.Quality,
		"monitorLeft":      meta.MonitorLeft,
		"monitorTop":       meta.MonitorTop,
		"monitorRight":     meta.MonitorRight,
		"monitorBottom":    meta.MonitorBottom,
		"dpi":              meta.DPI,
		"data":             entry.b64,
	}
	return mergeMediaTelemetry(out, mediaTelemetry)
}

func buildDirectImagesResult(entries []imageDirectEntry, truncated bool, stats rtmedia.BufferStats,
	tapStats map[string]any, mediaTelemetry map[string]any, limitations []string) map[string]any {
	frames := make([]map[string]any, 0, len(entries))
	totalBytes := 0
	for _, entry := range entries {
		frames = append(frames, imageFrameMap(entry, mediaTelemetry))
		totalBytes += len(entry.data)
	}
	result := map[string]any{
		"state":       "ok",
		"count":       len(entries),
		"frames":      frames,
		"truncated":   truncated,
		"totalBytes":  totalBytes,
		"stats":       jsonSafeValue(stats),
		"tapStats":    jsonSafeValue(tapStats),
		"limitations": limitations,
	}
	return mergeMediaTelemetry(result, mediaTelemetry)
}

func directResultSize(result map[string]any) int {
	raw, err := json.Marshal(result)
	if err != nil {
		return int(^uint(0) >> 1)
	}
	return len(raw)
}

func containsInt(values []int, target int) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

// reencodeJpegForBudget deterministically lowers JPEG quality and then
// downscales the decoded frame until fits(meta, data) is true. It never
// truncates or emits corrupt base64: every candidate is a complete JPEG.
func reencodeJpegForBudget(meta rtmedia.FrameMeta, data []byte,
	fits func(rtmedia.FrameMeta, []byte) bool) (rtmedia.FrameMeta, []byte, bool) {
	if meta.Format != rtmedia.FormatJPEG {
		return rtmedia.FrameMeta{}, nil, false
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return rtmedia.FrameMeta{}, nil, false
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w < rtmedia.MinDimension || h < rtmedia.MinDimension {
		return rtmedia.FrameMeta{}, nil, false
	}
	startQuality := meta.Quality
	if startQuality < rtmedia.MinJPEGQuality || startQuality > rtmedia.MaxJPEGQuality {
		startQuality = rtmedia.DefaultJPEGQuality
	}
	qualities := make([]int, 0, 8)
	for _, q := range []int{startQuality, 70, 55, 40, 25, 15, 10, 1} {
		if q <= startQuality && q >= rtmedia.MinJPEGQuality && !containsInt(qualities, q) {
			qualities = append(qualities, q)
		}
	}
	scales := []float64{1.0, 0.8, 0.65, 0.5, 0.35, 0.25, 0.15, 0.10, 0.05}
	attempts := 0
	for _, scale := range scales {
		targetW := int(math.Round(float64(w) * scale))
		targetH := int(math.Round(float64(h) * scale))
		if targetW < rtmedia.MinDimension {
			targetW = rtmedia.MinDimension
		}
		if targetH < rtmedia.MinDimension {
			targetH = rtmedia.MinDimension
		}
		if targetW > w {
			targetW = w
		}
		if targetH > h {
			targetH = h
		}
		for _, quality := range qualities {
			attempts++
			if attempts > imagePullMaxEncodeTries {
				return rtmedia.FrameMeta{}, nil, false
			}
			identity := rtmedia.FrameMeta{
				FrameID:          meta.FrameID,
				PtsUs:            meta.PtsUs,
				CapturedAtUs:     meta.CapturedAtUs,
				GeometryRevision: meta.GeometryRevision,
				Key:              meta.Key,
				MonitorLeft:      meta.MonitorLeft,
				MonitorTop:       meta.MonitorTop,
				MonitorRight:     meta.MonitorRight,
				MonitorBottom:    meta.MonitorBottom,
				DPI:              meta.DPI,
			}
			opts := rtmedia.DefaultEncodeOptions()
			opts.Format = rtmedia.FormatJPEG
			opts.JPEGQuality = quality
			opts.ScalePercent = rtmedia.DefaultScalePercent
			opts.MaxWidth = targetW
			opts.MaxHeight = targetH
			encoded, encErr := rtmedia.EncodeFrame(img, identity, opts)
			if encErr != nil {
				continue
			}
			outMeta := encoded.FrameMeta
			outMeta.SourceWidth = meta.SourceWidth
			outMeta.SourceHeight = meta.SourceHeight
			outMeta.ScalePercent = meta.ScalePercent
			outMeta.Format = rtmedia.FormatJPEG
			outMeta.Quality = quality
			outMeta.ByteSize = len(encoded.Data)
			candidate := rtmedia.EncodedImage{FrameMeta: outMeta, Data: encoded.Data}
			if err := candidate.Validate(); err != nil {
				continue
			}
			if fits(outMeta, encoded.Data) {
				return outMeta, encoded.Data, true
			}
		}
	}
	return rtmedia.FrameMeta{}, nil, false
}

func (s *rtSession) handleImagesPull(peer rtPeer, frame WireFrame) {
	params, err := rtproto.DecodeImagePullParams(frame.Params)
	if err != nil {
		sendV2Error(peer, frame.ID, err)
		return
	}
	if rtErr := s.overlayProtectionGateError(); rtErr != nil {
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	req, err := params.ToPullRequest()
	if err != nil {
		sendV2Error(peer, frame.ID, err)
		return
	}

	s.mu.Lock()
	native := s.nativeInput
	ended := s.ended
	s.mu.Unlock()
	if !native {
		s.handleImagesPullWithGuard(peer, frame, req, nil, nil, "")
		return
	}
	if ended {
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	// Native frames.pull prepares an input guard via a blocking PowerShell
	// observation. Run it off the control read loop (with request
	// cancellation) so cancel/stop and other control events stay responsive.
	frameCopy := frame
	frameCopy.ID = append(json.RawMessage(nil), frame.ID...)
	frameCopy.Params = nil
	key := requestIDKey(frameCopy.ID)
	ctx, done := s.beginRequest(key)
	go s.runNativeImagesPull(peer, frameCopy, req, key, ctx, done)
}

func (s *rtSession) runNativeImagesPull(peer rtPeer, frame WireFrame, req rtmedia.PullRequest, key string, ctx context.Context, done func()) {
	defer done()
	s.observeMu.Lock()
	defer s.observeMu.Unlock()
	if s.nativeImagesPullCancelled(ctx, key) {
		return
	}
	guardObs, rtErr := fetchRealtimeDesktopObservation(ctx, 0, 500)
	if s.nativeImagesPullCancelled(ctx, key) {
		return
	}
	if rtErr != nil {
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	guard, cancelled, rtErr := s.installNativeInputGuardSnapshot(ctx, key, guardObs)
	if cancelled {
		return
	}
	if rtErr != nil {
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	s.handleImagesPullWithGuard(peer, frame, req, guard, ctx, key)
}

func (s *rtSession) nativeImagesPullCancelled(ctx context.Context, key string) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended || (key != "" && s.cancelledRequestKeys[key])
}

func nativeInputGuardMap(obs *rtDesktopObservation, snapshotID string, observationRevision, geometryRevision int64, observedAt time.Time) map[string]any {
	foregroundID := int64(0)
	var foreground any
	if obs != nil && obs.Foreground != nil {
		foregroundID = obs.Foreground.WindowID
		foreground = desktopWindowToMap(*obs.Foreground)
	}
	return map[string]any{
		"snapshotId":          snapshotID,
		"observationRevision": observationRevision,
		"geometryRevision":    geometryRevision,
		"observedAt":          observedAt.UTC().Format(time.RFC3339),
		"scope":               "desktop",
		"windowId":            foregroundID,
		"virtualScreen":       rectToMap(obs.VirtualScreen),
		"foregroundWindow":    foreground,
	}
}

func (s *rtSession) installNativeInputGuardSnapshot(ctx context.Context, key string, desktopObs *rtDesktopObservation) (map[string]any, bool, *rtError) {
	if desktopObs == nil {
		return nil, false, newInternalError("Observation backend returned invalid data")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || (ctx != nil && ctx.Err() != nil) || (key != "" && s.cancelledRequestKeys[key]) {
		return nil, true, nil
	}
	s.nextSnapshotSeq++
	snapID := "snap_" + itoa(s.nextSnapshotSeq)
	s.observationRevision++
	fgID := int64(0)
	fgBounds := rtcore.Rect{}
	var fgPID int
	var fgTitle, fgProcess, fgClass string
	if desktopObs.Foreground != nil {
		fgID = desktopObs.Foreground.WindowID
		fgPID = desktopObs.Foreground.PID
		fgTitle = desktopObs.Foreground.WindowTitle
		fgProcess = desktopObs.Foreground.ProcessName
		fgClass = desktopObs.Foreground.WindowClass
		fgBounds = desktopObs.Foreground.Bounds
	}
	if !s.hasPrevDesktop || s.prevScope != "desktop" || s.prevDesktopBounds != desktopObs.VirtualScreen ||
		s.prevWindowID != fgID || s.prevBounds != fgBounds {
		s.geometryRevision++
		s.prevDesktopBounds = desktopObs.VirtualScreen
		s.prevWindowID = fgID
		s.prevBounds = fgBounds
		s.hasPrevDesktop = true
	}
	s.prevScope = "desktop"
	snapshot := &rtSnapshot{
		id:                  snapID,
		sessionID:           s.sessionID,
		epoch:               s.epoch,
		observationRevision: s.observationRevision,
		geometryRevision:    s.geometryRevision,
		maxElements:         0,
		textLimit:           500,
		scope:               "desktop",
		windowID:            fgID,
		pid:                 fgPID,
		windowTitle:         fgTitle,
		processName:         fgProcess,
		windowClass:         fgClass,
		windowBounds:        fgBounds,
		desktop:             desktopObs,
	}
	s.snapshot = snapshot
	observedAt := time.Now().UTC()
	guard := nativeInputGuardMap(desktopObs, snapID, snapshot.observationRevision, snapshot.geometryRevision, observedAt)
	return guard, false, nil
}

func (s *rtSession) handleImagesPullWithGuard(peer rtPeer, frame WireFrame, req rtmedia.PullRequest, guard map[string]any, ctx context.Context, requestKey string) {
	withGuard := func(result map[string]any) map[string]any {
		if guard != nil {
			result["inputGuard"] = guard
		}
		return result
	}
	send := func(result map[string]any) {
		if guard != nil {
			result["inputGuard"] = guard
		}
		if ctx != nil && requestKey != "" && s.nativeImagesPullCancelled(ctx, requestKey) {
			return
		}
		_ = peer.sendResult(frame.ID, result)
	}
	s.mu.Lock()
	v2, err := s.ensureV2Locked()
	if err != nil {
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, err)
		return
	}
	var frames []rtmedia.EncodedImage
	var windowMeta *imageWindowMeta
	switch req.Kind {
	case rtmedia.PullKindLatest:
		if image, ok := v2.buffer.Latest(); ok {
			frames = append(frames, image)
		}
	case rtmedia.PullKindLastN:
		frames = v2.buffer.LastN(req.Count)
	case rtmedia.PullKindSince:
		frames = v2.buffer.Since(req.SinceFrameID, req.Max)
	case rtmedia.PullKindWindow:
		win := v2.buffer.Window(req.WindowMs, req.EndMs, req.MaxFrames)
		frames = win.Frames
		currentGeom := v2.geometryRevision
		staleGeometry := false
		for _, frame := range frames {
			if frame.GeometryRevision < currentGeom {
				staleGeometry = true
				break
			}
		}
		reasons := make([]string, 0, len(win.Reasons)+1)
		for _, reason := range win.Reasons {
			reasons = appendUniqueString(reasons, reason)
		}
		degraded := win.Degraded
		if staleGeometry {
			degraded = true
			reasons = appendUniqueString(reasons, "history_stale_geometry")
		}
		windowMeta = &imageWindowMeta{
			requestedWindowMs:  win.RequestedWindowMs,
			endMs:              win.EndMs,
			availableWindowMs:  win.AvailableWindowMs,
			oldestCapturedAtUs: win.OldestCapturedAtUs,
			newestCapturedAtUs: win.NewestCapturedAtUs,
			truncated:          win.Truncated,
			degraded:           degraded,
			degradedReasons:    reasons,
			staleGeometry:      staleGeometry,
		}
	default:
		s.mu.Unlock()
		sendV2Error(peer, frame.ID, newSimpleDomainError(rtproto.CodeInvalidParams, "Invalid image pull kind"))
		return
	}
	stats := v2.buffer.Stats()
	tapStats := v2.tapStatsMapLocked()
	mediaTelemetry := s.mediaTelemetryFieldsLocked(time.Now())
	s.mu.Unlock()

	limitations := imagePullBaseLimitations()
	if windowMeta != nil {
		for _, reason := range windowMeta.degradedReasons {
			limitations = addImageLimitation(limitations, reason)
		}
	}
	truncated := false
	if windowMeta != nil {
		truncated = windowMeta.truncated
	}
	if len(frames) == 0 {
		// Keep the additive empty-buffer shape (manifest+chunks arrays) so
		// existing v0.2 decoders can handle an empty pull cleanly.
		result := map[string]any{
			"state":       "ok",
			"count":       0,
			"manifest":    []any{},
			"chunks":      []any{},
			"totalBytes":  0,
			"truncated":   truncated,
			"stats":       jsonSafeValue(stats),
			"tapStats":    jsonSafeValue(tapStats),
			"limitations": limitations,
		}
		if windowMeta != nil {
			applyImageWindowMetaForEntries(result, windowMeta, nil)
		}
		send(withGuard(mergeMediaTelemetry(result, mediaTelemetry)))
		return
	}

	if req.MaxBytes > 0 {
		selectedRev := make([]rtmedia.EncodedImage, 0, len(frames))
		total := 0
		maxBytesTruncated := false
		for i := len(frames) - 1; i >= 0; i-- {
			size := len(frames[i].Data)
			if total+size > req.MaxBytes {
				maxBytesTruncated = true
				break
			}
			selectedRev = append(selectedRev, frames[i])
			total += size
		}
		frames = make([]rtmedia.EncodedImage, len(selectedRev))
		for i := range selectedRev {
			frames[i] = selectedRev[len(selectedRev)-1-i]
		}
		if maxBytesTruncated {
			truncated = true
			limitations = addImageLimitation(limitations, "request_max_bytes_truncated")
			if windowMeta != nil {
				windowMeta.addReason("frames_omitted_for_max_bytes")
				limitations = addImageLimitation(limitations, "frames_omitted_for_max_bytes")
			}
		}
	}

	entries := make([]imageDirectEntry, 0, len(frames))
	for _, f := range frames {
		entries = append(entries, makeImageDirectEntry(f.FrameMeta, f.Data))
	}
	if len(entries) == 0 {
		result := buildDirectImagesResult(entries, true, stats, tapStats, mediaTelemetry, limitations)
		if windowMeta != nil {
			applyImageWindowMetaForEntries(result, windowMeta, entries)
		}
		send(withGuard(result))
		return
	}

	if windowMeta != nil {
		// Window pulls prefer returning every selected frame as direct base64.
		// If the full set exceeds the control budget, preserve all frames
		// exactly through one multi-entry chunked resource instead of dropping
		// historical frames.
		result := buildDirectImagesResult(entries, truncated, stats, tapStats, mediaTelemetry, limitations)
		applyImageWindowMetaForEntries(result, windowMeta, entries)
		withGuard(result)
		if directResultSize(result) <= imagePullResponseBudget {
			send(result)
			return
		}
		plan, planErr := rtproto.PlanImageTransfer(imageDirectEntriesToEncoded(entries), rtproto.ImageResourceChunkBytes)
		if planErr == nil {
			resource, ok := s.installChunkedImageResource(peer, frame.ID, plan)
			if !ok {
				return
			}
			result := buildChunkedImagesResult(entries, plan, resource, truncated, stats, tapStats, mediaTelemetry, limitations)
			applyImageWindowMetaForEntries(result, windowMeta, entries)
			send(withGuard(result))
			return
		}
		// Planning valid frames should not fail; fall back to dropping the
		// oldest frames for the control budget below.
		if len(entries) > 1 {
			truncated = true
			windowMeta.addReason("frames_omitted_for_control_budget")
			limitations = addImageLimitation(limitations, "frames_omitted_for_control_budget")
		}
	}

	// Fit direct base64 frames within the 64KiB control-message budget. Prefer
	// keeping all requested frames; if needed drop the oldest frames (newest
	// frame wins, truncated=true) and finally deterministically re-encode the
	// newest JPEG at lower quality/scale. Never truncate base64 mid-frame.
	for {
		result := buildDirectImagesResult(entries, truncated, stats, tapStats, mediaTelemetry, limitations)
		if windowMeta != nil {
			applyImageWindowMetaForEntries(result, windowMeta, entries)
		}
		withGuard(result)
		if directResultSize(result) <= imagePullResponseBudget {
			send(result)
			return
		}
		if len(entries) > 1 {
			entries = entries[1:]
			truncated = true
			limitations = addImageLimitation(limitations, "frames_omitted_for_control_budget")
			if windowMeta != nil {
				windowMeta.addReason("frames_omitted_for_control_budget")
			}
			continue
		}
		// A single frame still exceeds the direct base64 control budget:
		// preserve the exact encoded JPEG/metadata via the additive chunked
		// resource transport (manifest + bounded images.chunk pulls).
		plan, planErr := rtproto.PlanImageTransfer(imageDirectEntriesToEncoded(entries), rtproto.ImageResourceChunkBytes)
		if planErr == nil {
			resource, ok := s.installChunkedImageResource(peer, frame.ID, plan)
			if !ok {
				return
			}
			result := buildChunkedImagesResult(entries, plan, resource, truncated, stats, tapStats, mediaTelemetry, limitations)
			if windowMeta != nil {
				applyImageWindowMetaForEntries(result, windowMeta, entries)
			}
			send(withGuard(result))
			return
		}
		limitations = addImageLimitation(limitations, "image_reencoded_for_control_budget")
		fits := func(meta rtmedia.FrameMeta, data []byte) bool {
			candidate := makeImageDirectEntry(meta, data)
			candidateResult := buildDirectImagesResult([]imageDirectEntry{candidate}, true, stats, tapStats, mediaTelemetry, limitations)
			if windowMeta != nil {
				applyImageWindowMetaForEntries(candidateResult, windowMeta, []imageDirectEntry{candidate})
			}
			withGuard(candidateResult)
			return directResultSize(candidateResult) <= imagePullResponseBudget
		}
		newMeta, newData, ok := reencodeJpegForBudget(entries[0].meta, entries[0].data, fits)
		if ok {
			entries[0] = makeImageDirectEntry(newMeta, newData)
			result = buildDirectImagesResult(entries, truncated, stats, tapStats, mediaTelemetry, limitations)
			if windowMeta != nil {
				applyImageWindowMetaForEntries(result, windowMeta, entries)
			}
			send(withGuard(result))
			return
		}
		// Cannot fit even after deterministic re-encoding: return no corrupt
		// payload and report the limitation honestly.
		if windowMeta == nil {
			limitations = append(limitations[:0], imagePullBaseLimitations()...)
		}
		limitations = addImageLimitation(limitations, "image_payload_exceeds_control_budget")
		failure := buildDirectImagesResult([]imageDirectEntry{}, true, stats, tapStats, mediaTelemetry, limitations)
		if windowMeta != nil {
			applyImageWindowMetaForEntries(failure, windowMeta, nil)
		}
		send(withGuard(failure))
		return
	}
}

// handleImagesChunk serves one bounded chunk from the current session-local
// chunked image resource created by images.pull. Resource state is memory-only,
// valid for a bounded TTL and replaced/cleared at media lifecycle boundaries.
func (s *rtSession) handleImagesChunk(peer rtPeer, frame WireFrame) {
	if rtErr := s.overlayProtectionGateError(); rtErr != nil {
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	params, err := rtproto.DecodeImageChunkParams(frame.Params)
	if err != nil {
		sendV2Error(peer, frame.ID, err)
		return
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	v2 := s.v2
	var resource *rtImageResource
	if v2 != nil {
		resource = v2.imageResource
	}
	if resource == nil || resource.id != params.ResourceID {
		s.mu.Unlock()
		_ = peer.sendError(frame.ID, newSimpleDomainError("images/unavailable", "Image resource is unavailable or expired"))
		return
	}
	if time.Since(resource.createdAt) > imageResourceTTL {
		v2.imageResource = nil
		s.mu.Unlock()
		_ = peer.sendError(frame.ID, newSimpleDomainError("images/unavailable", "Image resource is unavailable or expired"))
		return
	}
	var selected *rtproto.ImageChunk
	for i := range resource.plan.Manifest {
		entry := resource.plan.Manifest[i]
		if entry.TransferID != params.TransferID {
			continue
		}
		if params.ChunkIndex >= entry.ChunkCount {
			s.mu.Unlock()
			_ = peer.sendError(frame.ID, newSimpleDomainError("images/unavailable", "Image resource chunk is unavailable"))
			return
		}
		for j := range resource.plan.Chunks {
			chunk := resource.plan.Chunks[j]
			if chunk.TransferID == params.TransferID && chunk.ChunkIndex == params.ChunkIndex {
				copied := chunk
				copied.Bytes = append([]byte(nil), chunk.Bytes...)
				selected = &copied
				break
			}
		}
		break
	}
	resourceID := resource.id
	s.mu.Unlock()
	if selected == nil {
		_ = peer.sendError(frame.ID, newSimpleDomainError("images/unavailable", "Image resource chunk is unavailable"))
		return
	}
	_ = peer.sendResult(frame.ID, map[string]any{
		"state":      "ok",
		"resourceId": resourceID,
		"chunk": map[string]any{
			"transferId": selected.TransferID,
			"frameId":    selected.FrameID,
			"chunkIndex": selected.ChunkIndex,
			"offset":     selected.Offset,
			"totalBytes": selected.TotalBytes,
			"data":       base64.StdEncoding.EncodeToString(selected.Bytes),
		},
	})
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
