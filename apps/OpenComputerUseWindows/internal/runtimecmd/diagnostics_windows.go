//go:build windows

package runtimecmd

func diagnosticsHelperExecutablePresent() bool {
	return helperExecutablePresent()
}

func diagnosticsLiveHelperCapabilityReason(platformSupported, helperPresent bool) string {
	if !platformSupported {
		return "platform_not_supported"
	}
	if !helperPresent {
		return "helper_missing"
	}
	return "live_helper_handshake_not_available_via_status_snapshot"
}
