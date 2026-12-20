//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// H-8 fail-closed overlay protection gate.
//
// The Electron UI reports its overlay content-protection state through the
// UI-role request ui.overlayProtection (additive v0.2-only effect). A failed
// report (ok:false) latches a runtime-wide degraded state; while degraded,
// v0.2 image frames are withheld from the model (images.pull and images.chunk
// return images/unavailable), the session image buffer/resource are cleared,
// and helper image-tap ingestion is suppressed. Recovery (ok:true) is only
// accepted from the failing UI connection or from a new connection after the
// failing connection has disconnected. The latch is never reported unless the
// UI actually observed a protection failure, so v0.1/legacy behavior is
// unchanged.
const (
	overlayProtectionSchemaVersion = 1

	// overlayProtectionMaxSeq bounds seq to the JSON/JS safe integer range.
	overlayProtectionMaxSeq = int64(1<<53 - 1)

	// Per-connection rate limit for accepted snapshot changes.
	overlayProtectionMaxChanges   = 20
	overlayProtectionChangeWindow = 5 * time.Second
)

var overlayProtectionSurfaces = map[string]struct{}{
	"indicator":           {},
	"status_card":         {},
	"llm_status_overlay":  {},
	"llm_message_overlay": {},
	"llm_message_reply":   {},
	"agent_overlay":       {},
	"stop_pill":           {},
}

var overlayProtectionReasons = map[string]struct{}{
	"content_protection_unavailable": {},
	"content_protection_failed":      {},
}

type overlayProtectionReport struct {
	seq     int64
	ok      bool
	surface string
	reason  string
}

// overlayProtectionConnState is per-UI-connection seq/dedupe/rate-limit state.
// All fields are guarded by pipeServer.mu.
type overlayProtectionConnState struct {
	hasProcessed        bool
	lastSeq             int64
	lastRequestSnapshot string
	changeTimes         []time.Time
}

func decodeOverlayProtectionParams(raw json.RawMessage) (overlayProtectionReport, *fieldError) {
	params, fe := decodeClosedParams(raw, map[string]struct{}{
		"version": {},
		"seq":     {},
		"ok":      {},
		"surface": {},
		"reason":  {},
	}, "params")
	if fe != nil {
		return overlayProtectionReport{}, fe
	}
	rawVersion, ok := params["version"]
	if !ok {
		return overlayProtectionReport{}, &fieldError{field: "params.version", reason: "required"}
	}
	version, fe := parseJSONInt(rawVersion, 0, 1<<30)
	if fe != nil {
		fe.field = "params.version"
		return overlayProtectionReport{}, fe
	}
	if version != overlayProtectionSchemaVersion {
		return overlayProtectionReport{}, &fieldError{field: "params.version", reason: "unsupported_value"}
	}
	rawSeq, ok := params["seq"]
	if !ok {
		return overlayProtectionReport{}, &fieldError{field: "params.seq", reason: "required"}
	}
	seq, fe := parseJSONInt(rawSeq, 1, overlayProtectionMaxSeq)
	if fe != nil {
		fe.field = "params.seq"
		return overlayProtectionReport{}, fe
	}
	if _, ok := params["ok"]; !ok {
		return overlayProtectionReport{}, &fieldError{field: "params.ok", reason: "required"}
	}
	okValue, fe := decodeOptionalBool(params, "ok", "params")
	if fe != nil {
		return overlayProtectionReport{}, fe
	}
	if okValue == nil {
		return overlayProtectionReport{}, &fieldError{field: "params.ok", reason: "required"}
	}
	surface, fe := requiredString(params, "surface", "params")
	if fe != nil {
		return overlayProtectionReport{}, fe
	}
	report := overlayProtectionReport{seq: seq, ok: *okValue, surface: surface}
	if report.ok {
		if surface != "all" {
			return overlayProtectionReport{}, &fieldError{field: "params.surface", reason: "unsupported_value"}
		}
		if rawReason, ok := params["reason"]; ok {
			trimmed := bytes.TrimSpace(rawReason)
			if !bytes.Equal(trimmed, []byte("null")) {
				return overlayProtectionReport{}, &fieldError{field: "params.reason", reason: "must_be_null"}
			}
		}
		return report, nil
	}
	if _, ok := overlayProtectionSurfaces[surface]; !ok {
		return overlayProtectionReport{}, &fieldError{field: "params.surface", reason: "unsupported_value"}
	}
	reason, fe := requiredString(params, "reason", "params")
	if fe != nil {
		return overlayProtectionReport{}, fe
	}
	if _, ok := overlayProtectionReasons[reason]; !ok {
		return overlayProtectionReport{}, &fieldError{field: "params.reason", reason: "unsupported_value"}
	}
	report.reason = reason
	return report, nil
}

func overlayProtectionReportSnapshot(report overlayProtectionReport) string {
	return fmt.Sprintf("ok=%t|surface=%s|reason=%s", report.ok, report.surface, report.reason)
}

// overlayProtectionFailedByActiveLocked reports whether the connection that
// latched degraded is still among the active UI connections. Callers must hold
// s.mu. failedBy is only used as a map key (pointer identity), never
// dereferenced, so a removed connection is safe to compare.
func (s *pipeServer) overlayProtectionFailedByActiveLocked() bool {
	if s.overlayFailedBy == nil {
		return false
	}
	_, active := s.uiConns[s.overlayFailedBy]
	return active
}

func (s *pipeServer) overlayProtectionSnapshotMatchesStateLocked(report overlayProtectionReport) bool {
	if report.ok {
		return !s.overlayDegraded
	}
	return s.overlayDegraded &&
		s.overlayFailureSurface == report.surface &&
		s.overlayFailureReason == report.reason
}

// handleUIOverlayProtectionRequest handles the additive UI-role
// ui.overlayProtection request. It is accepted at any time from an
// authenticated ui connection (even without an active session) so protection
// failures around media.start are not lost. Controllers are rejected earlier as
// protocol/unsupported_method.
func (s *pipeServer) handleUIOverlayProtectionRequest(pc *pipeConn, frame WireFrame) {
	report, fe := decodeOverlayProtectionParams(frame.Params)
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	snapshot := overlayProtectionReportSnapshot(report)
	now := time.Now()

	s.mu.Lock()
	st := pc.overlayProtection
	if st == nil {
		st = &overlayProtectionConnState{}
		pc.overlayProtection = st
	}
	applied := false
	ignored := ""
	needClear := false
	var rtToClear *rtSession

	switch {
	case st.hasProcessed && report.seq < st.lastSeq:
		ignored = "stale_seq"
	case st.hasProcessed && report.seq == st.lastSeq:
		if snapshot == st.lastRequestSnapshot {
			ignored = "duplicate"
		} else {
			ignored = "stale_seq"
		}
	default:
		if s.overlayProtectionSnapshotMatchesStateLocked(report) {
			ignored = "duplicate"
			st.hasProcessed = true
			st.lastSeq = report.seq
			st.lastRequestSnapshot = snapshot
			break
		}
		cutoff := now.Add(-overlayProtectionChangeWindow)
		kept := st.changeTimes[:0]
		for _, at := range st.changeTimes {
			if at.After(cutoff) {
				kept = append(kept, at)
			}
		}
		st.changeTimes = kept
		if len(st.changeTimes) >= overlayProtectionMaxChanges {
			ignored = "rate_limited"
			break
		}
		if report.ok {
			// Recovery clears the latch only from the connection that latched
			// degraded, or from a new connection once that connection is no
			// longer active (Electron reconnect/resend).
			if s.overlayDegraded {
				eligible := s.overlayFailedBy == pc ||
					s.overlayFailedBy == nil ||
					!s.overlayProtectionFailedByActiveLocked()
				if eligible {
					s.overlayDegraded = false
					s.overlayFailureSurface = ""
					s.overlayFailureReason = ""
					s.overlayFailedBy = nil
					applied = true
				}
			}
		} else {
			wasDegraded := s.overlayDegraded
			changed := !wasDegraded ||
				s.overlayFailureSurface != report.surface ||
				s.overlayFailureReason != report.reason ||
				s.overlayFailedBy != pc
			s.overlayDegraded = true
			s.overlayFailureSurface = report.surface
			s.overlayFailureReason = report.reason
			s.overlayFailedBy = pc
			applied = changed
			if !wasDegraded {
				needClear = true
				rtToClear = s.rt
			}
		}
		st.hasProcessed = true
		st.lastSeq = report.seq
		st.lastRequestSnapshot = snapshot
		st.changeTimes = append(st.changeTimes, now)
	}
	s.mu.Unlock()

	// Never take rt.mu while holding server.mu (rt capabilities take
	// server.mu under rt.mu). Entering degraded drops all pre-failure frames
	// and the chunked resource so recovery can only serve fresh frames.
	if needClear && rtToClear != nil {
		rtToClear.mu.Lock()
		rtToClear.resetImageBufferLocked(true)
		rtToClear.mu.Unlock()
	}

	result := map[string]any{
		"ok":      true,
		"version": overlayProtectionSchemaVersion,
		"applied": applied,
	}
	if ignored != "" {
		result["ignored"] = ignored
	}
	_ = pc.writeRTResult(frame.ID, result)
}

type overlayProtectionGateState struct {
	degraded bool
	surface  string
	reason   string
}

func (s *pipeServer) overlayProtectionState() overlayProtectionGateState {
	if s == nil {
		return overlayProtectionGateState{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return overlayProtectionGateState{
		degraded: s.overlayDegraded,
		surface:  s.overlayFailureSurface,
		reason:   s.overlayFailureReason,
	}
}

func (s *pipeServer) overlayProtectionDegraded() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overlayDegraded
}

// overlayProtectionGateError returns the v0.2 images/unavailable error while
// the server-wide overlay protection latch is degraded.
func (s *rtSession) overlayProtectionGateError() *rtError {
	if s == nil || s.server == nil {
		return nil
	}
	state := s.server.overlayProtectionState()
	if !state.degraded {
		return nil
	}
	return &rtError{
		OcuCode:   "images/unavailable",
		Message:   "Overlay content protection failed; display frames withheld",
		Retryable: false,
		Details: map[string]any{
			"reason":        "overlay_exclusion_degraded",
			"surface":       state.surface,
			"failureReason": state.reason,
		},
	}
}
