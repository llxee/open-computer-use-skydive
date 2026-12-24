//go:build windows

package runtimecmd

import (
	"math"
	"os"
	"strings"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const safetyGuardsSchemaVersion = 1

// safetyGuardsDisabledFromEnv reports whether the runtime-wide safety guard
// switch was turned off with OCU_SAFETY_GUARDS. Default (unset/empty/other)
// keeps every safety guard enabled.
func safetyGuardsDisabledFromEnv() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("OCU_SAFETY_GUARDS")))
	switch value {
	case "0", "false", "no", "off", "disabled":
		return true
	default:
		return false
	}
}

// safetyGuardsEnabled is the server-wide switch shared with sessions at
// creation time. A nil receiver keeps the safe default (enabled).
func (s *pipeServer) safetyGuardsEnabled() bool {
	if s == nil {
		return true
	}
	return !s.safetyGuardsDisabled.Load()
}

func (s *rtSession) safetyGuardsEnabled() bool {
	if s == nil {
		return true
	}
	return !s.safetyGuardsDisabled.Load()
}

// handleUISetSafetyGuardsRequest handles the additive v0.2 UI-role
// ui.setSafetyGuards RPC. It mirrors ui.setThinkingSummary: authenticated UI
// role only, closed params, v0.1 active sessions reject it as unsupported.
// The setting updates the server default and the currently active session.
func (s *pipeServer) handleUISetSafetyGuardsRequest(pc *pipeConn, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"version": {},
		"enabled": {},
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
	if version != safetyGuardsSchemaVersion {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.version", "unsupported_value"))
		return
	}
	if _, ok := params["enabled"]; !ok {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.enabled", "required"))
		return
	}
	enabledPtr, fe := decodeOptionalBool(params, "enabled", "params")
	if fe != nil {
		_ = pc.writeRTError(frame.ID, newFieldError(fe))
		return
	}
	if enabledPtr == nil {
		_ = pc.writeRTError(frame.ID, newProtocolInvalidParams("params.enabled", "required"))
		return
	}
	enabled := *enabledPtr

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

	disabled := !enabled
	s.mu.Lock()
	previous := s.safetyGuardsDisabled.Load()
	s.safetyGuardsDisabled.Store(disabled)
	applied := previous != disabled
	rt = s.rt
	if rt != nil {
		rt.safetyGuardsDisabled.Store(disabled)
	}
	s.mu.Unlock()

	_ = pc.writeRTResult(frame.ID, map[string]any{
		"ok":      true,
		"version": safetyGuardsSchemaVersion,
		"enabled": enabled,
		"applied": applied,
	})
}
