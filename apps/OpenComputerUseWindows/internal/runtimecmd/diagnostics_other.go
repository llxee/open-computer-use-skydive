//go:build !windows

package runtimecmd

func diagnosticsHelperExecutablePresent() bool {
	return false
}

func diagnosticsLiveHelperCapabilityReason(platformSupported, helperPresent bool) string {
	return "platform_not_supported"
}
