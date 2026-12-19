//go:build !windows

package runtimecmd

import (
	"fmt"
	"runtime"
)

func serveRuntime(version string) error {
	return fmt.Errorf("runtime serve is unsupported on %s: Windows named-pipe transport is required", runtime.GOOS)
}

func probeStatus(version string) Status {
	status := baseStatus(version)
	status.State = "unsupported"
	status.Reason = "platform_not_supported"
	status.NamedPipe = unavailable("platform_not_supported")
	return status
}

func helperExecutablePresent() bool { return false }

func probeCapabilities() map[string]any {
	return map[string]any{
		"specVersion":            ProtocolVersion,
		"maxControlMessageBytes": MaxControlMessageBytes,
		"observe":                unavailable("platform_not_supported"),
		"actions": map[string]any{
			"stream":         unavailable("platform_not_supported"),
			"supportedTypes": []string{},
			"wait":           map[string]any{"duration": false, "conditions": false},
			"globalInput":    unavailable("global_input_disabled"),
		},
		"transport": map[string]any{
			"control":   unavailable("platform_not_supported"),
			"events":    unavailable("platform_not_supported"),
			"blob":      unavailable("platform_not_supported"),
			"reconnect": unavailable("platform_not_supported"),
		},
		"overlay":           unavailable("platform_not_supported"),
		"takeover":          unavailable("platform_not_supported"),
		"toolsOverRealtime": unavailable("v0.1_no_realtime_tools"),
		"limitations": []map[string]any{
			{"code": "platform_not_supported", "severity": "unavailable", "message": "The realtime runtime requires Windows."},
		},
	}
}

func stopRuntime() error {
	return fmt.Errorf("runtime stop is unsupported on %s: Windows named-pipe transport is required", runtime.GOOS)
}
