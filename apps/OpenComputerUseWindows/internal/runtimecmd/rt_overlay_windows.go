//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const (
	overlayStatusSchemaVersion = 1
	overlayStatusMaxSummaryRaw = 1024
	overlayStatusMaxSummary    = 512
	overlayStatusMaxStep       = 1_000_000
	overlayStatusMaxUpdatedAt  = 64

	overlayThinkingSummarySchemaVersion = 1
	thinkingSummaryAuto                 = "auto"
	thinkingSummaryOff                  = "off"
	thinkingSummaryUnavailableCode      = "thinking_summary_unavailable"
	thinkingSummaryUnavailableMessage   = "Thinking summary display is disabled by the runtime overlay setting; the thinking phase is still shown."
)

// overlayThinkingSummaryLimitations returns a fresh allowlisted limitation
// list for the runtime thinking summary policy. It is always non-nil so JSON
// encodes [] when auto.
func overlayThinkingSummaryLimitations(policy string) []string {
	if policy == thinkingSummaryOff {
		return []string{thinkingSummaryUnavailableCode}
	}
	return []string{}
}

func (s *pipeServer) thinkingSummaryPolicyLocked() string {
	if s.thinkingSummaryPolicy == thinkingSummaryOff {
		return thinkingSummaryOff
	}
	return thinkingSummaryAuto
}

func (s *pipeServer) currentThinkingSummaryPolicy() string {
	if s == nil {
		return thinkingSummaryAuto
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.thinkingSummaryPolicyLocked()
}

// handleUISetThinkingSummaryRequest handles the additive v0.2 UI-role
// ui.setThinkingSummary RPC. It is accepted from an authenticated UI
// connection even without an active session, stores the in-memory runtime
// policy, and broadcasts a closed ui.overlayThinkingSummary notification to
// UI connections only when the policy changes. v0.1 sessions reject it as
// unsupported.
func (s *pipeServer) handleUISetThinkingSummaryRequest(pc *pipeConn, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version": {},
		"policy":  {},
	}, "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	rawVersion, ok := params["version"]
	if !ok {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.version", "required"))
		return
	}
	version, fe := parseJSONInt(rawVersion, 0, math.MaxInt32)
	if fe != nil {
		fe.field = "params.version"
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if version != overlayThinkingSummarySchemaVersion {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.version", "unsupported_value"))
		return
	}
	policy, fe := requiredString(params, "policy", "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if policy != thinkingSummaryAuto && policy != thinkingSummaryOff {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.policy", "unsupported_value"))
		return
	}

	// Never take rt.mu while holding server.mu (rt capabilities acquire
	// server.mu under rt.mu). Read the active session version lock-separated.
	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt != nil {
		rt.mu.Lock()
		specVersion := rt.specVersion
		rt.mu.Unlock()
		if specVersion != rtproto.SpecVersionV2 {
			_ = pc.writeRTError(frame.ID, newSimpleDomainError("protocol/unsupported_method", "Method not supported"))
			return
		}
	}

	s.mu.Lock()
	previous := s.thinkingSummaryPolicyLocked()
	s.thinkingSummaryPolicy = policy
	applied := previous != policy
	var uiConns []*pipeConn
	if applied {
		uiConns = s.uiConnsSnapshotLocked()
	}
	s.mu.Unlock()

	if applied && len(uiConns) > 0 {
		sendUIToUIList(uiConns, "ui.overlayThinkingSummary", map[string]any{
			"version":     overlayThinkingSummarySchemaVersion,
			"policy":      policy,
			"limitations": overlayThinkingSummaryLimitations(policy),
		})
	}
	_ = pc.writeRTResult(frame.ID, map[string]any{
		"ok":          true,
		"version":     overlayThinkingSummarySchemaVersion,
		"policy":      policy,
		"applied":     applied,
		"limitations": overlayThinkingSummaryLimitations(policy),
	})
}

var overlayStatusPhases = map[string]struct{}{
	"waiting_ft":        {},
	"thinking":          {},
	"designing_action":  {},
	"acting":            {},
	"awaiting_consent":  {},
	"requesting_images": {},
	"done":              {},
	"error":             {},
	"paused":            {},
	"idle":              {},
	"unavailable":       {},
	"closed":            {},
}

// handleOverlayStatus accepts an additive v0.2 controller request that carries
// a minimal, non-sensitive LLM status phase and forwards it to connected UI
// clients as the "ui.overlayStatus" notification. Unknown fields, unsupported
// phases and unbounded values are rejected with protocol/invalid_params.
func (s *pipeServer) handleOverlayStatus(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version":         {},
		"phase":           {},
		"thinkingSummary": {},
		"turnId":          {},
		"step":            {},
		"seq":             {},
		"updatedAt":       {},
	}, "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}

	rawVersion, ok := params["version"]
	if !ok {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.version", "required"))
		return
	}
	version, fe := parseJSONInt(rawVersion, 0, math.MaxInt32)
	if fe != nil {
		fe.field = "params.version"
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	if version != overlayStatusSchemaVersion {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.version", "unsupported_value"))
		return
	}

	phase, fe := requiredString(params, "phase", "params")
	if fe != nil {
		_ = peer.sendError(frame.ID, newFieldError(fe))
		return
	}
	if _, ok := overlayStatusPhases[phase]; !ok {
		_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.phase", "unsupported_value"))
		return
	}

	policy := s.currentThinkingSummaryPolicy()
	out := map[string]any{
		"version": overlayStatusSchemaVersion,
		"phase":   phase,
	}

	if rawSummary, ok := params["thinkingSummary"]; ok {
		trimmed := bytes.TrimSpace(rawSummary)
		if bytes.Equal(trimmed, []byte("null")) {
			// treat explicit null as absent
		} else {
			var summary string
			if err := json.Unmarshal(trimmed, &summary); err != nil {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.thinkingSummary", "must_be_string"))
				return
			}
			if len(summary) > overlayStatusMaxSummaryRaw {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.thinkingSummary", "too_long"))
				return
			}
			cleaned := localstate.RedactText(summary, overlayStatusMaxSummary)
			// Only thinking may carry a thinking summary excerpt, and the
			// runtime policy off omits it without fabricating a replacement.
			if phase == "thinking" && cleaned != "" && policy != thinkingSummaryOff {
				out["thinkingSummary"] = cleaned
			}
		}
	}

	for _, field := range []struct {
		key string
		max int64
	}{
		{"turnId", math.MaxInt64},
		{"step", overlayStatusMaxStep},
		{"seq", math.MaxInt64},
	} {
		raw, ok := params[field.key]
		if !ok {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		value, fe := parseJSONInt(raw, 0, field.max)
		if fe != nil {
			fe.field = "params." + field.key
			_ = peer.sendError(frame.ID, newFieldError(fe))
			return
		}
		if value > 0 {
			out[field.key] = value
		}
	}

	updatedAt := time.Now().UTC()
	if rawAt, ok := params["updatedAt"]; ok {
		trimmed := bytes.TrimSpace(rawAt)
		if !bytes.Equal(trimmed, []byte("null")) {
			var text string
			if err := json.Unmarshal(trimmed, &text); err != nil {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.updatedAt", "must_be_string"))
				return
			}
			if len(text) == 0 || len(text) > overlayStatusMaxUpdatedAt || strings.ContainsAny(text, "\r\n\t ") {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.updatedAt", "invalid_timestamp"))
				return
			}
			parsed, err := time.Parse(time.RFC3339Nano, text)
			if err != nil {
				_ = peer.sendError(frame.ID, newProtocolInvalidParams("params.updatedAt", "invalid_timestamp"))
				return
			}
			updatedAt = parsed.UTC()
		}
	}
	out["updatedAt"] = updatedAt.Format(time.RFC3339Nano)

	delivered := s.sendUIToUIs("ui.overlayStatus", out)
	_ = peer.sendResult(frame.ID, map[string]any{
		"ok":                    true,
		"delivered":             delivered,
		"version":               overlayStatusSchemaVersion,
		"thinkingSummaryPolicy": policy,
		"limitations":           overlayThinkingSummaryLimitations(policy),
	})
}
