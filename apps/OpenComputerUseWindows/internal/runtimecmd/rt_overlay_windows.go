//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
)

const (
	overlayStatusSchemaVersion = 1
	overlayStatusMaxSummaryRaw = 1024
	overlayStatusMaxSummary    = 512
	overlayStatusMaxStep       = 1_000_000
	overlayStatusMaxUpdatedAt  = 64
)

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
			// Only thinking may carry a thinking summary excerpt.
			if phase == "thinking" && cleaned != "" {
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
		"ok":        true,
		"delivered": delivered,
		"version":   overlayStatusSchemaVersion,
	})
}
