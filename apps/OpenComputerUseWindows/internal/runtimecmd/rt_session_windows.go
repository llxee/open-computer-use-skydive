//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const (
	rtMaxReasonChars  = 128
	rtMaxCommandChars = 128
	rtConsentTTL      = 60 * time.Second
	rtCaptureTTL      = 60 * time.Second
)

type rtCaptureGrant struct {
	sessionID string
	epoch     int64
	scopeKind string
}

type rtUIRequest struct {
	requestID  string
	kind       string // "captureConsent" or "confirm"
	sessionID  string
	epoch      int64
	scope      map[string]any
	message    string
	expiresAt  time.Time
	decisionCh chan string
	challenge  *rtConsentChallenge
}

// rtUIRequestClosed is a pending native UI request that was resolved without a
// UI decision (cancel, timeout, turn end, invalidation or session end). It is
// forwarded to UI connections as a ui.requestClosed notification.
type rtUIRequestClosed struct {
	requestID string
	reason    string
}

type rtConsentChallenge struct {
	consentID     string
	nonce         string
	requestID     string
	actionID      string
	actionSeq     int64
	streamID      string
	actionDigest  string
	summary       string
	target        map[string]any
	impactPreview string
	expiresAt     time.Time
	consumed      bool
}

type rtRunningAction struct {
	job         *rtQueuedAction
	ctx         context.Context
	cancel      context.CancelFunc
	stage       string // preflight, consent, dispatch, wait
	cancelKind  string
	uiRequestID string
}

type rtSession struct {
	server       *pipeServer
	peer         rtPeer
	owner        *pipeConn
	connectionID string

	mu          sync.Mutex
	captureOpMu sync.Mutex // serializes helper CaptureStop/CaptureStart around confirmation dialogs
	sessionID   string
	epoch       int64
	revision    int64
	specVersion string
	nativeInput bool

	media     string // stopped, starting, streaming, degraded
	execution string // idle, running, awaiting_consent, paused
	control   string // agent

	pauseReason string
	mediaReason string
	ended       bool
	endedReason string

	startCommandID string
	startDigest    string
	startResult    map[string]any

	commands      map[string]*rtCommandEntry
	stopCommandID string
	stopDigest    string
	stopReason    string
	stopHasReason bool
	stopResult    map[string]any

	grant *rtCaptureGrant

	mediaScope     map[string]any
	captureBackend string
	encoder        string
	requested      map[string]any
	actual         map[string]any
	droppedFrames  int64
	mediaTelemetry rtMediaTelemetry
	lastError      map[string]any
	helper         rtHelper
	mediaGen       int64
	mediaOp        bool
	// Capture is briefly paused (and video frames suppressed) while a native
	// confirmation dialog is visible so the dialog cannot enter the video.
	videoSuppressed         bool
	capturePausedForConfirm bool
	captureResumeInFlight   bool
	// Capture is briefly stopped/restarted to apply a scalePercent change;
	// stale queued frames from the old geometry are suppressed meanwhile.
	captureReconfigInFlight bool
	lastFrameWidth          int
	lastFrameHeight         int
	lastFramePTS            int64
	lastFrameKey            bool
	lastFrameMetaSet        bool
	metrics                 rtRuntimeMetrics
	// stopChromeVisible tracks the runtime->UI ui.chrome stop-pill state so
	// transitions are sent exactly once. Guarded by mu.
	stopChromeVisible bool

	pendingUI       map[string]*rtUIRequest
	resolvedUI      map[string]string
	resolvedUIOrder []string

	snapshot            *rtSnapshot
	nextSnapshotSeq     int64
	observationRevision int64
	geometryRevision    int64
	maxElements         int64
	textLimit           int64
	prevWindowID        int64
	prevBounds          rtcore.Rect
	hasPrevBounds       bool
	prevScope           string
	prevDesktopBounds   rtcore.Rect
	hasPrevDesktop      bool
	boundWindowID       int64
	bindingSource       string

	streams              map[string]*rtStream
	activeStream         *rtStream
	queue                []*rtQueuedAction
	current              *rtRunningAction
	wake                 chan struct{}
	done                 chan struct{}
	doneOnce             sync.Once
	metaCh               chan map[string]any
	nextActionID         int64
	cancelledRequestKeys map[string]bool
	requestCancels       map[string]context.CancelFunc
	requestCancelIDs     map[string]uint64
	nextRequestCancelID  uint64
	observeMu            sync.Mutex
	uiClosedCh           chan rtUIRequestClosed
	protectedTargets     []rtProtectedTarget
	v2                   *rtV2State
	overlayMsg           *rtOverlayMessageState
	safetyGuardsDisabled atomic.Bool
}

func newRTSession(server *pipeServer, sessionID string, epoch int64, specVersion string, peer rtPeer, owner *pipeConn, connectionID string, startResult map[string]any) *rtSession {
	rt := &rtSession{
		server:               server,
		peer:                 peer,
		owner:                owner,
		connectionID:         connectionID,
		sessionID:            sessionID,
		epoch:                epoch,
		specVersion:          specVersion,
		revision:             1,
		media:                "stopped",
		execution:            "idle",
		control:              "agent",
		commands:             map[string]*rtCommandEntry{},
		pendingUI:            map[string]*rtUIRequest{},
		resolvedUI:           map[string]string{},
		streams:              map[string]*rtStream{},
		wake:                 make(chan struct{}, 1),
		done:                 make(chan struct{}),
		metaCh:               make(chan map[string]any, 4),
		cancelledRequestKeys: map[string]bool{},
		requestCancels:       map[string]context.CancelFunc{},
		requestCancelIDs:     map[string]uint64{},
		uiClosedCh:           make(chan rtUIRequestClosed, 32),
		startResult:          startResult,
		protectedTargets:     loadProtectedTargets(),
		overlayMsg:           newRTOverlayMessageState(),
	}
	// Sessions inherit the server's current switch (set from OCU_SAFETY_GUARDS
	// at server creation or ui.setSafetyGuards since); without a server fall
	// back to the environment default.
	disabled := safetyGuardsDisabledFromEnv()
	if server != nil {
		disabled = server.safetyGuardsDisabled.Load()
	}
	rt.safetyGuardsDisabled.Store(disabled)
	return rt
}

func (s *rtSession) start() {
	go s.schedulerLoop()
	go s.metaLoop()
	go s.uiClosedLoop()
}

func (s *rtSession) uiClosedLoop() {
	for {
		select {
		case <-s.done:
			// Drain events queued by shutdownLocked before the session ended.
			for {
				select {
				case ev := <-s.uiClosedCh:
					s.sendUIRequestClosed(ev)
				default:
					return
				}
			}
		case ev := <-s.uiClosedCh:
			s.sendUIRequestClosed(ev)
		}
	}
}

func (s *rtSession) sendUIRequestClosed(ev rtUIRequestClosed) {
	if s.server == nil || ev.requestID == "" || ev.reason == "" {
		return
	}
	s.server.sendUIToUIs("ui.requestClosed", map[string]any{
		"requestId": ev.requestID,
		"reason":    ev.reason,
	})
}

func (s *rtSession) phaseLocked() string {
	if s.ended {
		return "ended"
	}
	switch s.execution {
	case "paused":
		return "paused"
	case "awaiting_consent":
		return "awaiting_consent"
	case "running":
		return "acting"
	}
	if s.media == "streaming" {
		return "streaming"
	}
	return "attached"
}

func (s *rtSession) effectiveReasonLocked() string {
	if s.execution == "paused" && s.pauseReason != "" {
		return s.pauseReason
	}
	if s.mediaReason != "" {
		return s.mediaReason
	}
	return s.endedReason
}

func (s *rtSession) capabilitiesLocked() map[string]any {
	if s.server == nil {
		return probeCapabilities()
	}
	return s.server.runtimeCapabilities()
}

func (s *rtSession) stateNotificationLocked() map[string]any {
	out := map[string]any{
		"sessionId":       s.sessionID,
		"epoch":           s.epoch,
		"sessionRevision": s.revision,
		"phase":           s.phaseLocked(),
		"media":           s.media,
		"execution":       s.execution,
		"control":         s.control,
	}
	if reason := s.effectiveReasonLocked(); reason != "" {
		out["reason"] = reason
	}
	return out
}

func (s *rtSession) stateLocked() map[string]any {
	out := s.stateNotificationLocked()
	out["capabilities"] = s.capabilitiesLocked()
	return out
}

func (s *rtSession) bumpStateLocked() {
	s.revision++
	if s.peer != nil {
		_ = s.peer.sendNotification("notifications/session.state", s.stateNotificationLocked())
	}
}

func (s *rtSession) signalWake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *rtSession) metaLoop() {
	for {
		select {
		case <-s.done:
			return
		case params := <-s.metaCh:
			if s.peer != nil {
				_ = s.peer.sendNotification("notifications/frame.meta", params)
			}
		}
	}
}

func (s *rtSession) enqueueFrameMeta(params map[string]any) {
	select {
	case s.metaCh <- params:
	default:
		// Low-frequency metadata may be coalesced/dropped when the queue is full.
	}
}

func (s *rtSession) recordResolvedUILocked(requestID, outcome string) {
	s.resolvedUI[requestID] = outcome
	s.resolvedUIOrder = append(s.resolvedUIOrder, requestID)
	for len(s.resolvedUIOrder) > 128 {
		oldest := s.resolvedUIOrder[0]
		s.resolvedUIOrder = s.resolvedUIOrder[1:]
		delete(s.resolvedUI, oldest)
	}
}

func (s *rtSession) uiClosedReasonLocked(outcome string) (string, bool) {
	if s.specVersion != rtproto.SpecVersionV2 {
		return "", false
	}
	switch outcome {
	case "timeout":
		return "expired", true
	case "cancelled", "cancel_requested":
		return "cancelled", true
	case "turn_ended":
		return "turn_ended", true
	case "invalidated":
		if s.ended {
			return "session_ended", true
		}
		return "invalidated", true
	default:
		// allow/deny/cancel are explicit UI decisions; ui_unavailable and
		// unknown outcomes do not map to a validated close reason.
		return "", false
	}
}

func (s *rtSession) enqueueUIRequestClosedLocked(requestID, reason string) {
	if requestID == "" || reason == "" || s.uiClosedCh == nil {
		return
	}
	select {
	case s.uiClosedCh <- rtUIRequestClosed{requestID: requestID, reason: reason}:
	default:
	}
}

func (s *rtSession) resolveUIRequestLocked(requestID, outcome string) bool {
	req, ok := s.pendingUI[requestID]
	if !ok {
		return false
	}
	delete(s.pendingUI, requestID)
	s.recordResolvedUILocked(requestID, outcome)
	if req.challenge != nil {
		req.challenge.consumed = true
	}
	if reason, ok := s.uiClosedReasonLocked(outcome); ok {
		s.enqueueUIRequestClosedLocked(requestID, reason)
	}
	select {
	case req.decisionCh <- outcome:
	default:
	}
	if req.kind == "confirm" {
		s.releaseConfirmCaptureLocked()
	}
	return true
}

func (s *rtSession) resolveUIRequest(requestID, outcome string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveUIRequestLocked(requestID, outcome)
}

func (s *rtSession) invalidateAllUIPendingLocked(outcomeCapture, outcomeConfirm string) {
	for requestID, req := range s.pendingUI {
		outcome := outcomeCapture
		if req.kind == "confirm" {
			outcome = outcomeConfirm
		}
		_ = req
		if outcome == "" {
			outcome = outcomeCapture
		}
		s.resolveUIRequestLocked(requestID, outcome)
	}
}

func (s *rtSession) newUIRequestLocked(kind string, ttl time.Duration) (*rtUIRequest, error) {
	requestID, err := randomHexID("req_", 16)
	if err != nil {
		return nil, err
	}
	req := &rtUIRequest{
		requestID:  requestID,
		kind:       kind,
		sessionID:  s.sessionID,
		epoch:      s.epoch,
		expiresAt:  time.Now().Add(ttl),
		decisionCh: make(chan string, 1),
	}
	s.pendingUI[requestID] = req
	return req, nil
}

func (s *rtSession) sendError(peer rtPeer, id json.RawMessage, err *rtError) {
	if peer != nil {
		_ = peer.sendError(id, err)
	}
}

func (s *rtSession) sendResult(peer rtPeer, id json.RawMessage, result any) {
	if peer != nil {
		_ = peer.sendResult(id, result)
	}
}

func (s *rtSession) stopHelper(helper rtHelper) {
	if helper == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	_ = helper.Shutdown(ctx)
	cancel()
	helper.Close()
}

func (s *rtSession) clearMediaFieldsLocked() {
	s.mediaScope = nil
	s.captureBackend = ""
	s.encoder = ""
	s.requested = nil
	s.actual = nil
	s.droppedFrames = 0
	s.resetMediaTelemetryLocked()
	s.lastError = nil
	s.lastFrameWidth = 0
	s.lastFrameHeight = 0
	s.lastFramePTS = 0
	s.lastFrameKey = false
	s.lastFrameMetaSet = false
	s.videoSuppressed = false
	s.capturePausedForConfirm = false
	s.captureResumeInFlight = false
	s.captureReconfigInFlight = false
	if s.v2 != nil {
		s.v2.buffer.Clear()
		s.v2.limiter.Reset()
		s.v2.imageResource = nil
	}
}

// shutdownLocked marks the session ended, cancels queued/in-flight work,
// invalidates pending UI requests, clears grants/snapshots, and returns the
// helper that must be stopped outside the lock.
func (s *rtSession) shutdownLocked(cancelKind string) rtHelper {
	if s.ended {
		return nil
	}
	s.ended = true
	s.endedReason = cancelKind
	s.media = "stopped"
	s.execution = "idle"
	s.pauseReason = ""
	s.mediaReason = ""

	s.cancelQueuedLocked(nil, true)
	if s.current != nil {
		if s.current.cancelKind == "" {
			s.current.cancelKind = cancelKind
		}
		s.current.cancel()
		if s.current.stage == "consent" && s.current.uiRequestID != "" {
			s.resolveUIRequestLocked(s.current.uiRequestID, "invalidated")
		}
	}
	s.invalidateAllUIPendingLocked("invalidated", "invalidated")
	for id := range s.streams {
		st := s.streams[id]
		if st.state == "open" {
			st.state = "cancelled"
		}
	}
	for key, cancel := range s.requestCancels {
		delete(s.requestCancels, key)
		if cancel != nil {
			cancel()
		}
	}
	s.requestCancels = map[string]context.CancelFunc{}
	s.requestCancelIDs = map[string]uint64{}
	s.activeStream = nil
	s.grant = nil
	s.snapshot = nil
	s.boundWindowID = 0
	s.bindingSource = ""
	s.prevScope = ""
	s.hasPrevDesktop = false
	s.pendingUI = map[string]*rtUIRequest{}
	s.mediaGen++
	helper := s.helper
	s.helper = nil
	s.clearMediaFieldsLocked()
	s.resetOverlayMessageStateLocked()
	s.revision++
	s.doneOnce.Do(func() { close(s.done) })
	return helper
}

func (s *rtSession) disconnect(reason string) {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.endedReason = reason
	chrome := s.stopChromeNotificationLocked(false)
	helper := s.shutdownLocked(reason)
	cursorOut, annotationOut := s.resetAgentOverlayLocked()
	s.mu.Unlock()
	s.stopHelper(helper)
	s.sendAgentOverlayNotifications(cursorOut, annotationOut)
	s.sendStopChrome(chrome)
}

func (s *rtSession) handleSessionState(peer rtPeer, frame WireFrame) {
	if fe := parseEmptyParams(frame.Params); fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	s.mu.Lock()
	result := s.stateLocked()
	s.mu.Unlock()
	s.sendResult(peer, frame.ID, result)
}

func (s *rtSession) handleSessionStop(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"commandId": {},
		"reason":    {},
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
	var reason *string
	if rawReason, ok := params["reason"]; ok {
		var value string
		if err := json.Unmarshal(rawReason, &value); err != nil {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.reason", "must_be_string"))
			return
		}
		if utf8.RuneCountInString(value) > rtMaxReasonChars {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.reason", "too_long"))
			return
		}
		normalized := normalizeReasonText(value)
		reason = &normalized
	}
	normalizedParams := map[string]any{}
	if reason != nil {
		normalizedParams["reason"] = *reason
	}
	digest, err := computeCommandDigest("session.stop", normalizedParams)
	if err != nil {
		s.sendError(peer, frame.ID, newInternalError("Internal error"))
		return
	}

	s.mu.Lock()
	if s.ended {
		if s.stopCommandID != "" && s.stopCommandID == commandID {
			if s.stopDigest != digest {
				s.mu.Unlock()
				s.sendError(peer, frame.ID, newSimpleDomainError("session/command_conflict", "commandId was reused with different params"))
				return
			}
			result := cloneResultMap(s.stopResult)
			s.mu.Unlock()
			s.sendResult(peer, frame.ID, result)
			return
		}
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if entry := s.commands[commandID]; entry != nil {
		if entry.method != "session.stop" || entry.digest != digest {
			s.mu.Unlock()
			s.sendError(peer, frame.ID, newSimpleDomainError("session/command_conflict", "commandId was reused with different params"))
			return
		}
		if entry.inFlight {
			s.mu.Unlock()
			s.sendError(peer, frame.ID, newRetryableDomainError("session/command_in_flight", "Command is still in flight", nil))
			return
		}
		if entry.err != nil {
			errCopy := entry.cloneErr()
			s.mu.Unlock()
			s.sendError(peer, frame.ID, errCopy)
			return
		}
		result := cloneResultMap(entry.result)
		s.mu.Unlock()
		s.sendResult(peer, frame.ID, result)
		return
	}
	chrome := s.stopChromeNotificationLocked(false)
	helper := s.shutdownLocked("session_stop")
	cursorOut, annotationOut := s.resetAgentOverlayLocked()
	result := map[string]any{
		"sessionId":       s.sessionID,
		"epoch":           s.epoch,
		"sessionRevision": s.revision,
		"phase":           "ended",
	}
	if reason != nil {
		result["reason"] = *reason
	}
	s.stopCommandID = commandID
	s.stopDigest = digest
	s.stopReason = ""
	if reason != nil {
		s.stopReason = *reason
		s.stopHasReason = true
	}
	s.stopResult = result
	s.commands[commandID] = &rtCommandEntry{method: "session.stop", digest: digest, result: result}
	s.mu.Unlock()

	s.stopHelper(helper)
	s.sendAgentOverlayNotifications(cursorOut, annotationOut)
	s.sendStopChrome(chrome)
	s.sendResult(peer, frame.ID, result)
	peer.closeAfterResponse()
}

func (s *rtSession) lookupCommandLocked(peer rtPeer, id json.RawMessage, method, commandID, digest string) (handled bool) {
	entry := s.commands[commandID]
	if entry == nil {
		return false
	}
	if entry.method != method || entry.digest != digest {
		s.sendError(peer, id, newSimpleDomainError("session/command_conflict", "commandId was reused with different params"))
		return true
	}
	if entry.inFlight {
		s.sendError(peer, id, newRetryableDomainError("session/command_in_flight", "Command is still in flight", nil))
		return true
	}
	if entry.err != nil {
		s.sendError(peer, id, entry.cloneErr())
		return true
	}
	s.sendResult(peer, id, cloneResultMap(entry.result))
	return true
}

func (s *rtSession) storeCommandResultLocked(method, commandID, digest string, result map[string]any) {
	s.commands[commandID] = &rtCommandEntry{method: method, digest: digest, result: cloneResultMap(result)}
}

func (s *rtSession) storeCommandErrorLocked(method, commandID, digest string, err *rtError) {
	s.commands[commandID] = &rtCommandEntry{method: method, digest: digest, err: err.cloneErr()}
}

func (err *rtError) cloneErr() *rtError {
	if err == nil {
		return nil
	}
	return &rtError{
		OcuCode:   err.OcuCode,
		Message:   err.Message,
		Retryable: err.Retryable,
		Outcome:   err.Outcome,
		Details:   cloneAnyMap(err.Details),
	}
}

func (s *rtSession) handleControl(peer rtPeer, frame WireFrame, method, pauseReason string) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"commandId": {},
		"reason":    {},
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
	reason, fe := requiredString(params, "reason", "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	if utf8.RuneCountInString(reason) == 0 {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.reason", "must_be_non_empty"))
		return
	}
	if utf8.RuneCountInString(reason) > rtMaxReasonChars {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.reason", "too_long"))
		return
	}
	normalizedReason := normalizeReasonText(reason)
	digest, err := computeCommandDigest(method, map[string]any{"reason": normalizedReason})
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
	if s.lookupCommandLocked(peer, frame.ID, method, commandID, digest) {
		s.mu.Unlock()
		return
	}
	if method == "control.pause" && s.execution == "paused" {
		rtErr := newReasonError("session/invalid_state", "Session is already paused", "already_paused")
		s.storeCommandErrorLocked(method, commandID, digest, rtErr)
		s.mu.Unlock()
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	changed := false
	cancelledQueued := s.cancelQueuedLocked(nil, true)
	if len(cancelledQueued) > 0 {
		changed = true
	}
	if s.current != nil {
		if s.current.cancelKind == "" {
			if method == "control.pause" {
				s.current.cancelKind = "pause"
			} else {
				s.current.cancelKind = "stop"
			}
		}
		s.current.cancel()
		if s.current.stage == "consent" && s.current.uiRequestID != "" {
			s.resolveUIRequestLocked(s.current.uiRequestID, "invalidated")
		}
		changed = true
	}
	// Pending UI requests (capture consent and confirmations) are invalidated.
	if len(s.pendingUI) > 0 {
		s.invalidateAllUIPendingLocked("invalidated", "invalidated")
		changed = true
	}
	for id, st := range s.streams {
		_ = id
		if st.state == "open" {
			st.state = "cancelled"
			changed = true
		}
	}
	if s.activeStream != nil {
		s.activeStream = nil
		changed = true
	}
	newPause := pauseReason
	if s.execution != "paused" || s.pauseReason != newPause {
		changed = true
	}
	s.execution = "paused"
	s.pauseReason = newPause
	if method == "control.pause" && s.v2 != nil {
		// Do not retain pre-pause history frames (or a pre-pause chunked
		// resource) while execution is paused; geometryRevision is unchanged.
		s.resetImageBufferLocked(false)
	}
	if changed {
		s.bumpStateLocked()
	}
	result := s.stateLocked()
	s.storeCommandResultLocked(method, commandID, digest, result)
	s.mu.Unlock()
	s.sendResult(peer, frame.ID, result)
}

func (s *rtSession) handleUIDecision(requestID, decision string) (map[string]any, *rtError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return nil, newSimpleDomainError("safety/consent_stale", "Consent request is stale")
	}
	req, ok := s.pendingUI[requestID]
	if !ok {
		if _, wasResolved := s.resolvedUI[requestID]; wasResolved {
			return nil, newReasonError("safety/consent_stale", "Consent request is stale", "already_decided")
		}
		return nil, newSimpleDomainError("safety/consent_stale", "Consent request is stale")
	}
	if req.sessionID != s.sessionID || req.epoch != s.epoch {
		return nil, newSimpleDomainError("safety/consent_stale", "Consent request is stale")
	}
	if time.Now().After(req.expiresAt) {
		s.resolveUIRequestLocked(requestID, "timeout")
		return nil, newReasonError("safety/consent_stale", "Consent request is stale", "expired")
	}
	s.resolveUIRequestLocked(requestID, decision)
	if req.kind == "confirm" && s.pendingUI != nil {
		// The challenge is consumed exactly once; clearing the pointer here
		// does not affect the scheduler's local copy used for final digest
		// verification.
	}
	s.bumpStateLocked()
	return map[string]any{
		"requestId": requestID,
		"accepted":  true,
		"outcome":   decision,
	}, nil
}

func (s *rtSession) onUIDisconnected() {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	hadPending := len(s.pendingUI) > 0
	if hadPending {
		s.invalidateAllUIPendingLocked("ui_unavailable", "ui_unavailable")
		s.bumpStateLocked()
	}
	s.mu.Unlock()
}

// beginRequest creates a cancellable context for one request keyed by its
// wire request id. done must be called when the request finishes; it only
// removes the map entry if a newer request with the same key has not replaced
// it, then releases the context resources.
func (s *rtSession) beginRequest(key string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.ended || s.cancelledRequestKeys[key] {
		cancel()
	}
	s.nextRequestCancelID++
	id := s.nextRequestCancelID
	if s.requestCancels == nil {
		s.requestCancels = map[string]context.CancelFunc{}
	}
	if s.requestCancelIDs == nil {
		s.requestCancelIDs = map[string]uint64{}
	}
	s.requestCancels[key] = cancel
	s.requestCancelIDs[key] = id
	s.mu.Unlock()
	done := func() {
		s.mu.Lock()
		if s.requestCancelIDs[key] == id {
			delete(s.requestCancelIDs, key)
			delete(s.requestCancels, key)
		}
		s.mu.Unlock()
		cancel()
	}
	return ctx, done
}

func (s *rtSession) handleRequestCancelled(peer rtPeer, key string) {
	s.mu.Lock()
	if len(s.cancelledRequestKeys) >= 256 {
		s.cancelledRequestKeys = map[string]bool{}
	}
	s.cancelledRequestKeys[key] = true
	cancel := s.requestCancels[key]
	if cancel != nil {
		delete(s.requestCancels, key)
		delete(s.requestCancelIDs, key)
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *rtSession) isRequestCancelled(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelledRequestKeys[key]
}

func (s *rtSession) handleTurnEnded(peer rtPeer) {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	changed := false
	if len(s.cancelQueuedLocked(nil, true)) > 0 {
		changed = true
	}
	if s.current != nil && s.current.stage == "consent" {
		if s.current.cancelKind == "" {
			s.current.cancelKind = "turn_end"
		}
		s.current.cancel()
		if s.current.uiRequestID != "" {
			s.resolveUIRequestLocked(s.current.uiRequestID, "turn_ended")
		}
		changed = true
	}
	// Pending capture consent is not an action; only confirm requests are
	// invalidated by turn-ended.
	for requestID, req := range s.pendingUI {
		if req.kind == "confirm" {
			s.resolveUIRequestLocked(requestID, "turn_ended")
			changed = true
		}
	}
	for _, st := range s.streams {
		if st.state == "open" {
			st.state = "cancelled"
			changed = true
		}
	}
	if s.activeStream != nil {
		s.activeStream = nil
		changed = true
	}
	if s.execution == "awaiting_consent" && s.current == nil {
		s.execution = "idle"
		changed = true
	}
	if changed {
		s.bumpStateLocked()
	}
	s.resetOverlayMessageStateLocked()
	cursorOut, annotationOut := s.resetAgentOverlayLocked()
	s.mu.Unlock()
	s.sendAgentOverlayNotifications(cursorOut, annotationOut)
}
